package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractBearerToken(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   string
	}{
		{
			name:   "empty",
			header: "",
			want:   "",
		},
		{
			name:   "basic auth",
			header: "Basic abc123",
			want:   "",
		},
		{
			name:   "bearer lower",
			header: "bearer token-123",
			want:   "token-123",
		},
		{
			name:   "bearer upper",
			header: "Bearer token-456",
			want:   "token-456",
		},
		{
			name:   "bearer extra whitespace",
			header: "  Bearer   token-789  ",
			want:   "token-789",
		},
		{
			name:   "short header",
			header: "bearer",
			want:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extractBearerToken(tt.header); got != tt.want {
				t.Fatalf("extractBearerToken(%q) = %q, want %q", tt.header, got, tt.want)
			}
		})
	}
}

func TestFileExists(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "exists.txt")
	if err := os.WriteFile(filePath, []byte("data"), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	if !fileExists(filePath) {
		t.Fatalf("expected fileExists true for %s", filePath)
	}
	if fileExists(filepath.Join(dir, "missing.txt")) {
		t.Fatalf("expected fileExists false for missing file")
	}
}

func TestCachedSHA256(t *testing.T) {
	router := &Router{}
	if _, err := router.cachedSHA256("", nil); err == nil {
		t.Fatalf("expected error for empty file path")
	}

	dir := t.TempDir()
	filePath := filepath.Join(dir, "checksum.txt")
	payload := []byte("checksum-data")
	if err := os.WriteFile(filePath, payload, 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	wantHash := sha256.Sum256(payload)
	want := hex.EncodeToString(wantHash[:])

	sum, err := router.cachedSHA256(filePath, nil)
	if err != nil {
		t.Fatalf("cachedSHA256 error: %v", err)
	}
	if sum != want {
		t.Fatalf("cachedSHA256 = %q, want %q", sum, want)
	}

	info, err := os.Stat(filePath)
	if err != nil {
		t.Fatalf("stat file: %v", err)
	}

	sum, err = router.cachedSHA256(filePath, info)
	if err != nil {
		t.Fatalf("cachedSHA256 second call: %v", err)
	}
	if sum != want {
		t.Fatalf("cachedSHA256 cached = %q, want %q", sum, want)
	}
}

func TestServeChecksum(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "checksum.txt")
	payload := []byte("checksum-body")
	if err := os.WriteFile(filePath, payload, 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	wantHash := sha256.Sum256(payload)
	want := hex.EncodeToString(wantHash[:])

	router := &Router{}
	rec := httptest.NewRecorder()
	router.serveChecksum(rec, filePath)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain" {
		t.Fatalf("expected text/plain, got %q", ct)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Fatalf("checksum body %q, want %q", got, want)
	}
}
