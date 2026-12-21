package monitoring

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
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

	if pveAgent != "agent-pve-1" || pveTarget != "pve" {
		t.Fatalf("expected PVE proxy factory call for agent-pve-1/pve, got %q/%q", pveAgent, pveTarget)
	}
	if pbsAgent != "agent-pbs-1" || pbsTarget != "pbs" {
		t.Fatalf("expected PBS proxy factory call for agent-pbs-1/pbs, got %q/%q", pbsAgent, pbsTarget)
	}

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
}
