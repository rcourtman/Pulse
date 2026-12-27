package proxmoxmapper

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/proxmoxidentity"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// GuestInfo is best-effort metadata used to attach display, canonical, and provider identity.
// Callers key it by guestLookupKey().
type GuestInfo struct {
	ResourceID   string
	SourceID     string
	ResourceType unifiedresources.ResourceType
	Name         string
}

type GuestCandidate struct {
	ResourceID    string
	SourceID      string
	ResourceType  unifiedresources.ResourceType
	DisplayName   string
	InstanceName  string
	NodeName      string
	VMID          int
	BackupTypeKey string // "vm" or "ct" (PBS nomenclature)
}

func guestSourceID(instanceName, nodeName string, vmid int) string {
	return fmt.Sprintf("%s:%s:%d", strings.TrimSpace(instanceName), strings.TrimSpace(nodeName), vmid)
}

func guestLookupKey(instanceName, nodeName string, vmid int) string {
	return fmt.Sprintf("%s|%s|%d", strings.TrimSpace(instanceName), strings.TrimSpace(nodeName), vmid)
}

func subjectResourceID(resourceType unifiedresources.ResourceType, resourceID, sourceID string) string {
	if resourceID = strings.TrimSpace(resourceID); resourceID != "" {
		return resourceID
	}
	if sourceID = strings.TrimSpace(sourceID); sourceID != "" {
		// Guests derive node-independently (instance+VMID, #1669) so a
		// registry miss during a boot window still mints the same subject ID
		// the live resource carries.
		if instance, _, vmid, ok := unifiedresources.ParseProxmoxGuestSourceID(sourceID); ok {
			if id := unifiedresources.ProxmoxGuestCanonicalID(resourceType, instance, vmid); id != "" {
				return id
			}
		}
		return unifiedresources.SourceSpecificID(resourceType, unifiedresources.SourceProxmox, sourceID)
	}
	return ""
}

func preferredPBSBackupSubjectName(comment, vmid string) string {
	return proxmoxidentity.PreferredPBSBackupSubjectName(comment, vmid)
}

// selectPBSGuestCandidate links a snapshot to the guest of the connection
// models.AttributePBSBackups attributed it to. Anything short of one such guest
// stays unlinked.
func selectPBSGuestCandidate(candidates []GuestCandidate, guestInstance string) (GuestCandidate, bool) {
	guestInstance = strings.TrimSpace(guestInstance)
	if guestInstance == "" {
		return GuestCandidate{}, false
	}
	var selected GuestCandidate
	matches := 0
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate.InstanceName) == guestInstance {
			selected = candidate
			matches++
		}
	}
	return selected, matches == 1
}

func proxmoxSubjectRef(resourceType unifiedresources.ResourceType, info GuestInfo, instanceName, nodeName string, vmid int, sourceID string) *recovery.ExternalRef {
	name := strings.TrimSpace(info.Name)
	if name == "" && vmid > 0 {
		name = fmt.Sprintf("%d", vmid)
	}
	refType := "proxmox-guest"
	if resourceType == unifiedresources.ResourceTypeVM {
		refType = "proxmox-vm"
	} else if resourceType == unifiedresources.ResourceTypeSystemContainer {
		refType = "proxmox-lxc"
	}
	return &recovery.ExternalRef{
		Type:      refType,
		Namespace: strings.TrimSpace(instanceName),
		Name:      name,
		ID:        strings.TrimSpace(sourceID),
		Class:     strings.TrimSpace(nodeName),
	}
}

func outcomeFromTaskStatus(status string) recovery.Outcome {
	s := strings.ToLower(strings.TrimSpace(status))
	switch s {
	case "ok", "success", "completed":
		return recovery.OutcomeSuccess
	case "warning":
		return recovery.OutcomeWarning
	case "running", "active":
		return recovery.OutcomeRunning
	case "", "unknown":
		return recovery.OutcomeUnknown
	default:
		if strings.HasPrefix(s, "warnings:") || strings.HasPrefix(s, "warning:") {
			return recovery.OutcomeWarning
		}
		// A failed task's status is its own error message, such as "can't
		// lock file ... - got timeout". Like PVE's task list, read anything
		// that is not a known word as a failure.
		return recovery.OutcomeFailed
	}
}

