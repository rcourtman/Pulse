package config

import (
	"context"
	"errors"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/pkg/tlsutil"
	"github.com/stretchr/testify/require"
)

func TestProxmoxClientsKeepSavedOutboundPolicy(t *testing.T) {
	dials := func(policy securityutil.ConnectionOutboundPolicy) map[string]tlsutil.DialContextFunc {
		return map[string]tlsutil.DialContextFunc{
			"pve": CreateProxmoxConfig(&PVEInstance{Host: "192.0.2.1", OutboundPolicy: policy}).DialContext,
			"pbs": CreatePBSConfig(&PBSInstance{Host: "192.0.2.1", OutboundPolicy: policy}).DialContext,
			"pmg": CreatePMGConfig(&PMGInstance{Host: "192.0.2.1", OutboundPolicy: policy}).DialContext,
		}
	}
	for product, dial := range dials("") {
		require.Nil(t, dial, "%s: an instance-managed connection must keep the ordinary dialer", product)
	}
	for _, policy := range []securityutil.ConnectionOutboundPolicy{
		securityutil.ConnectionOutboundTenantLAN, securityutil.ConnectionOutboundTenantPublic, "unknown",
	} {
		for product, dial := range dials(policy) {
			require.NotNil(t, dial, "%s under %q", product, policy)
			for _, address := range []string{"127.0.0.1:1", "[::1]:1", "169.254.169.254:80", "localhost:1"} {
				_, err := dial(context.Background(), "tcp", address)
				require.True(t, errors.Is(err, securityutil.ErrTenantOutboundDestination), "%s under %q dialed %s: %v", product, policy, address, err)
			}
		}
	}
}

func TestProxmoxOutboundPolicySurvivesReload(t *testing.T) {
	persistence := NewConfigPersistence(t.TempDir())
	require.NoError(t, persistence.SaveNodesConfig(
		[]PVEInstance{{Name: "a", Host: "https://192.0.2.1:8006", OutboundPolicy: securityutil.ConnectionOutboundTenantLAN}, {Name: "b", Host: "https://192.0.2.2:8006"}},
		[]PBSInstance{{Name: "c", Host: "https://192.0.2.3:8007", OutboundPolicy: securityutil.ConnectionOutboundTenantPublic}},
		[]PMGInstance{{Name: "d", Host: "https://192.0.2.4:8006", OutboundPolicy: securityutil.ConnectionOutboundTenantLAN}},
	))
	nodes, err := persistence.LoadNodesConfig()
	require.NoError(t, err)
	require.Equal(t, securityutil.ConnectionOutboundTenantLAN, nodes.PVEInstances[0].OutboundPolicy)
	require.Empty(t, nodes.PVEInstances[1].OutboundPolicy)
	require.Equal(t, securityutil.ConnectionOutboundTenantPublic, nodes.PBSInstances[0].OutboundPolicy)
	require.Equal(t, securityutil.ConnectionOutboundTenantLAN, nodes.PMGInstances[0].OutboundPolicy)
}

func TestConsolidationKeepsNarrowerOutboundPolicy(t *testing.T) {
	cluster := func(name, host string, policy securityutil.ConnectionOutboundPolicy) PVEInstance {
		return PVEInstance{Name: name, Host: host, IsCluster: true, ClusterName: "lab", OutboundPolicy: policy, ClusterEndpoints: []ClusterEndpoint{
			{NodeName: "pve1", Host: "https://pve1:8006", IP: "192.0.2.1"}, {NodeName: "pve2", Host: "https://pve2:8006", IP: "192.0.2.2"},
		}}
	}
	const lan, public = securityutil.ConnectionOutboundTenantLAN, securityutil.ConnectionOutboundTenantPublic
	for _, tc := range []struct {
		first, second, want securityutil.ConnectionOutboundPolicy
	}{
		{"", "", ""}, {"", lan, lan}, {lan, "", lan}, {lan, public, public}, {public, lan, public},
	} {
		merged, changed := ConsolidatePVEInstances([]PVEInstance{
			cluster("a", "https://192.0.2.1:8006", tc.first), cluster("b", "https://192.0.2.2:8006", tc.second),
		})
		require.True(t, changed)
		require.Len(t, merged, 1)
		require.Equal(t, tc.want, merged[0].OutboundPolicy, "%q with %q", tc.first, tc.second)
	}
}

func TestReportedClusterMemberAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"192.0.2.1": "192.0.2.1", " 192.0.2.1 ": "192.0.2.1", "fd00::1": "fd00::1", "192.0.2.1:8006": "192.0.2.1:8006", "pve1": "pve1", "": "",
		"http://192.0.2.1": "", "192.0.2.1/admin": "", "a@192.0.2.1": "", "192.0.2.1?x": "", "192.0.2.1#x": "", `192.0.2.1\x`: "", "192.0.2.1 x": "",
	} {
		require.Equal(t, want, ReportedClusterMemberAddress(raw), "reported %q", raw)
	}
}
