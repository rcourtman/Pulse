package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	unifiedresources "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/audit"
	pkgsecurityutil "github.com/rcourtman/pulse-go-rewrite/pkg/securityutil"
	"github.com/rs/zerolog/log"
)

// validAuditEventID matches canonical action IDs plus UUID-style audit IDs.
var validAuditEventID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

var resolveWebhookIPs = net.DefaultResolver.LookupIPAddr

const maxUnifiedAuditLimit = 1000
const defaultAuditEventListLimit = 100
const maxAuditEventListLimit = 1000
const auditStoreBusyRetryAfterSeconds = 2

// AuditHandlers provides HTTP handlers for audit log endpoints.
type AuditHandlers struct {
	resourceStoreProvider func(orgID string) (unifiedresources.ResourceStore, error)
}

// NewAuditHandlers creates a new AuditHandlers instance.
func NewAuditHandlers() *AuditHandlers {
	return &AuditHandlers{}
}

// SetResourceStoreProvider configures the store used for unified-resource audit history.
func (h *AuditHandlers) SetResourceStoreProvider(provider func(orgID string) (unifiedresources.ResourceStore, error)) {
	if h == nil {
		return
	}
	h.resourceStoreProvider = provider
}

func (h *AuditHandlers) getResourceStore(orgID string) (unifiedresources.ResourceStore, error) {
	if h == nil || h.resourceStoreProvider == nil {
		return nil, fmt.Errorf("resource audit store unavailable")
	}
	return h.resourceStoreProvider(orgID)
}

// HandleListAuditEvents handles GET /api/audit
func (h *AuditHandlers) HandleListAuditEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := GetOrgID(r.Context())
	logger := getLoggerForOrg(orgID)
	if !isPersistentLogger(logger) {
		log.Error().Str("org_id", orgID).Msg("audit list: persistent audit logger unavailable")
		writeAuditStoreUnavailableResponse(w)
		return
	}

	filter, validationErr := auditEventListFilterFromRequest(r)
	if validationErr != nil {
		writeErrorResponse(w, http.StatusBadRequest, validationErr.code, validationErr.message, nil)
		return
	}

	events, totalCount, err := audit.QueryPage(logger, filter)
	if err != nil {
		log.Error().Err(err).Str("org_id", orgID).Msg("audit list: query failed")
		writeAuditReadErrorResponse(w, err, "Failed to query audit events")
		return
	}
	if events == nil {
		events = make([]audit.Event, 0)
	}

	response := map[string]interface{}{
		"events":            events,
		"total":             totalCount,
		"persistentLogging": true,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

type auditQueryValidationError struct {
	code    string
	message string
}

func auditEventListFilterFromRequest(r *http.Request) (audit.QueryFilter, *auditQueryValidationError) {
	query, validationErr := auditEventQueryFromRequest(r)
	if validationErr != nil {
		return audit.QueryFilter{}, validationErr
	}
	filter := audit.QueryFilter{
		EventType: query.Get("event"),
		User:      query.Get("user"),
		Limit:     defaultAuditEventListLimit,
	}

	if query.Has("limit") {
		limit, err := strconv.Atoi(query.Get("limit"))
		if err != nil || limit <= 0 {
			return audit.QueryFilter{}, &auditQueryValidationError{
				code:    "invalid_limit",
				message: "Invalid limit; expected a positive integer",
			}
		}
		filter.Limit = min(limit, maxAuditEventListLimit)
	}
	if query.Has("offset") {
		offset, err := strconv.Atoi(query.Get("offset"))
		if err != nil || offset < 0 {
			return audit.QueryFilter{}, &auditQueryValidationError{
				code:    "invalid_offset",
				message: "Invalid offset; expected a non-negative integer",
			}
		}
		filter.Offset = offset
	}
	if err := auditTimeFilterFromQuery(query, &filter); err != nil {
		return audit.QueryFilter{}, err
	}
	if err := auditSuccessFilterFromQuery(query, &filter); err != nil {
		return audit.QueryFilter{}, err
	}

	return filter, nil
}

// URL.Query silently discards damaged pairs. An audit selection must be parsed
// completely, and singleton selectors must not depend on which value came first.
func auditEventQueryFromRequest(r *http.Request) (url.Values, *auditQueryValidationError) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, &auditQueryValidationError{
			code:    "invalid_query",
			message: "Invalid audit query encoding",
		}
	}
	for _, key := range []string{"event", "user", "startTime", "endTime", "success", "limit", "offset", "format", "verify"} {
		if len(query[key]) > 1 {
			return nil, &auditQueryValidationError{
				code:    "ambiguous_query",
				message: fmt.Sprintf("Audit query parameter %s must be supplied at most once", key),
			}
		}
	}
	return query, nil
}

