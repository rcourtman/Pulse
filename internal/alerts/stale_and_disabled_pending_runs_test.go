package alerts

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/diskinventory"
)

func float64Ptr(v float64) *float64 {
	return &v
}

func TestUnifiedResourceStaleTelemetryInterruptsPendingAndPreservesFiring(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		source    unifiedresources.DataSource
		metric    string
		buildHigh func(sourceStatus map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource
		buildLow  func(sourceStatus map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource
		configure func(*Manager)
	}{
		{
			name:   "TrueNAS system CPU",
			source: unifiedresources.SourceTrueNAS,
			metric: "cpu",
			buildHigh: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "agent:truenas-stale-1",
					Type:         unifiedresources.ResourceTypeAgent,
					Name:         "truenas-stale-1",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
					SourceStatus: ss,
					TrueNAS:      &unifiedresources.TrueNASData{Hostname: "truenas-stale-1"},
					Metrics:      &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 95}},
				}
			},
			buildLow: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "agent:truenas-stale-1",
					Type:         unifiedresources.ResourceTypeAgent,
					Name:         "truenas-stale-1",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
					SourceStatus: ss,
					TrueNAS:      &unifiedresources.TrueNASData{Hostname: "truenas-stale-1"},
					Metrics:      &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 20}},
				}
			},
			configure: func(m *Manager) {
				m.config.TrueNASDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
			},
		},
		{
			name:   "TrueNAS pool usage",
			source: unifiedresources.SourceTrueNAS,
			metric: "usage",
			buildHigh: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "storage:truenas-stale-1/pool:tank",
					Type:         unifiedresources.ResourceTypeStorage,
					Name:         "tank",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
					SourceStatus: ss,
					Storage:      &unifiedresources.StorageMeta{Platform: string(unifiedresources.SourceTrueNAS), Topology: "pool"},
					Metrics:      &unifiedresources.ResourceMetrics{Disk: &unifiedresources.MetricValue{Percent: 92}},
				}
			},
			buildLow: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "storage:truenas-stale-1/pool:tank",
					Type:         unifiedresources.ResourceTypeStorage,
					Name:         "tank",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
					SourceStatus: ss,
					Storage:      &unifiedresources.StorageMeta{Platform: string(unifiedresources.SourceTrueNAS), Topology: "pool"},
					Metrics:      &unifiedresources.ResourceMetrics{Disk: &unifiedresources.MetricValue{Percent: 40}},
				}
			},
			configure: func(m *Manager) {
				m.config.TrueNASDefaults = ThresholdConfig{Usage: &HysteresisThreshold{Trigger: 85, Clear: 75}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"usage": 120}}
			},
		},
		{
			name:   "TrueNAS disk temperature",
			source: unifiedresources.SourceTrueNAS,
			metric: "temperature",
			buildHigh: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "physical-disk:truenas-stale-1/ada0",
					Type:         unifiedresources.ResourceTypePhysicalDisk,
					Name:         "ada0",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
					SourceStatus: ss,
					PhysicalDisk: &unifiedresources.PhysicalDiskMeta{
						DiskType:    "sata",
						Temperature: 62,
						Collection:  &diskinventory.CollectionStatus{Temperature: diskinventory.Available("truenas")},
					},
				}
			},
			buildLow: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "physical-disk:truenas-stale-1/ada0",
					Type:         unifiedresources.ResourceTypePhysicalDisk,
					Name:         "ada0",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
					SourceStatus: ss,
					PhysicalDisk: &unifiedresources.PhysicalDiskMeta{
						DiskType:    "sata",
						Temperature: 35,
						Collection:  &diskinventory.CollectionStatus{Temperature: diskinventory.Available("truenas")},
					},
				}
			},
			configure: func(m *Manager) {
				m.config.TrueNASDiskDefaults = ThresholdConfig{Temperature: &HysteresisThreshold{Trigger: 55, Clear: 48}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"temperature": 120}}
			},
		},
		{
			name:   "VMware host CPU",
			source: unifiedresources.SourceVMware,
			metric: "cpu",
			buildHigh: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "vmware:vc-stale:host:host-1",
					Type:         unifiedresources.ResourceTypeAgent,
					Name:         "esxi-01",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceVMware},
					SourceStatus: ss,
					VMware:       &unifiedresources.VMwareData{ConnectionName: "Lab vCenter", EntityType: "host"},
					Metrics:      &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 93}},
				}
			},
			buildLow: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "vmware:vc-stale:host:host-1",
					Type:         unifiedresources.ResourceTypeAgent,
					Name:         "esxi-01",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceVMware},
					SourceStatus: ss,
					VMware:       &unifiedresources.VMwareData{ConnectionName: "Lab vCenter", EntityType: "host"},
					Metrics:      &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 25}},
				}
			},
			configure: func(m *Manager) {
				m.config.VMwareDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
			},
		},
		{
			name:   "VMware datastore usage",
			source: unifiedresources.SourceVMware,
			metric: "usage",
			buildHigh: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "vmware:vc-stale:datastore:ds-1",
					Type:         unifiedresources.ResourceTypeStorage,
					Name:         "nvme-ds",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceVMware},
					SourceStatus: ss,
					Storage:      &unifiedresources.StorageMeta{Platform: "vmware-vsphere", Topology: "datastore"},
					VMware:       &unifiedresources.VMwareData{ConnectionName: "Lab vCenter", EntityType: "datastore"},
					Metrics:      &unifiedresources.ResourceMetrics{Disk: &unifiedresources.MetricValue{Percent: 94}},
				}
			},
			buildLow: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "vmware:vc-stale:datastore:ds-1",
					Type:         unifiedresources.ResourceTypeStorage,
					Name:         "nvme-ds",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceVMware},
					SourceStatus: ss,
					Storage:      &unifiedresources.StorageMeta{Platform: "vmware-vsphere", Topology: "datastore"},
					VMware:       &unifiedresources.VMwareData{ConnectionName: "Lab vCenter", EntityType: "datastore"},
					Metrics:      &unifiedresources.ResourceMetrics{Disk: &unifiedresources.MetricValue{Percent: 30}},
				}
			},
			configure: func(m *Manager) {
				m.config.VMwareDefaults = ThresholdConfig{Usage: &HysteresisThreshold{Trigger: 85, Clear: 75}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"usage": 120}}
			},
		},
		{
			name:   "Kubernetes node memory",
			source: unifiedresources.SourceK8s,
			metric: "memory",
			buildHigh: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "k8s:prod/node:worker-stale",
					Type:         unifiedresources.ResourceTypeK8sNode,
					Name:         "worker-stale",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceK8s},
					SourceStatus: ss,
					Kubernetes:   &unifiedresources.K8sData{ClusterName: "prod", NodeName: "worker-stale"},
					Metrics:      &unifiedresources.ResourceMetrics{Memory: &unifiedresources.MetricValue{Percent: 88}},
				}
			},
			buildLow: func(ss map[unifiedresources.DataSource]unifiedresources.SourceStatus) unifiedresources.Resource {
				return unifiedresources.Resource{
					ID:           "k8s:prod/node:worker-stale",
					Type:         unifiedresources.ResourceTypeK8sNode,
					Name:         "worker-stale",
					Status:       unifiedresources.StatusOnline,
					Sources:      []unifiedresources.DataSource{unifiedresources.SourceK8s},
					SourceStatus: ss,
					Kubernetes:   &unifiedresources.K8sData{ClusterName: "prod", NodeName: "worker-stale"},
					Metrics:      &unifiedresources.ResourceMetrics{Memory: &unifiedresources.MetricValue{Percent: 30}},
				}
			},
			configure: func(m *Manager) {
				m.config.KubernetesDefaults = ThresholdConfig{Memory: &HysteresisThreshold{Trigger: 85, Clear: 75}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"memory": 120}}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, clock := newMetricStatusTestManager(t)
			m.mu.Lock()
			tc.configure(m)
			m.mu.Unlock()

			freshWithStaleAvail := map[unifiedresources.DataSource]unifiedresources.SourceStatus{
				tc.source:                           {Status: "online", LastSeen: now},
				unifiedresources.SourceAvailability: {Status: "stale", LastSeen: now.Add(-time.Hour)},
			}
			staleWithFreshAvail := map[unifiedresources.DataSource]unifiedresources.SourceStatus{
				tc.source:                           {Status: "stale", LastSeen: now.Add(-10 * time.Minute)},
				unifiedresources.SourceAvailability: {Status: "online", LastSeen: now},
			}

			res := tc.buildHigh(freshWithStaleAvail)
			alertID := canonicalMetricStateID(res.ID, tc.metric)

			// Start a pending sustained-for run while the owning source is fresh
			// (stale availability checks must not block metric evaluation).
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{res})
			assertAlertMissing(t, m, alertID)

			// Owning source goes stale (even while an availability check stays online):
			// retained high metric must interrupt the pending run and never fire.
			clock.advance(5 * time.Minute)
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.buildHigh(staleWithFreshAvail)})
			assertAlertMissing(t, m, alertID)

			// Fresh telemetry resumes: must require a full 120s window.
			clock.advance(10 * time.Second)
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.buildHigh(freshWithStaleAvail)})
			assertAlertMissing(t, m, alertID)

			clock.advance(119 * time.Second)
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.buildHigh(freshWithStaleAvail)})
			assertAlertMissing(t, m, alertID)

			clock.advance(time.Second)
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.buildHigh(freshWithStaleAvail)})
			testRequireActiveAlert(t, m, alertID)

			// Once firing, stale telemetry carrying a below-clear value must
			// preserve the firing alert rather than falsely resolving it.
			clock.advance(10 * time.Minute)
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.buildLow(staleWithFreshAvail)})
			testRequireActiveAlert(t, m, alertID)

			// Fresh below-clear telemetry resolves the firing alert (honoring
			// recovery stability delay for memory/temperature metrics).
			clock.advance(10 * time.Second)
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.buildLow(freshWithStaleAvail)})
			clock.advance(120 * time.Second)
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.buildLow(freshWithStaleAvail)})
			assertAlertMissing(t, m, alertID)
		})
	}
}

