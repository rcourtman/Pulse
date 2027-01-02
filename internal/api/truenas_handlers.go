package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const trueNASConnectionsPathPrefix = "/api/truenas/connections/"

// TrueNASHandlers manages TrueNAS connection CRUD and connectivity checks.
type TrueNASHandlers struct {
	edits platformConnectionEdits

	getPersistence func(ctx context.Context) *config.ConfigPersistence
	getConfig      func(ctx context.Context) *config.Config
	getMonitor     func(ctx context.Context) *monitoring.Monitor
	getPoller      func(ctx context.Context) *monitoring.TrueNASPoller
	newClient      func(truenas.ClientConfig) (trueNASClient, error)
}

type trueNASConnectionResponse struct {
	config.TrueNASInstance
	Poll      *monitoring.TrueNASConnectionPollStatus      `json:"poll,omitempty"`
	Observed  *monitoring.TrueNASConnectionObservedSummary `json:"observed,omitempty"`
	Transport *truenas.TransportStatus                     `json:"transport,omitempty"`
}

type trueNASClient interface {
	TestConnection(ctx context.Context) error
	Close()
}

// HandleAdd stores a new TrueNAS connection.
func (h *TrueNASHandlers) HandleAdd(w http.ResponseWriter, r *http.Request) {
	if !h.featureEnabled(w) {
		return
	}
	if mock.IsMockEnabled() {
		writeErrorResponse(w, http.StatusForbidden, "mock_mode_enabled", "Cannot modify connections in mock mode", nil)
		return
	}
	release, ok := h.edits.begin(w, r)
	if !ok {
		return
	}
	defer release()

	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	defer r.Body.Close()

	instance, ok := decodeTrueNASInstanceToSave(w, r, config.NewTrueNASInstance())
	if !ok {
		return
	}

	instance.ID = strings.TrimSpace(instance.ID)
	if instance.ID == "" {
		instance.ID = config.NewTrueNASInstance().ID
	}
	normalizeTrueNASInstance(&instance)

	if err := instance.Validate(); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
		return
	}
	_, addressErr := trueNASConnectionAddress(instance)
	maskedSecret := config.IsTrueNASSensitiveMask(instance.APIKey) || config.IsTrueNASSensitiveMask(instance.Password)
	if err := validateNewPlatformConnection(instance.ID, maskedSecret, addressErr); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
		return
	}
	if refuseTenantOutboundDestination(w, r, instance.Host) {
		return
	}

	persistence := h.persistenceForRequest(w, r.Context())
	if persistence == nil {
		return
	}

	existing, err := persistence.LoadTrueNASConfig()
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "truenas_load_failed", "Failed to load TrueNAS configuration", map[string]string{"error": err.Error()})
		return
	}

	for i := range existing {
		if strings.TrimSpace(existing[i].ID) == instance.ID {
			writeErrorResponse(w, http.StatusConflict, "truenas_duplicate", "TrueNAS connection ID already exists", nil)
			return
		}
	}

	existing = append(existing, instance)
	if err := persistence.SaveTrueNASConfig(existing); err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "truenas_save_failed", "Failed to save TrueNAS configuration", map[string]string{"error": err.Error()})
		return
	}

	redacted := instance.Redacted()
	writeJSON(w, http.StatusCreated, redacted)
}

// HandleList returns all configured TrueNAS connections with sensitive fields redacted.
func (h *TrueNASHandlers) HandleList(w http.ResponseWriter, r *http.Request) {
	if !h.featureEnabled(w) {
		return
	}
	if mock.IsMockEnabled() {
		writeJSON(w, http.StatusOK, mockTrueNASConnectionResponses())
		return
	}

	persistence := h.persistenceForRequest(w, r.Context())
	if persistence == nil {
		return
	}

	instances, err := persistence.LoadTrueNASConfig()
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "truenas_load_failed", "Failed to load TrueNAS configuration", map[string]string{"error": err.Error()})
		return
	}

	orgID := resolveTenantOrgID(r)
	var summaries map[string]monitoring.TrueNASConnectionSummary
	if h != nil && h.getPoller != nil {
		if poller := h.getPoller(r.Context()); poller != nil {
			summaries = poller.ConnectionSummaries(orgID, instances)
		}
	}

	redacted := make([]trueNASConnectionResponse, 0, len(instances))
	for i := range instances {
		item := instances[i]
		item.ApplyDefaults()
		response := trueNASConnectionResponse{
			TrueNASInstance: item.Redacted(),
		}
		if summary, ok := summaries[strings.TrimSpace(item.ID)]; ok {
			response.Poll = summary.Poll
			response.Observed = summary.Observed
			response.Transport = summary.Transport
		}
		redacted = append(redacted, response)
	}

	writeJSON(w, http.StatusOK, redacted)
}

