package ai

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog/log"
)

// alertFindingSource marks a finding Pulse opened from an alert because the
// run the alert started filed none.
const alertFindingSource = "alert"

// patrolScopeFiringAlert returns the alert a scoped run was started for, when
// it is still active. A cleared-alert check never has one.
func (p *PatrolService) patrolScopeFiringAlert(scope PatrolScope) *models.Alert {
	identifier := strings.TrimSpace(scope.AlertIdentifier)
	if p == nil || identifier == "" || scope.Reason == TriggerReasonAlertCleared || !p.hasPatrolRuntimeInputs() {
		return nil
	}
	for _, alert := range p.currentPatrolRuntimeState().ActiveAlerts {
		if alert.ID == identifier {
			found := alert
			return &found
		}
	}
	return nil
}

// patrolInvestigatesFindings reports whether Patrol is in a mode that
// investigates what it finds (Ask first or Autopilot) and has something to
// investigate with.
func (p *PatrolService) patrolInvestigatesFindings() bool {
	p.mu.RLock()
	orchestrator := p.investigationOrchestrator
	aiService := p.aiService
	p.mu.RUnlock()
	if orchestrator == nil || aiService == nil || aiService.GetConfig() == nil {
		return false
	}
	level := aiService.GetEffectivePatrolAutonomyLevel()
	return level != "" && level != "monitor"
}

