package unifiedresources

import (
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// AlertResourceReference binds a collected alert subject to current canonical
// inventory. Source targets are durable identities, never display names.
// Component reports that the reference names a part of ResourceID that is not
// a resource of its own (an agent's filesystem, disk temperature, RAID device
// or custom sensor, or a storage's ZFS pool or pool device): ResourceID is its
// owner, which several such alerts share.
type AlertResourceReference struct {
	ResourceID    string
	ResourceType  ResourceType
	SourceTargets []SourceTarget
	Component     bool
}

type AlertResourceReferenceResolver interface {
	ResolveAlertResourceReference(string) (AlertResourceReference, bool)
}

// AlertResourceReferences captures current source ownership in one generation.
// Scoped projections use this batch view instead of scanning every source
// mapping once per resource when rebuilding a read-only registry.
func (rr *ResourceRegistry) AlertResourceReferences() map[string]AlertResourceReference {
	if rr == nil {
		return nil
	}
	rr.mu.RLock()
	defer rr.mu.RUnlock()
	targets := rr.cachedSourceTargets
	if rr.viewsDirty || targets == nil {
		targets = rr.buildSourceTargetsIndexLocked()
	}
	bindings := make(map[string]AlertResourceReference, len(rr.resources))
	for id, resource := range rr.resources {
		bindings[id] = AlertResourceReference{ResourceID: id, ResourceType: resource.Type, SourceTargets: append([]SourceTarget(nil), targets[id]...)}
	}
	return bindings
}

// ResolveAlertResourceReference shares current-inventory identity with history
// correlation. It never consults retained history bindings or matches names.
// claimed is true for an inventory conflict as well as a successful binding;
// conflicts have an empty ResourceID and must not fall back to another source.
// Source targets come from the view cache, built once per registry generation:
// a per-reference scan of every source mapping made a batch of references
// cost alerts × inventory.
func (rr *ResourceRegistry) ResolveAlertResourceReference(ref string) (AlertResourceReference, bool) {
	if rr == nil {
		return AlertResourceReference{}, false
	}
	type resolution struct {
		binding AlertResourceReference
		claimed bool
	}
	result := withViewCache(rr, func() resolution {
		id, claimed, component := rr.resolveAlertReferenceLocked(ref)
		if id == "" && !claimed {
			id, claimed = rr.pbsDatastoreStorageAlertOwnerLocked(ref)
		}
		if id == "" {
			return resolution{claimed: claimed}
		}
		resource := rr.resources[id]
		if resource == nil {
			return resolution{claimed: true}
		}
		return resolution{binding: AlertResourceReference{
			ResourceID:    id,
			ResourceType:  resource.Type,
			SourceTargets: append([]SourceTarget(nil), rr.cachedSourceTargets[id]...),
			Component:     component,
		}, claimed: true}
	})
	return result.binding, result.claimed
}

func (a *UnifiedAIAdapter) ResolveAlertResourceReference(ref string) (AlertResourceReference, bool) {
	if a == nil || a.registry == nil {
		return AlertResourceReference{}, false
	}
	return a.registry.ResolveAlertResourceReference(ref)
}

// ResolveActiveAlertOwner names the resource an active alert is about, using
// the hardware identity a Proxmox disk alert records.
func (a *UnifiedAIAdapter) ResolveActiveAlertOwner(ref string, metadata map[string]any) string {
	if a == nil {
		return ""
	}
	return a.registry.ResolveActiveAlertOwner(ref, metadata)
}

func (a *MonitorAdapter) ResolveAlertResourceReference(ref string) (AlertResourceReference, bool) {
	return a.currentRegistry().ResolveAlertResourceReference(ref)
}

// legacyDockerHistoryIdentity accepts the source identifier emitted by Docker
// alerts only when it contains a complete container ID. Names and short IDs
// cannot establish durable identity after inventory removal.
func legacyDockerHistoryIdentity(ref string) (sourceID, canonicalID string, ok bool) {
	ref = strings.TrimSpace(ref)
	if !strings.HasPrefix(ref, "docker:") {
		return "", "", false
	}
	host, container, found := strings.Cut(strings.TrimPrefix(ref, "docker:"), "/")
	if !found || host == "" || strings.TrimSpace(host) != host || len(container) != 64 || strings.ToLower(container) != container {
		return "", "", false
	}
	if _, err := hex.DecodeString(container); err != nil {
		return "", "", false
	}
	sourceID = host + "/container/" + container
	if host == "container" { // DockerContainerResourceID's explicit hostless form.
		sourceID = container
	}
	return sourceID, SourceSpecificID(ResourceTypeAppContainer, SourceDocker, sourceID), true
}

// isDockerHistoryReference marks Docker alert source references, including the
// hostless "docker-service:<name>" form. They never join history through
// general reference matching: only a Docker host, a Swarm service ID
// (dockerHostHistoryReference) or a complete container ID
// (legacyDockerHistoryIdentity) binds.
func isDockerHistoryReference(ref string) bool {
	ref = strings.TrimSpace(ref)
	return strings.HasPrefix(ref, "docker:") || strings.HasPrefix(ref, "docker-service:")
}

// isDockerNameHistoryReference marks Docker alert references that are not host
// or service ID references: container references, which only a complete
// container ID binds, the names of containers and services reported without an
// ID, and hostless service names. A name or shortened ID must never join
// history, not even through a retained binding.
func isDockerNameHistoryReference(ref string) bool {
	_, _, ok := dockerHostHistoryReference(ref)
	return isDockerHistoryReference(ref) && !ok
}

// dockerHostHistoryReference parses the Docker host alert reference
// ("docker:<host ID>", alerts.DockerHostResourceID) and the Swarm service
// alert reference ("docker:<host ID>/service/<service ID>",
// alerts.DockerServiceResourceID). serviceID is empty for a host reference.
// A service reported without an ID alerts under "name:<name>" in the ID
// position, and Swarm IDs never contain a colon, so that is a name, not a
// service reference. "docker:unknown" was the old builder's fallback for
// alerts without a host.
func dockerHostHistoryReference(ref string) (hostID, serviceID string, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(ref), "docker:")
	if !found {
		return "", "", false
	}
	hostID, serviceID, isService := strings.Cut(rest, "/service/")
	if hostID == "" || hostID == "unknown" || strings.TrimSpace(hostID) != hostID || strings.Contains(hostID, "/") {
		return "", "", false
	}
	if isService && (serviceID == "" || strings.TrimSpace(serviceID) != serviceID || strings.ContainsAny(serviceID, "/:")) {
		return "", "", false
	}
	return hostID, serviceID, true
}

