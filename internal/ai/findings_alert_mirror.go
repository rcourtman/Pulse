// findings_alert_mirror.go decides when a Patrol finding restates an active
// alert. Real-time alerts own down, threshold, and age conditions; Patrol's
// deterministic watchers (Proxmox guest lifecycle, PDM bridge, signal
// detection) and the model can still emit a finding for the same resource
// and condition. Rather than dropping those findings, Patrol stamps them
// with the alert they mirror after every run so the attention surface can
// fold them under the alert and the findings list can demote them into an
// expansion. The matcher is deliberately conservative: it requires the same
// canonical resource and a recognised condition class on both sides, or an
// explicit AlertIdentifier link.
package ai

import (
	"regexp"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// alertMirrorCandidate is the minimal alert shape the matcher needs.
// ResourceID is the alert's own reference ("docker:<host>/<container>", a
// Proxmox source ID); CanonicalResourceID is the unified resource it resolves
// to in current inventory. It stays empty when inventory does not bind the
// reference or binds only an owner the alert shares with sibling components
// (a host's filesystems or sensors, a storage's ZFS pool), so a finding about
// one filesystem never folds under another's alert.
type alertMirrorCandidate struct {
	ID                  string
	ResourceID          string
	CanonicalResourceID string
	Type                string
	Level               string
	// FilesystemOwner is the machine a filesystem's alert belongs to, and
	// Mountpoint the filesystem. Folding ignores them.
	FilesystemOwner string
	Mountpoint      string
}

// Condition classes shared by alerts and findings. An empty class never
// matches, so unknown alert types and free-form findings are left alone.
const (
	mirrorConditionDown            = "down"
	mirrorConditionRestartLoop     = "restart-loop"
	mirrorConditionContainerHealth = "container-health"
	mirrorConditionDiskCapacity    = "disk-capacity"
	mirrorConditionMemory          = "memory"
	mirrorConditionCPU             = "cpu"
	mirrorConditionBackupAge       = "backup-age"
	mirrorConditionSnapshotAge     = "snapshot-age"
	mirrorConditionTemperature     = "temperature"
)

// alertConditionClass maps an alert type onto the shared condition class.
func alertConditionClass(alertType string) string {
	normalized := strings.NewReplacer("_", "-", " ", "-").Replace(strings.ToLower(strings.TrimSpace(alertType)))
	switch normalized {
	case "offline", "connectivity", "powered-off", "docker-container-state", "docker-host-offline", "node-offline", alerts.HostOfflineAlertType, alerts.RequestedDownAlertType:
		return mirrorConditionDown
	case "docker-container-restart-loop":
		return mirrorConditionRestartLoop
	case "docker-container-health", "docker-service-health":
		return mirrorConditionContainerHealth
	case "disk", "usage", "storage-usage", alerts.RequestedDiskAlertType, alerts.RequestedDiskForecastAlertType:
		return mirrorConditionDiskCapacity
	case "memory", "docker-container-memory-limit", "docker-container-oom-kill", alerts.RequestedMemoryAlertType:
		return mirrorConditionMemory
	case "cpu", alerts.RequestedCPUAlertType:
		return mirrorConditionCPU
	case "backup-age":
		return mirrorConditionBackupAge
	case "snapshot-age":
		return mirrorConditionSnapshotAge
	case "temperature", "disk-temperature", alerts.RequestedTemperatureAlertType:
		return mirrorConditionTemperature
	}
	return ""
}

// findingConditionClass maps a finding onto the shared condition class using
// its stable key or dedup prefix first and its category plus title words
// second. Findings that do not describe an alert-owned condition return "".
func findingConditionClass(f *Finding) string {
	if f == nil {
		return ""
	}
	id := strings.ToLower(strings.TrimSpace(f.ID))
	key := strings.ToLower(strings.TrimSpace(f.Key))
	switch {
	case strings.HasPrefix(id, proxmoxGuestStoppedFindingIDPrefix), key == proxmoxGuestStoppedFindingKey:
		return mirrorConditionDown
	case strings.HasPrefix(id, strings.ToLower(PDMAlertFindingPrefix)):
		return mirrorConditionDown
	}

	text := strings.ToLower(f.Title)
	contains := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(text, word) {
				return true
			}
		}
		return false
	}
	switch f.Category {
	case FindingCategoryCapacity:
		switch {
		case contains("memory", "swap"):
			return mirrorConditionMemory
		case contains("disk", "storage", "pool", "datastore", "volume", "full", "%"):
			return mirrorConditionDiskCapacity
		}
	case FindingCategoryPerformance:
		switch {
		case contains("memory", "swap", "oom"):
			return mirrorConditionMemory
		case contains("cpu", "load"):
			return mirrorConditionCPU
		case contains("temperature", "thermal"):
			return mirrorConditionTemperature
		}
	case FindingCategoryReliability:
		switch {
		case contains("restarting repeatedly", "restart loop", "crash loop", "crashlooping"):
			return mirrorConditionRestartLoop
		case contains("unhealthy", "health check"):
			return mirrorConditionContainerHealth
		case key == "smart-failure", contains("smart", "uncorrectable"):
			// SMART reports count "offline uncorrectable" sectors; that is
			// disk health, not the resource being down.
			return ""
		case contains("stopped", "exited", "offline", "powered off", "is down", "unreachable", "not running"):
			return mirrorConditionDown
		}
	case FindingCategoryBackup:
		if contains("snapshot") {
			return mirrorConditionSnapshotAge
		}
		return mirrorConditionBackupAge
	}
	return ""
}

