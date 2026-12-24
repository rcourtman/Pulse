package updates

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A Pulse Pro download URL as the license server's broker signs it. The query
// string is the credential, so none of it may reach an error or a log line.
const signedDownloadQuery = "?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=key-id%2F20261207%2Fauto%2Fs3%2Faws4_request" +
	"&X-Amz-Date=20261207T182335Z&X-Amz-Expires=900&X-Amz-SignedHeaders=host&X-Amz-Signature=5ecre7"

func assertNoSignedQuery(t *testing.T, message string) {
	t.Helper()
	for _, leaked := range []string{"X-Amz", "5ecre7", "key-id", "?"} {
		if strings.Contains(message, leaked) {
			t.Fatalf("message carries %q from the signed query: %s", leaked, message)
		}
	}
}

func TestDisplayURLDropsQueryFragmentAndUserinfo(t *testing.T) {
	cases := map[string]string{
		"https://store.example/releases/v6.10.0/pulse-pro.tar.gz" + signedDownloadQuery: "https://store.example/releases/v6.10.0/pulse-pro.tar.gz",
		"https://user:pass@store.example/a.tar.gz?token=abc#frag":                       "https://store.example/a.tar.gz",
		"https://github.com/rcourtman/Pulse/releases/download/v6.10.0/pulse.tar.gz":     "https://github.com/rcourtman/Pulse/releases/download/v6.10.0/pulse.tar.gz",
		"  not a url?secret=1  ": "not a url",
		"":                       "",
	}
	for raw, want := range cases {
		if got := displayURL(raw); got != want {
			t.Errorf("displayURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestWithDisplayURLKeepsTheCause(t *testing.T) {
	cause := context.DeadlineExceeded
	err := withDisplayURL(&url.Error{Op: "Get", URL: "https://store.example/a.tar.gz" + signedDownloadQuery, Err: cause})
	assertNoSignedQuery(t, err.Error())
	if !strings.Contains(err.Error(), "https://store.example/a.tar.gz") {
		t.Fatalf("message lost the artifact address: %v", err)
	}
	if !errors.Is(err, cause) {
		t.Fatalf("rewritten error no longer wraps its cause: %v", err)
	}
	plain := errors.New("disk full")
	if got := withDisplayURL(plain); got != plain {
		t.Fatalf("an error with no URL must pass through unchanged, got %v", got)
	}
}

func TestManagerDownloadFileRejectedSignedURLKeepsSignatureOutOfTheError(t *testing.T) {
	setRetrySettingsForTest(t, 1, time.Millisecond, 5*time.Millisecond)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("X-Amz-Signature") != "5ecre7" {
			t.Errorf("the request itself must still carry the signed query, got %q", r.URL.RawQuery)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	manager := &Manager{}
	dest := filepath.Join(t.TempDir(), "pulse-pro.tar.gz")
	_, err := manager.downloadFile(context.Background(), server.URL+"/releases/pulse-pro.tar.gz"+signedDownloadQuery, dest)
	if err == nil {
		t.Fatal("expected the rejected download to fail")
	}
	assertNoSignedQuery(t, err.Error())
	for _, want := range []string{"status 401", "/releases/pulse-pro.tar.gz"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q is missing %q", err, want)
		}
	}
}

func TestManagerDownloadFileTransportErrorKeepsSignatureOutOfTheError(t *testing.T) {
	setRetrySettingsForTest(t, 1, time.Millisecond, 5*time.Millisecond)

	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	unreachable := server.URL
	server.Close()

	manager := &Manager{}
	dest := filepath.Join(t.TempDir(), "pulse-pro.tar.gz")
	_, err := manager.downloadFile(context.Background(), unreachable+"/releases/pulse-pro.tar.gz"+signedDownloadQuery, dest)
	if err == nil {
		t.Fatal("expected the unreachable download to fail")
	}
	assertNoSignedQuery(t, err.Error())
	if !strings.Contains(err.Error(), "/releases/pulse-pro.tar.gz") {
		t.Fatalf("error %q does not name the artifact", err)
	}
}

func TestDownloadSignatureFromSignedURLKeepsSignatureOutOfTheError(t *testing.T) {
	setRetrySettingsForTest(t, 1, time.Millisecond, 5*time.Millisecond)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	manager := &Manager{}
	asset := filepath.Join(t.TempDir(), "pulse-pro.tar.gz")
	err := manager.downloadSignatureFromURL(context.Background(), server.URL+"/releases/pulse-pro.tar.gz.sshsig"+signedDownloadQuery, asset+".sshsig")
	if err == nil {
		t.Fatal("expected the rejected signature fetch to fail")
	}
	assertNoSignedQuery(t, err.Error())
	if !strings.Contains(err.Error(), "status 401") {
		t.Fatalf("error %q does not report the status", err)
	}
}
