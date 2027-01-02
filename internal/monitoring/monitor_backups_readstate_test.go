package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	proxmoxmapper "github.com/rcourtman/pulse-go-rewrite/internal/recovery/mapper/proxmox"
	recoverystore "github.com/rcourtman/pulse-go-rewrite/internal/recovery/store"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
	pveapi "github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

type canonicalBackupStorageClient struct {
	mockPVEClientExtra
}

func (c *canonicalBackupStorageClient) GetStorage(ctx context.Context, node string) ([]pveapi.Storage, error) {
	return []pveapi.Storage{
		{Storage: "local", Content: "backup", Type: "dir", Enabled: 1, Active: 1},
	}, nil
}

func (c *canonicalBackupStorageClient) GetStorageContent(ctx context.Context, node, storage string) ([]pveapi.StorageContent, error) {
	return []pveapi.StorageContent{
		{
			Volid:   "backup/vzdump-qemu-100-2026_03_11-10_00_00.vma.zst",
			VMID:    100,
			Size:    1024,
			CTime:   time.Date(2026, 3, 11, 10, 0, 0, 0, time.UTC).Unix(),
			Content: "backup",
		},
	}, nil
}

func backupReadStateResourceStore(resources []unifiedresources.Resource) *resourceOnlyStore {
	return &resourceOnlyStore{resources: resources}
}

func backupReadState(resources []unifiedresources.Resource) unifiedresources.ReadState {
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestResources(resources)
	return registry
}

func TestPopulateGuestNodeMapFromReadState_UsesCanonicalWorkloads(t *testing.T) {
	t.Parallel()
	readState := backupReadState([]unifiedresources.Resource{
		{
			ID:     "vm-1",
			Type:   unifiedresources.ResourceTypeVM,
			Name:   "vm-100",
			Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "node-from-store",
				VMID:     100,
			},
		},
		{
			ID:     "ct-1",
			Type:   unifiedresources.ResourceTypeSystemContainer,
			Name:   "ct-200",
			Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "ct-node-from-store",
				VMID:     200,
			},
		},
	})

	guestNodeMap := map[int]string{}
	populateGuestNodeMapFromReadState(readState, "pve1", guestNodeMap)

	if guestNodeMap[100] != "node-from-store" {
		t.Fatalf("expected VM node from canonical read-state, got %q", guestNodeMap[100])
	}
	if guestNodeMap[200] != "ct-node-from-store" {
		t.Fatalf("expected container node from canonical read-state, got %q", guestNodeMap[200])
	}
}

func TestBuildGuestLookupsFromReadState_PreservesCanonicalIdentityAndTags(t *testing.T) {
	t.Parallel()
	readState := backupReadState([]unifiedresources.Resource{
		{
			ID:     "vm-100",
			Type:   unifiedresources.ResourceTypeVM,
			Name:   "database",
			Status: unifiedresources.StatusOnline,
			Tags:   []string{"production", "pulse-no-alerts"},
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "node1",
				VMID:     100,
			},
		},
		{
			ID:     "ct-200",
			Type:   unifiedresources.ResourceTypeSystemContainer,
			Name:   "worker",
			Status: unifiedresources.StatusOnline,
			Tags:   []string{"maintenance"},
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "node2",
				VMID:     200,
			},
		},
	})

	byKey, byVMID := buildGuestLookupsFromReadState(readState, nil)

	vmKey := alerts.BuildGuestKey("pve1", "node1", 100)
	vm, ok := byKey[vmKey]
	if !ok {
		t.Fatalf("expected canonical VM lookup %q", vmKey)
	}
	if vm.Name != "database" || vm.Instance != "pve1" || vm.Node != "node1" || vm.VMID != 100 || vm.Type != "qemu" {
		t.Fatalf("unexpected VM identity: %+v", vm)
	}
	if len(vm.Tags) != 2 || vm.Tags[0] != "production" || vm.Tags[1] != "pulse-no-alerts" {
		t.Fatalf("expected VM tags to survive alert handoff, got %v", vm.Tags)
	}

	ctKey := alerts.BuildGuestKey("pve1", "node2", 200)
	ct, ok := byKey[ctKey]
	if !ok {
		t.Fatalf("expected canonical container lookup %q", ctKey)
	}
	if ct.Name != "worker" || ct.Type != "lxc" || len(ct.Tags) != 1 || ct.Tags[0] != "maintenance" {
		t.Fatalf("unexpected container lookup: %+v", ct)
	}

	if candidates := byVMID["100"]; len(candidates) != 1 || len(candidates[0].Tags) != 2 {
		t.Fatalf("expected VMID lookup to preserve VM tags, got %+v", candidates)
	}
	if candidates := byVMID["200"]; len(candidates) != 1 || len(candidates[0].Tags) != 1 {
		t.Fatalf("expected VMID lookup to preserve container tags, got %+v", candidates)
	}
}

func TestStorageNamesForNode_UsesCanonicalStoragePools(t *testing.T) {
	t.Parallel()
	readState := backupReadState([]unifiedresources.Resource{
		{
			ID:     "storage-local",
			Type:   unifiedresources.ResourceTypeStorage,
			Name:   "local",
			Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "node1",
			},
			Storage: &unifiedresources.StorageMeta{
				Content: "images,backup",
			},
		},
		{
			ID:     "storage-shared",
			Type:   unifiedresources.ResourceTypeStorage,
			Name:   "shared",
			Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
			},
			Storage: &unifiedresources.StorageMeta{
				Content: "backup",
				Nodes:   []string{"node2", "node3"},
			},
		},
		{
			ID:     "storage-no-backup",
			Type:   unifiedresources.ResourceTypeStorage,
			Name:   "fast",
			Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "node2",
			},
			Storage: &unifiedresources.StorageMeta{
				Content: "images",
			},
		},
	})

	got := storageNamesForNode(readState, "pve1", "node2")
	if len(got) != 1 || got[0] != "shared" {
		t.Fatalf("expected canonical backup storage names [shared], got %+v", got)
	}
}

