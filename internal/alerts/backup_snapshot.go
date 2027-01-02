package alerts

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	alertconfig "github.com/rcourtman/pulse-go-rewrite/internal/alerts/config"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/proxmoxidentity"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

func backupIgnoreVMID(vmID string, ignoreList []string) bool {
	if vmID == "" || len(ignoreList) == 0 {
		return false
	}
	for _, entry := range ignoreList {
		value := strings.TrimSpace(entry)
		if value == "" {
			continue
		}
		if strings.HasSuffix(value, "*") {
			prefix := strings.TrimSuffix(value, "*")
			if prefix != "" && strings.HasPrefix(vmID, prefix) {
				return true
			}
			continue
		}
		if vmID == value {
			return true
		}
	}
	return false
}

// mergeSnapshotOverride resolves a per-guest snapshot override against the
// global defaults. Overrides written by the per-guest toggle carry only the
// enabled flag, so zero-valued thresholds inherit the global value; explicit
// non-zero values win (#1126).
func mergeSnapshotOverride(defaults SnapshotAlertConfig, override SnapshotAlertConfig) SnapshotAlertConfig {
	merged := override
	if merged.WarningDays <= 0 {
		merged.WarningDays = defaults.WarningDays
	}
	if merged.CriticalDays <= 0 {
		merged.CriticalDays = defaults.CriticalDays
	}
	if merged.WarningSizeGiB <= 0 {
		merged.WarningSizeGiB = defaults.WarningSizeGiB
	}
	if merged.CriticalSizeGiB <= 0 {
		merged.CriticalSizeGiB = defaults.CriticalSizeGiB
	}
	return merged
}

// mergeBackupOverride is the backup counterpart of mergeSnapshotOverride.
// AlertOrphaned and IgnoreVMIDs are instance-wide filters, so the globals
// always win for those regardless of what a stale override carries.
func mergeBackupOverride(defaults BackupAlertConfig, override BackupAlertConfig) BackupAlertConfig {
	merged := override
	if override.InheritEnabled {
		merged.Enabled = defaults.Enabled
	}
	if merged.WarningDays <= 0 {
		merged.WarningDays = defaults.WarningDays
	}
	if merged.CriticalDays <= 0 {
		merged.CriticalDays = defaults.CriticalDays
	}
	if merged.FreshHours <= 0 {
		merged.FreshHours = defaults.FreshHours
	}
	if merged.StaleHours <= 0 {
		merged.StaleHours = defaults.StaleHours
	}
	merged.AlertOrphaned = defaults.AlertOrphaned
	merged.IgnoreVMIDs = defaults.IgnoreVMIDs
	return merged
}

func (m *Manager) resolvedSnapshotAlertConfigNoLock(thresholds ThresholdConfig) SnapshotAlertConfig {
	cfg := m.config.SnapshotDefaults
	if thresholds.Snapshot != nil {
		cfg = mergeSnapshotOverride(cfg, *thresholds.Snapshot)
	}
	return cfg
}

func (m *Manager) resolvedBackupAlertConfigNoLock(thresholds ThresholdConfig) BackupAlertConfig {
	cfg := m.config.BackupDefaults
	if thresholds.Backup != nil {
		cfg = mergeBackupOverride(cfg, *thresholds.Backup)
	}
	if cfg.AlertOrphaned == nil {
		alertOrphaned := true
		cfg.AlertOrphaned = &alertOrphaned
	}
	return cfg
}

func snapshotAlertStillTriggered(alert *Alert, cfg SnapshotAlertConfig) bool {
	if alert == nil || !cfg.Enabled {
		return false
	}

	ageValue, _ := metadataFloatValue(alert.Metadata, "snapshotAgeDays")
	sizeValue, _ := metadataFloatValue(alert.Metadata, "snapshotSizeGiB")

	if cfg.CriticalDays > 0 && ageValue >= float64(cfg.CriticalDays) {
		return true
	}
	if cfg.WarningDays > 0 && ageValue >= float64(cfg.WarningDays) {
		return true
	}
	if cfg.CriticalSizeGiB > 0 && sizeValue >= cfg.CriticalSizeGiB {
		return true
	}
	if cfg.WarningSizeGiB > 0 && sizeValue >= cfg.WarningSizeGiB {
		return true
	}

	return false
}

func backupAlertStillTriggered(alert *Alert, cfg BackupAlertConfig) bool {
	if alert == nil || !cfg.Enabled {
		return false
	}

	vmid := metadataStringValue(alert.Metadata, "guestVmid")
	if vmid == "" {
		if parsed := metadataIntValue(alert.Metadata["guestVmid"]); parsed > 0 {
			vmid = strconv.Itoa(parsed)
		}
	}
	if backupIgnoreVMID(vmid, cfg.IgnoreVMIDs) {
		return false
	}
	if metadataBoolValue(alert.Metadata, "orphaned") && cfg.AlertOrphaned != nil && !*cfg.AlertOrphaned {
		return false
	}

	ageValue, ok := metadataFloatValue(alert.Metadata, "ageDays")
	if !ok {
		ageValue = alert.Value
	}

	if cfg.CriticalDays > 0 && ageValue >= float64(cfg.CriticalDays) {
		return true
	}
	if cfg.WarningDays > 0 && ageValue >= float64(cfg.WarningDays) {
		return true
	}

	return false
}

// BuildGuestKey constructs a unique key for a guest from instance, node, and VMID.
// Uses the canonical format: instance:node:vmid
// This matches the format used by makeGuestID in the monitoring package.
func BuildGuestKey(instance, node string, vmID int) string {
	instance = strings.TrimSpace(instance)
	node = strings.TrimSpace(node)
	if instance == "" {
		instance = node
	}
	return fmt.Sprintf("%s:%s:%d", instance, node, vmID)
}

type backupRecord struct {
	key          string
	vmID         string
	lookup       GuestLookup
	fallbackName string
	instance     string
	node         string
	subjectType  string
	source       string
	rollupID     string
	providers    []recovery.Provider
	lastTime     time.Time
}

// A listed subject without a usable success date is not evidence of recovery.
// Future dates already cannot supply a backup age; they must not displace a
// valid observation from another provider for the same subject either.
func observedBackupTime(at, now time.Time) bool {
	return !at.IsZero() && !at.After(now)
}

// BackupInventoryScope carries monitoring-owned inventory readiness into backup
// alert evaluation. It keeps orphan detection from racing ahead of Proxmox
// guest/template discovery while preserving the direct CheckBackups API for
// unit tests and non-monitoring callers.
type BackupInventoryScope struct {
	PVEOrphanInventoryReady map[string]map[string]bool
	PVETemplateSubjects     map[string]struct{}
	// IgnoredPVEGuest reports a guest that is on a node its connection ignores.
	// An empty instance asks about any connection.
	IgnoredPVEGuest func(instance, node, guestType string, vmid int) bool
}

