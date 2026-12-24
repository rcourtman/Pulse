package hostagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentstate"
	"github.com/rcourtman/pulse-go-rewrite/internal/hostmetrics"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/sensors"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	gohost "github.com/shirou/gopsutil/v4/host"
)

// SystemCollector abstracts system-level information gathering for testability.
type SystemCollector interface {
	HostInfo(ctx context.Context) (*gohost.InfoStat, error)
	HostUptime(ctx context.Context) (uint64, error)
	Metrics(ctx context.Context, exclude []string) (hostmetrics.Snapshot, error)
	SensorsLocal(ctx context.Context) (string, error)
	SensorsParse(jsonStr string) (*sensors.TemperatureData, error)
	SensorsPower(ctx context.Context) (*sensors.PowerData, error)
	RAIDArrays(ctx context.Context) ([]agentshost.RAIDArray, error)
	UnraidStorage(ctx context.Context) (*agentshost.UnraidStorage, error)
	CephStatus(ctx context.Context) (*CephClusterStatus, error)
	SMARTLocal(ctx context.Context, exclude []string, unraid *agentshost.UnraidStorage) ([]DiskSMART, error)
	Now() time.Time
	GOOS() string
	ReadFile(name string) ([]byte, error)
	NetInterfaces() ([]net.Interface, error)
	Hostname() (string, error)
	LookupIP(host string) ([]net.IP, error)
	DialTimeout(network, address string, timeout time.Duration) (net.Conn, error)
	Stat(name string) (os.FileInfo, error)
	MkdirAll(path string, perm os.FileMode) error
	Chmod(name string, mode os.FileMode) error
	WriteFile(filename string, data []byte, perm os.FileMode) error
	CommandCombinedOutput(ctx context.Context, name string, arg ...string) (string, error)
	LookPath(file string) (string, error)
}

type diskFilterMetricsCollector interface {
	MetricsWithDiskFilters(ctx context.Context, exclude, include []string) (hostmetrics.Snapshot, error)
}

func collectMetricsWithDiskFilters(ctx context.Context, collector SystemCollector, exclude, include []string) (hostmetrics.Snapshot, error) {
	if filtered, ok := collector.(diskFilterMetricsCollector); ok {
		return filtered.MetricsWithDiskFilters(ctx, exclude, include)
	}
	return collector.Metrics(ctx, exclude)
}

// snapshotIOCountersCollectedAt carries the snapshot's counter read time onto
// the wire, absent when the collector did not stamp one.
func snapshotIOCountersCollectedAt(snapshot hostmetrics.Snapshot) *time.Time {
	if snapshot.IOCountersCollectedAt.IsZero() {
		return nil
	}
	collectedAt := snapshot.IOCountersCollectedAt.UTC()
	return &collectedAt
}

// NewDefaultCollector returns a SystemCollector that uses real OS calls.
func NewDefaultCollector() SystemCollector {
	return &defaultCollector{}
}

const defaultCommandCancelReapGrace = 2 * time.Second

var (
	errCommandWaitAbandoned = errors.New("command did not exit after cancellation")
	errCommandWedged        = errors.New("command previously hung after cancellation and has not exited")
)

type defaultCollector struct {
	metrics         hostmetrics.Collector
	cancelReapGrace time.Duration
	wedgedMu        sync.Mutex
	wedgedCommands  map[string]int
}

// hostInfoWithContext and recoverHostInfo are seams so the Windows host-ID
// recovery can be exercised from a non-Windows test binary.
var (
	hostInfoWithContext = gohost.InfoWithContext
	recoverHostInfo     = recoverWindowsHostInfo
)

func (c *defaultCollector) HostInfo(ctx context.Context) (*gohost.InfoStat, error) {
	info, err := hostInfoWithContext(ctx)
	if err == nil {
		return info, nil
	}
	if recovered := recoverHostInfo(ctx); recovered != nil {
		return recovered, nil
	}
	return nil, err
}

func (c *defaultCollector) HostUptime(ctx context.Context) (uint64, error) {
	return gohost.UptimeWithContext(ctx)
}

func (c *defaultCollector) Metrics(ctx context.Context, exclude []string) (hostmetrics.Snapshot, error) {
	return c.metrics.Collect(ctx, exclude)
}

func (c *defaultCollector) MetricsWithDiskFilters(ctx context.Context, exclude, include []string) (hostmetrics.Snapshot, error) {
	return c.metrics.CollectWithDiskFilters(ctx, exclude, include)
}

func (c *defaultCollector) SensorsLocal(ctx context.Context) (string, error) {
	return sensors.CollectLocal(ctx)
}

