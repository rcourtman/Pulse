package monitoring

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
)

// platformConnectionFixture monitors one TrueNAS and one vCenter connection
// for each saved name, all of them with problems.
type platformConnectionFixture struct {
	*removedConnectionFixture
	tenants     *config.MultiTenantPersistence
	persistence *config.ConfigPersistence
}

func newPlatformConnectionFixture(t *testing.T) *platformConnectionFixture {
	t.Helper()
	for _, feature := range []struct {
		enabled func() bool
		set     func(bool)
	}{{truenas.IsFeatureEnabled, truenas.SetFeatureEnabled}, {vmware.IsFeatureEnabled, vmware.SetFeatureEnabled}} {
		previous := feature.enabled()
		feature.set(true)
		t.Cleanup(func() { feature.set(previous) })
	}
	f := &platformConnectionFixture{removedConnectionFixture: newRemovedConnectionFixture(t)}
	f.tenants = config.NewMultiTenantPersistence(f.dir)
	persistence, err := f.tenants.GetPersistence("default")
	if err != nil {
		t.Fatal(err)
	}
	f.persistence = persistence
	return f
}

// configure saves the connections, as adding and deleting them in Settings does.
func (f *platformConnectionFixture) configure(t *testing.T, names ...string) {
	t.Helper()
	nas := []config.TrueNASInstance{}
	vcenters := []config.VMwareVCenterInstance{}
	for _, name := range names {
		nas = append(nas, config.TrueNASInstance{ID: "nas-" + name, Name: "nas-" + name, Host: "192.0.2.10", APIKey: "key", Enabled: true})
		vcenters = append(vcenters, config.VMwareVCenterInstance{ID: "vc-" + name, Name: "vc-" + name, Host: "192.0.2.20", Username: "user", Password: "pass", Enabled: true})
	}
	if err := f.persistence.SaveTrueNASConfig(nas); err != nil {
		t.Fatal(err)
	}
	if err := f.persistence.SaveVMwareConfig(vcenters); err != nil {
		t.Fatal(err)
	}
}

type platformConnectionMonitor struct {
	*Monitor
	nas     *TrueNASPoller
	vcenter *VMwarePoller
}

func (f *platformConnectionFixture) startPlatforms(t *testing.T) *platformConnectionMonitor {
	t.Helper()
	m := &platformConnectionMonitor{
		Monitor: f.start(t, nil, nil, nil),
		nas:     NewTrueNASPoller(f.tenants, 0, nil),
		vcenter: NewVMwarePoller(f.tenants, 0),
	}
	m.SetResourceStore(unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil)))
	m.SetSupplementalRecordsProviders(map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider{
		unifiedresources.SourceTrueNAS: m.nas,
		unifiedresources.SourceVMware:  m.vcenter,
	})
	return m
}

// observe stands in for one poll of every connection the pollers know about.
func (m *platformConnectionMonitor) observe(t *testing.T) {
	t.Helper()
	m.nas.syncConnections()
	m.vcenter.syncConnections()
	now := time.Now().UTC()
	nas := make(map[string][]unifiedresources.IngestRecord)
	vcenters := make(map[string][]unifiedresources.IngestRecord)
	for id := range m.nas.configsByOrg["default"] {
		provider := truenas.NewLiveProviderForConnection(&truenas.FixtureFetcher{Snapshot: truenas.FixtureSnapshot{
			CollectedAt: now,
			System:      truenas.SystemInfo{Hostname: id, Healthy: true},
			Pools:       []truenas.Pool{{ID: "1", Name: id + "-tank", Status: "DEGRADED", TotalBytes: 1000, UsedBytes: 970, FreeBytes: 30}},
			Apps:        []truenas.App{{ID: id + "-app", Name: id + "-app", State: "STOPPED"}},
		}}, id)
		if err := provider.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		nas[id] = provider.Records()
	}
	for id := range m.vcenter.configsByOrg["default"] {
		vcenters[id] = vmware.NewProvider(vmware.InventorySnapshot{
			ConnectionID: id, ConnectionName: id, VCenterHost: id + ".example", CollectedAt: now,
			VMs: []vmware.InventoryVM{{
				VM: "vm-1", Name: id + "-vm", PowerState: "POWERED_ON", InstanceUUID: id + "-uuid",
				TriggeredAlarms: []vmware.InventoryAlarm{{Alarm: "alarm-1", Name: "Host memory", OverallStatus: "red"}},
			}},
			Datastores: []vmware.InventoryDatastore{{Datastore: "ds-1", Name: id + "-ds", Type: "VMFS", Capacity: 1000, FreeSpace: 30}},
		}).Records()
	}
	m.nas.cachedRecordsByOrg["default"] = nas
	m.vcenter.cachedRecordsByOrg["default"] = vcenters
	m.publish()
}

