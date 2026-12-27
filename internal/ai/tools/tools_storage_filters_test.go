package tools

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func storageToolText(t *testing.T, executor *PulseToolExecutor, args map[string]interface{}) (string, bool) {
	t.Helper()
	result, err := executor.ExecuteTool(context.Background(), "pulse_storage", args)
	if err != nil || len(result.Content) == 0 {
		t.Fatalf("pulse_storage %v: %v %+v", args, err, result)
	}
	return result.Content[0].Text, result.IsError
}

func storageFilterExecutor(snapshot models.StateSnapshot) (*PulseToolExecutor, *unifiedresources.ResourceRegistry) {
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	return NewPulseToolExecutor(ExecutorConfig{
		ReadState:               registry,
		UnifiedResourceProvider: &registryUnifiedQueryProvider{registry},
		DiskHealthProvider:      NewDiskHealthToolAdapter(registry),
	}), registry
}

func TestResourceDisksReturnsGuestFilesystems(t *testing.T) {
	now := time.Now().UTC()
	disk := models.Disk{Total: 100, Used: 97, Free: 3, Usage: 97, Mountpoint: "/data", Device: "/dev/sdb1", Type: "ext4"}
	executor, registry := storageFilterExecutor(models.StateSnapshot{
		Nodes:      []models.Node{{ID: "home-pve1", Name: "pve1", Instance: "home", Status: "online", LastSeen: now}},
		VMs:        []models.VM{{ID: "home:pve1:101", VMID: 101, Name: "db", Node: "pve1", Instance: "home", Status: "running", Type: "qemu", LastSeen: now, Disk: disk, Disks: []models.Disk{disk}}},
		Containers: []models.Container{{ID: "home:pve1:200", VMID: 200, Name: "dns", Node: "pve1", Instance: "home", Status: "running", Type: "lxc", LastSeen: now, Disks: []models.Disk{{Total: 100, Used: 5, Free: 95, Usage: 5, Mountpoint: "/"}}}},
	})
	canonicalID := registry.ListByType(unifiedresources.ResourceTypeVM)[0].ID
	for name, args := range map[string]map[string]interface{}{
		"no filter":     {},
		"canonical ID":  {"resource_id": canonicalID},
		"name":          {"resource_id": "db"},
		"VMID":          {"resource_id": "101"},
		"resource type": {"resource_type": "vm"},
		"minimum usage": {"min_usage": float64(90)},
	} {
		args["type"] = "resource_disks"
		text, isError := storageToolText(t, executor, args)
		if isError || !strings.Contains(text, `"/data"`) {
			t.Errorf("%s: the VM's full disk is missing: %s", name, text)
		}
		if name != "no filter" && strings.Contains(text, "dns") {
			t.Errorf("%s: the filter was ignored: %s", name, text)
		}
	}
	text, _ := storageToolText(t, executor, map[string]interface{}{"type": "resource_disks", "min_usage": float64(99)})
	if !strings.Contains(text, "No disk is at or above 99%") {
		t.Errorf("disks below the threshold read as missing disk data: %s", text)
	}
}

func TestRAIDStateFilterMatchesCombinedStates(t *testing.T) {
	now := time.Now().UTC()
	executor, _ := storageFilterExecutor(models.StateSnapshot{Hosts: []models.Host{{
		ID: "h1", Hostname: "nas", Status: "online", LastSeen: now, IntervalSeconds: 30,
		RAID: []models.HostRAIDArray{
			{Device: "/dev/md0", Level: "raid1", State: "clean, degraded, recovering", TotalDevices: 2, ActiveDevices: 1, WorkingDevices: 2, SpareDevices: 1, RebuildPercent: 12},
			{Device: "/dev/md1", Level: "raid1", State: "clean", TotalDevices: 2, ActiveDevices: 2, WorkingDevices: 2},
		},
	}}})
	for _, state := range []string{"degraded", "rebuilding", "recovering"} {
		text, _ := storageToolText(t, executor, map[string]interface{}{"type": "raid", "state": state})
		if !strings.Contains(text, "/dev/md0") || strings.Contains(text, "/dev/md1") {
			t.Errorf("state %q must return only the degraded array: %s", state, text)
		}
	}
	text, _ := storageToolText(t, executor, map[string]interface{}{"type": "raid", "state": "inactive"})
	if !strings.Contains(text, "/dev/md0") || strings.Contains(text, "No RAID arrays found") {
		t.Errorf("arrays in other states read as no arrays: %s", text)
	}
}