// failedPBSVerification reports that PBS read the snapshot back and found
// missing or corrupt data. The backup finished, but it is not a good copy to
// count on, and PBS itself will not build the next backup on it. A snapshot
// nobody has verified yet carries no state and is not a failure.
func failedPBSVerification(verification any) bool {
	switch v := verification.(type) {
	case string:
		return v == "failed"
	case map[string]interface{}:
		return v["state"] == "failed"
	}
	return false
}

func resourceTypeFromGuestType(guestType string) unifiedresources.ResourceType {
	switch strings.ToLower(strings.TrimSpace(guestType)) {
	case "qemu", "vm":
		return unifiedresources.ResourceTypeVM
	case "lxc", "ct":
		return unifiedresources.ResourceTypeSystemContainer
	default:
		return ""
	}
}

func FromPVEGuestSnapshots(snapshots []models.GuestSnapshot, guestInfoByKey map[string]GuestInfo) []recovery.RecoveryPoint {
	if len(snapshots) == 0 {
		return nil
	}

	out := make([]recovery.RecoveryPoint, 0, len(snapshots))
	for _, snap := range snapshots {
		if strings.TrimSpace(snap.ID) == "" {
			continue
		}

		instanceName := strings.TrimSpace(snap.Instance)
		nodeName := strings.TrimSpace(snap.Node)
		vmid := snap.VMID

		var subjectRID string
		var subjectRef *recovery.ExternalRef

		if vmid > 0 && instanceName != "" && nodeName != "" {
			key := guestLookupKey(instanceName, nodeName, vmid)
			info := guestInfoByKey[key]
			resourceType := resourceTypeFromGuestType(snap.Type)
			if resourceType == "" && strings.TrimSpace(snap.Type) == "" {
				// Only absent legacy kinds use best-effort live metadata. An
				// explicitly unknown snapshot cannot claim the current guest.
				resourceType = info.ResourceType
			} else if info.ResourceType != "" && info.ResourceType != resourceType {
				// A reused VMID or stale guest index cannot change the observed
				// snapshot's kind or lend it a replacement guest's identity/name.
				info = GuestInfo{}
			}
			sourceID := strings.TrimSpace(info.SourceID)
			if sourceID == "" {
				sourceID = guestSourceID(instanceName, nodeName, vmid)
			}
			if resourceType != "" {
				subjectRID = subjectResourceID(resourceType, info.ResourceID, sourceID)
				subjectRef = proxmoxSubjectRef(resourceType, info, instanceName, nodeName, vmid, sourceID)
			}
		}

		t := snap.Time.UTC()

		// Proxmox refuses to roll back to a snapshot it is still taking or
		// removing, and keeps that state when the task was interrupted. It is
		// not a finished recovery point, nor a failed backup.
		outcome := recovery.OutcomeSuccess
		completedAt := &t
		switch strings.TrimSpace(snap.SnapState) {
		case "":
		case "prepare":
			outcome = recovery.OutcomeRunning
			completedAt = nil
		default:
			outcome = recovery.OutcomeUnknown
			completedAt = nil
		}

		out = append(out, recovery.RecoveryPoint{
			ID:                "pve-snapshot:" + strings.TrimSpace(snap.ID),
			Provider:          recovery.ProviderProxmoxPVE,
			Kind:              recovery.KindSnapshot,
			Mode:              recovery.ModeSnapshot,
			Outcome:           outcome,
			StartedAt:         &t,
			CompletedAt:       completedAt,
			SizeBytes:         sizePtr(snap.SizeBytes),
			SubjectResourceID: subjectRID,
			SubjectRef:        subjectRef,
			Details: map[string]any{
				"snapshotName": strings.TrimSpace(snap.Name),
				"description":  strings.TrimSpace(snap.Description),
				"parent":       strings.TrimSpace(snap.Parent),
				"vmState":      snap.VMState,
				"snapState":    strings.TrimSpace(snap.SnapState),
				"type":         strings.TrimSpace(snap.Type),
				"instance":     instanceName,
				"node":         nodeName,
				"vmid":         vmid,
			},
		})
	}

	return out
}

