package monitoring

import (
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

// PVE's PBSPlugin.pm list_volumes sends "$item->{size} // 1", so a snapshot
// that PBS cannot size yet (no manifest) is listed with one byte, never zero.
func TestPVEStorageListsUnfinishedPBSSnapshotAsInProgress(t *testing.T) {
	h := newStorageInventoryHTTPFixture(t)
	finished := h.f.client.at.Add(-24 * time.Hour)
	unfinished := h.f.client.at
	row := func(at time.Time, rest string) string {
		return fmt.Sprintf(`{"volid":"archive-node-b:backup/vm/102/%s","content":"backup","format":"pbs-vm","subtype":"qemu","vmid":102,"ctime":%d,%s}`,
			at.Format(time.RFC3339), at.Unix(), rest)
	}
	h.set("catalog", "node-b", `{"data":[{"storage":"archive-node-b","type":"pbs","content":"backup","shared":1,"enabled":1,"active":1}]}`)
	h.set("content", "node-b", `{"data":[`+
		row(finished, `"size":2048,"verification":{"state":"ok","upid":"UPID:pbs"}`)+`,`+
		row(unfinished, `"size":1`)+`]}`)
	h.poll(t, 4)
	h.f.m.syncGuestBackupTimesAndResourceStore()

	snapshot := h.f.m.state.GetSnapshot()
	seen := 0
	for _, backup := range snapshot.PVEBackups.StorageBackups {
		if !backup.IsPBS {
			continue
		}
		seen++
		running := backup.Time.Equal(unfinished)
		wantSize, wantOutcome := int64(2048), recovery.OutcomeSuccess
		if running {
			wantSize, wantOutcome = 0, recovery.OutcomeRunning
		}
		if backup.InProgress != running || backup.Size != wantSize {
			t.Errorf("%s: inProgress=%t size=%d, want %t and %d", backup.Volid, backup.InProgress, backup.Size, running, wantSize)
		}
		if point := h.f.points(t)["pve-backup:"+backup.ID]; point.Outcome != wantOutcome {
			t.Errorf("%s: recovery outcome=%q, want %q", backup.Volid, point.Outcome, wantOutcome)
		}
	}
	if seen != 2 {
		t.Fatalf("PBS snapshots=%d, want 2", seen)
	}
	for _, vm := range snapshot.VMs {
		if vm.VMID == 102 && !vm.LastBackup.Equal(finished) {
			t.Errorf("last backup=%s, want the finished one at %s", vm.LastBackup, finished)
		}
	}
}
