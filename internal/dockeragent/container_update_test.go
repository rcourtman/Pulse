package dockeragent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	dockerspec "github.com/moby/docker-image-spec/specs-go/v1"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
)

func updateTestImage(_ context.Context, ref string) (image.InspectResponse, []byte, error) {
	if ref == baseInspect().Image {
		return image.InspectResponse{ID: ref}, nil, nil
	}
	return image.InspectResponse{ID: "sha256:new0000000000"}, nil, nil
}

func testUpdateBackup(name string) containertypes.InspectResponse {
	backup := baseInspect()
	backup.Name = "/" + name
	backup.State.Running = false
	return backup
}

func baseInspect() containertypes.InspectResponse {
	state := &containertypes.State{Running: true}
	hostConfig := &containertypes.HostConfig{}

	return containertypes.InspectResponse{
		ID:         "container1",
		Name:       "/app",
		Image:      "sha256:old0000000000",
		State:      state,
		HostConfig: hostConfig,
		Config: &containertypes.Config{
			Image: "nginx:latest",
		},
		NetworkSettings: &containertypes.NetworkSettings{
			Networks: map[string]*network.EndpointSettings{
				"net1": {Aliases: []string{"app"}},
			},
		},
	}
}

func TestUpdateContainer_Errors(t *testing.T) {
	t.Parallel()
	logger := zerolog.Nop()

	t.Run("inspect error", func(t *testing.T) {
		agent := &Agent{
			docker: &fakeDockerClient{
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					return containertypes.InspectResponse{}, errors.New("inspect failed")
				},
			},
			logger: logger,
		}

		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if result.Error == "" {
			t.Fatal("expected error for inspect failure")
		}
	})

	t.Run("pull error", func(t *testing.T) {
		agent := &Agent{
			docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					return baseInspect(), nil
				},
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return nil, errors.New("pull failed")
				},
			},
			logger: logger,
		}

		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if result.Error == "" {
			t.Fatal("expected error for pull failure")
		}
	})

	t.Run("stop error", func(t *testing.T) {
		agent := &Agent{
			docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					return baseInspect(), nil
				},
				imageInspectWithRawFn: updateTestImage,
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("{}")), nil
				},
				containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
					return errors.New("stop failed")
				},
			},
			logger: logger,
		}

		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if result.Error == "" {
			t.Fatal("expected error for stop failure")
		}
	})

	t.Run("rename error", func(t *testing.T) {
		startCalled := false
		agent := &Agent{
			docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					return baseInspect(), nil
				},
				imageInspectWithRawFn: updateTestImage,
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("{}")), nil
				},
				containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
					return nil
				},
				containerRenameFn: func(context.Context, string, string) error {
					return errors.New("rename failed")
				},
				containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
					startCalled = true
					return nil
				},
			},
			logger: logger,
		}

		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if result.Error == "" {
			t.Fatal("expected error for rename failure")
		}
		if !startCalled {
			t.Fatal("expected original container to be restarted")
		}
	})

	t.Run("create error", func(t *testing.T) {
		renameCalled := false
		startCalled := false
		agent := &Agent{
			docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					return baseInspect(), nil
				},
				imageInspectWithRawFn: updateTestImage,
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("{}")), nil
				},
				containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
					return nil
				},
				containerRenameFn: func(context.Context, string, string) error {
					renameCalled = true
					return nil
				},
				containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
					return containertypes.CreateResponse{}, errors.New("create failed")
				},
				containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
					startCalled = true
					return nil
				},
			},
			logger: logger,
		}

		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if result.Error == "" {
			t.Fatal("expected error for create failure")
		}
		if !renameCalled || !startCalled {
			t.Fatal("expected rollback to rename and restart")
		}
	})

	t.Run("start error", func(t *testing.T) {
		removed := false
		renamed := false
		restarted := false
		agent := &Agent{
			docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
					inspect := baseInspect()
					if id == "new123" {
						inspect.Image = "sha256:new0000000000"
					}
					return inspect, nil
				},
				imageInspectWithRawFn: updateTestImage,
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("{}")), nil
				},
				containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
					return nil
				},
				containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
					return containertypes.CreateResponse{ID: "new123"}, nil
				},
				containerStartFn: func(_ context.Context, id string, _ dockerContainerStartOptions) error {
					if id == "new123" {
						return errors.New("start failed")
					}
					restarted = true
					return nil
				},
				containerRemoveFn: func(context.Context, string, dockerContainerRemoveOptions) error {
					removed = true
					return nil
				},
				containerRenameFn: func(context.Context, string, string) error {
					renamed = true
					return nil
				},
			},
			logger: logger,
		}

		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if result.Error == "" {
			t.Fatal("expected error for start failure")
		}
		if !removed || !renamed || !restarted {
			t.Fatal("expected rollback cleanup")
		}
	})
}

func TestUpdateContainer_Success(t *testing.T) {
	logger := zerolog.Nop()
	swap(t, &sleepFn, func(time.Duration) {})
	swap(t, &nowFn, func() time.Time {
		return time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	})

	var (
		mu           sync.Mutex
		cleanupCalls int
		cleanupErr   error
		cleanupCh    = make(chan struct{})
	)

	agent := &Agent{
		docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
				if strings.Contains(id, backupContainerMarker) {
					return testUpdateBackup(id), nil
				}
				if id == "new123" {
					inspect := baseInspect()
					inspect.Image = "sha256:new0000000000"
					return inspect, nil
				}
				return baseInspect(), nil
			},
			imageInspectWithRawFn: updateTestImage,
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("{}")), nil
			},
			containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
				return nil
			},
			containerRenameFn: func(context.Context, string, string) error {
				return nil
			},
			containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
				return containertypes.CreateResponse{ID: "new123"}, nil
			},
			containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
				return nil
			},
			containerRemoveFn: func(_ context.Context, id string, opts dockerContainerRemoveOptions) error {
				if id != "container1" || opts.Force || opts.RemoveVolumes {
					t.Errorf("unsafe backup removal %q %+v", id, opts)
				}
				mu.Lock()
				cleanupCalls++
				err := cleanupErr
				mu.Unlock()
				close(cleanupCh)
				return err
			},
		},
		logger:     logger,
		newTimerFn: immediateTimer,
	}

	result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
	if !result.Success {
		t.Fatalf("expected success, got error %q", result.Error)
	}
	if !result.BackupCreated || result.BackupContainer == "" {
		t.Fatalf("expected backup to be created")
	}
	if result.NewImageDigest == "" {
		t.Fatalf("expected new image digest")
	}

	<-cleanupCh

	mu.Lock()
	if cleanupCalls != 1 {
		t.Fatalf("expected cleanup to be called once, got %d", cleanupCalls)
	}
	mu.Unlock()
}