// openFindingForUnansweredAlert opens a finding from the alert that started a
// run when the run left none of its own.
//
// The alert trigger exists so that an alert the operator's policy accepted is
// investigated. Investigations start from findings, so a model that describes
// the fault in prose and never files it leaves the alert with no
// investigation, and smaller models do that on every alert. Pulse files the
// finding itself then: the alert's resource, level and text, linked to the
// alert so it is folded under it and closes when it clears.
//
// It applies to an alert that woke Patrol when it fired, and to a warning that
// woke it by staying active only when Pulse's own facts meet the rule that
// check is given (sustainedAlertCallsForFinding). A flapping alert and a run a
// person or the schedule started keep the model's judgment, and Watch only
// gets nothing, because a finding nobody investigates would only repeat the
// alert.
//
// It returns the stored finding when one is open afterwards, and nil when it
// did nothing. The caller starts the investigation once the run is recorded.
func (p *PatrolService) openFindingForUnansweredAlert(scope PatrolScope, alert *models.Alert) *Finding {
	if p == nil || p.findings == nil || alert == nil {
		return nil
	}
	if scope.Reason != TriggerReasonAlertFired {
		return nil
	}
	if !p.patrolInvestigatesFindings() {
		return nil
	}

	state := p.currentPatrolRuntimeState()
	if scope.AlertSustained && !p.sustainedAlertCallsForFinding(&scope, state, alert) {
		return nil
	}
	binding := patrolAlertReference(patrolAlertReferenceResolver(state), alert.ResourceID, alert.Metadata)
	candidate := alertMirrorCandidate{ID: alert.ID, ResourceID: alert.ResourceID, Type: alert.Type}
	if !binding.Component {
		candidate.CanonicalResourceID = binding.ResourceID
	}
	resourceID := strings.TrimSpace(binding.ResourceID)
	if resourceID == "" {
		resourceID = strings.TrimSpace(alert.ResourceID)
	}
	if resourceID == "" {
		return nil
	}
	// A powered-off alert on a guest somebody stopped through Proxmox says
	// what that person already knows. Opening a finding from it would start
	// an investigation that ends by asking to start the guest again.
	if strings.EqualFold(strings.TrimSpace(alert.Type), "powered-off") {
		if record, deliberate := p.proxmoxGuestStoppedOnPurpose(resourceID); deliberate {
			log.Debug().Str("alert", alert.ID).Str("resource_id", resourceID).Str("task", record.cause.task).Str("user", record.cause.user).
				Msg("AI Patrol: no finding opened for a powered-off alert on a guest that was stopped on purpose")
			return nil
		}
	}
	category := alertFindingCategory(alert.Type)
	// One finding per alert identifier: a host can have the same kind of alert
	// on two filesystems, and each repeat of an alert reopens its own finding.
	id := generateFindingID(resourceID, string(category), "alert:"+alert.ID)

	// Another finding already stands for this alert, for example one an
	// earlier run filed. It keeps the investigation it has, and a dismissed
	// one keeps the operator's answer.
	for _, existing := range p.findings.GetAll(nil) {
		if existing == nil || existing.ID == id || existing.ResolvedAt != nil || existing.Source == stormFindingSource {
			continue
		}
		if findingMirrorsAlert(existing, candidate) {
			return nil
		}
	}

	resourceType := string(binding.ResourceType)
	if resourceType == "" && len(scope.resolvedResourceTypes) > 0 {
		resourceType = scope.resolvedResourceTypes[0]
	}
	resourceName := strings.TrimSpace(alert.ResourceName)
	if resourceName == "" {
		resourceName = resourceID
	}
	severity := FindingSeverityWarning
	if strings.EqualFold(strings.TrimSpace(alert.Level), "critical") {
		severity = FindingSeverityCritical
	}
	title := strings.TrimSpace(alert.Message)
	if title == "" {
		title = fmt.Sprintf("%s alert on %s", alert.Type, resourceName)
	}
	evidence := fmt.Sprintf("Alert %s, level %s.", alert.Type, alert.Level)
	if alert.Value != 0 || alert.Threshold != 0 {
		// State alerts (offline, unhealthy) carry no reading.
		evidence += fmt.Sprintf(" Value %.1f, threshold %.1f.", alert.Value, alert.Threshold)
	}
	if !alert.StartTime.IsZero() {
		evidence += " Active since " + alert.StartTime.UTC().Format(time.RFC3339) + "."
	}

	finding := &Finding{
		ID:              id,
		Key:             normalizeFindingKey("alert-" + alert.Type),
		Severity:        severity,
		Category:        category,
		ResourceID:      resourceID,
		ResourceName:    resourceName,
		ResourceType:    resourceType,
		Title:           title,
		Description:     "Patrol looked at this alert and reported no finding of its own. Pulse opened this one from the alert so that it is investigated.",
		Evidence:        evidence,
		Source:          alertFindingSource,
		AlertIdentifier: alert.ID,
	}

	// The operator has already been told about the alert, so this finding is
	// stored without the notifications a new finding sends.
	p.findings.Add(finding)
	stored := p.findings.Get(id)
	if stored == nil {
		return nil
	}
	if p.unifiedFindingCallback != nil {
		p.unifiedFindingCallback(stored)
	}
	if !stored.IsActive() {
		// Dismissed or suppressed earlier. The operator's answer stands.
		return nil
	}
	log.Info().
		Str("finding_id", stored.ID).
		Str("alert_identifier", alert.ID).
		Str("resource", stored.ResourceName).
		Str("severity", string(stored.Severity)).
		Msg("AI Patrol: The run filed no finding for the alert that started it, opened one from the alert")
	return stored
}

// sustainedAlertCallsForFinding reports whether what Pulse collected meets the
// rule a check on a warning that stayed active is given for reporting a
// finding (patrolActiveAlertFindingRule): a Docker workload that failed and
// will not come back by itself, a disk alert on a host or guest Pulse can
// read, or a space alert on a storage that holds backups Pulse lists. The
// investigation of either space alert can find what fills it.
//
// That check keeps the model's judgment because the rule's quiet cases (a
// finished job, a deliberate stop, an expected condition) need judging. A
// model that describes the fault and files nothing has not judged it quiet.
// On Docker fault set v1, qwen3:8b woke by itself on a worker that crashed
// with a segfault (Exited 139) and on a full mount of a host with commands
// on. It described both and filed neither, so neither was investigated.
// Where Pulse's own facts say the rule calls for a finding, Pulse opens it.
// A finished job raises no state alert (alerts.DockerContainerFinishedJob),
// and a stop exits with a stop signal or 0, so neither is opened here.
func (p *PatrolService) sustainedAlertCallsForFinding(scope *PatrolScope, snap patrolRuntimeState, alert *models.Alert) bool {
	switch strings.ToLower(strings.TrimSpace(alert.Type)) {
	case "docker-container-restart-loop", "docker-container-oom-kill", "docker-container-health":
		return true
	case "docker-container-state":
		container, ok := patrolAlertDockerContainer(snap, alert.ResourceID)
		return ok && dockerContainerFailed(container)
	case "disk":
		_, readable := p.patrolAlertSubjectReadPlace(scope, snap)
		return readable
	case "usage", "storage":
		_, listed := patrolAlertStorageBackupsListed(scope, snap)
		return listed
	}
	return false
}

