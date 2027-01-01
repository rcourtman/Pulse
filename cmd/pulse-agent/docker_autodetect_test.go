package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/dockeragent"
	"github.com/rcourtman/pulse-go-rewrite/internal/hostagent"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
)

func TestDefaultProbeUnixSocket(t *testing.T) {
	// Keep the socket directory short so both the socket and symlink paths stay
	// well under macOS's 104-byte and Windows's 108-byte sockaddr_un.sun_path limits.
	dir, err := os.MkdirTemp("", "psock-")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
	})

	// Missing socket path returns false.
	if defaultProbeUnixSocket(filepath.Join(dir, "missing.sock")) {
		t.Fatal("expected missing socket to return false")
	}

	// Regular file returns false.
	regular := filepath.Join(dir, "not-a-socket")
	if err := os.WriteFile(regular, []byte("nope"), 0o600); err != nil {
		t.Fatalf("write regular file: %v", err)
	}
	if defaultProbeUnixSocket(regular) {
		t.Fatal("expected regular file to return false")
	}

	// Live listening Unix socket returns true.
	sockPath := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	if !defaultProbeUnixSocket(sockPath) {
		_ = ln.Close()
		<-acceptDone
		t.Fatal("expected live unix socket to return true")
	}

	// Symlink to live Unix socket (e.g. /var/run/docker.sock -> /run/docker.sock) returns true.
	linkPath := filepath.Join(dir, "l.sock")
	if err := os.Symlink(sockPath, linkPath); err != nil {
		_ = ln.Close()
		<-acceptDone
		t.Fatalf("symlink unix socket: %v", err)
	}
	if !defaultProbeUnixSocket(linkPath) {
		_ = ln.Close()
		<-acceptDone
		t.Fatal("expected symlink to live unix socket to return true")
	}

	// Symlink whose own path exceeds sockaddr_un.sun_path still resolves to the
	// live target socket via EvalSymlinks fallback.
	longDir := filepath.Join(dir, strings.Repeat("a", 60), strings.Repeat("b", 60))
	if err := os.MkdirAll(longDir, 0o700); err != nil {
		_ = ln.Close()
		<-acceptDone
		t.Fatalf("create long symlink dir: %v", err)
	}
	longLinkPath := filepath.Join(longDir, "l.sock")
	if err := os.Symlink(sockPath, longLinkPath); err != nil {
		_ = ln.Close()
		<-acceptDone
		t.Fatalf("create long symlink: %v", err)
	}
	if !defaultProbeUnixSocket(longLinkPath) {
		_ = ln.Close()
		<-acceptDone
		t.Fatal("expected long symlink to live unix socket to return true")
	}

	// Closed socket (direct and via symlink) returns false.
	_ = ln.Close()
	<-acceptDone
	if defaultProbeUnixSocket(sockPath) {
		t.Fatal("expected closed socket to return false")
	}
	if defaultProbeUnixSocket(linkPath) {
		t.Fatal("expected symlink to closed socket to return false")
	}
	if defaultProbeUnixSocket(longLinkPath) {
		t.Fatal("expected long symlink to closed socket to return false")
	}
}

