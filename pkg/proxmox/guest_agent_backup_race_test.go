package proxmox

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGuestAgentBackupDuringReplicationCheck(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                   string
		statusCode, configCode int
		reason                 string
	}{
		{"backup", 200, 200, "vm-locked"},
		{"status unsupported", 404, 200, "vm-locked"},
		{"status not implemented", 501, 200, "vm-locked"},
		{"lock read denied", 200, 403, "lock-unverified"},
		{"lock read timeout", 200, 504, "lock-unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var blocked, pause atomic.Bool
			var configs, statuses, commands atomic.Int32
			started, resume := make(chan struct{}), make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body string
				switch {
				case strings.HasSuffix(r.URL.Path, "/cluster/replication"):
					body = replicationInventoryWithGuest
				case strings.HasSuffix(r.URL.Path, "/config"):
					configs.Add(1)
					body = `{"data":{}}`
					if blocked.Load() {
						if tc.configCode != http.StatusOK {
							http.Error(w, "config unavailable", tc.configCode)
							return
						}
						body = `{"data":{"lock":"backup"}}`
					}
				case strings.HasSuffix(r.URL.Path, "/nodes/node/replication"):
					statuses.Add(1)
					if pause.Swap(false) {
						close(started)
						select {
						case <-resume:
						case <-r.Context().Done():
							return
						}
					}
					if tc.statusCode != http.StatusOK {
						http.Error(w, "unsupported", tc.statusCode)
						return
					}
					body = replicationStatusIdle
				case strings.Contains(r.URL.Path, "/agent/"):
					commands.Add(1)
					backupAgentPayload(w, r)
					return
				default:
					http.NotFound(w, r)
					return
				}
				if _, err := io.WriteString(w, body); err != nil {
					t.Errorf("fixture response: %v", err)
				}
			}))
			defer server.Close()
			c := backupTestClient(t, guestAgentFixtureEndpoint(t, server.URL))
			read := func() error {
				_, err := c.GetVMFSInfo(t.Context(), "node", 105)
				return err
			}
			checkCalls := func(config, status, command int32) {
				t.Helper()
				got := [3]int32{configs.Swap(0), statuses.Swap(0), commands.Swap(0)}
				if want := [3]int32{config, status, command}; got != want {
					t.Errorf("config, status, guest calls = %v, want %v", got, want)
				}
			}

			// Guests without a known job still need only the two lock reads.
			if err := read(); err != nil {
				t.Fatal(err)
			}
			checkCalls(2, 0, 1)
			readReplicationInventory(t, c)
			pause.Store(true)
			result := make(chan error, 1)
			go func() { result <- read() }()
			select {
			case <-started:
			case err := <-result:
				t.Fatalf("read ended before replication check: %v", err)
			}
			blocked.Store(true)
			_, other := c.GetVMAgentVersion(t.Context(), "node", 105)
			close(resume)
			if err := <-result; GuestAgentDeferredReason(err) != tc.reason {
				t.Fatalf("after replication check: %v, want %s", err, tc.reason)
			}
			if GuestAgentDeferredReason(other) != "agent-busy" {
				t.Errorf("overlapping read: %v, want agent-busy", other)
			}
			// Merely dropping a guest reply at the postcheck is too late.
			checkCalls(2, 1, 0)
			if err := read(); GuestAgentDeferredReason(err) != tc.reason {
				t.Fatalf("blocked retry: %v, want %s", err, tc.reason)
			}
			checkCalls(1, 0, 0)
			blocked.Store(false)
			if err := read(); err != nil {
				t.Fatal(err)
			}
			checkCalls(3, 1, 1)
		})
	}
}
