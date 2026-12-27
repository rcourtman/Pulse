package pbs

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

// PBS lists the maintenance property string next to each datastore. Read-only
// datastores still answer status reads, so nothing else reveals the mode.
func TestGetDatastoresReportsReadOnlyMaintenance(t *testing.T) {
	for _, tc := range []struct{ name, maintenance, want string }{
		{"none", ``, "available"},
		{"default key", `,"maintenance":"read-only"`, "read_only"},
		{"with message", `,"maintenance":"read-only,message=moving%20disks"`, "read_only"},
		{"explicit type", `,"maintenance":"message=\"a, b\",type=read-only"`, "read_only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api2/json/admin/datastore":
					fmt.Fprintf(w, `{"data":[{"store":"main","comment":null%s}]}`, tc.maintenance)
				case "/api2/json/admin/datastore/main/status":
					fmt.Fprint(w, `{"data":{"total":100,"used":25,"avail":75}}`)
				default:
					fmt.Fprint(w, `{"data":null}`)
				}
			})
			defer server.Close()

			datastores, err := client.GetDatastores(context.Background())
			if err != nil || len(datastores) != 1 {
				t.Fatalf("GetDatastores = %+v, %v", datastores, err)
			}
			if datastores[0].Status != tc.want || datastores[0].Total != 100 {
				t.Fatalf("datastore = %+v, want status %q with its capacity", datastores[0], tc.want)
			}
		})
	}
}
