package agentupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
	"github.com/rcourtman/pulse-go-rewrite/internal/updatesignature"
	"github.com/shirou/gopsutil/v4/disk"
)

// These executables carry the canonical package/stamp as inert fixtures.
// They let the actual signed
// HTTPS updater, self-test and child exec paths check Unix execute permissions
// without replacing the test process or touching an appliance/service.
func buildNASUpdateExecutable(t *testing.T, version string) []byte {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module github.com/rcourtman/pulse-go-rewrite/cmd/pulse-agent\n\ngo 1.26.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const program = `package main
import ("fmt"; "os")
var version string
var releaseIdentity string
func main() {
 if releaseIdentity == "" {os.Exit(13)}
 if len(os.Args)>1 && os.Args[1]=="--release-identity" {fmt.Println(releaseIdentity);return}
 if len(os.Args) > 1 && os.Args[1] == "--self-test" {
  if len(os.Args) != 4 || os.Args[2] != "--token-file" { os.Exit(10) }
  info, err := os.Stat(os.Args[3]); if err != nil || info.Mode().Perm() != 0600 { os.Exit(11) }
  token, err := os.ReadFile(os.Args[3]); if err != nil || string(token) != "fixture-token" { os.Exit(12) }
 }
 fmt.Println(version)
}
`
	if err := os.WriteFile(source, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "fixture-agent")
	// Compiling the standard library from a cold cache on a busy host can take
	// minutes; the test run's own timeout bounds it.
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-ldflags=-s -w -X main.version="+version+" -X main.releaseIdentity=[[pulse-agent-release:v1:v"+strings.TrimPrefix(version, "v")+"]]", "-o", binary, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build inert executable: %v\n%s", err, output)
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func runNASUpdateExecutable(t *testing.T, path, wantVersion string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, path).CombinedOutput()
	if err != nil || strings.TrimSpace(string(output)) != wantVersion {
		t.Fatalf("execute inert binary: error=%v, output=%q, want %q", err, output, wantVersion)
	}
}

func writeNASUpdateExecutable(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := execfile.Write(path, data, 0755); err != nil {
		t.Fatal(err)
	}
	// The controls run under a restrictive umask. Set the old executable's
	// exact starting mode rather than assuming WriteFile overrides that mask.
	if err := os.Chmod(path, 0755); err != nil {
		t.Fatal(err)
	}
}