func FromPVEStorageBackups(backups []models.StorageBackup, guestInfoByKey map[string]GuestInfo) []recovery.RecoveryPoint {
	if len(backups) == 0 {
		return nil
	}

	out := make([]recovery.RecoveryPoint, 0, len(backups))
	for _, b := range backups {
		if strings.TrimSpace(b.ID) == "" {
			continue
		}

		instanceName := strings.TrimSpace(b.Instance)
		nodeName := strings.TrimSpace(b.Node)
		vmid := b.VMID

		var subjectRID string
		var subjectRef *recovery.ExternalRef

		if vmid > 0 && instanceName != "" && nodeName != "" {
			key := guestLookupKey(instanceName, nodeName, vmid)
			info := guestInfoByKey[key]
			resourceType := resourceTypeFromGuestType(b.Type)
			if resourceType == "" && strings.TrimSpace(b.Type) == "" {
				// Only an absent legacy discriminator uses best-effort lookup.
				// An explicitly unknown/unsupported archive kind cannot borrow
				// the current occupant's type and claim its protection.
				resourceType = info.ResourceType
			} else if info.ResourceType != "" && info.ResourceType != resourceType {
				// VMIDs can be reused across guest kinds. Keep the historical
				// artifact's typed subject, without borrowing the new occupant's
				// canonical ID, source ID or display name.
				info = GuestInfo{}
			}
			sourceID := strings.TrimSpace(info.SourceID)
			if sourceID == "" {
				sourceID = guestSourceID(instanceName, nodeName, vmid)
			}
			if resourceType != "" {
				subjectRID = subjectResourceID(resourceType, info.ResourceID, sourceID)
				subjectRef = proxmoxSubjectRef(resourceType, info, instanceName, nodeName, vmid, sourceID)
			}
		}

		mode := recovery.ModeLocal
		if b.IsPBS {
			mode = recovery.ModeRemote
		}

		t := b.Time.UTC()
		protected := b.Protected
		immutable := &protected

		var verifiedPtr *bool
		if b.IsPBS {
			verified := b.Verified
			verifiedPtr = &verified
		}

		// A partial archive that a running vzdump task is still writing is a
		// running recovery point, not a completed one: no completion time,
		// and verification is not applicable yet.
		outcome := recovery.OutcomeSuccess
		completedAt := &t
		if b.InProgress {
			outcome = recovery.OutcomeRunning
			completedAt = nil
			verifiedPtr = nil
		} else if b.IsPBS && failedPBSVerification(b.Verification) {
			outcome = recovery.OutcomeWarning
		}

		out = append(out, recovery.RecoveryPoint{
			ID:                "pve-backup:" + strings.TrimSpace(b.ID),
			Provider:          recovery.ProviderProxmoxPVE,
			Kind:              recovery.KindBackup,
			Mode:              mode,
			Outcome:           outcome,
			StartedAt:         &t,
			CompletedAt:       completedAt,
			SizeBytes:         sizePtr(b.Size),
			Verified:          verifiedPtr,
			Immutable:         immutable,
			SubjectResourceID: subjectRID,
			SubjectRef:        subjectRef,
			RepositoryRef: &recovery.ExternalRef{
				Type:      "proxmox-storage",
				Namespace: instanceName,
				Name:      strings.TrimSpace(b.Storage),
				Class:     storageBackupRepositoryNode(b),
			},
			Details: map[string]any{
				"storage":      strings.TrimSpace(b.Storage),
				"format":       strings.TrimSpace(b.Format),
				"notes":        strings.TrimSpace(b.Notes),
				"volid":        strings.TrimSpace(b.Volid),
				"isPBS":        b.IsPBS,
				"inProgress":   b.InProgress,
				"verification": strings.TrimSpace(b.Verification),
				"type":         strings.TrimSpace(b.Type),
				"instance":     instanceName,
				"node":         nodeName,
				"vmid":         vmid,
			},
		})
	}

	return out
}