// A supplied malformed or empty bound must not become an unfiltered read.
// Keep list, export and summary on the same time-window validation boundary.
func auditTimeFilterFromQuery(query url.Values, filter *audit.QueryFilter) *auditQueryValidationError {
	if query.Has("startTime") {
		start, err := time.Parse(time.RFC3339, query.Get("startTime"))
		if err != nil {
			return &auditQueryValidationError{
				code:    "invalid_start_time",
				message: "Invalid startTime; expected an RFC3339 timestamp",
			}
		}
		filter.StartTime = &start
	}
	if query.Has("endTime") {
		end, err := time.Parse(time.RFC3339, query.Get("endTime"))
		if err != nil {
			return &auditQueryValidationError{
				code:    "invalid_end_time",
				message: "Invalid endTime; expected an RFC3339 timestamp",
			}
		}
		filter.EndTime = &end
	}
	if filter.StartTime != nil && filter.EndTime != nil && !filter.StartTime.Before(*filter.EndTime) {
		return &auditQueryValidationError{
			code:    "invalid_time_range",
			message: "startTime must be before endTime",
		}
	}
	return nil
}

func auditSuccessFilterFromQuery(query url.Values, filter *audit.QueryFilter) *auditQueryValidationError {
	if query.Has("success") {
		rawSuccess := query.Get("success")
		if rawSuccess != "true" && rawSuccess != "false" {
			return &auditQueryValidationError{
				code:    "invalid_success",
				message: "Invalid success; expected a boolean",
			}
		}
		success := rawSuccess == "true"
		filter.Success = &success
	}
	return nil
}

// HandleVerifyAuditEvent handles GET /api/audit/{id}/verify
func (h *AuditHandlers) HandleVerifyAuditEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := GetOrgID(r.Context())
	logger := getLoggerForOrg(orgID)

	eventID := r.PathValue("id")
	if eventID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_id", "Missing event ID", nil)
		return
	}

	// Validate event ID format to prevent injection
	if !validAuditEventID.MatchString(eventID) || len(eventID) > 64 {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_id", "Invalid event ID format", nil)
		return
	}

	// For OSS, return not_available
	if !isPersistentLogger(logger) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"available": false,
			"message":   "Signature verification requires Pulse Pro with enterprise audit logging",
		})
		return
	}

	verifier, ok := logger.(interface {
		VerifySignature(event audit.Event) bool
	})
	if !ok {
		writeErrorResponse(w, http.StatusNotImplemented, "verify_unavailable", "Signature verification is not available", nil)
		return
	}

	events, err := logger.Query(audit.QueryFilter{
		ID:    eventID,
		Limit: 1,
	})
	if err != nil {
		log.Error().Err(err).Str("org_id", orgID).Str("audit_id", eventID).Msg("audit verify: query failed")
		writeAuditReadErrorResponse(w, err, "Failed to query audit event")
		return
	}
	if len(events) == 0 {
		writeErrorResponse(w, http.StatusNotFound, "not_found", "Audit event not found", nil)
		return
	}

	verified := verifier.VerifySignature(events[0])
	message := "Event signature verified"
	if !verified {
		message = "Event signature verification failed"
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"available": true,
		"verified":  verified,
		"message":   message,
	})
}

