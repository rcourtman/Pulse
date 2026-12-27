package updates

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnsureApplyTargetIsNewer(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		current string
		target  string
		wantErr bool
	}{
		{"newer patch allowed", "6.0.4", "6.0.5", false},
		{"older patch blocked", "6.0.5", "6.0.4", true},
		{"same version blocked", "6.0.5", "6.0.5", true},
		{"rc to stable of same base allowed", "6.0.5-rc.4", "6.0.5", false},
		{"stable to rc of same base blocked", "6.0.5", "6.0.5-rc.4", true},
		{"older rc blocked", "6.0.5-rc.4", "6.0.5-rc.3", true},
		{"newer rc allowed", "6.0.5-rc.4", "6.0.5-rc.5", false},
		{"v prefix handled", "v6.0.5", "v6.0.6", false},
		{"unparseable current allowed", "not-a-version", "6.0.4", false},
		{"unparseable target allowed", "6.0.5", "not-a-version", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ensureApplyTargetIsNewer(tc.current, tc.target)
			if tc.wantErr && err == nil {
				t.Fatalf("expected downgrade error for current=%s target=%s", tc.current, tc.target)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for current=%s target=%s: %v", tc.current, tc.target, err)
			}
			if err != nil && !strings.Contains(err.Error(), "not newer than the running version") {
				t.Fatalf("expected canonical downgrade message, got %q", err.Error())
			}
		})
	}
}

func TestApplyUpdateRejectsDowngradeBeforeDownload(t *testing.T) {
	t.Setenv("PULSE_ALLOW_DOCKER_UPDATES", "true")
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	t.Setenv("PULSE_INSTALL_DIR", t.TempDir())

	oldBuildVersion := BuildVersion
	BuildVersion = "6.0.5"
	t.Cleanup(func() { BuildVersion = oldBuildVersion })

	manager := &Manager{}

	err := manager.ApplyUpdate(context.Background(), ApplyUpdateRequest{
		DownloadURL: "https://github.com/rcourtman/Pulse/releases/download/v6.0.4/pulse-v6.0.4-linux-amd64.tar.gz",
	})
	if err == nil {
		t.Fatal("expected downgrade to be rejected")
	}
	if !strings.Contains(err.Error(), "not newer than the running version") {
		t.Fatalf("expected downgrade rejection, got %v", err)
	}

	status := manager.GetStatus()
	if status.Status != "error" {
		t.Fatalf("expected error status after rejected downgrade, got %q", status.Status)
	}
}

func TestApplyUpdateAllowDowngradeSkipsGuard(t *testing.T) {
	t.Setenv("PULSE_ALLOW_DOCKER_UPDATES", "true")
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	t.Setenv("PULSE_INSTALL_DIR", t.TempDir())

	// Serve 404s locally so the apply fails fast at the download stage
	// without touching the real release host.
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	t.Setenv("PULSE_UPDATE_SERVER", server.URL)

	oldBuildVersion := BuildVersion
	BuildVersion = "6.0.5"
	t.Cleanup(func() { BuildVersion = oldBuildVersion })

	manager := &Manager{}

	// With the opt-in set the request must get past the downgrade guard; it
	// then fails later at the download step instead.
	err := manager.ApplyUpdate(context.Background(), ApplyUpdateRequest{
		DownloadURL:    server.URL + "/releases/download/v6.0.4/pulse-v6.0.4-linux-amd64.tar.gz",
		AllowDowngrade: true,
	})
	if err == nil {
		t.Fatal("expected apply to fail at a later stage in this environment")
	}
	if strings.Contains(err.Error(), "not newer than the running version") {
		t.Fatalf("expected the downgrade guard to be skipped, got %v", err)
	}
}

