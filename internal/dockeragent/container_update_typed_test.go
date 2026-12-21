package dockeragent

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

func TestTypedContainerUpdatePreflightRefusesRuntimeAndDigestDrift(t *testing.T) {
	t.Parallel()
	t.Run("runtime mismatch", func(t *testing.T) {
		inspectCalled := false
		agent := &Agent{
			runtime: RuntimeDocker,
			docker: &fakeDockerClient{
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					inspectCalled = true
					return baseInspect(), nil
				},
			},
		}
		if _, err := agent.TypedContainerUpdate(context.Background(), "podman", "container-id", "", nil); err == nil ||
			!strings.Contains(err.Error(), "runtime mismatch") {
			t.Fatalf("runtime mismatch error = %v", err)
		}
		if inspectCalled {
			t.Fatal("runtime mismatch reached the daemon")
		}
	})

	t.Run("digest drift", func(t *testing.T) {
		pullCalled := false
		agent := &Agent{
			runtime: RuntimeDocker,
			docker: &fakeDockerClient{
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					return baseInspect(), nil
				},
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					pullCalled = true
					return io.NopCloser(strings.NewReader("{}")), nil
				},
			},
		}
		if _, err := agent.TypedContainerUpdate(context.Background(), "docker", "container-id", "sha256:planned", nil); err == nil ||
			!strings.Contains(err.Error(), "digest no longer matches") {
			t.Fatalf("digest drift error = %v", err)
		}
		if pullCalled {
			t.Fatal("digest drift crossed the mutation preflight")
		}
	})
}

func TestTypedContainerUpdateDelegatesToProductionRecreatePath(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})

	cleanupDone := make(chan struct{})
	agent := &Agent{
		runtime: RuntimeDocker,
		docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
				inspect := baseInspect()
				if strings.Contains(id, backupContainerMarker) {
					return testUpdateBackup(id), nil
				}
				if id == "replacement-id" {
					inspect.Image = "sha256:new"
				}
				return inspect, nil
			},
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("{}")), nil
			},
			imageInspectWithRawFn: func(context.Context, string) (image.InspectResponse, []byte, error) {
				return image.InspectResponse{
					ID: "sha256:new", RepoDigests: []string{"docker.io/library/nginx@sha256:registry-old"},
				}, nil, nil
			},
			containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
				return nil
			},
			containerRenameFn: func(context.Context, string, string) error {
				return nil
			},
			containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
				return containertypes.CreateResponse{ID: "replacement-id"}, nil
			},
			containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
				return nil
			},
			containerRemoveFn: func(context.Context, string, dockerContainerRemoveOptions) error {
				close(cleanupDone)
				return nil
			},
		},
		logger:     zerolog.Nop(),
		newTimerFn: immediateTimer,
	}

	var progress []string
	outcome, err := agent.TypedContainerUpdate(
		context.Background(),
		"docker",
		"container-id",
		"sha256:registry-old",
		func(step string) { progress = append(progress, step) },
	)
	if err != nil {
		t.Fatal(err)
	}
	if !outcome.Success || outcome.OldContainerID != "container1" ||
		outcome.NewContainerID != "replacement-id" || !outcome.BackupCreated ||
		outcome.NewImageDigest != "sha256:new" {
		t.Fatalf("typed outcome = %+v", outcome)
	}
	if !containsStringFragment(progress, "Pulling image") ||
		!containsStringFragment(progress, "Creating new container") ||
		!containsStringFragment(progress, "Verifying container stability") {
		t.Fatalf("typed production-path progress = %v", progress)
	}
	<-cleanupDone
}

func TestTypedContainerUpdatePreflightAcceptsAnyLocalRepoDigest(t *testing.T) {
	t.Parallel()
	agent := &Agent{
		runtime: RuntimeDocker,
		docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
				return baseInspect(), nil
			},
			imageInspectWithRawFn: func(context.Context, string) (image.InspectResponse, []byte, error) {
				return image.InspectResponse{
					RepoDigests: []string{
						"docker.io/library/nginx@sha256:registry-old",
						"docker.io/library/nginx@sha256:registry-new",
					},
				}, nil, nil
			},
		},
		logger: zerolog.Nop(),
	}

	// The planned digest is the second local RepoDigest; the preflight must
	// still admit the update rather than refuse on a first-entry mismatch.
	if err := agent.TypedContainerUpdatePreflight(context.Background(), string(RuntimeDocker), "container-id", "sha256:registry-new"); err != nil {
		t.Fatalf("preflight refused a planned digest that matches a local RepoDigest: %v", err)
	}
}

func TestTypedContainerUpdatePreflightRefusesSharedNetworkDependents(t *testing.T) {
	t.Parallel()
	pullCalled := false
	gluetunID := "fb4696d367bb97cd7911dbd1f935fb5fc53919781f571a0e921df8af538bfbc8"
	agent := &Agent{
		runtime: RuntimeDocker,
		docker: &fakeDockerClient{
			containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
				inspect := baseInspect()
				inspect.ID = gluetunID
				inspect.Name = "/gluetun"
				return inspect, nil
			},
			containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
				return []containertypes.Summary{
					{ID: gluetunID, Names: []string{"/gluetun"}},
					{ID: "dep-1", Names: []string{"/prowlarr"}, HostConfig: struct {
						NetworkMode string            `json:",omitempty"`
						Annotations map[string]string `json:",omitempty"`
					}{NetworkMode: "container:" + gluetunID}},
					{ID: "dep-2", Names: []string{"/qbittorrent"}, HostConfig: struct {
						NetworkMode string            `json:",omitempty"`
						Annotations map[string]string `json:",omitempty"`
					}{NetworkMode: "container:gluetun"}},
					{ID: "dep-3", Names: []string{"/byparr"}, HostConfig: struct {
						NetworkMode string            `json:",omitempty"`
						Annotations map[string]string `json:",omitempty"`
					}{NetworkMode: "container:" + gluetunID[:12]}},
				}, nil
			},
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				pullCalled = true
				return io.NopCloser(strings.NewReader("{}")), nil
			},
		},
		logger: zerolog.Nop(),
	}

	err := agent.TypedContainerUpdatePreflight(context.Background(), string(RuntimeDocker), gluetunID, baseInspect().Image)
	if err == nil {
		t.Fatal("expected preflight refusal for container with shared-network dependents")
	}
	if code := agentexec.ActionPreflightReasonCode(err, ""); code != agentexec.ActionRefusalDockerNetworkShared {
		t.Fatalf("shared network refusal code = %q", code)
	}
	for _, want := range []string{"byparr", "prowlarr", "qbittorrent"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("preflight error %q missing dependent %q", err.Error(), want)
		}
	}
	if pullCalled {
		t.Fatal("preflight refusal must not pull an image")
	}
}
