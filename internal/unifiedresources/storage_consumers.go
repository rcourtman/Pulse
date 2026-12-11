package unifiedresources

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

const maxStorageTopConsumers = 5

type storageConsumerIndexKey struct {
	instance string
	name     string
}

type storageConsumerIndex struct {
	byName map[storageConsumerIndexKey][]*Resource
	byPath map[string][]*Resource
}

type storageConsumerSummary struct {
	ResourceID   string
	ResourceType ResourceType
	Name         string
	DiskCount    int
}

type sourceOwnedStorageConsumers struct {
	ConsumerCount int
	ConsumerTypes []string
	TopConsumers  []StorageConsumerMeta
}

type pbsDatastoreIndexKey struct {
	instance string
	name     string
}

type pbsBackupWorkloadIndex map[models.PBSGuestRef][]*Resource

// pbsGuestBackup is what the rollups need from settled PBS snapshots for one
// (instance, datastore, guest) tuple. Aggregating by tuple with a snapshot
// count spares each registry both file lists and per-snapshot duplicates while
// preserving exact TopConsumers disk/backup counts.
type pbsGuestBackup struct {
	instance  string
	datastore string
	guest     models.PBSGuestRef
	count     int
}

type pbsGuestBackupKey struct {
	instance  string
	datastore string
	guest     models.PBSGuestRef
}

func pbsGuestBackupsOf(snapshot models.StateSnapshot) []pbsGuestBackup {
	var indexByKey map[pbsGuestBackupKey]int
	var backups []pbsGuestBackup
	for i, guest := range snapshot.PBSBackupGuests {
		if indexByKey == nil {
			indexByKey = make(map[pbsGuestBackupKey]int, 32)
			backups = make([]pbsGuestBackup, 0, 32)
		}
		key := pbsGuestBackupKey{
			instance:  snapshot.PBSBackups[i].Instance,
			datastore: snapshot.PBSBackups[i].Datastore,
			guest:     guest,
		}
		if idx, exists := indexByKey[key]; exists {
			backups[idx].count++
			continue
		}
		indexByKey[key] = len(backups)
		backups = append(backups, pbsGuestBackup{
			instance:  key.instance,
			datastore: key.datastore,
			guest:     key.guest,
			count:     1,
		})
	}
	return backups
}

func (rr *ResourceRegistry) refreshStorageConsumersLocked() {
	sourceOwned := preserveSourceOwnedStorageConsumers(rr.resources, rr.pbsBackupsRead)
	for _, resource := range rr.resources {
		if resource.Storage == nil {
			continue
		}
		resource.Storage.ConsumerCount = 0
		resource.Storage.ConsumerTypes = nil
		resource.Storage.TopConsumers = nil
	}

	consumersByStorage := make(map[string]map[string]*storageConsumerSummary)

	proxmoxIndex := buildStorageConsumerIndex(rr.resources)
	if len(proxmoxIndex.byName) > 0 || len(proxmoxIndex.byPath) > 0 {
		addProxmoxStorageConsumers(consumersByStorage, rr.resources, proxmoxIndex)
	}

	addVMwareStorageConsumers(consumersByStorage, rr.resources)
	rr.addPBSStorageConsumersLocked(consumersByStorage)
	applyStorageConsumers(rr.resources, consumersByStorage)
	applySourceOwnedStorageConsumers(rr.resources, sourceOwned)
}

func preserveSourceOwnedStorageConsumers(resources map[string]*Resource, pbsBackupsRead bool) map[string]sourceOwnedStorageConsumers {
	preserved := make(map[string]sourceOwnedStorageConsumers)
	for id, resource := range resources {
		if resource == nil || resource.Storage == nil {
			continue
		}
		// A PBS datastore's consumers come from backups, which a registry seeded
		// from resources never read, so its seed holds the only answer.
		if !hasDataSource(resource.Sources, SourceVMware) && (pbsBackupsRead || !isPBSDatastoreResource(resource)) {
			continue
		}
		if resource.Storage.ConsumerCount <= 0 && len(resource.Storage.ConsumerTypes) == 0 && len(resource.Storage.TopConsumers) == 0 {
			continue
		}
		preserved[id] = sourceOwnedStorageConsumers{
			ConsumerCount: resource.Storage.ConsumerCount,
			ConsumerTypes: cloneStringSlice(resource.Storage.ConsumerTypes),
			TopConsumers:  cloneStorageConsumerMetaSlice(resource.Storage.TopConsumers),
		}
	}
	return preserved
}

