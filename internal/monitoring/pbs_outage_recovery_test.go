package monitoring

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// pollPBSOnSchedule polls without pretending that the backup interval passed.
func pollPBSOnSchedule(t *testing.T, f *pbsNamespacePollFixture) {
	t.Helper()
	f.m.pollPBSInstance(context.Background(), "pbs-main", f.client)
	f.wait(t)
}

// With a long backup interval, an outage at the moment the backup scan is due
// must not put the next scan off by another whole interval.
func TestPBSBackupScanIsNotPutOffByAnOutage(t *testing.T) {
	t.Parallel()
	f := newPBSNamespacePollFixture(t)
	f.m.config.BackupPollingInterval = 24 * time.Hour
	f.datastoreStatus.Store(http.StatusServiceUnavailable)
	pollPBSOnSchedule(t, f)
	if reads := f.backupReads.Load(); reads != 0 {
		t.Fatalf("%d backup reads while the datastores could not be listed", reads)
	}
	last := f.m.lastPBSBackupPoll["pbs-main"]
	if due, _, _ := f.m.shouldRunBackupPoll(last, time.Now()); due {
		t.Error("a failed scan is repeated on every poll")
	}

	f.datastoreStatus.Store(0)
	f.m.mu.Lock()
	f.m.lastPBSBackupPoll["pbs-main"] = last.Add(-2 * f.m.backupPollCyclePeriod())
	f.m.mu.Unlock()
	pollPBSOnSchedule(t, f)
	if len(f.points(t, "pbs-main")) != 2 {
		t.Fatal("backups not read soon after the outage")
	}
	if due, _, _ := f.m.shouldRunBackupPoll(f.m.lastPBSBackupPoll["pbs-main"], time.Now().Add(23*time.Hour)); due {
		t.Error("the configured interval no longer applies after a good scan")
	}
}

// After repeated refused logins Pulse drops the server's backups. Once access
// works again they must be read soon, not at the next scheduled scan.
func TestPBSBackupsReturnWhenAccessIsRestored(t *testing.T) {
	t.Parallel()
	f := newPBSNamespacePollFixture(t)
	f.m.config.BackupPollingInterval = 24 * time.Hour
	f.m.authFailures, f.m.lastAuthAttempt = map[string]int{}, map[string]time.Time{}
	pollPBSOnSchedule(t, f)
	if n := len(f.m.state.GetSnapshot().PBSBackups); n != 2 {
		t.Fatalf("healthy poll read %d backups, want 2", n)
	}
	f.versionStatus.Store(http.StatusUnauthorized)
	f.datastoreStatus.Store(http.StatusUnauthorized)
	for range 5 {
		pollPBSOnSchedule(t, f)
	}
	f.versionStatus.Store(0)
	f.datastoreStatus.Store(0)
	f.m.mu.Lock()
	f.m.lastPBSBackupPoll["pbs-main"] = f.m.lastPBSBackupPoll["pbs-main"].Add(-2 * f.m.backupPollCyclePeriod())
	f.m.mu.Unlock()
	pollPBSOnSchedule(t, f)
	if n := len(f.m.state.GetSnapshot().PBSBackups); n != 2 {
		t.Errorf("%d backups after access was restored, want 2", n)
	}
}