// findingMirrorsAlert reports whether f restates alert: an explicit
// AlertIdentifier link, or the same canonical resource with the same
// condition class. A finding names the unified resource, or rarely the alert's
// own reference, so either identity of the alert's subject matches.
func findingMirrorsAlert(f *Finding, alert alertMirrorCandidate) bool {
	if f == nil {
		return false
	}
	alertID := strings.TrimSpace(alert.ID)
	if alertID != "" && strings.TrimSpace(f.AlertIdentifier) == alertID {
		return true
	}
	findingResource := unified.CanonicalResourceID(f.ResourceID)
	if findingResource == "" ||
		(findingResource != unified.CanonicalResourceID(alert.ResourceID) &&
			findingResource != unified.CanonicalResourceID(alert.CanonicalResourceID)) {
		return false
	}
	class := findingConditionClass(f)
	return class != "" && class == alertConditionClass(alert.Type)
}

// matchFindingsToAlerts returns, for every unresolved finding that mirrors
// an active alert, the alert it mirrors. Storm meta-findings are never
// mirrors; they summarise several findings rather than one condition. When
// several alerts match, the first in the caller's order wins so the result
// is deterministic for a stable alert list.
func matchFindingsToAlerts(findings []*Finding, alerts []alertMirrorCandidate) map[string]findingAlertMirror {
	mirrors := make(map[string]findingAlertMirror)
	if len(findings) == 0 || len(alerts) == 0 {
		return mirrors
	}
	for _, f := range findings {
		if f == nil || f.ResolvedAt != nil || f.Source == stormFindingSource {
			continue
		}
		for _, alert := range alerts {
			if findingMirrorsAlert(f, alert) {
				mirrors[f.ID] = findingAlertMirror{
					AlertID:   strings.TrimSpace(alert.ID),
					AlertType: strings.TrimSpace(alert.Type),
				}
				break
			}
		}
	}
	return mirrors
}

// reconcileAlertMirrors re-stamps every unresolved finding against the
// current unscoped active-alert set. It runs at the end of every patrol
// cycle so a finding that mirrors an alert is folded while the alert is
// active and released once the alert resolves. Each alert's reference is
// resolved to the unified resource it names, which Patrol findings carry.
func (p *PatrolService) reconcileAlertMirrors() int {
	if p == nil || p.findings == nil || p.stateProvider == nil {
		return 0
	}
	findings := p.findings.GetAll(nil)
	return p.findings.StampAlertMirrors(matchFindingsToAlerts(findings, p.alertMirrorCandidates()))
}

// alertAlreadyTold reports whether an active alert that already reached
// somebody says what a new finding says. The finding is kept, without telling
// them a second time. Something critical is news after a warning, and a full
// disk is news after a forecast.
func (p *PatrolService) alertAlreadyTold(f *Finding) bool {
	watchAlerts := p.patrolAlerts()
	if watchAlerts == nil || p.stateProvider == nil || IsPatrolRequestedFinding(f) {
		return false
	}
	for _, alert := range p.alertMirrorCandidates() {
		if alert.Type == alerts.RequestedDiskForecastAlertType || (f.Severity == FindingSeverityCritical && alert.Level != string(alerts.AlertLevelCritical)) {
			continue
		}
		if (findingMirrorsAlert(f, alert) || findingMirrorsFilesystemAlert(f, alert)) && watchAlerts.ToldAbout(alert.ID) {
			return true
		}
	}
	return false
}

var findingPathPattern = regexp.MustCompile(`(?:^|[\s"'(\x60])(/[\w./-]*)`)

