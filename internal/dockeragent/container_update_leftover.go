package dockeragent

import (
	"context"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
)

// leftoverStopWindow is how long before the rename an update can have stopped
// the original. The rename follows the stop directly.
const leftoverStopWindow = 10 * time.Second

// leftoverSettleDelay gives the daemon time to finish what the old agent asked
// for last, and another agent on the host time to finish its own update. It is
// a variable for tests.
var leftoverSettleDelay = 30 * time.Second

// adoptUnrecordedUpdates looks, once per start, for updates cut off in an agent
// up to v6.11.0. Those left no record, only the original under its backup name.
// One that is certain gets a record, so that recovery treats it like any other.
//
// A finished update leaves the same backup for some minutes, and the container
// may have been removed on purpose since. So a backup whose name is free is only
// adopted when the daemon's event log reaches back to the rename and shows that
// no container had the name afterwards.
func (a *Agent) adoptUnrecordedUpdates(ctx context.Context) {
	if a.cfg.StateDir == "" || a.leftoversChecked.Load() {
		return
	}
	list, err := dockerCallWithRetry(ctx, dockerCleanupCallTimeout, func(callCtx context.Context) ([]containertypes.Summary, error) {
		return a.docker.ContainerList(callCtx, dockerContainerListOptions{All: true})
	})
	if err != nil {
		return // tried again with the next cleanup
	}

	type leftover struct {
		id      string
		stamp   time.Time
		stopped bool
	}
	newest := make(map[string]leftover)
	for _, c := range list {
		if len(c.Names) == 0 {
			continue
		}
		name, stamp, ok := parseBackupName(listedContainerName(c.Names))
		if ok && stamp.After(newest[name].stamp) {
			newest[name] = leftover{id: c.ID, stamp: stamp, stopped: !strings.EqualFold(string(c.State), "running")}
		}
	}

	complete := true
	var settled time.Time
	for name, backup := range newest {
		if !backup.stopped || a.hasUpdateRecord(backup.id) || !a.beginContainerUpdate(backup.id) {
			continue
		}
		record, err := a.unrecordedUpdate(ctx, backup.id, name, backup.stamp, list)
		if err == nil && record != nil {
			err = a.saveUpdateRecord(*record)
		}
		a.endContainerUpdate(backup.id)
		if err != nil {
			a.logger.Warn().Err(annotateDockerConnectionError(err)).Str("container", name).Msg("Could not check what an interrupted container update left behind; will try again")
			complete = false
		} else if record != nil {
			a.logger.Warn().Str("container", name).Msg("Found a container update that an older agent did not finish")
			if until := backup.stamp.Add(leftoverSettleDelay); until.After(settled) {
				settled = until
			}
		}
	}
	a.leftoversChecked.Store(complete)
	waitForRetry(ctx, min(time.Until(settled), leftoverSettleDelay))
}

// unrecordedUpdate returns the record the older agent would have written, or nil
// when the backup is not certainly what an unfinished update left behind.
func (a *Agent) unrecordedUpdate(ctx context.Context, id, name string, stamp time.Time, list []containertypes.Summary) (*updateRecord, error) {
	inspect := func(ref string) (containertypes.InspectResponse, error) {
		return dockerCallWithRetry(ctx, dockerCleanupCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
			return a.docker.ContainerInspect(callCtx, ref)
		})
	}
	holder, err := inspect(name)
	nameFree := errdefs.IsNotFound(err)
	if err != nil && !nameFree {
		return nil, err
	}
	if !nameFree && (holder.State == nil || holder.State.Status != containertypes.StateCreated) {
		return nil, nil // replaced, or in use by something else
	}
	backup, err := inspect(id)
	if errdefs.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	replacementID := ""
	certain := stoppedForBackup(backup, stamp)
	if !nameFree {
		replacementID = holder.ID
		certain = certain && neverStartedReplacement(holder, backup, stamp)
	}
	if certain {
		renameSeen, nameUsed := a.nameUsedSinceBackup(ctx, id, name, replacementID, stamp)
		certain = !nameUsed && (renameSeen || !nameFree)
	}
	// Someone may have brought the service back under another name.
	for _, c := range list {
		if !certain || c.ID == id || !strings.EqualFold(string(c.State), "running") || c.Created < stamp.Unix() {
			continue
		}
		other, err := inspect(c.ID)
		if err != nil && !errdefs.IsNotFound(err) {
			return nil, err
		}
		certain = !sharesWritableMount(backup, other)
	}
	if !certain {
		a.logger.Warn().
			Str("container", name).
			Str("backup", strings.TrimPrefix(backup.Name, "/")).
			Msg("Leaving a backup container alone: it may come from an interrupted update, or its replacement may have been removed on purpose. If the container is missing, rename the backup to its old name and start it")
		return nil, nil
	}

	newImageID := holder.Image
	if nameFree {
		// Only needed if the daemon still creates the replacement.
		newImageID, _ = a.pulledImageID(ctx, backup.Config.Image)
	}
	return &updateRecord{
		OriginalID: id, Name: name, WasRunning: true, StartedAt: backup.State.StartedAt,
		RestartPolicy: backup.HostConfig.RestartPolicy, NewImageID: newImageID,
	}, nil
}

