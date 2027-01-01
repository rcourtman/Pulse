package relay

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1" // #nosec G505 -- the WebSocket handshake is defined with SHA-1
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog"
)

// browserHarness plays the relay for one connected client.
type browserHarness struct {
	client  *Client
	sendCh  chan []byte
	limiter chan struct{}
	wg      sync.WaitGroup
	ctx     context.Context
}

func newBrowserHarness(t *testing.T, handler http.Handler) *browserHarness {
	t.Helper()
	client := NewClient(Config{
		Enabled:   true,
		ServerURL: "wss://relay.example.test/ws/instance",
		Companion: CompanionConfig{BrowserRemoteEnabled: true, BrowserTokenHash: "first"},
	}, ClientDeps{
		LicenseTokenFunc: func() string { return "token" },
		TokenValidator:   func(string) bool { return true },
		LocalAddr:        "127.0.0.1:7655",
		LocalHandler:     handler,
	}, zerolog.Nop())
	client.browser = newBrowserTunnel()
	ctx, cancel := context.WithCancel(context.Background())
	h := &browserHarness{client: client, sendCh: make(chan []byte, 16), limiter: make(chan struct{}, 4), ctx: ctx}
	t.Cleanup(func() {
		cancel()
		h.wg.Wait()
	})
	return h
}

func (h *browserHarness) send(t *testing.T, req CompanionHTTPRequest) {
	t.Helper()
	frame, err := NewControlFrame(FrameCompanionHTTP, 0, req)
	if err != nil {
		t.Fatal(err)
	}
	h.client.handleCompanionHTTPFrame(h.ctx, frame, h.sendCh, h.limiter, &h.wg)
}

func (h *browserHarness) next(t *testing.T) CompanionHTTPResponse {
	t.Helper()
	var data []byte
	select {
	case data = <-h.client.browser.out:
	case data = <-h.sendCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a response frame")
	}
	frame, err := DecodeFrame(data)
	if err != nil {
		t.Fatal(err)
	}
	var resp CompanionHTTPResponse
	if err := UnmarshalControlPayload(frame.Payload, &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

// tunnelConn is the browser's end of the tunnelled connection.
type tunnelConn struct {
	net.Conn
	h    *browserHarness
	t    *testing.T
	id   string
	rest []byte
	done bool
}

func (c *tunnelConn) Read(p []byte) (int, error) {
	for len(c.rest) == 0 {
		if c.done {
			return 0, io.EOF
		}
		resp := c.h.next(c.t)
		c.rest, _ = base64.StdEncoding.DecodeString(resp.Body)
		c.done = resp.Done
	}
	n := copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

func (c *tunnelConn) Write(p []byte) (int, error) {
	c.h.send(c.t, CompanionHTTPRequest{ID: c.id, Stream: true, Body: base64.StdEncoding.EncodeToString(p)})
	return len(p), nil
}

func webSocketRequest(id, origin string) CompanionHTTPRequest {
	return CompanionHTTPRequest{
		ID: id, Method: http.MethodGet, Path: "/ws?org_id=default", WebSocket: true,
		Headers: map[string][]string{
			"Origin":                {origin},
			"Cookie":                {"pulse_session=browser"},
			"X-Proxy-Secret":        {"spoofed"},
			"Sec-WebSocket-Key":     {"dGhlIHNhbXBsZSBub25jZQ=="},
			"Sec-WebSocket-Version": {"13"},
		},
	}
}

func echoWebSocketHandler(t *testing.T) http.Handler {
	upgrader := websocket.Upgrader{EnableCompression: true} // same-origin check
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Proxy-Secret") != "" || r.Header.Get("Via") != relayViaHeader || r.Header.Get("Cookie") != "pulse_session=browser" || r.RemoteAddr != relayLocalRemoteAddr {
			t.Errorf("unexpected request: remote=%q headers=%v", r.RemoteAddr, r.Header)
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			kind, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if err := conn.WriteMessage(kind, append([]byte("echo "), msg...)); err != nil {
				return
			}
		}
	})
}

