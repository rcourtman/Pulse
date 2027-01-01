package agentexec

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// An agent whose host lost power leaves its socket open with nothing arriving.
func TestSilentAgentSessionsEnd(t *testing.T) {
	for name, channel := range map[string]struct {
		handler   func(*Server) http.HandlerFunc
		connected func(*Server) bool
	}{
		"command": {
			func(s *Server) http.HandlerFunc { return s.HandleWebSocket },
			func(s *Server) bool { return s.IsAgentConnected("a1") },
		},
		"proxmox relay": {
			func(s *Server) http.HandlerFunc { return s.HandleProxmoxProxyWebSocket },
			func(s *Server) bool { return s.IsProxmoxProxyConnected("a1") },
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := NewServer(allowAllTestTokens)
			defer s.Shutdown()
			s.pingInterval = 20 * time.Millisecond
			s.sessionReadTimeout = 300 * time.Millisecond
			ts := httptest.NewServer(channel.handler(s))
			defer ts.Close()
			conn := mustDialAgentExec(t, ts.URL)
			defer conn.Close()
			if !registerTestAgent(t, conn, "a1", "any").Success {
				t.Fatal("registration refused")
			}

			// A live agent reads, and sends its own ping now and then.
			stop, stopped := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(stopped)
				ping := mustNewMessage(t, MsgTypeAgentPing, "", nil)
				for {
					select {
					case <-stop:
						return
					case <-time.After(50 * time.Millisecond):
						_ = conn.WriteJSON(ping)
					}
				}
			}()
			time.Sleep(900 * time.Millisecond)
			if !channel.connected(s) {
				t.Fatal("a session that keeps pinging was ended")
			}

			close(stop)
			<-stopped
			waitFor(t, 3*time.Second, func() bool { return !channel.connected(s) })
		})
	}
}

func TestAnsweringServerPingsKeepsSession(t *testing.T) {
	s := NewServer(allowAllTestTokens)
	defer s.Shutdown()
	s.pingInterval = 20 * time.Millisecond
	s.sessionReadTimeout = 300 * time.Millisecond
	ts := newWSServer(t, s)
	defer ts.Close()
	conn := mustDialAgentExec(t, ts.URL)
	defer conn.Close()
	registerTestAgent(t, conn, "a1", "any")
	_ = conn.SetReadDeadline(time.Time{})
	go func() {
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	time.Sleep(900 * time.Millisecond)
	if !s.IsAgentConnected("a1") {
		t.Fatal("a session that answers pings was ended")
	}
}

func TestCommandToSilentAgentFailsBeforeItsTimeout(t *testing.T) {
	s := NewServer(allowAllTestTokens)
	defer s.Shutdown()
	s.sessionReadTimeout = 200 * time.Millisecond
	ts := newWSServer(t, s)
	defer ts.Close()
	conn := mustDialAgentExec(t, ts.URL)
	defer conn.Close()
	registerTestAgent(t, conn, "a1", "any")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.ExecuteCommand(ctx, "a1", ExecuteCommandPayload{Command: "uptime", Timeout: 60}); err == nil || ctx.Err() != nil {
		t.Fatalf("command to a dead agent waited out its timeout: %v", err)
	}
}
