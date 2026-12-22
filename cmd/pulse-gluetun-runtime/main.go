//go:build linux && !release

// A named, opt-in Docker runtime. Docker creates the client's namespaces
// first. Keep the OCI init process behind runc's start barrier until the
// healthy provider actually owns the network the client is about to use.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	ct "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/gluetunprobe"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

const runc = "/usr/bin/runc"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if !featurerelease.DockerNetworkUpdate() {
		return errors.New("runtime unavailable")
	}
	stateArgs, err := startStateArgs(args)
	if err != nil {
		return err
	}
	if stateArgs != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if err := waitForProvider(ctx, stateArgs); err != nil {
			return err
		}
	}
	return syscall.Exec(runc, append([]string{runc}, args...), os.Environ())
}

// Accept containerd's split create/start lifecycle only. A combined run
// or restore could execute a process without ever crossing the barrier.
func startStateArgs(args []string) ([]string, error) {
	for i := 0; i < len(args); i++ {
		flag, _, value := strings.Cut(args[i], "=")
		switch flag {
		case "--root", "--log", "--log-format", "--criu":
			if !value {
				i++
			}
		case "--systemd-cgroup", "--debug", "--rootless":
			if flag == "--rootless" && !value {
				i++
			}
		case "start":
			if value || len(args) != i+2 || strings.HasPrefix(args[i+1], "-") || args[i+1] == "" {
				return nil, errors.New("invalid runtime start")
			}
			state := append([]string(nil), args[:i]...)
			return append(state, "state", args[i+1]), nil
		case "create", "delete", "state", "kill", "exec", "list", "ps", "events", "pause", "resume", "update", "features", "--version", "version":
			if !value {
				return nil, nil
			}
			return nil, errors.New("unsupported runtime operation")
		default:
			return nil, errors.New("unsupported runtime operation")
		}
	}
	return nil, errors.New("missing runtime operation")
}

func waitForProvider(ctx context.Context, stateArgs []string) error {
	raw, err := exec.CommandContext(ctx, runc, stateArgs...).Output()
	if err != nil {
		return errors.New("cannot inspect pending client")
	}
	var state struct {
		ID     string
		PID    int
		Status string
	}
	if json.Unmarshal(raw, &state) != nil || state.Status != "created" || state.ID != stateArgs[len(stateArgs)-1] || state.PID <= 0 {
		return errors.New("client is not waiting for start")
	}
	netns, err := namespace(state.PID)
	if err != nil {
		return errors.New("client network unavailable")
	}
	engine, err := client.New(client.WithHost("unix:///var/run/docker.sock"), client.WithAPIVersionNegotiation())
	if err != nil {
		return errors.New("cannot open local engine")
	}
	defer engine.Close()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		probe, done := context.WithTimeout(ctx, 2*time.Second)
		result, err := engine.ContainerInspect(probe, "gluetun", client.ContainerInspectOptions{})
		done()
		before := result.Container
		if err == nil && ready(before, netns) && gluetunprobe.Check(ctx, before.State.Pid, state.PID) {
			after, err := engine.ContainerInspect(ctx, "gluetun", client.ContainerInspectOptions{})
			current, nsErr := namespace(state.PID)
			if err == nil && nsErr == nil && os.SameFile(current, netns) && unchanged(before, after.Container, netns) && ctx.Err() == nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return errors.New(docker.GluetunStartRefusal)
		case <-ticker.C:
		}
	}
}

func unchanged(before, after ct.InspectResponse, ns os.FileInfo) bool {
	return ready(after, ns) && before.ID != "" && before.ID == after.ID &&
		before.State.Pid == after.State.Pid && before.State.StartedAt != "" && before.State.StartedAt == after.State.StartedAt
}

func namespace(pid int) (os.FileInfo, error) {
	return os.Stat("/proc/" + strconv.Itoa(pid) + "/ns/net")
}

func ready(provider ct.InspectResponse, clientNS os.FileInfo) bool {
	s := provider.State
	if provider.Name != "/gluetun" || !docker.GluetunProvider(provider) || s == nil || !s.Running || s.Paused || s.Dead || s.Restarting || s.Health == nil || s.Health.Status != ct.Healthy || s.Pid <= 0 {
		return false
	}
	ns, err := namespace(s.Pid)
	return err == nil && os.SameFile(ns, clientNS)
}