// FromPVEStorageBackupsWithEvidence maps a complete PVE storage enumeration
// and attaches the point-level evidence consumed by canonical protection
// posture. Collection completeness and permission state remain separate
// ProtectionProviderObservation facts owned by the polling caller.
// storageBackupRepositoryNode is the node a backup's storage is on. A
// non-shared storage is a different repository on each node, and the row's
// Node follows the guest when it migrates, so the disk's node comes first.
func storageBackupRepositoryNode(b models.StorageBackup) string {
	if node := strings.TrimSpace(b.StorageNode); node != "" {
		return node
	}
	return strings.TrimSpace(b.Node)
}

func FromPVEStorageBackupsWithEvidence(
	backups []models.StorageBackup,
	guestInfoByKey map[string]GuestInfo,
	ingestedAt time.Time,
) ([]recovery.RecoveryPoint, error) {
	return withRecoveryPointEvidence(
		FromPVEStorageBackups(backups, guestInfoByKey),
		"pve-backup-inventory",
		ingestedAt,
	)
}

func FromPVEBackupTasks(tasks []models.BackupTask, guestInfoByKey map[string]GuestInfo) []recovery.RecoveryPoint {
	if len(tasks) == 0 {
		return nil
	}

	out := make([]recovery.RecoveryPoint, 0, len(tasks))
	for _, task := range tasks {
		if strings.TrimSpace(task.ID) == "" {
			continue
		}

		instanceName := strings.TrimSpace(task.Instance)
		nodeName := strings.TrimSpace(task.Node)
		vmid := task.VMID

		var subjectRID string
		var subjectRef *recovery.ExternalRef

		if vmid > 0 && instanceName != "" && nodeName != "" {
			key := guestLookupKey(instanceName, nodeName, vmid)
			info, ok := guestInfoByKey[key]
			sourceID := strings.TrimSpace(info.SourceID)
			if sourceID == "" {
				sourceID = guestSourceID(instanceName, nodeName, vmid)
			}
			if ok && info.ResourceType != "" {
				subjectRID = subjectResourceID(info.ResourceType, info.ResourceID, sourceID)
				subjectRef = proxmoxSubjectRef(info.ResourceType, info, instanceName, nodeName, vmid, sourceID)
			} else {
				// At least show something in UIs even when type is unknown.
				subjectRef = &recovery.ExternalRef{
					Type:      "proxmox-guest",
					Namespace: instanceName,
					Name:      fmt.Sprintf("%d", vmid),
					ID:        strings.TrimSpace(sourceID),
					Class:     nodeName,
				}
			}
		}

		started := task.StartTime.UTC()
		var completed *time.Time
		if !task.EndTime.IsZero() {
			t := task.EndTime.UTC()
			completed = &t
		}

		outcome := outcomeFromTaskStatus(task.Status)

		out = append(out, recovery.RecoveryPoint{
			ID:       "pve-task:" + strings.TrimSpace(task.ID),
			Provider: recovery.ProviderProxmoxPVE,
			// A task is execution evidence, not proof that a restore artifact is
			// still available in provider inventory. Keep it queryable without
			// letting an OK task mint protected posture on its own.
			Kind:              recovery.KindOther,
			Mode:              recovery.ModeLocal,
			Outcome:           outcome,
			StartedAt:         &started,
			CompletedAt:       completed,
			SizeBytes:         sizePtr(task.Size),
			SubjectResourceID: subjectRID,
			SubjectRef:        subjectRef,
			Details: map[string]any{
				"type":      strings.TrimSpace(task.Type),
				"status":    strings.TrimSpace(task.Status),
				"error":     strings.TrimSpace(task.Error),
				"instance":  instanceName,
				"node":      nodeName,
				"vmid":      vmid,
				"taskID":    strings.TrimSpace(task.ID),
				"completed": completed != nil,
			},
		})
	}

	return out
}

