package configapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/stretchr/testify/require"
)

const tenantLAN = securityutil.ConnectionOutboundTenantLAN

func tenantLANContext() context.Context {
	return securityutil.WithTenantOutboundPolicy(context.Background(), securityutil.TenantOutboundPolicy{AllowPrivateNetworks: true})
}

func nodeRequest(ctx context.Context, handle http.HandlerFunc, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handle(rec, httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx))
	return rec
}

func TestAddedConnectionsRecordOutboundPolicy(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		ctx  context.Context
		want securityutil.ConnectionOutboundPolicy
	}{"organization": {tenantLANContext(), tenantLAN}, "instance": {context.Background(), ""}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg := &config.Config{DataPath: t.TempDir()}
			h := newTestConfigHandlers(t, cfg)
			for i, product := range []string{"pve", "pbs", "pmg"} {
				// A policy named in the request is never the caller's to choose.
				body := fmt.Sprintf(`{"type":%q,"name":"test-%s","host":"192.168.77.%d","tokenName":"a@pve!b","tokenValue":"c","outboundPolicy":"tenant-public","OutboundPolicy":"tenant-public"}`, product, product, 10+i)
				rec := nodeRequest(tc.ctx, h.HandleAddNode, http.MethodPost, "/api/config/nodes", body)
				require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
			}
			require.Equal(t, tc.want, cfg.PVEInstances[0].OutboundPolicy)
			require.Equal(t, tc.want, cfg.PBSInstances[0].OutboundPolicy)
			require.Equal(t, tc.want, cfg.PMGInstances[0].OutboundPolicy)

			rec := nodeRequest(tc.ctx, h.HandleGetNodes, http.MethodGet, "/api/config/nodes", "")
			require.NotContains(t, strings.ToLower(rec.Body.String()), "outboundpolicy")
		})
	}
}

