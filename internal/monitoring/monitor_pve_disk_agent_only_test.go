package monitoring

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type noCallDisksPVEClient struct {
	fakeStorageClient
	getDisksCalls atomic.Int32
	getZFSCalls   atomic.Int32
}

func (c *noCallDisksPVEClient) GetDisks(context.Context, string) ([]proxmox.Disk, error) {
	c.getDisksCalls.Add(1)
	return nil, fmt.Errorf("GetDisks must not be called in PhysicalDiskAgentOnly mode")
}

func (c *noCallDisksPVEClient) GetZFSPoolsWithDetails(context.Context, string) ([]proxmox.ZFSPoolInfo, error) {
	c.getZFSCalls.Add(1)
	return nil, fmt.Errorf("GetZFSPoolsWithDetails must not be called in PhysicalDiskAgentOnly mode")
}

func TestMaybePollPhysicalDisksAsync_AgentOnlyUsesLinkedAgentSMARTWithoutPVEDiskCalls(t *testing.T) {
	t.Parallel()

	m := &Monitor{
		state:                models.NewState(),
		lastPhysicalDiskPoll: make(map[string]time.Time),
		alertManager:         alerts.NewManagerWithDataDir(t.TempDir()),
		startTime:            time.Now().Add(-10 * time.Minute),
	}
	t.Cleanup(m.alertManager.Stop)

	m.state.UpdateNodesForInstance("pve1", []models.Node{
		{
			ID:            "pve1-node1",
			Name:          "node1",
			Instance:      "pve1",
			LinkedAgentID: "host-1",
		},
		{
			ID:            "pve1-node2",
			Name:          "node2",
			Instance:      "pve1",
			LinkedAgentID: "host-2",
		},
	})
	m.state.UpsertHost(models.Host{
		ID:          "host-1",
		Hostname:    "node1",
		DiskExclude: []string{"/dev/sdb"},
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{
					Device:      "nvme0n1",
					Model:       "Samsung 990 PRO",
					Serial:      "S73VNX001",
					Type:        "nvme",
					SizeBytes:   2000398934016,
					Temperature: 41,
					Health:      "PASSED",
					Pool:        "rpool",
				},
				{
					Device:  "sda",
					Model:   "WDC WD140EFGX",
					Serial:  "WD-STANDBY-1",
					Type:    "sata",
					Standby: true,
				},
				{
					Device:      "sdb",
					Model:       "Excluded Failing Disk",
					Serial:      "EXCLUDED-1",
					Type:        "sata",
					Temperature: 35,
					Health:      "FAILED",
				},
				{
					Device:      "sdc",
					Model:       "Active Failing Disk",
					Serial:      "FAIL-1",
					Type:        "sata",
					Temperature: 38,
					Health:      "FAILED",
				},
			},
		},
	})
	m.state.UpsertHost(models.Host{
		ID:       "host-2",
		Hostname: "node2",
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{
				{
					Device: "nvme0n1",
					Model:  "Excluded Node NVMe",
					Serial: "EXCLUDED-NODE-1",
					Type:   "nvme",
					Health: "PASSED",
				},
			},
		},
	})

	client := &noCallDisksPVEClient{}
	cfg := &config.PVEInstance{
		Name:                       "pve1",
		PhysicalDiskPollingMinutes: 360,
		PhysicalDiskAgentOnly:      true,
		ExcludeNodes:               []string{"node2"},
	}

	m.maybePollPhysicalDisksAsync(
		context.Background(),
		"pve1",
		cfg,
		client,
		[]proxmox.Node{{Node: "node1", Status: "online"}, {Node: "node2", Status: "online"}},
		map[string]string{"node1": "online", "node2": "online"},
		[]models.Node{{Name: "node1", Instance: "pve1"}, {Name: "node2", Instance: "pve1"}},
	)

	deadline := time.Now().Add(3 * time.Second)
	for {
		disks := m.state.GetSnapshot().PhysicalDisks
		if len(disks) == 4 {
			byDev := make(map[string]models.PhysicalDisk, len(disks))
			for _, d := range disks {
				if d.Node != "node1" {
					t.Fatalf("unexpected excluded-node disk populated: %+v", d)
				}
				if d.ExpectedUpdateInterval != 360*time.Minute {
					t.Fatalf("disk %s ExpectedUpdateInterval = %s, want 360m", d.DevPath, d.ExpectedUpdateInterval)
				}
				byDev[d.DevPath] = d
			}
			nvme, ok := byDev["/dev/nvme0n1"]
			if !ok || nvme.Health != "PASSED" || nvme.Temperature != 41 || nvme.StorageGroup != "rpool" || !nvme.AgentSMARTReported {
				t.Fatalf("unexpected nvme0n1 disk: %+v", nvme)
			}
			standby, ok := byDev["/dev/sda"]
			if !ok || standby.Health != "UNKNOWN" || standby.Serial != "WD-STANDBY-1" {
				t.Fatalf("unexpected standby sda disk: %+v", standby)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected 4 agent-only physical disks for node1, got %d: %+v", len(disks), disks)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if calls := client.getDisksCalls.Load(); calls != 0 {
		t.Fatalf("expected 0 GetDisks calls in agent-only mode, got %d", calls)
	}
	if calls := client.getZFSCalls.Load(); calls != 0 {
		t.Fatalf("expected 0 GetZFSPoolsWithDetails calls in agent-only mode, got %d", calls)
	}

	// Disk alert evaluation must run on agent-only disks while honoring host DiskExclude.
	activeAlerts := m.alertManager.GetActiveAlerts()
	foundFailed := false
	for _, alert := range activeAlerts {
		diskPath, _ := alert.Metadata["disk_path"].(string)
		if diskPath == "/dev/sdb" || alert.ResourceID == "pve1:node1:disk:dev-sdb" {
			t.Fatalf("expected /dev/sdb excluded via host DiskExclude not to alert: %+v", alert)
		}
		if alert.Type == "disk-health" && alert.Node == "node1" && diskPath == "/dev/sdc" {
			foundFailed = true
		}
	}
	if !foundFailed {
		t.Fatalf("expected disk-health failure alert for /dev/sdc in agent-only mode, active alerts: %+v", activeAlerts)
	}
}

func TestMaybePollPhysicalDisksAsync_AgentOnlyPopulatesOnceAgentLinksWithinInterval(t *testing.T) {
	t.Parallel()

	m := &Monitor{
		state:                models.NewState(),
		lastPhysicalDiskPoll: make(map[string]time.Time),
		alertManager:         alerts.NewManagerWithDataDir(t.TempDir()),
		startTime:            time.Now().Add(-10 * time.Minute),
	}
	t.Cleanup(m.alertManager.Stop)

	m.state.UpdateNodesForInstance("pve1", []models.Node{{
		ID:       "pve1-node1",
		Name:     "node1",
		Instance: "pve1",
	}})

	client := &noCallDisksPVEClient{}
	cfg := &config.PVEInstance{
		Name:                       "pve1",
		PhysicalDiskPollingMinutes: 360,
		PhysicalDiskAgentOnly:      true,
	}

	// Tick 1: agent not linked yet -> must not call GetDisks and leaves disks empty.
	m.maybePollPhysicalDisksAsync(
		context.Background(),
		"pve1",
		cfg,
		client,
		[]proxmox.Node{{Node: "node1", Status: "online"}},
		map[string]string{"node1": "online"},
		[]models.Node{{Name: "node1", Instance: "pve1"}},
	)
	time.Sleep(50 * time.Millisecond)
	if calls := client.getDisksCalls.Load(); calls != 0 {
		t.Fatalf("expected 0 GetDisks calls before agent link, got %d", calls)
	}
	if disks := m.state.GetSnapshot().PhysicalDisks; len(disks) != 0 {
		t.Fatalf("expected 0 disks before agent link, got %+v", disks)
	}

	// Now the linked pulse-agent reports SMART data well inside the 6h interval.
	m.state.UpdateNodesForInstance("pve1", []models.Node{{
		ID:            "pve1-node1",
		Name:          "node1",
		Instance:      "pve1",
		LinkedAgentID: "host-1",
	}})
	m.state.UpsertHost(models.Host{
		ID:       "host-1",
		Hostname: "node1",
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{{
				Device:      "sda",
				Model:       "Seagate Exos",
				Serial:      "EXOS-1",
				Type:        "sata",
				Temperature: 32,
				Health:      "PASSED",
			}},
		},
	})

	// Tick 2: still within 360m pollingInterval, must catch up immediately from agent SMART without calling GetDisks.
	m.maybePollPhysicalDisksAsync(
		context.Background(),
		"pve1",
		cfg,
		client,
		[]proxmox.Node{{Node: "node1", Status: "online"}},
		map[string]string{"node1": "online"},
		[]models.Node{{Name: "node1", Instance: "pve1"}},
	)

	deadline := time.Now().Add(3 * time.Second)
	for {
		disks := m.state.GetSnapshot().PhysicalDisks
		if len(disks) == 1 && disks[0].Serial == "EXOS-1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected immediate agent-only population after agent linked, got %+v", disks)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if calls := client.getDisksCalls.Load(); calls != 0 {
		t.Fatalf("expected 0 GetDisks calls after agent link, got %d", calls)
	}
}

