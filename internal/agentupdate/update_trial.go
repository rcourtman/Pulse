package agentupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// updateTrialFile sits beside the executable, where a starting agent can
	// find it before it has read any configuration.
	updateTrialFile  = ".pulse-update-trial.json"
	failedUpdateFile = ".pulse-update-failed.json"

	// updateTrialPeriod is how long a new version must keep running before the
	// previous one is deleted. It matches the typed helper's rollback window.
	updateTrialPeriod = 2 * time.Minute
	// updateTrialMaxStarts is how many starts a new version gets within its
	// trial. Service managers on Unix restart the agent every five seconds.
	updateTrialMaxStarts = 5
	// Windows does not promise another restart when a service stops before it
	// has connected to the service manager, so a start there may be hours apart.
	updateTrialMaxStartsWindows = 2

	failedUpdateFirstDelay = time.Hour
	failedUpdateMaxDelay   = 24 * time.Hour
)

var linkFn = os.Link

// updateTrial records a locally replaced executable that has not yet proven it
// keeps running, and the copies a rollback must put back with it.
type updateTrial struct {
	PreviousVersion  string   `json:"previousVersion"`
	Version          string   `json:"version"`
	SHA256           string   `json:"sha256"`
	Starts           int      `json:"starts"`
	PersistentCopies []string `json:"persistentCopies,omitempty"`
	// A second Unix update can lose power between writing its record
	// and replacing the first, still unproven version. Keep one level
	// of the prior record until startup tells us which binary is live.
	Prior *updateTrial `json:"prior,omitempty"`
}

// failedUpdate records a rolled-back executable so the restored agent does not
// install it again straight away.
type failedUpdate struct {
	SHA256   string    `json:"sha256"`
	Failures int       `json:"failures"`
	RetryAt  time.Time `json:"retryAt"`
}

func readUpdateRecord(path string, record any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, record)
}

func writeUpdateRecord(path string, record any) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// keepExecutable gives a running image a second name without moving the
// service path. A previous failed attempt may already have left the link.
func keepExecutable(execPath, linkPath string) error {
	if existing, err := os.Lstat(linkPath); err == nil {
		if running, err := os.Stat(execPath); err == nil && os.SameFile(existing, running) {
			return nil
		}
	}
	if err := os.Remove(linkPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return linkFn(execPath, linkPath)
}

// Filesystems such as FAT cannot hard-link a running Unix agent. In that
// case publish a complete, flushed copy without buffering it all in memory.
// Windows needs a link to the running image itself for the replacement.
func copyRollbackExecutable(execPath, backupPath string) error {
	src, err := os.Open(execPath)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(backupPath), ".pulse-rollback-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = io.Copy(file, src); err == nil {
		err = file.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), backupPath)
}

// beginUpdateTrial makes rollback possible before publishing a replacement.
// If the replacement fails, the caller must undo only this attempt.
func (u *Updater) beginUpdateTrial(execPath, backupPath, version, sha256 string) (undo func(), err error) {
	dir := filepath.Dir(execPath)
	trialPath := filepath.Join(dir, updateTrialFile)
	var previous updateTrial
	var damaged *json.SyntaxError
	if err := readUpdateRecord(trialPath, &previous); errors.As(err, &damaged) {
		// Nothing repairs the record, so refusing would end all updates. This
		// agent runs well enough to update: make it the version to go back to.
		u.logger.Warn().Err(err).Str("path", trialPath).Msg("Replacing a damaged agent rollback record")
		previous = updateTrial{}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("cannot read the agent rollback record: %w", err)
	}
	// Keep the last proven version if another update arrives during a trial.
	_, statErr := os.Stat(backupPath)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("cannot check the agent rollback copy: %w", statErr)
	}
	newBackup := statErr != nil || previous.SHA256 == ""
	trial := updateTrial{PreviousVersion: previous.PreviousVersion, Version: version, SHA256: strings.ToLower(sha256)}
	if newBackup {
		if err := keepExecutable(execPath, backupPath); err != nil {
			if runtimeGOOS == goOSWindows || isDiskFull(err) {
				return nil, fmt.Errorf("cannot keep a rollback link to the running agent: %w", err)
			}
			if err := copyRollbackExecutable(execPath, backupPath); err != nil {
				return nil, fmt.Errorf("cannot copy the running agent for rollback: %w", err)
			}
		}
		trial.PreviousVersion = u.cfg.CurrentVersion
	} else if runtimeGOOS == goOSWindows {
		return nil, errors.New("waiting for the running Windows agent to finish its update trial")
	} else {
		previous.Prior = nil
		trial.Prior = &previous
	}
	if err := writeUpdateRecord(trialPath, trial); err != nil {
		if newBackup {
			_ = removeFileFn(backupPath)
		}
		return nil, fmt.Errorf("cannot save the agent rollback record: %w", err)
	}
	undo = func() {
		if newBackup {
			_ = os.Remove(trialPath)
			_ = os.Remove(backupPath)
		} else if err := writeUpdateRecord(trialPath, previous); err != nil {
			u.logger.Warn().Err(err).Msg("Could not restore the previous agent update trial")
		}
	}
	if err := syncUpdateDirectory(dir); err != nil {
		undo()
		return nil, fmt.Errorf("cannot sync the agent rollback record: %w", err)
	}
	return undo, nil
}

