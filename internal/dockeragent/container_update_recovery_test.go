package dockeragent

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	containertypes "github.com/moby/moby/api/types/container"
	systemtypes "github.com/moby/moby/api/types/system"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

func TestRecoverInterruptedUpdates(t *testing.T) {
	const started = "2026-01-02T03:04:05Z"
	backup := "app" + backupContainerMarker + "20260102_040506"
	always := containertypes.RestartPolicy{Name: containertypes.RestartPolicyAlways}
	container := func(id, name, state string) containertypes.InspectResponse {
		return containertypes.InspectResponse{
			ID: id, Name: "/" + name, Image: "sha256:new",
			State:      &containertypes.State{Status: containertypes.ContainerState(state), Running: state == "running", StartedAt: started, FinishedAt: "2026-01-02T04:05:05Z"},
			HostConfig: &containertypes.HostConfig{},
		}
	}
	ran := func(state string, restarts int, finished string) containertypes.InspectResponse {
		c := container("new", "app", state)
		c.State.FinishedAt = finished
		c.RestartCount = restarts
		return c
	}
	unlessStopped := func(c containertypes.InspectResponse) containertypes.InspectResponse {
		c.HostConfig.RestartPolicy.Name = containertypes.RestartPolicyUnlessStopped
		return c
	}
	swap(t, &recoveryRestartRecheckDelay, 0)

	for _, tc := range []struct {
		name          string
		wasStopped    bool
		replacementID string
		crashLoop     bool
		containers    []containertypes.InspectResponse
		inspectErr    error
		incomplete    bool
		want          []string
		wantRecord    bool
	}{
		{
			name:       "stopped but not renamed yet",
			containers: []containertypes.InspectResponse{container("old", "app", "exited")},
			want:       []string{"policy old always", "start old"},
		},
		{
			name:       "renamed without a replacement",
			containers: []containertypes.InspectResponse{container("old", backup, "exited")},
			want:       []string{"rename old app", "policy old always", "start old"},
		},
		{
			name:          "replacement never started",
			replacementID: "new",
			containers:    []containertypes.InspectResponse{container("old", backup, "exited"), container("new", "app", "created")},
			want:          []string{"remove new", "rename old app", "policy old always", "start old"},
		},
		{
			name:       "replacement created but not recorded",
			containers: []containertypes.InspectResponse{container("old", backup, "exited"), container("new", "app", "created")},
			want:       []string{"remove new", "rename old app", "policy old always", "start old"},
		},
		{
			name:          "original was not running before",
			wasStopped:    true,
			replacementID: "new",
			containers:    []containertypes.InspectResponse{container("old", backup, "exited"), container("new", "app", "created")},
			want:          []string{"remove new", "rename old app", "policy old always"},
		},
		{
			name:          "replacement runs",
			replacementID: "new",
			containers:    []containertypes.InspectResponse{container("old", backup, "exited"), container("new", "app", "running")},
		},
		{
			name:          "replacement was stopped after days of use",
			replacementID: "new",
			containers:    []containertypes.InspectResponse{container("old", backup, "exited"), ran("exited", 0, "2026-01-09T00:00:00Z")},
		},
		{
			name:          "replacement ended while the update was watching it",
			replacementID: "new",
			containers:    []containertypes.InspectResponse{container("old", backup, "exited"), ran("exited", 0, "2026-01-02T04:06:00Z")},
			want:          []string{"remove new", "rename old app", "policy old always", "start old"},
		},
		{
			name:          "stopped original whose replacement someone started and stopped",
			wasStopped:    true,
			replacementID: "new",
			containers:    []containertypes.InspectResponse{container("old", backup, "exited"), ran("exited", 0, "2026-01-02T04:06:00Z")},
		},
		{
			name:          "replacement runs between two crashes",
			replacementID: "new",
			crashLoop:     true,
			containers:    []containertypes.InspectResponse{container("old", backup, "exited"), ran("running", 3, "2026-01-02T04:06:00Z")},
			want:          []string{"remove new", "rename old app", "policy old always", "start old"},
		},
		{
			name:          "replacement restarted once and stays up",
			replacementID: "new",
			containers:    []containertypes.InspectResponse{container("old", backup, "exited"), ran("running", 1, "2026-01-02T04:06:00Z")},
		},
		{
			name:       "original was started again without its restart policy",
			containers: []containertypes.InspectResponse{unlessStopped(container("old", "app", "running"))},
			want:       []string{"policy old always"},
		},
		{
			name:       "someone else made a container with the name",
			containers: []containertypes.InspectResponse{container("old", backup, "exited"), container("theirs", "app", "running")},
		},
		{
			name:       "original runs again",
			containers: []containertypes.InspectResponse{container("old", backup, "running")},
		},
		{
			name:          "rollback started the original but could not remove the replacement",
			incomplete:    true,
			replacementID: "new",
			containers:    []containertypes.InspectResponse{container("old", backup, "running"), container("new", "app", "dead")},
			want:          []string{"remove new", "rename old app", "policy old always", "start old"},
		},
		{
			name:          "rollback started the original beside a replacement that runs",
			incomplete:    true,
			replacementID: "new",
			containers:    []containertypes.InspectResponse{container("old", backup, "running"), container("new", "app", "running")},
			want:          []string{"remove new", "rename old app", "policy old always", "start old"},
		},
		{
			name:          "rollback started the original but another container has its name",
			incomplete:    true,
			replacementID: "new",
			containers:    []containertypes.InspectResponse{container("old", backup, "running"), container("theirs", "app", "running")},
		},
		{
			name:       "original was renamed by someone",
			containers: []containertypes.InspectResponse{container("old", "app-keep", "exited")},
		},
		{
			name: "original is gone",
		},
		{
			name:       "daemon does not answer",
			containers: []containertypes.InspectResponse{container("old", backup, "exited")},
			inspectErr: os.ErrDeadlineExceeded,
			wantRecord: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			looks := 0
			agent := &Agent{cfg: Config{StateDir: t.TempDir()}, logger: zerolog.Nop(), docker: &fakeDockerClient{
				containerInspectFn: func(_ context.Context, ref string) (containertypes.InspectResponse, error) {
					if tc.inspectErr != nil {
						return containertypes.InspectResponse{}, tc.inspectErr
					}
					for _, c := range tc.containers {
						if c.ID == ref || strings.TrimPrefix(c.Name, "/") == ref {
							looks++
							if tc.crashLoop {
								c.RestartCount += looks
							}
							return c, nil
						}
					}
					return containertypes.InspectResponse{}, errdefs.ErrNotFound
				},
				containerRemoveFn: func(_ context.Context, id string, _ dockerContainerRemoveOptions) error {
					calls = append(calls, "remove "+id)
					return nil
				},
				containerRenameFn: func(_ context.Context, id, name string) error {
					calls = append(calls, "rename "+id+" "+name)
					return nil
				},
				setRestartPolicyFn: func(_ context.Context, id string, policy containertypes.RestartPolicy) error {
					calls = append(calls, "policy "+id+" "+string(policy.Name))
					return nil
				},
				containerStartFn: func(_ context.Context, id string, _ dockerContainerStartOptions) error {
					calls = append(calls, "start "+id)
					return nil
				},
			}}
			if err := agent.saveUpdateRecord(updateRecord{
				OriginalID: "old", Name: "app", WasRunning: !tc.wasStopped, StartedAt: started,
				RestartPolicy: always, NewImageID: "sha256:new", ReplacementID: tc.replacementID, RollbackIncomplete: tc.incomplete,
			}); err != nil {
				t.Fatal(err)
			}

			agent.RecoverInterruptedUpdates(context.Background())

			if !slices.Equal(calls, tc.want) {
				t.Fatalf("calls = %q, want %q", calls, tc.want)
			}
			if got := agent.hasUpdateRecord("old"); got != tc.wantRecord {
				t.Fatalf("record kept = %v, want %v", got, tc.wantRecord)
			}
		})
	}
}

