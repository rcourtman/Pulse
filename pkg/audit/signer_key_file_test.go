package audit

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// A signing key that exists but cannot be read must never be replaced: events
// signed with it could then never be verified again.
func TestNewSignerKeepsKeyItCannotRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// A directory fails to read on every platform and for every user.
	keyPath := filepath.Join(dir, ".audit-signing.key")
	if err := os.Mkdir(keyPath, 0o700); err != nil {
		t.Fatal(err)
	}

	signer, err := NewSigner(dir, newMockCryptoManager())
	if err == nil {
		t.Fatalf("NewSigner started with a new key although the saved one could not be read: %+v", signer)
	}
	if !bytes.Contains([]byte(err.Error()), []byte("read audit signing key")) {
		t.Fatalf("error does not say the key could not be read: %v", err)
	}
}

// The key must be replaced whole. Writing it in place would leave half a key
// after a crash or on a full disk, and Pulse would then refuse to start.
func TestNewSignerReplacesLegacyKeyFileWhole(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	keyPath := filepath.Join(dir, ".audit-signing.key")
	legacy := []byte("0123456789abcdef0123456789abcdef")
	if err := os.WriteFile(keyPath, legacy, 0o644); err != nil {
		t.Fatal(err)
	}
	// A second name for the same file shows whether it was written in place.
	before := filepath.Join(dir, "before")
	if err := os.Link(keyPath, before); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}

	if _, err := NewSigner(dir, taggedMockCryptoManager{}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(before); err != nil || !bytes.Equal(got, legacy) {
		t.Fatalf("legacy key was overwritten in place: %q, %v", got, err)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("migrated key mode = %o, want 600", info.Mode().Perm())
	}
}
