package alerting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/api/apicontext"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/apihttp"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

const (
	notificationTestRequestBodyLimit = 64 * 1024
	webhookTestRequestBodyLimit      = 64 * 1024
	completedQueueRetentionDays      = 7
	deadLetterQueueRetentionDays     = 30
)

// NotificationManager defines the interface for notification management operations.
type NotificationManager interface {
	ConfigurationError() error
	GetEmailConfig() notifications.EmailConfig
	SetEmailConfig(notifications.EmailConfig) error
	GetAppriseConfig() notifications.AppriseConfig
	SetAppriseConfig(notifications.AppriseConfig) error
	GetWebhooks() []notifications.WebhookConfig
	ValidateWebhookURL(string) error
	AddWebhook(notifications.WebhookConfig)
	UpdateWebhook(string, notifications.WebhookConfig) error
	DeleteWebhook(string) error
	SendTestWebhook(notifications.WebhookConfig) error
	SendTestNotificationWithConfig(string, *notifications.EmailConfig, *notifications.TestNodeInfo) error
	SendTestAppriseWithConfig(notifications.AppriseConfig) error
	SendTestNotification(string) error
	GetWebhookHistory() []notifications.WebhookDelivery
	TestEnhancedWebhook(notifications.EnhancedWebhookConfig) (int, string, error)
	GetQueueStats() (map[string]int, error)
	GetTelemetryStats(time.Time) (notifications.TelemetryStats, error)
	GetDeliveryLog(time.Time, int) ([]notifications.DeliveryLogEntry, error)
	IsEnabled() bool
}

// NotificationConfigPersistence defines the interface for saving notification configuration.
type NotificationConfigPersistence interface {
	SaveEmailConfig(notifications.EmailConfig) error
	SaveAppriseConfig(notifications.AppriseConfig) error
	SaveWebhooks([]notifications.WebhookConfig) error
	IsEncryptionEnabled() bool
}

// NotificationMonitor defines the interface for monitoring operations used by notification handlers.
type NotificationMonitor interface {
	GetNotificationManager() NotificationManager
	GetConfigPersistence() NotificationConfigPersistence
}

// NotificationHandlers handles notification-related HTTP endpoints
type NotificationHandlers struct {
	stateMu        sync.RWMutex
	configMu       sync.Mutex
	mtMonitor      *monitoring.MultiTenantMonitor
	defaultMonitor NotificationMonitor
	readState      unifiedresources.ReadState
	appriseCLI     func(*http.Request) bool
}

// SetAppriseCLIAuthority sets who may put targets on the Apprise command line.
// Without it nobody may. Apprise CLI targets run as this server, with its files
// and its network, and outside the outbound checks every other destination
// passes, so organization managers configure Apprise through an API server.
func (h *NotificationHandlers) SetAppriseCLIAuthority(allowed func(*http.Request) bool) {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	h.appriseCLI = allowed
}

// refuseAppriseCLI answers 403 when the config would put new targets on the
// command line and the request may not. CLI targets already saved add no
// authority, so a manager saving other destinations round-trips what an
// administrator set. Targets saved under API mode were never command-line ones.
func (h *NotificationHandlers) refuseAppriseCLI(w http.ResponseWriter, r *http.Request, requested notifications.AppriseConfig, manager NotificationManager) bool {
	normalized := notifications.NormalizeAppriseConfig(requested)
	if normalized.Mode != notifications.AppriseModeCLI || len(normalized.Targets) == 0 {
		return false
	}
	saved := notifications.NormalizeAppriseConfig(manager.GetAppriseConfig())
	if saved.Mode == notifications.AppriseModeCLI && slices.Equal(normalized.Targets, saved.Targets) {
		return false
	}
	h.stateMu.RLock()
	allowed := h.appriseCLI
	h.stateMu.RUnlock()
	if allowed != nil && allowed(r) {
		return false
	}
	http.Error(w, "Apprise command-line delivery needs an instance administrator. Use an Apprise API server instead.", http.StatusForbidden)
	return true
}

// NewNotificationHandlers creates new notification handlers
func NewNotificationHandlers(mtm *monitoring.MultiTenantMonitor, monitor NotificationMonitor) *NotificationHandlers {
	// If mtm is provided, try to populate defaultMonitor from "default" org if not provided.
	if monitor == nil && mtm != nil {
		if m, err := mtm.GetMonitor("default"); err == nil {
			monitor = NewNotificationMonitorWrapper(m)
		}
	}
	return &NotificationHandlers{
		mtMonitor:      mtm,
		defaultMonitor: monitor,
	}
}

// SetMonitor updates the monitor reference for notification handlers.
func (h *NotificationHandlers) SetMonitor(m NotificationMonitor) {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	h.defaultMonitor = m
}

// SetMultiTenantMonitor updates the multi-tenant monitor reference
func (h *NotificationHandlers) SetMultiTenantMonitor(mtm *monitoring.MultiTenantMonitor) {
	var defaultMonitor NotificationMonitor
	if mtm != nil {
		if m, err := mtm.GetMonitor("default"); err == nil {
			defaultMonitor = NewNotificationMonitorWrapper(m)
		}
	}

	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	h.mtMonitor = mtm
	if defaultMonitor != nil {
		h.defaultMonitor = defaultMonitor
	}
}

// SetReadState updates the ReadState reference for notification handlers.
func (h *NotificationHandlers) SetReadState(rs unifiedresources.ReadState) {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	h.readState = rs
}

func (h *NotificationHandlers) getMonitor(ctx context.Context) NotificationMonitor {
	h.stateMu.RLock()
	mtMonitor := h.mtMonitor
	defaultMonitor := h.defaultMonitor
	h.stateMu.RUnlock()

	orgID := strings.TrimSpace(apicontext.OrgID(ctx))
	if orgID == "" || orgID == "default" {
		if mtMonitor != nil {
			if m, err := mtMonitor.GetMonitor(orgID); err == nil && m != nil {
				return NewNotificationMonitorWrapper(m)
			}
		}
		return defaultMonitor
	}

	// Never fall back to the default organization's runtime for another
	// organization: its requests would read or change the wrong tenant.
	if mtMonitor == nil {
		log.Warn().Str("org_id", orgID).Msg("Tenant monitor manager unavailable for notification request")
		return nil
	}
	m, err := mtMonitor.GetMonitor(orgID)
	if err != nil || m == nil {
		log.Warn().Err(err).Str("org_id", orgID).Msg("Failed to resolve tenant monitor for notification request")
		return nil
	}
	return NewNotificationMonitorWrapper(m)
}

// requireMonitor resolves the request organization's monitor, writing a 503
// and returning nil when it is unavailable.
func (h *NotificationHandlers) requireMonitor(w http.ResponseWriter, r *http.Request) NotificationMonitor {
	monitor := h.getMonitor(r.Context())
	if monitor == nil {
		http.Error(w, "Tenant monitor is not available", http.StatusServiceUnavailable)
		return nil
	}
	return monitor
}

// requireConfiguredMonitor refuses unknown inventory before any persistence
// write, and never represents unreadable saved destinations as an empty list.
func (h *NotificationHandlers) requireConfiguredMonitor(w http.ResponseWriter, r *http.Request) NotificationMonitor {
	monitor := h.requireMonitor(w, r)
	if monitor == nil {
		return nil
	}
	if monitor.GetNotificationManager().ConfigurationError() != nil {
		http.Error(w, notifications.ConfigurationHoldMessage(monitor.GetNotificationManager().ConfigurationError()), http.StatusServiceUnavailable)
		return nil
	}
	return monitor
}

