package truenas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rs/zerolog/log"
)

var errRPCStreamSessionConsumed = errors.New("truenas rpc stream session cannot be reused")

// rpcSessionMutex serializes the sole WebSocket reader/writer, while allowing
// a caller to abandon its wait without interrupting the current session owner.
// Its zero value is usable, including by Client.Close and protocol fixtures.
type rpcSessionMutex struct {
	once  sync.Once
	token chan struct{}
}

func (m *rpcSessionMutex) LockContext(ctx context.Context) error {
	m.once.Do(func() { m.token = make(chan struct{}, 1) })
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case m.token <- struct{}{}:
		if err := ctx.Err(); err != nil {
			m.Unlock()
			return err
		}
		return nil
	}
}

func (m *rpcSessionMutex) Lock()   { _ = m.LockContext(context.Background()) }
func (m *rpcSessionMutex) Unlock() { <-m.token }

// The zero value is usable by transport fixtures as well as NewClient.
func (c *Client) rpcLifetimeContext() context.Context {
	c.rpcLifetimeOnce.Do(func() {
		c.rpcLifetime, c.cancelRPC = context.WithCancel(context.Background())
	})
	return c.rpcLifetime
}

// rpcOperationContext applies the same configured timeout as HTTP requests to
// a serialized RPC/negotiation operation: lock wait, inline authentication, exchange or
// subscription, and its one permitted read retry share a single budget. A
// shorter caller deadline is never extended. Closing the client interrupts
// the current owner as well as queued callers. Keepalive is session-owned.
func (c *Client) rpcOperationContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := c.config.Timeout
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	lifetime := c.rpcLifetimeContext()
	stop := context.AfterFunc(lifetime, cancel)
	if lifetime.Err() != nil {
		cancel()
	}
	return ctx, func() {
		stop()
		cancel()
	}
}

type discardRPCSessionError struct {
	method string
	err    error
}

func (e *discardRPCSessionError) Error() string {
	return fmt.Sprintf("discard truenas rpc session: %v", e.err)
}

func (e *discardRPCSessionError) Unwrap() error { return e.err }

func discardRPCSessionForStreamError(method string, err error) error {
	if err == nil {
		return nil
	}
	var transportErr *RPCTransportError
	if errors.As(err, &transportErr) {
		return err
	}
	return &discardRPCSessionError{method: method, err: err}
}

// TransportMode is the connection-local API transport selected for an
// appliance. A client never changes modes after successful negotiation.
type TransportMode string

const (
	TransportUnknown    TransportMode = "negotiating"
	TransportJSONRPC    TransportMode = "jsonrpc-websocket"
	TransportLegacyREST TransportMode = "legacy-rest"
)

// TransportStatus is a non-secret diagnostic projection of transport and
// authentication state for one appliance.
type TransportStatus struct {
	Mode             TransportMode `json:"mode"`
	Endpoint         string        `json:"endpoint,omitempty"`
	TLS              bool          `json:"tls"`
	Connected        bool          `json:"connected"`
	AuthMechanism    string        `json:"authMechanism,omitempty"`
	ApplianceVersion string        `json:"applianceVersion,omitempty"`
	LegacyReason     string        `json:"legacyReason,omitempty"`
	Reconnects       int           `json:"reconnects,omitempty"`
	LastError        string        `json:"lastError,omitempty"`
	LastConnectedAt  *time.Time    `json:"lastConnectedAt,omitempty"`
}

// RPCError is a structured JSON-RPC method error. Data is intentionally
// reduced to non-secret middleware diagnostics.
type RPCError struct {
	Code    int
	Method  string
	Message string
	Reason  string
	Errname string
}

func (e *RPCError) Error() string {
	if e == nil {
		return "truenas rpc error"
	}
	detail := strings.TrimSpace(e.Reason)
	if detail == "" {
		detail = strings.TrimSpace(e.Message)
	}
	if e.Errname != "" {
		return fmt.Sprintf("truenas rpc %s failed: code=%d errname=%s message=%q", e.Method, e.Code, e.Errname, detail)
	}
	return fmt.Sprintf("truenas rpc %s failed: code=%d message=%q", e.Method, e.Code, detail)
}