// HandleGetWebhooks returns the audit webhook configuration.
func (h *AuditHandlers) HandleGetWebhooks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := GetOrgID(r.Context())
	logger := getLoggerForOrg(orgID)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"urls": logger.GetWebhookURLs(),
	})
}

// HandleUpdateWebhooks updates the audit webhook configuration.
func (h *AuditHandlers) HandleUpdateWebhooks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Limit request body size to prevent memory exhaustion
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024) // 64KB max

	urls, err := decodeAuditWebhookSelection(r.Body)
	if err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", err.Error(), nil)
		return
	}

	// Validate all webhook URLs
	validatedURLs := make([]string, 0, len(urls))
	for _, rawURL := range urls {
		if err := validateWebhookURL(rawURL); err != nil {
			writeErrorResponse(w, http.StatusBadRequest, "invalid_url", fmt.Sprintf("Invalid webhook URL: %s", err.Error()), map[string]string{"url": rawURL})
			return
		}
		validatedURLs = append(validatedURLs, rawURL)
	}

	orgID := GetOrgID(r.Context())
	logger := getLoggerForOrg(orgID)
	if err := logger.UpdateWebhookURLs(validatedURLs); err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "update_failed", "Failed to update webhooks", nil)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// Decode one complete selection before validating URLs or updating destinations.
// Struct/map decoding would discard repeated members. Match the struct decoder's
// case-insensitive keys, including JSON escapes, but never choose a last value.
func decodeAuditWebhookSelection(body io.Reader) ([]string, error) {
	invalidBody := fmt.Errorf("Invalid request body")
	decoder := json.NewDecoder(body)
	opening, err := decoder.Token()
	if err != nil || opening != json.Delim('{') {
		return nil, invalidBody
	}

	var urls []string
	seenURLs := false
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, invalidBody
		}
		if name, ok := key.(string); ok && strings.EqualFold(name, "urls") {
			if seenURLs {
				return nil, fmt.Errorf("Only one urls array may be supplied")
			}
			seenURLs = true
			if err := decoder.Decode(&urls); err != nil {
				return nil, invalidBody
			}
		} else {
			// Retain forward-compatible unknown fields without letting a nested
			// urls member masquerade as a top-level destination selection.
			var ignored json.RawMessage
			if err := decoder.Decode(&ignored); err != nil {
				return nil, invalidBody
			}
		}
	}
	if closing, err := decoder.Token(); err != nil || closing != json.Delim('}') {
		return nil, invalidBody
	}
	// Do not accept another document, trailing junk, or an oversized suffix.
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, invalidBody
	}
	if urls == nil {
		return nil, fmt.Errorf("An explicit urls array is required; use [] to remove all audit webhooks")
	}
	return urls, nil
}

// validateWebhookURL validates a webhook URL for security.
// Returns an error if the URL is invalid or potentially dangerous (SSRF).
func validateWebhookURL(rawURL string) error {
	if strings.TrimSpace(rawURL) == "" {
		return fmt.Errorf("URL cannot be empty")
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL format")
	}

	// Only allow http and https schemes
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("URL scheme must be http or https")
	}

	// Ensure host is present
	if parsed.Host == "" {
		return fmt.Errorf("URL must have a host")
	}

	// Extract hostname (without port)
	hostname := parsed.Hostname()
	if hostname == "" {
		return fmt.Errorf("URL must have a hostname")
	}

	// Block localhost and loopback addresses
	if hostname == "localhost" || hostname == "127.0.0.1" || hostname == "::1" {
		return fmt.Errorf("localhost URLs are not allowed")
	}

	// Check if hostname is an IP address
	ip := net.ParseIP(hostname)
	if ip != nil {
		// Block private/internal IP ranges (SSRF protection)
		if isPrivateOrReservedIP(ip) {
			return fmt.Errorf("private or reserved IP addresses are not allowed")
		}
		return nil
	}

	// Cloud metadata service names are refused in any case or trailing-dot form.
	if pkgsecurityutil.IsCloudMetadataHostname(hostname) {
		return fmt.Errorf("internal hostnames are not allowed")
	}

	// Block common internal hostnames
	lowerHost := strings.ToLower(hostname)
	blockedPatterns := []string{
		"metadata.google",
		"169.254.169.254", // AWS/GCP metadata
		"metadata.azure",
		"internal",
		".local",
		".localhost",
	}
	for _, pattern := range blockedPatterns {
		if strings.Contains(lowerHost, pattern) {
			return fmt.Errorf("internal hostnames are not allowed")
		}
	}

	resolveCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addrs, err := resolveWebhookIPs(resolveCtx, hostname)
	if err != nil {
		return fmt.Errorf("failed to resolve hostname")
	}
	if len(addrs) == 0 {
		return fmt.Errorf("hostname did not resolve")
	}
	for _, addr := range addrs {
		if isPrivateOrReservedIP(addr.IP) {
			return fmt.Errorf("hostname resolves to private or reserved IP addresses")
		}
	}

	return nil
}

