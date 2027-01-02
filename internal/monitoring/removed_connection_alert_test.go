package monitoring

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
)

const removedConnectionDatastoreIncident = "pbs-f611797ee465f279"

// removedConnectionFixture builds the real monitor from a saved webhook, the
// way a start or a settings change does.
type removedConnectionFixture struct {
	dir      string
	receiver *continuityProofReceiver
}

func newRemovedConnectionFixture(t *testing.T) *removedConnectionFixture {
	t.Helper()
	mustSetMockEnabled(t, false)
	f := &removedConnectionFixture{dir: t.TempDir(), receiver: continuityNewProofReceiver(t)}
	t.Setenv("PULSE_DATA_DIR", f.dir)
	persistence := config.NewConfigPersistence(f.dir)
	settings := config.DefaultSystemSettings()
	settings.WebhookAllowedPrivateCIDRs = "127.0.0.1/32"
	if err := persistence.SaveSystemSettings(*settings); err != nil {
		t.Fatal(err)
	}
	if err := persistence.SaveAlertConfig(alerts.AlertConfig{
		Enabled: true, ActivationState: alerts.ActivationActive,
		TimeThresholds: map[string]int{"storage": 0},
		StorageDefault: alerts.HysteresisThreshold{Trigger: 80, Clear: 70},
		Schedule:       alerts.ScheduleConfig{NotifyOnResolve: true, Cooldown: 30},
	}); err != nil {
		t.Fatal(err)
	}
	if err := persistence.SaveWebhooks([]notifications.WebhookConfig{{
		ID: "ops", Name: "ops", URL: f.receiver.server.URL, Enabled: true, Service: "generic",
	}}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *removedConnectionFixture) start(t *testing.T, pve, pbs, pmg []string) *Monitor {
	t.Helper()
	cfg := &config.Config{DataPath: f.dir, ConfigPath: f.dir}
	for _, name := range pve {
		cfg.PVEInstances = append(cfg.PVEInstances, config.PVEInstance{Name: name})
	}
	for _, name := range pbs {
		cfg.PBSInstances = append(cfg.PBSInstances, config.PBSInstance{Name: name})
	}
	for _, name := range pmg {
		cfg.PMGInstances = append(cfg.PMGInstances, config.PMGInstance{Name: name})
	}
	m, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	return m
}

func reportUnreachable(m *Monitor, connectionType alerts.ConnectionType, name string) {
	m.alertManager.CheckConnection(alerts.ConnectionSnapshot{
		ID: string(connectionType) + ":" + name, Name: name, Type: connectionType,
		Enabled: true, State: alerts.ConnectionStateUnreachable,
	})
}

func reportFullStorage(m *Monitor, id, instance string) {
	m.alertManager.CheckStorage(models.Storage{ID: id, Name: id, Instance: instance, Status: "available", Total: 1000, Used: 950, Free: 50, Usage: 95})
}

// The datastore alerts a healthy PBS server's own polls raise.
func observeDatastoreProblems(m *Monitor) {
	m.alertManager.CheckStorage(models.Storage{
		ID: "pbs-kept-backups", Name: "backups", Instance: "pbs-kept", Type: "pbs", Status: "online",
		Total: 1000, Used: 950, Free: 50, Usage: 95,
	})
	m.alertManager.SyncUnifiedResourceIncidents([]unifiedresources.Resource{{
		ID: removedConnectionDatastoreIncident, Type: unifiedresources.ResourceTypePBS, Name: "kept",
		PBS: &unifiedresources.PBSData{
			DatastoreCount: 1,
			Datastores:     []unifiedresources.PBSDatastoreMeta{{Name: "backups", Status: "ERROR", Total: 1000, Used: 950}},
		},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: "pulse", NativeID: "pbs-instance:kept:pbs_datastore_state", Code: "pbs_datastore_state",
			Severity: storagehealth.RiskCritical, Summary: "PBS datastore backups is ERROR",
		}},
	}})
}