func TestNASAuthenticatedUpdateKeepsExecutableCopies(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("QNAP/Unraid/TrueNAS executable-layout controls require Linux")
	}
	oldBinary := buildNASUpdateExecutable(t, "6.4.5")
	newBinary := buildNASUpdateExecutable(t, "6.5.0")
	key := configureTrustedUpdateSigningKey(t)
	signature := signedUpdateHeader(t, newBinary, key)

	for _, layout := range []string{"qnap-unified", "qnap-directory-alias", "qnap-executable-alias", "qnap-persistent-alias", "qnap-split", "unraid-split", "truenas-split", "truenas-unified", "ordinary"} {
		t.Run(layout, func(t *testing.T) {
			dir := t.TempDir()
			stateDir := filepath.Join(dir, "state")
			runtimeDir := filepath.Join(dir, "runtime")
			for _, path := range []string{stateDir, runtimeDir} {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			execPath := filepath.Join(runtimeDir, "pulse-agent")
			persistPath := filepath.Join(stateDir, "pulse-agent")
			if layout == "qnap-unified" || layout == "qnap-directory-alias" || layout == "qnap-executable-alias" || layout == "truenas-unified" {
				execPath = persistPath
			}
			if strings.HasPrefix(layout, "truenas-") {
				// The boot task, not a platform marker, is what restores the stored copy.
				if err := execfile.Write(filepath.Join(stateDir, "bootstrap-pulse-agent.sh"), []byte("#!/bin/bash\n"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			for _, path := range []string{execPath, persistPath} {
				writeNASUpdateExecutable(t, path, oldBinary)
			}
			if layout == "qnap-directory-alias" {
				alias := filepath.Join(dir, "state-alias")
				if err := os.Symlink(stateDir, alias); err != nil {
					t.Fatal(err)
				}
				persistPath = filepath.Join(alias, "pulse-agent")
			}
			if layout == "qnap-executable-alias" {
				alias := filepath.Join(runtimeDir, "pulse-agent-link")
				if err := os.Symlink(execPath, alias); err != nil {
					t.Fatal(err)
				}
				execPath = alias
			}
			if layout == "qnap-persistent-alias" {
				if err := os.Remove(persistPath); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(execPath, persistPath); err != nil {
					t.Fatal(err)
				}
			}
			state := map[string]string{"agent-id": "fixture-identity\n", "token": "saved-fixture-token\n", "agent.env": "PULSE_URL=https://fixture.invalid\n"}
			for name, value := range state {
				if err := os.WriteFile(filepath.Join(stateDir, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}

			origUnraid, origGetcfg, origQpkg := unraidVersionPath, qnapGetcfgPath, qnapQpkgConfPath
			origUnraidPersist, origQnapPersist, origRestart := unraidPersistentPathFn, qnapPersistentPathFn, restartProcessFn
			t.Cleanup(func() {
				unraidVersionPath, qnapGetcfgPath, qnapQpkgConfPath = origUnraid, origGetcfg, origQpkg
				unraidPersistentPathFn, qnapPersistentPathFn, restartProcessFn = origUnraidPersist, origQnapPersist, origRestart
			})
			unraidVersionPath, qnapGetcfgPath, qnapQpkgConfPath = filepath.Join(dir, "unraid-version"), filepath.Join(dir, "getcfg"), filepath.Join(dir, "qpkg.conf")
			marker := ""
			if strings.HasPrefix(layout, "qnap-") {
				marker = qnapGetcfgPath
			} else if layout == "unraid-split" {
				marker = unraidVersionPath
			}
			if marker != "" {
				if err := os.WriteFile(marker, []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			unraidPersistentPathFn = func(string) string { return persistPath }
			qnapPersistentPathFn = func(string, string) string { return persistPath }
			restarts := 0
			restartProcessFn = func(path string) error {
				restarts++
				if path != execPath {
					t.Errorf("restart changed executable path")
				}
				runNASUpdateExecutable(t, path, "6.5.0")
				return nil
			}

			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/download/pulse-agent" || r.URL.Query().Get("serverVersion") != "6.5.0" || r.Header.Get(apiTokenHeader) != "fixture-token" {
					t.Error("missing download identity or authentication")
					http.Error(w, "fixture refused", http.StatusForbidden)
					return
				}
				w.Header().Set(checksumSHA256Header, checksum(newBinary))
				w.Header().Set(signatureHeader, signature)
				_, _ = w.Write(newBinary)
			}))
			defer server.Close()
			caPath := filepath.Join(dir, "fixture-ca.pem")
			if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
				t.Fatal(err)
			}
			u := New(Config{PulseURL: server.URL, CACertPath: caPath, APIToken: "fixture-token", AgentName: "pulse-agent", CurrentVersion: "6.4.5", StateDir: stateDir})
			// Keep the real downloaded-binary self-test, checksum, signature and TLS.
			if err := u.performUpdateWithExecPathForVersion(context.Background(), execPath, "6.5.0"); err != nil {
				t.Fatal(err)
			}
			if restarts != 1 {
				t.Fatalf("restart calls = %d, want 1", restarts)
			}
			for _, path := range []string{execPath, persistPath} {
				wantBytes, wantVersion := newBinary, "6.5.0"
				if layout == "ordinary" && path == persistPath {
					wantBytes, wantVersion = oldBinary, "6.4.5"
				}
				data, err := os.ReadFile(path)
				if err != nil || checksum(data) != checksum(wantBytes) {
					t.Fatalf("binary bytes changed unexpectedly: %v", err)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0755 {
					t.Fatalf("binary is not 0755: %v", err)
				}
				runNASUpdateExecutable(t, path, wantVersion)
			}
			for name, value := range state {
				path := filepath.Join(stateDir, name)
				data, err := os.ReadFile(path)
				if err != nil || string(data) != value {
					t.Fatalf("saved %s changed: %v", name, err)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatalf("saved %s permissions changed: %v", name, err)
				}
			}
			for _, path := range []string{stateDir, runtimeDir} {
				entries, err := os.ReadDir(path)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					// The previous version stays as .backup until the new one
					// has kept running; see update_trial_test.go.
					if strings.HasSuffix(entry.Name(), ".tmp") {
						t.Fatalf("update left a temporary: %s", entry.Name())
					}
				}
			}
			t.Logf("%s: authenticated replacement, real self-test, runtime/persistent exec and saved-state checks passed", layout)
		})
	}
}

const testPEMCertificate = `-----BEGIN CERTIFICATE-----
MIICuDCCAaACCQDptFpSdDdFNjANBgkqhkiG9w0BAQsFADAeMRwwGgYDVQQDDBNw
dWxzZS10ZXN0LWNhLmxvY2FsMB4XDTI2MDMxNDA4NTgyN1oXDTI3MDMxNDA4NTgy
N1owHjEcMBoGA1UEAwwTcHVsc2UtdGVzdC1jYS5sb2NhbDCCASIwDQYJKoZIhvcN
AQEBBQADggEPADCCAQoCggEBANWmj5xXF1pDWKqbScN6VtU1PX3e9DuyDnegnAuR
UA7QIqgyQ7gfPZtAABr0kaV993mZZw92XkdXeF+9eClRBnVoJmISdwiBpB6oE8w/
H6tfnG34JUjvXN39/B66mAeuBd/erAxj4fXuH+ohA3AWZcotCYS2anOAbyRPo8BU
DGm79VBp5/s/uZ8bGe5LiSPxFXOp7kBk2sDWI77Y0UNwuc/wzO+GrE0GGXnbxcRW
9ICRPq7pked0BO2oBaeMRmvo7npAn9+w+0EDVi1qqw5xoYposYgsR76uLSYhQgaL
5ZgUYlCW7Vvp5ve/tmxPXuae8y3OIrOT7WFWfm8GAa9ZneMCAwEAATANBgkqhkiG
9w0BAQsFAAOCAQEAdpFuEiVPhYcJe/kkfPuHwv68Dx+/5jFXMkLQFIZnnC5Umkph
ubtFPrce9BLqLQBGdhQ4IkaEA9QDSZDTUbzZLtw3G6tHgl63H4kuB5ZbXgEVPmNT
07i8Obt4uUgIhfx/EzyCaZpfoQnXHmHm2xxg6QiP4v2TUQdBkLpD5mzVTwYOw9GF
w8AuCKd92UTs4/0ikTMdK0M4zwhF0JAhibyMNBRXfg1c96KyCFYSSNeERQFy5Fqo
TREsx8ScXgne7V+lLwLa8CTjUAcvCVq6SIqKbjSEZ1V5UpzvwBh52/cWCa6Rafd5
ARKc3gwyVxyCX3h21kFcEU2rt7C7/RcXBCyWzQ==
-----END CERTIFICATE-----
`

func TestUpdater_getServerVersion_SetsAuthHeaders(t *testing.T) {
	t.Parallel()
	var sawAuth bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/version" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("X-API-Token") != "token" {
			t.Fatalf("X-API-Token = %q", r.Header.Get("X-API-Token"))
		}
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if got := r.URL.Query().Get("agentVersion"); got != "1.0.0" {
			t.Fatalf("agentVersion query = %q, want %q", got, "1.0.0")
		}
		if got := r.URL.Query().Get("check"); got == "" {
			t.Fatal("expected a cache-unique version check query")
		}
		sawAuth = true
		_ = json.NewEncoder(w).Encode(serverVersionResponse{Version: "1.2.3"})
	}))
	defer srv.Close()

	u := New(Config{
		PulseURL:       srv.URL,
		APIToken:       "token",
		CurrentVersion: "1.0.0",
		CheckInterval:  time.Minute,
	})

	v, err := u.getServerVersion(context.Background())
	if err != nil {
		t.Fatalf("getServerVersion: %v", err)
	}
	if v != "1.2.3" || !sawAuth {
		t.Fatalf("unexpected version=%q sawAuth=%v", v, sawAuth)
	}
}

func skipRetrySleep(t *testing.T) {
	t.Helper()
	originalSleep := retrySleepFn
	retrySleepFn = func(context.Context, time.Duration) error { return nil }
	t.Cleanup(func() { retrySleepFn = originalSleep })
}

func TestUpdater_getServerVersion_BadStatus(t *testing.T) {
	skipRetrySleep(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	u := New(Config{PulseURL: srv.URL, CurrentVersion: "1.0.0"})
	_, err := u.getServerVersion(context.Background())
	if err == nil || !strings.Contains(err.Error(), "status") {
		t.Fatalf("expected status error, got: %v", err)
	}
}

func TestUpdater_getServerVersion_BadJSON(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{not-json"))
	}))
	defer srv.Close()

	u := New(Config{PulseURL: srv.URL, CurrentVersion: "1.0.0"})
	_, err := u.getServerVersion(context.Background())
	if err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("expected decode error, got: %v", err)
	}
}

