package unifiedresources

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// ResourceHealthVerdict is the canonical fleet-posture vocabulary shared by
// resource payloads and the lightweight state summary. It deliberately keeps
// powered-off workloads separate from failures and stale data separate from a
// verified all-clear.
type ResourceHealthVerdict string

const (
	HealthOK        ResourceHealthVerdict = "ok"
	HealthAttention ResourceHealthVerdict = "attention"
	HealthCritical  ResourceHealthVerdict = "critical"
	HealthStale     ResourceHealthVerdict = "stale"
	HealthOff       ResourceHealthVerdict = "off"
	HealthUnknown   ResourceHealthVerdict = "unknown"
)

const resourceBackupStaleAfter = 7 * 24 * time.Hour

type ResourceHealthReason struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

type ResourceHealth struct {
	Verdict ResourceHealthVerdict  `json:"verdict"`
	Reasons []ResourceHealthReason `json:"reasons"`
}

// ResourceHealthAlert is the minimal alert contract needed to compute fleet
// posture without coupling the unified-resource package to alert internals.
// ResourceID is the alert's own reference, which for a Docker service or
// container, a filesystem, a pool or a physical disk is not a resource ID.
// OwnerID is the resource that reference belongs to in current inventory
// (BindResourceHealthAlertOwners).
type ResourceHealthAlert struct {
	ResourceID string
	OwnerID    string
	Level      string
	Type       string
	Metadata   map[string]any
}

// ResourceHealthAlertOwnerResolver names the resource an active alert is about
// in current inventory, or "" when none is certain.
type ResourceHealthAlertOwnerResolver interface {
	ResolveActiveAlertOwner(ref string, metadata map[string]any) string
}

// ResourceHealthAlertsFromActive projects active alerts onto the facts the
// health verdict reads. Callers bind owners before evaluating resources.
func ResourceHealthAlertsFromActive(active []models.Alert) []ResourceHealthAlert {
	if len(active) == 0 {
		return nil
	}
	out := make([]ResourceHealthAlert, 0, len(active))
	for i := range active {
		out = append(out, ResourceHealthAlert{
			ResourceID: active[i].ResourceID,
			Level:      active[i].Level,
			Type:       active[i].Type,
			Metadata:   active[i].Metadata,
		})
	}
	return out
}

// BindResourceHealthAlertOwners returns the alerts with each one's owner
// resolved against the inventory the evaluated resources came from. Without a
// resolver an alert only reaches a resource whose own ID it carries.
func BindResourceHealthAlertOwners(alerts []ResourceHealthAlert, owners any) []ResourceHealthAlert {
	resolver, ok := owners.(ResourceHealthAlertOwnerResolver)
	if !ok || len(alerts) == 0 {
		return alerts
	}
	out := make([]ResourceHealthAlert, len(alerts))
	copy(out, alerts)
	for i := range out {
		out[i].OwnerID = resolver.ResolveActiveAlertOwner(out[i].ResourceID, out[i].Metadata)
	}
	return out
}

// ResolveActiveAlertOwner answers for a live alert, so unlike history
// correlation it accepts any exact current source identity, including a
// container's short ID. It never matches display names. A Proxmox disk alert
// names a device path, which is not identity, so the hardware the alert
// recorded decides.
func (rr *ResourceRegistry) ResolveActiveAlertOwner(ref string, metadata map[string]any) string {
	if rr == nil {
		return ""
	}
	ref = CanonicalResourceID(ref)
	if isProxmoxPhysicalDiskAlertReference(ref) {
		return rr.proxmoxDiskAlertOwner(ref, metadata)
	}
	if id, ok := resolveCanonicalAlertResourceID(rr, ref); ok {
		return id
	}
	binding, _ := rr.ResolveAlertResourceReference(ref)
	return binding.ResourceID
}

func (a *MonitorAdapter) ResolveActiveAlertOwner(ref string, metadata map[string]any) string {
	return a.currentRegistry().ResolveActiveAlertOwner(ref, metadata)
}

// EvaluateResourceHealth returns one deterministic verdict. Precedence is
// significant: live alert evidence wins over stale telemetry, while a stopped
// workload is neutral only when no warning or critical evidence exists. The
// first reason explains any verdict other than ok. When a stronger verdict
// wins over a stale source, the stale reason follows it, so a surface can still
// say the resource stopped reporting instead of presenting its last readings as
// live. An old backup is stated last, as backup_stale, and never changes the
// verdict: how often a guest is backed up is the operator's schedule, not a
// fault, so an otherwise healthy guest stays ok and carries the reason.
var emptyHealthReasons = []ResourceHealthReason{}

func EvaluateResourceHealth(resource Resource, alerts []ResourceHealthAlert, now time.Time) ResourceHealth {
	return evaluateResourceHealthPtr(&resource, alerts, now)
}

