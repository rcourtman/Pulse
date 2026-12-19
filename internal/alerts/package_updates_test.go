//go:build !release

package alerts

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	u "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func packageMachine(now time.Time, count int) u.Resource {
	return u.Resource{ID: "agent:library", Name: "Library", Type: u.ResourceTypeAgent, Status: u.StatusOnline, Agent: &u.AgentData{
		APTCheckState: "enabled", PackageUpdates: &u.AgentPackageUpdateMeta{
			Supported: true, Manager: "apt", PendingCount: count, CheckedAt: now, APTRefreshMarkerAt: now.Add(-time.Hour),
		}}}
}

func TestPackageUpdateEvidence(t *testing.T) {
	now := time.Now()
	for name, mutate := range map[string]func(*u.Resource){
		"missing consent": func(r *u.Resource) { r.Agent.APTCheckState = "" },
		"upgrade":         func(r *u.Resource) { r.Agent.APTCheckState = "disabled-after-upgrade" },
		"denied":          func(r *u.Resource) { r.Agent.APTCheckState = "disabled" },
		"offline":         func(r *u.Resource) { r.Status = u.StatusOffline },
		"stale":           func(r *u.Resource) { r.Agent.Stale = true },
		"source": func(r *u.Resource) {
			r.SourceStatus = map[u.DataSource]u.SourceStatus{u.SourceAgent: {Status: "stale"}}
		},
		"error":       func(r *u.Resource) { r.Agent.PackageUpdates.Error = "failed" },
		"unsupported": func(r *u.Resource) { r.Agent.PackageUpdates.Supported = false },
		"expired":     func(r *u.Resource) { r.Agent.PackageUpdates.APTRefreshMarkerAt = now.Add(-25 * time.Hour) },
		"missing":     func(r *u.Resource) { r.Agent.PackageUpdates.APTRefreshMarkerAt = time.Time{} },
		"issue":       func(r *u.Resource) { r.Agent.PackageUpdates.APTMetadataIssue = "incomplete" },
		"future":      func(r *u.Resource) { r.Agent.PackageUpdates.CheckedAt = now.Add(time.Hour) },
		"negative":    func(r *u.Resource) { r.Agent.PackageUpdates.PendingCount = -1 },
		"disagreement": func(r *u.Resource) {
			r.Proxmox = &u.ProxmoxData{PendingUpdatesStatus: "checked", PendingUpdatesCheckedAt: &now}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := packageMachine(now, 3)
			mutate(&r)
			if observePackageUpdates(&r, now).known {
				t.Fatal("unverified evidence was counted")
			}
		})
	}
}

func TestPackageUpdateMonitoringOnlyLifecycle(t *testing.T) {
	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	var sent atomic.Int32
	m.SetAlertCallback(func(*Alert) { sent.Add(1) })
	now := time.Now()
	r := packageMachine(now, 5)
	r.Agent.PackageUpdates.Packages = []u.AgentPackageUpdate{{Name: "private-package"}}
	sync := func() { m.SyncPackageUpdateAlerts([]u.Resource{r}) }
	sync()
	if len(m.GetActiveAlerts()) != 0 {
		t.Fatal("enabled by default")
	}
	config := m.GetConfig()
	config.Enabled = true
	config.ActivationState = ActivationActive
	m.UpdateConfig(config)
	if _, err := m.ApplyConfigUpdate([]byte(`{"packageUpdateMinimum":-1}`)); err == nil {
		t.Fatal("accepted negative threshold")
	}
	if _, err := m.ApplyConfigUpdate([]byte(`{"packageUpdateMinimum":5}`)); err != nil {
		t.Fatal(err)
	}
	if cfg, err := m.ApplyConfigUpdate([]byte(`{"enabled":true}`)); err != nil || cfg.PackageUpdateMinimum != 5 {
		t.Fatalf("partial save lost minimum: %v", err)
	}
	r.Agent.PackageUpdates.PendingCount = 4
	sync()
	if len(m.GetActiveAlerts()) != 0 {
		t.Fatal("below minimum")
	}
	r.Agent.PackageUpdates.PendingCount = 5
	sync()
	active := m.GetActiveAlerts()
	if len(active) != 1 || sent.Load() != 1 {
		t.Fatalf("active %+v, sent %d", active, sent.Load())
	}
	payload, _ := json.Marshal(active)
	if strings.Contains(string(payload), "private-package") || active[0].Value != 5 || active[0].Threshold != 5 {
		t.Fatalf("unexpected payload %s", payload)
	}
	if err := m.AcknowledgeAlert(active[0].ID, "operator"); err != nil {
		t.Fatal(err)
	}
	r.Agent.PackageUpdates.PendingCount = 7
	sync()
	if a := m.GetActiveAlerts(); len(a) != 1 || a[0].Value != 7 || !a[0].Acknowledged || sent.Load() != 1 {
		t.Fatalf("repeat %+v, sent %d", a, sent.Load())
	}
	r.Agent.PackageUpdates.Error = "inspection failed"
	sync()
	if len(m.GetActiveAlerts()) != 0 || len(m.GetRecentlyResolved()) != 0 {
		t.Fatal("unknown evidence claimed recovery or kept firing")
	}
	r.Agent.PackageUpdates.Error = ""
	sync()
	if a := m.GetActiveAlerts(); len(a) != 1 || !a[0].Acknowledged || !a[0].StartTime.Equal(active[0].StartTime) || sent.Load() != 1 {
		t.Fatalf("interruption repeated or reset warning: %+v, sent %d", a, sent.Load())
	}
	r.Agent.APTCheckState = "disabled"
	sync()
	if len(m.GetActiveAlerts()) != 0 || len(m.GetRecentlyResolved()) != 0 {
		t.Fatal("withdrawal was treated as recovery")
	}
	r.Agent.APTCheckState = "enabled"
	sync()
	r.Agent.PackageUpdates.PendingCount = 0
	r.Agent.PackageUpdates.Packages = nil
	sync()
	if len(m.GetActiveAlerts()) != 0 || len(m.GetRecentlyResolved()) != 1 {
		t.Fatal("current zero did not recover")
	}
}

