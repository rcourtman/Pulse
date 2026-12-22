//go:build linux && !release

package gluetunprobe

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestEnrollmentTargetMatchesRuntimeLimit(t *testing.T) {
	target := "192.0.2.1 example.org"
	full := []byte(target + strings.Repeat(" ", 512-len(target)))
	if !ValidTarget(full) || ValidTarget(append(full, ' ')) {
		t.Fatal("enrollment disagrees with the runtime file limit")
	}
	for _, raw := range []string{"", "localhost example.org", "127.0.0.1 example.org", "192.0.2.1 https://example.org", "192.0.2.1 example.org extra"} {
		if ValidTarget([]byte(raw)) {
			t.Fatal("accepted invalid probe target", raw)
		}
	}
}

func TestProbeThreadKeepsProcessLeaderInHostNamespace(t *testing.T) {
	// A single scheduler slot makes reuse of the initial thread likely.
	previous := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(previous)
	for i := range 32 {
		var before, after int
		want := i%2 == 0
		got := onProbeThread(func() bool {
			before = unix.Gettid()
			runtime.Gosched()
			after = unix.Gettid()
			return want
		})
		if before == os.Getpid() || before != after || got != want {
			t.Fatalf("probe %d: leader %d, worker %d to %d, result %v", i, os.Getpid(), before, after, got)
		}
	}
}

func TestProbeTarget(t *testing.T) {
	addr, name, ok := target("198.51.100.77 probe.example.org\n")
	if !ok || addr != "198.51.100.77:443" || name != "probe.example.org" {
		t.Fatalf("unusable fixed TLS destination %q %q", addr, name)
	}
	for _, invalid := range []string{
		"", "192.0.2.2", "192.0.2.2 name extra",
		"localhost probe.example.org", "127.0.0.1 local", "169.254.1.1 local",
		"0.0.0.0 local", "224.0.0.1 multicast", "::1 local", "192.0.2.2:80 host",
		"192.0.2.2 https://probe.example.org", "192.0.2.2 *.example.org",
		"192.0.2.2 " + strings.Repeat("x", 254),
	} {
		if _, _, ok := target(invalid); ok {
			t.Errorf("accepted %q", invalid)
		}
	}
}

func TestProbeNeverUsesHostNamespace(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if Check(ctx, os.Getpid()) || Check(t.Context(), -1) || Check(t.Context(), os.Getpid(), os.Getpid()) {
		t.Fatal("accepted a canceled, unavailable or host namespace")
	}
}
