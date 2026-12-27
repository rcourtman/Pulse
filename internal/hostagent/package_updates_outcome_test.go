package hostagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
)

// aptScript answers the agent's APT commands. waiting is what a simulation
// prints before and after the install.
type aptScript struct {
	before, after string
	refresh       packageUpdateCommandResult
	install       packageUpdateCommandResult
	audit         string
	installed     bool
	installEnv    []string
}

func (a *aptScript) manager() *packageUpdateManager {
	m := newPackageUpdateManager("linux", newPackageManagerLease())
	m.lookPath = func(name string) (string, error) { return "/fake/" + name, nil }
	m.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	m.run = func(_ context.Context, env []string, name string, args ...string) packageUpdateCommandResult {
		switch joined := strings.Join(args, " "); {
		case name == "dpkg":
			if a.installed {
				return packageUpdateCommandResult{stdout: a.audit}
			}
			return packageUpdateCommandResult{}
		case joined == "update":
			return a.refresh
		case strings.HasPrefix(joined, "-s "):
			if a.installed {
				return packageUpdateCommandResult{stdout: a.after}
			}
			return packageUpdateCommandResult{stdout: a.before}
		default:
			a.installed, a.installEnv = true, env
			return a.install
		}
	}
	return m
}

func (a *aptScript) apply(t *testing.T, m *packageUpdateManager) agentexec.HostUpdateResultPayload {
	t.Helper()
	req := agentexec.HostUpdatePayload{
		RequestID: "a.dispatch.1", ActionID: "a", Operation: agentexec.HostUpdateOperationInstall,
		ExpectedInventoryHash: aptUpgradeInventoryHash(a.before),
	}
	result := m.Apply(context.Background(), req)
	if err := agentexec.ValidateHostUpdateResultForRequest(req, result); err != nil {
		t.Fatalf("Pulse would refuse this result: %v\n%#v", err, result)
	}
	return result
}

const oneAPTUpdate = "Inst openssl [1.0] (1.1 repo [amd64])\n"