func TestUnifiedResourceNonRunningAndOfflineStatuses(t *testing.T) {
	t.Parallel()

	t.Run("non-running VMware VM clears active metric alerts and drops pending runs", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		m.mu.Lock()
		m.config.VMwareDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
		m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
		m.mu.Unlock()

		mkVM := func(status unifiedresources.ResourceStatus, cpu float64) unifiedresources.Resource {
			return unifiedresources.Resource{
				ID:      "vmware:vc-1:vm:vm-stop",
				Type:    unifiedresources.ResourceTypeVM,
				Name:    "app-vm",
				Status:  status,
				Sources: []unifiedresources.DataSource{unifiedresources.SourceVMware},
				VMware:  &unifiedresources.VMwareData{ConnectionName: "Lab vCenter", EntityType: "vm"},
				Metrics: &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: cpu}},
			}
		}
		cpuID := canonicalMetricStateID("vmware:vc-1:vm:vm-stop", "cpu")

		// Start pending run while online.
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkVM(unifiedresources.StatusOnline, 95)})
		assertAlertMissing(t, m, cpuID)

		// VM powers off while still carrying retained 95% CPU: must drop pending run and never fire.
		clock.advance(5 * time.Minute)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkVM(unifiedresources.StatusOffline, 95)})
		assertAlertMissing(t, m, cpuID)

		// Powers back on: needs full 120s window to fire.
		clock.advance(10 * time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkVM(unifiedresources.StatusOnline, 95)})
		clock.advance(119 * time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkVM(unifiedresources.StatusOnline, 95)})
		assertAlertMissing(t, m, cpuID)
		clock.advance(time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkVM(unifiedresources.StatusOnline, 95)})
		testRequireActiveAlert(t, m, cpuID)

		// Powering off clears the active metric alert on the stopped VM.
		clock.advance(10 * time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkVM(unifiedresources.StatusOffline, 95)})
		assertAlertMissing(t, m, cpuID)
	})

	t.Run("offline TrueNAS pool interrupts pending usage run and preserves firing alert", func(t *testing.T) {
		t.Parallel()
		m, clock := newMetricStatusTestManager(t)
		m.mu.Lock()
		m.config.TrueNASDefaults = ThresholdConfig{Usage: &HysteresisThreshold{Trigger: 85, Clear: 75}}
		m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"usage": 120}}
		m.mu.Unlock()

		mkPool := func(status unifiedresources.ResourceStatus, usage float64) unifiedresources.Resource {
			return unifiedresources.Resource{
				ID:      "storage:truenas-1/pool:archive",
				Type:    unifiedresources.ResourceTypeStorage,
				Name:    "archive",
				Status:  status,
				Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
				Storage: &unifiedresources.StorageMeta{Platform: string(unifiedresources.SourceTrueNAS), Topology: "pool"},
				Metrics: &unifiedresources.ResourceMetrics{Disk: &unifiedresources.MetricValue{Percent: usage}},
			}
		}
		usageID := canonicalMetricStateID("storage:truenas-1/pool:archive", "usage")

		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkPool(unifiedresources.StatusOnline, 92)})
		clock.advance(5 * time.Minute)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkPool(unifiedresources.StatusOffline, 92)})
		assertAlertMissing(t, m, usageID)

		// Degraded (StatusWarning) pool is still live and must evaluate normally.
		clock.advance(10 * time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkPool(unifiedresources.StatusWarning, 92)})
		clock.advance(119 * time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkPool(unifiedresources.StatusWarning, 92)})
		assertAlertMissing(t, m, usageID)
		clock.advance(time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkPool(unifiedresources.StatusWarning, 92)})
		testRequireActiveAlert(t, m, usageID)

		// Going offline preserves the firing usage alert.
		clock.advance(10 * time.Second)
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{mkPool(unifiedresources.StatusOffline, 20)})
		testRequireActiveAlert(t, m, usageID)
	})

	t.Run("failing TrueNAS disk with live temperature still alerts while offline", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		m.mu.Lock()
		m.config.TrueNASDiskDefaults = ThresholdConfig{Temperature: &HysteresisThreshold{Trigger: 55, Clear: 48}}
		m.config.TimeThresholds = map[string]int{}
		m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"temperature": 0}}
		m.mu.Unlock()

		disk := unifiedresources.Resource{
			ID:      "physical-disk:truenas-1/da0",
			Type:    unifiedresources.ResourceTypePhysicalDisk,
			Name:    "da0",
			Status:  unifiedresources.StatusOffline,
			Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
			SourceStatus: map[unifiedresources.DataSource]unifiedresources.SourceStatus{
				unifiedresources.SourceTrueNAS: {Status: "online", LastSeen: time.Now().UTC()},
			},
			PhysicalDisk: &unifiedresources.PhysicalDiskMeta{
				DiskType:    "sata",
				Temperature: 64,
				Collection:  &diskinventory.CollectionStatus{Temperature: diskinventory.Available("truenas")},
			},
		}
		m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{disk})
		testRequireActiveAlert(t, m, canonicalMetricStateID(disk.ID, "temperature"))
	})
}

