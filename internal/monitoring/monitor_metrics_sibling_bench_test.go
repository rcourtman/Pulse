package monitoring

import (
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

// clusteredGuestChartFixture is an estate of Proxmox clusters whose guests carry
// the source IDs the poller writes, so chart reads must look for history each
// guest recorded on its cluster's other nodes.
func clusteredGuestChartFixture(tb testing.TB, clusters, nodesPerCluster, guests int) (*Monitor, []GuestChartRequest) {
	tb.Helper()
	state := models.NewState()
	for c := 0; c < clusters; c++ {
		for n := 0; n < nodesPerCluster; n++ {
			name := fmt.Sprintf("pve-%d-%d", c, n)
			state.Nodes = append(state.Nodes, models.Node{
				ID: fmt.Sprintf("cluster-%d-%s", c, name), Name: name,
				Instance: fmt.Sprintf("cluster-%d", c), Status: "online",
			})
		}
	}
	requests := make([]GuestChartRequest, guests)
	for g := range requests {
		c := g % clusters
		instance, node, vmid := fmt.Sprintf("cluster-%d", c), fmt.Sprintf("pve-%d-%d", c, (g/clusters)%nodesPerCluster), 100+g/clusters
		id := makeGuestID(instance, node, vmid)
		state.VMs = append(state.VMs, models.VM{ID: id, VMID: vmid, Name: fmt.Sprintf("vm-%d", g), Node: node, Instance: instance, Status: "running"})
		requests[g] = GuestChartRequest{InMemoryKey: id, SQLResourceID: id}
	}
	adapter := unifiedresources.NewMonitorAdapter(nil)
	adapter.PopulateFromSnapshot(state.GetSnapshot())
	return &Monitor{state: state, resourceStore: adapter, metricsHistory: NewMetricsHistory(1000, 24*time.Hour)}, requests
}

var clusteredGuestChartMetrics = []string{"cpu", "memory", "memoryused", "disk", "diskread", "diskwrite", "netin", "netout"}

// BenchmarkClusteredGuestCharts reads the workload table's Trends history for a
// large clustered estate, from memory (1h) and from the store (24h).
func BenchmarkClusteredGuestCharts(b *testing.B) {
	b.Run("memory-1h/guests=2500", func(b *testing.B) {
		m, requests := clusteredGuestChartFixture(b, 5, 8, 2500)
		now := time.Now()
		for _, request := range requests {
			for _, metric := range clusteredGuestChartMetrics {
				for p := 0; p <= 60; p++ {
					m.metricsHistory.AddGuestMetric(request.InMemoryKey, metric, float64(p), now.Add(time.Duration(p-60)*time.Minute))
				}
			}
		}
		b.ReportAllocs()
		for b.Loop() {
			points := 0
			reader := m.NewGuestChartReader()
			for _, request := range requests {
				if !reader.VisitInMemoryGuestMetricsForChart("vm", request, time.Hour, clusteredGuestChartMetrics, func(_ string, p []MetricPoint) { points += len(p) }) {
					b.Fatal("history not read from memory")
				}
			}
			if points == 0 {
				b.Fatal("no points")
			}
		}
	})
	for _, nodes := range []int{8} {
		b.Run(fmt.Sprintf("store-24h/guests=30/nodes=%d", nodes), func(b *testing.B) {
			m, requests := clusteredGuestChartFixture(b, 1, nodes, 30)
			m.metricsStore = newChartBatchBenchMonitor(b).metricsStore
			now := time.Now().UTC().Truncate(time.Minute)
			for _, request := range requests {
				batch := make([]metrics.WriteMetric, 0, 1440*len(clusteredGuestChartMetrics))
				for i, metric := range clusteredGuestChartMetrics {
					for p := 0; p < 1440; p++ {
						batch = append(batch, metrics.WriteMetric{ResourceType: "vm", ResourceID: request.SQLResourceID, MetricType: metric,
							Value: float64((p*(i+3))%101) + 0.123, Timestamp: now.Add(time.Duration(p-1440) * time.Minute), Tier: metrics.TierMinute})
					}
				}
				m.metricsStore.WriteBatchSync(batch)
			}
			b.ReportAllocs()
			for b.Loop() {
				if got := m.GetGuestMetricsForChartBatch("vm", requests, 24*time.Hour, clusteredGuestChartMetrics...); len(got[requests[0].SQLResourceID]["cpu"]) == 0 {
					b.Fatal("no points")
				}
			}
		})
	}
}