func FromPVEBackupTasksWithEvidence(
	tasks []models.BackupTask,
	guestInfoByKey map[string]GuestInfo,
	ingestedAt time.Time,
) ([]recovery.RecoveryPoint, error) {
	points, err := withRecoveryPointEvidence(
		FromPVEBackupTasks(tasks, guestInfoByKey),
		"pve-backup-task-inventory",
		ingestedAt,
	)
	if err != nil {
		return nil, err
	}
	// A retained log row can be ingested again without a new observation of
	// its guest. Carry the actual task observation's expiry separately from
	// ingestion and from the provider's start/end timestamps.
	runningObservations := make(map[string]time.Time)
	for _, task := range tasks {
		if task.VMID <= 0 || !task.EndTime.IsZero() || task.ObservedAt.IsZero() {
			continue
		}
		// PVE may omit status on an open vzdump. Retain the observation's
		// deadline, not an inferred verdict that unclocked readers could reuse.
		omitted := task.Type == "vzdump" && strings.TrimSpace(task.Status) == "" && task.StartTime.Unix() > 0
		if omitted || outcomeFromTaskStatus(task.Status) == recovery.OutcomeRunning {
			runningObservations["pve-task:"+strings.TrimSpace(task.ID)] = task.ObservedAt
		}
	}
	for i := range points {
		point := &points[i]
		if point.CompletedAt != nil || point.Evidence == nil {
			continue
		}
		explicit := point.Outcome == recovery.OutcomeRunning
		omitted := point.Outcome == recovery.OutcomeUnknown && point.Details["type"] == "vzdump" && point.Details["status"] == ""
		if !explicit && !omitted {
			continue
		}
		if observedAt, ok := runningObservations[point.ID]; ok {
			expires := observedAt.Add(recovery.BackupTaskRunningMaxAge).UTC()
			if expires.Before(point.Evidence.ObservedAt) {
				if !explicit {
					continue // Don't extend inferred running to a future provider start.
				}
				// A provider start ahead of Pulse's clock cannot extend
				// validity. The rollup only considers start < cutoff.
				expires = point.Evidence.ObservedAt
			}
			point.Evidence.ValidUntil = &expires
		}
	}
	return points, nil
}

func FromPVEGuestSnapshotsWithEvidence(
	snapshots []models.GuestSnapshot,
	guestInfoByKey map[string]GuestInfo,
	ingestedAt time.Time,
) ([]recovery.RecoveryPoint, error) {
	return withRecoveryPointEvidence(
		FromPVEGuestSnapshots(snapshots, guestInfoByKey),
		"pve-snapshot-inventory",
		ingestedAt,
	)
}

// FromPBSBackups attributes a batch over these candidates alone, then maps it.
// Live ingestion uses FromPBSBackupsWithEvidence with the state's answer instead,
// which sees every PBS instance and the PVE storage views.
func FromPBSBackups(backups []models.PBSBackup, candidatesByKey map[string][]GuestCandidate) []recovery.RecoveryPoint {
	return fromPBSBackups(backups, candidatesByKey, attributeBatchOverCandidates(backups, candidatesByKey, nil))
}

func attributeBatchOverCandidates(backups []models.PBSBackup, candidatesByKey map[string][]GuestCandidate, confirmers map[models.PBSSnapshotRef]string) map[string]string {
	var guests []models.PBSGuestCandidate
	for key, candidates := range candidatesByKey {
		backupType, _, _ := strings.Cut(key, ":")
		for _, candidate := range candidates {
			guests = append(guests, models.PBSGuestCandidate{
				BackupType: backupType, VMID: candidate.VMID, Instance: candidate.InstanceName,
				Node: candidate.NodeName, Name: candidate.DisplayName,
			})
		}
	}
	attributed := models.AttributePBSBackups(backups, guests, confirmers)
	out := make(map[string]string, len(backups))
	for i, backup := range backups {
		out[backup.ID] = attributed[i]
	}
	return out
}

