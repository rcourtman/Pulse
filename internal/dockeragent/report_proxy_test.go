package dockeragent

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
)

// Host reports reach an HTTPS Pulse through HTTPS_PROXY. On a host that has no
// other way out, Docker reports have to as well. Plain HTTP stays direct.
func TestDockerReportsUseTheHTTPSProxy(t *testing.T) {
	received := 0
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received++ })
	secure, plain := httptest.NewTLSServer(handler), httptest.NewServer(handler)
	defer secure.Close()
	defer plain.Close()
	proxied := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied++
		if r.Method != http.MethodConnect {
			t.Errorf("proxy saw a %s request, want only CONNECT", r.Method)
			return
		}
		upstream, err := net.Dial("tcp", strings.TrimPrefix(secure.URL, "https://"))
		if err != nil {
			t.Error(err)
			return
		}
		defer upstream.Close()
		down, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer down.Close()
		_, _ = io.WriteString(down, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(upstream, down) }()
		_, _ = io.Copy(down, upstream)
	}))
	defer proxy.Close()
	swap(t, &proxyFromEnvironment, func(*http.Request) (*url.URL, error) { return url.Parse(proxy.URL) })

	// No DNS answer for this name: only the proxy can reach it.
	target := "https://pulse.invalid"
	agent := &Agent{logger: zerolog.Nop(), httpClients: map[bool]*http.Client{true: newHTTPClient(true)}}
	for _, url := range []string{target, plain.URL} {
		agent.targets = []TargetConfig{{Name: "primary", URL: url, Token: "t", InsecureSkipVerify: true, Authoritative: true}}
		agent.reportBuffers = nil
		if err := agent.sendReport(t.Context(), agentsdocker.Report{}); err != nil {
			t.Fatalf("report to %s: %v", url, err)
		}
	}
	if received != 2 || proxied != 1 {
		t.Fatalf("received %d reports, %d through the proxy, want 2 and 1", received, proxied)
	}
	agent.httpClients[true].CloseIdleConnections()
}
