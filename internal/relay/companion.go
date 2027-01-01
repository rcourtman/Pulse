package relay

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

const (
	// companionHTTPChunkSize keeps each COMPANION_HTTP frame comfortably under
	// MaxPayloadSize (64KB) after base64 expansion (~33%) and JSON envelope overhead.
	companionHTTPChunkSize    = 36 * 1024
	companionHTTPMaxRespBytes = 16 * 1024 * 1024
)

// NormalizeCompanionGraceSeconds clamps the dead-man watchdog grace window to 60s..86400s.
func NormalizeCompanionGraceSeconds(seconds int) int {
	if seconds <= 0 {
		return 300
	}
	if seconds < 60 {
		return 60
	}
	if seconds > 86400 {
		return 86400
	}
	return seconds
}

// NormalizeCompanionWebhookFormat normalizes supported off-site webhook formats.
func NormalizeCompanionWebhookFormat(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "discord":
		return "discord"
	case "ntfy":
		return "ntfy"
	case "slack":
		return "slack"
	default:
		return "generic"
	}
}

// CompanionStatus returns the latest Cloud Companion status confirmed by the relay server.
func (c *Client) CompanionStatus() *CompanionStatusPayload {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.companionStatus == nil {
		return nil
	}
	copied := *c.companionStatus
	return &copied
}

// UpdateCompanionConfig updates the client's in-memory Cloud Companion settings
// and pushes them over the active tunnel when connected.
func (c *Client) UpdateCompanionConfig(cfg CompanionConfig, opts CompanionSyncOptions) error {
	if c == nil {
		return ErrNotConnected
	}

	c.mu.Lock()
	previous := c.companionCfg
	c.companionCfg = cfg
	if c.browser != nil && (!cfg.BrowserRemoteEnabled || cfg.BrowserTokenHash != previous.BrowserTokenHash) {
		// Turning access off or replacing the link ends open live connections.
		c.browser.closeSockets()
	}
	ch := c.sendCh
	connected := c.connected
	c.mu.Unlock()

	if ch == nil || !connected {
		return ErrNotConnected
	}

	payload := buildCompanionConfigPayload(cfg, opts)
	frame, err := NewControlFrame(FrameCompanionConfig, 0, payload)
	if err != nil {
		return fmt.Errorf("build companion config frame: %w", err)
	}
	data, err := EncodeFrame(frame)
	if err != nil {
		return fmt.Errorf("encode companion config frame: %w", err)
	}

	select {
	case ch <- data:
		return nil
	default:
		return fmt.Errorf("send channel full")
	}
}

// CompanionSyncOptions carries one-shot control flags sent alongside persisted companion config.
type CompanionSyncOptions struct {
	ClearWebhook       bool
	TestAlert          bool
	RevokeBrowserToken bool
}

func buildCompanionConfigPayload(cfg CompanionConfig, opts CompanionSyncOptions) CompanionConfigPayload {
	return CompanionConfigPayload{
		WatchdogEnabled:       cfg.WatchdogEnabled,
		GraceSeconds:          NormalizeCompanionGraceSeconds(cfg.GraceSeconds),
		WebhookURL:            strings.TrimSpace(cfg.WebhookURL),
		ClearWebhook:          opts.ClearWebhook,
		WebhookFormat:         NormalizeCompanionWebhookFormat(cfg.WebhookFormat),
		InstanceLabel:         strings.TrimSpace(cfg.InstanceLabel),
		TestAlert:             opts.TestAlert,
		BrowserRemoteEnabled:  cfg.BrowserRemoteEnabled,
		BrowserTokenHash:      strings.TrimSpace(cfg.BrowserTokenHash),
		BrowserTokenExpiresAt: cfg.BrowserTokenExpiresAt,
		RevokeBrowserToken:    opts.RevokeBrowserToken,
	}
}

func (c *Client) syncStoredCompanionConfig(sendCh chan<- []byte) {
	c.mu.RLock()
	cfg := c.companionCfg
	c.mu.RUnlock()

	if !cfg.WatchdogEnabled && !cfg.BrowserRemoteEnabled && cfg.WebhookURL == "" && cfg.BrowserTokenHash == "" {
		return
	}
	frame, err := NewControlFrame(FrameCompanionConfig, 0, buildCompanionConfigPayload(cfg, CompanionSyncOptions{}))
	if err != nil {
		c.logger.Warn().Err(err).Msg("Failed to build initial companion config frame")
		return
	}
	queueFrame(sendCh, frame, c.logger)
}