func applySourceOwnedStorageConsumers(resources map[string]*Resource, preserved map[string]sourceOwnedStorageConsumers) {
	for id, sourceOwned := range preserved {
		resource := resources[id]
		if resource == nil || resource.Storage == nil {
			continue
		}
		if resource.Storage.ConsumerCount > 0 || len(resource.Storage.ConsumerTypes) > 0 || len(resource.Storage.TopConsumers) > 0 {
			continue
		}
		resource.Storage.ConsumerCount = sourceOwned.ConsumerCount
		resource.Storage.ConsumerTypes = cloneStringSlice(sourceOwned.ConsumerTypes)
		resource.Storage.TopConsumers = cloneStorageConsumerMetaSlice(sourceOwned.TopConsumers)
	}
}

func addProxmoxStorageConsumers(consumersByStorage map[string]map[string]*storageConsumerSummary, resources map[string]*Resource, index storageConsumerIndex) {
	for _, resource := range resources {
		if !isStorageConsumerResource(resource) {
			continue
		}
		matches := matchStorageConsumers(resource, index)
		for storageID, diskCount := range matches {
			addStorageConsumerSummary(consumersByStorage, storageID, resource, diskCount)
		}
	}
}

func addVMwareStorageConsumers(consumersByStorage map[string]map[string]*storageConsumerSummary, resources map[string]*Resource) {
	type vmwareDatastoreKey struct {
		connectionID string
		key          string
	}
	byObjectID := make(map[vmwareDatastoreKey]*Resource)
	byName := make(map[vmwareDatastoreKey][]*Resource)
	for _, resource := range resources {
		if resource == nil || resource.Type != ResourceTypeStorage || resource.Storage == nil || resource.VMware == nil {
			continue
		}
		connID := strings.TrimSpace(resource.VMware.ConnectionID)
		if moID := strings.TrimSpace(resource.VMware.ManagedObjectID); moID != "" {
			byObjectID[vmwareDatastoreKey{connectionID: connID, key: moID}] = resource
		}
		if name := strings.ToLower(strings.TrimSpace(resource.Name)); name != "" {
			k := vmwareDatastoreKey{connectionID: connID, key: name}
			byName[k] = append(byName[k], resource)
		}
	}
	if len(byObjectID) == 0 && len(byName) == 0 {
		return
	}
	for _, resource := range resources {
		if resource == nil || resource.Type != ResourceTypeVM || resource.VMware == nil {
			continue
		}
		connID := strings.TrimSpace(resource.VMware.ConnectionID)
		matched := make(map[string]struct{})
		for _, dsID := range resource.VMware.DatastoreIDs {
			dsID = strings.TrimSpace(dsID)
			if dsID == "" {
				continue
			}
			if ds := byObjectID[vmwareDatastoreKey{connectionID: connID, key: dsID}]; ds != nil {
				matched[ds.ID] = struct{}{}
			}
		}
		if len(matched) == 0 {
			for _, dsName := range resource.VMware.DatastoreNames {
				dsName = strings.ToLower(strings.TrimSpace(dsName))
				if dsName == "" {
					continue
				}
				if matches := byName[vmwareDatastoreKey{connectionID: connID, key: dsName}]; len(matches) == 1 {
					matched[matches[0].ID] = struct{}{}
				}
			}
		}
		for storageID := range matched {
			addStorageConsumerSummary(consumersByStorage, storageID, resource, 1)
		}
	}
}

func (rr *ResourceRegistry) addPBSStorageConsumersLocked(consumersByStorage map[string]map[string]*storageConsumerSummary) {
	if len(rr.pbsBackups) == 0 {
		return
	}

	datastoreIndex := buildPBSDatastoreIndex(rr.resources)
	workloadIndex := buildPBSBackupWorkloadIndex(rr.resources)
	if len(datastoreIndex) == 0 || len(workloadIndex) == 0 {
		return
	}

	for _, backup := range rr.pbsBackups {
		datastore := selectPBSDatastoreResource(datastoreIndex, backup.instance, backup.datastore)
		if datastore == nil {
			continue
		}
		workload := rr.resolvePBSBackupWorkloadLocked(workloadIndex, backup.guest)
		if workload == nil {
			continue
		}
		count := backup.count
		if count <= 0 {
			count = 1
		}
		addStorageConsumerSummary(consumersByStorage, datastore.ID, workload, count)
	}
}

