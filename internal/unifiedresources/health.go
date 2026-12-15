package unifiedresources

import (
	"fmt"
	"sort"
	"strings"
	"time"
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
type ResourceHealthAlert struct {
	ResourceID string
	Level      string
	Type       string
}

// EvaluateResourceHealth returns one deterministic verdict. Precedence is
// significant: live alert evidence wins over stale telemetry, while a stopped
// workload is neutral only when no warning or critical evidence exists. The
// first reason always explains the verdict. When a stronger verdict wins over
// a stale source, the stale reason follows it, so a surface can still say the
// resource stopped reporting instead of presenting its last readings as live.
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
			Detail: formatHealthAge(now.Sub(resource.LastSeen)),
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
	if backupAge, stale := staleResourceBackupPtr(resource, now); stale {
		return healthWithReason(HealthAttention, "backup_stale", fmt.Sprintf("%dd", int(backupAge.Hours()/24)))
	}

	if resourceHasStaleSourcePtr(resource) {
		return healthWithReason(HealthStale, "telemetry_stale", formatHealthAge(now.Sub(resource.LastSeen)))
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

// Use cap==len==1 on static reason slices so appending telemetry_stale in
// evaluateResourceHealthPtr always allocates a new backing array.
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

	matching := make([]ResourceHealthAlert, 0, 1)
	for _, alert := range alerts {
		if _, ok := ids[strings.TrimSpace(alert.ResourceID)]; ok && healthAlertSeverity(alert.Level) > 0 {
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