func TestUnifiedResourceDisabledPoliciesClearActiveAndForgetPending(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name        string
		resource    unifiedresources.Resource
		metric      string
		configure   func(*Manager)
		disable     func(*Manager, string)
		reenable    func(*Manager, string)
		clearsAlert bool
	}{
		{
			name: "DisableAllTrueNAS",
			resource: unifiedresources.Resource{
				ID:          "agent:truenas-disable",
				Type:        unifiedresources.ResourceTypeAgent,
				Name:        "truenas-disable",
				Status:      unifiedresources.StatusOnline,
				Sources:     []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
				TrueNAS:     &unifiedresources.TrueNASData{Hostname: "truenas-disable"},
				Temperature: float64Ptr(80),
			},
			metric: "temperature",
			configure: func(m *Manager) {
				m.config.TrueNASDefaults = ThresholdConfig{Temperature: &HysteresisThreshold{Trigger: 75, Clear: 65}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"temperature": 120}}
			},
			disable:     func(m *Manager, _ string) { m.config.DisableAllTrueNAS = true },
			reenable:    func(m *Manager, _ string) { m.config.DisableAllTrueNAS = false },
			clearsAlert: true,
		},
		{
			name: "DisableAllVMware",
			resource: unifiedresources.Resource{
				ID:      "vmware:vc-disable:host:host-2",
				Type:    unifiedresources.ResourceTypeAgent,
				Name:    "esxi-disable",
				Status:  unifiedresources.StatusOnline,
				Sources: []unifiedresources.DataSource{unifiedresources.SourceVMware},
				VMware:  &unifiedresources.VMwareData{ConnectionName: "VC", EntityType: "host"},
				Metrics: &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 95}},
			},
			metric: "cpu",
			configure: func(m *Manager) {
				m.config.VMwareDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
			},
			disable:     func(m *Manager, _ string) { m.config.DisableAllVMware = true },
			reenable:    func(m *Manager, _ string) { m.config.DisableAllVMware = false },
			clearsAlert: true,
		},
		{
			name: "DisableAllKubernetes",
			resource: unifiedresources.Resource{
				ID:         "k8s:prod/node:worker-disable",
				Type:       unifiedresources.ResourceTypeK8sNode,
				Name:       "worker-disable",
				Status:     unifiedresources.StatusOnline,
				Sources:    []unifiedresources.DataSource{unifiedresources.SourceK8s},
				Kubernetes: &unifiedresources.K8sData{ClusterName: "prod", NodeName: "worker-disable"},
				Metrics:    &unifiedresources.ResourceMetrics{Memory: &unifiedresources.MetricValue{Percent: 85}},
			},
			metric: "memory",
			configure: func(m *Manager) {
				m.config.KubernetesDefaults = ThresholdConfig{Memory: &HysteresisThreshold{Trigger: 80, Clear: 70}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"memory": 120}}
			},
			disable:     func(m *Manager, _ string) { m.config.DisableAllKubernetes = true },
			reenable:    func(m *Manager, _ string) { m.config.DisableAllKubernetes = false },
			clearsAlert: true,
		},
		{
			name: "per-resource Disabled override",
			resource: unifiedresources.Resource{
				ID:      "vmware:vc-override:vm:vm-9",
				Type:    unifiedresources.ResourceTypeVM,
				Name:    "vm-override",
				Status:  unifiedresources.StatusOnline,
				Sources: []unifiedresources.DataSource{unifiedresources.SourceVMware},
				VMware:  &unifiedresources.VMwareData{ConnectionName: "VC", EntityType: "vm"},
				Metrics: &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 95}},
			},
			metric: "cpu",
			configure: func(m *Manager) {
				m.config.VMwareDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
			},
			disable:     func(m *Manager, id string) { m.config.Overrides[id] = ThresholdConfig{Disabled: true} },
			reenable:    func(m *Manager, id string) { delete(m.config.Overrides, id) },
			clearsAlert: true,
		},
		{
			name: "global Enabled false forgets pending runs",
			resource: unifiedresources.Resource{
				ID:      "agent:truenas-global-off",
				Type:    unifiedresources.ResourceTypeAgent,
				Name:    "truenas-global-off",
				Status:  unifiedresources.StatusOnline,
				Sources: []unifiedresources.DataSource{unifiedresources.SourceTrueNAS},
				TrueNAS: &unifiedresources.TrueNASData{Hostname: "truenas-global-off"},
				Metrics: &unifiedresources.ResourceMetrics{CPU: &unifiedresources.MetricValue{Percent: 95}},
			},
			metric: "cpu",
			configure: func(m *Manager) {
				m.config.TrueNASDefaults = ThresholdConfig{CPU: &HysteresisThreshold{Trigger: 80, Clear: 70}}
				m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120}}
			},
			disable:     func(m *Manager, _ string) { m.config.Enabled = false },
			reenable:    func(m *Manager, _ string) { m.config.Enabled = true },
			clearsAlert: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, clock := newMetricStatusTestManager(t)
			m.mu.Lock()
			tc.configure(m)
			m.mu.Unlock()

			alertID := canonicalMetricStateID(tc.resource.ID, tc.metric)
			specID := canonicalMetricSpecID(tc.resource.ID, tc.metric)

			// Start pending run.
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.resource})
			assertAlertMissing(t, m, alertID)

			// Disable alerts: pending run must be forgotten across all mirror states.
			clock.advance(5 * time.Minute)
			m.mu.Lock()
			tc.disable(m, tc.resource.ID)
			m.mu.Unlock()
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.resource})

			m.mu.RLock()
			for _, state := range m.mirrorStatesNoLock() {
				if _, ok := state.Incident(tc.resource.ID, specID); ok {
					m.mu.RUnlock()
					t.Fatal("expected pending unified metric run to be forgotten across all mirror states")
				}
			}
			m.mu.RUnlock()

			// Re-enable: must require a fresh 120s run.
			m.mu.Lock()
			tc.reenable(m, tc.resource.ID)
			m.mu.Unlock()
			clock.advance(10 * time.Second)
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.resource})
			assertAlertMissing(t, m, alertID)

			clock.advance(119 * time.Second)
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.resource})
			assertAlertMissing(t, m, alertID)

			clock.advance(time.Second)
			m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.resource})
			testRequireActiveAlert(t, m, alertID)

			if tc.clearsAlert {
				m.mu.Lock()
				tc.disable(m, tc.resource.ID)
				m.mu.Unlock()
				m.CheckUnifiedResourceMetrics([]unifiedresources.Resource{tc.resource})
				assertAlertMissing(t, m, alertID)
			}
		})
	}
}

