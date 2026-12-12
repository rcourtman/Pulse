package hostagent

import (
	"context"
	"os"
	"strings"
	"testing"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

func TestCollectLXCMemory(t *testing.T) {
	files := map[string]string{
		"max": "8192\n", "current": "7900", "swap.current": "1023", "swap.max": "1024",
		"stat": "file 1700\nshmem 1600\n", "events": "oom 23\noom_kill 3\noom_group_kill 0\n",
	}
	a := Agent{collector: &mockCollector{readFileFn: func(name string) ([]byte, error) {
		key, ok := strings.CutPrefix(name, "/sys/fs/cgroup/lxc/130/memory.")
		if !ok {
			return nil, os.ErrNotExist
		}
		return []byte(files[key]), nil
	}}}
	inventory := &agentshost.ProxmoxLXCInventory{Containers: []agentshost.ProxmoxLXCContainer{{VMID: 130}, {VMID: 131}}}
	a.collectLXCMemory(context.Background(), inventory)
	m := inventory.Containers[0].Memory
	if m == nil || m.FileCacheBytes != 100 || m.OOMKills != 3 || m.CurrentBytes != 7900 ||
		m.SwapBytes != 1023 || m.ObservedAt.IsZero() || inventory.Containers[1].Memory != nil {
		t.Fatalf("unexpected samples: %+v / %+v", m, inventory.Containers[1].Memory)
	}
	for key, bad := range map[string]string{"max": "max", "swap.max": "max", "swap.current": "", "current": "-1", "stat": "file 100", "events": "oom 5"} {
		old := files[key]
		files[key] = bad
		if got := a.readLXCMemory(130); got != nil {
			t.Errorf("%s=%q should make reading unavailable, got %+v", key, bad, got)
		}
		files[key] = old
	}
}
