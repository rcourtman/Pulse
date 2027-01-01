package hostagent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/pkg/tlsutil"
)

const (
	msgTypeProxmoxAPIProxy       messageType = "proxmox_api_proxy"
	msgTypeProxmoxAPIProxyResult messageType = "proxmox_api_proxy_result"

	defaultPVELoopbackBaseURL = "https://127.0.0.1:8006"
	defaultPBSLoopbackBaseURL = "https://127.0.0.1:8007"

	maxLocalProxmoxProxyReadBytes    = 8 << 20   // 8 MiB uncompressed cap
	maxLocalProxmoxProxyEncodedBytes = 768 << 10 // 768 KiB base64-gzipped cap
)

type localProxmoxProxyCredential struct {
	TokenID    string `json:"token_id"`
	TokenValue string `json:"token_value"`
}

func localProxmoxProxyCredentialPath(stateDir, target string) (string, error) {
	dir := strings.TrimSpace(stateDir)
	if dir == "" {
		dir = defaultStateDir
	}
	switch strings.ToLower(strings.TrimSpace(target)) {
	case agentexec.ProxmoxProxyTargetPVE:
		return filepath.Join(dir, "proxmox-pve-proxy.json"), nil
	case agentexec.ProxmoxProxyTargetPBS:
		return filepath.Join(dir, "proxmox-pbs-proxy.json"), nil
	default:
		return "", fmt.Errorf("unsupported proxmox proxy target %q", target)
	}
}

// SaveLocalProxmoxProxyCredential persists the local read-only PVE or PBS API
// token on disk with 0600 permissions so outbound proxying never needs to send
// Proxmox credentials to a remote Pulse server.
func SaveLocalProxmoxProxyCredential(stateDir, target, tokenID, tokenValue string) error {
	path, err := localProxmoxProxyCredentialPath(stateDir, target)
	if err != nil {
		return err
	}
	tokenID = strings.TrimSpace(tokenID)
	tokenValue = strings.TrimSpace(tokenValue)
	if tokenID == "" || tokenValue == "" {
		return errors.New("proxmox proxy token_id and token_value are required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create state dir for proxmox proxy credential: %w", err)
	}
	data, err := json.Marshal(localProxmoxProxyCredential{
		TokenID:    tokenID,
		TokenValue: tokenValue,
	})
	if err != nil {
		return err
	}
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return fmt.Errorf("write proxmox proxy credential temp file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("install proxmox proxy credential file: %w", err)
	}
	return nil
}

// LoadLocalProxmoxProxyCredentialFromDirs loads the local read-only PVE or PBS
// API token from the first directory in dirs that contains a credential file.
// Missing files fall through to later directories (so observer proxy clients can
// fall back to a pre-placed credential in the primary state directory), while
// unreadable or malformed files fail immediately rather than being silently masked.
func LoadLocalProxmoxProxyCredentialFromDirs(target string, dirs ...string) (string, string, string, error) {
	candidates := make([]string, 0, len(dirs)+1)
	seen := make(map[string]struct{}, len(dirs)+1)
	for _, rawDir := range dirs {
		dir := strings.TrimSpace(rawDir)
		if dir == "" {
			continue
		}
		cleaned := filepath.Clean(dir)
		if _, dup := seen[cleaned]; dup {
			continue
		}
		seen[cleaned] = struct{}{}
		candidates = append(candidates, cleaned)
	}
	if len(candidates) == 0 {
		candidates = []string{defaultStateDir}
	}

	var lastErr error
	for _, dir := range candidates {
		path, err := localProxmoxProxyCredentialPath(dir, target)
		if err != nil {
			return "", "", "", err
		}
		tokenID, tokenValue, err := LoadLocalProxmoxProxyCredential(dir, target)
		if err == nil {
			return tokenID, tokenValue, path, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			lastErr = err
			continue
		}
		return "", "", path, err
	}
	return "", "", "", lastErr
}