// notePersistentCopy adds a boot-time copy that now holds the new version.
func (u *Updater) notePersistentCopy(execPath, persistPath string) {
	trialPath := filepath.Join(filepath.Dir(execPath), updateTrialFile)
	var trial updateTrial
	if readUpdateRecord(trialPath, &trial) != nil {
		return
	}
	trial.PersistentCopies = append(trial.PersistentCopies, persistPath)
	if err := writeUpdateRecord(trialPath, trial); err != nil {
		u.logger.Warn().Err(err).Str("path", persistPath).Msg("Could not record the persistent agent copy for rollback")
	}
}

// RecoverCrashedUpdate counts a start of an executable that is still on trial
// and, once it has started too often without staying up, puts the previous
// version back and restarts into it. Call it before anything that can fail.
func RecoverCrashedUpdate(args []string, log io.Writer) {
	if !startsAgentService(args) {
		return
	}
	execPath, err := resolveExecutablePath()
	if err != nil {
		return
	}
	if resolved, err := evalSymlinksFn(execPath); err == nil {
		execPath = resolved
	}
	trialPath := filepath.Join(filepath.Dir(execPath), updateTrialFile)
	var trial updateTrial
	if err := readUpdateRecord(trialPath, &trial); err != nil {
		return
	}
	backupPath := execPath + ".backup"
	running, err := fileSHA256(execPath)
	if err != nil {
		fmt.Fprintf(log, "Could not check the active agent executable: %v\n", err)
		return
	}
	if trial.Prior != nil && running == trial.Prior.SHA256 {
		trial = *trial.Prior
	}
	trial.Prior = nil
	if running != trial.SHA256 {
		// The replacement never happened, or an installer has replaced it since.
		// Neither leaves a use for the backup.
		_ = os.Remove(trialPath)
		_ = os.Remove(backupPath)
		return
	}
	trial.Starts++
	if err := writeUpdateRecord(trialPath, trial); err != nil {
		fmt.Fprintf(log, "Could not record a start of the updated agent: %v\n", err)
	}
	maxStarts := maxTrialStarts()
	if trial.Starts <= maxStarts {
		return
	}
	if err := restorePreviousExecutable(execPath, backupPath); err != nil {
		fmt.Fprintf(log, "Agent %s keeps stopping, and %s could not be put back: %v\n", trial.Version, trial.PreviousVersion, err)
		return
	}
	recordFailedUpdate(filepath.Dir(execPath), trial.SHA256)
	_ = os.Remove(filepath.Join(filepath.Dir(execPath), ".pulse-update-info"))
	_ = os.Remove(trialPath)
	_ = syncDirFn(filepath.Dir(execPath))
	restored := New(Config{})
	for _, persistPath := range trial.PersistentCopies {
		restored.syncPersistentBinaryCopy(execPath, persistPath, "rollback")
	}
	fmt.Fprintf(log, "Agent %s started %d times without staying up; went back to %s\n", trial.Version, maxStarts, trial.PreviousVersion)
	if runtimeGOOS == goOSWindows {
		// Stopping here, before connecting to the service manager, counts as a
		// failed start, which Windows does not retry. Carry on instead: when this
		// version stops again, the service manager starts the previous one.
		return
	}
	if err := restartProcessFn(execPath); err != nil {
		fmt.Fprintf(log, "Could not restart into %s: %v\n", trial.PreviousVersion, err)
		exitFn(1)
	}
}

func maxTrialStarts() int {
	if runtimeGOOS == goOSWindows {
		return updateTrialMaxStartsWindows
	}
	return updateTrialMaxStarts
}

