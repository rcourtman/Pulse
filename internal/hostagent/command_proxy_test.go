package hostagent

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const commandProxyTestEnv = "PULSE_TEST_COMMAND_PROXY_CHILD"

// Go reads the proxy environment once per process, so the client runs in a
// child test process.
func TestCommandChannelUsesTheHTTPSProxyLikeReports(t *testing.T) {
	if os.Getenv(commandProxyTestEnv) != "" {
		runCommandProxyChild(t)
		return
	}
	connected := make(chan struct{}, 8)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	pulse := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := upgrader.Upgrade(w, r, nil); err == nil {
			connected <- struct{}{}
			conn.Close()
		}
	}))
	defer pulse.Close()
	var tunnels atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "pulse.example.invalid:443" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		tunnels.Add(1)
		upstream, err := net.Dial("tcp", pulse.Listener.Addr().String())
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer upstream.Close()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(upstream, conn) }()
		_, _ = io.Copy(conn, upstream)
	}))
	defer proxy.Close()

	child := func(mode string) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCommandChannelUsesTheHTTPSProxyLikeReports$")
		for _, entry := range os.Environ() {
			if name, _, _ := strings.Cut(entry, "="); !strings.HasSuffix(strings.ToUpper(name), "_PROXY") {
				cmd.Env = append(cmd.Env, entry)
			}
		}
		cmd.Env = append(cmd.Env, commandProxyTestEnv+"="+mode, "HTTPS_PROXY="+proxy.URL)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s child: %v\n%s", mode, err, out)
		}
	}
	child("collector")
	select {
	case <-connected:
	default:
		t.Fatal("command channel did not reach Pulse through HTTPS_PROXY")
	}
	// The action runner's credential never goes through an ambient proxy.
	before := tunnels.Load()
	child("runner")
	if tunnels.Load() != before {
		t.Fatal("action runner used the ambient proxy")
	}
}

func runCommandProxyChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client := deadConnectionClient("https://pulse.example.invalid")
	client.insecureSkipVerify = true
	if os.Getenv(commandProxyTestEnv) == "runner" {
		client.actionRunnerOnly = true
		client.serverFingerprint = strings.Repeat("ab", 32)
	}
	_ = client.connectAndHandle(ctx)
}
