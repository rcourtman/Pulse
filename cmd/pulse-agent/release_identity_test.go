package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
)

func TestPublishedAgentReleaseIdentity(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real release-style executable build")
	}
	// Start the independent -trimpath build before contending for the
	// non-trimpath build lock. With just two parallel test slots, separate
	// top-level non-trimpath tests can fill both slots (one waiting on the
	// other), leaving the -trimpath build unable to start.
	t.Run("trimpath", testPublishedAgentReleaseIdentityTrimpath)
	t.Run("non-trimpath", testPublishedAgentReleaseIdentityNonTrimpath)
}

func testPublishedAgentReleaseIdentityTrimpath(t *testing.T) {
	root := filepath.Join("..", "..")
	flags := exec.Command("bash", filepath.ToSlash(filepath.Join(root, "scripts", "release_ldflags.sh")), "agent", "--version", "6.2.0-rc.8")
	output, err := flags.CombinedOutput()
	if err != nil {
		t.Fatalf("release flags: %v %s", err, output)
	}
	binary := filepath.Join(t.TempDir(), "pulse-agent")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags="+strings.TrimSpace(string(output)), "-o", binary, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("canonical build: %v %s", err, out)
	}
	target, err := agentidentity.CurrentTarget()
	if err != nil {
		t.Fatal(err)
	}
	if err := agentidentity.Validate(binary, "6.2.0-rc.8", target); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(binary, "--version").CombinedOutput()
	if err != nil || string(out) != "v6.2.0-rc.8\n" {
		t.Fatalf("--version: %q %v", out, err)
	}
	out, err = exec.Command(binary, "--release-identity").CombinedOutput()
	if err != nil || string(out) != "[[pulse-agent-release:v1:v6.2.0-rc.8]]\n" {
		t.Fatalf("runtime release identity: %q %v", out, err)
	}
	if err := agentidentity.Validate(binary, "6.2.0", target); err == nil {
		t.Fatal("accepted RC as stable")
	}
}

// nonTrimpathBuildMu serializes the two non-trimpath builds of this package.
// Their compile actions are identical, so running them at the same time makes
// the Go build cache compile the package twice. Holding the lock lets the
// second build reuse the first one's objects and only relink.
//
// Unlike the canonical release check in testPublishedAgentReleaseIdentityTrimpath
// (which keeps CGO_ENABLED=0 and -trimpath), these non-trimpath controls only
// inspect Go's recorded -ldflags metadata in debug.BuildInfo. Leaving
// CGO_ENABLED at the toolchain default lets them reuse the plain build objects
// already warmed by CI/lifecycle builds instead of recompiling the entire
// dependency graph a second time from scratch.
var nonTrimpathBuildMu sync.Mutex

func buildNonTrimpathAgent(t *testing.T, ldflags, output string) ([]byte, error) {
	t.Helper()
	nonTrimpathBuildMu.Lock()
	defer nonTrimpathBuildMu.Unlock()
	cmd := exec.Command("go", "build", "-buildvcs=false", "-ldflags="+ldflags, "-o", output, ".")
	cmd.Env = append(os.Environ(), "GOFLAGS=")
	return cmd.CombinedOutput()
}

func TestUnstampedAgentReleaseIdentityCannotUseLinkerLiteral(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real unstamped executable control")
	}
	binary := filepath.Join(t.TempDir(), "unstamped-agent")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	// Non-trimpath linker command metadata can contain a reserved literal even
	// when the actual shared ReleaseIdentity variable remains unset. This is a
	// static-contract control, not a canonical release or source authentication.
	flags := "-s -w -X main.Version=v6.2.1 -X main.UnusedReleaseLiteral=[[pulse-agent-release:v1:v6.2.1]]"
	if out, err := buildNonTrimpathAgent(t, flags, binary); err != nil {
		t.Fatalf("unstamped main build: %v %s", err, out)
	}
	target, err := agentidentity.CurrentTarget()
	if err != nil {
		t.Fatal(err)
	}
	if err := agentidentity.Validate(binary, "v6.2.1", target); err == nil || !strings.Contains(err.Error(), "recorded linker flags") {
		t.Fatalf("wrong-symbol linker literal admitted: %v", err)
	}
	out, err := exec.Command(binary, "--version").CombinedOutput()
	if err != nil || string(out) != "v6.2.1\n" {
		t.Fatalf("development version output: %q %v", out, err)
	}
	out, err = exec.Command(binary, "--release-identity").CombinedOutput()
	if err == nil {
		t.Fatalf("unstamped executable admitted through linker metadata: %q", out)
	}
}

func testPublishedAgentReleaseIdentityNonTrimpath(t *testing.T) {
	recipe := exec.Command("bash", filepath.Join("..", "..", "scripts", "release_ldflags.sh"), "agent", "--version", "6.2.1")
	output, err := recipe.CombinedOutput()
	if err != nil {
		t.Fatalf("release flags: %v %s", err, output)
	}
	path := filepath.Join(t.TempDir(), "agent")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if out, err := buildNonTrimpathAgent(t, strings.TrimSpace(string(output)), path); err != nil {
		t.Fatalf("non-trimpath release build: %v %s", err, out)
	}
	target, err := agentidentity.CurrentTarget()
	if err != nil {
		t.Fatal(err)
	}
	if err := agentidentity.Validate(path, "6.2.1", target); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(path, "--release-identity").CombinedOutput()
	if err != nil || string(out) != "[[pulse-agent-release:v1:v6.2.1]]\n" {
		t.Fatalf("actual stamp: %q %v", out, err)
	}
}
