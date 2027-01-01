package dockeragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/rs/zerolog"
)

// interruptedUpdatesDir holds one record per container update in progress,
// below the agent's state directory.
const interruptedUpdatesDir = "container-updates"

// recoveryRestartRecheckDelay outlasts the pause Docker leaves before its next
// restart attempt early in a crash loop. It is a variable for tests.
var recoveryRestartRecheckDelay = 15 * time.Second

// recoveryStopPollInterval is how often recovery looks whether an original that
// was told to stop has stopped. It is a variable for tests.
var recoveryStopPollInterval = 2 * time.Second

// interruptedUpdatesCheckInterval is how often the action runner looks for
// updates to settle. It is a variable for tests.
var interruptedUpdatesCheckInterval = time.Minute

// updateRecord says what an update was doing to a container. It is written
// before the original is stopped and removed once the update has settled, so
// one that is still there after a start belongs to an update that was cut off.
type updateRecord struct {
	OriginalID    string                       `json:"originalId"`
	Name          string                       `json:"name"`
	WasRunning    bool                         `json:"wasRunning"`
	StartedAt     string                       `json:"startedAt"`
	RestartPolicy containertypes.RestartPolicy `json:"restartPolicy"`
	NewImageID    string                       `json:"newImageId"`
	ReplacementID string                       `json:"replacementId,omitempty"`
	// StopDeadline is when the original has stopped if the daemon was asked to
	// stop it. The daemon goes on with that after the agent is gone.
	StopDeadline time.Time `json:"stopDeadline,omitzero"`
	// RollbackIncomplete is set when the update failed and putting the original
	// back did not fully work. It can then run under its backup name.
	RollbackIncomplete bool `json:"rollbackIncomplete,omitempty"`
}

// beginContainerUpdate reserves a container, so that recovery and a second
// update leave it alone while it is being replaced.
func (a *Agent) beginContainerUpdate(id string) bool {
	_, busy := a.activeUpdates.LoadOrStore(id, struct{}{})
	return !busy
}

func (a *Agent) endContainerUpdate(id string) {
	a.activeUpdates.Delete(id)
}

var errAgentUpdatingItself = errors.New("the Pulse agent is updating itself; try again in a few minutes")

// holdSelfUpdate keeps the agent from replacing itself, and with that breaking
// off a container change, until release is called. It reports false when the
// agent is already updating itself.
func (a *Agent) holdSelfUpdate() (release func(), ok bool) {
	if a.cfg.Maintenance == nil {
		return func() {}, true
	}
	if !a.cfg.Maintenance.TryRLock() {
		return nil, false
	}
	return a.cfg.Maintenance.RUnlock, true
}

// updateRecordPath returns "" for an ID that is not a plain file name. The ID
// can come from the server, so it must not lead out of the records directory.
func (a *Agent) updateRecordPath(id string) string {
	if a.cfg.StateDir == "" || id == "" || strings.Contains(id, "..") || strings.ContainsAny(id, `/\:`) {
		return ""
	}
	return filepath.Join(a.cfg.StateDir, interruptedUpdatesDir, id+".json")
}

