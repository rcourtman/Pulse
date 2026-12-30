package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPVEInstanceDisableGuestAgentReadsCopyMergeAndPersistence(t *testing.T) {
	t.Parallel()

	t.Run("DeepCopy and merge preserve DisableGuestAgentReads", func(t *testing.T) {
		orig := PVEInstance{
			Name:                   "quiet-pve",
			Host:                   "https://10.0.0.10:8006",
			DisableGuestAgentReads: true,
		}
		copied := orig.DeepCopy()
		if !copied.DisableGuestAgentReads {
			t.Fatal("DeepCopy lost DisableGuestAgentReads")
		}

		dst := PVEInstance{Name: "target", Host: "https://10.0.0.10:8006"}
		mergePVEInstanceData(&dst, orig)
		if !dst.DisableGuestAgentReads {
			t.Fatal("mergePVEInstanceData did not carry DisableGuestAgentReads from src")
		}

		dstEnabled := PVEInstance{Name: "target", DisableGuestAgentReads: true}
		mergePVEInstanceData(&dstEnabled, PVEInstance{Name: "src", DisableGuestAgentReads: false})
		if !dstEnabled.DisableGuestAgentReads {
			t.Fatal("mergePVEInstanceData cleared dst DisableGuestAgentReads")
		}
	})

	t.Run("SaveNodesConfig and LoadNodesConfig round-trip and legacy default", func(t *testing.T) {
		dir := t.TempDir()
		persistence := NewConfigPersistence(dir)

		saved := []PVEInstance{
			{
				Name:                   "quiet-pve",
				Host:                   "https://10.0.0.11:8006",
				TokenName:              "pulse@pve!monitor",
				TokenValue:             "synthetic-secret",
				DisableGuestAgentReads: true,
			},
			{
				Name:                   "default-pve",
				Host:                   "https://10.0.0.12:8006",
				TokenName:              "pulse@pve!monitor",
				TokenValue:             "synthetic-secret",
				DisableGuestAgentReads: false,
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
		if !loaded.PVEInstances[0].DisableGuestAgentReads {
			t.Fatalf("expected quiet-pve DisableGuestAgentReads=true, got %+v", loaded.PVEInstances[0])
		}
		if loaded.PVEInstances[1].DisableGuestAgentReads {
			t.Fatalf("expected default-pve DisableGuestAgentReads=false, got %+v", loaded.PVEInstances[1])
		}

		// Legacy nodes.enc without disableGuestAgentReads defaults to false.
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
		if len(legacyLoaded.PVEInstances) != 1 || legacyLoaded.PVEInstances[0].DisableGuestAgentReads {
			t.Fatalf("legacy PVEInstance unexpectedly enabled DisableGuestAgentReads: %+v", legacyLoaded.PVEInstances)
		}
	})
}