func TestUpdateContainer_StoppedContainerPreservesStoppedState(t *testing.T) {
	logger := zerolog.Nop()
	swap(t, &sleepFn, func(time.Duration) {})
	swap(t, &nowFn, func() time.Time {
		return time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	})

	done := make(chan struct{})

	agent := &Agent{
		docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
				if strings.Contains(id, backupContainerMarker) {
					return testUpdateBackup(id), nil
				}
				if id == "new123" {
					inspect := baseInspect()
					if inspect.State != nil {
						inspect.State.Running = false
					}
					inspect.Image = "sha256:new0000000000"
					return inspect, nil
				}
				inspect := baseInspect()
				if inspect.State != nil {
					inspect.State.Running = false
				}
				return inspect, nil
			},
			imageInspectWithRawFn: updateTestImage,
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("{}")), nil
			},
			containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
				t.Fatalf("did not expect ContainerStop to be called for stopped container")
				return nil
			},
			containerRenameFn: func(context.Context, string, string) error {
				return nil
			},
			containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
				return containertypes.CreateResponse{ID: "new123"}, nil
			},
			networkConnectFn: func(context.Context, string, string, *network.EndpointSettings) error {
				return nil
			},
			containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
				t.Fatalf("did not expect ContainerStart to be called for stopped container")
				return nil
			},
			containerRemoveFn: func(context.Context, string, dockerContainerRemoveOptions) error {
				close(done)
				return nil
			},
		},
		logger:     logger,
		newTimerFn: immediateTimer,
	}

	result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
	if !result.Success {
		t.Fatalf("expected success, got error %q", result.Error)
	}
	if result.NewImageDigest == "" {
		t.Fatalf("expected new image digest")
	}

	<-done
}

func TestUpdateContainer_CleanupError(t *testing.T) {
	logger := zerolog.Nop()
	swap(t, &sleepFn, func(time.Duration) {})
	swap(t, &nowFn, func() time.Time {
		return time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	})

	cleanupErr := errors.New("cleanup failed")
	done := make(chan struct{})

	agent := &Agent{
		docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
				if strings.Contains(id, backupContainerMarker) {
					return testUpdateBackup(id), nil
				}
				if id == "new123" {
					inspect := baseInspect()
					inspect.Image = "sha256:new0000000000"
					return inspect, nil
				}
				return baseInspect(), nil
			},
			imageInspectWithRawFn: updateTestImage,
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("{}")), nil
			},
			containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
				return nil
			},
			containerRenameFn: func(context.Context, string, string) error {
				return nil
			},
			containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
				return containertypes.CreateResponse{ID: "new123"}, nil
			},
			containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
				return nil
			},
			containerRemoveFn: func(context.Context, string, dockerContainerRemoveOptions) error {
				close(done)
				return cleanupErr
			},
		},
		logger:     logger,
		newTimerFn: immediateTimer,
	}

	result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
	if !result.Success {
		t.Fatalf("expected success, got error %q", result.Error)
	}

	<-done
}

