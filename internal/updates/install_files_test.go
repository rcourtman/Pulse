package updates

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity/identitytest"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/updatesignature"
)

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// A kill or a full disk part way through "applying" used to leave the new
// server installed beside truncated agent downloads, with no way to retry
// because the version had already moved.
func TestApplyUpdateFilesKeepsServerBinaryWhenAnAgentFileFails(t *testing.T) {
	installRoot := t.TempDir()
	t.Setenv("PULSE_INSTALL_DIR", installRoot)
	extractDir := t.TempDir()
	binaryPath := filepath.Join(installRoot, "bin", "pulse")
	writeTestFile(t, binaryPath, "old server")
	candidate := filepath.Join(extractDir, "bin", "pulse")
	writeTestFile(t, candidate, "new server")
	writeTestFile(t, filepath.Join(extractDir, "bin", "pulse-agent-linux-amd64"), "new agent")
	writeTestFile(t, filepath.Join(extractDir, "VERSION"), "9.9.9")
	writeTestFile(t, filepath.Join(installRoot, "VERSION"), "1.0.0")
	// A directory in the way stands in for any write that cannot complete.
	writeTestFile(t, filepath.Join(installRoot, "bin", "pulse-agent-linux-amd64", "keep"), "x")

	server, err := stageInstalledFile(candidate, binaryPath, 0755)
	if err != nil {
		t.Fatal(err)
	}
	defer server.discard()
	if err := applyUpdateFiles(extractDir, server); err == nil {
		t.Fatal("expected an agent file that cannot be installed to fail the update")
	}
	if got := readTestFile(t, binaryPath); got != "old server" {
		t.Fatal("server binary was replaced although the agent files were not installed")
	}
	if got := readTestFile(t, filepath.Join(installRoot, "VERSION")); got != "1.0.0" {
		t.Fatalf("VERSION = %q, want the installed version to stay", got)
	}
}

func TestBlockedDownloadDirectoryKeepsTheOldServerInstalled(t *testing.T) {
	for _, dir := range []string{"scripts", "bin"} {
		t.Run(dir, func(t *testing.T) {
			root, release := t.TempDir(), t.TempDir()
			t.Setenv("PULSE_INSTALL_DIR", root)
			installed := filepath.Join(root, "pulse")
			writeTestFile(t, installed, "running")
			writeTestFile(t, filepath.Join(root, dir), "retained")
			writeTestFile(t, filepath.Join(release, "pulse"), "new server")
			writeTestFile(t, filepath.Join(release, "scripts", "install.sh"), "installer")
			writeTestFile(t, filepath.Join(release, "bin", "pulse-agent-linux-amd64"), "agent")
			server, err := stageInstalledFile(filepath.Join(release, "pulse"), installed, 0755)
			if err != nil {
				t.Fatal(err)
			}
			defer server.discard()
			if err := applyUpdateFiles(release, server); err == nil {
				t.Fatalf("activated an update with a blocked %s directory", dir)
			}
			if readTestFile(t, installed) != "running" || readTestFile(t, filepath.Join(root, dir)) != "retained" {
				t.Fatal("replaced the active server or the file that blocked the update")
			}
		})
	}
}

func TestReplaceInstalledFileNeverExposesAPartialFile(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "pulse-agent-linux-amd64")
	src := filepath.Join(dir, "src")
	writeTestFile(t, dest, "old agent")
	writeTestFile(t, src, "new agent")

	// A reader that opened the installed file keeps reading the old one: the
	// new content must arrive in a different file, not be written over it.
	open, err := os.Open(dest)
	if err != nil {
		t.Fatalf("open installed file: %v", err)
	}
	defer open.Close()
	// Left by an attempt that was killed while writing.
	writeTestFile(t, dest+updateStagedFileSuffix, "new ag")

	if err := replaceInstalledFile(src, dest, 0755); err != nil {
		t.Fatalf("replaceInstalledFile: %v", err)
	}
	if got := readTestFile(t, dest); got != "new agent" {
		t.Fatalf("installed file = %q", got)
	}
	held := make([]byte, 32)
	n, _ := open.Read(held)
	if string(held[:n]) != "old agent" {
		t.Fatalf("file was overwritten in place: open reader saw %q", held[:n])
	}
	if info, err := os.Stat(dest); err != nil || info.Mode().Perm() != 0755 {
		t.Fatalf("installed mode = %v, err %v", info, err)
	}

	if err := replaceInstalledFile(dir, dest, 0755); err == nil {
		t.Fatal("expected copying a directory to fail")
	}
	if got := readTestFile(t, dest); got != "new agent" {
		t.Fatalf("failed replacement changed the installed file to %q", got)
	}
	if _, err := os.Stat(dest + updateStagedFileSuffix); !os.IsNotExist(err) {
		t.Fatalf("failed replacement left its staged copy, stat err: %v", err)
	}
}