func BuildBackupPVETemplateSubjectKey(instance, guestType, node string, vmid int) string {
	instance = strings.TrimSpace(instance)
	guestType = normalizeBackupGuestType(guestType)
	node = strings.TrimSpace(node)
	if instance == "" || guestType == "" || node == "" || vmid <= 0 {
		return ""
	}
	return strings.Join([]string{instance, guestType, node, strconv.Itoa(vmid)}, "\x00")
}

func normalizeBackupGuestType(guestType string) string {
	switch strings.ToLower(strings.TrimSpace(guestType)) {
	case "qemu", "vm", "proxmox-vm":
		return "qemu"
	case "lxc", "ct", "container", "system-container", "proxmox-lxc":
		return "lxc"
	default:
		return strings.ToLower(strings.TrimSpace(guestType))
	}
}

// backupGuestTypeKnown reports whether the type resolves to a concrete guest
// kind (qemu/lxc). Host/storage/unknown subjects return false so type filtering
// is skipped for them.
func backupGuestTypeKnown(guestType string) bool {
	switch normalizeBackupGuestType(guestType) {
	case "qemu", "lxc":
		return true
	default:
		return false
	}
}

// guestMatchesBackupType reports whether a candidate guest is the same kind as
// the backup. A backup with an unknown/host type matches anything; a guest with
// an unknown type never matches a typed backup. Prevents a vm backup with
// vmid=101 from being attributed to an lxc container with the same vmid (and
// vice-versa), which would otherwise suppress the orphaned-backup alert.
func guestMatchesBackupType(guest GuestLookup, backupType string) bool {
	if !backupGuestTypeKnown(backupType) {
		return true
	}
	if !backupGuestTypeKnown(guest.Type) {
		return false
	}
	return normalizeBackupGuestType(guest.Type) == normalizeBackupGuestType(backupType)
}

// filterGuestsByBackupType keeps only the candidates whose kind matches the
// backup type. Returns the input unchanged when the backup type is not a
// concrete guest kind.
func filterGuestsByBackupType(guests []GuestLookup, backupType string) []GuestLookup {
	if !backupGuestTypeKnown(backupType) {
		return guests
	}
	filtered := make([]GuestLookup, 0, len(guests))
	for _, guest := range guests {
		if guestMatchesBackupType(guest, backupType) {
			filtered = append(filtered, guest)
		}
	}
	return filtered
}

// preferLiveGuestCandidates prevents last-known display metadata from
// competing with current inventory during backup attribution. Persisted
// entries intentionally have no ResourceID; they remain useful when a backup
// is genuinely orphaned, but a live typed guest is stronger identity evidence.
func preferLiveGuestCandidates(guests []GuestLookup) []GuestLookup {
	live := make([]GuestLookup, 0, len(guests))
	for _, guest := range guests {
		if strings.TrimSpace(guest.ResourceID) != "" {
			live = append(live, guest)
		}
	}
	if len(live) > 0 {
		return live
	}
	return guests
}

func backupOrphanInventoryReady(scope *BackupInventoryScope, record backupRecord) bool {
	if scope == nil || scope.PVEOrphanInventoryReady == nil {
		return true
	}
	if record.source != "PVE" {
		return true
	}
	instance := strings.TrimSpace(record.instance)
	guestType := normalizeBackupGuestType(record.subjectType)
	if instance == "" || guestType == "" {
		return false
	}
	return scope.PVEOrphanInventoryReady[instance][guestType]
}

func backupMatchesKnownPVETemplate(scope *BackupInventoryScope, record backupRecord) bool {
	if scope == nil || len(scope.PVETemplateSubjects) == 0 || record.source != "PVE" {
		return false
	}
	vmid, err := strconv.Atoi(strings.TrimSpace(record.vmID))
	if err != nil || vmid <= 0 {
		return false
	}
	key := BuildBackupPVETemplateSubjectKey(record.instance, record.subjectType, record.node, vmid)
	if key == "" {
		return false
	}
	_, exists := scope.PVETemplateSubjects[key]
	return exists
}

// backupOfIgnoredPVEGuest reports a backup whose guest Pulse was told not to
// monitor. Its history stays, but it is not the backup of a removed guest.
func backupOfIgnoredPVEGuest(scope *BackupInventoryScope, record backupRecord) bool {
	if scope == nil || scope.IgnoredPVEGuest == nil {
		return false
	}
	vmid, err := strconv.Atoi(strings.TrimSpace(record.vmID))
	return err == nil && vmid > 0 && scope.IgnoredPVEGuest(record.instance, record.node, record.subjectType, vmid)
}

func canonicalGuestResourceType(guestType string) unifiedresources.ResourceType {
	switch strings.ToLower(strings.TrimSpace(guestType)) {
	case "lxc":
		return unifiedresources.ResourceTypeSystemContainer
	default:
		return unifiedresources.ResourceTypeVM
	}
}

func canonicalBackupSubjectResourceType(record backupRecord) unifiedresources.ResourceType {
	if record.lookup.Type != "" {
		return canonicalGuestResourceType(record.lookup.Type)
	}
	switch normalizeBackupGuestType(record.subjectType) {
	case "lxc":
		return unifiedresources.ResourceTypeSystemContainer
	case "qemu":
		return unifiedresources.ResourceTypeVM
	}
	if strings.TrimSpace(record.vmID) != "" {
		return unifiedresources.ResourceTypeVM
	}
	return unifiedresources.ResourceType("backup-subject")
}

func canonicalBackupSubjectResourceID(alertKey string, record backupRecord) string {
	if record.instance != "" && record.node != "" && record.vmID != "" {
		if vmid, err := strconv.Atoi(record.vmID); err == nil && vmid > 0 {
			return BuildGuestKey(record.instance, record.node, vmid)
		}
	}
	return "backup-subject:" + sanitizeAlertKey(alertKey)
}

// CheckSnapshotsForInstance evaluates guest snapshots for age-based alerts.
func (m *Manager) CheckSnapshotsForInstance(instanceName string, snapshots []models.GuestSnapshot, guestsByKey map[string]GuestLookup) {
	m.CheckSnapshotsWithUnreadGuests(instanceName, snapshots, guestsByKey, nil)
}

