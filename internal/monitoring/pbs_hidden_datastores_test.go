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

// Losing access to one of several datastores takes it off the list just like a
// deletion does. Its backups may only go when it is known to be deleted.
func TestPBSDatastoreMissingFromTheList(t *testing.T) {
	t.Parallel()
	all := `{"data":{"/":{"Datastore.Audit":1},"/datastore":{"Datastore.Audit":1}}}`
	for _, tc := range []struct {
		name, permissions, onArchive string
		status                       int
		removed                      bool
	}{
		{name: "locked out", permissions: all, onArchive: `{"data":{}}`},
		{name: "permission check failed", status: http.StatusServiceUnavailable},
		{name: "deleted", permissions: all, onArchive: `{"data":{"/datastore/archive":{"Datastore.Audit":1}}}`, removed: true},
		// Nothing tells these apart from a deletion.
		{name: "rights on single datastores", permissions: `{"data":{"/datastore/other":{"Datastore.Audit":1}}}`, onArchive: `{"data":{}}`, removed: true},
		{name: "version without the endpoint", status: http.StatusNotFound, removed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPBSNamespacePollFixture(t)
			f.poll(t, "pbs-main")
			points := f.points(t, "pbs-main")
			if len(points) != 2 {
				t.Fatalf("healthy poll read %d points, want 2", len(points))
			}

			rest := `{"data":[{"store":"other"}]}`
			f.datastoreBody.Store(&rest)
			f.archiveHidden.Store(true)
			f.permissionsBody.Store(&tc.permissions)
			f.pathPermissions.Store(&tc.onArchive)
			f.permissionStatus.Store(int32(tc.status))
			for range 2 {
				f.poll(t, "pbs-main")
			}
			stores := pbsInstanceByName(t, f.m.state.GetSnapshot(), "pbs-main").Datastores
			if tc.removed {
				if n := len(f.points(t, "pbs-main")); n != 0 || len(stores) != 1 {
					t.Errorf("%d recovery points and datastores %+v left after a deletion", n, stores)
				}
				return
			}
			if !reflect.DeepEqual(points, f.points(t, "pbs-main")) {
				t.Error("a hidden datastore lost its backup history")
			}
			if len(stores) != 2 || stores[1].Name != "archive" || stores[1].Status != "unknown" {
				t.Errorf("datastores = %+v, want archive kept in an unknown state", stores)
			}
			if status := f.m.pollStatusMap["pbs::pbs-main"]; !strings.Contains(status.LastErrorMessage, "pbs_datastore_access") {
				t.Errorf("connection does not say that access is missing: %q", status.LastErrorMessage)
			}

			// Excluding it says that it is no longer wanted.
			f.m.config.PBSInstances[0].ExcludeDatastores = []string{"archive"}
			f.poll(t, "pbs-main")
			if n := len(f.points(t, "pbs-main")); n != 0 {
				t.Errorf("%d recovery points left for an excluded datastore", n)
			}
		})
	}
}