// Pulse killed during extraction left up to a gigabyte in the data directory
// until a start at least a day later, so a retry could run out of space.
func TestStartupRemovesWhatAnInterruptedUpdateLeft(t *testing.T) {
	dataDir := t.TempDir()
	workDir := t.TempDir()
	installDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	t.Chdir(workDir)
	binaryPath := filepath.Join(installDir, "pulse")
	writeTestFile(t, binaryPath, "server")
	writeTestFile(t, filepath.Join(installDir, "pulse-agent-linux-amd64"), "agent")

	abandoned := []string{
		filepath.Join(dataDir, "pulse-update-123", "update.tar.gz"),
		filepath.Join(dataDir, "pulse-update-backup-456", "pulse"),
		filepath.Join(workDir, "pulse-update-789", "extracted"),
		binaryPath + ".new",
		binaryPath + ".restored",
		filepath.Join(installDir, "pulse-agent-linux-amd64.new"),
	}
	for _, path := range abandoned {
		writeTestFile(t, path, "partial")
	}
	time.Sleep(10 * time.Millisecond)
	processStart := time.Now()
	time.Sleep(10 * time.Millisecond)
	// This process's own update may start before the cleanup gets to run.
	current := filepath.Join(dataDir, "pulse-update-current", "update.tar.gz")
	writeTestFile(t, current, "in use")

	manager := &Manager{
		serverBinaryPathFn: func() (string, error) { return binaryPath, nil },
		installLockDirFn:   func() string { return installDir },
	}
	server, lockDir := manager.installedServerPaths()
	cleanupInterruptedFileReplacements(processStart, server, lockDir)
	manager.cleanupOldUpdateArtifacts(processStart)

	for _, path := range abandoned {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s was left behind, stat err: %v", path, err)
		}
	}
	for _, path := range []string{current, binaryPath, filepath.Join(installDir, "pulse-agent-linux-amd64")} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s should be kept: %v", path, err)
		}
	}
}

// The timer script and install.sh hold the same lock while they replace files.
func TestStartupKeepsStagedFilesWhileAnotherUpdaterHoldsTheLock(t *testing.T) {
	installDir := t.TempDir()
	binaryPath := filepath.Join(installDir, "pulse")
	writeTestFile(t, binaryPath+".new", "being written")
	unlock, err := acquireInstallDirLock(installDir)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	cleanupInterruptedFileReplacements(time.Now().Add(time.Second), binaryPath, installDir)
	if _, err := os.Stat(binaryPath + ".new"); err != nil {
		t.Fatalf("removed a file another updater was writing: %v", err)
	}
	unlock()
	cleanupInterruptedFileReplacements(time.Now().Add(time.Second), binaryPath, installDir)
	if _, err := os.Stat(binaryPath + ".new"); !os.IsNotExist(err) {
		t.Fatalf("abandoned file was kept, stat err: %v", err)
	}
}

// The start-up clean-up held the installation lock in the background, so a
// rollback asked for just after a start could be refused as if another update
// were running.
func TestNewManagerIsDoneWithTheInstallLockWhenItReturns(t *testing.T) {
	installDir := t.TempDir()
	t.Setenv("PULSE_INSTALL_DIR", installDir)
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	t.Chdir(t.TempDir())
	server, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	staged := server + updateStagedFileSuffix
	writeTestFile(t, staged, "partial")
	t.Cleanup(func() { _ = os.Remove(staged) })
	time.Sleep(10 * time.Millisecond)

	manager := NewManager(&config.Config{})
	t.Cleanup(manager.Close)

	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Errorf("the locked clean-up was still to come, stat err: %v", err)
	}
	unlock, err := acquireInstallDirLock(installDir)
	if err != nil {
		t.Fatalf("lock right after start-up: %v", err)
	}
	unlock()
}

