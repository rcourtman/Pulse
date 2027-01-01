package config

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/rs/zerolog/log"
)

const journalCopySuffix = ".last-good"

// How old a copy may be when only receipt times and sequence numbers moved on.
const journalCopyMaxAge = time.Hour

// journalCopy keeps a second copy of a record of agents. Monitoring does not
// start without that record, and it is rewritten too often to sync each write
// to disk on an SD card, so a power cut can leave it empty or cut short. The
// copy is synced, and written only when an agent's identity changes or the copy
// is an hour old.
type journalCopy struct {
	written time.Time
}

// repeatedLoadFailureInterval spaces the message about a record of agents that
// cannot be loaded. Every request tries again while monitoring has not started.
const repeatedLoadFailureInterval = 10 * time.Minute

// save writes the copy when it is due. It runs before the record itself is
// written: a removal must not be in the record and missing from the copy.
func (c *journalCopy) save(fs FileSystem, dataPath, fileName string, data []byte, changed bool) error {
	if !changed && !c.written.IsZero() && time.Since(c.written) < journalCopyMaxAge {
		return nil
	}
	if err := persistMetadataDurable(fs, dataPath, fileName+journalCopySuffix, data); err != nil {
		if changed {
			return err
		}
		log.Warn().Err(err).Str("file", fileName).Msg("Failed to refresh the spare copy of a record of agents")
	}
	c.written = time.Now()
	return nil
}

// loadJournal reads a record of agents into decode. It falls back to the copy
// when the record does not parse or is gone. A record that cannot be read is
// left alone and reported, since it may be fine and newer than the copy.
func loadJournal(fs FileSystem, dataPath, fileName string, maxBytes int64, decode func([]byte) error) error {
	path := filepath.Join(dataPath, fileName)
	data, err := readLimitedRegularFileFS(fs, path, maxBytes)
	missing := os.IsNotExist(err)
	if err != nil && !missing {
		return fmt.Errorf("failed to read %s: %w", fileName, err)
	}
	var damage error
	if !missing {
		if err := decode(data); err == nil {
			return nil
		} else {
			damage = fmt.Errorf("failed to unmarshal %s: %w", fileName, err)
		}
	}

	spare, err := readLimitedRegularFileFS(fs, path+journalCopySuffix, maxBytes)
	if os.IsNotExist(err) {
		return damage
	}
	if err == nil {
		err = decode(spare)
	}
	if err != nil {
		if damage != nil {
			return damage
		}
		return fmt.Errorf("%s is missing and its copy cannot be used: %w", fileName, err)
	}
	if damage != nil {
		if err := preserveCorruptFile(fs, path); err != nil {
			return fmt.Errorf("%w (and it could not be set aside: %v)", damage, err)
		}
	}
	log.Warn().AnErr("damage", damage).Str("file", path).Str("copy", path+journalCopySuffix).
		Msg("A record of agents was damaged or missing, so Pulse continues from its last good copy")
	return nil
}