func TestMaybePollPhysicalDisksAsync_AgentOnlyRespectsDisabledMasterSwitch(t *testing.T) {
	t.Parallel()

	m := &Monitor{
		state:                models.NewState(),
		lastPhysicalDiskPoll: make(map[string]time.Time),
		alertManager:         alerts.NewManagerWithDataDir(t.TempDir()),
	}
	t.Cleanup(m.alertManager.Stop)

	m.state.UpdateNodesForInstance("pve1", []models.Node{{
		ID:            "pve1-node1",
		Name:          "node1",
		Instance:      "pve1",
		LinkedAgentID: "host-1",
	}})
	m.state.UpsertHost(models.Host{
		ID:       "host-1",
		Hostname: "node1",
		Sensors: models.HostSensorSummary{
			SMART: []models.HostDiskSMART{{
				Device: "sda",
				Serial: "S-1",
				Health: "PASSED",
			}},
		},
	})

	disabled := false
	client := &noCallDisksPVEClient{}
	m.maybePollPhysicalDisksAsync(
		context.Background(),
		"pve1",
		&config.PVEInstance{
			Name:                  "pve1",
			MonitorPhysicalDisks:  &disabled,
			PhysicalDiskAgentOnly: true,
		},
		client,
		[]proxmox.Node{{Node: "node1", Status: "online"}},
		map[string]string{"node1": "online"},
		[]models.Node{{Name: "node1", Instance: "pve1"}},
	)
	time.Sleep(50 * time.Millisecond)
	if calls := client.getDisksCalls.Load(); calls != 0 {
		t.Fatalf("expected 0 GetDisks calls when disabled, got %d", calls)
	}
	if disks := m.state.GetSnapshot().PhysicalDisks; len(disks) != 0 {
		t.Fatalf("expected 0 disks when MonitorPhysicalDisks=false, got %+v", disks)
	}
}
