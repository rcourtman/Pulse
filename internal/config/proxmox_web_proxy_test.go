package config

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/stretchr/testify/require"
)

// Go reads the web proxy from the environment once per process, so the clients
// run in a copy of this test started with the proxy set.
func TestSavedPolicyConnectsWithoutWebProxy(t *testing.T) {
	const role = "PULSE_TEST_WEB_PROXY_POLICY"
	if policy, child := os.LookupEnv(role); child {
		client, err := proxmox.NewClient(CreateProxmoxConfig(&PVEInstance{
			Host: "http://pve.invalid:8006", TokenName: "a@pve!b", TokenValue: "c", OutboundPolicy: securityutil.ConnectionOutboundPolicy(policy),
		}))
		require.NoError(t, err)
		_, err = client.GetNodes(context.Background())
		require.NoError(t, err)
		return
	}

	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "pve.invalid:8006" {
			proxied.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer proxy.Close()
	run := func(policy securityutil.ConnectionOutboundPolicy) error {
		child := exec.Command(os.Args[0], "-test.run=^TestSavedPolicyConnectsWithoutWebProxy$")
		child.Env = append(os.Environ(), role+"="+string(policy), "HTTP_PROXY="+proxy.URL, "http_proxy="+proxy.URL, "NO_PROXY=", "no_proxy=")
		return child.Run()
	}

	require.NoError(t, run(""), "an instance-managed connection must keep using the web proxy")
	require.NotZero(t, proxied.Load())
	proxied.Store(0)
	require.Error(t, run(securityutil.ConnectionOutboundTenantLAN), "the proxied name has no address of its own to connect to")
	require.Zero(t, proxied.Load(), "an organization's connection was sent through the web proxy")
}
