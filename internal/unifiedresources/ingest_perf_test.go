package unifiedresources

import (
	"reflect"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestUniqueStringsParity(t *testing.T) {
	t.Parallel()

	cases := [][]string{
		nil,
		{},
		{"  "},
		{"  alpha  "},
		{"a", " b ", "a", "", "c", "b"},
		{"1", "2", "3", "4", "5", "6", "7", "8", "9", "2", "10"},
	}
	for _, input := range cases {
		got := uniqueStrings(input)
		if got == nil {
			t.Fatalf("uniqueStrings(%v) returned nil slice", input)
		}
		seen := make(map[string]struct{})
		want := make([]string, 0, len(input))
		for _, v := range input {
			v = trimAndCollapseTest(v)
			if v == "" {
				continue
			}
			if _, ok := seen[v]; !ok {
				seen[v] = struct{}{}
				want = append(want, v)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("uniqueStrings(%v) = %v, want %v", input, got, want)
		}
	}
}

func trimAndCollapseTest(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}

func TestProxmoxGuestLifecycleCapabilitiesParityAndIsolation(t *testing.T) {
	t.Parallel()

	caps := proxmoxGuestLifecycleCapabilities("vm", "qemu", "running", false, "")
	if len(caps) != 3 || caps[0].Name != "shutdown" || caps[1].Name != "reboot" || caps[2].Name != "stop" {
		t.Fatalf("unexpected vm running caps: %+v", caps)
	}
	caps[0].Name = "mutated"
	caps2 := proxmoxGuestLifecycleCapabilities("vm", "qemu", "running", false, "")
	if caps2[0].Name != "shutdown" {
		t.Fatalf("template corrupted across calls: %+v", caps2)
	}

	if got := proxmoxGuestLifecycleCapabilities("lxc", "lxc", "stopped", false, ""); len(got) != 1 || got[0].Name != "start" {
		t.Fatalf("unexpected lxc stopped caps: %+v", got)
	}
	if got := proxmoxGuestLifecycleCapabilities("vm", "custom", "online", false, ""); len(got) != 3 || got[0].Platform != "custom" {
		t.Fatalf("unexpected custom platform caps: %+v", got)
	}
	if got := proxmoxGuestLifecycleCapabilities("vm", "qemu", "running", true, ""); got != nil {
		t.Fatalf("expected nil for template, got %+v", got)
	}
}

func TestBuildVMMetricPayloadSlabFields(t *testing.T) {
	t.Parallel()

	mem := models.Memory{Used: 2048, Total: 4096, Usage: 50}
	disk := models.Disk{Used: 10000, Total: 20000, Usage: 50}
	payload := buildVMMetricPayloadInto(0.25, mem, disk, 100, 200, 300, 400, models.IORateValidity{}, SourceProxmox, nil)
	if payload == nil || payload.CPU == nil || payload.Memory == nil || payload.Disk == nil {
		t.Fatalf("missing core metrics: %+v", payload)
	}
	if *payload.Memory.Used != 2048 || *payload.Memory.Total != 4096 {
		t.Fatalf("memory pointers=%v/%v", *payload.Memory.Used, *payload.Memory.Total)
	}
	if *payload.Disk.Used != 10000 || *payload.Disk.Total != 20000 {
		t.Fatalf("disk pointers=%v/%v", *payload.Disk.Used, *payload.Disk.Total)
	}
}