func TestCheckStorageDisabledPoliciesForgetPendingUsageAndOfflineRuns(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		disable  func(*Manager, string)
		reenable func(*Manager, string)
	}{
		{
			name:     "global DisableAllStorage",
			disable:  func(m *Manager, _ string) { m.config.DisableAllStorage = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllStorage = false },
		},
		{
			name:     "per-storage Disabled",
			disable:  func(m *Manager, id string) { m.config.Overrides[id] = ThresholdConfig{Disabled: true} },
			reenable: func(m *Manager, id string) { delete(m.config.Overrides, id) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, clock := newMetricStatusTestManager(t)
			const storageID = "homelab:pve1:local-zfs"
			m.mu.Lock()
			m.config.StorageDefault = HysteresisThreshold{Trigger: 85, Clear: 75}
			m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"usage": 120}}
			m.mu.Unlock()

			high := models.Storage{
				ID: storageID, Name: "local-zfs", Node: "pve1", Instance: "homelab",
				Status: "available", Total: 1000, Used: 920, Free: 80, Usage: 92,
			}
			usageID := canonicalMetricStateID(storageID, "usage")

			m.CheckStorage(high)
			assertAlertMissing(t, m, usageID)

			clock.advance(5 * time.Minute)
			m.mu.Lock()
			tc.disable(m, storageID)
			m.mu.Unlock()
			m.CheckStorage(high)

			m.mu.RLock()
			for _, state := range m.mirrorStatesNoLock() {
				if _, ok := state.Incident(storageID, canonicalMetricSpecID(storageID, "usage")); ok {
					m.mu.RUnlock()
					t.Fatal("expected pending storage usage run to be forgotten across all mirror states")
				}
			}
			m.mu.RUnlock()

			m.mu.Lock()
			tc.reenable(m, storageID)
			m.mu.Unlock()
			clock.advance(10 * time.Second)
			m.CheckStorage(high)
			assertAlertMissing(t, m, usageID)

			clock.advance(119 * time.Second)
			m.CheckStorage(high)
			assertAlertMissing(t, m, usageID)

			clock.advance(time.Second)
			m.CheckStorage(high)
			testRequireActiveAlert(t, m, usageID)
		})
	}

	t.Run("DisableConnectivity forgets pending offline confirmations across mirror states", func(t *testing.T) {
		t.Parallel()
		m := newTestManager(t)
		const storageID = "homelab:pve1:nas-nfs"
		offline := models.Storage{
			ID: storageID, Name: "nas-nfs", Node: "pve1", Instance: "homelab",
			Status: "offline",
		}
		connStateID := canonicalConnectivityStateID(storageID)
		connSpecID := canonicalConnectivitySpecID(storageID)

		// Accumulate 1/2 offline confirmation.
		m.CheckStorage(offline)
		assertAlertMissing(t, m, connStateID)

		// Disable connectivity alerts: must forget across all mirror states.
		m.mu.Lock()
		m.config.Overrides[storageID] = ThresholdConfig{DisableConnectivity: true}
		m.mu.Unlock()
		m.CheckStorage(offline)

		m.mu.RLock()
		for _, state := range m.mirrorStatesNoLock() {
			if _, ok := state.Incident(storageID, connSpecID); ok {
				m.mu.RUnlock()
				t.Fatal("expected pending storage connectivity confirmation to be forgotten across all mirror states")
			}
		}
		m.mu.RUnlock()

		// Re-enable: needs 2 fresh confirmations.
		m.mu.Lock()
		delete(m.config.Overrides, storageID)
		m.mu.Unlock()
		m.CheckStorage(offline)
		assertAlertMissing(t, m, connStateID)
		m.CheckStorage(offline)
		testRequireActiveAlert(t, m, connStateID)
	})
}

