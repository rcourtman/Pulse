package hostagent

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNewDefaultCollector(t *testing.T) {
	c := NewDefaultCollector()
	if c == nil {
		t.Fatal("NewDefaultCollector returned nil")
	}
	if _, ok := c.(*defaultCollector); !ok {
		t.Fatalf("NewDefaultCollector returned %T, want *defaultCollector", c)
	}
}

func TestDefaultCollector_Smoke(t *testing.T) {
	// These tests just ensure the wrappers don't crash and call the expected libraries.
	// We don't need to verify the actual system data here, just that the plumbing works.
	c := &defaultCollector{}

	ctx := context.Background()

	// HostInfo
	if info, _ := c.HostInfo(ctx); info == nil {
		// info might be nil on some weird systems but usually gopsutil returns something
	}

	// HostUptime
	_, _ = c.HostUptime(ctx)

	// Metrics
	_, _ = c.Metrics(ctx, nil)

	// Sensors (will return error/empty on Mac but it's fine)
	_, _ = c.SensorsLocal(ctx)
	_, _ = c.SensorsParse("{}")
	_, _ = c.SensorsPower(ctx)

	// RAID
	_, _ = c.RAIDArrays(ctx)

	// Ceph
	_, _ = c.CephStatus(ctx)

	// SMART
	_, _ = c.SMARTLocal(ctx, nil, nil)

	// Now
	if c.Now().IsZero() {
		t.Errorf("Now() returned zero time")
	}

	// GOOS
	if c.GOOS() == "" {
		t.Errorf("GOOS() returned empty string")
	}

	// ReadFile (test with non-existent file to avoid impact)
	_, _ = c.ReadFile("/non-existent-file-pulse-test")

	// NetInterfaces
	_, _ = c.NetInterfaces()

	// New methods:
	_, _ = c.Hostname()
	_, _ = c.LookupIP("localhost")
	_, _ = c.DialTimeout("udp", "8.8.8.8:53", 10*time.Millisecond)
	_, _ = c.Stat("/tmp")
	_ = c.MkdirAll("/tmp/pulse-test-dir", 0755)
	_ = c.WriteFile("/tmp/pulse-test-file", []byte("test"), 0644)
	_ = c.Chmod("/tmp/pulse-test-file", 0600)
	_, _ = c.CommandCombinedOutput(ctx, "echo", "hi")
	_, _ = c.LookPath("ls")

	// Cleanup if possible (best effort)
	os.Remove("/tmp/pulse-test-file")
}

func TestLimitedCombinedBufferCapsCapturedOutput(t *testing.T) {
	buffer := &limitedCombinedBuffer{limit: 5}
	if written, err := buffer.Write([]byte("123")); err != nil || written != 3 {
		t.Fatalf("first write = (%d, %v)", written, err)
	}
	if written, err := buffer.Write([]byte("4567")); err != nil || written != 4 {
		t.Fatalf("second write = (%d, %v)", written, err)
	}
	if got := buffer.String(); got != "12345" {
		t.Fatalf("captured output = %q, want %q", got, "12345")
	}
	if !buffer.Exceeded() {
		t.Fatal("expected buffer to record the output limit was exceeded")
	}
}

func TestDefaultCollectorCommandAbandonsWedgedWaitAndRecovers(t *testing.T) {
	c := &defaultCollector{cancelReapGrace: 20 * time.Millisecond}

	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	start := time.Now()
	key := commandInvocationKey("/usr/bin/nvidia-smi", "--version")
	err := c.waitCommandWithGrace(ctx, key, "/usr/bin/nvidia-smi", 20*time.Millisecond, func() error {
		<-release
		return nil
	})
	elapsed := time.Since(start)
	if !errors.Is(err, errCommandWaitAbandoned) {
		t.Fatalf("err = %v, want errCommandWaitAbandoned", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("waitCommandWithGrace took %v, want bounded return after cancellation", elapsed)
	}

	// Repeating the same wedged command must fail fast without spawning another process.
	_, err = c.CommandCombinedOutput(context.Background(), "/usr/bin/nvidia-smi", "--version")
	if !errors.Is(err, errCommandWedged) {
		t.Fatalf("second call err = %v, want errCommandWedged", err)
	}
	_, err = c.CommandCombinedOutputLimited(context.Background(), 1024, "/usr/bin/nvidia-smi", "--version")
	if !errors.Is(err, errCommandWedged) {
		t.Fatalf("limited call err = %v, want errCommandWedged", err)
	}

	// The same binary with other arguments is a separate read, such as ssh to
	// another host, and unrelated binaries stay usable too.
	if c.isCommandWedged(commandInvocationKey("/usr/bin/nvidia-smi", "--list-gpus")) {
		t.Fatal("a stuck command must not block the same binary with other arguments")
	}
	out, err := c.CommandCombinedOutput(context.Background(), "echo", "still-alive")
	if err != nil || strings.TrimSpace(out) != "still-alive" {
		t.Fatalf("echo = (%q, %v), want (%q, nil)", out, err, "still-alive")
	}

	// Once the hung child finally exits, the command is unblocked.
	close(release)
	deadline := time.Now().Add(500 * time.Millisecond)
	for c.isCommandWedged(key) {
		if time.Now().After(deadline) {
			t.Fatal("expected wedged command state to clear after wait returned")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDefaultCollectorCommandTimeoutKillsSlowSubprocess(t *testing.T) {
	c := &defaultCollector{cancelReapGrace: 200 * time.Millisecond}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := c.CommandCombinedOutput(ctx, "sleep", "10")
	if err == nil {
		t.Fatal("expected timeout error from slow subprocess")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("CommandCombinedOutput took %v, expected prompt cancellation", elapsed)
	}
	if c.isCommandWedged(commandInvocationKey("sleep", "10")) {
		t.Fatal("killed subprocess that exited cleanly must not stay marked wedged")
	}
}

func TestDefaultCollectorCommandSucceedsWhenChildKeepsOutputOpen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell")
	}
	c := &defaultCollector{cancelReapGrace: 50 * time.Millisecond}

	start := time.Now()
	out, err := c.CommandCombinedOutput(context.Background(), "sh", "-c", "echo ready; sleep 3 &")
	if err != nil || strings.TrimSpace(out) != "ready" {
		t.Fatalf("output = (%q, %v), want (%q, nil)", out, err, "ready")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("CommandCombinedOutput took %v, want it not to wait for the child", elapsed)
	}
}