// MonitorForContext resolves the tenant-scoped notification runtime used by
// handlers and extensions.
func (h *NotificationHandlers) MonitorForContext(ctx context.Context) NotificationMonitor {
	return h.getMonitor(ctx)
}

// getReadState returns the tenant-scoped ReadState for the request context.
// It resolves the correct monitor for the org and returns its ReadState.
// Falls back to the handler-level readState only for default/empty org.
// Non-default orgs fail closed (return nil) if tenant ReadState is unavailable.
func (h *NotificationHandlers) getReadState(ctx context.Context) unifiedresources.ReadState {
	h.stateMu.RLock()
	mtMonitor := h.mtMonitor
	fallback := h.readState
	h.stateMu.RUnlock()

	orgID := apicontext.OrgID(ctx)
	if mtMonitor != nil {
		if m, err := mtMonitor.GetMonitor(orgID); err == nil && m != nil {
			if rs := m.GetUnifiedReadState(); rs != nil {
				return rs
			}
		}
		// Fail closed for non-default orgs: never leak default-org metadata.
		if orgID != "" && orgID != "default" {
			return nil
		}
	}
	return fallback
}

// emailConfigResponse is the API projection of an EmailConfig. The stored
// password never leaves the server; callers only learn whether one is saved,
// matching how the Apprise handler reports hasApiKey.
type emailConfigResponse struct {
	notifications.EmailConfig
	HasPassword bool `json:"hasPassword"`
}

func redactEmailConfig(config notifications.EmailConfig) emailConfigResponse {
	response := emailConfigResponse{EmailConfig: config, HasPassword: config.Password != ""}
	response.Password = ""
	response.OutboundPolicy = ""
	return response
}

// GetEmailConfig returns the current email configuration
func (h *NotificationHandlers) GetEmailConfig(w http.ResponseWriter, r *http.Request) {
	monitor := h.requireConfiguredMonitor(w, r)
	if monitor == nil {
		return
	}
	config := monitor.GetNotificationManager().GetEmailConfig()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(redactEmailConfig(config))
}

