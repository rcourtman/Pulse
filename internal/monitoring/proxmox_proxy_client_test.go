package monitoring

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type proxyRoundTripFunc func(*http.Request) (*http.Response, error)

func (f proxyRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestInitClientsUsesAgentProxyTransportWhenConfigured(t *testing.T) {
	t.Parallel()

	var pveAgent, pveTarget, pbsAgent, pbsTarget string
	var pveReqPath, pbsReqPath string

	m := &Monitor{
		pveClients: make(map[string]PVEClientInterface),
		pbsClients: make(map[string]*pbs.Client),
	}
	m.SetAgentProxyTransportFactory(func(agentID, target string) http.RoundTripper {
		switch target {
		case "pve":
			pveAgent = agentID
			pveTarget = target
			return proxyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				pveReqPath = r.URL.Path
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"data":[{"node":"pve1","status":"online"}]}`)),
				}, nil
			})
		case "pbs":
			pbsAgent = agentID
			pbsTarget = target
			return proxyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				pbsReqPath = r.URL.Path
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"data":{"version":"3.3.1","release":"1"}}`)),
				}, nil
			})
		default:
			t.Fatalf("unexpected proxy target %q", target)
			return nil
		}
	})

	cfg := &config.Config{
		PVEInstances: []config.PVEInstance{
			{
				Name:             "client-pve-cluster",
				IsCluster:        true,
				ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "pve1", Host: "https://10.0.0.10:8006"}},
				ProxyAgentID:     "agent-pve-1",
			},
		},
		PBSInstances: []config.PBSInstance{
			{
				Name:         "client-pbs",
				ProxyAgentID: "agent-pbs-1",
			},
		},
	}

	m.initPVEClients(cfg)
	m.initPBSClients(cfg)

	pveClient := m.pveClients["client-pve-cluster"]
	if pveClient == nil {
		t.Fatal("expected proxied PVE client to be registered")
	}
	nodes, err := pveClient.GetNodes(context.Background())
	if err != nil {
		t.Fatalf("proxied PVE GetNodes failed: %v", err)
	}
	if len(nodes) != 1 || nodes[0].Node != "pve1" || pveReqPath != "/api2/json/nodes" {
		t.Fatalf("unexpected proxied PVE response: nodes=%+v path=%q", nodes, pveReqPath)
	}

	pbsClient := m.pbsClients["client-pbs"]
	if pbsClient == nil {
		t.Fatal("expected proxied PBS client to be registered")
	}
	version, err := pbsClient.GetVersion(context.Background())
	if err != nil {
		t.Fatalf("proxied PBS GetVersion failed: %v", err)
	}
	if version == nil || version.Version != "3.3.1" || pbsReqPath != "/api2/json/version" {
		t.Fatalf("unexpected proxied PBS response: version=%+v path=%q", version, pbsReqPath)
	}
	if pveAgent != "agent-pve-1" || pveTarget != "pve" {
		t.Fatalf("expected PVE proxy factory call for agent-pve-1/pve, got %q/%q", pveAgent, pveTarget)
	}
	if pbsAgent != "agent-pbs-1" || pbsTarget != "pbs" {
		t.Fatalf("expected PBS proxy factory call for agent-pbs-1/pbs, got %q/%q", pbsAgent, pbsTarget)
	}
}