func TestPackageUpdateRestart(t *testing.T) {
	dir := t.TempDir()
	before := NewManagerWithDataDir(dir)
	cfg := before.GetConfig()
	cfg.ActivationState = ActivationActive
	cfg.Enabled, cfg.PackageUpdateMinimum = true, 5
	resources := []u.Resource{packageMachine(time.Now(), 6)}
	func() {
		defer before.Stop()
		before.UpdateConfig(cfg)
		before.SyncPackageUpdateAlerts(resources)
		active := before.GetActiveAlerts()
		if len(active) != 1 {
			t.Fatal("expected a warning")
		}
		if err := before.AcknowledgeAlert(active[0].ID, "operator"); err != nil {
			t.Fatal(err)
		}
		if err := before.SaveActiveAlerts(); err != nil {
			t.Fatal(err)
		}
	}()

	after := NewManagerWithDataDir(dir)
	t.Cleanup(after.Stop)
	var sent atomic.Int32
	after.SetAlertCallback(func(*Alert) { sent.Add(1) })
	after.UpdateConfig(cfg)
	after.SyncPackageUpdateAlerts(resources)
	if active := after.GetActiveAlerts(); len(active) != 1 || !active[0].Acknowledged || sent.Load() != 0 {
		t.Fatalf("restart lost acknowledgement or repeated warning: %+v (%d sent)", active, sent.Load())
	}
	cfg.Enabled = false
	after.UpdateConfig(cfg)
	after.SyncPackageUpdateAlerts(resources)
	if len(after.GetActiveAlerts()) != 0 || len(after.GetRecentlyResolved()) != 0 {
		t.Fatal("disabled policy should retire silently")
	}
}

func TestPackageUpdateSourcesAndPolicy(t *testing.T) {
	now := time.Now()
	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	cfg := m.GetConfig()
	cfg.Enabled = true
	cfg.ActivationState = ActivationActive
	cfg.PackageUpdateMinimum = 1
	m.UpdateConfig(cfg)
	r := packageMachine(now, 2)
	r.Proxmox = &u.ProxmoxData{PendingUpdates: 2, PendingUpdatesCheckedAt: &now, PendingUpdatesStatus: "checked"}
	check := func(want int) {
		t.Helper()
		m.SyncPackageUpdateAlerts([]u.Resource{r})
		if got := m.GetActiveAlerts(); len(got) != want {
			t.Fatalf("want %d, got %+v", want, got)
		}
	}
	check(1)
	r.Agent = nil
	check(1)
	r.Proxmox.PendingUpdatesStatus = "stale"
	check(0)
	r.Proxmox.PendingUpdatesStatus = "checked"
	cfg.DisableAllNodes = true
	m.UpdateConfig(cfg)
	check(0)
	r = packageMachine(now, 1)
	r.Type = u.ResourceTypeVM
	r.ID = "lab:node:101"
	r.Tags = []string{"pulse-no-alerts"}
	check(0)
	r.Tags = nil
	check(1)
	cfg.DisableAllGuests = true
	m.UpdateConfig(cfg)
	check(0)
	cfg.DisableAllGuests = false
	m.UpdateConfig(cfg)
	check(1)
	m.SyncPackageUpdateAlerts(nil)
	if len(m.GetActiveAlerts()) != 0 {
		t.Fatal("removed guest kept warning")
	}
	check(1)
	if _, err := m.ApplyConfigUpdate([]byte(`{"packageUpdateMinimum":0}`)); err != nil {
		t.Fatal(err)
	}
	if len(m.GetActiveAlerts()) != 0 || len(m.GetRecentlyResolved()) != 0 {
		t.Fatal("turning off did not retire silently")
	}
	check(0)
}