// Removing a server in Settings saves the config and rebuilds the monitor,
// which restores the active alerts. A removed server is never polled again, so
// its alerts must end, with a recovery for whoever was told.
func TestRemovedServerResolvesItsAlerts(t *testing.T) {
	f := newRemovedConnectionFixture(t)
	before := f.start(t, []string{"oldpve", "pve"}, []string{"kept", "old"}, []string{"oldmail"})
	for range 3 {
		for _, name := range []string{"kept", "old"} {
			before.alertManager.CheckPBS(models.PBSInstance{ID: PBSMonitorResourceID(name), Name: name, Host: "https://" + name + ":8007", Status: "offline"})
			reportUnreachable(before, alerts.ConnectionTypePBS, name)
		}
		before.alertManager.CheckPMG(models.PMGInstance{ID: PMGMonitorResourceID("oldmail"), Name: "oldmail", Status: "offline"})
		reportUnreachable(before, alerts.ConnectionTypePVE, "oldpve")
		reportUnreachable(before, alerts.ConnectionTypePVE, "pve")
	}
	reportFullStorage(before, "pbs-old-main", PBSMonitorResourceID("old"))
	reportFullStorage(before, "oldpve-n1-local", "oldpve")
	kept := []string{"pbs-kept", "pbs:kept", "pve:pve"}
	removed := []string{"pbs-old", "pbs:old", "pmg-oldmail", "pve:oldpve", "pbs-old-main", "oldpve-n1-local"}
	assertAlertResources(t, "offline servers", before, slices.Concat(kept, removed)...)
	told := activeAlertsByResource(before)
	for id, alert := range told {
		if !f.receiver.waitFor(t, "alert", alert.ID, alert.StartTime, 1, 10*time.Second) {
			t.Fatalf("firing for %s was not delivered", id)
		}
	}
	continuityDrainProofQueue(t, before)
	before.Stop()

	after := f.start(t, []string{"pve"}, []string{"kept"}, nil)
	assertAlertResources(t, "after removing old, oldmail and oldpve", after, kept...)
	for _, id := range removed {
		if !f.receiver.waitFor(t, "resolved", told[id].ID, told[id].StartTime, 1, 10*time.Second) {
			t.Errorf("no recovery sent for %s", id)
		}
	}
	for _, id := range kept {
		if f.receiver.count("resolved", told[id].ID, told[id].StartTime) != 0 {
			t.Errorf("recovery sent for %s, which is still configured and offline", id)
		}
	}
}

// A datastore resource can have an ID and type that look like a PBS server's.
// Its alert is not about the connection, so a restart must neither close it nor
// announce it again.
func TestRestartKeepsLivePBSDatastoreAlerts(t *testing.T) {
	f := newRemovedConnectionFixture(t)
	before := f.start(t, nil, []string{"kept"}, nil)
	for range 5 {
		observeDatastoreProblems(before)
	}
	want := []string{"pbs-kept-backups", removedConnectionDatastoreIncident}
	assertAlertResources(t, "before the restart", before, want...)
	told := activeAlertsByResource(before)
	for id, alert := range told {
		if !f.receiver.waitFor(t, "alert", alert.ID, alert.StartTime, 1, 10*time.Second) {
			t.Fatalf("firing for %s was not delivered", id)
		}
	}
	continuityDrainProofQueue(t, before)
	before.Stop()
	sent := len(f.receiver.snapshot())

	after := f.start(t, nil, []string{"kept"}, nil)
	for range 5 {
		observeDatastoreProblems(after)
	}
	assertAlertResources(t, "after the restart", after, want...)
	for id, alert := range activeAlertsByResource(after) {
		if !alert.StartTime.Equal(told[id].StartTime) {
			t.Errorf("%s was closed and raised again by the restart", id)
		}
	}
	// Restored critical alerts are offered again after ten seconds.
	time.Sleep(continuityProofRestoredWait)
	continuityDrainProofQueue(t, after)
	if got := f.receiver.snapshot(); len(got) != sent {
		t.Fatalf("restart sent %d new messages: %+v", len(got)-sent, got[sent:])
	}
}

// A Ceph pool read by a host agent carries the agent's hostname, which is no
// configured server. A restart must neither close its alert nor send it again,
// while the pool of a removed Proxmox server still ends with it.
func TestRestartKeepsCephPoolAlertsReadByAnAgent(t *testing.T) {
	f := newRemovedConnectionFixture(t)
	reportFullPool := func(m *Monitor, instance, source string) {
		m.checkCephPoolStorage(models.CephCluster{
			ID: instance, Instance: instance, Source: source, FSID: instance, Health: "OK", LastUpdated: time.Now(),
			Pools: []models.CephPool{{ID: 1, Name: "rbd", StoredBytes: 950, AvailableBytes: 50, PercentUsed: 95}},
		})
	}
	const agentPool, removedPool = "cephbox-ceph-pool-rbd", "oldpve-ceph-pool-rbd"
	before := f.start(t, []string{"oldpve", "pve"}, nil, nil)
	reportFullPool(before, "cephbox", models.CephClusterSourceHostAgent)
	reportFullPool(before, "oldpve", models.CephClusterSourceProxmoxAPI)
	assertAlertResources(t, "before the restart", before, agentPool, removedPool)
	told := activeAlertsByResource(before)
	for id, alert := range told {
		if !f.receiver.waitFor(t, "alert", alert.ID, alert.StartTime, 1, 10*time.Second) {
			t.Fatalf("firing for %s was not delivered", id)
		}
	}
	continuityDrainProofQueue(t, before)
	before.Stop()

	after := f.start(t, []string{"pve"}, nil, nil)
	assertAlertResources(t, "after the restart", after, agentPool)
	if !f.receiver.waitFor(t, "resolved", told[removedPool].ID, told[removedPool].StartTime, 1, 10*time.Second) {
		t.Errorf("no recovery sent for the pool of the removed server")
	}
	reportFullPool(after, "cephbox", models.CephClusterSourceHostAgent)
	if alert := activeAlertsByResource(after)[agentPool]; !alert.StartTime.Equal(told[agentPool].StartTime) {
		t.Errorf("%s was closed and raised again by the restart", agentPool)
	}
	continuityDrainProofQueue(t, after)
	if f.receiver.count("resolved", told[agentPool].ID, told[agentPool].StartTime) != 0 {
		t.Errorf("recovery sent for %s, which is still full", agentPool)
	}
}