// An update running in this process is not an interrupted one.
func TestRecoverInterruptedUpdatesLeavesActiveUpdateAlone(t *testing.T) {
	agent := &Agent{cfg: Config{StateDir: t.TempDir()}, logger: zerolog.Nop(), docker: &fakeDockerClient{}}
	if err := agent.saveUpdateRecord(updateRecord{OriginalID: "old", Name: "app"}); err != nil {
		t.Fatal(err)
	}
	if !agent.beginContainerUpdate("old") {
		t.Fatal("container already reserved")
	}
	agent.RecoverInterruptedUpdates(context.Background())
	if !agent.hasUpdateRecord("old") {
		t.Fatal("recovery took over an update in progress")
	}
}

// With the restart policy "always" the daemon starts a stopped container when
// it restarts itself, so the old container would run beside its replacement.
func TestKeepBackupStoppedChangesOnlyAlways(t *testing.T) {
	for _, policy := range []containertypes.RestartPolicyMode{"always", "unless-stopped", "on-failure", "no", ""} {
		var set []string
		agent := &Agent{logger: zerolog.Nop(), docker: &fakeDockerClient{
			setRestartPolicyFn: func(_ context.Context, id string, p containertypes.RestartPolicy) error {
				set = append(set, id+" "+string(p.Name))
				return nil
			},
		}}
		agent.keepBackupStopped(context.Background(), "old", containertypes.RestartPolicy{Name: policy})
		agent.restoreRestartPolicy(context.Background(), "old", containertypes.RestartPolicy{Name: policy})
		var want []string
		if policy == "always" {
			want = []string{"old unless-stopped", "old always"}
		}
		if !slices.Equal(set, want) {
			t.Fatalf("policy %q: calls = %q, want %q", policy, set, want)
		}
	}
}