func (h *browserHarness) openSocket(t *testing.T, id string) *websocket.Conn {
	t.Helper()
	req := webSocketRequest(id, "https://relay.example.test")
	h.send(t, req)
	resp := h.next(t)
	if resp.Status != http.StatusSwitchingProtocols || resp.Done {
		t.Fatalf("open = %+v, want 101", resp)
	}
	// Replay the handshake to a real client, then hand it the tunnel.
	var head bytes.Buffer
	fmt.Fprintf(&head, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n")
	for k, vals := range resp.Headers {
		fmt.Fprintf(&head, "%s: %s\r\n", k, vals[0])
	}
	head.WriteString("\r\n")
	tunnel := &tunnelConn{h: h, t: t, id: id}
	parsed, err := http.ReadResponse(bufio.NewReader(&head), nil)
	if err != nil || parsed.Header.Get("Sec-Websocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("handshake = %+v err=%v", parsed, err)
	}
	return webSocketOverTunnel(t, tunnel)
}

// webSocketOverTunnel gives gorilla a client connection whose handshake is done.
func webSocketOverTunnel(t *testing.T, tunnel *tunnelConn) *websocket.Conn {
	t.Helper()
	shim := &handshakeShim{tunnelConn: tunnel}
	target, _ := url.Parse("ws://relay.example.test/ws")
	// Pieces as large as a relay frame: a flood of small ones would fill the
	// inbound queue on a busy machine, which cuts the connection by design.
	conn, _, err := websocket.NewClient(shim, target, nil, 1024, 32*1024)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestCompanionWebSocketCarriesMessagesBothWays(t *testing.T) {
	h := newBrowserHarness(t, echoWebSocketHandler(t))
	conn := h.openSocket(t, "live")
	for _, msg := range []string{"ping", strings.Repeat("large state ", 20_000)} {
		// Uploads arrive in frame-sized pieces from the relay.
		if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
			t.Fatal(err)
		}
		_, got, err := conn.ReadMessage()
		if err != nil || string(got) != "echo "+msg {
			t.Fatalf("read %d bytes, err=%v", len(got), err)
		}
	}
	h.send(t, CompanionHTTPRequest{ID: "live", Stream: true, Done: true})
	h.wg.Wait()
	if n := len(h.client.browser.sockets); n != 0 {
		t.Fatalf("%d sockets left after the browser closed", n)
	}
}

func TestCompanionWebSocketRefusals(t *testing.T) {
	h := newBrowserHarness(t, echoWebSocketHandler(t))
	other := webSocketRequest("other-origin", "https://evil.example")
	h.send(t, other)
	if resp := h.next(t); resp.Status != http.StatusForbidden || !resp.Done {
		t.Fatalf("other origin = %+v, want 403", resp)
	}
	path := webSocketRequest("other-path", "https://relay.example.test")
	path.Path = "/api/agents/ws"
	h.send(t, path)
	if resp := h.next(t); resp.Status != http.StatusBadRequest || !resp.Done {
		t.Fatalf("other path = %+v, want 400", resp)
	}
}

func TestCompanionWebSocketEndsWhenAccessChanges(t *testing.T) {
	for name, cfg := range map[string]CompanionConfig{
		"turned off": {BrowserTokenHash: "first"},
		"new link":   {BrowserRemoteEnabled: true, BrowserTokenHash: "second"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newBrowserHarness(t, echoWebSocketHandler(t))
			h.openSocket(t, "live")
			_ = h.client.UpdateCompanionConfig(cfg, CompanionSyncOptions{})
			done := make(chan struct{})
			go func() { h.wg.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the live connection stayed open")
			}
		})
	}
}

// A full send queue must delay a file, not leave a piece out of it.
func TestCompanionResponseWaitsForRoom(t *testing.T) {
	body := bytes.Repeat([]byte("0123456789abcdef"), 64*1024) // 1 MiB
	h := newBrowserHarness(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) }))
	h.client.browser.out = make(chan []byte, 2)
	h.send(t, CompanionHTTPRequest{ID: "file", Method: http.MethodGet, Path: "/assets/index.js"})
	time.Sleep(100 * time.Millisecond)
	var got []byte
	for {
		resp := h.next(t)
		chunk, err := base64.StdEncoding.DecodeString(resp.Body)
		if err != nil || resp.Error != "" {
			t.Fatalf("response = %+v err=%v", resp, err)
		}
		got = append(got, chunk...)
		if resp.Done {
			break
		}
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("got %d of %d bytes", len(got), len(body))
	}
}

// handshakeShim answers gorilla's own handshake locally and then exposes the tunnel.
type handshakeShim struct {
	*tunnelConn
	reply *bytes.Reader
}

func (s *handshakeShim) Write(p []byte) (int, error) {
	if s.reply == nil {
		req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(p)))
		if err != nil {
			return 0, err
		}
		s.reply = bytes.NewReader([]byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + websocketAcceptKey(req.Header.Get("Sec-WebSocket-Key")) + "\r\n\r\n"))
		return len(p), nil
	}
	return s.tunnelConn.Write(p)
}

func (s *handshakeShim) Read(p []byte) (int, error) {
	if s.reply != nil && s.reply.Len() > 0 {
		return s.reply.Read(p)
	}
	return s.tunnelConn.Read(p)
}

func (s *handshakeShim) SetDeadline(time.Time) error      { return nil }
func (s *handshakeShim) SetReadDeadline(time.Time) error  { return nil }
func (s *handshakeShim) SetWriteDeadline(time.Time) error { return nil }
func (s *handshakeShim) Close() error                     { return nil }

func websocketAcceptKey(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) // #nosec G401 -- see the import
	return base64.StdEncoding.EncodeToString(sum[:])
}