func TestExplicitDowngradeCannotInstallPreV6OnMigratedData(t *testing.T) {
	t.Setenv("PULSE_ALLOW_DOCKER_UPDATES", "true")
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	t.Setenv("PULSE_INSTALL_DIR", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("started a download for an incompatible installation: %s", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	t.Setenv("PULSE_UPDATE_SERVER", server.URL)
	oldBuildVersion := BuildVersion
	BuildVersion = "6.12.0"
	t.Cleanup(func() { BuildVersion = oldBuildVersion })

	err := (&Manager{}).ApplyUpdate(context.Background(), ApplyUpdateRequest{
		DownloadURL:    server.URL + "/releases/download/v5.1.36/pulse-v5.1.36-linux-amd64.tar.gz",
		AllowDowngrade: true,
	})
	if err == nil || !strings.Contains(err.Error(), "matching data") {
		t.Fatalf("expected the current stores to be protected, got %v", err)
	}
}

func TestValidateRetainedBackupDir(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)

	valid := filepath.Join(dataDir, "backup-20260710-010101")
	if err := os.MkdirAll(valid, 0755); err != nil {
		t.Fatalf("mkdir valid backup: %v", err)
	}

	t.Run("accepts managed backup", func(t *testing.T) {
		got, err := validateRetainedBackupDir(valid)
		if err != nil {
			t.Fatalf("expected managed backup to validate: %v", err)
		}
		if got != filepath.Clean(valid) {
			t.Fatalf("expected %q, got %q", valid, got)
		}
	})

	t.Run("rejects path outside managed roots", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "backup-20260710-010101")
		if err := os.MkdirAll(outside, 0755); err != nil {
			t.Fatalf("mkdir outside backup: %v", err)
		}
		if _, err := validateRetainedBackupDir(outside); err == nil {
			t.Fatal("expected unmanaged path to be rejected")
		}
	})

	t.Run("rejects wrong prefix inside managed root", func(t *testing.T) {
		wrongPrefix := filepath.Join(dataDir, "snapshots-20260710-010101")
		if err := os.MkdirAll(wrongPrefix, 0755); err != nil {
			t.Fatalf("mkdir wrong prefix: %v", err)
		}
		if _, err := validateRetainedBackupDir(wrongPrefix); err == nil {
			t.Fatal("expected wrong-prefix path to be rejected")
		}
	})

	t.Run("rejects missing directory", func(t *testing.T) {
		missing := filepath.Join(dataDir, "backup-19990101-000000")
		_, err := validateRetainedBackupDir(missing)
		if err == nil || !strings.Contains(err.Error(), "no longer exists") {
			t.Fatalf("expected missing-backup error, got %v", err)
		}
	})
}

// useFakeServerBinary points the manager at a disposable installed server
// binary and puts a runnable one of the given version in backupDir, so a
// rollback does not overwrite the running test executable.
func useFakeServerBinary(t *testing.T, m *Manager, backupDir, version string) string {
	t.Helper()
	installed := filepath.Join(t.TempDir(), "pulse")
	writeTestFile(t, installed, "newer server")
	m.serverBinaryPathFn = func() (string, error) { return installed, nil }
	backedUp := filepath.Join(backupDir, "pulse")
	writeTestFile(t, backedUp, "#!/bin/sh\necho Pulse v"+version+"\n")
	if err := os.Chmod(backedUp, 0755); err != nil {
		t.Fatalf("chmod backup binary: %v", err)
	}
	return installed
}

func TestRollbackRejectsAnEarlierDataFormatBeforeChangingTheInstallation(t *testing.T) {
	t.Setenv("PULSE_ALLOW_DOCKER_UPDATES", "true")
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	t.Setenv("PULSE_INSTALL_DIR", t.TempDir())
	backup := filepath.Join(dataDir, "backup-20260710-020202")
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	history, err := NewUpdateHistory(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{history: history}
	installed := useFakeServerBinary(t, manager, backup, "5.1.36")
	for _, version := range []string{"5.1.36", "v5.1.36", "5.1.36+build.1"} {
		t.Run(version, func(t *testing.T) {
			id, err := history.CreateEntry(context.Background(), UpdateHistoryEntry{
				Action: "update", Status: StatusSuccess, VersionFrom: version, VersionTo: "6.12.0", BackupPath: backup,
			})
			if err != nil {
				t.Fatal(err)
			}
			before := len(history.ListEntries(HistoryFilter{}))
			err = manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: id})
			if err == nil || !strings.Contains(err.Error(), "matching data") {
				t.Fatalf("expected a matching-data warning, got %v", err)
			}
			if got := readTestFile(t, installed); got != "newer server" {
				t.Fatalf("replaced the running server with %q", got)
			}
			entry, err := history.GetEntry(id)
			if err != nil || entry.Status != StatusSuccess || entry.BackupPath != backup || len(history.ListEntries(HistoryFilter{})) != before {
				t.Fatalf("rollback changed update history: entry=%+v err=%v", entry, err)
			}
		})
	}
}