// HandleDelete removes a configured TrueNAS connection by ID.
func (h *TrueNASHandlers) HandleDelete(w http.ResponseWriter, r *http.Request) {
	if !h.featureEnabled(w) {
		return
	}
	if mock.IsMockEnabled() {
		writeErrorResponse(w, http.StatusForbidden, "mock_mode_enabled", "Cannot modify connections in mock mode", nil)
		return
	}
	release, ok := h.edits.begin(w, r)
	if !ok {
		return
	}
	defer release()

	connectionID, ok := trueNASConnectionIDFromPath(r.URL.Path)
	if !ok {
		writeErrorResponse(w, http.StatusBadRequest, "missing_connection_id", "Connection ID is required", nil)
		return
	}

	persistence := h.persistenceForRequest(w, r.Context())
	if persistence == nil {
		return
	}

	instances, err := persistence.LoadTrueNASConfig()
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "truenas_load_failed", "Failed to load TrueNAS configuration", map[string]string{"error": err.Error()})
		return
	}

	index := -1
	for i := range instances {
		if strings.TrimSpace(instances[i].ID) == connectionID {
			index = i
			break
		}
	}
	if index < 0 {
		writeErrorResponse(w, http.StatusNotFound, "truenas_not_found", "Connection not found", nil)
		return
	}

	instances = append(instances[:index], instances[index+1:]...)
	if err := persistence.SaveTrueNASConfig(instances); err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "truenas_save_failed", "Failed to save TrueNAS configuration", map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"id":      connectionID,
	})
}

// HandleUpdate replaces a configured TrueNAS connection by ID while preserving
// unchanged masked secrets from the stored record.
//
//nolint:dupl // parallel platform wiring of the shared updatePlatformConnection flow; only platform symbols differ
func (h *TrueNASHandlers) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	if !h.featureEnabled(w) {
		return
	}
	if mock.IsMockEnabled() {
		writeErrorResponse(w, http.StatusForbidden, "mock_mode_enabled", "Cannot modify connections in mock mode", nil)
		return
	}
	release, ok := h.edits.begin(w, r)
	if !ok {
		return
	}
	defer release()

	connectionID, ok := trueNASConnectionIDFromPath(r.URL.Path)
	if !ok {
		writeErrorResponse(w, http.StatusBadRequest, "missing_connection_id", "Connection ID is required", nil)
		return
	}

	persistence := h.persistenceForRequest(w, r.Context())
	if persistence == nil {
		return
	}

	instances, err := persistence.LoadTrueNASConfig()
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "truenas_load_failed", "Failed to load TrueNAS configuration", map[string]string{"error": err.Error()})
		return
	}

	updatePlatformConnection(w, r, connectionID, instances, platformConnectionUpdateSpec[config.TrueNASInstance]{
		notFoundCode: "truenas_not_found",
		saveFailCode: "truenas_save_failed",
		saveFailMsg:  "Failed to save TrueNAS configuration",
		id:           func(inst config.TrueNASInstance) string { return inst.ID },
		decode:       decodeTrueNASInstanceToSave,
		setID:        func(inst *config.TrueNASInstance, id string) { inst.ID = id },
		normalize:    normalizeTrueNASInstance,
		masked:       func(inst config.TrueNASInstance) config.TrueNASInstance { return inst.Redacted() },
		preserve:     preserveTrueNASSecrets,
		validate:     func(inst config.TrueNASInstance) error { return inst.Validate() },
		destination:  func(inst config.TrueNASInstance) string { return inst.Host },
		address:      trueNASConnectionAddress,
		redacted:     func(inst config.TrueNASInstance) any { return inst.Redacted() },
		save:         persistence.SaveTrueNASConfig,
	})
}