func TestUpdater_getServerVersion_RejectsRedirects(t *testing.T) {
	skipRetrySleep(t)
	var redirectedHits int32
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&redirectedHits, 1)
		_ = json.NewEncoder(w).Encode(map[string]string{"version": "9.9.9"})
	}))
	defer redirectTarget.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirectTarget.URL+r.URL.Path, http.StatusFound)
	}))
	defer redirector.Close()

	u := New(Config{
		PulseURL:       redirector.URL,
		APIToken:       "token",
		CurrentVersion: "1.0.0",
	})

	_, err := u.getServerVersion(context.Background())
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "redirect") {
		t.Fatalf("expected redirect rejection error, got: %v", err)
	}
	if atomic.LoadInt32(&redirectedHits) != 0 {
		t.Fatalf("expected no redirected request to be sent")
	}
}

func TestNew_UsesCustomCABundleForHTTPTransport(t *testing.T) {
	t.Parallel()
	certPath := filepath.Join(t.TempDir(), "pulse-ca.pem")
	if err := os.WriteFile(certPath, []byte(testPEMCertificate), 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}

	u := New(Config{
		PulseURL:       "https://pulse.example.com",
		CurrentVersion: "1.0.0",
		CACertPath:     certPath,
	})

	transport, ok := u.client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport type = %T, want *http.Transport", u.client.Transport)
	}
	if transport.TLSClientConfig == nil || transport.TLSClientConfig.RootCAs == nil {
		t.Fatalf("expected RootCAs to be populated when CACertPath is configured")
	}
}

func TestNew_UsesPinnedServerFingerprintForHTTPTransport(t *testing.T) {
	t.Parallel()
	u := New(Config{
		PulseURL:          "https://pulse.example.com",
		CurrentVersion:    "1.0.0",
		ServerFingerprint: "aabbccddaabbccddaabbccddaabbccddaabbccddaabbccddaabbccddaabbccdd",
	})

	transport, ok := u.client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport type = %T, want *http.Transport", u.client.Transport)
	}
	if transport.TLSClientConfig == nil {
		t.Fatal("expected TLS config to be configured")
	}
	if !transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("expected fingerprint pinning to use explicit peer verification")
	}
	if transport.TLSClientConfig.VerifyPeerCertificate == nil {
		t.Fatal("expected VerifyPeerCertificate to be configured for fingerprint pinning")
	}
}

func TestNew_InvalidCustomCABundleFailsClosed(t *testing.T) {
	t.Parallel()
	certPath := filepath.Join(t.TempDir(), "invalid.pem")
	if err := os.WriteFile(certPath, []byte("not-a-cert"), 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}

	u := New(Config{
		PulseURL:       "https://pulse.example.com",
		CurrentVersion: "1.0.0",
		CACertPath:     certPath,
	})

	if u.client != nil {
		t.Fatal("expected updater HTTP client to remain disabled when the custom CA bundle is invalid")
	}
	if u.configErr == nil {
		t.Fatal("expected invalid CA bundle to populate configErr")
	}
	if _, err := u.getServerVersion(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid TLS configuration") {
		t.Fatalf("expected invalid CA bundle error, got %v", err)
	}
}

func configureTrustedUpdateSigningKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()

	original := updatesignature.EmbeddedTrustedPublicKeys
	t.Cleanup(func() { updatesignature.EmbeddedTrustedPublicKeys = original })

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate signing key: %v", err)
	}
	updatesignature.EmbeddedTrustedPublicKeys = httpHeaderPublicKey(t, publicKey)
	return privateKey
}

func httpHeaderPublicKey(t *testing.T, publicKey ed25519.PublicKey) string {
	t.Helper()
	return base64.StdEncoding.EncodeToString(publicKey)
}

func signedUpdateHeader(t *testing.T, data []byte, privateKey ed25519.PrivateKey) string {
	t.Helper()
	signature, err := updatesignature.SignBytes(data, privateKey)
	if err != nil {
		t.Fatalf("sign update: %v", err)
	}
	return signature
}

func fullStagingVolumeError() error {
	if runtime.GOOS == "windows" {
		return syscall.Errno(112) // ERROR_DISK_FULL
	}
	return syscall.ENOSPC
}

func TestUpdaterKeepsRunningAgentWhenRollbackVolumeFills(t *testing.T) {
	for _, platform := range []goOS{goOSLinux, goOSWindows} {
		t.Run(string(platform), func(t *testing.T) {
			isolateRecoveryPlatformProbes(t)
			binary := useRecoveryPlatform(t, platform)
			dir, path := writeTempExec(t)
			exits := stubRecoveryProcess(t, path, nil)
			original := linkFn
			t.Cleanup(func() { linkFn = original })
			linkFn = func(from, to string) error {
				return &os.LinkError{Op: "link", Old: from, New: to, Err: fullStagingVolumeError()}
			}
			u := newUpdaterForTest("https://pulse.example.com")
			u.client = recoveryUpdateClient("6.0.0", binary, http.StatusOK, "")
			err := u.performUpdateWithExecPathForVersion(t.Context(), path, "6.0.0")
			if !errors.Is(err, fullStagingVolumeError()) || len(*exits) != 0 {
				t.Fatalf("full rollback volume: err=%v exits=%v", err, *exits)
			}
			requireFile(t, path, "old-binary")
			for _, p := range []string{path + ".backup", filepath.Join(dir, updateTrialFile)} {
				if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected rollback artifact at %s: %v", p, err)
				}
			}
		})
	}
}

func TestRunLoopRechecksVersionWhenStagingSpaceReturns(t *testing.T) {
	t.Run("content length", func(t *testing.T) { testStagingSpaceRecovery(t, true) })
	t.Run("streamed without length", func(t *testing.T) { testStagingSpaceRecovery(t, false) })
}

