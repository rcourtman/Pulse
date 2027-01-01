package api

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
)

// handleAgentMetricHistory serves get_metric_history. Agents hold canonical
// resource ids, while the metrics store keys history by each resource's
// MetricsTarget. This resolves one into the other and hands the read to
// handleMetricsHistory, which owns tiers, fallbacks and downsampling, so an
// agent and the history charts read the same series.
func (r *Router) handleAgentMetricHistory(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		writeAgentContextError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	query, problem := parseAgentMetricHistoryQuery(req.URL.Query())
	if problem != "" {
		writeAgentContextError(w, http.StatusBadRequest, problem)
		return
	}
	if r.resourceHandlers == nil {
		writeAgentContextError(w, http.StatusServiceUnavailable, "Resource inventory unavailable")
		return
	}
	registry, err := r.resourceHandlers.buildRegistry(GetOrgID(req.Context()))
	if err != nil || registry == nil {
		writeAgentContextError(w, http.StatusServiceUnavailable, "Resource inventory unavailable")
		return
	}
	_, canonicalID, ok := registry.GetByReference(query.resourceID)
	if !ok || canonicalID == "" {
		writeAgentContextError(w, http.StatusNotFound, "Unknown resourceId: use a canonical id from get_fleet_context")
		return
	}
	// The registry derives the target from the resource's source mappings,
	// as it does for the resources API; a stored resource may carry none.
	metricsTarget := registry.MetricsTarget(canonicalID)
	if metricsTarget == nil || metricsTarget.ResourceType == "" || metricsTarget.ResourceID == "" {
		writeJSONError(w, http.StatusNotFound, agentcapabilities.AgentErrCodeMetricHistoryNotRecorded,
			"Pulse records no metric history for this resource")
		return
	}

	target := url.Values{}
	target.Set("resourceType", metricsTarget.ResourceType)
	target.Set("resourceId", metricsTarget.ResourceID)
	target.Set("range", query.timeRange)
	target.Set("maxPoints", strconv.Itoa(query.maxPoints))
	if query.metric != "" {
		target.Set("metric", query.metric)
	}
	delegated := req.Clone(req.Context())
	delegated.URL.RawQuery = target.Encode()
	r.handleMetricsHistory(w, delegated)
}

// metricHistoryTargetID returns the key the live metrics history records a
// resource under, as the charts read it, or "" when the resource is unknown or has no recorded metrics.
func (r *Router) metricHistoryTargetID(orgID, reference string) string {
	if r.resourceHandlers == nil {
		return ""
	}
	registry, err := r.resourceHandlers.buildRegistry(orgID)
	if err != nil || registry == nil {
		return ""
	}
	_, canonicalID, ok := registry.GetByReference(reference)
	if !ok {
		return ""
	}
	target := registry.MetricsTarget(canonicalID)
	if target == nil {
		return ""
	}
	switch target.ResourceType {
	case "agent":
		return "agent:" + target.ResourceID
	case "docker-host":
		return "dockerHost:" + target.ResourceID
	case "app-container":
		return "docker:" + target.ResourceID
	default:
		return target.ResourceID
	}
}

type agentMetricHistoryQuery struct {
	resourceID string
	metric     string
	timeRange  string
	maxPoints  int
}

// parseAgentMetricHistoryQuery reads the get_metric_history inputs. Malformed
// values are a 400 with a reason rather than a silent default, so an agent
// learns what it sent wrong.
func parseAgentMetricHistoryQuery(values url.Values) (agentMetricHistoryQuery, string) {
	query := agentMetricHistoryQuery{
		resourceID: strings.TrimSpace(values.Get(agentcapabilities.ResourceIDArgumentName)),
		metric:     strings.TrimSpace(values.Get("metric")),
		timeRange:  agentcapabilities.MetricHistoryDefaultRange,
		maxPoints:  agentcapabilities.MetricHistoryDefaultMaxPoints,
	}
	if query.resourceID == "" {
		return query, "resourceId is required"
	}
	if raw := strings.ToLower(strings.TrimSpace(values.Get("range"))); raw != "" {
		if !slices.Contains(agentcapabilities.MetricHistoryRanges, raw) {
			return query, "range must be one of " + strings.Join(agentcapabilities.MetricHistoryRanges, ", ")
		}
		query.timeRange = raw
	}
	if raw := strings.TrimSpace(values.Get("maxPoints")); raw != "" {
		maxPoints, err := strconv.Atoi(raw)
		if err != nil || maxPoints < 1 {
			return query, "maxPoints must be a positive integer"
		}
		query.maxPoints = min(maxPoints, agentcapabilities.MetricHistoryMaxPoints)
	}
	return query, ""
}
