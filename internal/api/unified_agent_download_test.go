package api

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupTempPulseBin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PULSE_BIN_DIR", dir)
	return dir
}

func TestHandleDownloadUnifiedAgentSetsChecksumAndInvalidatesOnChange(t *testing.T) {
	binDir := setupTempPulseBin(t)
	filePath := filepath.Join(binDir, "pulse-agent-linux-amd64")

	payload1 := validTestUnifiedAgentBinary(t, "checksum-v1")
	if err := os.WriteFile(filePath, payload1, 0o755); err != nil {
		t.Fatalf("failed to write test binary: %v", err)
	}

	req1 := httptest.NewRequest(http.MethodGet, "/download/pulse-agent?arch=linux-amd64", nil)
	rr1 := httptest.NewRecorder()

	router := &Router{checksumCache: make(map[string]checksumCacheEntry)}
	router.handleDownloadUnifiedAgent(rr1, req1)

	if rr1.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rr1.Code)
	}

	expected1 := fmt.Sprintf("%x", sha256.Sum256(payload1))
	if got := rr1.Header().Get("X-Checksum-Sha256"); got != expected1 {
		t.Fatalf("unexpected checksum header: got %q want %q", got, expected1)
	}

	// Ensure modtime changes for invalidation.
	time.Sleep(10 * time.Millisecond)
	payload2 := validTestUnifiedAgentBinary(t, "checksum-v2")
	if err := os.WriteFile(filePath, payload2, 0o755); err != nil {
		t.Fatalf("failed to rewrite test binary: %v", err)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/download/pulse-agent?arch=linux-amd64", nil)
	rr2 := httptest.NewRecorder()
	router.handleDownloadUnifiedAgent(rr2, req2)

	expected2 := fmt.Sprintf("%x", sha256.Sum256(payload2))
	if got := rr2.Header().Get("X-Checksum-Sha256"); got != expected2 {
		t.Fatalf("checksum did not update after file change: got %q want %q", got, expected2)
	}

	if strings.TrimSpace(rr2.Body.String()) != string(payload2) {
		t.Fatalf("unexpected response body after update")
	}
}

func TestHandleDownloadUnifiedAgentAllowsVersionCacheKeyQuery(t *testing.T) {
	binDir := setupTempPulseBin(t)
	filePath := filepath.Join(binDir, "pulse-agent-linux-amd64")

	payload := validTestUnifiedAgentBinary(t, "agent-binary-v1")
	if err := os.WriteFile(filePath, payload, 0o755); err != nil {
		t.Fatalf("failed to write test binary: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/download/pulse-agent?arch=linux-amd64&serverVersion=v6.0.0-rc.6", nil)
	rr := httptest.NewRecorder()

	router := &Router{checksumCache: make(map[string]checksumCacheEntry)}
	router.handleDownloadUnifiedAgent(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rr.Code)
	}

	expected := fmt.Sprintf("%x", sha256.Sum256(payload))
	if got := rr.Header().Get("X-Checksum-Sha256"); got != expected {
		t.Fatalf("unexpected checksum header: got %q want %q", got, expected)
	}

	if strings.TrimSpace(rr.Body.String()) != string(payload) {
		t.Fatalf("unexpected response body")
	}
}

func TestAgentDownloadsStayWithTheSelectedServer(t *testing.T) {
	root := t.TempDir()
	r := &Router{projectRoot: t.TempDir(), serverVersion: "dev"}
	t.Setenv("PULSE_INSTALL_DIR", root)
	t.Setenv("PULSE_BIN_DIR", "")
	for _, dir := range []string{r.projectRoot, root} {
		if err := os.Mkdir(filepath.Join(dir, "scripts"), 0700); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name  string
		serve http.HandlerFunc
	}{
		{"install.sh", r.handleDownloadUnifiedInstallScript},
		{"install.ps1", r.handleDownloadUnifiedInstallScriptPS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, dir := range []string{r.projectRoot, root} {
				if err := os.WriteFile(filepath.Join(dir, "scripts", tc.name), []byte(dir), 0600); err != nil {
					t.Fatal(err)
				}
			}
			req := httptest.NewRequest(http.MethodGet, "/"+tc.name, nil)
			rec := httptest.NewRecorder()
			tc.serve(rec, req)
			if rec.Code != http.StatusOK || rec.Body.String() != root {
				t.Fatalf("installer from a different server: %d %q", rec.Code, rec.Body.String())
			}
			if err := os.Remove(filepath.Join(root, "scripts", tc.name)); err != nil {
				t.Fatal(err)
			}
			rec = httptest.NewRecorder()
			tc.serve(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("missing installer served from another installation: %d", rec.Code)
			}
		})
	}

	for _, name := range []string{"pulse-agent", "pulse-agent-linux-amd64", "pulse-agent-helper-linux-amd64", "pulse-agent-runner-linux-amd64"} {
		paths := r.agentBinaryPaths(name)
		if len(paths) != 2 || paths[0] != filepath.Join(root, "bin", name) || paths[1] != filepath.Join(root, name) {
			t.Fatalf("lookup for %s escaped server directory: %v", name, paths)
		}
	}
	override := setupTempPulseBin(t)
	if got := r.agentBinaryPaths("pulse-agent")[0]; got != filepath.Join(override, "pulse-agent") {
		t.Fatalf("ignored PULSE_BIN_DIR: %s", got)
	}
}