// dockerHistoryOwnerLocked resolves a Docker host, Swarm service or container
// alert reference through the registry's own Docker source identities. The
// host ID is the Docker host's source ID. A service reference names the service
// with that exact ID in the host's Swarm cluster, which every manager of the
// cluster reports under its own host ID. A container reference binds only with
// a complete container ID, to the container collected under that host and ID:
// the same source key RecordChange joins its history to.
func (rr *ResourceRegistry) dockerHistoryOwnerLocked(ref string) string {
	if sourceID, _, ok := legacyDockerHistoryIdentity(ref); ok {
		containerResourceID := rr.bySource[SourceDocker][sourceID]
		container := rr.resources[containerResourceID]
		if container == nil || CanonicalResourceType(container.Type) != ResourceTypeAppContainer {
			return ""
		}
		return containerResourceID
	}
	hostID, serviceID, ok := dockerHostHistoryReference(ref)
	if !ok {
		return ""
	}
	hostResourceID := rr.bySource[SourceDocker][hostID]
	host := rr.resources[hostResourceID]
	if host == nil || CanonicalResourceType(host.Type) != ResourceTypeAgent {
		return ""
	}
	if serviceID == "" {
		return hostResourceID
	}
	if host.Docker == nil {
		return ""
	}
	cluster := dockerSwarmClusterKeyFromMeta(host.Docker.Swarm)
	if cluster == "" {
		return ""
	}
	// The registry keys a service without an ID by its raw name, so the entry
	// must carry exactly this ID.
	serviceResourceID := rr.bySource[SourceDocker][normalizeSourceID(cluster+":service:"+serviceID)]
	service := rr.resources[serviceResourceID]
	if service == nil || CanonicalResourceType(service.Type) != ResourceTypeDockerService ||
		service.Docker == nil || strings.TrimSpace(service.Docker.ServiceID) != serviceID {
		return ""
	}
	return serviceResourceID
}

