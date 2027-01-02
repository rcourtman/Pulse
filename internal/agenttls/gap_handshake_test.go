package agenttls

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The agent sends its API token with every request. With a pinned certificate,
// or a server nobody vouches for, that token must never leave the machine, and
// "skip verification" must not switch the pin off.
func TestGapTokenOnlyReachesATrustedServer(t *testing.T) {
	reached := false
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()

	sum := sha256.Sum256(server.Certificate().Raw)
	pin := hex.EncodeToString(sum[:])
	var spaced []string
	for i := 0; i < len(pin); i += 2 {
		spaced = append(spaced, strings.ToUpper(pin[i:i+2]))
	}
	other := sha256.Sum256([]byte("another certificate"))
	wrongPin := hex.EncodeToString(other[:])
	bundle := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(bundle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name     string
		bundle   string
		insecure bool
		pin      string
		want     bool
	}{
		{name: "unknown certificate"},
		{name: "own CA", bundle: bundle, want: true},
		{name: "right pin", pin: pin, want: true},
		{name: "right pin as browsers show it", pin: strings.Join(spaced, ":"), want: true},
		{name: "wrong pin", pin: wrongPin},
		{name: "wrong pin with verification skipped", pin: wrongPin, insecure: true},
		{name: "wrong pin with a CA that fits", pin: wrongPin, bundle: bundle},
		{name: "verification skipped", insecure: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, err := NewClientTLSConfig(tc.bundle, tc.insecure, tc.pin)
			if err != nil {
				t.Fatal(err)
			}
			transport := &http.Transport{TLSClientConfig: config}
			defer transport.CloseIdleConnections()
			reached = false
			resp, err := (&http.Client{Transport: transport}).Get(server.URL)
			if err == nil {
				resp.Body.Close()
			}
			if (err == nil) != tc.want || reached != tc.want {
				t.Fatalf("request reached the server = %v (error %v), want %v", reached, err, tc.want)
			}
		})
	}
}
