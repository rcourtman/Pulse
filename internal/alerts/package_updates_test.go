//go:build !release

package alerts

import (
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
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
		"future":      func(r *u.Resource) { r.Agent.PackageUpdates.CheckedAt = now.Add(time.Hour) },
		"negative":    func(r *u.Resource) { r.Agent.PackageUpdates.PendingCount = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			r := packageMachine(now, 3)
			mutate(&r)
			if got := observePackageUpdates(&r, now).updates; got.known || got.waiting {
				t.Fatal("unverified evidence was counted")
			}
		})
	}
	for name, mutate := range map[string]func(*u.Resource){
		"stale despite recent refresh": func(r *u.Resource) { r.Agent.PackageUpdates.StaleLists = true },
		"old lists":                    func(r *u.Resource) { r.Agent.PackageUpdates.APTRefreshMarkerAt = now.Add(-49 * time.Hour) },
		"unknown age":                  func(r *u.Resource) { r.Agent.PackageUpdates.APTRefreshMarkerAt = time.Time{} },
		"unclear lists":                func(r *u.Resource) { r.Agent.PackageUpdates.APTMetadataIssue = "incomplete" },
	} {
		t.Run(name, func(t *testing.T) {
			r := packageMachine(now, 3)
			mutate(&r)
			if got := observePackageUpdates(&r, now).updates; got.known || !got.waiting || got.count != 3 {
				t.Fatalf("waiting updates were lost or taken as complete: %+v", got)
			}
			r.Agent.PackageUpdates.PendingCount = 0
			if got := observePackageUpdates(&r, now).updates; got.known || got.waiting {
				t.Fatalf("old lists reported an all-clear: %+v", got)
			}
		})
	}

	// Two daily refreshes can be over a day apart, and clocks drift a little.
	r := packageMachine(now.Add(2*time.Minute), 3)
	r.Agent.PackageUpdates.APTRefreshMarkerAt = now.Add(-36 * time.Hour)
	if got := observePackageUpdates(&r, now).updates; !got.known {
		t.Fatalf("a daily refresh was rejected: %+v", got)
	}
	// Proxmox counts updates that the agent's plain upgrade leaves out.
	r.Proxmox = &u.ProxmoxData{PendingUpdates: 5, PendingUpdatesStatus: "checked", PendingUpdatesCheckedAt: &now}
	if got := observePackageUpdates(&r, now).updates; !got.known || got.count != 5 {
		t.Fatalf("a node's own count was not used: %+v", got)
	}
}

func TestPackageUpdatesInsideContainer(t *testing.T) {
	now := time.Now()
	r := u.Resource{ID: "lab:node:200", Name: "web", Type: u.ResourceTypeSystemContainer, Status: u.StatusOnline,
		Proxmox: &u.ProxmoxData{VMID: 200, PackageUpdates: &u.AgentPackageUpdateMeta{
			Supported: true, Manager: "apt", PendingCount: 2, CheckedAt: now,
			Packages: []u.AgentPackageUpdate{{Name: "openssl", Security: true}, {Name: "vim"}},
		}}}
	got := observePackageUpdates(&r, now)
	if !got.updates.known || got.updates.count != 2 || !got.security.known || got.security.count != 1 {
		t.Fatalf("container updates were not read: %+v", got)
	}
	r.Proxmox.PackageUpdates = &u.AgentPackageUpdateMeta{Supported: true, Manager: "apt", CheckedAt: now, StaleLists: true}
	if got := observePackageUpdates(&r, now); got.updates.known {
		t.Fatalf("old lists reported an all-clear: %+v", got)
	}
	r.Agent = &u.AgentData{APTCheckState: "disabled"}
	r.Proxmox.PackageUpdates.PendingCount = 4
	if got := observePackageUpdates(&r, now); got.updates.waiting || !got.withdrawn {
		t.Fatalf("the node answered for a container that refused: %+v", got)
	}
}