func testStagingSpaceRecovery(t *testing.T, knownLength bool) {
	key := configureTrustedUpdateSigningKey(t)
	data := testBinary()
	signature := signedUpdateHeader(t, data, key)
	dir, path := writeTempExec(t)
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	originalUsage, originalRestart, originalCreate := stagingUsage, restartProcessFn, createTempFn
	t.Cleanup(func() { stagingUsage, restartProcessFn, createTempFn = originalUsage, originalRestart, originalCreate })

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// Advancing the fake clock does not synchronize the test with the
		// updater's next poll. Publish the capacity change to the running loop.
		var available atomic.Uint64
		available.Store(uint64(len(data) - 1))
		stagingUsage = func(_ context.Context, directory string) (*disk.UsageStat, error) {
			if directory != resolvedDir {
				t.Errorf("measured %s, want the staging volume %s", directory, resolvedDir)
			}
			return &disk.UsageStat{Free: available.Load()}, nil
		}
		var restarts, checks, downloads, creates atomic.Int32
		createTempFn = func(dir, pattern string) (*os.File, error) {
			creates.Add(1)
			if available.Load() < uint64(len(data)) {
				return nil, &os.PathError{Op: "open", Path: dir, Err: fullStagingVolumeError()}
			}
			return originalCreate(dir, pattern)
		}
		restartProcessFn = func(string) error { restarts.Add(1); return nil }
		u := newUpdaterForTest("http://127.0.0.1:7655")
		u.cfg.CheckInterval = time.Hour
		u.initialDelay = time.Second
		u.performUpdateFn = func(ctx context.Context, target string) error {
			return u.performUpdateWithExecPathForVersion(ctx, path, target)
		}
		u.client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			header := make(http.Header)
			body := string(data)
			if r.URL.Path == "/api/agent/version" {
				body = `{"version":"6.0.1"}`
				if checks.Add(1) > 1 {
					body = `{"version":"6.0.2"}`
				}
			} else {
				if downloads.Add(1) > 1 && r.URL.Query().Get("serverVersion") != "6.0.2" {
					t.Error("retried an obsolete version")
				}
				header.Set(checksumSHA256Header, checksum(data))
				header.Set(signatureHeader, signature)
			}
			length := int64(len(body))
			if !knownLength {
				length = -1
			}
			return &http.Response{StatusCode: 200, Header: header, ContentLength: length, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		go u.RunLoop(ctx)
		time.Sleep(75 * time.Second)
		synctest.Wait()
		requireFile(t, path, "old-binary")
		if checks.Load() != 1 || downloads.Load() != 1 || restarts.Load() != 0 || u.Snapshot().State != "waiting-for-space" || !strings.Contains(u.Snapshot().LastError, "disk space") {
			t.Fatalf("while full: checks=%d downloads=%d restarts=%d status=%+v", checks.Load(), downloads.Load(), restarts.Load(), u.Snapshot())
		}
		if n := creates.Load(); knownLength && n != 0 || !knownLength && n != 1 {
			t.Fatalf("unexpected staging attempts while full: %d", n)
		}
		available.Add(1)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		requireFile(t, path, string(data))
		if checks.Load() != 2 || downloads.Load() != 2 || restarts.Load() != 1 || u.Snapshot().State != UpdateStateIdle || u.Snapshot().LastError != "" {
			t.Fatalf("after recovery: checks=%d downloads=%d restarts=%d status=%+v", checks.Load(), downloads.Load(), restarts.Load(), u.Snapshot())
		}
	})
}