// HandlePreviewConnection projects the monitored-system impact of a proposed
// TrueNAS connection without persisting it.
func (h *TrueNASHandlers) HandlePreviewConnection(w http.ResponseWriter, r *http.Request) {
	if !h.featureEnabled(w) {
		return
	}

	instance, ok := decodeTrueNASInstanceRequest(w, r, config.NewTrueNASInstance())
	if !ok {
		return
	}

	normalizeTrueNASInstance(&instance)
	if err := instance.Validate(); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
		return
	}

	monitor := h.monitorForRequest(r.Context())
	usage := monitoredSystemUsage(monitor)
	if !usage.available {
		writeMonitoredSystemUsageUnavailable(w, usage.unavailableReason)
		return
	}

	candidate := trueNASMonitoredSystemCandidate(instance)
	preview := unifiedresources.PreviewMonitoredSystemCandidate(usage.readState, candidate)
	if candidate.CountsTowardMonitoredSystems() && len(preview.ProjectedSystems) == 0 {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", "TrueNAS connection did not resolve to a canonical monitored system preview", nil)
		return
	}

	writeJSON(w, http.StatusOK, monitoredSystemLedgerPreviewResponse(false, preview).NormalizeCollections())
}

// HandlePreviewSavedConnection projects the monitored-system impact of an edit
// to one saved TrueNAS connection using the same secret-preservation path as
// update and saved test flows.
func (h *TrueNASHandlers) HandlePreviewSavedConnection(w http.ResponseWriter, r *http.Request) {
	if !h.featureEnabled(w) {
		return
	}

	connectionID, ok := trueNASConnectionIDFromPreviewPath(r.URL.Path)
	if !ok {
		writeErrorResponse(w, http.StatusBadRequest, "missing_connection_id", "Connection ID is required", nil)
		return
	}

	persistence := h.persistenceForRequest(w, r.Context())
	if persistence == nil {
		return
	}

	instances, err := persistence.LoadTrueNASConfig()
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "truenas_load_failed", "Failed to load TrueNAS configuration", map[string]string{"error": err.Error()})
		return
	}

	for i := range instances {
		current := instances[i]
		if strings.TrimSpace(current.ID) != connectionID {
			continue
		}

		payload, hasPayload, ok := decodeOptionalTrueNASInstanceRequest(w, r, current.Redacted())
		if !ok {
			return
		}
		next := current
		if hasPayload {
			payload.ID = connectionID
			normalizeTrueNASInstance(&payload)
			if err := preserveTrueNASSecrets(&payload, current); err != nil {
				writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
				return
			}
			if err := payload.Validate(); err != nil {
				writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
				return
			}
			next = payload
		}

		monitor := h.monitorForRequest(r.Context())
		usage := monitoredSystemUsage(monitor)
		if !usage.available {
			writeMonitoredSystemUsageUnavailable(w, usage.unavailableReason)
			return
		}

		candidate := trueNASMonitoredSystemCandidate(next)
		replacementHost := pulseTokenHostCandidate(current.Host)
		preview := unifiedresources.PreviewMonitoredSystemCandidateReplacement(
			usage.readState,
			unifiedresources.MonitoredSystemReplacement{
				Source: unifiedresources.SourceTrueNAS,
				Selector: unifiedresources.MonitoredSystemReplacementSelector{
					Hostname: replacementHost,
				},
			},
			candidate,
		)
		if candidate.CountsTowardMonitoredSystems() && len(preview.ProjectedSystems) == 0 {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "TrueNAS connection did not resolve to a canonical monitored system preview", nil)
			return
		}

		writeJSON(w, http.StatusOK, monitoredSystemLedgerPreviewResponse(true, preview).NormalizeCollections())
		return
	}

	writeErrorResponse(w, http.StatusNotFound, "truenas_not_found", "Connection not found", nil)
}