func TestPackageUpdateWarnsOncePerGuest(t *testing.T) {
	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	cfg := m.GetConfig()
	cfg.Enabled, cfg.ActivationState, cfg.PackageUpdateMinimum = true, ActivationActive, 1
	m.UpdateConfig(cfg)
	now := time.Now()
	agent := packageMachine(now, 2)
	agent.Agent.LinkedContainerID = "lab:node:200"
	guest := u.Resource{ID: "ct-200", Name: "web", Type: u.ResourceTypeSystemContainer, Status: u.StatusOnline,
		Proxmox: &u.ProxmoxData{SourceID: "lab:node:200", VMID: 200, PackageUpdates: &u.AgentPackageUpdateMeta{
			Supported: true, Manager: "apt", PendingCount: 2, CheckedAt: now,
		}}}
	m.SyncPackageUpdateAlerts([]u.Resource{guest, agent})
	if a := m.GetActiveAlerts(); len(a) != 1 || a[0].ResourceName != "Library" {
		t.Fatalf("want one warning, from the agent inside: %+v", a)
	}
}

func TestSecurityUpdateAlert(t *testing.T) {
	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	var sent atomic.Int32
	m.SetAlertCallback(func(*Alert) { sent.Add(1) })
	cfg := m.GetConfig()
	cfg.Enabled, cfg.ActivationState = true, ActivationActive
	m.UpdateConfig(cfg)
	r := packageMachine(time.Now(), 2)
	r.Agent.PackageUpdates.Packages = []u.AgentPackageUpdate{{Name: "openssl", Security: true}, {Name: "vim"}}
	sync := func() { m.SyncPackageUpdateAlerts([]u.Resource{r}) }
	sync()
	if len(m.GetActiveAlerts()) != 0 {
		t.Fatal("enabled by default")
	}
	if _, err := m.ApplyConfigUpdate([]byte(`{"securityUpdateAlerts":true}`)); err != nil {
		t.Fatal(err)
	}
	if saved, err := m.ApplyConfigUpdate([]byte(`{"enabled":true}`)); err != nil || !saved.SecurityUpdateAlerts {
		t.Fatalf("partial save lost the choice: %v", err)
	}
	sync()
	if a := m.GetActiveAlerts(); len(a) != 1 || a[0].Message != "Library has 1 security update waiting" || sent.Load() != 1 {
		t.Fatalf("unexpected warning: %+v (%d sent)", a, sent.Load())
	}
	// Both warnings can be on, and each ends by itself.
	if _, err := m.ApplyConfigUpdate([]byte(`{"packageUpdateMinimum":1}`)); err != nil {
		t.Fatal(err)
	}
	sync()
	if a := m.GetActiveAlerts(); len(a) != 2 {
		t.Fatalf("want both warnings, got %+v", a)
	}
	r.Agent.PackageUpdates.PendingCount = 1
	r.Agent.PackageUpdates.Packages = r.Agent.PackageUpdates.Packages[1:]
	sync()
	if a, done := m.GetActiveAlerts(), m.GetRecentlyResolved(); len(a) != 1 || len(done) != 1 || done[0].Message != "Library has no security updates waiting" {
		t.Fatalf("security warning did not end: %+v, %+v", a, done)
	}
	if _, err := m.ApplyConfigUpdate([]byte(`{"packageUpdateMinimum":0}`)); err != nil {
		t.Fatal(err)
	}
	if len(m.GetActiveAlerts()) != 0 || len(m.GetRecentlyResolved()) != 1 {
		t.Fatal("turning off did not retire silently")
	}
}

func TestPackageUpdateStaleListsDoNotResolveOrReopen(t *testing.T) {
	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	var sent atomic.Int32
	m.SetAlertCallback(func(*Alert) { sent.Add(1) })
	cfg := m.GetConfig()
	cfg.Enabled, cfg.ActivationState = true, ActivationActive
	cfg.PackageUpdateMinimum, cfg.SecurityUpdateAlerts = 1, true
	m.UpdateConfig(cfg)

	now := time.Now()
	for i, step := range []struct {
		pending  int
		stale    bool
		resolved int
	}{
		{1, false, 0},
		{0, true, 0},
		{1, true, 0},
		{0, false, 2},
		{0, false, 2},
	} {
		r := packageMachine(now.Add(time.Duration(i-5)*time.Minute), step.pending)
		p := r.Agent.PackageUpdates
		p.StaleLists = step.stale
		if step.pending > 0 {
			p.Packages = []u.AgentPackageUpdate{{Name: "openssl", Security: true}}
		}
		m.SyncPackageUpdateAlerts([]u.Resource{r})
		active, resolved := len(m.GetActiveAlerts()), len(m.GetRecentlyResolved())
		if active != 2-step.resolved || resolved != step.resolved || sent.Load() != 2 {
			t.Fatalf("step %d: active=%d resolved=%d sent=%d", i, active, resolved, sent.Load())
		}
	}
}

