package dockeragent

import (
	"math"
	"testing"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/rs/zerolog"
)

func TestCalculateContainerCPUPercent(t *testing.T) {
	t.Parallel()

	const containerID = "container-123456"
	newAgent := func(previous *cpuSample) *Agent {
		a := &Agent{
			logger:           zerolog.Nop(),
			prevContainerCPU: make(map[string]cpuSample),
		}
		if previous != nil {
			a.prevContainerCPU[containerID] = *previous
		}
		return a
	}
	cpuStats := func(totalUsage, systemUsage uint64, onlineCPUs uint32) containertypes.CPUStats {
		return containertypes.CPUStats{
			CPUUsage:    containertypes.CPUUsage{TotalUsage: totalUsage},
			SystemUsage: systemUsage,
			OnlineCPUs:  onlineCPUs,
		}
	}

	t.Run("manual delta across two calls", func(t *testing.T) {
		agent := newAgent(nil)
		agent.cpuCount = 2

		// First call: stores sample, returns 0
		stats1 := containertypes.StatsResponse{
			Read:     time.Now().Add(-time.Second),
			CPUStats: cpuStats(100, 1000, 2),
		}
		got := agent.calculateContainerCPUPercent(containerID, stats1, time.Time{})
		if got != 0 {
			t.Fatalf("first call: expected 0, got %f", got)
		}
		if _, ok := agent.prevContainerCPU[containerID]; !ok {
			t.Fatal("expected sample to be stored after first call")
		}

		// Second call: computes delta from stored sample
		stats2 := containertypes.StatsResponse{
			Read:     time.Now(),
			CPUStats: cpuStats(200, 2000, 2),
		}
		got = agent.calculateContainerCPUPercent(containerID, stats2, time.Time{})
		if got <= 0 {
			t.Fatalf("second call: expected percent > 0, got %f", got)
		}
	})

	t.Run("first manual sample returns zero", func(t *testing.T) {
		agent := newAgent(nil)
		stats := containertypes.StatsResponse{
			Read:        time.Now(),
			CPUStats:    cpuStats(100, 1000, 0),
			PreCPUStats: cpuStats(100, 1000, 0),
		}

		got := agent.calculateContainerCPUPercent(containerID, stats, time.Time{})
		if got != 0 {
			t.Fatalf("expected 0, got %f", got)
		}
		if _, ok := agent.prevContainerCPU[containerID]; !ok {
			t.Fatal("expected sample to be stored")
		}
	})

	t.Run("manual system delta uses previous sample", func(t *testing.T) {
		agent := newAgent(&cpuSample{
			totalUsage: 100, systemUsage: 1000, onlineCPUs: 2,
			read: time.Now().Add(-time.Second),
		})

		stats := containertypes.StatsResponse{
			Read:        time.Now(),
			CPUStats:    cpuStats(200, 2000, 0),
			PreCPUStats: cpuStats(200, 2000, 0),
		}

		got := agent.calculateContainerCPUPercent(containerID, stats, time.Time{})
		if got <= 0 {
			t.Fatalf("expected percent > 0, got %f", got)
		}
	})

	t.Run("manual time delta fallback", func(t *testing.T) {
		agent := newAgent(&cpuSample{
			totalUsage: 100, systemUsage: 1000, onlineCPUs: 0,
			read: time.Now().Add(-2 * time.Second),
		})
		agent.cpuCount = 4

		stats := containertypes.StatsResponse{
			Read:        time.Now(),
			CPUStats:    cpuStats(200, 1000, 0),
			PreCPUStats: cpuStats(200, 1000, 0),
		}

		got := agent.calculateContainerCPUPercent(containerID, stats, time.Time{})
		if got <= 0 {
			t.Fatalf("expected percent > 0, got %f", got)
		}
	})

	t.Run("counter reset uses current total", func(t *testing.T) {
		agent := newAgent(&cpuSample{
			totalUsage: 200, systemUsage: 1000, onlineCPUs: 2,
			read: time.Now().Add(-time.Second),
		})

		stats := containertypes.StatsResponse{
			Read:        time.Now(),
			CPUStats:    cpuStats(50, 1200, 2),
			PreCPUStats: cpuStats(50, 1200, 0),
		}

		got := agent.calculateContainerCPUPercent(containerID, stats, time.Time{})
		if got <= 0 {
			t.Fatalf("expected percent > 0, got %f", got)
		}
	})

	t.Run("no online CPUs returns zero", func(t *testing.T) {
		agent := newAgent(&cpuSample{
			totalUsage: 100, systemUsage: 1000, onlineCPUs: 0,
			read: time.Now().Add(-time.Second),
		})

		stats := containertypes.StatsResponse{
			Read:        time.Now(),
			CPUStats:    cpuStats(200, 1100, 0),
			PreCPUStats: cpuStats(200, 1100, 0),
		}

		if got := agent.calculateContainerCPUPercent(containerID, stats, time.Time{}); got != 0 {
			t.Fatalf("expected 0, got %f", got)
		}
	})

	t.Run("elapsed non-positive returns zero", func(t *testing.T) {
		now := time.Now()
		agent := newAgent(&cpuSample{
			totalUsage: 100, systemUsage: 1000, onlineCPUs: 2,
			read: now,
		})

		stats := containertypes.StatsResponse{
			Read:        now,
			CPUStats:    cpuStats(200, 900, 2),
			PreCPUStats: cpuStats(200, 900, 0),
		}

		if got := agent.calculateContainerCPUPercent(containerID, stats, time.Time{}); got != 0 {
			t.Fatalf("expected 0, got %f", got)
		}
	})

	t.Run("total delta zero returns zero", func(t *testing.T) {
		agent := newAgent(&cpuSample{
			totalUsage: 200, systemUsage: 1000, onlineCPUs: 2,
			read: time.Now().Add(-time.Second),
		})

		stats := containertypes.StatsResponse{
			Read:        time.Now(),
			CPUStats:    cpuStats(200, 1100, 2),
			PreCPUStats: cpuStats(200, 1100, 0),
		}

		if got := agent.calculateContainerCPUPercent(containerID, stats, time.Time{}); got != 0 {
			t.Fatalf("expected 0, got %f", got)
		}
	})

	t.Run("no valid delta returns zero", func(t *testing.T) {
		agent := newAgent(&cpuSample{
			totalUsage: 100, systemUsage: 1000, onlineCPUs: 0,
			read: time.Time{},
		})

		stats := containertypes.StatsResponse{
			Read:        time.Time{},
			CPUStats:    cpuStats(200, 1000, 0),
			PreCPUStats: containertypes.CPUStats{},
		}

		got := agent.calculateContainerCPUPercent(containerID, stats, time.Time{})
		if got != 0 {
			t.Fatalf("expected 0, got %f", got)
		}
	})

	t.Run("ignores stale precpu stats", func(t *testing.T) {
		agent := newAgent(nil)
		agent.cpuCount = 2

		// Even with valid-looking PreCPUStats, we use manual tracking.
		// First call stores sample and returns 0.
		stats := containertypes.StatsResponse{
			Read:        time.Now(),
			CPUStats:    cpuStats(200, 2000, 2),
			PreCPUStats: cpuStats(100, 1000, 0),
		}

		got := agent.calculateContainerCPUPercent(containerID, stats, time.Time{})
		if got != 0 {
			t.Fatalf("expected 0 on first call (manual tracking), got %f", got)
		}
	})

	t.Run("podman uses wall clock delta", func(t *testing.T) {
		now := time.Now()
		agent := newAgent(&cpuSample{
			totalUsage: 1_000_000_000, systemUsage: 1_000, onlineCPUs: 16,
			read: now.Add(-time.Second),
		})
		agent.runtime = RuntimePodman

		stats := containertypes.StatsResponse{
			Read:     now,
			CPUStats: cpuStats(1_250_000_000, 2_000, 16),
		}

		got := agent.calculateContainerCPUPercent(containerID, stats, time.Time{})
		if math.Abs(got-25.0) > 0.01 {
			t.Fatalf("expected podman cpu percent near 25.0, got %f", got)
		}
	})
}

func TestDecodeContainerStatsPayloadKeepsPodmanIntervalCounters(t *testing.T) {
	t.Parallel()
	payload := []byte(`{
		"read":"2026-04-09T12:00:00Z",
		"cpu_stats":{
			"cpu_usage":{"total_usage":123456789},
			"system_cpu_usage":987654321,
			"online_cpus":16,
			"cpu":0.32,
			"throttling_data":{}
		},
		"precpu_stats":{},
		"memory_stats":{"usage":1000,"limit":2000,"stats":{"cache":100}},
		"blkio_stats":{"io_service_bytes_recursive":[]}
	}`)

	stats, err := decodeContainerStatsPayload(payload)
	if err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}
	if stats.CPUStats.CPUUsage.TotalUsage != 123456789 {
		t.Fatalf("expected total usage 123456789, got %d", stats.CPUStats.CPUUsage.TotalUsage)
	}
	if !stats.Read.Equal(time.Date(2026, 4, 9, 12, 0, 0, 0, time.UTC)) || stats.CPUStats.OnlineCPUs != 16 || stats.MemoryStats.Usage != 1000 {
		t.Fatalf("compat percentage changed counter timestamp, host capacity or memory: %+v", stats)
	}
}