// isPrivateOrReservedIP checks if an IP is private, loopback, or reserved.
func isPrivateOrReservedIP(ip net.IP) bool {
	// Cloud metadata, credential and platform service addresses include
	// globally routable ones (168.63.129.16) and ones outside the ranges below
	// (100.100.100.200, 192.0.0.192), so check the shared floor first.
	if pkgsecurityutil.IsCloudMetadataIP(ip) {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}

	// Additional checks for reserved ranges
	// 169.254.0.0/16 - Link-local (also covers cloud metadata endpoints)
	if ip4 := ip.To4(); ip4 != nil {
		if ip4[0] == 169 && ip4[1] == 254 {
			return true
		}
		// 0.0.0.0/8
		if ip4[0] == 0 {
			return true
		}
	}

	// NAT64, 6to4, Teredo and ISATAP addresses tunnel to an embedded IPv4
	// destination that none of the checks above can see.
	for _, embedded := range pkgsecurityutil.EmbeddedIPv4Candidates(ip) {
		if isPrivateOrReservedIP(embedded) {
			return true
		}
	}

	return false
}

// isPersistentLogger checks if we're using a persistent audit logger (enterprise).
func isPersistentLogger(logger audit.Logger) bool {
	return audit.IsPersistentLogger(logger)
}

func writeAuditReadErrorResponse(w http.ResponseWriter, err error, fallbackMessage string) {
	if audit.IsStoreBusyError(err) {
		w.Header().Set("Retry-After", strconv.Itoa(auditStoreBusyRetryAfterSeconds))
		writeErrorResponse(w, http.StatusServiceUnavailable, "audit_store_busy",
			"Audit log storage is temporarily busy. Try again shortly.", nil)
		return
	}
	if audit.IsStoreUnavailableError(err) {
		writeAuditStoreUnavailableResponse(w)
		return
	}
	writeErrorResponse(w, http.StatusInternalServerError, "query_failed", fallbackMessage, nil)
}

func writeAuditStoreUnavailableResponse(w http.ResponseWriter) {
	writeErrorResponse(w, http.StatusServiceUnavailable, "audit_store_unavailable",
		"Audit log storage is unavailable. Check server logs for audit database initialization or disk errors.", nil)
}

func writeAuditExportErrorResponse(w http.ResponseWriter, err error, code, message string) {
	if errors.Is(err, audit.ErrExportTooLarge) {
		writeErrorResponse(w, http.StatusBadRequest, "export_too_large",
			fmt.Sprintf("Audit selection exceeds %d events. Narrow the time range, event type or user and try again.", audit.MaxExportEvents),
			map[string]string{"maxEvents": strconv.Itoa(audit.MaxExportEvents)})
		return
	}
	writeErrorResponse(w, http.StatusInternalServerError, code, message, nil)
}

