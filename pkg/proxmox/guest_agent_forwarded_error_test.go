package proxmox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// guestAgentFirstReplyClient answers the first guest agent command with the
// given reply and every later one with an ordinary payload.
func guestAgentFirstReplyClient(t *testing.T, reply http.HandlerFunc) *Client {
	t.Helper()
	answered := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/config"):
			fmt.Fprint(w, `{"data":{"agent":"1"}}`)
		case !answered:
			answered = true
			reply(w, r)
		default:
			backupAgentPayload(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return backupTestClient(t, guestAgentFixtureEndpoint(t, server.URL))
}

// PVE::QMPClient::cmd hands a guest agent's error reply back as the result, and
// PVE::API2::Qemu::Agent returns it with HTTP 200.
func TestGuestAgentForwardedErrorDoesNotPauseOtherReads(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, reader, class, desc, reason string
		disabled                          bool
	}{
		{"filesystem-not-supported", "filesystem", "GenericError", "this feature or command is not currently supported", GuestAgentReasonCommandUnsupported, false},
		{"filesystem-not-found", "filesystem", "CommandNotFound", "The command guest-get-fsinfo has not been found", GuestAgentReasonCommandUnsupported, false},
		{"os-blocked", "os", "CommandNotFound", "Command guest-get-osinfo has been disabled: the command is not allowed", GuestAgentReasonCommandUnsupported, true},
		{"os-no-release-file", "os", "GenericError", "Failed to open file '/etc/os-release': No such file or directory", "agent-error", false},
		{"network-failure", "network", "GenericError", "getifaddrs failed: Permission denied", "agent-error", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := guestAgentFirstReplyClient(t, func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"data":{"result":{"error":{"class":%q,"desc":%q}}}}`, tc.class, tc.desc)
			})
			reads := backupAgentReads()
			err := reads[tc.reader](context.Background(), c, 105)
			if err == nil || errors.Is(err, ErrGuestAgentDeferred) || !strings.Contains(err.Error(), tc.desc) {
				t.Fatalf("the agent's own answer was lost: %v", err)
			}
			if got := GuestAgentErrorReason(err); got != tc.reason {
				t.Errorf("reason = %q, want %q", got, tc.reason)
			}
			if got := IsGuestAgentCommandDisabled(err); got != tc.disabled {
				t.Errorf("disabled = %t, want %t", got, tc.disabled)
			}
			for name, read := range reads {
				if err := read(context.Background(), c, 105); err != nil {
					t.Errorf("%s read was held back after a finished exchange: %v", name, err)
				}
			}
		})
	}
}

func TestGuestAgentForwardedErrorWhileFrozenKeepsPause(t *testing.T) {
	t.Parallel()
	c := guestAgentFirstReplyClient(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":{"result":{"error":{"class":"CommandNotFound","desc":"Command guest-get-fsinfo has been disabled: the agent is in frozen state"}}}}`)
	})
	if _, err := c.GetVMFSInfo(context.Background(), "node", 105); !errors.Is(err, ErrGuestAgentDeferred) {
		t.Fatalf("frozen guest was not left alone: %v", err)
	}
	if _, err := c.GetVMAgentInfo(context.Background(), "node", 105); GuestAgentDeferredReason(err) != "agent-cooldown" {
		t.Errorf("frozen guest was sent another command: %v", err)
	}
}

// file-read alone goes through check_agent_error, which dies with this prefix.
func TestGuestAgentFileReadErrorDoesNotPauseOtherReads(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, desc string
		disabled   bool
	}{
		{"blocked", "Command guest-file-open has been disabled: the command is not allowed", true},
		{"blocked-older-agent", "The command guest-file-open has been disabled for this instance", true},
		{"no-such-file", "failed to open file '/proc/meminfo' (mode: 'r'): No such file or directory", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := guestAgentFirstReplyClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprintf(w, `{"data":null,"message":%q}`, "Agent error: "+tc.desc+"\n")
			})
			_, err := c.GetVMMemoryAvailabilityFromAgent(context.Background(), "node", 105)
			if err == nil || errors.Is(err, ErrGuestAgentDeferred) {
				t.Fatalf("the agent's own answer was lost: %v", err)
			}
			if got := IsGuestAgentCommandDisabled(err); got != tc.disabled {
				t.Errorf("disabled = %t, want %t", got, tc.disabled)
			}
			if _, err := c.GetVMFSInfo(context.Background(), "node", 105); err != nil {
				t.Errorf("filesystem read was held back after a finished exchange: %v", err)
			}
		})
	}
}
