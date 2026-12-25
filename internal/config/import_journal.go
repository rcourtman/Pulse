package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rs/zerolog/log"
)

// importJournalFile records an import from just before it raises its fences
// until its outcome is final. Finding it at startup means Pulse stopped
// partway through an import.
const (
	importJournalFile      = ".import-journal.json"
	importStagingDirPrefix = ".import-staging-"
	importBackupInfix      = ".import-backup-"
	maxImportJournalBytes  = 1 << 20
)

type importJournal struct {
	Timestamp string `json:"timestamp"`
	// Committed is set once every target is durably in place. Recovery keeps
	// the imported files after that, and puts the previous ones back before it.
	Committed bool `json:"committed"`
	// Raised fences belong to this import, so recovery may lower them. A fence
	// left by an earlier import is not recorded here.
	RaisedConsentFence bool                  `json:"raisedConsentFence"`
	RaisedTokenFence   bool                  `json:"raisedTokenFence"`
	Targets            []importJournalTarget `json:"targets,omitempty"`
}

type importJournalTarget struct {
	Path    string `json:"path"` // relative to the config directory
	Existed bool   `json:"existed"`
	// SHA256 of the imported file. Anything else found at Path was saved after
	// the crash, for example by an older Pulse that ignores this journal.
	SHA256 string `json:"sha256"`
}

func importBackupPath(target, timestamp string) string {
	return target + importBackupInfix + timestamp
}

func writeImportJournal(configDir string, journal importJournal) error {
	data, err := json.Marshal(journal)
	if err != nil {
		return fmt.Errorf("encode import journal: %w", err)
	}
	if err := writeConfigFileAtomicDurable(defaultFileSystem{}, filepath.Join(configDir, importJournalFile), data, 0o600); err != nil {
		return fmt.Errorf("write import journal: %w", err)
	}
	return nil
}

// RecoverInterruptedImports settles any configuration import that a crash,
// kill or power loss cut short, for the installation and each organization.
// An unfinished import is undone, a committed one is kept. Call it once at
// server startup, before anything reads the configuration.
func RecoverInterruptedImports(dataDir string) error {
	dirs := []string{dataDir}
	orgDirs, err := filepath.Glob(filepath.Join(dataDir, "orgs", "*"))
	if err != nil {
		return fmt.Errorf("list organization directories: %w", err)
	}
	var recoverErr error
	for _, dir := range orgDirs {
		// A stray file here is not an organization and must not stop startup.
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			dirs = append(dirs, dir)
		}
	}
	for _, dir := range dirs {
		if err := recoverInterruptedImport(dir); err != nil {
			recoverErr = errors.Join(recoverErr, fmt.Errorf("recover interrupted import in %s: %w", dir, err))
		}
	}
	return recoverErr
}

func recoverInterruptedImport(configDir string) error {
	journalPath := filepath.Join(configDir, importJournalFile)
	data, err := readLimitedRegularFileFS(defaultFileSystem{}, journalPath, maxImportJournalBytes)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read import journal: %w", err)
	}
	if err == nil && string(data) != durableFenceClearedMarkerContent {
		var journal importJournal
		if err := json.Unmarshal(data, &journal); err != nil {
			return fmt.Errorf("decode import journal: %w", err)
		}
		if journal.Committed {
			err = finishCommittedImport(configDir, journal)
		} else {
			err = undoInterruptedImport(configDir, journal)
		}
		if err != nil {
			return err
		}
		if err := removeFileDurable(journalPath); err != nil {
			return fmt.Errorf("remove import journal: %w", err)
		}
		log.Warn().Str("dir", configDir).Bool("imported", journal.Committed).
			Msg("Pulse stopped during a configuration import; settled it on startup")
	}

	staging, err := filepath.Glob(filepath.Join(configDir, importStagingDirPrefix+"*"))
	if err != nil {
		return nil
	}
	for _, dir := range staging {
		if err := os.RemoveAll(dir); err != nil {
			log.Warn().Err(err).Str("staging_dir", dir).Msg("Failed to remove import staging directory")
		}
	}
	return nil
}

func (journal importJournal) resolveTargets(configDir string) (map[string]importJournalTarget, error) {
	targets := make(map[string]importJournalTarget, len(journal.Targets))
	for _, target := range journal.Targets {
		if !filepath.IsLocal(target.Path) {
			return nil, fmt.Errorf("import journal names a file outside the config directory: %q", target.Path)
		}
		targets[filepath.Join(configDir, target.Path)] = target
	}
	if len(targets) > 0 && strings.TrimSpace(journal.Timestamp) == "" {
		return nil, errors.New("import journal has no timestamp")
	}
	return targets, nil
}

func hashFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func changedSinceImport(target string, entry importJournalTarget) (bool, error) {
	sum, err := hashFile(target)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", target, err)
	}
	return sum != entry.SHA256, nil
}

// undoInterruptedImport puts back every file the import moved aside and removes
// the ones it created. It can itself be interrupted and run again.
func undoInterruptedImport(configDir string, journal importJournal) error {
	targets, err := journal.resolveTargets(configDir)
	if err != nil {
		return err
	}
	for target, entry := range targets {
		changed, err := changedSinceImport(target, entry)
		if err != nil {
			return err
		}
		if changed {
			log.Warn().Str("target", target).Msg("Keeping a settings file saved after an interrupted import")
			continue
		}
		if entry.Existed {
			err := replaceImportFileDurable(importBackupPath(target, journal.Timestamp), target)
			if err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("restore %s: %w", target, err)
			}
			continue
		}
		if err := removeImportFileDurable(target); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove imported %s: %w", target, err)
		}
	}
	if err := syncDir(configDir); err != nil {
		return fmt.Errorf("sync restored configuration: %w", err)
	}
	if journal.RaisedTokenFence {
		if err := removeFileDurable(rootTokensRollbackFailedMarkerPath(configDir)); err != nil {
			return fmt.Errorf("clear API token import fence: %w", err)
		}
	}
	if journal.RaisedConsentFence {
		if err := removeFileDurable(rootConsentImportFenceMarkerPath(configDir)); err != nil {
			return fmt.Errorf("clear consent import fence: %w", err)
		}
	}
	return nil
}

// finishCommittedImport drops the previous files of an import whose new files
// are all in place. The consent fence stays: telemetry remains off until
// settings are next saved, because the import never got to apply an opt-in.
func finishCommittedImport(configDir string, journal importJournal) error {
	targets, err := journal.resolveTargets(configDir)
	if err != nil {
		return err
	}
	for target := range targets {
		if err := os.Remove(importBackupPath(target, journal.Timestamp)); err != nil && !os.IsNotExist(err) {
			log.Warn().Err(err).Str("target", target).Msg("Failed to remove import backup after commit")
		}
	}
	if journal.RaisedTokenFence {
		if err := removeFileDurable(rootTokensRollbackFailedMarkerPath(configDir)); err != nil {
			return fmt.Errorf("clear API token import fence: %w", err)
		}
	}
	return nil
}
