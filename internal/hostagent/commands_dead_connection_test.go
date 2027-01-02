package hostagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog"
)

// registeringServer admits every session and hands its connection to serve.
func registeringServer(t *testing.T, serve func(*websocket.Conn)) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var registration wsMessage
		if err := conn.ReadJSON(&registration); err != nil {
			return
		}
		payload, _ := json.Marshal(registeredPayload{Success: true})
		if err := conn.WriteJSON(wsMessage{Type: msgTypeRegistered, Timestamp: time.Now(), Payload: payload}); err != nil {
			return
		}
		serve(conn)
	}))
	t.Cleanup(server.Close)
	return server
}

func deadConnectionClient(url string) *CommandClient {
	return &CommandClient{
		pulseURL: url, apiToken: "token", agentID: "agent-1", hostname: "host-1",
		platform: "linux", version: "1.2.3", logger: zerolog.Nop(), done: make(chan struct{}),
		pingInterval: 20 * time.Millisecond, readTimeout: 300 * time.Millisecond,
	}
}

// A dropped NAT or firewall entry leaves the socket open on both ends with
// nothing arriving. Without a read deadline the session stayed "connected".
func TestCommandSessionEndsWhenPulseGoesSilent(t *testing.T) {
	release := make(chan struct{})
	server := registeringServer(t, func(*websocket.Conn) { <-release })
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- deadConnectionClient(server.URL).connectAndHandle(ctx) }()
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("silent session ended without an error, so Run would not back off")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("session to a silent Pulse never ended, so the agent cannot reconnect")
	}
}

func TestCommandSessionStaysUpWhilePulseAnswers(t *testing.T) {
	for name, answer := range map[string]func(*websocket.Conn) error{
		"agent pong":     func(conn *websocket.Conn) error { return conn.WriteJSON(wsMessage{Type: msgTypePong}) },
		"websocket ping": func(conn *websocket.Conn) error { return conn.WriteMessage(websocket.PingMessage, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			server := registeringServer(t, func(conn *websocket.Conn) {
				for {
					var msg wsMessage
					if conn.ReadJSON(&msg) != nil || answer(conn) != nil {
						return
					}
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ended := make(chan error, 1)
			go func() { ended <- deadConnectionClient(server.URL).connectAndHandle(ctx) }()
			select {
			case err := <-ended:
				t.Fatalf("live session ended: %v", err)
			case <-time.After(900 * time.Millisecond):
			}
		})
	}
}