// An unreadable nodes.enc loads as an empty server list. That is not evidence
// that anything was removed.
func TestUnreadableServerListClosesNoAlerts(t *testing.T) {
	f := newRemovedConnectionFixture(t)
	before := f.start(t, []string{"pve"}, []string{"kept"}, nil)
	for range 3 {
		before.alertManager.CheckPBS(models.PBSInstance{ID: PBSMonitorResourceID("kept"), Name: "kept", Status: "offline"})
		reportUnreachable(before, alerts.ConnectionTypePVE, "pve")
	}
	want := []string{"pbs-kept", "pve:pve"}
	assertAlertResources(t, "before", before, want...)
	before.Stop()

	if err := os.WriteFile(filepath.Join(f.dir, "nodes.enc"), []byte("not a server list"), 0o600); err != nil {
		t.Fatal(err)
	}
	nodes, err := config.NewConfigPersistence(f.dir).LoadNodesConfig()
	if err != nil || len(nodes.PVEInstances)+len(nodes.PBSInstances)+len(nodes.PMGInstances) != 0 {
		t.Fatalf("unreadable server list loaded as %+v, %v, want empty lists", nodes, err)
	}
	assertAlertResources(t, "with no server list", f.start(t, nil, nil, nil), want...)
}

// Removing the last server saves an empty list, which is evidence that it was
// removed. A damaged list that was replaced by an empty one is not.
func TestRemovingTheLastServerResolvesItsAlerts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		damaged bool
		want    []string
	}{
		{name: "removed"},
		{name: "damaged list replaced", damaged: true, want: []string{"pbs-kept", "pbs-kept-main"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRemovedConnectionFixture(t)
			before := f.start(t, nil, []string{"kept"}, nil)
			for range 3 {
				before.alertManager.CheckPBS(models.PBSInstance{ID: PBSMonitorResourceID("kept"), Name: "kept", Status: "offline"})
			}
			reportFullStorage(before, "pbs-kept-main", "pbs-kept")
			assertAlertResources(t, "before", before, "pbs-kept", "pbs-kept-main")
			before.Stop()

			persistence := config.NewConfigPersistence(f.dir)
			if tc.damaged {
				if err := os.WriteFile(filepath.Join(f.dir, "nodes.enc"), []byte("not a server list"), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := persistence.LoadNodesConfig(); err != nil {
					t.Fatal(err)
				}
			} else if err := persistence.SaveNodesConfigAllowEmpty(nil, nil, nil); err != nil {
				t.Fatal(err)
			}
			assertAlertResources(t, "after", f.start(t, nil, nil, nil), tc.want...)
		})
	}
}

// A deleted PBS datastore is never checked again. An empty list can also mean
// that the token lost its access, so it closes nothing.
func TestDeletedPBSDatastoreResolvesItsAlert(t *testing.T) {
	names := []string{"main", "old"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := any(map[string]any{})
		switch {
		case strings.HasSuffix(r.URL.Path, "/version"):
			data = map[string]any{"version": "3.4"}
		case strings.HasSuffix(r.URL.Path, "/admin/datastore"):
			rows := []map[string]string{}
			for _, name := range names {
				rows = append(rows, map[string]string{"store": name})
			}
			data = rows
		case strings.HasSuffix(r.URL.Path, "/namespace"), strings.HasSuffix(r.URL.Path, "/rrd"):
			data = []any{}
		case strings.HasSuffix(r.URL.Path, "/status"):
			data = map[string]any{"total": 1000, "used": 950, "avail": 50}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer server.Close()
	client, err := pbs.NewClient(pbs.ClientConfig{Host: server.URL, TokenName: "root@pam!fixture", TokenValue: "synthetic-only"})
	if err != nil {
		t.Fatal(err)
	}
	f := newRemovedConnectionFixture(t)
	m := f.start(t, nil, []string{"kept"}, nil)
	m.config.PBSInstances[0].MonitorDatastores = true

	m.pollPBSInstance(t.Context(), "kept", client)
	assertAlertResources(t, "two full datastores", m, "pbs-kept-main", "pbs-kept-old")
	names = nil
	m.pollPBSInstance(t.Context(), "kept", client)
	assertAlertResources(t, "no datastore listed", m, "pbs-kept-main", "pbs-kept-old")
	names = []string{"main"}
	m.pollPBSInstance(t.Context(), "kept", client)
	assertAlertResources(t, "old deleted", m, "pbs-kept-main")
}