func (c *defaultCollector) SensorsParse(jsonStr string) (*sensors.TemperatureData, error) {
	return sensors.Parse(jsonStr)
}

func (c *defaultCollector) SensorsPower(ctx context.Context) (*sensors.PowerData, error) {
	return sensors.CollectPower(ctx)
}

func (c *defaultCollector) RAIDArrays(ctx context.Context) ([]agentshost.RAIDArray, error) {
	return CollectRAIDArrays(ctx)
}

func (c *defaultCollector) UnraidStorage(ctx context.Context) (*agentshost.UnraidStorage, error) {
	return CollectUnraidStorage(ctx, c)
}

func (c *defaultCollector) CephStatus(ctx context.Context) (*CephClusterStatus, error) {
	return CollectCeph(ctx)
}

func (c *defaultCollector) SMARTLocal(ctx context.Context, exclude []string, unraid *agentshost.UnraidStorage) ([]DiskSMART, error) {
	return CollectSMARTLocalWithUnraid(ctx, exclude, unraid)
}

func (c *defaultCollector) Now() time.Time {
	return time.Now().UTC()
}

func (c *defaultCollector) GOOS() string {
	return runtime.GOOS
}

func (c *defaultCollector) ReadFile(name string) ([]byte, error) {
	return os.ReadFile(name)
}

// ReadPrivateStateFile bounds saved startup authority without limiting ordinary
// system/proc reads or changing SystemCollector's injected filesystem interface.
func (c *defaultCollector) ReadPrivateStateFile(name string) ([]byte, error) {
	return agentstate.ReadFile(name)
}

func (c *defaultCollector) NetInterfaces() ([]net.Interface, error) {
	return net.Interfaces()
}

func (c *defaultCollector) Hostname() (string, error) {
	return os.Hostname()
}

func (c *defaultCollector) LookupIP(host string) ([]net.IP, error) {
	return net.LookupIP(host)
}

func (c *defaultCollector) DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout(network, address, timeout)
}

func (c *defaultCollector) Stat(name string) (os.FileInfo, error) {
	return os.Stat(name)
}

func (c *defaultCollector) MkdirAll(path string, perm os.FileMode) error {
	return os.MkdirAll(path, perm)
}

func (c *defaultCollector) Chmod(name string, mode os.FileMode) error {
	return os.Chmod(name, mode)
}

func (c *defaultCollector) WriteFile(filename string, data []byte, perm os.FileMode) error {
	return os.WriteFile(filename, data, perm)
}

// WritePrivateStateFile publishes a complete owner-only file without truncating
// its predecessor or writing through an existing destination link. Other system
// files retain WriteFile's existing semantics.
func (c *defaultCollector) WritePrivateStateFile(filename string, data []byte) error {
	// The caller has created the configured state directory. It may be a link
	// to relocated storage, which agent persistence has always supported. Resolve
	// only its directory: resolving filename itself would follow a destination
	// link and publish the credential over an unrelated file instead of replacing
	// the link. Keep the shared storage helper's stricter directory policy intact.
	dir, err := filepath.EvalSymlinks(filepath.Dir(filename))
	if err != nil {
		return err
	}
	return securityutil.WriteSecureStorageFile(filepath.Join(dir, filepath.Base(filename)), data, 0700, 0600)
}

func writePrivateAgentState(collector SystemCollector, filename string, data []byte) error {
	// Keep SystemCollector source-compatible with existing injected collectors.
	// The production collector owns secure publication; custom collectors retain
	// control over their filesystem implementation, as they do for ordinary writes.
	if writer, ok := collector.(interface {
		WritePrivateStateFile(string, []byte) error
	}); ok {
		return writer.WritePrivateStateFile(filename, data)
	}
	return collector.WriteFile(filename, data, 0600)
}

func (c *defaultCollector) CommandCombinedOutput(ctx context.Context, name string, arg ...string) (string, error) {
	output := &lockedCombinedBuffer{}
	err := c.runCommandCombinedOutput(ctx, output, name, arg...)
	if errors.Is(err, errCommandWaitAbandoned) || errors.Is(err, errCommandWedged) {
		return "", err
	}
	return output.String(), err
}

func (c *defaultCollector) CommandCombinedOutputLimited(
	ctx context.Context,
	maxBytes int,
	name string,
	arg ...string,
) (string, error) {
	if maxBytes <= 0 {
		return "", fmt.Errorf("command output limit must be positive")
	}
	output := &limitedCombinedBuffer{limit: maxBytes}
	err := c.runCommandCombinedOutput(ctx, output, name, arg...)
	if errors.Is(err, errCommandWaitAbandoned) || errors.Is(err, errCommandWedged) {
		return "", err
	}
	if output.Exceeded() {
		return output.String(), fmt.Errorf("command output exceeds %d bytes", maxBytes)
	}
	return output.String(), err
}

