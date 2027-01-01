package dockeragent

import (
	"context"
	"errors"
	"strings"
	"testing"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/rs/zerolog"
)

// A container started with --pid or --ipc container:app is bound to app's ID.
// Docker refuses to start it once app has been replaced.
func TestUpdateRefusesContainerWhoseProcessesAreShared(t *testing.T) {
	for name, host := range map[string]containertypes.HostConfig{
		"pid":  {PidMode: "container:app-id"},
		"ipc":  {IpcMode: "container:app-id"},
		"none": {PidMode: "container:another", IpcMode: "private"},
	} {
		t.Run(name, func(t *testing.T) {
			agent := &Agent{logger: zerolog.Nop(), docker: &fakeDockerClient{
				containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
					return []containertypes.Summary{{ID: "app-id", Names: []string{"/app"}}, {ID: "hung", Names: []string{"/hung"}}, {ID: "side", Names: []string{"/sidecar"}}}, nil
				},
				containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
					if id == "hung" {
						return containertypes.InspectResponse{}, errors.New("no answer")
					}
					return containertypes.InspectResponse{ID: id, HostConfig: &host}, nil
				},
			}}
			target := baseInspect()
			target.ID = "app-id"
			err := agent.checkDirectUpdateSafety(t.Context(), target)
			if name == "none" {
				if err != nil {
					t.Fatalf("unrelated containers blocked the update: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "sidecar") {
				t.Fatalf("error = %v, want a refusal naming the sidecar", err)
			}
		})
	}
}
