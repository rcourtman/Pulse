package ai

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestPatrolSeedDoesNotCallAnUnreadDiskEmpty(t *testing.T) {
	t.Parallel()
	const gib = int64(1) << 30
	now := time.Now()
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{
		VMs: []models.VM{
			{ID: "pve:pve1:100", VMID: 100, Name: "no-agent", Node: "pve1", Instance: "pve", Status: "running", Type: "qemu", Disk: models.Disk{Total: 32 * gib, Usage: -1}, LastSeen: now},
			{ID: "pve:pve1:101", VMID: 101, Name: "with-agent", Node: "pve1", Instance: "pve", Status: "running", Type: "qemu", Disk: models.Disk{Total: 100 * gib, Used: 40 * gib, Usage: 40}, LastSeen: now},
		},
		Storage: []models.Storage{
			{ID: "pve-pve1-usb", Name: "usb", Node: "pve1", Instance: "pve", Type: "dir", Status: "inactive", Enabled: true, LastSeen: now},
			{ID: "pve-pve1-local", Name: "local", Node: "pve1", Instance: "pve", Type: "dir", Status: "available", Enabled: true, Active: true, Total: 100 * gib, Used: 50 * gib, Usage: 50, LastSeen: now},
		},
	})
	ps := NewPatrolService(nil, nil)
	state := newPatrolRuntimeState(models.StateSnapshot{})
	state.readState = registry
	seed := ps.seedResourceInventoryState(state, nil, DefaultPatrolConfig(), now, false, nil)
	for name, want := range map[string]string{"no-agent": "| unknown | running |", "with-agent": "| 40% | running |", "usb": "| unknown | — | — |", "local": "| 50% |"} {
		row := ""
		for line := range strings.Lines(seed) {
			if strings.HasPrefix(line, "| "+name+" |") {
				row = line
			}
		}
		if !strings.Contains(row, want) {
			t.Errorf("%s: got %q, want %q", name, row, want)
		}
	}
}
