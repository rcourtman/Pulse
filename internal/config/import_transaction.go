package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

// importWriterLocked reuses the admitted scope's paths, filesystem and crypto
// without copying its mutexes or live metadata stores. Only this private writer
// can stage into tx. Its local mutex must not reacquire the shared directory
// lock held by the importing instance until commit/rollback/cleanup finishes.
// Include a destination here when adding an imported archive section.
func (c *ConfigPersistence) importWriterLocked(tx *importTransaction) *ConfigPersistence {
	return &ConfigPersistence{
		configDir:       c.configDir,
		nodesFile:       c.nodesFile,
		alertFile:       c.alertFile,
		alertIntentFile: c.alertIntentFile,
		emailFile:       c.emailFile,
		appriseFile:     c.appriseFile,
		deadManFile:     c.deadManFile,
		webhookFile:     c.webhookFile,
		systemFile:      c.systemFile,
		apiTokensFile:   c.apiTokensFile,
		ssoFile:         c.ssoFile,
		crypto:          c.crypto,
		fs:              c.fs,
		tenantScoped:    c.tenantScoped,
		tx:              tx,
	}
}

// importTransaction coordinates staging config writes during an import so they
// can be committed atomically or rolled back on failure.
type importTransaction struct {
	configDir  string
	stagingDir string
	timestamp  string

	staged          map[string]string   // target path -> staged temp file
	backups         map[string]string   // target path -> backup file path
	createdNew      map[string]bool     // targets created during commit that had no prior file
	unsyncedTargets map[string]struct{} // restored targets whose file+dir durability is not yet confirmed

	journal   importJournal // what startup needs to settle this import if the process dies
	journaled bool
	committed bool
}

func newImportTransaction(configDir string) (*importTransaction, error) {
	stagingDir, err := os.MkdirTemp(configDir, importStagingDirPrefix+"*")
	if err != nil {
		return nil, fmt.Errorf("create import staging dir: %w", err)
	}

	tx := &importTransaction{
		configDir:       configDir,
		stagingDir:      stagingDir,
		timestamp:       time.Now().UTC().Format("20060102-150405"),
		staged:          make(map[string]string),
		backups:         make(map[string]string),
		createdNew:      make(map[string]bool),
		unsyncedTargets: make(map[string]struct{}),
	}
	return tx, nil
}

// BeginJournal records which fences this import is about to raise, so a crash
// between raising them and the first file change can still be settled.
func (tx *importTransaction) BeginJournal(raisesConsentFence, raisesTokenFence bool) error {
	tx.journal.RaisedConsentFence = raisesConsentFence
	tx.journal.RaisedTokenFence = raisesTokenFence
	return tx.writeJournal()
}

func (tx *importTransaction) writeJournal() error {
	tx.journal.Timestamp = tx.timestamp
	if err := writeImportJournal(tx.configDir, tx.journal); err != nil {
		return err
	}
	tx.journaled = true
	return nil
}

// EndJournal drops the journal once the import's outcome needs no recovery.
func (tx *importTransaction) EndJournal() {
	if !tx.journaled {
		return
	}
	if err := removeFileDurable(filepath.Join(tx.configDir, importJournalFile)); err != nil {
		log.Warn().Err(err).Str("dir", tx.configDir).Msg("Failed to remove import journal")
		return
	}
	tx.journaled = false
}

