package configapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// Polls read the connection lists under the monitor's own lock, so a request
// that replaces a list has to hold that lock too. Run with -race.
func TestReplacingConnectionsDoesNotRaceWithPolls(t *testing.T) {
	// This test replaces the package-wide discovery hook. Keep it serial so real
	// requests in other tests never run through this stub.
	t.Cleanup(ConfigureAutoRegisterNetworkDependencies(func(_ proxmox.ClientConfig, _ string, endpoints []config.ClusterEndpoint) (bool, string, []config.ClusterEndpoint) {
		return true, "renamed-cluster", endpoints
	}, nil))

	const setupToken = "TEMP-TOKEN"
	const host = "https://pve.local:8006"
	post := func(t *testing.T, path string, body any) *http.Request {
		t.Helper()
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return httptest.NewRequest(http.MethodPost, path, bytes.NewReader(encoded))
	}
	tests := []struct {
		name    string
		token   bool
		request func(*testing.T) *http.Request
		handle  func(*ConfigHandlers, http.ResponseWriter, *http.Request)
		applied func(*config.Config) bool
	}{
		{
			name: "cluster refresh",
			request: func(*testing.T) *http.Request {
				return httptest.NewRequest(http.MethodPost, refreshPath, nil)
			},
			handle:  (*ConfigHandlers).HandleRefreshClusterNodes,
			applied: func(cfg *config.Config) bool { return cfg.PVEInstances[0].ClusterName == "renamed-cluster" },
		},
		{
			name:  "auto-register",
			token: true,
			request: func(t *testing.T) *http.Request {
				return post(t, "/api/auto-register", AutoRegisterRequest{
					Type: "pve", Host: "https://new.local:8006", TokenID: "pulse-monitor@pve!pulse-new-local",
					TokenValue: "synthetic", ServerName: "new.local", AuthToken: setupToken, Source: "script",
				})
			},
			handle:  (*ConfigHandlers).HandleAutoRegister,
			applied: func(cfg *config.Config) bool { return len(cfg.PVEInstances) == 2 },
		},
		{
			name:  "auto-unregister",
			token: true,
			request: func(t *testing.T) *http.Request {
				return post(t, "/api/auto-unregister", AutoUnregisterRequest{
					Type: "pve", Host: host, TokenID: "pulse-monitor@pve!pulse-pve-local",
					ServerName: "pve.local", AuthToken: setupToken, Source: "script",
				})
			},
			handle:  (*ConfigHandlers).HandleAutoUnregister,
			applied: func(cfg *config.Config) bool { return len(cfg.PVEInstances) == 0 },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{PVEInstances: []config.PVEInstance{{
				Name: "pve.local", Host: host, TokenName: "pulse-monitor@pve!pulse-pve-local", TokenValue: "synthetic",
				Source: "script", IsCluster: true, ClusterName: "old-cluster",
				ClusterEndpoints: []config.ClusterEndpoint{{NodeName: "alpha", NativeNodeID: 1, Host: "https://alpha:8006"}},
			}}}
			config.EnsurePVEClusterNodeIdentities(cfg.PVEInstances)
			h := newTestConfigHandlers(t, cfg)
			setUnexportedField(t, h.defaultMonitor, "config", cfg)
			if err := h.defaultPersistence.SaveNodesConfig(cfg.PVEInstances, nil, nil); err != nil {
				t.Fatal(err)
			}
			if tt.token {
				stubHandlerAutoRegisterNetworkDeps(h)
				hash := internalauth.HashAPIToken(setupToken)
				record := &SetupTokenRecord{ExpiresAt: time.Now().Add(5 * time.Minute), NodeType: "pve"}
				if tt.name == "auto-unregister" {
					record.Used, record.Host, record.OrgID = true, host, "default"
					h.recentSetupTokens[hash] = RecentSetupTokenRecord{
						ExpiresAt: time.Now().Add(time.Minute), NodeType: "pve", Host: host, OrgID: "default",
					}
				}
				h.setupTokens[hash] = record
			}

			var polls atomic.Int64
			stop, done := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				for {
					h.defaultMonitor.ConfiguredIntegrationSummary()
					polls.Add(1)
					select {
					case <-stop:
						return
					default:
						runtime.Gosched()
					}
				}
			}()
			for polls.Load() == 0 {
				runtime.Gosched()
			}
			rec := httptest.NewRecorder()
			tt.handle(h, rec, tt.request(t))
			for before := polls.Load(); polls.Load() == before; {
				runtime.Gosched()
			}
			close(stop)
			<-done

			if rec.Code != http.StatusOK || !tt.applied(cfg) {
				t.Fatalf("status = %d, body = %s, connections = %d", rec.Code, rec.Body.String(), len(cfg.PVEInstances))
			}
		})
	}
}