// A quota or full btrfs metadata refuses the write although the volume reports
// room, and the reported room changes with everything else on the machine.
func TestRunLoopBacksOffWhenReportedSpaceCannotBeUsed(t *testing.T) {
	originalUsage := stagingUsage
	t.Cleanup(func() { stagingUsage = originalUsage })
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var free atomic.Uint64
		free.Store(1 << 30)
		stagingUsage = func(context.Context, string) (*disk.UsageStat, error) {
			return &disk.UsageStat{Free: free.Add(4096)}, nil
		}
		u := newUpdaterForTest("http://127.0.0.1:7655")
		u.cfg.CheckInterval = time.Hour
		u.initialDelay = time.Second
		u.client.Transport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"version":"6.0.1"}`))}, nil
		})
		var downloads atomic.Int32
		u.performUpdateFn = func(context.Context, string) error {
			downloads.Add(1)
			return stagingWriteError("/staging", fullStagingVolumeError())
		}
		go u.RunLoop(ctx)
		time.Sleep(59 * time.Minute)
		synctest.Wait()
		if n := downloads.Load(); n < 2 || n > 8 {
			t.Fatalf("downloaded the agent %d times in an hour", n)
		}
	})
}

func TestInterruptedVersionResponseRetriesOnlyTheRead(t *testing.T) {
	skipRetrySleep(t)
	for _, tc := range []struct {
		name        string
		interrupted bool
		wantCalls   int32
	}{
		{"short HTTP response", true, 2},
		{"complete invalid JSON", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(apiTokenHeader) != "fixture" || r.URL.Query().Get("agentVersion") != "1.0.0" {
					t.Error("lost credentials or agent version")
				}
				data := `{"version":"1.2.3"}`
				if calls.Add(1) == 1 {
					if tc.interrupted {
						w.Header().Set("Content-Length", strconv.Itoa(len(data)))
					}
					data = data[:len(data)/2]
				}
				_, _ = io.WriteString(w, data)
			}))
			defer srv.Close()
			u := New(Config{PulseURL: srv.URL, APIToken: "fixture", CurrentVersion: "1.0.0"})
			version, err := u.getServerVersion(context.Background())
			if calls.Load() != tc.wantCalls || (tc.interrupted && (err != nil || version != "1.2.3")) || (!tc.interrupted && err == nil) {
				t.Fatalf("version=%q err=%v calls=%d, want %d requests", version, err, calls.Load(), tc.wantCalls)
			}
		})
	}
}

func TestInterruptedBinaryTransferRetriesOnlyTheRead(t *testing.T) {
	key := configureTrustedUpdateSigningKey(t)
	data := testBinary()
	sig := signedUpdateHeader(t, data, key)
	for _, tc := range []struct {
		name      string
		attempts  int
		wantError string
	}{
		{"interrupted", 2, ""},
		{"status-then-interrupted", 3, ""},
		{"always-interrupted", updateRequestMaxAttempts, "unexpected EOF"},
		{"changed-signature", 2, "signature verification failed"},
		{"bad-checksum", 1, "checksum mismatch"},
		{"local-storage", 1, "failed to create temp file"},
		{"interrupted-then-full-on-close", 1, "disk space"},
		{"helper-interrupted-then-full-on-close", 1, "disk space"},
		{"full-before-rollback-link", 1, "disk space"},
		{"cannot-record-rollback", 1, "rollback record"},
		{"cancelled", 1, "canceled"},
		{"helper", 2, "update rolled back"},
		{"helper-full-before-signature", 1, "disk space"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withHelper := strings.HasPrefix(tc.name, "helper")
			if withHelper && runtime.GOOS != "linux" {
				t.Skip("privileged updater runs on Linux")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			skipRetrySleep(t)
			originalRestart, originalCreate := restartProcessFn, createTempFn
			t.Cleanup(func() { restartProcessFn, createTempFn = originalRestart, originalCreate })
			restarts := 0
			restartProcessFn = func(string) error { restarts++; return nil }
			dir, path := writeTempExec(t)
			failOnClose := strings.HasSuffix(tc.name, "full-on-close")
			if failOnClose {
				originalClose := closeFileFn
				t.Cleanup(func() { closeFileFn = originalClose })
				closeFileFn = func(f *os.File) error {
					if err := f.Close(); err != nil {
						return err
					}
					return &os.PathError{Op: "close", Path: f.Name(), Err: fullStagingVolumeError()}
				}
			}
			if tc.name == "local-storage" {
				createTempFn = func(string, string) (*os.File, error) { return nil, os.ErrPermission }
			}
			if tc.name == "full-before-rollback-link" {
				originalLink := linkFn
				t.Cleanup(func() { linkFn = originalLink })
				linkFn = func(from, to string) error {
					return &os.LinkError{Op: "link", Old: from, New: to, Err: fullStagingVolumeError()}
				}
			}
			if tc.name == "cannot-record-rollback" {
				if err := os.Mkdir(filepath.Join(dir, updateTrialFile), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "cancelled" {
				retrySleepFn = func(context.Context, time.Duration) error { cancel(); return ctx.Err() }
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempt := calls.Add(1)
				q := r.URL.Query()
				if r.URL.Path != "/download/pulse-agent" || q.Get("arch") != determineArch() || q.Get("serverVersion") != "6.0.0" ||
					r.Header.Get(apiTokenHeader) != "fixture" || r.Header.Get(authorizationHeader) != "Bearer fixture" {
					t.Error("retry changed platform, version, path or authentication")
					http.Error(w, "invalid request", http.StatusForbidden)
					return
				}
				if tc.name == "status-then-interrupted" && attempt == 1 {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
					return
				}
				w.Header().Set(checksumSHA256Header, checksum(data))
				w.Header().Set(signatureHeader, sig)
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
				switch {
				case tc.name == "bad-checksum":
					w.Header().Set(checksumSHA256Header, strings.Repeat("0", 64))
				case failOnClose || tc.name == "always-interrupted" || tc.name == "cancelled" || int(attempt) < tc.attempts:
					// Send real 200 headers, then close the socket mid-body.
					_, _ = w.Write(data[:len(data)/2])
					return
				case tc.name == "changed-signature":
					w.Header().Set(signatureHeader, "invalid")
				}
				_, _ = w.Write(data)
			}))
			defer server.Close()
			u := newUpdaterForTest(server.URL)
			u.cfg.APIToken = "fixture"
			helper := &fakePrivilegedUpdate{root: t.TempDir()}
			if withHelper {
				if tc.name == "helper-full-before-signature" {
					helper.signatureErr = &os.PathError{Op: "write", Path: "pulse-agent.sig", Err: fullStagingVolumeError()}
				}
				if err := os.Chmod(helper.root, 0700); err != nil {
					t.Fatal(err)
				}
				u.cfg.StateDir, u.cfg.PrivilegedUpdate = helper.root, helper
			}
			err := u.performUpdateWithExecPathForVersion(ctx, path, "6.0.0")
			if (err != nil) != (tc.wantError != "") || err != nil && !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
			if int(calls.Load()) != tc.attempts {
				t.Fatalf("requests = %d, want %d", calls.Load(), tc.attempts)
			}
			want, wantRestarts := "old-binary", 0
			if tc.wantError == "" {
				want, wantRestarts = string(data), 1
			} else if tc.name == "helper-full-before-signature" {
				var shortage *stagingShortage
				if !errors.As(err, &shortage) || shortage.dir != helper.root ||
					strings.Join(helper.events, ",") != "quarantine,signature:"+sig+",cleanup" {
					t.Fatalf("signature write left unsafe staging state: %v, %v", err, helper.events)
				}
			} else if tc.name == "helper" {
				// A test restart returns, so the helper rolls back. It should
				// have received just one verified artifact, after cleanup.
				wantRestarts = 1
				if strings.Join(helper.events, ",") != "quarantine,cleanup,quarantine,signature:"+sig+",stage,activate,cleanup,rollback" {
					t.Fatalf("unexpected helper sequence: %v", helper.events)
				}
			}
			requireFile(t, path, want)
			if tc.wantError != "" {
				requireMissing(t, path+".backup")
			}
			if restarts != wantRestarts {
				t.Fatalf("restarts = %d, want %d", restarts, wantRestarts)
			}
			if files, err := filepath.Glob(filepath.Join(dir, "pulse-agent-*")); err != nil || len(files) > 0 {
				t.Fatalf("abandoned download: %v, %v", files, err)
			}
		})
	}
}

func TestSignedUpdateDoesNotAllocateAnotherBinary(t *testing.T) {
	original := runtimeGOOS
	runtimeGOOS = goOSLinux // Exercise both the ordinary and Linux helper paths.
	t.Cleanup(func() { runtimeGOOS = original })
	key := configureTrustedUpdateSigningKey(t)
	data := make([]byte, 8<<20)
	copy(data, "\x7fELF")
	header := make(http.Header)
	header.Set(checksumSHA256Header, checksum(data))
	header.Set(signatureHeader, signedUpdateHeader(t, data, key))

	for _, name := range []string{"service", "quarantine"} {
		t.Run(name, func(t *testing.T) {
			dir, path := writeTempExec(t)
			u := newUpdaterForTest("http://127.0.0.1:7655")
			if name == "quarantine" {
				u.cfg.PrivilegedUpdate = &fakePrivilegedUpdate{root: dir}
			}
			checked := errors.New("stop before starting a child process")
			u.verifyIdentityFn = func(context.Context, string, string, string) error { return checked }
			u.client.Transport = roundTripperFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK, Request: r,
					Header: header, ContentLength: int64(len(data)),
					Body: io.NopCloser(bytes.NewReader(data)),
				}, nil
			})
			// The response bytes already exist. Measure allocations up to the
			// executable probe, when the child needs its own memory budget.
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err := u.performUpdateWithExecPathForVersion(t.Context(), path, "6.0.2")
			runtime.ReadMemStats(&after)
			if !errors.Is(err, checked) {
				t.Fatalf("expected a verified download, got %v", err)
			}
			if allocated := after.TotalAlloc - before.TotalAlloc; allocated >= uint64(len(data))/2 {
				t.Fatalf("allocated %d bytes to stage and verify a %d byte binary", allocated, len(data))
			}
			requireFile(t, path, "old-binary")
		})
	}
}

func TestUpdater_performUpdateWithExecPath_RequiresSignatureWhenTrustedKeysConfigured(t *testing.T) {
	privateKey := configureTrustedUpdateSigningKey(t)
	data := testBinary()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("serverVersion"); got != "6.0.0" {
			t.Fatalf("serverVersion query = %q, want %q", got, "6.0.0")
		}
		w.Header().Set(checksumSHA256Header, checksum(data))
		w.Header().Set(signatureHeader, signedUpdateHeader(t, data, privateKey))
		_, _ = w.Write(data)
	}))
	defer server.Close()

	_, execPath := writeTempExec(t)
	u := newUpdaterForTest(server.URL)
	u.client = server.Client()

	origRestart := restartProcessFn
	t.Cleanup(func() { restartProcessFn = origRestart })
	restartProcessFn = func(string) error { return nil }

	if err := u.performUpdateWithExecPathForVersion(context.Background(), execPath, "6.0.0"); err != nil {
		t.Fatalf("performUpdateWithExecPathForVersion: %v", err)
	}
}

func TestUpdater_performUpdateWithExecPath_RejectsMissingSignatureWhenTrustedKeysConfigured(t *testing.T) {
	t.Parallel()
	_ = configureTrustedUpdateSigningKey(t)
	data := testBinary()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(checksumSHA256Header, checksum(data))
		_, _ = w.Write(data)
	}))
	defer server.Close()

	_, execPath := writeTempExec(t)
	u := newUpdaterForTest(server.URL)
	u.client = server.Client()

	if err := u.performUpdateWithExecPathForVersion(context.Background(), execPath, "6.0.0"); err == nil || !strings.Contains(err.Error(), signatureHeader) {
		t.Fatalf("expected missing signature error, got %v", err)
	}
}

func TestUpdater_CheckAndUpdate_EarlyReturns(t *testing.T) {
	t.Parallel()
	u := New(Config{Disabled: true})
	u.performUpdateFn = func(ctx context.Context, _ string) error {
		t.Fatalf("performUpdate should not be called")
		return nil
	}
	u.CheckAndUpdate(context.Background())

	u = New(Config{CurrentVersion: "dev"})
	u.performUpdateFn = func(ctx context.Context, _ string) error {
		t.Fatalf("performUpdate should not be called")
		return nil
	}
	u.CheckAndUpdate(context.Background())

	u = New(Config{CurrentVersion: "1.0.0", PulseURL: ""})
	u.performUpdateFn = func(ctx context.Context, _ string) error {
		t.Fatalf("performUpdate should not be called")
		return nil
	}
	u.CheckAndUpdate(context.Background())
}

func TestUpdater_CheckAndUpdate_VersionComparePaths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		current       string
		server        string
		expectUpdate  bool
		expectNoError bool
	}{
		{"up-to-date", "1.0.0", "1.0.0", false, true},
		{"server-older", "1.0.1", "1.0.0", false, true},
		{"server-dev", "1.0.0", "dev", false, true},
		{"server-newer", "1.0.0", "1.0.1", true, true},
		{"release-candidate-to-release-candidate", "6.0.0-rc.1", "6.0.0-rc.6", true, true},
		{"release-candidate-to-stable", "6.0.0-rc.6", "6.0.0", true, true},
		{"stable-to-stable", "6.0.0", "6.1.1", true, true},
		{"stable-does-not-downgrade-to-release-candidate", "6.0.0", "6.0.0-rc.7", false, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var called bool

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(serverVersionResponse{Version: tc.server})
			}))
			defer srv.Close()

			u := New(Config{
				PulseURL:       srv.URL,
				AgentName:      "pulse-agent",
				CurrentVersion: tc.current,
				CheckInterval:  time.Minute,
			})
			u.performUpdateFn = func(ctx context.Context, targetVersion string) error {
				called = true
				if targetVersion != tc.server {
					t.Fatalf("target version = %q, want %q", targetVersion, tc.server)
				}
				return nil
			}

			u.CheckAndUpdate(context.Background())

			if called != tc.expectUpdate {
				t.Fatalf("performUpdate called=%v, want %v", called, tc.expectUpdate)
			}
		})
	}
}

func TestUpdater_CheckAndUpdate_WaitsWhileTheAgentMustNotRestart(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"version":"1.1.0"}`))
	}))
	t.Cleanup(server.Close)
	maintenance := &sync.RWMutex{}
	u := newUpdaterForTest(server.URL)
	u.client = server.Client()
	u.cfg.CurrentVersion = "1.0.0"
	u.cfg.Maintenance = maintenance
	updates := 0
	u.performUpdateFn = func(context.Context, string) error {
		updates++
		if maintenance.TryRLock() {
			t.Error("updates could have been installed while the agent restarts")
		}
		return errors.New("stop here")
	}

	maintenance.RLock()
	u.CheckAndUpdate(context.Background())
	if updates != 0 || u.Snapshot().State != UpdateStateIdle {
		t.Fatalf("updated %d times during maintenance, status %+v", updates, u.Snapshot())
	}
	maintenance.RUnlock()
	u.CheckAndUpdate(context.Background())
	if updates != 1 {
		t.Fatalf("updated %d times after maintenance, want 1", updates)
	}
	if !maintenance.TryLock() {
		t.Fatal("a failed update kept the lock")
	}
}

