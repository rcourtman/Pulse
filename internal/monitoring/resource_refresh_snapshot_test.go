package monitoring

import (
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// An agent report and a live dashboard update each take one copy of the state.
// PBS keeps thousands of snapshots, so that copy must not also duplicate each
// one's file list and verification record, which neither reader shows.
func TestResourceRefreshStateSkipsPerBackupDetail(t *testing.T) {
	const count = 2000
	backups := make([]models.PBSBackup, count)
	for i := range backups {
		backups[i] = models.PBSBackup{
			ID: fmt.Sprintf("backup-%d", i), Instance: "pbs", Datastore: "main", BackupType: "vm",
			VMID: "100", BackupTime: time.Unix(int64(1_700_000_000+i), 0).UTC(), Verified: true,
			Files:           []string{"drive-scsi0.img.fidx", "qemu-server.conf.blob"},
			VerificationRaw: map[string]any{"state": "ok"},
		}
	}
	state := models.NewState()
	state.UpdatePBSBackups("pbs", backups)
	m := &Monitor{state: state}

	refresh, _ := m.currentStateWithScope()
	full := m.GetState()
	if len(refresh.PBSBackups) != count || len(full.PBSBackups) != count {
		t.Fatalf("snapshot rows = %d refresh, %d full, want %d in both", len(refresh.PBSBackups), len(full.PBSBackups), count)
	}
	got, want := refresh.PBSBackups[7], full.PBSBackups[7]
	if len(got.Files) != 0 || got.VerificationRaw != nil {
		t.Fatalf("refresh copied artifact detail: files %v, verification %v", got.Files, got.VerificationRaw)
	}
	if len(want.Files) != 2 || want.VerificationRaw == nil {
		t.Fatalf("GetState lost artifact detail: %#v", want)
	}
	if got.ID != want.ID || got.Instance != want.Instance || got.Datastore != want.Datastore ||
		got.VMID != want.VMID || !got.BackupTime.Equal(want.BackupTime) || got.Verified != want.Verified {
		t.Fatalf("refresh row = %#v, want the identity of %#v", got, want)
	}

	// AllocsPerRun is process-wide, so leave room for other goroutines. One
	// file list and one verification map per backup would be 6000 or more.
	if allocs := testing.AllocsPerRun(5, func() { m.currentStateWithScope() }); allocs > count/2 {
		t.Fatalf("one refresh allocated %.0f times for %d backups", allocs, count)
	}
}
