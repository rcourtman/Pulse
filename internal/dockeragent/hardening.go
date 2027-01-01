package dockeragent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"
)

const (
	dockerInfoCallTimeout          = 8 * time.Second
	dockerContainerListCallTimeout = 20 * time.Second
	dockerInventoryCallTimeout     = 20 * time.Second
	// dockerStorageUsageRefreshInterval separates Docker's expensive full
	// system-df scan from the 30-second live telemetry cadence. Appliance
	// daemons such as Synology DSM may traverse every stopped container layer
	// for this call, so immediate repetition can saturate dockerd (#1729).
	dockerStorageUsageRefreshInterval = 15 * time.Minute
	// dockerStorageUsageMaxBackoff caps the wait after scans that timed out.
	// Giving up on a scan does not stop it: dockerd can keep walking layers for
	// minutes, so a host too slow to finish one pays for each attempt and gets
	// no sizes back (#1729).
	dockerStorageUsageMaxBackoff = 12 * time.Hour
	// dockerInactiveInspectRefreshInterval keeps immutable container detail off
	// the live telemetry cadence. A stopped-container-heavy NAS otherwise pays
	// one /containers/{id}/json request per historical container every 30
	// seconds even though only running/paused containers need live state and
	// stats. Summary changes invalidate the entry immediately; this ceiling
	// bounds staleness for out-of-band network changes (#1729).
	dockerInactiveInspectRefreshInterval = 15 * time.Minute
	// dockerContainerSizeRefreshInterval spaces out inspects that ask for a
	// container's size. Docker walks its files for each one (#1729).
	dockerContainerSizeRefreshInterval = 15 * time.Minute
	// dockerLocalImageRefreshInterval bounds how long the digests read from an
	// image are reused. A change seen in the image list ends it sooner.
	dockerLocalImageRefreshInterval = 15 * time.Minute
	// dockerInventoryRetryInterval is the first wait after an image, volume or
	// network list timed out. It doubles up to dockerInventoryMaxBackoff.
	dockerInventoryRetryInterval = time.Minute
	dockerInventoryMaxBackoff    = 15 * time.Minute
	dockerSwarmListCallTimeout   = 20 * time.Second
	dockerCleanupCallTimeout     = 15 * time.Second
	dockerUpdateCallTimeout      = 2 * time.Minute
	// dockerImagePullTimeout bounds the image download inside an update. A
	// multi-gigabyte image on a slow link outlasts the per-call timeout, and
	// a cut-off pull must fail the update rather than recreate the container
	// on the old image. It stays well inside dockerUpdateOverallTimeout so the
	// stop, recreate and health wait still fit.
	dockerImagePullTimeout      = 8 * time.Minute
	dockerUpdateOverallTimeout  = 15 * time.Minute
	dockerUpdateRollbackTimeout = 60 * time.Second
	// Layers can finish many times a second, and each report is a log line
	// and a message to the server.
	pullProgressInterval = 2 * time.Second

	// dockerCollectCycleTimeout bounds one whole collection cycle
	// (buildReport). Every docker call inside the cycle already carries its
	// own per-call timeout, so a healthy cycle finishes in seconds; this
	// ceiling only trips when a call stalls without its deadline aborting it
	// (observed once on 2026-07-17: a DiskUsage roundtrip parked 6+ minutes
	// on a colima daemon with the 20s per-call deadline never firing).
	dockerCollectCycleTimeout = 5 * time.Minute

	// dockerCollectWatchdogGrace is how long past dockerCollectCycleTimeout
	// the watchdog waits before concluding that the cycle context deadline
	// failed to abort the cycle and dumping goroutines for diagnosis.
	dockerCollectWatchdogGrace = 30 * time.Second

	dockerCallRetryAttempts = 2
	dockerRetryBaseDelay    = 200 * time.Millisecond
)

var errCollectorRuntimeBoundaryChanged = errors.New("collector rootless runtime boundary changed")

// startCollectCycleWatchdog arms an independent timer that fires only if a
// collection cycle is still running after budget. The cycle context deadline
// should abort the cycle well before then, so the watchdog firing means
// context cancellation was swallowed or a runtime timer was lost; it logs the
// full goroutine stack so a recurrence of the 2026-07-17 stall is diagnosable
// in the field. The returned stop function must be called when the cycle ends.
func startCollectCycleWatchdog(logger zerolog.Logger, budget time.Duration) (stop func()) {
	done := make(chan struct{})
	go func() {
		timer := time.NewTimer(budget)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			buf := make([]byte, 64*1024)
			n := runtime.Stack(buf, true)
			logger.Error().
				Dur("budget", budget).
				Str("goroutines", string(buf[:n])).
				Msg("Docker collect cycle still running past its watchdog budget; the cycle context deadline did not abort it")
		}
	}()
	return func() { close(done) }
}

func dockerCallWithRetry[T any](ctx context.Context, timeout time.Duration, call func(context.Context) (T, error)) (T, error) {
	return dockerCallWithRetryAttempts(ctx, timeout, dockerCallRetryAttempts, call)
}

func dockerCallWithRetryAttempts[T any](ctx context.Context, timeout time.Duration, attempts int, call func(context.Context) (T, error)) (T, error) {
	var zero T

	if attempts < 1 {
		attempts = 1
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}

		callCtx, cancel := context.WithTimeout(ctx, timeout)
		value, err := call(callCtx)
		cancel()
		if err == nil {
			return value, nil
		}

		lastErr = err
		if !isTransientDockerError(err) || attempt == attempts {
			break
		}

		delay := dockerRetryBaseDelay * time.Duration(attempt)
		if !waitForRetry(ctx, delay) {
			if err := ctx.Err(); err != nil {
				return zero, err
			}
			break
		}
	}

	return zero, lastErr
}

