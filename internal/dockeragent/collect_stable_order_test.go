package dockeragent

import (
	"context"
	"reflect"
	"slices"
	"testing"

	containertypes "github.com/moby/moby/api/types/container"
	networktypes "github.com/moby/moby/api/types/network"
	"github.com/rs/zerolog"
)

// Docker builds a container's ports, networks and mounts from maps, so their
// order changes between two reads of an unchanged container.
func TestCollectContainerReportsAStableOrder(t *testing.T) {
	t.Parallel()
	networks := map[string]*networktypes.EndpointSettings{}
	for _, name := range []string{"web", "db", "cache", "proxy", "metrics", "backup", "mail", "auth"} {
		networks[name] = &networktypes.EndpointSettings{}
	}
	mounts := []containertypes.MountPoint{{Destination: "/a"}, {Destination: "/b"}, {Destination: "/c"}}
	ports := []containertypes.PortSummary{
		{PrivatePort: 53, PublicPort: 53, Type: "tcp"}, {PrivatePort: 53, PublicPort: 53, Type: "udp"},
		{PrivatePort: 80, PublicPort: 8080, Type: "tcp"}, {PrivatePort: 443, Type: "tcp"},
	}
	collect := func() (any, []string) {
		inspect := baseInspect()
		inspect.State = &containertypes.State{Status: containertypes.StateExited}
		inspect.NetworkSettings = &containertypes.NetworkSettings{Networks: networks}
		inspect.Mounts = slices.Clone(mounts)
		a := &Agent{
			logger: zerolog.Nop(), runtime: RuntimeDocker, prevContainerCPU: make(map[string]cpuSample),
			docker: &fakeDockerClient{containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
				return inspect, nil, nil
			}},
		}
		got, err := a.collectContainer(context.Background(), containertypes.Summary{
			ID: "proxy", Names: []string{"/proxy"}, State: "exited", Status: "Exited (0) 2 minutes ago", Ports: slices.Clone(ports),
		})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, network := range got.Networks {
			names = append(names, network.Name)
		}
		return []any{got.Ports, got.Networks, got.Mounts}, names
	}

	first, names := collect()
	if want := []string{"auth", "backup", "cache", "db", "mail", "metrics", "proxy", "web"}; !slices.Equal(names, want) {
		t.Errorf("networks = %v, want %v", names, want)
	}
	slices.Reverse(ports)
	slices.Reverse(mounts)
	if second, _ := collect(); !reflect.DeepEqual(first, second) {
		t.Errorf("the same container was reported in two orders:\n%+v\n%+v", first, second)
	}
}
