package unifiedresources

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// --- storage_consumers.go helpers ---

// --- proxmoxStorageNameFromDevice ---

func TestProxmoxStorageNameFromDevice(t *testing.T) {
	t.Parallel()
	tests := []struct {
		device   string
		expected string
	}{
		{"local-lvm:vm-100-disk-0", "local-lvm"},
		{"ceph-storage:vm-200-disk-1", "ceph-storage"},
		{"nocolon", ""},
		{"", ""},
		{"  ", ""},
		{":leadingcolon", ""},
	}
	for _, tt := range tests {
		got := proxmoxStorageNameFromDevice(tt.device)
		if got != tt.expected {
			t.Errorf("proxmoxStorageNameFromDevice(%q) = %q, want %q", tt.device, got, tt.expected)
		}
	}
}

// --- normalizeStorageLookupName ---

func TestNormalizeStorageLookupName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input    string
		expected string
	}{
		{"Local-LVM", "local-lvm"},
		{"  /nfs-share/ ", "nfs-share"},
		{"", ""},
		{"  ", ""},
		{"already-lower", "already-lower"},
	}
	for _, tt := range tests {
		got := normalizeStorageLookupName(tt.input)
		if got != tt.expected {
			t.Errorf("normalizeStorageLookupName(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}

// --- normalizeStoragePath ---

func TestNormalizeStoragePath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input    string
		expected string
	}{
		{"/mnt/pve/storage", "/mnt/pve/storage"},
		{" /mnt/pve/storage/ ", "/mnt/pve/storage"},
		{"", ""},
		{"  ", ""},
		{".", ""},
		{"/mnt/../mnt/pve", "/mnt/pve"},
	}
	for _, tt := range tests {
		got := normalizeStoragePath(tt.input)
		if got != tt.expected {
			t.Errorf("normalizeStoragePath(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}

// --- storagePathMatchesDevice ---

func TestStoragePathMatchesDevice(t *testing.T) {
	t.Parallel()
	tests := []struct {
		storagePath string
		devicePath  string
		expected    bool
	}{
		{"/mnt/pve/storage", "/mnt/pve/storage", true},
		{"/mnt/pve/storage", "/mnt/pve/storage/images/vm-100-disk-0", true},
		{"/mnt/pve/storage", "/mnt/pve/storagex", false},
		{"/mnt/pve/storage", "/mnt/pve/other", false},
		{"", "/mnt/pve/storage", false},
		{"/mnt/pve/storage", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got := storagePathMatchesDevice(tt.storagePath, tt.devicePath)
		if got != tt.expected {
			t.Errorf("storagePathMatchesDevice(%q, %q) = %v, want %v", tt.storagePath, tt.devicePath, got, tt.expected)
		}
	}
}

// --- normalizeStorageNodeName ---

func TestNormalizeStorageNodeName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input    string
		expected string
	}{
		{"Node1", "node1"},
		{"  PVE-Host.local ", "pve-host"},
		{"pve-host.local", "pve-host"},
		{"already-clean", "already-clean"},
		{"", ""},
	}
	for _, tt := range tests {
		got := normalizeStorageNodeName(tt.input)
		if got != tt.expected {
			t.Errorf("normalizeStorageNodeName(%q) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}

// --- storageSupportsNode ---

func TestStorageSupportsNode_EmptyGuestNode(t *testing.T) {
	t.Parallel()
	resource := &Resource{
		Storage: &StorageMeta{},
		Proxmox: &ProxmoxData{},
	}
	// Empty guest node means any storage matches.
	if !storageSupportsNode(resource, "") {
		t.Error("empty guest node should match any storage")
	}
}

func TestStorageSupportsNode_MatchByNodeName(t *testing.T) {
	t.Parallel()
	resource := &Resource{
		Storage: &StorageMeta{},
		Proxmox: &ProxmoxData{NodeName: "pve-node1"},
	}
	if !storageSupportsNode(resource, "PVE-Node1") {
		t.Error("should match storage by proxmox node name (case-insensitive)")
	}
}

func TestStorageSupportsNode_MatchByNodesList(t *testing.T) {
	t.Parallel()
	resource := &Resource{
		Storage: &StorageMeta{Nodes: []string{"node1", "node2", "node3"}},
		Proxmox: &ProxmoxData{NodeName: "other-node"},
	}
	if !storageSupportsNode(resource, "Node2") {
		t.Error("should match when guest node is in storage's node list")
	}
}

func TestStorageSupportsNode_SharedStorageMatchesAny(t *testing.T) {
	t.Parallel()
	resource := &Resource{
		Storage: &StorageMeta{Shared: true},
		Proxmox: &ProxmoxData{NodeName: "node-a"},
	}
	if !storageSupportsNode(resource, "different-node") {
		t.Error("shared storage should match any node")
	}
}

func TestStorageSupportsNode_NoMatch(t *testing.T) {
	t.Parallel()
	resource := &Resource{
		Storage: &StorageMeta{Nodes: []string{"node1"}},
		Proxmox: &ProxmoxData{NodeName: "node-a"},
	}
	if storageSupportsNode(resource, "unrelated-node") {
		t.Error("should not match unrelated node on non-shared storage")
	}
}

func TestStorageSupportsNode_NilResource(t *testing.T) {
	t.Parallel()
	if storageSupportsNode(nil, "node1") {
		t.Error("nil resource should not support any node")
	}
}

func TestStorageSupportsNode_DotLocalSuffix(t *testing.T) {
	t.Parallel()
	resource := &Resource{
		Storage: &StorageMeta{},
		Proxmox: &ProxmoxData{NodeName: "pve-host.local"},
	}
	if !storageSupportsNode(resource, "pve-host") {
		t.Error("should match with .local suffix stripped")
	}
}

// --- isStorageConsumerResource ---

func TestIsStorageConsumerResource_VM(t *testing.T) {
	t.Parallel()
	resource := &Resource{Type: ResourceTypeVM, Proxmox: &ProxmoxData{}}
	if !isStorageConsumerResource(resource) {
		t.Error("VM should be a storage consumer")
	}
}

func TestIsStorageConsumerResource_Container(t *testing.T) {
	t.Parallel()
	resource := &Resource{Type: ResourceTypeSystemContainer, Proxmox: &ProxmoxData{}}
	if !isStorageConsumerResource(resource) {
		t.Error("system container should be a storage consumer")
	}
}

func TestIsStorageConsumerResource_Storage(t *testing.T) {
	t.Parallel()
	resource := &Resource{Type: ResourceTypeStorage, Proxmox: &ProxmoxData{}}
	if isStorageConsumerResource(resource) {
		t.Error("storage resource should not be a storage consumer")
	}
}

func TestIsStorageConsumerResource_NoProxmox(t *testing.T) {
	t.Parallel()
	resource := &Resource{Type: ResourceTypeVM}
	if isStorageConsumerResource(resource) {
		t.Error("VM without proxmox data should not be a storage consumer")
	}
}

func TestIsStorageConsumerResource_Nil(t *testing.T) {
	t.Parallel()
	if isStorageConsumerResource(nil) {
		t.Error("nil should not be a storage consumer")
	}
}

func TestRegistryRefreshStorageConsumers_VMwareDatastoreLinksVMs(t *testing.T) {
	t.Parallel()
	rr := NewRegistry(nil)
	rr.IngestResources([]Resource{
		{
			ID:      "vsphere-ds-nvme",
			Type:    ResourceTypeStorage,
			Name:    "nvme-datastore",
			Status:  StatusOnline,
			Sources: []DataSource{SourceVMware},
			VMware: &VMwareData{
				ConnectionID:    "vc-1",
				ManagedObjectID: "datastore-42",
			},
			Storage: &StorageMeta{
				Type: "vmfs",
			},
		},
		{
			ID:      "vsphere-vm-app",
			Type:    ResourceTypeVM,
			Name:    "app-server",
			Status:  StatusOnline,
			Sources: []DataSource{SourceVMware},
			VMware: &VMwareData{
				ConnectionID:   "vc-1",
				DatastoreIDs:   []string{"datastore-42"},
				DatastoreNames: []string{"nvme-datastore"},
			},
		},
	})

	ds, ok := rr.Get("vsphere-ds-nvme")
	if !ok {
		t.Fatalf("expected datastore vsphere-ds-nvme in registry")
	}
	if ds.Storage == nil || len(ds.Storage.TopConsumers) != 1 {
		t.Fatalf("TopConsumers = %+v, want 1 consumer", ds.Storage)
	}
	if ds.Storage.TopConsumers[0].ResourceID != "vsphere-vm-app" {
		t.Fatalf("TopConsumers[0].ResourceID = %q, want vsphere-vm-app", ds.Storage.TopConsumers[0].ResourceID)
	}
	if !slices.Equal(ds.Storage.ConsumerIDs, []string{"vsphere-vm-app"}) {
		t.Fatalf("ConsumerIDs = %v, want [vsphere-vm-app]", ds.Storage.ConsumerIDs)
	}
}

func TestStorageConsumersPopulatesAllConsumerIDsBeyondTopFive(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()

	state := models.NewState()
	state.UpdateNodesForInstance("pve-1", []models.Node{
		{ID: "pve-1-node1", Name: "node1", Instance: "pve-1", Status: "online", LastSeen: now},
	})
	state.UpdateNodesForInstance("pve-2", []models.Node{
		{ID: "pve-2-node2", Name: "node2", Instance: "pve-2", Status: "online", LastSeen: now},
	})
	state.UpdateStorageForInstance("pve-1", []models.Storage{
		{ID: "pve-1-node1-local-zfs", Name: "local-zfs", Node: "node1", Instance: "pve-1", Type: "zfspool", Content: "images,rootdir", Enabled: true, Active: true, Total: 1000, Used: 200},
	})

	// 11 backed-up guests across two standalone PVE nodes (including VMIDs 101
	// and 102 duplicated on pve-2 where only pve-1's guests have PBS backups,
	// matching issue #7735), plus 7 guests with disks on local-zfs.
	var pve1VMs []models.VM
	var pve1CTs []models.Container
	var pve2VMs []models.VM
	var pbsBackups []models.PBSBackup
	var pve1Confirmations []models.PBSGuestConfirmation
	wantPBSGuestIDs := make([]string, 0, 11)
	wantPoolGuestIDs := make([]string, 0, 7)

	for i := 0; i < 7; i++ {
		vmid := 101 + i
		name := fmt.Sprintf("vm-%02d", i+1)
		pve1VMs = append(pve1VMs, models.VM{
			ID:       fmt.Sprintf("pve-1:node1:%d", vmid),
			VMID:     vmid,
			Name:     name,
			Node:     "node1",
			Instance: "pve-1",
			Type:     "qemu",
			Status:   "running",
			LastSeen: now,
			Disks: []models.Disk{
				{Device: fmt.Sprintf("local-zfs:vm-%d-disk-0", vmid), Total: 100, Used: 10},
			},
		})
		guestID := ProxmoxGuestCanonicalID(ResourceTypeVM, "pve-1", vmid)
		wantPBSGuestIDs = append(wantPBSGuestIDs, guestID)
		wantPoolGuestIDs = append(wantPoolGuestIDs, guestID)
		when := now.Add(-time.Duration(i+1) * time.Hour)
		pbsBackups = append(pbsBackups, models.PBSBackup{
			ID:         fmt.Sprintf("vm/%d/%d", vmid, when.Unix()),
			Instance:   "pbs-main",
			Datastore:  "backups",
			BackupType: "vm",
			VMID:       fmt.Sprintf("%d", vmid),
			Comment:    name,
			BackupTime: when,
		})
		pve1Confirmations = append(pve1Confirmations, models.PBSGuestConfirmation{
			Storage:    "pbs",
			BackupType: "vm",
			VMID:       vmid,
			Time:       when.Unix(),
		})
	}
	for i := 0; i < 4; i++ {
		vmid := 201 + i
		name := fmt.Sprintf("ct-%02d", i+1)
		pve1CTs = append(pve1CTs, models.Container{
			ID:       fmt.Sprintf("pve-1:node1:%d", vmid),
			VMID:     vmid,
			Name:     name,
			Node:     "node1",
			Instance: "pve-1",
			Type:     "lxc",
			Status:   "running",
			LastSeen: now,
		})
		wantPBSGuestIDs = append(wantPBSGuestIDs, ProxmoxGuestCanonicalID(ResourceTypeSystemContainer, "pve-1", vmid))
		when := now.Add(-time.Duration(i+10) * time.Hour)
		pbsBackups = append(pbsBackups, models.PBSBackup{
			ID:         fmt.Sprintf("ct/%d/%d", vmid, when.Unix()),
			Instance:   "pbs-main",
			Datastore:  "backups",
			BackupType: "ct",
			VMID:       fmt.Sprintf("%d", vmid),
			Comment:    name,
			BackupTime: when,
		})
	}
	// Duplicate VMIDs 101 and 102 on pve-2 without PBS backups.
	for i := 0; i < 2; i++ {
		vmid := 101 + i
		pve2VMs = append(pve2VMs, models.VM{
			ID:       fmt.Sprintf("pve-2:node2:%d", vmid),
			VMID:     vmid,
			Name:     fmt.Sprintf("other-vm-%02d", i+1),
			Node:     "node2",
			Instance: "pve-2",
			Type:     "qemu",
			Status:   "running",
			LastSeen: now,
		})
	}

	state.UpdateVMsForInstance("pve-1", pve1VMs)
	state.UpdateContainersForInstance("pve-1", pve1CTs)
	state.UpdateVMsForInstance("pve-2", pve2VMs)
	state.UpdatePBSInstances([]models.PBSInstance{{
		ID: "pbs-1", Name: "pbs-main", Host: "https://pbs:8007", Status: "online", LastSeen: now,
		Datastores: []models.PBSDatastore{{Name: "backups", Status: "online", Total: 1000, Used: 300}},
	}})
	state.UpdatePBSBackups("pbs-main", pbsBackups)
	state.UpdatePBSGuestConfirmationsForInstance("pve-1", pve1Confirmations)
	state.SyncGuestBackupTimes()

	registry := NewRegistry(nil)
	registry.IngestSnapshot(state.GetSnapshot())

	var pbsDatastore, pvePool *Resource
	for _, r := range registry.List() {
		if r.Type != ResourceTypeStorage || r.Storage == nil {
			continue
		}
		if isPBSDatastoreResource(&r) {
			cp := r
			pbsDatastore = &cp
		} else if r.Name == "local-zfs" {
			cp := r
			pvePool = &cp
		}
	}
	if pbsDatastore == nil {
		t.Fatal("expected PBS datastore resource")
	}
	if pvePool == nil {
		t.Fatal("expected Proxmox local-zfs storage resource")
	}

	if pbsDatastore.Storage.ConsumerCount != 11 {
		t.Fatalf("PBS datastore ConsumerCount = %d, want 11", pbsDatastore.Storage.ConsumerCount)
	}
	if len(pbsDatastore.Storage.TopConsumers) != maxStorageTopConsumers {
		t.Fatalf("PBS datastore len(TopConsumers) = %d, want %d", len(pbsDatastore.Storage.TopConsumers), maxStorageTopConsumers)
	}
	if len(pbsDatastore.Storage.ConsumerIDs) != 11 {
		t.Fatalf("PBS datastore len(ConsumerIDs) = %d (%v), want 11", len(pbsDatastore.Storage.ConsumerIDs), pbsDatastore.Storage.ConsumerIDs)
	}
	for i, tc := range pbsDatastore.Storage.TopConsumers {
		if pbsDatastore.Storage.ConsumerIDs[i] != tc.ResourceID {
			t.Fatalf("PBS datastore ConsumerIDs[%d] = %q, want TopConsumers[%d].ResourceID = %q", i, pbsDatastore.Storage.ConsumerIDs[i], i, tc.ResourceID)
		}
	}
	gotPBSSorted := append([]string(nil), pbsDatastore.Storage.ConsumerIDs...)
	wantPBSSorted := append([]string(nil), wantPBSGuestIDs...)
	slices.Sort(gotPBSSorted)
	slices.Sort(wantPBSSorted)
	if !slices.Equal(gotPBSSorted, wantPBSSorted) {
		t.Fatalf("PBS datastore ConsumerIDs = %v, want %v", gotPBSSorted, wantPBSSorted)
	}

	if pvePool.Storage.ConsumerCount != 7 {
		t.Fatalf("local-zfs ConsumerCount = %d, want 7", pvePool.Storage.ConsumerCount)
	}
	if len(pvePool.Storage.TopConsumers) != maxStorageTopConsumers {
		t.Fatalf("local-zfs len(TopConsumers) = %d, want %d", len(pvePool.Storage.TopConsumers), maxStorageTopConsumers)
	}
	if len(pvePool.Storage.ConsumerIDs) != 7 {
		t.Fatalf("local-zfs len(ConsumerIDs) = %d (%v), want 7", len(pvePool.Storage.ConsumerIDs), pvePool.Storage.ConsumerIDs)
	}
	gotPoolSorted := append([]string(nil), pvePool.Storage.ConsumerIDs...)
	wantPoolSorted := append([]string(nil), wantPoolGuestIDs...)
	slices.Sort(gotPoolSorted)
	slices.Sort(wantPoolSorted)
	if !slices.Equal(gotPoolSorted, wantPoolSorted) {
		t.Fatalf("local-zfs ConsumerIDs = %v, want %v", gotPoolSorted, wantPoolSorted)
	}

	// Verify JSON serialization exposes full consumerIds alongside capped topConsumers.
	raw, err := json.Marshal(pbsDatastore.Storage)
	if err != nil {
		t.Fatalf("marshal PBS StorageMeta: %v", err)
	}
	var decoded struct {
		ConsumerCount int                   `json:"consumerCount"`
		ConsumerIDs   []string              `json:"consumerIds"`
		TopConsumers  []StorageConsumerMeta `json:"topConsumers"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal PBS StorageMeta: %v", err)
	}
	if decoded.ConsumerCount != 11 || len(decoded.ConsumerIDs) != 11 || len(decoded.TopConsumers) != maxStorageTopConsumers {
		t.Fatalf("decoded PBS StorageMeta = %+v, want count=11 consumerIds=11 topConsumers=%d", decoded, maxStorageTopConsumers)
	}

	// Verify BuildTopology emits all 11 protected_by edges for the PBS datastore
	// and all 7 stores_on edges for the Proxmox storage pool.
	topo, ok := BuildTopology(registry.ListForPresentation(), TopologyOptions{Now: now, Limit: TopologyMaxLimit})
	if !ok {
		t.Fatal("expected BuildTopology to succeed")
	}
	var protectedSources, storedSources []string
	for _, e := range topo.Edges {
		if e.TargetID == pbsDatastore.ID {
			if e.Type == string(RelProtectedBy) {
				protectedSources = append(protectedSources, e.SourceID)
			} else if e.Type == string(RelStoresOn) {
				t.Fatalf("PBS datastore unexpectedly received stores_on edge: %+v", e)
			}
		}
		if e.TargetID == pvePool.ID && e.Type == string(RelStoresOn) {
			storedSources = append(storedSources, e.SourceID)
		}
	}
	slices.Sort(protectedSources)
	slices.Sort(storedSources)
	if !slices.Equal(protectedSources, wantPBSSorted) {
		t.Fatalf("topology protected_by sources = %d (%v), want %d (%v)", len(protectedSources), protectedSources, len(wantPBSSorted), wantPBSSorted)
	}
	if !slices.Equal(storedSources, wantPoolSorted) {
		t.Fatalf("topology stores_on sources = %d (%v), want %d (%v)", len(storedSources), storedSources, len(wantPoolSorted), wantPoolSorted)
	}
}

func TestRegistryRefreshStorageConsumers_VMwareDatastoreLinksAllVMsBeyondTopFive(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	resources := []Resource{
		{
			ID:       "vsphere-ds-nvme",
			Type:     ResourceTypeStorage,
			Name:     "nvme-datastore",
			Status:   StatusOnline,
			LastSeen: now,
			Sources:  []DataSource{SourceVMware},
			VMware: &VMwareData{
				ConnectionID:    "vc-1",
				ManagedObjectID: "datastore-42",
			},
			Storage: &StorageMeta{
				Type: "vmfs",
			},
		},
	}
	wantVMIDs := make([]string, 0, 7)
	for i := 1; i <= 7; i++ {
		vmID := fmt.Sprintf("vsphere-vm-%02d", i)
		wantVMIDs = append(wantVMIDs, vmID)
		resources = append(resources, Resource{
			ID:       vmID,
			Type:     ResourceTypeVM,
			Name:     fmt.Sprintf("app-%02d", i),
			Status:   StatusOnline,
			LastSeen: now,
			Sources:  []DataSource{SourceVMware},
			VMware: &VMwareData{
				ConnectionID:   "vc-1",
				DatastoreIDs:   []string{"datastore-42"},
				DatastoreNames: []string{"nvme-datastore"},
			},
		})
	}

	rr := NewRegistry(nil)
	rr.IngestResources(resources)

	ds, ok := rr.Get("vsphere-ds-nvme")
	if !ok {
		t.Fatal("expected datastore vsphere-ds-nvme in registry")
	}
	if ds.Storage == nil || ds.Storage.ConsumerCount != 7 {
		t.Fatalf("ConsumerCount = %+v, want 7", ds.Storage)
	}
	if len(ds.Storage.TopConsumers) != maxStorageTopConsumers {
		t.Fatalf("len(TopConsumers) = %d, want %d", len(ds.Storage.TopConsumers), maxStorageTopConsumers)
	}
	gotIDs := append([]string(nil), ds.Storage.ConsumerIDs...)
	slices.Sort(gotIDs)
	if !slices.Equal(gotIDs, wantVMIDs) {
		t.Fatalf("ConsumerIDs = %v, want %v", gotIDs, wantVMIDs)
	}

	topo, ok := BuildTopology(rr.ListForPresentation(), TopologyOptions{Now: now})
	if !ok {
		t.Fatal("expected BuildTopology to succeed")
	}
	var linked []string
	for _, e := range topo.Edges {
		if e.TargetID == "vsphere-ds-nvme" && e.Type == string(RelStoresOn) {
			linked = append(linked, e.SourceID)
		}
	}
	slices.Sort(linked)
	if !slices.Equal(linked, wantVMIDs) {
		t.Fatalf("VMware stores_on edges = %v, want %v", linked, wantVMIDs)
	}
}

// A VM's disks are the filesystems its guest agent reported, or none at all
// without one. Only its configuration says which Proxmox storage it needs.
func TestStorageConsumersLinkVMsThroughConfiguredVolumes(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	pool := func(node, name string) models.Storage {
		return models.Storage{ID: "pve-" + node + "-" + name, Name: name, Node: node, Instance: "pve", Type: "zfspool", Content: "images", Enabled: true, Active: true, Total: 1000, Used: 200}
	}
	consumers := func(volumes ...string) map[string][]string {
		state := models.NewState()
		state.UpdateNodesForInstance("pve", []models.Node{
			{ID: "pve-node1", Name: "node1", Instance: "pve", Status: "online", LastSeen: now},
			{ID: "pve-node2", Name: "node2", Instance: "pve", Status: "online", LastSeen: now},
		})
		state.UpdateStorageForInstance("pve", []models.Storage{pool("node1", "fast"), pool("node1", "slow"), pool("node2", "fast")})
		state.UpdateVMsForInstance("pve", []models.VM{
			{ID: "pve:node1:100", VMID: 100, Name: "with-agent", Node: "node1", Instance: "pve", Type: "qemu", Status: "running", LastSeen: now,
				Disks: []models.Disk{{Device: "/dev/sda1", Mountpoint: "/"}}, DiskVolumes: volumes},
			{ID: "pve:node1:101", VMID: 101, Name: "no-agent", Node: "node1", Instance: "pve", Type: "qemu", Status: "stopped", LastSeen: now,
				DiskVolumes: []string{"fast:vm-101-disk-0"}},
		})
		registry := NewRegistry(nil)
		registry.IngestSnapshot(state.GetSnapshot())
		got := map[string][]string{}
		for _, resource := range registry.List() {
			if resource.Type != ResourceTypeStorage {
				continue
			}
			for _, consumer := range resource.Storage.TopConsumers {
				key := resource.Proxmox.NodeName + "/" + resource.Name
				got[key] = append(got[key], fmt.Sprintf("%s x%d", consumer.Name, consumer.DiskCount))
			}
		}
		return got
	}

	for _, tc := range []struct {
		volumes []string
		want    map[string][]string
	}{
		{[]string{"fast:vm-100-disk-0", "fast:vm-100-disk-1", "slow:vm-100-disk-0"},
			map[string][]string{"node1/fast": {"with-agent x2", "no-agent x1"}, "node1/slow": {"with-agent x1"}}},
		{nil, map[string][]string{"node1/fast": {"no-agent x1"}}},
	} {
		if got := consumers(tc.volumes...); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("volumes %q: consumers = %v, want %v", tc.volumes, got, tc.want)
		}
	}
}