// EvaluateResourceHealthPtr evaluates fleet posture without copying the caller's
// Resource value. Callers must not mutate the returned Reasons slice in place.
func EvaluateResourceHealthPtr(resource *Resource, alerts []ResourceHealthAlert, now time.Time) ResourceHealth {
	if resource == nil {
		return evaluateResourceHealthPtr(&Resource{}, alerts, now)
	}
	return evaluateResourceHealthPtr(resource, alerts, now)
}

// ResourceHealthDependsOnClock reports whether passing a different wall-clock
// time can change a resource's verdict or reasons when alerts are absent.
func ResourceHealthDependsOnClock(resource *Resource) bool {
	if resource == nil {
		return false
	}
	return resourceHasStaleSourcePtr(resource) || resourceHasBackupTimestampPtr(resource)
}

func evaluateResourceHealthPtr(resource *Resource, alerts []ResourceHealthAlert, now time.Time) ResourceHealth {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	health := evaluateResourceHealthVerdictPtr(resource, alerts, now)
	if health.Verdict != HealthStale && health.Verdict != HealthOK && resourceHasStaleSourcePtr(resource) {
		health.Reasons = append(health.Reasons, ResourceHealthReason{
			Code:   "telemetry_stale",
			Detail: formatHealthAge(resourceStaleAge(resource, now)),
		})
	}
	if backupAge, stale := staleResourceBackupPtr(resource, now); stale {
		health.Reasons = append(health.Reasons, ResourceHealthReason{
			Code:   "backup_stale",
			Detail: fmt.Sprintf("%dd", int(backupAge.Hours()/24)),
		})
	}
	return health
}

func evaluateResourceHealthVerdictPtr(resource *Resource, alerts []ResourceHealthAlert, now time.Time) ResourceHealth {

	matchingAlerts := matchingResourceHealthAlertsPtr(resource, alerts)
	for _, alert := range matchingAlerts {
		if strings.EqualFold(strings.TrimSpace(alert.Level), "critical") {
			return healthWithReason(HealthCritical, "critical_alert", strings.TrimSpace(alert.Type))
		}
	}

	if availabilityFailureConfirmedPtr(resource) {
		return healthWithReason(HealthCritical, "availability_failed", availabilityFailureDetailPtr(resource))
	}
	if strings.EqualFold(strings.TrimSpace(string(resource.IncidentSeverity)), "critical") {
		return healthWithReason(HealthCritical, firstNonEmptyHealthCode(resource.IncidentCode, "critical_incident"), "")
	}
	if isInfrastructureHealthResourceType(resource.Type) && resourceIsOfflinePtr(resource) {
		return healthWithReason(HealthCritical, "offline", "")
	}

	if len(matchingAlerts) > 0 {
		return healthWithReason(HealthAttention, "warning_alert", strings.TrimSpace(matchingAlerts[0].Type))
	}
	if resource.IncidentSeverity != "" && !strings.EqualFold(strings.TrimSpace(string(resource.IncidentSeverity)), "none") {
		return healthWithReason(HealthAttention, firstNonEmptyHealthCode(resource.IncidentCode, "resource_risk"), "")
	}

	if resourceHasStaleSourcePtr(resource) {
		return healthWithReason(HealthStale, "telemetry_stale", formatHealthAge(resourceStaleAge(resource, now)))
	}
	if resourceHasUnknownSourcePtr(resource) && resource.LastSeen.IsZero() {
		return healthWithReason(HealthUnknown, "telemetry_missing", "")
	}
	if isWorkloadHealthResourceType(resource.Type) && resourceIsOffPtr(resource) {
		return healthWithReason(HealthOff, "powered_off", "")
	}

	switch strings.ToLower(strings.TrimSpace(string(resource.Status))) {
	case "online", "running", "ready", "healthy", "available", "active", "up":
		// A positive provider status without an observation timestamp is not
		// enough to prove current health. Some compatibility and synthetic
		// producers do not populate SourceStatus, so keep this guard at the
		// canonical verdict boundary rather than relying on that map alone.
		if resource.LastSeen.IsZero() {
			return healthWithReason(HealthUnknown, "telemetry_missing", "")
		}
		return ResourceHealth{Verdict: HealthOK, Reasons: emptyHealthReasons}
	case "warning", "degraded", "unhealthy", "pending":
		return healthWithReason(HealthAttention, "degraded", "")
	case "offline", "down", "failed", "error":
		return healthWithReason(HealthCritical, "offline", "")
	default:
		return healthWithReason(HealthUnknown, "status_unknown", "")
	}
}

