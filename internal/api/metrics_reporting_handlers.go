package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	recoverymanager "github.com/rcourtman/pulse-go-rewrite/internal/recovery/manager"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rcourtman/pulse-go-rewrite/pkg/diskinventory"
	"github.com/rcourtman/pulse-go-rewrite/pkg/reporting"
	"github.com/rs/zerolog/log"
)

// rangeLabel maps a [start, end) window to one of the operator-facing
// catalog ranges (24h / 7d / 30d) when the duration matches within an
// hour, falling back to a freeform "<hours>h" string otherwise. The
// label is logged on every report generation so usage telemetry can be
// grouped without parsing the timestamps.
func rangeLabel(start, end time.Time) string {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return ""
	}
	duration := end.Sub(start)
	switch {
	case absDuration(duration-24*time.Hour) <= time.Hour:
		return "24h"
	case absDuration(duration-7*24*time.Hour) <= time.Hour:
		return "7d"
	case absDuration(duration-30*24*time.Hour) <= time.Hour:
		return "30d"
	default:
		return fmt.Sprintf("%dh", int(duration.Hours()))
	}
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// validResourceID matches safe resource identifiers (includes colon for guest IDs like "instance:node:vmid")
var validResourceID = regexp.MustCompile(`^[a-zA-Z0-9._:-]+$`)
var validReportingMetricType = regexp.MustCompile(`^[a-zA-Z0-9._:-]+$`)

const (
	reportingMaxMetricTypeLength = 64
	reportingMaxTitleLength      = 256
	reportingMaxRangeDuration    = 366 * 24 * time.Hour
	reportingMultiReportBodyMax  = 1 << 20
)

type reportingValidationError struct {
	code    string
	message string
}

func (e *reportingValidationError) Error() string {
	if e == nil {
		return ""
	}
	return e.message
}

func normalizeReportResourceType(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("resourceType is required")
	}
	normalized := strings.ToLower(trimmed)
	canonical := reporting.CanonicalResourceType(normalized)
	if canonical == "" {
		return "", fmt.Errorf("unsupported resourceType %q", trimmed)
	}
	if normalized != canonical {
		return "", fmt.Errorf("unsupported resourceType %q", trimmed)
	}
	return canonical, nil
}

// ReportingHandlers handles reporting-related requests
type ReportingHandlers struct {
	mtMonitor                 atomic.Pointer[monitoring.MultiTenantMonitor]
	recoveryManager           *recoverymanager.Manager
	narratorResolver          func(ctx context.Context) (reporting.Narrator, reporting.FleetNarrator, reporting.FindingsProvider)
	existingFindingsResolver  func(ctx context.Context) reporting.FindingsProvider
	settingsStore             reportingSystemSettingsStore
	scheduleRunMu             sync.Mutex
	commercialLicenseResolver func(ctx context.Context) *licenseService
	// patrolDigestResolver builds the Patrol digest for the request's tenant.
	// Nil means the runtime has no AI service and digest schedules fail with a
	// clear error instead of sending an empty email.
	patrolDigestResolver func(ctx context.Context, days int) (ai.PatrolDigest, bool)
}

// SetPatrolDigestResolver wires the per-tenant Patrol digest used by
// patrol_digest report schedules.
func (h *ReportingHandlers) SetPatrolDigestResolver(resolver func(ctx context.Context, days int) (ai.PatrolDigest, bool)) {
	if h == nil {
		return
	}
	h.patrolDigestResolver = resolver
}

type reportingSystemSettingsStore interface {
	LoadSystemSettings() (*config.SystemSettings, error)
}

// SetNarratorResolver wires an optional resolver that returns the
// per-tenant AI narrator, fleet narrator, and Patrol findings provider
// for a request. When unset, or when the resolver returns nil, reports
// use the deterministic heuristic narrators and skip findings
// enrichment.
func (h *ReportingHandlers) SetNarratorResolver(resolver func(ctx context.Context) (reporting.Narrator, reporting.FleetNarrator, reporting.FindingsProvider)) {
	if h == nil {
		return
	}
	h.narratorResolver = resolver
}

func (h *ReportingHandlers) SetSystemSettingsStore(store reportingSystemSettingsStore) {
	if h == nil {
		return
	}
	h.settingsStore = store
}

// SetCommercialLicenseResolver wires the tenant-scoped entitlement source used
// by background report scheduling and downgrade retention. HTTP routes retain
// their existing middleware gates.
func (h *ReportingHandlers) SetCommercialLicenseResolver(resolver func(ctx context.Context) *licenseService) {
	if h == nil {
		return
	}
	h.commercialLicenseResolver = resolver
}

func (h *ReportingHandlers) requireCommercialFeature(ctx context.Context, feature string) error {
	if h == nil || h.commercialLicenseResolver == nil {
		return nil
	}
	service := h.commercialLicenseResolver(ctx)
	if service == nil {
		return fmt.Errorf("commercial entitlement unavailable")
	}
	return service.RequireFeature(feature)
}

// resolveNarrator returns the AI narrators and findings provider for a
// request. A caller that may not spend AI budget (see reportCallerMayUseAI)
// gets no narrator and only the findings of an AI service that is already
// running, and the resolver, which can construct a tenant AI service, is never
// called. Every report path goes through here, so none can skip the check.
func (h *ReportingHandlers) resolveNarrator(ctx context.Context) (reporting.Narrator, reporting.FleetNarrator, reporting.FindingsProvider) {
	if h == nil || h.narratorResolver == nil {
		return nil, nil, nil
	}
	if !reportCallerMayUseAI(ctx) {
		return nil, nil, h.resolveExistingFindings(ctx)
	}
	return h.narratorResolver(ctx)
}

// SetExistingFindingsResolver wires the Patrol findings lookup that GET reports
// use. Unlike the narrator resolver it must return only an AI service that is
// already running, never construct one.
func (h *ReportingHandlers) SetExistingFindingsResolver(resolver func(ctx context.Context) reporting.FindingsProvider) {
	if h == nil {
		return
	}
	h.existingFindingsResolver = resolver
}

func (h *ReportingHandlers) resolveExistingFindings(ctx context.Context) reporting.FindingsProvider {
	if h == nil || h.existingFindingsResolver == nil {
		return nil
	}
	return h.existingFindingsResolver(ctx)
}