// CheckSnapshotsWithUnreadGuests evaluates guest snapshots when the listings of
// some guests could not be read. unreadVMIDs names the guests about whose
// snapshots nothing is known. Their open alerts stay as they are.
func (m *Manager) CheckSnapshotsWithUnreadGuests(instanceName string, snapshots []models.GuestSnapshot, guestsByKey map[string]GuestLookup, unreadVMIDs map[int]struct{}) {
	m.mu.RLock()
	enabled := m.config.Enabled
	snapshotCfg := m.config.SnapshotDefaults
	snapshotAlertsEnabled := m.config.SnapshotAlertsEnabled()
	m.mu.RUnlock()

	if !enabled {
		m.interruptAllRunsWhileDisabled()
		return
	}

	if !snapshotAlertsEnabled {
		m.clearSnapshotAlertsForInstance(instanceName)
		return
	}
	m.evaluateSnapshots(instanceName, snapshots, guestsByKey, snapshotCfg, &recoveryEvalOptions{unreadVMIDs: unreadVMIDs})
}

// BackupAlertPreviewDraft carries unsaved backup and snapshot alert settings to
// preview. Omitted optional fields keep the currently saved alert configuration.
type BackupAlertPreviewDraft struct {
	BackupDefaults       BackupAlertConfig          `json:"backupDefaults"`
	SnapshotDefaults     SnapshotAlertConfig        `json:"snapshotDefaults"`
	Overrides            map[string]ThresholdConfig `json:"overrides,omitempty"`
	IgnoredGuestPrefixes *[]string                  `json:"ignoredGuestPrefixes,omitempty"`
	GuestTagWhitelist    *[]string                  `json:"guestTagWhitelist,omitempty"`
	GuestTagBlacklist    *[]string                  `json:"guestTagBlacklist,omitempty"`
}

type recoveryPreviewCandidate struct {
	stateID   string
	alertType string
	spec      alertspecs.ResourceAlertSpec
	evidence  alertspecs.AlertEvidence
	node      string
	instance  string
}

type recoveryEvalOptions struct {
	draft   *BackupAlertPreviewDraft
	preview func(candidate recoveryPreviewCandidate)
	// unreadVMIDs names guests whose snapshot listing failed in this poll.
	unreadVMIDs map[int]struct{}
}

func normalizedPreviewBackupConfig(defaults BackupAlertConfig) BackupAlertConfig {
	cfg := AlertConfig{BackupDefaults: defaults}
	alertconfig.NormalizeBackupDefaults(&cfg)
	return cfg.BackupDefaults
}

func normalizedPreviewSnapshotConfig(defaults SnapshotAlertConfig) SnapshotAlertConfig {
	cfg := AlertConfig{SnapshotDefaults: defaults}
	alertconfig.NormalizeSnapshotDefaults(&cfg)
	return cfg.SnapshotDefaults
}

func (m *Manager) effectivePreviewOverridesNoLock(draft BackupAlertPreviewDraft) map[string]ThresholdConfig {
	if draft.Overrides != nil {
		return draft.Overrides
	}
	return m.config.Overrides
}

func hasEffectiveBackupThresholds(defaults BackupAlertConfig, overrides map[string]ThresholdConfig) bool {
	if defaults.WarningDays > 0 || defaults.CriticalDays > 0 {
		return true
	}
	for _, override := range overrides {
		if override.Disabled || override.Backup == nil {
			continue
		}
		if (override.Backup.WarningDays > 0 || override.Backup.CriticalDays > 0) &&
			(override.Backup.Enabled || (override.Backup.InheritEnabled && defaults.Enabled)) {
			return true
		}
	}
	return false
}

// PreviewAlertsEnabled reports whether saving draft would evaluate backup
// and/or snapshot alerts under the current global switch and effective overrides.
func (m *Manager) PreviewAlertsEnabled(draft BackupAlertPreviewDraft) (backupsEnabled, snapshotsEnabled bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.config.Enabled {
		return false, false
	}
	previewCfg := AlertConfig{
		BackupDefaults:   normalizedPreviewBackupConfig(draft.BackupDefaults),
		SnapshotDefaults: normalizedPreviewSnapshotConfig(draft.SnapshotDefaults),
		Overrides:        m.effectivePreviewOverridesNoLock(draft),
	}
	backupsEnabled = previewCfg.BackupAlertsEnabled() &&
		hasEffectiveBackupThresholds(previewCfg.BackupDefaults, previewCfg.Overrides)
	snapshotsEnabled = previewCfg.SnapshotAlertsEnabled()
	return backupsEnabled, snapshotsEnabled
}

// PreviewSnapshotAlerts counts the snapshot alerts that saving defaults would
// raise straight away, across all instances. It changes nothing.
func (m *Manager) PreviewSnapshotAlerts(defaults SnapshotAlertConfig, snapshots []models.GuestSnapshot, guestsByKey map[string]GuestLookup) int {
	return m.PreviewSnapshotAlertsDraft(BackupAlertPreviewDraft{SnapshotDefaults: defaults}, snapshots, guestsByKey)
}

// PreviewSnapshotAlertsDraft counts the snapshot alerts that saving draft would
// raise straight away, across all instances, honoring active maintenance and
// operator suppression without mutating alert state.
func (m *Manager) PreviewSnapshotAlertsDraft(draft BackupAlertPreviewDraft, snapshots []models.GuestSnapshot, guestsByKey map[string]GuestLookup) int {
	_, snapshotsEnabled := m.PreviewAlertsEnabled(draft)
	if !snapshotsEnabled {
		return 0
	}
	count := 0
	m.evaluateSnapshots("", snapshots, guestsByKey, normalizedPreviewSnapshotConfig(draft.SnapshotDefaults), &recoveryEvalOptions{
		draft:   &draft,
		preview: m.countUnopenedPreview(&count),
	})
	return count
}