// AttachResourceHealth returns a shallow copy with backend-owned health
// envelopes. Callers can safely pass registry-backed slices without mutating
// the canonical store.
func AttachResourceHealth(resources []Resource, alerts []ResourceHealthAlert, now time.Time) []Resource {
	if len(resources) == 0 {
		return resources
	}
	out := make([]Resource, len(resources))
	copy(out, resources)
	AttachResourceHealthInPlace(out, alerts, now)
	return out
}

// AttachResourceHealthInPlace evaluates and attaches health envelopes directly
// onto a caller-owned slice without allocating a copy.
func AttachResourceHealthInPlace(resources []Resource, alerts []ResourceHealthAlert, now time.Time) {
	if len(resources) == 0 {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	healths := make([]ResourceHealth, len(resources))
	for i := range resources {
		healths[i] = evaluateResourceHealthPtr(&resources[i], alerts, now)
		resources[i].Health = &healths[i]
	}
}

// Use cap==len==1 on static reason slices so appending telemetry_stale or
// backup_stale in evaluateResourceHealthPtr always allocates a new backing
// array.
var (
	reasonsOffline          = []ResourceHealthReason{{Code: "offline"}}[:1:1]
	reasonsPoweredOff       = []ResourceHealthReason{{Code: "powered_off"}}[:1:1]
	reasonsDegraded         = []ResourceHealthReason{{Code: "degraded"}}[:1:1]
	reasonsStatusUnknown    = []ResourceHealthReason{{Code: "status_unknown"}}[:1:1]
	reasonsTelemetryMissing = []ResourceHealthReason{{Code: "telemetry_missing"}}[:1:1]
	reasonsCriticalIncident = []ResourceHealthReason{{Code: "critical_incident"}}[:1:1]
	reasonsResourceRisk     = []ResourceHealthReason{{Code: "resource_risk"}}[:1:1]
)

func healthWithReason(verdict ResourceHealthVerdict, code, detail string) ResourceHealth {
	c := strings.TrimSpace(code)
	d := strings.TrimSpace(detail)
	if d == "" {
		switch c {
		case "offline":
			return ResourceHealth{Verdict: verdict, Reasons: reasonsOffline}
		case "powered_off":
			return ResourceHealth{Verdict: verdict, Reasons: reasonsPoweredOff}
		case "degraded":
			return ResourceHealth{Verdict: verdict, Reasons: reasonsDegraded}
		case "status_unknown":
			return ResourceHealth{Verdict: verdict, Reasons: reasonsStatusUnknown}
		case "telemetry_missing":
			return ResourceHealth{Verdict: verdict, Reasons: reasonsTelemetryMissing}
		case "critical_incident":
			return ResourceHealth{Verdict: verdict, Reasons: reasonsCriticalIncident}
		case "resource_risk":
			return ResourceHealth{Verdict: verdict, Reasons: reasonsResourceRisk}
		}
	}
	return ResourceHealth{
		Verdict: verdict,
		Reasons: []ResourceHealthReason{{Code: c, Detail: d}},
	}
}

func matchingResourceHealthAlertsPtr(resource *Resource, alerts []ResourceHealthAlert) []ResourceHealthAlert {
	if len(alerts) == 0 {
		return nil
	}
	ids := map[string]struct{}{}
	add := func(value string) {
		if normalized := strings.TrimSpace(value); normalized != "" {
			ids[normalized] = struct{}{}
		}
	}
	add(resource.ID)
	for _, id := range resource.SupersededCanonicalIDs {
		add(id)
	}
	if resource.Canonical != nil {
		add(resource.Canonical.PrimaryID)
		for _, id := range resource.Canonical.SupersededIDs {
			add(id)
		}
	}
	if resource.Proxmox != nil {
		add(resource.Proxmox.SourceID)
	}
	// Presentation folds a Docker host's row into its machine's, so an owner
	// resolved to the folded row still has to reach the row that is shown.
	if resource.Docker != nil && CanonicalResourceType(resource.Type) == ResourceTypeAgent {
		if hostID := strings.TrimSpace(resource.Docker.HostSourceID); hostID != "" {
			add("docker:" + hostID)
		}
	}

	matching := make([]ResourceHealthAlert, 0, 1)
	for _, alert := range alerts {
		if healthAlertSeverity(alert.Level) == 0 {
			continue
		}
		_, named := ids[strings.TrimSpace(alert.ResourceID)]
		_, owned := ids[alert.OwnerID]
		if named || (owned && alert.OwnerID != "") {
			matching = append(matching, alert)
		}
	}
	sort.SliceStable(matching, func(i, j int) bool {
		return healthAlertSeverity(matching[i].Level) > healthAlertSeverity(matching[j].Level)
	})
	return matching
}

func healthAlertSeverity(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "critical":
		return 2
	case "warning", "warn":
		return 1
	default:
		return 0
	}
}