// RPCTransportError distinguishes a failed websocket exchange from an
// authoritative middleware method error.
type RPCTransportError struct {
	Method string
	Phase  string
	Err    error
}

func (e *RPCTransportError) Error() string {
	return fmt.Sprintf("%s truenas rpc %s %s: %v", e.Phase, e.Method, transportPhaseNoun(e.Phase), e.Err)
}

func (e *RPCTransportError) Unwrap() error { return e.Err }

func transportPhaseNoun(phase string) string {
	if phase == "write" {
		return "request"
	}
	return "response"
}

type RPCHandshakeError struct {
	StatusCode int
	// Location is the redirect target from the handshake response, when the
	// endpoint answered with a 3xx instead of upgrading the connection.
	Location string
	Err      error
}

func (e *RPCHandshakeError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("dial truenas rpc websocket failed: status=%d: %v", e.StatusCode, e.Err)
	}
	return fmt.Sprintf("dial truenas rpc websocket failed: %v", e.Err)
}

func (e *RPCHandshakeError) Unwrap() error { return e.Err }

// RPCAuthError is an authoritative authentication refusal returned after the
// websocket handshake. It is distinct from a retryable transport failure and
// intentionally carries no credential material.
type RPCAuthError struct {
	Mechanism    string
	ResponseType string
}

func (e *RPCAuthError) Error() string {
	if e == nil {
		return "truenas rpc authentication failed"
	}
	if strings.TrimSpace(e.ResponseType) == "" {
		return fmt.Sprintf("truenas rpc %s authentication failed", e.Mechanism)
	}
	return fmt.Sprintf("truenas rpc %s authentication failed: response_type=%q", e.Mechanism, e.ResponseType)
}

// RPCSignInHeldError means no sign-in took place, so it says nothing about the
// saved key or password. Either TrueNAS refused to look at another sign-in
// from this address, or Pulse stopped just short of that limit.
type RPCSignInHeldError struct {
	Err error // the TrueNAS refusal, nil when Pulse stopped by itself
}

func (e *RPCSignInHeldError) Error() string {
	if e.Err != nil {
		return "TrueNAS is limiting how often it can be signed in to from this address, so the saved key or password was not checked; Pulse waits a minute before it signs in again"
	}
	return "the TrueNAS session kept dropping, so Pulse is waiting up to a minute before it signs in again to stay under the TrueNAS sign-in limit"
}

func (e *RPCSignInHeldError) Unwrap() error { return e.Err }

const (
	// TrueNAS answers 20 sign-ins a minute per method and source address, then
	// refuses the rest with EBUSY whatever the credentials are.
	rpcSignInWindow = time.Minute
	rpcSignInLimit  = 18
	// One poll makes many reads. Without a hold, each of them would offer a
	// refused key again and use up the same limit.
	rpcSignInRefusedHold = 30 * time.Second
)

// rpcSignInGate spaces out sign-ins for one client. Guarded by rpcMu.
type rpcSignInGate struct {
	recent    []time.Time
	heldUntil time.Time
	heldErr   error
}

func (g *rpcSignInGate) check(now time.Time) error {
	if g.heldErr != nil && now.Before(g.heldUntil) {
		return g.heldErr
	}
	g.heldErr = nil
	g.recent = slices.DeleteFunc(g.recent, func(at time.Time) bool { return now.Sub(at) >= rpcSignInWindow })
	if len(g.recent) >= rpcSignInLimit {
		return &RPCSignInHeldError{}
	}
	return nil
}