func TestMonitorCalculateBackupOperationTimeout_UsesCanonicalReadState(t *testing.T) {
	t.Parallel()
	resources := make([]unifiedresources.Resource, 0, 61)
	for i := 0; i < 61; i++ {
		resources = append(resources, unifiedresources.Resource{
			ID:     fmt.Sprintf("vm-%d", i),
			Type:   unifiedresources.ResourceTypeVM,
			Name:   fmt.Sprintf("vm-%d", i),
			Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "node1",
				VMID:     100 + i,
			},
		})
	}

	m := &Monitor{
		state:         models.NewState(),
		resourceStore: backupReadStateResourceStore(resources),
	}

	timeout := m.calculateBackupOperationTimeout("pve1")
	if want := 122 * time.Second; timeout != want {
		t.Fatalf("expected timeout %v from canonical workload count, got %v", want, timeout)
	}
}

func TestFetchPBSBackupSnapshotsUsesBoundedWorkerPool(t *testing.T) {
	t.Parallel()

	const requestCount = 40

	var active int64
	var maxActive int64

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/admin/datastore/archive/snapshots") {
			current := atomic.AddInt64(&active, 1)
			defer atomic.AddInt64(&active, -1)

			for {
				previous := atomic.LoadInt64(&maxActive)
				if current <= previous || atomic.CompareAndSwapInt64(&maxActive, previous, current) {
					break
				}
			}

			time.Sleep(10 * time.Millisecond)

			backupID := r.URL.Query().Get("backup-id")
			_, _ = w.Write([]byte(fmt.Sprintf(
				`{"data":[{"backup-type":"vm","backup-id":%q,"backup-time":1700000000}]}`,
				backupID,
			)))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client, err := pbs.NewClient(pbs.ClientConfig{
		Host:       server.URL,
		TokenName:  "root@pam!token",
		TokenValue: "secret",
	})
	if err != nil {
		t.Fatalf("failed to create PBS client: %v", err)
	}

	requests := make([]pbsBackupFetchRequest, 0, requestCount)
	for i := 0; i < requestCount; i++ {
		backupID := strconv.Itoa(1000 + i)
		requests = append(requests, pbsBackupFetchRequest{
			datastore: "archive",
			group: pbs.BackupGroup{
				BackupType:  "vm",
				BackupID:    backupID,
				LastBackup:  1700000000,
				BackupCount: 1,
			},
		})
	}

	m := &Monitor{}
	result := m.fetchPBSBackupSnapshots(context.Background(), client, "pbs1", requests, pbsBackupLiveStateLimit)
	if result.errors != 0 || result.terminalErrors != 0 {
		t.Fatalf("successful snapshot fetch lost quality: %+v", result)
	}
	backups := result.backups
	if len(backups) != requestCount {
		t.Fatalf("expected %d fetched backups, got %d", requestCount, len(backups))
	}

	if got := atomic.LoadInt64(&maxActive); got > int64(pbsBackupSnapshotFetchWorkers) {
		t.Fatalf("expected at most %d concurrent PBS snapshot fetches, saw %d", pbsBackupSnapshotFetchWorkers, got)
	}
}

// Regression test for issue #1541: groups larger than the per-group limit
// must still be fetched for real, keeping verification, size, file, and
// per-snapshot time data for the newest bounded set. RC3 summarized such
// groups into a single synthesized entry, which surfaced as "Unverified",
// "No size", "PBS files not listed", and a collapsed backup timeline.
func TestPollPBSBackupsFetchesRealSnapshotsForLargeGroups(t *testing.T) {
	t.Parallel()

	const firstBackupTime = int64(1700000000)
	snapshotCount := pbsBackupSnapshotsPerGroupLimit + 3

	var snapshots strings.Builder
	snapshots.WriteString(`{"data":[`)
	for i := 0; i < snapshotCount; i++ {
		if i > 0 {
			snapshots.WriteByte(',')
		}
		_, _ = fmt.Fprintf(
			&snapshots,
			`{"backup-type":"vm","backup-id":"100","backup-time":%d,"size":2048,"owner":"root@pam","files":[{"filename":"drive-scsi0.img.fidx"}],"verification":{"state":"ok","upid":"UPID:pbs1"}}`,
			firstBackupTime+int64(i),
		)
	}
	snapshots.WriteString(`]}`)
	snapshotsJSON := snapshots.String()

	var snapshotCalls int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/admin/datastore/archive/groups"):
			_, _ = w.Write([]byte(fmt.Sprintf(
				`{"data":[{"backup-type":"vm","backup-id":"100","last-backup":%d,"backup-count":%d}]}`,
				firstBackupTime+int64(snapshotCount-1),
				snapshotCount,
			)))
		case strings.Contains(r.URL.Path, "/admin/datastore/archive/snapshots"):
			atomic.AddInt64(&snapshotCalls, 1)
			_, _ = w.Write([]byte(snapshotsJSON))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := pbs.NewClient(pbs.ClientConfig{
		Host:       server.URL,
		TokenName:  "root@pam!token",
		TokenValue: "secret",
	})
	if err != nil {
		t.Fatalf("failed to create PBS client: %v", err)
	}

	m := &Monitor{state: models.NewState()}
	m.pollPBSBackups(context.Background(), "pbs1", client, []models.PBSDatastore{{Name: "archive"}}, nil)

	if got := atomic.LoadInt64(&snapshotCalls); got != 1 {
		t.Fatalf("large PBS backup group fetched snapshots %d times, want 1", got)
	}

	snapshot := m.state.GetSnapshot()
	if len(snapshot.PBSBackups) != pbsBackupSnapshotsPerGroupLimit {
		t.Fatalf("retained backups = %d, want newest %d real snapshots", len(snapshot.PBSBackups), pbsBackupSnapshotsPerGroupLimit)
	}
	seenTimes := make(map[int64]struct{}, len(snapshot.PBSBackups))
	for i, backup := range snapshot.PBSBackups {
		if !backup.Verified {
			t.Fatalf("backup %d lost verification state: %+v", i, backup)
		}
		if backup.Size != 2048 {
			t.Fatalf("backup %d lost size: %+v", i, backup)
		}
		if len(backup.Files) != 1 || backup.Files[0] != "drive-scsi0.img.fidx" {
			t.Fatalf("backup %d lost file list: %+v", i, backup)
		}
		seenTimes[backup.BackupTime.Unix()] = struct{}{}
	}
	if len(seenTimes) != pbsBackupSnapshotsPerGroupLimit {
		t.Fatalf("backup times collapsed: %d distinct times, want %d", len(seenTimes), pbsBackupSnapshotsPerGroupLimit)
	}
	newestTime := firstBackupTime + int64(snapshotCount-1)
	oldestRetainedTime := newestTime - int64(pbsBackupSnapshotsPerGroupLimit-1)
	for want := oldestRetainedTime; want <= newestTime; want++ {
		if _, ok := seenTimes[want]; !ok {
			t.Fatalf("expected newest snapshots retained, missing backup time %d", want)
		}
	}

	// A second poll must reuse the bounded cache instead of refetching.
	m.pollPBSBackups(context.Background(), "pbs1", client, []models.PBSDatastore{{Name: "archive"}}, nil)
	if got := atomic.LoadInt64(&snapshotCalls); got != 1 {
		t.Fatalf("second poll refetched snapshots (%d calls), want cached reuse", got)
	}
	if got := len(m.state.GetSnapshot().PBSBackups); got != pbsBackupSnapshotsPerGroupLimit {
		t.Fatalf("retained backups after cached poll = %d, want %d", got, pbsBackupSnapshotsPerGroupLimit)
	}
}