// historySubResourceOwner names the owner of a sub-resource alert reference,
// one that names no resource of its own, and the type that owner must have.
// Only these producer shapes qualify, each carrying its owner's durable
// identity:
//   - "<storage ID>/zfs-pool:<pool>[/device:<device>]" (ZFS pool state,
//     errors and device health) belongs to the storage.
//   - "agent:<host ID>/storage:<array>" (Unraid array) is the agent source ID
//     "<host ID>/storage:<array>" of the host's array storage.
//   - "agent:<host ID>/disk:<mount or device>", ".../disk_temp:<device>",
//     ".../raid:<device>", ".../custom:<sensor>", ".../sensor:<hex of a
//     native sensor ID>" and ".../gpu:<hex of a GPU ID>" belong to the host.
//   - "<instance>:<node>:<vmid>-disk-<key>" (one filesystem of a Proxmox guest,
//     alerts.CheckGuest) belongs to the guest with that source ID. The type
//     returned is ResourceTypeVM, and a system container qualifies as well
//     (historyOwnerTypeMatches): the reference does not say which the guest is.
//
// Pool, mount and kernel device labels are names: a device name can belong to
// a different disk after a reboot, so these never bind a physical disk.
func historySubResourceOwner(ref string) (ownerRef string, ownerType ResourceType, ok bool) {
	if rest, found := strings.CutPrefix(ref, "agent:"); found {
		hostID, child, _ := strings.Cut(rest, "/")
		kind, label, _ := strings.Cut(child, ":")
		if hostID == "" || label == "" || strings.ContainsAny(label, "/\\") {
			return "", "", false
		}
		switch kind {
		case "storage":
			return hostID + "/" + child, ResourceTypeStorage, true
		case "disk", "disk_temp", "raid", "custom", "sensor", "gpu":
			return "agent:" + hostID, ResourceTypeAgent, true
		}
		return "", "", false
	}
	if i := strings.LastIndex(ref, "/zfs-pool:"); i > 0 {
		pool, device, hasDevice := strings.Cut(ref[i+len("/zfs-pool:"):], "/device:")
		if pool == "" || strings.Contains(pool, "/") || (hasDevice && (device == "" || strings.Contains(device, "/"))) {
			return "", "", false
		}
		return ref[:i], ResourceTypeStorage, true
	}
	if guestRef, found := proxmoxGuestFilesystemOwner(ref); found {
		return guestRef, ResourceTypeVM, true
	}
	return "", "", false
}

// proxmoxGuestFilesystemOwner splits a Proxmox guest filesystem alert
// reference, "<instance>:<node>:<vmid>-disk-<key>", into the guest's source ID
// "<instance>:<node>:<vmid>". The instance is free text and may contain colons.
// Node names never do, and the key is the alert manager's sanitized filesystem
// label (lower-case letters, digits, dots and dashes), so the last colon ends
// the node.
func proxmoxGuestFilesystemOwner(ref string) (guestRef string, ok bool) {
	last := strings.LastIndexByte(ref, ':')
	if last <= 0 {
		return "", false
	}
	vmid, key, found := strings.Cut(ref[last+1:], "-disk-")
	if !found || key == "" {
		return "", false
	}
	for _, r := range key {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.' && r != '-' {
			return "", false
		}
	}
	guestRef = ref[:last+1] + vmid
	if _, _, _, parsed := ParseProxmoxGuestSourceID(guestRef); !parsed {
		return "", false
	}
	return guestRef, true
}

