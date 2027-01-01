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

type storageResourceBucket struct {
	first *Resource
	extra []*Resource
}

func (b *storageResourceBucket) add(r *Resource) {
	if r == nil {
		return
	}
	if b.first == nil {
		b.first = r
		return
	}
	b.extra = append(b.extra, r)
}

func (b storageResourceBucket) count() int {
	if b.first == nil {
		return 0
	}
	return 1 + len(b.extra)
}

func (b storageResourceBucket) at(i int) *Resource {
	if i == 0 {
		return b.first
	}
	return b.extra[i-1]
}

type storageConsumerIndex struct {
	byName map[storageConsumerIndexKey]storageResourceBucket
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
	ConsumerIDs   []string
	TopConsumers  []StorageConsumerMeta
}

type pbsDatastoreIndexKey struct {
	instance string
	name     string
}

type pbsBackupWorkloadIndex map[models.PBSGuestRef]storageResourceBucket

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
		resource.Storage.ConsumerIDs = nil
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
		if resource.Storage.ConsumerCount <= 0 &&
			len(resource.Storage.ConsumerTypes) == 0 &&
			len(resource.Storage.ConsumerIDs) == 0 &&
			len(resource.Storage.TopConsumers) == 0 {
			continue
		}
		preserved[id] = sourceOwnedStorageConsumers{
			ConsumerCount: resource.Storage.ConsumerCount,
			ConsumerTypes: cloneStringSlice(resource.Storage.ConsumerTypes),
			ConsumerIDs:   cloneStringSlice(resource.Storage.ConsumerIDs),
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
		if resource.Storage.ConsumerCount > 0 ||
			len(resource.Storage.ConsumerTypes) > 0 ||
			len(resource.Storage.ConsumerIDs) > 0 ||
			len(resource.Storage.TopConsumers) > 0 {
			continue
		}
		resource.Storage.ConsumerCount = sourceOwned.ConsumerCount
		resource.Storage.ConsumerTypes = cloneStringSlice(sourceOwned.ConsumerTypes)
		resource.Storage.ConsumerIDs = cloneStringSlice(sourceOwned.ConsumerIDs)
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
	if len(datastoreIndex) == 0 {
		return
	}
	workloadIndex := buildPBSBackupWorkloadIndex(rr.resources)
	if len(workloadIndex) == 0 {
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
		consumerIDs := make([]string, 0, len(topConsumers))
		for _, consumer := range topConsumers {
			if id := strings.TrimSpace(consumer.ResourceID); id != "" {
				consumerIDs = append(consumerIDs, id)
			}
		}
		if len(consumerIDs) == 0 {
			consumerIDs = nil
		}
		if len(topConsumers) > maxStorageTopConsumers {
			topConsumers = topConsumers[:maxStorageTopConsumers]
		}

		resource.Storage.ConsumerCount = len(storageConsumers)
		resource.Storage.ConsumerTypes = uniqueStrings(consumerTypes)
		sort.Strings(resource.Storage.ConsumerTypes)
		resource.Storage.ConsumerIDs = consumerIDs
		resource.Storage.TopConsumers = topConsumers
	}
}

func buildStorageConsumerIndex(resources map[string]*Resource) storageConsumerIndex {
	index := storageConsumerIndex{
		byName: make(map[storageConsumerIndexKey]storageResourceBucket),
		byPath: make(map[string][]*Resource),
	}

	var nameBuf [3]string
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

		for _, name := range appendStorageLookupNames(nameBuf[:0], resource) {
			key := storageConsumerIndexKey{
				instance: instance,
				name:     normalizeStorageLookupName(name),
			}
			if key.name == "" {
				continue
			}
			b := index.byName[key]
			b.add(resource)
			index.byName[key] = b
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
		b := index[guest]
		b.add(resource)
		index[guest] = b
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

// proxmoxGuestVolumes lists what backs a guest's disks. A container's disks name
// their volumes. A VM's disks are the filesystems its guest agent reported, so
// its volumes come from its Proxmox configuration.
func proxmoxGuestVolumes(guest *ProxmoxData) []string {
	if len(guest.DiskVolumes) > 0 {
		return guest.DiskVolumes
	}
	volumes := make([]string, 0, len(guest.Disks))
	for _, disk := range guest.Disks {
		volumes = append(volumes, disk.Device)
	}
	return volumes
}

func matchStorageConsumers(resource *Resource, index storageConsumerIndex) map[string]int {
	instance := strings.TrimSpace(resource.Proxmox.Instance)
	if instance == "" {
		return nil
	}

	var matches map[string]int
	for _, device := range proxmoxGuestVolumes(resource.Proxmox) {
		device = strings.TrimSpace(device)
		if device == "" {
			continue
		}

		if storageName := proxmoxStorageNameFromDevice(device); storageName != "" {
			candidates := index.byName[storageConsumerIndexKey{
				instance: instance,
				name:     normalizeStorageLookupName(storageName),
			}]
			if candidate := selectStorageConsumerCandidateFromBucket(candidates, resource.Proxmox.NodeName); candidate != nil {
				if matches == nil {
					matches = make(map[string]int, 2)
				}
				matches[candidate.ID]++
				continue
			}
		}

		if candidate := selectStorageConsumerPathCandidate(index.byPath[instance], resource.Proxmox.NodeName, device); candidate != nil {
			if matches == nil {
				matches = make(map[string]int, 2)
			}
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
	switch bucket := index[guest]; bucket.count() {
	case 0:
	case 1:
		return bucket.first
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

func selectStorageConsumerCandidateFromBucket(bucket storageResourceBucket, guestNode string) *Resource {
	n := bucket.count()
	if n == 0 {
		return nil
	}
	if n == 1 {
		c := bucket.first
		if c != nil && c.Storage != nil && c.Proxmox != nil && storageSupportsNode(c, guestNode) {
			return c
		}
		return nil
	}
	var matched *Resource
	for i := 0; i < n; i++ {
		c := bucket.at(i)
		if c == nil || c.Storage == nil || c.Proxmox == nil || !storageSupportsNode(c, guestNode) {
			continue
		}
		if matched == nil {
			matched = c
			continue
		}
		if matched.ID != c.ID {
			return nil
		}
	}
	return matched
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

func appendStorageLookupNames(dst []string, resource *Resource) []string {
	if resource == nil {
		return dst
	}
	var raw [3]string
	n := 1
	raw[0] = resource.Name
	if resource.Storage != nil {
		raw[1] = resource.Storage.Type
		raw[2] = resource.Storage.Content
		n = 3
	}
	for i := 0; i < n; i++ {
		trimmed := strings.TrimSpace(raw[i])
		if trimmed == "" {
			continue
		}
		dup := false
		for _, existing := range dst {
			if existing == trimmed {
				dup = true
				break
			}
		}
		if !dup {
			dst = append(dst, trimmed)
		}
	}
	return dst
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
