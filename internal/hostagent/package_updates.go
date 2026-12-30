package hostagent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
)

const (
	packageUpdateCacheTTL = 30 * time.Minute
	// packageUpdateSlowRetry is how soon a machine that was too slow to answer is
	// asked again. The wait doubles each time, up to the cache's, because asking
	// is work for a machine that already has too much.
	packageUpdateSlowRetry   = 5 * time.Minute
	packageUpdateMaxPackages = 200
	// packageUpdateVerifyTimeout bounds all the checks after an install.
	packageUpdateVerifyTimeout = 10 * time.Minute
)

// The only APT command lines the agent runs for package updates.
//
// Dir::Bin::ischroot: APT ignores phasing when ischroot says it runs in a
// chroot, and a systemd sandbox looks like one. Without this, updates Ubuntu
// still holds back from this machine are counted, and installed, too early.
var (
	aptSimulateArgs = []string{"-s", "-o", "Debug::NoLocking=1", "-o", "Dir::Bin::ischroot=/bin/false", "upgrade"}
	aptUpdateArgs   = []string{"update"}
	aptInstallArgs  = []string{"-y", "--no-remove", "-o", "Dpkg::Options::=--force-confold", "-o", "Dir::Bin::ischroot=/bin/false", "upgrade"}
)

var (
	packageUpdateLookPath = exec.LookPath
	packageUpdateStat     = os.Stat
)

// packageUpdateManager owns both host package telemetry and the only command
// catalog allowed to mutate OS packages. Callers select a typed operation;
// package-manager commands and flags never cross the network boundary.
type packageUpdateManager struct {
	platform string
	// scope names the container this manager works in. It is part of the
	// inventory hash, so a request for one system never matches another, not
	// even on an agent too old to know about containers.
	scope       string
	now         func() time.Time
	cacheTTL    time.Duration
	run         func(context.Context, []string, string, ...string) packageUpdateCommandResult
	lookPath    func(string) (string, error)
	stat        func(string) (os.FileInfo, error)
	aptMetadata func(time.Time) (time.Time, string)
	// recordRefresh keeps the time of a complete refresh, which APT itself
	// does not. Only the machine's own manager sets it.
	recordRefresh func(time.Time) error
	// needrestartMode prepares needrestart, which restarts services after an
	// install, to leave the agent running. It returns the mode to use.
	needrestartMode func() string
	kernelInventory func(context.Context) *agentshost.KernelInventory
	// osRelease identifies the system. Only containers need it.
	osRelease func(context.Context) (id, version string)
	// staleLists says whether the package lists were never fetched or are too
	// old to tell that nothing is waiting.
	staleLists func(context.Context, time.Time) (bool, error)
	// needsRepair says whether a package is only partly installed. It answers
	// true only when it is sure.
	needsRepair func(context.Context) bool
	// restartNeeded answers for a container, whose files stat can't see. known
	// is false when the container gave no answer.
	restartNeeded  func(context.Context) (needed, known bool)
	restartAskedAt time.Time
	lease          *packageManagerLease
	// maintenance is held while packages are installed, and by the agent's
	// self-update. Restarting the agent stops the unit the install runs in.
	maintenance *sync.RWMutex
	logger      zerolog.Logger

	mu            sync.Mutex
	cached        *agentexec.HostPackageUpdateSnapshot
	cachedChanges uint64
	// slow counts the checks in a row that ran out of time.
	slow int
	// last is the cached snapshot for a reader that can't get the lease.
	last atomic.Pointer[agentexec.HostPackageUpdateSnapshot]
}

func newPackageUpdateManager(platform string, lease *packageManagerLease) *packageUpdateManager {
	return &packageUpdateManager{
		platform: strings.ToLower(strings.TrimSpace(platform)),
		now:      time.Now,
		cacheTTL: packageUpdateCacheTTL,
		run:      runPackageUpdateCommand,
		logger:   zerolog.Nop(),
		lookPath: packageUpdateLookPath,
		stat:     packageUpdateStat,
		lease:    lease,
	}
}

