//go:build !release

package dockeragent

import (
	"context"
	"strings"
	"testing"

	ct "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/system"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

type vpnStartEngine struct {
	startupEngine
	root   ct.InspectResponse
	pathOK bool
}

func (e *vpnStartEngine) CheckGluetunPath(context.Context, int, ...int) bool { return e.pathOK }

func (e *vpnStartEngine) ContainerInspect(context.Context, string) (ct.InspectResponse, error) {
	return e.root, nil
}

func TestVPNStartEvidence(t *testing.T) {
	ctx := context.Background()
	id := strings.Repeat("a", 64)
	rt := system.RuntimeWithStatus{}
	rt.Path = docker.GluetunRuntimePath
	e := &vpnStartEngine{}
	e.info = system.Info{OSType: "linux", DefaultRuntime: "runc", Runtimes: map[string]system.RuntimeWithStatus{docker.GluetunRuntime: rt}}
	labels := map[string]string{"net.unraid.docker.managed": "dockerman"}
	e.root = ct.InspectResponse{ID: id, Name: "/gluetun", Image: "image", Config: &ct.Config{Labels: labels, Image: "qmcgaw/gluetun:latest", Healthcheck: &ct.HealthConfig{Test: []string{"CMD", "/gluetun-entrypoint", "healthcheck"}}}, HostConfig: &ct.HostConfig{NetworkMode: "bridge"}, State: &ct.State{Status: "running", Running: true, Health: &ct.Health{Status: ct.Healthy}}}
	a := &Agent{runtime: RuntimeDocker, docker: e}
	in := ct.InspectResponse{ID: strings.Repeat("b", 64), Name: "/byparr", Image: "local", Config: &ct.Config{Labels: labels}, State: &ct.State{Status: "exited"}, HostConfig: &ct.HostConfig{Runtime: docker.GluetunRuntime, NetworkMode: ct.NetworkMode("container:" + id), RestartPolicy: ct.RestartPolicy{Name: ct.RestartPolicyUnlessStopped}}}
	check := func(want docker.VPNStart) {
		t.Helper()
		if got := a.vpnStart(ctx, in); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	check("")
	in.State.Error = "unrelated failure"
	check("")
	in.State.Error = "OCI runtime start failed: " + docker.GluetunStartRefusal + "\n"
	check(docker.VPNWaiting)
	e.pathOK = true
	check(docker.VPNReady)
	current := e.root
	after := *e.root.State
	after.Pid = 42
	e.root.State = &after
	if a.liveTunnel(ctx, current) {
		t.Fatal("provider changed during the handshake")
	}
	e.root = current
	e.root.State.Health.Status = ct.Unhealthy
	check(docker.VPNWaiting)
	e.root.State.Health.Status = ct.Healthy
	e.root.ID = strings.Repeat("f", 64)
	check(docker.VPNUnavailable)
	e.root.ID = id
	e.root.Config.Env = []string{"FIREWALL=off"}
	check(docker.VPNUnavailable)
	e.root.Config.Env = nil
	in.HostConfig.NetworkMode = "container:gluetun"
	check(docker.VPNUnavailable)
	in.HostConfig.NetworkMode = ct.NetworkMode("container:" + id)
	in.HostConfig.Runtime = "runc"
	check("")
	in.HostConfig.Runtime = docker.GluetunRuntime
	delete(e.info.Runtimes, docker.GluetunRuntime)
	check(docker.VPNUnavailable)
	in.State.Running = true
	check("")
}