// countUnopenedPreview counts preview candidates that live canonical evaluation
// would open right now (unopened, not migrated, valid/matched, and not held by
// active maintenance windows or operator monitoring policy).
func (m *Manager) countUnopenedPreview(count *int) func(candidate recoveryPreviewCandidate) {
	seen := make(map[string]struct{})
	return func(candidate recoveryPreviewCandidate) {
		if _, duplicate := seen[candidate.stateID]; duplicate {
			return
		}
		if candidate.spec.Disabled {
			return
		}
		if err := candidate.spec.Validate(); err != nil {
			return
		}
		if err := alertspecs.ValidateEvidence(candidate.spec.Kind, candidate.evidence); err != nil {
			return
		}
		if matched, _, _ := alertspecs.Match(candidate.spec, candidate.evidence); !matched {
			return
		}
		observedAt := candidate.evidence.ObservedAt
		if observedAt.IsZero() {
			observedAt = time.Now()
		}

		m.mu.RLock()
		defer m.mu.RUnlock()
		if m.dockerContainerResourceMutedNoLock(candidate.spec.ResourceID) {
			return
		}
		if _, open := m.getActiveAlertNoLock(candidate.stateID); open {
			return
		}
		if m.hasMigratedGuestAlertNoLock(candidate.stateID, candidate.spec.ID, candidate.spec.ResourceID, string(candidate.spec.ResourceType)) {
			return
		}
		if required := specConfirmationsRequired(candidate.spec); required > 1 {
			confirmations := 0
			if m.core != nil {
				if incident, known := m.core.Incident(candidate.spec.ResourceID, candidate.spec.ID); known {
					confirmations = incident.Confirmations
				}
			}
			if confirmations+1 < required {
				return
			}
		}
		probe := Alert{
			ID:         candidate.stateID,
			Type:       candidate.alertType,
			ResourceID: candidate.spec.ResourceID,
			Node:       candidate.node,
			Instance:   candidate.instance,
			Metadata: map[string]interface{}{
				"resourceType": string(candidate.spec.ResourceType),
			},
		}
		if suppressed, _ := m.operatorSuppressionForAlertNoLock(&probe, observedAt.UTC()); suppressed {
			return
		}
		seen[candidate.stateID] = struct{}{}
		*count++
	}
}