// parseBackupName splits "<name>_pulse_backup_<time>". Group updates put a
// digest in place of the time and keep their own record.
func parseBackupName(raw string) (string, time.Time, bool) {
	name, stamp, ok := strings.Cut(strings.TrimPrefix(raw, "/"), backupContainerMarker)
	if !ok || name == "" {
		return "", time.Time{}, false
	}
	at, err := time.ParseInLocation("20060102_150405", stamp, time.Local)
	return name, at, err == nil
}

// stoppedForBackup reports whether the container ran until the update stopped
// it for the rename at stamp, and has not been started since.
func stoppedForBackup(backup containertypes.InspectResponse, stamp time.Time) bool {
	state := backup.State
	if state == nil || backup.Config == nil || backup.HostConfig == nil ||
		state.Running || state.Restarting || state.Paused || state.Dead ||
		backup.Config.Labels["com.docker.swarm.task.id"] != "" {
		return false
	}
	_, named, ok := parseBackupName(backup.Name)
	if !ok || !named.Equal(stamp) {
		return false
	}
	started, err := time.Parse(time.RFC3339Nano, state.StartedAt)
	if err != nil || started.After(stamp) {
		return false
	}
	finished, err := time.Parse(time.RFC3339Nano, state.FinishedAt)
	// The name has whole seconds, so the stop can seem to come just after it.
	return err == nil && finished.After(stamp.Add(-leftoverStopWindow)) && finished.Before(stamp.Add(time.Second))
}

// neverStartedReplacement reports whether holder is what the update created from
// the same image reference right after the rename, and nothing has run it. The
// state alone does not say so: up to version 4, Podman shows containers that ran
// before the host restarted as created.
func neverStartedReplacement(holder, backup containertypes.InspectResponse, stamp time.Time) bool {
	created, err := time.Parse(time.RFC3339Nano, holder.Created)
	started, startedErr := time.Parse(time.RFC3339Nano, holder.State.StartedAt)
	if holder.State.StartedAt != "" && (startedErr != nil || !started.IsZero()) {
		return false
	}
	return err == nil && holder.Config != nil && holder.Config.Image == backup.Config.Image && holder.Image != backup.Image &&
		!created.Before(stamp) && created.Before(stamp.Add(dockerUpdateOverallTimeout))
}

// sharesWritableMount reports whether both containers can write to the same
// volume or folder.
func sharesWritableMount(a, b containertypes.InspectResponse) bool {
	for _, mine := range a.Mounts {
		for _, theirs := range b.Mounts {
			if mine.RW && theirs.RW && mine.Source != "" && mine.Source == theirs.Source {
				return true
			}
		}
	}
	return false
}

// nameUsedSinceBackup reads the daemon's event log. It keeps only the latest
// events, in order, so when it still has the rename it has all that followed.
func (a *Agent) nameUsedSinceBackup(ctx context.Context, id, name, replacementID string, stamp time.Time) (renameSeen, nameUsed bool) {
	messages, err := dockerCallWithRetry(ctx, dockerCleanupCallTimeout, func(callCtx context.Context) ([]events.Message, error) {
		return a.docker.ContainerEvents(callCtx, stamp.Add(-leftoverStopWindow))
	})
	if err != nil {
		a.logger.Debug().Err(err).Msg("Could not read the container events")
		return false, false
	}
	for _, event := range messages {
		switch {
		case event.Actor.ID == id && event.Action == events.ActionRename:
			renameSeen, nameUsed = true, false
		case event.Actor.ID != id && event.Actor.ID != replacementID && strings.TrimPrefix(event.Actor.Attributes["name"], "/") == name:
			nameUsed = true
		}
	}
	return renameSeen, nameUsed
}
