package dockeragent

import (
	"context"
	"strings"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
)

// cleanupOrphanedBackups searches for and removes Pulse backup containers
// (created during updates) that are older than 15 minutes and still exactly as
// the update left them. A backup that was renamed, started after the update or
// cannot be identified belongs to the operator and is kept, matching the
// delayed cleanup scheduled by the update itself.
func (a *Agent) cleanupOrphanedBackups(ctx context.Context) {
	if a.cfg.HelperInventory != nil {
		a.logger.Debug().Msg("Skipping orphaned backup cleanup in monitoring-only collector profile")
		return
	}
	if !a.tryStartCleanupTask() {
		a.logger.Debug().Msg("Skipping orphaned backup cleanup - previous cleanup still running")
		return
	}
	defer a.finishCleanupTask()
	a.cleanupOrphanedBackupsTask(ctx)
}

func (a *Agent) cleanupOrphanedBackupsTask(ctx context.Context) {
	a.RecoverInterruptedUpdates(ctx)

	a.logger.Debug().Msg("Checking for orphaned backup containers")

	// List all containers (including stopped ones)
	list, err := dockerCallWithRetry(ctx, dockerCleanupCallTimeout, func(callCtx context.Context) ([]containertypes.Summary, error) {
		return a.docker.ContainerList(callCtx, dockerContainerListOptions{
			All: true,
		})
	})
	if err != nil {
		a.logger.Warn().Err(annotateDockerConnectionError(err)).Msg("Failed to list containers for cleanup")
		return
	}

	activeByName := make(map[string]containertypes.Summary, len(list))
	for _, c := range list {
		if isBackupContainer(c.Names) {
			continue
		}
		for _, rawName := range c.Names {
			name := strings.TrimPrefix(strings.TrimSpace(rawName), "/")
			if name != "" {
				activeByName[name] = c
			}
		}
	}

	for _, c := range list {
		if !isBackupContainer(c.Names) {
			continue
		}

		// Check age based on the timestamp in the name, not the container's creation date
		// (Renaming a container does not change its creation date)
		parts := strings.Split(c.Names[0], backupContainerMarker)
		if len(parts) < 2 {
			continue
		}

		timestampStr := parts[len(parts)-1]
		// Backup names are currently stamped with the agent host's local wall
		// clock, so cleanup must parse in the local location to avoid treating
		// valid stale backups as fresh on non-UTC systems.
		backupTime, err := time.ParseInLocation("20060102_150405", timestampStr, time.Local)
		if err != nil {
			// Pulse always stamps the backup name, so an unreadable stamp means
			// the container was renamed and no longer identifies as our backup.
			a.logger.Debug().
				Str("container", c.Names[0]).
				Msg("Retaining backup container because its name has no Pulse backup timestamp")
			continue
		}

		if time.Since(backupTime) > 15*time.Minute {
			if strings.EqualFold(strings.TrimSpace(string(c.State)), "running") {
				a.logger.Warn().
					Str("container", c.Names[0]).
					Msg("Retaining backup container because it is currently running")
				continue
			}
			origName := strings.TrimPrefix(strings.TrimSpace(parts[0]), "/")
			replacement, exists := activeByName[origName]
			if !exists || replacement.ID == c.ID {
				a.logger.Warn().
					Str("container", c.Names[0]).
					Str("originalName", origName).
					Msg("Retaining backup container because no replacement container holds the original name")
				continue
			}
			if replacementUnsafeForBackupCleanup(replacement) {
				a.logger.Warn().
					Str("container", c.Names[0]).
					Str("replacement", replacement.ID).
					Str("state", string(replacement.State)).
					Str("status", replacement.Status).
					Msg("Retaining backup container because replacement container is not healthy")
				continue
			}

			if reason := a.backupRetainedReason(ctx, c, replacement, backupTime); reason != "" {
				a.logger.Warn().
					Str("container", c.Names[0]).
					Str("reason", reason).
					Msg("Retaining backup container because it is not a finished update's backup")
				continue
			}

			a.logger.Info().
				Str("container", c.Names[0]).
				Time("backupTime", backupTime).
				Msg("removing orphaned backup container")

			// Without force, the daemon refuses to remove a backup that an
			// operator starts between the inspect above and this call.
			_, err := dockerCallWithRetry(ctx, dockerCleanupCallTimeout, func(callCtx context.Context) (struct{}, error) {
				err := a.docker.ContainerRemove(callCtx, c.ID, dockerContainerRemoveOptions{})
				return struct{}{}, err
			})
			if err != nil {
				a.logger.Warn().Err(annotateDockerConnectionError(err)).Str("id", c.ID).Msg("Failed to remove orphaned backup container")
			}
		}
	}
}

func replacementUnsafeForBackupCleanup(replacement containertypes.Summary) bool {
	state := strings.ToLower(strings.TrimSpace(string(replacement.State)))
	switch state {
	case "restarting", "dead", "removing":
		return true
	}
	status := strings.ToLower(strings.TrimSpace(replacement.Status))
	return strings.Contains(status, "(unhealthy)") || strings.Contains(status, "(health: starting)")
}

// backupRetainedReason re-reads a stale backup immediately before periodic
// removal and returns why it must be kept, or "" when it is still the stopped
// container the update renamed. A start after the backup's name stamp, even
// followed by a stop, means the operator took it over, so it is kept. It is
// also kept while the update may have been cut off: the update stopped it, but
// the replacement does not run, so it can be the only working container. Any
// unreadable state is kept too: removal needs positive identification.
func (a *Agent) backupRetainedReason(ctx context.Context, listed, replacement containertypes.Summary, backupTime time.Time) string {
	if a.hasUpdateRecord(listed.ID) {
		return "update did not finish"
	}
	backup, err := dockerCallWithRetry(ctx, dockerCleanupCallTimeout, func(callCtx context.Context) (containertypes.InspectResponse, error) {
		return a.docker.ContainerInspect(callCtx, listed.ID)
	})
	if err != nil {
		return "inspect failed"
	}
	if backup.ID != listed.ID {
		return "identity changed"
	}
	listedName := strings.TrimPrefix(strings.TrimSpace(listed.Names[0]), "/")
	if strings.TrimPrefix(strings.TrimSpace(backup.Name), "/") != listedName {
		return "renamed"
	}
	if backup.State == nil {
		return "state unavailable"
	}
	if backup.State.Running || backup.State.Restarting || backup.State.Paused {
		return "running"
	}
	// The daemon reports the zero time for a container that never started.
	started, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(backup.State.StartedAt))
	if err != nil {
		return "start time unreadable"
	}
	if !started.Before(backupTime) {
		return "started after update"
	}
	if !strings.EqualFold(strings.TrimSpace(string(replacement.State)), "running") && stoppedByUpdate(backup, backupTime) {
		return "replacement is not running"
	}
	return ""
}