func TestHandleUpdateContainerCommand(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})
	logger := zerolog.Nop()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	agent := &Agent{
		logger: logger,
		hostID: "host1",
		httpClients: map[bool]*http.Client{
			false: server.Client(),
		},
		docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
				inspect := baseInspect()
				if id == "new123" {
					inspect.Image = "sha256:new0000000000"
				}
				return inspect, nil
			},
			imageInspectWithRawFn: updateTestImage,
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("{}")), nil
			},
			containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
				return nil
			},
			containerRenameFn: func(context.Context, string, string) error {
				return nil
			},
			containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
				return containertypes.CreateResponse{ID: "new123"}, nil
			},
			containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
				return nil
			},
		},
	}

	command := agentsdocker.Command{
		ID:   "cmd1",
		Type: agentsdocker.CommandTypeUpdateContainer,
		Payload: map[string]any{
			"containerId": "container1",
		},
	}

	if err := agent.handleUpdateContainerCommand(context.Background(), TargetConfig{URL: server.URL}, command); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	t.Run("missing container id", func(t *testing.T) {
		if err := agent.handleUpdateContainerCommand(context.Background(), TargetConfig{URL: server.URL}, agentsdocker.Command{ID: "cmd2"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("missing container id ack failure", func(t *testing.T) {
		if err := agent.handleUpdateContainerCommand(context.Background(), TargetConfig{URL: "http://example.com/\x7f"}, agentsdocker.Command{ID: "cmd2c"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("container id wrong type", func(t *testing.T) {
		cmd := agentsdocker.Command{
			ID:   "cmd2b",
			Type: agentsdocker.CommandTypeUpdateContainer,
			Payload: map[string]any{
				"containerId": 123,
			},
		}
		if err := agent.handleUpdateContainerCommand(context.Background(), TargetConfig{URL: server.URL}, cmd); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("container id unmarshalable payload", func(t *testing.T) {
		cmd := agentsdocker.Command{
			ID:   "cmd2d",
			Type: agentsdocker.CommandTypeUpdateContainer,
			Payload: map[string]any{
				"containerId": make(chan int),
			},
		}
		if err := agent.handleUpdateContainerCommand(context.Background(), TargetConfig{URL: server.URL}, cmd); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("ack error stops early", func(t *testing.T) {
		badTarget := TargetConfig{URL: "http://example.com/\x7f"}
		agent.hostID = "host1"

		cmd := agentsdocker.Command{
			ID:   "cmd3",
			Type: agentsdocker.CommandTypeUpdateContainer,
			Payload: map[string]any{
				"containerId": "container1",
			},
		}

		if err := agent.handleUpdateContainerCommand(context.Background(), badTarget, cmd); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("update failure sends failed ack", func(t *testing.T) {
		var ack agentsdocker.CommandAck
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &ack)
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		agent := &Agent{
			logger: zerolog.Nop(),
			hostID: "host1",
			httpClients: map[bool]*http.Client{
				false: server.Client(),
			},
			docker: &fakeDockerClient{
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					return containertypes.InspectResponse{}, errors.New("inspect failed")
				},
			},
		}

		cmd := agentsdocker.Command{
			ID:   "cmd4",
			Type: agentsdocker.CommandTypeUpdateContainer,
			Payload: map[string]any{
				"containerId": "container1",
			},
		}

		if err := agent.handleUpdateContainerCommand(context.Background(), TargetConfig{URL: server.URL, Token: "token"}, cmd); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ack.Status != agentsdocker.CommandStatusFailed {
			t.Fatalf("expected failed status, got %q", ack.Status)
		}
	})

	t.Run("completion ack error", func(t *testing.T) {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls == 2 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		agent := &Agent{
			logger: zerolog.Nop(),
			hostID: "host1",
			httpClients: map[bool]*http.Client{
				false: server.Client(),
			},
			docker: &fakeDockerClient{
				containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
					inspect := baseInspect()
					if id == "new123" {
						inspect.Image = "sha256:new0000000000"
					}
					return inspect, nil
				},
				imageInspectWithRawFn: updateTestImage,
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("{}")), nil
				},
				containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
					return nil
				},
				containerRenameFn: func(context.Context, string, string) error {
					return nil
				},
				containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
					return containertypes.CreateResponse{ID: "new123"}, nil
				},
				containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
					return nil
				},
			},
		}

		cmd := agentsdocker.Command{
			ID:   "cmd5",
			Type: agentsdocker.CommandTypeUpdateContainer,
			Payload: map[string]any{
				"containerId": "container1",
			},
		}

		if err := agent.handleUpdateContainerCommand(context.Background(), TargetConfig{URL: server.URL, Token: "token"}, cmd); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestUpdateContainer_SharedNamespaceCreateConfig(t *testing.T) {
	logger := zerolog.Nop()
	swap(t, &sleepFn, func(time.Duration) {})
	swap(t, &nowFn, func() time.Time {
		return time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	})

	newInspect := func(networkMode string) containertypes.InspectResponse {
		inspect := baseInspect()
		inspect.HostConfig.NetworkMode = containertypes.NetworkMode(networkMode)
		inspect.Config.Hostname = "nstest"
		inspect.Config.Domainname = "lan"
		inspect.Config.ExposedPorts = network.PortSet{network.MustParsePort("8080/tcp"): {}}
		inspect.HostConfig.PortBindings = network.PortMap{network.MustParsePort("8080/tcp"): {{HostPort: "8080"}}}
		inspect.HostConfig.PublishAllPorts = true
		inspect.HostConfig.Links = []string{"db:db"}
		inspect.HostConfig.DNS = []netip.Addr{netip.MustParseAddr("192.168.1.53")}
		inspect.HostConfig.DNSOptions = []string{"ndots:1"}
		inspect.HostConfig.DNSSearch = []string{"lan"}
		inspect.HostConfig.ExtraHosts = []string{"gw:192.168.1.1"}
		return inspect
	}

	runUpdate := func(t *testing.T, networkMode string) (*containertypes.Config, *containertypes.HostConfig) {
		t.Helper()

		var (
			mu               sync.Mutex
			createdConfig    *containertypes.Config
			createdHost      *containertypes.HostConfig
			cleanupCh        = make(chan struct{})
			cleanupCloseOnce sync.Once
		)

		agent := &Agent{
			docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
					if strings.Contains(id, backupContainerMarker) {
						return testUpdateBackup(id), nil
					}
					inspect := newInspect(networkMode)
					if id == "new123" {
						inspect.Image = "sha256:new0000000000"
					}
					return inspect, nil
				},
				imageInspectWithRawFn: updateTestImage,
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("{}")), nil
				},
				containerStopFn: func(context.Context, string, dockerContainerStopOptions) error {
					return nil
				},
				containerRenameFn: func(context.Context, string, string) error {
					return nil
				},
				containerCreateFn: func(_ context.Context, config *containertypes.Config, hostConfig *containertypes.HostConfig, _ *network.NetworkingConfig, _ *v1.Platform, _ string) (containertypes.CreateResponse, error) {
					mu.Lock()
					createdConfig = config
					createdHost = hostConfig
					mu.Unlock()
					return containertypes.CreateResponse{ID: "new123"}, nil
				},
				networkConnectFn: func(context.Context, string, string, *network.EndpointSettings) error {
					return nil
				},
				containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
					return nil
				},
				containerRemoveFn: func(context.Context, string, dockerContainerRemoveOptions) error {
					cleanupCloseOnce.Do(func() { close(cleanupCh) })
					return nil
				},
			},
			logger:     logger,
			newTimerFn: immediateTimer,
		}

		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if !result.Success {
			t.Fatalf("expected success, got error %q", result.Error)
		}
		<-cleanupCh

		mu.Lock()
		defer mu.Unlock()
		if createdConfig == nil || createdHost == nil {
			t.Fatal("expected ContainerCreate to be called")
		}
		return createdConfig, createdHost
	}

	t.Run("container network mode strips namespace-owned settings", func(t *testing.T) {
		config, hostConfig := runUpdate(t, "container:owner123")

		if config.Hostname != "" || config.Domainname != "" {
			t.Fatalf("expected hostname/domainname cleared, got %q/%q", config.Hostname, config.Domainname)
		}
		if len(config.ExposedPorts) != 0 {
			t.Fatalf("expected exposed ports cleared, got %v", config.ExposedPorts)
		}
		if len(hostConfig.PortBindings) != 0 || hostConfig.PublishAllPorts {
			t.Fatalf("expected port bindings cleared, got %v publishAll=%v", hostConfig.PortBindings, hostConfig.PublishAllPorts)
		}
		if len(hostConfig.Links) != 0 || len(hostConfig.DNS) != 0 || len(hostConfig.DNSOptions) != 0 || len(hostConfig.DNSSearch) != 0 || len(hostConfig.ExtraHosts) != 0 {
			t.Fatal("expected links/dns/extra hosts cleared")
		}
		if got := string(hostConfig.NetworkMode); got != "container:owner123" {
			t.Fatalf("expected network mode preserved, got %q", got)
		}
	})

	t.Run("host network mode strips hostname only", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Docker does not support host network mode on Windows")
		}
		config, hostConfig := runUpdate(t, "host")

		if config.Hostname != "" || config.Domainname != "" {
			t.Fatalf("expected hostname/domainname cleared, got %q/%q", config.Hostname, config.Domainname)
		}
		if len(config.ExposedPorts) != 1 || len(hostConfig.PortBindings) != 1 || !hostConfig.PublishAllPorts {
			t.Fatal("expected port settings preserved for host network mode")
		}
		if len(hostConfig.DNS) != 1 || len(hostConfig.ExtraHosts) != 1 {
			t.Fatal("expected dns/extra hosts preserved for host network mode")
		}
	})

	t.Run("bridge network mode left untouched", func(t *testing.T) {
		config, hostConfig := runUpdate(t, "bridge")

		if config.Hostname != "nstest" || config.Domainname != "lan" {
			t.Fatalf("expected hostname/domainname preserved, got %q/%q", config.Hostname, config.Domainname)
		}
		if len(config.ExposedPorts) != 1 || len(hostConfig.PortBindings) != 1 {
			t.Fatal("expected port settings preserved for bridge network mode")
		}
	})
}

// TestDecodeUpdateContainerPayloadUsesReceiverMarshaller pins the update-command
// decode path to the receiver's own JSON seam. decodeUpdateContainerPayload was
// a package function reading a package-level jsonMarshalFn; a test swapping that
// global raced with async goroutines leaked from earlier tests. It is now an
// Agent method reading a per-Agent field injected at construction, so a failure
// injected into one Agent can never be observed by another.
func TestDecodeUpdateContainerPayloadUsesReceiverMarshaller(t *testing.T) {
	t.Parallel()
	t.Run("injected marshaller fails only its own Agent", func(t *testing.T) {
		marshalErr := errors.New("injected update marshal failure")
		failing := &Agent{
			jsonMarshalFn: func(any) ([]byte, error) {
				return nil, marshalErr
			},
		}

		if _, err := failing.decodeUpdateContainerPayload(map[string]any{"containerId": "abc"}); err == nil {
			t.Fatal("expected the injected marshaller to fail the decode")
		} else if !errors.Is(err, marshalErr) {
			t.Fatalf("decode error %v does not wrap the injected failure; the decode is not using a.jsonMarshal", err)
		} else if !strings.Contains(err.Error(), "marshal update command payload") {
			t.Fatalf("decode error %v lost its marshal context", err)
		}

		plain := &Agent{}
		decoded, err := plain.decodeUpdateContainerPayload(map[string]any{"containerId": "abc"})
		if err != nil {
			t.Fatalf("sibling Agent must not observe the injected marshaller: %v", err)
		}
		if decoded.ContainerID != "abc" {
			t.Fatalf("sibling Agent decoded %q, want %q", decoded.ContainerID, "abc")
		}
	})

	t.Run("concurrent Agents keep their own marshaller", func(t *testing.T) {
		marshalErr := errors.New("injected update marshal failure")
		failing := &Agent{
			jsonMarshalFn: func(any) ([]byte, error) {
				return nil, marshalErr
			},
		}
		plain := &Agent{}

		var wg sync.WaitGroup
		problems := make(chan string, 64)

		for range 16 {
			wg.Add(2)

			go func() {
				defer wg.Done()
				if _, err := failing.decodeUpdateContainerPayload(map[string]any{"containerId": "abc"}); !errors.Is(err, marshalErr) {
					problems <- "injected Agent lost its marshaller"
				}
			}()

			go func() {
				defer wg.Done()
				decoded, err := plain.decodeUpdateContainerPayload(map[string]any{"containerId": "abc"})
				if err != nil || decoded.ContainerID != "abc" {
					problems <- "sibling Agent observed the injected marshaller"
				}
			}()
		}

		wg.Wait()
		close(problems)
		for problem := range problems {
			t.Error(problem)
		}
	})

	t.Run("decodeUpdateContainerPayload is an Agent method", func(t *testing.T) {
		// A compile-time pin: if the decode is ever hoisted back to a package
		// function reading a package global, this assignment stops building.
		var decode func(*Agent, map[string]any) (updateContainerCommandPayload, error) = (*Agent).decodeUpdateContainerPayload

		decoded, err := decode(&Agent{}, map[string]any{"containerId": " abc "})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if decoded.ContainerID != "abc" {
			t.Fatalf("decoded %q, want %q", decoded.ContainerID, "abc")
		}
	})
}

func TestUpdateContainer_WaitsForReplacementHealthToSettle(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})
	maxPolls := int(dockerUpdateHealthSettleCap / dockerUpdateHealthPollInterval)

	for _, tc := range []struct {
		name               string
		sequence           []string // replacement health per inspect; the last value repeats
		after              string   // once the sequence is exhausted: "exited", "restarting" or "error"
		wantOK             bool
		wantPolls          int
		retainBackupOnDone bool
	}{
		{name: "starting then healthy", sequence: []string{"starting", "starting", "healthy"}, wantOK: true, wantPolls: 3},
		{name: "starting then unhealthy rolls back", sequence: []string{"starting", "unhealthy"}, wantPolls: 2},
		{name: "exits while starting rolls back", sequence: []string{"starting", "starting"}, after: "exited", wantPolls: 3},
		{name: "restarting while starting rolls back", sequence: []string{"starting"}, after: "restarting", wantPolls: 2},
		{name: "inspect failure while starting rolls back", sequence: []string{"starting"}, after: "error", wantPolls: 2},
		{name: "still starting at the cap is kept", sequence: []string{"starting"}, wantOK: true, wantPolls: maxPolls + 1, retainBackupOnDone: true},
		{name: "no health check does not wait", sequence: []string{""}, wantOK: true, wantPolls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				mu        sync.Mutex
				polls     int
				removed   []string
				cleanupCh = make(chan struct{}, 1)
			)
			created := false
			agent := &Agent{
				docker: &fakeDockerClient{
					containerListFunc: emptyContainerList,
					containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
						if strings.Contains(id, backupContainerMarker) {
							return testUpdateBackup(id), nil
						}
						if id != "new123" {
							return baseInspect(), nil
						}
						mu.Lock()
						defer mu.Unlock()
						inspect := baseInspect()
						inspect.Image = "sha256:new0000000000"
						if !created {
							created = true
							return inspect, nil
						}
						health := tc.sequence[min(polls, len(tc.sequence)-1)]
						exhausted := polls >= len(tc.sequence)
						polls++
						switch {
						case exhausted && tc.after == "error":
							return containertypes.InspectResponse{}, errors.New("daemon unavailable")
						case exhausted && tc.after == "exited":
							inspect.State = &containertypes.State{Running: false, ExitCode: 1}
						case exhausted && tc.after == "restarting":
							inspect.State = &containertypes.State{Running: true, Restarting: true, ExitCode: 1, Health: &containertypes.Health{Status: containertypes.Starting}}
						case health != "":
							inspect.State = &containertypes.State{Running: true, Health: &containertypes.Health{Status: containertypes.HealthStatus(health)}}
						}
						return inspect, nil
					},
					imageInspectWithRawFn: updateTestImage,
					imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
						return io.NopCloser(strings.NewReader("{}")), nil
					},
					containerStopFn:   func(context.Context, string, dockerContainerStopOptions) error { return nil },
					containerRenameFn: func(context.Context, string, string) error { return nil },
					containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
						return containertypes.CreateResponse{ID: "new123"}, nil
					},
					containerStartFn: func(context.Context, string, dockerContainerStartOptions) error { return nil },
					containerRemoveFn: func(_ context.Context, id string, _ dockerContainerRemoveOptions) error {
						mu.Lock()
						removed = append(removed, id)
						mu.Unlock()
						select {
						case cleanupCh <- struct{}{}:
						default:
						}
						return nil
					},
				},
				logger:     zerolog.Nop(),
				newTimerFn: immediateTimer,
			}

			result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
			if result.Success != tc.wantOK {
				t.Fatalf("success = %t (error %q), want %t", result.Success, result.Error, tc.wantOK)
			}
			if tc.wantOK && !tc.retainBackupOnDone {
				select { // the backup is removed asynchronously after re-verifying replacement health
				case <-cleanupCh:
				case <-time.After(5 * time.Second):
					t.Fatal("backup cleanup did not run")
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if tc.wantOK && !tc.retainBackupOnDone {
				if polls < tc.wantPolls {
					t.Fatalf("replacement inspected %d times, want at least %d", polls, tc.wantPolls)
				}
			} else if !tc.retainBackupOnDone && polls != tc.wantPolls {
				t.Fatalf("replacement inspected %d times, want %d", polls, tc.wantPolls)
			}
			if tc.wantOK {
				if result.RollbackAttempted {
					t.Fatal("a healthy or still-starting replacement must not be rolled back")
				}
				if tc.retainBackupOnDone && len(removed) != 0 {
					t.Fatalf("backup must be retained while replacement health is still starting, removed=%v", removed)
				}
				return
			}
			if !result.RollbackAttempted || len(removed) == 0 || removed[0] != "new123" {
				t.Fatalf("expected rollback to remove the replacement, removed=%v rollback=%t", removed, result.RollbackAttempted)
			}
		})
	}
}