func (c *Client) handleCompanionStatusFrame(frame Frame) {
	var status CompanionStatusPayload
	if err := UnmarshalControlPayload(frame.Payload, &status); err != nil {
		c.logger.Warn().Err(err).Msg("Failed to decode COMPANION_STATUS frame")
		return
	}
	c.mu.Lock()
	c.companionStatus = &status
	c.mu.Unlock()
}

func (c *Client) handleCompanionHTTPFrame(
	ctx context.Context,
	frame Frame,
	sendCh chan<- []byte,
	limiter chan struct{},
	wg *sync.WaitGroup,
) {
	var req CompanionHTTPRequest
	if err := UnmarshalControlPayload(frame.Payload, &req); err != nil {
		c.logger.Warn().Err(err).Msg("Failed to decode COMPANION_HTTP request")
		return
	}

	c.mu.RLock()
	browserEnabled := c.companionCfg.BrowserRemoteEnabled
	browser := c.browser
	c.mu.RUnlock()
	if req.Stream {
		if browser != nil {
			browser.receive(req)
		}
		return
	}

	// Wait for room instead of dropping a chunk, which would corrupt the file
	// that the browser is loading.
	sendResp := func(resp CompanionHTTPResponse) bool {
		outFrame, err := NewControlFrame(FrameCompanionHTTP, 0, resp)
		if err == nil {
			var data []byte
			if data, err = EncodeFrame(outFrame); err == nil {
				select {
				case browser.out <- data:
					return true
				case <-ctx.Done():
					return false
				}
			}
		}
		c.logger.Warn().Err(err).Str("request_id", req.ID).Msg("Failed to encode companion HTTP response")
		return false
	}
	// A refusal comes from the connection's reader, which must not wait.
	refuse := func(status int, message string) {
		frame, err := NewControlFrame(FrameCompanionHTTP, 0, CompanionHTTPResponse{ID: req.ID, Status: status, Error: message, Done: true})
		if err != nil {
			c.logger.Warn().Err(err).Str("request_id", req.ID).Msg("Failed to encode companion HTTP refusal")
			return
		}
		queueFrame(sendCh, frame, c.logger)
	}

	if !browserEnabled {
		refuse(http.StatusForbidden, "browser remote access is disabled on this instance")
		return
	}
	if browser == nil {
		return // the connection is closing
	}

	if req.WebSocket {
		socket, socketCtx := browser.open(ctx, req.ID)
		if socket == nil {
			refuse(http.StatusServiceUnavailable, "too many live remote connections")
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer browser.close(req.ID)
			c.proxy.handleCompanionWebSocket(socketCtx, req, c.config.ServerURL, socket, sendResp)
		}()
		return
	}

	select {
	case limiter <- struct{}{}:
	default:
		refuse(http.StatusTooManyRequests, "instance remote proxy busy")
		return
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { <-limiter }()
		requestCtx, cancel := context.WithTimeout(ctx, proxyStreamTimeout)
		defer cancel()
		c.proxy.HandleCompanionHTTPRequest(requestCtx, req, func(resp CompanionHTTPResponse) {
			if !sendResp(resp) {
				cancel()
			}
		})
	}()
}