func (m *packageUpdateManager) Snapshot(ctx context.Context, force bool) agentexec.HostPackageUpdateSnapshot {
	if m == nil {
		return agentexec.HostPackageUpdateSnapshot{}
	}
	release, err := m.lease.acquire(ctx)
	if err != nil {
		// The package manager is in use, for example by an update in one of the
		// containers. That changes nothing about what this machine is.
		if last := m.last.Load(); last != nil {
			return cloneHostPackageUpdateSnapshot(*last)
		}
		return agentexec.HostPackageUpdateSnapshot{CheckedAt: m.currentTime(), Error: "package update inspection canceled"}
	}
	defer release()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked(ctx, force)
}

func (m *packageUpdateManager) Preflight(ctx context.Context, req agentexec.HostUpdatePayload) (bool, string) {
	if err := agentexec.ValidateHostUpdatePayload(&req); err != nil {
		return false, agentexec.ActionRefusalContractInvalid
	}
	release, err := m.lease.acquire(ctx)
	if err != nil {
		return false, agentexec.ActionRefusalPackageManagerBusy
	}
	defer release()
	m.mu.Lock()
	defer m.mu.Unlock()
	// Only what the refusals below read. In a container each further question is
	// one more process to start, and this check has seconds.
	snapshot := m.inventory(ctx, m.currentTime())
	if !snapshot.Supported {
		return false, agentexec.ActionRefusalCapabilityUnavailable
	}
	if snapshot.Error == agentshost.APTInspectionTimedOut {
		return false, agentexec.ActionRefusalPackagePreflightTimedOut
	}
	if snapshot.Error != "" {
		return false, agentexec.ActionRefusalPackagePreflightFailed
	}
	if snapshot.InventoryHash != strings.TrimSpace(req.ExpectedInventoryHash) {
		return false, agentexec.ActionRefusalPackageInventoryChanged
	}
	checked, healthy := m.checkPackageManagerHealth(ctx)
	if !checked && ctx.Err() != nil {
		return false, agentexec.ActionRefusalPackagePreflightTimedOut
	}
	if !checked || !healthy {
		return false, agentexec.ActionRefusalPackageManagerUnhealthy
	}
	return true, ""
}

func (m *packageUpdateManager) snapshotLocked(ctx context.Context, force bool) agentexec.HostPackageUpdateSnapshot {
	now := m.currentTime()
	if !force && m.cached != nil && m.cachedChanges == m.lease.changes.Load() && now.Sub(m.cached.CheckedAt) < m.keepFor() {
		if m.cached.RebootRequired && now.Sub(m.restartAskedAt) >= packageUpdateSlowRetry {
			// Somebody may have restarted it since.
			snapshot := *m.cached
			m.askRestart(ctx, now, &snapshot)
			m.storeSnapshot(snapshot)
		}
		return cloneHostPackageUpdateSnapshot(*m.cached)
	}

	snapshot := m.inventory(ctx, now)
	if !snapshot.Supported || snapshot.Error != "" {
		m.storeSnapshot(snapshot)
		return snapshot
	}
	// Bind the evidence to this simulation, never to a later heartbeat.
	if m.aptMetadata != nil && ctx.Err() == nil {
		snapshot.APTRefreshMarkerAt, snapshot.APTMetadataIssue = m.aptMetadata(snapshot.CheckedAt)
		if snapshot.UnreadableSources {
			// APT skips a source it may not read and still exits with 0.
			snapshot.APTRefreshMarkerAt, snapshot.APTMetadataIssue = time.Time{}, agentshost.APTMetadataUnverifiable
		}
	}
	// Only a locally authorised report inspector sets this callback.
	// A failed inventory must not invalidate APT counts or change action hashes.
	if m.kernelInventory != nil && ctx.Err() == nil {
		snapshot.KernelInventory = m.kernelInventory(ctx)
	}
	if m.staleLists != nil && snapshot.PendingCount == 0 {
		stale, err := m.staleLists(ctx, now)
		snapshot.StaleLists = stale
		// Nothing waits, or nobody ever looked. A report must not take the first
		// for granted. An update has just fetched the lists and does not need it.
		if err != nil && !force {
			snapshot.Error = m.inspectionError(ctx, err)
		}
	}
	// APT counts a package that was only partly installed as up to date.
	if force {
		// An install asks this itself, and the next report asks again.
		snapshot.NeedsRepair = m.cached != nil && m.cached.NeedsRepair
	} else if m.needsRepair != nil && ctx.Err() == nil {
		snapshot.NeedsRepair = m.needsRepair(ctx)
	}
	m.askRestart(ctx, now, &snapshot)
	if m.osRelease != nil && ctx.Err() == nil {
		snapshot.OSName, snapshot.OSVersion = m.osRelease(ctx)
	}
	m.storeSnapshot(snapshot)
	return cloneHostPackageUpdateSnapshot(snapshot)
}

