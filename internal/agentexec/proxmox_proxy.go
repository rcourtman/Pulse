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

	"github.com/google/uuid"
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

	ac, ok := s.connectionForContext(ctx, agentID)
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
