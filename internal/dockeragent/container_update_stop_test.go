package dockeragent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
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