func (h *ReportingHandlers) resolveReportBranding(ctx context.Context) reporting.ReportBranding {
	service := getLicenseServiceForContext(ctx)
	entitled := service != nil && service.HasFeature(featureWhiteLabelValue)

	branding := reporting.ReportBranding{
		Entitled:        entitled,
		ProviderDefault: reportBrandFromEnv(),
	}
	if h == nil || h.settingsStore == nil {
		return branding
	}
	settings, err := h.settingsStore.LoadSystemSettings()
	if err != nil || settings == nil {
		return branding
	}
	if settings.ReportBranding != nil {
		branding.WorkspaceOverride = reportBrandFromWorkspaceSettings(*settings.ReportBranding)
	}
	return branding
}

func reportBrandFromEnv() reporting.ReportBrand {
	return reportBrandFromSettings(config.ReportBrandSettings{
		DisplayName: os.Getenv("PULSE_REPORT_PROVIDER_BRAND_DISPLAY_NAME"),
		LogoPath:    os.Getenv("PULSE_REPORT_PROVIDER_BRAND_LOGO_PATH"),
		LogoBase64:  os.Getenv("PULSE_REPORT_PROVIDER_BRAND_LOGO_BASE64"),
		LogoFormat:  os.Getenv("PULSE_REPORT_PROVIDER_BRAND_LOGO_FORMAT"),
	})
}

func reportBrandFromWorkspaceSettings(settings config.ReportBrandSettings) reporting.ReportBrand {
	brand := reportBrandFromSettings(settings)
	brand.LogoPath = ""
	return brand
}

func reportBrandFromSettings(settings config.ReportBrandSettings) reporting.ReportBrand {
	logoData, err := config.DecodeReportBrandLogoBase64(settings.LogoBase64)
	if err != nil {
		log.Warn().Err(err).Msg("Ignoring invalid report brand logoBase64")
	}
	format, ok := config.CanonicalReportBrandLogoFormat(settings.LogoFormat)
	if !ok {
		format = ""
	}
	return reporting.ReportBrand{
		DisplayName: strings.TrimSpace(settings.DisplayName),
		LogoPath:    strings.TrimSpace(settings.LogoPath),
		LogoData:    logoData,
		LogoFormat:  format,
	}
}

func performanceReportDefinition() reporting.PerformanceReportDefinition {
	return reporting.DescribePerformanceReport()
}

func normalizePerformanceReportFormat(raw string, definition reporting.PerformanceReportDefinition) (reporting.ReportFormat, error) {
	format := reporting.ReportFormat(strings.TrimSpace(raw))
	if format == "" {
		format = definition.DefaultFormat
	}
	if !definition.SupportsFormat(format) {
		return "", errors.New(definition.InvalidFormatError())
	}
	return format, nil
}

func normalizePerformanceReportOptionalFields(
	definition reporting.PerformanceReportDefinition,
	metricType string,
	title string,
) (string, string, error) {
	normalizedMetricType := strings.TrimSpace(metricType)
	normalizedTitle := strings.TrimSpace(title)

	if !definition.SupportsMetricFilter {
		normalizedMetricType = ""
	} else if normalizedMetricType != "" {
		if len(normalizedMetricType) > reportingMaxMetricTypeLength || !validReportingMetricType.MatchString(normalizedMetricType) {
			return "", "", &reportingValidationError{
				code:    "invalid_metric_type",
				message: fmt.Sprintf("metricType must match [a-zA-Z0-9._:-]+ and be <= %d chars", reportingMaxMetricTypeLength),
			}
		}
	}
	if !definition.SupportsCustomTitle {
		normalizedTitle = ""
	} else if len(normalizedTitle) > reportingMaxTitleLength {
		return "", "", &reportingValidationError{
			code:    "invalid_title",
			message: fmt.Sprintf("title must be <= %d chars", reportingMaxTitleLength),
		}
	}

	return normalizedMetricType, normalizedTitle, nil
}

func normalizePerformanceReportTimeRange(
	definition reporting.PerformanceReportDefinition,
	startRaw string,
	endRaw string,
	now time.Time,
) (time.Time, time.Time, error) {
	end := now
	if strings.TrimSpace(endRaw) != "" {
		parsed, err := time.Parse(time.RFC3339, endRaw)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("end must be RFC3339")
		}
		end = parsed
	}

	start := end.Add(-definition.DefaultRangeDuration())
	if strings.TrimSpace(startRaw) != "" {
		parsed, err := time.Parse(time.RFC3339, startRaw)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("start must be RFC3339")
		}
		start = parsed
	}

	if !end.After(start) {
		return time.Time{}, time.Time{}, fmt.Errorf("end must be after start")
	}
	if end.Sub(start) > reportingMaxRangeDuration {
		return time.Time{}, time.Time{}, fmt.Errorf("report window must be %d days or less", int(reportingMaxRangeDuration/(24*time.Hour)))
	}

	return start, end, nil
}

// decodeReportingRequestBody strictly decodes one JSON report request body:
// at most 1MB, no unknown fields, no trailing payload.
func decodeReportingRequestBody[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, reportingMultiReportBodyMax)

	var body, zero T
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&body)
	if err == nil {
		// Anything after the value is invalid, and reading past it can also
		// hit the size cap.
		if trailing := decoder.Decode(&struct{}{}); trailing != io.EOF {
			err = errors.New("trailing payload")
			if trailing != nil {
				err = trailing
			}
		}
	}
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeErrorResponse(w, http.StatusBadRequest, "body_too_large", "Request body must be 1MB or less", nil)
			return zero, false
		}
		writeErrorResponse(w, http.StatusBadRequest, "invalid_body", "Invalid request body", nil)
		return zero, false
	}

	return body, true
}

type reportingEnrichmentSnapshot struct {
	Nodes            []models.Node
	VMs              []models.VM
	Containers       []models.Container
	ActiveAlerts     []models.Alert
	RecentlyResolved []models.ResolvedAlert
	LegacyBackups    models.PVEBackups
	Resources        []unifiedresources.Resource
	// alertManager supplies the tenant's disk temperature thresholds. Nil
	// means the factory alert configuration.
	alertManager *alerts.Manager
}

func emptyReportingEnrichmentSnapshot() reportingEnrichmentSnapshot {
	snapshot := reportingEnrichmentSnapshot{}
	snapshot.normalizeCollections()
	return snapshot
}

