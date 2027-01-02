package api

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestPlatformConnectionsAreUsableWhenSaved(t *testing.T) {
	setMockModeForTest(t, false)
	setTrueNASFeatureForTest(t, true)
	setVMwareFeatureForTest(t, true)
	trueNAS, trueNASStore, _ := newTrueNASHandlersForTest(t, nil)
	vmwareHandlers, vmwareStore := newVMwareHandlersForTest(t)

	for _, platform := range []struct {
		name, path  string
		add, update http.HandlerFunc
		seedBroken  func() error
		saved       func() int
	}{
		{
			name: "truenas", path: "/api/truenas/connections", add: trueNAS.HandleAdd, update: trueNAS.HandleUpdate,
			seedBroken: func() error {
				inst := config.NewTrueNASInstance()
				inst.ID, inst.Host, inst.Username, inst.Password = "broken", "ftp://nas", "u", "p"
				return trueNASStore.SaveTrueNASConfig([]config.TrueNASInstance{inst})
			},
			saved: func() int { list, _ := trueNASStore.LoadTrueNASConfig(); return len(list) },
		},
		{
			name: "vmware", path: "/api/vmware/connections", add: vmwareHandlers.HandleAdd, update: vmwareHandlers.HandleUpdate,
			seedBroken: func() error {
				inst := config.NewVMwareVCenterInstance()
				inst.ID, inst.Host, inst.Username, inst.Password = "broken", "ftp://vc", "u", "p"
				return vmwareStore.SaveVMwareConfig([]config.VMwareVCenterInstance{inst})
			},
			saved: func() int { list, _ := vmwareStore.LoadVMwareConfig(); return len(list) },
		},
	} {
		t.Run(platform.name, func(t *testing.T) {
			send := func(h http.HandlerFunc, method, path string, body map[string]any) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				h(rec, httptest.NewRequest(method, path, strings.NewReader(string(marshalTrueNASRequest(t, body)))))
				return rec
			}
			for name, change := range map[string]map[string]any{
				"masked secret":  {"password": "********"},
				"other scheme":   {"host": "ftp://box.local"},
				"space in host":  {"host": "a b"},
				"port too large": {"port": 99999},
				"slash in id":    {"id": "rack/1"},
				"percent in id":  {"id": "50%"},
			} {
				body := map[string]any{"name": "box", "host": "box.local", "username": "u", "password": "p"}
				maps.Copy(body, change)
				if rec := send(platform.add, http.MethodPost, platform.path, body); rec.Code != http.StatusBadRequest {
					t.Errorf("%s = %d: %s", name, rec.Code, rec.Body)
				}
			}
			if n := platform.saved(); n != 0 {
				t.Fatalf("%d refused connections saved", n)
			}
			if rec := send(platform.add, http.MethodPost, platform.path, map[string]any{"id": "rack 1 ü", "host": "box.local", "username": "u", "password": "p"}); rec.Code != http.StatusCreated {
				t.Fatalf("valid add = %d: %s", rec.Code, rec.Body)
			}
			if rec := send(platform.update, http.MethodPut, platform.path+"/rack%201%20%C3%BC", map[string]any{"host": "ftp://box.local", "password": "p"}); rec.Code != http.StatusBadRequest {
				t.Errorf("update to an unusable address = %d: %s", rec.Code, rec.Body)
			}

			if err := platform.seedBroken(); err != nil {
				t.Fatal(err)
			}
			if rec := send(platform.update, http.MethodPut, platform.path+"/broken", map[string]any{"enabled": false}); rec.Code != http.StatusOK {
				t.Errorf("disabling an old broken connection = %d: %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestVMwareAllCollectionsOffIsRefused(t *testing.T) {
	setVMwareFeatureForTest(t, true)
	setMockModeForTest(t, false)
	h, store := newVMwareHandlersForTest(t)
	allOff := `"monitorVms":false,"monitorHosts":false,"monitorDatastores":false`
	rec := httptest.NewRecorder()
	h.HandleAdd(rec, httptest.NewRequest(http.MethodPost, "/api/vmware/connections", strings.NewReader(`{"host":"vc","username":"u","password":"p",`+allOff+`}`)))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("add = %d: %s", rec.Code, rec.Body)
	}

	// A record from before the choice existed has all three off and means all on.
	if err := store.SaveVMwareConfig([]config.VMwareVCenterInstance{{ID: "old", Host: "vc", Username: "u", Password: "p", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	put := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.HandleUpdate(rec, httptest.NewRequest(http.MethodPut, "/api/vmware/connections/old", strings.NewReader(body)))
		return rec
	}
	if rec := put(`{` + allOff + `}`); rec.Code != http.StatusBadRequest {
		t.Errorf("update = %d: %s", rec.Code, rec.Body)
	}
	if rec := put(`{"name":"renamed"}`); rec.Code != http.StatusOK {
		t.Errorf("rename = %d: %s", rec.Code, rec.Body)
	}
	if rec := put(`{"monitorVms":false}`); rec.Code != http.StatusOK {
		t.Errorf("one off = %d: %s", rec.Code, rec.Body)
	}
	saved, err := store.LoadVMwareConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got := saved[0]; got.MonitorVMs || !got.MonitorHosts || !got.MonitorDatastores || got.Name != "renamed" {
		t.Errorf("saved %+v", got)
	}
}

func TestTrueNASPollIntervalIsBounded(t *testing.T) {
	setTrueNASFeatureForTest(t, true)
	setMockModeForTest(t, false)
	h, store, _ := newTrueNASHandlersForTest(t, nil)
	if err := store.SaveTrueNASConfig([]config.TrueNASInstance{{ID: "nas", Host: "nas", Username: "u", Password: "p", UseHTTPS: true, PollIntervalSecs: 90000}}); err != nil {
		t.Fatal(err)
	}
	put := func(body string) int {
		rec := httptest.NewRecorder()
		h.HandleUpdate(rec, httptest.NewRequest(http.MethodPut, "/api/truenas/connections/nas", strings.NewReader(body)))
		return rec.Code
	}
	for body, want := range map[string]int{
		`{"pollIntervalSeconds":1000000000000}`:       http.StatusBadRequest,
		`{"pollIntervalSeconds":90000,"name":"kept"}`: http.StatusOK,
	} {
		if code := put(body); code != want {
			t.Errorf("%s = %d, want %d", body, code, want)
		}
	}
	if code := put(`{"pollIntervalSeconds":86400}`); code != http.StatusOK {
		t.Errorf("one day = %d", code)
	}
}

func TestPlatformConnectionsAddedTogetherAreAllKept(t *testing.T) {
	setMockModeForTest(t, false)
	setTrueNASFeatureForTest(t, true)
	setVMwareFeatureForTest(t, true)
	trueNAS, trueNASStore, _ := newTrueNASHandlersForTest(t, nil)
	vmwareHandlers, vmwareStore := newVMwareHandlersForTest(t)
	const count = 8
	var wg sync.WaitGroup
	for path, add := range map[string]http.HandlerFunc{"/api/truenas/connections": trueNAS.HandleAdd, "/api/vmware/connections": vmwareHandlers.HandleAdd} {
		for range count {
			wg.Go(func() {
				rec := httptest.NewRecorder()
				add(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"host":"box.local","username":"u","password":"p"}`)))
				if rec.Code != http.StatusCreated {
					t.Errorf("%s = %d: %s", path, rec.Code, rec.Body)
				}
			})
		}
	}
	wg.Wait()
	nas, _ := trueNASStore.LoadTrueNASConfig()
	vc, _ := vmwareStore.LoadVMwareConfig()
	if len(nas) != count || len(vc) != count {
		t.Errorf("saved %d TrueNAS and %d vCenter connections, want %d of each", len(nas), len(vc), count)
	}
}