func (m *platformConnectionMonitor) publish() {
	state, scope := m.currentStateWithScope()
	m.updateResourceStore(state, scope)
}

func (m *platformConnectionMonitor) reportUnreachable(names ...string) {
	for _, name := range names {
		for connectionType, id := range map[alerts.ConnectionType]string{alerts.ConnectionTypeTrueNAS: "nas-" + name, alerts.ConnectionTypeVMware: "vc-" + name} {
			m.alertManager.CheckConnection(alerts.ConnectionSnapshot{
				ID: string(connectionType) + ":" + id, Name: id, Type: connectionType,
				Enabled: true, State: alerts.ConnectionStateUnreachable,
			})
		}
	}
}

func platformAlertNames(name string) []string {
	return []string{"nas-" + name, "nas-" + name + "-app", "nas-" + name + "-tank", "vc-" + name, "vc-" + name + "-ds", "vc-" + name + "-vm"}
}

// withoutAlarm leaves out the VMs. vCenter evaluates their alarms itself, so
// one missing from an inventory has ended. That does not hold right after a
// restart, when the inventory has not been read yet.
func withoutAlarm(names []string) []string {
	return slices.DeleteFunc(names, func(name string) bool { return strings.HasSuffix(name, "-vm") })
}

func (m *platformConnectionMonitor) assertAlertNames(t *testing.T, when string, want ...string) {
	t.Helper()
	names := make(map[string]struct{})
	for _, alert := range m.alertManager.GetActiveAlerts() {
		names[alert.ResourceName] = struct{}{}
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(names)); !slices.Equal(got, want) {
		t.Fatalf("%s: alerts are about %v, want %v", when, got, want)
	}
}

func (f *platformConnectionFixture) startWithProblems(t *testing.T) *platformConnectionMonitor {
	t.Helper()
	f.configure(t, "kept", "gone")
	m := f.startPlatforms(t)
	alertConfig := m.alertManager.GetConfig()
	alertConfig.MetricTimeThresholds = map[string]map[string]int{"all": {"usage": 0}}
	m.alertManager.UpdateConfig(alertConfig)
	for range 3 {
		m.observe(t)
		m.reportUnreachable("kept", "gone")
	}
	m.assertAlertNames(t, "before", slices.Concat(platformAlertNames("kept"), platformAlertNames("gone"))...)
	return m
}

// Nothing reads a deleted TrueNAS or vCenter connection again, so its alerts
// must end when it is deleted, with a recovery for whoever was told.
func TestDeletedPlatformConnectionResolvesItsAlerts(t *testing.T) {
	f := newPlatformConnectionFixture(t)
	m := f.startWithProblems(t)
	before := m.alertManager.GetActiveAlerts()
	resolved := make(chan string, len(before))
	m.alertManager.SetResolvedAlertCallback(func(alert *alerts.ResolvedAlert) {
		if alert.Resolution == nil || alert.Resolution.Reason != alerts.AlertResolutionNoLongerMonitored {
			t.Errorf("%s ended as a recovery, resolution %+v", alert.ResourceName, alert.Resolution)
		}
		resolved <- alert.ID
	})

	f.configure(t, "kept")
	m.observe(t)
	m.assertAlertNames(t, "after deleting", platformAlertNames("kept")...)
	recovered := make(map[string]bool)
	for _, alert := range before {
		if !slices.Contains(platformAlertNames("gone"), alert.ResourceName) {
			continue
		}
		select {
		case id := <-resolved:
			recovered[id] = true
		case <-time.After(10 * time.Second):
			t.Fatalf("recoveries sent for %v only", recovered)
		}
	}
	for _, alert := range before {
		if want := slices.Contains(platformAlertNames("gone"), alert.ResourceName); recovered[alert.ID] != want {
			t.Errorf("recovery sent for %s = %v, want %v", alert.ResourceName, !want, want)
		}
	}

	f.configure(t)
	m.observe(t)
	m.assertAlertNames(t, "after deleting the last ones")
}