func TestDockerAutoDetectRequiresReachableRuntime(t *testing.T) {
	origHost := newHostAgent
	origDocker := newDockerAgent
	origLook := lookPath
	origProbe := probeUnixSocket
	origUID := currentUID
	origGOOS := runtimeGOOS
	defer func() {
		newHostAgent = origHost
		newDockerAgent = origDocker
		lookPath = origLook
		probeUnixSocket = origProbe
		currentUID = origUID
		runtimeGOOS = origGOOS
	}()

	runtimeGOOS = "linux"
	currentUID = func() int { return 0 }

	t.Run("CLI binary without socket does not enable Docker or mark Agent Doctor retrying", func(t *testing.T) {
		lookPath = func(name string) (string, error) {
			if name == "docker" {
				return "/usr/bin/docker", nil
			}
			return "", os.ErrNotExist
		}
		probeUnixSocket = func(string) bool { return false }

		var dockerCalls atomic.Int32
		newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
			dockerCalls.Add(1)
			return nil, errors.New("dial unix /var/run/docker.sock: connect: no such file or directory")
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var reportedModules []agentshost.ModuleStatus
		newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
			reportedModules = cfg.ModuleStatus()
			cancel()
			return &mockRunnable{}, nil
		}

		err := run(ctx, []string{
			"-state-dir", t.TempDir(),
			"-token", "T",
			"-enable-host",
			"-health-addr", "",
		}, func(string) string { return "" })
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("run() error = %v", err)
		}
		if got := dockerCalls.Load(); got != 0 {
			t.Fatalf("expected Docker module not to initialize without a reachable socket, calls=%d", got)
		}

		var dockerStatus *agentshost.ModuleStatus
		for i := range reportedModules {
			if reportedModules[i].Name == "docker" {
				dockerStatus = &reportedModules[i]
				break
			}
		}
		if dockerStatus == nil {
			t.Fatalf("expected docker module status in host report, got %+v", reportedModules)
		}
		if dockerStatus.Enabled || dockerStatus.State != moduleStateDisabled {
			t.Fatalf("expected disabled docker module status, got %+v", *dockerStatus)
		}
	})

	t.Run("explicit enable-docker still surfaces real outage as retrying", func(t *testing.T) {
		lookPath = func(name string) (string, error) {
			if name == "docker" {
				return "/usr/bin/docker", nil
			}
			return "", os.ErrNotExist
		}
		probeUnixSocket = func(string) bool { return false }

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var dockerCalls atomic.Int32
		moduleStatusCh := make(chan func() []agentshost.ModuleStatus, 1)
		newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
			moduleStatusCh <- cfg.ModuleStatus
			return &mockRunnable{}, nil
		}
		newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
			if dockerCalls.Add(1) == 1 {
				return nil, errors.New("dial unix /var/run/docker.sock: connect: no such file or directory")
			}
			return nil, context.Canceled
		}

		origInitial := retryInitialDelay
		retryInitialDelay = 10 * time.Second
		defer func() { retryInitialDelay = origInitial }()

		done := make(chan error, 1)
		go func() {
			done <- run(ctx, []string{
				"-state-dir", t.TempDir(),
				"-token", "T",
				"-enable-host",
				"-enable-docker",
				"-health-addr", "",
			}, func(string) string { return "" })
		}()

		var moduleStatusFn func() []agentshost.ModuleStatus
		select {
		case moduleStatusFn = <-moduleStatusCh:
		case <-time.After(2 * time.Second):
			cancel()
			<-done
			t.Fatal("timed out waiting for host agent initialization")
		}

		deadline := time.Now().Add(2 * time.Second)
		var dockerStatus *agentshost.ModuleStatus
		for time.Now().Before(deadline) {
			for _, m := range moduleStatusFn() {
				if m.Name == "docker" && m.State == moduleStateRetrying {
					copyStatus := m
					dockerStatus = &copyStatus
					break
				}
			}
			if dockerStatus != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		err := <-done
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("run() error = %v", err)
		}
		if dockerStatus == nil || !dockerStatus.Enabled || dockerStatus.State != moduleStateRetrying {
			t.Fatalf("expected explicit --enable-docker to report retrying outage, got %+v", dockerStatus)
		}
	})

	t.Run("CLI binary with reachable Docker socket enables Docker monitoring", func(t *testing.T) {
		lookPath = func(name string) (string, error) {
			if name == "docker" {
				return "/usr/bin/docker", nil
			}
			return "", os.ErrNotExist
		}
		probeUnixSocket = func(path string) bool { return path == "/var/run/docker.sock" }

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var dockerCalls atomic.Int32
		newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
			return &mockRunnable{}, nil
		}
		newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
			dockerCalls.Add(1)
			cancel()
			return &mockRunnableCloser{}, nil
		}

		err := run(ctx, []string{
			"-state-dir", t.TempDir(),
			"-token", "T",
			"-enable-host",
			"-health-addr", "",
		}, func(string) string { return "" })
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("run() error = %v", err)
		}
		if got := dockerCalls.Load(); got != 1 {
			t.Fatalf("expected Docker module to start once when socket is reachable, calls=%d", got)
		}
	})

	t.Run("falls through from absent Docker socket to reachable Podman socket", func(t *testing.T) {
		lookPath = func(name string) (string, error) {
			if name == "docker" || name == "podman" {
				return "/usr/bin/" + name, nil
			}
			return "", os.ErrNotExist
		}
		probeUnixSocket = func(path string) bool { return path == "/run/podman/podman.sock" }

		rt, ok := autoDetectContainerRuntime("", func(string) string { return "" })
		if !ok || rt != "Podman" {
			t.Fatalf("autoDetectContainerRuntime = (%q, %v), want (Podman, true)", rt, ok)
		}
	})

	t.Run("honors docker-runtime preference", func(t *testing.T) {
		lookPath = func(name string) (string, error) {
			return "/usr/bin/" + name, nil
		}
		probeUnixSocket = func(path string) bool { return path == "/var/run/docker.sock" }

		if rt, ok := autoDetectContainerRuntime("podman", func(string) string { return "" }); ok {
			t.Fatalf("expected podman preference to ignore docker socket, got (%q, %v)", rt, ok)
		}
	})

	t.Run("probes unix DOCKER_HOST and accepts non-unix DOCKER_HOST", func(t *testing.T) {
		lookPath = func(string) (string, error) { return "", os.ErrNotExist }
		probeUnixSocket = func(path string) bool { return path == "/run/user/1000/docker.sock" }

		if rt, ok := autoDetectContainerRuntime("", func(k string) string {
			if k == "DOCKER_HOST" {
				return "unix:///missing/docker.sock"
			}
			return ""
		}); ok {
			t.Fatalf("expected missing unix DOCKER_HOST to return false, got (%q, %v)", rt, ok)
		}

		if rt, ok := autoDetectContainerRuntime("", func(k string) string {
			if k == "DOCKER_HOST" {
				return "unix:///run/user/1000/docker.sock"
			}
			return ""
		}); !ok || rt != "Docker" {
			t.Fatalf("expected reachable unix DOCKER_HOST to return (Docker, true), got (%q, %v)", rt, ok)
		}

		if rt, ok := autoDetectContainerRuntime("", func(k string) string {
			if k == "DOCKER_HOST" {
				return "tcp://docker-socket-proxy:2375"
			}
			return ""
		}); !ok || rt != "Docker" {
			t.Fatalf("expected tcp DOCKER_HOST to return (Docker, true), got (%q, %v)", rt, ok)
		}
	})

	t.Run("helper-backed collector never auto-probes rootful docker socket", func(t *testing.T) {
		lookPath = func(string) (string, error) { return "/usr/bin/docker", nil }
		probed := false
		probeUnixSocket = func(string) bool {
			probed = true
			return true
		}

		rt, ok := autoDetectContainerRuntime("", func(k string) string {
			if k == "PULSE_AGENT_HELPER_SOCKET" {
				return "/run/pulse-agent-helper/helper.sock"
			}
			return ""
		})
		if ok || rt != "" || probed {
			t.Fatalf("expected helper collector to skip auto-probe, got rt=%q ok=%v probed=%v", rt, ok, probed)
		}
	})

	t.Run("explicit disable overrides reachable Docker socket", func(t *testing.T) {
		lookPath = func(string) (string, error) { return "/usr/bin/docker", nil }
		probeUnixSocket = func(string) bool { return true }

		var dockerCalls atomic.Int32
		newDockerAgent = func(cfg dockeragent.Config) (RunnableCloser, error) {
			dockerCalls.Add(1)
			return &mockRunnableCloser{}, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
			cancel()
			return &mockRunnable{}, nil
		}

		err := run(ctx, []string{
			"-state-dir", t.TempDir(),
			"-token", "T",
			"-enable-host",
			"-enable-docker=false",
			"-health-addr", "",
		}, func(string) string { return "" })
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("run() error = %v", err)
		}
		if got := dockerCalls.Load(); got != 0 {
			t.Fatalf("expected explicit disable to suppress Docker module even when socket is reachable, calls=%d", got)
		}
	})
}