// HandleExportAuditEvents handles GET /api/audit/export
func (h *AuditHandlers) HandleExportAuditEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := GetOrgID(r.Context())
	logger := getLoggerForOrg(orgID)

	// Check if persistent logger is available
	if !isPersistentLogger(logger) {
		writeErrorResponse(w, http.StatusNotImplemented, "export_unavailable",
			"Export requires Pulse Pro with enterprise audit logging", nil)
		return
	}

	query, validationErr := auditEventQueryFromRequest(r)
	if validationErr != nil {
		writeErrorResponse(w, http.StatusBadRequest, validationErr.code, validationErr.message, nil)
		return
	}

	// Parse format
	format := audit.ExportFormatJSON
	if query.Get("format") == "csv" {
		format = audit.ExportFormatCSV
	}

	// Parse filter
	filter := audit.QueryFilter{
		EventType: query.Get("event"),
		User:      query.Get("user"),
	}

	if validationErr := auditTimeFilterFromQuery(query, &filter); validationErr != nil {
		writeErrorResponse(w, http.StatusBadRequest, validationErr.code, validationErr.message, nil)
		return
	}
	if validationErr := auditSuccessFilterFromQuery(query, &filter); validationErr != nil {
		writeErrorResponse(w, http.StatusBadRequest, validationErr.code, validationErr.message, nil)
		return
	}

	// Parse verification flag
	includeVerification := query.Get("verify") == "true"

	persistentLogger, ok := logger.(audit.PersistentLogger)
	if !ok {
		writeErrorResponse(w, http.StatusNotImplemented, "export_unavailable",
			"Export requires persistent audit logger", nil)
		return
	}

	// Create exporter and export
	exporter := audit.NewExporter(persistentLogger)
	result, err := exporter.Export(filter, format, includeVerification)
	if err != nil {
		writeAuditExportErrorResponse(w, err, "export_failed", "Failed to export audit events")
		return
	}

	// Set response headers
	w.Header().Set("Content-Type", result.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s", result.Filename))
	w.Header().Set("X-Event-Count", strconv.Itoa(result.EventCount))
	w.Write(result.Data)
}

// HandleAuditSummary handles GET /api/audit/summary
func (h *AuditHandlers) HandleAuditSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := GetOrgID(r.Context())
	logger := getLoggerForOrg(orgID)

	// Check if persistent logger is available
	if !isPersistentLogger(logger) {
		writeErrorResponse(w, http.StatusNotImplemented, "summary_unavailable",
			"Summary requires Pulse Pro with enterprise audit logging", nil)
		return
	}

	query, validationErr := auditEventQueryFromRequest(r)
	if validationErr != nil {
		writeErrorResponse(w, http.StatusBadRequest, validationErr.code, validationErr.message, nil)
		return
	}

	// Parse filter
	filter := audit.QueryFilter{
		EventType: query.Get("event"),
		User:      query.Get("user"),
	}

	if validationErr := auditTimeFilterFromQuery(query, &filter); validationErr != nil {
		writeErrorResponse(w, http.StatusBadRequest, validationErr.code, validationErr.message, nil)
		return
	}

	// Parse verification flag
	verifySignatures := query.Get("verify") == "true"

	persistentLogger, ok := logger.(audit.PersistentLogger)
	if !ok {
		writeErrorResponse(w, http.StatusNotImplemented, "summary_unavailable",
			"Summary requires persistent audit logger", nil)
		return
	}

	// Create exporter and generate summary
	exporter := audit.NewExporter(persistentLogger)
	summary, err := exporter.GenerateSummary(filter, verifySignatures)
	if err != nil {
		writeAuditExportErrorResponse(w, err, "summary_failed", "Failed to generate audit summary")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(summary)
}

