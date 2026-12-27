package tools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestStoragePoolsHonourFiltersAndReportTheCut(t *testing.T) {
	now := time.Now().UTC()
	snapshot := models.StateSnapshot{}
	for i := 0; i < 150; i++ {
		node := fmt.Sprintf("pve%d", i)
		snapshot.Nodes = append(snapshot.Nodes, models.Node{ID: "home-" + node, Name: node, Instance: "home", Status: "online", LastSeen: now})
		usage := 10.0
		if i == 77 {
			usage = 99
		}
		snapshot.Storage = append(snapshot.Storage, models.Storage{ID: "home-" + node + "-local", Name: "local", Node: node, Instance: "home", Type: "dir", Status: "available",
			Total: 100, Used: int64(usage), Free: 100 - int64(usage), Usage: usage, Active: true, Enabled: true})
	}
	executor, _ := storageFilterExecutor(snapshot)
	pools := func(args map[string]interface{}) StorageResponse {
		t.Helper()
		args["type"] = "pools"
		text, isError := storageToolText(t, executor, args)
		if isError {
			t.Fatalf("%v: %s", args, text)
		}
		var response StorageResponse
		if err := json.Unmarshal([]byte(text), &response); err != nil {
			t.Fatal(err)
		}
		return response
	}

	first := pools(map[string]interface{}{})
	if len(first.Pools) != 100 || first.Pagination == nil || first.Pagination.Total != 150 {
		t.Errorf("150 storages were cut to %d without saying so: %+v", len(first.Pools), first.Pagination)
	}
	if first.Pools[0].UsagePercent != 99 {
		t.Errorf("the full storage is not first: %+v", first.Pools[0])
	}
	if rest := pools(map[string]interface{}{"offset": float64(100)}); len(rest.Pools) != 50 {
		t.Errorf("second page has %d storages, want 50", len(rest.Pools))
	}
	if one := pools(map[string]interface{}{"node": "pve77"}); len(one.Pools) != 1 || one.Pools[0].Node != "pve77" {
		t.Errorf("the node filter was ignored: %d storages", len(one.Pools))
	}
	for _, args := range []map[string]interface{}{{"storage_id": "nope"}, {"node": "nope"}, {"instance": "nope"}} {
		args["type"] = "pools"
		if text, isError := storageToolText(t, executor, args); !isError || !strings.Contains(text, "nope") {
			t.Errorf("%v matched no storage and read as an empty inventory: %s", args, text)
		}
	}
}

func TestReplicationReportsFailedAndDisabledJobs(t *testing.T) {
	now := time.Now().UTC()
	last := now.Add(-26 * time.Hour)
	executor := NewPulseToolExecutor(ExecutorConfig{
		BackupProvider: &BackupToolAdapter{},
		ReplicationProvider: NewReplicationToolAdapter(func() []models.ReplicationJob {
			return []models.ReplicationJob{
				// Proxmox reports a failing job by fail_count, with no state.
				{ID: "home-101-0", GuestID: 101, GuestName: "db", TargetNode: "pve2", Enabled: true, LastSyncStatus: "error", LastSyncTime: &last, FailCount: 7, LastPolled: now},
				{ID: "home-102-0", GuestID: 102, GuestName: "web", TargetNode: "pve2", Enabled: false, LastPolled: now},
			}
		}),
	})
	text, _ := storageToolText(t, executor, map[string]interface{}{"type": "replication"})
	var jobs []map[string]any
	if err := json.Unmarshal([]byte(text), &jobs); err != nil {
		t.Fatal(err)
	}
	if jobs[0]["fail_count"] != float64(7) || jobs[0]["last_sync_status"] != "error" || jobs[0]["last_sync"] != last.Format(time.RFC3339) {
		t.Errorf("a job that failed 7 times does not read as failing: %v", jobs[0])
	}
	if jobs[1]["enabled"] != false || jobs[1]["last_sync_status"] != "unknown" {
		t.Errorf("a disabled job does not read as disabled: %v", jobs[1])
	}
	if text, _ := storageToolText(t, executor, map[string]interface{}{"type": "replication", "vm_id": "db"}); !strings.Contains(text, "home-101-0") {
		t.Errorf("a guest name found no job: %s", text)
	}
}