func TestUpdater_CheckAndUpdate_ReconcilesVersionAndBinaryAcrossCachingProxy(t *testing.T) {
	originalKeys := updatesignature.EmbeddedTrustedPublicKeys
	updatesignature.EmbeddedTrustedPublicKeys = ""
	t.Cleanup(func() { updatesignature.EmbeddedTrustedPublicKeys = originalKeys })

	targetVersion := "6.0.0"
	staleBinary := append(testBinary(), []byte("-stale-rc.1")...)
	targetBinary := append(testBinary(), []byte("-stable-6.0.0")...)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/agent/version":
			if r.URL.Query().Get("check") == "" {
				_ = json.NewEncoder(w).Encode(serverVersionResponse{Version: "6.0.0-rc.1"})
				return
			}
			if got := r.URL.Query().Get("agentVersion"); got != "6.0.0-rc.1" {
				t.Fatalf("agentVersion query = %q, want %q", got, "6.0.0-rc.1")
			}
			_ = json.NewEncoder(w).Encode(serverVersionResponse{Version: targetVersion})
		case "/download/pulse-agent":
			payload := staleBinary
			if r.URL.Query().Get("serverVersion") == targetVersion {
				payload = targetBinary
			}
			w.Header().Set(checksumSHA256Header, checksum(payload))
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	_, execPath := writeTempExec(t)
	u := New(Config{
		PulseURL:       server.URL,
		AgentName:      "pulse-agent",
		CurrentVersion: "6.0.0-rc.1",
	})
	u.client = server.Client()
	u.verifyIdentityFn = func(context.Context, string, string, string) error { return nil }
	u.selfTestFn = func(context.Context, string) error { return nil }
	u.performUpdateFn = func(ctx context.Context, version string) error {
		return u.performUpdateWithExecPathForVersion(ctx, execPath, version)
	}

	originalRestart := restartProcessFn
	restartProcessFn = func(string) error { return nil }
	t.Cleanup(func() { restartProcessFn = originalRestart })

	u.CheckAndUpdate(context.Background())

	got, err := os.ReadFile(execPath)
	if err != nil {
		t.Fatalf("read updated binary: %v", err)
	}
	if string(got) != string(targetBinary) {
		t.Fatalf("updated binary came from stale cache: got %q want %q", got, targetBinary)
	}
	status := u.Snapshot()
	if status.State != UpdateStateIdle || status.LastSuccessAt == nil || status.LastError != "" {
		t.Fatalf("reconciled update status = %+v", status)
	}
}

