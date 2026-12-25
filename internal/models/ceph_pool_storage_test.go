package models

import "testing"

func TestStorageFromCephPool(t *testing.T) {
	cluster := CephCluster{
		Instance: "Main",
		Health:   "HEALTH_OK",
	}
	pool := CephPool{
		ID:             7,
		Name:           "data_replication",
		StoredBytes:    70,
		AvailableBytes: 30,
		Objects:        12,
		PercentUsed:    70,
	}

	storage := StorageFromCephPool(cluster, pool)

	if storage.ID != "Main-ceph-pool-data_replication" {
		t.Fatalf("ID = %q, want Main-ceph-pool-data_replication", storage.ID)
	}
	if len(storage.AliasIDs) != 1 || storage.AliasIDs[0] != "agent:Main-ceph-pool-data_replication" {
		t.Fatalf("AliasIDs = %#v, want agent-prefixed Ceph pool alias", storage.AliasIDs)
	}
	if storage.Name != "data_replication" || storage.Pool != "data_replication" {
		t.Fatalf("name/pool = %q/%q, want data_replication", storage.Name, storage.Pool)
	}
	if storage.Type != "ceph" || !storage.Shared || !storage.Enabled || !storage.Active {
		t.Fatalf("unexpected storage flags: %+v", storage)
	}
	if storage.Total != 100 || storage.Used != 70 || storage.Free != 30 || storage.Usage != 70 {
		t.Fatalf("unexpected capacity projection: %+v", storage)
	}
}

// HEALTH_ERR is about the cluster, which has its own alert. It does not say
// that a pool cannot be used.
func TestCephPoolStaysAvailableWhenItsClusterReportsAnError(t *testing.T) {
	storage := StorageFromCephPool(CephCluster{Instance: "lab", Health: "HEALTH_ERR"}, CephPool{Name: "rbd", AvailableBytes: 100})
	if storage.Status != "available" || !storage.Active {
		t.Fatalf("pool status = %q, active = %t, want available", storage.Status, storage.Active)
	}
}