func TestCheckDockerContainerStoppedDisabledMutedAndNilThresholdForgetPendingRuns(t *testing.T) {
	t.Parallel()

	mkHost := func(state string, name string, cpu float64) models.DockerHost {
		return models.DockerHost{
			ID:          "docker-host-1",
			Hostname:    "dock1",
			DisplayName: "dock1",
			CPUs:        1,
			Containers: []models.DockerContainer{
				{
					ID:                  "cid-1234567890ab",
					Name:                name,
					State:               state,
					Status:              state,
					CPUPercent:          cpu,
					MemoryPercent:       92,
					RootFilesystemBytes: 1000,
					WritableLayerBytes:  920,
				},
			},
		}
	}

	for _, tc := range []struct {
		name     string
		apply    func(*Manager, string) models.DockerHost
		restore  func(*Manager, string) models.DockerHost
		metric   string
		expected string
	}{
		{
			name: "container stops",
			apply: func(_ *Manager, _ string) models.DockerHost {
				return mkHost("exited", "api", 0)
			},
			restore: func(_ *Manager, _ string) models.DockerHost {
				return mkHost("running", "api", 95)
			},
			metric: "cpu",
		},
		{
			name: "per-container Disabled override",
			apply: func(m *Manager, resourceID string) models.DockerHost {
				m.config.Overrides[resourceID] = ThresholdConfig{Disabled: true}
				return mkHost("running", "api", 95)
			},
			restore: func(m *Manager, resourceID string) models.DockerHost {
				delete(m.config.Overrides, resourceID)
				return mkHost("running", "api", 95)
			},
			metric: "cpu",
		},
		{
			name: "DisableAllDockerHosts",
			apply: func(m *Manager, _ string) models.DockerHost {
				m.config.DisableAllDockerHosts = true
				return mkHost("running", "api", 95)
			},
			restore: func(m *Manager, _ string) models.DockerHost {
				m.config.DisableAllDockerHosts = false
				return mkHost("running", "api", 95)
			},
			metric: "cpu",
		},
		{
			name: "DisableAllDockerContainers",
			apply: func(m *Manager, _ string) models.DockerHost {
				m.config.DisableAllDockerContainers = true
				return mkHost("running", "api", 95)
			},
			restore: func(m *Manager, _ string) models.DockerHost {
				m.config.DisableAllDockerContainers = false
				return mkHost("running", "api", 95)
			},
			metric: "cpu",
		},
		{
			name: "DockerMutedContainerHosts",
			apply: func(m *Manager, _ string) models.DockerHost {
				m.config.DockerMutedContainerHosts = map[string]bool{"docker-host-1": true}
				return mkHost("running", "api", 95)
			},
			restore: func(m *Manager, _ string) models.DockerHost {
				delete(m.config.DockerMutedContainerHosts, "docker-host-1")
				return mkHost("running", "api", 95)
			},
			metric: "cpu",
		},
		{
			name: "nil CPU threshold via override",
			apply: func(m *Manager, _ string) models.DockerHost {
				m.config.DockerDefaults.CPU = HysteresisThreshold{Trigger: 0, Clear: 0}
				return mkHost("running", "api", 95)
			},
			restore: func(m *Manager, _ string) models.DockerHost {
				m.config.DockerDefaults.CPU = HysteresisThreshold{Trigger: 80, Clear: 70}
				return mkHost("running", "api", 95)
			},
			metric: "cpu",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, clock := newMetricStatusTestManager(t)
			m.mu.Lock()
			m.config.DockerDefaults.CPU = HysteresisThreshold{Trigger: 80, Clear: 70}
			m.config.DockerDefaults.Memory = HysteresisThreshold{Trigger: 85, Clear: 75}
			m.config.DockerDefaults.Disk = HysteresisThreshold{Trigger: 85, Clear: 75}
			m.config.MetricTimeThresholds = map[string]map[string]int{"all": {"cpu": 120, "memory": 120, "disk": 120}}
			m.mu.Unlock()

			running := mkHost("running", "api", 95)
			resourceID := DockerContainerResourceID(running.ID, running.Containers[0].ID, running.Containers[0].Name)
			alertID := canonicalMetricStateID(resourceID, tc.metric)

			// Start pending run.
			m.CheckDockerHost(running)
			assertAlertMissing(t, m, alertID)

			// Apply stop / disable / mute.
			clock.advance(5 * time.Minute)
			m.mu.Lock()
			changedHost := tc.apply(m, resourceID)
			m.mu.Unlock()
			m.CheckDockerHost(changedHost)

			// Restore and verify a fresh 120s window is required.
			m.mu.Lock()
			restoredHost := tc.restore(m, resourceID)
			m.mu.Unlock()
			clock.advance(10 * time.Second)
			m.CheckDockerHost(restoredHost)
			assertAlertMissing(t, m, alertID)

			clock.advance(119 * time.Second)
			m.CheckDockerHost(restoredHost)
			assertAlertMissing(t, m, alertID)

			clock.advance(time.Second)
			m.CheckDockerHost(restoredHost)
			testRequireActiveAlert(t, m, alertID)
		})
	}
}