// patrolAlertDockerContainer returns the container a Docker alert names.
func patrolAlertDockerContainer(snap patrolRuntimeState, alertResourceID string) (models.DockerContainer, bool) {
	alertResourceID = strings.TrimSpace(alertResourceID)
	if alertResourceID == "" {
		return models.DockerContainer{}, false
	}
	for _, host := range snap.DockerHosts {
		for _, container := range host.Containers {
			if dockerAlertScopeAlias(host.ID, container.ID, container.Name) == alertResourceID {
				return container, true
			}
		}
	}
	return models.DockerContainer{}, false
}

// dockerContainerFailed reports whether a container stopped with an error
// rather than being stopped: it is stuck restarting, the runtime says memory
// killed it, or it exited with a code other than 0 or a stop signal. `docker
// stop` sends SIGTERM (143) and SIGKILL (137) after the grace period, and an
// interrupted foreground run exits with SIGINT (130).
func dockerContainerFailed(container models.DockerContainer) bool {
	switch strings.ToLower(strings.TrimSpace(container.State)) {
	case "restarting":
		return true
	case "exited", "dead":
	default:
		return false
	}
	if container.OOMKilled != nil && *container.OOMKilled {
		return true
	}
	switch container.ExitCode {
	case 0, 130, 137, 143:
		return false
	}
	return true
}

// alertFindingCategory places an alert-opened finding in the category a
// finding about the same condition would have.
func alertFindingCategory(alertType string) FindingCategory {
	switch alertConditionClass(alertType) {
	case mirrorConditionDown, mirrorConditionRestartLoop, mirrorConditionContainerHealth:
		return FindingCategoryReliability
	case mirrorConditionDiskCapacity:
		return FindingCategoryCapacity
	case mirrorConditionMemory, mirrorConditionCPU, mirrorConditionTemperature:
		return FindingCategoryPerformance
	case mirrorConditionBackupAge, mirrorConditionSnapshotAge:
		return FindingCategoryBackup
	default:
		return FindingCategoryGeneral
	}
}

// patrolAlertSummaryName names an alert for a run summary line.
func patrolAlertSummaryName(alert *models.Alert) string {
	if alert == nil {
		return ""
	}
	name := strings.TrimSpace(alert.ResourceName)
	if name == "" {
		name = strings.TrimSpace(alert.ResourceID)
	}
	level := strings.ToLower(strings.TrimSpace(alert.Level))
	if level == "" {
		return fmt.Sprintf("alert on %s", name)
	}
	return fmt.Sprintf("%s alert on %s", level, name)
}

// patrolScopeActiveAlerts returns the alerts active right now on the resources
// a scoped run was asked about, most severe first. Alerts on resources that are
// in the run only as context, such as a container's host, are left out. A
// cleared-alert check and a run without named resources have none.
func (p *PatrolService) patrolScopeActiveAlerts(scope PatrolScope) []models.Alert {
	if p == nil || scope.Reason == TriggerReasonAlertCleared || len(scope.ResourceIDs) == 0 || !p.hasPatrolRuntimeInputs() {
		return nil
	}
	asked := make(map[string]bool, len(scope.ResourceIDs))
	for _, id := range scope.ResourceIDs {
		if id = strings.TrimSpace(id); id != "" {
			asked[id] = true
		}
	}
	state := p.currentPatrolRuntimeState()
	var active []models.Alert
	for _, alert := range state.ActiveAlerts {
		if isRoutineImageUpdateAlert(alert.Type) {
			continue
		}
		if patrolAlertBelongsToScope(state, alert.ResourceID, alert.Metadata, asked) {
			active = append(active, alert)
		}
	}
	return patrolAlertsWorstFirst(active)
}