// fromPBSBackups maps PBS snapshots to recovery points. guestInstances names the
// attributed PVE connection by backup ID (see models.AttributePBSBackups).
func fromPBSBackups(backups []models.PBSBackup, candidatesByKey map[string][]GuestCandidate, guestInstances map[string]string) []recovery.RecoveryPoint {
	if len(backups) == 0 {
		return nil
	}

	out := make([]recovery.RecoveryPoint, 0, len(backups))
	for _, b := range backups {
		if strings.TrimSpace(b.ID) == "" {
			continue
		}

		vmidStr := strings.TrimSpace(b.VMID)
		key := strings.ToLower(strings.TrimSpace(b.BackupType)) + ":" + vmidStr
		candidates := candidatesByKey[key]

		var subjectRID string
		var subjectRef *recovery.ExternalRef
		subjectUnsettled := false

		if c, ok := selectPBSGuestCandidate(candidates, guestInstances[b.ID]); ok {
			subjectRID = subjectResourceID(c.ResourceType, c.ResourceID, c.SourceID)
			subjectRef = proxmoxSubjectRef(c.ResourceType, GuestInfo{Name: c.DisplayName, ResourceType: c.ResourceType, SourceID: c.SourceID}, c.InstanceName, c.NodeName, c.VMID, c.SourceID)
		} else {
			subjectUnsettled = len(candidates) > 0
			guestType := strings.ToLower(strings.TrimSpace(b.BackupType))
			refType := "proxmox-guest"
			if guestType == "vm" {
				refType = "proxmox-vm"
			} else if guestType == "ct" {
				refType = "proxmox-lxc"
			}
			subjectName := preferredPBSBackupSubjectName(b.Comment, vmidStr)
			if subjectName == "" {
				subjectName = vmidStr
			}
			subjectRef = &recovery.ExternalRef{
				Type:      refType,
				Namespace: strings.TrimSpace(b.Instance),
				Name:      subjectName,
				ID:        vmidStr,
				Class:     "",
			}
		}

		t := b.BackupTime.UTC()
		protected := b.Protected
		immutable := &protected
		verified := b.Verified
		verifiedPtr := &verified
		details := map[string]any{
			"datastore":             strings.TrimSpace(b.Datastore),
			"namespace":             strings.TrimSpace(b.Namespace),
			"backupType":            strings.TrimSpace(b.BackupType),
			"vmid":                  vmidStr,
			"comment":               strings.TrimSpace(b.Comment),
			"owner":                 strings.TrimSpace(b.Owner),
			"files":                 append([]string(nil), b.Files...),
			"inProgress":            b.InProgress,
			"writeActivityObserved": b.WriteActivityObserved,
			"writeActive":           b.WriteActive,
		}

		// A manifestless snapshot is never a successful recovery point. It is
		// running while a live PBS task accounts for it (or task visibility is
		// unavailable); after an authoritative task read finds no writer, it is
		// a failed/incomplete artifact left by a terminal backup or sync task.
		outcome := recovery.OutcomeSuccess
		completedAt := &t
		if b.InProgress {
			// The snapshot timestamp is its source backup identity, not the
			// terminal task time; no completion time is available here.
			completedAt = nil
			if b.WriteActivityObserved && !b.WriteActive {
				outcome = recovery.OutcomeFailed
			} else {
				outcome = recovery.OutcomeRunning
			}
			verifiedPtr = nil
		} else if failedPBSVerification(b.VerificationRaw) {
			outcome = recovery.OutcomeWarning
		}

		// Extract verification detail for frontend stability.
		switch v := b.VerificationRaw.(type) {
		case string:
			details["verificationState"] = v
		case map[string]interface{}:
			if state, ok := v["state"].(string); ok {
				details["verificationState"] = state
			}
			if upid, ok := v["upid"].(string); ok {
				details["verificationUpid"] = upid
			}
		}

		out = append(out, recovery.RecoveryPoint{
			ID:                "pbs-backup:" + strings.TrimSpace(b.ID),
			Provider:          recovery.ProviderProxmoxPBS,
			Kind:              recovery.KindBackup,
			Mode:              recovery.ModeRemote,
			Outcome:           outcome,
			StartedAt:         &t,
			CompletedAt:       completedAt,
			SizeBytes:         sizePtr(b.Size),
			Verified:          verifiedPtr,
			Immutable:         immutable,
			SubjectResourceID: subjectRID,
			SubjectUnsettled:  subjectUnsettled,
			SubjectRef:        subjectRef,
			RepositoryRef: &recovery.ExternalRef{
				Type:      "proxmox-pbs-datastore",
				Namespace: strings.TrimSpace(b.Instance),
				Name:      strings.TrimSpace(b.Datastore),
				Class:     strings.TrimSpace(b.Namespace),
			},
			Details: details,
		})
	}

	return out
}

