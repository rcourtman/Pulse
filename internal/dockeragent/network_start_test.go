//go:build !release

package dockeragent

import (
	"context"
	"strings"
	"testing"
	"time"

	ct "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/system"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
)

type vpnStartEngine struct {
	startupEngine
	root   ct.InspectResponse
	client ct.InspectResponse
	pathOK bool
}

func (e *vpnStartEngine) CheckGluetunPath(context.Context, int, ...int) bool { return e.pathOK }

func (e *vpnStartEngine) ContainerInspect(_ context.Context, id string) (ct.InspectResponse, error) {
	if id == e.client.ID {
		return e.client, nil
	}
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
	e.client = in
	check(docker.VPNReady)
	for _, state := range []ct.State{
		{Status: "restarting", Running: true, Restarting: true},
		{Status: "running", Running: true},
		{Status: "exited"},
		{Status: "exited", Error: docker.GluetunStartRefusal, StartedAt: "2026-01-02T03:04:05Z"},
	} {
		e.client.State = &state
		check(docker.VPNUnavailable)
	}
	e.client = in
	e.client.RestartCount++
	check(docker.VPNUnavailable)
	e.client = in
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

func TestVPNRestartInspectDeadline(t *testing.T) {
	client := &fakeDockerClient{
		containerInspectWithRawFn: func(context.Context, string, bool) (ct.InspectResponse, []byte, error) {
			return ct.InspectResponse{}, nil, context.DeadlineExceeded
		},
	}
	a := &Agent{runtime: RuntimeDocker, docker: client, logger: zerolog.Nop()}
	s := ct.Summary{ID: strings.Repeat("a", 64), Names: []string{"/client"}, Image: "client:latest", State: ct.StateRestarting}
	s.HostConfig.NetworkMode = "container:" + strings.Repeat("b", 64)
	row, err := a.collectContainer(context.Background(), s)
	if err != nil || row.ID != s.ID || row.Name != "client" || row.State != "restarting" ||
		row.NetworkMode != s.HostConfig.NetworkMode || row.VPNStart != "" || row.Health != "" || row.UpdateStatus != nil {
		t.Fatalf("lost or embellished a restarting client: %+v, %v", row, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.collectContainer(ctx, s); err == nil {
		t.Fatal("ignored parent cancellation")
	}
	s.State = ct.StateExited
	if _, err := a.collectContainer(context.Background(), s); err == nil {
		t.Fatal("reported a stopped client without inspecting its refusal")
	}
}

func TestVPNStartRecoveryInventory(t *testing.T) {
	now := time.Now().UTC()
	id := strings.Repeat("a", 64)
	probe := &ct.HealthcheckResult{Start: now.Add(-time.Minute), Output: `{"msg":"Byparr is working!","version":"3.1.1","userAgent":"browser"}`}
	in := ct.InspectResponse{
		ID: id, Name: "/byparr",
		Config:     &ct.Config{Image: "ghcr.io/thephaseless/byparr:latest", Healthcheck: &ct.HealthConfig{Test: []string{"CMD-SHELL", byparrProbe}}},
		HostConfig: &ct.HostConfig{Runtime: docker.GluetunRuntime, NetworkMode: ct.NetworkMode("container:" + strings.Repeat("b", 64))},
		State:      &ct.State{Status: "restarting", Running: true, Restarting: true, Error: docker.GluetunStartRefusal, StartedAt: now.Format(time.RFC3339Nano)},
	}
	stats := 0
	f := &fakeDockerClient{
		containerInspectWithRawFn: func(context.Context, string, bool) (ct.InspectResponse, []byte, error) { return in, nil, nil },
		containerInspectFn:        func(context.Context, string) (ct.InspectResponse, error) { return in, nil },
		containerStatsOneShotFn: func(context.Context, string) (dockerStatsResponseReader, error) {
			stats++
			return statsReader(t, ct.StatsResponse{}), nil
		},
	}
	a := &Agent{runtime: RuntimeDocker, docker: f, logger: zerolog.Nop(), prevContainerCPU: make(map[string]cpuSample)}
	check := func(state, health string) {
		t.Helper()
		// The list predates the daemon's automatic restart.
		row, err := a.collectContainer(context.Background(), ct.Summary{ID: id, Names: []string{in.Name}, State: "exited", Status: "Exited (137)"})
		if err != nil || row.State != state || row.Status == "Exited (137)" || row.VPNStart != "" || row.Health != health {
			t.Fatalf("inventory state=%q status=%q vpn=%q health=%q err=%v", row.State, row.Status, row.VPNStart, row.Health, err)
		}
		snap, err := a.InspectDockerContainerLifecycle(context.Background(), "docker", id)
		if err != nil || snap.State != state || health != "" && snap.Health != health {
			t.Fatalf("lifecycle state=%q health=%q err=%v", snap.State, snap.Health, err)
		}
	}
	check("restarting", "")
	in.State.Health = &ct.Health{Status: ct.Healthy, Log: []*ct.HealthcheckResult{probe}}
	check("restarting", "")
	in.State.Health = nil
	if stats != 0 {
		t.Fatal("queried stats before the application started")
	}
	in.State.Restarting = false
	in.State.Status = "running"
	check("running", "starting")
	in.State.Health = &ct.Health{Status: ct.Healthy, Log: []*ct.HealthcheckResult{probe}}
	check("running", "starting")
	probe.Start = now.Add(time.Second)
	check("running", "healthy")
	probe.Output = `{"detail":"upstream failure"}`
	check("running", "unhealthy")
	in.HostConfig.Runtime = "runc"
	check("running", "healthy")
}
