package configapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// When a change to a connection cannot be saved, the user is told it failed.
// Pulse must then keep using the old settings. Otherwise a connection it
// refused to remove vanishes, and the next unrelated save makes that permanent.
func TestFailedConnectionSaveKeepsRunningSettings(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, id := range []string{"pve-0", "pbs-0", "pmg-0"} {
			t.Run(method+" "+id, func(t *testing.T) {
				cfg := &config.Config{
					DataPath: t.TempDir(),
					PVEInstances: []config.PVEInstance{
						{Name: "pve-a", Host: "https://pve-a.example.test:8006", User: "pulse@pve", Password: "one"},
						{Name: "pve-b", Host: "https://pve-b.example.test:8006", User: "pulse@pve", Password: "two"},
					},
					PBSInstances: []config.PBSInstance{
						{Name: "pbs-a", Host: "https://pbs-a.example.test:8007", User: "pulse@pbs", Password: "one"},
						{Name: "pbs-b", Host: "https://pbs-b.example.test:8007", User: "pulse@pbs", Password: "two"},
					},
					PMGInstances: []config.PMGInstance{
						{Name: "pmg-a", Host: "https://pmg-a.example.test:8006", User: "pulse@pmg", Password: "one"},
						{Name: "pmg-b", Host: "https://pmg-b.example.test:8006", User: "pulse@pmg", Password: "two"},
					},
				}
				h := newTestConfigHandlers(t, cfg)
				pve := []config.PVEInstance{cfg.PVEInstances[0].DeepCopy(), cfg.PVEInstances[1].DeepCopy()}
				pbs := append([]config.PBSInstance(nil), cfg.PBSInstances...)
				pmg := append([]config.PMGInstance(nil), cfg.PMGInstances...)
				// A directory in the file's place fails the save, also for root.
				if err := os.Mkdir(filepath.Join(cfg.DataPath, "nodes.enc"), 0o700); err != nil {
					t.Fatal(err)
				}

				gapNodeRequest(t, h, method, id, `{"name":"changed","enabled":false}`, http.StatusInternalServerError)

				if !reflect.DeepEqual(cfg.PVEInstances, pve) {
					t.Errorf("running PVE connections = %+v, want %+v", cfg.PVEInstances, pve)
				}
				if !reflect.DeepEqual(cfg.PBSInstances, pbs) {
					t.Errorf("running PBS connections = %+v, want %+v", cfg.PBSInstances, pbs)
				}
				if !reflect.DeepEqual(cfg.PMGInstances, pmg) {
					t.Errorf("running PMG connections = %+v, want %+v", cfg.PMGInstances, pmg)
				}
			})
		}
	}
}

// A connection that could not be saved must not be half added: the user would
// see it working, be refused when trying again, and lose it on restart.
func TestAddingConnectionCanBeRetriedAfterFailedSave(t *testing.T) {
	for _, kind := range []string{"pve", "pbs", "pmg"} {
		t.Run(kind, func(t *testing.T) {
			cfg := &config.Config{DataPath: t.TempDir()}
			h := newTestConfigHandlers(t, cfg)
			blocker := filepath.Join(cfg.DataPath, "nodes.enc")
			if err := os.Mkdir(blocker, 0o700); err != nil {
				t.Fatal(err)
			}
			add := func(want int) {
				t.Helper()
				body := `{"type":"` + kind + `","name":"test-new","host":"https://127.0.0.1:1","tokenName":"pulse@` + kind + `!monitor","tokenValue":"synthetic"}`
				rec := httptest.NewRecorder()
				h.HandleAddNode(rec, httptest.NewRequest(http.MethodPost, "/api/config/nodes", strings.NewReader(body)))
				if rec.Code != want {
					t.Fatalf("add = %d, want %d: %s", rec.Code, want, rec.Body)
				}
			}

			add(http.StatusInternalServerError)
			if running := len(cfg.PVEInstances) + len(cfg.PBSInstances) + len(cfg.PMGInstances); running != 0 {
				t.Fatalf("%d connections running after a failed add", running)
			}
			if err := os.Remove(blocker); err != nil {
				t.Fatal(err)
			}
			add(http.StatusCreated)
			saved := gapSavedNodes(t, cfg)
			if got := len(saved.PVEInstances) + len(saved.PBSInstances) + len(saved.PMGInstances); got != 1 {
				t.Fatalf("%d connections saved after a successful retry, want 1", got)
			}
		})
	}
}