// historyOwnerTypeMatches reports whether a resolved owner has the type its
// sub-resource reference requires. A linked agent retains ownership of its
// disk and sensor observations when its canonical resource is a VM, container
// or node. A guest filesystem's owner is a Proxmox guest of either kind.
func historyOwnerTypeMatches(owner *Resource, ownerType ResourceType) bool {
	if owner == nil {
		return false
	}
	actual := CanonicalResourceType(owner.Type)
	switch ownerType {
	case ResourceTypeAgent:
		return actual == ResourceTypeAgent || owner.Agent != nil
	case ResourceTypeVM:
		return actual == ResourceTypeVM || actual == ResourceTypeSystemContainer
	}
	return actual == ownerType
}

// resolveHistoryReference resolves an alert reference to the resource whose
// history it joins. Only durable identities qualify: the canonical ID, a
// retired era, a source ID (Proxmox node, guest and storage IDs), a
// node-scoped Proxmox guest reference, an agent alert reference
// ("agent:<host ID>"), a Docker host, Swarm service or complete container ID,
// or the owner of a
// sub-resource reference (historySubResourceOwner). Names and hostnames never
// bind history, so a resource named like a system reference cannot capture
// its events. claimed reports that inventory answers to the reference,
// possibly ambiguously; an ambiguous or conflicting reference resolves to
// nothing and must not follow a retained binding.
func (rr *ResourceRegistry) resolveHistoryReference(ref string) (resourceID string, claimed bool) {
	if rr == nil {
		return "", false
	}
	rr.mu.RLock()
	defer rr.mu.RUnlock()
	return rr.resolveHistoryReferenceLocked(ref)
}

func (rr *ResourceRegistry) resolveHistoryReferenceLocked(ref string) (resourceID string, claimed bool) {
	resourceID, claimed, _ = rr.resolveAlertReferenceLocked(ref)
	return resourceID, claimed
}

// resolveAlertReferenceLocked is resolveHistoryReferenceLocked that also
// reports whether the reference names a component of the resource it resolves
// to (AlertResourceReference.Component). An agent's Unraid array reference
// ("agent:<host ID>/storage:<array>") names the array's storage itself.
func (rr *ResourceRegistry) resolveAlertReferenceLocked(ref string) (resourceID string, claimed, component bool) {
	ref = CanonicalResourceID(ref)
	if ref == "" {
		return "", false, false
	}
	if isDockerHistoryReference(ref) {
		resourceID = rr.dockerHistoryOwnerLocked(ref)
		return resourceID, resourceID != "", false
	}
	if isProxmoxPhysicalDiskAlertReference(ref) {
		// A device path is not durable identity (proxmoxDiskAlertOwner).
		return "", false, false
	}
	matches := rr.durableHistoryMatchesLocked(ref)
	if ownerRef, ownerType, ok := historySubResourceOwner(ref); ok && len(matches) == 0 {
		// The owner must resolve uniquely and have the expected type. An owner
		// reference that names an ambiguous or incompatible resource is a
		// conflict: the event keeps its own reference.
		owners := rr.durableHistoryMatchesLocked(ownerRef)
		for id := range owners {
			owner := rr.resources[id]
			if len(owners) != 1 || !historyOwnerTypeMatches(owner, ownerType) {
				return "", true, false
			}
			matches[id] = struct{}{}
		}
		component = !(strings.HasPrefix(ref, "agent:") && ownerType == ResourceTypeStorage)
	}
	if len(matches) != 1 {
		return "", len(matches) > 1, false
	}
	for id := range matches {
		resourceID = id
	}
	return resourceID, true, component
}

