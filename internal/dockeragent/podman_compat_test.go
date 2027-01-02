package dockeragent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	containertypes "github.com/moby/moby/api/types/container"
	imagetypes "github.com/moby/moby/api/types/image"
	networktypes "github.com/moby/moby/api/types/network"
	"github.com/rs/zerolog"
)

// The replies below are what Podman 4.9.3 sent on its Docker API.

func TestPodmanLocalImageIsNotCheckedAtARegistry(t *testing.T) {
	t.Parallel()
	const digest = "sha256:497fcf71bae94b472762166d814ec745a5fa1f0cad7fc4fa22330ad64280b6ae"
	for _, tc := range []struct {
		name      string
		runtime   RuntimeKind
		image     string
		repo      string
		wantLocal bool
	}{
		{"built with podman", RuntimePodman, "localhost/myapp:1", "localhost/myapp", true},
		{"pod infra image", RuntimePodman, "localhost/podman-pause:4.9.3-0", "localhost/podman-pause", true},
		{"registry on this host", RuntimePodman, "localhost:5000/myapp:1", "localhost:5000/myapp", false},
		{"docker registry on this host", RuntimeDocker, "localhost/myapp:1", "localhost/myapp", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inspect := baseInspect()
			inspect.State = &containertypes.State{Status: "exited"}
			inspect.Config.Image = tc.image
			asked := false
			checker := NewRegistryChecker(zerolog.Nop())
			checker.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				asked = true
				return nil, errors.New("connection refused")
			})}
			agent := &Agent{
				logger:           zerolog.Nop(),
				runtime:          tc.runtime,
				prevContainerCPU: make(map[string]cpuSample),
				registryChecker:  checker,
				docker: &fakeDockerClient{
					containerInspectWithRawFn: func(context.Context, string, bool) (containertypes.InspectResponse, []byte, error) {
						return inspect, nil, nil
					},
					imageInspectWithRawFn: func(context.Context, string) (imagetypes.InspectResponse, []byte, error) {
						return imagetypes.InspectResponse{Architecture: "amd64", Os: "linux", RepoDigests: []string{tc.repo + "@" + digest}}, nil, nil
					},
				},
			}
			container, err := agent.collectContainer(context.Background(), containertypes.Summary{
				ID: "container-local", Names: []string{"/local"}, Image: tc.image, ImageID: "sha256:local", State: "exited", Status: "Exited (0) 1 minute ago",
			})
			if err != nil {
				t.Fatal(err)
			}
			status := container.UpdateStatus
			if status == nil || (status.Error == localImageUpdateStatus) != tc.wantLocal || asked == tc.wantLocal {
				t.Fatalf("status = %+v, registry asked = %v, want local image %v", status, asked, tc.wantLocal)
			}
		})
	}
}

func TestPodmanDefaultNetworkMatchesItsContainers(t *testing.T) {
	t.Parallel()
	const listed = `[
		{"Name":"bridge","Id":"2f259bab93aaaaa2542ba43ef33eb990d0999ee1b9924b557b7be53c0b7a1bb9","Scope":"local","Driver":"bridge","EnableIPv6":false,"IPAM":{"Driver":"default","Config":[{"Subnet":"10.88.0.0/16","Gateway":"10.88.0.1"}]}},
		{"Name":"v6only","Id":"28bdea04a0e245c22a82c20b3ec693ef93a4d7c4bee1a987f6ade2723a093a2d","Scope":"local","Driver":"bridge","EnableIPv6":true,"IPAM":{"Driver":"default","Config":[{"Subnet":"fd00::/64","Gateway":"fd00::1"}]}}
	]`
	for _, tc := range []struct {
		runtime RuntimeKind
		want    string
	}{{RuntimePodman, "podman"}, {RuntimeDocker, "bridge"}} {
		agent := &Agent{logger: zerolog.Nop(), runtime: tc.runtime, docker: &fakeDockerClient{
			networkListFn: func(context.Context, dockerNetworkListOptions) ([]networktypes.Summary, error) {
				var networks []networktypes.Summary
				err := json.Unmarshal([]byte(listed), &networks)
				return networks, err
			},
		}}
		networks, err := agent.collectNetworks(context.Background())
		if err != nil || len(networks) != 2 {
			t.Fatalf("%s: networks = %+v, err = %v", tc.runtime, networks, err)
		}
		if networks[0].Name != tc.want || networks[1].Name != "v6only" {
			t.Fatalf("%s: names = %q, %q, want %q, v6only", tc.runtime, networks[0].Name, networks[1].Name, tc.want)
		}
		if !networks[0].EnableIPv4 || networks[1].EnableIPv4 {
			t.Fatalf("%s: IPv4 = %v, %v, want true, false", tc.runtime, networks[0].EnableIPv4, networks[1].EnableIPv4)
		}
	}
}