func TestEditedConnectionsKeepOrReplaceOutboundPolicy(t *testing.T) {
	t.Parallel()
	const sameHost, newHost = "https://192.168.77.10:8006", "https://192.168.77.99:8006"
	credential := `"tokenName":"a@pve!b","tokenValue":"new"`
	for _, tc := range []struct {
		name        string
		ctx         context.Context
		saved, want securityutil.ConnectionOutboundPolicy
		body        string
	}{
		{"organization leaves an instance connection's address", tenantLANContext(), "", "", `{"name":"renamed","host":"` + sameHost + `"}`},
		{"organization changes an instance connection's address", tenantLANContext(), "", tenantLAN, `{"host":"` + newHost + `",` + credential + `}`},
		{"organization edits its own connection", tenantLANContext(), securityutil.ConnectionOutboundTenantPublic, tenantLAN, `{"name":"renamed"}`},
		{"instance administrator confirms the address", context.Background(), tenantLAN, "", `{"host":"` + sameHost + `"}`},
		{"instance administrator changes something else", context.Background(), tenantLAN, tenantLAN, `{"name":"renamed"}`},
		{"a request cannot name a policy", context.Background(), tenantLAN, tenantLAN, `{"outboundPolicy":"","OutboundPolicy":""}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := &config.Config{
				DataPath:     t.TempDir(),
				PVEInstances: []config.PVEInstance{{Name: "node", Host: sameHost, TokenName: "a@pve!b", TokenValue: "c", OutboundPolicy: tc.saved}},
				PBSInstances: []config.PBSInstance{{Name: "node", Host: sameHost, TokenName: "a@pve!b", TokenValue: "c", OutboundPolicy: tc.saved}},
				PMGInstances: []config.PMGInstance{{Name: "node", Host: sameHost, TokenName: "a@pve!b", TokenValue: "c", OutboundPolicy: tc.saved}},
			}
			h := newTestConfigHandlers(t, cfg)
			for _, product := range []string{"pve", "pbs", "pmg"} {
				rec := nodeRequest(tc.ctx, h.HandleUpdateNode, http.MethodPut, "/api/config/nodes/"+product+"-0", tc.body)
				require.Equal(t, http.StatusOK, rec.Code, "%s: %s", product, rec.Body.String())
			}
			require.Equal(t, tc.want, cfg.PVEInstances[0].OutboundPolicy)
			require.Equal(t, tc.want, cfg.PBSInstances[0].OutboundPolicy)
			require.Equal(t, tc.want, cfg.PMGInstances[0].OutboundPolicy)
		})
	}
}

func TestOrganizationClusterMemberAddressRecordsOutboundPolicy(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir(), PVEInstances: []config.PVEInstance{{
		Name: "lab", Host: "https://192.168.77.10:8006", TokenName: "a@pve!b", TokenValue: "c", IsCluster: true, ClusterName: "lab",
		ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "pve1", Host: "https://pve1:8006", IP: "192.168.77.10"}, {NodeName: "pve2", Host: "https://pve2:8006", IP: "192.168.77.11"}},
	}}}
	h := newTestConfigHandlers(t, cfg)
	rec := nodeRequest(tenantLANContext(), h.HandleUpdateNode, http.MethodPut, "/api/config/nodes/pve-0",
		`{"tokenName":"a@pve!b","tokenValue":"new","clusterEndpointOverrides":[{"nodeName":"pve2","ipOverride":"192.168.77.50"}]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "192.168.77.50", cfg.PVEInstances[0].ClusterEndpoints[1].IPOverride)
	require.Equal(t, tenantLAN, cfg.PVEInstances[0].OutboundPolicy)
}

// localhost stands in for a name that was a permitted address when an
// organization saved it and resolves to this server now.
func TestSavedConnectionTestKeepsOutboundPolicy(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/version") {
			_, _ = w.Write([]byte(`{"data":{"version":"8.0","release":"1"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer server.Close()
	host := strings.Replace(server.URL, "127.0.0.1", "localhost", 1)

	for _, policy := range []securityutil.ConnectionOutboundPolicy{tenantLAN, ""} {
		cfg := &config.Config{
			DataPath:     t.TempDir(),
			PVEInstances: []config.PVEInstance{{Name: "node", Host: host, TokenName: "a@pve!b", TokenValue: "c", OutboundPolicy: policy}},
			PBSInstances: []config.PBSInstance{{Name: "node", Host: host, TokenName: "a@pbs!b", TokenValue: "c", OutboundPolicy: policy}},
			PMGInstances: []config.PMGInstance{{Name: "node", Host: host, TokenName: "a@pmg!b", TokenValue: "c", OutboundPolicy: policy}},
		}
		h := newTestConfigHandlers(t, cfg)
		for _, product := range []string{"pve", "pbs", "pmg"} {
			before := requests.Load()
			rec := nodeRequest(context.Background(), h.HandleTestNode, http.MethodPost, "/api/config/nodes/"+product+"-0/test", "")
			if policy == "" {
				require.Equal(t, http.StatusOK, rec.Code, "%s: %s", product, rec.Body.String())
				continue
			}
			require.Equal(t, http.StatusBadRequest, rec.Code, "%s: %s", product, rec.Body.String())
			require.Equal(t, before, requests.Load(), "%s reached this server's own address", product)
		}
	}
}

// A monitored server names its cluster's members, so an organization's own
// server could name an address the organization may not use. Pulse must not
// contact it, and the rest of the cluster must keep working.
func TestClusterMemberOnRefusedAddressIsUnavailableWhileOthersWork(t *testing.T) {
	t.Parallel()
	var refusedAddressRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Host, "10.1.1.") {
			refusedAddressRequests.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api2/json/cluster/status" {
			_, _ = w.Write([]byte(`{"data":[{"type":"cluster","name":"lab"},
				{"type":"node","id":"node/a","name":"a","ip":"10.1.1.1","online":1},
				{"type":"node","id":"node/b","name":"b","ip":"10.1.1.2","online":1},
				{"type":"node","id":"node/c","name":"c","ip":"127.0.0.1","online":1},
				{"type":"node","id":"node/d","name":"d","ip":"http://127.0.0.1/admin","online":1}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer server.Close()
	address, err := url.Parse(server.URL)
	require.NoError(t, err)

	policyDial := config.ConnectionDialContext(tenantLAN)
	clientConfig := proxmox.ClientConfig{
		Host: "http://10.1.1.1:" + address.Port(), TokenName: "a@pve!b", TokenValue: "c", Timeout: 5 * time.Second,
		DialContext: func(ctx context.Context, network, target string) (net.Conn, error) {
			if strings.HasPrefix(target, "10.1.1.") {
				return (&net.Dialer{}).DialContext(ctx, network, address.Host)
			}
			return policyDial(ctx, network, target)
		},
	}
	isCluster, name, endpoints := defaultDetectPVECluster(context.Background(), clientConfig, "a", nil)
	require.True(t, isCluster)
	require.Equal(t, "lab", name)
	require.Len(t, endpoints, 4)
	reachable := map[string]bool{}
	for _, endpoint := range endpoints {
		reachable[endpoint.NodeName] = *endpoint.PulseReachable
	}
	require.Equal(t, map[string]bool{"a": true, "b": true, "c": false, "d": false}, reachable)
	require.Empty(t, endpoints[3].IP, "a URL was saved as a member's address")
	require.Zero(t, refusedAddressRequests.Load(), "the refused member address was contacted")
}

// Transport, DNS, and outbound-policy failures never reached a Proxmox API,
// even when the endpoint port or hostname contains "401"/"403" or the local
// dial error contains "permission". Only an observed HTTP auth denial from
// the Proxmox API may mark a cluster member reachable.
func TestValidateNodeAPI_DialErrorsWithAuthLikeDigitsStayUnavailable(t *testing.T) {
	t.Parallel()
	policyDial := config.ConnectionDialContext(tenantLAN)

	for _, tc := range []struct {
		name string
		host string
		node proxmox.ClusterStatus
		dial func(context.Context, string, string) (net.Conn, error)
	}{
		{
			name: "refused loopback on port containing 403",
			host: "http://10.1.1.1:40312",
			node: proxmox.ClusterStatus{Name: "c", IP: "127.0.0.1", Online: 1},
			dial: policyDial,
		},
		{
			name: "refused loopback on port containing 401",
			host: "http://10.1.1.1:40123",
			node: proxmox.ClusterStatus{Name: "c", IP: "127.0.0.1", Online: 1},
			dial: policyDial,
		},
		{
			name: "hostname containing 403",
			host: "http://10.1.1.1:8006",
			node: proxmox.ClusterStatus{Name: "node403", Online: 1},
			dial: func(_ context.Context, _, _ string) (net.Conn, error) {
				return nil, errors.New("dial tcp: lookup node403: no such host")
			},
		},
		{
			name: "local dial error mentioning permission",
			host: "http://10.1.1.1:8006",
			node: proxmox.ClusterStatus{Name: "pve-denied", IP: "10.1.1.9", Online: 1},
			dial: func(_ context.Context, _, _ string) (net.Conn, error) {
				return nil, errors.New("dial tcp 10.1.1.9:8006: connect: permission denied")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := proxmox.ClientConfig{
				Host:        tc.host,
				TokenName:   "a@pve!b",
				TokenValue:  "c",
				Timeout:     2 * time.Second,
				DialContext: tc.dial,
			}
			valid, _, reason := validateNodeAPI(context.Background(), tc.node, cfg, "")
			require.False(t, valid, "non-HTTP error must not count as a Proxmox auth denial")
			require.NotEmpty(t, reason)
		})
	}

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprintf("observed HTTP %d counts as reachable Proxmox API", status), func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			defer srv.Close()
			parsed, err := url.Parse(srv.URL)
			require.NoError(t, err)
			cfg := proxmox.ClientConfig{
				Host:       srv.URL,
				TokenName:  "a@pve!b",
				TokenValue: "c",
				Timeout:    2 * time.Second,
			}
			node := proxmox.ClusterStatus{Name: "pve-restricted", IP: parsed.Hostname(), Online: 1}
			valid, _, reason := validateNodeAPI(context.Background(), node, cfg, "")
			require.True(t, valid, "real Proxmox HTTP %d denial should keep member discoverable (reason=%q)", status, reason)
			require.Empty(t, reason)
		})
	}
}

func TestConnectionLeavingItsAgentIsCheckedAsANewAddress(t *testing.T) {
	t.Parallel()
	const permitted, refused = "https://192.168.77.10:8006", "https://127.0.0.1:8006"
	for _, tc := range []struct {
		name, host string
		ctx        context.Context
		status     int
		agent      string
		want       securityutil.ConnectionOutboundPolicy
	}{
		{"organization, refused address", refused, tenantLANContext(), http.StatusForbidden, "agent-1", ""},
		{"organization, permitted address", permitted, tenantLANContext(), http.StatusOK, "", tenantLAN},
		{"instance administrator", refused, context.Background(), http.StatusOK, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := &config.Config{
				DataPath:     t.TempDir(),
				PVEInstances: []config.PVEInstance{{Name: "node", Host: tc.host, TokenName: "a@pve!b", TokenValue: "c", ProxyAgentID: "agent-1"}},
				PBSInstances: []config.PBSInstance{{Name: "node", Host: tc.host, TokenName: "a@pbs!b", TokenValue: "c", ProxyAgentID: "agent-1"}},
			}
			h := newTestConfigHandlers(t, cfg)
			for _, product := range []string{"pve", "pbs"} {
				rec := nodeRequest(tc.ctx, h.HandleUpdateNode, http.MethodPut, "/api/config/nodes/"+product+"-0", `{"proxyAgentId":""}`)
				require.Equal(t, tc.status, rec.Code, "%s: %s", product, rec.Body.String())
			}
			require.Equal(t, tc.agent, cfg.PVEInstances[0].ProxyAgentID)
			require.Equal(t, tc.agent, cfg.PBSInstances[0].ProxyAgentID)
			require.Equal(t, tc.want, cfg.PVEInstances[0].OutboundPolicy)
			require.Equal(t, tc.want, cfg.PBSInstances[0].OutboundPolicy)
		})
	}
	live := &config.Config{
		PVEInstances: []config.PVEInstance{{Host: permitted, ProxyAgentID: "agent-1"}},
		PBSInstances: []config.PBSInstance{{Host: permitted, ProxyAgentID: "agent-1"}},
	}
	pve, pbs := []config.PVEInstance{{Host: permitted}}, []config.PBSInstance{{Host: permitted}}
	applyRegistrationOutboundPolicy(tenantLANContext(), live, pve, pbs)
	require.Equal(t, tenantLAN, pve[0].OutboundPolicy)
	require.Equal(t, tenantLAN, pbs[0].OutboundPolicy)
}

func TestTenantImportRecordsOutboundPolicy(t *testing.T) {
	t.Parallel()
	archive := func() *config.ExportData {
		return &config.ExportData{
			Nodes: config.NodesConfig{
				PVEInstances: []config.PVEInstance{{Name: "a"}, {Name: "b", OutboundPolicy: securityutil.ConnectionOutboundTenantPublic}},
				PBSInstances: []config.PBSInstance{{Name: "c"}},
				PMGInstances: []config.PMGInstance{{Name: "d"}},
			},
			Email: notifications.EmailConfig{SMTPHost: "192.0.2.1"},
		}
	}
	tenant := archive()
	applyTenantImportOutboundPolicy(tenantLANContext(), tenant)
	for _, instance := range tenant.Nodes.PVEInstances {
		require.Equal(t, tenantLAN, instance.OutboundPolicy)
	}
	require.Equal(t, tenantLAN, tenant.Nodes.PBSInstances[0].OutboundPolicy)
	require.Equal(t, tenantLAN, tenant.Nodes.PMGInstances[0].OutboundPolicy)
	require.Equal(t, tenantLAN, tenant.Email.OutboundPolicy)

	instance := archive()
	applyTenantImportOutboundPolicy(context.Background(), instance)
	require.Equal(t, archive(), instance)
}

func TestRegistrationRecordsOutboundPolicyOnlyForNewAddresses(t *testing.T) {
	t.Parallel()
	const saved = "https://192.168.77.10:8006"
	live := &config.Config{
		PVEInstances: []config.PVEInstance{{Name: "kept", Host: saved}, {Name: "cluster", Host: "https://192.168.77.20:8006", IsCluster: true,
			ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "m", Host: "https://m:8006", IP: "192.168.77.21"}}}},
		PBSInstances: []config.PBSInstance{{Name: "kept", Host: "https://192.168.77.30:8007"}},
	}
	staged := func() ([]config.PVEInstance, []config.PBSInstance) {
		pve := append(clonePVEInstancesForStaging(live.PVEInstances), config.PVEInstance{Name: "new", Host: "https://192.168.77.40:8006"})
		pve[0].Name, pve[0].TokenValue = "renamed", "rotated"
		pve[1].ClusterEndpoints[0].IPOverride = "192.168.77.22"
		return pve, append(clonePBSInstancesForStaging(live.PBSInstances), config.PBSInstance{Name: "new", Host: "https://192.168.77.41:8007"})
	}
	pve, pbs := staged()
	applyRegistrationOutboundPolicy(tenantLANContext(), live, pve, pbs)
	require.Empty(t, pve[0].OutboundPolicy, "a token rotation changed a connection's policy")
	require.Equal(t, tenantLAN, pve[1].OutboundPolicy, "a new member address was recorded without a policy")
	require.Equal(t, tenantLAN, pve[2].OutboundPolicy)
	require.Empty(t, pbs[0].OutboundPolicy)
	require.Equal(t, tenantLAN, pbs[1].OutboundPolicy)

	pve, pbs = staged()
	applyRegistrationOutboundPolicy(context.Background(), live, pve, pbs)
	require.Empty(t, pve[2].OutboundPolicy)
	require.Empty(t, pbs[1].OutboundPolicy)

	h := newTestConfigHandlers(t, &config.Config{DataPath: t.TempDir(), PVEInstances: []config.PVEInstance{{Name: "local", Host: "https://127.0.0.1:8006"}}})
	require.Nil(t, h.registrationDialContext(context.Background(), "https://127.0.0.1:9"))
	require.Nil(t, h.registrationDialContext(tenantLANContext(), "https://127.0.0.1:8006"), "a saved connection's own address stays reachable")
	h = newTestConfigHandlers(t, &config.Config{DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{{Name: "proxied", Host: "https://127.0.0.1:8006", ProxyAgentID: "agent-1"}},
		PBSInstances: []config.PBSInstance{{Name: "proxied", Host: "https://127.0.0.1:8007", ProxyAgentID: "agent-1"}}})
	require.NotNil(t, h.registrationDialContext(tenantLANContext(), "https://127.0.0.1:8006"), "an address only an agent used was open to Pulse")
	require.NotNil(t, h.registrationDialContext(tenantLANContext(), "https://127.0.0.1:8007"), "an address only an agent used was open to Pulse")
	_, err := h.fetchTLSFingerprint(tenantLANContext(), "https://127.0.0.1:9")
	require.ErrorIs(t, err, securityutil.ErrTenantOutboundDestination)
}