// askRestart keeps the last answer when the container gives none.
func (m *packageUpdateManager) askRestart(ctx context.Context, now time.Time, snapshot *agentexec.HostPackageUpdateSnapshot) {
	if m.restartNeeded == nil {
		return
	}
	snapshot.RebootRequired = m.cached != nil && m.cached.RebootRequired
	if ctx.Err() != nil {
		return
	}
	m.restartAskedAt = now
	if needed, known := m.restartNeeded(ctx); known {
		snapshot.RebootRequired = needed
	}
}

// inspectionError tells a slow machine from a broken package manager. Starting
// a command in a container can take long on a busy node, and that says nothing
// about the container.
func (m *packageUpdateManager) inspectionError(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return agentshost.APTInspectionTimedOut
	}
	return agentshost.APTInspectionFailed
}

// inventory asks APT what an upgrade would install.
func (m *packageUpdateManager) inventory(ctx context.Context, now time.Time) agentexec.HostPackageUpdateSnapshot {
	snapshot := agentexec.HostPackageUpdateSnapshot{CheckedAt: now}
	if !supportsAPTPlatform(m.platform) {
		return snapshot
	}
	if _, err := m.lookPath("apt-get"); err != nil {
		return snapshot
	}

	snapshot.Supported = true
	snapshot.Manager = "apt"
	result := m.run(ctx, nil, "apt-get", aptSimulateArgs...)
	if result.err != nil || result.exitCode != 0 {
		m.logFailure("APT could not work out which updates are waiting", result)
		snapshot.Error = agentshost.APTInspectionFailed
		if m.scope != "" {
			snapshot.Error = m.inspectionError(ctx, result.err)
		}
		// Only the opted-in development collector has a metadata reader.
		if m.aptMetadata != nil {
			snapshot.APTInspectionIssue = aptInspectionIssue(result)
		}
		snapshot.RebootRequired = m.hostRebootRequired()
		return snapshot
	}

	snapshot.Packages = parseAPTSimulatedUpgrades(result.stdout)
	snapshot.PendingCount = countAPTSimulatedUpgrades(result.stdout)
	snapshot.KeptBackCount = countAPTKeptBack(result.stdout)
	snapshot.UnreadableSources = strings.Contains(result.stderr, "W: Unable to read ")
	snapshot.InventoryHash = scopedAPTUpgradeInventoryHash(m.scope, result.stdout)
	snapshot.RebootRequired = m.hostRebootRequired()
	return snapshot
}