func TestCheckHostDisabledForgetsPendingDiskAndDiskTemperatureRuns(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		disable  func(*Manager, string)
		reenable func(*Manager, string)
	}{
		{
			name:     "global DisableAllAgents",
			disable:  func(m *Manager, _ string) { m.config.DisableAllAgents = true },
			reenable: func(m *Manager, _ string) { m.config.DisableAllAgents = false },
		},
		{
			name:     "per-host Disabled",
			disable:  func(m *Manager, hostID string) { m.config.Overrides[hostID] = ThresholdConfig{Disabled: true} },
			reenable: func(m *Manager, hostID string) { delete(m.config.Overrides, hostID) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, clock := newMetricStatusTestManager(t)
			m.mu.Lock()
			m.config.AgentDefaults = ThresholdConfig{
				Disk:            &HysteresisThreshold{Trigger: 80, Clear: 70},
				DiskTemperature: &HysteresisThreshold{Trigger: 55, Clear: 48},
			}
			m.config.MetricTimeThresholds = map[string]map[string]int{
				"all": {"disk": 120, "disktemperature": 120},
			}
			m.mu.Unlock()

			host := models.Host{
				ID:          "host-disk-pending",
				Hostname:    "host-disk-pending",
				DisplayName: "Host Disk Pending",
				Status:      "online",
				Disks: []models.Disk{
					{Mountpoint: "/", Device: "/dev/sda1", Total: 1000, Used: 920, Free: 80, Usage: 92},
				},
				Sensors: models.HostSensorSummary{
					SMART: []models.HostDiskSMART{
						{Device: "/dev/sda", Type: "sata", Temperature: 62},
					},
				},
			}
			diskResourceID, _ := hostDiskResourceID(host, host.Disks[0])
			tempResourceID := hostDiskTemperatureResourceID(host.ID, "/dev/sda")
			diskAlertID := canonicalMetricStateID(diskResourceID, "disk")
			tempAlertID := canonicalMetricStateID(tempResourceID, "diskTemperature")

			// Start pending disk and disk-temperature sustained-for runs.
			m.CheckHost(host)
			assertAlertMissing(t, m, diskAlertID)
			assertAlertMissing(t, m, tempAlertID)

			// Disable host alerts: pending runs must be forgotten across all mirror states.
			clock.advance(5 * time.Minute)
			m.mu.Lock()
			tc.disable(m, host.ID)
			m.mu.Unlock()
			m.CheckHost(host)

			m.mu.RLock()
			for _, state := range m.mirrorStatesNoLock() {
				if _, ok := state.Incident(diskResourceID, canonicalMetricSpecID(diskResourceID, "disk")); ok {
					m.mu.RUnlock()
					t.Fatal("expected pending host disk run to be forgotten across all mirror states")
				}
				if _, ok := state.Incident(tempResourceID, canonicalMetricSpecID(tempResourceID, "diskTemperature")); ok {
					m.mu.RUnlock()
					t.Fatal("expected pending host disk temperature run to be forgotten across all mirror states")
				}
			}
			m.mu.RUnlock()

			// Re-enable: must require fresh 120s sustained-for runs.
			m.mu.Lock()
			tc.reenable(m, host.ID)
			m.mu.Unlock()
			clock.advance(10 * time.Second)
			m.CheckHost(host)
			assertAlertMissing(t, m, diskAlertID)
			assertAlertMissing(t, m, tempAlertID)

			clock.advance(119 * time.Second)
			m.CheckHost(host)
			assertAlertMissing(t, m, diskAlertID)
			assertAlertMissing(t, m, tempAlertID)

			clock.advance(time.Second)
			m.CheckHost(host)
			testRequireActiveAlert(t, m, diskAlertID)
			testRequireActiveAlert(t, m, tempAlertID)
		})
	}
}
