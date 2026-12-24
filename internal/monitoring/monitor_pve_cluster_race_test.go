package monitoring

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/require"
)

// Replication and other background polls read a connection's settings while the
// main poll records which cluster nodes are online. Run with -race.
func TestClusterEndpointStatusUpdateIsSafeWithBackgroundReaders(t *testing.T) {
	const instance = "cluster"
	m := &Monitor{config: &config.Config{PVEInstances: []config.PVEInstance{{
		Name:             instance,
		IsCluster:        true,
		ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "pve1"}, {NodeName: "pve2"}},
	}}}}
	nodes := []models.Node{{Name: "pve1", Status: "online"}, {Name: "pve2", Status: "offline"}}

	started := make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		close(started)
		for {
			for _, endpoint := range m.getInstanceConfig(instance).ClusterEndpoints {
				_ = endpoint.Online
			}
			select {
			case <-stop:
				return
			default:
			}
		}
	}()
	<-started
	for i := 0; i < 200; i++ {
		m.updateClusterEndpointStatus(instance, m.getInstanceConfig(instance), nil, nodes)
	}
	close(stop)
	<-done

	endpoints := m.getInstanceConfig(instance).ClusterEndpoints
	require.True(t, endpoints[0].Online)
	require.False(t, endpoints[0].LastSeen.IsZero())
	require.False(t, endpoints[1].Online)
}
