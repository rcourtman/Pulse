package monitoring

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pmg"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func TestStartupReconnectMakesProgressAcrossProviderTypes(t *testing.T) {
	oldPVE, oldPMG := newProxmoxClientFunc, newPMGClientFunc
	t.Cleanup(func() { newProxmoxClientFunc, newPMGClientFunc = oldPVE, oldPMG })
	synctest.Test(t, func(t *testing.T) {
		m := newPMGStartupTestMonitor([]config.PMGInstance{
			{Name: "mail", Host: "https://mail.example.invalid"},
			{Name: "paused", Host: "https://paused.example.invalid", Disabled: true},
		})
		m.config.PVEInstances = []config.PVEInstance{
			{Name: "slow", Host: "https://slow.example.invalid"},
			{Name: "same-provider", Host: "https://same-provider.example.invalid"},
		}
		// PBS token construction does not make a network request.
		m.config.PBSInstances = []config.PBSInstance{{
			Name: "backup", Host: "https://backup.example.invalid",
			TokenName: "fixture@pbs!monitoring", TokenValue: "fixture",
		}}

		pveCalls := 0
		newProxmoxClientFunc = func(ctx context.Context, _ proxmox.ClientConfig) (PVEClientInterface, error) {
			pveCalls++
			<-ctx.Done()                      // Keep the first PVE constructor in flight until shutdown.
			return &mockPVEClientExtra{}, nil // An obsolete success must not publish.
		}
		var pmgAttempts []time.Duration
		started := time.Now()
		newPMGClientFunc = func(_ context.Context, cfg pmg.ClientConfig) (*pmg.Client, error) {
			if cfg.Host != config.CreatePMGConfig(&m.config.PMGInstances[0]).Host {
				t.Errorf("retried unexpected PMG gateway: %q", cfg.Host)
			}
			pmgAttempts = append(pmgAttempts, time.Since(started))
			if len(pmgAttempts) == 1 {
				return nil, errors.New("fixture PMG still starting")
			}
			return &pmg.Client{}, nil
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			m.retryFailedConnections(ctx)
		}()
		// Advance past the first retry (5s) and the independent PMG retry (15s).
		time.Sleep(16 * time.Second)
		synctest.Wait()
		if pveCalls != 1 {
			t.Errorf("expected one held PVE attempt, got %d", pveCalls)
		}
		if got := newPBSPollProvider().ListInstances(m); len(got) != 1 || got[0] != "backup" {
			t.Errorf("PBS should be eligible for polling while PVE is held, got %v", got)
		}
		if got := newPMGPollProvider().ListInstances(m); len(got) != 1 || got[0] != "mail" {
			t.Errorf("PMG should be eligible for polling while PVE is held, got %v", got)
		}
		if len(pmgAttempts) != 2 || pmgAttempts[0] != 5*time.Second || pmgAttempts[1] != 15*time.Second {
			t.Errorf("PMG retries should keep their own capped schedule, got %v", pmgAttempts)
		}
		snapshot := m.state.GetSnapshot()
		if snapshot.ConnectionHealth["pbs-backup"] || snapshot.ConnectionHealth["pmg-mail"] {
			t.Errorf("client construction alone must not establish health: %v", snapshot.ConnectionHealth)
		}

		cancel()
		<-done
		if _, ok := m.getPVEClient("slow"); ok || pveCalls != 1 {
			t.Errorf("retired PVE loop published a late result or advanced to another constructor (calls=%d)", pveCalls)
		}
	})
}

// Check behavior, not local variable names or a particular predicate spelling.
// No constructor (including a cluster constructor) may run for a paused source.
func TestStartupReconnectSkipsPausedProviders(t *testing.T) {
	oldPVE, oldPMG := newProxmoxClientFunc, newPMGClientFunc
	t.Cleanup(func() { newProxmoxClientFunc, newPMGClientFunc = oldPVE, oldPMG })
	newProxmoxClientFunc = func(context.Context, proxmox.ClientConfig) (PVEClientInterface, error) {
		t.Error("paused PVE constructor was called")
		return nil, errors.New("unexpected paused PVE attempt")
	}
	newPMGClientFunc = func(context.Context, pmg.ClientConfig) (*pmg.Client, error) {
		t.Error("paused PMG constructor was called")
		return nil, errors.New("unexpected paused PMG attempt")
	}
	m := newPMGStartupTestMonitor([]config.PMGInstance{
		{Name: "paused-mail", Host: "https://mail.example.invalid", Disabled: true},
	})
	m.config.PVEInstances = []config.PVEInstance{
		{Name: "paused-node", Host: "https://node.example.invalid", Disabled: true},
		{Name: "paused-cluster", IsCluster: true, ClusterEndpoints: []config.ClusterEndpoint{{Host: "https://cluster.example.invalid"}}, Disabled: true},
	}
	m.config.PBSInstances = []config.PBSInstance{
		{Name: "paused-backup", Host: "https://backup.example.invalid", Disabled: true},
	}
	for _, tc := range []struct {
		name string
		pass func(context.Context, time.Duration) bool
	}{
		{"PVE", m.retryPVEClients},
		{"PBS", m.retryPBSClients},
		{"PMG", m.retryPMGClients},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.pass(t.Context(), time.Second) {
				t.Error("paused sources entered the missing-client retry roster")
			}
		})
	}
	if len(m.pveClients)+len(m.pbsClients)+len(m.pmgClients) != 0 {
		t.Fatal("reconnect installed a client for a paused source")
	}
	if len(m.state.GetSnapshot().ConnectionHealth) != 0 {
		t.Fatal("reconnect published health for a paused source")
	}
}