func TestUpdateContainer_SettleCapEndsHungHealthInspect(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})

	var (
		mu     sync.Mutex
		polls  int
		rolled bool
	)
	agent := &Agent{
		docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(ctx context.Context, id string) (containertypes.InspectResponse, error) {
				if strings.Contains(id, backupContainerMarker) {
					return testUpdateBackup(id), nil
				}
				if id != "new123" {
					return baseInspect(), nil
				}
				mu.Lock()
				polls++
				first := polls <= 2
				mu.Unlock()
				if !first {
					<-ctx.Done() // a daemon that stops answering mid-wait
					return containertypes.InspectResponse{}, ctx.Err()
				}
				inspect := baseInspect()
				inspect.Image = "sha256:new0000000000"
				inspect.State = &containertypes.State{Running: true, Health: &containertypes.Health{Status: containertypes.Starting}}
				return inspect, nil
			},
			imageInspectWithRawFn: updateTestImage,
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("{}")), nil
			},
			containerStopFn:   func(context.Context, string, dockerContainerStopOptions) error { return nil },
			containerRenameFn: func(context.Context, string, string) error { return nil },
			containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
				return containertypes.CreateResponse{ID: "new123"}, nil
			},
			containerStartFn: func(context.Context, string, dockerContainerStartOptions) error { return nil },
			containerRemoveFn: func(_ context.Context, id string, _ dockerContainerRemoveOptions) error {
				mu.Lock()
				rolled = rolled || id == "new123"
				mu.Unlock()
				return nil
			},
		},
		logger:          zerolog.Nop(),
		newTimerFn:      immediateTimer,
		healthSettleCap: 4 * time.Second,
	}

	started := time.Now()
	result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
	if elapsed := time.Since(started); elapsed > 30*time.Second {
		t.Fatalf("hung inspect held the update for %s, want it bounded by the settle cap", elapsed)
	}
	if !result.Success || result.RollbackAttempted {
		t.Fatalf("reaching the settle cap mid-inspect must keep the replacement: success=%t rollback=%t error=%q", result.Success, result.RollbackAttempted, result.Error)
	}
	mu.Lock()
	defer mu.Unlock()
	if rolled {
		t.Fatal("the replacement was removed")
	}
}

