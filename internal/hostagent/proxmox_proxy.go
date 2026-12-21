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

	tokenID, tokenValue, err := LoadLocalProxmoxProxyCredential(c.stateDir, payload.Target)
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

func (c *CommandClient) handleProxmoxAPIProxy(ctx context.Context, conn *websocket.Conn, payload agentexec.ProxmoxAPIProxyPayload) {
	result := c.executeLocalProxmoxProxy(ctx, payload)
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

// localProxmoxCertificateFingerprint reads the local PVE or PBS TLS leaf
// certificate when available on disk so loopback proxy calls pin directly to
// the local daemon's certificate.
func localProxmoxCertificateFingerprint(target string) string {
	var certPath string
	switch strings.ToLower(strings.TrimSpace(target)) {
	case agentexec.ProxmoxProxyTargetPVE:
		certPath = "/etc/pve/local/pve-ssl.pem"
	case agentexec.ProxmoxProxyTargetPBS:
		certPath = "/etc/proxmox-backup/proxy.pem"
	default:
		return ""
	}
	raw, err := os.ReadFile(certPath)
	if err != nil {
		return ""
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return ""
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}
