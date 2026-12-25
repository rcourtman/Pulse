package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
)

// A kill can land between any two file operations of an import. Whatever it
// leaves behind, startup must settle on the old settings or the imported ones,
// never a mix, a missing file, or a server that refuses to start.
func TestRecoverInterruptedImportsSettlesEveryCrashPoint(t *testing.T) {
	const passphrase = "correct horse battery"
	seed := func(dir, name string) *ConfigPersistence {
		t.Helper()
		c := NewConfigPersistence(dir)
		if err := c.SaveNodesConfig([]PVEInstance{{Name: name, Host: "https://" + name + ":8006"}}, nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := c.SaveEmailConfig(notifications.EmailConfig{From: name}); err != nil {
			t.Fatal(err)
		}
		token, err := NewAPITokenRecord(name+"-0123456789abcdef0123456789abcdef", name, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.SaveAPITokens([]APITokenRecord{*token}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	archive, err := seed(t.TempDir(), "imported").ExportConfig(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	live := t.TempDir()
	target := seed(live, "original")
	created := filepath.Join(live, "webhooks.enc") // absent until the import creates it
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Fatalf("webhooks.enc before import: %v", err)
	}
	before := configFiles(t, live)

	var crashes []string
	snapshot := func() {
		dir := filepath.Join(t.TempDir(), "data")
		if err := os.CopyFS(dir, os.DirFS(live)); err != nil {
			t.Fatal(err)
		}
		crashes = append(crashes, dir)
	}
	replace, remove := replaceImportFileDurable, removeImportFileDurable
	t.Cleanup(func() {
		replaceImportFileDurable, removeImportFileDurable, testHookSyncDir = replace, remove, nil
	})
	replaceImportFileDurable = func(src, dst string) error { snapshot(); return replace(src, dst) }
	testHookSyncDir = func(string) error { snapshot(); return nil }
	if err := target.ImportConfig(archive, passphrase); err != nil {
		t.Fatal(err)
	}
	replaceImportFileDurable, testHookSyncDir = replace, nil
	after := configFiles(t, live)

	restored, kept := 0, 0
	for i, dir := range crashes {
		if err := RecoverInterruptedImports(dir); err != nil {
			t.Fatalf("crash %d: %v", i, err)
		}
		switch got := configFiles(t, dir); {
		case reflect.DeepEqual(got, before):
			restored++
		case reflect.DeepEqual(got, after):
			kept++
		default:
			t.Errorf("crash %d left neither the old nor the imported configuration", i)
		}
		if NewConfigPersistence(dir).HasRootTokensImportRollbackFailed() {
			t.Errorf("crash %d left API tokens fenced, so Pulse would not start", i)
		}
	}
	if restored == 0 || kept == 0 {
		t.Fatalf("crash points restored=%d kept=%d, want both", restored, kept)
	}
}

// configFiles reads every settled file, leaving out the telemetry fence that
// deliberately outlives a committed import.
func configFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.Name() == rootConsentImportFenceMarker {
			continue
		}
		if entry.IsDir() {
			files[entry.Name()] = "directory"
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(data)
	}
	return files
}

// An older Pulse ignores the journal, so settings may have been saved between
// the crash and the start that settles it. Those saves must survive.
func TestRecoverInterruptedImportsKeepsLaterSaves(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("imported", "imported")
	sum, err := hashFile(filepath.Join(dir, "imported"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "imported")); err != nil {
		t.Fatal(err)
	}
	write("system.json", "saved later")
	write("system.json.import-backup-T1", "before import")
	write("webhooks.enc", "saved later")
	write("alerts.json", "imported")
	write("alerts.json.import-backup-T1", "before import")
	write("email.enc", "imported")
	if err := writeImportJournal(dir, importJournal{Timestamp: "T1", Targets: []importJournalTarget{
		{Path: "system.json", Existed: true, SHA256: sum},
		{Path: "webhooks.enc", SHA256: sum},
		{Path: "alerts.json", Existed: true, SHA256: sum},
		{Path: "email.enc", SHA256: sum},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := RecoverInterruptedImports(dir); err != nil {
		t.Fatal(err)
	}
	got := configFiles(t, dir)
	want := map[string]string{
		"system.json":                  "saved later",
		"system.json.import-backup-T1": "before import",
		"webhooks.enc":                 "saved later",
		"alerts.json":                  "before import",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("files after recovery = %v, want %v", got, want)
	}
}

func TestRecoverInterruptedImportsIgnoresStrayFileInOrgs(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "orgs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "orgs", "notes.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverInterruptedImports(dir); err != nil {
		t.Fatalf("a stray file stopped startup: %v", err)
	}
}

// "pulse config import" can be repeated without a server start in between. If
// the second import fails too, the settings from before the first must return.
func TestImportSettlesEarlierInterruptedImport(t *testing.T) {
	dir := t.TempDir()
	c := NewConfigPersistence(dir)
	if err := c.SaveEmailConfig(notifications.EmailConfig{From: "original"}); err != nil {
		t.Fatal(err)
	}
	archive, err := c.ExportConfig("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	email := filepath.Join(dir, "email.enc")
	if err := os.Rename(email, importBackupPath(email, "T1")); err != nil {
		t.Fatal(err)
	}
	if err := writeImportJournal(dir, importJournal{Timestamp: "T1", Targets: []importJournalTarget{{Path: "email.enc", Existed: true}}}); err != nil {
		t.Fatal(err)
	}
	replace := replaceImportFileDurable
	t.Cleanup(func() { replaceImportFileDurable = replace })
	replaceImportFileDurable = func(src, dst string) error {
		if filepath.Base(filepath.Dir(src)) != filepath.Base(dir) {
			return os.ErrPermission // refuse to publish any staged file
		}
		return replace(src, dst)
	}
	if err := c.ImportConfig(archive, "correct horse battery"); err == nil {
		t.Fatal("second import unexpectedly succeeded")
	}
	replaceImportFileDurable = replace
	if cfg, err := NewConfigPersistence(dir).LoadEmailConfig(); err != nil || cfg.From != "original" {
		t.Fatalf("original settings lost: %+v, %v", cfg, err)
	}
}

// The key guard lists its files by name, so a new store must be added there.
func TestMissingKeyGuardCoversEverySealedStore(t *testing.T) {
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), "absent-key"))
	stores := reflect.ValueOf(NewConfigPersistence(t.TempDir())).Elem()
	checked := 0
	for i := 0; i < stores.NumField(); i++ {
		if stores.Field(i).Kind() != reflect.String || filepath.Ext(stores.Field(i).String()) != ".enc" {
			continue
		}
		checked++
		dir := t.TempDir()
		name := filepath.Base(stores.Field(i).String())
		if err := os.WriteFile(filepath.Join(dir, name), []byte("ciphertext"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := newConfigPersistence(dir); err == nil {
			t.Errorf("a new key was made although %s exists", name)
		}
	}
	if checked < 10 {
		t.Fatalf("checked only %d stores", checked)
	}
}