// findingMirrorsFilesystemAlert reports whether f is about the filesystem an
// alert is about: the same machine, and either that path or no path at all.
func findingMirrorsFilesystemAlert(f *Finding, alert alertMirrorCandidate) bool {
	same, named := findingFilesystemMatch(f, alert)
	return same || !named
}

// findingFilesystemMatch reports whether f names the alert's filesystem, and
// whether it is about another one or another problem (named without same).
func findingFilesystemMatch(f *Finding, alert alertMirrorCandidate) (same, named bool) {
	if alert.FilesystemOwner == "" || findingConditionClass(f) != mirrorConditionDiskCapacity || alertConditionClass(alert.Type) != mirrorConditionDiskCapacity ||
		unified.CanonicalResourceID(f.ResourceID) != unified.CanonicalResourceID(alert.FilesystemOwner) {
		return false, true
	}
	paths := findingPathPattern.FindAllStringSubmatch(f.Title+" "+f.Description, -1)
	for _, path := range paths {
		if path[1] == alert.Mountpoint || strings.TrimRight(path[1], "./") == alert.Mountpoint {
			return true, true
		}
	}
	return false, len(paths) > 0
}

// findingToldWindow is how long a message about a finding also covers an alert.
// Later, reaching the limit is news.
const findingToldWindow = time.Hour

// FindingThatToldAbout is alertAlreadyTold the other way round: the open
// finding that has just told people what alert is about to say. It has to be as
// serious and name the same filesystem: a finding about a stopped service or
// another disk says nothing about its machine being offline or full. A reminder
// and a return to critical are news whatever the finding said.
// LinkFindingToAlert then ties the two together.
func (p *PatrolService) FindingThatToldAbout(alert *alerts.Alert) *Finding {
	if p == nil || p.findings == nil || alert == nil || alert.Reminder || alert.BackToCritical || alerts.IsRequestedAlertType(alert.Type) || alertConditionClass(alert.Type) == "" || p.stateProvider == nil {
		return nil
	}
	var told []*Finding
	for _, f := range p.findings.GetActive(FindingSeverityWarning) {
		rank := findingSeverityRank(f.Notice.Severity)
		if f.Notice.Owed != "" || time.Since(f.Notice.At) > findingToldWindow || rank < findingSeverityRank(FindingSeverityWarning) ||
			(alert.Level == alerts.AlertLevelCritical && f.Notice.Severity != FindingSeverityCritical) ||
			findingConditionClass(f) != alertConditionClass(alert.Type) {
			continue
		}
		told = append(told, f)
	}
	if len(told) == 0 {
		return nil
	}
	candidate := mirrorCandidate(models.Alert{ID: alert.ID, ResourceID: alert.ResourceID, Type: alert.Type, Level: string(alert.Level), Metadata: alert.Metadata},
		patrolAlertReferenceResolver(p.currentPatrolRuntimeState()))
	for _, f := range told {
		if same, _ := findingFilesystemMatch(f, candidate); same {
			return f
		}
	}
	return nil
}

// LinkFindingToAlert folds a finding under the alert it already told people
// about, so that it closes, and says so, when the alert clears.
func (p *PatrolService) LinkFindingToAlert(findingID, alertID string) {
	p.findings.mu.Lock()
	if f := p.findings.findings[findingID]; f != nil && f.AlertIdentifier == "" {
		f.AlertIdentifier = alertID
	}
	p.findings.mu.Unlock()
	p.findings.scheduleSave()
}

func (p *PatrolService) alertMirrorCandidates() []alertMirrorCandidate {
	state := p.currentPatrolRuntimeState()
	var subjects unified.AlertResourceReferenceResolver
	if len(state.ActiveAlerts) > 0 {
		subjects = patrolAlertReferenceResolver(state)
	}
	candidates := make([]alertMirrorCandidate, 0, len(state.ActiveAlerts))
	for _, alert := range state.ActiveAlerts {
		candidates = append(candidates, mirrorCandidate(alert, subjects))
	}
	return candidates
}

func mirrorCandidate(alert models.Alert, subjects unified.AlertResourceReferenceResolver) alertMirrorCandidate {
	candidate := alertMirrorCandidate{ID: alert.ID, ResourceID: alert.ResourceID, Type: alert.Type, Level: alert.Level}
	if subjects != nil {
		binding := patrolAlertReference(subjects, alert.ResourceID, alert.Metadata)
		if !binding.Component {
			candidate.CanonicalResourceID = binding.ResourceID
		} else if mountpoint, _ := alert.Metadata["mountpoint"].(string); mountpoint != "" {
			candidate.FilesystemOwner, candidate.Mountpoint = binding.ResourceID, mountpoint
		}
	}
	return candidate
}
