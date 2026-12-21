package dockeragent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

func TestIntegrationContainerUpdateComposeNetworkLifecycle(t *testing.T) {
	if os.Getenv("PULSE_RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("set PULSE_RUN_DOCKER_INTEGRATION=1 on a disposable Docker engine with Compose")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatal("docker CLI is unavailable")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	suffix := updateIntegrationSuffix(t)
	project := "pulseit1564" + suffix
	testLabel := "pulse.integration.issue1564=" + suffix

	if os.Getenv("DOCKER_HOST") == "" {
		contextHost, contextErr := exec.CommandContext(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
		if contextErr == nil {
			if host := strings.TrimSpace(string(contextHost)); strings.HasPrefix(host, "unix://") {
				t.Setenv("DOCKER_HOST", host)
			}
		}
	}
	rawClient, err := client.New(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rawClient.Close() })
	if _, err := rawClient.Info(ctx, client.InfoOptions{}); err != nil {
		t.Fatalf("Docker daemon is unavailable: %v", err)
	}

	// A private registry and a unique tag exercise real pulls without
	// repointing another project's local BusyBox tag. All commands use the
	// same daemon as the agent, even with a non-default Docker context.
	t.Setenv("DOCKER_CONTEXT", "")
	docker := func(t *testing.T, args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, "docker", args...).Output()
		if err != nil {
			if failure, ok := err.(*exec.ExitError); ok {
				out = failure.Stderr
			}
			t.Fatalf("docker %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	cleanup := func(args ...string) {
		t.Cleanup(func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if out, err := exec.CommandContext(cleanupCtx, "docker", args...).CombinedOutput(); err != nil {
				t.Errorf("cleanup docker %v: %v\n%s", args, err, out)
			}
		})
	}
	for _, ref := range []string{"busybox:1.35", "busybox:1.36", "registry:2"} {
		if _, err := rawClient.ImageInspect(ctx, ref); err != nil {
			docker(t, "pull", ref)
		}
	}
	registry := project + "-registry"
	docker(t, "run", "-d", "--name", registry, "-p", "127.0.0.1::5000", "registry:2")
	cleanup("rm", "-fv", registry)
	address := docker(t, "port", registry, "5000/tcp")
	ref := address + "/" + project + ":latest"
	docker(t, "tag", "busybox:1.36", ref)
	cleanup("image", "rm", ref)
	docker(t, "push", ref)
	docker(t, "tag", "busybox:1.35", ref)
	oldID := docker(t, "image", "inspect", "--format", "{{.Id}}", "busybox:1.35")
	newID := docker(t, "image", "inspect", "--format", "{{.Id}}", "busybox:1.36")
	if oldID == newID {
		t.Fatal("fixture must contain distinct old and new images")
	}

	externalOwnerName := project + "-external-owner"
	externalOwner, err := rawClient.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: externalOwnerName,
		Config: &containertypes.Config{
			Image:  ref,
			Cmd:    []string{"sleep", "300"},
			Labels: map[string]string{"pulse.integration.issue1564": suffix},
		},
		HostConfig: &containertypes.HostConfig{},
	})
	if err != nil {
		t.Fatalf("create external namespace owner: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		result, listErr := rawClient.ContainerList(cleanupCtx, client.ContainerListOptions{
			All: true,
			Filters: client.Filters{
				"label": {testLabel: true},
			},
		})
		if listErr == nil {
			for _, item := range result.Items {
				_, _ = rawClient.ContainerRemove(cleanupCtx, item.ID, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
			}
		}
		_, _ = rawClient.ContainerRemove(cleanupCtx, externalOwnerName, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	})

	if _, err := rawClient.ContainerStart(ctx, externalOwner.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatalf("start external namespace owner: %v", err)
	}

	composeFile := filepath.Join(t.TempDir(), "compose.yaml")
	// A bare sleep as PID 1 ignores SIGTERM. Handle Docker's normal stop
	// signal so the lifecycle test exercises graceful shutdown on every network.
	const idle = "trap 'exit 0' TERM; sleep 300 & wait"
	composeYAML := fmt.Sprintf(`x-command: &idle ["sh", "-c", %q]
services:
  owner:
    image: %s
    command: *idle
    labels:
      pulse.integration.issue1564: %q
    networks:
      - primary
  bridge:
    image: %s
    command: *idle
    network_mode: bridge
    labels:
      pulse.integration.issue1564: %q
    volumes:
      - data:/data
  service_shared:
    image: %s
    command: *idle
    network_mode: service:owner
    depends_on:
      owner:
        condition: service_started
    labels:
      pulse.integration.issue1564: %q
    volumes:
      - data:/data
  container_shared:
    image: %s
    command: *idle
    network_mode: container:%s
    labels:
      pulse.integration.issue1564: %q
    volumes:
      - data:/data
  host:
    image: %s
    command: *idle
    network_mode: host
    labels:
      pulse.integration.issue1564: %q
    volumes:
      - data:/data
  custom:
    image: %s
    command: *idle
    hostname: explicit-custom-host
    depends_on:
      owner:
        condition: service_started
    labels:
      pulse.integration.issue1564: %q
    volumes:
      - data:/data
    networks:
      primary:
        aliases:
          - application
        gw_priority: 100
      secondary:
        aliases:
          - metrics
        gw_priority: 10
volumes:
  data:
networks:
  primary:
  secondary:
`, idle, ref, suffix, ref, suffix, ref, suffix, ref, externalOwner.ID, suffix, ref, suffix, ref, suffix)
	if err := os.WriteFile(composeFile, []byte(composeYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	runCompose := func(args ...string) ([]byte, error) {
		commandArgs := append([]string{"compose", "-f", composeFile, "-p", project}, args...)
		command := exec.CommandContext(ctx, "docker", commandArgs...)
		return command.CombinedOutput()
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		command := exec.CommandContext(cleanupCtx, "docker", "compose", "-f", composeFile, "-p", project, "down", "--volumes", "--remove-orphans")
		if out, err := command.CombinedOutput(); err != nil {
			t.Errorf("compose cleanup: %v\n%s", err, out)
		}
	})
	if output, err := runCompose("up", "-d", "--pull", "never"); err != nil {
		t.Fatalf("docker compose up: %v\n%s", err, output)
	}

	moduleClient, err := newMobyDockerClient(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Fatal(err)
	}
	agent := &Agent{docker: moduleClient, runtime: RuntimeDocker, logger: zerolog.Nop()}
	t.Cleanup(func() { _ = agent.Close() })

	serviceID := func(t *testing.T, service string) string {
		t.Helper()
		output, psErr := runCompose("ps", "-q", service)
		if psErr != nil {
			t.Fatalf("docker compose ps %s: %v\n%s", service, psErr, output)
		}
		id := strings.TrimSpace(string(output))
		if id == "" {
			t.Fatalf("docker compose service %s has no container", service)
		}
		return id
	}
	ownerID := serviceID(t, "owner")

	t.Run("provider refusal", func(t *testing.T) {
		err := agent.TypedContainerUpdatePreflight(ctx, "docker", ownerID, oldID)
		if agentexec.ActionPreflightReasonCode(err, "") != agentexec.ActionRefusalDockerNetworkShared || !strings.Contains(err.Error(), "service_shared") {
			t.Fatalf("expected network owner refusal, got %v", err)
		}
	})
	// Create all standalone targets before the first pull advances the tag.
	standalone := func(t *testing.T, name, tag string, options ...string) string {
		t.Helper()
		args := []string{"run", "--pull", "never", "-d", "--name", project + "-" + name, "--label", testLabel, "--env", "PULSE_MARKER=" + suffix}
		args = append(args, options...)
		return docker(t, append(args, tag, "sh", "-c", idle)...)
	}
	missing := address + "/" + project + ":absent"
	docker(t, "tag", oldID, missing)
	cleanup("image", "rm", missing)
	denied := standalone(t, "missing", missing)
	bad := standalone(t, "rollback", ref, "--health-cmd", "busybox | head -1 | grep -q 1.35", "--health-interval", "1s", "--health-retries", "1")
	plain := standalone(t, "standalone", ref)
	race := standalone(t, "race", ref)
	stopped := docker(t, "create", "--name", project+"-stopped", "--label", testLabel, ref, "sleep", "300")
	t.Run("stale image review", func(t *testing.T) {
		err := agent.TypedContainerUpdatePreflight(ctx, "docker", plain, newID)
		if agentexec.ActionPreflightReasonCode(err, "") != agentexec.ActionRefusalTargetPreconditionFailed {
			t.Fatalf("stale image review was not refused: %v", err)
		}
	})
	t.Run("missing manifest leaves original running", func(t *testing.T) {
		before := docker(t, "inspect", "-f", "{{.State.StartedAt}}", denied)
		result, err := agent.TypedContainerUpdate(ctx, "docker", denied, oldID, nil)
		if err != nil || result.Success || result.BackupCreated || result.ReasonCode != agentexec.ActionRefusalImagePullFailed ||
			docker(t, "inspect", "-f", "{{.State.Running}} {{.State.StartedAt}}", denied) != "true "+before {
			t.Fatalf("pull failure: %+v, %v", result, err)
		}
	})
	t.Run("client joins after review", func(t *testing.T) {
		before := docker(t, "inspect", "-f", "{{.State.StartedAt}}", race)
		result, err := agent.TypedContainerUpdate(ctx, "docker", race, oldID, func(step string) {
			if strings.HasPrefix(step, "Pulling image ") {
				standalone(t, "joined", ref, "--network", "container:"+race)
			}
		})
		if err != nil || result.Success || result.BackupCreated || result.ReasonCode != agentexec.ActionRefusalDockerNetworkShared ||
			docker(t, "inspect", "-f", "{{.State.Running}} {{.State.StartedAt}}", race) != "true "+before {
			t.Fatalf("late network client: %+v, %v", result, err)
		}
	})
	t.Run("unhealthy replacement restores original", func(t *testing.T) {
		deadline := time.Now().Add(15 * time.Second)
		for docker(t, "inspect", "-f", "{{.State.Health.Status}}", bad) == "starting" && time.Now().Before(deadline) {
			time.Sleep(250 * time.Millisecond)
		}
		if docker(t, "inspect", "-f", "{{.State.Health.Status}}", bad) != "healthy" {
			t.Fatal("rollback fixture is not healthy before update")
		}
		result, err := agent.TypedContainerUpdate(ctx, "docker", bad, oldID, nil)
		if err != nil || result.Success || !result.RollbackAttempted || !result.RolledBack || !strings.Contains(result.Error, "unhealthy") ||
			docker(t, "inspect", "-f", "{{.Id}} {{.Image}} {{.State.Running}}", project+"-rollback") != bad+" "+oldID+" true" {
			t.Fatalf("rollback: %+v, %v", result, err)
		}
		if _, err := rawClient.ContainerInspect(ctx, result.NewContainerID, client.ContainerInspectOptions{}); err == nil {
			t.Fatal("unhealthy replacement survived rollback")
		}
	})
	t.Run("standalone", func(t *testing.T) {
		result, err := agent.TypedContainerUpdate(ctx, "docker", plain, oldID, nil)
		if err != nil || !result.Success || result.NewImageDigest != newID || result.OldContainerID != plain || result.NewContainerID == plain ||
			docker(t, "exec", project+"-standalone", "printenv", "PULSE_MARKER") != suffix ||
			docker(t, "inspect", "-f", "{{.Config.Image}}", result.NewContainerID) != ref {
			t.Fatalf("standalone: %+v, %v", result, err)
		}
	})
	t.Run("stopped container stays stopped", func(t *testing.T) {
		result, err := agent.TypedContainerUpdate(ctx, "docker", stopped, oldID, nil)
		if err != nil || !result.Success || result.NewImageDigest != newID ||
			docker(t, "inspect", "-f", "{{.State.Status}}", result.NewContainerID) != "created" {
			t.Fatalf("stopped replacement: %+v, %v", result, err)
		}
	})
	t.Run("registered Compose service", func(t *testing.T) {
		// Give the existing source deployment proof two HTTP responses
		// without depending on a separate public application or a builder.
		repository := address + "/" + project + "-web"
		for _, version := range []string{"before", "after"} {
			tag := repository + ":" + version
			seed := docker(t, "create", "--label", testLabel, oldID, "sh", "-c",
				"mkdir -p /www && echo "+version+" > /www/health && exec httpd -f -p 8080 -h /www")
			docker(t, "commit", seed, tag)
			docker(t, "rm", seed)
			cleanup("image", "rm", tag)
			docker(t, "push", tag)
		}
		pushed := docker(t, "image", "inspect", "-f", "{{index .RepoDigests 0}}", repository+":after")
		digest, ok := strings.CutPrefix(pushed, repository+"@")
		if !ok {
			t.Fatalf("missing reviewed image digest in %q", pushed)
		}
		verifyReviewedComposeServiceUpdate(t, repository+":before", digest)
	})
	docker(t, "exec", serviceID(t, "bridge"), "sh", "-c", "echo "+suffix+" > /data/marker")

	for _, tc := range []struct {
		service        string
		wantMode       string
		wantHostname   string
		wantNetworks   []string
		wantDependency bool
	}{
		{service: "bridge", wantMode: "bridge", wantNetworks: []string{"bridge"}},
		{service: "service_shared", wantMode: "container:" + ownerID, wantHostname: ownerID[:12], wantDependency: true},
		{service: "container_shared", wantMode: "container:" + externalOwner.ID, wantHostname: externalOwner.ID[:12]},
		{service: "host", wantMode: "host"},
		{
			service: "custom", wantMode: project + "_primary", wantHostname: "explicit-custom-host",
			wantNetworks: []string{project + "_primary", project + "_secondary"}, wantDependency: true,
		},
	} {
		t.Run(tc.service, func(t *testing.T) {
			oldID := serviceID(t, tc.service)
			beforeResult, inspectErr := rawClient.ContainerInspect(ctx, oldID, client.ContainerInspectOptions{})
			if inspectErr != nil {
				t.Fatal(inspectErr)
			}
			before := beforeResult.Container

			var progress []string
			result, updateErr := agent.TypedContainerUpdate(ctx, "docker", oldID, before.Image, func(step string) {
				progress = append(progress, step)
			})
			if updateErr != nil || !result.Success || result.NewImageDigest != newID {
				t.Fatalf("update failed: %+v (progress=%v, err=%v)", result, progress, updateErr)
			}
			if result.NewContainerID == "" || result.NewContainerID == oldID || !result.BackupCreated {
				t.Fatalf("update did not recreate with a backup: %+v", result)
			}

			afterResult, inspectErr := rawClient.ContainerInspect(ctx, result.NewContainerID, client.ContainerInspectOptions{})
			if inspectErr != nil {
				t.Fatal(inspectErr)
			}
			after := afterResult.Container
			if after.State == nil || !after.State.Running {
				t.Fatalf("replacement is not running: %#v", after.State)
			}
			if after.HostConfig == nil || string(after.HostConfig.NetworkMode) != tc.wantMode {
				t.Fatalf("network mode = %#v, want %q", after.HostConfig, tc.wantMode)
			}
			if after.Config == nil || after.Config.Labels["pulse.integration.issue1564"] != suffix ||
				after.Config.Labels["com.docker.compose.project"] != project ||
				after.Config.Labels["com.docker.compose.service"] != tc.service {
				t.Fatalf("Compose and integration labels were not preserved: %#v", after.Config)
			}
			if tc.wantDependency && after.Config.Labels["com.docker.compose.depends_on"] == "" {
				t.Fatalf("Compose dependency metadata was not preserved: %#v", after.Config.Labels)
			}
			if !hasMountTarget(after.Mounts, "/data") || docker(t, "exec", result.NewContainerID, "cat", "/data/marker") != suffix {
				t.Fatalf("named volume mount was not preserved: %#v", after.Mounts)
			}
			if tc.wantHostname != "" && after.Config.Hostname != tc.wantHostname {
				t.Fatalf("hostname = %q, want %q", after.Config.Hostname, tc.wantHostname)
			}
			if tc.service == "bridge" {
				if before.Config == nil || before.Config.Hostname != oldID[:12] {
					t.Fatalf("bridge fixture did not start with a generated hostname: %#v", before.Config)
				}
				if after.Config.Hostname != result.NewContainerID[:12] || after.Config.Hostname == before.Config.Hostname {
					t.Fatalf("generated hostname was not regenerated: before=%q after=%q", before.Config.Hostname, after.Config.Hostname)
				}
			}
			for _, networkName := range tc.wantNetworks {
				if after.NetworkSettings == nil || after.NetworkSettings.Networks[networkName] == nil {
					t.Fatalf("network %q was not restored: %#v", networkName, after.NetworkSettings)
				}
			}
			if tc.service == "custom" {
				if !containsString(after.NetworkSettings.Networks[project+"_primary"].Aliases, "application") ||
					!containsString(after.NetworkSettings.Networks[project+"_secondary"].Aliases, "metrics") {
					t.Fatalf("custom network aliases were not preserved: %#v", after.NetworkSettings.Networks)
				}
			}
		})
	}

	t.Run("unchanged image", func(t *testing.T) {
		current := docker(t, "inspect", "-f", "{{.Id}}", project+"-bridge-1")
		beforeResult, inspectErr := rawClient.ContainerInspect(ctx, current, client.ContainerInspectOptions{})
		if inspectErr != nil {
			t.Fatal(inspectErr)
		}
		result := agent.updateContainerWithProgress(ctx, current, nil)
		if result.Success || result.ReasonCode != "image_unchanged" || result.BackupCreated {
			t.Fatalf("second update of an up-to-date container = %+v, want an image_unchanged refusal", result)
		}
		stillResult, inspectErr := rawClient.ContainerInspect(ctx, current, client.ContainerInspectOptions{})
		if inspectErr != nil {
			t.Fatal(inspectErr)
		}
		before, still := beforeResult.Container, stillResult.Container
		if still.State == nil || !still.State.Running || before.State == nil || still.State.StartedAt != before.State.StartedAt {
			t.Fatalf("refused update restarted the container: before=%#v after=%#v", before.State, still.State)
		}
	})
}

func updateIntegrationSuffix(t *testing.T) string {
	t.Helper()
	var value [4]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(value[:])
}

func hasMountTarget(mounts []containertypes.MountPoint, target string) bool {
	for _, item := range mounts {
		if item.Destination == target {
			return true
		}
	}
	return false
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