// UpdateEmailConfig updates the email configuration
func (h *NotificationHandlers) UpdateEmailConfig(w http.ResponseWriter, r *http.Request) {
	h.configMu.Lock()
	defer h.configMu.Unlock()

	// Limit request body to 32KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)

	// Read raw body for debugging
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// NEVER log the body as it contains passwords
	log.Info().
		Msg("Received email config update")

	// Parse strict subset to check for presence of fields
	var presenceCheck struct {
		RateLimit       *int      `json:"rateLimit"`
		TagFilter       *[]string `json:"tagFilter"`
		TagMode         *string   `json:"tagFilterMode"`
		MinimumSeverity *string   `json:"minimumSeverity"`
		SubjectPrefix   *string   `json:"subjectPrefix"`
		BrandName       *string   `json:"brandName"`
		FooterNote      *string   `json:"footerNote"`
	}
	if err := json.Unmarshal(body, &presenceCheck); err != nil {
		// Non-fatal, just means we can't do presence check
	}

	var config notifications.EmailConfig
	if err := json.Unmarshal(body, &config); err != nil {
		log.Error().Err(err).Msg("Failed to parse email config") // Don't log body with passwords
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if refuseTenantSMTPServer(w, r, config) {
		return
	}
	config.OutboundPolicy = securityutil.ConnectionOutboundPolicyForContext(r.Context())

	monitor := h.requireConfiguredMonitor(w, r)
	if monitor == nil {
		return
	}
	manager := monitor.GetNotificationManager()
	existingConfig := manager.GetEmailConfig()
	if existingConfig.OutboundPolicy == "" && notifications.SameSMTPServer(existingConfig, config) {
		// An organization's administrator who edits recipients or wording
		// leaves an instance-managed server as it was, as for Proxmox.
		config.OutboundPolicy = ""
	}

	// If password is empty, preserve the existing password only for the same destination
	keepPassword, err := allowPreservingSavedSMTPDestination(config, existingConfig)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if keepPassword {
		config.Password = existingConfig.Password
	}

	// If rateLimit was NOT provided (nil in presence check), preserve existing
	if presenceCheck.RateLimit == nil {
		config.RateLimit = existingConfig.RateLimit
	}
	if presenceCheck.TagFilter == nil {
		config.TagFilter = existingConfig.TagFilter
	}
	if presenceCheck.TagMode == nil {
		config.TagMode = existingConfig.TagMode
	}
	if presenceCheck.MinimumSeverity == nil {
		config.MinimumSeverity = existingConfig.MinimumSeverity
	}
	if presenceCheck.SubjectPrefix == nil {
		config.SubjectPrefix = existingConfig.SubjectPrefix
	}
	if presenceCheck.BrandName == nil {
		config.BrandName = existingConfig.BrandName
	}
	if presenceCheck.FooterNote == nil {
		config.FooterNote = existingConfig.FooterNote
	}
	branding := config.Branding()
	config.SubjectPrefix = branding.SubjectPrefix
	config.BrandName = branding.BrandName
	config.FooterNote = branding.FooterNote

	log.Info().
		Bool("enabled", config.Enabled).
		Str("smtp", config.SMTPHost).
		Str("from", config.From).
		Int("toCount", len(config.To)).
		Bool("hasPassword", config.Password != "").
		Int("rateLimit", config.RateLimit).
		Msg("Parsed email config")

	// Durable state is the publication boundary. Applying the live config first
	// can cancel queued deliveries or change routing even when the update cannot
	// survive a restart.
	if err := monitor.GetConfigPersistence().SaveEmailConfig(config); err != nil {
		log.Error().Err(err).Msg("Failed to save email configuration")
		http.Error(w, "failed to save email configuration", http.StatusInternalServerError)
		return
	}
	if err := manager.SetEmailConfig(config); err != nil {
		if rollbackErr := monitor.GetConfigPersistence().SaveEmailConfig(existingConfig); rollbackErr != nil {
			log.Error().Err(rollbackErr).Msg("Failed to roll back email configuration")
		}
		http.Error(w, "failed to publish email configuration", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "success"})
}

// appriseConfigResponse is the API projection of an AppriseConfig. The stored
// API key never leaves the server; callers only learn whether one is saved,
// matching how the email handler blanks the SMTP password.
type appriseConfigResponse struct {
	notifications.AppriseConfig
	HasAPIKey bool `json:"hasApiKey"`
}

func redactAppriseConfig(config notifications.AppriseConfig) appriseConfigResponse {
	response := appriseConfigResponse{AppriseConfig: config, HasAPIKey: config.APIKey != ""}
	response.APIKey = ""
	return response
}

// refuseTenantSMTPServer answers 403 when an organization administrator
// without instance authority names an SMTP server the tenant outbound policy
// excludes, such as a service on this server's own loopback.
func refuseTenantSMTPServer(w http.ResponseWriter, r *http.Request, emailConfig notifications.EmailConfig) bool {
	host := strings.TrimSpace(emailConfig.SMTPHost)
	if host == "" {
		return false
	}
	if err := securityutil.CheckTenantOutboundDestination(r.Context(), host); err != nil {
		http.Error(w, securityutil.TenantOutboundRefusalMessage(r.Context(), err), http.StatusForbidden)
		return true
	}
	return false
}

// Saved SMTP passwords, Apprise API keys and webhook header and custom field
// values may be kept while editing the same destination, but must never follow
// an address edit. Otherwise a caller who cannot read a credential could have
// it sent to a server of their choice.
const (
	smtpServerChangeNeedsPasswordMessage   = "Changing the SMTP server, or turning off its encryption, requires entering the password again"
	appriseServerChangeNeedsAPIKeyMessage  = "Changing the Apprise server, or turning off its certificate check, requires entering the API key again"
	webhookAddressChangeNeedsValuesMessage = "Changing the webhook address requires entering its saved header and custom field values again"
)

// allowPreservingSavedSMTPDestination is the shared Update/Test policy for a
// blank password, which means keep the saved one: responses never include it.
// It allows keeping the saved password only for the server it was entered for.
// Naming another server is an error. Naming none keeps nothing: the mailer
// rejects or dials a blank host without reusing the saved password.
func allowPreservingSavedSMTPDestination(requested, saved notifications.EmailConfig) (bool, error) {
	if requested.Password != "" || saved.Password == "" {
		return false, nil
	}
	if notifications.EmailConfigKeepsSMTPServer(saved, requested) {
		return true, nil
	}
	if strings.TrimSpace(requested.SMTPHost) != "" {
		return false, errors.New(smtpServerChangeNeedsPasswordMessage)
	}
	return false, nil
}

// allowPreservingSavedAppriseDestination is the shared Update/Test policy for
// the Apprise API key. A config that names no server still keeps the key:
// without a server URL Apprise sends it nowhere, and a URL named later has no
// saved one to match.
func allowPreservingSavedAppriseDestination(requested, saved notifications.AppriseConfig) (bool, error) {
	if requested.APIKey != "" || saved.APIKey == "" {
		return false, nil
	}
	if strings.TrimSpace(requested.ServerURL) != "" && !notifications.AppriseConfigKeepsServer(saved, requested) {
		return false, errors.New(appriseServerChangeNeedsAPIKeyMessage)
	}
	return true, nil
}

// GetAppriseConfig returns the current Apprise configuration.
func (h *NotificationHandlers) GetAppriseConfig(w http.ResponseWriter, r *http.Request) {
	monitor := h.requireConfiguredMonitor(w, r)
	if monitor == nil {
		return
	}
	config := monitor.GetNotificationManager().GetAppriseConfig()

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(maskAppriseForReader(r, redactAppriseConfig(config))); err != nil {
		log.Error().Err(err).Msg("Failed to encode Apprise configuration response")
	}
}

// UpdateAppriseConfig updates the Apprise configuration.
func (h *NotificationHandlers) UpdateAppriseConfig(w http.ResponseWriter, r *http.Request) {
	h.configMu.Lock()
	defer h.configMu.Unlock()

	// Limit request body to 64KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	var config notifications.AppriseConfig
	if err := json.Unmarshal(body, &config); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := rejectMaskedApprise(config); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var presenceCheck struct {
		MinimumSeverity *string `json:"minimumSeverity"`
	}
	_ = json.Unmarshal(body, &presenceCheck)
	monitor := h.requireConfiguredMonitor(w, r)
	if monitor == nil {
		return
	}
	manager := monitor.GetNotificationManager()
	existingConfig := manager.GetAppriseConfig()
	if h.refuseAppriseCLI(w, r, config, manager) {
		return
	}

	// An empty API key means "keep the saved key": responses never include the
	// stored value, so the settings form cannot round-trip it.
	keepAPIKey, err := allowPreservingSavedAppriseDestination(config, existingConfig)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if keepAPIKey {
		config.APIKey = existingConfig.APIKey
	}
	if presenceCheck.MinimumSeverity == nil {
		config.MinimumSeverity = existingConfig.MinimumSeverity
	}

	diagnosticConfig := notifications.NormalizeAppriseConfig(config)
	log.Info().
		Bool("enabled", diagnosticConfig.Enabled).
		Str("mode", string(diagnosticConfig.Mode)).
		Int("targetCount", len(diagnosticConfig.Targets)).
		Bool("hasServerURL", diagnosticConfig.ServerURL != "").
		Bool("hasConfigKey", diagnosticConfig.ConfigKey != "").
		Bool("hasApiKey", diagnosticConfig.APIKey != "").
		Bool("skipTlsVerify", diagnosticConfig.SkipTLSVerify).
		Int("timeoutSeconds", diagnosticConfig.TimeoutSeconds).
		Msg("Parsed Apprise configuration update")

	if err := monitor.GetConfigPersistence().SaveAppriseConfig(config); err != nil {
		log.Error().Err(err).Msg("Failed to save Apprise configuration")
		http.Error(w, "failed to save Apprise configuration", http.StatusInternalServerError)
		return
	}
	if err := manager.SetAppriseConfig(config); err != nil {
		if rollbackErr := monitor.GetConfigPersistence().SaveAppriseConfig(existingConfig); rollbackErr != nil {
			log.Error().Err(rollbackErr).Msg("Failed to roll back Apprise configuration")
		}
		http.Error(w, "failed to publish Apprise configuration", http.StatusInternalServerError)
		return
	}

	normalized := manager.GetAppriseConfig()

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(redactAppriseConfig(normalized)); err != nil {
		log.Error().Err(err).Msg("Failed to encode Apprise configuration response")
	}
}

// GetWebhooks returns all webhook configurations with secrets masked
func (h *NotificationHandlers) GetWebhooks(w http.ResponseWriter, r *http.Request) {
	monitor := h.requireConfiguredMonitor(w, r)
	if monitor == nil {
		return
	}
	webhooks := monitor.GetNotificationManager().GetWebhooks()

	maskedWebhooks := make([]map[string]interface{}, len(webhooks))
	for i, webhook := range webhooks {
		maskedWebhooks[i] = maskWebhookForReader(r, maskedWebhookResponse(webhook))
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(maskedWebhooks)
}

// maskedWebhookSecret stands in for every stored header, custom field and
// signing secret value the webhook API returns. A request that sends it back
// for a saved webhook means "keep the saved value"; see
// restoreMaskedWebhookSecrets.
const maskedWebhookSecret = "***REDACTED***"

// maskedWebhookResponse is the single response shape for webhook list, create
// and update: header and custom field values and the signing secret are
// masked, so no response returns a stored secret.
func maskedWebhookResponse(webhook notifications.WebhookConfig) map[string]interface{} {
	whMap := map[string]interface{}{
		"id":      webhook.ID,
		"name":    webhook.Name,
		"url":     webhook.URL,
		"method":  webhook.Method,
		"enabled": webhook.Enabled,
		"service": webhook.Service,
	}

	// Mask headers - only show keys, not values
	if len(webhook.Headers) > 0 {
		maskedHeaders := make(map[string]string)
		for key := range webhook.Headers {
			maskedHeaders[key] = maskedWebhookSecret
		}
		whMap["headers"] = maskedHeaders
	}

	// Mask custom fields - only show keys, not values
	if len(webhook.CustomFields) > 0 {
		maskedFields := make(map[string]string)
		for key := range webhook.CustomFields {
			maskedFields[key] = maskedWebhookSecret
		}
		whMap["customFields"] = maskedFields
	}

	// Include template if present
	if webhook.Template != "" {
		whMap["template"] = webhook.Template
	}

	// Include the configured mention so the UI can render it after reload (#1118)
	if webhook.Mention != "" {
		whMap["mention"] = webhook.Mention
	}

	if len(webhook.TagFilter) > 0 {
		whMap["tagFilter"] = append([]string(nil), webhook.TagFilter...)
		whMap["tagFilterMode"] = webhook.TagMode
	}
	whMap["minimumSeverity"] = webhook.MinimumSeverity

	// Signal that a signing secret is configured without revealing it
	if webhook.SigningSecret != "" {
		whMap["signingSecret"] = maskedWebhookSecret
	}

	return whMap
}

// restoreMaskedWebhookSecrets is the shared Create/Update/Test policy. A mask
// means keep this saved value, not discard the field or store the placeholder.
// Reject missing/ambiguous saved identities before persistence or any test send.
func restoreMaskedWebhookSecrets(incoming, saved notifications.WebhookConfig) (notifications.WebhookConfig, error) {
	err := rejectMaskedWebhook(incoming)
	if err != nil {
		return notifications.WebhookConfig{}, err
	}
	keepsSavedValue := hasMaskedWebhookValue(incoming.Headers) || hasMaskedWebhookValue(incoming.CustomFields)
	incoming.Headers, err = restoreStrictMaskedWebhookValues(incoming.Headers, saved.Headers, true)
	if err != nil {
		return notifications.WebhookConfig{}, err
	}
	incoming.CustomFields, err = restoreStrictMaskedWebhookValues(incoming.CustomFields, saved.CustomFields, false)
	if err != nil {
		return notifications.WebhookConfig{}, err
	}
	// Headers and custom fields are sent to the webhook address; the signing
	// secret only signs the payload and never leaves.
	if keepsSavedValue && !notifications.WebhookURLKeepsOrigin(saved.URL, incoming.URL) {
		return notifications.WebhookConfig{}, errors.New(webhookAddressChangeNeedsValuesMessage)
	}
	if incoming.SigningSecret == maskedWebhookSecret {
		if saved.SigningSecret == "" || saved.SigningSecret == maskedWebhookSecret {
			return notifications.WebhookConfig{}, fmt.Errorf("no saved value for masked signing secret")
		}
		incoming.SigningSecret = saved.SigningSecret
	}
	return notifications.NormalizeWebhookConfig(incoming), nil
}

func hasMaskedWebhookValue(values map[string]string) bool {
	for _, value := range values {
		if value == maskedWebhookSecret {
			return true
		}
	}
	return false
}

// CreateWebhook creates a new webhook
func (h *NotificationHandlers) CreateWebhook(w http.ResponseWriter, r *http.Request) {
	h.configMu.Lock()
	defer h.configMu.Unlock()

	// Limit request body to 64KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)

	// Read the raw body to preserve all fields
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	var webhook notifications.WebhookConfig
	if err := json.Unmarshal(bodyBytes, &webhook); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	webhook, err = restoreMaskedWebhookSecrets(webhook, notifications.WebhookConfig{})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	monitor := h.requireConfiguredMonitor(w, r)
	if monitor == nil {
		return
	}
	manager := monitor.GetNotificationManager()

	// Validate webhook URL
	if err := manager.ValidateWebhookURL(webhook.URL); err != nil {
		http.Error(w, fmt.Sprintf("Invalid webhook URL: %v", err), http.StatusBadRequest)
		return
	}

	// Generate ID if not provided
	webhook.ID = strings.TrimSpace(webhook.ID)
	if webhook.ID == "" {
		webhook.ID = utils.GenerateID("webhook")
	}

	// Persist the complete candidate inventory before exposing the destination
	// to live alert delivery.
	webhooks := append(manager.GetWebhooks(), webhook)
	if err := notifications.ValidateWebhookInventory(webhooks); err != nil {
		http.Error(w, "duplicate webhook identity", http.StatusConflict)
		return
	}
	if err := monitor.GetConfigPersistence().SaveWebhooks(webhooks); err != nil {
		log.Error().Err(err).Msg("Failed to save webhooks")
		http.Error(w, "failed to save webhook configuration", http.StatusInternalServerError)
		return
	}
	manager.AddWebhook(webhook)

	if err := utils.WriteJSONResponse(w, maskedWebhookResponse(webhook)); err != nil {
		log.Error().Err(err).Msg("Failed to write webhook creation response")
	}
}

// restoreStrictMaskedWebhookValues resolves only submitted placeholders. The editor
// sends a replacement map: explicit edits and omitted keys must not be undone
// just because another value is still masked. Header names are case-insensitive;
// custom-field names are not. Never store a placeholder without a saved value.
func restoreStrictMaskedWebhookValues(incoming, existing map[string]string, headers bool) (map[string]string, error) {
	if incoming == nil {
		return nil, nil
	}
	// Build the full HTTP identity index, even if an exact spelling exists:
	// a legacy case-varied alias must not override or conceal a conflicting value.
	savedHeaders := make(map[string]string)
	ambiguousHeaders := make(map[string]bool)
	if headers {
		for key, value := range existing {
			identity := strings.ToLower(key)
			if previous, found := savedHeaders[identity]; found && previous != value {
				ambiguousHeaders[identity] = true
			}
			savedHeaders[identity] = value
		}
	}
	resolved := make(map[string]string, len(incoming))
	incomingHeaders := make(map[string]string)
	for key, value := range incoming {
		identity := strings.ToLower(key)
		if value == maskedWebhookSecret {
			stored, found := existing[key]
			if headers {
				if ambiguousHeaders[identity] {
					return nil, fmt.Errorf("ambiguous saved value for masked header %q", key)
				}
				stored, found = savedHeaders[identity]
			}
			if !found || stored == maskedWebhookSecret {
				return nil, fmt.Errorf("no saved value for masked field %q", key)
			}
			value = stored
		}
		if headers {
			if previous, found := incomingHeaders[identity]; found && previous != value {
				return nil, fmt.Errorf("ambiguous submitted values for header %q", key)
			}
			incomingHeaders[identity] = value
		}
		resolved[key] = value
	}
	return resolved, nil
}

// UpdateWebhook updates an existing webhook.
func (h *NotificationHandlers) UpdateWebhook(w http.ResponseWriter, r *http.Request) {
	h.configMu.Lock()
	defer h.configMu.Unlock()

	// Extract webhook ID from URL path
	// Path is like /api/notifications/webhooks/{id} after routing
	path := strings.TrimPrefix(r.URL.Path, "/api/notifications/webhooks/")
	webhookID := path

	if webhookID == "" {
		http.Error(w, "Invalid URL - missing webhook ID", http.StatusBadRequest)
		return
	}

	// Limit request body to 64KB to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)

	// Read the raw body to preserve all fields
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	var webhook notifications.WebhookConfig
	if err := json.Unmarshal(bodyBytes, &webhook); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var routingPresence struct {
		TagFilter       *[]string `json:"tagFilter"`
		TagMode         *string   `json:"tagFilterMode"`
		MinimumSeverity *string   `json:"minimumSeverity"`
	}
	_ = json.Unmarshal(bodyBytes, &routingPresence)

	monitor := h.requireConfiguredMonitor(w, r)
	if monitor == nil {
		return
	}
	manager := monitor.GetNotificationManager()

	// Restore each masked value returned by GetWebhooks, not its entire map.
	existingWebhooks := manager.GetWebhooks()
	found := false
	for _, existing := range existingWebhooks {
		if existing.ID == webhookID {
			found = true
			if routingPresence.TagFilter == nil {
				webhook.TagFilter = existing.TagFilter
			}
			if routingPresence.TagMode == nil {
				webhook.TagMode = existing.TagMode
			}
			if routingPresence.MinimumSeverity == nil {
				webhook.MinimumSeverity = existing.MinimumSeverity
			}
			webhook, err = restoreMaskedWebhookSecrets(webhook, existing)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			break
		}
	}
	if !found {
		http.Error(w, fmt.Sprintf("webhook not found: %s", webhookID), http.StatusNotFound)
		return
	}

	// Validate webhook URL
	if err := manager.ValidateWebhookURL(webhook.URL); err != nil {
		http.Error(w, fmt.Sprintf("Invalid webhook URL: %v", err), http.StatusBadRequest)
		return
	}

	webhook.ID = webhookID
	candidateWebhooks := make([]notifications.WebhookConfig, len(existingWebhooks))
	copy(candidateWebhooks, existingWebhooks)
	for i := range candidateWebhooks {
		if candidateWebhooks[i].ID == webhookID {
			candidateWebhooks[i] = webhook
			break
		}
	}
	if err := monitor.GetConfigPersistence().SaveWebhooks(candidateWebhooks); err != nil {
		log.Error().Err(err).Msg("Failed to save webhooks")
		http.Error(w, "failed to save webhook configuration", http.StatusInternalServerError)
		return
	}
	if err := manager.UpdateWebhook(webhookID, webhook); err != nil {
		// The handler serializes destination writes, so this indicates an
		// out-of-band mutation. Restore the prior durable inventory rather than
		// leave restart-time state ahead of the live manager.
		if rollbackErr := monitor.GetConfigPersistence().SaveWebhooks(existingWebhooks); rollbackErr != nil {
			log.Error().Err(rollbackErr).Msg("Failed to roll back webhook configuration")
		}
		http.Error(w, "failed to publish webhook configuration", http.StatusInternalServerError)
		return
	}

	if err := utils.WriteJSONResponse(w, maskedWebhookResponse(webhook)); err != nil {
		log.Error().Err(err).Str("webhookID", webhookID).Msg("Failed to write webhook update response")
	}
}

// DeleteWebhook deletes a webhook
func (h *NotificationHandlers) DeleteWebhook(w http.ResponseWriter, r *http.Request) {
	h.configMu.Lock()
	defer h.configMu.Unlock()

	// Extract webhook ID from URL path
	// Path is like /api/notifications/webhooks/{id} after routing
	path := strings.TrimPrefix(r.URL.Path, "/api/notifications/webhooks/")
	webhookID := path

	if webhookID == "" {
		http.Error(w, "Invalid URL - missing webhook ID", http.StatusBadRequest)
		return
	}

	monitor := h.requireConfiguredMonitor(w, r)
	if monitor == nil {
		return
	}
	manager := monitor.GetNotificationManager()
	existingWebhooks := manager.GetWebhooks()
	candidateWebhooks := make([]notifications.WebhookConfig, 0, len(existingWebhooks))
	found := false
	for _, webhook := range existingWebhooks {
		if webhook.ID == webhookID {
			found = true
			continue
		}
		candidateWebhooks = append(candidateWebhooks, webhook)
	}
	if !found {
		http.Error(w, fmt.Sprintf("webhook not found: %s", webhookID), http.StatusNotFound)
		return
	}

	if err := monitor.GetConfigPersistence().SaveWebhooks(candidateWebhooks); err != nil {
		log.Error().Err(err).Msg("Failed to save webhooks")
		http.Error(w, "failed to save webhook configuration", http.StatusInternalServerError)
		return
	}
	if err := manager.DeleteWebhook(webhookID); err != nil {
		if rollbackErr := monitor.GetConfigPersistence().SaveWebhooks(existingWebhooks); rollbackErr != nil {
			log.Error().Err(rollbackErr).Msg("Failed to roll back webhook configuration")
		}
		http.Error(w, "failed to publish webhook configuration", http.StatusInternalServerError)
		return
	}

	// The destination editor accepts a mutation only after success is explicit.
	// Keep status for existing clients; acknowledge only after durable/live removal.
	if err := utils.WriteJSONResponse(w, map[string]interface{}{"success": true, "status": "success"}); err != nil {
		log.Error().Err(err).Str("webhookID", webhookID).Msg("Failed to write webhook deletion response")
	}
}

// classifyNotificationError maps raw Go errors to user-friendly summaries.
// Returns a user-facing message and the original error string as detail.
func classifyNotificationError(err error) (summary, detail string) {
	raw := err.Error()
	detail = raw
	lower := strings.ToLower(raw)

	switch {
	case strings.Contains(lower, "connection refused"):
		summary = "Could not connect to the server: check host, port, and firewall settings"
	case strings.Contains(lower, "no such host"):
		summary = "Server hostname not found: check the server address"
	case strings.Contains(lower, "i/o timeout") || strings.Contains(lower, "deadline exceeded"):
		summary = "Connection timed out: the server may be unreachable or the port may be blocked"
	case strings.Contains(lower, "x509:") || strings.Contains(lower, "certificate") || strings.Contains(lower, "server gave http response to https client"):
		summary = "TLS certificate error: check the server certificate and TLS settings"
	case strings.Contains(lower, "535") || strings.Contains(lower, "authentication"):
		summary = "Authentication failed: check username and password"
	case strings.Contains(lower, "executable file not found"):
		summary = "Required program not found: ensure it is installed on the server"
	case strings.Contains(lower, "permission denied"):
		summary = "Permission denied: the server process lacks access to the required resource"
	case strings.Contains(lower, "eof"):
		summary = "The server closed the connection unexpectedly: check if TLS/StartTLS settings are correct"
	default:
		summary = raw
		detail = ""
	}
	return summary, detail
}

// writeTestNotificationError writes a JSON error response for test notification failures.
func writeTestNotificationError(w http.ResponseWriter, err error, statusCode int) {
	summary, detail := classifyNotificationError(err)
	resp := map[string]string{
		"error":        summary,
		"failureClass": string(notifications.ClassifyNotificationFailureError(err)),
	}
	if detail != "" {
		resp["detail"] = detail
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(resp)
}

// TestNotification sends a test notification
func (h *NotificationHandlers) TestNotification(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, notificationTestRequestBodyLimit)

	// Read body for debugging
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// NEVER log the body as it contains passwords
	log.Info().
		Msg("Test notification request received")

	var req struct {
		Method    string          `json:"method"`              // "email", "webhook", or "apprise"
		Type      string          `json:"type"`                // Alternative field name used by frontend
		Config    json.RawMessage `json:"config,omitempty"`    // Optional config for testing (email or apprise)
		WebhookID string          `json:"webhookId,omitempty"` // For webhook testing
	}

	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Support both "method" and "type" field names
	if req.Method == "" && req.Type != "" {
		req.Method = req.Type
	}

	// Get actual node info from ReadState (unified resources registry)
	var nodeInfo *notifications.TestNodeInfo

	if rs := h.getReadState(r.Context()); rs != nil {
		if nodes := rs.Nodes(); len(nodes) > 0 {
			nodeInfo = &notifications.TestNodeInfo{
				NodeName:    nodes[0].Name(),
				InstanceURL: nodes[0].Instance(),
			}
		}
	}

	monitor := h.requireConfiguredMonitor(w, r)
	if monitor == nil {
		return
	}

	// Handle webhook testing
	if req.Method == "webhook" && req.WebhookID != "" {
		log.Info().
			Str("webhookId", req.WebhookID).
			Msg("Testing specific webhook")

		// Get the webhook by ID and test it
		webhooks := monitor.GetNotificationManager().GetWebhooks()
		var foundWebhook *notifications.WebhookConfig
		for _, wh := range webhooks {
			if wh.ID == req.WebhookID {
				foundWebhook = &wh
				break
			}
		}

		if foundWebhook == nil {
			http.Error(w, "Webhook not found", http.StatusNotFound)
			return
		}

		// Send test webhook
		if err := monitor.GetNotificationManager().SendTestWebhook(*foundWebhook); err != nil {
			writeTestNotificationError(w, err, http.StatusBadRequest)
			return
		}
	} else if req.Method == "email" && len(req.Config) > 0 {
		var emailConfig notifications.EmailConfig
		if err := json.Unmarshal(req.Config, &emailConfig); err != nil {
			http.Error(w, fmt.Sprintf("Invalid email config: %v", err), http.StatusBadRequest)
			return
		}
		if refuseTenantSMTPServer(w, r, emailConfig) {
			return
		}
		emailConfig.OutboundPolicy = securityutil.ConnectionOutboundPolicyForContext(r.Context())

		// If password is empty, use the saved password only for the same destination
		if emailConfig.Password == "" {
			savedConfig := monitor.GetNotificationManager().GetEmailConfig()
			keepPassword, err := allowPreservingSavedSMTPDestination(emailConfig, savedConfig)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if keepPassword {
				emailConfig.Password = savedConfig.Password
			}
		}

		log.Info().
			Bool("enabled", emailConfig.Enabled).
			Str("smtp", emailConfig.SMTPHost).
			Str("from", emailConfig.From).
			Int("toCount", len(emailConfig.To)).
			Strs("to", emailConfig.To).
			Bool("hasPassword", emailConfig.Password != "").
			Msg("Testing email with provided config")

		if err := monitor.GetNotificationManager().SendTestNotificationWithConfig(req.Method, &emailConfig, nodeInfo); err != nil {
			writeTestNotificationError(w, err, http.StatusBadRequest)
			return
		}
	} else if req.Method == "apprise" && len(req.Config) > 0 {
		var appriseConfig notifications.AppriseConfig
		if err := json.Unmarshal(req.Config, &appriseConfig); err != nil {
			http.Error(w, fmt.Sprintf("Invalid Apprise config: %v", err), http.StatusBadRequest)
			return
		}
		if err := rejectMaskedApprise(appriseConfig); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if h.refuseAppriseCLI(w, r, appriseConfig, monitor.GetNotificationManager()) {
			return
		}

		// If the API key is empty, use the saved key only for the same destination
		if appriseConfig.APIKey == "" {
			savedConfig := monitor.GetNotificationManager().GetAppriseConfig()
			keepAPIKey, err := allowPreservingSavedAppriseDestination(appriseConfig, savedConfig)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if keepAPIKey {
				appriseConfig.APIKey = savedConfig.APIKey
			}
		}

		if err := monitor.GetNotificationManager().SendTestAppriseWithConfig(appriseConfig); err != nil {
			writeTestNotificationError(w, err, http.StatusBadRequest)
			return
		}
	} else {
		// Use saved config
		if err := monitor.GetNotificationManager().SendTestNotification(req.Method); err != nil {
			writeTestNotificationError(w, err, http.StatusBadRequest)
			return
		}
	}

	// A test send bypasses the activation gate real alerts honor, so a bare
	// success here is exactly how installs end up believing delivery works
	// while every real alert is suppressed. Say so in the result itself.
	response := map[string]interface{}{
		"status":  "success",
		"message": "Test notification sent",
	}
	if !monitor.GetNotificationManager().IsEnabled() {
		response["deliveryPaused"] = true
		response["message"] = "Test notification sent, but alert delivery is paused: real alerts are not being sent"
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// GetWebhookTemplates returns available webhook templates
func (h *NotificationHandlers) GetWebhookTemplates(w http.ResponseWriter, r *http.Request) {
	templates := notifications.GetWebhookTemplates()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(templates)
}

// GetWebhookHistory returns recent webhook delivery history with URLs redacted
func (h *NotificationHandlers) GetWebhookHistory(w http.ResponseWriter, r *http.Request) {
	monitor := h.requireMonitor(w, r)
	if monitor == nil {
		return
	}
	history := monitor.GetNotificationManager().GetWebhookHistory()

	// Redact secrets from URLs in history
	for i := range history {
		history[i].WebhookURL = redactSecretsFromURL(history[i].WebhookURL)
		if apihttp.TokenOnlyReadsSettings(r) {
			history[i].WebhookURL = maskDestination(history[i].WebhookURL, true)
		}
		// Note: ResponseBody is not stored in WebhookDelivery struct
		// Error messages are already limited in length
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(history)
}

// redactSecretsFromURL is retained as the API package boundary for delivery
// history while the canonical redaction policy lives with webhook execution.
func redactSecretsFromURL(urlStr string) string {
	return notifications.RedactWebhookURLSecrets(urlStr)
}

// GetEmailProviders returns available email providers
func (h *NotificationHandlers) GetEmailProviders(w http.ResponseWriter, r *http.Request) {
	providers := notifications.GetEmailProviders()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(providers)
}

// TestWebhook tests a webhook configuration
func (h *NotificationHandlers) TestWebhook(w http.ResponseWriter, r *http.Request) {
	// First try to decode as basic webhook config
	var basicWebhook notifications.WebhookConfig

	r.Body = http.MaxBytesReader(w, r.Body, webhookTestRequestBodyLimit)
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := json.Unmarshal(bodyBytes, &basicWebhook); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Testing an edit of a saved webhook sends the form, whose untouched
	// secrets are the masked values from GetWebhooks. Test with the saved
	// values, as the saved webhook would send; this route requires the same
	// settings:write scope as UpdateWebhook, which keeps them the same way.
	monitor := h.requireConfiguredMonitor(w, r)
	if monitor == nil {
		return
	}
	saved := notifications.WebhookConfig{}
	if basicWebhook.ID != "" {
		for _, candidate := range monitor.GetNotificationManager().GetWebhooks() {
			if candidate.ID == basicWebhook.ID {
				saved = candidate
				break
			}
		}
	}
	basicWebhook, err = restoreMaskedWebhookSecrets(basicWebhook, saved)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Try to extract service from body if present
	var serviceCheck struct {
		Service string `json:"service"`
	}
	if err := json.Unmarshal(bodyBytes, &serviceCheck); err == nil && serviceCheck.Service != "" {
		basicWebhook.Service = serviceCheck.Service
	}

	webhook := notifications.BuildEnhancedWebhookTestConfig(basicWebhook, serviceCheck.Service)

	log.Info().
		Str("service", webhook.Service).
		Str("url", notifications.RedactWebhookURLForLogs(webhook.URL)).
		Str("name", webhook.Name).
		Msg("Testing webhook")

	// Test the webhook
	status, response, err := monitor.GetNotificationManager().TestEnhancedWebhook(webhook)

	result := map[string]interface{}{
		"status":   status,
		"response": response,
	}

	if err != nil {
		summary, detail := classifyNotificationError(err)
		failureClass := notifications.ClassifyNotificationFailureError(err)
		if failureClass == notifications.NotificationFailureUnknown && status != 0 && (status < 200 || status >= 300) {
			failureClass = notifications.ClassFromHTTPStatus(status)
		}
		result["error"] = summary
		result["failureClass"] = string(failureClass)
		if detail != "" {
			result["detail"] = detail
		}
		w.WriteHeader(http.StatusBadRequest)
	} else if status < 200 || status >= 300 {
		// HTTP error from webhook endpoint
		result["error"] = fmt.Sprintf("Webhook returned HTTP %d: %s", status, response)
		result["failureClass"] = string(notifications.ClassFromHTTPStatus(status))
		result["success"] = false
		w.WriteHeader(http.StatusBadRequest)
	} else {
		result["success"] = true
		// Same honesty as TestNotification: a webhook test bypasses the
		// activation gate, so its success must not imply live alerts flow.
		if !monitor.GetNotificationManager().IsEnabled() {
			result["deliveryPaused"] = true
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

// GetNotificationHealth returns health status of notification system
func (h *NotificationHandlers) GetNotificationHealth(w http.ResponseWriter, r *http.Request) {
	monitor := h.requireMonitor(w, r)
	if monitor == nil {
		return
	}
	manager := monitor.GetNotificationManager()

	failureClasses := notifications.NotificationFailureClassCounts{}.AsMap()
	failureClassesAvailable := false
	if deliveryStats, statsErr := manager.GetTelemetryStats(
		time.Now().Add(-completedQueueRetentionDays * 24 * time.Hour),
	); statsErr != nil {
		log.Warn().Err(statsErr).Msg("Failed to get notification failure classes for health check")
	} else {
		failureClasses = deliveryStats.FailureClasses.AsMap()
		failureClassesAvailable = true
	}

	queueStats := make(map[string]interface{})
	stats, err := manager.GetQueueStats()
	if err != nil {
		log.Warn().Err(err).Msg("Failed to get queue stats for health check")
		queueStats = map[string]interface{}{
			"healthy":                         false,
			"status":                          "unavailable",
			"attention_required":              0,
			"reason_codes":                    []string{"queue_stats_unavailable"},
			"completed_retention_days":        completedQueueRetentionDays,
			"dead_letter_retention_days":      deadLetterQueueRetentionDays,
			"counts_are_retention_bounded":    true,
			"retry_attempts_affect_health":    true,
			"terminal_failures_affect_health": true,
			"failure_classes_7d":              failureClasses,
			"failure_classes_available":       failureClassesAvailable,
			"failure_class_window_days":       completedQueueRetentionDays,
		}
	} else {
		healthy, attentionRequired, reasonCodes := classifyNotificationQueueHealth(stats)
		status := notifications.ClassifyQueueHealth(stats).Status
		queueStats = map[string]interface{}{
			"pending":                         stats["pending"],
			"sending":                         stats["sending"],
			"sent":                            stats["sent"],
			"failed":                          stats["failed"],
			"dlq":                             stats["dlq"],
			"retrying":                        stats["retrying"],
			"settlement_pending":              stats["settlement_pending"],
			"occurrence_pending":              stats["occurrence_pending"],
			"healthy":                         healthy,
			"status":                          status,
			"attention_required":              attentionRequired,
			"reason_codes":                    reasonCodes,
			"completed_retention_days":        completedQueueRetentionDays,
			"dead_letter_retention_days":      deadLetterQueueRetentionDays,
			"counts_are_retention_bounded":    true,
			"retry_attempts_affect_health":    true,
			"terminal_failures_affect_health": true,
			"failure_classes_7d":              failureClasses,
			"failure_classes_available":       failureClassesAvailable,
			"failure_class_window_days":       completedQueueRetentionDays,
		}
	}

	configurationUnavailable := manager.ConfigurationError() != nil
	if configurationUnavailable {
		queueStats["reason_codes"] = []string{notifications.ConfigurationHoldReason(manager.ConfigurationError())}
	}
	// Unknown saved inventory is not a disabled/empty destination list.
	emailStatus := map[string]interface{}{"status": "unavailable"}
	webhookStatus := map[string]interface{}{"status": "unavailable"}
	appriseStatus := map[string]interface{}{"status": "unavailable"}
	if !configurationUnavailable {
		emailCfg := manager.GetEmailConfig()
		webhooks := manager.GetWebhooks()
		appriseCfg := notifications.NormalizeAppriseConfig(manager.GetAppriseConfig())
		emailStatus = map[string]interface{}{"enabled": emailCfg.Enabled, "configured": emailCfg.SMTPHost != ""}
		webhookStatus = map[string]interface{}{"total": len(webhooks), "enabled": countEnabledWebhooks(webhooks)}
		appriseStatus = map[string]interface{}{
			"enabled":    appriseCfg.Enabled,
			"configured": len(appriseCfg.Targets) > 0 || strings.TrimSpace(appriseCfg.ServerURL) != "",
		}
	}

	health := map[string]interface{}{
		"queue":    queueStats,
		"email":    emailStatus,
		"webhooks": webhookStatus,
		"apprise":  appriseStatus,
		"encryption": map[string]interface{}{
			"enabled": monitor.GetConfigPersistence().IsEncryptionEnabled(),
		},
		"overall_healthy": queueStats["healthy"] == true,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(health)
}

// GetDeliveryLog returns recent recorded delivery attempts, newest first.
// This is the per-attempt evidence behind the aggregate health verdict: what
// fired, which destination it went to, and what happened. Entries share the
// queue's retention windows, so the payload names the window rather than
// presenting itself as lifetime history.
func (h *NotificationHandlers) GetDeliveryLog(w http.ResponseWriter, r *http.Request) {
	monitor := h.requireMonitor(w, r)
	if monitor == nil {
		return
	}
	manager := monitor.GetNotificationManager()

	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			http.Error(w, "limit must be a positive integer", http.StatusBadRequest)
			return
		}
		limit = parsed
	}

	entries, err := manager.GetDeliveryLog(
		time.Now().Add(-deadLetterQueueRetentionDays*24*time.Hour), limit,
	)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to read notification delivery log")
		http.Error(w, "Delivery log unavailable", http.StatusServiceUnavailable)
		return
	}

	// Webhook failure text can embed the destination URL, and destination URLs
	// can embed credentials.
	redact := notifications.RedactWebhookDiagnosticSecrets
	if apihttp.TokenOnlyReadsSettings(r) {
		redact = notifications.RedactWebhookDiagnosticForReader
	}
	for i := range entries {
		if entries[i].ErrorMessage != "" {
			entries[i].ErrorMessage = redact(entries[i].ErrorMessage)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"entries":                       entries,
		"window_days":                   deadLetterQueueRetentionDays,
		"completed_retention_days":      completedQueueRetentionDays,
		"dead_letter_retention_days":    deadLetterQueueRetentionDays,
		"entries_are_retention_bounded": true,
	})
}

// classifyNotificationQueueHealth delegates to the canonical rule in
// internal/notifications so this endpoint and the monitoring loop that raises
// the notification-delivery system alert cannot drift apart.
func classifyNotificationQueueHealth(stats map[string]int) (bool, int, []string) {
	health := notifications.ClassifyQueueHealth(stats)
	return health.Healthy, health.AttentionRequired, health.ReasonCodes
}

func countEnabledWebhooks(webhooks []notifications.WebhookConfig) int {
	count := 0
	for _, wh := range webhooks {
		if wh.Enabled {
			count++
		}
	}
	return count
}

// HandleNotifications routes notification requests to appropriate handlers
func (h *NotificationHandlers) HandleNotifications(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/notifications")

	requireAnyScope := func(required string, scopes ...string) bool {
		record := internalauth.GetAPIToken(r.Context())
		if record == nil {
			return true
		}
		for _, scope := range scopes {
			if scope != "" && record.HasScope(scope) {
				return true
			}
		}
		apihttp.RespondMissingScope(w, required)
		return false
	}

	switch {
	case path == "/email" && r.Method == http.MethodGet:
		if !requireAnyScope(config.ScopeSettingsRead, config.ScopeSettingsRead, config.ScopeSettingsWrite) {
			return
		}
		h.GetEmailConfig(w, r)
	case path == "/email" && r.Method == http.MethodPut:
		if !requireAnyScope(config.ScopeSettingsWrite, config.ScopeSettingsWrite) {
			return
		}
		h.UpdateEmailConfig(w, r)
	case path == "/apprise" && r.Method == http.MethodGet:
		if !requireAnyScope(config.ScopeSettingsRead, config.ScopeSettingsRead, config.ScopeSettingsWrite) {
			return
		}
		h.GetAppriseConfig(w, r)
	case path == "/apprise" && r.Method == http.MethodPut:
		if !requireAnyScope(config.ScopeSettingsWrite, config.ScopeSettingsWrite) {
			return
		}
		h.UpdateAppriseConfig(w, r)
	case path == "/webhooks" && r.Method == http.MethodGet:
		if !requireAnyScope(config.ScopeSettingsRead, config.ScopeSettingsRead, config.ScopeSettingsWrite) {
			return
		}
		h.GetWebhooks(w, r)
	case path == "/webhooks" && r.Method == http.MethodPost:
		if !requireAnyScope(config.ScopeSettingsWrite, config.ScopeSettingsWrite) {
			return
		}
		h.CreateWebhook(w, r)
	case path == "/webhooks/test" && r.Method == http.MethodPost:
		if !requireAnyScope(config.ScopeSettingsWrite, config.ScopeSettingsWrite) {
			return
		}
		h.TestWebhook(w, r)
	case strings.HasPrefix(path, "/webhooks/") && r.Method == http.MethodPut:
		if !requireAnyScope(config.ScopeSettingsWrite, config.ScopeSettingsWrite) {
			return
		}
		h.UpdateWebhook(w, r)
	case strings.HasPrefix(path, "/webhooks/") && r.Method == http.MethodDelete:
		if !requireAnyScope(config.ScopeSettingsWrite, config.ScopeSettingsWrite) {
			return
		}
		h.DeleteWebhook(w, r)
	case path == "/webhook-templates" && r.Method == http.MethodGet:
		if !requireAnyScope(config.ScopeSettingsRead, config.ScopeSettingsRead, config.ScopeSettingsWrite) {
			return
		}
		h.GetWebhookTemplates(w, r)
	case path == "/webhook-history" && r.Method == http.MethodGet:
		if !requireAnyScope(config.ScopeSettingsRead, config.ScopeSettingsRead, config.ScopeSettingsWrite) {
			return
		}
		h.GetWebhookHistory(w, r)
	case path == "/email-providers" && r.Method == http.MethodGet:
		if !requireAnyScope(config.ScopeSettingsRead, config.ScopeSettingsRead, config.ScopeSettingsWrite) {
			return
		}
		h.GetEmailProviders(w, r)
	case path == "/test" && r.Method == http.MethodPost:
		if !requireAnyScope(config.ScopeSettingsWrite, config.ScopeSettingsWrite) {
			return
		}
		h.TestNotification(w, r)
	case path == "/health" && r.Method == http.MethodGet:
		if !requireAnyScope(config.ScopeSettingsRead, config.ScopeSettingsRead, config.ScopeSettingsWrite) {
			return
		}
		h.GetNotificationHealth(w, r)
	case path == "/delivery-log" && r.Method == http.MethodGet:
		if !requireAnyScope(config.ScopeSettingsRead, config.ScopeSettingsRead, config.ScopeSettingsWrite) {
			return
		}
		h.GetDeliveryLog(w, r)
	case path == "/rehearsals" || strings.HasPrefix(path, "/rehearsals/"):
		if r.Method == http.MethodGet {
			if !requireAnyScope(config.ScopeSettingsRead, config.ScopeSettingsRead, config.ScopeSettingsWrite) {
				return
			}
		} else if !requireAnyScope(config.ScopeSettingsWrite, config.ScopeSettingsWrite) {
			return
		}
		h.handleDeliveryRehearsals(w, r, strings.TrimPrefix(path, "/rehearsals"))
	default:
		http.Error(w, "Not found", http.StatusNotFound)
	}
}

// Rehearsals use only this organization's saved destinations. They cannot
// accept ad-hoc URLs/credentials or borrow the default organization's runtime.
func (h *NotificationHandlers) handleDeliveryRehearsals(w http.ResponseWriter, r *http.Request, path string) {
	monitor := h.requireMonitor(w, r)
	if monitor == nil {
		return
	}
	manager, ok := monitor.GetNotificationManager().(interface {
		StartDeliveryRehearsal(notifications.RehearsalRequest) (*notifications.DeliveryRehearsal, error)
		ListDeliveryRehearsals() ([]notifications.DeliveryRehearsal, error)
		GetDeliveryRehearsal(string) (*notifications.DeliveryRehearsal, error)
		RecoverDeliveryRehearsal(string) (*notifications.DeliveryRehearsal, error)
	})
	if !ok {
		http.Error(w, "Delivery rehearsal is unavailable", http.StatusServiceUnavailable)
		return
	}
	var result interface{}
	var err error
	switch {
	case path == "" && r.Method == http.MethodGet:
		result, err = manager.ListDeliveryRehearsals()
	case path == "" && r.Method == http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var request notifications.RehearsalRequest
		if decodeErr := decoder.Decode(&request); decodeErr != nil {
			http.Error(w, "Use a rehearsal ID, level and at most 32 short tags", http.StatusBadRequest)
			return
		}
		var trailing interface{}
		if decoder.Decode(&trailing) != io.EOF {
			http.Error(w, "A single rehearsal request is required", http.StatusBadRequest)
			return
		}
		// Validate input before admitting any queue work. Error messages from
		// storage and transports are never copied into the HTTP boundary.
		if len(request.ID) != 36 || (request.Level != "info" && request.Level != "warning" && request.Level != "critical") || len(request.Tags) > 32 {
			http.Error(w, "Choose a valid rehearsal ID, level and tags", http.StatusBadRequest)
			return
		}
		for _, tag := range request.Tags {
			if len(tag) > 64 {
				http.Error(w, "Each tag must be at most 64 bytes", http.StatusBadRequest)
				return
			}
		}
		result, err = manager.StartDeliveryRehearsal(request)
	case strings.HasPrefix(path, "/") && r.Method == http.MethodGet && !strings.Contains(path[1:], "/"):
		result, err = manager.GetDeliveryRehearsal(path[1:])
	case strings.HasSuffix(path, "/recover") && r.Method == http.MethodPost && strings.Count(path, "/") == 2:
		result, err = manager.RecoverDeliveryRehearsal(strings.TrimSuffix(strings.TrimPrefix(path, "/"), "/recover"))
	default:
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	if err != nil {
		if errors.Is(err, notifications.ErrInvalidRehearsalRequest) {
			http.Error(w, "Choose a valid rehearsal ID, level and tags. A recorded ID cannot be reused with different inputs.", http.StatusBadRequest)
		} else if errors.Is(err, notifications.ErrRehearsalNotFound) {
			http.Error(w, "Delivery rehearsal not found", http.StatusNotFound)
		} else if errors.Is(err, notifications.ErrRehearsalConflict) {
			http.Error(w, err.Error(), http.StatusConflict)
		} else {
			http.Error(w, "Delivery rehearsal evidence is unavailable. Refresh to reconcile the recorded request before trying again.", http.StatusServiceUnavailable)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}