func TestUpdateContainer_CapturesRedactedCrashLogsBeforeRollback(t *testing.T) {
	swap(t, &sleepFn, func(time.Duration) {})

	var events []string
	agent := &Agent{
		docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
				inspect := baseInspect()
				if id == "new123" {
					inspect.Image = "sha256:new0000000000"
					inspect.Config.Tty = true
					inspect.State = &containertypes.State{Running: false, ExitCode: 1}
				}
				return inspect, nil
			},
			imageInspectWithRawFn: updateTestImage,
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("{}")), nil
			},
			containerStopFn:   func(context.Context, string, dockerContainerStopOptions) error { return nil },
			containerRenameFn: func(context.Context, string, string) error { return nil },
			containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
				return containertypes.CreateResponse{ID: "new123"}, nil
			},
			containerStartFn: func(context.Context, string, dockerContainerStartOptions) error { return nil },
			containerLogTailFn: func(_ context.Context, id string, _ int) (io.ReadCloser, error) {
				events = append(events, "logs:"+id)
				return io.NopCloser(strings.NewReader("ERROR: OPENVPN_VERSION=2.6 is not valid\nAuthorization: Bearer supersecretvalue123456\n")), nil
			},
			containerRemoveFn: func(_ context.Context, id string, _ dockerContainerRemoveOptions) error {
				events = append(events, "remove:"+id)
				return nil
			},
		},
		logger: zerolog.Nop(),
	}

	result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
	if result.Success || !result.RollbackAttempted || !result.RolledBack {
		t.Fatalf("result = %+v, want failed update with successful rollback", result)
	}
	if !strings.Contains(result.Error, "OPENVPN_VERSION=2.6 is not valid") {
		t.Fatalf("crash log missing from error: %q", result.Error)
	}
	if strings.Contains(result.Error, "supersecretvalue123456") {
		t.Fatalf("secret leaked into crash error: %q", result.Error)
	}
	if len(events) < 2 || events[0] != "logs:new123" || events[1] != "remove:new123" {
		t.Fatalf("expected logs to be read before removal, got %v", events)
	}
}

func TestUpdateContainer_RollbackUsesIsolatedContextWhenParentCanceled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	var rollbackCtxActive bool
	agent := &Agent{
		docker: &fakeDockerClient{
			containerListFunc: emptyContainerList,
			containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
				return baseInspect(), nil
			},
			imageInspectWithRawFn: updateTestImage,
			imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("{}")), nil
			},
			containerStopFn: func(context.Context, string, dockerContainerStopOptions) error { return nil },
			containerRenameFn: func(callCtx context.Context, id, name string) error {
				if name == "app" {
					rollbackCtxActive = callCtx.Err() == nil
				}
				return nil
			},
			containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
				cancel()
				return containertypes.CreateResponse{}, context.Canceled
			},
			containerStartFn: func(callCtx context.Context, _ string, _ dockerContainerStartOptions) error {
				if callCtx.Err() != nil {
					return callCtx.Err()
				}
				return nil
			},
		},
		logger: zerolog.Nop(),
	}

	result := agent.updateContainerWithProgress(ctx, "container1", nil)
	if result.Success || !result.RollbackAttempted || !result.RolledBack {
		t.Fatalf("rollback failed under canceled parent context: %+v", result)
	}
	if !rollbackCtxActive {
		t.Fatal("expected rollback rename to run with an active isolated context")
	}
}