// startsAgentService reports whether these arguments run the agent itself, not
// a lifecycle command or one of the probes an installer or updater makes.
func startsAgentService(args []string) bool {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return false
	}
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		switch name {
		case "version", "self-test", "release-identity", "validate-url", "help", "h":
			return false
		}
	}
	return true
}

func restorePreviousExecutable(execPath, backupPath string) error {
	if _, err := os.Stat(backupPath); err != nil {
		return err
	}
	if runtimeGOOS != goOSWindows {
		return renameFn(backupPath, execPath)
	}
	if err := keepExecutable(execPath, execPath+".failed"); err != nil {
		return err
	}
	return renameReplacement(backupPath, execPath)
}

// confirmUpdateAfter ends the trial once this process has run for period, and
// removes what only a rollback would have needed.
func (u *Updater) confirmUpdateAfter(ctx context.Context, period time.Duration) {
	execPath, err := resolveExecutablePath()
	if err != nil {
		return
	}
	if resolved, err := evalSymlinksFn(execPath); err == nil {
		execPath = resolved
	}
	dir := filepath.Dir(execPath)
	trialPath := filepath.Join(dir, updateTrialFile)
	// Only the trial this process started under is its to settle. One written
	// later belongs to an update this process is making itself.
	var started updateTrial
	startedErr := readUpdateRecord(trialPath, &started)
	if sleepWithContext(ctx, period) != nil {
		// Being told to stop, as in a reboot, is not a failure to stay up.
		if startedErr == nil && errors.Is(context.Cause(ctx), context.Canceled) {
			u.uncountTrialStart(trialPath, started)
		}
		return
	}
	// A Windows rollback could not delete the version it was running from.
	_ = os.Remove(execPath + ".failed")
	var trial updateTrial
	if startedErr != nil || readUpdateRecord(trialPath, &trial) != nil || trial.SHA256 != started.SHA256 {
		return
	}
	if running, err := fileSHA256(execPath); err != nil || running != trial.SHA256 {
		return
	}
	for _, name := range []string{updateTrialFile, failedUpdateFile, filepath.Base(execPath) + ".backup"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			u.logger.Warn().Err(err).Str("path", filepath.Join(dir, name)).Msg("Could not remove a leftover of the agent update")
		}
	}
	u.logger.Info().Str("version", trial.Version).Str("previousVersion", trial.PreviousVersion).Msg("Updated agent has stayed up; removed the previous version")
}

// uncountTrialStart takes back the start of a process that was asked to stop.
func (u *Updater) uncountTrialStart(trialPath string, started updateTrial) {
	var trial updateTrial
	if readUpdateRecord(trialPath, &trial) != nil || trial.SHA256 != started.SHA256 || trial.Starts != started.Starts || trial.Starts == 0 {
		return
	}
	trial.Starts--
	if err := writeUpdateRecord(trialPath, trial); err != nil {
		u.logger.Warn().Err(err).Msg("Could not take back a counted start of the updated agent")
	}
}

// recordFailedUpdate makes checkFailedUpdate refuse this executable for a
// while, doubling the wait each time the same one fails.
func recordFailedUpdate(dir, sha256 string) {
	path := filepath.Join(dir, failedUpdateFile)
	var failed failedUpdate
	if readUpdateRecord(path, &failed) != nil || !strings.EqualFold(failed.SHA256, sha256) {
		failed = failedUpdate{SHA256: strings.ToLower(sha256)}
	}
	failed.Failures++
	delay := failedUpdateMaxDelay
	if failed.Failures <= 5 {
		delay = min(failedUpdateFirstDelay<<(failed.Failures-1), failedUpdateMaxDelay)
	}
	failed.RetryAt = time.Now().UTC().Add(delay)
	_ = writeUpdateRecord(path, failed)
}

// RecordFailedPrivilegedUpdate is recordFailedUpdate for helper-backed agents,
// which cannot write beside their executable.
func RecordFailedPrivilegedUpdate(stateDir, sha256 string) { recordFailedUpdate(stateDir, sha256) }

func checkFailedUpdate(dir, sha256, version string) error {
	var failed failedUpdate
	if readUpdateRecord(filepath.Join(dir, failedUpdateFile), &failed) != nil || !strings.EqualFold(failed.SHA256, sha256) {
		return nil
	}
	// A clock set back must not hold an update for longer than the longest wait.
	if wait := time.Until(failed.RetryAt); wait <= 0 || wait > failedUpdateMaxDelay {
		return nil
	}
	return fmt.Errorf("agent %s did not start and report as it should on this machine, so the previous version was put back; Pulse tries it again after %s", version, failed.RetryAt.Format(time.RFC3339))
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}