// evaluateSnapshots finds the snapshots that are too old or too large. With
// opts.preview set it only reports each candidate alert and touches no state.
func (m *Manager) evaluateSnapshots(instanceName string, snapshots []models.GuestSnapshot, guestsByKey map[string]GuestLookup, snapshotCfg SnapshotAlertConfig, opts *recoveryEvalOptions) {
	isPreview := opts != nil && opts.preview != nil
	var draft *BackupAlertPreviewDraft
	var draftOverrides map[string]ThresholdConfig
	if opts != nil && opts.draft != nil {
		draft = opts.draft
		draftOverrides = draft.Overrides
	}
	now := time.Now()
	validAlerts := make(map[string]struct{})

	for _, snapshot := range snapshots {
		if instanceName != "" && snapshot.Instance != "" && snapshot.Instance != instanceName {
			continue
		}
		const gib = 1024.0 * 1024 * 1024
		sizeGiB := 0.0
		if snapshot.SizeBytes > 0 {
			sizeGiB = float64(snapshot.SizeBytes) / gib
		}

		// Determine thresholds for this snapshot
		resourceID := BuildGuestKey(snapshot.Instance, snapshot.Node, snapshot.VMID)
		lookup := guestsByKey[resourceID]
		if lookup.ResourceID == "" {
			lookup.ResourceID = resourceID
		}
		if lookup.Instance == "" {
			lookup.Instance = snapshot.Instance
		}
		if lookup.Node == "" {
			lookup.Node = snapshot.Node
		}
		if lookup.Type == "" {
			lookup.Type = snapshot.Type
		}
		if lookup.VMID <= 0 {
			lookup.VMID = snapshot.VMID
		}
		guestContext := guestSnapshotFromLookup(lookup, "")
		guestName := guestContext.Name
		m.mu.RLock()
		policy := m.resolveGuestAlertPolicyWithDraftNoLock(guestContext, draft)
		var gh ThresholdConfig
		if policy.SuppressionReason == "" {
			gh = m.getGuestThresholdsWithOverrides(guestContext, resourceID, draftOverrides)
		}
		m.mu.RUnlock()
		if policy.SuppressionReason != "" {
			if !isPreview && m.suppressGuestAlerts(resourceID) {
				m.saveActiveAlertsAsync(policy.SuppressionReason)
			}
			continue
		}

		if gh.Disabled {
			continue
		}

		currentSnapshotCfg := snapshotCfg
		if gh.Snapshot != nil {
			currentSnapshotCfg = mergeSnapshotOverride(snapshotCfg, *gh.Snapshot)
		}

		if !currentSnapshotCfg.Enabled {
			continue
		}

		// The listing still contains this snapshot. An unusable creation time
		// is not evidence of deletion or recovery: keep the last trusted
		// occurrence unchanged, without refreshing its evidence or age. Do
		// this after policy resolution so exclusions and disablement still win.
		// Proxmox's absent snaptime arrives as Unix epoch, not Go's zero time.
		if snapshot.Time.IsZero() || snapshot.Time.Unix() <= 0 || snapshot.Time.After(now) {
			validAlerts[buildCanonicalStateID(resourceID, resourceID+"/snapshot:"+snapshot.ID)] = struct{}{}
			continue
		}

		ageHours := now.Sub(snapshot.Time).Hours()
		ageDays := ageHours / 24

		var ageLevel AlertLevel
		var ageThreshold int
		var sizeLevel AlertLevel
		var sizeThreshold float64
		var triggeredStats []string

		if currentSnapshotCfg.CriticalDays > 0 && ageDays >= float64(currentSnapshotCfg.CriticalDays) {
			ageLevel = AlertLevelCritical
			ageThreshold = currentSnapshotCfg.CriticalDays
			triggeredStats = append(triggeredStats, "age")
		} else if currentSnapshotCfg.WarningDays > 0 && ageDays >= float64(currentSnapshotCfg.WarningDays) {
			ageLevel = AlertLevelWarning
			ageThreshold = currentSnapshotCfg.WarningDays
			triggeredStats = append(triggeredStats, "age")
		}

		if snapshot.SizeBytes > 0 {
			if currentSnapshotCfg.CriticalSizeGiB > 0 && sizeGiB >= currentSnapshotCfg.CriticalSizeGiB {
				sizeLevel = AlertLevelCritical
				sizeThreshold = currentSnapshotCfg.CriticalSizeGiB
				triggeredStats = append(triggeredStats, "size")
			} else if currentSnapshotCfg.WarningSizeGiB > 0 && sizeGiB >= currentSnapshotCfg.WarningSizeGiB {
				sizeLevel = AlertLevelWarning
				sizeThreshold = currentSnapshotCfg.WarningSizeGiB
				triggeredStats = append(triggeredStats, "size")
			}
		}

		if ageLevel == "" && sizeLevel == "" {
			continue
		}

		useSizePrimary := false
		if sizeLevel == AlertLevelCritical && ageLevel != AlertLevelCritical {
			useSizePrimary = true
		} else if sizeLevel != "" && ageLevel == "" {
			useSizePrimary = true
		}

		alertID := fmt.Sprintf("snapshot-age-%s", snapshot.ID)

		guestKey := BuildGuestKey(snapshot.Instance, snapshot.Node, snapshot.VMID)

		guestType := "VM"
		if strings.EqualFold(snapshot.Type, "lxc") {
			guestType = "Container"
		}

		if guestName == "" {
			switch guestType {
			case "Container":
				guestName = fmt.Sprintf("CT %d", snapshot.VMID)
			default:
				guestName = fmt.Sprintf("VM %d", snapshot.VMID)
			}
		}

		snapshotName := strings.TrimSpace(snapshot.Name)
		if snapshotName == "" {
			snapshotName = "(unnamed)"
		}

		ageDaysRounded := math.Round(ageDays*10) / 10
		sizeGiBRounded := math.Round(sizeGiB*10) / 10
		reasons := make([]string, 0, 2)
		if ageLevel != "" {
			reasons = append(reasons, fmt.Sprintf("%.1f days old (threshold %d days)", ageDaysRounded, ageThreshold))
		}
		if sizeLevel != "" {
			reasons = append(reasons, fmt.Sprintf("%.1f GiB (threshold %.1f GiB)", sizeGiBRounded, sizeThreshold))
		}
		reasonText := strings.Join(reasons, " and ")
		message := fmt.Sprintf(
			"%s snapshot '%s' for %s is %s on %s",
			guestType,
			snapshotName,
			guestName,
			reasonText,
			snapshot.Node,
		)

		alertValue := ageDays
		alertThreshold := float64(ageThreshold)
		thresholdTime := now
		if useSizePrimary {
			alertValue = sizeGiB
			alertThreshold = sizeThreshold
		} else if ageThreshold > 0 {
			thresholdTime = snapshot.Time.Add(time.Duration(ageThreshold) * 24 * time.Hour)
			if thresholdTime.After(now) {
				thresholdTime = now
			}
		}

		metadata := map[string]interface{}{
			"snapshotName":      snapshot.Name,
			"snapshotCreatedAt": snapshot.Time,
			"snapshotAgeDays":   ageDays,
			"snapshotAgeHours":  ageHours,
			"snapshotSizeBytes": snapshot.SizeBytes,
			"snapshotSizeGiB":   sizeGiB,
			"guestName":         guestName,
			"guestType":         guestType,
			"guestInstance":     snapshot.Instance,
			"guestNode":         snapshot.Node,
			"guestVmid":         snapshot.VMID,
			"tags":              append([]string(nil), guestContext.Tags...),
			"triggeredMetrics":  triggeredStats,
			"primaryMetric":     "age",
		}
		if useSizePrimary {
			metadata["primaryMetric"] = "size"
		}
		if ageLevel != "" {
			metadata["thresholdDays"] = ageThreshold
		}
		if sizeLevel != "" {
			metadata["thresholdSizeGiB"] = sizeThreshold
		}

		resourceName := fmt.Sprintf("%s snapshot '%s'", guestName, snapshotName)
		guestResourceType := canonicalGuestResourceType(snapshot.Type)
		guestResourceID := guestKey
		sizeMetric := ""
		var sizeValue *float64
		if currentSnapshotCfg.WarningSizeGiB > 0 || currentSnapshotCfg.CriticalSizeGiB > 0 {
			sizeMetric = "snapshot-size-gib"
			sizeValue = &sizeGiB
		}
		ageMetric := ""
		if currentSnapshotCfg.WarningDays > 0 || currentSnapshotCfg.CriticalDays > 0 {
			ageMetric = "snapshot-age-days"
		}

		spec, err := buildCanonicalPostureThresholdSpec(
			guestResourceID+"/snapshot:"+snapshot.ID,
			guestResourceID,
			resourceName,
			guestResourceType,
			ageMetric,
			float64(currentSnapshotCfg.WarningDays),
			float64(currentSnapshotCfg.CriticalDays),
			sizeMetric,
			currentSnapshotCfg.WarningSizeGiB,
			currentSnapshotCfg.CriticalSizeGiB,
			false,
		)
		if err != nil {
			log.Warn().
				Err(err).
				Str("snapshotID", snapshot.ID).
				Str("resourceID", guestResourceID).
				Msg("Skipping invalid canonical snapshot posture spec")
			continue
		}
		stateID := canonicalTrackingKeyForSpec(spec, alertID)
		evidence := alertspecs.AlertEvidence{
			ObservedAt: now,
			PostureThreshold: &alertspecs.PostureThresholdEvidence{
				AgeMetric:  ageMetric,
				AgeValue:   ageDays,
				SizeMetric: sizeMetric,
				SizeValue:  sizeValue,
			},
		}
		if isPreview {
			opts.preview(recoveryPreviewCandidate{
				stateID:   stateID,
				alertType: "snapshot-age",
				spec:      spec,
				evidence:  evidence,
				node:      snapshot.Node,
				instance:  snapshot.Instance,
			})
			continue
		}
		validAlerts[stateID] = struct{}{}

		result, _ := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
			Spec:              spec,
			Evidence:          evidence,
			AlertID:           alertID,
			AlertType:         "snapshot-age",
			ResourceID:        spec.ResourceID,
			ResourceName:      resourceName,
			Node:              snapshot.Node,
			Instance:          snapshot.Instance,
			Value:             alertValue,
			Threshold:         alertThreshold,
			StartTimeOverride: thresholdTime,
			Metadata:          metadata,
			AddToRecent:       true,
			AddToHistory:      true,
			RateLimit:         true,
			DispatchAsync:     true,
			MessageBuilder: func(result alertspecs.EvaluationResult) (string, float64, float64) {
				return message, alertValue, alertThreshold
			},
		})
		if result.Transition != nil && result.Transition.Kind == alertspecs.EvaluationTransitionActivated {
			m.saveActiveAlertsAsync("snapshot")
		}
	}

	if !isPreview {
		if opts != nil {
			m.keepUnreadSnapshotAlerts(instanceName, opts.unreadVMIDs, validAlerts)
		}
		m.clearUnretainedRecoveryAlerts("snapshot-age", instanceName, validAlerts)
	}
}

// keepUnreadSnapshotAlerts retains the open snapshot alerts of guests whose
// listing failed. Nothing is known about their snapshots in this poll.
func (m *Manager) keepUnreadSnapshotAlerts(instanceName string, unreadVMIDs map[int]struct{}, retained map[string]struct{}) {
	if len(unreadVMIDs) == 0 {
		return
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for storageKey, alert := range m.activeAlerts {
		if alert == nil || alert.Type != "snapshot-age" || alert.Instance != instanceName {
			continue
		}
		guest, ok := parseGuestAlertIdentity(alert.ResourceID)
		if !ok {
			continue
		}
		if _, unread := unreadVMIDs[guest.vmid]; unread {
			retained[storageKey] = struct{}{}
		}
	}
}

// CheckBackups evaluates storage, PBS, and PMG backups for age-based alerts.
func (m *Manager) CheckBackups(
	rollups []recovery.ProtectionRollup,
	guestsByKey map[string]GuestLookup,
	guestsByVMID map[string][]GuestLookup,
) {
	m.CheckBackupsWithInventory(rollups, guestsByKey, guestsByVMID, nil)
}

// EvaluatesBackupAge reports whether any guest has a backup age to check,
// from the defaults or from its own override.
func (m *Manager) EvaluatesBackupAge() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Enabled && m.config.BackupAlertsEnabled() &&
		hasEffectiveBackupThresholds(m.config.BackupDefaults, m.config.Overrides)
}

