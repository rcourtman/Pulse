// Package boundedexec runs helper programs without waiting forever for one that
// is stuck in the kernel, where even SIGKILL does not end it.
package boundedexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// DefaultGrace bounds each of the two steps after a command's context ends:
// closing output pipes a surviving child holds open, and reaping the process.
const DefaultGrace = 2 * time.Second

var (
	// ErrAbandoned reports a command that did not exit within the grace period
	// after its context ended, so nobody waits for it any more.
	ErrAbandoned = errors.New("command wait abandoned after context cancellation")
	// ErrStillStuck reports a command that was not started because an earlier,
	// abandoned copy of it is still running.
	ErrStillStuck = errors.New("previous command process still stuck")
)

// Unfinished reports whether err means the command never exited. Its output
// buffers may still be written to, and callers must not read them.
func Unfinished(err error) bool {
	return errors.Is(err, ErrAbandoned) || errors.Is(err, ErrStillStuck)
}

type targetKey struct{}

// WithTarget makes commands run under ctx count as the same command whenever
// their program and target match, whatever their other arguments are. Without
// it only an identical command line is the same command.
func WithTarget(ctx context.Context, target string) context.Context {
	return context.WithValue(ctx, targetKey{}, target)
}

// Guard remembers which commands are stuck. Its zero value is ready to use.
type Guard struct {
	// Grace replaces DefaultGrace when positive.
	Grace time.Duration

	mu    sync.Mutex
	stuck map[string]int
}

// shared is one guard for the whole process, so that independent reporting
// loops do not each leave a stuck copy of the same command behind.
var shared Guard

// Run is Guard.Run on the process-wide guard.
func Run(ctx context.Context, cmd *exec.Cmd) error {
	return shared.Run(ctx, cmd)
}

// Output runs a command on the process-wide guard and returns its standard
// output, which is nil when the command never exited.
func Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	var stdout bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = &stdout
	if err := Run(ctx, cmd); err != nil {
		if Unfinished(err) {
			return nil, err
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

// Run runs cmd, which must have been created with ctx, like cmd.Run. When the
// process outlives its cancellation, Run returns ErrAbandoned, and the same
// command returns ErrStillStuck until that process is gone. See Unfinished for
// what that means for the command's output.
func (g *Guard) Run(ctx context.Context, cmd *exec.Cmd) error {
	name := cmd.Path
	if target, ok := ctx.Value(targetKey{}).(string); ok {
		name += " (" + target + ")"
	}
	key := commandKey(ctx, cmd)
	if g.isStuck(key) {
		return fmt.Errorf("%w: %s", ErrStillStuck, name)
	}
	grace := g.Grace
	if grace <= 0 {
		grace = DefaultGrace
	}
	run := cmd.Run
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = grace
		run = func() error {
			err := cmd.Run()
			if errors.Is(err, exec.ErrWaitDelay) {
				// The command itself succeeded; only a child it left behind
				// still held the output open.
				return nil
			}
			return err
		}
	}
	return g.wait(ctx, key, name, grace, run)
}

// wait runs run, which can block for good in starting the program as well as in
// reaping it, and gives up two grace periods after ctx ends.
func (g *Guard) wait(ctx context.Context, key, name string, grace time.Duration, run func() error) error {
	finished, abandoned := false, false
	done := make(chan error, 1)
	go func() {
		err := run()
		g.mu.Lock()
		finished = true
		if abandoned {
			if g.stuck[key]--; g.stuck[key] <= 0 {
				delete(g.stuck, key)
			}
		}
		g.mu.Unlock()
		done <- err
		if abandoned {
			log.Info().Str("command", name).Msg("Stuck command exited; it will be used again")
		}
	}()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	// WaitDelay releases pipes a surviving grandchild holds open after one
	// grace period. Allow a second one to return before calling this stuck.
	timer := time.NewTimer(2 * grace)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
	}
	g.mu.Lock()
	if finished {
		g.mu.Unlock()
		return <-done
	}
	abandoned = true
	if g.stuck == nil {
		g.stuck = make(map[string]int)
	}
	g.stuck[key]++
	g.mu.Unlock()
	log.Warn().Str("command", name).Msg("Command is stuck and cannot be stopped; skipping it until it exits")
	return fmt.Errorf("%w: command %s did not exit within %v after cancellation: %w", ErrAbandoned, name, 2*grace, ctx.Err())
}

func (g *Guard) isStuck(key string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stuck[key] > 0
}

func commandKey(ctx context.Context, cmd *exec.Cmd) string {
	if target, ok := ctx.Value(targetKey{}).(string); ok {
		return strings.Join([]string{cmd.Path, "target", target}, "\x00")
	}
	return strings.Join(append([]string{cmd.Path}, cmd.Args[1:]...), "\x00")
}
