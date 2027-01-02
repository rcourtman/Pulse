package cloudcp

import (
	"archive/tar"
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// Client runtimes keep writing during a backup. A database file and its WAL
// read at different moments do not belong together, so the archive must hold
// one self-contained database.
func TestProviderMSPBackupSnapshotsRunningClientDatabases(t *testing.T) {
	cfg := testProviderMSPBackupConfig(t)
	if err := seedProviderMSPBackupRegistry(t, cfg).Close(); err != nil {
		t.Fatal(err)
	}
	clientDir := filepath.Join(cfg.TenantsDir(), "t-ACTIVE001")
	if err := os.MkdirAll(clientDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(clientDir, "metrics.db")
	live, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=wal_autocheckpoint(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	live.SetMaxOpenConns(1)
	for _, stmt := range []string{"CREATE TABLE points (v INTEGER)", "INSERT INTO points VALUES (1), (2), (3)"} {
		if _, err := live.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dbPath, 0o600); err != nil {
		t.Fatal(err)
	}
	// A damaged database must not stop every other client being backed up.
	for name, content := range map[string]string{"broken.db": "not a database", "broken.db-wal": "its wal"} {
		if err := os.WriteFile(filepath.Join(clientDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	archivePath := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := CreateProviderMSPBackup(context.Background(), cfg, archivePath); err != nil {
		t.Fatalf("CreateProviderMSPBackup: %v", err)
	}
	if _, err := VerifyProviderMSPBackup(context.Background(), archivePath); err != nil {
		t.Fatalf("VerifyProviderMSPBackup: %v", err)
	}
	entries := readProviderMSPBackupEntries(t, archivePath)

	restored := filepath.Join(t.TempDir(), "metrics.db")
	if err := os.WriteFile(restored, entries["tenants/t-ACTIVE001/metrics.db"], 0o600); err != nil {
		t.Fatal(err)
	}
	copyDB, err := sql.Open("sqlite", restored)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	var rows int
	if err := copyDB.QueryRow("SELECT COUNT(*) FROM points").Scan(&rows); err != nil || rows != 3 {
		t.Errorf("client database in the backup has %d rows (%v), want 3", rows, err)
	}
	for _, sidecar := range []string{"metrics.db-wal", "metrics.db-shm"} {
		if _, ok := entries["tenants/t-ACTIVE001/"+sidecar]; ok {
			t.Errorf("backup holds %s beside the snapshot", sidecar)
		}
	}
	if got := string(entries["tenants/t-ACTIVE001/broken.db"]) + "|" + string(entries["tenants/t-ACTIVE001/broken.db-wal"]); got != "not a database|its wal" {
		t.Errorf("damaged database was not copied as it is: %q", got)
	}
	if _, err := live.Exec("INSERT INTO points VALUES (4)"); err != nil {
		t.Errorf("client runtime could not write after the backup: %v", err)
	}
}

// Files under /proc report size 0 but have content, like a log that grows
// after its size was read.
func TestProviderMSPBackupFileMayGrowWhileCopied(t *testing.T) {
	const growing = "/proc/self/status"
	if info, err := os.Stat(growing); err != nil || info.Size() != 0 {
		t.Skip("needs /proc")
	}
	var out strings.Builder
	tw := tar.NewWriter(&out)
	if err := addProviderMSPBackupFile(tw, growing, "tenants/t-1/pulse.log", 0); err != nil {
		t.Fatalf("backup failed because a log grew: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(strings.NewReader(out.String()))
	if _, err := tr.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatalf("archive is damaged after the grown file: %v", err)
	}
}
