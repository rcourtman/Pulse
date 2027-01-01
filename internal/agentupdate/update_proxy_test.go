package agentupdate

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
)

// An agent that reports through a proxy must find its updates there too.
func TestVersionCheckUsesTheProxyForHTTPSOnly(t *testing.T) {
	version := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"version":"1.2.3"}`) })
	secure, plain := httptest.NewTLSServer(version), httptest.NewServer(version)
	defer secure.Close()
	defer plain.Close()
	var tunnels atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			t.Errorf("proxy received %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		tunnels.Add(1)
		// Only the proxy can resolve the name the agent asks for.
		upstream, err := net.Dial("tcp", secure.Listener.Addr().String())
		if err != nil {
			t.Error(err)
			return
		}
		client, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = io.WriteString(client, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(upstream, client); _ = upstream.Close() }()
		_, _ = io.Copy(client, upstream)
		_ = client.Close()
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	original := proxyFromEnvironmentFn
	proxyFromEnvironmentFn = http.ProxyURL(proxyURL)
	t.Cleanup(func() { proxyFromEnvironmentFn = original })
	skipRetrySleep(t)

	for _, tc := range []struct {
		pulseURL string
		tunnels  int32
	}{{plain.URL, 0}, {"https://pulse.invalid", 1}} {
		u := New(Config{PulseURL: tc.pulseURL, APIToken: "fixture", CurrentVersion: "1.0.0", InsecureSkipVerify: true})
		got, err := u.getServerVersion(context.Background())
		u.client.CloseIdleConnections()
		if err != nil || got != "1.2.3" || tunnels.Load() != tc.tunnels {
			t.Fatalf("%s: version=%q err=%v tunnels=%d, want %d", tc.pulseURL, got, err, tunnels.Load(), tc.tunnels)
		}
	}
}