func patrolAlertsWorstFirst(active []models.Alert) []models.Alert {
	active = slices.Clone(active)
	sort.SliceStable(active, func(i, j int) bool {
		iCritical := strings.EqualFold(active[i].Level, "critical")
		jCritical := strings.EqualFold(active[j].Level, "critical")
		if iCritical != jCritical {
			return iCritical
		}
		return active[i].StartTime.Before(active[j].StartTime)
	})
	return active
}

// patrolAlertsSummaryName names the most severe of several alerts for a run
// summary line and says how many more there are.
func patrolAlertsSummaryName(alerts []models.Alert) string {
	if len(alerts) == 0 {
		return ""
	}
	name := patrolAlertSummaryName(&alerts[0])
	if more := len(alerts) - 1; more > 0 {
		name += fmt.Sprintf(" (and %d more)", more)
	}
	return name
}

// patrolFindingDecisionPrompt is the follow-up question for a scoped run on a
// resource with an active alert, or empty when the run asks none.
//
// Such a run sometimes ends with the fault described in prose and nothing
// recorded, so the run reads as if nothing was wrong and no investigation
// starts. Pulse cannot tell that prose from a considered "nothing to do", and
// a finished job a person rechecks must stay quiet, so Pulse does not file
// anything itself. It asks the model once, in the same conversation, to
// record what it described or to say that nothing needs recording. The chat
// loop asks only when the run made no finding decision at all, and the turn
// that answers may use the finding-decision tools only.
//
// A disk alert on a running Proxmox guest Pulse can read inside, or on an
// agent host Pulse can read on, is not given "a reading with nothing known
// beyond the alert" as a reason to record nothing. The check cannot read there
// and the investigation a finding starts can. On fault set pve-v1 P2 a
// sustained check was told so in its seed, and this question's exit still
// closed it with nothing recorded; on Docker fault set D6 the same exit closed
// the sustained check on a full mount of the agent host.
func (p *PatrolService) patrolFindingDecisionPrompt(scope *PatrolScope, snap patrolRuntimeState) string {
	if p == nil || scope == nil {
		return ""
	}
	active := p.patrolScopeActiveAlerts(*scope)
	if len(active) == 0 {
		return ""
	}
	alert := active[0]
	name := strings.TrimSpace(alert.ResourceName)
	if name == "" {
		name = strings.TrimSpace(alert.ResourceID)
	}
	level := strings.ToLower(strings.TrimSpace(alert.Level))
	if level == "" {
		level = "an"
	} else {
		level = "a " + level
	}
	readable, quiet := "", "for example a finished one-shot job that exited cleanly, a deliberate stop, or a reading with nothing known beyond the alert itself"
	if strings.EqualFold(strings.TrimSpace(alert.Type), "disk") {
		if place, ok := p.patrolAlertSubjectReadPlace(scope, snap); ok {
			readable = fmt.Sprintf("Pulse can read %s and this check cannot, so a disk reading whose cause you could not see is one to record: its investigation reads what fills the disk. ", place)
			quiet = "for example a disk filled by something you found and that is expected"
		}
	}
	if patrolAlertIsAboutStorageSpace(alert.Type) {
		if name, ok := patrolAlertStorageBackupsListed(scope, snap); ok {
			readable = fmt.Sprintf("Pulse lists the backups kept on %q, so a storage reading whose cause you could not see is one to record: its investigation reads whose backups fill it. ", name)
			quiet = "for example storage filled by something you found and that is expected"
		}
	}
	return fmt.Sprintf("Before you finish: Pulse has %s alert active on %q (%s: %q), and you have not recorded a finding. "+
		"If your analysis found a problem beyond what that alert already states, such as its cause, a workload that failed and will not come back by itself, or a separate fault on this resource, record it now with one %s call. "+
		"That holds even when only a person can fix it. "+
		readable+
		"If nothing needs recording, %s, reply in one line that no finding is needed and why. "+
		"Do not gather more evidence.",
		level, name, alert.Type, strings.TrimSpace(alert.Message), "patrol_report_finding", quiet)
}