// finish records why a sign-in failed and returns the error to report.
func (g *rpcSignInGate) finish(now time.Time, err error) error {
	var authErr *RPCAuthError
	var rpcErr *RPCError
	switch {
	case errors.As(err, &authErr):
		g.heldErr, g.heldUntil = err, now.Add(rpcSignInRefusedHold)
	case errors.As(err, &rpcErr) && strings.EqualFold(rpcErr.Errname, "EBUSY"):
		err = &RPCSignInHeldError{Err: err}
		g.heldErr, g.heldUntil = err, now.Add(rpcSignInWindow)
	}
	return err
}

// isRPCSessionSignedOut reports a call refused because TrueNAS ended the
// sign-in (it expired, or the key changed) and left the socket open. Only a new
// session can recover. TrueNAS checks this before it runs the method.
func isRPCSessionSignedOut(err error) bool {
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	// Match the whole reason: a method that did run can mention a remote
	// system that is "not authenticated".
	reason := strings.TrimSpace(strings.TrimPrefix(rpcErr.Reason, "[ENOTAUTHENTICATED]"))
	return strings.EqualFold(rpcErr.Errname, "ENOTAUTHENTICATED") || strings.EqualFold(reason, "Not authenticated")
}

// rpcSessionUnusable reports an exchange that needs a new session.
func rpcSessionUnusable(err error) bool {
	var transportErr *RPCTransportError
	return errors.As(err, &transportErr) || isRPCSessionSignedOut(err)
}

func rpcSessionDiscardReason(err error) string {
	if isRPCSessionSignedOut(err) {
		return "signed_out"
	}
	return "transport_error"
}

// TransportStatus returns a secret-free snapshot. It never waits for an
// in-flight API call.
func (c *Client) TransportStatus() TransportStatus {
	if c == nil {
		return TransportStatus{Mode: TransportUnknown}
	}
	c.statusMu.RLock()
	defer c.statusMu.RUnlock()
	status := c.status
	if status.LastConnectedAt != nil {
		value := *status.LastConnectedAt
		status.LastConnectedAt = &value
	}
	return status
}

func (c *Client) updateTransportStatus(update func(*TransportStatus)) {
	if c == nil {
		return
	}
	c.statusMu.Lock()
	update(&c.status)
	c.statusMu.Unlock()
}

func (c *Client) ensureTransport(ctx context.Context) (TransportMode, error) {
	if c == nil {
		return TransportUnknown, fmt.Errorf("truenas client is nil")
	}
	ctx, cancel := c.rpcOperationContext(ctx)
	defer cancel()
	if err := c.rpcMu.LockContext(ctx); err != nil {
		return TransportUnknown, err
	}
	defer c.rpcMu.Unlock()
	return c.ensureTransportLocked(ctx)
}

func (c *Client) useLegacyREST(ctx context.Context) (bool, error) {
	mode, err := c.ensureTransport(ctx)
	return mode == TransportLegacyREST, err
}

