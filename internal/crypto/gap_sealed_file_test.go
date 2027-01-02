package crypto

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

type gapDocument struct {
	Token string `json:"token"`
}

func writeGapKey(t *testing.T, dir string, fill byte) {
	t.Helper()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, encryptionKeyLength))
	if err := os.WriteFile(filepath.Join(dir, encryptionKeyFileName), []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Sealed files hold sign-ins and approvals. They must come back after a
// restart, be private and encrypted, and an unreadable one must be reported
// and kept so that it can be read again with the right key.
func TestGapSealedFileKeepsDocumentAcrossRestartAndWrongKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sign-in.enc")
	writeGapKey(t, dir, 1)

	fresh := gapDocument{Token: "default"}
	file, err := OpenSealedFile(dir, "sign-in.enc", &fresh)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Token != "default" {
		t.Fatalf("a missing file changed the document: %+v", fresh)
	}
	if err := file.Save(gapDocument{Token: "first-secret"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := file.Save(gapDocument{Token: "second-secret"}); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(saved, []byte("second-secret")) {
		t.Fatal("document is readable on disk")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v; want 0600", info.Mode(), err)
	}

	writeGapKey(t, dir, 2)
	var wrong gapDocument
	if _, err := OpenSealedFile(dir, "sign-in.enc", &wrong); err == nil {
		t.Fatal("an unreadable document was reported as empty")
	}
	// The running process must not seal new data with a key that is gone.
	if err := file.Save(gapDocument{Token: "orphan"}); err == nil {
		t.Fatal("saved although the key on disk had changed")
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, saved) {
		t.Fatal("unreadable document was changed")
	}

	writeGapKey(t, dir, 1)
	var got gapDocument
	if _, err := OpenSealedFile(dir, "sign-in.enc", &got); err != nil || got.Token != "second-secret" {
		t.Fatalf("after restart = %+v, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("left behind in the data directory: %v, %v", entries, err)
	}
}

// Looking at a data directory must not create a key in it: a key made up next
// to files whose own key is only missing would hide that they cannot be read.
func TestGapReadOnlyKeyLoadCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	manager, err := LoadCryptoManagerReadOnlyAt(dir)
	if err != nil || manager != nil {
		t.Fatalf("without a key = %v, %v; want nil, nil", manager, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("created files: %v, %v", entries, err)
	}
	if err := os.WriteFile(filepath.Join(dir, encryptionKeyFileName), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCryptoManagerReadOnlyAt(dir); err == nil {
		t.Fatal("a damaged key was reported as no key")
	}
}
