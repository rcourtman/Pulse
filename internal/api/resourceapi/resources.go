package resourceapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/apicontext"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"
)

// QueryService provides HTTP handlers for the unified resource API.
type QueryService struct {
	cfg *config.Config
	// storeLifecycle prevents eviction from overtaking in-flight constructors.
	storeLifecycle sync.RWMutex
	storeOpening   singleflight.Group
	storeMu        sync.Mutex
	// openStore is an optional constructor seam, set only before serving requests.
	openStore     func(string, string) (unified.ResourceStore, error)
	stores        map[string]unified.ResourceStore
	cacheMu       sync.Mutex
	registryCache map[string]registryCacheEntry
	// buildLocks holds one lock per organization, so requests that arrive
	// together share one registry build. Guarded by cacheMu; a build lock is
	// never taken while holding cacheMu.
	buildLocks          map[string]*sync.Mutex
	supplementalMu      sync.RWMutex
	supplementalRecords map[unified.DataSource]SupplementalRecordsProvider
	providerMu          sync.RWMutex
	providerGeneration  uint64
	stateProvider       SnapshotProvider
	tenantStateProvider TenantStateProvider
	tenantStorage       func(orgID string) bool
	actionAvailability  actionlifecycle.AvailabilityChecker
}

// SnapshotProvider supplies the legacy monitoring snapshot used while callers
// migrate to the canonical unified-resource snapshot contract.
type SnapshotProvider = models.SnapshotProvider

// ActiveAlertsProvider supplies active alerts without cloning the full
// monitoring state snapshot when implemented by a StateProvider.
type ActiveAlertsProvider interface {
	ActiveAlertsSnapshot() []models.Alert
}

// TenantStateProvider is the tenant-scoped resource read contract.
type TenantStateProvider interface {
	UnifiedReadStateForTenant(orgID string) unified.ReadState
	UnifiedResourceSnapshotForTenant(orgID string) ([]unified.Resource, time.Time)
}

// TenantResourceHealthAlertProvider is the optional tenant-safe alert slice
// used to decorate resource responses with canonical fleet posture.
type TenantResourceHealthAlertProvider interface {
	ResourceHealthAlertsForTenant(orgID string) []unified.ResourceHealthAlert
}

// UnifiedResourceSnapshotProvider supplies a canonical unified-resource seed
// and freshness marker for the default tenant.
type UnifiedResourceSnapshotProvider interface {
	UnifiedResourceSnapshot() ([]unified.Resource, time.Time)
}

// UnifiedResourceSnapshotWithStaleThresholdsProvider supplies the default
// tenant's unified-resource seed with the stale thresholds the seed's registry
// judged its sightings by (nil: the registry defaults). The registry rebuilt
// from the seed runs its own stale pass, merges and presentation coalesce,
// which must judge by the same thresholds or a source the monitor calls
// current between configured polls reads stale here.
type UnifiedResourceSnapshotWithStaleThresholdsProvider interface {
	UnifiedResourceSnapshotWithStaleThresholds() ([]unified.Resource, time.Time, map[unified.DataSource]time.Duration)
}

// TenantUnifiedResourceSnapshotWithStaleThresholdsProvider is the
// tenant-scoped form of UnifiedResourceSnapshotWithStaleThresholdsProvider.
type TenantUnifiedResourceSnapshotWithStaleThresholdsProvider interface {
	UnifiedResourceSnapshotWithStaleThresholdsForTenant(orgID string) ([]unified.Resource, time.Time, map[unified.DataSource]time.Duration)
}

// RegistryProvenance describes whether a built resource registry carries
// affirmative monitor provenance, reflects mock or transitioning data, or came
// from an unresolved monitor. Live-only telemetry requires affirmative live
// provenance without altering API responses for legacy providers.
type RegistryProvenance struct {
	MockMode           bool
	MonitorUnavailable bool
	ProvenanceVerified bool
}

// LiveTelemetryEligible reports whether the registry reflects a
// provenance-verified, settled, live, resolved monitor snapshot.
func (p RegistryProvenance) LiveTelemetryEligible() bool {
	return p.ProvenanceVerified && !p.MockMode && !p.MonitorUnavailable
}

type UnifiedResourceSnapshotWithStaleThresholdsAndProvenanceProvider interface {
	UnifiedResourceSnapshotWithStaleThresholdsAndProvenance() ([]unified.Resource, time.Time, map[unified.DataSource]time.Duration, bool)
}

type TenantUnifiedResourceSnapshotWithStaleThresholdsAndProvenanceProvider interface {
	UnifiedResourceSnapshotWithStaleThresholdsAndProvenanceForTenant(orgID string) ([]unified.Resource, time.Time, map[unified.DataSource]time.Duration, bool, bool)
}

// UnifiedResourceSnapshotVersionProvider answers, without copying the estate,
// which freshness and stale thresholds a provenance-verified live snapshot
// would carry now. ok is false when only a full snapshot can tell.
type UnifiedResourceSnapshotVersionProvider interface {
	UnifiedResourceSnapshotVersion() (lastUpdate time.Time, staleThresholds map[unified.DataSource]time.Duration, ok bool)
}

// TenantUnifiedResourceSnapshotVersionProvider is the tenant-scoped form.
type TenantUnifiedResourceSnapshotVersionProvider interface {
	UnifiedResourceSnapshotVersionForTenant(orgID string) (lastUpdate time.Time, staleThresholds map[unified.DataSource]time.Duration, ok bool)
}

type registrySeed struct {
	snapshot           models.StateSnapshot
	resources          []unified.Resource
	lastUpdate         time.Time
	unifiedSource      bool
	mockMode           bool
	monitorUnavailable bool
	provenanceVerified bool
	// staleThresholds are those the seed's registry judged it by; nil
	// means the registry defaults.
	staleThresholds map[unified.DataSource]time.Duration
}

// SupplementalRecordsProvider provides out-of-band ingest records for a specific source.
type SupplementalRecordsProvider interface {
	GetCurrentRecords() []unified.IngestRecord
}

// TenantSupplementalRecordsProvider is an optional interface for providers that can scope
// supplemental records to a specific organization. This prevents cross-tenant leakage when
// Pulse runs in multi-tenant mode.
//
// Providers that do not implement this interface will be treated as "global"/legacy and
// their records will be ingested into every tenant registry.
type TenantSupplementalRecordsProvider interface {
	GetCurrentRecordsForOrg(orgID string) []unified.IngestRecord
}

// SupplementalSnapshotSourceOwner is an optional interface for providers that
// own source-native resource ingestion and want matching legacy snapshot slices
// suppressed during registry construction.
type SupplementalSnapshotSourceOwner interface {
	SnapshotOwnedSources() []unified.DataSource
}

// TenantSupplementalSnapshotSourceOwner is the tenant-aware variant of
// SupplementalSnapshotSourceOwner.
type TenantSupplementalSnapshotSourceOwner interface {
	SnapshotOwnedSourcesForOrg(orgID string) []unified.DataSource
}

// NewQueryService creates a unified resource query and storage service.
func NewQueryService(cfg *config.Config) *QueryService {
	return &QueryService{
		cfg:                 cfg,
		stores:              make(map[string]unified.ResourceStore),
		registryCache:       make(map[string]registryCacheEntry),
		supplementalRecords: make(map[unified.DataSource]SupplementalRecordsProvider),
	}
}

// SetStateProvider sets (or clears when nil) the state provider for on-demand
// population and invalidates cached registries so a retired monitor cannot stay
// certified across reload.
func (h *QueryService) SetStateProvider(provider SnapshotProvider) {
	h.providerMu.Lock()
	h.stateProvider = provider
	h.providerGeneration++
	h.providerMu.Unlock()

	h.cacheMu.Lock()
	h.registryCache = make(map[string]registryCacheEntry)
	h.cacheMu.Unlock()
}

// SetTenantStateProvider sets (or clears when nil) the tenant-aware provider
// and invalidates cached registries.
func (h *QueryService) SetTenantStateProvider(provider TenantStateProvider) {
	h.providerMu.Lock()
	h.tenantStateProvider = provider
	h.providerGeneration++
	h.providerMu.Unlock()

	h.cacheMu.Lock()
	h.registryCache = make(map[string]registryCacheEntry)
	h.cacheMu.Unlock()
}

// SetTenantStorageGate sets who decides that an organization's store may be
// opened. Opening one creates its directory, so a request still running when
// the organization is deleted must not open it again.
func (h *QueryService) SetTenantStorageGate(accepts func(orgID string) bool) {
	h.providerMu.Lock()
	h.tenantStorage = accepts
	h.providerMu.Unlock()
}

// SetActionAvailabilityChecker configures the read-only projection of action
// readiness onto resource responses. Mutation lifecycle ownership remains in
// the API composition layer.
func (h *QueryService) SetActionAvailabilityChecker(checker actionlifecycle.AvailabilityChecker) {
	h.providerMu.Lock()
	h.actionAvailability = checker
	h.providerMu.Unlock()
}

func (h *QueryService) currentProviders() (SnapshotProvider, TenantStateProvider, uint64) {
	h.providerMu.RLock()
	defer h.providerMu.RUnlock()
	return h.stateProvider, h.tenantStateProvider, h.providerGeneration
}

func (h *QueryService) currentProviderGeneration() uint64 {
	h.providerMu.RLock()
	defer h.providerMu.RUnlock()
	return h.providerGeneration
}

// SetSupplementalRecordsProvider configures additional records for a source.
func (h *QueryService) SetSupplementalRecordsProvider(source unified.DataSource, provider SupplementalRecordsProvider) {
	h.supplementalMu.Lock()
	if h.supplementalRecords == nil {
		h.supplementalRecords = make(map[unified.DataSource]SupplementalRecordsProvider)
	}
	if provider == nil {
		delete(h.supplementalRecords, source)
	} else {
		h.supplementalRecords[source] = provider
	}
	h.supplementalMu.Unlock()

	// Provider changes alter ingestion inputs; advance provider generation and
	// clear cached registries so an in-flight build cannot republish stale data.
	h.providerMu.Lock()
	h.providerGeneration++
	h.providerMu.Unlock()

	h.cacheMu.Lock()
	h.registryCache = make(map[string]registryCacheEntry)
	h.cacheMu.Unlock()
}

