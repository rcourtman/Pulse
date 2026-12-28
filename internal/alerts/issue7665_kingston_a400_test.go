package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

func TestIssue7665CheckDiskHealthKingstonA400PVEOnlyAndUpgradeRecovery(t *testing.T) {
	t.Parallel()

	t.Run("skips false Proxmox wearout 1 while keeping FAILED health alert", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		disk := proxmox.Disk{
			DevPath: "/dev/sda",
			Model:   "KINGSTON SA400S37960G",
			Serial:  "50026B7785000001",
			Type:    "ssd",
			Health:  "PASSED",
			Wearout: 1,
			Size:    960197124096,
		}

		m.CheckDiskHealth("pve-main", "pve1", disk)

		wearoutAlertID := "disk-wearout-pve-main-pve1-/dev/sda"
		if testHasActiveAlert(t, m, wearoutAlertID) {
			t.Fatalf("expected no wearout alert for unverified Proxmox wearout=1 on Kingston A400")
		}

		// Other faults (SMART FAILED) must still alert even when wearout=1.
		disk.Health = "FAILED"
		m.CheckDiskHealth("pve-main", "pve1", disk)
		healthAlertID := "disk-health-pve-main-pve1-/dev/sda"
		if !testHasActiveAlert(t, m, healthAlertID) {
			t.Fatalf("expected disk-health alert to still fire for FAILED Kingston A400")
		}
		if testHasActiveAlert(t, m, wearoutAlertID) {
			t.Fatalf("expected no false wearout alert while health FAILED")
		}
	})

	t.Run("clears pre-upgrade persisted 1% wearout alert on first poll", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			nextWearout int
			nextVerif   bool
			metadata    map[string]interface{}
		}{
			{
				name:        "PVE-only normalized to unreported (-1) with JSON float64 metadata",
				nextWearout: -1,
				metadata: map[string]interface{}{
					"disk_wearout":                      float64(1),
					unifiedresources.MetadataDiskSerial: "50026B7785000001",
				},
			},
			{
				name:        "direct raw PVE wearout 1 with legacy value-only alert",
				nextWearout: 1,
				metadata: map[string]interface{}{
					unifiedresources.MetadataDiskSerial: "50026B7785000001",
				},
			},
			{
				name:        "linked host agent recovers healthy 100% immediately",
				nextWearout: 100,
				nextVerif:   true,
				metadata: map[string]interface{}{
					"disk_wearout":                      float64(1),
					unifiedresources.MetadataDiskSerial: "50026B7785000001",
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m := newTestManager(t)
				m.ClearActiveAlerts()

				canonicalResourceID := proxmoxDiskCanonicalResourceID("pve-main", "pve1", "/dev/sda")
				canonicalWearoutID := buildCanonicalStateID(canonicalResourceID, canonicalResourceID+"-wearout")
				m.mu.Lock()
				m.activeAlerts[canonicalWearoutID] = &Alert{
					ID:              "disk-wearout-pve-main-pve1-/dev/sda",
					CanonicalState:  canonicalWearoutID,
					CanonicalSpecID: canonicalResourceID + "-wearout",
					Type:            "disk-wearout",
					Level:           AlertLevelWarning,
					ResourceID:      "pve1-/dev/sda",
					ResourceName:    "KINGSTON SA400S37960G (/dev/sda)",
					Node:            "pve1",
					Instance:        "pve-main",
					Message:         "SSD life remaining is 1%",
					Value:           1,
					Threshold:       proxmoxDiskWearoutThreshold,
					Metadata:        tc.metadata,
				}
				m.mu.Unlock()

				m.CheckDiskHealth("pve-main", "pve1", proxmox.Disk{
					DevPath:         "/dev/sda",
					Model:           "KINGSTON SA400S37960G",
					Serial:          "50026B7785000001",
					Type:            "ssd",
					Health:          "PASSED",
					Wearout:         tc.nextWearout,
					WearoutVerified: tc.nextVerif,
					Size:            960197124096,
				})

				if testHasActiveAlert(t, m, "disk-wearout-pve-main-pve1-/dev/sda") {
					t.Fatalf("expected pre-upgrade false 1%% wearout alert to be cleared on first poll")
				}
			})
		}
	})

	t.Run("preserves real 0% spent Kingston A400 alert and standby gap", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		disk := proxmox.Disk{
			DevPath: "/dev/sdc",
			Model:   "KINGSTON SA400S37240G",
			Serial:  "50026B7785000003",
			Type:    "ssd",
			Health:  "PASSED",
			Wearout: 0,
			Size:    240057409536,
		}

		m.CheckDiskHealth("pve-main", "pve1", disk)
		wearoutAlertID := "disk-wearout-pve-main-pve1-/dev/sdc"
		if !testHasActiveAlert(t, m, wearoutAlertID) {
			t.Fatalf("expected real 0%% spent Kingston A400 to open wearout alert")
		}

		// Standby / unreported reading must NOT clear a real 0% alert.
		disk.Wearout = -1
		m.CheckDiskHealth("pve-main", "pve1", disk)
		if !testHasActiveAlert(t, m, wearoutAlertID) {
			t.Fatalf("unreported reading cleared a real 0%% spent Kingston A400 alert")
		}
	})

	t.Run("preserves agent-verified 1% alert and #2112 3-poll recovery on real wear", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		disk := proxmox.Disk{
			DevPath:         "/dev/sdb",
			Model:           "KINGSTON SA400S37960G",
			Serial:          "50026B7785000002",
			Type:            "ssd",
			Health:          "PASSED",
			Wearout:         1,
			WearoutVerified: true,
			Size:            960197124096,
		}
		wearoutAlertID := "disk-wearout-pve-main-pve1-/dev/sdb"

		m.CheckDiskHealth("pve-main", "pve1", disk)
		if !testHasActiveAlert(t, m, wearoutAlertID) {
			t.Fatalf("expected agent-verified 1%% wearout on Kingston A400 to open alert")
		}

		// Standby gap must keep the verified 1% alert active.
		disk.Wearout = -1
		disk.WearoutVerified = false
		m.CheckDiskHealth("pve-main", "pve1", disk)
		if !testHasActiveAlert(t, m, wearoutAlertID) {
			t.Fatalf("standby gap cleared agent-verified 1%% wearout alert")
		}

		// Recovery from a verified low reading still requires 3 healthy polls (#2112).
		disk.Wearout = 95
		disk.WearoutVerified = true
		for range 2 {
			m.CheckDiskHealth("pve-main", "pve1", disk)
			if !testHasActiveAlert(t, m, wearoutAlertID) {
				t.Fatalf("verified wearout alert resolved before 3 recovery confirmations")
			}
		}
		m.CheckDiskHealth("pve-main", "pve1", disk)
		if testHasActiveAlert(t, m, wearoutAlertID) {
			t.Fatalf("verified wearout alert did not resolve after 3 recovery confirmations")
		}
	})

	t.Run("non-A400 drive reporting wearout 1 still alerts", func(t *testing.T) {
		m := newTestManager(t)
		m.ClearActiveAlerts()

		m.CheckDiskHealth("pve-main", "pve1", proxmox.Disk{
			DevPath: "/dev/nvme0n1",
			Model:   "Kingston SA2000M8",
			Serial:  "50026B768A123456",
			Type:    "nvme",
			Health:  "PASSED",
			Wearout: 1,
			Size:    500107862016,
		})

		if !testHasActiveAlert(t, m, "disk-wearout-pve-main-pve1-/dev/nvme0n1") {
			t.Fatalf("expected non-A400 drive with wearout=1 to still alert")
		}
	})
}