func TestRollbackChecksLegacyBinaryWhenHistoryLacksTheVersion(t *testing.T) {
	manager := &Manager{}
	backup := t.TempDir()
	installed := useFakeServerBinary(t, manager, backup, "5.1.36")
	err := manager.verifyBackupBinary(context.Background(), backup, "")
	if err != ErrIncompatibleRollback {
		t.Fatalf("expected a matching-data warning from the binary, got %v", err)
	}
	if got := readTestFile(t, installed); got != "newer server" {
		t.Fatalf("replaced the running server with %q", got)
	}
}

func TestRollbackToBackupRestoresFilesAndRecordsHistory(t *testing.T) {
	t.Setenv("PULSE_ALLOW_DOCKER_UPDATES", "true")
	dataDir := t.TempDir()
	installDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	t.Setenv("PULSE_INSTALL_DIR", installDir)

	// Backup contents captured before the recorded update.
	backupDir := filepath.Join(dataDir, "backup-20260710-020202")
	if err := os.MkdirAll(filepath.Join(backupDir, "config"), 0755); err != nil {
		t.Fatalf("mkdir backup config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(backupDir, "config", "system.json"), []byte(`{"restored":true}`), 0600); err != nil {
		t.Fatalf("write backup config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(backupDir, ".env"), []byte("RESTORED=1\n"), 0600); err != nil {
		t.Fatalf("write backup env: %v", err)
	}
	if err := os.WriteFile(filepath.Join(backupDir, "VERSION"), []byte("6.0.4\n"), 0644); err != nil {
		t.Fatalf("write backup VERSION: %v", err)
	}

	// Current install state that the rollback must replace.
	if err := os.MkdirAll(filepath.Join(installDir, "config"), 0755); err != nil {
		t.Fatalf("mkdir install config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(installDir, "config", "system.json"), []byte(`{"restored":false}`), 0600); err != nil {
		t.Fatalf("write install config: %v", err)
	}

	history, err := NewUpdateHistory(t.TempDir())
	if err != nil {
		t.Fatalf("NewUpdateHistory: %v", err)
	}
	sourceEventID, err := history.CreateEntry(context.Background(), UpdateHistoryEntry{
		Action:      "update",
		Status:      StatusSuccess,
		VersionFrom: "6.0.4",
		VersionTo:   "6.0.5",
		BackupPath:  backupDir,
	})
	if err != nil {
		t.Fatalf("CreateEntry: %v", err)
	}

	manager := &Manager{history: history}
	installedBinary := useFakeServerBinary(t, manager, backupDir, "6.0.4")

	if err := manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: sourceEventID}); err != nil {
		t.Fatalf("RollbackToBackup: %v", err)
	}
	if got := readTestFile(t, installedBinary); !strings.Contains(got, "v6.0.4") {
		t.Fatalf("installed server after rollback = %q, want the backed up 6.0.4", got)
	}

	restoredConfig, err := os.ReadFile(filepath.Join(installDir, "config", "system.json"))
	if err != nil {
		t.Fatalf("read restored config: %v", err)
	}
	if !strings.Contains(string(restoredConfig), `"restored":true`) {
		t.Fatalf("expected config to be restored from backup, got %s", restoredConfig)
	}
	restoredEnv, err := os.ReadFile(filepath.Join(installDir, ".env"))
	if err != nil {
		t.Fatalf("read restored .env: %v", err)
	}
	if !strings.Contains(string(restoredEnv), "RESTORED=1") {
		t.Fatalf("expected .env to be restored, got %s", restoredEnv)
	}

	source, err := history.GetEntry(sourceEventID)
	if err != nil {
		t.Fatalf("GetEntry source: %v", err)
	}
	if source.Status != StatusRolledBack {
		t.Fatalf("expected source entry to be marked rolled_back, got %q", source.Status)
	}

	entries := history.ListEntries(HistoryFilter{Action: "rollback"})
	if len(entries) != 1 {
		t.Fatalf("expected one rollback history entry, got %d", len(entries))
	}
	rollback := entries[0]
	if rollback.Status != StatusSuccess {
		t.Fatalf("expected rollback entry success, got %q", rollback.Status)
	}
	if rollback.VersionTo != "6.0.4" {
		t.Fatalf("expected rollback target version 6.0.4, got %q", rollback.VersionTo)
	}
	if rollback.RelatedEventID != sourceEventID {
		t.Fatalf("expected rollback to reference the source update entry")
	}

	status := manager.GetStatus()
	if status.Status != "completed" {
		t.Fatalf("expected completed status after rollback, got %q", status.Status)
	}
}

func TestRollbackToBackupRejectsBadRequests(t *testing.T) {
	t.Setenv("PULSE_ALLOW_DOCKER_UPDATES", "true")
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	t.Setenv("PULSE_INSTALL_DIR", t.TempDir())

	history, err := NewUpdateHistory(t.TempDir())
	if err != nil {
		t.Fatalf("NewUpdateHistory: %v", err)
	}
	manager := &Manager{history: history}

	t.Run("no history sink", func(t *testing.T) {
		bare := &Manager{}
		if err := bare.RollbackToBackup(context.Background(), RollbackRequest{EventID: "x"}); err == nil {
			t.Fatal("expected error without history")
		}
	})

	t.Run("empty event ID", func(t *testing.T) {
		err := manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: "  "})
		if err == nil || !strings.Contains(err.Error(), "event ID is required") {
			t.Fatalf("expected event ID error, got %v", err)
		}
	})

	t.Run("unknown entry", func(t *testing.T) {
		err := manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: "does-not-exist"})
		if err == nil || !strings.Contains(err.Error(), "history entry not found") {
			t.Fatalf("expected not-found error, got %v", err)
		}
	})

	t.Run("entry without backup", func(t *testing.T) {
		eventID, err := history.CreateEntry(context.Background(), UpdateHistoryEntry{
			Action: "update",
			Status: StatusSuccess,
		})
		if err != nil {
			t.Fatalf("CreateEntry: %v", err)
		}
		rollbackErr := manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: eventID})
		if rollbackErr == nil || !strings.Contains(rollbackErr.Error(), "no retained backup") {
			t.Fatalf("expected no-backup error, got %v", rollbackErr)
		}
	})

	t.Run("pruned backup directory", func(t *testing.T) {
		eventID, err := history.CreateEntry(context.Background(), UpdateHistoryEntry{
			Action:     "update",
			Status:     StatusSuccess,
			BackupPath: filepath.Join(dataDir, "backup-20200101-000000"),
		})
		if err != nil {
			t.Fatalf("CreateEntry: %v", err)
		}
		rollbackErr := manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: eventID})
		if rollbackErr == nil || !strings.Contains(rollbackErr.Error(), "no longer exists") {
			t.Fatalf("expected missing-backup error, got %v", rollbackErr)
		}
	})

	t.Run("concurrent update in flight", func(t *testing.T) {
		backupDir := filepath.Join(dataDir, "backup-20260710-030303")
		if err := os.MkdirAll(backupDir, 0755); err != nil {
			t.Fatalf("mkdir backup: %v", err)
		}
		writeTestFile(t, filepath.Join(backupDir, "pulse"), "server")
		eventID, err := history.CreateEntry(context.Background(), UpdateHistoryEntry{
			Action:     "update",
			Status:     StatusSuccess,
			BackupPath: backupDir,
		})
		if err != nil {
			t.Fatalf("CreateEntry: %v", err)
		}

		manager.updateMu.Lock()
		manager.updateInFlight = true
		manager.updateMu.Unlock()
		t.Cleanup(func() {
			manager.updateMu.Lock()
			manager.updateInFlight = false
			manager.updateMu.Unlock()
		})

		rollbackErr := manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: eventID})
		if rollbackErr == nil || !strings.Contains(rollbackErr.Error(), "already in progress") {
			t.Fatalf("expected in-progress error, got %v", rollbackErr)
		}
	})
}

