package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestIssue7665NormalizeAndMergeKingstonA400Wearout(t *testing.T) {
	t.Parallel()

	if got := normalizeProxmoxDiskWearout("KINGSTON SA400S37960G", 1); got != unifiedresources.WearoutUnreported {
		t.Fatalf("normalizeProxmoxDiskWearout(A400, 1) = %d, want %d", got, unifiedresources.WearoutUnreported)
	}
	if got := normalizeProxmoxDiskWearout("KINGSTON SA400S37960G", 0); got != 0 {
		t.Fatalf("normalizeProxmoxDiskWearout(A400, 0) = %d, want 0 (real spent SSD)", got)
	}
	if got := normalizeProxmoxDiskWearout("KINGSTON SA2000M8", 1); got != 1 {
		t.Fatalf("normalizeProxmoxDiskWearout(SA2000, 1) = %d, want 1", got)
	}

	now := time.Now()
	nodes := []models.Node{{Name: "pve1", LinkedAgentID: "host-pve1"}}

	t.Run("linked agent ATA devstat 0% used overrides unreliable Proxmox 1", func(t *testing.T) {
		used := 0
		disks := []models.PhysicalDisk{{
			ID:       "pve-main:pve1:/dev/sda",
			Instance: "pve-main",
			Node:     "pve1",
			DevPath:  "/dev/sda",
			Model:    "KINGSTON SA400S37960G",
			Serial:   "50026B7785000001",
			Type:     "ssd",
			Health:   "PASSED",
			Wearout:  1,
		}}
		hosts := []models.Host{{
			ID:       "host-pve1",
			Hostname: "pve1",
			LastSeen: now,
			Sensors: models.HostSensorSummary{
				SMART: []models.HostDiskSMART{{
					Device: "sda",
					Model:  "KINGSTON SA400S37960G",
					Serial: "50026B7785000001",
					Type:   "sata",
					Health: "PASSED",
					Attributes: &models.SMARTAttributes{
						PercentageUsed: &used,
					},
				}},
			},
		}}

		merged := mergeHostAgentSMARTIntoDisks(disks, nodes, hosts, nil)
		if merged[0].Wearout != 100 {
			t.Fatalf("merged Wearout = %d, want 100 from agent ATA devstat PercentageUsed=0", merged[0].Wearout)
		}
		pveDisk := proxmoxDiskFromPhysicalDisk(merged[0])
		if !pveDisk.WearoutVerified || pveDisk.Wearout != 100 {
			t.Fatalf("proxmoxDiskFromPhysicalDisk = %+v, want Wearout=100 WearoutVerified=true", pveDisk)
		}
	})

	t.Run("linked agent genuinely worn 99% used alerts via WearoutVerified", func(t *testing.T) {
		used := 99
		disks := []models.PhysicalDisk{{
			ID:       "pve-main:pve1:/dev/sdb",
			Instance: "pve-main",
			Node:     "pve1",
			DevPath:  "/dev/sdb",
			Model:    "KINGSTON SA400S37960G",
			Serial:   "50026B7785000002",
			Type:     "ssd",
			Health:   "PASSED",
			Wearout:  normalizeProxmoxDiskWearout("KINGSTON SA400S37960G", 1),
		}}
		hosts := []models.Host{{
			ID:       "host-pve1",
			Hostname: "pve1",
			LastSeen: now,
			Sensors: models.HostSensorSummary{
				SMART: []models.HostDiskSMART{{
					Device: "sdb",
					Model:  "KINGSTON SA400S37960G",
					Serial: "50026B7785000002",
					Type:   "sata",
					Health: "PASSED",
					Attributes: &models.SMARTAttributes{
						PercentageUsed: &used,
					},
				}},
			},
		}}

		merged := mergeHostAgentSMARTIntoDisks(disks, nodes, hosts, nil)
		if merged[0].Wearout != 1 {
			t.Fatalf("merged Wearout = %d, want 1 from agent PercentageUsed=99", merged[0].Wearout)
		}
		pveDisk := proxmoxDiskFromPhysicalDisk(merged[0])
		if !pveDisk.WearoutVerified {
			t.Fatalf("expected WearoutVerified=true when agent supplies PercentageUsed")
		}

		alertMgr := alerts.NewManager()
		defer alertMgr.Stop()
		cfg := alertMgr.GetConfig()
		cfg.Enabled = true
		alertMgr.UpdateConfig(cfg)
		alertMgr.CheckDiskHealth("pve-main", "pve1", pveDisk)

		found := false
		for _, a := range alertMgr.GetActiveAlerts() {
			if a.Type == "disk-wearout" && a.Node == "pve1" {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected agent-verified 1%% wearout on Kingston A400 to trigger disk-wearout alert")
		}
	})

	t.Run("preserves #2112 for spent Kingston A400 (0%) and non-A400 worn drives (1%)", func(t *testing.T) {
		usedZero := 0
		disks := []models.PhysicalDisk{
			{
				ID:      "spent-a400",
				Node:    "pve1",
				DevPath: "/dev/sdc",
				Model:   "KINGSTON SA400S37240G",
				Serial:  "A400-SPENT",
				Type:    "ssd",
				Health:  "PASSED",
				Wearout: 0,
			},
			{
				ID:      "worn-nvme",
				Node:    "pve1",
				DevPath: "/dev/nvme0n1",
				Model:   "Samsung SSD 970 EVO",
				Serial:  "NVME-WORN",
				Type:    "nvme",
				Health:  "PASSED",
				Wearout: 1,
			},
		}
		hosts := []models.Host{{
			ID:       "host-pve1",
			Hostname: "pve1",
			LastSeen: now,
			Sensors: models.HostSensorSummary{
				SMART: []models.HostDiskSMART{
					{
						Device:     "sdc",
						Model:      "KINGSTON SA400S37240G",
						Serial:     "A400-SPENT",
						Attributes: &models.SMARTAttributes{PercentageUsed: &usedZero},
					},
					{
						Device:     "nvme0n1",
						Model:      "Samsung SSD 970 EVO",
						Serial:     "NVME-WORN",
						Attributes: &models.SMARTAttributes{PercentageUsed: &usedZero},
					},
				},
			},
		}}

		merged := mergeHostAgentSMARTIntoDisks(disks, nodes, hosts, nil)
		if merged[0].Wearout != 0 {
			t.Fatalf("intermittent agent PercentageUsed=0 raised spent A400 wearout from 0 to %d", merged[0].Wearout)
		}
		if merged[1].Wearout != 1 {
			t.Fatalf("intermittent agent PercentageUsed=0 raised non-A400 NVMe wearout from 1 to %d", merged[1].Wearout)
		}
	})
}