func (c *defaultCollector) commandCancelGrace() time.Duration {
	if c.cancelReapGrace > 0 {
		return c.cancelReapGrace
	}
	return defaultCommandCancelReapGrace
}

// commandInvocationKey identifies one exact command line. Arguments are part of
// the key so that one stuck ssh read does not stop reads from other hosts.
func commandInvocationKey(name string, arg ...string) string {
	return strings.Join(append([]string{name}, arg...), "\x00")
}

func (c *defaultCollector) isCommandWedged(key string) bool {
	c.wedgedMu.Lock()
	defer c.wedgedMu.Unlock()
	return c.wedgedCommands[key] > 0
}

func (c *defaultCollector) incrementWedgedLocked(key string) {
	if c.wedgedCommands == nil {
		c.wedgedCommands = make(map[string]int)
	}
	c.wedgedCommands[key]++
}

func (c *defaultCollector) decrementWedgedLocked(key string) {
	if c.wedgedCommands == nil {
		return
	}
	if c.wedgedCommands[key] <= 1 {
		delete(c.wedgedCommands, key)
		return
	}
	c.wedgedCommands[key]--
}

func (c *defaultCollector) runCommandCombinedOutput(
	ctx context.Context,
	output io.Writer,
	name string,
	arg ...string,
) error {
	key := commandInvocationKey(name, arg...)
	if c.isCommandWedged(key) {
		return fmt.Errorf("%w: %s", errCommandWedged, name)
	}

	grace := c.commandCancelGrace()
	cmd := exec.CommandContext(ctx, name, arg...)
	cmd.Stdout = output
	cmd.Stderr = output
	cmd.WaitDelay = grace

	if err := cmd.Start(); err != nil {
		return err
	}
	err := c.waitCommandWithGrace(ctx, key, name, grace, cmd.Wait)
	if errors.Is(err, exec.ErrWaitDelay) {
		// The command itself succeeded; only a child it left behind still held
		// the output open.
		return nil
	}
	return err
}

// waitCommandWithGrace prevents an un-reapable child process (such as a process
// stuck in kernel uninterruptible sleep or a recursive-fault zombie after a GPU
// driver Oops) from blocking the host report loop forever in waitid after SIGKILL.
func (c *defaultCollector) waitCommandWithGrace(
	ctx context.Context,
	key string,
	name string,
	grace time.Duration,
	waitFn func() error,
) error {
	type waitState struct {
		finished  bool
		abandoned bool
	}
	state := &waitState{}
	waitCh := make(chan error, 1)

	go func() {
		err := waitFn()
		c.wedgedMu.Lock()
		state.finished = true
		if state.abandoned {
			c.decrementWedgedLocked(key)
		}
		c.wedgedMu.Unlock()
		waitCh <- err
	}()

	select {
	case err := <-waitCh:
		return err
	case <-ctx.Done():
		// cmd.WaitDelay releases pipes a surviving grandchild holds open after one
		// grace period. Allow it a second one to return before calling this stuck.
		timer := time.NewTimer(2 * grace)
		defer timer.Stop()
		select {
		case err := <-waitCh:
			return err
		case <-timer.C:
			c.wedgedMu.Lock()
			if state.finished {
				c.wedgedMu.Unlock()
				return <-waitCh
			}
			state.abandoned = true
			c.incrementWedgedLocked(key)
			c.wedgedMu.Unlock()
			return fmt.Errorf("%w: command %s did not exit within %v after cancellation: %w", errCommandWaitAbandoned, name, 2*grace, ctx.Err())
		}
	}
}

type lockedCombinedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedCombinedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedCombinedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func (c *defaultCollector) LookPath(file string) (string, error) {
	return exec.LookPath(file)
}

// limitedCombinedBuffer bounds memory while preserving CombinedOutput-like
// capture of stdout and stderr. Writes beyond the limit are accepted and
// discarded so the child can exit normally or be stopped by its context.
type limitedCombinedBuffer struct {
	mu       sync.Mutex
	buffer   bytes.Buffer
	limit    int
	exceeded bool
}

func (b *limitedCombinedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	originalLength := len(p)
	remaining := b.limit - b.buffer.Len()
	if remaining > 0 {
		if remaining < len(p) {
			_, _ = b.buffer.Write(p[:remaining])
		} else {
			_, _ = b.buffer.Write(p)
		}
	}
	if originalLength > remaining {
		b.exceeded = true
	}
	return originalLength, nil
}

func (b *limitedCombinedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func (b *limitedCombinedBuffer) Exceeded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.exceeded
}
