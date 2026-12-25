package dockeragent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/containerd/errdefs"
	containertypes "github.com/moby/moby/api/types/container"
	swarmtypes "github.com/moby/moby/api/types/swarm"
	systemtypes "github.com/moby/moby/api/types/system"
	"github.com/rs/zerolog"
)

func TestCollectContainersNamesTheOnesItCouldNotRead(t *testing.T) {
	inspectErr := map[string]error{
		"stuck": errors.New("inspect timed out"),
		"gone":  errdefs.ErrNotFound,
	}
	agent := &Agent{
		logger: zerolog.Nop(),
		docker: &fakeDockerClient{
			containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
				return []containertypes.Summary{
					{ID: "stuck", Names: []string{"/stuck"}, State: "running"},
					{ID: "gone", Names: []string{"/gone"}, State: "running"},
				}, nil
			},
			containerInspectWithRawFn: func(_ context.Context, id string, _ bool) (containertypes.InspectResponse, []byte, error) {
				return containertypes.InspectResponse{}, nil, inspectErr[id]
			},
		},
	}
	if _, err := agent.collectContainers(context.Background()); err != nil {
		t.Fatal(err)
	}
	// A container removed between the list and the read really is gone.
	if want := []string{"stuck"}; !reflect.DeepEqual(agent.unreadContainers, want) {
		t.Fatalf("unread containers = %v, want %v", agent.unreadContainers, want)
	}

	delete(inspectErr, "stuck")
	agent.docker.(*fakeDockerClient).containerListFunc = func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
		return nil, nil
	}
	if _, err := agent.collectContainers(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(agent.unreadContainers) != 0 {
		t.Fatalf("unread containers = %v carried over from an earlier report", agent.unreadContainers)
	}
}

func TestSwarmReportSaysWhenServicesCouldNotBeRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		state   swarmtypes.LocalNodeState
		listErr error
		want    bool
	}{
		{name: "read", state: swarmtypes.LocalNodeStateActive},
		{name: "manager error", state: swarmtypes.LocalNodeStateActive, listErr: errors.New("no quorum"), want: true},
		{name: "node in error", state: swarmtypes.LocalNodeStateError, want: true},
		{name: "node left", state: swarmtypes.LocalNodeStateInactive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := &Agent{
				logger:        zerolog.Nop(),
				supportsSwarm: true,
				cfg:           Config{IncludeServices: true},
				docker: &fakeDockerClient{
					serviceListFn: func(context.Context, dockerServiceListOptions) ([]swarmtypes.Service, error) {
						return nil, tc.listErr
					},
					taskListFn: func(context.Context, dockerTaskListOptions) ([]swarmtypes.Task, error) { return nil, nil },
				},
			}
			info := systemtypes.Info{Swarm: swarmtypes.Info{NodeID: "n1", LocalNodeState: tc.state, ControlAvailable: true}}
			_, _, _, _, _, swarm := agent.collectSwarmData(context.Background(), info, nil)
			if swarm == nil || swarm.ServicesUnavailable != tc.want {
				t.Fatalf("swarm = %+v, want services unavailable %v", swarm, tc.want)
			}
		})
	}
}