// StageFile writes the provided data to a temporary file within the staging
// directory and records it for later commit.
func (tx *importTransaction) StageFile(target string, data []byte, perm os.FileMode) (retErr error) {
	if tx.committed {
		return fmt.Errorf("transaction already committed")
	}

	if err := os.MkdirAll(tx.stagingDir, 0o700); err != nil {
		return fmt.Errorf("ensure staging dir: %w", err)
	}

	// Remove any previously staged data for this target.
	if existing, ok := tx.staged[target]; ok {
		if err := os.Remove(existing); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove previously staged file for %s: %w", target, err)
		}
	}

	base := filepath.Base(target)
	if base == "" || base == string(os.PathSeparator) {
		base = "staged"
	}
	prefix := strings.ReplaceAll(base, string(os.PathSeparator), "_")
	if prefix == "" {
		prefix = "staged"
	}
	if !strings.Contains(prefix, "*") {
		prefix = prefix + ".tmp-*"
	}

	// Create the staged file.
	tmpFile, err := os.CreateTemp(tx.stagingDir, prefix)
	if err != nil {
		return fmt.Errorf("create staged file for %s: %w", target, err)
	}
	defer func() {
		if closeErr := tmpFile.Close(); closeErr != nil {
			wrappedCloseErr := fmt.Errorf("close staged file for %s: %w", target, closeErr)
			if retErr != nil {
				retErr = errors.Join(retErr, wrappedCloseErr)
				return
			}

			// Do not leave an open/possibly incomplete file staged on close failure.
			retErr = wrappedCloseErr
			if removeErr := os.Remove(tmpFile.Name()); removeErr != nil && !os.IsNotExist(removeErr) {
				retErr = errors.Join(retErr, fmt.Errorf("cleanup staged file %s after close failure: %w", tmpFile.Name(), removeErr))
			}
			if stagedPath, ok := tx.staged[target]; ok && stagedPath == tmpFile.Name() {
				delete(tx.staged, target)
			}
		}
	}()

	if _, err := tmpFile.Write(data); err != nil {
		retErr = fmt.Errorf("write staged file for %s: %w", target, err)
		if removeErr := os.Remove(tmpFile.Name()); removeErr != nil && !os.IsNotExist(removeErr) {
			retErr = errors.Join(retErr, fmt.Errorf("cleanup staged file %s after write failure: %w", tmpFile.Name(), removeErr))
		}
		return retErr
	}

	if err := tmpFile.Chmod(perm); err != nil {
		retErr = fmt.Errorf("chmod staged file for %s: %w", target, err)
		if removeErr := os.Remove(tmpFile.Name()); removeErr != nil && !os.IsNotExist(removeErr) {
			retErr = errors.Join(retErr, fmt.Errorf("cleanup staged file %s after chmod failure: %w", tmpFile.Name(), removeErr))
		}
		return retErr
	}

	tx.staged[target] = tmpFile.Name()
	return nil
}