func addStorageConsumerSummary(consumersByStorage map[string]map[string]*storageConsumerSummary, storageID string, resource *Resource, count int) {
	if count <= 0 || resource == nil || strings.TrimSpace(storageID) == "" {
		return
	}

	storageConsumers := consumersByStorage[storageID]
	if storageConsumers == nil {
		storageConsumers = make(map[string]*storageConsumerSummary)
		consumersByStorage[storageID] = storageConsumers
	}

	summary := storageConsumers[resource.ID]
	if summary == nil {
		summary = &storageConsumerSummary{
			ResourceID:   resource.ID,
			ResourceType: resource.Type,
			Name:         strings.TrimSpace(resource.Name),
		}
		storageConsumers[resource.ID] = summary
	}
	summary.DiskCount += count
}

func applyStorageConsumers(resources map[string]*Resource, consumersByStorage map[string]map[string]*storageConsumerSummary) {
	for storageID, storageConsumers := range consumersByStorage {
		resource := resources[storageID]
		if resource == nil || resource.Storage == nil {
			continue
		}

		topConsumers := make([]StorageConsumerMeta, 0, len(storageConsumers))
		consumerTypes := make([]string, 0, len(storageConsumers))
		for _, consumer := range storageConsumers {
			topConsumers = append(topConsumers, StorageConsumerMeta{
				ResourceID:   consumer.ResourceID,
				ResourceType: consumer.ResourceType,
				Name:         consumer.Name,
				DiskCount:    consumer.DiskCount,
			})
			consumerTypes = append(consumerTypes, string(consumer.ResourceType))
		}

		sort.Slice(topConsumers, func(i, j int) bool {
			if topConsumers[i].DiskCount != topConsumers[j].DiskCount {
				return topConsumers[i].DiskCount > topConsumers[j].DiskCount
			}
			if topConsumers[i].ResourceType != topConsumers[j].ResourceType {
				return topConsumers[i].ResourceType < topConsumers[j].ResourceType
			}
			if topConsumers[i].Name != topConsumers[j].Name {
				return topConsumers[i].Name < topConsumers[j].Name
			}
			return topConsumers[i].ResourceID < topConsumers[j].ResourceID
		})
		if len(topConsumers) > maxStorageTopConsumers {
			topConsumers = topConsumers[:maxStorageTopConsumers]
		}

		resource.Storage.ConsumerCount = len(storageConsumers)
		resource.Storage.ConsumerTypes = uniqueStrings(consumerTypes)
		sort.Strings(resource.Storage.ConsumerTypes)
		resource.Storage.TopConsumers = topConsumers
	}
}

func buildStorageConsumerIndex(resources map[string]*Resource) storageConsumerIndex {
	index := storageConsumerIndex{
		byName: make(map[storageConsumerIndexKey][]*Resource),
		byPath: make(map[string][]*Resource),
	}

	for _, resource := range resources {
		if resource == nil || resource.Type != ResourceTypeStorage || resource.Storage == nil || resource.Proxmox == nil {
			continue
		}
		if !hasDataSource(resource.Sources, SourceProxmox) {
			continue
		}

		instance := strings.TrimSpace(resource.Proxmox.Instance)
		if instance == "" {
			continue
		}

		for _, name := range storageLookupNames(resource) {
			key := storageConsumerIndexKey{
				instance: instance,
				name:     normalizeStorageLookupName(name),
			}
			if key.name == "" {
				continue
			}
			index.byName[key] = append(index.byName[key], resource)
		}

		path := normalizeStoragePath(resource.Storage.Path)
		if path != "" {
			index.byPath[instance] = append(index.byPath[instance], resource)
		}
	}

	return index
}

