package dockeragent

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

// The daemon goes on with a stop after its caller is gone. An update cancelled
// at that moment, because Pulse restarted or the connection dropped, saw the
// container still running and left it to end up stopped.
func TestUpdateCancelledDuringStopLeavesTheContainerRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		stops := 0
		agent := pullTestAgent("{}", "sha256:new", &stops)
		var stopsAt time.Time
		starts := 0
		docker := agent.docker.(*fakeDockerClient)
		docker.containerInspectFn = func(context.Context, string) (containertypes.InspectResponse, error) {
			inspect := baseInspect()
			inspect.State = &containertypes.State{Running: stopsAt.IsZero() || starts > 0 || time.Now().Before(stopsAt)}
			return inspect, nil
		}
		docker.containerStopFn = func(callCtx context.Context, _ string, _ dockerContainerStopOptions) error {
			stopsAt = time.Now().Add(20 * time.Second)
			cancel()
			return callCtx.Err()
		}
		docker.containerStartFn = func(callCtx context.Context, _ string, _ dockerContainerStartOptions) error {
			if time.Now().Before(stopsAt) {
				t.Fatal("started a container that was still stopping")
			}
			starts++
			return callCtx.Err()
		}

		result := agent.updateContainerWithProgress(ctx, "container1", nil)
		if starts != 1 || result.Success || !result.RollbackAttempted || !result.RolledBack || result.ReasonCode != "" {
			t.Fatalf("starts=%d result=%+v, want the container started again once it stopped", starts, result)
		}
	})
}

// A replacement that could not be removed keeps the name, so the original runs
// on under its backup name, which Pulse does not list. Recovery has to finish
// the job once the removal works.
func TestFailedRemovalDuringRollbackIsFinishedLater(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})
	stops := 0
	agent := pullTestAgent("{}", "sha256:new", &stops)
	agent.cfg.StateDir = t.TempDir()
	old := baseInspect()
	old.ID, old.State = "old", &containertypes.State{Running: true, StartedAt: "before"}
	replacement := containertypes.InspectResponse{ID: "new", Name: old.Name, State: &containertypes.State{Status: "exited"}}
	nameTaken := false
	docker := agent.docker.(*fakeDockerClient)
	docker.containerInspectFn = func(_ context.Context, ref string) (containertypes.InspectResponse, error) {
		if ref == "new" || nameTaken && ref == "app" {
			return replacement, nil
		}
		inspect := old
		state := *old.State
		inspect.State = &state
		return inspect, nil
	}
	docker.containerStopFn = func(context.Context, string, dockerContainerStopOptions) error {
		old.State.Running = false
		return nil
	}
	docker.containerCreateFn = func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
		nameTaken = true
		return containertypes.CreateResponse{ID: "new"}, nil
	}
	docker.containerStartFn = func(_ context.Context, id string, _ dockerContainerStartOptions) error {
		if id == "old" {
			old.State.Running, old.State.StartedAt = true, "after"
		}
		return nil
	}
	docker.containerRenameFn = func(_ context.Context, _, name string) error {
		if nameTaken {
			return errors.New("name already in use")
		}
		old.Name = "/" + name
		return nil
	}
	removeErr := errors.New("device or resource busy")
	docker.containerRemoveFn = func(context.Context, string, dockerContainerRemoveOptions) error {
		if removeErr == nil {
			nameTaken = false
		}
		return removeErr
	}

	result := agent.updateContainerWithProgress(t.Context(), "old", nil)
	if result.Success || result.RolledBack || !old.State.Running || old.Name == "/app" {
		t.Fatalf("result=%+v name=%s, want the original running under its backup name", result, old.Name)
	}
	removeErr = nil
	agent.RecoverInterruptedUpdates(t.Context())
	if old.Name != "/app" || !old.State.Running || agent.hasUpdateRecord("old") {
		t.Fatalf("name=%s running=%v, want the original back under its name", old.Name, old.State.Running)
	}
}