// durableHistoryMatchesLocked lists the resources that answer to a reference
// by durable identity.
func (rr *ResourceRegistry) durableHistoryMatchesLocked(ref string) map[string]struct{} {
	matches := make(map[string]struct{}, 1)
	if rr.resources[ref] != nil {
		matches[ref] = struct{}{}
		return matches
	}
	if id := rr.supersededResourceIDLocked(ref); rr.resources[id] != nil {
		matches[id] = struct{}{}
		return matches
	}
	for _, mapping := range rr.bySource {
		if id := mapping[ref]; rr.resources[id] != nil {
			matches[id] = struct{}{}
		}
	}
	if hostID, ok := strings.CutPrefix(ref, "agent:"); ok && hostID != "" && !strings.Contains(hostID, "/") {
		if id := rr.bySource[SourceAgent][hostID]; rr.resources[id] != nil {
			matches[id] = struct{}{}
		}
	}
	if instance, _, vmid, ok := ParseProxmoxGuestSourceID(ref); ok {
		for _, resourceType := range []ResourceType{ResourceTypeVM, ResourceTypeSystemContainer} {
			if id := rr.guestAtSlotLocked(resourceType, instance, vmid); rr.resources[id] != nil {
				matches[id] = struct{}{}
			}
		}
	}
	return matches
}

// pbsDatastoreStorageAlertOwnerLocked binds a PBS datastore's storage alert.
// Every storage alert carries storage.ID, and for a PBS datastore that is the
// poller's "pbs-<name>-<datastore>", which the registry no longer ingests as a
// resource (#1591). Such an alert resolved to nothing, and Patrol refused each
// check it started as "scope could not be resolved". The rule that bridges the
// ID to the datastore for operator state binds it here.
//
// It answers alert references only, after every durable identity failed to
// claim the reference. History keeps its own resolution: a history event for a
// removed resource whose source ID happens to read "pbs-a-main" must keep the
// binding it recorded, not move to a datastore "main" on PBS "a". A hyphenated
// reference that names two stores is claimed and binds neither. Only "pbs-"
// references pay the scan, and only over PBS sources.
func (rr *ResourceRegistry) pbsDatastoreStorageAlertOwnerLocked(ref string) (string, bool) {
	ref = CanonicalResourceID(ref)
	if !strings.HasPrefix(strings.ToLower(ref), "pbs-") {
		return "", false
	}
	key := canonicalIdentityFoldKey(ref)
	owner := ""
	for sourceID, resourceID := range rr.bySource[SourcePBS] {
		subject, ok := rr.pbsDatastoreStorageSubjectLocked(sourceID, rr.resources[resourceID])
		if !ok || canonicalIdentityFoldKey(subject) != key {
			continue
		}
		resourceID = rr.linkHoldTargetLocked(resourceID)
		if owner != "" && owner != resourceID {
			return "", true
		}
		owner = resourceID
	}
	return owner, owner != ""
}

// resourceHistoryIdentityWriter binds a source reference to the canonical
// resource of one event. It affects history lookup only, never operator state,
// action requests, approvals or execution identities.
type resourceHistoryIdentityWriter interface {
	RecordChangeWithSourceIdentity(change ResourceChange, sourceID string) error
	ResolveHistorySourceIdentity(sourceID string) (string, bool, error)
}

func (s *SQLiteResourceStore) ResolveHistorySourceIdentity(sourceID string) (string, bool, error) {
	var id string
	err := s.db.QueryRow(`SELECT canonical_id FROM resource_history_aliases WHERE source_id = ?`, sourceID).Scan(&id)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return id, err == nil, err
}

func (m *MemoryStore) ResolveHistorySourceIdentity(sourceID string) (string, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id, ok := m.historyAliases[sourceID]
	return id, ok, nil
}

func (s *SQLiteResourceStore) RecordChangeWithSourceIdentity(change ResourceChange, sourceID string) error {
	sourceID = CanonicalResourceID(sourceID)
	canonicalID := CanonicalResourceID(change.ResourceID)
	if sourceID == "" || canonicalID == "" || sourceID == canonicalID {
		return s.RecordChange(change)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin resource history identity: %w", err)
	}
	defer tx.Rollback()
	// Registry resolution is authoritative when available. Rebinding a source
	// reference affects subsequent history reads without rewriting past events.
	if _, err := tx.Exec(`INSERT INTO resource_history_aliases (source_id, canonical_id) VALUES (?, ?)
		ON CONFLICT(source_id) DO UPDATE SET canonical_id = excluded.canonical_id`, sourceID, canonicalID); err != nil {
		return fmt.Errorf("record resource history identity: %w", err)
	}
	if err := recordChangeSQL(tx, change, s.resourceChangesHasTimestamp); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *MemoryStore) RecordChangeWithSourceIdentity(change ResourceChange, sourceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.historyAliases == nil {
		m.historyAliases = make(map[string]string)
	}
	if sourceID = CanonicalResourceID(sourceID); sourceID != "" && sourceID != change.ResourceID {
		m.historyAliases[sourceID] = change.ResourceID
	}
	return m.recordChangeLocked(change)
}