// HandleTestConnection validates connectivity for a proposed TrueNAS connection.
func (h *TrueNASHandlers) HandleTestConnection(w http.ResponseWriter, r *http.Request) {
	if !h.featureEnabled(w) {
		return
	}

	instance, ok := decodeTrueNASInstanceRequest(w, r, config.NewTrueNASInstance())
	if !ok {
		return
	}

	normalizeTrueNASInstance(&instance)
	if err := instance.Validate(); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
		return
	}

	h.writeConnectionTestResult(w, r, instance)
}

// HandleTestSavedConnection validates connectivity for one saved TrueNAS
// connection using the server-owned stored secret material instead of relying
// on frontend redaction placeholders.
func (h *TrueNASHandlers) HandleTestSavedConnection(w http.ResponseWriter, r *http.Request) {
	if !h.featureEnabled(w) {
		return
	}

	connectionID, ok := trueNASConnectionIDFromTestPath(r.URL.Path)
	if !ok {
		writeErrorResponse(w, http.StatusBadRequest, "missing_connection_id", "Connection ID is required", nil)
		return
	}

	persistence := h.persistenceForRequest(w, r.Context())
	if persistence == nil {
		return
	}

	instances, err := persistence.LoadTrueNASConfig()
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "truenas_load_failed", "Failed to load TrueNAS configuration", map[string]string{"error": err.Error()})
		return
	}

	for i := range instances {
		instance := instances[i]
		if strings.TrimSpace(instance.ID) != connectionID {
			continue
		}
		normalizeTrueNASInstance(&instance)
		payload, hasPayload, ok := decodeOptionalTrueNASInstanceRequest(w, r, instance.Redacted())
		if !ok {
			return
		} else if hasPayload {
			payload.ID = connectionID
			normalizeTrueNASInstance(&payload)
			if err := preserveTrueNASSecrets(&payload, instance); err != nil {
				writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
				return
			}
			if err := payload.Validate(); err != nil {
				writeErrorResponse(w, http.StatusBadRequest, "validation_error", err.Error(), nil)
				return
			}
			instance = payload
		}
		if refuseTenantOutboundDestination(w, r, instance.Host) {
			return
		}
		invalidConfig, err := h.testConnectionInstance(r, instance)
		if err != nil {
			if invalidConfig {
				writeErrorResponse(w, http.StatusBadRequest, "truenas_invalid_config", "Invalid TrueNAS connection configuration", map[string]string{"error": trueNASConnectionTestError(err)})
				return
			}
			writeErrorResponse(w, http.StatusBadRequest, "truenas_connection_failed", "Failed to connect to TrueNAS", map[string]string{"error": trueNASConnectionTestError(err)})
			return
		}
		// This probe reads system information through a separate client. It
		// neither refreshes the runtime provider nor contributes inventory, so
		// it must not clear poll errors, advance freshness/readiness or defer
		// the next scheduled poll. Its result belongs to this response only.
		writeJSON(w, http.StatusOK, map[string]any{"success": true})
		return
	}

	writeErrorResponse(w, http.StatusNotFound, "truenas_not_found", "Connection not found", nil)
}