// trustTestSigningKey makes key the trusted release key for one test.
func trustTestSigningKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	previous := updatesignature.EmbeddedTrustedPublicKeys
	updatesignature.EmbeddedTrustedPublicKeys = base64.StdEncoding.EncodeToString(public)
	t.Cleanup(func() { updatesignature.EmbeddedTrustedPublicKeys = previous })
	return private
}

func writeSignedTestScript(t *testing.T, path, body string, key ed25519.PrivateKey) {
	t.Helper()
	writeTestFile(t, path, body)
	signature, err := updatesignature.SignBytes([]byte(body), key)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path+".sig", signature)
	writeTestFile(t, path+".sshsig", "ssh signature of "+body)
}

// The old signature beside a new install.sh made every agent install that was
// piped from the server fail at its last step.
func TestDeployAgentFilesReplacesScriptAndSignaturesTogether(t *testing.T) {
	key := trustTestSigningKey(t)
	extractDir, installRoot := t.TempDir(), t.TempDir()
	for _, script := range []string{"install.sh", "install.ps1"} {
		writeSignedTestScript(t, filepath.Join(installRoot, "scripts", script), "old "+script, key)
	}
	writeSignedTestScript(t, filepath.Join(extractDir, "scripts", "install.sh"), "new install.sh", key)
	writeTestFile(t, filepath.Join(extractDir, "scripts", "install.ps1"), "new unsigned install.ps1")

	if err := deployAgentFiles(extractDir, installRoot); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(installRoot, "scripts", "install.sh")
	if got := readTestFile(t, installed); got != "new install.sh" {
		t.Fatalf("install.sh = %q", got)
	}
	if !updatesignature.FileMatchesSidecar(installed) || readTestFile(t, installed+".sshsig") != "ssh signature of new install.sh" {
		t.Fatal("install.sh was left with another release's signatures")
	}
	for _, suffix := range signatureSuffixes {
		if _, err := os.Stat(filepath.Join(installRoot, "scripts", "install.ps1"+suffix)); !os.IsNotExist(err) {
			t.Fatalf("unsigned install.ps1 kept the old %s: %v", suffix, err)
		}
	}
}