// At boot the runner can start before the daemon answers, and nothing else in
// secure mode would bring the container back.
func TestWatchInterruptedUpdatesWaitsForTheDaemon(t *testing.T) {
	swap(t, &interruptedUpdatesCheckInterval, time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	attempts := 0
	swap(t, &connectRuntimeFn, func(RuntimeKind, *zerolog.Logger) (dockerClient, systemtypes.Info, RuntimeKind, error) {
		if attempts++; attempts < 3 {
			return nil, systemtypes.Info{}, RuntimeAuto, errors.New("daemon is still starting")
		}
		return &fakeDockerClient{containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
			cancel()
			return containertypes.InspectResponse{}, errdefs.ErrNotFound
		}}, systemtypes.Info{}, RuntimeDocker, nil
	})
	stateDir := t.TempDir()
	seed := &Agent{cfg: Config{StateDir: stateDir}}
	if err := seed.saveUpdateRecord(updateRecord{OriginalID: "old", Name: "app"}); err != nil {
		t.Fatal(err)
	}
	logger := zerolog.Nop()
	WatchInterruptedUpdates(ctx, nil, "docker", stateDir, &logger)
	if attempts != 3 || seed.hasUpdateRecord("old") {
		t.Fatalf("attempts = %d, record kept = %v; want the record settled on the third", attempts, seed.hasUpdateRecord("old"))
	}
}

