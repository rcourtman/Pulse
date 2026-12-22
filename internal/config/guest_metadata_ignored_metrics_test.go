package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestNormalizeGuestIgnoredMetrics(t *testing.T) {
	t.Parallel()

	t.Run("empty and nil normalize to nil", func(t *testing.T) {
		for _, input := range [][]string{nil, {}} {
			got, err := NormalizeGuestIgnoredMetrics(input)
			if err != nil {
				t.Fatalf("NormalizeGuestIgnoredMetrics(%#v) unexpected err: %v", input, err)
			}
			if got != nil {
				t.Fatalf("NormalizeGuestIgnoredMetrics(%#v) = %#v, want nil", input, got)
			}
		}
	})

	t.Run("trims lowercases deduplicates and sorts allowlisted keys", func(t *testing.T) {
		got, err := NormalizeGuestIgnoredMetrics([]string{" Memory ", "CPU", "disk", "memory", " cpu"})
		if err != nil {
			t.Fatalf("NormalizeGuestIgnoredMetrics() unexpected err: %v", err)
		}
		want := []string{"cpu", "disk", "memory"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("NormalizeGuestIgnoredMetrics() = %#v, want %#v", got, want)
		}
	})

	t.Run("rejects unknown blank control characters and oversized lists", func(t *testing.T) {
		badCases := [][]string{
			{"network"},
			{"cpu", "iops"},
			{""},
			{"   "},
			{"cpu\n"},
			{"\rdisk"},
			{"memory\x00"},
		}
		for _, bad := range badCases {
			if got, err := NormalizeGuestIgnoredMetrics(bad); err == nil {
				t.Fatalf("NormalizeGuestIgnoredMetrics(%#v) = %#v, want error", bad, got)
			}
		}

		oversized := make([]string, maxGuestIgnoredMetricEntries+1)
		for i := range oversized {
			oversized[i] = "memory"
		}
		if got, err := NormalizeGuestIgnoredMetrics(oversized); err == nil {
			t.Fatalf("NormalizeGuestIgnoredMetrics(oversized) = %#v, want error", got)
		}
	})
}

func TestGuestMetadataStore_IgnoredMetricsCloneRememberIdentityAndRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	store := NewGuestMetadataStore(dir, nil)

	input := &GuestMetadata{
		Description:    "Cisco C9800-CL WLC",
		Tags:           []string{"appliance"},
		IgnoredMetrics: []string{"memory"},
	}
	if err := store.Set("pve1:node1:100", input); err != nil {
		t.Fatalf("Set() error = %v", err)
	}

	// Mutating caller slice must not affect stored metadata.
	input.IgnoredMetrics[0] = "cpu"
	got := store.Get("pve1:node1:100")
	if !reflect.DeepEqual(got.IgnoredMetrics, []string{"memory"}) {
		t.Fatalf("Get() IgnoredMetrics = %#v, want [memory]", got.IgnoredMetrics)
	}

	// Mutating returned slice must not affect stored metadata.
	got.IgnoredMetrics[0] = "disk"
	if again := store.Get("pve1:node1:100"); !reflect.DeepEqual(again.IgnoredMetrics, []string{"memory"}) {
		t.Fatalf("Get() returned aliased IgnoredMetrics slice: %#v", again.IgnoredMetrics)
	}

	// RememberIdentity must preserve IgnoredMetrics and persist it cleanly.
	if err := store.RememberIdentity("pve1:node1:100", "c9800-cl", "qemu"); err != nil {
		t.Fatalf("RememberIdentity() error = %v", err)
	}
	if !store.WaitForPendingWrites(2 * time.Second) {
		t.Fatal("timed out waiting for RememberIdentity write")
	}
	afterIdentity := store.Get("pve1:node1:100")
	if afterIdentity.LastKnownName != "c9800-cl" || afterIdentity.LastKnownType != "qemu" {
		t.Fatalf("RememberIdentity did not update identity: %+v", afterIdentity)
	}
	if !reflect.DeepEqual(afterIdentity.IgnoredMetrics, []string{"memory"}) {
		t.Fatalf("RememberIdentity dropped IgnoredMetrics: %+v", afterIdentity)
	}

	// Reload from disk preserves IgnoredMetrics.
	reloaded := NewGuestMetadataStore(dir, nil)
	fromDisk := reloaded.Get("pve1:node1:100")
	if fromDisk == nil || !reflect.DeepEqual(fromDisk.IgnoredMetrics, []string{"memory"}) {
		t.Fatalf("reloaded IgnoredMetrics = %+v, want [memory]", fromDisk)
	}

	// Legacy guest_metadata.json without ignoredMetrics loads cleanly.
	legacyDir := t.TempDir()
	legacyJSON := `{"pve1:node1:101":{"id":"pve1:node1:101","description":"legacy"}}`
	if err := os.WriteFile(filepath.Join(legacyDir, "guest_metadata.json"), []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy guest_metadata.json: %v", err)
	}
	legacyStore := NewGuestMetadataStore(legacyDir, nil)
	legacyMeta := legacyStore.Get("pve1:node1:101")
	if legacyMeta == nil || legacyMeta.IgnoredMetrics != nil {
		t.Fatalf("expected nil IgnoredMetrics for legacy record, got %+v", legacyMeta)
	}

	// ExportConfig -> ImportConfig round-trip preserves IgnoredMetrics.
	srcPersistence := NewConfigPersistence(t.TempDir())
	if err := srcPersistence.GetGuestMetadataStore().Set("pve1:node1:100", &GuestMetadata{
		Description:    "Cisco C9800-CL WLC",
		IgnoredMetrics: []string{"cpu", "memory"},
	}); err != nil {
		t.Fatalf("seed export guest metadata: %v", err)
	}
	archive, err := srcPersistence.ExportConfig("test-passphrase-2639")
	if err != nil {
		t.Fatalf("ExportConfig() error = %v", err)
	}
	dstPersistence := NewConfigPersistence(t.TempDir())
	if err := dstPersistence.ImportConfig(archive, "test-passphrase-2639"); err != nil {
		t.Fatalf("ImportConfig() error = %v", err)
	}
	imported := dstPersistence.GetGuestMetadataStore().Get("pve1:node1:100")
	if imported == nil || !reflect.DeepEqual(imported.IgnoredMetrics, []string{"cpu", "memory"}) {
		t.Fatalf("imported IgnoredMetrics = %+v, want [cpu memory]", imported)
	}
}