func TestRollbackRestoresAgentScriptsAndDropsNewerAgents(t *testing.T) {
	key := trustTestSigningKey(t)
	installRoot := t.TempDir()
	t.Setenv("PULSE_INSTALL_DIR", installRoot)
	t.Setenv("PULSE_DATA_DIR", t.TempDir())
	server := filepath.Join(t.TempDir(), "pulse")
	writeTestFile(t, server, "server")
	manager := &Manager{serverBinaryPathFn: func() (string, error) { return server, nil }}

	script := filepath.Join(installRoot, "scripts", "install.sh")
	writeSignedTestScript(t, script, "old script", key)
	backupDir, err := manager.createBackup(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	writeSignedTestScript(t, script, "new script", key)
	binDir := filepath.Join(installRoot, "bin")
	newer := identitytest.Build(t, identitytest.Options{Version: "v9.9.9", Target: "linux-amd64"})
	older := identitytest.Build(t, identitytest.Options{Version: "v9.9.8", Target: "linux-arm64"})
	for source, name := range map[string]string{newer: "pulse-agent-linux-amd64", older: "pulse-agent-linux-arm64"} {
		if err := replaceTestFile(source, filepath.Join(binDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{
		"pulse-agent-linux-amd64.sig", "pulse-agent-helper-linux-amd64", "pulse-agent-runner-linux-amd64.sshsig",
		"pulse-agent-helper-linux-arm64", "pulse-agent-custom",
	} {
		writeTestFile(t, filepath.Join(binDir, name), name)
	}

	agent := filepath.Join(binDir, "pulse-agent-linux-amd64")
	// Switching between Community and Pro keeps the version.
	if err := manager.restoreBackup(backupDir, "9.9.9", "v9.9.9"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(agent); err != nil {
		t.Fatalf("going back to the same version removed its agent: %v", err)
	}
	broken := &Manager{serverBinaryPathFn: func() (string, error) { return "", os.ErrPermission }}
	if err := broken.restoreBackup(backupDir, "9.9.9", "9.9.8"); err == nil {
		t.Fatal("restore without a server binary succeeded")
	}
	if _, err := os.Stat(agent); err != nil {
		t.Fatalf("a failed restore removed the agent of the server that keeps running: %v", err)
	}
	if err := manager.restoreBackup(backupDir, "9.9.9", "9.9.8"); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, script); got != "old script" || !updatesignature.FileMatchesSidecar(script) {
		t.Fatalf("install.sh after rollback = %q, or its signature does not match", got)
	}
	entries, err := os.ReadDir(binDir)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, entry := range entries {
		left = append(left, entry.Name())
	}
	if want := []string{"pulse-agent-custom", "pulse-agent-helper-linux-arm64", "pulse-agent-linux-arm64"}; !slices.Equal(left, want) {
		t.Fatalf("agent files after rollback = %v, want %v", left, want)
	}
}

// Backups made by v6.11.0 and earlier hold no scripts, and its updater left the
// old signatures beside the new script. The restored server sends both as they are.
func TestRollbackToOlderBackupDropsMismatchedScriptSignature(t *testing.T) {
	key := trustTestSigningKey(t)
	installRoot := t.TempDir()
	stale := filepath.Join(installRoot, "scripts", "install.sh")
	writeSignedTestScript(t, stale, "old script", key)
	writeTestFile(t, stale, "new script")
	matching := filepath.Join(installRoot, "scripts", "install.ps1")
	writeSignedTestScript(t, matching, "new script", key)

	restoreAgentFiles(t.TempDir(), installRoot, "9.9.9", "9.9.8")
	for path, want := range map[string]bool{stale: false, matching: true} {
		for _, suffix := range signatureSuffixes {
			if _, err := os.Stat(path + suffix); (err == nil) != want {
				t.Errorf("%s kept = %t, want %t", filepath.Base(path)+suffix, err == nil, want)
			}
		}
	}
}

func TestUnusedAgentsHintNamesOnlyOtherVersions(t *testing.T) {
	installRoot := t.TempDir()
	binDir := filepath.Join(installRoot, "bin")
	if err := replaceTestFile(identitytest.Build(t, identitytest.Options{Version: "v9.9.9", Target: "linux-amd64"}), filepath.Join(binDir, "pulse-agent-linux-amd64")); err != nil {
		t.Fatal(err)
	}
	if hint := unusedAgentsHint(installRoot, "9.9.9"); hint != "" {
		t.Fatalf("hint for a current agent = %q", hint)
	}
	if err := replaceTestFile(identitytest.Build(t, identitytest.Options{Version: "v9.9.8", Target: "linux-arm64"}), filepath.Join(binDir, "pulse-agent-linux-arm64")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(binDir, "pulse-agent-notes"), "somebody else's file")
	writeTestFile(t, filepath.Join(binDir, "pulse-agent-helper-linux-arm64"), strings.Repeat("x", 1<<20))
	info, err := os.Stat(filepath.Join(binDir, "pulse-agent-linux-arm64"))
	if err != nil {
		t.Fatal(err)
	}
	hint := unusedAgentsHint(installRoot, "9.9.9")
	if !strings.Contains(hint, filepath.Join(binDir, "pulse-agent-linux-arm64")) ||
		!strings.Contains(hint, formatUpdateBytes(info.Size())) ||
		strings.Contains(hint, "linux-amd64") || strings.Contains(hint, "delete") {
		t.Fatalf("hint = %q", hint)
	}
}

// A failed read, unknown executable or different platform says nothing about
// which release the operator has installed. A newer download can also be the
// only copy available to restore after a rollback.
func TestUnusedAgentsHintRequiresAnOlderReleaseForTheNamedTarget(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	writeTestFile(t, filepath.Join(bin, "pulse-agent-linux-386"), "unidentified local executable")
	future := identitytest.Build(t, identitytest.Options{Version: "v9.9.9", Target: "linux-amd64"})
	for _, name := range []string{"pulse-agent-linux-amd64", "pulse-agent-linux-arm64"} {
		if err := replaceTestFile(future, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range []string{"9.9.9-rc.1", "9.9.9", "unknown"} {
		if hint := unusedAgentsHint(root, version); hint != "" {
			t.Errorf("advice for %q includes unverified or newer files: %q", version, hint)
		}
	}
	if hint := unusedAgentsHint(root, "9.9.10"); !strings.Contains(hint, "pulse-agent-linux-amd64") || strings.Contains(hint, "arm64") {
		t.Errorf("only the matching target should count as an older download: %q", hint)
	}
}

func replaceTestFile(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	return replaceInstalledFile(src, dest, 0755)
}