func TestUpdater_CheckAndUpdate_RecoversAfterOfflineAndPartialFailure(t *testing.T) {
	var versionChecks int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&versionChecks, 1) <= updateRequestMaxAttempts {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(serverVersionResponse{Version: "6.1.1"})
	}))
	defer server.Close()

	originalSleep := retrySleepFn
	retrySleepFn = func(context.Context, time.Duration) error { return nil }
	t.Cleanup(func() { retrySleepFn = originalSleep })

	u := New(Config{PulseURL: server.URL, CurrentVersion: "6.1.0"})
	var updateAttempts int32
	u.performUpdateFn = func(context.Context, string) error {
		if atomic.AddInt32(&updateAttempts, 1) == 1 {
			return errors.New("partial replacement rejected")
		}
		return nil
	}

	u.CheckAndUpdate(context.Background())
	if status := u.Snapshot(); status.State != UpdateStateError || status.LastCheckedAt == nil {
		t.Fatalf("offline status = %+v", status)
	}

	u.CheckAndUpdate(context.Background())
	if status := u.Snapshot(); status.State != UpdateStateError || status.LastError != "partial replacement rejected" {
		t.Fatalf("partial-failure status = %+v", status)
	}

	u.CheckAndUpdate(context.Background())
	status := u.Snapshot()
	if status.State != UpdateStateIdle || status.LastSuccessAt == nil || status.LastError != "" {
		t.Fatalf("recovered status = %+v", status)
	}
	if got := atomic.LoadInt32(&updateAttempts); got != 2 {
		t.Fatalf("update attempts = %d, want 2", got)
	}
}

// A server without access to GitHub has no agent for other platforms. The
// recorded error has to say what to do, not only that a request failed.
func TestUpdater_CheckAndUpdate_ExplainsServerWithoutThisPlatformsAgent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/download/") {
			w.Header().Set("X-Pulse-Agent-Unavailable", "release-fetch-failed")
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(serverVersionResponse{Version: "6.1.1"})
	}))
	defer server.Close()

	originalSleep := retrySleepFn
	retrySleepFn = func(context.Context, time.Duration) error { return nil }
	t.Cleanup(func() { retrySleepFn = originalSleep })

	u := New(Config{PulseURL: server.URL, AgentName: "pulse-agent", CurrentVersion: "6.1.0"})
	u.CheckAndUpdate(context.Background())

	status := u.Snapshot()
	if status.State != UpdateStateError {
		t.Fatalf("status = %+v", status)
	}
	for _, want := range []string{"could not get it from GitHub", "/docs/UNIFIED_AGENT#agents-on-a-different-platform-from-the-pulse-server"} {
		if !strings.Contains(status.LastError, want) {
			t.Errorf("error does not mention %q: %s", want, status.LastError)
		}
	}
}

func TestUpdater_CheckAndUpdate_RecordsLifecycleStatus(t *testing.T) {
	t.Parallel()
	t.Run("current", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(serverVersionResponse{Version: "1.0.0"})
		}))
		defer srv.Close()

		u := New(Config{PulseURL: srv.URL, CurrentVersion: "1.0.0"})
		u.CheckAndUpdate(context.Background())

		status := u.Snapshot()
		if status.State != UpdateStateIdle || !status.AutoUpdate || status.LastCheckedAt == nil {
			t.Fatalf("current status = %+v", status)
		}
		if status.AvailableVersion != "" || status.LastError != "" {
			t.Fatalf("current status retained transient fields: %+v", status)
		}
	})

	t.Run("failed update", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(serverVersionResponse{Version: "1.1.0"})
		}))
		defer srv.Close()

		u := New(Config{PulseURL: srv.URL, CurrentVersion: "1.0.0"})
		u.performUpdateFn = func(context.Context, string) error { return errors.New("replacement rejected") }
		u.CheckAndUpdate(context.Background())

		status := u.Snapshot()
		if status.State != UpdateStateError || status.AvailableVersion != "1.1.0" {
			t.Fatalf("failed update status = %+v", status)
		}
		if status.LastCheckedAt == nil || status.LastAttemptAt == nil || status.LastError != "replacement rejected" {
			t.Fatalf("failed update evidence = %+v", status)
		}
	})

	t.Run("disabled", func(t *testing.T) {
		status := New(Config{Disabled: true}).Snapshot()
		if status.State != UpdateStateDisabled || status.AutoUpdate {
			t.Fatalf("disabled status = %+v", status)
		}
	})
}

