package agentexec

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

const (
	ProxmoxProxyTargetPVE = "pve"
	ProxmoxProxyTargetPBS = "pbs"

	maxProxmoxProxyPathLength          = 2048
	maxProxmoxProxyQueryLength         = 2048
	defaultProxmoxProxyTimeoutSeconds  = 30
	maxProxmoxProxyTimeoutSeconds      = 60
	maxProxmoxProxyDecompressedBytes   = 8 << 20   // 8 MiB
	maxProxmoxProxyEncodedPayloadBytes = 768 << 10 // 768 KiB (fits under 1 MiB WebSocket frame limit)
)

// ProxmoxAPIProxyPayload requests a strictly read-only GET against the agent's
// local loopback Proxmox VE (:8006) or Proxmox Backup Server (:8007) API.
// Mutations are unrepresentable at the schema level (no Method or Body field).
type ProxmoxAPIProxyPayload struct {
	RequestID      string `json:"request_id"`
	Target         string `json:"target"` // "pve" or "pbs"
	Path           string `json:"path"`   // must begin with "/api2/json/"
	Query          string `json:"query,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// ProxmoxAPIProxyResultPayload returns the gzipped, base64-encoded response
// from a local Proxmox VE or PBS read-only API query.
type ProxmoxAPIProxyResultPayload struct {
	RequestID      string `json:"request_id"`
	StatusCode     int    `json:"status_code,omitempty"`
	ContentType    string `json:"content_type,omitempty"`
	BodyGzipBase64 string `json:"body_gzip_base64,omitempty"`
	Error          string `json:"error,omitempty"`
}

// ValidateProxmoxAPIProxyPayload enforces closed-target, read-only path and
// timeout bounds for outbound Proxmox/PBS API proxying.
func ValidateProxmoxAPIProxyPayload(req *ProxmoxAPIProxyPayload) error {
	if req == nil {
		return errors.New("proxmox proxy request is required")
	}
	req.RequestID = strings.TrimSpace(req.RequestID)
	if req.RequestID == "" {
		return errors.New("request_id is required")
	}
	if len(req.RequestID) > maxRequestIDLength {
		return fmt.Errorf("request_id exceeds %d bytes", maxRequestIDLength)
	}
	req.Target = strings.ToLower(strings.TrimSpace(req.Target))
	if req.Target != ProxmoxProxyTargetPVE && req.Target != ProxmoxProxyTargetPBS {
		return fmt.Errorf("unsupported proxmox proxy target %q", req.Target)
	}
	if err := validateProxmoxProxyPath(req.Path); err != nil {
		return err
	}
	if err := validateProxmoxProxyQuery(req.Query); err != nil {
		return err
	}
	if req.TimeoutSeconds <= 0 {
		req.TimeoutSeconds = defaultProxmoxProxyTimeoutSeconds
	}
	if req.TimeoutSeconds > maxProxmoxProxyTimeoutSeconds {
		req.TimeoutSeconds = maxProxmoxProxyTimeoutSeconds
	}
	return nil
}

func validateProxmoxProxyPath(path string) error {
	if path == "" {
		return errors.New("proxmox proxy path is required")
	}
	if len(path) > maxProxmoxProxyPathLength {
		return fmt.Errorf("proxmox proxy path exceeds %d bytes", maxProxmoxProxyPathLength)
	}
	if !strings.HasPrefix(path, "/api2/json/") {
		return fmt.Errorf("proxmox proxy path must start with /api2/json/")
	}
	if strings.ContainsAny(path, "?#@\\") {
		return errors.New("proxmox proxy path contains forbidden characters")
	}
	if strings.Contains(path, "..") {
		return errors.New("proxmox proxy path must not contain traversal segments")
	}
	for i := 0; i < len(path); i++ {
		if path[i] < 0x20 || path[i] == 0x7f {
			return errors.New("proxmox proxy path contains control characters")
		}
	}
	return nil
}

func validateProxmoxProxyQuery(query string) error {
	if len(query) > maxProxmoxProxyQueryLength {
		return fmt.Errorf("proxmox proxy query exceeds %d bytes", maxProxmoxProxyQueryLength)
	}
	for i := 0; i < len(query); i++ {
		if query[i] < 0x20 || query[i] == 0x7f {
			return errors.New("proxmox proxy query contains control characters")
		}
	}
	return nil
}

// DecodeProxmoxAPIProxyPayload strictly decodes and validates a proxy request.
func DecodeProxmoxAPIProxyPayload(raw json.RawMessage) (ProxmoxAPIProxyPayload, error) {
	var payload ProxmoxAPIProxyPayload
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		return ProxmoxAPIProxyPayload{}, err
	}
	if err := ValidateProxmoxAPIProxyPayload(&payload); err != nil {
		return ProxmoxAPIProxyPayload{}, err
	}
	return payload, nil
}

// DecodeProxmoxAPIProxyResultPayload strictly decodes and bounds a proxy reply.
func DecodeProxmoxAPIProxyResultPayload(raw json.RawMessage) (ProxmoxAPIProxyResultPayload, error) {
	var payload ProxmoxAPIProxyResultPayload
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		return ProxmoxAPIProxyResultPayload{}, err
	}
	payload.RequestID = strings.TrimSpace(payload.RequestID)
	if payload.RequestID == "" || len(payload.RequestID) > maxRequestIDLength {
		return ProxmoxAPIProxyResultPayload{}, errors.New("invalid proxmox proxy result request_id")
	}
	if len(payload.BodyGzipBase64) > maxProxmoxProxyEncodedPayloadBytes {
		return ProxmoxAPIProxyResultPayload{}, fmt.Errorf("proxmox proxy response exceeds %d encoded bytes", maxProxmoxProxyEncodedPayloadBytes)
	}
	return payload, nil
}

// ProxyProxmoxAPI sends a strictly read-only GET query for local PVE or PBS
// API data through a connected agent's outbound WebSocket session.
func (s *Server) ProxyProxmoxAPI(ctx context.Context, agentID string, req ProxmoxAPIProxyPayload) (*ProxmoxAPIProxyResultPayload, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, errors.New("agent id is required")
	}
	if strings.TrimSpace(req.RequestID) == "" {
		req.RequestID = uuid.New().String()
	}
	if err := ValidateProxmoxAPIProxyPayload(&req); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("proxmox_api_proxy %q not dispatched: %w", req.RequestID, err)
	}

	ac, ok := s.proxmoxProxyConnectionForContext(ctx, agentID)
	if !ok {
		return nil, fmt.Errorf("agent %s not connected", agentID)
	}

	respCh := make(chan ProxmoxAPIProxyResultPayload, 1)
	reqKey := pendingRequestKey(connectionAuthorityKey(ac), req.RequestID)
	s.mu.Lock()
	if s.pendingProxmoxAPIProxies == nil {
		s.pendingProxmoxAPIProxies = make(map[string]chan ProxmoxAPIProxyResultPayload)
	}
	if _, exists := s.pendingProxmoxAPIProxies[reqKey]; exists {
		s.mu.Unlock()
		return nil, fmt.Errorf("proxmox_api_proxy request %q is already pending", req.RequestID)
	}
	s.pendingProxmoxAPIProxies[reqKey] = respCh
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pendingProxmoxAPIProxies, reqKey)
		s.mu.Unlock()
	}()

	payloadBytes, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode proxmox_api_proxy request: %w", err)
	}
	msg := Message{
		Type:      MsgTypeProxmoxAPIProxy,
		ID:        req.RequestID,
		Timestamp: time.Now(),
		Payload:   payloadBytes,
	}

	ac.writeMu.Lock()
	sendErr := s.sendMessage(ac.conn, msg)
	ac.writeMu.Unlock()
	if sendErr != nil {
		return nil, fmt.Errorf("send proxmox_api_proxy request: %w", sendErr)
	}

	timeout := time.Duration(req.TimeoutSeconds) * time.Second
	timer := time.NewTimer(timeout)
	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}()

	select {
	case res := <-respCh:
		return &res, nil
	case <-ac.done:
		return nil, fmt.Errorf("agent %s disconnected while proxying %s API", agentID, req.Target)
	case <-s.shutdown:
		return nil, errServerShuttingDown
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("proxmox_api_proxy timed out after %s", timeout)
	}
}

// ProxyProxmoxAPI dispatches a read-only Proxmox/PBS proxy request scoped to
// this organization's connected agent session.
func (o *OrganizationServer) ProxyProxmoxAPI(ctx context.Context, agentID string, req ProxmoxAPIProxyPayload) (*ProxmoxAPIProxyResultPayload, error) {
	if o == nil || o.server == nil {
		return nil, errors.New("agent execution server unavailable")
	}
	return o.server.ProxyProxmoxAPI(WithOrganizationID(ctx, o.organizationID), agentID, req)
}

// ProxmoxProxyRoundTripper implements http.RoundTripper over a connected
// agent's outbound WebSocket for strictly read-only Proxmox VE or PBS polling.
type ProxmoxProxyRoundTripper struct {
	proxyFn func(ctx context.Context, agentID string, req ProxmoxAPIProxyPayload) (*ProxmoxAPIProxyResultPayload, error)
	agentID string
	target  string
}

// NewProxmoxProxyRoundTripper returns an http.RoundTripper that forwards GET
// requests for /api2/json/... through the specified organization-bound agent.
func NewProxmoxProxyRoundTripper(orgServer *OrganizationServer, agentID, target string) http.RoundTripper {
	return &ProxmoxProxyRoundTripper{
		proxyFn: func(ctx context.Context, id string, req ProxmoxAPIProxyPayload) (*ProxmoxAPIProxyResultPayload, error) {
			if orgServer == nil {
				return nil, errors.New("agent execution server unavailable")
			}
			return orgServer.ProxyProxmoxAPI(ctx, id, req)
		},
		agentID: strings.TrimSpace(agentID),
		target:  strings.ToLower(strings.TrimSpace(target)),
	}
}

func (rt *ProxmoxProxyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if rt == nil || rt.proxyFn == nil {
		return nil, errors.New("proxmox proxy transport is not configured")
	}
	if req == nil || req.URL == nil {
		return nil, errors.New("http request and URL are required")
	}
	if req.Method != "" && req.Method != http.MethodGet {
		return nil, fmt.Errorf("proxmox agent proxy only allows GET requests, refused %s", req.Method)
	}

	timeoutSeconds := defaultProxmoxProxyTimeoutSeconds
	if deadline, ok := req.Context().Deadline(); ok {
		remaining := int(time.Until(deadline).Seconds())
		if remaining > 0 && remaining < timeoutSeconds {
			timeoutSeconds = remaining
		}
	}

	proxyReq := ProxmoxAPIProxyPayload{
		RequestID:      uuid.New().String(),
		Target:         rt.target,
		Path:           req.URL.Path,
		Query:          req.URL.RawQuery,
		TimeoutSeconds: timeoutSeconds,
	}

	res, err := rt.proxyFn(req.Context(), rt.agentID, proxyReq)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, errors.New("empty proxmox proxy response")
	}
	if strings.TrimSpace(res.Error) != "" {
		return nil, errors.New(strings.TrimSpace(res.Error))
	}

	var decodedBody []byte
	if res.BodyGzipBase64 != "" {
		compressed, err := base64.StdEncoding.DecodeString(res.BodyGzipBase64)
		if err != nil {
			return nil, fmt.Errorf("decode proxmox proxy response body: %w", err)
		}
		gz, err := gzip.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return nil, fmt.Errorf("open gzip proxmox proxy response: %w", err)
		}
		limited, readErr := io.ReadAll(io.LimitReader(gz, maxProxmoxProxyDecompressedBytes+1))
		closeErr := gz.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read gzip proxmox proxy response: %w", readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close gzip proxmox proxy response: %w", closeErr)
		}
		if int64(len(limited)) > maxProxmoxProxyDecompressedBytes {
			return nil, fmt.Errorf("decompressed proxmox proxy response exceeds %d bytes", maxProxmoxProxyDecompressedBytes)
		}
		decodedBody = limited
	}

	statusCode := res.StatusCode
	if statusCode <= 0 {
		statusCode = http.StatusBadGateway
	}
	contentType := strings.TrimSpace(res.ContentType)
	if contentType == "" {
		contentType = "application/json"
	}

	headers := make(http.Header)
	headers.Set("Content-Type", contentType)

	return &http.Response{
		StatusCode:    statusCode,
		Status:        fmt.Sprintf("%d %s", statusCode, http.StatusText(statusCode)),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        headers,
		Body:          io.NopCloser(bytes.NewReader(decodedBody)),
		ContentLength: int64(len(decodedBody)),
		Request:       req,
	}, nil
}

// SetProxmoxProxyAdmissionValidator configures token admission and session
// revalidation for the dedicated strictly read-only /api/agent/proxmox-proxy/ws
// channel. Sessions admitted here are stored separately from command sessions
// and can never receive shell commands, file reads, or mutating actions.
func (s *Server) SetProxmoxProxyAdmissionValidator(admit AgentRegistrationValidator, validate AgentSessionValidator) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.admitProxmoxProxyToken = admit
	s.validateProxmoxProxySession = validate
	s.mu.Unlock()
}

// IsProxmoxProxyConnected reports whether a read-only Proxmox proxy session
// (or a full agent session) is connected in the default organization.
func (s *Server) IsProxmoxProxyConnected(agentID string) bool {
	return s.IsProxmoxProxyConnectedForOrganization(defaultOrganizationID, agentID)
}

// IsProxmoxProxyConnectedForOrganization reports whether agentID can serve
// read-only Proxmox/PBS proxy requests for organizationID.
func (s *Server) IsProxmoxProxyConnectedForOrganization(organizationID, agentID string) bool {
	_, ok := s.proxmoxProxyConnectionForOrganization(organizationID, agentID)
	return ok
}

// ProxmoxProxySessionTokenID returns the ID of the API token that agentID's
// proxy session was admitted with, or "" when no session is connected.
func (s *Server) ProxmoxProxySessionTokenID(organizationID, agentID string) string {
	ac, ok := s.proxmoxProxyConnectionForOrganization(organizationID, agentID)
	if !ok || ac == nil {
		return ""
	}
	return strings.TrimSpace(ac.admission.TokenID)
}

func (s *Server) proxmoxProxyConnectionForContext(ctx context.Context, agentID string) (*agentConn, bool) {
	return s.proxmoxProxyConnectionForOrganization(organizationIDFromContext(ctx), agentID)
}

func (s *Server) proxmoxProxyConnectionForOrganization(organizationID, agentID string) (*agentConn, bool) {
	if s == nil {
		return nil, false
	}
	key := agentSessionKey(organizationID, agentID)
	s.mu.RLock()
	ac, ok := s.proxmoxProxyAgents[key]
	validate := s.validateProxmoxProxySession
	s.mu.RUnlock()
	if ok && ac != nil && normalizeOrganizationID(ac.admission.OrganizationID) == normalizeOrganizationID(organizationID) {
		if validate == nil || validate(ac.admission) {
			return ac, true
		}
		s.mu.Lock()
		if current, exists := s.proxmoxProxyAgents[key]; exists && current == ac {
			delete(s.proxmoxProxyAgents, key)
		}
		s.mu.Unlock()
		ac.signalDone()
		if ac.conn != nil {
			_ = ac.conn.Close()
		}
	}
	return s.connectionForOrganization(organizationID, agentID)
}

// HandleProxmoxProxyWebSocket accepts outbound WebSocket connections dedicated
// strictly to read-only GET /api2/json/... Proxmox VE and PBS proxying.
// Monitoring-only agents (agent:report scope, no agent:exec) can connect here
// without ever becoming eligible for command execution or mutating actions.
func (s *Server) HandleProxmoxProxyWebSocket(w http.ResponseWriter, r *http.Request) {
	remoteAddr := r.RemoteAddr
	remoteIP := s.webSocketClientIP(r)

	if s.isShuttingDown() {
		http.Error(w, "agent execution server is shutting down", http.StatusServiceUnavailable)
		return
	}
	if !s.acquireWebSocketIPSlot(remoteIP) {
		http.Error(w, "Too many agent websocket connections from this IP", http.StatusTooManyRequests)
		return
	}
	slotKey := remoteIP
	defer func() { s.releaseWebSocketIPSlot(slotKey) }()

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Error().Err(err).Str("remote_addr", remoteAddr).Msg("Failed to upgrade proxmox proxy WebSocket connection")
		return
	}
	conn.SetReadLimit(maxWebSocketMessageBytes)
	if s.isShuttingDown() {
		_ = conn.Close()
		return
	}
	if netConn := conn.NetConn(); netConn != nil {
		_ = netConn.SetReadDeadline(time.Time{})
		_ = netConn.SetWriteDeadline(time.Time{})
	}

	_ = conn.SetReadDeadline(time.Now().Add(s.registrationTimeout))
	_, msgBytes, err := conn.ReadMessage()
	if err != nil {
		_ = conn.Close()
		return
	}
	var msg Message
	if err := json.Unmarshal(msgBytes, &msg); err != nil || msg.Type != MsgTypeAgentRegister {
		_ = conn.Close()
		return
	}
	var reg AgentRegisterPayload
	if err := msg.DecodePayload(&reg); err != nil {
		_ = conn.Close()
		return
	}
	reg.AgentID = strings.TrimSpace(reg.AgentID)
	if reg.AgentID == "" || len(reg.AgentID) > maxAgentIDLength || strings.ContainsFunc(reg.AgentID, unicode.IsControl) {
		if rejMsg, rejErr := NewMessage(MsgTypeRegistered, "", RegisteredPayload{Success: false, Message: "Invalid agent_id"}); rejErr == nil {
			_ = s.sendMessage(conn, rejMsg)
		}
		_ = conn.Close()
		return
	}

	s.mu.RLock()
	admitFn := s.admitProxmoxProxyToken
	if admitFn == nil {
		admitFn = s.admitToken
	}
	s.mu.RUnlock()

	admission, admitted := admitFn(reg.Token, reg.AgentID, reg.Hostname)
	admission.OrganizationID = normalizeOrganizationID(admission.OrganizationID)
	admission.TokenID = strings.TrimSpace(admission.TokenID)
	admission.AgentID = strings.TrimSpace(admission.AgentID)
	admission.Hostname = strings.TrimSpace(admission.Hostname)
	if admission.AgentID == "" {
		admission.AgentID = reg.AgentID
	}
	if admission.Hostname == "" {
		admission.Hostname = strings.TrimSpace(reg.Hostname)
	}
	if !admitted {
		if rejMsg, rejErr := NewMessage(MsgTypeRegistered, "", RegisteredPayload{Success: false, Message: "Invalid token"}); rejErr == nil {
			_ = s.sendMessage(conn, rejMsg)
		}
		_ = conn.Close()
		return
	}
	var hasRoom bool
	if slotKey, hasRoom = s.moveWebSocketSlotToToken(remoteIP, admission.TokenID); !hasRoom {
		if rejMsg, rejErr := NewMessage(MsgTypeRegistered, "", RegisteredPayload{Success: false, Message: tooManyTokenConnectionsMessage}); rejErr == nil {
			_ = s.sendMessage(conn, rejMsg)
		}
		_ = conn.Close()
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	sessionKey := agentSessionKey(admission.OrganizationID, admission.AgentID)
	ac := &agentConn{
		conn: conn,
		agent: ConnectedAgent{
			AgentID:     admission.AgentID,
			Hostname:    admission.Hostname,
			Platform:    reg.Platform,
			Version:     reg.Version,
			ConnectedAt: time.Now(),
		},
		admission:    admission,
		sessionKey:   sessionKey,
		authorityKey: "proxmox-proxy:" + sessionKey,
		done:         make(chan struct{}),
	}

	s.mu.Lock()
	if s.isShuttingDown() {
		s.mu.Unlock()
		_ = conn.Close()
		return
	}
	if s.proxmoxProxyAgents == nil {
		s.proxmoxProxyAgents = make(map[string]*agentConn)
	}
	var oldConn *agentConn
	if existing, exists := s.proxmoxProxyAgents[sessionKey]; exists {
		oldConn = existing
	}
	s.proxmoxProxyAgents[sessionKey] = ac
	// Hold the first frame before a poll can find the session. The agent drops
	// a connection on which anything arrives before its registration answer,
	// and closing a dead predecessor below can take seconds.
	ac.writeMu.Lock()
	s.mu.Unlock()

	if oldConn != nil {
		oldConn.signalDone()
		_ = oldConn.conn.Close()
	}

	okMsg, okErr := NewMessage(MsgTypeRegistered, "", RegisteredPayload{
		Success: true,
		Message: "Connected (read-only Proxmox API proxy)",
	})
	if okErr == nil {
		okErr = s.sendMessage(conn, okMsg)
	}
	ac.writeMu.Unlock()
	if okErr != nil {
		s.endProxmoxProxySession(ac)
		return
	}

	log.Info().
		Str("agent_id", admission.AgentID).
		Str("organization_id", admission.OrganizationID).
		Str("hostname", admission.Hostname).
		Msg("Proxmox read-only proxy agent connected")

	s.proxmoxProxyReadLoop(ac)
}

// endProxmoxProxySession closes a session and stops it being offered to polls,
// unless a newer one has already taken its place.
func (s *Server) endProxmoxProxySession(ac *agentConn) {
	sessionKey := connectionSessionKey(ac)
	s.mu.Lock()
	if existing, exists := s.proxmoxProxyAgents[sessionKey]; exists && existing == ac {
		delete(s.proxmoxProxyAgents, sessionKey)
	}
	s.mu.Unlock()
	ac.signalDone()
	_ = ac.conn.Close()
}

func (s *Server) proxmoxProxyReadLoop(ac *agentConn) {
	defer func() {
		s.endProxmoxProxySession(ac)
		log.Info().Str("agent_id", ac.agent.AgentID).Msg("Proxmox read-only proxy agent disconnected")
	}()

	for {
		select {
		case <-ac.done:
			return
		default:
		}
		// The agent pings this channel every 30 seconds.
		if err := s.extendSessionReadDeadline(ac.conn); err != nil {
			return
		}
		_, msgBytes, err := ac.conn.ReadMessage()
		if err != nil {
			return
		}
		var msg Message
		if err := json.Unmarshal(msgBytes, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case MsgTypeAgentPing:
			if pongMsg, err := NewMessage(MsgTypePong, msg.ID, nil); err == nil {
				ac.writeMu.Lock()
				_ = s.sendMessage(ac.conn, pongMsg)
				ac.writeMu.Unlock()
			}
		case MsgTypePong:
		case MsgTypeProxmoxAPIProxyResult:
			result, err := DecodeProxmoxAPIProxyResultPayload(msg.Payload)
			if err != nil {
				log.Warn().Err(err).Str("agent_id", ac.agent.AgentID).Msg("Rejected invalid proxmox_api_proxy_result on proxy channel")
				continue
			}
			reqKey := pendingRequestKey(connectionAuthorityKey(ac), result.RequestID)
			s.mu.RLock()
			respCh, exists := s.pendingProxmoxAPIProxies[reqKey]
			s.mu.RUnlock()
			if exists {
				select {
				case respCh <- result:
				default:
				}
			}
		default:
			log.Warn().
				Str("agent_id", ac.agent.AgentID).
				Str("type", string(msg.Type)).
				Msg("Ignored non-proxy message on read-only Proxmox proxy channel")
		}
	}
}