// CheckBackupsWithInventory evaluates backup rollups with optional monitoring
// inventory readiness for orphan detection.
func (m *Manager) CheckBackupsWithInventory(
	rollups []recovery.ProtectionRollup,
	guestsByKey map[string]GuestLookup,
	guestsByVMID map[string][]GuestLookup,
	inventoryScope *BackupInventoryScope,
) {
	m.mu.RLock()
	enabled := m.config.Enabled
	backupAlertsEnabled := m.config.BackupAlertsEnabled() &&
		hasEffectiveBackupThresholds(m.config.BackupDefaults, m.config.Overrides)
	backupCfg := m.config.BackupDefaults
	m.mu.RUnlock()

	if !enabled {
		m.interruptAllRunsWhileDisabled()
		return
	}
	if !backupAlertsEnabled {
		m.clearBackupAlerts()
		return
	}
	m.evaluateBackups(rollups, guestsByKey, guestsByVMID, inventoryScope, backupCfg, nil)
}

// PreviewBackupAlerts counts the backup-age alerts that saving defaults would
// raise straight away: backups that are already too old and have no alert yet.
// It changes nothing. Overrides count as they are saved now.
func (m *Manager) PreviewBackupAlerts(
	defaults BackupAlertConfig,
	rollups []recovery.ProtectionRollup,
	guestsByKey map[string]GuestLookup,
	guestsByVMID map[string][]GuestLookup,
	inventoryScope *BackupInventoryScope,
) int {
	return m.PreviewBackupAlertsDraft(
		BackupAlertPreviewDraft{BackupDefaults: defaults},
		rollups,
		guestsByKey,
		guestsByVMID,
		inventoryScope,
	)
}

// PreviewBackupAlertsDraft counts the backup-age alerts that saving draft would
// raise straight away, honoring active maintenance, operator suppression, and
// optional draft overrides/exclusions without mutating alert state.
func (m *Manager) PreviewBackupAlertsDraft(
	draft BackupAlertPreviewDraft,
	rollups []recovery.ProtectionRollup,
	guestsByKey map[string]GuestLookup,
	guestsByVMID map[string][]GuestLookup,
	inventoryScope *BackupInventoryScope,
) int {
	backupsEnabled, _ := m.PreviewAlertsEnabled(draft)
	if !backupsEnabled {
		return 0
	}
	count := 0
	m.evaluateBackups(
		rollups,
		guestsByKey,
		guestsByVMID,
		inventoryScope,
		normalizedPreviewBackupConfig(draft.BackupDefaults),
		&recoveryEvalOptions{
			draft:   &draft,
			preview: m.countUnopenedPreview(&count),
		},
	)
	return count
}

