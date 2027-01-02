package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func newSharedAgentTokenLifecycleMonitor(tokenID string) *Monitor {
	return &Monitor{
		state:                     models.NewState(),
		config:                    &config.Config{APITokens: []config.APITokenRecord{{ID: tokenID, Name: "Unified agent"}}},
		hostTokenBindings:         make(map[string]string),
		dockerTokenBindings:       make(map[string]string),
		kubernetesTokenBindings:   make(map[string]string),
		removedKubernetesClusters: make(map[string]time.Time),
	}
}

func requireAgentTokenPresent(t *testing.T, monitor *Monitor, tokenID string) {
	t.Helper()
	if got := len(monitor.config.APITokens); got != 1 || monitor.config.APITokens[0].ID != tokenID {
		t.Fatalf("shared unified token %q was revoked while a sibling module was live: %+v", tokenID, monitor.config.APITokens)
	}
}

func TestRemoveKubernetesClusterKeepsUnifiedTokenUsedByHost(t *testing.T) {
	t.Parallel()
	const tokenID = "unified-kubernetes-token"
	monitor := newSharedAgentTokenLifecycleMonitor(tokenID)
	monitor.state.UpsertHost(models.Host{ID: "host-1", Hostname: "worker-1", TokenID: tokenID})
	monitor.state.UpsertKubernetesCluster(models.KubernetesCluster{
		ID: "cluster-1", Name: "cluster-1", TokenID: tokenID, TokenName: "Unified agent",
	})

	if _, err := monitor.RemoveKubernetesCluster("cluster-1"); err != nil {
		t.Fatalf("RemoveKubernetesCluster: %v", err)
	}
	requireAgentTokenPresent(t, monitor, tokenID)
}

func TestRemoveDockerHostKeepsUnifiedTokenUsedByKubernetes(t *testing.T) {
	t.Parallel()
	const tokenID = "unified-docker-token"
	monitor := newSharedAgentTokenLifecycleMonitor(tokenID)
	monitor.state.UpsertDockerHost(models.DockerHost{
		ID: "docker-1", Hostname: "worker-1", TokenID: tokenID, TokenName: "Unified agent",
	})
	monitor.state.UpsertKubernetesCluster(models.KubernetesCluster{
		ID: "cluster-1", Name: "cluster-1", TokenID: tokenID,
	})

	if _, err := monitor.RemoveDockerHost("docker-1"); err != nil {
		t.Fatalf("RemoveDockerHost: %v", err)
	}
	requireAgentTokenPresent(t, monitor, tokenID)
}

func TestRemoveHostAgentKeepsUnifiedTokenUsedByKubernetes(t *testing.T) {
	t.Parallel()
	const tokenID = "unified-host-token"
	monitor := newSharedAgentTokenLifecycleMonitor(tokenID)
	monitor.state.UpsertHost(models.Host{ID: "host-1", Hostname: "worker-1", TokenID: tokenID})
	monitor.state.UpsertKubernetesCluster(models.KubernetesCluster{
		ID: "cluster-1", Name: "cluster-1", TokenID: tokenID,
	})

	if _, err := monitor.RemoveHostAgent("host-1"); err != nil {
		t.Fatalf("RemoveHostAgent: %v", err)
	}
	requireAgentTokenPresent(t, monitor, tokenID)
}