func (c *Client) ensureTransportLocked(ctx context.Context) (TransportMode, error) {
	if err := ctx.Err(); err != nil {
		return TransportUnknown, err
	}
	if c.mode == TransportLegacyREST {
		return c.mode, nil
	}
	if c.mode == TransportJSONRPC && c.rpc != nil {
		return c.mode, nil
	}

	reconnecting := c.mode == TransportJSONRPC
	rpc, authMechanism, err := c.openAuthenticatedRPC(ctx)
	if err == nil {
		now := time.Now().UTC()
		c.rpc = rpc
		c.mode = TransportJSONRPC
		c.updateTransportStatus(func(status *TransportStatus) {
			status.Mode = TransportJSONRPC
			status.Endpoint = c.rpcURL
			status.Connected = true
			status.AuthMechanism = authMechanism
			status.LegacyReason = ""
			status.LastError = ""
			status.LastConnectedAt = &now
			if reconnecting {
				status.Reconnects++
			}
		})
		return c.mode, nil
	}

	if reconnecting {
		lockedErr := fmt.Errorf("truenas JSON-RPC reconnect failed; transport is immutable for this client and REST downgrade is disabled: %w", err)
		c.recordTransportError(lockedErr)
		return TransportJSONRPC, lockedErr
	}

	unsupportedEndpoint := isUnsupportedWebSocketEndpoint(err)
	// TrueNAS CORE 13 commonly redirects the HTTPS /api/current handshake to
	// /ui/ instead of returning 404. A redirect from an already-TLS endpoint
	// cannot be an HTTP-to-HTTPS upgrade, so treat it as another form of
	// "JSON-RPC not implemented" and let the version probe decide whether the
	// appliance is eligible for the legacy REST transport.
	if !unsupportedEndpoint && c.config.UseHTTPS {
		var handshake *RPCHandshakeError
		unsupportedEndpoint = errors.As(err, &handshake) && isRedirectStatus(handshake.StatusCode)
	}
	if !unsupportedEndpoint {
		c.recordTransportError(err)
		return TransportUnknown, err
	}

	var response systemInfoResponse
	if restErr := c.getJSON(ctx, http.MethodGet, "/system/info", &response); restErr != nil {
		joined := fmt.Errorf("truenas JSON-RPC endpoint is unavailable and legacy version probe failed: websocket=%w rest=%v", err, restErr)
		c.recordTransportError(joined)
		return TransportUnknown, joined
	}
	if !supportsLegacyREST(response.Version) {
		version := strings.TrimSpace(response.Version)
		if version == "" {
			version = "unknown"
		}
		rejected := fmt.Errorf("truenas %s requires JSON-RPC WebSocket at /api/current; refusing REST downgrade after websocket endpoint failure", version)
		c.recordTransportError(rejected)
		return TransportUnknown, rejected
	}

	c.mode = TransportLegacyREST
	version := strings.TrimSpace(response.Version)
	c.updateTransportStatus(func(status *TransportStatus) {
		status.Mode = TransportLegacyREST
		status.Endpoint = c.baseURL
		status.Connected = true
		status.AuthMechanism = legacyRESTAuthMechanism(c.config)
		status.ApplianceVersion = version
		status.LegacyReason = "JSON-RPC /api/current is unavailable on this recognized legacy TrueNAS release"
		status.LastError = ""
	})
	return c.mode, nil
}

func (c *Client) openAuthenticatedRPC(ctx context.Context) (*trueNASRPCClient, string, error) {
	if err := c.signIns.check(time.Now()); err != nil {
		return nil, "", err
	}
	conn, err := c.dialRPC(ctx)
	if err != nil {
		return nil, "", err
	}
	if !c.config.UseHTTPS && !c.allowInsecureRPC {
		_ = conn.Close()
		return nil, "", fmt.Errorf("truenas JSON-RPC credentials require TLS; configure an https endpoint (certificate verification can be pinned or explicitly disabled)")
	}
	rpc := &trueNASRPCClient{conn: conn, nextID: 1}
	c.signIns.recent = append(c.signIns.recent, time.Now())
	authMechanism, err := rpc.authenticate(ctx, c.config)
	if err != nil {
		_ = conn.Close()
		return nil, "", c.signIns.finish(time.Now(), err)
	}
	rpc.openedAt = time.Now()
	rpc.startKeepalive(25 * time.Second)
	return rpc, authMechanism, nil
}

func (c *Client) callRPC(ctx context.Context, method string, params any, result any) error {
	return c.callRPCWithRetry(ctx, method, params, result, true)
}