// Commit atomically applies all staged files. If any step fails the transaction
// restores previous backups and returns an error.
func (tx *importTransaction) Commit() error {
	if tx.committed {
		return fmt.Errorf("transaction already committed")
	}
	tx.committed = true

	targets := make([]string, 0, len(tx.staged))
	for target := range tx.staged {
		targets = append(targets, target)
	}
	sort.Strings(targets)

	applied := make([]string, 0, len(targets))

	restore := func() error {
		var restoreErr error
		joinRestoreErr := func(err error) {
			if err == nil {
				return
			}
			if restoreErr == nil {
				restoreErr = err
				return
			}
			restoreErr = errors.Join(restoreErr, err)
		}

		for i := len(applied) - 1; i >= 0; i-- {
			target := applied[i]
			stagedPath := tx.staged[target]

			if err := os.Remove(stagedPath); err != nil && !os.IsNotExist(err) {
				joinRestoreErr(fmt.Errorf("remove staged file %s during restore: %w", stagedPath, err))
			}

			// Restore backup if present.
			if backup := tx.backups[target]; backup != "" {
				if _, err := os.Stat(backup); err != nil {
					joinRestoreErr(fmt.Errorf("stat backup %s during restore: %w", backup, err))
					continue
				}

				if err := replaceImportFileDurable(backup, target); err != nil {
					joinRestoreErr(fmt.Errorf("restore backup %s to %s: %w", backup, target, err))
					continue
				}
				tx.backups[target] = ""
				// Medium #4: Keep the restored target tracked until BOTH file and
				// parent directory sync are confirmed so outer Rollback cannot clear
				// import fences without durable restoration.
				tx.unsyncedTargets[target] = struct{}{}
				if err := syncFilePath(target); err != nil {
					joinRestoreErr(fmt.Errorf("sync restored backup %s: %w", target, err))
				} else if err := syncDir(filepath.Dir(target)); err != nil {
					joinRestoreErr(fmt.Errorf("sync restored directory %s: %w", filepath.Dir(target), err))
				} else {
					delete(tx.unsyncedTargets, target)
				}
			} else if tx.createdNew[target] {
				// This target did not exist before the import. Restoring its
				// absence matters just as much as restoring an overwritten file.
				if err := removeImportFileDurable(target); err != nil {
					joinRestoreErr(fmt.Errorf("remove new target %s during restore: %w", target, err))
				} else {
					delete(tx.createdNew, target)
					tx.unsyncedTargets[target] = struct{}{}
					if err := syncDir(filepath.Dir(target)); err != nil {
						joinRestoreErr(fmt.Errorf("sync directory after removing new target %s: %w", target, err))
					} else {
						delete(tx.unsyncedTargets, target)
					}
				}
			}
		}
		return restoreErr
	}

	failWithRestore := func(opErr error) error {
		if restoreErr := restore(); restoreErr != nil {
			return errors.Join(opErr, fmt.Errorf("restore transaction state: %w", restoreErr))
		}
		return opErr
	}

	// Name every file about to change before changing the first one, so a kill
	// at any point below leaves startup enough to put the originals back.
	tx.journal.Targets = make([]importJournalTarget, 0, len(targets))
	for _, target := range targets {
		rel, err := filepath.Rel(tx.configDir, target)
		if err != nil {
			return fmt.Errorf("journal import target %s: %w", target, err)
		}
		_, statErr := os.Stat(target)
		if statErr != nil && !os.IsNotExist(statErr) {
			return fmt.Errorf("stat destination %s: %w", target, statErr)
		}
		sum, err := hashFile(tx.staged[target])
		if err != nil {
			return fmt.Errorf("read staged file for %s: %w", target, err)
		}
		tx.journal.Targets = append(tx.journal.Targets, importJournalTarget{Path: rel, Existed: statErr == nil, SHA256: sum})
	}
	if err := tx.writeJournal(); err != nil {
		return err
	}

	for _, target := range targets {
		stagedPath := tx.staged[target]

		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return failWithRestore(fmt.Errorf("ensure dir for %s: %w", target, err))
		}

		// Move current file to backup (if it exists and isn't already a dir).
		if info, err := os.Stat(target); err == nil {
			if info.IsDir() {
				return failWithRestore(fmt.Errorf("destination %s is a directory", target))
			}
			backupPath := importBackupPath(target, tx.timestamp)
			if err := replaceImportFileDurable(target, backupPath); err != nil {
				return failWithRestore(fmt.Errorf("backup existing file %s: %w", target, err))
			}
			tx.backups[target] = backupPath
		} else if os.IsNotExist(err) {
			tx.createdNew[target] = true
		} else {
			return failWithRestore(fmt.Errorf("stat destination %s: %w", target, err))
		}

		// Sync staged file contents before renaming into the live target path
		// so committed targets are durable before any import fence is cleared.
		if err := syncFilePath(stagedPath); err != nil {
			return failWithRestore(fmt.Errorf("sync staged file for %s: %w", target, err))
		}

		// Track the target before replacement: a failed rename after moving
		// the original into a backup must restore that original too.
		applied = append(applied, target)
		if err := replaceImportFileDurable(stagedPath, target); err != nil {
			return failWithRestore(fmt.Errorf("apply staged file to %s: %w", target, err))
		}
	}

	// Durable barrier (High #8): fsync every committed target parent directory
	// BEFORE returning so no power loss can expose an absent import fence
	// alongside uncommitted target renames.
	syncedDirs := make(map[string]struct{}, len(applied))
	for _, target := range applied {
		dir := filepath.Dir(target)
		if _, seen := syncedDirs[dir]; seen {
			continue
		}
		if err := syncDir(dir); err != nil {
			return failWithRestore(fmt.Errorf("sync target directory %s: %w", dir, err))
		}
		syncedDirs[dir] = struct{}{}
	}

	// From here a crash keeps the imported files instead of undoing them.
	tx.journal.Committed = true
	if err := tx.writeJournal(); err != nil {
		// The write may have landed all the same. Take the claim back before
		// restoring, or a crash would keep half-restored files as imported.
		tx.journal.Committed = false
		return failWithRestore(errors.Join(err, tx.writeJournal()))
	}

	// Successful commit: remove backups. Keep success behavior, but surface cleanup failures in logs.
	for _, target := range applied {
		if backup := tx.backups[target]; backup != "" {
			if err := os.Remove(backup); err != nil && !os.IsNotExist(err) {
				log.Warn().Err(err).Str("backup_path", backup).Str("target", target).Msg("Failed to remove import backup after commit")
				continue
			}
			tx.backups[target] = ""
		}
	}
	return nil
}

