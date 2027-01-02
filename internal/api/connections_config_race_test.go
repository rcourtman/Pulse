package api

import (
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// Saving a connection replaces the configured list while the connections page,
// the connection alerts and the agent install dialog read it.
func TestConnectionReadersDoNotRaceWithASave(t *testing.T) {
	pve := func(name string) []config.PVEInstance {
		return []config.PVEInstance{{Name: name, IsCluster: true, ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "node", IP: "10.0.0.1"}}}}
	}
	cfg := &config.Config{PVEInstances: pve("pve")}
	deployHandlers := newTestDeployHandlers(t, nil, nil)
	deployHandlers.config = cfg
	node := unifiedresources.NewNodeView(&unifiedresources.Resource{Proxmox: &unifiedresources.ProxmoxData{NodeName: "node", Instance: "pve"}})

	var monitor *monitoring.Monitor
	// Every save is followed by another read, so neither side runs alone.
	var reads atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 50 {
			before := reads.Load()
			monitor.EditConfig(func() {
				cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances = pve("pve"), []config.PBSInstance{{Name: "pbs"}}, []config.PMGInstance{{Name: "pmg"}}
			})
			for reads.Load() == before {
				runtime.Gosched()
			}
		}
	}()
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
		}
		inputs := buildAggregatorInputsWithRuntimeSources(t.Context(), cfg, nil, nil, aggregatorRuntimeSources{})
		if len(buildConnections(inputs)) == 0 {
			t.Error("no connections listed")
		}
		for range 100 {
			if _, ok := deployHandlers.clusterEndpointForNode(&node); !ok {
				t.Error("cluster endpoint not found")
			}
		}
		reads.Add(1)
	}
}
