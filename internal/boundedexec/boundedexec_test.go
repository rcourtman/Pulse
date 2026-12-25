package boundedexec

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// stick leaves key stuck on g until the returned function is called, the way a
// process in uninterruptible sleep does: run returns only when released.
func stick(t *testing.T, g *Guard, key string) (release func()) {
	t.Helper()
	blocked := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := g.wait(ctx, key, "tool", 10*time.Millisecond, func() error { <-blocked; return nil })
	if !errors.Is(err, ErrAbandoned) || !errors.Is(err, context.DeadlineExceeded) || !Unfinished(err) {
		t.Fatalf("err = %v, want ErrAbandoned wrapping context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("gave up after %v, want a bounded wait", elapsed)
	}
	return func() { close(blocked) }
}

func waitUntilFree(t *testing.T, g *Guard, key string) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); g.isStuck(key); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("command stayed marked stuck after its process exited")
		}
	}
}

func posixShell(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell")
	}
	path, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	return path
}

func TestStuckCommandIsNotStartedAgainUntilItExits(t *testing.T) {
	sh := posixShell(t)
	g := &Guard{Grace: 50 * time.Millisecond}
	ctx := context.Background()
	command := func(script string) *exec.Cmd { return exec.CommandContext(ctx, sh, "-c", script) }

	release := stick(t, g, commandKey(ctx, command("exit 0")))
	for range 3 {
		again := command("exit 0")
		if err := g.Run(ctx, again); !errors.Is(err, ErrStillStuck) || !Unfinished(err) {
			t.Fatalf("err = %v, want ErrStillStuck", err)
		}
		if again.Process != nil {
			t.Fatal("started another copy of a stuck command")
		}
	}
	if err := g.Run(ctx, command("true")); err != nil {
		t.Fatalf("other arguments: %v", err)
	}
	release()
	waitUntilFree(t, g, commandKey(ctx, command("exit 0")))
	if err := g.Run(ctx, command("exit 0")); err != nil {
		t.Fatalf("after recovery: %v", err)
	}
}

func TestStuckTargetHoldsEveryArgumentVariantOfItsProgramOnly(t *testing.T) {
	sh := posixShell(t)
	g := &Guard{Grace: 50 * time.Millisecond}
	sda, sdb := WithTarget(context.Background(), "sda"), WithTarget(context.Background(), "sdb")
	release := stick(t, g, commandKey(sda, exec.Command(sh, "-c", "one")))
	defer release()
	if err := g.Run(sda, exec.CommandContext(sda, sh, "-c", "true")); !errors.Is(err, ErrStillStuck) {
		t.Fatalf("same target, other arguments: %v, want ErrStillStuck", err)
	}
	if err := g.Run(sdb, exec.CommandContext(sdb, sh, "-c", "true")); err != nil {
		t.Fatalf("other target: %v", err)
	}
}

// An abandoned process can still write its output. Run under -race.
func TestAbandonedCommandKeepsItsOutput(t *testing.T) {
	g := &Guard{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	var output bytes.Buffer
	var stop atomic.Bool
	exited := make(chan struct{})
	err := g.wait(ctx, "key", "tool", time.Millisecond, func() error {
		defer close(exited)
		for !stop.Load() {
			output.WriteString("x")
			time.Sleep(time.Millisecond)
		}
		return nil
	})
	if !Unfinished(err) {
		t.Fatalf("err = %v, want an unfinished command", err)
	}
	stop.Store(true)
	<-exited
	waitUntilFree(t, g, "key")
}

func TestRunKeepsExitCodeAndOutput(t *testing.T) {
	sh := posixShell(t)
	out, err := Output(context.Background(), sh, "-c", "echo partial; exit 68")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 68 || string(out) != "partial\n" || Unfinished(err) {
		t.Fatalf("output = %q, err = %v, want partial output and exit status 68", out, err)
	}
}

func TestCancelledCommandReportsItsContext(t *testing.T) {
	sh := posixShell(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Output(ctx, sh, "-c", "exit 0"); !errors.Is(err, context.Canceled) || Unfinished(err) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestKilledCommandIsNotStuck(t *testing.T) {
	sh := posixShell(t)
	g := &Guard{Grace: 100 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, "-c", "exec sleep 10")
	if err := g.Run(ctx, cmd); err == nil || Unfinished(err) {
		t.Fatalf("err = %v, want the kill to be reported as an ordinary failure", err)
	}
	if g.isStuck(commandKey(ctx, cmd)) {
		t.Fatal("a killed command stayed marked stuck")
	}
}

func TestChildHoldingOutputOpenDoesNotBlockSuccess(t *testing.T) {
	sh := posixShell(t)
	g := &Guard{Grace: 50 * time.Millisecond}
	var output bytes.Buffer
	cmd := exec.Command(sh, "-c", "echo ready; sleep 3 &")
	cmd.Stdout = &output
	start := time.Now()
	if err := g.Run(context.Background(), cmd); err != nil || strings.TrimSpace(output.String()) != "ready" {
		t.Fatalf("output = %q, err = %v", output.String(), err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("took %v, want it not to wait for the child", elapsed)
	}
}