func TestPackageUpdateInterruptedRecovery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		cause string
		want  string
	}{
		{"first heartbeat", 42, "gap", "42 package updates pending, below the minimum of 43"},
		{"failed simulation", 0, "error", "0 package updates pending, below the minimum of 43"},
		{"single remaining", 1, "gap", "1 package update pending, below the minimum of 43"},
		{"revocation", 0, "off", ""},
		{"missing machine", 0, "removed", ""},
		{"policy disabled", 0, "disabled", ""},
		{"changed reporter", 0, "changed", ""},
		{"direct replacement", 0, "direct", ""},
		{"late report", 1, "late", "1 package update pending, below the minimum of 43"},
		{"expired marker", 0, "expired", ""},
		{"changed identity", 0, "replacement", ""},
		{"reset", 0, "reset", ""},
		{"conflicting counts", 0, "conflict", ""},
		{"offline", 0, "offline", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewManagerWithDataDir(t.TempDir())
			t.Cleanup(m.Stop)
			cfg := m.GetConfig()
			cfg.Enabled = true
			cfg.ActivationState = ActivationActive
			cfg.PackageUpdateMinimum = 43
			m.UpdateConfig(cfg)
			r := packageMachine(time.Now().Add(-time.Minute), 43)
			r.Agent.AgentID = "original"
			r.Agent.MachineID = "first"
			sync := func() { m.SyncPackageUpdateAlerts([]u.Resource{r}) }
			sync()
			initial := m.GetActiveAlerts()
			if len(initial) != 1 {
				t.Fatal("no initial warning")
			}
			first := initial[0]
			p := r.Agent.PackageUpdates
			if tc.cause == "direct" {
				r.Agent.MachineID = "replacement"
				p.PendingCount = 0
				sync()
				if len(m.GetActiveAlerts()) != 0 || len(m.GetRecentlyResolved()) != 0 {
					t.Fatal("replacement inherited the old occurrence")
				}
				return
			}
			r.Agent.PackageUpdates = nil
			sync()
			sync()
			if len(m.GetActiveAlerts()) != 0 || first.AllowsPackageNotification(false, m.NotificationOccurrenceLifecycle) {
				t.Fatal("missing count kept a visible or deliverable warning")
			}
			switch tc.cause {
			case "off":
				r.Agent.APTCheckState = "disabled"
				sync()
				r.Agent.APTCheckState = "enabled"
			case "removed":
				m.SyncPackageUpdateAlerts(nil)
			case "reset":
				m.ClearActiveAlerts()
			case "disabled":
				c := cfg
				c.PackageUpdateMinimum = 0
				m.UpdateConfig(c)
				m.UpdateConfig(cfg)
			case "changed":
				r.Agent.AgentID = "new"
			case "replacement":
				r.Agent.MachineID = "new"
			case "expired":
				r.Agent.PackageUpdates = p
				p.APTRefreshMarkerAt = time.Now().Add(-25 * time.Hour)
				sync()
			case "offline":
				r.Status = u.StatusOffline
				sync()
				r.Status = u.StatusOnline
			case "conflict":
				r.Agent.PackageUpdates = p
				r.Proxmox = &u.ProxmoxData{PendingUpdates: 2, PendingUpdatesStatus: "checked", PendingUpdatesCheckedAt: &p.CheckedAt}
				sync()
				r.Proxmox = nil
			case "late":
				r.Agent.PackageUpdates = p
				p.CheckedAt = p.CheckedAt.Add(-time.Minute)
				p.PendingCount = 0
				sync()
			case "error":
				r.Agent.PackageUpdates = p
				p.Error = "inspection failed"
				p.PendingCount = 0
				sync()
				p.Error = ""
			}
			if len(m.GetRecentlyResolved()) != 0 {
				t.Fatal("unverified recovery")
			}
			r.Agent.PackageUpdates = p
			p.CheckedAt = time.Now()
			p.APTRefreshMarkerAt = p.CheckedAt.Add(-time.Hour)
			p.PendingCount = tc.count
			sync()
			sync()
			resolved := m.GetRecentlyResolved()
			if tc.want == "" {
				if len(resolved) != 0 {
					t.Fatalf("lost eligibility recovered: %+v", resolved)
				}
				return
			}
			if len(resolved) != 1 {
				t.Fatalf("want one recovery, got %d", len(resolved))
			}
			a := resolved[0]
			if a.Value != float64(tc.count) || a.Threshold != 43 || a.ID != first.ID || !a.StartTime.Equal(first.StartTime) || a.Summary != strings.Replace(tc.want, " pending, below the minimum of 43", " (minimum 43)", 1) || a.Message != "Library has "+tc.want {
				t.Fatalf("bad recovery: %+v", a)
			}
			if rows := m.historyManager.GetAllHistory(1); len(rows) != 1 || rows[0].Value != a.Value || rows[0].Summary != a.Summary || rows[0].Message != a.Message || rows[0].Threshold != a.Threshold {
				t.Fatalf("fallback history disagrees with recovery: %+v", rows)
			}
		})
	}
}
