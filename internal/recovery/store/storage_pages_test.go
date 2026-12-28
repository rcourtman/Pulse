package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func checkRecoveryPages(t *testing.T, s *Store, size int) {
	t.Helper()
	var journal, locking string
	var syncMode, timeout, page, frames, foreignKeys int
	for name, dst := range map[string]any{
		"journal_mode": &journal, "locking_mode": &locking, "synchronous": &syncMode, "busy_timeout": &timeout,
		"page_size": &page, "wal_autocheckpoint": &frames, "foreign_keys": &foreignKeys,
	} {
		if err := s.db.QueryRow("PRAGMA " + name).Scan(dst); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	wantFrames := 500
	if size == recoveryPageSize {
		wantFrames = 1000
	}
	if journal != "wal" || locking != "normal" || syncMode != 1 || timeout != 30000 || page != size || frames != wantFrames || foreignKeys != 1 {
		t.Fatalf("journal=%s locking=%s synchronous=%d timeout=%d page=%d frames=%d foreign_keys=%d", journal, locking, syncMode, timeout, page, frames, foreignKeys)
	}
}

func legacyRecoveryPages(t *testing.T, path string, page int) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(fmt.Sprintf("PRAGMA page_size=%d; PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL", page)); err != nil {
		t.Fatal(err)
	}
	s := &Store{db: db, retention: defaultRetention}
	if err := s.initSchema(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n < 400)
		INSERT INTO recovery_points(id,provider,kind,mode,outcome,provider_scope,item_type,
			subject_key,details_json,created_at_ms,updated_at_ms)
		SELECT printf('backup-%04d',n),'proxmox-pbs','backup','remote','success','scoped','vm',
			'res:guest',json_object('n',n,'notes',printf('%.*c',1600,'x')),n,n FROM seq`); err != nil {
		t.Fatal(err)
	}
	return db
}

func checkRecoveryPageHistory(t *testing.T, db *sql.DB) {
	t.Helper()
	var integrity string
	var n int
	if err := db.QueryRow("PRAGMA quick_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity=%q err=%v", integrity, err)
	}
	err := db.QueryRow(`SELECT COUNT(*) FROM recovery_points WHERE
		id=printf('backup-%04d',json_extract(details_json,'$.n')) AND
		json_extract(details_json,'$.notes')=? AND created_at_ms=json_extract(details_json,'$.n')`, strings.Repeat("x", 1600)).Scan(&n)
	if err != nil || n != 400 {
		t.Fatalf("preserved %d backup points, err=%v", n, err)
	}
}

func TestRecoveryPagesFreshAndLegacy(t *testing.T) {
	t.Parallel()
	for _, size := range []int{0, 4096, 8192} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "points.db")
			if size != 0 {
				db := legacyRecoveryPages(t, path, size)
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			want := recoveryPageSize
			if size == 8192 {
				want = size
			}
			for i := 0; i < 2; i++ {
				s, err := Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				checkRecoveryPages(t, s, want)
				if size != 0 {
					checkRecoveryPageHistory(t, s.db)
				}
				if info, statErr := os.Stat(path); statErr != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("db file mode = %v (err=%v), want 0600 after Open", info.Mode().Perm(), statErr)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestRecoveryPagesCheckpointAfterReconnect(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "points.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checkRecoveryPages(t, s, recoveryPageSize)
	// A replacement connection gets its settings from the DSN. It can
	// checkpoint sooner, even if the small page size was verified on Open.
	s.db.SetMaxIdleConns(0)
	s.db.SetMaxIdleConns(1)
	for name, want := range map[string]int{"wal_autocheckpoint": 500, "synchronous": 1, "page_size": recoveryPageSize} {
		var got int
		if err := s.db.QueryRow("PRAGMA " + name).Scan(&got); err != nil || got != want {
			t.Fatalf("%s=%d, want %d after reconnect, err=%v", name, got, want, err)
		}
	}
}

func TestRecoveryPagesBusyReaderAndRetry(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "points.db")
	old := legacyRecoveryPages(t, path, 4096)
	tx, err := old.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRow("SELECT count(*) FROM recovery_points").Scan(&n); err != nil || n != 400 {
		t.Fatalf("old view %d err=%v", n, err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checkRecoveryPages(t, s, 4096)
	checkRecoveryPageHistory(t, s.db)
	if _, err := s.db.Exec("UPDATE recovery_points SET size_bytes=99 WHERE id='backup-0001'"); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow("SELECT COUNT(*) FROM recovery_points WHERE size_bytes IS NOT NULL").Scan(&n); err != nil || n != 0 {
		t.Fatalf("reader saw %d concurrent updates, err=%v", n, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	checkRecoveryPages(t, fresh, recoveryPageSize)
	checkRecoveryPageHistory(t, fresh.db)
	if err := fresh.db.QueryRow("SELECT size_bytes FROM recovery_points WHERE id='backup-0001'").Scan(&n); err != nil || n != 99 {
		t.Fatalf("updated size=%d err=%v", n, err)
	}
}

// TestRecoveryPagesUnderLockFreeSpaceRecheck proves that resizeRecoveryPages
// rechecks available free space under the exclusive lock after switching to
// DELETE journal mode and aborts cleanly (leaving the store usable at 4 KiB
// in WAL mode) if free space drops after the initial pre-check.
func TestRecoveryPagesUnderLockFreeSpaceRecheck(t *testing.T) {
	recoveryFreeSpaceMu.Lock()
	origFreeSpace := recoveryFreeSpace
	var calls atomic.Int32
	recoveryFreeSpace = func(ctx context.Context, dir string) (uint64, error) {
		if calls.Add(1) == 1 {
			return 1 << 30, nil // Pre-lock check sees plenty of space.
		}
		return 1 << 20, nil // Under-lock recheck sees < 16 MiB headroom -> must abort before VACUUM.
	}
	recoveryFreeSpaceMu.Unlock()
	t.Cleanup(func() {
		recoveryFreeSpaceMu.Lock()
		recoveryFreeSpace = origFreeSpace
		recoveryFreeSpaceMu.Unlock()
	})

	path := filepath.Join(t.TempDir(), "points.db")
	db := legacyRecoveryPages(t, path, 4096)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if calls.Load() != 2 {
		t.Fatalf("free-space check called %d times, want 2 (pre-lock + under-exclusive-lock)", calls.Load())
	}
	checkRecoveryPages(t, s, 4096)
	checkRecoveryPageHistory(t, s.db)
}

func TestRecoveryPagesRestart(t *testing.T) {
	const key = "PULSE_TEST_RECOVERY_RESIZE"
	if path := os.Getenv(key); path != "" {
		db := legacyRecoveryPages(t, path, 4096)
		switch os.Getenv("PULSE_TEST_RECOVERY_STAGE") {
		case "wal":
			os.Exit(71) // No Close and no checkpoint of the new points.
		case "journal":
			if _, err := db.Exec("PRAGMA synchronous=EXTRA; PRAGMA locking_mode=EXCLUSIVE; PRAGMA journal_mode=DELETE"); err != nil {
				t.Fatal(err)
			}
			os.Exit(72)
		case "resized":
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := resizeRecoveryPages(ctx, db, path); err != nil {
				t.Fatal(err)
			}
			os.Exit(73) // No normal WAL reopen yet.
		case "hot_rollback_journal":
			if _, err := db.Exec("PRAGMA synchronous=EXTRA; PRAGMA locking_mode=EXCLUSIVE; PRAGMA journal_mode=DELETE"); err != nil {
				t.Fatal(err)
			}
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec("UPDATE recovery_points SET details_json='{\"corrupted\":true}' WHERE id='backup-0001'"); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path + "-journal"); err != nil {
				t.Fatalf("expected hot rollback journal before simulated crash: %v", err)
			}
			os.Exit(74) // Crash with active hot rollback journal on disk.
		}
		t.Fatal("missing crash stage")
	}
	t.Parallel()
	for i, stage := range []string{"wal", "journal", "resized", "hot_rollback_journal"} {
		path := filepath.Join(t.TempDir(), "points.db")
		cmd := exec.Command(os.Args[0], "-test.run=^TestRecoveryPagesRestart$")
		cmd.Env = append(os.Environ(), key+"="+path, "PULSE_TEST_RECOVERY_STAGE="+stage)
		out, err := cmd.CombinedOutput()
		if status, ok := err.(*exec.ExitError); !ok || status.ExitCode() != 71+i {
			t.Fatalf("%s: %v, %s", stage, err, out)
		}
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		checkRecoveryPages(t, s, recoveryPageSize)
		checkRecoveryPageHistory(t, s.db)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecoveryPagesWALBytes(t *testing.T) {
	t.Parallel()
	frameBytes := func(page int) int64 {
		path := filepath.Join(t.TempDir(), "points.db")
		db := legacyRecoveryPages(t, path, page)
		if _, err := db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 6; i++ {
			if _, err := db.Exec("UPDATE recovery_points SET updated_at_ms=updated_at_ms+1 WHERE id=?", fmt.Sprintf("backup-%04d", i*60)); err != nil {
				t.Fatal(err)
			}
		}
		info, err := os.Stat(path + "-wal")
		if err != nil {
			t.Fatal(err)
		}
		checkRecoveryPageHistory(t, db)
		return info.Size()
	}
	before, after := frameBytes(4096), frameBytes(recoveryPageSize)
	t.Logf("WAL bytes for identical updates: %d -> %d", before, after)
	if before <= 0 || after <= 0 || after >= before {
		t.Fatalf("small-page updates wrote %d bytes, want fewer than %d", after, before)
	}
}