// LoadLocalProxmoxProxyCredential loads the local read-only PVE or PBS API
// token saved for loopback proxying.
func LoadLocalProxmoxProxyCredential(stateDir, target string) (string, string, error) {
	path, err := localProxmoxProxyCredentialPath(stateDir, target)
	if err != nil {
		return "", "", err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	var cred localProxmoxProxyCredential
	if err := json.Unmarshal(raw, &cred); err != nil {
		return "", "", fmt.Errorf("parse proxmox proxy credential: %w", err)
	}
	cred.TokenID = strings.TrimSpace(cred.TokenID)
	cred.TokenValue = strings.TrimSpace(cred.TokenValue)
	if cred.TokenID == "" || cred.TokenValue == "" {
		return "", "", errors.New("proxmox proxy credential is empty")
	}
	return cred.TokenID, cred.TokenValue, nil
}

func (c *CommandClient) proxmoxProxyBaseURL(target string) (string, error) {
	if c != nil && c.proxmoxProxyBaseURLOverrides != nil {
		if override := strings.TrimSpace(c.proxmoxProxyBaseURLOverrides[target]); override != "" {
			return strings.TrimRight(override, "/"), nil
		}
	}
	switch target {
	case agentexec.ProxmoxProxyTargetPVE:
		return defaultPVELoopbackBaseURL, nil
	case agentexec.ProxmoxProxyTargetPBS:
		return defaultPBSLoopbackBaseURL, nil
	default:
		return "", fmt.Errorf("unsupported proxmox proxy target %q", target)
	}
}

func (c *CommandClient) executeLocalProxmoxProxy(ctx context.Context, payload agentexec.ProxmoxAPIProxyPayload) agentexec.ProxmoxAPIProxyResultPayload {
	result := agentexec.ProxmoxAPIProxyResultPayload{
		RequestID: payload.RequestID,
	}
	if err := agentexec.ValidateProxmoxAPIProxyPayload(&payload); err != nil {
		result.Error = err.Error()
		return result
	}

	tokenID, tokenValue, _, err := LoadLocalProxmoxProxyCredentialFromDirs(payload.Target, c.stateDir, c.proxmoxProxyFallbackStateDir)
	if err != nil {
		result.Error = fmt.Sprintf("local %s proxy credential unavailable: %v", payload.Target, err)
		return result
	}

	baseURL, err := c.proxmoxProxyBaseURL(payload.Target)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	parsedBase, err := url.Parse(baseURL)
	if err != nil {
		result.Error = fmt.Sprintf("invalid loopback base URL: %v", err)
		return result
	}
	targetURL := &url.URL{
		Scheme:   parsedBase.Scheme,
		Host:     parsedBase.Host,
		Path:     payload.Path,
		RawQuery: payload.Query,
	}

	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(payload.TimeoutSeconds)*time.Second)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL.String(), nil)
	if err != nil {
		result.Error = fmt.Sprintf("build local %s request: %v", payload.Target, err)
		return result
	}
	switch payload.Target {
	case agentexec.ProxmoxProxyTargetPVE:
		httpReq.Header.Set("Authorization", fmt.Sprintf("PVEAPIToken=%s=%s", tokenID, tokenValue))
	case agentexec.ProxmoxProxyTargetPBS:
		httpReq.Header.Set("Authorization", fmt.Sprintf("PBSAPIToken=%s:%s", tokenID, tokenValue))
	}

	httpClient := c.proxmoxProxyHTTPClient
	if httpClient == nil {
		timeout := time.Duration(payload.TimeoutSeconds) * time.Second
		if fp := localProxmoxCertificateFingerprint(payload.Target); fp != "" {
			httpClient = tlsutil.CreateHTTPClientWithTimeout(true, fp, timeout)
		} else {
			httpClient = tlsutil.CreateHTTPClientWithTimeout(false, "", timeout)
		}
		// This client is used once, so its connection would only sit idle.
		defer httpClient.CloseIdleConnections()
	}

	resp, err := httpClient.Do(httpReq)
	if err != nil {
		result.Error = fmt.Sprintf("local %s API request failed: %v", payload.Target, err)
		return result
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxLocalProxmoxProxyReadBytes+1))
	if err != nil {
		result.Error = fmt.Sprintf("read local %s API response: %v", payload.Target, err)
		return result
	}
	if int64(len(body)) > maxLocalProxmoxProxyReadBytes {
		result.Error = fmt.Sprintf("local %s API response exceeds %d bytes", payload.Target, maxLocalProxmoxProxyReadBytes)
		return result
	}

	var compressed bytes.Buffer
	gz, err := gzip.NewWriterLevel(&compressed, gzip.BestSpeed)
	if err != nil {
		result.Error = fmt.Sprintf("compress local %s API response: %v", payload.Target, err)
		return result
	}
	if _, err := gz.Write(body); err != nil {
		_ = gz.Close()
		result.Error = fmt.Sprintf("compress local %s API response: %v", payload.Target, err)
		return result
	}
	if err := gz.Close(); err != nil {
		result.Error = fmt.Sprintf("finalize compressed %s API response: %v", payload.Target, err)
		return result
	}

	encoded := base64.StdEncoding.EncodeToString(compressed.Bytes())
	if len(encoded) > maxLocalProxmoxProxyEncodedBytes {
		result.Error = fmt.Sprintf("compressed %s API response exceeds %d bytes", payload.Target, maxLocalProxmoxProxyEncodedBytes)
		return result
	}

	result.StatusCode = resp.StatusCode
	result.ContentType = resp.Header.Get("Content-Type")
	result.BodyGzipBase64 = encoded
	return result
}