// legacyHistoryBindWindow bounds how long an unresolved alert journal
// reference is retried. Inventory normally names a resource within a few poll
// cycles; a reference still unresolved after the window names a removed
// resource or a sub-resource and keeps its own history.
const legacyHistoryBindWindow = 30 * time.Minute

// legacyHistoryBinder exposes alert journal references that no history binding
// covers. Rows recorded before their reference resolved join canonical history
// through a binding; the rows themselves are never rewritten.
type legacyHistoryBinder interface {
	unboundHistoryReferences() ([]string, error)
	bindHistorySourceIdentities(bindings map[string]string) error
}

// legacyHistoryBackfill holds unbound references with their retry deadlines:
// those already journaled when the process started, and those RecordChange
// wrote before inventory could name their resource.
type legacyHistoryBackfill struct {
	mu      sync.Mutex
	loaded  bool
	pending map[string]time.Time
}

func (b *legacyHistoryBackfill) addLocked(ref string, now time.Time) {
	if b.pending == nil {
		b.pending = make(map[string]time.Time)
	}
	if _, ok := b.pending[ref]; !ok {
		b.pending[ref] = now.Add(legacyHistoryBindWindow)
	}
}

func (b *legacyHistoryBackfill) add(ref string, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.addLocked(ref, now)
}

