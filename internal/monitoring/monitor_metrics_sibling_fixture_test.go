package monitoring

import (
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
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