// PULSE_CONFIG_DIR=/opt/pulse/data (or /opt/pulse/config) puts the live data
// where the snapshot copies its "data" and "config" directories from. Rolling
// back used to delete that directory first, with the snapshot inside it.
func TestRestoreBackupKeepsLiveDataInsideInstallDir(t *testing.T) {
	for _, dir := range []string{"data", "config"} {
		t.Run(dir, func(t *testing.T) {
			installDir := t.TempDir()
			dataDir := filepath.Join(installDir, dir)
			t.Setenv("PULSE_INSTALL_DIR", installDir)
			t.Setenv("PULSE_DATA_DIR", dataDir)
			writeTestFile(t, filepath.Join(dataDir, "nodes.enc"), "before update")

			installed := filepath.Join(t.TempDir(), "pulse")
			writeTestFile(t, installed, "server")
			manager := &Manager{serverBinaryPathFn: func() (string, error) { return installed, nil }}
			backupDir, err := manager.createBackup(context.Background())
			if err != nil {
				t.Fatalf("createBackup: %v", err)
			}
			if _, err := os.Stat(filepath.Join(backupDir, dir)); !os.IsNotExist(err) {
				t.Fatalf("snapshot copied the live data directory into itself, stat err: %v", err)
			}
			// Snapshots written by earlier versions can contain the directory.
			writeTestFile(t, filepath.Join(backupDir, dir, "nodes.enc"), "before update")
			writeTestFile(t, filepath.Join(dataDir, "nodes.enc"), "changed after update")

			if err := manager.restoreBackup(backupDir, "", ""); err != nil {
				t.Fatalf("restoreBackup: %v", err)
			}
			if got := readTestFile(t, filepath.Join(dataDir, "nodes.enc")); got != "changed after update" {
				t.Fatalf("live data = %q, want the newer content kept", got)
			}
			if _, err := os.Stat(backupDir); err != nil {
				t.Fatalf("restoring deleted the snapshot: %v", err)
			}
		})
	}
}

