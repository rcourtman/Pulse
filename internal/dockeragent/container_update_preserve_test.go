package dockeragent

import (
	"context"
	"io"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	systemtypes "github.com/moby/moby/api/types/system"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rs/zerolog"
)

// preserveTestAgent updates a stopped container described by before, and hands
// over what the replacement was created from.
func preserveTestAgent(before containertypes.InspectResponse, info systemtypes.Info, created *containertypes.CreateRequest) (*Agent, *fakeDockerClient) {
	before.State.Running = false
	docker := &fakeDockerClient{
		containerListFunc:     emptyContainerList,
		imageInspectWithRawFn: updateTestImage,
		infoFunc:              func(context.Context) (systemtypes.Info, error) { return info, nil },
		containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
			inspect := before
			if id == "new123" {
				inspect.Image = "sha256:new0000000000"
			}
			return inspect, nil
		},
		imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("{}")), nil
		},
		containerRenameFn: func(context.Context, string, string) error { return nil },
		containerCreateFn: func(_ context.Context, config *containertypes.Config, host *containertypes.HostConfig, networks *network.NetworkingConfig, _ *v1.Platform, _ string) (containertypes.CreateResponse, error) {
			*created = containertypes.CreateRequest{Config: config, HostConfig: host, NetworkingConfig: networks}
			return containertypes.CreateResponse{ID: "new123"}, nil
		},
	}
	never := func(time.Duration) *time.Timer { return time.NewTimer(time.Hour) }
	return &Agent{docker: docker, logger: zerolog.Nop(), runtime: RuntimeDocker, newTimerFn: never}, docker
}

func TestUpdateKeepsHostnameOnHostNetwork(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, hostname, domain, wantHost, wantDomain string
		uts                                          containertypes.UTSMode
	}{
		{name: "set by the user", hostname: "plex", domain: "lan", wantHost: "plex", wantDomain: "lan"},
		{name: "the host's", hostname: "nas"},
		{name: "the host's with its domain", hostname: "nas", domain: "home"},
		{name: "shared with the host", hostname: "old-nas", uts: "host"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := baseInspect()
			before.HostConfig.NetworkMode = "host"
			before.HostConfig.UTSMode = tc.uts
			before.Config.Hostname, before.Config.Domainname = tc.hostname, tc.domain
			var created containertypes.CreateRequest
			agent, _ := preserveTestAgent(before, systemtypes.Info{Name: "nas"}, &created)
			if result := agent.updateContainerWithProgress(context.Background(), "container1", nil); !result.Success {
				t.Fatal(result.Error)
			}
			if created.Hostname != tc.wantHost || created.Domainname != tc.wantDomain {
				t.Errorf("hostname = %q.%q, want %q.%q", created.Hostname, created.Domainname, tc.wantHost, tc.wantDomain)
			}
		})
	}
}

// On Docker 27.5 a container updated with its generated MAC address fixed
// shared it with the next container that got its old IP address.
func TestUpdateFixesOnlyChosenMACAddresses(t *testing.T) {
	t.Parallel()
	generated := network.HardwareAddr{0x02, 0x42, 172, 19, 0, 2}
	chosen := network.HardwareAddr{0x02, 0x42, 0xac, 0x1e, 0x00, 0x99}
	for _, tc := range []struct {
		name   string
		mac    network.HardwareAddr
		static bool
		want   network.HardwareAddr
	}{
		{name: "generated", mac: generated},
		{name: "chosen", mac: chosen, want: chosen},
		{name: "static address", mac: generated, static: true, want: generated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := &network.EndpointSettings{MacAddress: tc.mac, IPAddress: netip.MustParseAddr("172.19.0.2")}
			if tc.static {
				endpoint.IPAMConfig = &network.EndpointIPAMConfig{IPv4Address: endpoint.IPAddress}
			}
			if got := desiredEndpointSettings(endpoint).MacAddress; !slices.Equal(got, tc.want) {
				t.Errorf("MAC address = %s, want %s", got, tc.want)
			}
		})
	}
}
