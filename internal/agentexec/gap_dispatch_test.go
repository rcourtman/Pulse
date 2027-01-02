package agentexec

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func gapRegisterAgent(t *testing.T, url, agentID string) *websocket.Conn {
	t.Helper()
	conn, _, err := dialAgentExecWebSocket(t, url)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	wsWriteMessage(t, conn, mustNewMessage(t, MsgTypeAgentRegister, "", AgentRegisterPayload{AgentID: agentID, Hostname: agentID, Token: "token-" + agentID}))
	if ack := wsReadRegisteredPayload(t, conn); !ack.Success {
		t.Fatalf("agent %s refused: %s", agentID, ack.Message)
	}
	return conn
}

type gapOutcome struct {
	result *CommandResultPayload
	err    error
}

func gapRun(s *Server, agentID, requestID, command string) <-chan gapOutcome {
	done := make(chan gapOutcome, 1)
	go func() {
		result, err := s.ExecuteCommand(context.Background(), agentID, ExecuteCommandPayload{RequestID: requestID, Command: command, Timeout: 5, Trusted: true})
		done <- gapOutcome{result, err}
	}()
	return done
}

// gapSettled returns once the server has handled everything conn sent before.
func gapSettled(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	wsWriteMessage(t, conn, mustNewMessage(t, MsgTypeAgentPing, "", nil))
	if msg := wsReadRawMessage(t, conn); msg.Type != MsgTypePong {
		t.Fatalf("agent received %q, want only the pong", msg.Type)
	}
}

// One machine must not be able to answer a command that was sent to another:
// the user would see, and act on, output from the wrong host.
func TestGapResultFromAnotherAgentIsNotAccepted(t *testing.T) {
	t.Parallel()
	s := NewServer(allowAllTestTokens)
	ts := newWSServer(t, s)
	defer ts.Close()
	asked := gapRegisterAgent(t, ts.URL, "asked")
	other := gapRegisterAgent(t, ts.URL, "other")

	done := gapRun(s, "asked", "req-1", "uptime")
	if msg := wsReadRawMessage(t, asked); msg.Type != MsgTypeExecuteCmd {
		t.Fatalf("agent received %q, want its command", msg.Type)
	}
	wsWriteMessage(t, other, mustNewMessage(t, MsgTypeCommandResult, "", CommandResultPayload{RequestID: "req-1", Success: true, Stdout: "from other"}))
	gapSettled(t, other)
	wsWriteMessage(t, asked, mustNewMessage(t, MsgTypeCommandResult, "", CommandResultPayload{RequestID: "req-1", Success: true, Stdout: "from asked"}))

	if got := <-done; got.err != nil || got.result.Stdout != "from asked" {
		t.Fatalf("result = %+v, %v, want the output of the machine that was asked", got.result, got.err)
	}
}

// Sending the same request twice must not run the command twice, and must not
// take the answer away from the caller who is already waiting.
func TestGapRepeatedRequestIsNotDispatchedTwice(t *testing.T) {
	t.Parallel()
	s := NewServer(allowAllTestTokens)
	ts := newWSServer(t, s)
	defer ts.Close()
	conn := gapRegisterAgent(t, ts.URL, "a1")

	first := gapRun(s, "a1", "req-1", "systemctl restart nginx")
	if msg := wsReadRawMessage(t, conn); msg.Type != MsgTypeExecuteCmd {
		t.Fatalf("agent received %q, want the command", msg.Type)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if result, err := s.ExecuteCommand(ctx, "a1", ExecuteCommandPayload{RequestID: "req-1", Command: "systemctl restart nginx", Trusted: true}); err == nil {
		t.Errorf("repeated command = %+v, want an error", result)
	}
	if result, err := s.ReadFile(ctx, "a1", ReadFilePayload{RequestID: "req-1", Path: "/etc/hosts"}); err == nil {
		t.Errorf("file read under the same id = %+v, want an error", result)
	}
	gapSettled(t, conn) // fails if either was sent to the agent

	wsWriteMessage(t, conn, mustNewMessage(t, MsgTypeCommandResult, "", CommandResultPayload{RequestID: "req-1", Success: true, Stdout: "restarted"}))
	if got := <-first; got.err != nil || got.result.Stdout != "restarted" {
		t.Fatalf("first caller got %+v, %v, want its result", got.result, got.err)
	}
}

// An approval is for one command, on one target, on one machine, for a short
// time. A grant that is reused for anything else must not work, whether the
// command is changed or the grant itself is edited to match.
func TestGapApprovalGrantCoversOnlyWhatWasApproved(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	approved := ExecuteCommandPayload{RequestID: "req-1", Command: "systemctl restart nginx", ApprovalID: "approval-1", TargetType: "container", TargetID: "101"}
	issue := func() ExecuteCommandPayload {
		grant, err := NewCommandApprovalGrant(DeriveApprovalGrantKey("token"), "agent-1", approved, now, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		cmd := approved
		cmd.ApprovalGrant = grant
		return cmd
	}
	// Grants travel as JSON; a round trip must not invalidate them.
	encoded, err := json.Marshal(issue())
	if err != nil {
		t.Fatal(err)
	}
	var received ExecuteCommandPayload
	if err := json.Unmarshal(encoded, &received); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCommandApprovalGrant("token", "agent-1", received, now.Add(30*time.Second)); err != nil {
		t.Fatalf("approved command refused: %v", err)
	}

	for name, tc := range map[string]struct {
		token, agent string
		at           time.Duration
		change       func(*ExecuteCommandPayload)
	}{
		"another machine's token": {token: "other-token"},
		"another machine":         {agent: "agent-2"},
		"another container":       {change: func(c *ExecuteCommandPayload) { c.TargetID = "102" }},
		"the host instead":        {change: func(c *ExecuteCommandPayload) { c.TargetType, c.TargetID = "agent", "" }},
		"another request":         {change: func(c *ExecuteCommandPayload) { c.RequestID = "req-2" }},
		"another approval":        {change: func(c *ExecuteCommandPayload) { c.ApprovalID = "approval-2" }},
		"container edited in both": {change: func(c *ExecuteCommandPayload) {
			c.TargetID, c.ApprovalGrant.TargetID = "102", "102"
			c.ApprovalGrant.CommandHash = ComputeCommandApprovalHash(c.Command, c.TargetType, c.TargetID)
		}},
		"request edited in both":  {change: func(c *ExecuteCommandPayload) { c.RequestID, c.ApprovalGrant.RequestID = "req-2", "req-2" }},
		"approval edited in both": {change: func(c *ExecuteCommandPayload) { c.ApprovalID, c.ApprovalGrant.ApprovalID = "approval-2", "approval-2" }},
		"machine edited in both":  {agent: "agent-2", change: func(c *ExecuteCommandPayload) { c.ApprovalGrant.AgentID = "agent-2" }},
		"lifetime extended":       {at: time.Hour, change: func(c *ExecuteCommandPayload) { c.ApprovalGrant.ExpiresAt = now.Add(2 * time.Hour) }},
		"issued in the future":    {at: -time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := issue()
			if tc.change != nil {
				tc.change(&cmd)
			}
			token, agent := "token", "agent-1"
			if tc.token != "" {
				token = tc.token
			}
			if tc.agent != "" {
				agent = tc.agent
			}
			if err := VerifyCommandApprovalGrant(token, agent, cmd, now.Add(tc.at)); err == nil {
				t.Fatal("the approval was accepted for something that was not approved")
			}
		})
	}
}