func TestPollPBSBackupsBoundsLargeTopologyAcrossPolls(t *testing.T) {
	t.Parallel()

	const firstBackupTime = int64(1700000000)
	groupCount := pbsBackupLiveStateLimit + 2000
	var groups strings.Builder
	groups.WriteString(`{"data":[`)
	for i := 0; i < groupCount; i++ {
		if i > 0 {
			groups.WriteByte(',')
		}
		_, _ = fmt.Fprintf(
			&groups,
			`{"backup-type":"vm","backup-id":"%d","last-backup":%d,"backup-count":1}`,
			i,
			firstBackupTime+int64(i),
		)
	}
	groups.WriteString(`]}`)
	groupsJSON := groups.String()

	var snapshotCalls int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/admin/datastore/archive/groups"):
			_, _ = w.Write([]byte(groupsJSON))
		case strings.Contains(r.URL.Path, "/admin/datastore/archive/snapshots"):
			atomic.AddInt64(&snapshotCalls, 1)
			backupID := r.URL.Query().Get("backup-id")
			id, err := strconv.Atoi(backupID)
			if err != nil {
				http.Error(w, "bad backup-id", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(fmt.Sprintf(
				`{"data":[{"backup-type":"vm","backup-id":%q,"backup-time":%d,"size":1024,"verification":{"state":"ok"}}]}`,
				backupID,
				firstBackupTime+int64(id),
			)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := pbs.NewClient(pbs.ClientConfig{
		Host:       server.URL,
		TokenName:  "root@pam!token",
		TokenValue: "secret",
	})
	if err != nil {
		t.Fatalf("failed to create PBS client: %v", err)
	}

	m := &Monitor{state: models.NewState()}
	for cycle := 0; cycle < 3; cycle++ {
		m.pollPBSBackups(context.Background(), "pbs1", client, []models.PBSDatastore{{Name: "archive"}}, nil)

		snapshot := m.state.GetSnapshot()
		if got := len(snapshot.PBSBackups); got != pbsBackupLiveStateLimit {
			t.Fatalf("cycle %d PBS backup state size = %d, want %d", cycle, got, pbsBackupLiveStateLimit)
		}
		// Snapshot fetches must stay bounded by the live-state limit: newest
		// groups are fetched once, groups beyond the limit are never fetched,
		// and later cycles reuse the bounded cache without refetching.
		if got := atomic.LoadInt64(&snapshotCalls); got != int64(pbsBackupLiveStateLimit) {
			t.Fatalf("cycle %d cumulative snapshot fetches = %d, want %d", cycle, got, pbsBackupLiveStateLimit)
		}
		times := make(map[int64]struct{}, len(snapshot.PBSBackups))
		for _, backup := range snapshot.PBSBackups {
			if !backup.Verified {
				t.Fatalf("cycle %d backup lost verification state: %+v", cycle, backup)
			}
			times[backup.BackupTime.Unix()] = struct{}{}
		}
		if len(times) != pbsBackupLiveStateLimit {
			t.Fatalf("cycle %d distinct backup times = %d, want %d", cycle, len(times), pbsBackupLiveStateLimit)
		}
		newestTime := firstBackupTime + int64(groupCount-1)
		oldestRetainedTime := firstBackupTime + int64(groupCount-pbsBackupLiveStateLimit)
		if _, ok := times[newestTime]; !ok {
			t.Fatalf("cycle %d missing newest backup time %d", cycle, newestTime)
		}
		if _, ok := times[oldestRetainedTime]; !ok {
			t.Fatalf("cycle %d missing oldest retained backup time %d", cycle, oldestRetainedTime)
		}
		if _, ok := times[oldestRetainedTime-1]; ok {
			t.Fatalf("cycle %d retained backup older than the live-state window: %d", cycle, oldestRetainedTime-1)
		}
	}
}

func TestConvertPBSSnapshotsKeepsOnlyRecentBoundedSnapshots(t *testing.T) {
	t.Parallel()

	snapshots := make([]pbs.BackupSnapshot, 0, pbsBackupSnapshotsPerGroupLimit+3)
	for i := 0; i < pbsBackupSnapshotsPerGroupLimit+3; i++ {
		snapshots = append(snapshots, pbs.BackupSnapshot{
			BackupType: "vm",
			BackupID:   "100",
			BackupTime: int64(1700000000 + i),
		})
	}

	backups := convertPBSSnapshots("pbs1", "archive", "", snapshots)
	if len(backups) != pbsBackupSnapshotsPerGroupLimit {
		t.Fatalf("converted backups = %d, want %d", len(backups), pbsBackupSnapshotsPerGroupLimit)
	}
	if got, want := backups[0].BackupTime.Unix(), int64(1700000000+pbsBackupSnapshotsPerGroupLimit+2); got != want {
		t.Fatalf("first backup time = %d, want newest %d", got, want)
	}
	for i := 1; i < len(backups); i++ {
		if backups[i].BackupTime.After(backups[i-1].BackupTime) {
			t.Fatalf("backups not sorted newest first at %d: %s after %s", i, backups[i].BackupTime, backups[i-1].BackupTime)
		}
	}
}

func TestBuildPBSBackupCacheKeepsNewestPerGroup(t *testing.T) {
	t.Parallel()

	backups := make([]models.PBSBackup, 0, pbsBackupSnapshotsPerGroupLimit+3)
	for i := 0; i < pbsBackupSnapshotsPerGroupLimit+3; i++ {
		backupTime := time.Unix(int64(1700000000+i), 0)
		backups = append(backups, models.PBSBackup{
			ID:         fmt.Sprintf("pbs-pbs1-archive-vm-100-%d", backupTime.Unix()),
			Instance:   "pbs1",
			Datastore:  "archive",
			BackupType: "vm",
			VMID:       "100",
			BackupTime: backupTime,
		})
	}

	state := models.NewState()
	state.UpdatePBSBackups("pbs1", backups)
	m := &Monitor{state: state}

	entry := m.buildPBSBackupCache("pbs1")[pbsBackupGroupKey{
		datastore:  "archive",
		backupType: "vm",
		backupID:   "100",
	}]

	if len(entry.snapshots) != pbsBackupSnapshotsPerGroupLimit {
		t.Fatalf("cached snapshots = %d, want %d", len(entry.snapshots), pbsBackupSnapshotsPerGroupLimit)
	}
	if got, want := entry.snapshots[0].BackupTime.Unix(), int64(1700000000+pbsBackupSnapshotsPerGroupLimit+2); got != want {
		t.Fatalf("first cached backup time = %d, want newest %d", got, want)
	}
	for i := 1; i < len(entry.snapshots); i++ {
		if entry.snapshots[i].BackupTime.After(entry.snapshots[i-1].BackupTime) {
			t.Fatalf("cache snapshots not sorted newest first at %d: %s after %s", i, entry.snapshots[i].BackupTime, entry.snapshots[i-1].BackupTime)
		}
	}
}

func TestPollPBSBackupsPrunesCacheTimesForDeletedGroups(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/admin/datastore/archive/groups") {
			_, _ = w.Write([]byte(`{"data":[{"backup-type":"vm","backup-id":"100","last-backup":1700000000,"backup-count":1}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	client, err := pbs.NewClient(pbs.ClientConfig{
		Host:       server.URL,
		TokenName:  "root@pam!token",
		TokenValue: "secret",
	})
	if err != nil {
		t.Fatalf("failed to create PBS client: %v", err)
	}

	keepKey := pbsBackupGroupKey{
		datastore:  "archive",
		namespace:  "",
		backupType: "vm",
		backupID:   "100",
	}
	staleKey := pbsBackupGroupKey{
		datastore:  "archive",
		namespace:  "",
		backupType: "vm",
		backupID:   "999",
	}

	m := &Monitor{
		state: models.NewState(),
		pbsBackupCacheReads: map[string]map[pbsBackupGroupKey]pbsBackupCacheRead{
			"pbs1": {
				keepKey:  {at: time.Now(), snapshotCount: 1},
				staleKey: {at: time.Now(), snapshotCount: 1},
			},
		},
	}
	m.state.UpdatePBSBackups("pbs1", []models.PBSBackup{
		{
			ID:         "pbs-pbs1-archive--vm-100-1700000000",
			Instance:   "pbs1",
			Datastore:  "archive",
			Namespace:  "",
			BackupType: "vm",
			VMID:       "100",
			BackupTime: time.Unix(1700000000, 0),
		},
		{
			ID:         "pbs-pbs1-archive--vm-999-1690000000",
			Instance:   "pbs1",
			Datastore:  "archive",
			Namespace:  "",
			BackupType: "vm",
			VMID:       "999",
			BackupTime: time.Unix(1690000000, 0),
		},
	})

	m.pollPBSBackups(context.Background(), "pbs1", client, []models.PBSDatastore{
		{Name: "archive"},
	}, nil)

	m.mu.RLock()
	perGroup := m.pbsBackupCacheReads["pbs1"]
	_, kept := perGroup[keepKey]
	_, stale := perGroup[staleKey]
	m.mu.RUnlock()

	if !kept {
		t.Fatal("expected current PBS group cache time to be retained")
	}
	if stale {
		t.Fatal("expected deleted PBS group cache time to be pruned")
	}

	snapshot := m.state.GetSnapshot()
	for _, backup := range snapshot.PBSBackups {
		if backup.Instance == "pbs1" && backup.VMID == "999" {
			t.Fatalf("expected stale backup to be removed with cache time, found: %+v", backup)
		}
	}
}

func TestMonitorPollGuestSnapshots_UsesCanonicalReadState(t *testing.T) {
	t.Parallel()
	m := &Monitor{
		state: models.NewState(),
		resourceStore: backupReadStateResourceStore([]unifiedresources.Resource{
			{
				ID:     "vm-store-100",
				Type:   unifiedresources.ResourceTypeVM,
				Name:   "vm100",
				Status: unifiedresources.StatusOnline,
				Proxmox: &unifiedresources.ProxmoxData{
					Instance: "pve1",
					NodeName: "node1",
					VMID:     100,
				},
			},
			{
				ID:     "ct-store-200",
				Type:   unifiedresources.ResourceTypeSystemContainer,
				Name:   "ct200",
				Status: unifiedresources.StatusOnline,
				Proxmox: &unifiedresources.ProxmoxData{
					Instance: "pve1",
					NodeName: "node1",
					VMID:     200,
				},
			},
		}),
	}

	client := &mockPVEClientSnapshots{
		snapshots: []pveapi.Snapshot{{Name: "snap1", SnapTime: 1234567890, Description: "from store"}},
	}

	m.pollGuestSnapshots(context.Background(), "pve1", client)

	snapshot := m.state.GetSnapshot()
	if len(snapshot.PVEBackups.GuestSnapshots) != 2 {
		t.Fatalf("expected guest snapshots from canonical workloads, got %+v", snapshot.PVEBackups.GuestSnapshots)
	}
}

// A migrated guest keeps its snapshots, now listed by its new node. The old
// node's rows are the same snapshots, not a second set.
func TestMonitorPollGuestSnapshots_MigratedGuestIsListedOnce(t *testing.T) {
	t.Parallel()
	guest := func(id string, vmid int) unifiedresources.Resource {
		return unifiedresources.Resource{
			ID: id, Type: unifiedresources.ResourceTypeVM, Name: id, Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{Instance: "lab", NodeName: "node2", VMID: vmid},
		}
	}
	m := &Monitor{
		state:         models.NewState(),
		resourceStore: backupReadStateResourceStore([]unifiedresources.Resource{guest("vm-100", 100)}),
	}
	m.state.UpdateGuestSnapshotsForInstance("lab", []models.GuestSnapshot{
		{ID: "lab-node1-100-snap1", Name: "snap1", Node: "node1", Instance: "lab", Type: "qemu", VMID: 100},
		{ID: "lab-node1-200-snap1", Name: "snap1", Node: "node1", Instance: "lab", Type: "qemu", VMID: 200},
	})
	client := &mockPVEClientSnapshots{snapshots: []pveapi.Snapshot{{Name: "snap1", SnapTime: 1234567890}}}

	m.pollGuestSnapshots(context.Background(), "lab", client)

	got := map[int][]string{}
	for _, snap := range m.state.GetSnapshot().PVEBackups.GuestSnapshots {
		got[snap.VMID] = append(got[snap.VMID], snap.Node)
	}
	if len(got[100]) != 1 || got[100][0] != "node2" {
		t.Errorf("migrated guest listed under %v, want node2 only", got[100])
	}
	if len(got[200]) != 1 {
		t.Errorf("unread guest listed under %v, want its last reading kept", got[200])
	}
}

// What the recovery store holds from the old node goes too, even when Pulse
// restarted since the guest moved and has no earlier listing to compare.
func TestMonitorPollGuestSnapshots_MigratedGuestClearsStoredOldNode(t *testing.T) {
	t.Parallel()
	node := func(name, instance string) unifiedresources.Resource {
		return unifiedresources.Resource{
			ID: instance + "-" + name, Type: unifiedresources.ResourceTypeAgent, Name: name, Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{Instance: instance, NodeName: name},
		}
	}
	m := &Monitor{
		state:                 models.NewState(),
		recoveryIngestRunning: true, // hold the batch so the test can read it
		resourceStore: backupReadStateResourceStore([]unifiedresources.Resource{
			node("node1", "lab"), node("node2", "lab"), node("node9", "other"),
			{
				ID: "vm-100", Type: unifiedresources.ResourceTypeVM, Name: "vm-100", Status: unifiedresources.StatusOnline,
				Proxmox: &unifiedresources.ProxmoxData{Instance: "lab", NodeName: "node2", VMID: 100},
			},
		}),
	}
	m.pollGuestSnapshots(context.Background(), "lab", &mockPVEClientSnapshots{snapshots: []pveapi.Snapshot{{Name: "snap1", SnapTime: 1234567890}}})

	if len(m.recoveryIngestPending) != 1 || m.recoveryIngestPending[0].reconcile == nil {
		t.Fatalf("pending batches = %+v, want one that reconciles", m.recoveryIngestPending)
	}
	got := m.recoveryIngestPending[0].reconcile.snapshotGuests
	want := map[recoverystore.PVESnapshotGuest]struct{}{
		{Node: "node1", Kind: "qemu", VMID: 100}: {},
		{Node: "node2", Kind: "qemu", VMID: 100}: {},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("read scope = %v, want %v", got, want)
	}
}

func TestMonitorPollGuestSnapshots_RefreshesStaleCanonicalStoreForClusterGuest(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 16, 10, 0, 0, 0, time.UTC)
	state := models.NewState()
	state.UpdateVMsForInstance("homelab", []models.VM{{
		ID:       "homelab-pve-a-100",
		VMID:     100,
		Name:     "prod-vm",
		Node:     "pve-a",
		Instance: "homelab",
		Status:   "running",
		LastSeen: now,
	}})

	adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
	m := &Monitor{
		state:         state,
		resourceStore: adapter,
	}

	// This checks canonical guest lookup, not storage-budget exhaustion. The
	// timeout fake deliberately blocks snapshot sizing until the caller ends,
	// conflating an accepted listing with a cancelled publication.
	client := &mockPVEClientSnapshots{
		snapshots: []pveapi.Snapshot{{
			Name:        "cluster-snap",
			SnapTime:    now.Unix(),
			Description: "from fresh clustered guest state",
		}},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	m.pollGuestSnapshots(ctx, "homelab", client)

	snapshot := state.GetSnapshot()
	if len(snapshot.PVEBackups.GuestSnapshots) != 1 {
		t.Fatalf("expected one guest snapshot from fresh clustered guest state, got %+v", snapshot.PVEBackups.GuestSnapshots)
	}
	if got := snapshot.PVEBackups.GuestSnapshots[0]; got.Name != "cluster-snap" || got.Node != "pve-a" || got.Instance != "homelab" {
		t.Fatalf("unexpected guest snapshot: %+v", got)
	}

	if vms := adapter.VMs(); len(vms) != 1 || vms[0].Instance() != "homelab" || vms[0].Node() != "pve-a" {
		t.Fatalf("expected canonical store to refresh from fresh clustered guest state, got %+v", vms)
	}
}

func TestMonitorPollStorageBackupsWithNodes_UsesCanonicalReadStateForGuestNodeLookup(t *testing.T) {
	t.Parallel()
	m := &Monitor{
		state: models.NewState(),
		resourceStore: backupReadStateResourceStore([]unifiedresources.Resource{
			{
				ID:     "vm-store-100",
				Type:   unifiedresources.ResourceTypeVM,
				Name:   "vm100",
				Status: unifiedresources.StatusOnline,
				Proxmox: &unifiedresources.ProxmoxData{
					Instance: "pve1",
					NodeName: "node2",
					VMID:     100,
				},
			},
		}),
	}

	client := &canonicalBackupStorageClient{}
	nodes := []pveapi.Node{{Node: "node1", Status: "online"}}

	m.pollStorageBackupsWithNodes(context.Background(), "pve1", client, nodes, map[string]string{"node1": "online"})

	backups := m.state.GetSnapshot().PVEBackups.StorageBackups
	if len(backups) != 1 {
		t.Fatalf("expected one storage backup, got %+v", backups)
	}
	if backups[0].Node != "node2" {
		t.Fatalf("expected guest node from canonical read-state, got %q", backups[0].Node)
	}
}

func TestSyncGuestBackupTimesAndResourceStore_RefreshesCanonicalWorkloads(t *testing.T) {
	t.Parallel()
	stale := time.Date(2026, 1, 10, 2, 0, 0, 0, time.UTC)
	fresh := time.Date(2026, 3, 11, 10, 0, 0, 0, time.UTC)

	state := models.NewState()
	state.UpdateVMsForInstance("homelab", []models.VM{{
		ID:         "homelab-minipc-vm-100",
		VMID:       100,
		Name:       "docker",
		Node:       "minipc",
		Instance:   "homelab",
		Status:     "running",
		LastBackup: stale,
		LastSeen:   fresh,
	}})
	state.UpdatePBSBackups("pbs-docker", []models.PBSBackup{{
		ID:         "pbs-docker/store/minipc/vm/100/2026-03-11T10:00:00Z",
		Instance:   "pbs-docker",
		Datastore:  "store",
		Namespace:  "minipc",
		BackupType: "vm",
		VMID:       "100",
		BackupTime: fresh,
		Comment:    "docker",
	}})

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(state.GetSnapshot())
	adapter := unifiedresources.NewMonitorAdapter(registry)
	m := &Monitor{
		state:         state,
		resourceStore: adapter,
	}

	m.syncGuestBackupTimesAndResourceStore()

	snapshot := state.GetSnapshot()
	if len(snapshot.VMs) != 1 || !snapshot.VMs[0].LastBackup.Equal(fresh) {
		t.Fatalf("expected state VM last backup %v, got %+v", fresh, snapshot.VMs)
	}

	vms := adapter.VMs()
	if len(vms) != 1 {
		t.Fatalf("expected one canonical VM, got %d", len(vms))
	}
	if got := vms[0].LastBackup(); !got.Equal(fresh) {
		t.Fatalf("expected canonical VM last backup %v, got %v", fresh, got)
	}
}

func TestSyncGuestBackupTimesAndResourceStore_ClearsCanonicalStaleBackup(t *testing.T) {
	t.Parallel()
	stale := time.Date(2026, 1, 10, 2, 0, 0, 0, time.UTC)

	state := models.NewState()
	state.UpdateVMsForInstance("homelab", []models.VM{{
		ID:         "homelab-minipc-vm-100",
		VMID:       100,
		Name:       "docker",
		Node:       "minipc",
		Instance:   "homelab",
		Status:     "running",
		LastBackup: stale,
		LastSeen:   stale,
	}})

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(state.GetSnapshot())
	adapter := unifiedresources.NewMonitorAdapter(registry)
	m := &Monitor{
		state:         state,
		resourceStore: adapter,
	}

	m.syncGuestBackupTimesAndResourceStore()

	snapshot := state.GetSnapshot()
	if len(snapshot.VMs) != 1 || !snapshot.VMs[0].LastBackup.IsZero() {
		t.Fatalf("expected state VM last backup to clear, got %+v", snapshot.VMs)
	}

	vms := adapter.VMs()
	if len(vms) != 1 {
		t.Fatalf("expected one canonical VM, got %d", len(vms))
	}
	if got := vms[0].LastBackup(); !got.IsZero() {
		t.Fatalf("expected canonical VM last backup to clear, got %v", got)
	}
}

func TestBuildPBSGuestCandidates_UsesCanonicalReadState(t *testing.T) {
	t.Parallel()
	readState := backupReadState([]unifiedresources.Resource{
		{
			ID:     "vm-store-100",
			Type:   unifiedresources.ResourceTypeVM,
			Name:   "vm100",
			Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "nodeA",
				VMID:     100,
				SourceID: "pve1:nodeA:100",
			},
		},
		{
			ID:     "ct-store-200",
			Type:   unifiedresources.ResourceTypeSystemContainer,
			Name:   "ct200",
			Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "nodeB",
				VMID:     200,
				SourceID: "pve1:nodeB:200",
			},
		},
	})

	candidates := buildPBSGuestCandidates(readState)

	assertCandidate := func(key string, resourceType unifiedresources.ResourceType, node string, vmid int) {
		t.Helper()
		entries := candidates[key]
		if len(entries) != 1 {
			t.Fatalf("expected one candidate for %s, got %+v", key, entries)
		}
		if entries[0] != (proxmoxmapper.GuestCandidate{
			ResourceID:   fmt.Sprintf("%s-store-%d", map[unifiedresources.ResourceType]string{unifiedresources.ResourceTypeVM: "vm", unifiedresources.ResourceTypeSystemContainer: "ct"}[resourceType], vmid),
			SourceID:     fmt.Sprintf("pve1:%s:%d", node, vmid),
			ResourceType: resourceType,
			DisplayName:  fmt.Sprintf("%s%d", map[unifiedresources.ResourceType]string{unifiedresources.ResourceTypeVM: "vm", unifiedresources.ResourceTypeSystemContainer: "ct"}[resourceType], vmid),
			InstanceName: "pve1",
			NodeName:     node,
			VMID:         vmid,
		}) {
			t.Fatalf("unexpected candidate for %s: %+v", key, entries[0])
		}
	}

	assertCandidate("vm:100", unifiedresources.ResourceTypeVM, "nodeA", 100)
	assertCandidate("ct:200", unifiedresources.ResourceTypeSystemContainer, "nodeB", 200)
}

func TestBuildProxmoxGuestInfoIndex_UsesCanonicalReadState(t *testing.T) {
	t.Parallel()
	readState := backupReadState([]unifiedresources.Resource{
		{
			ID:     "vm-store-100",
			Type:   unifiedresources.ResourceTypeVM,
			Name:   "vm100",
			Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "nodeA",
				VMID:     100,
				SourceID: "pve1:nodeA:100",
			},
		},
		{
			ID:     "ct-store-200",
			Type:   unifiedresources.ResourceTypeSystemContainer,
			Name:   "ct200",
			Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{
				Instance: "pve1",
				NodeName: "nodeB",
				VMID:     200,
				SourceID: "pve1:nodeB:200",
			},
		},
	})

	index := buildProxmoxGuestInfoIndex(readState)

	assertInfo := func(key, resourceID, sourceID string, resourceType unifiedresources.ResourceType, name string) {
		t.Helper()
		info, ok := index[key]
		if !ok {
			t.Fatalf("expected info for %s, got none", key)
		}
		if info.ResourceType != resourceType {
			t.Errorf("expected type %v, got %v", resourceType, info.ResourceType)
		}
		if info.ResourceID != resourceID {
			t.Errorf("expected resource ID %q, got %q", resourceID, info.ResourceID)
		}
		if info.SourceID != sourceID {
			t.Errorf("expected source ID %q, got %q", sourceID, info.SourceID)
		}
		if info.Name != name {
			t.Errorf("expected name %q, got %q", name, info.Name)
		}
	}

	assertInfo("pve1|nodeA|100", "vm-store-100", "pve1:nodeA:100", unifiedresources.ResourceTypeVM, "vm100")
	assertInfo("pve1|nodeB|200", "ct-store-200", "pve1:nodeB:200", unifiedresources.ResourceTypeSystemContainer, "ct200")
}

// TestRetirePVEInstanceRuntimeClearsPBSGuestConfirmations verifies that
// retiring a consolidated PVE instance also drops its PVE-side PBS
// snapshot confirmations (#1639 evidence). Stale confirmations from a
// retired duplicate would make every snapshot it once listed look
// multi-confirmed and degrade collision attribution for the surviving
// instance.
func TestRetirePVEInstanceRuntimeClearsPBSGuestConfirmations(t *testing.T) {
	t.Parallel()
	backupTime := time.Date(2026, 7, 27, 1, 0, 0, 0, time.UTC)

	state := models.NewState()
	state.UpdateVMs([]models.VM{
		{VMID: 173, Name: "web", Instance: "cluster-a", Node: "node-a", Status: "running"},
		{VMID: 173, Name: "web", Instance: "cluster-b", Node: "node-b", Status: "running"},
	})
	state.UpdatePBSBackups("pbs-1", []models.PBSBackup{
		{ID: "a-173", VMID: "173", BackupType: "vm", BackupTime: backupTime, Instance: "pbs-1", Datastore: "backups"},
	})
	state.UpdatePBSGuestConfirmationsForInstance("cluster-a", []models.PBSGuestConfirmation{
		{Storage: "pbs-store", BackupType: "vm", VMID: 173, Time: backupTime.Unix()},
	})

	state.SyncGuestBackupTimes()
	for _, vm := range state.GetSnapshot().VMs {
		if vm.Instance == "cluster-a" && !vm.LastBackup.Equal(backupTime) {
			t.Fatalf("precondition: confirmed snapshot should attribute to cluster-a, got %v", vm.LastBackup)
		}
	}

	m := &Monitor{state: state}
	m.retirePVEInstanceRuntime("cluster-a")

	// Re-add the guest without confirmations: the retired instance's
	// evidence must be gone, so the collision VMID is unattributable again.
	state.UpdateVMs([]models.VM{
		{VMID: 173, Name: "web", Instance: "cluster-a", Node: "node-a", Status: "running"},
		{VMID: 173, Name: "web", Instance: "cluster-b", Node: "node-b", Status: "running"},
	})
	state.SyncGuestBackupTimes()
	for _, vm := range state.GetSnapshot().VMs {
		if vm.VMID == 173 && !vm.LastBackup.IsZero() {
			t.Fatalf("VM 173 on %s should be unattributable after retirement cleared confirmations, got %v", vm.Instance, vm.LastBackup)
		}
	}
}

func TestPollPBSBackups_DropsStaleCacheOnTerminalDatastoreError(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "/admin/datastore/archive/groups") {
					http.Error(w, `{"errors":"datastore does not exist"}`, status)
					return
				}
				http.NotFound(w, r)
			}))
			defer server.Close()

			client, err := pbs.NewClient(pbs.ClientConfig{
				Host:       server.URL,
				TokenName:  "root@pam!token",
				TokenValue: "secret",
			})
			if err != nil {
				t.Fatalf("failed to create PBS client: %v", err)
			}

			m := &Monitor{state: models.NewState()}
			m.state.UpdatePBSBackups("pbs1", []models.PBSBackup{
				{
					ID:         "pbs-pbs1-archive--vm-100-1700000000",
					Instance:   "pbs1",
					Datastore:  "archive",
					Namespace:  "",
					BackupType: "vm",
					VMID:       "100",
					BackupTime: time.Unix(1700000000, 0),
				},
			})

			m.pollPBSBackups(context.Background(), "pbs1", client, []models.PBSDatastore{
				{Name: "archive"},
			}, nil)

			snapshot := m.state.GetSnapshot()
			for _, backup := range snapshot.PBSBackups {
				if backup.Instance == "pbs1" {
					t.Fatalf("expected stale backups to be removed after terminal error, found: %+v", backup)
				}
			}
		})
	}
}

func TestPollPBSBackups_PreservesCacheOnTransientDatastoreError(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"response timeout quoting missing datastore", http.StatusRequestTimeout, "upstream API error 404: request timed out"},
		{"rate limit quoting forbidden", http.StatusTooManyRequests, "upstream API error 403: retry later"},
		{"server error", http.StatusInternalServerError, "temporary server issue"},
		{"gateway quoting forbidden", http.StatusBadGateway, "upstream API error 403: permission denied"},
		{"unavailable quoting missing datastore", http.StatusServiceUnavailable, "upstream API error 404: datastore does not exist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "/admin/datastore/archive/groups") {
					http.Error(w, tc.body, tc.status)
					return
				}
				http.NotFound(w, r)
			}))
			defer server.Close()

			client, err := pbs.NewClient(pbs.ClientConfig{
				Host:       server.URL,
				TokenName:  "root@pam!token",
				TokenValue: "secret",
			})
			if err != nil {
				t.Fatalf("failed to create PBS client: %v", err)
			}

			m := &Monitor{state: models.NewState()}
			original := models.PBSBackup{
				ID:         "pbs-pbs1-archive--vm-100-1700000000",
				Instance:   "pbs1",
				Datastore:  "archive",
				Namespace:  "",
				BackupType: "vm",
				VMID:       "100",
				BackupTime: time.Unix(1700000000, 0),
			}
			m.state.UpdatePBSBackups("pbs1", []models.PBSBackup{original})

			m.pollPBSBackups(context.Background(), "pbs1", client, []models.PBSDatastore{
				{Name: "archive"},
			}, nil)

			snapshot := m.state.GetSnapshot()
			var found bool
			for _, backup := range snapshot.PBSBackups {
				if backup.Instance == "pbs1" && backup.ID == original.ID {
					found = true
					break
				}
			}
			if !found {
				t.Fatal("expected cached backup to be preserved on transient error")
			}
		})
	}
}

func TestBackupArchivePlacementKeepsGuestKind(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		archive string
		current unifiedresources.ResourceType
		want    string
	}{
		{"qemu", unifiedresources.ResourceTypeVM, "migrated"},
		{"lxc", unifiedresources.ResourceTypeSystemContainer, "migrated"},
		{"qemu", unifiedresources.ResourceTypeSystemContainer, "read-node"},
		{"lxc", unifiedresources.ResourceTypeVM, "read-node"},
		// An explicit unknown kind has no guest placement, regardless of the
		// current VMID occupant. Keep the node that actually supplied the file.
		{"unknown", unifiedresources.ResourceTypeVM, "read-node"},
		{"unknown", unifiedresources.ResourceTypeSystemContainer, "read-node"},
	} {
		t.Run(tc.archive+"/"+string(tc.current), func(t *testing.T) {
			m := &Monitor{state: models.NewState(), resourceStore: backupReadStateResourceStore([]unifiedresources.Resource{{ID: "current-guest", Type: tc.current, Name: "current", Status: unifiedresources.StatusOnline, Proxmox: &unifiedresources.ProxmoxData{Instance: "site", NodeName: "migrated", VMID: 100}}})}
			client := &backupContentTypeClient{storage: "local", row: pveapi.StorageContent{Volid: "local:backup/vzdump-" + tc.archive + "-100.tar.zst", Content: "backup", VMID: 100, CTime: time.Now().Add(-time.Hour).Unix(), Size: 1024}}
			m.pollStorageBackupsWithNodes(context.Background(), "site", client, []pveapi.Node{{Node: "read-node"}}, map[string]string{"read-node": "online"})
			rows := m.state.GetSnapshot().PVEBackups.StorageBackups
			if len(rows) != 1 || rows[0].Node != tc.want || rows[0].StorageNode != "read-node" || rows[0].Type != tc.archive {
				t.Fatalf("archive kind borrowed wrong placement or lost read origin: %+v want=%s", rows, tc.want)
			}
		})
	}
}

// damagedTimeClient reports one file, snapshot and task whose times are
// milliseconds where seconds belong, which lands in the year 55840.
type damagedTimeClient struct {
	mockPVEClientExtra
}

const damagedUnixSeconds = int64(1_700_000_000_000)

func (damagedTimeClient) GetStorage(context.Context, string) ([]pveapi.Storage, error) {
	return []pveapi.Storage{{Storage: "local", Content: "backup", Type: "dir", Enabled: 1, Active: 1}}, nil
}

func (damagedTimeClient) GetStorageContent(context.Context, string, string) ([]pveapi.StorageContent, error) {
	return []pveapi.StorageContent{{Volid: "backup/vzdump-qemu-100.vma.zst", VMID: 100, Size: 1024, CTime: damagedUnixSeconds, Content: "backup"}}, nil
}

func (damagedTimeClient) GetVMSnapshots(context.Context, string, int) ([]pveapi.Snapshot, error) {
	return []pveapi.Snapshot{{Name: "before-upgrade", SnapTime: damagedUnixSeconds}}, nil
}

func (damagedTimeClient) GetBackupTasks(context.Context) ([]pveapi.Task, error) {
	return []pveapi.Task{{UPID: "UPID:a", Node: "node1", Type: "vzdump", ID: "100", Status: "OK", StartTime: damagedUnixSeconds, EndTime: damagedUnixSeconds + 1}}, nil
}

func TestProviderTimesPastYear9999KeepBackupsAndResourcesEncodable(t *testing.T) {
	t.Parallel()
	state := models.NewState()
	state.UpdateVMsForInstance("pve1", []models.VM{{ID: "pve1:node1:100", VMID: 100, Name: "vm100", Node: "node1", Instance: "pve1", Type: "qemu", Status: "running", LastSeen: time.Now()}})
	m := &Monitor{state: state}
	client := &damagedTimeClient{}

	m.pollStorageBackupsWithNodes(context.Background(), "pve1", client, []pveapi.Node{{Node: "node1", Status: "online"}}, map[string]string{"node1": "online"})
	m.pollGuestSnapshots(context.Background(), "pve1", client)
	m.pollBackupTasks(context.Background(), "pve1", client)
	state.SyncGuestBackupTimes()

	backups := state.GetSnapshot().PVEBackups
	if len(backups.StorageBackups) != 1 || len(backups.GuestSnapshots) != 1 || len(backups.BackupTasks) != 1 {
		t.Fatalf("backups = %+v, want the archive, the snapshot and the task kept", backups)
	}
	if _, err := json.Marshal(backups); err != nil {
		t.Errorf("encode PVE backups: %v", err)
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(state.GetSnapshot())
	if _, err := json.Marshal(registry.List()); err != nil {
		t.Errorf("encode resources: %v", err)
	}
	if _, err := json.Marshal(convertPBSSnapshots("pbs", "store", "", []pbs.BackupSnapshot{{BackupType: "vm", BackupID: "100", BackupTime: damagedUnixSeconds}})); err != nil {
		t.Errorf("encode PBS backups: %v", err)
	}
	jobs := pbsJobHealthEvidenceFromFacts([]pbs.JobHealthEvidence{{ID: "sync-1", LastRunEndtime: damagedUnixSeconds, NextRun: damagedUnixSeconds}}, time.Now())
	if _, err := json.Marshal(jobs); err != nil {
		t.Errorf("encode PBS jobs: %v", err)
	}
	if state := jobs[0].Freshness.State; state != "unknown" {
		t.Errorf("PBS job freshness = %q, want unknown for unreadable times", state)
	}
}
