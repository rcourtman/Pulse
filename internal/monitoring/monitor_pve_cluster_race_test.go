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

// Connections are polled at the same time. One cluster's changed addresses are
// normalised, saved and dialled while another poll records its node status and
// background polls read its settings. Run with -race.
func TestClusterEndpointRefreshIsSafeWithOtherConnectionPolls(t *testing.T) {
	endpoints := func(ip string) []config.ClusterEndpoint {
		return []config.ClusterEndpoint{
			{NodeID: "node/a1", NodeName: "a1", Host: "https://127.0.0.1:1", IP: ip},
			{NodeID: "node/a2", NodeName: "a2", Host: "https://127.0.0.1:1", IP: ip},
		}
	}
	persistence := config.NewConfigPersistence(t.TempDir())
	m := &Monitor{
		config: &config.Config{PVEInstances: []config.PVEInstance{
			{Name: "a", Host: "https://127.0.0.1:1", IsCluster: true, ClusterName: "A", ClusterEndpoints: endpoints("127.0.0.9")},
			{Name: "b", Host: "https://127.0.0.1:1", IsCluster: true, ClusterName: "B", ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "b1"}, {NodeName: "b2"}}},
		}},
		state:       models.NewState(),
		pveClients:  map[string]PVEClientInterface{},
		persistence: persistence,
	}
	// A monitor's connections always come from the saved file.
	require.NoError(t, persistence.SaveNodesConfig(m.config.PVEInstances, nil, nil))
	nodes := []models.Node{{Name: "b1", Status: "online"}, {Name: "b2", Status: "offline"}}

	started := make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for first := true; ; first = false {
			m.updateClusterEndpointStatus("b", m.getInstanceConfig("b"), nil, nodes)
			for _, name := range []string{"a", "b"} {
				for _, endpoint := range m.getInstanceConfig(name).ClusterEndpoints {
					_ = endpoint.NodeIdentity
				}
			}
			if first {
				close(started)
			}
			select {
			case <-stop:
				return
			default:
			}
		}
	}()
	<-started
	for _, ip := range []string{"127.0.0.2", "127.0.0.3", "127.0.0.4"} {
		m.refreshClusterEndpoints("a", m.getInstanceConfig("a"), "A", endpoints(ip))
	}
	close(stop)
	<-done

	saved, err := persistence.LoadNodesConfig()
	require.NoError(t, err)
	require.Len(t, saved.PVEInstances, 2)
	require.Equal(t, "127.0.0.4", saved.PVEInstances[0].ClusterEndpoints[0].IP)
	require.NotEmpty(t, saved.PVEInstances[1].ClusterEndpoints[0].NodeIdentity)
	require.Contains(t, m.pveClients, "a")
}

// Listing connections in settings can store a cluster it has just detected
// while polls read that connection. Run with -race.
func TestEditConfigIsSafeWithPollReaders(t *testing.T) {
	m := &Monitor{config: &config.Config{PVEInstances: []config.PVEInstance{{Name: "a"}}}}

	started := make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for first := true; ; first = false {
			instance := m.getInstanceConfig("a")
			_ = m.pveNodeIdentityScope("a", instance)
			if first {
				close(started)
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
		m.EditConfig(func() {
			require.False(t, config.Mu.TryRLock(), "requests can read during an edit")
			instance := &m.config.PVEInstances[0]
			instance.IsCluster = true
			instance.ClusterName = "lab"
			instance.ClusterEndpoints = []config.ClusterEndpoint{{NodeName: "pve1"}}
		})
	}
	close(stop)
	<-done

	require.Equal(t, "lab", m.getInstanceConfig("a").ClusterName)
	edited := false
	(*Monitor)(nil).EditConfig(func() { edited = true })
	require.True(t, edited)
	require.True(t, config.Mu.TryLock(), "config.Mu is still held after an edit")
	config.Mu.Unlock()
}

// Requests read the connections under config.Mu alone while polls record what
// they found out about them. Run with -race.
func TestPollConfigWritesAreSafeWithRequestReaders(t *testing.T) {
	m := &Monitor{config: &config.Config{PVEInstances: []config.PVEInstance{
		{Name: "lab", Host: "https://pve1:8006", IsCluster: true, ClusterName: "lab", ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "pve1"}}},
		{Name: "single", Host: "https://pve9:8006"},
	}}}
	nodes := []models.Node{{Name: "pve1", Status: "online"}}

	started := make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for first := true; ; first = false {
			config.Mu.RLock()
			for i := range m.config.PVEInstances {
				_ = m.config.PVEInstances[i].DeepCopy()
			}
			config.Mu.RUnlock()
			if first {
				close(started)
			}
			select {
			case <-stop:
				return
			default:
			}
		}
	}()
	<-started
	for _, names := range [][]string{{"pve1"}, {"pve1", "pve2"}, {"pve1"}} {
		var endpoints []config.ClusterEndpoint
		for _, name := range names {
			endpoints = append(endpoints, config.ClusterEndpoint{NodeName: name})
		}
		for range 50 {
			require.True(t, m.storePVEClusterMembership("lab", "https://pve1:8006", "lab", endpoints))
			m.updateClusterEndpointStatus("lab", m.getInstanceConfig("lab"), nil, nodes)
		}
	}
	close(stop)
	<-done

	require.True(t, m.getInstanceConfig("lab").ClusterEndpoints[0].Online)
}

// Saving the discovery settings replaces them under config.Mu while polls
// check cluster addresses against them. Run with -race.
func TestDiscoverySettingsSaveIsSafeWithPolls(t *testing.T) {
	m := &Monitor{config: &config.Config{}}
	cluster := config.PVEInstance{
		Host: "https://192.0.2.1:8006", IsCluster: true,
		ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "pve2", IP: "192.0.2.2"}},
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for blocked := false; ; blocked = !blocked {
			discovery := config.DiscoveryConfig{}
			if blocked {
				discovery.SubnetBlocklist = []string{"198.51.100.0/24", "192.0.2.2/32"}
			}
			config.Mu.Lock()
			m.config.Discovery = discovery
			config.Mu.Unlock()
			select {
			case <-stop:
				return
			default:
			}
		}
	}()
	for range 300 {
		endpoints, _, _ := m.buildClusterClientEndpoints(cluster)
		require.Equal(t, cluster.Host, endpoints[0])
	}
	close(stop)
	<-done
}