const proxmoxProxyFailureLogInterval = time.Minute

func (c *CommandClient) logProxmoxProxyOutcome(payload agentexec.ProxmoxAPIProxyPayload, result agentexec.ProxmoxAPIProxyResultPayload) {
	target := strings.ToLower(strings.TrimSpace(payload.Target))
	if result.Error == "" {
		c.proxmoxProxyErrLogMu.Lock()
		delete(c.proxmoxProxyLastErrLog, target)
		c.proxmoxProxyErrLogMu.Unlock()
		return
	}

	now := time.Now()
	c.proxmoxProxyErrLogMu.Lock()
	if c.proxmoxProxyLastErrLog == nil {
		c.proxmoxProxyLastErrLog = make(map[string]time.Time)
	}
	shouldWarn := now.Sub(c.proxmoxProxyLastErrLog[target]) >= proxmoxProxyFailureLogInterval
	if shouldWarn {
		c.proxmoxProxyLastErrLog[target] = now
	}
	c.proxmoxProxyErrLogMu.Unlock()

	event := c.logger.Debug()
	if shouldWarn {
		event = c.logger.Warn()
	}
	event.
		Str("request_id", payload.RequestID).
		Str("target", target).
		Str("path", payload.Path).
		Str("error", result.Error).
		Msg("Proxmox API proxy request failed")
}

func (c *CommandClient) handleProxmoxAPIProxy(ctx context.Context, conn *websocket.Conn, payload agentexec.ProxmoxAPIProxyPayload) {
	result := c.executeLocalProxmoxProxy(ctx, payload)
	c.logProxmoxProxyOutcome(payload, result)
	encoded, err := json.Marshal(result)
	if err != nil {
		c.logger.Error().Err(err).Str("request_id", payload.RequestID).Msg("Failed to marshal proxmox API proxy result")
		return
	}
	msg := wsMessage{
		Type:      msgTypeProxmoxAPIProxyResult,
		ID:        payload.RequestID,
		Timestamp: time.Now(),
		Payload:   encoded,
	}
	c.connMu.Lock()
	defer c.connMu.Unlock()
	if c.conn != conn {
		return
	}
	if err := conn.WriteJSON(msg); err != nil {
		c.logger.Warn().Err(err).Str("request_id", payload.RequestID).Msg("Failed to send proxmox API proxy result")
	}
}

// localProxmoxCertificatePaths lists where the local daemon's TLS certificate
// can be, in the order the daemon itself picks it. pveproxy serves a custom or
// ACME certificate from pveproxy-ssl.pem and otherwise the cluster's own.
func localProxmoxCertificatePaths(target string) []string {
	switch strings.ToLower(strings.TrimSpace(target)) {
	case agentexec.ProxmoxProxyTargetPVE:
		return []string{"/etc/pve/local/pveproxy-ssl.pem", "/etc/pve/local/pve-ssl.pem"}
	case agentexec.ProxmoxProxyTargetPBS:
		return []string{"/etc/proxmox-backup/proxy.pem"}
	default:
		return nil
	}
}

// firstCertificateFingerprint returns the fingerprint of the leaf in the first
// readable certificate file, or "" when there is none.
func firstCertificateFingerprint(paths ...string) string {
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		block, _ := pem.Decode(raw)
		if block == nil {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(cert.Raw)
		return hex.EncodeToString(sum[:])
	}
	return ""
}

// localProxmoxCertificateFingerprint reads the local PVE or PBS TLS leaf
// certificate when available on disk so loopback proxy calls pin directly to
// the local daemon's certificate.
func localProxmoxCertificateFingerprint(target string) string {
	return firstCertificateFingerprint(localProxmoxCertificatePaths(target)...)
}
