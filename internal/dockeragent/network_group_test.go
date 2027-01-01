//go:build !release

package dockeragent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ct "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/hostagent"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
)

func TestDockerNetworkUpdateRestartPolicyAfterReconnect(t *testing.T) {
	ctx := context.Background()
	policy := ct.RestartPolicy{Name: ct.RestartPolicyUnlessStopped}
	calls := 0
	d := newSwappableDockerClient(&fakeDockerClient{})
	d.swap(&fakeDockerClient{setRestartPolicyFn: func(got context.Context, id string, p ct.RestartPolicy) error {
		calls++
		if got != ctx || id != "replacement" || p != policy {
			t.Fatalf("unexpected restart policy request for %s: %+v", id, p)
		}
		return context.Canceled
	}})
	if err := d.SetContainerRestartPolicy(ctx, "replacement", policy); err != context.Canceled || calls != 1 {
		t.Fatalf("restart policy error = %v, calls = %d", err, calls)
	}
}

func TestDockerNetworkUpdateInspection(t *testing.T) {
	in := ct.InspectResponse{ID: "id", Name: "/vpn", Image: "local",
		Config:     &ct.Config{Image: "qmcgaw/gluetun:latest", Labels: map[string]string{"net.unraid.docker.managed": "dockerman"}, Healthcheck: &ct.HealthConfig{Test: []string{"CMD", "/gluetun-entrypoint", "healthcheck"}}},
		HostConfig: &ct.HostConfig{NetworkMode: "bridge"},
		State:      &ct.State{Running: true},
		Mounts:     []ct.MountPoint{{Destination: "/data"}, {Destination: "/config"}}}
	if !docker.GluetunProvider(in) {
		t.Fatal("unsupported fixture")
	}
	in.HostConfig.NetworkMode = "nat"
	if docker.GluetunProvider(in) {
		t.Fatal("Windows NAT is not the Unraid bridge")
	}
	in.HostConfig.NetworkMode = "bridge"
	a, err := networkMember(in, "")
	if err != nil {
		t.Fatal(err)
	}
	in.Mounts[0], in.Mounts[1] = in.Mounts[1], in.Mounts[0]
	b, err := networkMember(in, "")
	if err != nil || a != b {
		t.Fatal("unstable mount order")
	}
	in.Config.Env = []string{"FIREWALL=off"}
	if docker.GluetunProvider(in) {
		t.Fatal("firewall disabled")
	}
	in.Config.Env = nil
	in.Config.Healthcheck.Test = []string{"CMD", "true"}
	if docker.GluetunProvider(in) {
		t.Fatal("untrusted probe")
	}
	in.Config.Labels["com.docker.compose.project"] = "project"
	if _, err := networkMember(in, ""); err == nil {
		t.Fatal("Compose admitted")
	}
}

// Only the registry is simulated. All lifecycle calls, network sharing,
// health transitions, restart policies and rollback use a disposable daemon.
type networkFixtureClient struct {
	*mobyDockerClient
	tag       func(string)
	digest    string
	failStart string
	failPull  string
	onStop    func()
}

// The fixture uses a BusyBox stand-in without a real VPN interface.
func (c *networkFixtureClient) CheckGluetunPath(context.Context, int, ...int) bool { return true }

func (c *networkFixtureClient) ImagePull(_ context.Context, ref string, _ dockerImagePullOptions) (io.ReadCloser, error) {
	if c.failPull == ref {
		return nil, context.DeadlineExceeded
	}
	c.tag(ref)
	return io.NopCloser(strings.NewReader("{}")), nil
}
func (c *networkFixtureClient) ImageInspectWithRaw(ctx context.Context, ref string) (image.InspectResponse, []byte, error) {
	in, b, err := c.mobyDockerClient.ImageInspectWithRaw(ctx, ref)
	name, _, _ := strings.Cut(ref, ":")
	in.RepoDigests = []string{name + "@" + c.digest}
	return in, b, err
}
func (c *networkFixtureClient) ContainerStop(ctx context.Context, id string, o dockerContainerStopOptions) error {
	if c.onStop != nil {
		time.AfterFunc(time.Second, c.onStop)
	}
	return c.mobyDockerClient.ContainerStop(ctx, id, o)
}
func (c *networkFixtureClient) ContainerStart(ctx context.Context, id string, o dockerContainerStartOptions) error {
	if c.failStart == id {
		return context.Canceled
	}
	return c.mobyDockerClient.ContainerStart(ctx, id, o)
}