func (s *reportingEnrichmentSnapshot) normalizeCollections() {
	if s.Nodes == nil {
		s.Nodes = []models.Node{}
	}
	if s.VMs == nil {
		s.VMs = []models.VM{}
	}
	if s.Containers == nil {
		s.Containers = []models.Container{}
	}
	if s.ActiveAlerts == nil {
		s.ActiveAlerts = []models.Alert{}
	}
	if s.RecentlyResolved == nil {
		s.RecentlyResolved = []models.ResolvedAlert{}
	}
	if s.LegacyBackups.BackupTasks == nil {
		s.LegacyBackups.BackupTasks = []models.BackupTask{}
	}
	if s.LegacyBackups.StorageBackups == nil {
		s.LegacyBackups.StorageBackups = []models.StorageBackup{}
	}
	if s.LegacyBackups.GuestSnapshots == nil {
		s.LegacyBackups.GuestSnapshots = []models.GuestSnapshot{}
	}
	if s.Resources == nil {
		s.Resources = []unifiedresources.Resource{}
	}
}

// NewReportingHandlers creates a new ReportingHandlers
func NewReportingHandlers(mtMonitor *monitoring.MultiTenantMonitor, recoveryManager *recoverymanager.Manager) *ReportingHandlers {
	h := &ReportingHandlers{recoveryManager: recoveryManager}
	h.SetMultiTenantMonitor(mtMonitor)
	return h
}

// SetMultiTenantMonitor replaces the runtime dependency after a configuration
// reload. Scheduled and on-demand reads may overlap the replacement.
func (h *ReportingHandlers) SetMultiTenantMonitor(manager *monitoring.MultiTenantMonitor) {
	if h != nil {
		h.mtMonitor.Store(manager)
	}
}

func (h *ReportingHandlers) reportMonitorManager() *monitoring.MultiTenantMonitor {
	if h == nil {
		return nil
	}
	return h.mtMonitor.Load()
}

func (h *ReportingHandlers) getReportingEnrichmentSnapshot(ctx context.Context, orgID string) (reportingEnrichmentSnapshot, bool) {
	_ = ctx
	manager := h.reportMonitorManager()
	if manager == nil {
		return emptyReportingEnrichmentSnapshot(), false
	}

	monitor, err := manager.GetMonitor(orgID)
	if err != nil || monitor == nil {
		return emptyReportingEnrichmentSnapshot(), false
	}

	// Resources must come from the canonical unified view (the same
	// re-ingested registry the UI and /api/state read), NOT the raw
	// resource store: the raw store's canonical IDs depend on per-boot
	// ingest order for merged-source hosts, so a UI-supplied resource ID
	// can be missing from it entirely.
	unifiedResources, _ := monitor.UnifiedResourceSnapshot()
	snapshot := reportingEnrichmentSnapshot{
		Nodes:            monitor.NodesSnapshot(),
		VMs:              monitor.VMsSnapshot(),
		Containers:       monitor.ContainersSnapshot(),
		ActiveAlerts:     monitor.ActiveAlertsSnapshot(),
		RecentlyResolved: monitor.RecentlyResolvedSnapshot(),
		LegacyBackups:    monitor.PVEBackupsSnapshot(),
		Resources:        unifiedResources,
		alertManager:     monitor.GetAlertManager(),
	}
	snapshot.normalizeCollections()
	return snapshot, true
}

func (h *ReportingHandlers) listBackupsForReport(ctx context.Context, orgID string, subjectResourceID string, start, end time.Time) []reporting.BackupInfo {
	if h == nil || h.recoveryManager == nil {
		return nil
	}
	if strings.TrimSpace(orgID) == "" {
		orgID = "default"
	}
	subjectResourceID = strings.TrimSpace(subjectResourceID)
	if subjectResourceID == "" {
		return nil
	}

	store, err := h.recoveryManager.StoreForOrg(orgID)
	if err != nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	from := start.UTC()
	to := end.UTC()

	// Page through results to avoid silently truncating backups in reports.
	const limit = 500
	opts := recovery.ListPointsOptions{
		SubjectResourceID: subjectResourceID,
		From:              &from,
		To:                &to,
		Page:              1,
		Limit:             limit,
	}

	points, total, err := store.ListPoints(ctx, opts)
	if err != nil {
		return nil
	}

	totalPages := 1
	if limit > 0 {
		totalPages = (total + limit - 1) / limit
		if totalPages < 1 {
			totalPages = 1
		}
	}

	all := make([]recovery.RecoveryPoint, 0, min(total, limit*totalPages))
	all = append(all, points...)

	for page := 2; page <= totalPages; page++ {
		opts.Page = page
		more, _, err := store.ListPoints(ctx, opts)
		if err != nil {
			break
		}
		if len(more) == 0 {
			break
		}
		all = append(all, more...)
	}

	out := make([]reporting.BackupInfo, 0, len(all))
	for _, p := range all {
		if p.Kind != recovery.KindBackup {
			continue
		}

		var ts time.Time
		if p.CompletedAt != nil && !p.CompletedAt.IsZero() {
			ts = p.CompletedAt.UTC()
		} else if p.StartedAt != nil && !p.StartedAt.IsZero() {
			ts = p.StartedAt.UTC()
		} else {
			continue
		}
		if ts.Before(from) || ts.After(to) {
			continue
		}

		typ := "backup"
		if p.Provider == recovery.ProviderProxmoxPBS || p.Mode == recovery.ModeRemote {
			typ = "pbs"
		} else if p.Provider == recovery.ProviderProxmoxPVE {
			typ = "vzdump"
		}

		getStringDetail := func(key string) string {
			if p.Details == nil {
				return ""
			}
			if v, ok := p.Details[key]; ok {
				if s, ok := v.(string); ok {
					return strings.TrimSpace(s)
				}
			}
			return ""
		}

		storage := getStringDetail("storage")
		if storage == "" && p.Provider == recovery.ProviderProxmoxPBS {
			storage = getStringDetail("datastore")
		}

		var size int64
		if p.SizeBytes != nil && *p.SizeBytes > 0 {
			size = *p.SizeBytes
		}
		verified := p.Verified != nil && *p.Verified
		protected := p.Immutable != nil && *p.Immutable

		out = append(out, reporting.BackupInfo{
			Type:      typ,
			Storage:   storage,
			Timestamp: ts,
			Size:      size,
			Verified:  verified,
			Protected: protected,
			VolID:     getStringDetail("volid"),
		})
	}

	return out
}

