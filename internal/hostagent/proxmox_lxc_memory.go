package hostagent

import (
	"context"
	"strconv"
	"strings"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Read only kernel counters for running guests already identified locally.
// This works with either inventory provider without widening helper privileges.
func (a *Agent) collectLXCMemory(ctx context.Context, inventory *agentshost.ProxmoxLXCInventory) {
	if inventory == nil || a.collector.GOOS() != "linux" {
		return
	}
	for i := range inventory.Containers {
		if ctx.Err() != nil || i >= agentshost.ProxmoxLXCMaxContainers {
			return
		}
		ct := &inventory.Containers[i]
		ct.Memory = a.readLXCMemory(ct.VMID)
	}
}

func (a *Agent) readLXCMemory(vmid int) *agentshost.LXCMemory {
	if vmid < 100 || vmid > 999999999 {
		return nil
	}
	root := proxmoxLXCCgroupRoot + "/" + strconv.Itoa(vmid) + "/memory."
	read := func(file string) string {
		raw, err := a.collector.ReadFile(root + file)
		if err != nil || len(raw) > 64*1024 {
			return ""
		}
		return strings.TrimSpace(string(raw))
	}
	// "max", missing controllers and malformed counters are unknown, never zero.
	number := func(s string) int64 {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil || v < 0 {
			return -1
		}
		return v
	}
	field := func(data, key string) int64 {
		for line := range strings.SplitSeq(data, "\n") {
			if value, ok := strings.CutPrefix(line, key+" "); ok {
				return number(strings.TrimSpace(value))
			}
		}
		return -1
	}
	limit := number(read("max"))
	if limit <= 0 {
		return nil
	}
	stat := read("stat")
	file, shared := field(stat, "file"), field(stat, "shmem")
	current := number(read("current"))
	swap, swapLimit := number(read("swap.current")), number(read("swap.max"))
	kills := field(read("events"), "oom_kill")
	if shared < 0 || file < shared || current < file-shared || swap < 0 || swapLimit < 0 || kills < 0 {
		return nil
	}
	return &agentshost.LXCMemory{
		ObservedAt: a.collector.Now().UTC(), CurrentBytes: current, LimitBytes: limit,
		FileCacheBytes: file - shared, SwapBytes: swap, SwapLimitBytes: swapLimit, OOMKills: kills,
	}
}
