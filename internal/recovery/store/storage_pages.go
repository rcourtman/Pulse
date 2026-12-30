package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/shirou/gopsutil/v4/disk"
)

// A point and its indexes usually change in different parts of each tree.
// At 1 KiB per page each poll writes fewer bytes but at least as many
// frames as the old 4 KiB layout. Keep the original checkpoint cadence.
const (
	recoveryPageSize        = 1024
	recoveryCheckpointPages = 1000
	recoveryMaxAutoBytes    = 64 << 20
	recoveryMaxAutoPages    = recoveryMaxAutoBytes / 4096
	recoveryFreeHeadroom    = 16 << 20
)

type recoveryQueryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// recoveryFreeSpace returns available bytes on the filesystem holding dir.
// Protected by recoveryFreeSpaceMu so tests can override it safely under -race.
var (
	recoveryFreeSpaceMu sync.RWMutex
	recoveryFreeSpace   = defaultRecoveryFreeSpace
)

func defaultRecoveryFreeSpace(ctx context.Context, dir string) (uint64, error) {
	usage, err := disk.UsageWithContext(ctx, dir)
	if err != nil {
		return 0, err
	}
	return usage.Free, nil
}

func currentRecoveryFreeSpace(ctx context.Context, dir string) (uint64, error) {
	recoveryFreeSpaceMu.RLock()
	fn := recoveryFreeSpace
	recoveryFreeSpaceMu.RUnlock()
	return fn(ctx, dir)
}

// Only touch the old default page size. VACUUM takes an exclusive lock,
// copies the database, and journals the original. Bound this one-time
// startup work well inside the ordinary 30 second enrollment wait. If
// another opener is using the file, leave it available in its old format.
func prepareRecoveryPages(db *sql.DB, path string) error {
	var size int
	if err := db.QueryRow("PRAGMA page_size").Scan(&size); err != nil {
		return err
	}
	if size == 4096 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := resizeRecoveryPages(ctx, db, path); err != nil {
			log.Debug().Err(err).Msg("Leaving recovery database at its existing page size")
		}
		if err := db.QueryRow("PRAGMA page_size").Scan(&size); err != nil {
			return err
		}
	}
	if size == recoveryPageSize {
		// The store has one connection. Only raise the large-page limit
		// after verifying the actual size. A reconnect uses the lower
		// threshold in the DSN until the next Open.
		_, err := db.Exec(fmt.Sprintf("PRAGMA wal_autocheckpoint=%d", recoveryCheckpointPages))
		return err
	}
	return nil
}

// checkRecoveryRebuildCapacity verifies that the database holds recovery_points,
// stays within the 64 MiB automatic-conversion cap, and has room for three
// copies plus 16 MiB headroom. Called both before taking the exclusive lock
// (fast skip) and again under the exclusive lock after switching to DELETE
// journal mode so concurrent WAL growth or disk exhaustion cannot slip past
// the pre-check before VACUUM runs.
func checkRecoveryRebuildCapacity(ctx context.Context, q recoveryQueryRower, path string) (bool, error) {
	var pages uint64
	var hasPoints bool
	err := q.QueryRowContext(ctx, `SELECT page_count, EXISTS(
		SELECT 1 FROM sqlite_schema WHERE type='table' AND name='recovery_points'
	) FROM pragma_page_count`).Scan(&pages, &hasPoints)
	if err != nil || !hasPoints {
		return false, err
	}
	// An interrupted rebuild of a large file would have to restart on
	// every open. Limit automatic conversion to small stores.
	if pages == 0 || pages > recoveryMaxAutoPages {
		return false, nil
	}
	dbBytes := pages * 4096
	if info, statErr := os.Stat(path); statErr == nil && info.Size() > 0 {
		if fileBytes := uint64(info.Size()); fileBytes > dbBytes {
			dbBytes = fileBytes
		}
	}
	if dbBytes > recoveryMaxAutoBytes {
		return false, nil
	}
	freeBytes, err := currentRecoveryFreeSpace(ctx, filepath.Dir(path))
	if err != nil {
		return false, err
	}
	if freeBytes < dbBytes*3+recoveryFreeHeadroom {
		return false, fmt.Errorf("insufficient free space for recovery database rebuild")
	}
	return true, nil
}

func resizeRecoveryPages(ctx context.Context, db *sql.DB, path string) error {
	ok, err := checkRecoveryRebuildCapacity(ctx, db, path)
	if err != nil || !ok {
		return err
	}

	// Discard this connection even on error. The next one always uses
	// ordinary shared WAL access, the configured busy timeout and NORMAL
	// synchronization, including after an interrupted mode change.
	db.SetMaxIdleConns(0)
	defer db.SetMaxIdleConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// SQLite only changes page size in rollback journal mode. EXTRA
	// includes the directory sync after unlinking the journal. Keep the
	// lock until close and never wait for a live reader or writer.
	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout=0; PRAGMA synchronous=EXTRA; PRAGMA locking_mode=EXCLUSIVE"); err != nil {
		return err
	}
	var mode string
	if err := conn.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" {
		return fmt.Errorf("cannot change recovery page size in %s mode", mode)
	}
	// A concurrent startup can have finished or written WAL frames while
	// acquiring the lock. Recheck page size, database size, and free space
	// under the exclusive lock before VACUUM.
	var size int
	if err := conn.QueryRowContext(ctx, "PRAGMA page_size").Scan(&size); err != nil || size != 4096 {
		return err
	}
	ok, err = checkRecoveryRebuildCapacity(ctx, conn, path)
	if err != nil || !ok {
		return err
	}
	_, err = conn.ExecContext(ctx, fmt.Sprintf("PRAGMA page_size=%d; VACUUM", recoveryPageSize))
	return err
}