func (a *Agent) saveUpdateRecord(record updateRecord) error {
	path := a.updateRecordPath(record.OriginalID)
	if path == "" {
		return nil
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (a *Agent) removeUpdateRecord(id string) {
	path := a.updateRecordPath(id)
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		a.logger.Warn().Err(err).Str("path", path).Msg("Could not remove container update record")
	}
}

func (a *Agent) hasUpdateRecord(id string) bool {
	path := a.updateRecordPath(id)
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// RecoverInterruptedUpdates finishes container updates that were cut off, for
// example because the agent or the host stopped halfway. The original goes
// back to its name and runs again, unless its replacement is already running
// or someone has dealt with the container since.
func (a *Agent) RecoverInterruptedUpdates(ctx context.Context) {
	if a.cfg.StateDir == "" {
		return
	}
	a.adoptUnrecordedUpdates(ctx)
	paths, err := filepath.Glob(filepath.Join(a.cfg.StateDir, interruptedUpdatesDir, "*.json"))
	if err != nil {
		return
	}
	for _, path := range paths {
		id := strings.TrimSuffix(filepath.Base(path), ".json")
		if !a.beginContainerUpdate(id) {
			continue
		}
		a.recoverInterruptedUpdate(ctx, id, path)
		a.endContainerUpdate(id)
	}
}

// WatchInterruptedUpdates settles interrupted container updates now and keeps
// looking until ctx ends. The action runner has no periodic cleanup, and it can
// start before the container daemon answers. With a nil agent it connects once
// there is a record to settle.
func WatchInterruptedUpdates(ctx context.Context, agent *Agent, runtimeName, stateDir string, logger *zerolog.Logger) {
	for {
		if records, _ := filepath.Glob(filepath.Join(stateDir, interruptedUpdatesDir, "*.json")); len(records) > 0 || agent != nil {
			if agent == nil {
				if connected, err := NewActionRuntime(runtimeName, stateDir, logger); err == nil {
					agent = connected
					defer connected.Close()
				}
			}
			if agent != nil {
				agent.RecoverInterruptedUpdates(ctx)
			}
		}
		if !waitForRetry(ctx, interruptedUpdatesCheckInterval) {
			return
		}
	}
}

func (a *Agent) recoverInterruptedUpdate(ctx context.Context, id, path string) {
	logger := a.logger.With().Str("containerId", shortDigest(id)).Logger()
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logger.Warn().Err(err).Msg("Could not read container update record")
		}
		return
	}
	var record updateRecord
	if err := json.Unmarshal(data, &record); err != nil || record.OriginalID != id || record.Name == "" {
		logger.Warn().Msg("Ignoring an unreadable container update record")
		a.removeUpdateRecord(id)
		return
	}
	logger = logger.With().Str("container", record.Name).Logger()

	done, err := a.restoreInterruptedOriginal(ctx, record)
	if err != nil {
		logger.Warn().Err(annotateDockerConnectionError(err)).Msg("Could not recover an interrupted container update; will try again")
		return
	}
	logger.Warn().Str("outcome", done).Msg("Settled an interrupted container update")
	a.removeUpdateRecord(id)
}

// restoreInterruptedOriginal returns what it found or did. An error means the
// container still needs attention and the record has to stay.
func (a *Agent) restoreInterruptedOriginal(ctx context.Context, record updateRecord) (string, error) {
	inspect := func(ref string) (containertypes.InspectResponse, error) {
		return dockerCallWithRetry(ctx, dockerCleanupCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
			return a.docker.ContainerInspect(callCtx, ref)
		})
	}
	original, err := inspect(record.OriginalID)
	if errdefs.IsNotFound(err) {
		return "original already removed", nil
	}
	if err != nil {
		return "", err
	}
	if original.State == nil || original.HostConfig == nil {
		return "", errors.New("incomplete inspection of the original container")
	}
	for record.WasRunning && original.State.Running && original.State.StartedAt == record.StartedAt && time.Now().Before(record.StopDeadline) {
		if !waitForRetry(ctx, recoveryStopPollInterval) {
			return "", ctx.Err()
		}
		if original, err = inspect(record.OriginalID); err != nil {
			if errdefs.IsNotFound(err) {
				return "original already removed", nil
			}
			return "", err
		}
		if original.State == nil || original.HostConfig == nil {
			return "", errors.New("incomplete inspection of the original container")
		}
	}
	name := strings.TrimPrefix(original.Name, "/")
	renamed := strings.HasPrefix(name, record.Name+backupContainerMarker)
	onlyNameLeft := record.RollbackIncomplete && renamed && original.State.Running
	if !onlyNameLeft && (original.State.Running || original.State.StartedAt != record.StartedAt || (name != record.Name && !renamed)) {
		// The update can also be cut off just after it started the original
		// again, before it gave the restart policy back.
		if name == record.Name && original.HostConfig.RestartPolicy.Name == containertypes.RestartPolicyUnlessStopped {
			a.restoreRestartPolicy(ctx, record.OriginalID, record.RestartPolicy)
		}
		return "original left as it is, it runs or was changed since", nil
	}

	if renamed {
		holder, err := inspect(record.Name)
		if err != nil && !errdefs.IsNotFound(err) {
			return "", err
		}
		if err == nil {
			// Until its ID is recorded, a replacement is known by its image and
			// by never having been started.
			ours := holder.ID == record.ReplacementID || record.ReplacementID == "" && holder.Image == record.NewImageID &&
				holder.State != nil && holder.State.Status == containertypes.StateCreated
			if !ours {
				return "original kept aside, another container has its name", nil
			}
			if !onlyNameLeft && replacementRunsWell(holder) && holder.RestartCount > 0 {
				// A restart policy brings a crashed container straight back, so
				// one look can land between two crashes and see it running.
				restarts := holder.RestartCount
				if !waitForRetry(ctx, recoveryRestartRecheckDelay) {
					return "", ctx.Err()
				}
				holder, err = inspect(holder.ID)
				if err != nil {
					return "", err
				}
				if replacementRunsWell(holder) && holder.RestartCount > restarts {
					holder.State.Restarting = true
				}
			}
			if !onlyNameLeft && replacementRunsWell(holder) {
				return "replacement is running", nil
			}
			if !onlyNameLeft && replacementUsedSince(record, original, holder) {
				return "original kept aside, its replacement was in use after the update", nil
			}
			if err := a.docker.ContainerRemove(ctx, holder.ID, dockerContainerRemoveOptions{Force: true}); err != nil {
				return "", fmt.Errorf("remove unfinished replacement: %w", err)
			}
		}
		if err := a.docker.ContainerRename(ctx, record.OriginalID, record.Name); err != nil {
			return "", fmt.Errorf("restore original name: %w", err)
		}
	}
	a.restoreRestartPolicy(ctx, record.OriginalID, record.RestartPolicy)
	if record.WasRunning {
		if err := a.startOriginalContainer(ctx, record.OriginalID); err != nil {
			return "", fmt.Errorf("start original: %w", err)
		}
		return "original restored and running", nil
	}
	return "original restored", nil
}