// evaluateBackups finds the backups that are too old. With opts.preview set it
// only reports each candidate alert and touches no state.
func (m *Manager) evaluateBackups(
	rollups []recovery.ProtectionRollup,
	guestsByKey map[string]GuestLookup,
	guestsByVMID map[string][]GuestLookup,
	inventoryScope *BackupInventoryScope,
	backupCfg BackupAlertConfig,
	opts *recoveryEvalOptions,
) {
	isPreview := opts != nil && opts.preview != nil
	var draft *BackupAlertPreviewDraft
	var draftOverrides map[string]ThresholdConfig
	if opts != nil && opts.draft != nil {
		draft = opts.draft
		draftOverrides = draft.Overrides
	}
	if backupCfg.AlertOrphaned == nil {
		alertOrphaned := true
		backupCfg.AlertOrphaned = &alertOrphaned
	}

	now := time.Now()
	records := make(map[string]*backupRecord)

	updateRecord := func(key string, candidate backupRecord) {
		if key == "" {
			return
		}
		if existing, ok := records[key]; ok {
			if observedBackupTime(candidate.lastTime, now) &&
				(!observedBackupTime(existing.lastTime, now) || candidate.lastTime.After(existing.lastTime)) {
				*existing = candidate
			}
			return
		}
		record := candidate
		records[key] = &record
	}

	for _, rollup := range rollups {
		var lastTime time.Time
		if rollup.LastSuccessAt != nil {
			lastTime = rollup.LastSuccessAt.UTC()
		}

		providers := append([]recovery.Provider(nil), rollup.Providers...)

		source := "Recovery"
		if slices.Contains(providers, recovery.ProviderProxmoxPMG) {
			source = "PMG"
		} else if slices.Contains(providers, recovery.ProviderProxmoxPBS) {
			source = "PBS"
		} else if slices.Contains(providers, recovery.ProviderProxmoxPVE) {
			source = "PVE"
		}

		var (
			info        GuestLookup
			key         string
			displayName string
			instance    string
			node        string
			vmID        string
			subjectType string
			refInstance string
			refNode     string
		)

		ref := rollup.SubjectRef
		if ref != nil {
			subjectType = normalizeBackupGuestType(ref.Type)
		}

		// Only Proxmox rollups name Proxmox guests. Other providers fill the
		// subject ref with identifiers chosen by the reporting system (a
		// Kubernetes cluster ID, a TrueNAS task ID or dataset name), so an ID
		// there that merely looks like a VMID or an instance:node:vmid source
		// ID must not attribute the rollup to a guest: its success time would
		// then replace the guest's own backup evidence and clear its alert.
		guestSubject := source != "Recovery"

		// Primary: subjectRef.ID is the canonical proxmox guest source ID (instance:node:vmid) when linked.
		if guestSubject && ref != nil && strings.TrimSpace(ref.ID) != "" {
			if inst, nd, vmid, ok := parseGuestID(ref.ID); ok {
				refInstance = inst
				refNode = nd
				candidateKey := BuildGuestKey(inst, nd, vmid)
				candidate, live := guestsByKey[candidateKey]
				// A vm and a container can share instance:node:vmid; never
				// attribute the backup to a guest of the wrong kind.
				if live && guestMatchesBackupType(candidate, subjectType) {
					key = candidateKey
					info = candidate
					instance = inst
					node = nd
				}
				vmID = strconv.Itoa(vmid)
			}
		}

		// Secondary: attempt to map by VMID for orphaned/ambiguous backups.
		if guestSubject && key == "" && ref != nil {
			vmidStr := strings.TrimSpace(vmID)
			if vmidStr == "" {
				vmidStr = strings.TrimSpace(ref.ID)
			}
			if vmidStr == "" {
				vmidStr = strings.TrimSpace(ref.Name)
			}
			if vmidStr != "" {
				if vmid, err := strconv.Atoi(vmidStr); err == nil && vmid > 0 {
					vmID = vmidStr
					// Drop same-VMID guests of the wrong kind so a vm backup is
					// not matched to an lxc container (or vice-versa).
					guests := preferLiveGuestCandidates(filterGuestsByBackupType(guestsByVMID[vmidStr], subjectType))
					if len(guests) == 1 {
						info = guests[0]
					} else if len(guests) > 1 && strings.TrimSpace(ref.Namespace) != "" {
						// ref.Namespace carries a connection label here (the
						// PVE or PBS instance name from the mapper), not a
						// PBS namespace, so it must match a guest's location
						// exactly. Suffix matching a PBS instance name
						// against node names cross-attributes clusters that
						// share a VMID (#1639).
						bestScore := 0
						matchedMultiple := false
						for _, g := range guests {
							score := 0
							if proxmoxidentity.LocationLabelsEqual(ref.Namespace, g.Instance) ||
								proxmoxidentity.LocationLabelsEqual(ref.Namespace, g.Node) {
								score += 10
							}
							if proxmoxidentity.BackupCommentMatchesGuestName(ref.Name, vmidStr, g.Name) {
								score += 5
							}
							if score > bestScore {
								bestScore = score
								info = g
								matchedMultiple = false
							} else if score > 0 && score == bestScore {
								matchedMultiple = true
							}
						}
						if matchedMultiple {
							info = GuestLookup{}
						}
					}
					if info.Instance != "" && info.Node != "" {
						key = BuildGuestKey(info.Instance, info.Node, info.VMID)
						instance = info.Instance
						node = info.Node
					}
				}
			}
		}

		// A PVE rollup's source ref belongs to the authoritative PVE
		// enumeration, so retain its location for a genuine orphan after the
		// current-inventory fallback fails. PBS historical links are not given
		// that authority: they can outlive or predate the guest's current PVE
		// placement and must remain unattributed when the live candidates are
		// ambiguous.
		if key == "" && source == "PVE" && refInstance != "" && refNode != "" && vmID != "" {
			if vmid, err := strconv.Atoi(vmID); err == nil && vmid > 0 {
				key = BuildGuestKey(refInstance, refNode, vmid)
				instance = refInstance
				node = refNode
			}
		}

		if key == "" {
			// Stable fallback for non-guest subjects and orphans.
			key = strings.TrimSpace(rollup.RollupID)
			if key == "" {
				continue
			}
		}

		displayName = strings.TrimSpace(info.Name)
		if displayName == "" && ref != nil {
			displayName = strings.TrimSpace(ref.Name)
		}
		if displayName == "" && vmID != "" {
			displayName = fmt.Sprintf("VMID %s", vmID)
		}
		if displayName == "" {
			displayName = "Unknown"
		}

		updateRecord(key, backupRecord{
			key:          key,
			vmID:         vmID,
			lookup:       info,
			fallbackName: displayName,
			instance:     instance,
			node:         node,
			subjectType:  subjectType,
			source:       source,
			rollupID:     strings.TrimSpace(rollup.RollupID),
			providers:    providers,
			lastTime:     lastTime,
		})
	}

	if len(records) == 0 {
		if !isPreview {
			m.clearBackupAlerts()
		}
		return
	}

	validAlerts := make(map[string]struct{})

	for key, record := range records {
		// A PBS subject without a guest VMID is a host/config backup
		// (PBS backup-type "host", keyed by the node name), not a guest
		// workload. The Backups overview already keeps these out of guest
		// coverage, so do not raise a guest backup-age alert for them: a
		// stale host config backup otherwise notifies forever under a
		// node-named subject while the node's guests are backed up (#2136).
		if record.source == "PBS" && strings.TrimSpace(record.vmID) == "" {
			continue
		}

		// Determine thresholds for this backup
		currentBackupCfg := backupCfg
		guestContext := guestSnapshotFromLookup(record.lookup, record.fallbackName)
		guestResourceID := strings.TrimSpace(record.lookup.ResourceID)
		if guestResourceID == "" {
			guestResourceID = guestContext.ID
		}
		if guestResourceID != "" {
			m.mu.RLock()
			policy := m.resolveGuestAlertPolicyWithDraftNoLock(guestContext, draft)
			var gh ThresholdConfig
			if policy.SuppressionReason == "" {
				gh = m.getGuestThresholdsWithOverrides(guestContext, guestResourceID, draftOverrides)
			}
			m.mu.RUnlock()
			if policy.SuppressionReason != "" {
				if !isPreview && m.suppressGuestAlerts(guestResourceID) {
					m.saveActiveAlertsAsync(policy.SuppressionReason)
				}
				continue
			}
			if gh.Disabled {
				continue
			}
			if gh.Backup != nil {
				currentBackupCfg = mergeBackupOverride(backupCfg, *gh.Backup)
			}
		}

		currentBackupCfg.AlertOrphaned = backupCfg.AlertOrphaned
		currentBackupCfg.IgnoreVMIDs = backupCfg.IgnoreVMIDs

		if backupIgnoreVMID(record.vmID, currentBackupCfg.IgnoreVMIDs) {
			continue
		}
		preserve := false
		if record.vmID != "" && record.lookup.ResourceID == "" {
			if backupMatchesKnownPVETemplate(inventoryScope, *record) {
				continue
			}
			if backupOfIgnoredPVEGuest(inventoryScope, *record) {
				continue
			}
			if !backupOrphanInventoryReady(inventoryScope, *record) {
				preserve = true
			} else if currentBackupCfg.AlertOrphaned != nil && !*currentBackupCfg.AlertOrphaned {
				continue
			}
		}

		if !preserve && !currentBackupCfg.Enabled {
			continue
		}

		if preserve || !observedBackupTime(record.lastTime, now) {
			if isPreview {
				continue
			}
			// Preserve only this subject's occurrence and last trusted evidence.
			// Policy exclusions above still clear normally; disappearance from
			// the supplied inventory remains authoritative removal below.
			resourceID := canonicalBackupSubjectResourceID(sanitizeAlertKey(key), *record)
			specID := resourceID + "-backup-age"
			validAlerts[buildCanonicalStateID(resourceID, specID)] = struct{}{}
			m.mu.Lock()
			if m.core != nil {
				m.core.InterruptDiscreteRun(resourceID, specID)
			}
			m.mu.Unlock()
			continue
		}

		ageDays := now.Sub(record.lastTime).Hours() / 24
		ageDaysRounded := math.Round(ageDays*10) / 10
		var threshold int
		switch {
		case currentBackupCfg.CriticalDays > 0 && ageDays >= float64(currentBackupCfg.CriticalDays):
			threshold = currentBackupCfg.CriticalDays
		case currentBackupCfg.WarningDays > 0 && ageDays >= float64(currentBackupCfg.WarningDays):
			threshold = currentBackupCfg.WarningDays
		default:
			continue
		}

		alertKey := sanitizeAlertKey(key)
		alertID := fmt.Sprintf("backup-age-%s", alertKey)

		displayName := record.lookup.Name
		if displayName == "" {
			displayName = record.fallbackName
		}
		if displayName == "" {
			displayName = "Unknown guest"
		}

		node := record.node
		if node == "" {
			node = record.lookup.Node
		}
		instance := record.instance
		if instance == "" {
			instance = record.lookup.Instance
		}

		thresholdTime := record.lastTime.Add(time.Duration(threshold) * 24 * time.Hour)
		if thresholdTime.After(now) {
			thresholdTime = now
		}

		sourceLabel := record.source
		if len(record.providers) > 0 {
			parts := make([]string, 0, len(record.providers))
			for _, p := range record.providers {
				if s := strings.TrimSpace(string(p)); s != "" {
					parts = append(parts, s)
				}
			}
			if len(parts) > 0 {
				sourceLabel = strings.Join(parts, ", ")
			}
		}

		message := fmt.Sprintf(
			"%s backup via %s is %.1f days old (threshold: %d days)",
			displayName,
			sourceLabel,
			ageDaysRounded,
			threshold,
		)

		metadata := map[string]interface{}{
			"source":         record.source,
			"providers":      record.providers,
			"rollupId":       record.rollupID,
			"lastBackupTime": record.lastTime,
			"ageDays":        ageDays,
			"thresholdDays":  threshold,
			"guestName":      displayName,
			"guestType":      record.lookup.Type,
			"guestInstance":  instance,
			"guestNode":      node,
			"guestVmid":      metadataIntValue(record.vmID),
			"orphaned":       record.vmID != "" && guestResourceID == "",
		}
		if guestResourceID != "" {
			metadata["tags"] = append([]string(nil), guestContext.Tags...)
		}
		specResourceID := canonicalBackupSubjectResourceID(alertKey, *record)
		specResourceType := canonicalBackupSubjectResourceType(*record)
		spec, err := buildCanonicalPostureThresholdSpec(
			specResourceID+"-backup-age",
			specResourceID,
			displayName+" backup",
			specResourceType,
			"backup-age-days",
			float64(currentBackupCfg.WarningDays),
			float64(currentBackupCfg.CriticalDays),
			"",
			0,
			0,
			false,
		)
		if err != nil {
			log.Warn().
				Err(err).
				Str("alertID", alertID).
				Str("resourceID", specResourceID).
				Msg("Skipping invalid canonical backup posture spec")
			continue
		}
		stateID := canonicalTrackingKeyForSpec(spec, alertID)
		evidence := alertspecs.AlertEvidence{
			ObservedAt: now,
			PostureThreshold: &alertspecs.PostureThresholdEvidence{
				AgeMetric: "backup-age-days",
				AgeValue:  ageDays,
			},
		}
		if isPreview {
			opts.preview(recoveryPreviewCandidate{
				stateID:   stateID,
				alertType: "backup-age",
				spec:      spec,
				evidence:  evidence,
				node:      node,
				instance:  instance,
			})
			continue
		}
		validAlerts[stateID] = struct{}{}

		result, _ := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
			Spec:              spec,
			Evidence:          evidence,
			AlertID:           alertID,
			AlertType:         "backup-age",
			ResourceID:        spec.ResourceID,
			ResourceName:      fmt.Sprintf("%s backup", displayName),
			Node:              node,
			Instance:          instance,
			Value:             ageDays,
			Threshold:         float64(threshold),
			StartTimeOverride: thresholdTime,
			Metadata:          metadata,
			AddToRecent:       true,
			AddToHistory:      true,
			RateLimit:         true,
			DispatchAsync:     true,
			MessageBuilder: func(result alertspecs.EvaluationResult) (string, float64, float64) {
				return message, ageDays, float64(threshold)
			},
		})
		if result.Transition != nil && result.Transition.Kind == alertspecs.EvaluationTransitionActivated {
			m.saveActiveAlertsAsync("backup")
		}
	}

	if !isPreview {
		m.clearUnretainedRecoveryAlerts("backup-age", "", validAlerts)
	}
}

