package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
	pkgsecurityutil "github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
	"github.com/rs/zerolog/log"
)

const (
	companionBrowserTokenTTL     = 7 * 24 * time.Hour
	companionMaxWebhookURLLength = 2048
	companionMaxLabelLength      = 80
)

type companionRelayClient interface {
	CompanionStatus() *relay.CompanionStatusPayload
	UpdateCompanionConfig(cfg relay.CompanionConfig, opts relay.CompanionSyncOptions) error
}

type companionConfigResponse struct {
	WatchdogEnabled       bool                          `json:"watchdog_enabled"`
	GraceSeconds          int                           `json:"grace_seconds"`
	WebhookConfigured     bool                          `json:"webhook_configured"`
	WebhookHost           string                        `json:"webhook_host,omitempty"`
	WebhookFormat         string                        `json:"webhook_format"`
	InstanceLabel         string                        `json:"instance_label,omitempty"`
	BrowserRemoteEnabled  bool                          `json:"browser_remote_enabled"`
	BrowserTokenActive    bool                          `json:"browser_token_active"`
	BrowserTokenExpiresAt int64                         `json:"browser_token_expires_at,omitempty"`
	TunnelEnabled         bool                          `json:"tunnel_enabled"`
	TunnelConnected       bool                          `json:"tunnel_connected"`
	InstanceID            string                        `json:"instance_id,omitempty"`
	LastTunnelError       string                        `json:"last_tunnel_error,omitempty"`
	RemoteBaseURL         string                        `json:"remote_base_url,omitempty"`
	RelayStatus           *relay.CompanionStatusPayload `json:"relay_status,omitempty"`
}

func validateCompanionWebhookInput(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > companionMaxWebhookURLLength {
		return "", errors.New("webhook URL exceeds maximum length")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("invalid webhook URL")
	}
	if parsed.Scheme != "https" {
		return "", errors.New("off-site webhook URL must use https")
	}
	if parsed.User != nil {
		return "", errors.New("webhook URL must not include embedded credentials")
	}
	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return "", errors.New("webhook URL must include a host")
	}
	// A fully qualified name with its trailing dot resolves like the name
	// without it, so judge the name without it.
	lowerHost := strings.TrimSuffix(strings.ToLower(host), ".")
	if lowerHost == "" || lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") ||
		strings.HasSuffix(lowerHost, ".local") || strings.HasSuffix(lowerHost, ".internal") ||
		pkgsecurityutil.IsCloudMetadataHostname(lowerHost) {
		return "", errors.New("off-site webhook URL must point to a public host")
	}
	if ip := net.ParseIP(host); ip != nil && !isPublicCompanionWebhookIP(ip) {
		return "", errors.New("off-site webhook URL must point to a public host")
	}
	return parsed.String(), nil
}

// isPublicCompanionWebhookIP reports whether an IP literal in an off-site
// webhook URL is a public destination. Cloud metadata and credential
// endpoints, special-use internal ranges and IPv6 transition addresses that
// embed a non-public IPv4 destination are refused along with private,
// loopback, link-local, multicast and unspecified addresses.
func isPublicCompanionWebhookIP(ip net.IP) bool {
	if pkgsecurityutil.IsCloudMetadataIP(ip) || pkgsecurityutil.IsSpecialUseInternalIP(ip) {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	for _, embedded := range pkgsecurityutil.EmbeddedIPv4Candidates(ip) {
		if !isPublicCompanionWebhookIP(embedded) {
			return false
		}
	}
	return true
}

func sanitizeCompanionInstanceLabel(raw string) string {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, cleaned)
	if len(cleaned) > companionMaxLabelLength {
		// The cut can fall inside a character.
		cleaned = strings.TrimSpace(strings.ToValidUTF8(cleaned[:companionMaxLabelLength], ""))
	}
	return cleaned
}

func deriveCompanionPublicOrigin(relayServerURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(relayServerURL))
	if err != nil || parsed.Host == "" {
		return "https://relay.pulserelay.pro"
	}
	scheme := "https"
	if parsed.Scheme == "ws" {
		scheme = "http"
	}
	return scheme + "://" + parsed.Host
}

