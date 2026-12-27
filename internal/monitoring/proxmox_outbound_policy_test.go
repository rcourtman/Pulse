package monitoring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/stretchr/testify/require"
)

// localhost stands in for a name that was a permitted address when an
// organization saved it and resolves to this server when it is polled.
func TestProxmoxPollingKeepsSavedOutboundPolicy(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer server.Close()
	host := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	m := &Monitor{config: &config.Config{}, pollTimeout: 2 * time.Second}

	poll := func(policy securityutil.ConnectionOutboundPolicy) map[string]error {
		pve := config.PVEInstance{
			Name: "node", Host: host, TokenName: "a@pve!b", TokenValue: "c", OutboundPolicy: policy, IsCluster: true,
			ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "member", Host: host, IPOverride: host}},
		}
		pbsInstance := config.PBSInstance{Name: "node", Host: host, TokenName: "a@pbs!b", TokenValue: "c", OutboundPolicy: policy}
		results := map[string]error{}

		client, err := m.newPVEPollingClient(context.Background(), &pve, 2*time.Second)
		require.NoError(t, err)
		_, results["pve"] = client.GetNodes(context.Background())

		cluster := proxmox.NewClusterClient("node", config.CreateProxmoxConfig(&pve), []string{host}, nil)
		_, results["cluster"] = cluster.GetNodes(context.Background())

		_, results["member storage"] = m.fetchNodeStorageFallback(context.Background(), &pve, "member")

		backup, err := m.newPBSPollingClient(context.Background(), &pbsInstance)
		require.NoError(t, err)
		_, results["pbs"] = backup.GetDatastores(context.Background())
		return results
	}

	for name, err := range poll(securityutil.ConnectionOutboundTenantLAN) {
		require.Error(t, err, name)
	}
	require.Zero(t, requests.Load(), "an organization's connection reached this server's own address")
	for name, err := range poll("") {
		require.NoError(t, err, name)
	}
	require.NotZero(t, requests.Load())
}

func TestReportedClusterMemberURLIsNotKept(t *testing.T) {
	_, endpoints, ok := clusterEndpointsFromStatus(proxmox.ClientConfig{Host: "https://192.0.2.1:8006"}, nil, []proxmox.ClusterStatus{
		{Type: "cluster", Name: "lab"},
		{Type: "node", ID: "node/a", Name: "a", IP: "192.0.2.1", Online: 1},
		{Type: "node", ID: "node/b", Name: "b", IP: "http://127.0.0.1/admin", Online: 1},
	})
	require.True(t, ok)
	require.Len(t, endpoints, 2)
	require.Equal(t, "192.0.2.1", endpoints[0].IP)
	require.Empty(t, endpoints[1].IP)
}

// The SSH key is the instance's and ssh resolves names itself, so a connection
// under an organization's limits is not collected over SSH at any address.
func TestTemperatureSSHIsLeftToInstanceManagedConnections(t *testing.T) {
	for policy, wantCollected := range map[securityutil.ConnectionOutboundPolicy]bool{"": true, securityutil.ConnectionOutboundTenantLAN: false} {
		m, target, runner, _ := temperatureCadenceFixture(t, 30, 4*time.Minute, false)
		target.Host = "https://192.168.77.10:8006"
		m.collectNodeTemperatureData(context.Background(), target.Instance, &config.PVEInstance{Name: target.Instance, OutboundPolicy: policy}, proxmox.Node{Node: target.Name}, &target, nil, "online")
		require.Equal(t, wantCollected, runner.callCount > 0, "policy %q", policy)
	}
}
