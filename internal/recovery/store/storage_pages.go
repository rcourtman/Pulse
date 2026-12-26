package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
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
)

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

func resizeRecoveryPages(ctx context.Context, db *sql.DB, path string) error {
	var pages uint64
	var hasPoints bool
	err := db.QueryRowContext(ctx, `SELECT page_count, EXISTS(
		SELECT 1 FROM sqlite_schema WHERE type='table' AND name='recovery_points'
	) FROM pragma_page_count`).Scan(&pages, &hasPoints)
	if err != nil || !hasPoints {
		return err
	}
	// An interrupted rebuild of a large file would have to restart on
	// every open. Limit automatic conversion to small stores.
	const maxPages = (64 << 20) / 4096
	if pages == 0 || pages > maxPages {
		return nil
	}
	usage, err := disk.UsageWithContext(ctx, filepath.Dir(path))
	if err != nil {
		return err
	}
	if usage.Free < pages*4096*3+(16<<20) {
		return fmt.Errorf("insufficient free space for recovery database rebuild")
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
	// A concurrent startup can have finished while acquiring the lock.
	var size int
	if err := conn.QueryRowContext(ctx, "PRAGMA page_size").Scan(&size); err != nil || size != 4096 {
		return err
	}
	_, err = conn.ExecContext(ctx, fmt.Sprintf("PRAGMA page_size=%d; VACUUM", recoveryPageSize))
	return err
}