func (r *Router) buildCompanionResponse(cfg *relay.Config) companionConfigResponse {
	if cfg == nil {
		cfg = relay.DefaultConfig()
	}
	comp := cfg.Companion
	var webhookHost string
	if comp.WebhookURL != "" {
		if parsed, err := url.Parse(comp.WebhookURL); err == nil {
			webhookHost = parsed.Hostname()
		}
	}
	now := time.Now().Unix()
	tokenActive := comp.BrowserTokenHash != "" && (comp.BrowserTokenExpiresAt == 0 || comp.BrowserTokenExpiresAt > now)

	r.relayMu.RLock()
	client := r.relayClient
	r.relayMu.RUnlock()

	var tunnelStatus relay.ClientStatus
	var relayStatus *relay.CompanionStatusPayload
	if client != nil {
		tunnelStatus = client.Status()
		if compClient, ok := client.(companionRelayClient); ok {
			relayStatus = compClient.CompanionStatus()
		}
	}

	var remoteBaseURL string
	if relayStatus != nil && relayStatus.BrowserRemoteBaseURL != "" {
		remoteBaseURL = relayStatus.BrowserRemoteBaseURL
	} else if tunnelStatus.InstanceID != "" {
		remoteBaseURL = deriveCompanionPublicOrigin(cfg.ServerURL) + "/remote/" + tunnelStatus.InstanceID + "/"
	}

	return companionConfigResponse{
		WatchdogEnabled:       comp.WatchdogEnabled,
		GraceSeconds:          relay.NormalizeCompanionGraceSeconds(comp.GraceSeconds),
		WebhookConfigured:     comp.WebhookURL != "",
		WebhookHost:           webhookHost,
		WebhookFormat:         relay.NormalizeCompanionWebhookFormat(comp.WebhookFormat),
		InstanceLabel:         comp.InstanceLabel,
		BrowserRemoteEnabled:  comp.BrowserRemoteEnabled,
		BrowserTokenActive:    tokenActive,
		BrowserTokenExpiresAt: comp.BrowserTokenExpiresAt,
		TunnelEnabled:         cfg.Enabled,
		TunnelConnected:       tunnelStatus.Connected,
		InstanceID:            tunnelStatus.InstanceID,
		LastTunnelError:       tunnelStatus.LastError,
		RemoteBaseURL:         remoteBaseURL,
		RelayStatus:           relayStatus,
	}
}