func (c *Client) withRPC(ctx context.Context, operation func(context.Context, *trueNASRPCClient) error) error {
	if c == nil {
		return fmt.Errorf("truenas client is nil")
	}
	ctx, cancel := c.rpcOperationContext(ctx)
	defer cancel()
	if err := c.rpcMu.LockContext(ctx); err != nil {
		return err
	}
	defer c.rpcMu.Unlock()

	mode, err := c.ensureTransportLocked(ctx)
	if err != nil {
		return err
	}
	if mode != TransportJSONRPC || c.rpc == nil {
		return fmt.Errorf("truenas JSON-RPC operation is unavailable over negotiated transport %s", mode)
	}
	if err := operation(ctx, c.rpc); err != nil {
		if errors.Is(err, errRPCStreamSessionConsumed) {
			c.discardRPCLocked("stream_complete", err)
			c.reconnect = 0
			return nil
		}
		var discardErr *discardRPCSessionError
		if errors.As(err, &discardErr) {
			c.discardRPCLocked("stream_error", err)
			c.recordTransportError(err)
			return err
		}
		if !rpcSessionUnusable(err) {
			c.recordRPCOperationError(err)
			return err
		}
		c.discardRPCLocked(rpcSessionDiscardReason(err), err)
		c.recordTransportError(err)
		if err := c.waitReconnectBackoff(ctx); err != nil {
			return err
		}
		rpc, authMechanism, reconnectErr := c.openAuthenticatedRPC(ctx)
		if reconnectErr != nil {
			c.recordTransportError(reconnectErr)
			return reconnectErr
		}
		c.rpc = rpc
		c.reconnect++
		now := time.Now().UTC()
		c.updateTransportStatus(func(status *TransportStatus) {
			status.Connected = true
			status.AuthMechanism = authMechanism
			status.Reconnects++
			status.LastConnectedAt = &now
			status.LastError = ""
		})
		if err := operation(ctx, c.rpc); err != nil {
			if errors.Is(err, errRPCStreamSessionConsumed) {
				c.discardRPCLocked("stream_complete", err)
				c.reconnect = 0
				return nil
			}
			var secondDiscardErr *discardRPCSessionError
			if errors.As(err, &secondDiscardErr) {
				c.discardRPCLocked("stream_error", err)
				c.recordTransportError(err)
			} else if rpcSessionUnusable(err) {
				c.discardRPCLocked(rpcSessionDiscardReason(err), err)
				c.recordTransportError(err)
			} else {
				c.recordRPCOperationError(err)
			}
			return err
		}
	}
	c.reconnect = 0
	return nil
}

func (c *Client) callRPCAction(ctx context.Context, method string, params any, result any) error {
	return c.callRPCWithRetry(ctx, method, params, result, false)
}

func (c *Client) callRPCWithRetry(ctx context.Context, method string, params any, result any, retryRead bool) error {
	if c == nil {
		return fmt.Errorf("truenas client is nil")
	}
	ctx, cancel := c.rpcOperationContext(ctx)
	defer cancel()
	if err := c.rpcMu.LockContext(ctx); err != nil {
		return err
	}
	defer c.rpcMu.Unlock()

	mode, err := c.ensureTransportLocked(ctx)
	if err != nil {
		return err
	}
	if mode != TransportJSONRPC || c.rpc == nil {
		return fmt.Errorf("truenas rpc %s is unavailable over negotiated transport %s", method, mode)
	}

	err = c.rpc.call(ctx, method, params, result)
	if err == nil {
		c.reconnect = 0
		c.updateTransportStatus(func(status *TransportStatus) {
			status.Connected = true
			status.LastError = ""
		})
		return nil
	}
	if !rpcSessionUnusable(err) {
		c.recordRPCOperationError(err)
		return err
	}

	c.discardRPCLocked(rpcSessionDiscardReason(err), err)
	c.recordTransportError(err)
	if !retryRead {
		if isRPCSessionSignedOut(err) {
			return fmt.Errorf("truenas action %s did not run because the TrueNAS session had ended; try it again: %w", method, err)
		}
		return fmt.Errorf("truenas action %s transport failed after dispatch; outcome is unknown and Pulse will not replay it: %w", method, err)
	}

	if err := c.waitReconnectBackoff(ctx); err != nil {
		return err
	}
	rpc, authMechanism, reconnectErr := c.openAuthenticatedRPC(ctx)
	if reconnectErr != nil {
		c.recordTransportError(reconnectErr)
		return reconnectErr
	}
	c.rpc = rpc
	c.mode = TransportJSONRPC
	c.reconnect++
	now := time.Now().UTC()
	c.updateTransportStatus(func(status *TransportStatus) {
		status.Connected = true
		status.AuthMechanism = authMechanism
		status.Reconnects++
		status.LastConnectedAt = &now
		status.LastError = ""
	})
	if err := c.rpc.call(ctx, method, params, result); err != nil {
		if rpcSessionUnusable(err) {
			c.discardRPCLocked(rpcSessionDiscardReason(err), err)
			c.recordTransportError(err)
		} else {
			c.recordRPCOperationError(err)
		}
		return err
	}
	c.reconnect = 0
	c.updateTransportStatus(func(status *TransportStatus) {
		status.Connected = true
		status.LastError = ""
	})
	return nil
}