// The Windows service gets its settings before the foreground runtime starts.
func TestWindowsServiceGetsTheDetectedDocker(t *testing.T) {
	origGOOS, origLook, origService := runtimeGOOS, lookPath, runAsWindowsServiceFunc
	t.Cleanup(func() { runtimeGOOS, lookPath, runAsWindowsServiceFunc = origGOOS, origLook, origService })
	runtimeGOOS = "windows"
	lookPath = func(name string) (string, error) {
		if name == "docker" {
			return `C:\Program Files\Docker\docker.exe`, nil
		}
		return "", os.ErrNotExist
	}
	for _, tc := range []struct {
		name, flag string
		want       bool
	}{
		{name: "found", flag: "-enable-host", want: true},
		{name: "turned off by the operator", flag: "-enable-docker=false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got *Config
			runAsWindowsServiceFunc = func(cfg Config, _ zerolog.Logger) (bool, error) {
				got = &cfg
				return true, nil
			}
			if err := run(context.Background(), []string{"-state-dir", t.TempDir(), "-token", "T", tc.flag}, func(string) string { return "" }); err != nil {
				t.Fatal(err)
			}
			if got == nil || got.EnableDocker != tc.want {
				t.Errorf("service config = %+v, want Docker monitoring %t", got, tc.want)
			}
		})
	}
}