// Exercise the real command transport, durable admission and readback rather
// than handing an already decoded group directly to the Docker module.
func networkTestServer(t *testing.T, ctx context.Context, a *Agent, dir string) *agentexec.Server {
	t.Helper()
	server := agentexec.NewServer(func(token, agent, host string) bool {
		return token == "fixture" && agent == "docker-lab"
	})
	httpServer := httptest.NewServer(http.HandlerFunc(server.HandleWebSocket))
	t.Cleanup(httpServer.Close)
	logger := zerolog.Nop()
	c := hostagent.NewCommandClient(hostagent.Config{
		PulseURL: httpServer.URL, APIToken: "fixture", StateDir: dir, Logger: &logger,
		DockerContainerUpdater: a, DockerContainerLifecycleOperator: a,
	}, "docker-lab", "docker-lab", "linux", "dev")
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = c.Run(run)
	}()
	t.Cleanup(func() {
		cancel()
		_ = c.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("command client did not stop")
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for !server.IsAgentConnected("docker-lab") {
		if time.Now().After(deadline) {
			t.Fatal("command client did not register")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return server
}

func reviewedNetworkDispatch(t *testing.T, ctx context.Context, a *Agent, dir string, req agentexec.DockerContainerUpdatePayload) *agentexec.DockerContainerUpdateResultPayload {
	t.Helper()
	server := networkTestServer(t, ctx, a, dir)
	check, err := server.PreflightAction(ctx, "docker-lab", agentexec.ActionPreflightPayload{
		RequestID: req.RequestID, ProtocolVersion: agentexec.ActionPreflightProtocolVersion, DockerUpdate: &req,
	})
	if err != nil || check == nil || !check.Feasible {
		t.Fatalf("command preflight: %+v %v", check, err)
	}
	out, err := server.ExecuteDockerContainerUpdate(ctx, "docker-lab", req)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := server.QueryAgentOperation(ctx, "docker-lab", agentexec.DockerContainerUpdateOperationIdentity("docker-lab", req))
	if err != nil || receipt.Status != operationreceipt.QueryFoundTerminal {
		t.Fatalf("terminal receipt: %s %v", receipt.Status, err)
	}
	return out
}
func TestIntegrationNetworkGroup(t *testing.T) {
	if os.Getenv("PULSE_RUN_DOCKER_INTEGRATION") != "1" || !strings.HasPrefix(os.Getenv("DOCKER_HOST"), "unix://") {
		t.Skip("requires a disposable Docker daemon and cached BusyBox 1.35 and 1.36")
	}
	for _, mode := range []string{"upgrade", "pull-failed", "unhealthy", "client-exit", "recovery-failed", "disconnected"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cli := func(args ...string) string {
				t.Helper()
				out, err := exec.CommandContext(ctx, "docker", args...).Output()
				if err != nil {
					if e, ok := err.(*exec.ExitError); ok {
						out = e.Stderr
					}
					t.Fatalf("docker %v: %v: %s", args, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			suffix := updateIntegrationSuffix(t)
			label := "pulse.integration.network=" + suffix
			provider := "qmcgaw/gluetun:fixture" + suffix
			clientRef := "pulse-client:fixture" + suffix
			vpn := "vpn" + suffix
			app := "app" + suffix
			idle := "idle" + suffix
			volume := cli("volume", "create", "--label", label, "pulse-test-"+suffix)
			t.Cleanup(func() {
				if err := exec.Command("docker", "volume", "rm", volume).Run(); err != nil {
					t.Error(err)
				}
			})
			t.Cleanup(func() {
				out, err := exec.Command("docker", "ps", "-aq", "--filter", "label="+label).Output()
				if err != nil {
					t.Error(err)
					return
				}
				for _, id := range strings.Fields(string(out)) {
					if err := exec.Command("docker", "rm", "-f", id).Run(); err != nil {
						t.Error(err)
					}
				}
				_ = exec.Command("docker", "image", "rm", provider, clientRef).Run()
			})
			cli("tag", "busybox:1.35", provider)
			cli("tag", "busybox:1.35", clientRef)
			raw, err := newMobyDockerClient(client.FromEnv, client.WithAPIVersionNegotiation())
			if err != nil {
				t.Fatal(err)
			}
			d := &networkFixtureClient{mobyDockerClient: raw.(*mobyDockerClient), digest: "sha256:" + strings.Repeat("a", 64), tag: func(ref string) { cli("tag", "busybox:1.36", ref) }}
			a := &Agent{docker: newSwappableDockerClient(d), runtime: RuntimeDocker, logger: zerolog.Nop()}
			t.Cleanup(func() { _ = a.Close() })
			start := func(name string, running bool, extra ...string) string {
				args := []string{"create"}
				if running {
					args = []string{"run", "-d"}
				}
				policy := "no"
				if name == vpn {
					policy = "unless-stopped"
				}
				args = append(args, "--name", name, "--label", label, "--restart", policy, "--label", "net.unraid.docker.managed=dockerman")
				return cli(append(args, extra...)...)
			}
			probe := "exit 0"
			if mode == "unhealthy" || mode == "recovery-failed" {
				probe = "busybox | head -1 | grep -q 1.35"
			}
			sleep := "trap 'exit 0' TERM; sleep 300 & wait"
			root := start(vpn, true, "--network", "bridge", "--health-cmd", "/gluetun-entrypoint healthcheck", "--health-interval", "1s", "--health-retries", "1", provider, "sh", "-c", "printf '#!/bin/sh\\n"+probe+"\\n' > /gluetun-entrypoint; chmod +x /gluetun-entrypoint; "+sleep)
			if mode == "recovery-failed" {
				d.failStart = root
			}
			join := "container:" + root
			cmd := sleep
			if mode == "client-exit" {
				cmd = "busybox | head -1 | grep -q 1.35 || exit 1; " + sleep
			}
			if mode == "pull-failed" {
				d.failPull = clientRef
			}
			if mode == "disconnected" {
				// Still stopping long after the connection is gone.
				cmd = "trap 'sleep 12; exit 0' TERM; sleep 300 & wait"
			}
			start(app, true, "--network", join, "--volume", volume+":/persist", clientRef, "sh", "-c", cmd)
			cli("exec", app, "sh", "-c", "echo "+suffix+" > /persist/marker")
			start(idle, false, "--network", join, "busybox:1.35", "sleep", "300")
			start("peer"+suffix, true, "--network", join, "busybox:1.35", "sh", "-c", sleep)
			for i := 0; i < 30 && cli("inspect", "-f", "{{.State.Health.Status}}", root) != "healthy"; i++ {
				time.Sleep(250 * time.Millisecond)
			}
			target := func(string) (string, bool) { return d.digest, true }
			if mode == "upgrade" {
				cli("update", "--restart=unless-stopped", app)
				if _, _, err := a.inspectNetworkGroup(ctx, root, target); err == nil {
					t.Fatal("automatic client restart bypasses the VPN health check")
				}
				cli("update", "--restart=no", app)
			}
			group, _, err := a.inspectNetworkGroup(ctx, root, target)
			if err != nil {
				t.Fatal(err)
			}
			if len(group.Members) != 4 {
				t.Fatal("incomplete review")
			}
			req := agentexec.DockerContainerUpdatePayload{Runtime: "docker", ActionID: "action", RequestID: "attempt", ContainerID: root, ExpectedImageDigest: group.Members[0].ImageID, Network: &docker.NetworkChange{Group: *group, UpgradeClients: app}}
			if err := agentexec.BindDockerContainerUpdatePayload(&req); err != nil {
				t.Fatal(err)
			}
			if err := a.TypedNetworkUpdatePreflight(ctx, req); err != nil {
				t.Fatal(err)
			}
			extra := start("extra"+suffix, false, "--network", join, "busybox:1.35", "true")
			if err := a.TypedNetworkUpdatePreflight(ctx, req); err == nil {
				t.Fatal("added client accepted")
			}
			cli("rm", extra)
			dir := t.TempDir()
			if mode == "disconnected" {
				lost, disconnect := context.WithCancel(ctx)
				d.onStop = disconnect
				out, err := a.TypedNetworkUpdate(lost, req, dir)
				if err != nil || !out.RolledBack {
					t.Fatalf("outcome %+v, %v", out, err)
				}
				time.Sleep(10 * time.Second)
				for _, m := range group.Members {
					if got := cli("inspect", "-f", "{{.Id}} {{.State.Running}}", m.Name); got != fmt.Sprintf("%s %t", m.ID, m.Running) {
						t.Fatalf("%s is %s after the rollback", m.Name, got)
					}
				}
				return
			}
			out := reviewedNetworkDispatch(t, ctx, a, dir, req)
			success := out.MutationCompleted && out.ReadbackRan && out.Error == ""
			t.Logf("success=%t rollback=%t message=%s", success, out.RolledBack, out.Error)
			_, journalErr := os.Stat(filepath.Join(dir, docker.NetworkJournal))
			if mode != "recovery-failed" && cli("exec", app, "cat", "/persist/marker") != suffix {
				t.Fatal("lost application data")
			}
			if mode == "pull-failed" {
				if out.MutationStarted || out.RollbackAttempted || !os.IsNotExist(journalErr) || !strings.Contains(out.Error, "pull failed") {
					t.Fatal("client pull failure should precede downtime", out.Error)
				}
				for _, m := range group.Members {
					in, err := d.ContainerInspect(ctx, m.Name)
					if err != nil {
						t.Fatal(err)
					}
					current, err := networkMember(in, m.Target)
					if err != nil || current != m {
						t.Fatal("pull failure changed a container", m.Name)
					}
				}
				return
			}
			if mode == "recovery-failed" {
				if journalErr != nil || out.RolledBack || !out.RollbackAttempted {
					t.Fatal("lost recovery record")
				}
				for _, m := range group.Members {
					if cli("inspect", "-f", "{{.Id}} {{.State.Running}}", m.Name) != m.ID+" false" {
						t.Fatal("unsafe recovery", m.Name)
					}
				}
				return
			}
			if !os.IsNotExist(journalErr) || success != (mode == "upgrade") || out.RolledBack == success || len(out.NetworkResults) != 4 {
				t.Fatal("unexpected transaction outcome")
			}
			if !success && !strings.Contains(out.Error, "not ready") {
				t.Fatal("wrong failure", out.Error)
			}
			for i, m := range group.Members {
				c, err := d.ContainerInspect(ctx, m.Name)
				if err != nil {
					t.Fatal(err)
				}
				if c.ID != out.NetworkResults[i].ContainerID || c.State.Running != m.Running || containerRestartPolicyName(c.HostConfig) != m.RestartPolicy || (c.ID != m.ID) != success || (c.Image != m.ImageID) != (success && req.Network.Upgrades(m)) {
					t.Fatal("state changed", m.Name)
				}
				if i > 0 && string(c.HostConfig.NetworkMode) != "container:"+out.NetworkResults[0].ContainerID {
					t.Fatal("wrong network", m.Name)
				}
			}
		})
	}
}

type startupEngine struct {
	dockerClient
	info system.Info
}

func (e *startupEngine) Info(context.Context) (system.Info, error) { return e.info, nil }

func TestGluetunRuntimeRegistration(t *testing.T) {
	e := &startupEngine{info: system.Info{OSType: "linux", DefaultRuntime: "runc", Runtimes: map[string]system.RuntimeWithStatus{}}}
	a := &Agent{docker: e}
	ctx := context.Background()
	if a.gluetunRuntimeAvailable(ctx) {
		t.Fatal("missing registration")
	}
	runtime := system.RuntimeWithStatus{}
	runtime.Path = "/usr/local/sbin/pulse-gluetun-runtime"
	e.info.Runtimes[docker.GluetunRuntime] = runtime
	if a.gluetunRuntimeAvailable(ctx) {
		t.Fatal("accepted a registration for the previous health-only runtime")
	}
	runtime.Path = docker.GluetunRuntimePath
	e.info.Runtimes[docker.GluetunRuntime] = runtime
	if !a.gluetunRuntimeAvailable(ctx) {
		t.Fatal("registration not recognized")
	}
	runtime.Args = []string{"unexpected"}
	e.info.Runtimes[docker.GluetunRuntime] = runtime
	if a.gluetunRuntimeAvailable(ctx) {
		t.Fatal("unexpected runtime arguments")
	}
	runtime.Args = nil
	runtime.Path = "/usr/bin/runc"
	e.info.Runtimes[docker.GluetunRuntime] = runtime
	if a.gluetunRuntimeAvailable(ctx) {
		t.Fatal("runtime name alone accepted")
	}
}

func TestClientRuntimeAcrossReplacement(t *testing.T) {
	s := networkSlot{member: docker.NetworkMember{StartupRuntime: docker.GluetunRuntime}, policy: ct.RestartPolicy{Name: ct.RestartPolicyUnlessStopped}}
	h := &ct.HostConfig{Runtime: docker.GluetunRuntime, RestartPolicy: s.policy}
	if !s.matchesClient(h, true) || !s.matchesClient(h, false) {
		t.Fatal("policy not preserved")
	}
	h.RestartPolicy.Name = "no"
	if s.matchesClient(h, true) || !s.matchesClient(h, false) {
		t.Fatal("only new clients can have temporarily disabled policies")
	}
	h.Runtime = "runc"
	if s.matchesClient(h, false) {
		t.Fatal("missing guard during activation")
	}
	h.RestartPolicy = s.policy
	if s.matchesClient(h, true) || s.matchesClient(h, false) {
		t.Fatal("missing guard at readback")
	}
}
