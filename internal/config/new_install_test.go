package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRecognisesOnlyAnEmptyDataDirectoryAsNew(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	load := func() bool {
		t.Helper()
		cfg, err := LoadWithoutLoggingInit()
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		return cfg.NewInstall
	}

	if !load() {
		t.Fatal("the first start in an empty data directory is a new install")
	}
	if load() {
		t.Fatal("a later start is not a new install")
	}
	if err := os.Remove(filepath.Join(dir, "system.json")); err != nil {
		t.Fatal(err)
	}
	if load() {
		t.Fatal("losing system.json must not make an install in use look new")
	}
}
