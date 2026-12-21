package monitoring

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func metadataMonitorFixture(size int) *Monitor {
	state := models.NewState()
	stamp := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	rate := 64.0
	state.PVEBackups = models.PVEBackups{BackupTasks: []models.BackupTask{{ID: "task", VMID: 100, Status: "OK"}}}
	state.PBSBackups = []models.PBSBackup{{ID: "pbs", Files: []string{"index.json.blob"}, Protected: true, BackupTime: stamp}}
	state.PMGBackups = []models.PMGBackup{{ID: "pmg", BackupTime: stamp}}
	state.ReplicationJobs = []models.ReplicationJob{{ID: "job", LastSyncTime: &stamp, NextSyncTime: &stamp, RateLimitMbps: &rate}}
	state.ConnectionHealth = map[string]bool{"pve": true, "pbs": false}
	cluster := models.KubernetesCluster{ID: "cluster"}
	for i := 0; i < size; i++ {
		id := fmt.Sprint(i)
		state.VMs = append(state.VMs, models.VM{ID: id, Tags: []string{"production"}, Disks: []models.Disk{{Mountpoint: "/", Total: 100}}})
		cluster.ConfigMaps = append(cluster.ConfigMaps, models.KubernetesConfigMap{UID: id, DataKeys: []string{"key"}, Labels: map[string]string{"app": "test"}})
	}
	if size > 0 {
		state.KubernetesClusters = []models.KubernetesCluster{cluster}
	}
	return &Monitor{state: state}
}

var metadataReaders = []struct {
	name     string
	current  func(*Monitor) any
	previous func(*Monitor) any
}{
	{"backups", func(m *Monitor) any { return m.BackupsSnapshot() }, func(m *Monitor) any { return m.GetState().Backups }},
	{"pve", func(m *Monitor) any { return m.PVEBackupsSnapshot() }, func(m *Monitor) any { return m.GetState().PVEBackups }},
	{"pbs", func(m *Monitor) any { return m.PBSBackupsSnapshot() }, func(m *Monitor) any { return m.GetState().PBSBackups }},
	{"pbs-attributed", func(m *Monitor) any { return m.AttributedPBSBackupsSnapshot() }, func(m *Monitor) any { return m.GetState().AttributedPBSBackups() }},
	{"replication", func(m *Monitor) any { return m.ReplicationJobsSnapshot() }, func(m *Monitor) any { return m.GetState().ReplicationJobs }},
	{"health", func(m *Monitor) any { return m.ConnectionHealthSnapshot() }, func(m *Monitor) any { return m.GetState().ConnectionHealth }},
}

func TestMetadataMonitorProjectionParity(t *testing.T) {
	// A sampler created outside the virtual-clock bubble must stop before we
	// start ours. Restore the incoming mode only after our sampler has stopped.
	fixture := compactMockChartFixtureConfig()
	// Keep several guests and nodes so that backup attribution and replication
	// remain exercised. Use the ordinary tick interval for provider cohorts.
	fixture.NodeCount = 4
	fixture.VMsPerNode = 4
	fixture.LXCsPerNode = 4
	withCompactMockConfigForTest(t, fixture)

	synctest.Test(t, func(t *testing.T) {
		defer mustSetMockEnabled(t, false)
		assertMetadataMonitorProjectionParity(t, "live")

		mustSetMockEnabled(t, true)
		graph := mock.CurrentFixtureGraph()
		if len(graph.State.PVEBackups.BackupTasks) == 0 || len(graph.State.PBSBackups) == 0 ||
			len(graph.State.ReplicationJobs) == 0 || len(graph.State.ConnectionHealth) == 0 {
			t.Fatal("mock fixture must populate backup, replication and connection-health projections")
		}
		assertMetadataMonitorProjectionParity(t, "mock-before-tick")
		version := mock.FixtureDataVersion()
		const ticks = 11 // Includes two supplemental-health cohorts, not just PVE ticks.
		time.Sleep(ticks * mock.GetConfig().UpdateInterval)
		synctest.Wait()
		if got := mock.FixtureDataVersion(); got != version+ticks {
			t.Fatalf("ordinary mock sampler advanced version %d to %d; want %d ticks", version, got, ticks)
		}
		assertMetadataMonitorProjectionParity(t, "mock-after-tick")
	})
}

func assertMetadataMonitorProjectionParity(t *testing.T, phase string) {
	t.Helper()
	// Both projections must describe the same graph epoch. CPU time spent
	// cloning/serializing the estate must not advance the mock sampler;
	// increasing its interval or accepting a later matching retry would hide
	// the invalid cross-epoch comparison instead of making it deterministic.
	stamp, version := time.Now(), mock.FixtureDataVersion()
	comparisons := 0
	for _, fixture := range []struct {
		name    string
		monitor *Monitor
	}{
		{"nil-monitor", nil},
		{"no-state", &Monitor{}},
		{"empty-state", &Monitor{state: models.NewState()}},
		{"populated-state", metadataMonitorFixture(100)},
	} {
		for _, reader := range metadataReaders {
			name := phase + "/" + fixture.name + "/" + reader.name
			got, want := reader.current(fixture.monitor), reader.previous(fixture.monitor)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: scoped and full metadata projections differ", name)
			}
			gotJSON, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("%s: marshal scoped metadata: %v", name, err)
			}
			wantJSON, err := json.Marshal(want)
			if err != nil || string(gotJSON) != string(wantJSON) {
				t.Fatalf("%s: scoped metadata changed serialized output (marshal error: %v)", name, err)
			}
			comparisons++
		}
	}
	if time.Now() != stamp || mock.FixtureDataVersion() != version {
		t.Fatalf("%s: metadata parity compared different mock clock/graph epochs", phase)
	}
	t.Logf("metadata parity phase=%s comparisons=%d version=%d", phase, comparisons, version)
}

