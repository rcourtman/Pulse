package agentexec

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// A dispatched deploy reports on the connection that carried the command, so
// its subscriber must hear when that connection goes, whatever replaced it.
func TestDeploySubscriptionClosesWhenItsDispatchingSessionGoes(t *testing.T) {
	t.Parallel()

	for name, dropSession := range map[string]func(*Server, *atomic.Bool, func()){
		"replaced by a reconnect": func(_ *Server, _ *atomic.Bool, reconnect func()) { reconnect() },
		"token revoked": func(s *Server, valid *atomic.Bool, _ func()) {
			valid.Store(false)
			s.IsAgentConnected("a1")
		},
		"session invalidated": func(s *Server, _ *atomic.Bool, _ func()) {
			ac, _ := s.connectionForOrganization(defaultOrganizationID, "a1")
			s.InvalidateAgentSession(ac.admission)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var valid atomic.Bool
			valid.Store(true)
			s := NewServerWithAdmissionValidator(func(_, agentID, hostname string) (AgentAdmission, bool) {
				return AgentAdmission{TokenID: "token", AgentID: agentID, Hostname: hostname, RuntimeRole: RuntimeRoleLegacyFullTrust}, true
			}, func(AgentAdmission) bool { return valid.Load() })
			ts := newWSServer(t, s)
			defer ts.Close()
			register := func() {
				conn, _, err := dialAgentExecWebSocket(t, ts.URL)
				if err != nil {
					t.Fatalf("Dial: %v", err)
				}
				t.Cleanup(func() { conn.Close() })
				wsWriteMessage(t, conn, mustNewMessage(t, MsgTypeAgentRegister, "", AgentRegisterPayload{
					AgentID: "a1", Hostname: "host1", Token: "any",
				}))
				if ack := wsReadRegisteredPayload(t, conn); !ack.Success {
					t.Fatalf("registration failed: %s", ack.Message)
				}
			}
			register()

			progress := s.SubscribeDeployProgress("a1", "job-1", 1)
			defer s.UnsubscribeDeployProgress("a1", "job-1")
			if err := s.SendDeployInstall(context.Background(), "a1", DeployInstallPayload{RequestID: "r1", JobID: "job-1"}); err != nil {
				t.Fatalf("SendDeployInstall: %v", err)
			}
			dropSession(s, &valid, register)

			select {
			case _, open := <-progress:
				if open {
					t.Fatal("received progress nobody sent")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("deploy subscriber was never told its session had gone")
			}
		})
	}
}