// Rollback drops all staged files, restores any remaining backups, and removes
// any newly created targets that the first restore pass failed to delete.
// Returns true ONLY when every modified target was cleanly restored or removed.
func (tx *importTransaction) Rollback() bool {
	restoredAll := true
	affectedDirs := make(map[string]struct{}, len(tx.staged))
	for target, stagedPath := range tx.staged {
		affectedDirs[filepath.Dir(target)] = struct{}{}
		if err := os.Remove(stagedPath); err != nil && !os.IsNotExist(err) {
			log.Warn().Err(err).Str("staged_path", stagedPath).Str("target", target).Msg("Failed to remove staged file during rollback")
		}

		if backup := tx.backups[target]; backup != "" {
			// A tracked backup that disappeared means we cannot confirm the
			// original target was cleanly restored: fail closed.
			if _, err := os.Stat(backup); err != nil {
				log.Warn().Err(err).Str("backup_path", backup).Str("target", target).Msg("Failed to stat backup during rollback")
				restoredAll = false
				continue
			}
			if err := replaceImportFileDurable(backup, target); err != nil {
				log.Warn().Err(err).Str("target", target).Str("backup_path", backup).Msg("Failed to restore backup during rollback")
				restoredAll = false
				continue
			}
			if err := syncFilePath(target); err != nil {
				log.Warn().Err(err).Str("target", target).Msg("Failed to sync restored backup during rollback")
				restoredAll = false
			}
			tx.backups[target] = ""
		}
		if tx.createdNew[target] {
			if err := removeImportFileDurable(target); err != nil {
				log.Warn().Err(err).Str("target", target).Msg("Failed to remove newly created import target during rollback")
				restoredAll = false
				continue
			}
			delete(tx.createdNew, target)
		}
	}
	for target := range tx.unsyncedTargets {
		affectedDirs[filepath.Dir(target)] = struct{}{}
		if err := syncFilePath(target); err != nil {
			log.Warn().Err(err).Str("target", target).Msg("Failed to sync restored target during rollback")
			restoredAll = false
			continue
		}
		delete(tx.unsyncedTargets, target)
	}
	if restoredAll {
		for dir := range affectedDirs {
			if err := syncDir(dir); err != nil {
				log.Warn().Err(err).Str("dir", dir).Msg("Failed to sync directory after import rollback")
				restoredAll = false
			}
		}
	}
	return restoredAll
}

// Cleanup removes the staging directory.
func (tx *importTransaction) Cleanup() {
	if err := os.RemoveAll(tx.stagingDir); err != nil && !os.IsNotExist(err) {
		log.Warn().Err(err).Str("staging_dir", tx.stagingDir).Msg("Failed to remove import staging directory")
	}
}