func TestUpdater_performUpdateWithExecPath_RejectsRedirects(t *testing.T) {
	skipRetrySleep(t)
	var redirectedHits int32
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&redirectedHits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer redirectTarget.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirectTarget.URL+r.URL.RequestURI(), http.StatusFound)
	}))
	defer redirector.Close()

	_, execPath := writeTempExec(t)
	u := New(Config{
		PulseURL:       redirector.URL,
		APIToken:       "token",
		AgentName:      "pulse-agent",
		CurrentVersion: "1.0.0",
	})

	origRestart := restartProcessFn
	t.Cleanup(func() { restartProcessFn = origRestart })
	restartProcessFn = func(string) error { return nil }

	err := u.performUpdateWithExecPathForVersion(context.Background(), execPath, "6.0.0")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "redirect") {
		t.Fatalf("expected redirect rejection error, got: %v", err)
	}
	if atomic.LoadInt32(&redirectedHits) != 0 {
		t.Fatalf("expected no redirected download request to be sent")
	}
}

func drainNudge(u *Updater) bool {
	select {
	case <-u.nudgeCh:
		return true
	default:
		return false
	}
}

func TestNudgeVersionQueuesOnlyForNewerVersions(t *testing.T) {
	t.Parallel()

	u := New(Config{CurrentVersion: "6.2.0", PulseURL: "http://127.0.0.1:7655"})

	for _, version := range []string{"", "6.2.0", "6.1.9", "v6.2.0", "not-a-version"} {
		u.NudgeVersion(version)
		if drainNudge(u) {
			t.Fatalf("NudgeVersion(%q) queued a nudge, want none", version)
		}
	}

	u.NudgeVersion("6.2.1")
	if !drainNudge(u) {
		t.Fatal("NudgeVersion(6.2.1) queued no nudge, want one")
	}
}

func TestNudgeVersionComparesPrereleaseIdentifiers(t *testing.T) {
	t.Parallel()

	u := New(Config{CurrentVersion: "6.2.0-rc.8", PulseURL: "http://127.0.0.1:7655"})

	u.NudgeVersion("6.2.0-rc.8")
	if drainNudge(u) {
		t.Fatal("equal prerelease queued a nudge, want none")
	}

	u.NudgeVersion("v6.2.0-rc.9")
	if !drainNudge(u) {
		t.Fatal("newer prerelease queued no nudge, want one")
	}

	// A stable release outranks its own release candidates.
	u.NudgeVersion("6.2.0")
	if !drainNudge(u) {
		t.Fatal("stable release above rc queued no nudge, want one")
	}
}

func TestNudgeVersionNudgesEachDistinctVersionOnce(t *testing.T) {
	t.Parallel()

	u := New(Config{CurrentVersion: "6.2.0", PulseURL: "http://127.0.0.1:7655"})

	u.NudgeVersion("6.2.1")
	if !drainNudge(u) {
		t.Fatal("first nudge for 6.2.1 not queued")
	}

	// Repeats of the same server version — one per report cycle in production —
	// must not re-wake the loop even after the first nudge was consumed.
	u.NudgeVersion("6.2.1")
	if drainNudge(u) {
		t.Fatal("repeated nudge for 6.2.1 queued, want dedupe")
	}

	u.NudgeVersion("6.2.2")
	if !drainNudge(u) {
		t.Fatal("nudge for distinct newer version 6.2.2 not queued")
	}
}

func TestNudgeVersionRespectsDisabledAndDevelopmentGates(t *testing.T) {
	t.Parallel()

	disabled := New(Config{CurrentVersion: "6.2.0", PulseURL: "http://127.0.0.1:7655", Disabled: true})
	disabled.NudgeVersion("6.2.1")
	if drainNudge(disabled) {
		t.Fatal("disabled updater queued a nudge, want none")
	}

	dev := New(Config{CurrentVersion: developmentVersion, PulseURL: "http://127.0.0.1:7655"})
	dev.NudgeVersion("6.2.1")
	if drainNudge(dev) {
		t.Fatal("development-mode updater queued a nudge, want none")
	}

	current := New(Config{CurrentVersion: "6.2.0", PulseURL: "http://127.0.0.1:7655"})
	current.NudgeVersion(developmentVersion)
	if drainNudge(current) {
		t.Fatal("development server version queued a nudge, want none")
	}
}

func TestRunLoopRunsCheckOnNudge(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(serverVersionResponse{Version: "6.2.1"})
	}))
	defer srv.Close()

	u := New(Config{CurrentVersion: "6.2.0", PulseURL: srv.URL})
	// Keep the initial check and the hourly ticker out of the way so the only
	// thing that can trigger a check is the nudge.
	u.initialDelay = time.Hour
	updated := make(chan string, 1)
	u.performUpdateFn = func(_ context.Context, targetVersion string) error {
		updated <- targetVersion
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		u.RunLoop(ctx)
	}()

	u.NudgeVersion("6.2.1")

	select {
	case targetVersion := <-updated:
		if targetVersion != "6.2.1" {
			t.Fatalf("performUpdate target = %q, want %q", targetVersion, "6.2.1")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nudge did not trigger an update check")
	}

	cancel()
	<-done
}

func TestTrueNASPersistentPathRequiresBootTaskAndStoredBinary(t *testing.T) {
	if truenasPersistentPath("") != "" || truenasPersistentPath("  ") != "" {
		t.Fatal("empty state directory selected a stored binary")
	}
	stateDir := t.TempDir()
	bootTask := filepath.Join(stateDir, "bootstrap-pulse-agent.sh")
	stored := filepath.Join(stateDir, "pulse-agent")
	if err := execfile.Write(stored, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	if got := truenasPersistentPath(stateDir); got != "" {
		t.Fatalf("state directory without a boot task selected %q", got)
	}
	if err := os.Mkdir(bootTask, 0700); err != nil {
		t.Fatal(err)
	}
	if got := truenasPersistentPath(stateDir); got != "" {
		t.Fatalf("non-regular boot task selected %q", got)
	}
	if err := os.Remove(bootTask); err != nil {
		t.Fatal(err)
	}
	if err := execfile.Write(bootTask, []byte("#!/bin/bash\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if got := truenasPersistentPath(stateDir); got != stored {
		t.Fatalf("stored binary = %q, want %q", got, stored)
	}
	if err := os.Remove(stored); err != nil {
		t.Fatal(err)
	}
	if got := truenasPersistentPath(stateDir); got != "" {
		t.Fatalf("missing stored binary selected %q", got)
	}
	if err := os.Mkdir(stored, 0700); err != nil {
		t.Fatal(err)
	}
	if got := truenasPersistentPath(stateDir); got != "" {
		t.Fatalf("non-regular stored binary selected %q", got)
	}
}
