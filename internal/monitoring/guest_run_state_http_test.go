package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// guestRunStateFixture serves one VM the way pvestatd publishes it: the status
// in /cluster/resources is QEMU's own run state, not just running or stopped.
type guestRunStateFixture struct {
	t       *testing.T
	row     atomic.Value
	client  *proxmox.Client
	monitor *Monitor
	store   *unifiedresources.MonitorAdapter
}

func newGuestRunStateFixture(t *testing.T) *guestRunStateFixture {
	t.Helper()
	f := &guestRunStateFixture{t: t}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/cluster/resources"):
			fmt.Fprintf(w, `{"data":[{"id":"qemu/105","type":"qemu","vmid":105,"node":"node","name":"db","template":0,"maxcpu":2,"cpu":0,"maxmem":4294967296,"mem":0,"maxdisk":34359738368,"disk":0,"netin":0,"netout":0,"diskread":0,"diskwrite":0,%s}]}`, f.row.Load())
		case strings.HasSuffix(r.URL.Path, "/qemu/105/config"):
			fmt.Fprint(w, `{"data":{"name":"db","onboot":1,"cores":2,"memory":"4096"}}`)
		case strings.HasSuffix(r.URL.Path, "/qemu/105/status/current"):
			fmt.Fprint(w, `{"data":{"vmid":105,"status":"running","qmpstatus":"running","maxmem":4294967296,"mem":1073741824,"uptime":42}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "u@pve!t", TokenValue: "v", Timeout: guestPollFixtureHangGuard})
	if err != nil {
		t.Fatal(err)
	}
	am := alerts.NewManagerWithDataDir(t.TempDir(), alerts.WithoutPersistedAlertRestore())
	t.Cleanup(am.Stop)
	cfg := am.GetConfig()
	cfg.Enabled = true
	am.UpdateConfig(cfg)
	policy := alerts.NewAlertIntentPolicyDocument()
	grace := 0
	policy.ResourceTypes["guest"] = map[string]alerts.AlertIntentRule{string(alerts.AlertIntentSignalOffline): {GraceSeconds: &grace}}
	if err := am.LoadIntentPolicies(policy); err != nil {
		t.Fatal(err)
	}
	f.client, f.store = client, unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
	f.monitor = &Monitor{
		config: &config.Config{}, alertManager: am, state: models.NewState(), rateTracker: NewRateTracker(),
		metricsHistory: NewMetricsHistory(32, time.Hour), guestMetadataLimiter: make(map[string]time.Time),
		resourceStore: f.store,
	}
	return f
}

func (f *guestRunStateFixture) poll(row string) unifiedresources.Resource {
	f.t.Helper()
	f.row.Store(row)
	ctx := context.Background()
	rows, err := f.client.GetClusterResources(ctx, "vm")
	if err != nil {
		f.t.Fatal(err)
	}
	vms := f.monitor.collectClusterVMResources(ctx, "pve", clusterGuestInventory{rows: rows}, f.client, nil, nil)
	f.monitor.state.UpdateVMs(vms)
	f.monitor.updateResourceStore(f.monitor.currentStateWithScope())
	resources := f.store.GetAll()
	f.monitor.alertManager.SyncUnifiedResourceIncidents(resources)
	for _, resource := range resources {
		if resource.Type == unifiedresources.ResourceTypeVM {
			return resource
		}
	}
	f.t.Fatal("the poll lost the VM")
	return unifiedresources.Resource{}
}

// QEMU halts a VM whose disk stops accepting writes, for example when a thin
// pool is full. The process stays up, but nothing inside the guest runs.
func TestVMHaltedByAFaultRaisesAnAlert(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"io-error", "internal-error", "guest-panicked"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f := newGuestRunStateFixture(t)
			f.poll(`"status":"running","uptime":42`)
			if active := f.monitor.alertManager.GetActiveAlerts(); len(active) != 0 {
				t.Fatalf("running VM has alerts: %+v", active)
			}

			resource := f.poll(fmt.Sprintf(`"status":%q,"uptime":60`, state))
			if verdict := unifiedresources.EvaluateResourceHealth(resource, nil, time.Now()).Verdict; verdict != unifiedresources.HealthCritical {
				t.Errorf("health = %q, want critical", verdict)
			}
			active := f.monitor.alertManager.GetActiveAlerts()
			if len(active) != 1 || active[0].Level != alerts.AlertLevelCritical {
				t.Fatalf("alerts = %+v, want one critical alert", active)
			}

			f.poll(`"status":"running","uptime":90`)
			if active := f.monitor.alertManager.GetActiveAlerts(); len(active) != 0 {
				t.Errorf("alert stayed open after the VM resumed: %+v", active)
			}
		})
	}
}

// To back up a stopped VM, vzdump starts QEMU without starting the guest and
// stops it again afterwards. The guest was down the whole time.
func TestBackupOfAStoppedVMDoesNotResolveItsPoweredOffAlert(t *testing.T) {
	t.Parallel()
	f := newGuestRunStateFixture(t)
	for range 3 {
		f.poll(`"status":"stopped","uptime":0`)
	}
	before := f.monitor.alertManager.GetActiveAlerts()
	if len(before) != 1 {
		t.Fatalf("alerts for the stopped VM = %+v, want one", before)
	}

	f.poll(`"status":"prelaunch","uptime":5,"lock":"backup"`)
	during := f.monitor.alertManager.GetActiveAlerts()
	if len(during) != 1 || during[0].ID != before[0].ID || !during[0].StartTime.Equal(before[0].StartTime) {
		t.Fatalf("alerts during the backup = %+v, want the powered-off alert unchanged", during)
	}

	f.poll(`"status":"running","uptime":9`)
	if active := f.monitor.alertManager.GetActiveAlerts(); len(active) != 0 {
		t.Errorf("alert stayed open after the VM started: %+v", active)
	}
}

func TestVMHaltedAcrossUnreadablePolls(t *testing.T) {
	t.Parallel()
	for _, end := range []string{"running", "stopped", "paused", "suspended", "removed"} {
		t.Run(end, func(t *testing.T) {
			t.Parallel()
			f := newGuestRunStateFixture(t)
			am := f.monitor.alertManager
			resolved := make(chan string, 4)
			am.SetResolvedCallback(func(id string) { resolved <- id })
			poll := func(status string) {
				f.poll(fmt.Sprintf(`"status":%q,"uptime":60`, status))
			}
			poll("io-error")
			first := am.GetActiveAlerts()
			if len(first) != 1 {
				t.Fatalf("expected one halt, got %+v", first)
			}
			lastSeen := first[0].LastSeen
			for _, state := range []string{"unknown", "", "internal-error", "unknown"} {
				poll(state)
				active := am.GetActiveAlerts()
				if len(active) != 1 || active[0].ID != first[0].ID || !active[0].StartTime.Equal(first[0].StartTime) ||
					len(am.GetRecentlyResolved()) != 0 || len(resolved) != 0 {
					t.Fatalf("state %q interrupted the halt: %+v", state, active)
				}
				if state != "internal-error" && !active[0].LastSeen.Equal(lastSeen) {
					t.Fatalf("state %q refreshed fault evidence", state)
				}
				lastSeen = active[0].LastSeen
			}
			if end == "removed" {
				am.SyncUnifiedResourceIncidents(nil)
			} else {
				poll(end)
			}
			active := am.GetActiveAlerts()
			if end == "stopped" {
				// This fixture enables powered-off alerts with no grace period.
				if len(active) != 1 || active[0].Type != "powered-off" {
					t.Fatalf("expected only a powered-off alert, got %+v", active)
				}
			} else if len(active) != 0 {
				t.Fatalf("%s left alerts open: %+v", end, active)
			}
			if len(am.GetRecentlyResolved()) != 1 {
				t.Fatalf("%s did not resolve exactly one halt", end)
			}
			select {
			case id := <-resolved:
				if id != first[0].ID {
					t.Fatalf("resolved %q instead of %q", id, first[0].ID)
				}
			case <-time.After(guestPollFixtureHangGuard):
				t.Fatal("missing resolution callback")
			}
		})
	}
}
