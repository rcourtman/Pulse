//go:build linux && !release

package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	ct "github.com/moby/moby/api/types/container"
)

func TestRuntimeStartBarrier(t *testing.T) {
	for _, prefix := range []string{"", "--root /run/test --log /tmp/log --log-format json ", "--root=/run/test --systemd-cgroup ", "--rootless auto "} {
		args := strings.Fields(prefix + "start client")
		state, err := startStateArgs(args)
		if err != nil || !slices.Equal(state, strings.Fields(prefix+"state client")) || args[len(args)-2] != "start" {
			t.Fatalf("start %q: %v %v", prefix, state, err)
		}
	}
	for _, line := range []string{"create --bundle /bundle client", "exec --process /cmd client", "delete --force client", "kill client TERM", "features", "--version"} {
		if got, err := startStateArgs(strings.Fields(line)); err != nil || got != nil {
			t.Fatal(line)
		}
	}
	for _, line := range []string{"", "run client", "restore client", "start", "start --help", "start a b", "--other start client", "--root", "--root /run/test run client"} {
		if _, err := startStateArgs(strings.Fields(line)); err == nil {
			t.Fatal(line)
		}
	}
}

func TestNamespaceAndProviderHealth(t *testing.T) {
	ns, err := namespace(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	in := ct.InspectResponse{Name: "/gluetun", Config: &ct.Config{Image: "qmcgaw/gluetun:latest", Healthcheck: &ct.HealthConfig{Test: []string{"CMD", "/gluetun-entrypoint", "healthcheck"}}}, HostConfig: &ct.HostConfig{NetworkMode: "bridge"}, State: &ct.State{Pid: os.Getpid(), Running: true, Health: &ct.Health{Status: ct.Healthy}}}
	if !ready(in, ns) {
		t.Fatal("matching healthy provider blocked")
	}
	in.ID = "vpn"
	in.State.StartedAt = "first"
	if !unchanged(in, in, ns) {
		t.Fatal("stable provider rejected")
	}
	restarted := in
	state := *in.State
	state.StartedAt = "later"
	restarted.State = &state
	if unchanged(in, restarted, ns) {
		t.Fatal("provider restarted during probe")
	}
	replacement := in
	replacement.ID = "other"
	if unchanged(in, replacement, ns) {
		t.Fatal("provider was replaced during probe")
	}
	other, err := os.Stat("/proc/self/ns/mnt")
	if err != nil || ready(in, other) {
		t.Fatal("mismatched namespace")
	}
	in.State.Health.Status = ct.Starting
	if ready(in, ns) {
		t.Fatal("starting provider admitted")
	}
	in.State.Health.Status = ct.Healthy
	in.State.Paused = true
	if ready(in, ns) {
		t.Fatal("paused provider admitted")
	}
	in.State.Paused = false
	in.Config.Env = []string{"FIREWALL=off"}
	if ready(in, ns) {
		t.Fatal("disabled firewall admitted")
	}
}