func (c *Client) waitReconnectBackoff(ctx context.Context) error {
	attempt := c.reconnect
	if attempt > 4 {
		attempt = 4
	}
	delay := 100 * time.Millisecond * time.Duration(1<<attempt)
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) closeRPCLocked() {
	c.discardRPCLocked("client_closed", nil)
}

func (c *Client) discardRPCLocked(reason string, err error) {
	if c.rpc != nil && c.rpc.conn != nil {
		method, category := rpcSessionCloseDetails(err)
		c.rpc.closeSocket(reason, method, category)
		c.rpc.close()
	}
	c.rpc = nil
	c.updateTransportStatus(func(status *TransportStatus) {
		status.Connected = false
	})
}

// startKeepalive belongs to the authenticated session, not the context of the
// call which opened it. WriteControl is safe alongside the serialized RPC
// reader/writer; it must not change their deadlines or acquire rpcMu.
// Pongs are consumed by the existing RPC/stream readers. A ping is only idle
// transport maintenance, never evidence of fresh inventory or appliance health.
func (c *trueNASRPCClient) startKeepalive(interval time.Duration) {
	c.keepaliveStop = make(chan struct{})
	c.keepaliveDone = make(chan struct{})
	go func() {
		defer close(c.keepaliveDone)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-c.keepaliveStop:
				return
			case <-ticker.C:
				if err := c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
					// Unblock any in-flight reader; ordinary transport handling owns retry
					// and status, including the no-replay rule for actions.
					c.closeSocket("keepalive_write_error", "", "transport_error")
					return
				}
			}
		}
	}()
}

// The owning Client serializes session disposal with rpcMu.
func (c *trueNASRPCClient) close() {
	if c.keepaliveStop != nil {
		close(c.keepaliveStop)
	}
	c.closeSocket("client_closed", "", "")
	if c.keepaliveDone != nil {
		<-c.keepaliveDone
	}
}

// Record the first local disposal cause, including an idle keepalive failure
// which may precede the next poll. Never log wire errors, params, subscription
// IDs, endpoints or credentials. These fixed classifications explain a close;
// they do not diagnose the appliance or proxy that caused an exchange to fail.
func (c *trueNASRPCClient) closeSocket(reason, method, category string) {
	c.closeOnce.Do(func() {
		event := log.Info().
			Str("component", "truenas_rpc").
			Str("action", "close_session").
			Str("reason", reason)
		if !c.openedAt.IsZero() {
			event.Dur("session_age", time.Since(c.openedAt))
		}
		if method != "" {
			event.Str("method", method)
		}
		if category != "" {
			event.Str("category", category)
		}
		event.Msg("Closing TrueNAS RPC session")
		_ = c.conn.Close()
	})
}

func rpcSessionCloseDetails(err error) (method, category string) {
	if err == nil {
		return "", ""
	}
	if errors.Is(err, errRPCStreamSessionConsumed) {
		return "app.container_log_follow", "idle_timeout"
	}
	var discardErr *discardRPCSessionError
	var transportErr *RPCTransportError
	var rpcErr *RPCError
	if errors.As(err, &discardErr) {
		method = discardErr.method
	} else if errors.As(err, &transportErr) {
		method = transportErr.Method
	} else if errors.As(err, &rpcErr) {
		method = rpcErr.Method
	}
	switch {
	case errors.Is(err, context.Canceled):
		category = "cancelled"
	case errors.Is(err, context.DeadlineExceeded) || isTimeoutError(err):
		category = "timeout"
	case errors.As(err, &rpcErr):
		category = "method_error"
	case errors.As(err, &transportErr):
		category = "transport_error"
	default:
		category = "protocol_error"
	}
	return method, category
}