func (h *TrueNASHandlers) writeConnectionTestResult(
	w http.ResponseWriter,
	r *http.Request,
	instance config.TrueNASInstance,
) {
	if refuseTenantOutboundDestination(w, r, instance.Host) {
		return
	}
	invalidConfig, err := h.testConnectionInstance(r, instance)
	if err != nil {
		if invalidConfig {
			writeErrorResponse(w, http.StatusBadRequest, "truenas_invalid_config", "Invalid TrueNAS connection configuration", map[string]string{"error": trueNASConnectionTestError(err)})
			return
		}
		writeErrorResponse(w, http.StatusBadRequest, "truenas_connection_failed", "Failed to connect to TrueNAS", map[string]string{"error": trueNASConnectionTestError(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *TrueNASHandlers) testConnectionInstance(
	r *http.Request,
	instance config.TrueNASInstance,
) (bool, error) {
	newClient := h.newClient
	if newClient == nil {
		newClient = func(cfg truenas.ClientConfig) (trueNASClient, error) { return truenas.NewClient(cfg) }
	}

	client, err := newClient(truenas.ClientConfig{
		OutboundPolicy:     securityutil.ConnectionOutboundPolicyForContext(r.Context()),
		Host:               instance.Host,
		Port:               instance.Port,
		APIKey:             instance.APIKey,
		Username:           instance.Username,
		Password:           instance.Password,
		UseHTTPS:           instance.UseHTTPS,
		InsecureSkipVerify: instance.InsecureSkipVerify,
		Fingerprint:        instance.Fingerprint,
		Timeout:            10 * time.Second,
	})
	if err != nil {
		return true, err
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if err := client.TestConnection(ctx); err != nil {
		return false, err
	}
	return false, nil
}

// preserveTrueNASSecrets restores masked secrets, but only for the address they
// were saved for. Omitted secrets arrive masked.
func preserveTrueNASSecrets(updated *config.TrueNASInstance, stored config.TrueNASInstance) error {
	reused := (config.IsTrueNASSensitiveMask(updated.APIKey) && stored.APIKey != "") ||
		(config.IsTrueNASSensitiveMask(updated.Password) && stored.Password != "")
	updated.PreserveMaskedSecrets(stored)
	if !reused {
		return nil
	}
	storedAddress, storedErr := truenas.EndpointIdentity(stored.Host, stored.UseHTTPS, stored.Port)
	updatedAddress, updatedErr := truenas.EndpointIdentity(updated.Host, updated.UseHTTPS, updated.Port)
	if storedErr != nil || updatedErr != nil {
		// An address that cannot be read matches only the same settings, so an
		// old broken one can still be renamed or disabled.
		if strings.TrimSpace(stored.Host) == updated.Host && stored.UseHTTPS == updated.UseHTTPS && stored.Port == updated.Port {
			return nil
		}
	} else if storedAddress == updatedAddress {
		return nil
	}
	return errTrueNASAddressNeedsSecret
}

func trueNASConnectionAddress(instance config.TrueNASInstance) (string, error) {
	return dialablePlatformAddress(truenas.EndpointIdentity(instance.Host, instance.UseHTTPS, instance.Port))
}

func normalizeTrueNASInstance(instance *config.TrueNASInstance) {
	if instance == nil {
		return
	}
	instance.Name = strings.TrimSpace(instance.Name)
	instance.Host = strings.TrimSpace(instance.Host)
	instance.APIKey = strings.TrimSpace(instance.APIKey)
	instance.Username = strings.TrimSpace(instance.Username)
	instance.Password = strings.TrimSpace(instance.Password)
	instance.Fingerprint = strings.TrimSpace(instance.Fingerprint)
	instance.ApplyDefaults()
}

// maxTrueNASPollIntervalSecs is a day. Far longer waits overflow the timer and
// would poll without any pause.
const maxTrueNASPollIntervalSecs = 24 * 60 * 60

// decodeTrueNASInstanceToSave refuses a new poll interval that is out of range.
// Zero and negative values mean the default.
func decodeTrueNASInstanceToSave(
	w http.ResponseWriter,
	r *http.Request,
	base config.TrueNASInstance,
) (config.TrueNASInstance, bool) {
	instance, ok := decodeTrueNASInstanceRequest(w, r, base)
	if ok && instance.PollIntervalSecs > maxTrueNASPollIntervalSecs && instance.PollIntervalSecs != base.PollIntervalSecs {
		writeErrorResponse(w, http.StatusBadRequest, "validation_error",
			fmt.Sprintf("pollIntervalSeconds must be at most %d", maxTrueNASPollIntervalSecs), nil)
		return config.TrueNASInstance{}, false
	}
	return instance, ok
}

func decodeTrueNASInstanceRequest(
	w http.ResponseWriter,
	r *http.Request,
	base config.TrueNASInstance,
) (config.TrueNASInstance, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	defer r.Body.Close()

	instance := base
	if err := json.NewDecoder(r.Body).Decode(&instance); err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", map[string]string{"error": err.Error()})
		return config.TrueNASInstance{}, false
	}

	instance.OutboundPolicy = securityutil.ConnectionOutboundPolicyForContext(r.Context())
	return instance, true
}

func decodeOptionalTrueNASInstanceRequest(
	w http.ResponseWriter,
	r *http.Request,
	base config.TrueNASInstance,
) (config.TrueNASInstance, bool, bool) {
	instance, decoded, ok := decodeOptionalInstanceRequest(w, r, base)
	instance.OutboundPolicy = securityutil.ConnectionOutboundPolicyForContext(r.Context())
	return instance, decoded, ok
}

func (h *TrueNASHandlers) featureEnabled(w http.ResponseWriter) bool {
	if truenas.IsFeatureEnabled() {
		return true
	}
	writeErrorResponse(w, http.StatusNotFound, "truenas_disabled", "TrueNAS integration has been explicitly disabled", nil)
	return false
}

func (h *TrueNASHandlers) monitorForRequest(ctx context.Context) *monitoring.Monitor {
	if h == nil || h.getMonitor == nil {
		return nil
	}
	return h.getMonitor(ctx)
}

func (h *TrueNASHandlers) persistenceForRequest(w http.ResponseWriter, ctx context.Context) *config.ConfigPersistence {
	if h == nil || h.getPersistence == nil {
		writeErrorResponse(w, http.StatusInternalServerError, "truenas_unavailable", "TrueNAS service unavailable", nil)
		return nil
	}
	persistence := h.getPersistence(ctx)
	if persistence == nil {
		writeErrorResponse(w, http.StatusInternalServerError, "truenas_unavailable", "TrueNAS service unavailable", nil)
		return nil
	}
	return persistence
}

func trueNASMonitoredSystemCandidate(instance config.TrueNASInstance) unifiedresources.MonitoredSystemCandidate {
	return unifiedresources.MonitoredSystemCandidate{
		Source:   unifiedresources.SourceTrueNAS,
		Type:     unifiedresources.ResourceTypeAgent,
		Name:     instance.Name,
		Hostname: pulseTokenHostCandidate(instance.Host),
		HostURL:  instance.Host,
		State:    monitoredSystemCandidateStateFromEnabled(instance.Enabled),
	}
}

func trueNASConnectionIDFromPath(path string) (string, bool) {
	if !strings.HasPrefix(path, trueNASConnectionsPathPrefix) {
		return "", false
	}

	raw := strings.Trim(strings.TrimPrefix(path, trueNASConnectionsPathPrefix), "/")
	if raw == "" || strings.Contains(raw, "/") {
		return "", false
	}

	connectionID, err := url.PathUnescape(raw)
	if err != nil {
		return "", false
	}
	connectionID = strings.TrimSpace(connectionID)
	if connectionID == "" || strings.Contains(connectionID, "/") {
		return "", false
	}

	return connectionID, true
}

func trueNASConnectionIDFromTestPath(path string) (string, bool) {
	return trueNASConnectionIDFromActionPath(path, "/test")
}

func trueNASConnectionIDFromPreviewPath(path string) (string, bool) {
	return trueNASConnectionIDFromActionPath(path, "/preview")
}

func trueNASConnectionIDFromActionPath(path string, suffix string) (string, bool) {
	if !strings.HasPrefix(path, trueNASConnectionsPathPrefix) {
		return "", false
	}
	trimmed := strings.Trim(strings.TrimPrefix(path, trueNASConnectionsPathPrefix), "/")
	if !strings.HasSuffix(trimmed, suffix) {
		return "", false
	}
	raw := strings.TrimSuffix(trimmed, suffix)
	if raw == "" || strings.Contains(raw, "/") {
		return "", false
	}
	connectionID, err := url.PathUnescape(raw)
	if err != nil {
		return "", false
	}
	connectionID = strings.TrimSpace(connectionID)
	if connectionID == "" || strings.Contains(connectionID, "/") {
		return "", false
	}
	return connectionID, true
}

// The connection editor shows details.error in its existing toast. Keep a
// dial-time policy refusal actionable without the wrapped transport chain
// obscuring the editor controls. Ordinary TLS/auth/network details still pass
// through unchanged, and this presentation never changes destination authority.
func trueNASConnectionTestError(err error) string {
	if errors.Is(err, securityutil.ErrTenantOutboundDestination) {
		return "This TrueNAS destination requires an instance administrator."
	}
	// Go adds the address of the server's own resolver to a failed lookup.
	var lookup *net.DNSError
	if errors.As(err, &lookup) {
		return (&net.DNSError{Err: lookup.Err, Name: lookup.Name}).Error()
	}
	return err.Error()
}