// HandleListResources handles GET /api/resources.
func (h *QueryService) HandleListResources(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	sharedResources, registry, err := h.sharedPresentationResources(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	// Filters, facets and structural aggregations only read the shared
	// generation. Decorate a request-owned page below, not the entire fleet.
	allResources := sharedResources
	var filters listFilters
	if r.URL.RawQuery == "" {
		filters = defaultListFilters()
	} else {
		query := r.URL.Query()
		if problem := listQueryProblem(query); problem != "" {
			http.Error(w, problem, http.StatusBadRequest)
			return
		}
		filters = parseListFiltersFromValues(query)
	}

	facetFilters := filters
	// Type facets drive evidence-gated workflow navigation. They must honor the
	// rest of the request scope (especially source and excludeSource) while
	// ignoring the active route's type selection, otherwise a storage-only
	// query could never prove that an Images or Networks workflow also exists.
	facetFilters.types = nil
	var facets ResourceListFacets
	if facetFilters.isUnfiltered() {
		facets = h.sharedUnfilteredResourceListFacets(orgID, registry, allResources)
	} else {
		facets = buildResourceListFacets(allResources, facetFilters)
	}

	var paged []unified.Resource
	var meta ResourcesMeta
	if isDefaultNameSort(filters.sortField) && filters.sortOrder == "asc" {
		nameOrder := h.sharedPresentationNameOrder(orgID, registry, allResources)
		if filters.isUnfiltered() {
			start, end, pageMeta := paginateBounds(len(nameOrder), filters.page, filters.limit)
			meta = pageMeta
			paged = materializeIndexedResources(allResources, nameOrder[start:end])
		} else {
			matched := filterResourceIndicesFromOrder(allResources, nameOrder, filters)
			start, end, pageMeta := paginateBounds(len(matched), filters.page, filters.limit)
			meta = pageMeta
			paged = materializeIndexedResources(allResources, matched[start:end])
		}
	} else {
		var indices []int
		if filters.isUnfiltered() {
			indices = make([]int, len(allResources))
			for i := range indices {
				indices[i] = i
			}
		} else {
			indices = filterResourceIndices(allResources, filters)
		}
		sortResourceIndices(allResources, indices, filters.sortField, filters.sortOrder)
		start, end, pageMeta := paginateBounds(len(indices), filters.page, filters.limit)
		meta = pageMeta
		paged = materializeIndexedResources(allResources, indices[start:end])
	}

	// Health and action readiness remain live per request, including when the
	// registry and its structural counts are unchanged. Neither participates
	// in filtering, ordering, facets or the structural aggregation contract.
	healthAlerts := unified.BindResourceHealthAlertOwners(h.resourceHealthAlerts(orgID), registry)
	unified.AttachResourceHealthInPlace(paged, healthAlerts, time.Now().UTC())
	h.applyActionAvailability(r.Context(), paged)
	attachDiscoveryTargets(paged)
	attachMetricsTargets(paged, registry)
	unified.RefreshCanonicalMetadataInPlace(paged)
	pruneResourcesForListResponse(paged)

	// Build aggregations from the same presentation resource set returned by
	// the list, so top-level host coalescing cannot drift between counts and rows.
	stats := h.sharedResourceContractStats(orgID, registry, allResources)

	applyResourceContractTypes(paged)

	response := EmptyResourcesResponse()
	response.Data = paged
	response.Meta = meta
	response.Aggregations = stats
	response.Facets = facets

	writeResourceList(w, response)
}

// ResourceHealthAlerts returns the current org-scoped active alert summaries
// used to evaluate live unified resource health verdicts. Bind them to the
// registry the evaluated resources came from before attaching health.
func (h *QueryService) ResourceHealthAlerts(orgID string) []unified.ResourceHealthAlert {
	return h.resourceHealthAlerts(orgID)
}

func (h *QueryService) resourceHealthAlerts(orgID string) []unified.ResourceHealthAlert {
	stateProvider, tenantStateProvider, _ := h.currentProviders()
	if provider, ok := tenantStateProvider.(TenantResourceHealthAlertProvider); ok {
		return provider.ResourceHealthAlertsForTenant(orgID)
	}
	if orgID != "" && orgID != "default" {
		return nil
	}
	if stateProvider == nil {
		return nil
	}
	var alerts []models.Alert
	if provider, ok := stateProvider.(ActiveAlertsProvider); ok {
		alerts = provider.ActiveAlertsSnapshot()
	} else {
		alerts = stateProvider.ReadSnapshot().ActiveAlerts
	}
	return unified.ResourceHealthAlertsFromActive(alerts)
}

// HandleStorageSummary handles GET /api/resources/storage-summary.
func (h *QueryService) HandleStorageSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if problem := listQueryProblem(r.URL.Query()); problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	resources, _, err := h.sharedRawResources(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	filters := parseListFilters(r)
	storageSubjects := make([]unified.Resource, 0, len(resources))
	for _, resource := range resources {
		if !isStorageSummaryResource(resource) {
			continue
		}
		storageSubjects = append(storageSubjects, resource)
	}
	storageSubjects = applyFilters(storageSubjects, filters)

	response := buildStorageSummaryResponse(storageSubjects)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// HandleStorageIncidents handles GET /api/resources/storage-incidents.
func (h *QueryService) HandleStorageIncidents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if problem := listQueryProblem(r.URL.Query()); problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	resources, _, err := h.sharedRawResources(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	filters := parseListFilters(r)
	incidentSubjects := make([]unified.Resource, 0, len(resources))
	for _, resource := range resources {
		if !isStorageSummaryResource(resource) || resource.IncidentCount == 0 {
			continue
		}
		incidentSubjects = append(incidentSubjects, resource)
	}
	incidentSubjects = applyFilters(incidentSubjects, filters)

	response := buildStorageIncidentsResponse(incidentSubjects)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// pruneResourcesForListResponse removes heavy, platform-specific fields that would bloat
// the list response. Detail drawers can fetch full payloads via GET /api/resources/{id}.
func pruneResourcesForListResponse(resources []unified.Resource) {
	for i := range resources {
		pruneResourceForListResponse(&resources[i])
	}
}

func pruneResourceForListResponse(resource *unified.Resource) {
	if resource == nil {
		return
	}

	// PMG domain stats can be very large; keep summary-only in list.
	// Clone before clearing: the PMG struct is reachable through the shared
	// per-generation resource cache, and writing through the pointer would
	// corrupt it for every other request.
	if resource.PMG != nil {
		pruned := *resource.PMG
		pruned.RelayDomains = nil
		pruned.DomainStats = nil
		pruned.DomainStatsAsOf = time.Time{}
		resource.PMG = &pruned
	}
}

// HandleGetResource handles GET /api/resources/{id}.
func (h *QueryService) HandleGetResource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	presentation, registry, err := h.sharedPresentationResources(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	resourceID := strings.TrimPrefix(r.URL.Path, "/api/resources/")
	resourceID = strings.TrimSuffix(resourceID, "/")
	resourceID = unified.CanonicalResourceID(resourceID)
	if resourceID == "" {
		http.Error(w, "Resource ID required", http.StatusBadRequest)
		return
	}

	// The row's nested data is shared with other requests; the decoration
	// below writes only top-level fields, as it does for a list page.
	resource, _, ok := presentationResourceIn(presentation, registry, resourceID)
	if !ok {
		http.Error(w, "Resource not found", http.StatusNotFound)
		return
	}

	resourceCopy := *resource
	resourceCopies := []unified.Resource{resourceCopy}
	h.applyActionAvailability(r.Context(), resourceCopies)
	resourceCopy = resourceCopies[0]
	attachDiscoveryTarget(&resourceCopy)
	attachMetricsTarget(&resourceCopy, registry)
	unified.RefreshCanonicalMetadata(&resourceCopy)
	resourceCopy.Type = resourceContractType(resourceCopy)

	writeResourceJSON(w, resourceCopy)
}

func (h *QueryService) applyActionAvailability(ctx context.Context, resources []unified.Resource) {
	actionlifecycle.ProjectActionAvailability(ctx, h.actionAvailability, resources)
}

func presentationResourcesFromRegistry(registry *unified.ResourceRegistry) []unified.Resource {
	if registry == nil {
		return nil
	}
	return registry.ListForPresentation()
}

func presentationResourceByID(registry *unified.ResourceRegistry, resourceID string) (*unified.Resource, bool) {
	resource, _, ok := presentationResourceByReference(registry, resourceID)
	return resource, ok
}

// PresentationResourceByID resolves a resource through the canonical
// presentation identity map used by list and detail handlers.
func PresentationResourceByID(registry *unified.ResourceRegistry, resourceID string) (*unified.Resource, bool) {
	return presentationResourceByID(registry, resourceID)
}

func presentationResourceByReference(registry *unified.ResourceRegistry, ref string) (*unified.Resource, string, bool) {
	return presentationResourceIn(nil, registry, ref)
}

// presentationResourceIn resolves a reference against presentation, the
// registry's presentation list, or lists the registry when it is nil.
func presentationResourceIn(presentation []unified.Resource, registry *unified.ResourceRegistry, ref string) (*unified.Resource, string, bool) {
	ref = unified.CanonicalResourceID(ref)
	if ref == "" || registry == nil {
		return nil, "", false
	}

	rawResource, resolvedID, ok := registry.GetByReference(ref)
	if !ok {
		return nil, "", false
	}
	if presentation == nil {
		presentation = presentationResourcesFromRegistry(registry)
	}
	for i := range presentation {
		if unified.CanonicalResourceID(presentation[i].ID) == resolvedID {
			resourceCopy := presentation[i]
			return &resourceCopy, resolvedID, true
		}
	}

	return rawResource, resolvedID, true
}

// PresentationResourceByReference resolves canonical IDs and accepted aliases
// through the same presentation identity map as the resource API.
func PresentationResourceByReference(registry *unified.ResourceRegistry, ref string) (*unified.Resource, string, bool) {
	return presentationResourceByReference(registry, ref)
}

type resourceFacetCountsResponse = unified.ResourceFacetCounts

type resourceFacetBundleResponse struct {
	ResourceID    string                         `json:"resourceId"`
	Capabilities  []unified.ResourceCapability   `json:"capabilities,omitempty"`
	Relationships []unified.ResourceRelationship `json:"relationships,omitempty"`
	RecentChanges []unified.ResourceChange       `json:"recentChanges"`
	Counts        resourceFacetCountsResponse    `json:"counts"`
}

// registryResource reads a sub-resource owner by its ID, or by any other
// reference GET /api/resources/{id} accepts, and returns the ID it is stored
// under. An exact ID wins, so a row the reader named is the row it gets.
func registryResource(registry *unified.ResourceRegistry, ref string) (*unified.Resource, string, bool) {
	if resource, ok := registry.Get(ref); ok {
		return resource, ref, true
	}
	return registry.GetByReference(ref)
}

// nonNilChanges keeps an empty history an empty JSON array, not null.
func nonNilChanges(changes []unified.ResourceChange) []unified.ResourceChange {
	if changes == nil {
		return []unified.ResourceChange{}
	}
	return changes
}

type resourceTimelineQueryOptions struct {
	since   time.Time
	limit   int
	filters unified.ResourceChangeFilters
}

func parseResourceTimelineQuery(r *http.Request, defaultLimit int, includeRelated bool) (resourceTimelineQueryOptions, string) {
	query := resourceTimelineQueryOptions{
		limit: defaultLimit,
	}

	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		parsed, parseErr := time.Parse(time.RFC3339, raw)
		if parseErr != nil {
			return query, "Invalid since value"
		}
		query.since = parsed.UTC()
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed <= 0 {
			return query, "Invalid limit value"
		}
		query.limit = parsed
	}

	filters, err := unified.ParseResourceChangeFilters(r.URL.Query()["kind"], r.URL.Query()["sourceType"], r.URL.Query()["sourceAdapter"])
	if err != nil {
		return query, err.Error()
	}
	if includeRelated {
		filters.IncludeRelated = true
	}
	query.filters = filters
	return query, ""
}

// HandleResourceRoutes dispatches nested resource routes.
func (h *QueryService) HandleResourceRoutes(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSuffix(r.URL.Path, "/") == "/api/resources/timeline" {
		h.HandleListResourceTimeline(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/facets") {
		h.HandleGetResourceFacets(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/timeline") {
		h.HandleGetResourceTimeline(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/children") {
		h.HandleGetChildren(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/metrics") {
		h.HandleGetMetrics(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/link") {
		h.HandleLink(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/unlink") {
		h.HandleUnlink(w, r)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/report-merge") {
		h.HandleReportMerge(w, r)
		return
	}
	h.HandleGetResource(w, r)
}

// HandleGetResourceFacets handles GET /api/resources/{id}/facets.
func (h *QueryService) HandleGetResourceFacets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	registry, err := h.buildRegistry(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}
	store, err := h.getStore(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	resourceID := strings.TrimPrefix(r.URL.Path, "/api/resources/")
	resourceID = strings.TrimSuffix(resourceID, "/facets")
	resourceID = strings.TrimSuffix(resourceID, "/")
	resourceID = unified.CanonicalResourceID(resourceID)
	if resourceID == "" {
		http.Error(w, "Resource ID required", http.StatusBadRequest)
		return
	}

	resource, resourceID, ok := registryResource(registry, resourceID)
	if !ok {
		http.Error(w, "Resource not found", http.StatusNotFound)
		return
	}

	timelineQuery, parseError := parseResourceTimelineQuery(r, 25, true)
	if parseError != "" {
		http.Error(w, parseError, http.StatusBadRequest)
		return
	}
	since := timelineQuery.since
	limit := timelineQuery.limit
	filters := timelineQuery.filters

	recentChanges, err := store.GetRecentChangesFiltered(resourceID, since, limit, filters)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}
	changeCount, err := store.CountRecentChangesFiltered(resourceID, since, filters)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}
	changeKindCounts, err := store.CountRecentChangesByKindFiltered(resourceID, since, filters)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}
	sourceTypeCounts, err := store.CountRecentChangesBySourceTypeFiltered(resourceID, since, filters)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}
	sourceAdapterCounts, err := store.CountRecentChangesBySourceAdapterFiltered(resourceID, since, filters)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resourceFacetBundleResponse{
		ResourceID:    resourceID,
		Capabilities:  append([]unified.ResourceCapability(nil), resource.Capabilities...),
		Relationships: unified.ResourceRelationshipsWithCanonicalParent(*resource),
		RecentChanges: nonNilChanges(recentChanges),
		Counts: resourceFacetCountsResponse{
			RecentChanges:              changeCount,
			RecentChangeKinds:          changeKindCounts,
			RecentChangeSourceTypes:    sourceTypeCounts,
			RecentChangeSourceAdapters: sourceAdapterCounts,
		},
	})
}

// HandleGetChildren handles GET /api/resources/{id}/children.
func (h *QueryService) HandleGetChildren(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	registry, err := h.buildRegistry(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/resources/")
	path = strings.TrimSuffix(path, "/children")
	path = strings.TrimSuffix(path, "/")
	path = unified.CanonicalResourceID(path)
	if path == "" {
		http.Error(w, "Resource ID required", http.StatusBadRequest)
		return
	}

	_, parentID, ok := registryResource(registry, path)
	if !ok {
		http.Error(w, "Resource not found", http.StatusNotFound)
		return
	}

	children := registry.GetChildren(parentID)
	sort.Slice(children, func(i, j int) bool {
		return unified.CompareResourcesByCanonicalName(children[i], children[j]) < 0
	})
	attachDiscoveryTargets(children)
	children = unified.RefreshCanonicalMetadataSlice(children)
	applyResourceContractTypes(children)
	if children == nil {
		children = []unified.Resource{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"data":  children,
		"count": len(children),
	})
}

// HandleGetMetrics handles GET /api/resources/{id}/metrics.
func (h *QueryService) HandleGetMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	registry, err := h.buildRegistry(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/resources/")
	path = strings.TrimSuffix(path, "/metrics")
	path = strings.TrimSuffix(path, "/")
	path = unified.CanonicalResourceID(path)
	if path == "" {
		http.Error(w, "Resource ID required", http.StatusBadRequest)
		return
	}

	resource, _, ok := registryResource(registry, path)
	if !ok {
		http.Error(w, "Resource not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resource.Metrics)
}

// HandleListResourceTimeline handles GET /api/resources/timeline.
func (h *QueryService) HandleListResourceTimeline(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	store, err := h.getStore(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	resourceID := ""
	timelineQuery, parseError := parseResourceTimelineQuery(r, 100, false)
	if parseError != "" {
		http.Error(w, parseError, http.StatusBadRequest)
		return
	}
	since := timelineQuery.since
	limit := timelineQuery.limit
	filters := timelineQuery.filters

	changes, err := store.GetRecentChangesFiltered(resourceID, since, limit, filters)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}
	changeCount, err := store.CountRecentChangesFiltered(resourceID, since, filters)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"resourceId":    resourceID,
		"recentChanges": nonNilChanges(changes),
		"count":         changeCount,
	})
}

// HandleGetResourceTimeline handles GET /api/resources/{id}/timeline.
func (h *QueryService) HandleGetResourceTimeline(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	store, err := h.getStore(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	resourceID := strings.TrimPrefix(r.URL.Path, "/api/resources/")
	resourceID = strings.TrimSuffix(resourceID, "/timeline")
	resourceID = strings.TrimSuffix(resourceID, "/")
	resourceID = unified.CanonicalResourceID(resourceID)
	if resourceID == "" {
		http.Error(w, "Resource ID required", http.StatusBadRequest)
		return
	}

	timelineQuery, parseError := parseResourceTimelineQuery(r, 100, true)
	if parseError != "" {
		http.Error(w, parseError, http.StatusBadRequest)
		return
	}
	since := timelineQuery.since
	limit := timelineQuery.limit
	filters := timelineQuery.filters

	changes, err := store.GetRecentChangesFiltered(resourceID, since, limit, filters)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}
	changeCount, err := store.CountRecentChangesFiltered(resourceID, since, filters)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"resourceId":    resourceID,
		"recentChanges": nonNilChanges(changes),
		"count":         changeCount,
	})
}

// HandleStats handles GET /api/resources/stats.
func (h *QueryService) HandleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	allResources, registry, err := h.sharedPresentationResources(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	// Both aggregations are read-only over the shared list.
	stats := h.sharedResourceContractStats(orgID, registry, allResources)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

// maxResourceMutationRequestBytes bounds the link, unlink and report-merge
// bodies, which carry resource identifiers and a short operator note that is
// persisted.
const maxResourceMutationRequestBytes = 64 << 10

// HandleLink handles POST /api/resources/{id}/link.
func (h *QueryService) HandleLink(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	store, err := h.getStore(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/resources/")
	path = strings.TrimSuffix(path, "/link")
	path = strings.TrimSuffix(path, "/")
	path = unified.CanonicalResourceID(path)
	if path == "" {
		http.Error(w, "Resource ID required", http.StatusBadRequest)
		return
	}

	var payload struct {
		TargetID string `json:"targetId"`
		Reason   string `json:"reason"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxResourceMutationRequestBytes)).Decode(&payload); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	if payload.TargetID == "" {
		http.Error(w, "targetId required", http.StatusBadRequest)
		return
	}
	payload.TargetID = unified.CanonicalResourceID(payload.TargetID)

	link := unified.ResourceLink{
		ResourceA: path,
		ResourceB: payload.TargetID,
		PrimaryID: path,
		Reason:    payload.Reason,
		CreatedBy: getUserID(r),
		CreatedAt: time.Now().UTC(),
	}

	if err := store.AddLink(link); err != nil {
		if errors.Is(err, unified.ErrUnverifiedGuest) {
			http.Error(w, "Wait for Proxmox to confirm the guest identity before linking resources.", http.StatusConflict)
			return
		}
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}
	h.invalidateCache(orgID)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status":  "ok",
		"message": "Resources linked",
	})
}

// HandleUnlink handles POST /api/resources/{id}/unlink.
func (h *QueryService) HandleUnlink(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	store, err := h.getStore(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/resources/")
	path = strings.TrimSuffix(path, "/unlink")
	path = strings.TrimSuffix(path, "/")
	path = unified.CanonicalResourceID(path)
	if path == "" {
		http.Error(w, "Resource ID required", http.StatusBadRequest)
		return
	}

	var payload struct {
		TargetID string `json:"targetId"`
		Reason   string `json:"reason"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxResourceMutationRequestBytes)).Decode(&payload); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	if payload.TargetID == "" {
		http.Error(w, "targetId required", http.StatusBadRequest)
		return
	}
	payload.TargetID = unified.CanonicalResourceID(payload.TargetID)

	exclusion := unified.ResourceExclusion{
		ResourceA: path,
		ResourceB: payload.TargetID,
		Reason:    payload.Reason,
		CreatedBy: getUserID(r),
		CreatedAt: time.Now().UTC(),
	}

	if err := store.AddExclusion(exclusion); err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}
	h.invalidateCache(orgID)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status":  "ok",
		"message": "Resources unlinked",
	})
}