func buildPBSDatastoreIndex(resources map[string]*Resource) map[pbsDatastoreIndexKey][]*Resource {
	index := make(map[pbsDatastoreIndexKey][]*Resource)
	for _, resource := range resources {
		if !isPBSDatastoreResource(resource) {
			continue
		}
		datastoreName := normalizePBSLookupName(resource.Name)
		if datastoreName == "" {
			continue
		}
		for _, alias := range pbsDatastoreInstanceAliases(resource, resources) {
			key := pbsDatastoreIndexKey{
				instance: normalizePBSLookupName(alias),
				name:     datastoreName,
			}
			if key.instance == "" {
				continue
			}
			index[key] = append(index[key], resource)
		}
	}
	return index
}

func buildPBSBackupWorkloadIndex(resources map[string]*Resource) pbsBackupWorkloadIndex {
	index := make(pbsBackupWorkloadIndex)
	for _, resource := range resources {
		if resource == nil || resource.Proxmox == nil || resource.Proxmox.VMID <= 0 {
			continue
		}
		backupType := ""
		switch resource.Type {
		case ResourceTypeVM:
			backupType = "vm"
		case ResourceTypeSystemContainer:
			backupType = "ct"
		default:
			continue
		}
		guest := models.PBSGuestRef{
			Instance:   strings.TrimSpace(resource.Proxmox.Instance),
			BackupType: backupType,
			VMID:       resource.Proxmox.VMID,
		}
		index[guest] = append(index[guest], resource)
	}
	return index
}

func isStorageConsumerResource(resource *Resource) bool {
	if resource == nil || resource.Proxmox == nil {
		return false
	}
	switch resource.Type {
	case ResourceTypeVM, ResourceTypeSystemContainer:
		return true
	default:
		return false
	}
}

func isPBSDatastoreResource(resource *Resource) bool {
	return resource != nil &&
		resource.Type == ResourceTypeStorage &&
		resource.Storage != nil &&
		strings.EqualFold(strings.TrimSpace(resource.Storage.Platform), "pbs") &&
		strings.EqualFold(strings.TrimSpace(resource.Storage.Topology), "datastore")
}

func matchStorageConsumers(resource *Resource, index storageConsumerIndex) map[string]int {
	instance := strings.TrimSpace(resource.Proxmox.Instance)
	if instance == "" {
		return nil
	}

	matches := make(map[string]int)
	for _, disk := range resource.Proxmox.Disks {
		device := strings.TrimSpace(disk.Device)
		if device == "" {
			continue
		}

		if storageName := proxmoxStorageNameFromDevice(device); storageName != "" {
			candidates := index.byName[storageConsumerIndexKey{
				instance: instance,
				name:     normalizeStorageLookupName(storageName),
			}]
			if candidate := selectStorageConsumerCandidate(candidates, resource.Proxmox.NodeName); candidate != nil {
				matches[candidate.ID]++
				continue
			}
		}

		if candidate := selectStorageConsumerPathCandidate(index.byPath[instance], resource.Proxmox.NodeName, device); candidate != nil {
			matches[candidate.ID]++
		}
	}

	return matches
}

func pbsDatastoreInstanceAliases(resource *Resource, resources map[string]*Resource) []string {
	if resource == nil {
		return nil
	}
	aliases := []string{resource.Name}
	if resource.ParentID != nil {
		if parent := resources[strings.TrimSpace(*resource.ParentID)]; parent != nil {
			aliases = append(aliases, parent.Name)
			if parent.PBS != nil {
				aliases = append(aliases, parent.PBS.InstanceID, parent.PBS.Hostname)
			}
		}
	}
	return uniqueStrings(aliases)
}

func selectPBSDatastoreResource(index map[pbsDatastoreIndexKey][]*Resource, instance, datastore string) *Resource {
	key := pbsDatastoreIndexKey{
		instance: normalizePBSLookupName(instance),
		name:     normalizePBSLookupName(datastore),
	}
	if key.instance == "" || key.name == "" {
		return nil
	}
	candidates := index[key]
	if len(candidates) != 1 {
		return nil
	}
	return candidates[0]
}

