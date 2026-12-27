package monitoring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// A node with the enterprise repository but no subscription fails every daily
// refresh. Proxmox still answers the update list, from lists it never got.
func TestPendingUpdatesFailedPackageListRefresh(t *testing.T) {
	const update = `{"Package":"bash","Title":"GNU Bash","Origin":"Debian","Arch":"amd64","Version":"5.2.37-3","OldVersion":"5.2.37-2"}`
	task := func(status string) string {
		return `{"upid":"UPID:pve1:0000A1B2:00C3D4E5:6A8C1F00:aptupdate::root@pam:","node":"pve1","pid":41394,"pstart":12834021,"starttime":1787568896,"endtime":1787568901,"type":"aptupdate","id":"","user":"root@pam","status":"` + status + `"}`
	}
	for _, tc := range []struct {
		name, updates, tasks string
		tasksStatus          int
		wantStatus, reason   string
		count                int
	}{
		{name: "nothing listed after a failed refresh", tasks: task("command 'apt-get update' failed: exit code 100"), wantStatus: "unavailable", reason: "refresh_failed"},
		{name: "updates listed after a failed refresh", updates: update, tasks: task("command 'apt-get update' failed: exit code 100"), wantStatus: "checked", count: 1},
		{name: "refresh worked", tasks: task("OK"), wantStatus: "checked"},
		{name: "refresh worked with warnings", tasks: task("WARNINGS: 1"), wantStatus: "checked"},
		{name: "no refresh visible", wantStatus: "checked"},
		{name: "tasks not readable", tasksStatus: http.StatusForbidden, wantStatus: "checked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api2/json/nodes/pve1/apt/update":
					_, _ = w.Write([]byte(`{"data":[` + tc.updates + `]}`))
				case "/api2/json/nodes/pve1/tasks":
					if r.URL.Query().Get("typefilter") != "aptupdate" {
						t.Errorf("unexpected task query %q", r.URL.RawQuery)
					}
					if tc.tasksStatus != 0 {
						w.WriteHeader(tc.tasksStatus)
						return
					}
					_, _ = w.Write([]byte(`{"total":1,"data":[` + tc.tasks + `]}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client, err := proxmox.NewClient(proxmox.ClientConfig{Host: server.URL, TokenName: "pulse@pve!monitor", TokenValue: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			monitor := &Monitor{}
			// The second read comes from the cache and must say the same.
			for _, read := range []string{"first", "cached"} {
				node := &models.Node{}
				monitor.applyNodePendingUpdates(context.Background(), "lab", client, proxmox.Node{Node: "pve1"}, "lab-pve1", "online", node)
				if node.PendingUpdatesStatus != tc.wantStatus || node.PendingUpdatesReason != tc.reason || node.PendingUpdates != tc.count {
					t.Fatalf("%s read: got %q %q %d, want %q %q %d", read, node.PendingUpdatesStatus, node.PendingUpdatesReason, node.PendingUpdates, tc.wantStatus, tc.reason, tc.count)
				}
				if node.PendingUpdatesCheckedAt.IsZero() != (tc.wantStatus == "unavailable") {
					t.Fatalf("%s read: check time %v with status %q", read, node.PendingUpdatesCheckedAt, node.PendingUpdatesStatus)
				}
			}
		})
	}
}