func (m *packageUpdateManager) Apply(ctx context.Context, req agentexec.HostUpdatePayload) (result agentexec.HostUpdateResultPayload) {
	startedAt := time.Now()
	result = agentexec.HostUpdateResultPayload{
		RequestID: strings.TrimSpace(req.RequestID), ActionID: strings.TrimSpace(req.ActionID),
		ExecutionPhase: agentexec.HostUpdatePhasePreflight,
	}
	defer func() { result.Duration = time.Since(startedAt).Milliseconds() }()

	if strings.TrimSpace(req.Operation) != agentexec.HostUpdateOperationInstall {
		result.Verification = agentexec.HostUpdateVerificationInconclusive
		result.ReasonCode = agentexec.ActionRefusalContractInvalid
		result.Error = "unsupported typed host update operation"
		return result
	}
	release, err := m.lease.acquire(ctx)
	if err != nil {
		result.Verification = agentexec.HostUpdateVerificationInconclusive
		result.ReasonCode = agentexec.ActionRefusalPackageManagerBusy
		result.Error = "package manager lease unavailable"
		return result
	}
	defer release()

	m.mu.Lock()
	defer m.mu.Unlock()

	probe := m.snapshotLocked(ctx, true)
	if !probe.Supported {
		result.Before = probe
		result.After = probe
		result.Verification = agentexec.HostUpdateVerificationInconclusive
		result.ReasonCode = agentexec.ActionRefusalCapabilityUnavailable
		result.Error = "host package updates are not supported by this agent"
		return result
	}

	result.ExecutionPhase = agentexec.HostUpdatePhaseRefresh
	defer m.lease.changes.Add(1)
	refresh := m.run(ctx, nil, "apt-get", aptUpdateArgs...)
	if refresh.err != nil || refresh.exitCode != 0 {
		m.logFailure("The package lists could not be refreshed. No update was installed", refresh)
		result.Before = probe
		result.After = probe
		result.HealthChecked, result.PackageManagerHealthy = m.checkPackageManagerHealth(ctx)
		result.Verification = agentexec.HostUpdateVerificationInconclusive
		result.ReasonCode = aptRefreshRefusal(refresh)
		result.Error = "package index refresh failed"
		return result
	}

	// APT exits with 0 when it can't reach a repository, and goes on with the
	// lists it had. What it finds then is real. Finding nothing proves nothing.
	complete := !strings.Contains(refresh.stderr, "W: Failed to fetch") &&
		!strings.Contains(refresh.stderr, "Some index files failed to download")
	if !complete {
		m.logFailure("Some package lists could not be refreshed", refresh)
	} else if m.recordRefresh != nil {
		if err := m.recordRefresh(m.currentTime()); err != nil {
			m.logger.Warn().Err(err).Msg("The time of the package list refresh could not be recorded")
		}
	}

	before := m.snapshotLocked(ctx, true)
	result.Before = before
	if before.Error != "" {
		result.After = before
		result.HealthChecked, result.PackageManagerHealthy = m.checkPackageManagerHealth(ctx)
		result.Verification = agentexec.HostUpdateVerificationInconclusive
		result.ReasonCode = agentexec.ActionRefusalPackagePreflightFailed
		result.Error = "package update preflight failed"
		return result
	}
	if before.InventoryHash != strings.TrimSpace(req.ExpectedInventoryHash) {
		result.After = before
		result.HealthChecked, result.PackageManagerHealthy = m.checkPackageManagerHealth(ctx)
		result.Verification = agentexec.HostUpdateVerificationInconclusive
		result.ReasonCode = agentexec.ActionRefusalPackageInventoryChanged
		result.Error = "package update inventory changed; replan required"
		return result
	}
	if before.PendingCount == 0 {
		result.After = before
		result.HealthChecked, result.PackageManagerHealthy = m.checkPackageManagerHealth(ctx)
		if !complete {
			result.Verification = agentexec.HostUpdateVerificationInconclusive
			result.ReasonCode = aptRefreshRefusal(refresh)
			result.Error = "package index refresh was incomplete"
			return result
		}
		if !result.HealthChecked || !result.PackageManagerHealthy {
			result.Verification = agentexec.HostUpdateVerificationInconclusive
			result.ReasonCode = agentexec.ActionRefusalPackageManagerUnhealthy
			result.Error = "package manager health could not be established"
			return result
		}
		result.Success = true
		result.ExecutionPhase = agentexec.HostUpdatePhaseComplete
		result.Verification = agentexec.HostUpdateVerificationVerified
		return result
	}
	result.HealthChecked, result.PackageManagerHealthy = m.checkPackageManagerHealth(ctx)
	if !result.HealthChecked || !result.PackageManagerHealthy {
		result.After = before
		result.ExecutionPhase = agentexec.HostUpdatePhasePreflight
		result.Verification = agentexec.HostUpdateVerificationInconclusive
		result.ReasonCode = agentexec.ActionRefusalPackageManagerUnhealthy
		result.Error = "package manager health check refused installation"
		return result
	}

	if ctx.Err() != nil {
		result.After = before
		result.ExecutionPhase = agentexec.HostUpdatePhasePreflight
		result.Verification = agentexec.HostUpdateVerificationInconclusive
		result.Error = "host update canceled before mutation dispatch"
		return result
	}
	if m.maintenance != nil {
		if !m.maintenance.TryRLock() {
			result.After = before
			result.ExecutionPhase = agentexec.HostUpdatePhasePreflight
			result.Verification = agentexec.HostUpdateVerificationInconclusive
			result.ReasonCode = agentexec.ActionRefusalPackageManagerBusy
			result.Error = "the Pulse agent is updating itself"
			return result
		}
		defer m.maintenance.RUnlock()
	}
	// Stopping dpkg halfway leaves packages half installed. From here a lost
	// connection, a cancellation or the request's deadline no longer stops it.
	// The receipt keeps the result for Pulse to read afterwards, and the
	// containment's own maximum still bounds it.
	ctx = context.WithoutCancel(ctx)
	env := []string{
		"DEBIAN_FRONTEND=noninteractive",
		"APT_LISTCHANGES_FRONTEND=none",
		"NEEDRESTART_MODE=" + m.needrestart(),
	}
	result.ExecutionPhase = agentexec.HostUpdatePhaseInstall
	result.MutationStarted = true
	install := m.run(ctx, env, "apt-get", aptInstallArgs...)
	// The checks after it change nothing, so they may be stopped.
	ctx, stopChecks := context.WithTimeout(ctx, packageUpdateVerifyTimeout)
	defer stopChecks()
	if install.err != nil || install.exitCode != 0 {
		m.logFailure("Installing package updates failed", install)
		after := m.snapshotLocked(ctx, true)
		result.After = after
		result.HealthChecked, result.PackageManagerHealthy = m.checkPackageManagerHealth(ctx)
		known := after.Error == "" && result.HealthChecked && result.PackageManagerHealthy
		if known && after.InventoryHash == before.InventoryHash && !dpkgStarted(install.stdout) {
			// APT stopped before it handed anything to dpkg, for example because
			// another program holds its lock. The machine is as it was.
			result.ExecutionPhase = agentexec.HostUpdatePhasePreflight
			result.MutationStarted = false
			result.Verification = agentexec.HostUpdateVerificationInconclusive
			result.ReasonCode = aptInstallRefusal(install)
			result.Error = "package installation did not start"
			return result
		}
		if known && after.PendingCount == 0 {
			// Everything reviewed is installed. What failed came after it, such
			// as a process that a package left running.
			result.Success = true
			result.ExecutionPhase = agentexec.HostUpdatePhaseComplete
			result.Verification = agentexec.HostUpdateVerificationVerified
			return result
		}
		result.RecoveryRequired = true
		result.Verification = agentexec.HostUpdateVerificationFailed
		result.Error = "package installation failed"
		return result
	}

	result.Success = true
	result.ExecutionPhase = agentexec.HostUpdatePhaseVerify
	after := m.snapshotLocked(ctx, true)
	result.After = after
	if after.Error != "" {
		result.HealthChecked, result.PackageManagerHealthy = m.checkPackageManagerHealth(ctx)
		result.RecoveryRequired = true
		result.Verification = agentexec.HostUpdateVerificationInconclusive
		result.Error = "package installation completed but verification was inconclusive"
		return result
	}
	if after.PendingCount != 0 {
		result.HealthChecked, result.PackageManagerHealthy = m.checkPackageManagerHealth(ctx)
		result.RecoveryRequired = true
		result.Verification = agentexec.HostUpdateVerificationFailed
		result.Error = "package installation completed but updates remain pending"
		return result
	}
	result.HealthChecked, result.PackageManagerHealthy = m.checkPackageManagerHealth(ctx)
	if !result.HealthChecked || !result.PackageManagerHealthy {
		result.Verification = agentexec.HostUpdateVerificationInconclusive
		result.RecoveryRequired = true
		result.Error = "package installation completed but package manager health was not established"
		return result
	}
	result.Verification = agentexec.HostUpdateVerificationVerified
	result.ExecutionPhase = agentexec.HostUpdatePhaseComplete
	return result
}