// HandleCompanionHTTPRequest dispatches an authenticated browser remote-access
// request to the local Pulse HTTP handler and streams chunked responses back
// over COMPANION_HTTP frames. Unlike mobile HandleRequest, it preserves browser
// cookies and CSRF headers so Pulse's own login and RBAC remain enforced, while
// stripping spoofable proxy-auth headers.
func (p *HTTPProxy) HandleCompanionHTTPRequest(
	ctx context.Context,
	req CompanionHTTPRequest,
	sendResp func(CompanionHTTPResponse),
) {
	req.Method = strings.TrimSpace(req.Method)
	req.Path = strings.TrimSpace(req.Path)
	if req.ID == "" || req.Method == "" || req.Path == "" {
		sendResp(CompanionHTTPResponse{
			ID:     req.ID,
			Status: http.StatusBadRequest,
			Error:  "missing required request fields",
			Done:   true,
		})
		return
	}

	localURL, err := p.localAPIURL(req.Path)
	if err != nil {
		sendResp(CompanionHTTPResponse{
			ID:     req.ID,
			Status: http.StatusBadRequest,
			Error:  "invalid request path",
			Done:   true,
		})
		return
	}

	var bodyReader io.Reader
	if req.Body != "" {
		bodyBytes, err := base64.StdEncoding.DecodeString(req.Body)
		if err != nil {
			sendResp(CompanionHTTPResponse{
				ID:     req.ID,
				Status: http.StatusBadRequest,
				Error:  "invalid base64 body",
				Done:   true,
			})
			return
		}
		if len(bodyBytes) > maxProxyBodySize {
			sendResp(CompanionHTTPResponse{
				ID:     req.ID,
				Status: http.StatusRequestEntityTooLarge,
				Error:  "request body exceeds limit",
				Done:   true,
			})
			return
		}
		bodyReader = bytes.NewReader(bodyBytes)
	}

	httpReq, err := http.NewRequestWithContext(ctx, req.Method, p.localAPIOrigin(), bodyReader)
	if err != nil {
		sendResp(CompanionHTTPResponse{
			ID:     req.ID,
			Status: http.StatusInternalServerError,
			Error:  "failed to construct local request",
			Done:   true,
		})
		return
	}
	httpReq.URL.Path = localURL.Path
	httpReq.URL.RawQuery = localURL.RawQuery

	for k, vals := range req.Headers {
		if !allowedCompanionBrowserHeader(k) {
			continue
		}
		for _, v := range vals {
			httpReq.Header.Add(k, v)
		}
	}
	// Set after the browser headers so they can neither supply nor drop it. It
	// keeps Pulse from treating a remote browser as a client on its own host.
	httpReq.Header.Set("Via", relayViaHeader)

	// An Assistant reply can stream for minutes, so only ctx bounds it.
	resp, err := p.streamClient.Do(httpReq)
	if err != nil {
		sendResp(CompanionHTTPResponse{
			ID:     req.ID,
			Status: http.StatusBadGateway,
			Error:  "local Pulse handler unavailable",
			Done:   true,
		})
		return
	}
	defer resp.Body.Close()

	respHeaders := make(map[string][]string)
	for k, vals := range resp.Header {
		lower := strings.ToLower(k)
		switch lower {
		case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
			"te", "trailer", "transfer-encoding", "upgrade", "content-length":
			continue
		}
		copied := make([]string, len(vals))
		copy(copied, vals)
		respHeaders[k] = copied
	}

	buf := make([]byte, companionHTTPChunkSize)
	totalSent := 0
	sentFirst := false

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if totalSent+n > companionHTTPMaxRespBytes {
				sendResp(CompanionHTTPResponse{
					ID:    req.ID,
					Error: "response exceeds maximum remote tunnel size",
					Done:  true,
				})
				return
			}
			totalSent += n
			isDone := readErr == io.EOF
			chunk := CompanionHTTPResponse{
				ID:    req.ID,
				Body:  base64.StdEncoding.EncodeToString(buf[:n]),
				Chunk: true,
				Done:  isDone,
			}
			if !sentFirst {
				chunk.Status = resp.StatusCode
				chunk.Headers = respHeaders
				sentFirst = true
			}
			sendResp(chunk)
			if isDone {
				return
			}
		}
		if readErr == io.EOF {
			if !sentFirst {
				sendResp(CompanionHTTPResponse{
					ID:      req.ID,
					Status:  resp.StatusCode,
					Headers: respHeaders,
					Chunk:   true,
					Done:    true,
				})
			} else {
				sendResp(CompanionHTTPResponse{
					ID:    req.ID,
					Chunk: true,
					Done:  true,
				})
			}
			return
		}
		if readErr != nil {
			sendResp(CompanionHTTPResponse{
				ID:     req.ID,
				Status: http.StatusBadGateway,
				Error:  "failed reading local Pulse response",
				Done:   true,
			})
			return
		}
	}
}

func allowedCompanionBrowserHeader(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	if strings.HasPrefix(lower, "x-forwarded-") {
		return false
	}
	switch lower {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailer", "transfer-encoding", "upgrade", "host", "content-length",
		"forwarded", "x-proxy-secret", "x-real-ip", "cf-connecting-ip", "x-api-token":
		return false
	}
	return true
}