func (c *Client) recordTransportError(err error) {
	message := c.sanitizeTransportError(err)
	c.updateTransportStatus(func(status *TransportStatus) {
		status.Connected = false
		status.LastError = message
	})
}

func (c *Client) recordRPCOperationError(err error) {
	message := c.sanitizeTransportError(err)
	c.updateTransportStatus(func(status *TransportStatus) {
		status.Connected = true
		status.LastError = message
	})
}

func (c *Client) sanitizeTransportError(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if c == nil {
		return message
	}
	for _, secret := range []string{c.config.APIKey, c.config.Password} {
		secret = strings.TrimSpace(secret)
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	return message
}

func isUnsupportedWebSocketEndpoint(err error) bool {
	var handshake *RPCHandshakeError
	if !errors.As(err, &handshake) {
		return false
	}
	switch handshake.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusGone, http.StatusNotImplemented:
		return true
	default:
		return false
	}
}

func supportsLegacyREST(version string) bool {
	normalized := strings.ToUpper(strings.TrimSpace(version))
	if normalized == "" {
		return false
	}
	if strings.Contains(normalized, "SCALE") {
		major, minor, ok := trueNASYearRelease(normalized)
		return ok && (major < 25 || (major == 25 && minor < 4))
	}
	// TrueNAS CORE 12 and 13 do not expose the versioned JSON-RPC 2.0 endpoint.
	return strings.Contains(normalized, "CORE") ||
		strings.HasPrefix(normalized, "TRUENAS-12.") ||
		strings.HasPrefix(normalized, "TRUENAS-13") ||
		strings.HasPrefix(normalized, "FREENAS-")
}

func trueNASYearRelease(version string) (int, int, bool) {
	for _, field := range strings.FieldsFunc(version, func(r rune) bool {
		return r < '0' || r > '9'
	}) {
		if len(field) != 2 && len(field) != 4 {
			continue
		}
		major, err := strconv.Atoi(field)
		if err != nil || major < 20 || major > 99 {
			continue
		}
		rest := version[strings.Index(version, field)+len(field):]
		for _, minorField := range strings.FieldsFunc(rest, func(r rune) bool {
			return r < '0' || r > '9'
		}) {
			minor, err := strconv.Atoi(minorField)
			if err == nil {
				return major, minor, true
			}
		}
	}
	return 0, 0, false
}

func legacyRESTAuthMechanism(config ClientConfig) string {
	if strings.TrimSpace(config.APIKey) != "" {
		return "rest-bearer-api-key"
	}
	return "rest-basic-password"
}

func rpcErrorFromWire(method string, wire *trueNASRPCError) *RPCError {
	rpcErr := &RPCError{Method: method}
	if wire == nil {
		return rpcErr
	}
	rpcErr.Code = wire.Code
	rpcErr.Message = strings.TrimSpace(wire.Message)
	if len(wire.Data) > 0 && string(wire.Data) != "null" {
		var data map[string]any
		if json.Unmarshal(wire.Data, &data) == nil {
			rpcErr.Reason = strings.TrimSpace(readStringAny(data, "reason", "message"))
			rpcErr.Errname = strings.TrimSpace(readStringAny(data, "errname", "name"))
		}
	}
	return rpcErr
}

func isMethodUnavailable(err error) bool {
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	message := strings.ToLower(rpcErr.Message + " " + rpcErr.Reason)
	return rpcErr.Code == -32601 || strings.Contains(message, "method not found") || strings.Contains(message, "not found")
}