func (m *packageUpdateManager) needrestart() string {
	if m.needrestartMode == nil {
		return "a"
	}
	return m.needrestartMode()
}

// dpkgStarted looks for the first things that dpkg prints when APT runs it.
func dpkgStarted(output string) bool {
	for line := range strings.Lines(output) {
		for _, prefix := range []string{"(Reading database", "Preparing to unpack ", "Unpacking ", "Setting up ", "Processing triggers for "} {
			if strings.HasPrefix(line, prefix) {
				return true
			}
		}
	}
	return false
}

// aptInstallRefusal says why APT installed nothing.
func aptInstallRefusal(result packageUpdateCommandResult) string {
	for _, sign := range []string{"Could not get lock", "Unable to acquire the dpkg frontend lock", "Unable to lock"} {
		if strings.Contains(result.stderr, sign) {
			return agentexec.ActionRefusalPackageManagerBusy
		}
	}
	return agentexec.ActionRefusalPackageInstallNotStarted
}

// aptRefreshRefusal names the cause of a failed refresh as a closed reason. A
// refresh can fail for several, and the first that explains the others counts.
func aptRefreshRefusal(result packageUpdateCommandResult) string {
	if reason := aptInstallRefusal(result); reason == agentexec.ActionRefusalPackageManagerBusy {
		return reason
	}
	for _, cause := range []struct {
		reason string
		signs  []string
	}{
		{agentexec.ActionRefusalPackageRefreshDiskFull, []string{"No space left on device", "enough free space"}},
		{agentexec.ActionRefusalPackageRefreshDNS, []string{"Temporary failure resolving", "Could not resolve", "Something wicked happened resolving"}},
		{agentexec.ActionRefusalPackageRefreshUnreachable, []string{"Could not connect to", "Unable to connect to", "Cannot initiate the connection", "Connection timed out", "Connection failed", "Connection refused", "Network is unreachable"}},
		{agentexec.ActionRefusalPackageRefreshRejected, []string{"does not have a Release file", "no longer has a Release file", "401  Unauthorized", "403  Forbidden", "404  Not Found"}},
		{agentexec.ActionRefusalPackageRefreshUntrusted, []string{"NO_PUBKEY", "EXPKEYSIG", "BADSIG", "is not signed", "signatures couldn't be verified", "signatures were invalid"}},
	} {
		if slices.ContainsFunc(cause.signs, func(sign string) bool { return strings.Contains(result.stderr, sign) }) {
			return cause.reason
		}
	}
	return agentexec.ActionRefusalPackageIndexRefreshFailed
}