// unboundHistoryReferences lists alert journal references without a binding.
// Docker container references and hostless service names are excluded: the
// store migration binds full container IDs, and names or shortened IDs must
// never bind. PVE disk alert references never bind either; their rows are
// owned row by row (proxmoxDiskAlertOwner).
func (s *SQLiteResourceStore) unboundHistoryReferences() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT canonical_id FROM resource_changes
		WHERE kind GLOB 'alert_*'
		AND canonical_id NOT IN (SELECT source_id FROM resource_history_aliases)
		ORDER BY canonical_id`)
	if err != nil {
		return nil, fmt.Errorf("read unbound resource history references: %w", err)
	}
	defer rows.Close()
	var refs []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return nil, err
		}
		if !isDockerNameHistoryReference(ref) && !isProxmoxPhysicalDiskAlertReference(ref) {
			refs = append(refs, ref)
		}
	}
	return refs, rows.Err()
}

func (s *SQLiteResourceStore) bindHistorySourceIdentities(bindings map[string]string) error {
	if len(bindings) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin resource history identities: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for sourceID, canonicalID := range bindings {
		if _, err := tx.Exec(`INSERT INTO resource_history_aliases (source_id, canonical_id) VALUES (?, ?)
			ON CONFLICT(source_id) DO UPDATE SET canonical_id = excluded.canonical_id`, sourceID, canonicalID); err != nil {
			return fmt.Errorf("bind resource history identity: %w", err)
		}
	}
	return tx.Commit()
}

// bindLegacyHistory binds the pending references a published registry
// generation resolves, with the same rules as RecordChange. The journal is
// scanned once per process; later references arrive from RecordChange.
func (a *MonitorAdapter) bindLegacyHistory(registry *ResourceRegistry, now time.Time) {
	binder, ok := registry.store.(legacyHistoryBinder)
	if !ok {
		return
	}
	backfill := &a.legacyHistory
	backfill.mu.Lock()
	defer backfill.mu.Unlock()
	if !backfill.loaded {
		refs, err := binder.unboundHistoryReferences()
		if err != nil {
			log.Printf("unifiedresources: %v", err)
			return
		}
		backfill.loaded = true
		for _, ref := range refs {
			backfill.addLocked(ref, now)
		}
	}
	if len(backfill.pending) == 0 {
		return
	}
	bindings := make(map[string]string)
	var settled []string
	for ref, deadline := range backfill.pending {
		if resolvedID, _ := registry.resolveHistoryReference(ref); resolvedID != "" {
			if resolvedID != ref {
				bindings[ref] = resolvedID
			}
			settled = append(settled, ref)
		} else if !now.Before(deadline) {
			delete(backfill.pending, ref)
		}
	}
	if err := binder.bindHistorySourceIdentities(bindings); err != nil {
		log.Printf("unifiedresources: %v", err)
		return
	}
	for _, ref := range settled {
		delete(backfill.pending, ref)
	}
	if len(bindings) > 0 {
		log.Printf("unifiedresources: bound %d alert history references to canonical resources", len(bindings))
	}
}

// migrateResourceHistoryAliases adds an index for exact legacy Docker event
// identities, including resources already removed from live inventory. The
// event rows and all authority-bearing tables remain unchanged.
func (s *SQLiteResourceStore) migrateResourceHistoryAliases() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS resource_history_aliases (
		source_id TEXT PRIMARY KEY, canonical_id TEXT NOT NULL);
		CREATE INDEX IF NOT EXISTS idx_resource_history_aliases_canonical ON resource_history_aliases(canonical_id);`); err != nil {
		return fmt.Errorf("initialize resource history identities: %w", err)
	}
	rows, err := s.db.Query(`SELECT DISTINCT canonical_id FROM resource_changes WHERE canonical_id GLOB 'docker:*'`)
	if err != nil {
		return fmt.Errorf("read legacy resource history identities: %w", err)
	}
	aliases := make(map[string]string)
	for rows.Next() {
		var sourceID string
		if err := rows.Scan(&sourceID); err != nil {
			rows.Close()
			return err
		}
		if _, canonicalID, ok := legacyDockerHistoryIdentity(sourceID); ok {
			aliases[sourceID] = canonicalID
		}
	}
	readErr := rows.Err()
	rows.Close() // The store has one connection. Release it before writing.
	if readErr != nil {
		return readErr
	}
	for sourceID, canonicalID := range aliases {
		if _, err := s.db.Exec(`INSERT OR IGNORE INTO resource_history_aliases (source_id, canonical_id) VALUES (?, ?)`, sourceID, canonicalID); err != nil {
			return fmt.Errorf("index legacy resource history identity: %w", err)
		}
	}
	return nil
}

// expandHistoryAliases reads persisted identity bindings each time so separate
// monitor, API and Assistant store handles see new bindings immediately. The
// indexed traversal is restricted to the requested identities, not the fleet.
func (s *SQLiteResourceStore) expandHistoryAliases(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return ids, nil
	}
	if s.resourceChangesMissingAliasTable && s.resourceChangesMissingSuccessionTable {
		return append([]string(nil), ids...), nil
	}
	seeds := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		seeds[i], args[i] = "(?)", id
	}
	var unions []string
	if !s.resourceChangesMissingAliasTable {
		unions = append(unions,
			"UNION SELECT a.canonical_id FROM resource_history_aliases a JOIN history_ids h ON a.source_id = h.id",
			"UNION SELECT a.source_id FROM resource_history_aliases a JOIN history_ids h ON a.canonical_id = h.id",
		)
	}
	if !s.resourceChangesMissingSuccessionTable {
		unions = append(unions,
			"UNION SELECT s.old_canonical_id FROM canonical_id_successions s JOIN history_ids h ON s.new_canonical_id = h.id",
		)
	}
	rows, err := s.db.Query(`WITH RECURSIVE history_ids(id) AS (
		VALUES `+strings.Join(seeds, ",")+`
		`+strings.Join(unions, "\n\t\t")+`
	) SELECT id FROM history_ids`, args...)
	if err != nil {
		return nil, fmt.Errorf("read resource history identities: %w", err)
	}
	defer rows.Close()
	var expanded []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		expanded = append(expanded, id)
	}
	return expanded, rows.Err()
}