func TestUpdateContainer_RefusesUnsafeDirectReplacements(t *testing.T) {
	t.Parallel()
	t.Run("AutoRemove enabled", func(t *testing.T) {
		pullCalled := false
		agent := &Agent{
			docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					inspect := baseInspect()
					inspect.HostConfig.AutoRemove = true
					return inspect, nil
				},
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					pullCalled = true
					return io.NopCloser(strings.NewReader("{}")), nil
				},
			},
			logger: zerolog.Nop(),
		}
		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if result.Success || result.ReasonCode != agentexec.ActionRefusalDockerRemovedOnStop || !strings.Contains(result.Error, "AutoRemove") || pullCalled {
			t.Fatalf("result = %+v pullCalled=%t, want AutoRemove preflight refusal", result, pullCalled)
		}
	})

	t.Run("anonymous volume mount", func(t *testing.T) {
		pullCalled := false
		agent := &Agent{
			docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					inspect := baseInspect()
					inspect.Mounts = []containertypes.MountPoint{
						{Type: mount.TypeVolume, Name: strings.Repeat("a", 64), Destination: "/var/lib/postgresql/data"},
					}
					return inspect, nil
				},
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					pullCalled = true
					return io.NopCloser(strings.NewReader("{}")), nil
				},
			},
			logger: zerolog.Nop(),
		}
		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if result.Success || result.ReasonCode != agentexec.ActionRefusalDockerUnnamedVolume || !strings.Contains(result.Error, "/var/lib/postgresql/data") || pullCalled {
			t.Fatalf("result = %+v pullCalled=%t, want anonymous volume refusal", result, pullCalled)
		}
	})

	t.Run("explicitly bound named volume is allowed", func(t *testing.T) {
		inspect := baseInspect()
		inspect.HostConfig.Binds = []string{"pgdata:/var/lib/postgresql/data:rw"}
		inspect.Mounts = []containertypes.MountPoint{
			{Type: mount.TypeVolume, Name: "pgdata", Destination: "/var/lib/postgresql/data"},
		}
		if got := anonymousVolumeDestinations(inspect); len(got) != 0 {
			t.Fatalf("explicit named volume flagged as anonymous: %v", got)
		}
	})

	t.Run("named volume with a trailing slash is allowed", func(t *testing.T) {
		inspect := baseInspect()
		inspect.HostConfig.Binds = []string{"pgdata:/var/lib/postgresql/data/"}
		inspect.HostConfig.Mounts = []mount.Mount{{Type: mount.TypeVolume, Source: "conf", Target: "/etc/app/"}}
		inspect.Mounts = []containertypes.MountPoint{
			{Type: mount.TypeVolume, Name: "pgdata", Destination: "/var/lib/postgresql/data"},
			{Type: mount.TypeVolume, Name: "conf", Destination: "/etc/app"},
		}
		if got := anonymousVolumeDestinations(inspect); len(got) != 0 {
			t.Fatalf("named volumes flagged as anonymous: %v", got)
		}
	})

	t.Run("sibling container list failure fails closed", func(t *testing.T) {
		agent := &Agent{
			docker: &fakeDockerClient{
				containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
					return baseInspect(), nil
				},
				containerListFunc: func(context.Context, dockerContainerListOptions) ([]containertypes.Summary, error) {
					return nil, errors.New("daemon unavailable")
				},
			},
			logger: zerolog.Nop(),
		}
		result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
		if result.Success || result.ReasonCode != agentexec.ActionRefusalTargetInspectionUnavailable {
			t.Fatalf("result = %+v, want fail-closed inspection refusal", result)
		}
	})
}
func TestBuildContainerRecreatePlanStripsOldImageDefaults(t *testing.T) {
	t.Parallel()
	inspect := baseInspect()
	inspect.Config.Image = "qmcgaw/gluetun:latest"
	inspect.Config.Env = []string{
		"OPENVPN_VERSION=2.6",
		"PRIVATE_INTERNET_ACCESS_OPENVPN_ENCRYPTION_PRESET=",
		"TZ=Europe/London",
		"VPN_SERVICE_PROVIDER=custom",
	}
	inspect.Config.Labels = map[string]string{
		"org.opencontainers.image.revision": "d980da14bd57a85188f7d2ae3c031180b09673fe",
		"org.opencontainers.image.version":  "latest",
		"net.unraid.docker.managed":         "dockerman",
		"custom.label":                      "override-value",
	}
	inspect.Config.Entrypoint = []string{"/gluetun-entrypoint"}
	inspect.Config.Cmd = []string{"--default"}
	inspect.Config.WorkingDir = "/"
	inspect.Config.User = "1000:1000"
	inspect.Config.StopSignal = "SIGTERM"
	inspect.Config.Healthcheck = &containertypes.HealthConfig{
		Test:     []string{"CMD", "/gluetun-entrypoint", "healthcheck"},
		Interval: 5 * time.Second,
		Timeout:  5 * time.Second,
		Retries:  3,
	}
	portBound := network.MustParsePort("8081/tcp")
	portDefaultOnly := network.MustParsePort("8888/tcp")
	portCustom := network.MustParsePort("9999/tcp")
	inspect.Config.ExposedPorts = network.PortSet{
		portBound:       {},
		portDefaultOnly: {},
		portCustom:      {},
	}
	inspect.HostConfig.PortBindings = network.PortMap{
		portBound: {{HostPort: "8081"}},
	}
	inspect.Config.Volumes = map[string]struct{}{
		"/gluetun": {},
		"/custom":  {},
	}

	oldImage := &image.InspectResponse{
		ID: inspect.Image,
		Config: &dockerspec.DockerOCIImageConfig{
			ImageConfig: ocispec.ImageConfig{
				Env: []string{
					"OPENVPN_VERSION=2.6",
					"PRIVATE_INTERNET_ACCESS_OPENVPN_ENCRYPTION_PRESET=",
					"TZ=UTC",
				},
				Labels: map[string]string{
					"org.opencontainers.image.revision": "d980da14bd57a85188f7d2ae3c031180b09673fe",
					"org.opencontainers.image.version":  "latest",
					"custom.label":                      "image-default",
				},
				Entrypoint: []string{"/gluetun-entrypoint"},
				Cmd:        []string{"--default"},
				WorkingDir: "/",
				User:       "1000:1000",
				StopSignal: "SIGTERM",
				ExposedPorts: map[string]struct{}{
					"8081/tcp": {},
					"8888/tcp": {},
				},
				Volumes: map[string]struct{}{
					"/gluetun": {},
				},
			},
			DockerOCIImageConfigExt: dockerspec.DockerOCIImageConfigExt{
				Healthcheck: &dockerspec.HealthcheckConfig{
					Test:     []string{"CMD", "/gluetun-entrypoint", "healthcheck"},
					Interval: 5 * time.Second,
					Timeout:  5 * time.Second,
					Retries:  3,
				},
			},
		},
	}

	plan, err := buildContainerRecreatePlanWithOldImage(inspect, oldImage)
	if err != nil {
		t.Fatalf("buildContainerRecreatePlanWithOldImage failed: %v", err)
	}

	wantEnv := []string{"TZ=Europe/London", "VPN_SERVICE_PROVIDER=custom"}
	if len(plan.config.Env) != len(wantEnv) || plan.config.Env[0] != wantEnv[0] || plan.config.Env[1] != wantEnv[1] {
		t.Fatalf("Env = %v, want %v", plan.config.Env, wantEnv)
	}
	if _, exists := plan.config.Labels["org.opencontainers.image.revision"]; exists {
		t.Fatalf("old image revision label leaked into recreate config: %v", plan.config.Labels)
	}
	if plan.config.Labels["net.unraid.docker.managed"] != "dockerman" || plan.config.Labels["custom.label"] != "override-value" {
		t.Fatalf("operator labels not preserved: %v", plan.config.Labels)
	}
	if plan.config.Entrypoint != nil || plan.config.Cmd != nil || plan.config.WorkingDir != "" || plan.config.User != "" || plan.config.StopSignal != "" || plan.config.Healthcheck != nil {
		t.Fatalf("old image execution defaults were not cleared: entrypoint=%v cmd=%v workdir=%q user=%q signal=%q health=%+v",
			plan.config.Entrypoint, plan.config.Cmd, plan.config.WorkingDir, plan.config.User, plan.config.StopSignal, plan.config.Healthcheck)
	}
	if _, exists := plan.config.ExposedPorts[portDefaultOnly]; exists {
		t.Fatalf("unbound image-default ExposedPort leaked: %v", plan.config.ExposedPorts)
	}
	if _, exists := plan.config.ExposedPorts[portBound]; !exists {
		t.Fatalf("bound ExposedPort dropped: %v", plan.config.ExposedPorts)
	}
	if _, exists := plan.config.ExposedPorts[portCustom]; !exists {
		t.Fatalf("custom ExposedPort dropped: %v", plan.config.ExposedPorts)
	}
	if _, exists := plan.config.Volumes["/gluetun"]; exists {
		t.Fatalf("old image Volume declaration leaked: %v", plan.config.Volumes)
	}
	if _, exists := plan.config.Volumes["/custom"]; !exists {
		t.Fatalf("custom Volume dropped: %v", plan.config.Volumes)
	}
	// Verify original inspect maps were not mutated.
	if inspect.Config.Labels["org.opencontainers.image.revision"] == "" {
		t.Fatal("stripOldImageDefaults mutated original inspect labels")
	}
}