func TestPackageInstallThatNeverStartedChangedNothing(t *testing.T) {
	failed := func(stdout, stderr string) packageUpdateCommandResult {
		return packageUpdateCommandResult{stdout: stdout, stderr: stderr, exitCode: 100, err: errors.New("exit status 100")}
	}
	for name, test := range map[string]struct {
		install packageUpdateCommandResult
		audit   string
		reason  string
		started bool
	}{
		"locked by another program": {
			install: failed("", "E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 812 (unattended-upgr)\n"),
			reason:  agentexec.ActionRefusalPackageManagerBusy,
		},
		"download failed": {
			install: failed("Err:1 http://repo openssl\n", "E: Unable to fetch some archives\n"),
			reason:  agentexec.ActionRefusalPackageInstallNotStarted,
		},
		"disk full": {
			install: failed("", "E: You don't have enough free space in /var/cache/apt/archives/.\n"),
			reason:  agentexec.ActionRefusalPackageInstallNotStarted,
		},
		// Its scripts ran, so nobody can say that nothing changed.
		"package script failed": {install: failed("(Reading database ... 100 files)\nPreparing to unpack openssl\n", "E: Sub-process returned an error\n"), started: true},
		"dpkg left unhealthy":   {install: failed("", "E: something\n"), audit: "openssl is half configured", started: true},
	} {
		t.Run(name, func(t *testing.T) {
			script := &aptScript{before: oneAPTUpdate, after: oneAPTUpdate, install: test.install, audit: test.audit}
			result := script.apply(t, script.manager())
			if result.Success || result.MutationStarted != test.started || result.RecoveryRequired != test.started || result.ReasonCode != test.reason {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestPackageInstallIsVerifiedWhenEverythingIsInstalled(t *testing.T) {
	script := &aptScript{before: oneAPTUpdate, install: packageUpdateCommandResult{
		stdout: "(Reading database ... 100 files)\nSetting up openssl (1.1)\n", exitCode: -1, err: errTypedActionContainmentIndeterminate,
	}}
	if result := script.apply(t, script.manager()); !result.Success || result.Verification != agentexec.HostUpdateVerificationVerified || result.RecoveryRequired {
		t.Fatalf("result = %#v", result)
	}
}

func TestPackageRefreshThatMissedARepository(t *testing.T) {
	missed := packageUpdateCommandResult{stderr: "W: Failed to fetch http://repo/InRelease  Something new\n" +
		"W: Some index files failed to download. They have been ignored, or old ones used instead.\n"}
	for name, test := range map[string]struct {
		before    string
		refresh   packageUpdateCommandResult
		success   bool
		reason    string
		refreshed bool
	}{
		"nothing found proves nothing": {refresh: missed, reason: agentexec.ActionRefusalPackageIndexRefreshFailed},
		"what it found is installed":   {before: oneAPTUpdate, refresh: missed, success: true},
		"complete and nothing found":   {success: true, refreshed: true},
	} {
		t.Run(name, func(t *testing.T) {
			script := &aptScript{before: test.before, refresh: test.refresh}
			m := script.manager()
			refreshed := false
			m.recordRefresh = func(time.Time) error { refreshed = true; return nil }
			result := script.apply(t, m)
			if result.Success != test.success || result.ReasonCode != test.reason || refreshed != test.refreshed {
				t.Fatalf("refreshed = %t, result = %#v", refreshed, result)
			}
		})
	}
}

func TestPackageRefreshSaysWhyItFailed(t *testing.T) {
	for stderr, want := range map[string]string{
		"W: Failed to fetch http://deb.example/InRelease  Temporary failure resolving 'deb.example'\n":                                                              agentexec.ActionRefusalPackageRefreshDNS,
		"W: Failed to fetch http://deb.example/InRelease  Could not connect to deb.example:80 (192.0.2.1), connection timed out\n":                                  agentexec.ActionRefusalPackageRefreshUnreachable,
		"E: Failed to fetch https://deb.example/InRelease  401  Unauthorized [IP: 192.0.2.1 443]\nE: The repository 'https://deb.example x' is not signed.\n":       agentexec.ActionRefusalPackageRefreshRejected,
		"W: GPG error: http://deb.example InRelease: The following signatures couldn't be verified because the public key is not available: NO_PUBKEY 0123456789\n": agentexec.ActionRefusalPackageRefreshUntrusted,
		"E: Write error - write (28: No space left on device)\n":                                                                                                    agentexec.ActionRefusalPackageRefreshDiskFull,
		"E: Could not get lock /var/lib/apt/lists/lock. It is held by process 12\n":                                                                                 agentexec.ActionRefusalPackageManagerBusy,
		"E: Something new\n": agentexec.ActionRefusalPackageIndexRefreshFailed,
	} {
		script := &aptScript{refresh: packageUpdateCommandResult{stderr: stderr, exitCode: 100, err: errors.New("exit status 100")}}
		result := script.apply(t, script.manager())
		if result.Success || result.MutationStarted || result.ReasonCode != want {
			t.Errorf("%q: %q, want %q", stderr, result.ReasonCode, want)
		}
		if strings.Contains(result.Error, "deb.example") {
			t.Errorf("the repository's name left the machine: %q", result.Error)
		}
	}
}

func TestCountAPTKeptBack(t *testing.T) {
	for output, want := range map[string]int{
		"1 upgraded, 0 newly installed, 0 to remove and 3 not upgraded.\nInst foo [1] (2 repo [all])\n": 3,
		"0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n":                              0,
		"Inst not [1] (2 and 9 not upgraded. [all])\n":                                                  0,
		"": 0,
	} {
		if got := countAPTKeptBack(output); got != want {
			t.Errorf("%q: kept back %d, want %d", output, got, want)
		}
	}
}

func TestUnreadableAPTSourceIsNotACleanCheck(t *testing.T) {
	m := (&aptScript{}).manager()
	run := m.run
	m.run = func(ctx context.Context, env []string, name string, args ...string) packageUpdateCommandResult {
		result := run(ctx, env, name, args...)
		result.stderr = "W: Unable to read /etc/apt/sources.list.d/private.list - open (13: Permission denied)\n"
		return result
	}
	m.aptMetadata = func(at time.Time) (time.Time, string) { return at, "" }
	if snapshot := m.Snapshot(context.Background(), true); !snapshot.APTRefreshMarkerAt.IsZero() || snapshot.APTMetadataIssue != agentshost.APTMetadataUnverifiable {
		t.Fatalf("snapshot = %#v", snapshot)
	}
}

func TestNeedrestartLeavesTheAgentRunning(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "needrestart")
	if mode := prepareNeedrestart(dir, zerolog.Nop()); mode != "a" {
		t.Fatalf("without needrestart: mode %q", mode)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("the agent created needrestart's folder")
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if mode := prepareNeedrestart(dir, zerolog.Nop()); mode != "l" {
		t.Fatalf("where the setting can't be written: mode %q", mode)
	}
	if err := os.Mkdir(filepath.Join(dir, "conf.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if mode := prepareNeedrestart(dir, zerolog.Nop()); mode != "a" {
		t.Fatalf("mode %q", mode)
	}
	if content, err := os.ReadFile(filepath.Join(dir, "conf.d", "pulse-agent.conf")); err != nil || string(content) != needrestartConfig {
		t.Fatalf("setting %q, %v", content, err)
	}

	script := &aptScript{before: oneAPTUpdate}
	m := script.manager()
	m.needrestartMode = func() string { return "l" }
	script.apply(t, m)
	if !strings.Contains(strings.Join(script.installEnv, " "), "NEEDRESTART_MODE=l") {
		t.Fatalf("environment = %v", script.installEnv)
	}
}

func TestRecordAPTRefresh(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux APT evidence")
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "lists"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The index of a repository on the machine itself is a link.
	if err := os.Symlink("/srv/repo/Packages", filepath.Join(root, "lists", "_srv_repo_Packages")); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	if err := recordAPTRefreshIn(root, at); err != nil {
		t.Fatal(err)
	}
	if marker, issue := aptMetadataAt(root, at); !marker.Equal(at) || issue != "" {
		t.Fatalf("marker %v, issue %q", marker, issue)
	}
}