func TestMetadataMonitorProjectionConcurrentReset(t *testing.T) {
	previous := mock.IsMockEnabled()
	mustSetMockEnabled(t, false)
	defer mustSetMockEnabled(t, previous)
	m := metadataMonitorFixture(0)
	retained := m.BackupsSnapshot()
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		for i := 0; i < 100; i++ {
			m.mu.Lock()
			m.resetStateLocked()
			m.mu.Unlock()
		}
	}()
	go func() {
		defer workers.Done()
		for i := 0; i < 100; i++ {
			for _, reader := range metadataReaders {
				_ = reader.current(m)
			}
		}
	}()
	workers.Wait()
	if len(retained.PBS) != 1 || retained.PBS[0].ID != "pbs" {
		t.Fatal("reset invalidated caller-owned backup data")
	}
	for _, reader := range metadataReaders {
		if !reflect.DeepEqual(reader.current(m), reader.previous(m)) {
			t.Fatalf("%s changed reset semantics", reader.name)
		}
	}
}

func TestMetadataMonitorProjectionAllocationScaling(t *testing.T) {
	previous := mock.IsMockEnabled()
	mustSetMockEnabled(t, false)
	defer mustSetMockEnabled(t, previous)
	small, large := metadataMonitorFixture(0), metadataMonitorFixture(1000)
	for _, reader := range metadataReaders {
		baseline := testing.AllocsPerRun(10, func() { metadataBenchmarkResult = reader.current(small) })
		grown := testing.AllocsPerRun(10, func() { metadataBenchmarkResult = reader.current(large) })
		if grown != baseline {
			t.Errorf("%s unrelated estate increased allocations: small=%.0f large=%.0f", reader.name, baseline, grown)
		}
		old := testing.AllocsPerRun(10, func() { metadataBenchmarkResult = reader.previous(large) })
		if grown >= old {
			t.Errorf("%s scoped=%.0f did not reduce full-estate=%.0f allocations", reader.name, grown, old)
		}
	}
}

// A snapshot with a live guest takes the attribution path. Guests and storage views
// it has nothing to do with must not add to the read.
func TestAttributedPBSBackupsAllocationIgnoresUnrelatedEstate(t *testing.T) {
	previous := mock.IsMockEnabled()
	mustSetMockEnabled(t, false)
	defer mustSetMockEnabled(t, previous)
	stamp := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	fixture := func(size int) *Monitor {
		state := models.NewState()
		state.PBSBackups = []models.PBSBackup{{ID: "pbs", BackupType: "vm", VMID: "100000", Files: []string{"index.json.blob"}, BackupTime: stamp}}
		state.VMs = []models.VM{{ID: "guest", VMID: 100000, Instance: "pve", Node: "node"}}
		confirmations := make([]models.PBSGuestConfirmation, 0, size)
		for i := 0; i < size; i++ {
			state.VMs = append(state.VMs, models.VM{ID: fmt.Sprint(i), VMID: i + 1, Instance: "pve", Node: "node"})
			confirmations = append(confirmations, models.PBSGuestConfirmation{Storage: "pbs", BackupType: "vm", VMID: i + 1, Time: stamp.Unix()})
		}
		state.UpdatePBSGuestConfirmationsForInstance("pve", confirmations)
		return &Monitor{state: state}
	}
	small, large := fixture(0), fixture(1000)
	if got := small.AttributedPBSBackupsSnapshot(); len(got) != 1 || got[0].GuestInstance != "pve" {
		t.Fatalf("attributed = %+v, want the row on its guest", got)
	}
	baseline := testing.AllocsPerRun(10, func() { metadataBenchmarkResult = small.AttributedPBSBackupsSnapshot() })
	grown := testing.AllocsPerRun(10, func() { metadataBenchmarkResult = large.AttributedPBSBackupsSnapshot() })
	if grown != baseline {
		t.Errorf("unrelated estate increased allocations: small=%.0f large=%.0f", baseline, grown)
	}
}

var metadataBenchmarkResult any

// Fixed backup/job/health payloads; only unrelated guests and Kubernetes
// metadata grow. Compare the actual old/current monitor accessors, not a
// substitute micro-kernel, database path or reporter's running process.
func BenchmarkMetadataMonitorProjection(b *testing.B) {
	previous := mock.IsMockEnabled()
	mustSetMockEnabled(b, false)
	b.Cleanup(func() { mustSetMockEnabled(b, previous) })
	for _, size := range []int{0, 100, 1000} {
		m := metadataMonitorFixture(size)
		for _, reader := range metadataReaders {
			for _, method := range []struct {
				name string
				read func(*Monitor) any
			}{{"full", reader.previous}, {"scoped", reader.current}} {
				b.Run(fmt.Sprintf("%s/%d/%s", reader.name, size, method.name), func(b *testing.B) {
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						metadataBenchmarkResult = method.read(m)
					}
				})
			}
		}
	}
}
