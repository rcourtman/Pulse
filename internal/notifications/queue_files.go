package notifications

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const queueFilePerm = 0o600

// secureQueueFiles keeps the queue database readable only by its owner. Rows
// hold the destination settings used for a send, passwords and tokens included.
// It runs before SQLite opens the database, because SQLite gives the -wal and
// -shm files it creates later the mode of the database file.
//
// A volume that cannot store modes must not stop alerts from being sent, so a
// failure is logged and the queue still opens.
func secureQueueFiles(dbPath string) {
	file, err := os.OpenFile(dbPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, queueFilePerm)
	if err == nil {
		err = file.Close()
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		log.Warn().Err(err).Msg("Could not create the notification queue file with owner-only access")
	}

	// SQLite follows a link and keeps -wal and -shm beside the real file.
	if target, err := filepath.EvalSymlinks(dbPath); err == nil {
		dbPath = target
	}
	for _, path := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			if !info.Mode().IsRegular() || info.Mode().Perm() == queueFilePerm {
				continue
			}
			err = os.Chmod(path, queueFilePerm)
		}
		if err != nil {
			log.Warn().Err(err).Str("path", path).Msg("Could not limit a notification queue file to its owner")
		}
	}
}

var errQueueDamaged = errors.New("notification queue database is damaged")

// checkQueueIntegrity finds damage that opening the file does not touch. It
// reports only a broken file structure, not rows that miss a constraint.
func checkQueueIntegrity(db *sql.DB) error {
	var finding string
	if err := db.QueryRow(`PRAGMA quick_check(1)`).Scan(&finding); err != nil {
		return fmt.Errorf("check notification queue: %w", err)
	}
	if strings.HasPrefix(finding, "*** in database") {
		return fmt.Errorf("%w: %s", errQueueDamaged, finding)
	}
	return nil
}

// isDamagedDatabase reports whether the file itself is unusable. A full disk, a
// lock, or missing access is not damage and must never cost the saved queue.
func isDamagedDatabase(err error) bool {
	if errors.Is(err, errQueueDamaged) {
		return true
	}
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	primary := sqliteErr.Code() & 0xff
	return primary == sqlite3.SQLITE_CORRUPT || primary == sqlite3.SQLITE_NOTADB
}

// setAsideDamagedQueue renames the damaged database, so a new one can start.
// The old file stays beside it for recovery by hand.
func setAsideDamagedQueue(dbPath string, cause error) error {
	if target, err := filepath.EvalSymlinks(dbPath); err == nil {
		dbPath = target
	}
	aside := dbPath + ".damaged-" + time.Now().UTC().Format("20060102T150405.000Z")
	// The journals go first. SQLite would apply a leftover one to the new file.
	for _, suffix := range []string{"-wal", "-shm", ""} {
		if err := os.Rename(dbPath+suffix, aside+suffix); err != nil && (suffix == "" || !errors.Is(err, os.ErrNotExist)) {
			return fmt.Errorf("set aside damaged notification queue: %w", err)
		}
	}
	log.Error().Err(cause).Str("damagedFile", aside).
		Msg("The notification queue was damaged and has been set aside. Pulse started a new one. Messages that were waiting and the delivery history are in the damaged file")
	return nil
}
