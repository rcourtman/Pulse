package dockeragent

import (
	"context"
	"errors"
	"testing"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/rs/zerolog"
)

// Periodic cleanup must apply the same operator-ownership rule as the delayed
// cleanup an update schedules: only the stopped container the update renamed
// is removed, without force; anything started later, renamed or unreadable is
// kept.
func TestPeriodicBackupCleanupKeepsOperatorOwnedBackups(t *testing.T) {
	t.Parallel()

	updatedAt := time.Now().Add(-time.Hour).Truncate(time.Second)
	backupName := "app" + backupContainerMarker + updatedAt.In(time.Local).Format("20060102_150405")
	originalStart := updatedAt.Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)
	operatorStart := updatedAt.Add(10 * time.Minute).UTC().Format(time.RFC3339Nano)

	healthyReplacement := containertypes.Summary{ID: "replacement", Names: []string{"/app"}, State: "running", Status: "Up 1 hour (healthy)"}
	listedBackup := containertypes.Summary{ID: "backup", Names: []string{"/" + backupName}, State: "exited"}
	stoppedBackup := func(startedAt string) containertypes.InspectResponse {
		return containertypes.InspectResponse{
			ID:    "backup",
			Name:  "/" + backupName,
			State: &containertypes.State{Status: "exited", StartedAt: startedAt},
		}
	}

	for _, tc := range []struct {
		name       string
		list       []containertypes.Summary
		inspect    func() (containertypes.InspectResponse, error)
		wantRemove bool
	}{
		{
			name:       "untouched backup is removed",
			list:       []containertypes.Summary{healthyReplacement, listedBackup},
			inspect:    func() (containertypes.InspectResponse, error) { return stoppedBackup(originalStart), nil },
			wantRemove: true,
		},
		{
			name:       "never-started backup is removed",
			list:       []containertypes.Summary{healthyReplacement, listedBackup},
			inspect:    func() (containertypes.InspectResponse, error) { return stoppedBackup("0001-01-01T00:00:00Z"), nil },
			wantRemove: true,
		},
		{
			name:    "started after the update then stopped is kept",
			list:    []containertypes.Summary{healthyReplacement, listedBackup},
			inspect: func() (containertypes.InspectResponse, error) { return stoppedBackup(operatorStart), nil },
		},
		{
			name: "started between list and inspect is kept",
			list: []containertypes.Summary{healthyReplacement, listedBackup},
			inspect: func() (containertypes.InspectResponse, error) {
				b := stoppedBackup(operatorStart)
				b.State.Running = true
				return b, nil
			},
		},
		{
			name: "renamed between list and inspect is kept",
			list: []containertypes.Summary{healthyReplacement, listedBackup},
			inspect: func() (containertypes.InspectResponse, error) {
				b := stoppedBackup(originalStart)
				b.Name = "/app-keep"
				return b, nil
			},
		},
		{
			name:    "unreadable start time is kept",
			list:    []containertypes.Summary{healthyReplacement, listedBackup},
			inspect: func() (containertypes.InspectResponse, error) { return stoppedBackup(""), nil },
		},
		{
			name: "inspect failure is kept",
			list: []containertypes.Summary{healthyReplacement, listedBackup},
			inspect: func() (containertypes.InspectResponse, error) {
				return containertypes.InspectResponse{}, errors.New("no such container")
			},
		},
		{
			name: "backup without a Pulse timestamp is kept",
			list: []containertypes.Summary{healthyReplacement, {ID: "backup", Names: []string{"/app" + backupContainerMarker + "keep"}, State: "exited", Created: updatedAt.Add(-48 * time.Hour).Unix()}},
		},
		{
			name: "running backup is kept",
			list: []containertypes.Summary{healthyReplacement, {ID: "backup", Names: listedBackup.Names, State: "running"}},
		},
		{
			name: "backup the update stopped is kept while its replacement never started",
			list: []containertypes.Summary{{ID: "replacement", Names: []string{"/app"}, State: "created", Status: "Created"}, listedBackup},
			inspect: func() (containertypes.InspectResponse, error) {
				b := stoppedBackup(originalStart)
				b.State.FinishedAt = updatedAt.Add(-time.Second).UTC().Format(time.RFC3339Nano)
				return b, nil
			},
		},
		{
			name: "backup that was stopped before the update is removed",
			list: []containertypes.Summary{{ID: "replacement", Names: []string{"/app"}, State: "created", Status: "Created"}, listedBackup},
			inspect: func() (containertypes.InspectResponse, error) {
				b := stoppedBackup(originalStart)
				b.State.FinishedAt = updatedAt.Add(-time.Hour).UTC().Format(time.RFC3339Nano)
				return b, nil
			},
			wantRemove: true,
		},
		{
			name: "backup without a replacement is kept",
			list: []containertypes.Summary{listedBackup},
		},
		{
			name: "backup with an unhealthy replacement is kept",
			list: []containertypes.Summary{{ID: "replacement", Names: []string{"/app"}, State: "running", Status: "Up 1 hour (unhealthy)"}, listedBackup},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var removed []string
			var forced bool
			client := &fakeDockerClient{
				containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
					return tc.list, nil
				},
				containerRemoveFn: func(_ context.Context, id string, opts dockerContainerRemoveOptions) error {
					removed = append(removed, id)
					forced = forced || opts.Force
					return nil
				},
			}
			if tc.inspect != nil {
				client.containerInspectFn = func(_ context.Context, ref string) (containertypes.InspectResponse, error) {
					if ref != "backup" {
						t.Fatalf("inspected %q, want the listed backup ID", ref)
					}
					return tc.inspect()
				}
			}
			agent := &Agent{docker: client, logger: zerolog.Nop()}

			agent.cleanupOrphanedBackupsTask(context.Background())

			if tc.wantRemove {
				if len(removed) != 1 || removed[0] != "backup" {
					t.Fatalf("removed = %v, want [backup]", removed)
				}
				if forced {
					t.Fatal("backup removed with force; a backup started after inspect must survive")
				}
				return
			}
			if len(removed) != 0 {
				t.Fatalf("removed = %v, want backup kept", removed)
			}
		})
	}
}