func TestUninstallHostAgentKeepsCredentialUsedBySiblingHost(t *testing.T) {
	t.Parallel()
	dataPath := t.TempDir()
	monitor := newHostRemovalLifecycleMonitor(t, dataPath)
	monitor.persistence = config.NewConfigPersistence(dataPath)

	now := time.Now().UTC()
	const rawToken = "synthetic-shared-host-credential"
	record, err := config.NewAPITokenRecord(rawToken, "Shared host token", []string{config.ScopeAgentReport, config.ScopeAgentConfigRead})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}
	token := *record
	token.ID = "shared-host-token"
	token.CreatedAt = now.Add(-time.Hour)
	monitor.config.APITokens = []config.APITokenRecord{token}
	if !monitor.config.IsValidAPIToken(rawToken) {
		t.Fatal("shared fixture credential does not authenticate before uninstall")
	}
	if err := monitor.persistence.SaveAPITokens(monitor.config.APITokens); err != nil {
		t.Fatalf("SaveAPITokens: %v", err)
	}

	firstReport := hostRemovalLifecycleReport("machine-a", "machine-a", "agent-a", "site-a", "linux", now)
	secondReport := hostRemovalLifecycleReport("machine-b", "machine-b", "agent-b", "site-b", "linux", now)
	first, err := monitor.ApplyHostReport(firstReport, &token)
	if err != nil {
		t.Fatalf("ApplyHostReport(first): %v", err)
	}
	second, err := monitor.ApplyHostReport(secondReport, &token)
	if err != nil {
		t.Fatalf("ApplyHostReport(second): %v", err)
	}

	if _, err := monitor.UninstallHostAgent(first.ID, token.ID); err != nil {
		t.Fatalf("UninstallHostAgent(first): %v", err)
	}
	requireAgentTokenPresent(t, monitor, token.ID)
	if !monitor.config.IsValidAPIToken(rawToken) {
		t.Fatal("sibling host lost its authenticating credential after uninstall")
	}
	live := monitor.GetLiveHostsSnapshot()
	if len(live) != 1 || live[0].ID != second.ID {
		t.Fatalf("sibling host %q did not survive first host uninstall: %+v", second.ID, live)
	}
	firstReport.Timestamp = now.Add(time.Minute)
	if _, err := monitor.ApplyHostReport(firstReport, &token); err == nil {
		t.Fatal("uninstalled host resumed reporting through the preserved shared credential")
	}
	persisted, err := monitor.persistence.LoadAPITokens()
	if err != nil {
		t.Fatalf("LoadAPITokens: %v", err)
	}
	if len(persisted) != 1 || persisted[0].ID != token.ID {
		t.Fatalf("shared credential was removed from durable inventory: %+v", persisted)
	}
	restartedConfig := &config.Config{APITokens: persisted}
	if !restartedConfig.IsValidAPIToken(rawToken) {
		t.Fatal("sibling host credential does not authenticate from the durable inventory")
	}
}

// After a restart a machine that has not reported yet is known only from its
// continuity entry. It still needs the install token it shares.
func TestRemovalKeepsTokenOfHostSilentSinceRestart(t *testing.T) {
	const tokenID = "shared-install-token"
	for name, remove := range map[string]func(*Monitor) error{
		"host agent": func(m *Monitor) error {
			if _, err := m.ApplyHostReport(hostRemovalLifecycleReport("machine-a", "machine-a", "agent-a", "site-a", "linux", time.Now()), &m.config.APITokens[0]); err != nil {
				return err
			}
			_, err := m.RemoveHostAgent("machine-a")
			return err
		},
		"docker host": func(m *Monitor) error {
			m.state.UpsertDockerHost(models.DockerHost{ID: "docker-a", Hostname: "docker-a", TokenID: tokenID})
			_, err := m.RemoveDockerHost("docker-a")
			return err
		},
		"kubernetes cluster": func(m *Monitor) error {
			m.state.UpsertKubernetesCluster(models.KubernetesCluster{ID: "cluster-a", Name: "cluster-a", TokenID: tokenID})
			_, err := m.RemoveKubernetesCluster("cluster-a")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			dataPath := t.TempDir()
			token := config.APITokenRecord{ID: tokenID, CreatedAt: time.Now().Add(-time.Hour)}
			before := newHostRemovalLifecycleMonitor(t, dataPath)
			for _, site := range []string{"a", "b"} {
				if _, err := before.ApplyHostReport(hostRemovalLifecycleReport("machine-"+site, "machine-"+site, "agent-"+site, "site-"+site, "linux", time.Now()), &token); err != nil {
					t.Fatalf("report from site-%s: %v", site, err)
				}
			}

			restarted := newHostRemovalLifecycleMonitor(t, dataPath)
			restarted.config.APITokens = []config.APITokenRecord{token}
			restarted.removedKubernetesClusters = make(map[string]time.Time)
			if err := remove(restarted); err != nil {
				t.Fatalf("remove: %v", err)
			}
			requireAgentTokenPresent(t, restarted, tokenID)
		})
	}
}

// A machine that stopped reporting long ago does not keep a token alive.
func TestRemoveHostAgentRevokesTokenOfLongGoneHost(t *testing.T) {
	const tokenID = "old-install-token"
	m := newHostRemovalLifecycleMonitor(t, t.TempDir())
	token := config.APITokenRecord{ID: tokenID, CreatedAt: time.Now().Add(-time.Hour)}
	m.config.APITokens = []config.APITokenRecord{token}
	if err := m.hostContinuityStore.Upsert(config.HostContinuityEntry{
		HostID: "machine-b", MachineID: "machine-b", Hostname: "site-b", TokenID: tokenID,
		LastSeen: time.Now().Add(-2 * hostContinuityRetention),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ApplyHostReport(hostRemovalLifecycleReport("machine-a", "machine-a", "agent-a", "site-a", "linux", time.Now()), &token); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RemoveHostAgent("machine-a"); err != nil {
		t.Fatal(err)
	}
	if len(m.config.APITokens) != 0 {
		t.Fatalf("token kept for a host last seen beyond the retention: %+v", m.config.APITokens)
	}
}