func TestUpdateNeverStartsAnUnverifiedReplacement(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"tag moved", "inspect failed"} {
		t.Run(failure, func(t *testing.T) {
			var starts, removed []string
			agent := &Agent{logger: zerolog.Nop(), docker: &fakeDockerClient{
				containerListFunc:     emptyContainerList,
				imageInspectWithRawFn: updateTestImage,
				containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
					if id == "new" && failure == "inspect failed" {
						return containertypes.InspectResponse{}, errors.New("inspect failed")
					}
					return baseInspect(), nil
				},
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("{}")), nil
				},
				containerStopFn:   func(context.Context, string, dockerContainerStopOptions) error { return nil },
				containerRenameFn: func(context.Context, string, string) error { return nil },
				containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
					return containertypes.CreateResponse{ID: "new"}, nil
				},
				containerStartFn: func(_ context.Context, id string, _ dockerContainerStartOptions) error {
					starts = append(starts, id)
					return nil
				},
				containerRemoveFn: func(_ context.Context, id string, _ dockerContainerRemoveOptions) error {
					removed = append(removed, id)
					return nil
				},
			}}
			result := agent.updateContainerWithProgress(context.Background(), "original", nil)
			if result.Success || !result.RolledBack || !result.RollbackAttempted || len(starts) != 1 || starts[0] != "container1" || len(removed) != 1 || removed[0] != "new" {
				t.Fatalf("unsafe replacement: starts=%v removed=%v result=%+v", starts, removed, result)
			}
		})
	}
}

func TestUpdateBackupOwnership(t *testing.T) {
	t.Parallel()
	const name = "app-backup"
	for _, tc := range []struct {
		name   string
		change func(*containertypes.InspectResponse)
	}{
		{"name reused", func(b *containertypes.InspectResponse) { b.ID = "different" }},
		{"renamed", func(b *containertypes.InspectResponse) { b.Name = "/restored" }},
		{"running", func(b *containertypes.InspectResponse) { b.State.Running = true }},
		{"started and stopped", func(b *containertypes.InspectResponse) { b.State.StartedAt = "later" }},
		{"missing state", func(b *containertypes.InspectResponse) { b.State = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := &Agent{docker: &fakeDockerClient{containerInspectFn: func(_ context.Context, ref string) (containertypes.InspectResponse, error) {
				b := testUpdateBackup(ref)
				tc.change(&b)
				return b, nil
			}}}
			if agent.backupReadyForRemoval(context.Background(), "container1", name, "") {
				t.Fatal("modified backup admitted for removal")
			}
		})
	}
}

// The expected values follow how Docker combines a container's command line
// with its image's when the replacement is created.
func TestBuildContainerRecreatePlanKeepsCustomEntrypointAndCommand(t *testing.T) {
	t.Parallel()
	imageEntrypoint := []string{"/docker-entrypoint.sh"}
	imageCmd := []string{"nginx", "-g", "daemon off;"}
	for _, tc := range []struct {
		name                    string
		imageEntrypoint         []string
		entrypoint, cmd         []string
		wantEntrypoint, wantCmd []string
	}{
		{"both from the image", imageEntrypoint, imageEntrypoint, imageCmd, nil, nil},
		{"own command", imageEntrypoint, imageEntrypoint, []string{"nginx-debug"}, nil, []string{"nginx-debug"}},
		{"own entrypoint repeating the image command", imageEntrypoint, []string{"/wrap.sh"}, imageCmd, []string{"/wrap.sh"}, imageCmd},
		{"own entrypoint on an image without one", nil, []string{"/wrap.sh"}, imageCmd, []string{"/wrap.sh"}, imageCmd},
		{"own entrypoint without a command", imageEntrypoint, []string{"/wrap.sh"}, nil, []string{"/wrap.sh"}, nil},
		{"entrypoint switched off", imageEntrypoint, nil, imageCmd, []string{""}, imageCmd},
		{"image entrypoint repeated without a command", imageEntrypoint, imageEntrypoint, nil, imageEntrypoint, nil},
		{"image without an entrypoint", nil, nil, imageCmd, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inspect := baseInspect()
			inspect.Config.Entrypoint = tc.entrypoint
			inspect.Config.Cmd = tc.cmd
			oldImage := &image.InspectResponse{Config: &dockerspec.DockerOCIImageConfig{
				ImageConfig: ocispec.ImageConfig{Entrypoint: tc.imageEntrypoint, Cmd: imageCmd},
			}}
			plan, err := buildContainerRecreatePlanWithOldImage(inspect, oldImage)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(plan.config.Entrypoint, tc.wantEntrypoint) || !slices.Equal(plan.config.Cmd, tc.wantCmd) {
				t.Fatalf("entrypoint=%q cmd=%q, want %q and %q", plan.config.Entrypoint, plan.config.Cmd, tc.wantEntrypoint, tc.wantCmd)
			}
		})
	}
}