// availabilityFailureConfirmed reads the compatibility summary, which ranks a
// confirmed outage on any attached check first.
func availabilityFailureConfirmedPtr(resource *Resource) bool {
	return resource.Availability != nil && availabilityOutageConfirmed(*resource.Availability)
}

func availabilityFailureDetailPtr(resource *Resource) string {
	if resource.Availability == nil {
		return ""
	}
	// Keep operator/configured error text out of fleet summaries. The stable
	// application failure code is enough for presentation and cannot contain a
	// probed response body, credential, or customer hostname.
	return strings.TrimSpace(resource.Availability.ApplicationFailureCode)
}

func firstNonEmptyHealthCode(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func isWorkloadHealthResourceType(resourceType ResourceType) bool {
	switch CanonicalResourceType(resourceType) {
	case ResourceTypeVM, ResourceTypeSystemContainer, ResourceTypeAppContainer, ResourceTypePod:
		return true
	default:
		return false
	}
}

func isInfrastructureHealthResourceType(resourceType ResourceType) bool {
	switch CanonicalResourceType(resourceType) {
	case ResourceTypeAgent, ResourceTypePBS, ResourceTypePMG, ResourceTypeK8sCluster, ResourceTypeK8sNode:
		return true
	default:
		return false
	}
}

func resourceIsOfflinePtr(resource *Resource) bool {
	switch strings.ToLower(strings.TrimSpace(string(resource.Status))) {
	case "offline", "down", "failed", "error":
		return true
	default:
		return false
	}
}

func resourceIsOffPtr(resource *Resource) bool {
	if resource.Proxmox != nil {
		switch strings.ToLower(strings.TrimSpace(resource.Proxmox.RuntimeStatus)) {
		case "stopped", "offline", "off", "halted", "paused", "suspended":
			return true
		}
	}
	switch strings.ToLower(strings.TrimSpace(string(resource.Status))) {
	case "stopped", "offline", "off", "halted", "paused", "suspended":
		return true
	default:
		return false
	}
}

func resourceHasBackupTimestampPtr(resource *Resource) bool {
	if resource.Proxmox == nil || resource.Proxmox.LastBackup.IsZero() {
		return false
	}
	resourceType := CanonicalResourceType(resource.Type)
	return resourceType == ResourceTypeVM || resourceType == ResourceTypeSystemContainer
}

func staleResourceBackupPtr(resource *Resource, now time.Time) (time.Duration, bool) {
	if !resourceHasBackupTimestampPtr(resource) {
		return 0, false
	}
	age := now.Sub(resource.Proxmox.LastBackup)
	return age, age > resourceBackupStaleAfter
}

func resourceHasStaleSourcePtr(resource *Resource) bool {
	for _, source := range resource.SourceStatus {
		if strings.EqualFold(strings.TrimSpace(source.Status), "stale") {
			return true
		}
	}
	return false
}

// resourceStaleAge returns the age of the oldest stale source on the resource.
// Multi-source resources (such as a host where Docker still reports while the
// host agent has stopped) keep a fresh top-level LastSeen from the active
// source, so using resource.LastSeen would misreport stale telemetry as 0m.
func resourceStaleAge(resource *Resource, now time.Time) time.Duration {
	var oldest time.Time
	for _, source := range resource.SourceStatus {
		if !strings.EqualFold(strings.TrimSpace(source.Status), "stale") {
			continue
		}
		if source.LastSeen.IsZero() {
			continue
		}
		if oldest.IsZero() || source.LastSeen.Before(oldest) {
			oldest = source.LastSeen
		}
	}
	if !oldest.IsZero() {
		return now.Sub(oldest)
	}
	if resource.Agent != nil && resource.Agent.Stale && resource.Agent.LastReportAt != nil && !resource.Agent.LastReportAt.IsZero() {
		return now.Sub(*resource.Agent.LastReportAt)
	}
	if !resource.LastSeen.IsZero() {
		return now.Sub(resource.LastSeen)
	}
	return 0
}

func resourceHasUnknownSourcePtr(resource *Resource) bool {
	if len(resource.SourceStatus) == 0 {
		return false
	}
	for _, source := range resource.SourceStatus {
		if strings.EqualFold(strings.TrimSpace(source.Status), "unknown") {
			return true
		}
	}
	return false
}

func formatHealthAge(age time.Duration) string {
	if age <= 0 {
		return ""
	}
	if age >= 24*time.Hour {
		return fmt.Sprintf("%dd", int(age.Hours()/24))
	}
	if age >= time.Hour {
		return fmt.Sprintf("%dh", int(age.Hours()))
	}
	return fmt.Sprintf("%dm", int(age.Minutes()))
}