// The daemon finishes a stop it was asked for even when the agent is killed
// meanwhile. An agent that is back sooner still sees the container running.
func TestRecoverInterruptedUpdatesWaitsForAStopUnderWay(t *testing.T) {
	swap(t, &recoveryStopPollInterval, time.Millisecond)
	const started = "2026-01-02T03:04:05Z"
	looks := 0
	var calls []string
	agent := &Agent{cfg: Config{StateDir: t.TempDir()}, logger: zerolog.Nop(), docker: &fakeDockerClient{
		containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
			looks++
			return containertypes.InspectResponse{
				ID: "old", Name: "/app", HostConfig: &containertypes.HostConfig{},
				State: &containertypes.State{Running: looks < 3, StartedAt: started},
			}, nil
		},
		containerStartFn: func(_ context.Context, id string, _ dockerContainerStartOptions) error {
			calls = append(calls, "start "+id)
			return nil
		},
	}}
	if err := agent.saveUpdateRecord(updateRecord{
		OriginalID: "old", Name: "app", WasRunning: true, StartedAt: started, StopDeadline: stopDeadline(nil),
	}); err != nil {
		t.Fatal(err)
	}
	agent.RecoverInterruptedUpdates(context.Background())
	if !slices.Equal(calls, []string{"start old"}) || agent.hasUpdateRecord("old") {
		t.Fatalf("calls = %q, record kept = %v; want the stopped container started again", calls, agent.hasUpdateRecord("old"))
	}
}

// Stopping the agent or losing the connection to Pulse cancels an update. When
// that lands in the stop, the daemon still stops the container afterwards.
func TestUpdateCutOffDuringTheStopIsRecovered(t *testing.T) {
	swap(t, &recoveryStopPollInterval, time.Millisecond)
	for _, tc := range []struct {
		name       string
		stopErr    error // nil: the update is cancelled during the stop
		wantRecord bool
	}{
		{"update cancelled", nil, true},
		{"connection to the daemon lost", io.ErrUnexpectedEOF, true},
		{"daemon refused", errors.New("cannot kill container: permission denied"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			running, starts := true, 0
			docker := updatableContainer(func() error {
				if tc.stopErr != nil {
					return tc.stopErr
				}
				cancel()
				return ctx.Err()
			})
			docker.containerInspectFn = func(context.Context, string) (containertypes.InspectResponse, error) {
				inspect := baseInspect()
				inspect.State.Running = running
				return inspect, nil
			}
			docker.containerStartFn = func(context.Context, string, dockerContainerStartOptions) error {
				running = true
				starts++
				return nil
			}
			agent := &Agent{cfg: Config{StateDir: t.TempDir()}, logger: zerolog.Nop(), docker: docker}
			agent.leftoversChecked.Store(true)

			result := agent.updateContainerWithProgress(ctx, "container1", nil)
			if result.Success || result.RollbackAttempted || result.ReasonCode != agentexec.ActionRefusalContainerStopFailed {
				t.Fatalf("result = %+v, want a failed stop", result)
			}
			if got := agent.hasUpdateRecord(result.ContainerID); got != tc.wantRecord {
				t.Fatalf("record kept = %v, want %v", got, tc.wantRecord)
			}
			if !tc.wantRecord {
				return
			}
			running = false // the daemon finishes the stop
			agent.RecoverInterruptedUpdates(context.Background())
			if !running || starts != 1 || agent.hasUpdateRecord(result.ContainerID) {
				t.Fatalf("running = %v, starts = %d, record kept = %v; want the container started again", running, starts, agent.hasUpdateRecord(result.ContainerID))
			}
		})
	}
}

func TestUpdateRecordStaysInItsDirectory(t *testing.T) {
	agent := &Agent{cfg: Config{StateDir: t.TempDir()}}
	for _, id := range []string{"", "..", "../state", "a/b", `..\state`, `a\b`, "c:state", "/etc/passwd"} {
		if path := agent.updateRecordPath(id); path != "" {
			t.Errorf("updateRecordPath(%q) = %q, want none", id, path)
		}
	}
	id := strings.Repeat("a1", 32)
	want := filepath.Join(agent.cfg.StateDir, interruptedUpdatesDir, id+".json")
	if path := agent.updateRecordPath(id); path != want {
		t.Errorf("updateRecordPath(%q) = %q, want %q", id, path, want)
	}
}