// Podman's inspect leaves the entrypoint empty for every container that uses
// its image's, which on Docker means it was switched off.
func TestUpdateContainerLeavesThePodmanEntrypointToTheImage(t *testing.T) {
	imageCmd := []string{"postgres"}
	for _, tc := range []struct {
		name            string
		runtime         RuntimeKind
		cmd             []string
		wantEntry, want []string
	}{
		{"podman, image command", RuntimePodman, imageCmd, nil, nil},
		{"podman, own command", RuntimePodman, []string{"postgres", "-c", "fsync=on"}, nil, []string{"postgres", "-c", "fsync=on"}},
		{"docker, entrypoint switched off", RuntimeDocker, imageCmd, []string{""}, imageCmd},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var created *containertypes.Config
			agent := &Agent{
				runtime: tc.runtime,
				docker: &fakeDockerClient{
					containerListFunc: emptyContainerList,
					containerInspectFn: func(context.Context, string) (containertypes.InspectResponse, error) {
						inspect := baseInspect()
						inspect.Config.Entrypoint = nil
						inspect.Config.Cmd = tc.cmd
						return inspect, nil
					},
					imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
						return io.NopCloser(strings.NewReader("{}")), nil
					},
					imageInspectWithRawFn: func(ctx context.Context, ref string) (image.InspectResponse, []byte, error) {
						inspect, raw, err := updateTestImage(ctx, ref)
						inspect.Config = &dockerspec.DockerOCIImageConfig{
							ImageConfig: ocispec.ImageConfig{Entrypoint: []string{"docker-entrypoint.sh"}, Cmd: imageCmd},
						}
						return inspect, raw, err
					},
					containerStopFn:   func(context.Context, string, dockerContainerStopOptions) error { return nil },
					containerRenameFn: func(context.Context, string, string) error { return nil },
					containerCreateFn: func(_ context.Context, config *containertypes.Config, _ *containertypes.HostConfig, _ *network.NetworkingConfig, _ *v1.Platform, _ string) (containertypes.CreateResponse, error) {
						created = config
						return containertypes.CreateResponse{}, errors.New("stop here")
					},
					containerStartFn: func(context.Context, string, dockerContainerStartOptions) error { return nil },
				},
			}
			result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
			if created == nil {
				t.Fatalf("replacement was not created: %s", result.Error)
			}
			if !slices.Equal(created.Entrypoint, tc.wantEntry) || !slices.Equal(created.Cmd, tc.want) {
				t.Fatalf("entrypoint=%q cmd=%q, want %q and %q", created.Entrypoint, created.Cmd, tc.wantEntry, tc.want)
			}
		})
	}
}

// Without a restart policy a replacement that crashes after the first look just
// stops, so the update has to look again before it reports success.
func TestUpdateRollsBackAReplacementThatStopsAfterTheFirstLook(t *testing.T) {
	var slept time.Duration
	swap(t, &sleepFn, func(d time.Duration) { slept += d })
	started := false
	var removed []string
	agent := &Agent{logger: zerolog.Nop(), newTimerFn: immediateTimer, docker: &fakeDockerClient{
		containerListFunc: emptyContainerList,
		containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
			inspect := baseInspect()
			if id == "new123" {
				inspect.Image = "sha256:new0000000000"
				if started && slept >= 12*time.Second {
					inspect.State.Running = false
					inspect.State.ExitCode = 3
				}
			}
			return inspect, nil
		},
		imageInspectWithRawFn: updateTestImage,
		imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("{}")), nil
		},
		containerStopFn:   func(context.Context, string, dockerContainerStopOptions) error { return nil },
		containerRenameFn: func(context.Context, string, string) error { return nil },
		containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
			return containertypes.CreateResponse{ID: "new123"}, nil
		},
		containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
			started = true
			return nil
		},
		containerRemoveFn: func(_ context.Context, id string, _ dockerContainerRemoveOptions) error {
			removed = append(removed, id)
			return nil
		},
	}}
	result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
	if result.Success || !result.RolledBack || len(removed) != 1 || removed[0] != "new123" {
		t.Fatalf("success=%t rolledBack=%t removed=%v error=%q, want the crashed replacement rolled back", result.Success, result.RolledBack, removed, result.Error)
	}
}

// Docker reports a crash-looping container as running between two crashes, so
// a single look can catch it up. Restart counts tell the two apart.
func TestUpdateRollsBackAReplacementThatKeepsRestarting(t *testing.T) {
	for _, tc := range []struct {
		name     string
		restarts []int    // restart count at each look after the start; the last repeats
		health   []string // health at each look, the last repeats, none if empty
		wantOK   bool
	}{
		{"never restarts", []int{0}, nil, true},
		{"restarts once to finish an upgrade", []int{1}, nil, true},
		{"caught running between crashes", []int{4, 6}, nil, false},
		{"restarts once after the first look", []int{0, 1}, nil, true},
		{"crashes about every twelve seconds", []int{0, 1, 2}, nil, false},
		{"crashes twice after the first look", []int{0, 2}, nil, false},
		{"settles after early restarts", []int{3}, nil, true},
		{"crash loop that never leaves starting", []int{0, 0, 1, 1, 2}, []string{"starting"}, false},
		{"slow start without a restart", []int{0}, []string{"starting"}, true},
		{"healthy again after one restart", []int{0, 0, 1, 1}, []string{"starting", "healthy", "starting", "healthy"}, true},
		{"unhealthy after one restart", []int{0, 0, 1}, []string{"starting", "healthy", "starting", "starting", "unhealthy"}, false},
		{"slow crash loop that never leaves starting", append(slices.Repeat([]int{0}, 50), append(slices.Repeat([]int{1}, 70), 2)...), []string{"starting"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			swap(t, &sleepFn, func(time.Duration) {})
			var mu sync.Mutex
			started, looks := false, 0
			var removed []string
			agent := &Agent{logger: zerolog.Nop(), newTimerFn: immediateTimer, docker: &fakeDockerClient{
				containerListFunc: emptyContainerList,
				containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
					mu.Lock()
					defer mu.Unlock()
					inspect := baseInspect()
					if id == "new123" {
						inspect.Image = "sha256:new0000000000"
						if started {
							inspect.RestartCount = tc.restarts[min(looks, len(tc.restarts)-1)]
							if len(tc.health) > 0 {
								inspect.State.Health = &containertypes.Health{Status: containertypes.HealthStatus(tc.health[min(looks, len(tc.health)-1)])}
							}
							looks++
						}
					}
					return inspect, nil
				},
				imageInspectWithRawFn: updateTestImage,
				imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
					return io.NopCloser(strings.NewReader("{}")), nil
				},
				containerStopFn:   func(context.Context, string, dockerContainerStopOptions) error { return nil },
				containerRenameFn: func(context.Context, string, string) error { return nil },
				containerCreateFn: func(context.Context, *containertypes.Config, *containertypes.HostConfig, *network.NetworkingConfig, *v1.Platform, string) (containertypes.CreateResponse, error) {
					return containertypes.CreateResponse{ID: "new123"}, nil
				},
				containerStartFn: func(context.Context, string, dockerContainerStartOptions) error {
					mu.Lock()
					defer mu.Unlock()
					started = true
					return nil
				},
				containerRemoveFn: func(_ context.Context, id string, _ dockerContainerRemoveOptions) error {
					mu.Lock()
					defer mu.Unlock()
					removed = append(removed, id)
					return nil
				},
			}}
			result := agent.updateContainerWithProgress(context.Background(), "container1", nil)
			mu.Lock()
			defer mu.Unlock()
			if result.Success != tc.wantOK || result.RolledBack == tc.wantOK {
				t.Fatalf("success=%t rolledBack=%t error=%q, want success=%t", result.Success, result.RolledBack, result.Error, tc.wantOK)
			}
			wantError := "keeps restarting"
			if len(tc.health) > 0 && tc.health[len(tc.health)-1] == "unhealthy" {
				wantError = "unhealthy"
			}
			if !tc.wantOK && (len(removed) != 1 || removed[0] != "new123" || !strings.Contains(result.Error, wantError)) {
				t.Fatalf("removed=%v error=%q, want the replacement removed with %q", removed, result.Error, wantError)
			}
		})
	}
}
