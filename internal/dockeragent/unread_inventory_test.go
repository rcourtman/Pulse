package dockeragent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"testing/synctest"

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

// Containers on a dead network share all stop answering at once. They must not
// use up the cycle, or the healthy ones go unreported too.
func TestManyHungContainersDoNotUseUpTheCycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		list := []containertypes.Summary{}
		for i := range 40 {
			list = append(list, containertypes.Summary{ID: fmt.Sprintf("hung%d", i), Names: []string{"/hung"}, State: "running"})
		}
		list = append(list, containertypes.Summary{ID: "fine", Names: []string{"/fine"}, State: "exited"})
		agent := &Agent{logger: zerolog.Nop(), docker: &fakeDockerClient{
			containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) { return list, nil },
			containerInspectWithRawFn: func(ctx context.Context, id string, _ bool) (containertypes.InspectResponse, []byte, error) {
				if id != "fine" {
					<-ctx.Done()
					return containertypes.InspectResponse{}, nil, ctx.Err()
				}
				inspect := baseInspect()
				inspect.State = &containertypes.State{}
				return inspect, nil, nil
			},
		}}
		ctx, cancel := context.WithTimeout(t.Context(), dockerCollectCycleTimeout)
		defer cancel()
		containers, err := agent.collectContainers(ctx)
		if err != nil || len(containers) != 1 || len(agent.unreadContainers) != 40 {
			t.Fatalf("containers = %d, unread = %d, err = %v", len(containers), len(agent.unreadContainers), err)
		}
	})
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

// Podman refuses stats for a container without a cgroup of its own. The
// container still runs, so it must not vanish from Pulse.
func TestPodmanContainerWithoutCgroupStaysInInventory(t *testing.T) {
	for _, message := range []string{
		"failed to obtain Container app stats: cannot run top on container app as it did not create a cgroup: this container does not have a cgroup",
		"failed to obtain Container app stats: unable to load cgroup at /user.slice: no support for CGroups V1 in rootless environments",
		"some other failure",
	} {
		agent := &Agent{
			logger: zerolog.Nop(), runtime: RuntimePodman,
			docker: &fakeDockerClient{
				containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
					return []containertypes.Summary{{ID: "app-container-1", Names: []string{"/app"}, State: "running"}}, nil
				},
				containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
					return baseInspect(), nil, nil
				},
				containerStatsOneShotFn: func(context.Context, string) (dockerStatsResponseReader, error) {
					return dockerStatsResponseReader{}, errors.New(message)
				},
			},
		}
		got, err := agent.collectContainers(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if message == "some other failure" {
			if len(got) != 0 || len(agent.unreadContainers) != 1 {
				t.Errorf("a passing stats failure reported %v, want the container unread", got)
			}
		} else if len(got) != 1 || got[0].State != "running" || len(agent.unreadContainers) != 0 {
			t.Errorf("%q: containers = %v, unread = %v, want the running container", message, got, agent.unreadContainers)
		}
	}
}
