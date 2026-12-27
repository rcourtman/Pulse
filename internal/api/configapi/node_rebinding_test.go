package configapi

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/dns/dnsmessage"
)

// serveMovingNames makes this process resolve every name under
// moves.example.test to a permitted address once and to this server after
// that. The returned function reports how often a name was looked up.
func serveMovingNames(t *testing.T) func(name string) int {
	t.Helper()
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	var mu sync.Mutex
	lookups := map[string]int{}
	go func() {
		buffer := make([]byte, 1500)
		for {
			n, from, err := server.ReadFrom(buffer)
			if err != nil {
				return
			}
			var message dnsmessage.Message
			if message.Unpack(buffer[:n]) != nil || len(message.Questions) != 1 {
				continue
			}
			question := message.Questions[0]
			message.Response, message.Additionals = true, nil
			if question.Type == dnsmessage.TypeA {
				name := strings.TrimSuffix(strings.ToLower(question.Name.String()), ".")
				mu.Lock()
				lookups[name]++
				address := [4]byte{127, 0, 0, 1}
				if lookups[name] == 1 {
					address = [4]byte{192, 168, 77, 10}
				}
				mu.Unlock()
				message.Answers = []dnsmessage.Resource{{
					Header: dnsmessage.ResourceHeader{Name: question.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET},
					Body:   &dnsmessage.AResource{A: address},
				}}
			}
			if reply, err := message.Pack(); err == nil {
				_, _ = server.WriteTo(reply, from)
			}
		}
	}()
	preferGo, dial := net.DefaultResolver.PreferGo, net.DefaultResolver.Dial
	net.DefaultResolver.PreferGo = true
	net.DefaultResolver.Dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", server.LocalAddr().String())
	}
	t.Cleanup(func() {
		net.DefaultResolver.PreferGo, net.DefaultResolver.Dial = preferGo, dial
		_ = server.Close()
	})
	return func(name string) int {
		mu.Lock()
		defer mu.Unlock()
		return lookups[name]
	}
}

// Checking an address and then connecting by name leaves room for the name to
// move in between. Every request that connects has to refuse it again. Not
// parallel: it replaces the process's resolver.
func TestOrganizationRequestsRefuseANameThatMovesAfterTheCheck(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer server.Close()
	address, err := url.Parse(server.URL)
	require.NoError(t, err)
	lookups := serveMovingNames(t)

	const body = `{"type":%q,"name":"node","host":%q,"tokenName":"a@pve!b","tokenValue":"c"}`
	for _, tc := range []struct {
		name, product string
		handle        func(*ConfigHandlers) http.HandlerFunc
	}{
		{"add", "pve", func(h *ConfigHandlers) http.HandlerFunc { return h.HandleAddNode }},
		{"test connection", "pve", func(h *ConfigHandlers) http.HandlerFunc { return h.HandleTestConnection }},
		{"test connection", "pbs", func(h *ConfigHandlers) http.HandlerFunc { return h.HandleTestConnection }},
		{"test connection", "pmg", func(h *ConfigHandlers) http.HandlerFunc { return h.HandleTestConnection }},
		{"test settings", "pve", func(h *ConfigHandlers) http.HandlerFunc { return h.HandleTestNodeConfig }},
		{"test settings", "pbs", func(h *ConfigHandlers) http.HandlerFunc { return h.HandleTestNodeConfig }},
		{"refresh cluster", "pve", nil},
	} {
		t.Run(tc.name+" "+tc.product, func(t *testing.T) {
			run := func(ctx context.Context, name string) {
				host := "http://" + name + ":" + address.Port()
				cfg := &config.Config{DataPath: t.TempDir()}
				if tc.handle == nil {
					cfg.PVEInstances = []config.PVEInstance{{Name: "node", Host: host, TokenName: "a@pve!b", TokenValue: "c"}}
					nodeRequest(ctx, newTestConfigHandlers(t, cfg).HandleRefreshClusterNodes, http.MethodPost, "/api/config/nodes/pve-0/refresh-cluster", "")
					return
				}
				nodeRequest(ctx, tc.handle(newTestConfigHandlers(t, cfg)), http.MethodPost, "/api/config/nodes", fmt.Sprintf(body, tc.product, host))
			}
			label := strings.ReplaceAll(tc.name, " ", "-") + "-" + tc.product + ".moves.example.test"

			before := requests.Load()
			run(tenantLANContext(), "org-"+label)
			require.Greater(t, lookups("org-"+label), 1, "the request never tried to connect")
			require.Equal(t, before, requests.Load(), "an organization's request reached this server")

			// The same request with instance authority shows it does connect.
			_, _ = net.DefaultResolver.LookupHost(context.Background(), "instance-"+label)
			run(context.Background(), "instance-"+label)
			require.Greater(t, requests.Load(), before, "an instance administrator's request did not connect")
		})
	}
}
