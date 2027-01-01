package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
)

// A datastore list that cannot be read, or a server that does not answer, says
// nothing about the datastores. They stay listed with their last figures, which
// must not look like a current state or a new measurement.
func TestPBSDatastoresStayListedWhenTheyCannotBeRead(t *testing.T) {
	t.Parallel()
	for name, broken := range map[string]func(http.ResponseWriter, string) bool{
		"list fails": func(w http.ResponseWriter, path string) bool {
			if path != "/admin/datastore" {
				return false
			}
			http.Error(w, "broken", http.StatusInternalServerError)
			return true
		},
		"list is null": func(w http.ResponseWriter, path string) bool {
			if path != "/admin/datastore" {
				return false
			}
			fmt.Fprint(w, `{"data":null}`)
			return true
		},
		"server fails": func(w http.ResponseWriter, _ string) bool {
			http.Error(w, "down", http.StatusBadGateway)
			return true
		},
	} {
		t.Run(name, func(t *testing.T) {
			var failing atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimPrefix(r.URL.Path, "/api2/json")
				if failing.Load() && broken(w, path) {
					return
				}
				switch path {
				case "/version":
					fmt.Fprint(w, `{"data":{"version":"3.4.2"}}`)
				case "/admin/datastore":
					fmt.Fprint(w, `{"data":[{"store":"good"},{"store":"gone"},{"store":"skipped"}]}`)
				case "/admin/datastore/gone/status":
					http.Error(w, "not mounted", http.StatusBadRequest)
				case "/admin/datastore/good/status", "/admin/datastore/skipped/status":
					fmt.Fprint(w, `{"data":{"total":1000,"used":200,"avail":800}}`)
				default:
					fmt.Fprint(w, `{"data":[]}`)
				}
			}))
			t.Cleanup(server.Close)
			m := newPBSHealthAuthorityMonitor([]config.PBSInstance{{Name: "pbs", Host: server.URL, MonitorDatastores: true}})
			client, err := pbs.NewClient(pbs.ClientConfig{Host: server.URL, TokenName: "fixture@pbs!reader", TokenValue: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			poll := func() models.PBSInstance {
				m.pollPBSInstance(context.Background(), "pbs", client)
				return pbsInstanceByName(t, m.state.GetSnapshot(), "pbs")
			}

			measured := poll()
			failing.Store(true)
			poll()
			kept := poll()
			if len(kept.Datastores) != 3 {
				t.Fatalf("datastores = %+v, want all three kept", kept.Datastores)
			}
			good, gone := kept.Datastores[0], kept.Datastores[1]
			if good.Status != "unknown" || good.Used != 200 {
				t.Errorf("good = %+v, want the last figures in an unknown state", good)
			}
			if gone.Status != "unavailable" || gone.Error == "" {
				t.Errorf("gone = %+v, want its problem kept", gone)
			}
			registry := unifiedresources.NewRegistry(nil)
			registry.IngestSnapshot(m.state.GetSnapshot())
			seen := 0
			for _, resource := range registry.List() {
				if resource.Type != unifiedresources.ResourceTypeStorage {
					continue
				}
				seen++
				if at := unifiedMetricObservedAt(resource, resource.Metrics.Disk, resource.UpdatedAt); !at.Equal(measured.LastSeen) {
					t.Errorf("%s would enter usage history at %v, want its reading at %v", resource.Name, at, measured.LastSeen)
				}
			}
			if seen != 3 {
				t.Errorf("%d datastore resources, want 3", seen)
			}

			if name != "server fails" {
				m.config.PBSInstances[0].ExcludeDatastores = []string{"skipped"}
				if got := poll().Datastores; len(got) != 2 {
					t.Errorf("datastores = %+v, want the newly excluded one dropped", got)
				}
			}

			failing.Store(false)
			back := poll().Datastores[0]
			if back.Status != "available" || !back.LastSeen.IsZero() {
				t.Errorf("good after recovery = %+v, want a fresh reading", back)
			}
		})
	}
}