// HandleReportMerge handles POST /api/resources/{id}/report-merge.
func (h *QueryService) HandleReportMerge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	orgID := apicontext.OrgID(r.Context())
	store, err := h.getStore(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/resources/")
	path = strings.TrimSuffix(path, "/report-merge")
	path = strings.TrimSuffix(path, "/")
	path = unified.CanonicalResourceID(path)
	if path == "" {
		http.Error(w, "Resource ID required", http.StatusBadRequest)
		return
	}

	var payload struct {
		Sources []string `json:"sources"`
		Notes   string   `json:"notes"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxResourceMutationRequestBytes)).Decode(&payload); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	registry, err := h.buildRegistry(orgID)
	if err != nil {
		http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
		return
	}

	resource, ok := registry.Get(path)
	if !ok {
		http.Error(w, "Resource not found", http.StatusNotFound)
		return
	}

	// Two resources an operator linked can share every source (two agents),
	// so an applied link marks a merge too.
	linkFolds := registry.ManualLinkFolds(path)
	if len(resource.Sources) < 2 && len(linkFolds) == 0 {
		http.Error(w, "Resource is not merged", http.StatusBadRequest)
		return
	}

	sourceTargets := registry.SourceTargets(path)
	if len(sourceTargets) == 0 && len(linkFolds) == 0 {
		http.Error(w, "No source targets found", http.StatusBadRequest)
		return
	}

	filteredSources := make(map[string]struct{})
	for _, source := range payload.Sources {
		filteredSources[strings.ToLower(strings.TrimSpace(source))] = struct{}{}
	}
	selected := func(sources ...unified.DataSource) bool {
		if len(filteredSources) == 0 {
			return true
		}
		for _, source := range sources {
			if _, ok := filteredSources[strings.ToLower(string(source))]; ok {
				return true
			}
		}
		return false
	}

	reason := strings.TrimSpace(payload.Notes)
	if reason == "" {
		reason = "reported_incorrect_merge"
	}

	// An operator link that joins a member carrying a reported source to the
	// part that stays is undone by excluding the link's own pair, which
	// replaces the link in the store. A fold's sources span everything its
	// folded side took in, so the registry picks links by member instead
	// (ReportedManualLinkFolds). Identity merges are kept apart by excluding
	// the candidate ID each source's record takes when no match is allowed;
	// for a linked source that candidate names neither side of the link.
	type exclusionPair struct{ a, b string }
	pairs := make([]exclusionPair, 0, len(linkFolds)+len(sourceTargets))
	for _, fold := range unified.ReportedManualLinkFolds(path, linkFolds, selected) {
		pairs = append(pairs, exclusionPair{fold.HolderID, fold.FoldedID})
	}
	for _, target := range sourceTargets {
		if !selected(target.Source) || target.CandidateID == "" || target.CandidateID == path {
			continue
		}
		pairs = append(pairs, exclusionPair{path, target.CandidateID})
	}

	exclusionsAdded := 0
	seen := make(map[string]struct{})
	for _, pair := range pairs {
		key := pair.a + "|" + pair.b
		if pair.b < pair.a {
			key = pair.b + "|" + pair.a
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		exclusion := unified.ResourceExclusion{
			ResourceA: pair.a,
			ResourceB: pair.b,
			Reason:    reason,
			CreatedBy: getUserID(r),
			CreatedAt: time.Now().UTC(),
		}
		if err := store.AddExclusion(exclusion); err != nil {
			log.Error().
				Err(err).
				Str("orgID", orgID).
				Str("resourceID", path).
				Str("resourceA", pair.a).
				Str("resourceB", pair.b).
				Msg("Failed to add resource merge exclusion")
			http.Error(w, sanitizeError(err, "Internal server error"), http.StatusInternalServerError)
			return
		}
		exclusionsAdded += 1
	}

	if exclusionsAdded == 0 {
		http.Error(w, "No exclusions created", http.StatusBadRequest)
		return
	}

	log.Info().
		Str("orgID", orgID).
		Str("resourceID", path).
		Int("exclusionsAdded", exclusionsAdded).
		Str("userID", getUserID(r)).
		Strs("sources", payload.Sources).
		Msg("Reported resource merge issue")
	h.invalidateCache(orgID)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"status":     "ok",
		"message":    "Merge reported",
		"exclusions": exclusionsAdded,
	})
}

// buildRegistry constructs a registry for the current tenant.
func (h *QueryService) buildRegistry(orgID string) (*unified.ResourceRegistry, error) {
	registry, _, err := h.buildRegistryWithProvenance(orgID)
	return registry, err
}

func (h *QueryService) buildRegistryWithProvenance(orgID string) (*unified.ResourceRegistry, RegistryProvenance, error) {
	store, err := h.getStore(orgID)
	if err != nil {
		return nil, RegistryProvenance{}, err
	}
	key := cacheKey(orgID)
	buildLock := h.buildLock(key)

	// Most requests find the generation already built. Ask for its version
	// first: a full seed copies every resource only to compare one time.
	if version, ok := h.fencedRegistryVersion(orgID); ok {
		if registry, provenance, ok := h.cachedRegistry(key, version); ok {
			return registry, provenance, nil
		}
	}

	seed, err := h.fencedRegistrySeed(orgID)
	if err != nil {
		return nil, RegistryProvenance{}, err
	}
	if registry, provenance, ok := h.cachedRegistry(key, seed); ok {
		return registry, provenance, nil
	}

	// Pages of one listing are requested together. Without this lock each of
	// them ingested the whole estate when they arrived after a refresh.
	if !buildLock.TryLock() {
		buildLock.Lock()
		// The build this waited for can be newer than the seed. Read again
		// without the lock: reading a seed can publish into the monitor's store.
		buildLock.Unlock()
		if seed, err = h.fencedRegistrySeed(orgID); err != nil {
			return nil, RegistryProvenance{}, err
		}
		buildLock.Lock()
	}
	defer buildLock.Unlock()
	if registry, provenance, ok := h.cachedRegistry(key, seed); ok {
		return registry, provenance, nil
	}
	registry, provenance := h.buildSeededRegistry(orgID, key, store, seed)
	return registry, provenance, nil
}

// buildLock returns the lock that serializes one organization's registry and
// derived-list builds.
func (h *QueryService) buildLock(key string) *sync.Mutex {
	h.cacheMu.Lock()
	defer h.cacheMu.Unlock()
	lock := h.buildLocks[key]
	if lock == nil {
		lock = &sync.Mutex{}
		if h.buildLocks == nil {
			h.buildLocks = make(map[string]*sync.Mutex)
		}
		h.buildLocks[key] = lock
	}
	return lock
}

// fencedSeed is a registry seed with the mock-mode and provider generations
// that were current around its capture.
type fencedSeed struct {
	registrySeed
	providerGeneration uint64
	mockGeneration     uint64
	settled            bool
	mock               bool
}

func (h *QueryService) fencedRegistrySeed(orgID string) (fencedSeed, error) {
	genBefore := mock.ModeGeneration()
	mockBefore := mock.IsMockEnabled()
	seed, providerGeneration, err := h.registrySeed(orgID)
	mockAfter := mock.IsMockEnabled()
	genAfter := mock.ModeGeneration()
	settled := genBefore&1 == 0 && genAfter&1 == 0 && genBefore == genAfter
	return fencedSeed{
		registrySeed:       seed,
		providerGeneration: providerGeneration,
		mockGeneration:     genBefore,
		settled:            settled,
		mock:               seed.mockMode || mockBefore || mockAfter || !settled,
	}, err
}

// fencedRegistryVersion is fencedRegistrySeed without the resources, for
// comparing with the cached registry only.
func (h *QueryService) fencedRegistryVersion(orgID string) (fencedSeed, bool) {
	genBefore := mock.ModeGeneration()
	stateProvider, tenantStateProvider, providerGeneration := h.currentProviders()
	version := fencedSeed{
		registrySeed:       registrySeed{unifiedSource: true, provenanceVerified: true},
		providerGeneration: providerGeneration,
		mockGeneration:     genBefore,
		settled:            true,
	}
	var ok bool
	if orgID != "" && orgID != "default" {
		provider, supported := any(tenantStateProvider).(TenantUnifiedResourceSnapshotVersionProvider)
		if !supported {
			return fencedSeed{}, false
		}
		version.lastUpdate, version.staleThresholds, ok = provider.UnifiedResourceSnapshotVersionForTenant(orgID)
	} else {
		provider, supported := any(stateProvider).(UnifiedResourceSnapshotVersionProvider)
		if !supported {
			return fencedSeed{}, false
		}
		version.lastUpdate, version.staleThresholds, ok = provider.UnifiedResourceSnapshotVersion()
	}
	if !ok || genBefore&1 != 0 || mock.IsMockEnabled() || mock.ModeGeneration() != genBefore {
		return fencedSeed{}, false
	}
	return version, true
}

// cachedRegistry returns the organization's cached registry when it was built
// from the generation the seed describes.
func (h *QueryService) cachedRegistry(key string, seed fencedSeed) (*unified.ResourceRegistry, RegistryProvenance, bool) {
	h.cacheMu.Lock()
	defer h.cacheMu.Unlock()
	entry, ok := h.registryCache[key]
	if !ok || entry.registry == nil || seed.lastUpdate.IsZero() || !entry.lastUpdate.Equal(seed.lastUpdate) ||
		!maps.Equal(entry.staleThresholds, seed.staleThresholds) ||
		!seed.settled || !entry.settled ||
		entry.mockMode != seed.mock ||
		entry.monitorUnavailable != seed.monitorUnavailable ||
		entry.provenanceVerified != seed.provenanceVerified ||
		entry.mockGeneration != seed.mockGeneration ||
		entry.providerGeneration != seed.providerGeneration ||
		h.currentProviderGeneration() != seed.providerGeneration {
		return nil, RegistryProvenance{}, false
	}
	return entry.registry, RegistryProvenance{
		MockMode:           entry.mockMode,
		MonitorUnavailable: entry.monitorUnavailable,
		ProvenanceVerified: entry.provenanceVerified,
	}, true
}

// buildSeededRegistry ingests the seed and caches the result. The caller holds
// the organization's build lock.
func (h *QueryService) buildSeededRegistry(orgID, key string, store unified.ResourceStore, seed fencedSeed) (*unified.ResourceRegistry, RegistryProvenance) {
	h.supplementalMu.RLock()
	supplementalProviders := make(map[unified.DataSource]SupplementalRecordsProvider, len(h.supplementalRecords))
	for source, provider := range h.supplementalRecords {
		supplementalProviders[source] = provider
	}
	h.supplementalMu.RUnlock()

	// The rebuild runs its own stale pass, merges and presentation coalesce,
	// so it judges freshness by the thresholds the seed was judged by; with
	// the defaults a Proxmox node polled every two minutes read stale here
	// between polls while the monitor called it current.
	registry := unified.NewRegistryWithStaleThresholds(store, seed.staleThresholds)
	ownedSources := supplementalSnapshotOwnedSources(supplementalProviders, orgID)
	supplementalSources := sortedSupplementalSources(supplementalProviders)
	if seed.unifiedSource {
		registry.IngestResources(seed.resources)
		seedSources := unifiedSeedSources(seed.resources)
		for _, source := range supplementalSources {
			provider := supplementalProviders[source]
			// Availability records are safe authoritative replacements and
			// must replay even when an older unified seed contains standalone
			// endpoints. Pre-fix seeds could otherwise hide attached targets
			// while falsely looking source-complete.
			if provider == nil ||
				!sourceOwnedBySupplementalProvider(source, ownedSources) ||
				(source != unified.SourceAvailability && unifiedSeedIncludesSource(seedSources, source)) {
				continue
			}
			records := supplementalRecordsForOrg(provider, orgID)
			if len(records) == 0 {
				continue
			}
			registry.IngestRecords(source, records)
		}
	} else {
		registry.IngestSnapshot(unified.SnapshotWithoutSources(seed.snapshot, ownedSources))

		for _, source := range supplementalSources {
			provider := supplementalProviders[source]
			if provider == nil {
				continue
			}
			records := supplementalRecordsForOrg(provider, orgID)
			if len(records) == 0 {
				continue
			}
			registry.IngestRecords(source, records)
		}
	}

	genAfterBuild := mock.ModeGeneration()
	builtSettled := seed.settled && genAfterBuild&1 == 0 && seed.mockGeneration == genAfterBuild
	builtMock := seed.mock || mock.IsMockEnabled() || !builtSettled

	providerStillCurrent := false
	h.cacheMu.Lock()
	if h.currentProviderGeneration() == seed.providerGeneration {
		providerStillCurrent = true
		if h.registryCache == nil {
			h.registryCache = make(map[string]registryCacheEntry)
		}
		h.registryCache[key] = registryCacheEntry{
			registry:           registry,
			lastUpdate:         seed.lastUpdate,
			staleThresholds:    seed.staleThresholds,
			mockMode:           builtMock,
			monitorUnavailable: seed.monitorUnavailable,
			provenanceVerified: seed.provenanceVerified,
			mockGeneration:     genAfterBuild,
			providerGeneration: seed.providerGeneration,
			settled:            builtSettled,
		}
	}
	h.cacheMu.Unlock()

	monitorUnavailable := seed.monitorUnavailable
	provenanceVerified := seed.provenanceVerified
	if !providerStillCurrent {
		monitorUnavailable = true
		provenanceVerified = false
	}

	return registry, RegistryProvenance{
		MockMode:           builtMock,
		MonitorUnavailable: monitorUnavailable,
		ProvenanceVerified: provenanceVerified,
	}
}

// BuildRegistry returns the canonical tenant resource registry. It is exposed
// for API composition services that coordinate resource mutations and action
// lifecycle decisions against the same durable store.
func (h *QueryService) BuildRegistry(orgID string) (*unified.ResourceRegistry, error) {
	return h.buildRegistry(orgID)
}

// BuildRegistryWithProvenance returns the canonical tenant resource registry
// along with affirmative provenance indicating whether a provenance-aware
// monitor supplied a settled live snapshot.
func (h *QueryService) BuildRegistryWithProvenance(orgID string) (*unified.ResourceRegistry, RegistryProvenance, error) {
	return h.buildRegistryWithProvenance(orgID)
}

func sortedSupplementalSources(
	providers map[unified.DataSource]SupplementalRecordsProvider,
) []unified.DataSource {
	sources := make([]unified.DataSource, 0, len(providers))
	for source := range providers {
		sources = append(sources, source)
	}
	sort.Slice(sources, func(i, j int) bool {
		if sources[i] == unified.SourceAvailability {
			return false
		}
		if sources[j] == unified.SourceAvailability {
			return true
		}
		return string(sources[i]) < string(sources[j])
	})
	return sources
}

func (h *QueryService) registrySeed(orgID string) (registrySeed, uint64, error) {
	seed := registrySeed{}

	stateProvider, tenantStateProvider, providerGen := h.currentProviders()
	if orgID != "" && orgID != "default" {
		if tenantStateProvider == nil {
			return seed, providerGen, errors.New("tenant state provider unavailable")
		}
		if prov, ok := any(tenantStateProvider).(TenantUnifiedResourceSnapshotWithStaleThresholdsAndProvenanceProvider); ok {
			var thresholds map[unified.DataSource]time.Duration
			var monitorAvailable bool
			seed.resources, seed.lastUpdate, thresholds, seed.mockMode, monitorAvailable = prov.UnifiedResourceSnapshotWithStaleThresholdsAndProvenanceForTenant(orgID)
			seed.monitorUnavailable = !monitorAvailable
			seed.provenanceVerified = true
			seed.staleThresholds = maps.Clone(thresholds)
		} else if provider, ok := any(tenantStateProvider).(TenantUnifiedResourceSnapshotWithStaleThresholdsProvider); ok {
			var thresholds map[unified.DataSource]time.Duration
			seed.resources, seed.lastUpdate, thresholds = provider.UnifiedResourceSnapshotWithStaleThresholdsForTenant(orgID)
			seed.staleThresholds = maps.Clone(thresholds)
		} else {
			seed.resources, seed.lastUpdate = tenantStateProvider.UnifiedResourceSnapshotForTenant(orgID)
		}
		seed.unifiedSource = true
		return seed, providerGen, nil
	}

	if stateProvider == nil {
		seed.monitorUnavailable = true
		return seed, providerGen, nil
	}

	if prov, ok := any(stateProvider).(UnifiedResourceSnapshotWithStaleThresholdsAndProvenanceProvider); ok {
		resources, lastUpdate, thresholds, isMock := prov.UnifiedResourceSnapshotWithStaleThresholdsAndProvenance()
		seed.mockMode = isMock
		if len(resources) > 0 || !lastUpdate.IsZero() {
			seed.resources = resources
			seed.lastUpdate = lastUpdate
			seed.unifiedSource = true
			seed.provenanceVerified = true
			seed.staleThresholds = maps.Clone(thresholds)
			return seed, providerGen, nil
		}
	} else if provider, ok := any(stateProvider).(UnifiedResourceSnapshotWithStaleThresholdsProvider); ok {
		resources, lastUpdate, thresholds := provider.UnifiedResourceSnapshotWithStaleThresholds()
		if len(resources) > 0 || !lastUpdate.IsZero() {
			seed.resources = resources
			seed.lastUpdate = lastUpdate
			seed.unifiedSource = true
			// Owned copy: the cache compares it with the next seed's.
			seed.staleThresholds = maps.Clone(thresholds)
			return seed, providerGen, nil
		}
	} else if provider, ok := any(stateProvider).(UnifiedResourceSnapshotProvider); ok {
		resources, lastUpdate := provider.UnifiedResourceSnapshot()
		if len(resources) > 0 || !lastUpdate.IsZero() {
			seed.resources = resources
			seed.lastUpdate = lastUpdate
			seed.unifiedSource = true
			return seed, providerGen, nil
		}
	}

	seed.snapshot = stateProvider.ReadSnapshot()
	seed.lastUpdate = seed.snapshot.LastUpdate
	return seed, providerGen, nil
}

func supplementalSnapshotOwnedSources(providers map[unified.DataSource]SupplementalRecordsProvider, orgID string) []unified.DataSource {
	if len(providers) == 0 {
		return nil
	}

	owned := make(map[string]unified.DataSource)
	for _, provider := range providers {
		if provider == nil {
			continue
		}

		var sources []unified.DataSource
		if tenantOwner, ok := any(provider).(TenantSupplementalSnapshotSourceOwner); ok {
			sources = tenantOwner.SnapshotOwnedSourcesForOrg(orgID)
		} else if owner, ok := any(provider).(SupplementalSnapshotSourceOwner); ok {
			sources = owner.SnapshotOwnedSources()
		}

		for _, source := range sources {
			key := strings.ToLower(strings.TrimSpace(string(source)))
			if key == "" {
				continue
			}
			owned[key] = unified.DataSource(key)
		}
	}

	if len(owned) == 0 {
		return nil
	}

	keys := make([]string, 0, len(owned))
	for key := range owned {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	out := make([]unified.DataSource, 0, len(keys))
	for _, key := range keys {
		out = append(out, owned[key])
	}
	return out
}

func supplementalRecordsForOrg(provider SupplementalRecordsProvider, orgID string) []unified.IngestRecord {
	if provider == nil {
		return nil
	}

	var records []unified.IngestRecord
	if tenantProvider, ok := any(provider).(TenantSupplementalRecordsProvider); ok {
		records = tenantProvider.GetCurrentRecordsForOrg(orgID)
	} else {
		records = provider.GetCurrentRecords()
	}
	if len(records) == 0 {
		return nil
	}

	out := make([]unified.IngestRecord, len(records))
	copy(out, records)
	return out
}

func unifiedSeedSources(resources []unified.Resource) map[unified.DataSource]struct{} {
	if len(resources) == 0 {
		return nil
	}

	sources := make(map[unified.DataSource]struct{})
	for _, resource := range resources {
		availabilityOwned := unified.CanonicalResourceType(resource.Type) == unified.ResourceTypeNetworkEndpoint
		for _, source := range resource.Sources {
			if normalized := normalizeDataSourceAlias(source); normalized != "" {
				if normalized == unified.SourceAvailability && !availabilityOwned {
					continue
				}
				sources[normalized] = struct{}{}
			}
		}
		for source := range resource.SourceStatus {
			if normalized := normalizeDataSourceAlias(source); normalized != "" {
				if normalized == unified.SourceAvailability && !availabilityOwned {
					continue
				}
				sources[normalized] = struct{}{}
			}
		}
		switch {
		case resource.TrueNAS != nil:
			sources[unified.SourceTrueNAS] = struct{}{}
		case resource.VMware != nil:
			sources[unified.SourceVMware] = struct{}{}
		case availabilityOwned &&
			len(unified.AvailabilityChecksForResource(resource)) > 0:
			sources[unified.SourceAvailability] = struct{}{}
		}
	}
	return sources
}

// UnifiedSeedSources reports source-owned records present in a canonical seed.
func UnifiedSeedSources(resources []unified.Resource) map[unified.DataSource]struct{} {
	return unifiedSeedSources(resources)
}

func unifiedSeedIncludesSource(seedSources map[unified.DataSource]struct{}, source unified.DataSource) bool {
	if len(seedSources) == 0 {
		return false
	}
	_, ok := seedSources[normalizeDataSourceAlias(source)]
	return ok
}

func sourceOwnedBySupplementalProvider(source unified.DataSource, ownedSources []unified.DataSource) bool {
	normalized := normalizeDataSourceAlias(source)
	if normalized == "" {
		return false
	}
	for _, ownedSource := range ownedSources {
		if normalizeDataSourceAlias(ownedSource) == normalized {
			return true
		}
	}
	return false
}

func normalizeDataSourceAlias(source unified.DataSource) unified.DataSource {
	switch strings.ToLower(strings.TrimSpace(string(source))) {
	case "", "all":
		return ""
	case "k8s":
		return unified.SourceK8s
	case "vmware-vsphere":
		return unified.SourceVMware
	default:
		return unified.DataSource(strings.ToLower(strings.TrimSpace(string(source))))
	}
}

// NormalizeDataSourceAlias canonicalizes legacy source identifiers accepted at
// the router and query boundaries.
func NormalizeDataSourceAlias(source unified.DataSource) unified.DataSource {
	return normalizeDataSourceAlias(source)
}

func (h *QueryService) dataDir() string {
	if h == nil || h.cfg == nil {
		return ""
	}
	config.Mu.RLock()
	dir := h.cfg.DataPath
	config.Mu.RUnlock()
	return dir
}

func (h *QueryService) getStore(orgID string) (unified.ResourceStore, error) {
	dataDir := h.dataDir()
	h.storeLifecycle.RLock()
	defer h.storeLifecycle.RUnlock()
	key := cacheKey(orgID)
	lookup := func() (unified.ResourceStore, bool) {
		h.storeMu.Lock()
		defer h.storeMu.Unlock()
		store, ok := h.stores[key]
		return store, ok
	}
	if store, ok := lookup(); ok {
		return store, nil
	}
	// Deduplicate only this tenant. An unrelated tenant's cold constructor must
	// not hold the cache mutex or delay already-open stores.
	value, err, _ := h.storeOpening.Do(key, func() (any, error) {
		if store, ok := lookup(); ok {
			return store, nil
		}
		// Deletion closes this gate before CloseTenantStore waits for the
		// lifecycle lock held here, so an open is either refused or evicted.
		h.providerMu.RLock()
		accepts := h.tenantStorage
		h.providerMu.RUnlock()
		if accepts != nil && key != "default" && !accepts(key) {
			return nil, fmt.Errorf("organization %q has no storage to open", key)
		}
		open := h.openStore
		if open == nil {
			open = func(dir, org string) (unified.ResourceStore, error) {
				return unified.NewSQLiteResourceStore(dir, org)
			}
		}
		store, err := open(dataDir, key)
		if err != nil {
			return nil, err
		}
		h.storeMu.Lock()
		if h.stores == nil {
			h.stores = make(map[string]unified.ResourceStore)
		}
		h.stores[key] = store
		h.storeMu.Unlock()
		return store, nil
	})
	if err != nil {
		return nil, err
	}
	return value.(unified.ResourceStore), nil
}

// InvalidateCache clears a tenant's resource registry and presentation cache
// after an external mutation coordinated by another API domain.
func (h *QueryService) InvalidateCache(orgID string) {
	h.invalidateCache(orgID)
}

// Store returns the tenant-scoped durable resource store shared by resource
// queries and API mutation services.
func (h *QueryService) Store(orgID string) (unified.ResourceStore, error) {
	return h.getStore(orgID)
}

// StoreReadOnly returns an already-open cached resource store under
// storeLifecycle.RLock, or on a cold cache miss opens a read-only handle via
// unified.NewSQLiteResourceStoreReadOnly (which coordinates per-database-path
// ownership across QueryService, internal/ai, and internal/ai/chat without
// holding a service-wide lock or blocking unrelated tenants). When no store
// exists or an external writer holds an active WAL, it returns (nil, noop, nil).
// Callers MUST invoke the returned close function when finished.
func (h *QueryService) StoreReadOnly(orgID string) (unified.ReadOnlyResourceStore, func(), error) {
	noop := func() {}
	if h == nil {
		return nil, noop, nil
	}
	key := cacheKey(orgID)
	h.storeLifecycle.RLock()
	h.storeMu.Lock()
	store, ok := h.stores[key]
	h.storeMu.Unlock()
	if ok && store != nil {
		var once sync.Once
		return unified.NewReadOnlyResourceStore(store), func() {
			once.Do(func() { h.storeLifecycle.RUnlock() })
		}, nil
	}
	h.storeLifecycle.RUnlock()

	dataDir := h.dataDir()
	roStore, err := unified.NewSQLiteResourceStoreReadOnly(dataDir, key)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, noop, nil
		}
		return nil, noop, err
	}
	var once sync.Once
	return roStore, func() {
		once.Do(func() {
			_ = roStore.Close()
		})
	}, nil
}

// CloseTenantStore closes and evicts one org's cached resource store.
//
// getStore opens a SQLite handle per org and caches it for the process
// lifetime. Without this, offboarding a tenant left its handle open: the
// -wal and -shm files stay on disk, the file descriptors are never returned,
// and the tenant directory cannot be fully removed.
func (h *QueryService) CloseTenantStore(orgID string) error {
	if h == nil {
		return nil
	}
	key := cacheKey(orgID)

	h.storeLifecycle.Lock()
	h.storeMu.Lock()
	store, ok := h.stores[key]
	if ok {
		delete(h.stores, key)
	}
	h.storeMu.Unlock()
	h.storeLifecycle.Unlock()

	h.invalidateCache(orgID)

	if !ok || store == nil {
		return nil
	}
	return store.Close()
}

// CloseStores closes and evicts every cached resource store. Used on shutdown
// so SQLite handles are released rather than left to process exit.
func (h *QueryService) CloseStores() error {
	if h == nil {
		return nil
	}

	h.storeLifecycle.Lock()
	h.storeMu.Lock()
	stores := make(map[string]unified.ResourceStore, len(h.stores))
	for key, store := range h.stores {
		stores[key] = store
	}
	h.stores = make(map[string]unified.ResourceStore)
	h.storeMu.Unlock()
	h.storeLifecycle.Unlock()

	var errs []error
	for key, store := range stores {
		if store == nil {
			continue
		}
		if err := store.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close resource store for %s: %w", key, err))
		}
		h.invalidateCache(key)
	}
	return errors.Join(errs...)
}

func (h *QueryService) invalidateCache(orgID string) {
	key := cacheKey(orgID)
	h.cacheMu.Lock()
	delete(h.registryCache, key)
	h.cacheMu.Unlock()
}

func cacheKey(orgID string) string {
	key := strings.TrimSpace(orgID)
	if key == "" {
		key = "default"
	}
	return key
}

// ResourcesResponse represents the list response for the unified resources API.
type ResourcesResponse struct {
	Data         []unified.Resource    `json:"data"`
	Meta         ResourcesMeta         `json:"meta"`
	Aggregations unified.ResourceStats `json:"aggregations"`
	Facets       ResourceListFacets    `json:"facets"`
}

// ResourceListFacets describes the complete resource scope selected by the
// non-type filters on a list request. The paged rows remain type-filtered;
// these compact counts let clients evidence-gate adjacent workflow routes
// without hydrating every row from every resource type.
type ResourceListFacets struct {
	ByType        map[unified.ResourceType]int `json:"byType"`
	IncidentCount int                          `json:"incidentCount"`
}

func buildResourceListFacets(resources []unified.Resource, filters listFilters) ResourceListFacets {
	facets := ResourceListFacets{
		ByType: make(map[unified.ResourceType]int, 8),
	}
	for i := range resources {
		resource := &resources[i]
		if !resourceMatchesFilters(resource, filters) {
			continue
		}
		facets.ByType[resourceContractType(*resource)]++
		facets.IncidentCount += resource.IncidentCount
	}
	return facets
}

func EmptyResourcesResponse() ResourcesResponse {
	return ResourcesResponse{}.NormalizeCollections()
}

func (r ResourcesResponse) NormalizeCollections() ResourcesResponse {
	if r.Data == nil {
		r.Data = []unified.Resource{}
	}
	if r.Aggregations.PolicyPosture == nil {
		r.Aggregations.PolicyPosture = unified.EmptyResourcePolicyPostureSummary()
	} else {
		r.Aggregations.PolicyPosture = r.Aggregations.PolicyPosture.NormalizeCollections()
	}
	if r.Aggregations.ByType == nil {
		r.Aggregations.ByType = map[unified.ResourceType]int{}
	}
	if r.Aggregations.ByStatus == nil {
		r.Aggregations.ByStatus = map[unified.ResourceStatus]int{}
	}
	if r.Aggregations.BySource == nil {
		r.Aggregations.BySource = map[unified.DataSource]int{}
	}
	if r.Facets.ByType == nil {
		r.Facets.ByType = map[unified.ResourceType]int{}
	}
	return r
}

// ResourcesMeta represents pagination metadata.
type ResourcesMeta struct {
	Page       int `json:"page"`
	Limit      int `json:"limit"`
	Total      int `json:"total"`
	TotalPages int `json:"totalPages"`
}

type StorageSummaryResponse struct {
	GeneratedAt            time.Time                `json:"generatedAt"`
	TotalResources         int                      `json:"totalResources"`
	RiskyResources         int                      `json:"riskyResources"`
	CriticalResources      int                      `json:"criticalResources"`
	WarningResources       int                      `json:"warningResources"`
	ProtectionReducedCount int                      `json:"protectionReducedCount"`
	RebuildInProgressCount int                      `json:"rebuildInProgressCount"`
	DependentResourceCount int                      `json:"dependentResourceCount"`
	ProtectedWorkloadCount int                      `json:"protectedWorkloadCount"`
	AffectedDatastoreCount int                      `json:"affectedDatastoreCount"`
	ByPlatform             map[string]int           `json:"byPlatform"`
	ByResourceType         map[string]int           `json:"byResourceType"`
	ByIncidentCategory     map[string]int           `json:"byIncidentCategory"`
	TopIncidents           []StorageSummaryIncident `json:"topIncidents"`
}

func EmptyStorageSummaryResponse() StorageSummaryResponse {
	return StorageSummaryResponse{}.NormalizeCollections()
}

func (r StorageSummaryResponse) NormalizeCollections() StorageSummaryResponse {
	if r.ByPlatform == nil {
		r.ByPlatform = map[string]int{}
	}
	if r.ByResourceType == nil {
		r.ByResourceType = map[string]int{}
	}
	if r.ByIncidentCategory == nil {
		r.ByIncidentCategory = map[string]int{}
	}
	if r.TopIncidents == nil {
		r.TopIncidents = []StorageSummaryIncident{}
	}
	return r
}

type StorageSummaryIncident struct {
	ResourceID            string `json:"resourceId"`
	ResourceType          string `json:"resourceType"`
	Name                  string `json:"name"`
	ParentName            string `json:"parentName,omitempty"`
	Platform              string `json:"platform,omitempty"`
	Topology              string `json:"topology,omitempty"`
	Status                string `json:"status"`
	IncidentCount         int    `json:"incidentCount"`
	IncidentCategory      string `json:"incidentCategory,omitempty"`
	IncidentLabel         string `json:"incidentLabel,omitempty"`
	IncidentSeverity      string `json:"incidentSeverity,omitempty"`
	IncidentPriority      int    `json:"incidentPriority,omitempty"`
	IncidentSummary       string `json:"incidentSummary,omitempty"`
	IncidentImpactSummary string `json:"incidentImpactSummary,omitempty"`
	IncidentUrgency       string `json:"incidentUrgency,omitempty"`
	IncidentAction        string `json:"incidentAction,omitempty"`
	ProtectionReduced     bool   `json:"protectionReduced,omitempty"`
	RebuildInProgress     bool   `json:"rebuildInProgress,omitempty"`
	ConsumerCount         int    `json:"consumerCount,omitempty"`
	ProtectedWorkloads    int    `json:"protectedWorkloads,omitempty"`
	AffectedDatastores    int    `json:"affectedDatastores,omitempty"`
}

type StorageIncidentsResponse struct {
	GeneratedAt       time.Time                `json:"generatedAt"`
	TotalResources    int                      `json:"totalResources"`
	CriticalResources int                      `json:"criticalResources"`
	WarningResources  int                      `json:"warningResources"`
	ByCategory        map[string]int           `json:"byCategory"`
	ByUrgency         map[string]int           `json:"byUrgency"`
	Sections          []StorageIncidentSection `json:"sections"`
}

func EmptyStorageIncidentsResponse() StorageIncidentsResponse {
	return StorageIncidentsResponse{}.NormalizeCollections()
}

func (r StorageIncidentsResponse) NormalizeCollections() StorageIncidentsResponse {
	if r.ByCategory == nil {
		r.ByCategory = map[string]int{}
	}
	if r.ByUrgency == nil {
		r.ByUrgency = map[string]int{}
	}
	if r.Sections == nil {
		r.Sections = []StorageIncidentSection{}
	}
	for i := range r.Sections {
		if r.Sections[i].Resources == nil {
			r.Sections[i].Resources = []StorageSummaryIncident{}
		}
	}
	return r
}

type StorageIncidentSection struct {
	Category          string                   `json:"category"`
	Label             string                   `json:"label"`
	ResourceCount     int                      `json:"resourceCount"`
	CriticalResources int                      `json:"criticalResources"`
	WarningResources  int                      `json:"warningResources"`
	PrimaryUrgency    string                   `json:"primaryUrgency,omitempty"`
	Resources         []StorageSummaryIncident `json:"resources"`
}

type registryCacheEntry struct {
	registry           *unified.ResourceRegistry
	lastUpdate         time.Time
	mockMode           bool
	monitorUnavailable bool
	provenanceVerified bool
	mockGeneration     uint64
	providerGeneration uint64
	settled            bool
	// staleThresholds are those the registry was built with; a seed judged
	// by others needs a rebuild even at the same lastUpdate.
	staleThresholds map[unified.DataSource]time.Duration
	// rawList and presentation are lazily built once per registry generation
	// and SHARED between requests. Both the slices and the nested data of
	// their elements are read-only: take a request-owned slice (as filtering
	// and AttachResourceHealth do) before top-level writes, and never write
	// through nested pointers or into nested maps/slices of shared elements.
	rawList      []unified.Resource
	presentation []unified.Resource
	// Structural only, derived from this presentation generation. All nested
	// maps/pointers are read-only; live health/readiness are never stored here.
	contractStats    *unified.ResourceStats
	unfilteredFacets *ResourceListFacets
	nameOrder        []int
}

// sharedPresentationResources returns the org's cached presentation-shape
// resource list for the current registry generation, building it at most
// once per generation instead of deep-cloning the registry on every request.
func (h *QueryService) sharedPresentationResources(orgID string) ([]unified.Resource, *unified.ResourceRegistry, error) {
	registry, err := h.buildRegistry(orgID)
	if err != nil {
		return nil, nil, err
	}
	list := sharedFromGeneration(h, orgID, registry, func(entry *registryCacheEntry) *[]unified.Resource { return &entry.presentation },
		func(list []unified.Resource) bool { return list != nil },
		func() []unified.Resource { return presentationResourcesFromRegistry(registry) })
	return list, registry, nil
}

// sharedFromGeneration returns a value derived from one registry generation,
// building it at most once however many requests ask for it together. Only a
// value for the cached generation is kept.
func sharedFromGeneration[T any](
	h *QueryService,
	orgID string,
	registry *unified.ResourceRegistry,
	field func(*registryCacheEntry) *T,
	built func(T) bool,
	build func() T,
) T {
	key := cacheKey(orgID)
	cached := func() (T, bool) {
		h.cacheMu.Lock()
		defer h.cacheMu.Unlock()
		if entry, ok := h.registryCache[key]; ok && entry.registry == registry {
			value := *field(&entry)
			return value, built(value)
		}
		var none T
		return none, false
	}
	if value, ok := cached(); ok {
		return value
	}
	lock := h.buildLock(key)
	lock.Lock()
	defer lock.Unlock()
	if value, ok := cached(); ok {
		return value
	}

	value := build()
	h.cacheMu.Lock()
	defer h.cacheMu.Unlock()
	if entry, ok := h.registryCache[key]; ok && entry.registry == registry {
		*field(&entry) = value
		h.registryCache[key] = entry
	}
	return value
}

// sharedResourceContractStats reuses only generation-owned structural
// metadata. Request health, actor context and executable readiness must stay
// outside this cache. Returning a value still shares its read-only maps.
func (h *QueryService) sharedResourceContractStats(orgID string, registry *unified.ResourceRegistry, resources []unified.Resource) unified.ResourceStats {
	return *sharedFromGeneration(h, orgID, registry, func(entry *registryCacheEntry) **unified.ResourceStats { return &entry.contractStats },
		func(stats *unified.ResourceStats) bool { return stats != nil },
		func() *unified.ResourceStats {
			stats := computeResourceContractStats(resources)
			stats.PolicyPosture = resourcePolicyPostureAggregation(resources)
			return &stats
		})
}

func cloneResourceListFacets(facets ResourceListFacets) ResourceListFacets {
	out := ResourceListFacets{
		IncidentCount: facets.IncidentCount,
		ByType:        maps.Clone(facets.ByType),
	}
	if out.ByType == nil {
		out.ByType = make(map[unified.ResourceType]int)
	}
	return out
}

func (h *QueryService) sharedUnfilteredResourceListFacets(orgID string, registry *unified.ResourceRegistry, resources []unified.Resource) ResourceListFacets {
	return cloneResourceListFacets(*sharedFromGeneration(h, orgID, registry, func(entry *registryCacheEntry) **ResourceListFacets { return &entry.unfilteredFacets },
		func(facets *ResourceListFacets) bool { return facets != nil },
		func() *ResourceListFacets {
			facets := buildResourceListFacets(resources, listFilters{})
			return &facets
		}))
}

func (h *QueryService) sharedPresentationNameOrder(orgID string, registry *unified.ResourceRegistry, resources []unified.Resource) []int {
	return sharedFromGeneration(h, orgID, registry, func(entry *registryCacheEntry) *[]int { return &entry.nameOrder },
		func(order []int) bool { return order != nil },
		func() []int {
			order := make([]int, len(resources))
			for i := range order {
				order[i] = i
			}
			sortResourceIndices(resources, order, "name", "asc")
			return order
		})
}

// sharedRawResources is sharedPresentationResources for the raw (uncoalesced)
// registry list.
func (h *QueryService) sharedRawResources(orgID string) ([]unified.Resource, *unified.ResourceRegistry, error) {
	registry, err := h.buildRegistry(orgID)
	if err != nil {
		return nil, nil, err
	}
	list := sharedFromGeneration(h, orgID, registry, func(entry *registryCacheEntry) *[]unified.Resource { return &entry.rawList },
		func(list []unified.Resource) bool { return list != nil }, registry.List)
	return list, registry, nil
}

func buildStorageSummaryResponse(resources []unified.Resource) StorageSummaryResponse {
	response := EmptyStorageSummaryResponse()
	response.GeneratedAt = time.Now().UTC()

	incidentCandidates := make([]unified.Resource, 0, len(resources))
	for _, resource := range resources {
		response.TotalResources++

		platform := storageSummaryPlatform(resource)
		if platform == "" {
			platform = "unknown"
		}
		response.ByPlatform[platform]++
		response.ByResourceType[string(resourceContractType(resource))]++

		if storageSummaryProtectionReduced(resource) {
			response.ProtectionReducedCount++
		}
		if storageSummaryRebuildInProgress(resource) {
			response.RebuildInProgressCount++
		}
		response.DependentResourceCount += storageSummaryConsumerCount(resource)
		response.ProtectedWorkloadCount += storageSummaryProtectedWorkloadCount(resource)
		response.AffectedDatastoreCount += storageSummaryAffectedDatastoreCount(resource)

		if resource.IncidentCount > 0 {
			response.RiskyResources++
			switch resource.IncidentSeverity {
			case storagehealth.RiskCritical:
				response.CriticalResources++
			default:
				response.WarningResources++
			}
			category := strings.TrimSpace(resource.IncidentCategory)
			if category != "" {
				response.ByIncidentCategory[category]++
			}
			incidentCandidates = append(incidentCandidates, resource)
		}
	}

	sort.Slice(incidentCandidates, func(i, j int) bool {
		return storageIncidentLess(incidentCandidates[i], incidentCandidates[j])
	})

	for i, resource := range incidentCandidates {
		if i == 10 {
			break
		}
		response.TopIncidents = append(response.TopIncidents, buildStorageSummaryIncident(resource))
	}

	return response.NormalizeCollections()
}

func buildStorageIncidentsResponse(resources []unified.Resource) StorageIncidentsResponse {
	response := EmptyStorageIncidentsResponse()
	response.GeneratedAt = time.Now().UTC()
	if len(resources) == 0 {
		return response.NormalizeCollections()
	}

	incidentResources := cloneStorageIncidentSubjects(resources)
	sort.Slice(incidentResources, func(i, j int) bool {
		return storageIncidentLess(incidentResources[i], incidentResources[j])
	})

	sectionIndex := make(map[string]int)
	for _, resource := range incidentResources {
		response.TotalResources++
		switch resource.IncidentSeverity {
		case storagehealth.RiskCritical:
			response.CriticalResources++
		default:
			response.WarningResources++
		}

		category := strings.TrimSpace(resource.IncidentCategory)
		if category == "" {
			category = unified.IncidentCategoryHealth
		}
		response.ByCategory[category]++

		urgency := strings.TrimSpace(resource.IncidentUrgency)
		if urgency == "" {
			urgency = unified.IncidentUrgencyPlan
		}
		response.ByUrgency[urgency]++

		idx, ok := sectionIndex[category]
		if !ok {
			response.Sections = append(response.Sections, StorageIncidentSection{
				Category:  category,
				Label:     storageIncidentSectionLabel(category),
				Resources: make([]StorageSummaryIncident, 0, 8),
			})
			idx = len(response.Sections) - 1
			sectionIndex[category] = idx
		}

		section := &response.Sections[idx]
		section.ResourceCount++
		switch resource.IncidentSeverity {
		case storagehealth.RiskCritical:
			section.CriticalResources++
		default:
			section.WarningResources++
		}
		if storageIncidentUrgencyRank(urgency) > storageIncidentUrgencyRank(section.PrimaryUrgency) {
			section.PrimaryUrgency = urgency
		}
		section.Resources = append(section.Resources, buildStorageSummaryIncident(resource))
	}

	sort.SliceStable(response.Sections, func(i, j int) bool {
		left := response.Sections[i]
		right := response.Sections[j]
		if storageIncidentCategoryRank(left.Category) != storageIncidentCategoryRank(right.Category) {
			return storageIncidentCategoryRank(left.Category) < storageIncidentCategoryRank(right.Category)
		}
		if left.CriticalResources != right.CriticalResources {
			return left.CriticalResources > right.CriticalResources
		}
		if left.ResourceCount != right.ResourceCount {
			return left.ResourceCount > right.ResourceCount
		}
		return left.Label < right.Label
	})

	return response.NormalizeCollections()
}

func buildStorageSummaryIncident(resource unified.Resource) StorageSummaryIncident {
	return StorageSummaryIncident{
		ResourceID:            resource.ID,
		ResourceType:          string(resourceContractType(resource)),
		Name:                  resource.Name,
		ParentName:            resource.ParentName,
		Platform:              storageSummaryPlatform(resource),
		Topology:              storageSummaryTopology(resource),
		Status:                string(resource.Status),
		IncidentCount:         resource.IncidentCount,
		IncidentCategory:      resource.IncidentCategory,
		IncidentLabel:         resource.IncidentLabel,
		IncidentSeverity:      string(resource.IncidentSeverity),
		IncidentPriority:      resource.IncidentPriority,
		IncidentSummary:       resource.IncidentSummary,
		IncidentImpactSummary: resource.IncidentImpactSummary,
		IncidentUrgency:       resource.IncidentUrgency,
		IncidentAction:        resource.IncidentAction,
		ProtectionReduced:     storageSummaryProtectionReduced(resource),
		RebuildInProgress:     storageSummaryRebuildInProgress(resource),
		ConsumerCount:         storageSummaryConsumerCount(resource),
		ProtectedWorkloads:    storageSummaryProtectedWorkloadCount(resource),
		AffectedDatastores:    storageSummaryAffectedDatastoreCount(resource),
	}
}

func cloneStorageIncidentSubjects(resources []unified.Resource) []unified.Resource {
	cloned := make([]unified.Resource, len(resources))
	copy(cloned, resources)
	return cloned
}

func storageIncidentLess(left, right unified.Resource) bool {
	if left.IncidentPriority != right.IncidentPriority {
		return left.IncidentPriority > right.IncidentPriority
	}
	if left.IncidentSeverity != right.IncidentSeverity {
		return left.IncidentSeverity > right.IncidentSeverity
	}
	if left.Name != right.Name {
		return left.Name < right.Name
	}
	return left.ID < right.ID
}

func storageIncidentSectionLabel(category string) string {
	switch strings.TrimSpace(category) {
	case unified.IncidentCategoryRecoverability:
		return "Backup & Recoverability"
	case unified.IncidentCategoryProtection:
		return "Protection & Redundancy"
	case unified.IncidentCategoryRebuild:
		return "Rebuild & Recovery"
	case unified.IncidentCategoryCapacity:
		return "Capacity Pressure"
	case unified.IncidentCategoryDiskHealth:
		return "Disk Health"
	case unified.IncidentCategoryAvailability:
		return "Availability"
	default:
		return "Storage Health"
	}
}

func storageIncidentCategoryRank(category string) int {
	switch strings.TrimSpace(category) {
	case unified.IncidentCategoryRecoverability:
		return 1
	case unified.IncidentCategoryProtection:
		return 2
	case unified.IncidentCategoryRebuild:
		return 3
	case unified.IncidentCategoryCapacity:
		return 4
	case unified.IncidentCategoryDiskHealth:
		return 5
	case unified.IncidentCategoryAvailability:
		return 6
	default:
		return 7
	}
}

func storageIncidentUrgencyRank(urgency string) int {
	switch strings.TrimSpace(urgency) {
	case unified.IncidentUrgencyNow:
		return 4
	case unified.IncidentUrgencyToday:
		return 3
	case unified.IncidentUrgencyPlan:
		return 2
	case unified.IncidentUrgencyMonitor:
		return 1
	default:
		return 0
	}
}

func isStorageSummaryResource(resource unified.Resource) bool {
	switch unified.CanonicalResourceType(resource.Type) {
	case unified.ResourceTypeStorage, unified.ResourceTypePhysicalDisk, unified.ResourceTypePBS:
		return true
	case unified.ResourceTypeAgent:
		if resource.TrueNAS != nil {
			return true
		}
		if resource.Agent != nil && (resource.Agent.Unraid != nil || resource.Agent.StorageRisk != nil) {
			return true
		}
	}
	return false
}

func storageSummaryPlatform(resource unified.Resource) string {
	if resource.Storage != nil && strings.TrimSpace(resource.Storage.Platform) != "" {
		return strings.TrimSpace(resource.Storage.Platform)
	}
	if resource.TrueNAS != nil {
		return "truenas"
	}
	if resource.PBS != nil {
		return "pbs"
	}
	if resource.Agent != nil && resource.Agent.Unraid != nil {
		return "unraid"
	}
	for _, source := range resource.Sources {
		if trimmed := strings.TrimSpace(string(source)); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func storageSummaryTopology(resource unified.Resource) string {
	if resource.Storage != nil && strings.TrimSpace(resource.Storage.Topology) != "" {
		return strings.TrimSpace(resource.Storage.Topology)
	}
	switch unified.CanonicalResourceType(resource.Type) {
	case unified.ResourceTypePhysicalDisk:
		return "disk"
	case unified.ResourceTypePBS:
		return "backup-server"
	case unified.ResourceTypeAgent:
		if resource.Agent != nil && resource.Agent.Unraid != nil {
			return "array-host"
		}
		if resource.TrueNAS != nil {
			return "nas"
		}
	}
	return string(resourceContractType(resource))
}

func storageSummaryProtectionReduced(resource unified.Resource) bool {
	if resource.Storage != nil && resource.Storage.ProtectionReduced {
		return true
	}
	if resource.Agent != nil && resource.Agent.ProtectionReduced {
		return true
	}
	if resource.TrueNAS != nil && resource.TrueNAS.ProtectionReduced {
		return true
	}
	return false
}

func storageSummaryRebuildInProgress(resource unified.Resource) bool {
	if resource.Storage != nil && resource.Storage.RebuildInProgress {
		return true
	}
	if resource.Agent != nil && resource.Agent.RebuildInProgress {
		return true
	}
	if resource.TrueNAS != nil && resource.TrueNAS.RebuildInProgress {
		return true
	}
	return false
}

func storageSummaryConsumerCount(resource unified.Resource) int {
	if resource.Storage != nil {
		return resource.Storage.ConsumerCount
	}
	return 0
}

func storageSummaryProtectedWorkloadCount(resource unified.Resource) int {
	if resource.PBS != nil {
		return resource.PBS.ProtectedWorkloadCount
	}
	return 0
}

func storageSummaryAffectedDatastoreCount(resource unified.Resource) int {
	if resource.PBS != nil {
		return resource.PBS.AffectedDatastoreCount
	}
	return 0
}

// Filtering helpers.
type listFilters struct {
	types           map[unified.ResourceType]struct{}
	sources         map[unified.DataSource]struct{}
	excludedSources map[unified.DataSource]struct{}
	statuses        map[unified.ResourceStatus]struct{}
	parent          string
	cluster         string
	namespace       string
	query           string
	tags            map[string]struct{}
	page            int
	limit           int
	sortField       string
	sortOrder       string
}

func defaultListFilters() listFilters {
	return listFilters{
		page:      1,
		limit:     50,
		sortField: "name",
		sortOrder: "asc",
	}
}

func (f listFilters) isUnfiltered() bool {
	return len(f.types) == 0 &&
		len(f.sources) == 0 &&
		len(f.excludedSources) == 0 &&
		len(f.statuses) == 0 &&
		f.parent == "" &&
		f.cluster == "" &&
		f.namespace == "" &&
		f.query == "" &&
		len(f.tags) == 0
}

func parseListFilters(r *http.Request) listFilters {
	if r == nil || r.URL == nil || r.URL.RawQuery == "" {
		return defaultListFilters()
	}
	return parseListFiltersFromValues(r.URL.Query())
}

func parseListFiltersFromValues(query url.Values) listFilters {
	filters := defaultListFilters()
	if len(query) == 0 {
		return filters
	}
	if rawType := query.Get("type"); strings.TrimSpace(rawType) != "" {
		filters.types = parseResourceTypes(rawType)
	}
	if rawSource := query.Get("source"); strings.TrimSpace(rawSource) != "" {
		filters.sources = parseSources(rawSource)
	}
	if rawExcluded := query.Get("excludeSource"); strings.TrimSpace(rawExcluded) != "" {
		filters.excludedSources = parseSources(rawExcluded)
	}
	if rawStatus := query.Get("status"); strings.TrimSpace(rawStatus) != "" {
		filters.statuses = parseStatuses(rawStatus)
	}
	if rawParent := query.Get("parent"); rawParent != "" {
		filters.parent = strings.TrimSpace(rawParent)
	}
	if rawCluster := query.Get("cluster"); rawCluster != "" {
		filters.cluster = strings.TrimSpace(rawCluster)
	}
	if rawNamespace := query.Get("namespace"); rawNamespace != "" {
		filters.namespace = strings.TrimSpace(rawNamespace)
	}
	if rawQuery := query.Get("q"); rawQuery != "" {
		filters.query = strings.TrimSpace(strings.ToLower(rawQuery))
	}
	if rawTags := query.Get("tags"); strings.TrimSpace(rawTags) != "" {
		filters.tags = parseTags(rawTags)
	}
	if rawPage := query.Get("page"); rawPage != "" {
		filters.page = parseIntDefault(rawPage, 1)
	}
	if rawLimit := query.Get("limit"); rawLimit != "" {
		filters.limit = parseIntDefault(rawLimit, 50)
	}
	if rawSort := strings.TrimSpace(query.Get("sort")); rawSort != "" {
		filters.sortField = rawSort
	}
	if rawOrder := strings.TrimSpace(strings.ToLower(query.Get("order"))); rawOrder == "desc" {
		filters.sortOrder = "desc"
	}
	if filters.page < 1 {
		filters.page = 1
	}
	if filters.limit < 1 {
		filters.limit = 50
	}
	if filters.limit > 100 {
		filters.limit = 100
	}
	return filters
}

// listQueryProblem describes the first list filter value that cannot be
// honored, or returns "". An unknown value used to be dropped, which widened
// the answer: a misspelled status returned every resource as if it matched.
func listQueryProblem(query url.Values) string {
	if unsupported := unsupportedResourceTypeFilterTokens(query.Get("type")); len(unsupported) > 0 {
		return "unsupported type filter token(s): " + strings.Join(unsupported, ", ")
	}
	for _, name := range []string{"source", "excludeSource"} {
		if unsupported := unsupportedFilterTokens(query.Get(name), func(token string) bool {
			return len(parseSources(token)) > 0
		}); len(unsupported) > 0 {
			return "unsupported " + name + " filter token(s): " + strings.Join(unsupported, ", ")
		}
	}
	if unsupported := unsupportedFilterTokens(query.Get("status"), func(token string) bool {
		return len(parseStatuses(token)) > 0
	}); len(unsupported) > 0 {
		return "unsupported status filter token(s): " + strings.Join(unsupported, ", ") +
			" (use online, offline, warning or unknown)"
	}
	switch field := strings.TrimSpace(query.Get("sort")); field {
	case "", "name", "status", "type", "lastSeen":
	default:
		return "unsupported sort field: " + field + " (use name, status, type or lastSeen)"
	}
	switch order := strings.TrimSpace(strings.ToLower(query.Get("order"))); order {
	case "", "asc", "desc":
	default:
		return "unsupported sort order: " + order + " (use asc or desc)"
	}
	return ""
}

func unsupportedFilterTokens(raw string, supported func(string) bool) []string {
	var unsupported []string
	for _, token := range splitCSV(raw) {
		if !supported(token) {
			unsupported = append(unsupported, token)
		}
	}
	return unsupported
}

func isDefaultNameSort(field string) bool {
	return field != "status" && field != "type" && field != "lastSeen"
}

func filterResourceIndices(resources []unified.Resource, filters listFilters) []int {
	out := make([]int, 0, len(resources))
	for i := range resources {
		if resourceMatchesFilters(&resources[i], filters) {
			out = append(out, i)
		}
	}
	return out
}

func filterResourceIndicesFromOrder(resources []unified.Resource, order []int, filters listFilters) []int {
	out := make([]int, 0, len(order))
	for _, idx := range order {
		if resourceMatchesFilters(&resources[idx], filters) {
			out = append(out, idx)
		}
	}
	return out
}

func compareResourceSortValues(a, b *unified.Resource, field, order string) int {
	comparison := 0
	switch field {
	case "status":
		comparison = strings.Compare(string(a.Status), string(b.Status))
	case "type":
		comparison = strings.Compare(string(a.Type), string(b.Type))
	case "lastSeen":
		if a.LastSeen.Before(b.LastSeen) {
			comparison = -1
		} else if b.LastSeen.Before(a.LastSeen) {
			comparison = 1
		}
	default:
		comparison = unified.CompareResourcesByCanonicalName(*a, *b)
	}
	if comparison == 0 {
		comparison = unified.CompareResourcesByCanonicalName(*a, *b)
	}
	if order == "desc" {
		return -comparison
	}
	return comparison
}

func sortResourceIndices(resources []unified.Resource, indices []int, field, order string) {
	sort.SliceStable(indices, func(i, j int) bool {
		return compareResourceSortValues(&resources[indices[i]], &resources[indices[j]], field, order) < 0
	})
}

func paginateBounds(total, page, limit int) (int, int, ResourcesMeta) {
	// Compare before multiplying: a huge page number would overflow.
	start := total
	if page-1 <= total/limit {
		start = min((page-1)*limit, total)
	}
	end := start + limit
	if end > total {
		end = total
	}
	totalPages := total / limit
	if total%limit != 0 {
		totalPages++
	}
	return start, end, ResourcesMeta{
		Page:       page,
		Limit:      limit,
		Total:      total,
		TotalPages: totalPages,
	}
}

func materializeIndexedResources(resources []unified.Resource, indices []int) []unified.Resource {
	if len(indices) == 0 {
		return []unified.Resource{}
	}
	out := make([]unified.Resource, len(indices))
	for i, idx := range indices {
		out[i] = resources[idx]
	}
	return out
}

func applyFilters(resources []unified.Resource, filters listFilters) []unified.Resource {
	out := make([]unified.Resource, 0, len(resources))
	for i := range resources {
		if resourceMatchesFilters(&resources[i], filters) {
			out = append(out, resources[i])
		}
	}
	return out
}

// resourceMatchesFilters borrows a read-only row, so facets can count the
// same scope without allocating another fleet-sized Resource slice.
func resourceMatchesFilters(r *unified.Resource, filters listFilters) bool {
	if len(filters.types) > 0 {
		if _, ok := filters.types[resourceContractType(*r)]; !ok {
			return false
		}
	}
	if len(filters.sources) > 0 {
		matched := false
		for _, source := range r.Sources {
			if _, ok := filters.sources[source]; ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(filters.excludedSources) > 0 {
		excluded := false
		for _, source := range r.Sources {
			if _, ok := filters.excludedSources[source]; ok {
				excluded = true
				break
			}
		}
		if excluded {
			return false
		}
	}
	if len(filters.statuses) > 0 {
		if _, ok := filters.statuses[r.Status]; !ok {
			return false
		}
	}
	if filters.parent != "" {
		if r.ParentID == nil || *r.ParentID != filters.parent {
			return false
		}
	}
	if filters.cluster != "" {
		cluster := strings.ToLower(filters.cluster)
		identityCluster := strings.ToLower(r.Identity.ClusterName)
		proxmoxCluster := ""
		if r.Proxmox != nil {
			proxmoxCluster = strings.ToLower(r.Proxmox.ClusterName)
		}
		dockerSwarmClusterName := ""
		dockerSwarmClusterID := ""
		if r.Docker != nil && r.Docker.Swarm != nil {
			dockerSwarmClusterName = strings.ToLower(strings.TrimSpace(r.Docker.Swarm.ClusterName))
			dockerSwarmClusterID = strings.ToLower(strings.TrimSpace(r.Docker.Swarm.ClusterID))
		}

		if identityCluster != cluster && proxmoxCluster != cluster && dockerSwarmClusterName != cluster && dockerSwarmClusterID != cluster {
			return false
		}
	}
	if filters.namespace != "" {
		if r.Kubernetes == nil {
			return false
		}
		want := strings.ToLower(filters.namespace)
		got := strings.ToLower(strings.TrimSpace(r.Kubernetes.Namespace))
		if got != want {
			return false
		}
	}
	if filters.query != "" {
		name := strings.ToLower(r.Name)
		if !strings.Contains(name, filters.query) {
			return false
		}
	}
	if len(filters.tags) > 0 {
		matched := false
		for _, tag := range r.Tags {
			if _, ok := filters.tags[strings.ToLower(tag)]; ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func applySorting(resources []unified.Resource, field, order string) {
	sort.SliceStable(resources, func(i, j int) bool {
		a := resources[i]
		b := resources[j]
		comparison := 0
		switch field {
		case "status":
			comparison = strings.Compare(string(a.Status), string(b.Status))
		case "type":
			comparison = strings.Compare(string(a.Type), string(b.Type))
		case "lastSeen":
			if a.LastSeen.Before(b.LastSeen) {
				comparison = -1
			} else if b.LastSeen.Before(a.LastSeen) {
				comparison = 1
			}
		default:
			comparison = unified.CompareResourcesByCanonicalName(a, b)
		}
		if comparison == 0 {
			comparison = unified.CompareResourcesByCanonicalName(a, b)
		}
		if order == "desc" {
			return comparison > 0
		}
		return comparison < 0
	})
}

func paginate(resources []unified.Resource, page, limit int) ([]unified.Resource, ResourcesMeta) {
	start, end, meta := paginateBounds(len(resources), page, limit)
	return resources[start:end], meta
}

func parseResourceTypes(raw string) map[unified.ResourceType]struct{} {
	result := make(map[unified.ResourceType]struct{})
	for _, part := range splitCSV(raw) {
		for _, resourceType := range resourceTypeFilterAdapter(part) {
			result[resourceType] = struct{}{}
		}
	}
	return result
}

// ParseResourceTypes parses the public resource type filter grammar.
func ParseResourceTypes(raw string) map[unified.ResourceType]struct{} {
	return parseResourceTypes(raw)
}

func unsupportedResourceTypeFilterTokens(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var unsupported []string
	for _, part := range splitCSV(raw) {
		if !isSupportedResourceTypeFilterToken(part) {
			unsupported = append(unsupported, part)
		}
	}
	return unsupported
}

// UnsupportedResourceTypeFilterTokens returns rejected public filter tokens.
func UnsupportedResourceTypeFilterTokens(raw string) []string {
	return unsupportedResourceTypeFilterTokens(raw)
}

func isSupportedResourceTypeFilterToken(token string) bool {
	return len(resourceTypeFilterAdapter(token)) > 0
}

func resourceTypeFilterAdapter(token string) []unified.ResourceType {
	switch token {
	case "agent", "agents", "node", "nodes":
		return []unified.ResourceType{unified.ResourceTypeAgent}
	case "docker-host":
		return []unified.ResourceType{"docker-host"}
	case "docker-image", "docker-images":
		return []unified.ResourceType{unified.ResourceTypeDockerImage}
	case "docker-volume", "docker-volumes":
		return []unified.ResourceType{unified.ResourceTypeDockerVolume}
	case "docker-network", "docker-networks":
		return []unified.ResourceType{unified.ResourceTypeDockerNetwork}
	case "docker-task", "docker-tasks":
		return []unified.ResourceType{unified.ResourceTypeDockerTask}
	case "docker-swarm-node", "docker-swarm-nodes", "docker-node", "docker-nodes", "swarm-node", "swarm-nodes":
		return []unified.ResourceType{unified.ResourceTypeDockerSwarmNode}
	case "docker-secret", "docker-secrets", "swarm-secret", "swarm-secrets":
		return []unified.ResourceType{unified.ResourceTypeDockerSecret}
	case "docker-config", "docker-configs", "swarm-config", "swarm-configs":
		return []unified.ResourceType{unified.ResourceTypeDockerConfig}
	case "vm", "vms":
		return []unified.ResourceType{unified.ResourceTypeVM}
	case "system-container", "system-containers", "oci-container":
		return []unified.ResourceType{unified.ResourceTypeSystemContainer}
	case "app-container", "app-containers":
		return []unified.ResourceType{unified.ResourceTypeAppContainer}
	case "docker-service", "service", "services":
		return []unified.ResourceType{unified.ResourceTypeDockerService}
	case "pod", "pods":
		return []unified.ResourceType{unified.ResourceTypePod}
	case "k8s-cluster", "k8s-clusters":
		return []unified.ResourceType{unified.ResourceTypeK8sCluster}
	case "k8s-node", "k8s-nodes":
		return []unified.ResourceType{unified.ResourceTypeK8sNode}
	case "k8s-deployment", "k8s-deployments":
		return []unified.ResourceType{unified.ResourceTypeK8sDeployment}
	case "k8s-replicaset", "k8s-replicasets":
		return []unified.ResourceType{unified.ResourceTypeK8sReplicaSet}
	case "k8s-namespace", "k8s-namespaces":
		return []unified.ResourceType{unified.ResourceTypeK8sNamespace}
	case "k8s-service", "k8s-services":
		return []unified.ResourceType{unified.ResourceTypeK8sService}
	case "k8s-statefulset", "k8s-statefulsets":
		return []unified.ResourceType{unified.ResourceTypeK8sStatefulSet}
	case "k8s-daemonset", "k8s-daemonsets":
		return []unified.ResourceType{unified.ResourceTypeK8sDaemonSet}
	case "k8s-job", "k8s-jobs":
		return []unified.ResourceType{unified.ResourceTypeK8sJob}
	case "k8s-cronjob", "k8s-cronjobs":
		return []unified.ResourceType{unified.ResourceTypeK8sCronJob}
	case "k8s-ingress", "k8s-ingresses":
		return []unified.ResourceType{unified.ResourceTypeK8sIngress}
	case "k8s-endpoint-slice", "k8s-endpoint-slices":
		return []unified.ResourceType{unified.ResourceTypeK8sEndpointSlice}
	case "k8s-network-policy", "k8s-network-policies":
		return []unified.ResourceType{unified.ResourceTypeK8sNetworkPolicy}
	case "k8s-persistent-volume", "k8s-persistent-volumes":
		return []unified.ResourceType{unified.ResourceTypeK8sPV}
	case "k8s-persistent-volume-claim", "k8s-persistent-volume-claims":
		return []unified.ResourceType{unified.ResourceTypeK8sPVC}
	case "k8s-storage-class", "k8s-storage-classes":
		return []unified.ResourceType{unified.ResourceTypeK8sStorageClass}
	case "k8s-configmap", "k8s-configmaps":
		return []unified.ResourceType{unified.ResourceTypeK8sConfigMap}
	case "k8s-secret", "k8s-secrets":
		return []unified.ResourceType{unified.ResourceTypeK8sSecret}
	case "k8s-serviceaccount", "k8s-serviceaccounts":
		return []unified.ResourceType{unified.ResourceTypeK8sServiceAccount}
	case "k8s-role", "k8s-roles":
		return []unified.ResourceType{unified.ResourceTypeK8sRole}
	case "k8s-cluster-role", "k8s-cluster-roles":
		return []unified.ResourceType{unified.ResourceTypeK8sClusterRole}
	case "k8s-role-binding", "k8s-role-bindings":
		return []unified.ResourceType{unified.ResourceTypeK8sRoleBinding}
	case "k8s-cluster-role-binding", "k8s-cluster-role-bindings":
		return []unified.ResourceType{unified.ResourceTypeK8sClusterRoleBinding}
	case "k8s-resource-quota", "k8s-resource-quotas":
		return []unified.ResourceType{unified.ResourceTypeK8sResourceQuota}
	case "k8s-limit-range", "k8s-limit-ranges":
		return []unified.ResourceType{unified.ResourceTypeK8sLimitRange}
	case "k8s-pod-disruption-budget", "k8s-pod-disruption-budgets":
		return []unified.ResourceType{unified.ResourceTypeK8sPDB}
	case "k8s-horizontal-pod-autoscaler", "k8s-horizontal-pod-autoscalers", "k8s-hpa", "k8s-hpas":
		return []unified.ResourceType{unified.ResourceTypeK8sHPA}
	case "k8s-event", "k8s-events":
		return []unified.ResourceType{unified.ResourceTypeK8sEvent}
	case "storage":
		return []unified.ResourceType{unified.ResourceTypeStorage}
	case "network", "networks":
		return []unified.ResourceType{unified.ResourceTypeNetwork}
	case "pbs":
		return []unified.ResourceType{unified.ResourceTypePBS}
	case "pmg":
		return []unified.ResourceType{unified.ResourceTypePMG}
	case "ceph", "pool":
		return []unified.ResourceType{unified.ResourceTypeCeph}
	case "physical_disk", "physical-disk", "physicaldisk", "disk":
		return []unified.ResourceType{unified.ResourceTypePhysicalDisk}
	case "network-share", "network-shares", "share", "shares":
		return []unified.ResourceType{unified.ResourceTypeNetworkShare}
	case "network-endpoint", "network-endpoints", "endpoint", "endpoints", "availability":
		return []unified.ResourceType{unified.ResourceTypeNetworkEndpoint}
	default:
		return nil
	}
}

func parseSources(raw string) map[unified.DataSource]struct{} {
	result := make(map[unified.DataSource]struct{})
	for _, part := range splitCSV(raw) {
		switch part {
		case "proxmox":
			result[unified.SourceProxmox] = struct{}{}
		case "agent":
			result[unified.SourceAgent] = struct{}{}
		case "docker":
			result[unified.SourceDocker] = struct{}{}
		case "pbs":
			result[unified.SourcePBS] = struct{}{}
		case "pmg":
			result[unified.SourcePMG] = struct{}{}
		case "kubernetes":
			result[unified.SourceK8s] = struct{}{}
		case "truenas":
			result[unified.SourceTrueNAS] = struct{}{}
		case "vmware", "vmware-vsphere":
			result[unified.SourceVMware] = struct{}{}
		case "availability":
			result[unified.SourceAvailability] = struct{}{}
		}
	}
	return result
}

func parseStatuses(raw string) map[unified.ResourceStatus]struct{} {
	result := make(map[unified.ResourceStatus]struct{})
	for _, part := range splitCSV(raw) {
		switch part {
		case "online":
			result[unified.StatusOnline] = struct{}{}
		case "offline":
			result[unified.StatusOffline] = struct{}{}
		case "warning":
			result[unified.StatusWarning] = struct{}{}
		case "unknown":
			result[unified.StatusUnknown] = struct{}{}
		}
	}
	return result
}

func parseTags(raw string) map[string]struct{} {
	result := make(map[string]struct{})
	for _, part := range splitCSV(raw) {
		if part == "" {
			continue
		}
		result[strings.ToLower(part)] = struct{}{}
	}
	return result
}

func attachDiscoveryTargets(resources []unified.Resource) {
	for i := range resources {
		attachDiscoveryTarget(&resources[i])
	}
}

func attachDiscoveryTarget(resource *unified.Resource) {
	if resource == nil {
		return
	}
	if target := buildDiscoveryTarget(*resource); target != nil {
		resource.DiscoveryTarget = target
	}
}

func attachMetricsTargets(resources []unified.Resource, registry *unified.ResourceRegistry) {
	for i := range resources {
		attachMetricsTarget(&resources[i], registry)
	}
}

func attachMetricsTarget(resource *unified.Resource, registry *unified.ResourceRegistry) {
	if resource == nil || registry == nil {
		return
	}
	resource.MetricsTarget = registry.MetricsTarget(resource.ID)
}

// resourceContractType maps internal unified resource shapes onto the canonical
// REST resource-type contract without exposing legacy aliases.
func resourceContractType(r unified.Resource) unified.ResourceType {
	return unified.ContractResourceType(r)
}

// ContractType maps an internal resource shape onto the public API contract.
func ContractType(resource unified.Resource) unified.ResourceType {
	return resourceContractType(resource)
}

// AttachDiscoveryTarget projects the canonical discovery target metadata.
func AttachDiscoveryTarget(resource *unified.Resource) {
	attachDiscoveryTarget(resource)
}

// applyResourceContractTypes rewrites Type fields on the response slice so the
// REST API exposes the canonical resource-type contract.
func applyResourceContractTypes(resources []unified.Resource) {
	for i := range resources {
		resources[i].Type = resourceContractType(resources[i])
	}
}

// computeResourceContractByType builds the ByType aggregation using the
// canonical REST resource-type contract. Does not mutate the input slice.
func computeResourceContractByType(resources []unified.Resource) map[unified.ResourceType]int {
	m := make(map[unified.ResourceType]int, 8)
	for _, r := range resources {
		m[resourceContractType(r)]++
	}
	return m
}

func computeResourceContractStats(resources []unified.Resource) unified.ResourceStats {
	stats := unified.ResourceStats{
		Total:    len(resources),
		ByType:   make(map[unified.ResourceType]int, 8),
		ByStatus: make(map[unified.ResourceStatus]int, 8),
		BySource: make(map[unified.DataSource]int, 8),
	}
	for _, resource := range resources {
		stats.ByType[resourceContractType(resource)]++
		stats.ByStatus[resource.Status]++
		for _, source := range resource.Sources {
			stats.BySource[source]++
		}
	}
	admission := unified.BuildPlatformAdmission(resources)
	stats.PlatformAdmission = &admission
	return stats
}

func resourcePolicyPostureAggregation(resources []unified.Resource) *unified.ResourcePolicyPostureSummary {
	canonicalResources := unified.RefreshCanonicalMetadataSlice(resources)
	return unified.ResourcePolicyPostureContract(unified.SummarizePolicyPosture(canonicalResources))
}

func buildDiscoveryTarget(resource unified.Resource) *unified.DiscoveryTarget {
	switch unified.CanonicalResourceType(resource.Type) {
	case unified.ResourceTypeAgent:
		return hostDiscoveryTarget(resource)
	case unified.ResourceTypeVM:
		return proxmoxGuestDiscoveryTarget(resource, "vm")
	case unified.ResourceTypeSystemContainer:
		return proxmoxGuestDiscoveryTarget(resource, "system-container")
	case unified.ResourceTypeAppContainer:
		return dockerContainerDiscoveryTarget(resource)
	case unified.ResourceTypePBS:
		return hostDiscoveryTarget(resource)
	case unified.ResourceTypePMG:
		return hostDiscoveryTarget(resource)
	case unified.ResourceTypeCeph:
		return cephDiscoveryTarget(resource)
	case unified.ResourceTypeK8sCluster:
		return kubernetesDiscoveryTarget(resource)
	case unified.ResourceTypeK8sNode:
		return kubernetesDiscoveryTarget(resource)
	case unified.ResourceTypePod:
		return kubernetesDiscoveryTarget(resource)
	case unified.ResourceTypeK8sDeployment:
		return kubernetesDiscoveryTarget(resource)
	case unified.ResourceTypePhysicalDisk:
		return physicalDiskDiscoveryTarget(resource)
	default:
		return nil
	}
}

func cephDiscoveryTarget(resource unified.Resource) *unified.DiscoveryTarget {
	if resource.Ceph == nil {
		return nil
	}
	hostID := firstNonEmptyTrimmed(
		resource.Ceph.FSID,
		resource.Name,
		resource.ID,
	)
	if hostID == "" {
		return nil
	}
	return &unified.DiscoveryTarget{
		ResourceType: "ceph",
		AgentID:      hostID,
		ResourceID:   resource.ID,
		Hostname:     resource.Name,
	}
}

func hostDiscoveryTarget(resource unified.Resource) *unified.DiscoveryTarget {
	linkedAgentID := ""
	agentBacked := hasSource(resource.Sources, unified.SourceAgent) || resource.Agent != nil
	if agentBacked {
		linkedAgentID = proxmoxLinkedAgentID(resource.Proxmox)
	}
	if linkedAgentID != "" {
		agentBacked = true
	}
	hostID := firstNonEmptyTrimmed(
		agentID(resource.Agent),
		linkedAgentID,
		dockerAgentID(resource.Docker),
		proxmoxNodeName(resource.Proxmox),
		agentHostname(resource.Agent),
		dockerHostname(resource.Docker),
		pbsHostname(resource.PBS),
		pmgHostname(resource.PMG),
		firstResourceHostname(resource),
		resource.Name,
		resource.ID,
	)
	if hostID == "" {
		return nil
	}
	return &unified.DiscoveryTarget{
		ResourceType: "agent",
		AgentID:      hostID,
		ResourceID:   hostID,
		Hostname: firstNonEmptyTrimmed(
			agentHostname(resource.Agent),
			proxmoxNodeName(resource.Proxmox),
			dockerHostname(resource.Docker),
			pbsHostname(resource.PBS),
			pmgHostname(resource.PMG),
			firstResourceHostname(resource),
			resource.Name,
			hostID,
		),
	}
}

func dockerContainerDiscoveryTarget(resource unified.Resource) *unified.DiscoveryTarget {
	if resource.Docker == nil {
		return nil
	}
	hostID := strings.TrimSpace(resource.Docker.AgentID)
	if hostID == "" {
		return nil
	}
	resourceID := firstNonEmptyTrimmed(
		resource.Name,
		resource.Docker.ContainerID,
		resource.ID,
	)
	if resourceID == "" {
		return nil
	}
	return &unified.DiscoveryTarget{
		ResourceType: "app-container",
		AgentID:      hostID,
		ResourceID:   resourceID,
		Hostname: firstNonEmptyTrimmed(
			resource.Docker.Hostname,
			firstResourceHostname(resource),
			resource.Name,
		),
	}
}

func proxmoxGuestDiscoveryTarget(resource unified.Resource, resourceType string) *unified.DiscoveryTarget {
	if resource.Proxmox == nil || resource.Proxmox.NodeName == "" || resource.Proxmox.VMID == 0 {
		return nil
	}
	resourceID := strconv.Itoa(resource.Proxmox.VMID)
	hostID := proxmoxLinkedAgentID(resource.Proxmox)
	if hostID == "" || resourceID == "" {
		return nil
	}
	return &unified.DiscoveryTarget{
		ResourceType: string(resourceType),
		AgentID:      hostID,
		ResourceID:   resourceID,
		Hostname: firstNonEmptyTrimmed(
			firstResourceHostname(resource),
			resource.Name,
			resourceID,
		),
	}
}

func kubernetesDiscoveryTarget(resource unified.Resource) *unified.DiscoveryTarget {
	if resource.Kubernetes == nil {
		return nil
	}
	resourceType := unified.CanonicalResourceType(resource.Type)

	hostID := firstNonEmptyTrimmed(
		resource.Kubernetes.AgentID,
		resource.Kubernetes.ClusterID,
		resource.Kubernetes.ClusterName,
	)
	if hostID == "" {
		return nil
	}

	resourceID := ""
	switch resourceType {
	case unified.ResourceTypeK8sCluster:
		resourceID = firstNonEmptyTrimmed(
			resource.Kubernetes.ClusterID,
			resource.Kubernetes.ClusterName,
			resource.Name,
		)
	case unified.ResourceTypeK8sNode:
		resourceID = firstNonEmptyTrimmed(
			resource.Kubernetes.NodeUID,
			resource.Kubernetes.NodeName,
			resource.Name,
		)
	case unified.ResourceTypeK8sDeployment:
		resourceID = firstNonEmptyTrimmed(
			resource.Kubernetes.DeploymentUID,
			kubernetesNamespacedName(resource.Kubernetes.Namespace, resource.Name),
			resource.Name,
		)
	case unified.ResourceTypePod:
		resourceID = firstNonEmptyTrimmed(
			resource.Kubernetes.PodUID,
			kubernetesNamespacedName(resource.Kubernetes.Namespace, resource.Name),
			resource.Name,
		)
	default:
		return nil
	}
	if resourceID == "" {
		return nil
	}

	return &unified.DiscoveryTarget{
		ResourceType: string(resourceType),
		AgentID:      hostID,
		ResourceID:   resourceID,
		Hostname: firstNonEmptyTrimmed(
			resource.Kubernetes.ClusterName,
			resource.Kubernetes.Context,
			resource.Name,
		),
	}
}

func physicalDiskDiscoveryTarget(resource unified.Resource) *unified.DiscoveryTarget {
	if resource.PhysicalDisk == nil {
		return nil
	}
	hostID := ""
	if resource.Proxmox != nil {
		hostID = resource.Proxmox.NodeName
	}
	if hostID == "" {
		hostID = firstNonEmptyTrimmed(firstResourceHostname(resource), resource.Name)
	}
	if hostID == "" {
		return nil
	}
	return &unified.DiscoveryTarget{
		ResourceType: "disk",
		AgentID:      hostID,
		ResourceID:   resource.ID,
		Hostname:     hostID,
	}
}

func kubernetesNamespacedName(namespace, name string) string {
	ns := strings.TrimSpace(namespace)
	n := strings.TrimSpace(name)
	if ns == "" {
		return n
	}
	if n == "" {
		return ns
	}
	return ns + "/" + n
}

func firstResourceHostname(resource unified.Resource) string {
	for _, hostname := range resource.Identity.Hostnames {
		trimmed := strings.TrimSpace(hostname)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func hasSource(sources []unified.DataSource, target unified.DataSource) bool {
	for _, source := range sources {
		if source == target {
			return true
		}
	}
	return false
}

func agentID(agent *unified.AgentData) string {
	if agent == nil {
		return ""
	}
	return agent.AgentID
}

func dockerAgentID(docker *unified.DockerData) string {
	if docker == nil {
		return ""
	}
	return docker.AgentID
}

func agentHostname(agent *unified.AgentData) string {
	if agent == nil {
		return ""
	}
	return agent.Hostname
}

func proxmoxLinkedAgentID(proxmox *unified.ProxmoxData) string {
	if proxmox == nil {
		return ""
	}
	return proxmox.LinkedAgentID
}

func proxmoxNodeName(proxmox *unified.ProxmoxData) string {
	if proxmox == nil {
		return ""
	}
	return proxmox.NodeName
}

func dockerHostname(docker *unified.DockerData) string {
	if docker == nil {
		return ""
	}
	return docker.Hostname
}

func pbsHostname(pbs *unified.PBSData) string {
	if pbs == nil {
		return ""
	}
	return pbs.Hostname
}

func pmgHostname(pmg *unified.PMGData) string {
	if pmg == nil {
		return ""
	}
	return pmg.Hostname
}

func splitCSV(raw string) []string {
	raw = strings.NewReplacer("%2c", ",", "%2C", ",").Replace(raw)
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(strings.ToLower(part))
		if part == "" {
			continue
		}
		out = append(out, part)
	}
	return out
}

func parseIntDefault(raw string, def int) int {
	if raw == "" {
		return def
	}
	val, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return val
}

// getUserID attempts to resolve the user ID for auditing.
func getUserID(r *http.Request) string {
	return auth.GetUser(r.Context())
}

func sanitizeError(err error, genericMessage string) string {
	if err != nil {
		log.Error().Err(err).Msg(genericMessage)
	}
	return genericMessage
}
