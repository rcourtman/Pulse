package relay

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	companionWebSocketPath         = "/ws"
	companionWebSocketOpenTimeout  = 15 * time.Second
	companionMaxWebSockets         = 16
	companionWebSocketInboundQueue = 64
)

// browserTunnel is the browser access state of one relay connection.
type browserTunnel struct {
	out chan []byte // frames for browsers, sent when nothing else is waiting

	mu      sync.Mutex
	sockets map[string]*browserSocket
}

// browserSocket carries one browser WebSocket. in holds what the browser sent.
type browserSocket struct {
	in     chan []byte
	cancel context.CancelFunc
}

func newBrowserTunnel() *browserTunnel {
	return &browserTunnel{
		out:     make(chan []byte, sendChBufferSize),
		sockets: make(map[string]*browserSocket),
	}
}

// open registers a socket, or returns nil when there are too many.
func (b *browserTunnel) open(ctx context.Context, id string) (*browserSocket, context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if id == "" || b.sockets[id] != nil || len(b.sockets) >= companionMaxWebSockets {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	socket := &browserSocket{in: make(chan []byte, companionWebSocketInboundQueue), cancel: cancel}
	b.sockets[id] = socket
	return socket, ctx
}

func (b *browserTunnel) close(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if socket := b.sockets[id]; socket != nil {
		socket.cancel()
		delete(b.sockets, id)
	}
}

func (b *browserTunnel) closeSockets() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, socket := range b.sockets {
		socket.cancel()
	}
}

// receive passes on bytes from the browser. It runs on the connection's reader
// and never waits: a page sends only small, occasional messages, so one that
// fills the queue is cut off.
func (b *browserTunnel) receive(req CompanionHTTPRequest) {
	b.mu.Lock()
	socket := b.sockets[req.ID]
	b.mu.Unlock()
	if socket == nil {
		return
	}
	data, err := base64.StdEncoding.DecodeString(req.Body)
	if err != nil || req.Done {
		socket.cancel()
		return
	}
	select {
	case socket.in <- data:
	default:
		socket.cancel()
	}
}

// handleCompanionWebSocket opens Pulse's live update connection for a browser.
// Pulse itself answers the handshake, so its sign-in, origin and permission
// checks apply, and the bytes after it pass through unread in both directions.
func (p *HTTPProxy) handleCompanionWebSocket(
	ctx context.Context,
	req CompanionHTTPRequest,
	relayURL string,
	socket *browserSocket,
	sendResp func(CompanionHTTPResponse) bool,
) {
	fail := func(status int, message string) {
		sendResp(CompanionHTTPResponse{ID: req.ID, Status: status, Error: message, Done: true})
	}
	localURL, err := p.localAPIURL(req.Path)
	if err != nil || localURL.Path != companionWebSocketPath || req.Method != http.MethodGet {
		fail(http.StatusBadRequest, "invalid live update request")
		return
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, localURL.String(), nil)
	if err != nil {
		fail(http.StatusInternalServerError, "failed to construct local request")
		return
	}
	for k, vals := range req.Headers {
		if allowedCompanionBrowserHeader(k) {
			httpReq.Header[http.CanonicalHeaderKey(k)] = append([]string(nil), vals...)
		}
	}
	httpReq.Header.Set("Via", relayViaHeader)
	httpReq.Header.Set("Connection", "Upgrade")
	httpReq.Header.Set("Upgrade", "websocket")
	// The page came from the relay's address. Naming it here lets Pulse accept
	// that origin and go on refusing any other.
	if relay, err := url.Parse(relayURL); err == nil && relay.Host != "" {
		httpReq.Host = relay.Host
	}

	conn, err := p.dialLocal(ctx)
	if err != nil {
		fail(http.StatusBadGateway, "local Pulse handler unavailable")
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	_ = conn.SetDeadline(time.Now().Add(companionWebSocketOpenTimeout))
	reader := bufio.NewReader(conn)
	resp, err := writeRequest(conn, reader, httpReq)
	if err != nil {
		fail(http.StatusBadGateway, "local Pulse handler unavailable")
		return
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = resp.Body.Close()
		fail(resp.StatusCode, http.StatusText(resp.StatusCode))
		return
	}
	_ = conn.SetDeadline(time.Time{})

	headers := make(map[string][]string)
	for k, vals := range resp.Header {
		if strings.HasPrefix(strings.ToLower(k), "sec-websocket-") {
			headers[k] = vals
		}
	}
	if !sendResp(CompanionHTTPResponse{ID: req.ID, Status: http.StatusSwitchingProtocols, Headers: headers, Chunk: true}) {
		return
	}

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case data := <-socket.in:
				if _, err := conn.Write(data); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()

	buf := make([]byte, companionHTTPChunkSize)
	for {
		n, err := reader.Read(buf)
		if n > 0 && !sendResp(CompanionHTTPResponse{ID: req.ID, Body: base64.StdEncoding.EncodeToString(buf[:n]), Chunk: true}) {
			return
		}
		if err != nil {
			break
		}
	}
	sendResp(CompanionHTTPResponse{ID: req.ID, Chunk: true, Done: true})
}

func writeRequest(conn net.Conn, reader *bufio.Reader, req *http.Request) (*http.Response, error) {
	// A pipe has no buffer, and the handler can answer before it reads it all.
	written := make(chan error, 1)
	go func() { written <- req.Write(conn) }()
	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, err
	}
	return resp, <-written
}

// dialLocal connects to Pulse's own HTTP handler. Like handlerTransport, it
// serves the handler in-process when it has one, because the main listener may
// use TLS or another address.
func (p *HTTPProxy) dialLocal(ctx context.Context) (net.Conn, error) {
	if p.localHandler == nil {
		return (&net.Dialer{}).DialContext(ctx, "tcp", p.localAddr)
	}
	client, server := net.Pipe()
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.RemoteAddr = relayLocalRemoteAddr
			p.localHandler.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: companionWebSocketOpenTimeout,
	}
	srv.SetKeepAlivesEnabled(false)
	go func() { _ = srv.Serve(&singleConnListener{conn: server}) }()
	return client, nil
}

// singleConnListener hands out one connection and then ends.
type singleConnListener struct {
	conn net.Conn
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	if l.conn == nil {
		return nil, errors.Join(net.ErrClosed, io.EOF)
	}
	conn := l.conn
	l.conn = nil
	return conn, nil
}

func (l *singleConnListener) Close() error   { return nil }
func (l *singleConnListener) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }
