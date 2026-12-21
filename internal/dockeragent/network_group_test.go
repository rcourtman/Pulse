//go:build !release

package dockeragent

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ct "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
)

func TestDockerNetworkUpdateInspection(t *testing.T) {
	in := ct.InspectResponse{ID: "id", Name: "/vpn", Image: "local",
		Config:     &ct.Config{Image: "qmcgaw/gluetun:latest", Labels: map[string]string{"net.unraid.docker.managed": "dockerman"}, Healthcheck: &ct.HealthConfig{Test: []string{"CMD", "/gluetun-entrypoint", "healthcheck"}}},
		HostConfig: &ct.HostConfig{NetworkMode: "bridge"},
		State:      &ct.State{Running: true},
		Mounts:     []ct.MountPoint{{Destination: "/data"}, {Destination: "/config"}}}
	if !vpnProvider(in) {
		t.Fatal("unsupported fixture")
	}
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
	if vpnProvider(in) {
		t.Fatal("firewall disabled")
	}
	in.Config.Env = nil
	in.Config.Healthcheck.Test = []string{"CMD", "true"}
	if vpnProvider(in) {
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
}

func (c *networkFixtureClient) ImagePull(_ context.Context, ref string, _ dockerImagePullOptions) (io.ReadCloser, error) {
	c.tag(ref)
	return io.NopCloser(strings.NewReader("{}")), nil
}
func (c *networkFixtureClient) ImageInspectWithRaw(ctx context.Context, ref string) (image.InspectResponse, []byte, error) {
	in, b, err := c.mobyDockerClient.ImageInspectWithRaw(ctx, ref)
	name, _, _ := strings.Cut(ref, ":")
	in.RepoDigests = []string{name + "@" + c.digest}
	return in, b, err
}
func (c *networkFixtureClient) ContainerStart(ctx context.Context, id string, o dockerContainerStartOptions) error {
	if c.failStart == id {
		return context.Canceled
	}
	return c.mobyDockerClient.ContainerStart(ctx, id, o)
}

func TestIntegrationNetworkGroup(t *testing.T) {
	if os.Getenv("PULSE_RUN_DOCKER_INTEGRATION") != "1" || !strings.HasPrefix(os.Getenv("DOCKER_HOST"), "unix://") {
		t.Skip("requires a disposable Docker daemon and cached BusyBox 1.35 and 1.36")
	}
	for _, mode := range []string{"upgrade", "unhealthy", "client-exit", "recovery-failed"} {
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
			a := &Agent{docker: d, runtime: RuntimeDocker, logger: zerolog.Nop()}
			t.Cleanup(func() { _ = a.Close() })
			start := func(name string, running bool, extra ...string) string {
				args := []string{"create"}
				if running {
					args = []string{"run", "-d"}
				}
				args = append(args, "--name", name, "--label", label, "--restart", "unless-stopped", "--label", "net.unraid.docker.managed=dockerman")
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
			start(app, true, "--network", join, clientRef, "sh", "-c", cmd)
			start(idle, false, "--network", join, "busybox:1.35", "sleep", "300")
			start("peer"+suffix, true, "--network", join, "busybox:1.35", "sh", "-c", sleep)
			for i := 0; i < 30 && cli("inspect", "-f", "{{.State.Health.Status}}", root) != "healthy"; i++ {
				time.Sleep(250 * time.Millisecond)
			}
			group, _, err := a.inspectNetworkGroup(ctx, root, func(string) (string, bool) { return d.digest, true })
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
			out, err := a.TypedNetworkUpdate(ctx, req, dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("success=%t rollback=%t message=%s", out.Success, out.RolledBack, out.Error)
			_, journalErr := os.Stat(filepath.Join(dir, docker.NetworkJournal))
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
			if !os.IsNotExist(journalErr) || out.Success != (mode == "upgrade") || out.RolledBack == out.Success || len(out.NetworkResults) != 4 {
				t.Fatal("unexpected transaction outcome")
			}
			if !out.Success && !strings.Contains(out.Error, "not ready") {
				t.Fatal("wrong failure", out.Error)
			}
			for i, m := range group.Members {
				c, err := d.ContainerInspect(ctx, m.Name)
				if err != nil {
					t.Fatal(err)
				}
				if c.ID != out.NetworkResults[i].ContainerID || c.State.Running != m.Running || c.HostConfig.RestartPolicy.Name != "unless-stopped" || (c.ID != m.ID) != out.Success || (c.Image != m.ImageID) != (out.Success && req.Network.Upgrades(m)) {
					t.Fatal("state changed", m.Name)
				}
				if i > 0 && string(c.HostConfig.NetworkMode) != "container:"+out.NetworkResults[0].ContainerID {
					t.Fatal("wrong network", m.Name)
				}
			}
		})
	}
}
