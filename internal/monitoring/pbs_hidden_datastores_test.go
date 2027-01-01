package monitoring

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
)

// PBS answers a login without permissions with an empty datastore list and no
// error. That must not read as "every datastore and backup was removed".
func TestPBSEmptyDatastoreListAfterPermissionLossKeepsBackups(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, permissions string
		status            int
		removed, denied   bool
	}{
		{name: "no permissions left", permissions: `{"data":{}}`, denied: true},
		{name: "permissions elsewhere only", permissions: `{"data":{"/system":{"Sys.Audit":true}}}`, denied: true},
		{name: "permission check failed", status: http.StatusServiceUnavailable},
		{name: "datastores removed", permissions: `{"data":{"/":{"Datastore.Audit":true}}}`, removed: true},
		{name: "granted datastore removed", permissions: `{"data":{"/datastore/archive":{"Datastore.Audit":false}}}`, removed: true},
		{name: "version without the endpoint", status: http.StatusNotFound, removed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPBSNamespacePollFixture(t)
			f.poll(t, "pbs-main")
			points, live := f.points(t, "pbs-main"), f.m.state.GetSnapshot().PBSBackups
			if len(points) != 2 || len(live) != 2 {
				t.Fatalf("healthy poll read %d points and %d backups, want 2 each", len(points), len(live))
			}

			empty := `{"data":[]}`
			f.datastoreBody.Store(&empty)
			f.permissionsBody.Store(&tc.permissions)
			f.permissionStatus.Store(int32(tc.status))
			f.poll(t, "pbs-main")

			if tc.removed {
				if n := len(f.points(t, "pbs-main")); n != 0 {
					t.Errorf("%d recovery points left for removed datastores", n)
				}
				return
			}
			if !reflect.DeepEqual(points, f.points(t, "pbs-main")) || !reflect.DeepEqual(live, f.m.state.GetSnapshot().PBSBackups) {
				t.Error("hidden datastores removed backups or their history")
			}
			if status := f.m.pollStatusMap["pbs::pbs-main"]; !strings.Contains(status.LastErrorMessage, "pbs_datastore_discovery") {
				t.Errorf("connection does not say that the datastores were not read: %q", status.LastErrorMessage)
			}
			want := operationaltrust.EvidencePermissionsUnknown
			if tc.denied {
				want = operationaltrust.EvidencePermissionsDenied
			}
			for _, p := range f.postures(t) {
				if len(p.ProviderStates) != 1 || p.ProviderStates[0].Permissions != want {
					t.Errorf("provider state = %+v, want permissions %s", p.ProviderStates, want)
				}
			}

			f.datastoreBody.Store(nil)
			f.poll(t, "pbs-main")
			if len(f.points(t, "pbs-main")) != 2 {
				t.Error("restored permission did not bring the backups back")
			}
		})
	}
}