// resolvePBSBackupWorkloadLocked finds the resource for the guest the attribution
// rule named. It decides nothing itself.
func (rr *ResourceRegistry) resolvePBSBackupWorkloadLocked(index pbsBackupWorkloadIndex, guest models.PBSGuestRef) *Resource {
	switch candidates := index[guest]; len(candidates) {
	case 0:
	case 1:
		return candidates[0]
	default:
		return nil
	}
	// An operator link can fold this guest into another guest's row, which keeps
	// only its own Proxmox facet. The link fold still names the folded guest.
	resourceType := ResourceTypeVM
	if guest.BackupType == "ct" {
		resourceType = ResourceTypeSystemContainer
	}
	holderID, _ := rr.linkFoldHolderLocked(ProxmoxGuestCanonicalID(resourceType, guest.Instance, guest.VMID))
	if holder := rr.resources[holderID]; isStorageConsumerResource(holder) {
		return holder
	}
	return nil
}

func normalizePBSLookupName(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func selectStorageConsumerCandidate(candidates []*Resource, guestNode string) *Resource {
	filtered := filterStorageCandidatesForNode(candidates, guestNode)
	if len(filtered) == 1 {
		return filtered[0]
	}
	return nil
}

func selectStorageConsumerPathCandidate(candidates []*Resource, guestNode, device string) *Resource {
	devicePath := normalizeStoragePath(device)
	if devicePath == "" {
		return nil
	}

	filtered := filterStorageCandidatesForNode(candidates, guestNode)
	bestLength := 0
	var matched *Resource
	for _, candidate := range filtered {
		path := normalizeStoragePath(candidate.Storage.Path)
		if !storagePathMatchesDevice(path, devicePath) {
			continue
		}
		if len(path) < bestLength {
			continue
		}
		if len(path) == bestLength {
			if matched != nil && matched.ID != candidate.ID {
				matched = nil
			}
			continue
		}
		bestLength = len(path)
		matched = candidate
	}
	return matched
}

func filterStorageCandidatesForNode(candidates []*Resource, guestNode string) []*Resource {
	if len(candidates) == 0 {
		return nil
	}
	filtered := make([]*Resource, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		if candidate == nil || candidate.Storage == nil || candidate.Proxmox == nil {
			continue
		}
		if !storageSupportsNode(candidate, guestNode) {
			continue
		}
		if _, ok := seen[candidate.ID]; ok {
			continue
		}
		seen[candidate.ID] = struct{}{}
		filtered = append(filtered, candidate)
	}
	return filtered
}

func storageSupportsNode(resource *Resource, guestNode string) bool {
	node := normalizeStorageNodeName(guestNode)
	if node == "" {
		return true
	}
	if resource == nil || resource.Storage == nil || resource.Proxmox == nil {
		return false
	}
	if normalizeStorageNodeName(resource.Proxmox.NodeName) == node {
		return true
	}
	for _, candidate := range resource.Storage.Nodes {
		if normalizeStorageNodeName(candidate) == node {
			return true
		}
	}
	return resource.Storage.Shared
}

func storageLookupNames(resource *Resource) []string {
	if resource == nil {
		return nil
	}
	names := []string{
		resource.Name,
	}
	if resource.Storage != nil {
		names = append(names, resource.Storage.Type, resource.Storage.Content)
	}
	return uniqueStrings(names)
}

func proxmoxStorageNameFromDevice(device string) string {
	device = strings.TrimSpace(device)
	if device == "" {
		return ""
	}
	if idx := strings.IndexRune(device, ':'); idx > 0 {
		return device[:idx]
	}
	return ""
}

func normalizeStorageLookupName(name string) string {
	name = strings.TrimSpace(strings.ToLower(name))
	if name == "" {
		return ""
	}
	return strings.Trim(name, "/")
}

func normalizeStoragePath(path string) string {
	path = filepath.Clean(strings.TrimSpace(path))
	if path == "." {
		return ""
	}
	return path
}

func storagePathMatchesDevice(storagePath, devicePath string) bool {
	if storagePath == "" || devicePath == "" {
		return false
	}
	if devicePath == storagePath {
		return true
	}
	return strings.HasPrefix(devicePath, storagePath+"/")
}

func normalizeStorageNodeName(name string) string {
	name = strings.TrimSpace(strings.ToLower(name))
	name = strings.TrimSuffix(name, ".local")
	return name
}
