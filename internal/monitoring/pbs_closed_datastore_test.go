package monitoring

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// PBS answers 400 to every read of a datastore whose disk is unmounted or that
// is closed for maintenance, and says so in the datastore listing (mount-status
// since 3.3, maintenance since 2.1). That is planned, not a broken datastore.
func TestPBSDatastoreClosedOnPurposeIsNotAFailure(t *testing.T) {
	for _, tc := range []struct{ name, listing, reason, want string }{
		{"unmounted", `"mount-status":"notmounted"`, "datastore 'archive' is not mounted", "not_mounted"},
		{"offline", `"mount-status":"nonremovable","maintenance":"offline,message=new%20disks"`, "datastore 'archive' is in offline maintenance mode: new disks", "maintenance"},
		{"unmounting", `"mount-status":"mounted","maintenance":"unmount"`, "datastore is being unmounted", "maintenance"},
		{"s3 refresh", `"mount-status":"nonremovable","maintenance":"type=s3-refresh"`, "S3 refresh maintenance mode", "maintenance"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPBSNamespacePollFixture(t)
			f.m.config.PBSInstances[0].MonitorGarbageJobs = true
			f.poll(t, "pbs-main")
			backups, points := f.m.state.GetSnapshot().PBSBackups, f.points(t, "pbs-main")
			if len(backups) != 2 {
				t.Fatalf("backups before closing = %d, want 2", len(backups))
			}

			listing := fmt.Sprintf(`{"data":[{"store":"archive","comment":null,%s}]}`, tc.listing)
			f.datastoreBody.Store(&listing)
			f.closed.Store(&tc.reason)
			f.poll(t, "pbs-main")

			state := f.m.state.GetSnapshot()
			instance := pbsInstanceByName(t, state, "pbs-main")
			if len(instance.Datastores) != 1 || instance.Datastores[0].Status != tc.want || instance.Datastores[0].Error != "" {
				t.Errorf("datastore = %+v, want status %q and no error", instance.Datastores, tc.want)
			}
			if status := f.m.pollStatusMap[schedulerKey(InstanceTypePBS, "pbs-main")]; strings.Contains(strings.ReplaceAll(status.LastErrorMessage, "pbs_node_metrics", ""), "pbs_") {
				t.Errorf("planned closure degraded the connection: %s", status.LastErrorMessage)
			}
			if got := state.PBSBackups; len(got) != len(backups) {
				t.Errorf("live backups = %d, want the %d last read", len(got), len(backups))
			}
			if !reflect.DeepEqual(points, f.points(t, "pbs-main")) {
				t.Error("closing the datastore changed its stored backups")
			}

			registry := unifiedresources.NewRegistry(nil)
			registry.IngestSnapshot(state)
			found := false
			for _, resource := range registry.List() {
				if resource.Type != unifiedresources.ResourceTypeStorage {
					continue
				}
				found = true
				if resource.Status != unifiedresources.StatusWarning || resource.Metrics.Disk != nil {
					t.Errorf("resource = %s %+v, want a warning with no capacity", resource.Status, resource.Metrics.Disk)
				}
			}
			if !found {
				t.Error("datastore missing from unified resources")
			}

			f.datastoreBody.Store(nil)
			f.closed.Store(nil)
			f.poll(t, "pbs-main")
			if ds := pbsInstanceByName(t, f.m.state.GetSnapshot(), "pbs-main").Datastores; len(ds) != 1 || ds[0].Status != "available" || ds[0].Total != 4096 {
				t.Errorf("reopened datastore = %+v", ds)
			}
		})
	}
}

// Issue 5948: every connection reads its own backups.
func TestEachPBSServerGetsItsBackupInventory(t *testing.T) {
	first, second := newPBSNamespacePollFixture(t), newPBSNamespacePollFixture(t)
	m := first.m
	m.config.PBSInstances[1].Host = second.m.config.PBSInstances[0].Host
	m.pbsClients["pbs-other"] = second.client
	for range 2 {
		first.poll(t, "pbs-main")
		delete(m.lastPBSBackupPoll, "pbs-other")
		m.pollPBSInstance(context.Background(), "pbs-other", second.client)
		first.wait(t)
	}
	counts := map[string]int{}
	for _, backup := range m.state.GetSnapshot().PBSBackups {
		counts[backup.Instance]++
	}
	if counts["pbs-main"] != 2 || counts["pbs-other"] != 2 || second.backupReads.Load() == 0 {
		t.Errorf("backups per server = %v (second server reads %d), want 2 each", counts, second.backupReads.Load())
	}
}