// singleReportRequestBody carries the single-resource report fields. POST
// sends them as a JSON body; GET sends the same names as query parameters.
type singleReportRequestBody struct {
	ResourceType string `json:"resourceType"`
	ResourceID   string `json:"resourceId"`
	Format       string `json:"format"`
	Start        string `json:"start"`
	End          string `json:"end"`
	Title        string `json:"title"`
	MetricType   string `json:"metricType"`
}

func singleReportRequestFromQuery(q url.Values) singleReportRequestBody {
	return singleReportRequestBody{
		ResourceType: q.Get("resourceType"),
		ResourceID:   q.Get("resourceId"),
		Format:       q.Get("format"),
		Start:        q.Get("start"),
		End:          q.Get("end"),
		Title:        q.Get("title"),
		MetricType:   q.Get("metricType"),
	}
}

// reportGETNarrativeNote takes the place of the PDF's "Configure Pulse
// Assistant" tip on a GET report, which stays deterministic whatever the
// Assistant settings.
const reportGETNarrativeNote = "Tip: This report was requested with GET, which never uses Pulse Assistant. Generate it from Settings, or request it with POST, to include AI narration when Pulse Assistant is configured."

// reportScopeNarrativeNote replaces the "Configure Pulse Assistant" tip on a
// POST report requested with an API token that may not spend AI budget.
const reportScopeNarrativeNote = "Tip: This report was requested with an API token that does not hold the ai:execute scope, so Pulse Assistant was not used. Use a token with ai:execute, or generate the report from Settings, to include AI narration when Pulse Assistant is configured."

// reportCallerMayUseAI reports whether the caller of a report request may
// spend the tenant's AI budget on narration. Narration is a paid provider call
// recorded in the cost ledger, so an API token needs ai:execute for it, as
// every other AI-spending route does; settings:read is not enough. Callers that
// are not tokens (browser sessions, scheduled reports) are unaffected.
func reportCallerMayUseAI(ctx context.Context) bool {
	record, ok := internalauth.GetAPIToken(ctx).(*config.APITokenRecord)
	if !ok || record == nil {
		return true
	}
	return record.HasScope(config.ScopeAIExecute)
}

// scopeLimitedReportNarrator narrates reports requested by a token without
// ai:execute with the deterministic summary and never calls an AI provider.
type scopeLimitedReportNarrator struct{}

func (scopeLimitedReportNarrator) Narrate(ctx context.Context, in reporting.NarrativeInput) (reporting.Narrative, error) {
	out, err := reporting.HeuristicNarrator{}.Narrate(ctx, in)
	out.Source = reporting.NarrativeSourceHeuristic
	out.Disclaimer = reportScopeNarrativeNote
	return out, err
}

// getReportNarrator narrates GET single-resource reports with the
// deterministic summary and never calls an AI provider.
type getReportNarrator struct{}

func (getReportNarrator) Narrate(ctx context.Context, in reporting.NarrativeInput) (reporting.Narrative, error) {
	out, err := reporting.HeuristicNarrator{}.Narrate(ctx, in)
	out.Source = reporting.NarrativeSourceHeuristic
	out.Disclaimer = reportGETNarrativeNote
	return out, err
}

// HandleGenerateReport generates a single-resource report. POST with a JSON
// body is the canonical transport, used by the settings UI, and the only one
// that may narrate a PDF with the tenant's Pulse Assistant, which spends AI
// budget and records usage in the cost ledger. GET takes the same fields as
// query parameters and always narrates deterministically: GET passes the
// demo-mode guard and the CSRF check, and SameSite=Lax session cookies ride
// cross-site top-level GET navigations, so a link must not be able to spend
// that budget.
func (h *ReportingHandlers) HandleGenerateReport(w http.ResponseWriter, r *http.Request) {
	var params singleReportRequestBody
	switch r.Method {
	case http.MethodGet:
		params = singleReportRequestFromQuery(r.URL.Query())
	case http.MethodPost:
		body, ok := decodeReportingRequestBody[singleReportRequestBody](w, r)
		if !ok {
			return
		}
		params = body
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	engine := reporting.GetEngine()
	if engine == nil {
		writeErrorResponse(w, http.StatusInternalServerError, "engine_unavailable", "Reporting engine not initialized", nil)
		return
	}

	definition := performanceReportDefinition()
	format, err := normalizePerformanceReportFormat(params.Format, definition)
	if err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_format", err.Error(), nil)
		return
	}

	resourceTypeRaw := params.ResourceType
	resourceID := params.ResourceID
	if resourceTypeRaw == "" || resourceID == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_params", "resourceType and resourceId are required", nil)
		return
	}

	// Validate resourceType and resourceID format to prevent injection in filename
	if !validResourceID.MatchString(resourceTypeRaw) || len(resourceTypeRaw) > 64 {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_resource_type", "Invalid resourceType format", nil)
		return
	}
	if !validResourceID.MatchString(resourceID) || len(resourceID) > 128 {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_resource_id", "Invalid resourceId format", nil)
		return
	}
	resourceType, err := normalizeReportResourceType(resourceTypeRaw)
	if err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_resource_type", err.Error(), nil)
		return
	}

	metricType, title, err := normalizePerformanceReportOptionalFields(
		definition,
		params.MetricType,
		params.Title,
	)
	if err != nil {
		code := "invalid_metric_type"
		var validationErr *reportingValidationError
		if errors.As(err, &validationErr) && validationErr.code != "" {
			code = validationErr.code
		}
		writeErrorResponse(w, http.StatusBadRequest, code, err.Error(), nil)
		return
	}

	start, end, err := normalizePerformanceReportTimeRange(
		definition,
		params.Start,
		params.End,
		time.Now(),
	)
	if err != nil {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_time_range", err.Error(), nil)
		return
	}

	orgID := GetOrgID(r.Context())
	req := reporting.MetricReportRequest{
		OrgID:        orgID,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		MetricType:   metricType,
		Start:        start,
		End:          end,
		Format:       format,
		Title:        title,
		Branding:     h.resolveReportBranding(r.Context()),
	}

	// The resource must belong to the requesting organization; the engine
	// then reads only that organization's metrics store.
	snapshot, ok := h.getReportingEnrichmentSnapshot(r.Context(), orgID)
	if !ok {
		writeErrorResponse(w, http.StatusServiceUnavailable, "inventory_unavailable", "Resource inventory for this organization is not available", nil)
		return
	}
	if !reportSubjectInInventory(resourceID, snapshot) {
		writeErrorResponse(w, http.StatusNotFound, "resource_not_found", "Resource not found in this organization", nil)
		return
	}
	h.enrichReportRequest(r.Context(), orgID, &req, snapshot, start, end)

	// Wire the per-tenant AI narrator and Patrol findings provider when
	// configured. Both are nil-safe at the engine layer; absence falls
	// back to the heuristic narrator with no findings section. Single-
	// resource reports do not use the FleetNarrator. Only POST resolves the
	// AI service; GET narrates deterministically and reads findings only
	// from an AI service that is already running.
	var narrator reporting.Narrator
	var findings reporting.FindingsProvider
	if r.Method == http.MethodPost {
		narrator, _, findings = h.resolveNarrator(r.Context())
		req.Narrator = narrator
		if !reportCallerMayUseAI(r.Context()) {
			// resolveNarrator withheld the AI narrator; say why in the report.
			req.Narrator = scopeLimitedReportNarrator{}
		}
	} else {
		findings = h.resolveExistingFindings(r.Context())
		req.Narrator = getReportNarrator{}
	}
	req.FindingsProvider = findings

	data, contentType, err := engine.Generate(req)
	if err != nil {
		writeErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to generate report", nil)
		return
	}

	// Telemetry: structured event line per generation so usage can be
	// audited without parsing handler timing or response bodies. Logged
	// at info so it surfaces in default-level operator logs and so an
	// agent grepping transcripts can group by event/org/format/range
	// without needing a separate metrics pipeline.
	log.Info().
		Str("event", "reporting.single.generated").
		Str("org_id", orgID).
		Str("method", r.Method).
		Str("resource_type", resourceType).
		Str("metric_type", metricType).
		Str("format", string(format)).
		Str("range", rangeLabel(start, end)).
		Bool("ai_configured", narrator != nil).
		Bool("findings_configured", findings != nil).
		Int("bytes", len(data)).
		Time("window_start", start).
		Time("window_end", end).
		Msg("Reporting: single-resource report generated")

	w.Header().Set("Content-Type", contentType)
	// Build safe filename - sanitize resourceID to prevent header injection
	safeResourceID := sanitizeFilename(resourceID)
	filename := definition.SingleAttachmentFilename(safeResourceID, time.Now().UTC(), format)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
	written, writeErr := w.Write(data)
	h.recordReportingDownload(r, config.ReportScheduleKindResources, written, writeErr, len(data))
}

