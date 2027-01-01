package agentexec

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// slowCloseListener holds the close of its first connection, the way closing a
// TLS connection to a peer that stopped reading does.
type slowCloseListener struct {
	net.Listener
	accepted atomic.Int32
	closing  chan struct{}
	release  chan struct{}
}

func (l *slowCloseListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil || l.accepted.Add(1) != 1 {
		return conn, err
	}
	return &slowCloseConn{Conn: conn, listener: l}, nil
}

type slowCloseConn struct {
	net.Conn
	listener *slowCloseListener
	closed   atomic.Bool
}

func (c *slowCloseConn) Close() error {
	if c.closed.CompareAndSwap(false, true) {
		close(c.listener.closing)
		<-c.listener.release
	}
	return c.Conn.Close()
}

// A poll that runs while an agent reconnects must not reach the agent before
// its registration answer, or the agent drops the new connection too.
func TestProxmoxRelayReconnectIsAnsweredBeforePolls(t *testing.T) {
	s := NewServer(allowAllTestTokens)
	defer s.Shutdown()
	ts := httptest.NewUnstartedServer(http.HandlerFunc(s.HandleProxmoxProxyWebSocket))
	listener := &slowCloseListener{Listener: ts.Listener, closing: make(chan struct{}), release: make(chan struct{})}
	ts.Listener = listener
	ts.Start()
	defer ts.Close()

	registerTestAgent(t, mustDialAgentExec(t, ts.URL), "a1", "any")

	second := mustDialAgentExec(t, ts.URL)
	wsWriteMessage(t, second, mustNewMessage(t, MsgTypeAgentRegister, "", AgentRegisterPayload{AgentID: "a1", Hostname: "a1", Token: "any"}))
	<-listener.closing
	ctx, cancel := context.WithCancel(context.Background())
	polled := make(chan struct{})
	go func() {
		defer close(polled)
		_, _ = s.ProxyProxmoxAPI(ctx, "a1", ProxmoxAPIProxyPayload{Target: ProxmoxProxyTargetPVE, Path: "/api2/json/nodes"})
	}()
	time.Sleep(100 * time.Millisecond)
	close(listener.release)

	_ = second.SetReadDeadline(time.Now().Add(3 * time.Second))
	var first Message
	err := second.ReadJSON(&first)
	cancel()
	<-polled
	if err != nil || first.Type != MsgTypeRegistered {
		t.Fatalf("first message = %q (%v), want the registration answer", first.Type, err)
	}
}

func TestProxmoxRelaySessionEndsWhenItsAnswerCannotBeSent(t *testing.T) {
	orig := writeTextMessage
	t.Cleanup(func() { writeTextMessage = orig })
	writeTextMessage = func(*websocket.Conn, []byte) error { return errors.New("write failure") }

	s := NewServer(allowAllTestTokens)
	ts := httptest.NewServer(http.HandlerFunc(s.HandleProxmoxProxyWebSocket))
	defer ts.Close()
	conn := mustDialAgentExec(t, ts.URL)
	wsWriteMessage(t, conn, mustNewMessage(t, MsgTypeAgentRegister, "", AgentRegisterPayload{AgentID: "a1", Hostname: "a1", Token: "any"}))
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("expected the server to close the connection")
	}
	if s.IsProxmoxProxyConnected("a1") {
		t.Fatal("the agent is still shown as connected after its connection closed")
	}
}