// A connection deleted just before Pulse stops never saw its alerts close, and
// a restart restores them before any poll has run.
func TestPlatformConnectionDeletedBeforeRestartResolvesItsAlerts(t *testing.T) {
	f := newPlatformConnectionFixture(t)
	f.startWithProblems(t).Stop()

	f.configure(t, "kept")
	m := f.startPlatforms(t)
	m.publish()
	m.assertAlertNames(t, "after the restart", platformAlertNames("kept")...)
}

// A resource missing from a poll, or a connection list that cannot be read, is
// not evidence that a connection was deleted.
func TestUnreadPlatformConnectionsCloseNoAlerts(t *testing.T) {
	f := newPlatformConnectionFixture(t)
	m := f.startWithProblems(t)
	want := withoutAlarm(slices.Concat(platformAlertNames("kept"), platformAlertNames("gone")))

	clear(m.nas.cachedRecordsByOrg["default"])
	clear(m.vcenter.cachedRecordsByOrg["default"])
	m.publish()
	m.assertAlertNames(t, "after an empty poll", want...)

	for _, name := range []string{"truenas.enc", "vmware.enc"} {
		if _, err := os.Stat(filepath.Join(f.dir, name)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.dir, name), []byte("not a connection list"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m.nas.syncConnections()
	m.vcenter.syncConnections()
	m.publish()
	m.assertAlertNames(t, "with unreadable connection lists", want...)
}

// Alerts saved by an older version do not name their connection. They can only
// be closed when the platform has no connection left.
func TestAlertsWithoutConnectionResolveWithTheLastPlatformConnection(t *testing.T) {
	f := newPlatformConnectionFixture(t)
	m := f.startWithProblems(t)
	unnamed := make(map[string]string)
	for _, alert := range m.alertManager.GetActiveAlerts() {
		unnamed[alert.ResourceID] = ""
	}
	m.alertManager.RecordAlertConnections(unnamed)
	m.Stop()

	f.configure(t, "kept")
	m = f.startPlatforms(t)
	m.publish()
	want := slices.DeleteFunc(slices.Concat(platformAlertNames("kept"), platformAlertNames("gone")),
		func(name string) bool { return name == "nas-gone" || name == "vc-gone" })
	m.assertAlertNames(t, "with a connection left", want...)

	f.configure(t)
	m.publish()
	m.assertAlertNames(t, "with no connection left")
}

// A connection deleted while its last inventory is still being published must
// not make its alerts forget where they came from.
func TestPlatformConnectionDeletedDuringARefreshResolvesItsAlerts(t *testing.T) {
	f := newPlatformConnectionFixture(t)
	m := f.startWithProblems(t)
	nas, vcenters := maps.Clone(m.nas.cachedRecordsByOrg["default"]), maps.Clone(m.vcenter.cachedRecordsByOrg["default"])

	f.configure(t, "kept")
	m.nas.syncConnections()
	m.vcenter.syncConnections()
	m.nas.cachedRecordsByOrg["default"], m.vcenter.cachedRecordsByOrg["default"] = nas, vcenters
	m.publish()

	m.observe(t)
	m.assertAlertNames(t, "after the refresh", platformAlertNames("kept")...)
}

// A deleted or paused availability check never runs again. Its alert closes at
// once, also when the monitor has just been rebuilt, and not as a recovery.
func TestRemovedAvailabilityCheckClosesItsAlerts(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(*config.AvailabilityTarget) bool
		rebuilt bool
		closes  bool
	}{
		"deleted":               {func(*config.AvailabilityTarget) bool { return false }, false, true},
		"deleted after restart": {func(*config.AvailabilityTarget) bool { return false }, true, true},
		"paused":                {func(target *config.AvailabilityTarget) bool { target.Enabled = false; return true }, false, true},
		"kept after restart":    {func(*config.AvailabilityTarget) bool { return true }, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPlatformConnectionFixture(t)
			save := func(targets ...config.AvailabilityTarget) {
				t.Helper()
				if err := f.persistence.SaveAvailabilityTargets(targets); err != nil {
					t.Fatal(err)
				}
			}
			target := config.NewAvailabilityTarget()
			target.ID, target.Name, target.Address, target.Protocol, target.Enabled = "printer", "printer", "192.0.2.30", config.AvailabilityProbeICMP, true
			save(target)
			m := f.startPlatforms(t)
			failing := []unifiedresources.Resource{{
				ID: "network-endpoint:printer", Type: unifiedresources.ResourceTypeNetworkEndpoint, Name: "printer",
				Sources:      []unifiedresources.DataSource{unifiedresources.SourceAvailability},
				Availability: &unifiedresources.AvailabilityData{TargetID: "printer", Enabled: true, ConsecutiveFailures: 3},
				Incidents: []unifiedresources.ResourceIncident{{
					Provider: "availability", NativeID: "printer", Code: "availability_unreachable", Severity: storagehealth.RiskCritical,
					Source: "availability", Summary: "printer is unreachable", StartedAt: time.Now().Add(-time.Hour),
				}},
			}}
			m.alertManager.SyncUnifiedResourceIncidents(failing)
			m.assertAlertNames(t, "before", "printer")
			if tc.rebuilt {
				m.Stop()
				m = f.startPlatforms(t)
			}
			ended := make(chan *alerts.AlertResolution, 1)
			m.alertManager.SetResolvedAlertCallback(func(alert *alerts.ResolvedAlert) { ended <- alert.Resolution.Clone() })
			if tc.change(&target) {
				save(target)
			} else {
				save()
			}
			if tc.closes {
				// Resources read before the deletion still hold the check.
				m.resolveRemovedAvailabilityAlerts(failing, m.mockModeFence.begin())
				m.assertAlertNames(t, "while the check is still listed", "printer")
			}
			m.publish()
			if !tc.closes {
				m.assertAlertNames(t, "after", "printer")
				return
			}
			m.assertAlertNames(t, "after")
			select {
			case resolution := <-ended:
				if resolution == nil || resolution.Reason != alerts.AlertResolutionNoLongerMonitored {
					t.Fatalf("ended as a recovery, resolution %+v", resolution)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("whoever heard about the alert was not told that it closed")
			}
		})
	}
}

// A list of availability checks that cannot be read deletes none of them.
func TestUnreadAvailabilityChecksCloseNoAlerts(t *testing.T) {
	f := newPlatformConnectionFixture(t)
	target := config.NewAvailabilityTarget()
	target.ID, target.Name, target.Address, target.Protocol, target.Enabled = "printer", "printer", "192.0.2.30", config.AvailabilityProbeICMP, true
	if err := f.persistence.SaveAvailabilityTargets([]config.AvailabilityTarget{target}); err != nil {
		t.Fatal(err)
	}
	m := f.startPlatforms(t)
	m.alertManager.SyncUnifiedResourceIncidents([]unifiedresources.Resource{{
		ID: "network-endpoint:printer", Type: unifiedresources.ResourceTypeNetworkEndpoint, Name: "printer",
		Availability: &unifiedresources.AvailabilityData{TargetID: "printer", Enabled: true, ConsecutiveFailures: 3},
		Incidents: []unifiedresources.ResourceIncident{{
			Provider: "availability", NativeID: "printer", Code: "availability_unreachable", Severity: storagehealth.RiskCritical, Summary: "printer is unreachable",
		}},
	}})
	files, err := filepath.Glob(filepath.Join(f.dir, "availability*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("availability files = %v, %v", files, err)
	}
	if err := os.WriteFile(files[0], []byte("not a list of checks"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.resolveRemovedAvailabilityAlerts(nil, m.mockModeFence.begin())
	m.assertAlertNames(t, "with an unreadable list", "printer")
}

// The connection of a new alert is stored in the same refresh that raised it, so
// deleting the connection right afterwards still closes the alert.
func TestConnectionDeletedRightAfterItsAlertResolvesIt(t *testing.T) {
	f := newPlatformConnectionFixture(t)
	f.configure(t, "kept", "gone")
	m := f.startPlatforms(t)
	for len(m.alertManager.GetActiveAlerts()) == 0 {
		m.observe(t)
	}
	for _, alert := range m.alertManager.GetActiveAlerts() {
		if alert.Connection == "" {
			t.Errorf("%s does not name its connection", alert.ResourceName)
		}
	}
}
