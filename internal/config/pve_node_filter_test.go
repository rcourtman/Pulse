package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestPVEInstanceNodeFilterHelpers(t *testing.T) {
	t.Parallel()

	t.Run("normalize trims drops empty and deduplicates case-insensitively", func(t *testing.T) {
		got := NormalizePVENodeFilterList([]string{" pve1 ", "", "   ", "PVE1", "pve2", "Pve2"})
		want := []string{"pve1", "pve2"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("NormalizePVENodeFilterList() = %#v, want %#v", got, want)
		}
		if got := NormalizePVENodeFilterList([]string{"", "   "}); got != nil {
			t.Fatalf("NormalizePVENodeFilterList(blank) = %#v, want nil", got)
		}
	})

	t.Run("allows node semantics", func(t *testing.T) {
		var nilInstance *PVEInstance
		if nilInstance.HasNodeFilter() || !nilInstance.AllowsNode("pve1") {
			t.Fatal("nil PVEInstance must allow all nodes")
		}

		all := &PVEInstance{}
		if all.HasNodeFilter() || !all.AllowsNode("pve1") || !all.AllowsNode("") {
			t.Fatal("empty filters must allow all nodes")
		}

		includeOnly := &PVEInstance{IncludeNodes: []string{" pve1 ", "PVE2"}}
		if !includeOnly.HasNodeFilter() {
			t.Fatal("includeOnly should report HasNodeFilter() == true")
		}
		if !includeOnly.AllowsNode("pve1") || !includeOnly.AllowsNode("pve2") || includeOnly.AllowsNode("pve3") || includeOnly.AllowsNode("") {
			t.Fatal("includeOnly failed case-insensitive whitelist check")
		}

		excludeOnly := &PVEInstance{ExcludeNodes: []string{"pve3"}}
		if !excludeOnly.HasNodeFilter() {
			t.Fatal("excludeOnly should report HasNodeFilter() == true")
		}
		if !excludeOnly.AllowsNode("pve1") || excludeOnly.AllowsNode("PVE3") {
			t.Fatal("excludeOnly failed case-insensitive denylist check")
		}

		combined := &PVEInstance{
			IncludeNodes: []string{"pve1", "pve2"},
			ExcludeNodes: []string{"PVE2"},
		}
		if !combined.AllowsNode("pve1") || combined.AllowsNode("pve2") || combined.AllowsNode("pve3") {
			t.Fatal("exclude must take precedence over include")
		}
	})

	t.Run("DeepCopy and merge preserve and isolate node filter slices", func(t *testing.T) {
		orig := PVEInstance{
			Name:         "dept-cluster",
			Host:         "https://10.0.0.1:8006",
			IncludeNodes: []string{"pve1", "pve2"},
			ExcludeNodes: []string{"pve3"},
		}
		copied := orig.DeepCopy()
		copied.IncludeNodes[0] = "mutated"
		copied.ExcludeNodes[0] = "mutated"
		if orig.IncludeNodes[0] != "pve1" || orig.ExcludeNodes[0] != "pve3" {
			t.Fatalf("DeepCopy mutated original slices: %+v", orig)
		}

		dst := PVEInstance{Name: "target", Host: "https://10.0.0.1:8006"}
		mergePVEInstanceData(&dst, orig)
		if !reflect.DeepEqual(dst.IncludeNodes, []string{"pve1", "pve2"}) || !reflect.DeepEqual(dst.ExcludeNodes, []string{"pve3"}) {
			t.Fatalf("mergePVEInstanceData did not copy filters: %+v", dst)
		}

		dstExplicit := PVEInstance{Name: "target", IncludeNodes: []string{"pve9"}}
		mergePVEInstanceData(&dstExplicit, orig)
		if !reflect.DeepEqual(dstExplicit.IncludeNodes, []string{"pve9"}) {
			t.Fatalf("mergePVEInstanceData overwrote existing IncludeNodes: %+v", dstExplicit)
		}
	})
}

func TestPVENodeFilterPersistenceRoundTripAndBackwardCompatibility(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	persistence := NewConfigPersistence(dir)

	saved := []PVEInstance{
		{
			Name:         "shared-cluster",
			Host:         "https://10.0.0.1:8006",
			TokenName:    "dept@pve!monitor",
			TokenValue:   "synthetic-secret",
			IsCluster:    true,
			ClusterName:  "multi-dept",
			IncludeNodes: []string{"pve1", "pve2"},
			ExcludeNodes: []string{"pve4"},
		},
	}
	if err := persistence.SaveNodesConfig(saved, nil, nil); err != nil {
		t.Fatalf("SaveNodesConfig() error = %v", err)
	}

	loaded, err := persistence.LoadNodesConfig()
	if err != nil {
		t.Fatalf("LoadNodesConfig() error = %v", err)
	}
	if len(loaded.PVEInstances) != 1 {
		t.Fatalf("loaded %d PVEInstances, want 1", len(loaded.PVEInstances))
	}
	got := loaded.PVEInstances[0]
	if !reflect.DeepEqual(got.IncludeNodes, []string{"pve1", "pve2"}) || !reflect.DeepEqual(got.ExcludeNodes, []string{"pve4"}) {
		t.Fatalf("loaded filters = include:%#v exclude:%#v, want [pve1 pve2] / [pve4]", got.IncludeNodes, got.ExcludeNodes)
	}

	// Legacy encrypted nodes.enc without includeNodes/excludeNodes loads cleanly with empty filters.
	legacyDir := t.TempDir()
	legacyPersistence := NewConfigPersistence(legacyDir)
	legacyJSON := `{"pveInstances":[{"Name":"legacy-pve","Host":"https://10.0.0.2:8006","MonitorVMs":true}]}`
	encrypted, err := legacyPersistence.crypto.Encrypt([]byte(legacyJSON))
	if err != nil {
		t.Fatalf("encrypt legacy nodes config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "nodes.enc"), encrypted, 0o600); err != nil {
		t.Fatalf("write legacy nodes.enc: %v", err)
	}
	legacyLoaded, err := legacyPersistence.LoadNodesConfig()
	if err != nil {
		t.Fatalf("LoadNodesConfig(legacy) error = %v", err)
	}
	if len(legacyLoaded.PVEInstances) != 1 || legacyLoaded.PVEInstances[0].HasNodeFilter() {
		t.Fatalf("legacy PVEInstance unexpectedly has node filter: %+v", legacyLoaded.PVEInstances)
	}
}