// HandleListUnifiedActionAudits handles GET /api/audit/actions.
func (h *AuditHandlers) HandleListUnifiedActionAudits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := GetOrgID(r.Context())
	store, err := h.getResourceStore(orgID)
	if err != nil {
		writeErrorResponse(w, http.StatusServiceUnavailable, "audit_unavailable", "Unified resource audit history is not available", nil)
		return
	}

	query := r.URL.Query()
	resourceID := unifiedresources.CanonicalResourceID(query.Get("resourceId"))
	since := parseAuditSince(query)
	limit := parseAuditLimit(query.Get("limit"), 100)

	audits, err := store.GetActionAudits(resourceID, since, limit)
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "query_failed", "Failed to query action audits", nil)
		return
	}
	audits = normalizeUnifiedActionAuditResponse(audits)

	response := map[string]any{
		"audits": audits,
		"count":  len(audits),
	}
	if resourceID != "" {
		response["resourceId"] = resourceID
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

func normalizeUnifiedActionAuditResponse(audits []unifiedresources.ActionAuditRecord) []unifiedresources.ActionAuditRecord {
	if len(audits) == 0 {
		return audits
	}
	normalized := make([]unifiedresources.ActionAuditRecord, 0, len(audits))
	for _, audit := range audits {
		canonical, err := unifiedresources.NormalizeActionAuditRecord(audit)
		if err != nil {
			canonical = audit
			canonical.Verification = unifiedresources.CanonicalActionVerification(audit)
			if canonical.Result != nil && canonical.Verification != nil && canonical.Result.Verification == nil {
				result := *canonical.Result
				result.Verification = canonical.Verification
				canonical.Result = &result
			}
		}
		normalized = append(normalized, canonical)
	}
	return normalized
}

// HandleListUnifiedActionLifecycleEvents handles GET /api/audit/actions/{id}/events.
func (h *AuditHandlers) HandleListUnifiedActionLifecycleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	actionID := strings.TrimSpace(r.PathValue("id"))
	if actionID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_id", "Missing action ID", nil)
		return
	}
	if !validAuditEventID.MatchString(actionID) || len(actionID) > 64 {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_id", "Invalid action ID format", nil)
		return
	}

	orgID := GetOrgID(r.Context())
	store, err := h.getResourceStore(orgID)
	if err != nil {
		writeErrorResponse(w, http.StatusServiceUnavailable, "audit_unavailable", "Unified resource audit history is not available", nil)
		return
	}

	query := r.URL.Query()
	since := parseAuditSince(query)
	limit := parseAuditLimit(query.Get("limit"), 100)

	events, err := store.GetActionLifecycleEvents(actionID, since, limit)
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "query_failed", "Failed to query action lifecycle events", nil)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"actionId": actionID,
		"events":   events,
		"count":    len(events),
	})
}

// HandleListUnifiedExportAudits handles GET /api/audit/exports.
func (h *AuditHandlers) HandleListUnifiedExportAudits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := GetOrgID(r.Context())
	store, err := h.getResourceStore(orgID)
	if err != nil {
		writeErrorResponse(w, http.StatusServiceUnavailable, "audit_unavailable", "Unified resource audit history is not available", nil)
		return
	}

	query := r.URL.Query()
	since := parseAuditSince(query)
	limit := parseAuditLimit(query.Get("limit"), 100)

	records, err := store.GetExportAudits(since, limit)
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "query_failed", "Failed to query export audits", nil)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"audits": records,
		"count":  len(records),
	})
}

func parseAuditSince(query url.Values) time.Time {
	for _, key := range []string{"since", "startTime"} {
		raw := strings.TrimSpace(query.Get(key))
		if raw == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func parseAuditLimit(raw string, defaultLimit int) int {
	limit := defaultLimit
	if trimmed := strings.TrimSpace(raw); trimmed != "" {
		if parsed, err := strconv.Atoi(trimmed); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit <= 0 {
		return defaultLimit
	}
	if limit > maxUnifiedAuditLimit {
		return maxUnifiedAuditLimit
	}
	return limit
}

func getLoggerForOrg(orgID string) audit.Logger {
	if mgr := GetTenantAuditManager(); mgr != nil {
		return mgr.GetLogger(orgID)
	}
	return audit.GetLogger()
}
