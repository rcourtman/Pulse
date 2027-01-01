//go:build !windows

package hostagent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog"
)

// gapPulse accepts one agent and hands its connection to the test.
func gapPulse(t *testing.T) (*CommandClient, <-chan *websocket.Conn) {
	t.Helper()
	conns := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		var registration wsMessage
		if err := conn.ReadJSON(&registration); err != nil {
			t.Errorf("registration: %v", err)
			return
		}
		accepted, _ := json.Marshal(registeredPayload{Success: true})
		if err := conn.WriteJSON(wsMessage{Type: msgTypeRegistered, Payload: accepted}); err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		conns <- conn
	}))
	t.Cleanup(server.Close)
	return &CommandClient{
		pulseURL: server.URL, agentID: "agent-1", hostname: "host-1", apiToken: "token",
		logger: zerolog.Nop(), stateDir: t.TempDir(), done: make(chan struct{}),
	}, conns
}

func gapSend(t *testing.T, conn *websocket.Conn, payload executeCommandPayload) {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(wsMessage{Type: msgTypeExecuteCmd, ID: payload.RequestID, Payload: encoded}); err != nil {
		t.Fatal(err)
	}
}

func gapWait[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// When Pulse goes away in the middle of a command, nobody will ever read its
// result, and Pulse may send it again after the reconnect. The agent must stop
// it, children included, or copies pile up on the host.
func TestGapLostConnectionStopsTheRunningCommand(t *testing.T) {
	client, conns := gapPulse(t)
	fifo := filepath.Join(t.TempDir(), "alive")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- client.connectAndHandle(context.Background()) }()
	conn := gapWait(t, "the agent", conns)

	// Every process of the command holds the pipe open, so the reader sees its
	// end only once all of them are gone.
	started, gone := make(chan string, 1), make(chan struct{})
	go func() {
		defer close(gone)
		pipe, err := os.Open(fifo)
		if err != nil {
			started <- err.Error()
			return
		}
		defer pipe.Close()
		first := make([]byte, 2)
		_, _ = io.ReadFull(pipe, first)
		started <- string(first)
		_, _ = io.Copy(io.Discard, pipe)
	}()
	gapSend(t, conn, executeCommandPayload{RequestID: "req-1", Command: "exec 3>" + fifo + "; echo up >&3; sleep 30 & wait", Trusted: true, Timeout: 30})
	if got := gapWait(t, "the command to start", started); got != "up" {
		t.Fatalf("command start = %q", got)
	}

	_ = conn.Close()
	if err := gapWait(t, "the session to end", ended); err == nil {
		t.Fatal("a lost connection was reported as a normal end, so the agent would not reconnect")
	}
	gapWait(t, "the command to stop", gone)
}

// The agent checks approvals itself, so that a Pulse server that was tampered
// with cannot run what nobody approved. Nothing may start on a refusal.
func TestGapAgentRunsOnlyWhatWasApproved(t *testing.T) {
	client, conns := gapPulse(t)
	ran := filepath.Join(t.TempDir(), "ran")
	touch := "touch " + ran
	go func() { _ = client.connectAndHandle(context.Background()) }()
	conn := gapWait(t, "the agent", conns)
	defer conn.Close()
	approve := func(payload executeCommandPayload) executeCommandPayload {
		return testApprovedCommandPayload(t, client, payload)
	}

	noGrant := executeCommandPayload{RequestID: "no-grant", Command: touch, ApprovalID: "approval-1", TargetType: "agent"}
	otherCommand := approve(executeCommandPayload{RequestID: "other-command", Command: "touch /approved/path"})
	otherCommand.Command = touch
	replayed := approve(executeCommandPayload{RequestID: "original", Command: touch})
	replayed.RequestID = "replayed"
	blocked := approve(executeCommandPayload{RequestID: "blocked", Command: touch + "; : xmrig"})
	blockedTrusted := executeCommandPayload{RequestID: "blocked-trusted", Command: touch + "; : xmrig", Trusted: true}

	for _, payload := range []executeCommandPayload{noGrant, otherCommand, replayed, blocked, blockedTrusted} {
		t.Run(payload.RequestID, func(t *testing.T) {
			gapSend(t, conn, payload)
			result := gapResult(t, conn)
			if result.RequestID != payload.RequestID || result.Success || strings.TrimSpace(result.Error) == "" {
				t.Errorf("result = %+v, want a refusal with a reason", result)
			}
			if _, err := os.Stat(ran); !os.IsNotExist(err) {
				t.Fatalf("the refused command ran (stat error %v)", err)
			}
		})
	}

	gapSend(t, conn, approve(executeCommandPayload{RequestID: "approved", Command: touch}))
	if result := gapResult(t, conn); !result.Success {
		t.Fatalf("approved command = %+v, want it to run", result)
	}
	if _, err := os.Stat(ran); err != nil {
		t.Fatalf("approved command did not run: %v", err)
	}
}

func gapResult(t *testing.T, conn *websocket.Conn) commandResultPayload {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		var msg wsMessage
		if err := conn.ReadJSON(&msg); err != nil {
			t.Fatalf("read result: %v", err)
		}
		if msg.Type != msgTypeCommandResult {
			continue
		}
		var result commandResultPayload
		if err := json.Unmarshal(msg.Payload, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
}
