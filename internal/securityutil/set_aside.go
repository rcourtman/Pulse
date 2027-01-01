package securityutil

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/rs/zerolog/log"
)

// SetAsideFile renames a damaged or unreadable file to <path>.corrupt-<time>,
// so that the next save cannot replace what it still holds. It returns the new
// path. rename is os.Rename unless the caller has its own file system.
func SetAsideFile(path string, rename func(oldPath, newPath string) error) (string, error) {
	if rename == nil {
		rename = os.Rename
	}
	kept := path + ".corrupt-" + time.Now().UTC().Format("20060102-150405")
	if err := rename(path, kept); err != nil {
		return "", err
	}
	return kept, nil
}

// SetAsideAfterFailedLoad is for stores that start empty when their file cannot
// be loaded and later save over it. It keeps the file and logs the outcome once.
func SetAsideAfterFailedLoad(path, label string, loadErr error) {
	kept, err := SetAsideFile(path, nil)
	if err != nil {
		log.Error().Err(errors.Join(loadErr, err)).Str("file", path).
			Msgf("Failed to load %s, and the file could not be set aside", label)
		return
	}
	log.Warn().Err(loadErr).Str("file", filepath.Base(path)).Str("kept", kept).
		Msgf("Failed to load %s; the file was set aside and a new one started", label)
}
