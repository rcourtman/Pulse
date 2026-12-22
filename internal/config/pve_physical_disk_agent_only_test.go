package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPVEInstancePhysicalDiskAgentOnlyCopyMergeAndPersistence(t *testing.T) {
	t.Parallel()

	t.Run("DeepCopy and merge preserve PhysicalDiskAgentOnly", func(t *testing.T) {
		orig := PVEInstance{
			Name:                  "nas-pve",
			Host:                  "https://10.0.0.10:8006",
			PhysicalDiskAgentOnly: true,
		}
		copied := orig.DeepCopy()
		if !copied.PhysicalDiskAgentOnly {
			t.Fatal("DeepCopy lost PhysicalDiskAgentOnly")
		}

		dst := PVEInstance{Name: "target", Host: "https://10.0.0.10:8006"}
		mergePVEInstanceData(&dst, orig)
		if !dst.PhysicalDiskAgentOnly {
			t.Fatal("mergePVEInstanceData did not carry PhysicalDiskAgentOnly from src")
		}

		dstEnabled := PVEInstance{Name: "target", PhysicalDiskAgentOnly: true}
		mergePVEInstanceData(&dstEnabled, PVEInstance{Name: "src", PhysicalDiskAgentOnly: false})
		if !dstEnabled.PhysicalDiskAgentOnly {
			t.Fatal("mergePVEInstanceData cleared dst PhysicalDiskAgentOnly")
		}
	})

	t.Run("SaveNodesConfig and LoadNodesConfig round-trip and legacy default", func(t *testing.T) {
		dir := t.TempDir()
		persistence := NewConfigPersistence(dir)

		saved := []PVEInstance{
			{
				Name:                       "standby-pve",
				Host:                       "https://10.0.0.11:8006",
				TokenName:                  "pulse@pve!monitor",
				TokenValue:                 "synthetic-secret",
				PhysicalDiskPollingMinutes: 360,
				PhysicalDiskAgentOnly:      true,
			},
			{
				Name:                  "default-pve",
				Host:                  "https://10.0.0.12:8006",
				TokenName:             "pulse@pve!monitor",
				TokenValue:            "synthetic-secret",
				PhysicalDiskAgentOnly: false,
			},
		}
		if err := persistence.SaveNodesConfig(saved, nil, nil); err != nil {
			t.Fatalf("SaveNodesConfig() error = %v", err)
		}

		loaded, err := persistence.LoadNodesConfig()
		if err != nil {
			t.Fatalf("LoadNodesConfig() error = %v", err)
		}
		if len(loaded.PVEInstances) != 2 {
			t.Fatalf("loaded %d PVEInstances, want 2", len(loaded.PVEInstances))
		}
		if !loaded.PVEInstances[0].PhysicalDiskAgentOnly {
			t.Fatalf("expected standby-pve PhysicalDiskAgentOnly=true, got %+v", loaded.PVEInstances[0])
		}
		if loaded.PVEInstances[1].PhysicalDiskAgentOnly {
			t.Fatalf("expected default-pve PhysicalDiskAgentOnly=false, got %+v", loaded.PVEInstances[1])
		}

		// Legacy nodes.enc without physicalDiskAgentOnly defaults to false.
		legacyDir := t.TempDir()
		legacyPersistence := NewConfigPersistence(legacyDir)
		legacyJSON := `{"pveInstances":[{"Name":"legacy-pve","Host":"https://10.0.0.13:8006","MonitorVMs":true}]}`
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
		if len(legacyLoaded.PVEInstances) != 1 || legacyLoaded.PVEInstances[0].PhysicalDiskAgentOnly {
			t.Fatalf("legacy PVEInstance unexpectedly enabled PhysicalDiskAgentOnly: %+v", legacyLoaded.PVEInstances)
		}
	})
}
