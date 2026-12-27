package server

import (
	"os"
	"runtime/debug"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/memlimit"
	"github.com/rs/zerolog/log"
)

const (
	// memoryLimitHeadroomPercent is how much of the detected memory limit the
	// Go runtime may use. The remainder absorbs non-heap memory the GC cannot
	// control, such as mmap'd files and CGO allocations.
	memoryLimitHeadroomPercent = 90
	// minimumUsableMemoryLimit guards against nonsense limit values; below
	// this a soft limit would just make the GC thrash.
	minimumUsableMemoryLimit = int64(64 << 20)
)

// applyRuntimeMemoryLimit aligns the Go GC with the enclosing container or
// host memory limit so a capped service (Proxmox LXC, systemd MemoryMax,
// docker --memory, Kubernetes limits, small VMs) tightens garbage collection
// as it approaches the cap instead of growing until the kernel OOM-kills it.
// Without this the GC paces itself purely off GOGC and is blind to the limit.
//
// In Proxmox VE LXC containers on cgroup v2, memory.max is enforced on the
// parent /lxc/<vmid> cgroup above the container's /lxc/<vmid>/ns namespace
// root, so every visible memory.max inside the container reads "max" while
// lxcfs virtualizes /proc/meminfo MemTotal to the container limit (#1803).
// Taking the tightest bound across cgroup limits and /proc/meminfo MemTotal
// covers both cgroup-capped services and namespaced LXC containers.
// Best effort: any failure leaves the runtime untouched.
func applyRuntimeMemoryLimit() {
	if v := strings.TrimSpace(os.Getenv("GOMEMLIMIT")); v != "" {
		// The runtime already honors the explicit operator setting.
		log.Debug().Str("GOMEMLIMIT", v).Msg("runtime memory limit set from environment")
		return
	}

	limit, source, ok := memlimit.RuntimeLimit()
	if !ok {
		log.Debug().Msg("no cgroup or /proc/meminfo memory limit detected; leaving GC defaults")
		return
	}

	soft := limit / 100 * memoryLimitHeadroomPercent
	if soft < minimumUsableMemoryLimit {
		ev := log.Warn().
			Int64("memoryLimitBytes", limit).
			Str("limitSource", source)
		if source == "cgroup" {
			ev = ev.Int64("cgroupLimitBytes", limit)
		}
		ev.Msg("detected memory limit too small for a GC soft limit; leaving GC defaults")
		return
	}

	debug.SetMemoryLimit(soft)
	ev := log.Info().
		Int64("memoryLimitBytes", limit).
		Str("limitSource", source).
		Int64("goMemLimitBytes", soft)
	if source == "cgroup" {
		ev.Int64("cgroupLimitBytes", limit).Msg("aligned Go memory limit with cgroup memory limit")
		return
	}
	ev.Msg("aligned Go memory limit with /proc/meminfo MemTotal")
}
