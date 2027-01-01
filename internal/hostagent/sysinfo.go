package hostagent

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentstate"
	"github.com/rcourtman/pulse-go-rewrite/internal/boundedexec"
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

type defaultCollector struct {
	metrics  hostmetrics.Collector
	commands boundedexec.Guard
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

// A saved identity is reusable only in the form WritePrivateStateFile
// publishes. A relocated directory is supported, a linked file is not.
// Windows file modes do not represent the permissions of an NTFS path.
func (c *defaultCollector) readPublishedStateFile(name string) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, agentstate.ErrNotRegular
	}
	if runtime.GOOS != "windows" {
		dir, err := os.Stat(filepath.Dir(name))
		if err != nil {
			return nil, err
		}
		if info.Mode().Perm() != 0600 || dir.Mode().Perm() != 0700 {
			return nil, os.ErrPermission
		}
	}
	return c.ReadPrivateStateFile(name)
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
	if boundedexec.Unfinished(err) {
		return "", err
	}
	return output.String(), err
}

// CommandStdout returns only what a successful command printed as its answer.
// A failed command also returns its stderr, which says why.
func (c *defaultCollector) CommandStdout(ctx context.Context, name string, arg ...string) (string, error) {
	stdout, combined := &lockedCombinedBuffer{}, &lockedCombinedBuffer{}
	cmd := exec.CommandContext(ctx, name, arg...)
	cmd.Stdout = io.MultiWriter(stdout, combined)
	cmd.Stderr = combined
	err := c.commands.Run(ctx, cmd)
	if boundedexec.Unfinished(err) {
		return "", err
	}
	if err != nil {
		return combined.String(), err
	}
	return stdout.String(), nil
}

// commandStdout keeps warnings out of output that is parsed. Perl tools such as
// pvesh print them to stderr on a working host, for one when the configured
// locale is not installed. Custom collectors without the separate read keep
// their combined one.
func commandStdout(ctx context.Context, collector SystemCollector, name string, arg ...string) (string, error) {
	if separate, ok := collector.(interface {
		CommandStdout(context.Context, string, ...string) (string, error)
	}); ok {
		return separate.CommandStdout(ctx, name, arg...)
	}
	return collector.CommandCombinedOutput(ctx, name, arg...)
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
	if boundedexec.Unfinished(err) {
		return "", err
	}
	if output.Exceeded() {
		return output.String(), fmt.Errorf("command output exceeds %d bytes", maxBytes)
	}
	return output.String(), err
}

func (c *defaultCollector) runCommandCombinedOutput(
	ctx context.Context,
	output io.Writer,
	name string,
	arg ...string,
) error {
	cmd := exec.CommandContext(ctx, name, arg...)
	cmd.Stdout = output
	cmd.Stderr = output
	return c.commands.Run(ctx, cmd)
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