// A backup without a working server of the recorded version cannot return the
// install to that version. It used to be "restored" anyway: a missing binary
// reported success with the version unchanged, and a cut-off one replaced the
// running server with a file that does not start.
func TestRollbackToBackupRefusesUnusableBackupBinary(t *testing.T) {
	t.Setenv("PULSE_ALLOW_DOCKER_UPDATES", "true")
	for name, tc := range map[string]struct {
		binary string
		want   string
	}{
		"missing":       {want: "no retained backup can be used"},
		"cut off":       {binary: "\x7fELF\x02\x01", want: "is damaged"},
		"other version": {binary: "#!/bin/sh\necho Pulse v6.0.3\n", want: "is damaged"},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := t.TempDir()
			t.Setenv("PULSE_DATA_DIR", dataDir)
			t.Setenv("PULSE_INSTALL_DIR", t.TempDir())
			backupDir := filepath.Join(dataDir, "backup-20260710-040404")
			history, err := NewUpdateHistory(t.TempDir())
			if err != nil {
				t.Fatalf("NewUpdateHistory: %v", err)
			}
			eventID, err := history.CreateEntry(context.Background(), UpdateHistoryEntry{
				Action: "update", Status: StatusSuccess, VersionFrom: "6.0.4", VersionTo: "6.0.5", BackupPath: backupDir,
			})
			if err != nil {
				t.Fatalf("CreateEntry: %v", err)
			}
			manager := &Manager{history: history}
			installed := useFakeServerBinary(t, manager, backupDir, "6.0.4")
			backedUp := filepath.Join(backupDir, "pulse")
			if err := os.Remove(backedUp); err != nil {
				t.Fatalf("remove backup binary: %v", err)
			}
			if tc.binary != "" {
				writeTestFile(t, backedUp, tc.binary)
			}

			err = manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: eventID})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RollbackToBackup error = %v, want %q", err, tc.want)
			}
			if got := readTestFile(t, installed); got != "newer server" {
				t.Fatalf("installed server was changed to %q", got)
			}
			source, err := history.GetEntry(eventID)
			if err != nil || source.Status != StatusSuccess {
				t.Fatalf("source entry = %+v, err %v; want it to stay successful", source, err)
			}
		})
	}
}

func TestCreateBackupFailsWithoutServerBinaryAndLeavesNoBackup(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	t.Setenv("PULSE_INSTALL_DIR", t.TempDir())
	manager := &Manager{serverBinaryPathFn: func() (string, error) {
		return filepath.Join(dataDir, "missing"), nil
	}}
	if backupDir, err := manager.createBackup(context.Background()); err == nil {
		t.Fatalf("createBackup returned %q without a server binary in it", backupDir)
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatalf("read data dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed backup left %v behind", entries)
	}
}