// New and full configuration reloads construct clients before the router
// connects the organization-scoped proxy factory.
func TestSavedAgentPollingRoute(t *testing.T) {
	for _, mode := range []string{"token", "password", "agent-only"} {
		t.Run(mode, func(t *testing.T) {
			ve := config.PVEInstance{Name: "edge", Host: "https://edge.invalid:8006", ProxyAgentID: "primary"}
			bs := config.PBSInstance{Name: "store", Host: "https://store.invalid:8007", ProxyAgentID: "observer"}
			switch mode {
			case "token":
				ve.TokenName, ve.TokenValue = "user@pve!read", "unused"
				bs.TokenName, bs.TokenValue = "user@pbs!read", "unused"
			case "password":
				ve.User, ve.Password = "user@pam", "unused"
				bs.User, bs.Password = "user@pbs", "unused"
			}
			cluster := ve
			cluster.Name, cluster.IsCluster = "cluster", true
			cluster.ClusterEndpoints = []config.ClusterEndpoint{{NodeName: "edge", Host: ve.Host}}
			cfg := &config.Config{PVEInstances: []config.PVEInstance{ve, cluster}, PBSInstances: []config.PBSInstance{bs}}
			m := &Monitor{config: cfg, pveClients: map[string]PVEClientInterface{}, pbsClients: map[string]*pbs.Client{}, lastClusterCheck: map[string]time.Time{}}
			m.initPVEClients(cfg)
			m.initPBSClients(cfg)
			ctx := t.Context()
			factory := func(id, target string) http.RoundTripper {
				return proxyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
						t.Fatal("proxy should use agent-local credentials only")
					}
					var data string
					switch id + ":" + target + ":" + r.URL.Path {
					case "primary:pve:/api2/json/nodes/edge/qemu":
						data = `{"data":[{"vmid":102,"name":"guest","status":"running"}]}`
					case "observer:pbs:/api2/json/admin/datastore/store/groups":
						data = `{"data":[{"backup-type":"vm","backup-id":"102","last-backup":1710000000,"backup-count":1}]}`
					default:
						t.Fatalf("unexpected route %s %s %s", id, target, r.URL.Path)
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(data))}, nil
				})
			}
			check := func(online bool) {
				t.Helper()
				for _, name := range []string{"edge", "cluster"} {
					v, ok := m.getPVEClient(name)
					if !ok {
						t.Fatalf("%s client missing", name)
					}
					guests, err := v.GetVMs(ctx, "edge")
					if online {
						if err != nil || len(guests) != 1 || guests[0].Name != "guest" {
							t.Fatalf("%s guests %v: %v", name, guests, err)
						}
					} else if err == nil || !strings.Contains(err.Error(), "agent proxy unavailable") {
						t.Fatalf("%s missing channel: %v", name, err)
					}
				}
				b, ok := m.getPBSClient("store")
				if !ok {
					t.Fatal("PBS client missing")
				}
				groups, err := b.ListBackupGroups(ctx, "store", "")
				if online {
					if err != nil || len(groups) != 1 || groups[0].BackupID != "102" {
						t.Fatalf("groups %v: %v", groups, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "agent proxy unavailable") {
					t.Fatalf("missing PBS channel: %v", err)
				}
			}
			check(false)
			m.SetAgentProxyTransportFactory(factory)
			check(true)
			m.SetAgentProxyTransportFactory(func(string, string) http.RoundTripper { return nil })
			check(false)
			clear(m.pveClients)
			clear(m.pbsClients)
			m.retryPVEClients(ctx, time.Second)
			m.retryPBSClients(ctx, time.Second)
			check(false)
			m.SetAgentProxyTransportFactory(factory)
			check(true)
		})
	}
}

func TestAgentPollingCannotSwitchToDirect(t *testing.T) {
	oldNew, oldDetect := newProxmoxClientFunc, detectMonitorPVECluster
	t.Cleanup(func() { newProxmoxClientFunc, detectMonitorPVECluster = oldNew, oldDetect })
	newProxmoxClientFunc = func(context.Context, proxmox.ClientConfig) (PVEClientInterface, error) {
		t.Fatal("attempted direct connection")
		return nil, nil
	}
	detectMonitorPVECluster = func(context.Context, proxmox.ClientConfig, []config.ClusterEndpoint) (bool, string, []config.ClusterEndpoint) {
		t.Fatal("attempted direct cluster detection")
		return false, "", nil
	}
	ve := config.PVEInstance{Name: "edge", Host: "https://edge.invalid:8006", ProxyAgentID: "remote", IsCluster: true, ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "edge", Host: "https://edge.invalid:8006"}}}
	cfg := &config.Config{PVEInstances: []config.PVEInstance{ve}}
	m := &Monitor{config: cfg, pveClients: map[string]PVEClientInterface{}, lastClusterCheck: map[string]time.Time{}}
	m.initPVEClients(cfg)
	client, _ := m.getPVEClient(ve.Name)
	called := false
	m.SetAgentProxyTransportFactory(func(id, target string) http.RoundTripper {
		return proxyRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/api2/json/cluster/status" {
				t.Fatalf("unexpected read %s", r.URL.Path)
			}
			called = true
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"data":[]}`))}, nil
		})
	})
	m.detectClusterMembership(t.Context(), ve.Name, &ve, client)
	m.rebuildPVEClusterClient(ve.Name)
	if !called || m.pveClients[ve.Name] != client {
		t.Fatal("cluster refresh did not keep the selected route")
	}
	cause := errors.New("connection refused")
	if _, got, err := m.retryPVEPortFallback(t.Context(), ve.Name, &ve, client, cause); got != client || err != cause {
		t.Fatal("unexpected 443 fallback")
	}
	if _, err := m.fetchNodeStorageFallback(t.Context(), &ve, "edge"); err == nil {
		t.Fatal("unexpected storage fallback")
	}
}