func (r *Router) handleGetCompanionConfig(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cfg, err := r.persistence.LoadRelayConfig()
	if err != nil {
		http.Error(w, "failed to load companion config", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(r.buildCompanionResponse(cfg))
}

func (r *Router) handleUpdateCompanionConfig(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var update struct {
		WatchdogEnabled      *bool   `json:"watchdog_enabled"`
		GraceSeconds         *int    `json:"grace_seconds"`
		WebhookURL           *string `json:"webhook_url"`
		ClearWebhook         bool    `json:"clear_webhook"`
		WebhookFormat        *string `json:"webhook_format"`
		InstanceLabel        *string `json:"instance_label"`
		BrowserRemoteEnabled *bool   `json:"browser_remote_enabled"`
	}
	if err := decodeSecurityRequestBody(w, req, &update); err != nil {
		http.Error(w, "invalid request body", securityRequestErrorStatus(err))
		return
	}

	r.relayEditMu.Lock()
	defer r.relayEditMu.Unlock()
	r.relayConfigMu.Lock()
	unlockConfig := sync.OnceFunc(r.relayConfigMu.Unlock)
	defer unlockConfig()

	prev, err := r.persistence.LoadRelayConfig()
	if err != nil {
		http.Error(w, "failed to load companion config", http.StatusInternalServerError)
		return
	}

	cfg := *prev
	comp := cfg.Companion

	if update.ClearWebhook {
		comp.WebhookURL = ""
	} else if update.WebhookURL != nil && strings.TrimSpace(*update.WebhookURL) != "" {
		validated, err := validateCompanionWebhookInput(*update.WebhookURL)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		comp.WebhookURL = validated
	}

	if update.WatchdogEnabled != nil {
		comp.WatchdogEnabled = *update.WatchdogEnabled
	}
	if update.GraceSeconds != nil {
		comp.GraceSeconds = relay.NormalizeCompanionGraceSeconds(*update.GraceSeconds)
	} else if comp.GraceSeconds == 0 {
		comp.GraceSeconds = relay.NormalizeCompanionGraceSeconds(0)
	}
	if update.WebhookFormat != nil {
		comp.WebhookFormat = relay.NormalizeCompanionWebhookFormat(*update.WebhookFormat)
	} else if comp.WebhookFormat == "" {
		comp.WebhookFormat = "generic"
	}
	if update.InstanceLabel != nil {
		comp.InstanceLabel = sanitizeCompanionInstanceLabel(*update.InstanceLabel)
	}
	if update.BrowserRemoteEnabled != nil {
		comp.BrowserRemoteEnabled = *update.BrowserRemoteEnabled
	}

	if comp.WatchdogEnabled && comp.WebhookURL == "" {
		http.Error(w, "configure an off-site https webhook URL before enabling the watchdog", http.StatusBadRequest)
		return
	}

	cfg.Companion = comp

	// Auto-enable the outbound relay tunnel when either Cloud Companion capability is enabled.
	identityGenerated := false
	if comp.WatchdogEnabled || comp.BrowserRemoteEnabled {
		cfg.Enabled = true
		generated, err := ensureRelayIdentityKeyPair(&cfg)
		if err != nil {
			log.Error().Err(err).Msg("Failed to generate relay identity keypair for Cloud Companion")
			http.Error(w, "failed to prepare relay tunnel identity", http.StatusInternalServerError)
			return
		}
		identityGenerated = generated
	}

	if err := r.persistence.SaveRelayConfig(cfg); err != nil {
		http.Error(w, "failed to save companion config", http.StatusInternalServerError)
		return
	}

	r.relayMu.RLock()
	client := r.relayClient
	r.relayMu.RUnlock()

	if (cfg.Enabled && !prev.Enabled) || identityGenerated || (cfg.Enabled && client == nil) {
		unlockConfig() // StartRelay loads the settings again.
		r.StopRelay()
		r.StartRelay(context.Background())
	} else if compClient, ok := client.(companionRelayClient); ok {
		_ = compClient.UpdateCompanionConfig(cfg.Companion, relay.CompanionSyncOptions{
			ClearWebhook: update.ClearWebhook,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(r.buildCompanionResponse(&cfg))
}

func (r *Router) handleCompanionTestAlert(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cfg, err := r.persistence.LoadRelayConfig()
	if err != nil {
		http.Error(w, "failed to load companion config", http.StatusInternalServerError)
		return
	}
	if cfg.Companion.WebhookURL == "" {
		http.Error(w, "save an off-site webhook URL before sending a test alert", http.StatusConflict)
		return
	}

	r.relayMu.RLock()
	client := r.relayClient
	r.relayMu.RUnlock()

	compClient, ok := client.(companionRelayClient)
	if client == nil || !ok || !client.Status().Connected {
		http.Error(w, "Cloud Companion tunnel is not connected yet", http.StatusConflict)
		return
	}

	if err := compClient.UpdateCompanionConfig(cfg.Companion, relay.CompanionSyncOptions{TestAlert: true}); err != nil {
		http.Error(w, "failed to dispatch test alert over relay tunnel", http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "queued",
		"message": "Off-site test alert requested via Cloud Companion relay.",
	})
}

func (r *Router) handleCreateCompanionBrowserToken(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.relayConfigMu.Lock()
	defer r.relayConfigMu.Unlock()
	cfg, err := r.persistence.LoadRelayConfig()
	if err != nil {
		http.Error(w, "failed to load companion config", http.StatusInternalServerError)
		return
	}
	if !cfg.Companion.BrowserRemoteEnabled {
		http.Error(w, "enable browser remote access before generating a link", http.StatusConflict)
		return
	}

	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		http.Error(w, "failed to generate remote access token", http.StatusInternalServerError)
		return
	}
	rawToken := base64.RawURLEncoding.EncodeToString(rawBytes)
	sum := sha256.Sum256([]byte(rawToken))
	tokenHash := hex.EncodeToString(sum[:])
	expiresAt := time.Now().UTC().Add(companionBrowserTokenTTL).Unix()

	updated := *cfg
	updated.Companion.BrowserTokenHash = tokenHash
	updated.Companion.BrowserTokenExpiresAt = expiresAt
	if err := r.persistence.SaveRelayConfig(updated); err != nil {
		http.Error(w, "failed to save remote access token", http.StatusInternalServerError)
		return
	}

	r.relayMu.RLock()
	client := r.relayClient
	r.relayMu.RUnlock()
	if compClient, ok := client.(companionRelayClient); ok {
		_ = compClient.UpdateCompanionConfig(updated.Companion, relay.CompanionSyncOptions{})
	}

	respState := r.buildCompanionResponse(&updated)
	var remoteURL string
	if respState.RemoteBaseURL != "" {
		remoteURL = strings.TrimRight(respState.RemoteBaseURL, "/") + "/_companion/auth?token=" + url.QueryEscape(rawToken)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token":           rawToken,
		"expires_at":      expiresAt,
		"remote_base_url": respState.RemoteBaseURL,
		"remote_url":      remoteURL,
	})
}

func (r *Router) handleRevokeCompanionBrowserToken(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.relayConfigMu.Lock()
	defer r.relayConfigMu.Unlock()
	cfg, err := r.persistence.LoadRelayConfig()
	if err != nil {
		http.Error(w, "failed to load companion config", http.StatusInternalServerError)
		return
	}

	updated := *cfg
	updated.Companion.BrowserTokenHash = ""
	updated.Companion.BrowserTokenExpiresAt = 0
	if err := r.persistence.SaveRelayConfig(updated); err != nil {
		http.Error(w, "failed to revoke remote access token", http.StatusInternalServerError)
		return
	}

	r.relayMu.RLock()
	client := r.relayClient
	r.relayMu.RUnlock()
	if compClient, ok := client.(companionRelayClient); ok {
		_ = compClient.UpdateCompanionConfig(updated.Companion, relay.CompanionSyncOptions{
			RevokeBrowserToken: true,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(r.buildCompanionResponse(&updated))
}