func parseGuestID(raw string) (instance string, node string, vmid int, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", 0, false
	}
	parts := strings.Split(raw, ":")
	if len(parts) < 3 {
		return "", "", 0, false
	}
	last := parts[len(parts)-1]
	prev := parts[len(parts)-2]
	inst := strings.Join(parts[:len(parts)-2], ":")
	n, err := strconv.Atoi(strings.TrimSpace(last))
	if err != nil || n <= 0 {
		return "", "", 0, false
	}
	return strings.TrimSpace(inst), strings.TrimSpace(prev), n, true
}

func (m *Manager) clearSnapshotAlertsForInstance(instance string) {
	m.clearUnretainedRecoveryAlerts("snapshot-age", instance, nil)
}

func (m *Manager) clearBackupAlerts() {
	m.clearUnretainedRecoveryAlerts("backup-age", "", nil)
}

func (m *Manager) clearUnretainedRecoveryAlerts(alertType, instance string, retained map[string]struct{}) {
	m.mu.Lock()
	cleared := m.clearUnretainedRecoveryAlertsLocked(alertType, instance, retained)
	m.mu.Unlock()
	logClearedRecoveryAlerts(cleared)
}

// A nil retained set clears all alerts of the selected type and instance.
// Capture only public IDs after resolution so the log writer never runs under
// the alert manager's lock. Policy updates emit the same diagnostic on unlock.
func (m *Manager) clearUnretainedRecoveryAlertsLocked(alertType, instance string, retained map[string]struct{}) []string {
	var cleared []string
	for storageKey, alert := range m.activeAlerts {
		if alert == nil || alert.Type != alertType || (instance != "" && alert.Instance != instance) {
			continue
		}
		if _, keep := retained[storageKey]; keep {
			continue
		}
		if publicID, ok := m.resolveActiveAlertNoLock(storageKey); ok {
			cleared = append(cleared, publicID)
		}
	}
	return cleared
}

func logClearedRecoveryAlerts(cleared []string) {
	for _, id := range cleared {
		logClearedAlert(id)
	}
}
