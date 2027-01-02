package unifiedresources

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
)

// Proxmox knows a disk is an SSD and reads 0% life left. The node's host agent
// names only its link ("sata") and has no endurance reading. The merged row has
// to stay critical, as the alert is.
func TestSpentSATASSDStaysCriticalWhenTheAgentAlsoReportsIt(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	hours := int64(40000)
	for _, tc := range []struct {
		name, proxmoxType string
		want              storagehealth.RiskLevel
	}{
		{"spent ssd", "ssd", storagehealth.RiskCritical},
		{"rotational zero", "hdd", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := models.StateSnapshot{
				Nodes: []models.Node{{ID: "pve-n1", Name: "n1", Instance: "pve", Status: "online", LinkedAgentID: "h1", LastSeen: now}},
				Hosts: []models.Host{{ID: "h1", Hostname: "n1", Status: "online", LastSeen: now, LinkedNodeID: "pve-n1",
					Sensors: models.HostSensorSummary{SMART: []models.HostDiskSMART{{
						Device: "sda", Model: "KINGSTON SA400", Serial: "SPENT-1", Type: "sata", Health: "PASSED",
						Attributes: &models.SMARTAttributes{PowerOnHours: &hours},
					}}}}},
				PhysicalDisks: []models.PhysicalDisk{{
					ID:       ProxmoxPhysicalDiskSourceID("pve", "n1", "/dev/sda", "", ""),
					Instance: "pve", Node: "n1", DevPath: "/dev/sda", Model: "KINGSTON SA400", Serial: "SPENT-1",
					Type: tc.proxmoxType, Health: "PASSED", Wearout: 0, LastChecked: now,
				}},
			}
			registry := NewRegistry(nil)
			// Either source may refresh the row last.
			for i := 0; i < 2; i++ {
				registry.IngestSnapshot(snapshot)
				disks := registry.ListByType(ResourceTypePhysicalDisk)
				if len(disks) != 1 || disks[0].PhysicalDisk.DiskType != "sata" {
					t.Fatalf("want one merged sata row, got %+v", disks)
				}
				var level storagehealth.RiskLevel
				if risk := disks[0].PhysicalDisk.Risk; risk != nil {
					level = risk.Level
				}
				if level != tc.want {
					t.Fatalf("ingest %d: risk level = %q, want %q", i, level, tc.want)
				}
			}
		})
	}
}