// dockerCollectCall is dockerCallWithRetry for the calls a report makes. It
// does not repeat a call that timed out: dockerd can still be working on the
// first one, and asking again doubles the load (#1729).
func dockerCollectCall[T any](ctx context.Context, timeout time.Duration, attempts int, call func(context.Context) (T, error)) (T, error) {
	for attempt := 1; ; attempt++ {
		value, err := dockerCallWithRetryAttempts(ctx, timeout, 1, func(callCtx context.Context) (T, error) {
			value, err := call(callCtx)
			// The Docker client drops the cause when the deadline passes while
			// it reads the body of some answers.
			if err != nil && !errors.Is(err, context.DeadlineExceeded) && errors.Is(callCtx.Err(), context.DeadlineExceeded) {
				err = fmt.Errorf("%w: %w", err, context.DeadlineExceeded)
			}
			return value, err
		})
		if err == nil || attempt >= attempts || errors.Is(err, context.DeadlineExceeded) ||
			!isTransientDockerError(err) || !waitForRetry(ctx, dockerRetryBaseDelay*time.Duration(attempt)) {
			return value, err
		}
	}
}

// inventoryListCache holds the last complete list of one kind of Docker object
// for the time a slow daemon is given to recover.
type inventoryListCache[T any] struct {
	last     []T
	timeouts int // lists in a row that timed out
	nextTry  time.Time
}

// collectInventoryList reads one list. After a timeout it keeps reporting the
// last complete list and waits longer each time before it asks again. Without
// one it returns an error, so an unread list is never taken for an empty one.
func collectInventoryList[T any](ctx context.Context, logger zerolog.Logger, kind string, cache *inventoryListCache[T], call func(context.Context) ([]T, error)) ([]T, error) {
	if time.Now().Before(cache.nextTry) {
		if cache.last == nil {
			return nil, fmt.Errorf("docker has not listed its %s in time yet; trying again at %s", kind, cache.nextTry.Format(time.TimeOnly))
		}
		return cache.last, nil
	}
	list, err := dockerCollectCall(ctx, dockerInventoryCallTimeout, dockerCallRetryAttempts, call)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		wait := dockerDoublingWait(dockerInventoryRetryInterval, dockerInventoryMaxBackoff, cache.timeouts)
		cache.timeouts++
		cache.nextTry = time.Now().Add(wait)
		logger.Warn().Err(annotateDockerConnectionError(err)).
			Msgf("Docker did not list its %s in time; keeping the last list and trying again in %s", kind, wait)
		if cache.last == nil {
			return nil, annotateDockerConnectionError(err)
		}
		return cache.last, nil
	}
	if err != nil {
		return nil, annotateDockerConnectionError(err)
	}
	*cache = inventoryListCache[T]{last: list}
	return list, nil
}

// dockerDoublingWait doubles base for each earlier timeout in a row, up to
// limit. The first timeout keeps base, so one slow moment costs little.
func dockerDoublingWait(base, limit time.Duration, earlierTimeouts int) time.Duration {
	wait := base
	for ; earlierTimeouts > 0 && wait < limit; earlierTimeouts-- {
		wait *= 2
	}
	return min(wait, limit)
}

func waitForRetry(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return true
	}

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func annotateDockerConnectionError(err error) error {
	if err == nil {
		return nil
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("docker daemon request timed out; check daemon responsiveness and host load: %w", err)
	}

	if isDockerDaemonUnavailable(err) {
		return fmt.Errorf("docker daemon unavailable; verify daemon is running and socket permissions are correct: %w", err)
	}

	return err
}

func isTransientDockerError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}

	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return true
		}
		type temporary interface {
			Temporary() bool
		}
		if te, ok := any(netErr).(temporary); ok && te.Temporary() {
			return true
		}
	}

	for _, transientErrno := range []error{
		syscall.ECONNREFUSED,
		syscall.ECONNRESET,
		syscall.EPIPE,
		syscall.ENOENT,
		syscall.ENETDOWN,
		syscall.ENETUNREACH,
		syscall.EHOSTUNREACH,
		syscall.ETIMEDOUT,
	} {
		if errors.Is(err, transientErrno) {
			return true
		}
	}

	lower := strings.ToLower(err.Error())
	for _, marker := range []string{
		"cannot connect to the docker daemon",
		"is the docker daemon running",
		"connection refused",
		"connection reset by peer",
		"broken pipe",
		"timeout",
		"timed out",
		"no such file or directory",
		"error during connect",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}

	return false
}

func isDockerDaemonUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errCollectorRuntimeBoundaryChanged) {
		return true
	}

	for _, unavailableErrno := range []error{
		syscall.EACCES,
		syscall.EPERM,
		syscall.ECONNREFUSED,
		syscall.ECONNRESET,
		syscall.EPIPE,
		syscall.ENOENT,
		syscall.ENETDOWN,
		syscall.ENETUNREACH,
		syscall.EHOSTUNREACH,
		syscall.ETIMEDOUT,
	} {
		if errors.Is(err, unavailableErrno) {
			return true
		}
	}

	lower := strings.ToLower(err.Error())
	for _, marker := range []string{
		"cannot connect to the docker daemon",
		"is the docker daemon running",
		"permission denied",
		"operation not permitted",
		"connection refused",
		"connection reset by peer",
		"broken pipe",
		"no such file or directory",
		"error during connect",
		"dial unix",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}

	return false
}