// sanitizeFilename removes or replaces characters that could cause issues in filenames or headers
func sanitizeFilename(s string) string {
	// Remove any characters that could break Content-Disposition header
	s = strings.ReplaceAll(s, "\"", "")
	s = strings.ReplaceAll(s, "\\", "")
	s = strings.ReplaceAll(s, "/", "-")
	s = strings.ReplaceAll(s, ":", "-")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")

	// Limit length
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// enrichReportRequest populates enrichment data from the monitor state
func (h *ReportingHandlers) enrichReportRequest(ctx context.Context, orgID string, req *reporting.MetricReportRequest, snapshot reportingEnrichmentSnapshot, start, end time.Time) {
	h.resolveReportSubject(orgID, req, snapshot)
	h.resolveReportAvailability(orgID, req, snapshot, start, end)
	switch req.ResourceType {
	case "node":
		h.enrichNodeReport(req, snapshot, start, end)
	case "vm":
		h.enrichVMReport(ctx, orgID, req, snapshot, start, end)
	case "system-container", "oci-container":
		h.enrichContainerReport(ctx, orgID, req, snapshot, start, end)
	case "agent":
		h.enrichAgentReport(req, snapshot, start, end)
	default:
		attachReportAlerts(req, snapshot, reportAlertScopeFor(req, findReportSubjectResource(req, snapshot)), start, end)
	}
}

// resolveReportSubject maps the request's canonical unified-resource ID onto
// the metrics-store ID space and seeds a display name. The v6 UI and API
// callers address resources by unified ID (`vm-<hash>`), while the metrics
// store is keyed by each platform's native source ID (the resource's
// metricsTarget) — without this translation the store query silently
// returns zero points. Recovery points and Patrol findings stay keyed by
// the unified ID, so the translation rides MetricsResourceID instead of
// rewriting ResourceID.
func (h *ReportingHandlers) resolveReportSubject(orgID string, req *reporting.MetricReportRequest, snapshot reportingEnrichmentSnapshot) {
	if req == nil {
		return
	}
	for i := range snapshot.Resources {
		resource := &snapshot.Resources[i]
		if resource.ID != req.ResourceID {
			continue
		}
		// The registry computes metrics targets on demand; the Resource
		// structs in the snapshot only carry one when a fixture populated
		// it explicitly, so ask the tenant monitor first and fall back to
		// the struct field.
		var target *unifiedresources.MetricsTarget
		if manager := h.reportMonitorManager(); manager != nil {
			if monitor, err := manager.GetMonitor(orgID); err == nil && monitor != nil {
				target = monitor.MetricsTargetForResource(req.ResourceID)
			}
		}
		if target == nil {
			target = resource.MetricsTarget
		}
		if target != nil {
			if targetID := strings.TrimSpace(target.ResourceID); targetID != "" {
				req.MetricsResourceID = targetID
			}
		}
		if req.Resource == nil && strings.TrimSpace(resource.Name) != "" {
			req.Resource = &reporting.ResourceInfo{
				Name:   resource.Name,
				Status: string(resource.Status),
			}
		}
		return
	}
}

// reportSubjectInInventory reports whether resourceID names a resource in an
// organization's inventory snapshot: a canonical unified resource ID, or the
// legacy state-model ID of one of its nodes, VMs or containers, which the
// report enrichment also accepts. A report is only generated for a resource
// the requesting organization owns.
func reportSubjectInInventory(resourceID string, snapshot reportingEnrichmentSnapshot) bool {
	if resourceID == "" {
		return false
	}
	for i := range snapshot.Resources {
		if snapshot.Resources[i].ID == resourceID {
			return true
		}
	}
	for i := range snapshot.Nodes {
		if snapshot.Nodes[i].ID == resourceID {
			return true
		}
	}
	for i := range snapshot.VMs {
		if snapshot.VMs[i].ID == resourceID {
			return true
		}
	}
	for i := range snapshot.Containers {
		if snapshot.Containers[i].ID == resourceID {
			return true
		}
	}
	return false
}

// reportSubjectIDMatches reports whether a legacy state-model ID refers to
// the report subject. Legacy snapshots (and the alerts raised on them) are
// keyed by the metrics-target ID, while the request carries the canonical
// unified ID, so both are accepted.
func reportSubjectIDMatches(req *reporting.MetricReportRequest, candidateID string) bool {
	if req == nil || candidateID == "" {
		return false
	}
	if candidateID == req.ResourceID {
		return true
	}
	return req.MetricsResourceID != "" && candidateID == req.MetricsResourceID
}

// reportActiveAlertInfo is the report row for an open alert.
func reportActiveAlertInfo(alert models.Alert) reporting.AlertInfo {
	return reporting.AlertInfo{
		Type:       alert.Type,
		Level:      alert.Level,
		Message:    alert.Message,
		Value:      alert.Value,
		Threshold:  alert.Threshold,
		StartTime:  alert.StartTime,
		ResourceID: alert.ResourceID,
	}
}

// reportResolvedAlertInfo is the report row for a recently resolved alert. It
// keeps the alert's resolution, so a node alert that moved to its Pulse agent
// is never reported as a recovery.
func reportResolvedAlertInfo(resolved models.ResolvedAlert) reporting.AlertInfo {
	info := reportActiveAlertInfo(resolved.Alert)
	resolvedTime := resolved.ResolvedTime
	info.ResolvedTime = &resolvedTime
	if resolution := resolved.Resolution; resolution != nil {
		info.Resolution = &reporting.AlertResolution{
			Reason:              resolution.Reason,
			SuccessorResourceID: resolution.SuccessorResourceID,
			SuccessorName:       resolution.SuccessorName,
			Summary:             resolution.Summary,
		}
	}
	return info
}

// enrichNodeReport adds node-specific data to the report request
func (h *ReportingHandlers) enrichNodeReport(req *reporting.MetricReportRequest, snapshot reportingEnrichmentSnapshot, start, end time.Time) {
	// Find the node
	var node *models.Node
	for i := range snapshot.Nodes {
		if reportSubjectIDMatches(req, snapshot.Nodes[i].ID) {
			node = &snapshot.Nodes[i]
			break
		}
	}
	if node == nil {
		return
	}

	// Build resource info
	req.Resource = &reporting.ResourceInfo{
		Name:          node.Name,
		DisplayName:   node.DisplayName,
		Status:        node.Status,
		Host:          node.Host,
		Instance:      node.Instance,
		Uptime:        node.Uptime,
		KernelVersion: node.KernelVersion,
		PVEVersion:    node.PVEVersion,
		CPUModel:      node.CPUInfo.Model,
		CPUCores:      node.CPUInfo.Cores,
		CPUSockets:    node.CPUInfo.Sockets,
		MemoryTotal:   node.Memory.Total,
		DiskTotal:     node.Disk.Total,
		LoadAverage:   node.LoadAverage,
		ClusterName:   node.ClusterName,
		IsCluster:     node.IsClusterMember,
	}
	if node.Temperature != nil && node.Temperature.CPUPackage > 0 {
		temp := node.Temperature.CPUPackage
		req.Resource.Temperature = &temp
	}

	// Find alerts for this node
	for _, alert := range snapshot.ActiveAlerts {
		if reportSubjectIDMatches(req, alert.ResourceID) || alert.Node == node.Name {
			req.Alerts = append(req.Alerts, reportActiveAlertInfo(alert))
		}
	}
	for _, resolved := range snapshot.RecentlyResolved {
		if (reportSubjectIDMatches(req, resolved.ResourceID) || resolved.Node == node.Name) &&
			resolved.ResolvedTime.After(start) && resolved.ResolvedTime.Before(end) {
			req.Alerts = append(req.Alerts, reportResolvedAlertInfo(resolved))
		}
	}

	// Find storage pools and physical disks for this node via unified resources.
	for _, r := range snapshot.Resources {
		switch r.Type {
		case unifiedresources.ResourceTypeStorage:
			storageNode := r.ParentName
			if storageNode == "" && len(r.Identity.Hostnames) > 0 {
				storageNode = r.Identity.Hostnames[0]
			}
			if storageNode != node.Name {
				continue
			}
			req.Storage = append(req.Storage, reportStorageInfo(r))
		case unifiedresources.ResourceTypePhysicalDisk:
			if r.PhysicalDisk == nil {
				continue
			}
			diskNode := r.ParentName
			if diskNode == "" && len(r.Identity.Hostnames) > 0 {
				diskNode = r.Identity.Hostnames[0]
			}
			if diskNode != node.Name {
				continue
			}
			req.Disks = append(req.Disks, reportDiskInfo(*r.PhysicalDisk, snapshot.alertManager))
		}
	}
}

// reportDiskTemperatureThresholds returns the alert disk temperature thresholds
// a report colours a disk reading by: the clear value and the trigger, from
// the same policy as disk temperature alerts and the Physical Disks Temp
// column. Zero means disk temperature alerting is off for the disk.
func reportDiskTemperatureThresholds(manager *alerts.Manager, diskType string) (float64, float64) {
	threshold := manager.DiskTemperatureThreshold(diskType)
	if threshold == nil || threshold.Trigger <= 0 {
		return 0, 0
	}
	warning := threshold.Clear
	if warning <= 0 || warning > threshold.Trigger {
		warning = threshold.Trigger
	}
	return warning, threshold.Trigger
}

// reportDiskTemperature returns the disk temperature a report may tabulate:
// one the current observation collected. Normalization may keep a last-known
// temperature it did not collect (a disk in standby, a host agent past its
// reporting lease); a report presents its values as measured, so that one is
// left out (0, rendered as no reading) rather than shown as current.
func reportDiskTemperature(pd unifiedresources.PhysicalDiskMeta) int {
	if !diskinventory.TemperatureCollected(pd.Temperature, pd.Collection) {
		return 0
	}
	return pd.Temperature
}

// reportMemoryMayIncludeCache reads the guest's memory source as Patrol and
// memory alerts do. Stored samples carry no source, so the current one speaks
// for the report's period.
func reportMemoryMayIncludeCache(memory models.Memory, kind unifiedresources.GuestMemoryKind) bool {
	return unifiedresources.QualifyGuestMemoryForKind(
		memory.Usage, memory.Observation, !memory.UsageUnavailable, kind, time.Now(),
	).MayIncludeCache
}

// enrichVMReport adds VM-specific data to the report request
func (h *ReportingHandlers) enrichVMReport(ctx context.Context, orgID string, req *reporting.MetricReportRequest, snapshot reportingEnrichmentSnapshot, start, end time.Time) {
	// Find the VM
	var vm *models.VM
	for i := range snapshot.VMs {
		if reportSubjectIDMatches(req, snapshot.VMs[i].ID) {
			vm = &snapshot.VMs[i]
			break
		}
	}
	if vm == nil {
		return
	}

	// Build resource info
	req.Resource = &reporting.ResourceInfo{
		Name:                  vm.Name,
		Status:                vm.Status,
		Node:                  vm.Node,
		Instance:              vm.Instance,
		Uptime:                vm.Uptime,
		OSName:                vm.OSName,
		OSVersion:             vm.OSVersion,
		IPAddresses:           vm.IPAddresses,
		CPUCores:              vm.CPUs,
		MemoryTotal:           vm.Memory.Total,
		MemoryMayIncludeCache: reportMemoryMayIncludeCache(vm.Memory, unifiedresources.GuestMemoryProxmoxVM),
		DiskTotal:             vm.Disk.Total,
		Tags:                  vm.Tags,
	}

	// Find alerts for this VM
	for _, alert := range snapshot.ActiveAlerts {
		if reportSubjectIDMatches(req, alert.ResourceID) {
			req.Alerts = append(req.Alerts, reportActiveAlertInfo(alert))
		}
	}
	for _, resolved := range snapshot.RecentlyResolved {
		if reportSubjectIDMatches(req, resolved.ResourceID) &&
			resolved.ResolvedTime.After(start) && resolved.ResolvedTime.Before(end) {
			req.Alerts = append(req.Alerts, reportResolvedAlertInfo(resolved))
		}
	}

	// Backups are sourced from the recovery store so the report stays platform-agnostic.
	// Fall back to legacy state backups only when the recovery manager isn't configured.
	if backups := h.listBackupsForReport(ctx, orgID, req.ResourceID, start, end); len(backups) > 0 {
		req.Backups = append(req.Backups, backups...)
	} else {
		for _, backup := range snapshot.LegacyBackups.StorageBackups {
			if backup.VMID == vm.VMID && backup.Node == vm.Node {
				req.Backups = append(req.Backups, reporting.BackupInfo{
					Type:      "vzdump",
					Storage:   backup.Storage,
					Timestamp: backup.Time,
					Size:      backup.Size,
					Protected: backup.Protected,
					VolID:     backup.Volid,
				})
			}
		}
	}
}

// multiReportResourceEntry represents a single resource in a multi-report request body.
type multiReportResourceEntry struct {
	ResourceType string `json:"resourceType"`
	ResourceID   string `json:"resourceId"`
}

// multiReportRequestBody is the JSON body for multi-resource report generation.
type multiReportRequestBody struct {
	Resources  []multiReportResourceEntry `json:"resources"`
	Format     string                     `json:"format"`
	Start      string                     `json:"start"`
	End        string                     `json:"end"`
	Title      string                     `json:"title"`
	MetricType string                     `json:"metricType"`
}

type generatedMultiReport struct {
	Data          []byte
	ContentType   string
	Filename      string
	Format        reporting.ReportFormat
	Start         time.Time
	End           time.Time
	ResourceCount int
	DataState     string
	DataMessage   string
}

type reportingRequestError struct {
	status  int
	code    string
	message string
}

func (e *reportingRequestError) Error() string {
	if e == nil {
		return ""
	}
	return e.message
}

func writeReportingRequestError(w http.ResponseWriter, err error) bool {
	var reqErr *reportingRequestError
	if !errors.As(err, &reqErr) {
		return false
	}
	writeErrorResponse(w, reqErr.status, reqErr.code, reqErr.message, nil)
	return true
}

func (h *ReportingHandlers) generateMultiReportFromBody(ctx context.Context, body multiReportRequestBody, now time.Time) (generatedMultiReport, error) {
	engine := reporting.GetEngine()
	if engine == nil {
		return generatedMultiReport{}, &reportingRequestError{
			status:  http.StatusInternalServerError,
			code:    "engine_unavailable",
			message: "Reporting engine not initialized",
		}
	}

	definition := performanceReportDefinition()
	if len(body.Resources) == 0 {
		return generatedMultiReport{}, &reportingRequestError{
			status:  http.StatusBadRequest,
			code:    "no_resources",
			message: "At least one resource is required",
		}
	}
	if len(body.Resources) > definition.MultiResourceMax {
		return generatedMultiReport{}, &reportingRequestError{
			status:  http.StatusBadRequest,
			code:    "too_many_resources",
			message: fmt.Sprintf("Maximum %d resources allowed", definition.MultiResourceMax),
		}
	}

	format, err := normalizePerformanceReportFormat(body.Format, definition)
	if err != nil {
		return generatedMultiReport{}, &reportingRequestError{status: http.StatusBadRequest, code: "invalid_format", message: err.Error()}
	}
	metricType, title, err := normalizePerformanceReportOptionalFields(definition, body.MetricType, body.Title)
	if err != nil {
		code := "invalid_metric_type"
		var validationErr *reportingValidationError
		if errors.As(err, &validationErr) && validationErr.code != "" {
			code = validationErr.code
		}
		return generatedMultiReport{}, &reportingRequestError{status: http.StatusBadRequest, code: code, message: err.Error()}
	}

	start, end, err := normalizePerformanceReportTimeRange(definition, body.Start, body.End, now)
	if err != nil {
		return generatedMultiReport{}, &reportingRequestError{status: http.StatusBadRequest, code: "invalid_time_range", message: err.Error()}
	}

	orgID := GetOrgID(ctx)
	multiReq := reporting.MultiReportRequest{
		OrgID:      orgID,
		Format:     format,
		Start:      start,
		End:        end,
		Title:      title,
		MetricType: metricType,
		Branding:   h.resolveReportBranding(ctx),
	}

	snapshot, hasSnapshot := h.getReportingEnrichmentSnapshot(ctx, orgID)
	if !hasSnapshot {
		return generatedMultiReport{}, &reportingRequestError{
			status:  http.StatusServiceUnavailable,
			code:    "inventory_unavailable",
			message: "Resource inventory for this organization is not available",
		}
	}
	for _, res := range body.Resources {
		if !validResourceID.MatchString(res.ResourceType) || len(res.ResourceType) > 64 {
			return generatedMultiReport{}, &reportingRequestError{
				status:  http.StatusBadRequest,
				code:    "invalid_resource_type",
				message: fmt.Sprintf("Invalid resourceType: %s", res.ResourceType),
			}
		}
		if !validResourceID.MatchString(res.ResourceID) || len(res.ResourceID) > 128 {
			return generatedMultiReport{}, &reportingRequestError{
				status:  http.StatusBadRequest,
				code:    "invalid_resource_id",
				message: fmt.Sprintf("Invalid resourceId: %s", res.ResourceID),
			}
		}
		resourceType, err := normalizeReportResourceType(res.ResourceType)
		if err != nil {
			return generatedMultiReport{}, &reportingRequestError{status: http.StatusBadRequest, code: "invalid_resource_type", message: err.Error()}
		}

		if !reportSubjectInInventory(res.ResourceID, snapshot) {
			return generatedMultiReport{}, &reportingRequestError{
				status:  http.StatusNotFound,
				code:    "resource_not_found",
				message: fmt.Sprintf("Resource not found in this organization: %s", res.ResourceID),
			}
		}

		req := reporting.MetricReportRequest{
			OrgID:        orgID,
			ResourceType: resourceType,
			ResourceID:   res.ResourceID,
			MetricType:   metricType,
			Start:        start,
			End:          end,
			Format:       format,
			Title:        title,
			Branding:     multiReq.Branding,
		}
		h.enrichReportRequest(ctx, orgID, &req, snapshot, start, end)
		multiReq.Resources = append(multiReq.Resources, req)
	}

	_, fleetNarrator, findings := h.resolveNarrator(ctx)
	multiReq.FleetNarrator = fleetNarrator
	multiReq.FindingsProvider = findings

	data, contentType, err := engine.GenerateMulti(multiReq)
	if err != nil {
		return generatedMultiReport{}, &reportingRequestError{
			status:  http.StatusInternalServerError,
			code:    "generation_failed",
			message: "Failed to generate multi-resource report",
		}
	}

	log.Info().
		Str("event", "reporting.fleet.generated").
		Str("org_id", orgID).
		Str("format", string(format)).
		Str("range", rangeLabel(start, end)).
		Int("resource_count", len(multiReq.Resources)).
		Bool("ai_configured", fleetNarrator != nil).
		Bool("findings_configured", findings != nil).
		Int("bytes", len(data)).
		Time("window_start", start).
		Time("window_end", end).
		Msg("Reporting: fleet report generated")

	return generatedMultiReport{
		Data:          data,
		ContentType:   contentType,
		Filename:      definition.MultiAttachmentFilename(now.UTC(), format),
		Format:        format,
		Start:         start,
		End:           end,
		ResourceCount: len(multiReq.Resources),
	}, nil
}

// HandleGenerateMultiReport generates a multi-resource report.
func (h *ReportingHandlers) HandleGenerateMultiReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, ok := decodeReportingRequestBody[multiReportRequestBody](w, r)
	if !ok {
		return
	}

	report, err := h.generateMultiReportFromBody(r.Context(), body, time.Now())
	if err != nil {
		if !writeReportingRequestError(w, err) {
			writeErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to generate multi-resource report", nil)
		}
		return
	}

	w.Header().Set("Content-Type", report.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", report.Filename))
	written, writeErr := w.Write(report.Data)
	h.recordReportingDownload(r, config.ReportScheduleKindResources, written, writeErr, len(report.Data))
}

// enrichContainerReport adds container-specific data to the report request
func (h *ReportingHandlers) enrichContainerReport(ctx context.Context, orgID string, req *reporting.MetricReportRequest, snapshot reportingEnrichmentSnapshot, start, end time.Time) {
	// Find the container
	var ct *models.Container
	for i := range snapshot.Containers {
		if reportSubjectIDMatches(req, snapshot.Containers[i].ID) {
			ct = &snapshot.Containers[i]
			break
		}
	}
	if ct == nil {
		return
	}

	// Build resource info
	req.Resource = &reporting.ResourceInfo{
		Name:                  ct.Name,
		Status:                ct.Status,
		Node:                  ct.Node,
		Instance:              ct.Instance,
		Uptime:                ct.Uptime,
		OSName:                ct.OSName,
		IPAddresses:           ct.IPAddresses,
		CPUCores:              ct.CPUs,
		MemoryTotal:           ct.Memory.Total,
		MemoryMayIncludeCache: reportMemoryMayIncludeCache(ct.Memory, unifiedresources.GuestMemoryProxmoxContainer),
		DiskTotal:             ct.Disk.Total,
		Tags:                  ct.Tags,
	}

	// Find alerts for this container
	for _, alert := range snapshot.ActiveAlerts {
		if reportSubjectIDMatches(req, alert.ResourceID) {
			req.Alerts = append(req.Alerts, reportActiveAlertInfo(alert))
		}
	}
	for _, resolved := range snapshot.RecentlyResolved {
		if reportSubjectIDMatches(req, resolved.ResourceID) &&
			resolved.ResolvedTime.After(start) && resolved.ResolvedTime.Before(end) {
			req.Alerts = append(req.Alerts, reportResolvedAlertInfo(resolved))
		}
	}

	// Backups are sourced from the recovery store so the report stays platform-agnostic.
	// Fall back to legacy state backups only when the recovery manager isn't configured.
	if backups := h.listBackupsForReport(ctx, orgID, req.ResourceID, start, end); len(backups) > 0 {
		req.Backups = append(req.Backups, backups...)
	} else {
		for _, backup := range snapshot.LegacyBackups.StorageBackups {
			if backup.VMID == ct.VMID && backup.Node == ct.Node {
				req.Backups = append(req.Backups, reporting.BackupInfo{
					Type:      "vzdump",
					Storage:   backup.Storage,
					Timestamp: backup.Time,
					Size:      backup.Size,
					Protected: backup.Protected,
					VolID:     backup.Volid,
				})
			}
		}
	}
}