// A rollback used to reopen for further rollbacks while its restart was
// pending, and to end the process without the shutdown that saves recent
// readings and closes databases.
func TestRollbackRestartsGracefullyAndStaysClosedUntilThen(t *testing.T) {
	withBuildVersion(t, "6.0.5")
	if info, _ := GetCurrentVersion(); info.IsDocker {
		t.Skip("rollback is refused in Docker")
	}
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	t.Setenv("PULSE_INSTALL_DIR", t.TempDir())
	history, err := NewUpdateHistory(t.TempDir())
	if err != nil {
		t.Fatalf("NewUpdateHistory: %v", err)
	}
	backupDir := filepath.Join(dataDir, "backup-20260710-050505")
	eventID, err := history.CreateEntry(context.Background(), UpdateHistoryEntry{
		Action: "update", Status: StatusSuccess, VersionFrom: "6.0.4", VersionTo: "6.0.5", BackupPath: backupDir,
	})
	if err != nil {
		t.Fatalf("CreateEntry: %v", err)
	}

	lockDir := t.TempDir()
	broadcaster := NewSSEBroadcaster()
	manager := &Manager{
		history:          history,
		sseBroadcast:     broadcaster,
		installLockDirFn: func() string { return lockDir },
	}
	useFakeServerBinary(t, manager, backupDir, "6.0.4")
	streamsClosed := make(chan bool, 1)
	manager.SetRestartHook(func() { streamsClosed <- broadcaster.closed.Load() })

	if err := manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: eventID}); err != nil {
		t.Fatalf("RollbackToBackup: %v", err)
	}
	err = manager.RollbackToBackup(context.Background(), RollbackRequest{EventID: eventID})
	if err == nil || !strings.Contains(err.Error(), "already in progress") {
		t.Fatalf("second rollback before the restart: err = %v, want already in progress", err)
	}
	select {
	case closed := <-streamsClosed:
		if !closed {
			t.Fatal("restart was triggered while progress streams were still open")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("rollback never triggered the graceful restart")
	}
}

// PULSE_METRICS_DB_PATH can point into the install directory while the rest of
// the data is elsewhere. A rollback used to put back the old copy of it.
func TestRestoreBackupKeepsMetricsDatabaseInsideInstallDir(t *testing.T) {
	installDir := t.TempDir()
	metricsDB := filepath.Join(installDir, "data", "metrics", "metrics.db")
	t.Setenv("PULSE_INSTALL_DIR", installDir)
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	t.Setenv("PULSE_METRICS_DB_PATH", metricsDB)
	writeTestFile(t, metricsDB, "before update")

	manager := &Manager{}
	useFakeServerBinary(t, manager, t.TempDir(), "6.0.4")
	backupDir, err := manager.createBackup(context.Background())
	if err != nil {
		t.Fatalf("createBackup: %v", err)
	}
	// Snapshots written by earlier versions contain the directory.
	writeTestFile(t, filepath.Join(backupDir, "data", "metrics", "metrics.db"), "before update")
	writeTestFile(t, metricsDB, "after update")
	if err := manager.restoreBackup(backupDir, "", ""); err != nil {
		t.Fatalf("restoreBackup: %v", err)
	}
	if got := readTestFile(t, metricsDB); got != "after update" {
		t.Fatalf("metrics database = %q, want the live one kept", got)
	}
}

func TestCreateBackupLeavesOutDirectoryItCannotCopyInFull(t *testing.T) {
	installDir := t.TempDir()
	t.Setenv("PULSE_INSTALL_DIR", installDir)
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	writeTestFile(t, filepath.Join(installDir, "config", "a.json"), "a")
	// A socket cannot be opened as a file, whoever runs the test.
	t.Chdir(filepath.Join(installDir, "config"))
	socket, err := net.Listen("unix", "b.sock")
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	defer socket.Close()

	manager := &Manager{}
	useFakeServerBinary(t, manager, t.TempDir(), "6.0.4")
	backupDir, err := manager.createBackup(context.Background())
	if err != nil {
		t.Fatalf("createBackup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(backupDir, "config")); !os.IsNotExist(err) {
		t.Fatalf("snapshot kept an incomplete config directory, stat err: %v", err)
	}
}