// PBSCandidateResourceIDs names every live guest a snapshot could be attributed to.
func PBSCandidateResourceIDs(candidatesByKey map[string][]GuestCandidate) []string {
	var out []string
	for _, candidates := range candidatesByKey {
		for _, c := range candidates {
			if id := subjectResourceID(c.ResourceType, c.ResourceID, c.SourceID); id != "" {
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	return out
}

// UnsettledPBSGuestResourceIDs names the live guests that could own a completed
// snapshot the evidence does not attribute (see models.AttributePBSBackups).
func UnsettledPBSGuestResourceIDs(
	backups []models.PBSBackup,
	candidatesByKey map[string][]GuestCandidate,
	guestInstances map[string]string,
) []string {
	seen := make(map[string]struct{})
	for _, b := range backups {
		if b.InProgress {
			continue
		}
		// An answer settles the snapshot even when it names a guest the recovery
		// candidates leave out, such as a template.
		if strings.TrimSpace(guestInstances[b.ID]) != "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(b.BackupType)) + ":" + strings.TrimSpace(b.VMID)
		for _, c := range candidatesByKey[key] {
			if id := subjectResourceID(c.ResourceType, c.ResourceID, c.SourceID); id != "" {
				seen[id] = struct{}{}
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// FromPBSBackupsWithEvidence is the operational-trust adapter for direct PBS
// inventory. It preserves the supported RecoveryPoint payload while attaching
// explicit provider scope and typed evidence to every successfully enumerated
// backup. Collection-wide completeness and permission state are recorded
// separately as a ProtectionProviderObservation by the polling owner.
func FromPBSBackupsWithEvidence(
	backups []models.PBSBackup,
	candidatesByKey map[string][]GuestCandidate,
	guestInstances map[string]string,
	ingestedAt time.Time,
) ([]recovery.RecoveryPoint, error) {
	return withRecoveryPointEvidence(
		fromPBSBackups(backups, candidatesByKey, guestInstances),
		"pbs-backup-inventory",
		ingestedAt,
	)
}

func withRecoveryPointEvidence(
	points []recovery.RecoveryPoint,
	collector string,
	ingestedAt time.Time,
) ([]recovery.RecoveryPoint, error) {
	if len(points) == 0 {
		return []recovery.RecoveryPoint{}, nil
	}
	if ingestedAt.IsZero() {
		return nil, fmt.Errorf("recovery evidence ingestion time is required")
	}
	for i := range points {
		points[i].ProviderScope = recovery.ProviderScopeForPoint(points[i])
		if strings.TrimSpace(points[i].SubjectResourceID) == "" &&
			strings.TrimSpace(recovery.SubjectKeyForPoint(points[i])) == "" {
			// Provider-native host/config archives have no canonical workload
			// subject. Keep them as recovery artifacts without fabricating a
			// posture identity or failing the subject-linked batch.
			continue
		}
		evidence, err := recovery.NewRecoveryPointEvidence(
			points[i],
			collector,
			ingestedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("map recovery point %q evidence: %w", points[i].ID, err)
		}
		points[i].Evidence = evidence
	}
	return points, nil
}

func sizePtr(v int64) *int64 {
	if v <= 0 {
		return nil
	}
	x := v
	return &x
}
