package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/vmware"
)

// Saving a connection, even unchanged, or testing it with success makes Pulse
// sign in again at once instead of at the next turn, which can be minutes away
// after refused logins.
func TestSavingOrTestingPlatformConnectionRetriesAtOnce(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	previous := vmware.IsFeatureEnabled()
	vmware.SetFeatureEnabled(true)
	t.Cleanup(func() { vmware.SetFeatureEnabled(previous) })

	var logins atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2.0/system/info" || (r.URL.Path == "/api/session" && r.Method == http.MethodPost) {
			logins.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)

	check := func(t *testing.T, path string, saved any, update, test http.HandlerFunc) {
		await := func(action string, before int32) {
			t.Helper()
			for deadline := time.Now().Add(5 * time.Second); logins.Load() == before; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("%s did not make Pulse sign in again", action)
				}
			}
			time.Sleep(100 * time.Millisecond) // let the pass end
		}
		await("the start", 0)
		body, err := json.Marshal(saved)
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range []struct {
			name    string
			request *http.Request
			handle  http.HandlerFunc
		}{
			{"saving", httptest.NewRequest(http.MethodPut, path, bytes.NewReader(body)), update},
			{"testing", httptest.NewRequest(http.MethodPost, path+"/test", nil), test},
		} {
			before := logins.Load()
			rec := httptest.NewRecorder()
			action.handle(rec, action.request)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", action.name, rec.Code, rec.Body)
			}
			await(action.name, before)
		}
	}

	t.Run("truenas", func(t *testing.T) {
		logins.Store(0)
		cfg := &config.Config{DataPath: t.TempDir()}
		handler, persistence, _ := newTrueNASHandlersForTest(t, cfg)
		connection := trueNASInstanceFromRawURL(t, "nas", server.URL, true)
		connection.InsecureSkipVerify = true
		if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{connection}); err != nil {
			t.Fatal(err)
		}
		poller := monitoring.NewTrueNASPoller(config.NewMultiTenantPersistence(cfg.DataPath), 0, nil)
		poller.Start(context.Background())
		t.Cleanup(poller.Stop)
		handler.getPoller = func(context.Context) *monitoring.TrueNASPoller { return poller }
		handler.newClient = func(truenas.ClientConfig) (trueNASClient, error) { return &fakeTrueNASClient{}, nil }
		check(t, "/api/truenas/connections/nas", connection.Redacted(), handler.HandleUpdate, handler.HandleTestSavedConnection)
	})
	t.Run("vmware", func(t *testing.T) {
		logins.Store(0)
		handler, persistence := newVMwareHandlersForTest(t)
		connection := config.NewVMwareVCenterInstance()
		connection.ID, connection.Name, connection.Host = "vc", "vc", server.URL
		connection.Username, connection.Password = "admin", "secret"
		connection.InsecureSkipVerify = true
		if err := persistence.SaveVMwareConfig([]config.VMwareVCenterInstance{connection}); err != nil {
			t.Fatal(err)
		}
		poller := monitoring.NewVMwarePoller(config.NewMultiTenantPersistence(persistence.GetConfigDir()), 0)
		poller.Start(context.Background())
		t.Cleanup(poller.Stop)
		handler.getPoller = func(context.Context) *monitoring.VMwarePoller { return poller }
		handler.newClient = func(vmware.ClientConfig) (vmwareClient, error) {
			return &fakeVMwareClient{testConnection: func(context.Context) (*vmware.InventorySummary, error) {
				return &vmware.InventorySummary{}, nil
			}}, nil
		}
		check(t, "/api/vmware/connections/vc", connection.Redacted(), handler.HandleUpdate, handler.HandleTestSavedConnection)
	})
}