func replacementRunsWell(inspect containertypes.InspectResponse) bool {
	return inspect.State != nil && inspect.State.Running && !inspect.State.Restarting &&
		(inspect.State.Health == nil || inspect.State.Health.Status != containertypes.Unhealthy)
}

// stopDeadline returns when a stop requested now is certainly over: the time
// the container may take, at most five minutes, and a minute to spare.
func stopDeadline(config *containertypes.Config) time.Time {
	grace := time.Duration(0)
	if config != nil && config.StopTimeout != nil {
		grace = time.Duration(*config.StopTimeout) * time.Second
		if grace < 0 || grace > 5*time.Minute {
			grace = 5 * time.Minute
		}
	}
	return time.Now().Add(grace + time.Minute)
}

// replacementUsedSince reports whether the replacement ran, or was started, at
// a time the update cannot have been responsible for. It then holds newer data
// than the original, and whoever stopped it did so on purpose, so it is not
// removed. A replacement that only ever restarts was never in use.
func replacementUsedSince(record updateRecord, original, replacement containertypes.InspectResponse) bool {
	state := replacement.State
	if state == nil || state.Status == containertypes.StateCreated || state.Restarting {
		return false
	}
	if !record.WasRunning {
		return true
	}
	stopped, err := time.Parse(time.RFC3339Nano, original.State.FinishedAt)
	if err != nil {
		return false
	}
	lastRan := time.Now()
	if !state.Running {
		if lastRan, err = time.Parse(time.RFC3339Nano, state.FinishedAt); err != nil {
			return false
		}
	}
	return lastRan.After(stopped.Add(dockerUpdateOverallTimeout))
}

// keepBackupStopped stops the daemon from starting the stopped original beside
// its replacement. With the restart policy "always" it does that whenever the
// daemon or the host restarts, and both would then use the same data.
func (a *Agent) keepBackupStopped(ctx context.Context, id string, policy containertypes.RestartPolicy) {
	if policy.Name != containertypes.RestartPolicyAlways {
		return
	}
	if err := a.setRestartPolicy(ctx, id, containertypes.RestartPolicy{Name: containertypes.RestartPolicyUnlessStopped}); err != nil {
		a.logger.Warn().Err(err).Str("containerId", id).Msg("Could not keep the old container from starting with the daemon")
	}
}

func (a *Agent) restoreRestartPolicy(ctx context.Context, id string, policy containertypes.RestartPolicy) {
	if policy.Name != containertypes.RestartPolicyAlways {
		return
	}
	rbCtx, cancel := rollbackContext(ctx)
	defer cancel()
	if err := a.setRestartPolicy(rbCtx, id, policy); err != nil {
		a.logger.Warn().Err(err).Str("containerId", id).Msg("Rollback step failed: restore restart policy")
	}
}

func (a *Agent) setRestartPolicy(ctx context.Context, id string, policy containertypes.RestartPolicy) error {
	_, err := dockerCallWithRetry(ctx, dockerUpdateCallTimeout, func(callCtx context.Context) (struct{}, error) {
		return struct{}{}, a.docker.SetContainerRestartPolicy(callCtx, id, policy)
	})
	return err
}

// stoppedByUpdate reports whether the update stopped the backup, rather than
// finding it stopped: the container then ended just before the backup's stamp.
func stoppedByUpdate(backup containertypes.InspectResponse, backupTime time.Time) bool {
	finished, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(backup.State.FinishedAt))
	return err == nil && finished.After(backupTime.Add(-time.Minute))
}