// logFailure keeps what APT said on the machine itself. Pulse receives only a
// closed reason, since the output can name private repositories.
func (m *packageUpdateManager) logFailure(message string, result packageUpdateCommandResult) {
	output := strings.TrimSpace(result.stderr)
	if output == "" {
		output = strings.TrimSpace(result.stdout)
	}
	const limit = 2000
	if len(output) > limit {
		output = strings.ToValidUTF8(output[len(output)-limit:], "")
	}
	m.logger.Warn().Err(result.err).Int("exit_code", result.exitCode).Str("output", output).Msg(message)
}

func (m *packageUpdateManager) checkPackageManagerHealth(ctx context.Context) (checked, healthy bool) {
	if _, err := m.lookPath("dpkg"); err != nil {
		return false, false
	}
	result := m.run(ctx, nil, "dpkg", "--audit")
	if result.err != nil && result.exitCode < 0 {
		return false, false
	}
	return true, result.err == nil && result.exitCode == 0 && strings.TrimSpace(result.stdout) == ""
}

type packageUpdateCommandResult struct {
	stdout   string
	stderr   string
	exitCode int
	err      error
}

func runPackageUpdateCommand(ctx context.Context, env []string, name string, args ...string) packageUpdateCommandResult {
	return packageCommandResult(runTypedActionCommand(ctx, env, typedActionCatalogPackage, name, args...))
}

func packageCommandResult(result typedActionCommandResult) packageUpdateCommandResult {
	return packageUpdateCommandResult{
		stdout: result.stdout, stderr: result.stderr, exitCode: result.exitCode, err: result.err,
	}
}

func parseAPTSimulatedUpgrades(output string) []agentexec.HostPackageUpdate {
	updates := make([]agentexec.HostPackageUpdate, 0)
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() && len(updates) < packageUpdateMaxPackages {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "Inst ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimSpace(fields[1])
		if name == "" {
			continue
		}
		updates = append(updates, agentexec.HostPackageUpdate{
			Name:             name,
			InstalledVersion: delimitedValue(line, "[", "]"),
			AvailableVersion: firstParenthesizedField(line),
			Security:         fromSecurityArchive(line),
		})
	}
	return updates
}

