package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Disk usage nobody could read is a gap in the chart, not an empty disk.
func TestUnknownDiskUsageIsNotStoredAsZero(t *testing.T) {
	m := newTestMonitor(t)
	m.metricsStore = newHistoryObservationStore(t)
	m.alertManager = alerts.NewManager()
	t.Cleanup(m.alertManager.Stop)

	report := agentsdocker.Report{
		Agent: agentsdocker.AgentInfo{ID: "docker-agent", Version: "6.4.2", IntervalSeconds: 30},
		Host:  agentsdocker.HostInfo{Hostname: "docker-host", CPUUsagePercent: 5},
	}
	disks := []agentshost.Disk{{Mountpoint: "/", TotalBytes: 100, UsedBytes: 40, FreeBytes: 60, Usage: 40}}
	var hostID string
	for i, reported := range [][]agentshost.Disk{nil, disks, nil} {
		report.Timestamp = time.Now().Add(time.Duration(i) * time.Millisecond)
		report.Host.Disks = reported
		host, err := m.ApplyDockerReport(report, nil)
		if err != nil {
			t.Fatal(err)
		}
		hostID = host.ID
	}
	if got := m.metricsHistory.GetGuestMetrics("dockerHost:"+hostID, "disk", time.Hour); len(got) != 1 || got[0].Value != 40 {
		t.Errorf("docker host disk history = %+v, want the one 40%% reading", got)
	}
	if got := m.metricsHistory.GetGuestMetrics("dockerHost:"+hostID, "cpu", time.Hour); len(got) != 3 {
		t.Errorf("docker host cpu history = %d samples, want 3", len(got))
	}

	for _, disk := range []models.Disk{{}, {Total: 200, Used: 50, Free: 150, Usage: 25}, {}} {
		m.applyStorageFallbackAndRecordNodeMetrics("pve1", nil, []models.Node{{
			ID: "pve1-node1", Name: "node1", Instance: "pve1", Status: "online", CPU: 0.1, Disk: disk,
		}}, nil, nil)
	}
	if got := m.metricsHistory.GetNodeMetrics("pve1-node1", "disk", time.Hour); len(got) != 1 || got[0].Value != 25 {
		t.Errorf("node disk history = %+v, want the one 25%% reading", got)
	}

	m.metricsStore.Flush()
	for _, series := range []struct {
		kind, id string
		want     float64
	}{{"dockerHost", hostID, 40}, {"node", "pve1-node1", 25}} {
		points, err := m.metricsStore.Query(series.kind, series.id, "disk", time.Now().Add(-time.Hour), time.Now(), 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(points) == 0 || points[len(points)-1].Value != series.want {
			t.Errorf("%s stored disk = %+v, want %v", series.kind, points, series.want)
		}
	}
}
