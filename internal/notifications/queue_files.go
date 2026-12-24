package notifications

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/rs/zerolog/log"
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