func TestAcknowledgedPackageAlertOutlivesTheDailyCleanup(t *testing.T) {
	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	cfg := m.GetConfig()
	cfg.Enabled, cfg.ActivationState, cfg.PackageUpdateMinimum = true, ActivationActive, 1
	m.UpdateConfig(cfg)
	r := packageMachine(time.Now(), 2)
	m.SyncPackageUpdateAlerts([]u.Resource{r})
	active := m.GetActiveAlerts()
	if len(active) != 1 {
		t.Fatalf("want one warning, got %+v", active)
	}
	if err := m.AcknowledgeAlert(active[0].ID, "admin"); err != nil {
		t.Fatal(err)
	}
	yesterday := time.Now().Add(-30 * time.Hour)
	m.mu.Lock()
	for _, a := range m.activeAlerts {
		a.LastSeen, a.AckTime, a.MetricStatus = yesterday, &yesterday, nil
	}
	m.mu.Unlock()
	r.Status = u.StatusOffline
	m.SyncPackageUpdateAlerts([]u.Resource{r})
	m.Cleanup(24 * time.Hour)
	if len(m.GetActiveAlerts()) != 1 {
		t.Fatal("the warning of a machine that is off was dropped, so its return would repeat it")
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
	if len(m.GetActiveAlerts()) != 1 || len(m.GetRecentlyResolved()) != 0 {
		t.Fatal("a failed check ended the warning")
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
	// Machines appear before their agents report again.
	after.SyncPackageUpdateAlerts(nil)
	waiting := resources[0]
	waiting.Agent = nil
	after.SyncPackageUpdateAlerts([]u.Resource{waiting})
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

// A Proxmox poll can land before the node's agent reports again. That is not
// another reporter, so a warning that was sent must not go out a second time.
func TestPackageUpdateRestartWithProxmoxFirst(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	node := packageMachine(now, 6)
	node.Agent.AgentID, node.Agent.MachineID = "agent-1", "machine-1"
	node.Proxmox = &u.ProxmoxData{PendingUpdates: 6, PendingUpdatesStatus: "checked", PendingUpdatesCheckedAt: &now}
	start := func() (*Manager, *atomic.Int32) {
		m := NewManagerWithDataDir(dir)
		t.Cleanup(m.Stop)
		cfg := m.GetConfig()
		cfg.ActivationState = ActivationActive
		cfg.Enabled, cfg.PackageUpdateMinimum = true, 5
		sent := new(atomic.Int32)
		m.SetAlertCallback(func(*Alert) { sent.Add(1) })
		m.UpdateConfig(cfg)
		return m, sent
	}
	before, _ := start()
	before.SyncPackageUpdateAlerts([]u.Resource{node})
	opened := before.GetActiveAlerts()
	if len(opened) != 1 {
		t.Fatalf("setup: %+v", opened)
	}
	if err := before.SaveActiveAlerts(); err != nil {
		t.Fatal(err)
	}
	before.Stop()

	after, sent := start()
	pveOnly := node
	pveOnly.Agent = nil
	after.SyncPackageUpdateAlerts([]u.Resource{pveOnly})
	after.SyncPackageUpdateAlerts([]u.Resource{node})
	after.Stop()
	if active := after.GetActiveAlerts(); len(active) != 1 || !active[0].StartTime.Equal(opened[0].StartTime) || sent.Load() != 0 {
		t.Fatalf("the restart repeated the warning: %+v (%d sent)", active, sent.Load())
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
	check(1)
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

// A machine that can't be checked for a while keeps its warning, so its return
// neither repeats the warning nor passes for a recovery.
func TestPackageUpdateInterruptions(t *testing.T) {
	type machine = u.Resource
	for _, tc := range []struct {
		name      string
		interrupt func(m *Manager, r *machine)
		retired   bool
	}{
		{"no report yet", func(_ *Manager, r *machine) { r.Agent.PackageUpdates = nil }, false},
		{"failed check", func(_ *Manager, r *machine) { r.Agent.PackageUpdates.Error = "inspection failed" }, false},
		{"offline", func(_ *Manager, r *machine) { r.Status = u.StatusOffline }, false},
		{"stale agent", func(_ *Manager, r *machine) { r.Agent.Stale = true }, false},
		{"old lists, nothing found", func(_ *Manager, r *machine) {
			r.Agent.PackageUpdates.APTRefreshMarkerAt = time.Now().Add(-72 * time.Hour)
			r.Agent.PackageUpdates.PendingCount = 0
		}, false},
		{"late report", func(_ *Manager, r *machine) {
			r.Agent.PackageUpdates.CheckedAt = r.Agent.PackageUpdates.CheckedAt.Add(-time.Minute)
			r.Agent.PackageUpdates.PendingCount = 0
		}, false},
		{"permission removed", func(_ *Manager, r *machine) {
			r.Agent.APTCheckState = "disabled"
			r.Agent.PackageUpdates = nil
		}, true},
		{"shared identity", func(_ *Manager, r *machine) { r.Agent.IdentityConflict = &models.HostIdentityConflict{} }, true},
		{"another agent", func(_ *Manager, r *machine) {
			r.Agent.AgentID = "new"
			r.Agent.PackageUpdates = nil
		}, true},
		{"another machine", func(_ *Manager, r *machine) {
			r.Agent.MachineID = "new"
			r.Agent.PackageUpdates.PendingCount = 0
		}, true},
		{"cleared", func(m *Manager, r *machine) {
			m.ClearActiveAlerts()
			r.Agent.PackageUpdates = nil
		}, true},
		{"unseen for too long", func(m *Manager, r *machine) {
			r.Status = u.StatusOffline
			m.mu.Lock()
			for _, a := range m.activeAlerts {
				a.LastSeen = time.Now().Add(-73 * time.Hour)
			}
			m.mu.Unlock()
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewManagerWithDataDir(t.TempDir())
			t.Cleanup(m.Stop)
			var sent atomic.Int32
			m.SetAlertCallback(func(*Alert) { sent.Add(1) })
			cfg := m.GetConfig()
			cfg.Enabled, cfg.ActivationState, cfg.PackageUpdateMinimum = true, ActivationActive, 43
			m.UpdateConfig(cfg)
			build := func(count int) machine {
				r := packageMachine(time.Now().Add(-time.Minute), count)
				r.Agent.AgentID, r.Agent.MachineID = "original", "first"
				return r
			}
			r := build(43)
			m.SyncPackageUpdateAlerts([]machine{r})
			initial := m.GetActiveAlerts()
			if len(initial) != 1 {
				t.Fatal("no initial warning")
			}
			first := initial[0]
			tc.interrupt(m, &r)
			for range 2 {
				m.SyncPackageUpdateAlerts([]machine{r})
			}
			if len(m.GetRecentlyResolved()) != 0 {
				t.Fatal("unverified recovery")
			}
			if tc.retired {
				if len(m.GetActiveAlerts()) != 0 || first.AllowsPackageNotification(false, m.NotificationOccurrenceLifecycle) {
					t.Fatal("kept a visible or deliverable warning")
				}
				return
			}
			r = build(43)
			r.Agent.PackageUpdates.CheckedAt = time.Now()
			m.SyncPackageUpdateAlerts([]machine{r})
			if a := m.GetActiveAlerts(); len(a) != 1 || !a[0].StartTime.Equal(first.StartTime) || sent.Load() != 1 {
				t.Fatalf("the return repeated or reset the warning: %+v (%d sent)", a, sent.Load())
			}
			r = build(1)
			r.Agent.PackageUpdates.CheckedAt = time.Now()
			m.SyncPackageUpdateAlerts([]machine{r})
			resolved := m.GetRecentlyResolved()
			if len(resolved) != 1 {
				t.Fatalf("want one recovery, got %d", len(resolved))
			}
			a := resolved[0]
			if a.Value != 1 || a.Threshold != 43 || a.ID != first.ID || a.Summary != "1 package update (minimum 43)" || a.Message != "Library has 1 package update pending, below the minimum of 43" {
				t.Fatalf("bad recovery: %+v", a)
			}
			if rows := m.historyManager.GetAllHistory(1); len(rows) != 1 || rows[0].Value != a.Value || rows[0].Summary != a.Summary || rows[0].Message != a.Message || rows[0].Threshold != a.Threshold {
				t.Fatalf("fallback history disagrees with recovery: %+v", rows)
			}
		})
	}
}

func waitForResolvedCallbacks(t *testing.T, ch <-chan *ResolvedAlert, want int) []*ResolvedAlert {
	t.Helper()
	got := make([]*ResolvedAlert, 0, want)
	deadline := time.After(5 * time.Second)
	for len(got) < want {
		select {
		case r := <-ch:
			got = append(got, r)
		case <-deadline:
			t.Fatalf("timed out waiting for %d resolved callbacks, got %d", want, len(got))
		}
	}
	return got
}

func TestPackageUpdatesAcrossContainerRelinks(t *testing.T) {
	for _, linkedFirst := range []bool{false, true} {
		name := "guest-first"
		if linkedFirst {
			name = "linked-first"
		}
		t.Run(name, func(t *testing.T) {
			m := NewManagerWithDataDir(t.TempDir())
			t.Cleanup(m.Stop)
			var sent atomic.Int32
			resolvedCh := make(chan *ResolvedAlert, 4)
			m.SetAlertCallback(func(*Alert) { sent.Add(1) })
			m.SetResolvedAlertCallback(func(r *ResolvedAlert) { resolvedCh <- r })
			cfg := m.GetConfig()
			cfg.Enabled, cfg.ActivationState, cfg.PackageUpdateMinimum, cfg.SecurityUpdateAlerts = true, ActivationActive, 1, true
			m.UpdateConfig(cfg)
			adapter := u.NewMonitorAdapter(u.NewRegistry(u.NewMemoryStore()))
			now := time.Now().UTC()
			const id = "cluster-a-node-1-601"
			node := &models.HostPackageUpdateStatus{Manager: "apt", Supported: true, PendingCount: 1, CheckedAt: now, Packages: []models.HostPackageUpdate{{Name: "openssl", Security: true}}}
			s := models.StateSnapshot{Containers: []models.Container{{ID: id, VMID: 601, Name: "web", Node: "node-1", Instance: "pve-a", Type: "lxc", Status: "running", LastSeen: now, PackageUpdates: node}}}
			agent := models.Host{ID: "agent-lxc-601", Hostname: "inside", LinkedContainerID: id, Status: "online", LastSeen: now, APTCheckState: "enabled"}
			if linkedFirst {
				initialAgent := agent
				initialAgent.PackageUpdates = &models.HostPackageUpdateStatus{
					Manager: "apt", Supported: true, PendingCount: 1, CheckedAt: now, APTRefreshMarkerAt: now.Add(-time.Hour),
					Packages: []models.HostPackageUpdate{{Name: "openssl", Security: true}},
				}
				s.Hosts = []models.Host{initialAgent}
			}
			initial := map[string]*Alert{}
			syncRows := func(phase string, want int) {
				t.Helper()
				if !adapter.TryReplaceRegistryForRead(s, 0, nil) {
					t.Fatal("generation not replaced")
				}
				rows := adapter.GetAll()
				if len(rows) != 1+len(s.Hosts) {
					t.Fatalf("%s: unexpected inventory: %d", phase, len(rows))
				}
				for range 2 {
					m.SyncPackageUpdateAlerts(rows)
					active := m.GetActiveAlerts()
					if len(active) != want {
						t.Fatalf("%s: got %d alerts, want %d", phase, len(active), want)
					}
					for _, a := range active {
						if prev, ok := initial[a.ID]; ok {
							if !a.StartTime.Equal(prev.StartTime) || !a.Acknowledged {
								t.Fatalf("%s: reopened or lost ack on %s (ack=%t)", phase, a.ID, a.Acknowledged)
							}
						} else {
							if err := m.AcknowledgeAlert(a.ID, "operator"); err != nil {
								t.Fatal(err)
							}
							initial[a.ID] = a.Clone()
						}
						if !initial[a.ID].AllowsPackageNotification(false, m.NotificationOccurrenceLifecycle) {
							t.Fatalf("%s: active occurrence %s blocked notification gate", phase, a.ID)
						}
					}
					if len(initial) != 2 {
						t.Fatalf("%s: changed alert identity (%d distinct IDs)", phase, len(initial))
					}
					if sent.Load() != 2 {
						t.Fatalf("%s: expected 2 alert callbacks, got %d", phase, sent.Load())
					}
					if want > 0 && (len(resolvedCh) != 0 || len(m.GetRecentlyResolved()) != 0) {
						t.Fatalf("%s: unexpected recovery resolved=%d recent=%d", phase, len(resolvedCh), len(m.GetRecentlyResolved()))
					}
					slices.Reverse(rows)
				}
			}
			syncRows("initial", 2)
			for alertID := range initial {
				if linkedFirst && !strings.HasPrefix(alertID, "agent-") {
					t.Fatalf("expected linked-first alert on agent, got %s", alertID)
				}
				if !linkedFirst && !strings.HasPrefix(alertID, "system-container-") {
					t.Fatalf("expected guest-first alert on container, got %s", alertID)
				}
			}
			s.Hosts = []models.Host{agent}
			syncRows("missing", 2)
			h := &s.Hosts[0]
			h.PackageUpdates = &models.HostPackageUpdateStatus{Manager: "apt", Supported: true, CheckedAt: now.Add(-time.Hour), APTRefreshMarkerAt: now.Add(-2 * time.Hour)}
			syncRows("older zero", 2)
			h.PackageUpdates.CheckedAt = now.Add(time.Minute)
			h.Status = "offline"
			syncRows("offline", 2)
			h.Status = "online"
			h.PackageUpdates.Error = "failed"
			syncRows("failure", 2)
			h.PackageUpdates = nil
			h.APTCheckState = "disabled"
			syncRows("off", 2)
			h.StorageCleanup = &models.HostStorageCleanupStatus{Provider: "apt-package-cache", Supported: true}
			syncRows("off with cleanup", 2)
			s.Hosts = nil
			syncRows("unlinked", 2)
			s.Containers[0].Status = "stopped"
			syncRows("unlinked container offline hold", 2)
			s.Containers[0].Status = "running"
			syncRows("unlinked container online", 2)
			s.Hosts = []models.Host{agent}
			syncRows("relinked", 2)
			s.Hosts[0].APTCheckState = "disabled"
			node.CheckedAt = now.Add(2 * time.Minute)
			node.PendingCount, node.Packages = 0, nil
			syncRows("node recovery", 0)
			gotResolved := waitForResolvedCallbacks(t, resolvedCh, 2)
			if len(m.GetRecentlyResolved()) != 2 {
				t.Fatalf("expected 2 recoveries, got recent=%d", len(m.GetRecentlyResolved()))
			}
			for _, r := range gotResolved {
				if _, ok := initial[r.ID]; !ok {
					t.Fatalf("unexpected resolved alert ID %s", r.ID)
				}
				if !r.AllowsPackageNotification(true, m.NotificationOccurrenceLifecycle) {
					t.Fatalf("resolved occurrence %s blocked recovery notification gate", r.ID)
				}
			}
			for _, orig := range initial {
				if orig.AllowsPackageNotification(false, m.NotificationOccurrenceLifecycle) {
					t.Fatalf("resolved occurrence %s still passed firing notification gate", orig.ID)
				}
			}
		})
	}
}

func TestPackageUpdatesLinkedFirstUnlinkedRecoveryAndSuppression(t *testing.T) {
	for _, suppress := range []bool{false, true} {
		name := "unlinked-recovery"
		if suppress {
			name = "unlinked-suppression"
		}
		t.Run(name, func(t *testing.T) {
			m := NewManagerWithDataDir(t.TempDir())
			t.Cleanup(m.Stop)
			var sent atomic.Int32
			resolvedCh := make(chan *ResolvedAlert, 4)
			m.SetAlertCallback(func(*Alert) { sent.Add(1) })
			m.SetResolvedAlertCallback(func(r *ResolvedAlert) { resolvedCh <- r })
			cfg := m.GetConfig()
			cfg.Enabled, cfg.ActivationState, cfg.PackageUpdateMinimum, cfg.SecurityUpdateAlerts = true, ActivationActive, 1, true
			m.UpdateConfig(cfg)
			now := time.Now().UTC()
			agent := packageMachine(now, 1)
			agent.Agent.LinkedContainerID = "site:node:602"
			agent.Agent.PackageUpdates.Packages = []u.AgentPackageUpdate{{Name: "openssl", Security: true}}
			node := *agent.Agent.PackageUpdates
			guest := u.Resource{ID: "ct-602", Name: "web", Type: u.ResourceTypeSystemContainer, Status: u.StatusOnline, Proxmox: &u.ProxmoxData{SourceID: agent.Agent.LinkedContainerID, VMID: 602, PackageUpdates: &node}}

			m.SyncPackageUpdateAlerts([]u.Resource{guest, agent})
			orig := m.GetActiveAlerts()
			if len(orig) != 2 || sent.Load() != 2 {
				t.Fatalf("initial active=%d sent=%d", len(orig), sent.Load())
			}
			for _, a := range orig {
				if err := m.AcknowledgeAlert(a.ID, "operator"); err != nil {
					t.Fatal(err)
				}
			}

			// Remove the inside agent while the container still reports.
			m.SyncPackageUpdateAlerts([]u.Resource{guest})
			afterUnlink := m.GetActiveAlerts()
			if len(afterUnlink) != 2 || sent.Load() != 2 || len(resolvedCh) != 0 {
				t.Fatalf("after unlink active=%d sent=%d resolved=%d", len(afterUnlink), sent.Load(), len(resolvedCh))
			}
			for _, a := range afterUnlink {
				if !a.Acknowledged || !strings.HasPrefix(a.ID, agent.ID) {
					t.Fatalf("expected acknowledged agent alert, got %+v", a)
				}
			}

			if suppress {
				guest.Tags = []string{"pulse-no-alerts"}
				m.SyncPackageUpdateAlerts([]u.Resource{guest})
				if len(m.GetActiveAlerts()) != 0 || len(m.GetRecentlyResolved()) != 0 || len(resolvedCh) != 0 {
					t.Fatalf("suppressed container should retire silently: active=%d recent=%d resolved=%d", len(m.GetActiveAlerts()), len(m.GetRecentlyResolved()), len(resolvedCh))
				}
			} else {
				node.CheckedAt = now.Add(time.Minute)
				node.PendingCount, node.Packages = 0, nil
				m.SyncPackageUpdateAlerts([]u.Resource{guest})
				gotResolved := waitForResolvedCallbacks(t, resolvedCh, 2)
				if len(m.GetActiveAlerts()) != 0 || len(m.GetRecentlyResolved()) != 2 || len(gotResolved) != 2 {
					t.Fatalf("expected unlinked recovery: active=%d recent=%d resolved=%d", len(m.GetActiveAlerts()), len(m.GetRecentlyResolved()), len(gotResolved))
				}
			}
			for _, a := range orig {
				if a.AllowsPackageNotification(false, m.NotificationOccurrenceLifecycle) {
					t.Fatalf("closed occurrence %s still passed firing notification gate", a.ID)
				}
			}
		})
	}
}

func TestPackageUpdateLinkedThresholds(t *testing.T) {
	for _, lowerAgent := range []bool{true, false} {
		for _, warm := range []bool{true, false} {
			m := NewManagerWithDataDir(t.TempDir())
			t.Cleanup(m.Stop)
			var sent atomic.Int32
			resolvedCh := make(chan *ResolvedAlert, 4)
			m.SetAlertCallback(func(*Alert) { sent.Add(1) })
			m.SetResolvedAlertCallback(func(r *ResolvedAlert) { resolvedCh <- r })
			cfg := m.GetConfig()
			cfg.Enabled, cfg.ActivationState, cfg.PackageUpdateMinimum, cfg.SecurityUpdateAlerts = true, ActivationActive, 10, true
			m.UpdateConfig(cfg)
			now := time.Now().Add(-time.Hour)
			agent := packageMachine(now, 11)
			agent.Agent.LinkedContainerID = "site:node:200"
			agent.Agent.PackageUpdates.Packages = []u.AgentPackageUpdate{{Name: "openssl", Security: true}}
			node := *agent.Agent.PackageUpdates
			guest := u.Resource{ID: "ct-200", Name: "web", Type: u.ResourceTypeSystemContainer, Status: u.StatusOnline, Proxmox: &u.ProxmoxData{SourceID: agent.Agent.LinkedContainerID, VMID: 200, PackageUpdates: &node}}
			low, high := &node, agent.Agent.PackageUpdates
			if lowerAgent {
				low, high = high, low
			}
			rows := []u.Resource{guest, agent}
			starts := map[string]*Alert{}
			check := func(phase string) {
				t.Helper()
				for range 2 {
					m.SyncPackageUpdateAlerts(rows)
					alerts := m.GetActiveAlerts()
					if len(alerts) != 2 || len(m.GetRecentlyResolved()) != 0 || sent.Load() != 2 || len(resolvedCh) != 0 {
						t.Fatalf("%s lowerAgent=%t warm=%t active=%d resolved=%d sent=%d resolvedCb=%d", phase, lowerAgent, warm, len(alerts), len(m.GetRecentlyResolved()), sent.Load(), len(resolvedCh))
					}
					for _, a := range alerts {
						if prev, ok := starts[a.ID]; ok {
							if !prev.StartTime.Equal(a.StartTime) || !a.Acknowledged {
								t.Fatalf("%s replaced %s", phase, a.ID)
							}
						} else {
							if err := m.AcknowledgeAlert(a.ID, "operator"); err != nil {
								t.Fatal(err)
							}
							starts[a.ID] = a.Clone()
						}
						if !starts[a.ID].AllowsPackageNotification(false, m.NotificationOccurrenceLifecycle) {
							t.Fatalf("%s active occurrence %s blocked notification gate", phase, a.ID)
						}
					}
					if len(starts) != 2 {
						t.Fatalf("%s changed IDs", phase)
					}
					slices.Reverse(rows)
				}
			}
			if warm {
				check("initial")
				low.CheckedAt = now.Add(time.Minute)
				check("low newer")
				high.CheckedAt = now.Add(2 * time.Minute)
				check("high newer")
			}
			low.CheckedAt = now.Add(3 * time.Minute)
			low.PendingCount = 2
			check("below minimum")
			low.Packages = []u.AgentPackageUpdate{{Name: "vim"}}
			check("partial")
			low.PendingCount, low.Packages = 0, nil
			check("one zero")
			high.PendingCount, high.Packages = 0, nil
			high.CheckedAt = now.Add(-time.Minute)
			check("delayed zero")
			high.CheckedAt = now.Add(4 * time.Minute)
			m.SyncPackageUpdateAlerts(rows)
			gotResolved := waitForResolvedCallbacks(t, resolvedCh, 2)
			if len(m.GetActiveAlerts()) != 0 || len(m.GetRecentlyResolved()) != 2 || sent.Load() != 2 || len(gotResolved) != 2 {
				t.Fatalf("expected both recoveries: active=%d recent=%d sent=%d resolvedCb=%d", len(m.GetActiveAlerts()), len(m.GetRecentlyResolved()), sent.Load(), len(gotResolved))
			}
			for _, orig := range starts {
				if orig.AllowsPackageNotification(false, m.NotificationOccurrenceLifecycle) {
					t.Fatalf("resolved occurrence %s still passed firing notification gate", orig.ID)
				}
			}
		}
	}
}

func TestLinkedPackagePolicyDoesNotLendGuestEvidence(t *testing.T) {
	m := NewManagerWithDataDir(t.TempDir())
	t.Cleanup(m.Stop)
	cfg := m.GetConfig()
	cfg.Enabled, cfg.ActivationState, cfg.PackageUpdateMinimum, cfg.SecurityUpdateAlerts = true, ActivationActive, 1, true
	m.UpdateConfig(cfg)
	now := time.Now()
	agent := packageMachine(now, 0)
	agent.Agent.LinkedContainerID = "lab:node:200"
	guest := u.Resource{ID: "ct-200", Name: "web", Type: u.ResourceTypeSystemContainer, Status: u.StatusOnline,
		Tags: []string{"pulse-no-alerts"},
		Proxmox: &u.ProxmoxData{SourceID: agent.Agent.LinkedContainerID, VMID: 200, PackageUpdates: &u.AgentPackageUpdateMeta{
			Manager: "apt", Supported: true, CheckedAt: now, PendingCount: 1, Packages: []u.AgentPackageUpdate{{Name: "openssl", Security: true}},
		}}}
	check := func(want int) {
		t.Helper()
		m.SyncPackageUpdateAlerts([]u.Resource{guest, agent})
		active := m.GetActiveAlerts()
		if len(active) != want || len(m.GetRecentlyResolved()) != 0 {
			t.Fatalf("active=%d want=%d resolved=%d", len(active), want, len(m.GetRecentlyResolved()))
		}
	}
	check(0)
	guest.Tags = nil
	check(2)
	guest.Tags = []string{"pulse-no-alerts"}
	check(0)
	agent.Agent.PackageUpdates.PendingCount = 1
	check(1)
}