// fromSecurityArchive reads where APT gets an update from, for example
// "(3.0.17 Debian-Security:12/stable-security [amd64])".
func fromSecurityArchive(line string) bool {
	_, origin, _ := strings.Cut(line, "(")
	return strings.Contains(strings.ToLower(origin), "security")
}

func countAPTSimulatedUpgrades(output string) int {
	count := 0
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "Inst ") && len(strings.Fields(line)) >= 2 {
			count++
		}
	}
	return count
}

// countAPTKeptBack reads the end of APT's summary, for example "1 upgraded,
// 0 newly installed, 0 to remove and 3 not upgraded.". These are updates that
// are pinned, still being phased in, or need a package that isn't installed.
func countAPTKeptBack(output string) int {
	for line := range strings.Lines(output) {
		rest, found := strings.CutSuffix(strings.TrimSpace(line), " not upgraded.")
		if !found || !strings.Contains(rest, " upgraded, ") {
			continue
		}
		if count, err := strconv.Atoi(rest[strings.LastIndex(rest, " ")+1:]); err == nil && count > 0 {
			return count
		}
	}
	return 0
}

func aptUpgradeInventoryHash(output string) string {
	return scopedAPTUpgradeInventoryHash("", output)
}

func scopedAPTUpgradeInventoryHash(scope, output string) string {
	lines := make([]string, 0)
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "Inst ") && len(strings.Fields(line)) >= 2 {
			lines = append(lines, line)
		}
	}
	sort.Strings(lines)
	if scope != "" {
		lines = append([]string{scope}, lines...)
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func delimitedValue(value, start, end string) string {
	startIndex := strings.Index(value, start)
	if startIndex < 0 {
		return ""
	}
	remainder := value[startIndex+len(start):]
	endIndex := strings.Index(remainder, end)
	if endIndex < 0 {
		return ""
	}
	return strings.TrimSpace(remainder[:endIndex])
}

func firstParenthesizedField(value string) string {
	start := strings.Index(value, "(")
	if start < 0 {
		return ""
	}
	remainder := strings.TrimSpace(value[start+1:])
	if end := strings.IndexAny(remainder, " )"); end >= 0 {
		return strings.TrimSpace(remainder[:end])
	}
	return strings.TrimSuffix(remainder, ")")
}

func (m *packageUpdateManager) hostRebootRequired() bool {
	if m == nil || m.stat == nil {
		return false
	}
	_, err := m.stat("/var/run/reboot-required")
	return err == nil
}

func (m *packageUpdateManager) currentTime() time.Time {
	if m != nil && m.now != nil {
		return m.now().UTC()
	}
	return time.Now().UTC()
}

func (m *packageUpdateManager) storeSnapshot(snapshot agentexec.HostPackageUpdateSnapshot) {
	m.cachedChanges = m.lease.changes.Load()
	copy := cloneHostPackageUpdateSnapshot(snapshot)
	m.cached = &copy
	m.last.Store(&copy)
	if snapshot.Error == agentshost.APTInspectionTimedOut {
		m.slow++
	} else {
		m.slow = 0
	}
}

// keepFor is how long the cached snapshot stands.
func (m *packageUpdateManager) keepFor() time.Duration {
	if m.slow == 0 {
		if m.cached != nil && m.cached.NeedsRepair {
			// Another install may be running now, or somebody is repairing it.
			return packageUpdateSlowRetry
		}
		return m.cacheTTL
	}
	wait := packageUpdateSlowRetry
	for range m.slow - 1 {
		if wait >= m.cacheTTL {
			break
		}
		wait *= 2
	}
	return min(wait, m.cacheTTL)
}

func cloneHostPackageUpdateSnapshot(snapshot agentexec.HostPackageUpdateSnapshot) agentexec.HostPackageUpdateSnapshot {
	snapshot.Packages = append([]agentexec.HostPackageUpdate(nil), snapshot.Packages...)
	snapshot.KernelInventory = snapshot.KernelInventory.Clone()
	return snapshot
}
