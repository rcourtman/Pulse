package config

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"reflect"
	"testing"

	"golang.org/x/crypto/pbkdf2"
)

// Internal tests for unexported functions in export.go

func TestEncryptDecryptWithPassphrase(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		plaintext  []byte
		passphrase string
	}{
		{
			name:       "simple text",
			plaintext:  []byte("hello world"),
			passphrase: "secret123",
		},
		{
			name:       "empty string",
			plaintext:  []byte(""),
			passphrase: "password",
		},
		{
			name:       "large data",
			plaintext:  bytes.Repeat([]byte("test data "), 1000),
			passphrase: "mypassphrase",
		},
		{
			name:       "unicode content",
			plaintext:  []byte("こんにちは世界 🌍"),
			passphrase: "pass123",
		},
		{
			name:       "binary data",
			plaintext:  []byte{0x00, 0x01, 0x02, 0xff, 0xfe, 0xfd},
			passphrase: "binary-pass",
		},
		{
			name:       "json data",
			plaintext:  []byte(`{"version":"4.2","nodes":{"pve":[]}}`),
			passphrase: "json-export-pass",
		},
		{
			name:       "long passphrase",
			plaintext:  []byte("test data"),
			passphrase: "this is a very long passphrase that exceeds the normal key length",
		},
		{
			name:       "short passphrase",
			plaintext:  []byte("test data"),
			passphrase: "a",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Encrypt
			encrypted, err := encryptWithPassphrase(tc.plaintext, tc.passphrase)
			if err != nil {
				t.Fatalf("encryptWithPassphrase failed: %v", err)
			}

			// Verify encrypted data is different from plaintext
			if bytes.Equal(encrypted, tc.plaintext) && len(tc.plaintext) > 0 {
				t.Error("encrypted data should be different from plaintext")
			}

			// Decrypt
			decrypted, err := decryptWithPassphrase(encrypted, tc.passphrase)
			if err != nil {
				t.Fatalf("decryptWithPassphrase failed: %v", err)
			}

			// Verify roundtrip
			if !bytes.Equal(decrypted, tc.plaintext) {
				t.Errorf("decrypted = %q, want %q", decrypted, tc.plaintext)
			}
		})
	}
}

func TestEncryptWithPassphrase_UniqueOutput(t *testing.T) {
	t.Parallel()
	plaintext := []byte("test data")
	passphrase := "password"

	// Encrypt twice - should produce different ciphertexts due to random salt/nonce
	encrypted1, err := encryptWithPassphrase(plaintext, passphrase)
	if err != nil {
		t.Fatalf("first encryption failed: %v", err)
	}

	encrypted2, err := encryptWithPassphrase(plaintext, passphrase)
	if err != nil {
		t.Fatalf("second encryption failed: %v", err)
	}

	if bytes.Equal(encrypted1, encrypted2) {
		t.Error("encrypting same data twice should produce different ciphertext")
	}

	// Both should decrypt to the same plaintext
	decrypted1, _ := decryptWithPassphrase(encrypted1, passphrase)
	decrypted2, _ := decryptWithPassphrase(encrypted2, passphrase)

	if !bytes.Equal(decrypted1, plaintext) || !bytes.Equal(decrypted2, plaintext) {
		t.Error("both ciphertexts should decrypt to original plaintext")
	}
}

func TestDecryptWithPassphrase_WrongPassphrase(t *testing.T) {
	t.Parallel()
	plaintext := []byte("secret data")

	encrypted, err := encryptWithPassphrase(plaintext, "correct-password")
	if err != nil {
		t.Fatalf("encryption failed: %v", err)
	}

	// Try to decrypt with wrong password - should fail
	_, err = decryptWithPassphrase(encrypted, "wrong-password")
	if err == nil {
		t.Error("decryption with wrong passphrase should fail")
	}
}

func TestDecryptWithPassphrase_TooShort(t *testing.T) {
	t.Parallel()
	// Ciphertext shorter than salt (32 bytes)
	shortCiphertext := []byte("too short")
	_, err := decryptWithPassphrase(shortCiphertext, "password")
	if err == nil {
		t.Error("decryption should fail for ciphertext shorter than salt")
	}

	// Ciphertext exactly 32 bytes (only salt, no actual encrypted data)
	saltOnly := make([]byte, 32)
	_, err = decryptWithPassphrase(saltOnly, "password")
	if err == nil {
		t.Error("decryption should fail when no encrypted data present")
	}
}

func TestDecryptWithPassphrase_TamperedCiphertext(t *testing.T) {
	t.Parallel()
	plaintext := []byte("test data")
	passphrase := "password"

	encrypted, err := encryptWithPassphrase(plaintext, passphrase)
	if err != nil {
		t.Fatalf("encryption failed: %v", err)
	}

	// Tamper with the ciphertext (modify a byte in the middle)
	tampered := make([]byte, len(encrypted))
	copy(tampered, encrypted)
	tampered[len(tampered)/2] ^= 0xff

	// Decryption should fail due to authentication failure
	_, err = decryptWithPassphrase(tampered, passphrase)
	if err == nil {
		t.Error("decryption should fail for tampered ciphertext")
	}
}

func TestDecryptWithPassphrase_TamperedSalt(t *testing.T) {
	t.Parallel()
	plaintext := []byte("test data")
	passphrase := "password"

	encrypted, err := encryptWithPassphrase(plaintext, passphrase)
	if err != nil {
		t.Fatalf("encryption failed: %v", err)
	}

	// Tamper with the salt (first 32 bytes)
	tampered := make([]byte, len(encrypted))
	copy(tampered, encrypted)
	tampered[0] ^= 0xff

	// Decryption should fail because wrong key will be derived
	_, err = decryptWithPassphrase(tampered, passphrase)
	if err == nil {
		t.Error("decryption should fail for tampered salt")
	}
}

func TestEncryptedData_MinimumSize(t *testing.T) {
	t.Parallel()
	plaintext := []byte("x")
	passphrase := "pass"

	encrypted, err := encryptWithPassphrase(plaintext, passphrase)
	if err != nil {
		t.Fatalf("encryption failed: %v", err)
	}

	// Encrypted data should be at least:
	// - 32 bytes salt
	// - 12 bytes nonce (GCM default)
	// - 1 byte plaintext
	// - 16 bytes auth tag
	minSize := 32 + 12 + 1 + 16
	if len(encrypted) < minSize {
		t.Errorf("encrypted data size = %d, want at least %d", len(encrypted), minSize)
	}
}

func TestExportData_Fields(t *testing.T) {
	t.Parallel()
	ed := ExportData{
		Version: "4.2",
	}

	if ed.Version != "4.2" {
		t.Errorf("Version = %q, want 4.2", ed.Version)
	}

	if ed.GuestMetadata != nil {
		t.Error("GuestMetadata should be nil by default")
	}

	if ed.SSO != nil {
		t.Error("SSO should be nil by default")
	}

	if ed.APITokens != nil {
		t.Error("APITokens should be nil by default")
	}
}

func TestEncryptDecrypt_Base64Roundtrip(t *testing.T) {
	t.Parallel()
	// Test the actual export/import flow with base64 encoding
	plaintext := []byte(`{"version":"4.2","exportedAt":"2024-01-01T00:00:00Z"}`)
	passphrase := "export-password"

	// Encrypt
	encrypted, err := encryptWithPassphrase(plaintext, passphrase)
	if err != nil {
		t.Fatalf("encryption failed: %v", err)
	}

	// Base64 encode (as done in ExportConfig)
	encoded := base64.StdEncoding.EncodeToString(encrypted)

	// Base64 decode (as done in ImportConfig)
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("base64 decode failed: %v", err)
	}

	// Decrypt
	decrypted, err := decryptWithPassphrase(decoded, passphrase)
	if err != nil {
		t.Fatalf("decryption failed: %v", err)
	}

	if !bytes.Equal(decrypted, plaintext) {
		t.Errorf("roundtrip failed: got %q, want %q", decrypted, plaintext)
	}
}

func TestEncryptWithPassphrase_EmptyPassphrase(t *testing.T) {
	t.Parallel()
	// While ExportConfig validates empty passphrase, the underlying function
	// should still handle it (or we document it doesn't work with empty)
	plaintext := []byte("test")

	// Empty passphrase is technically allowed by the encryption function
	// (PBKDF2 handles it), but it's very weak
	encrypted, err := encryptWithPassphrase(plaintext, "")
	if err != nil {
		t.Fatalf("encryption with empty passphrase failed: %v", err)
	}

	decrypted, err := decryptWithPassphrase(encrypted, "")
	if err != nil {
		t.Fatalf("decryption with empty passphrase failed: %v", err)
	}

	if !bytes.Equal(decrypted, plaintext) {
		t.Errorf("roundtrip with empty passphrase failed")
	}
}

func TestImportConfig_EmptyPassphrase(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	cp := NewConfigPersistence(tempDir)

	err := cp.ImportConfig("somedata", "")
	if err == nil {
		t.Error("expected error for empty passphrase")
	}
	if err.Error() != "passphrase is required for import" {
		t.Errorf("expected 'passphrase is required' error, got: %v", err)
	}
}

func TestImportConfig_InvalidBase64(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	cp := NewConfigPersistence(tempDir)

	err := cp.ImportConfig("not-valid-base64!!!", "somepass")
	if err == nil {
		t.Error("expected error for invalid base64")
	}
}

func TestImportConfig_WrongPassphrase(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	cp := NewConfigPersistence(tempDir)

	// Create valid encrypted data with one passphrase
	plaintext := []byte(`{"version":"4.2","nodes":{"pve":[],"pbs":[],"pmg":[]},"alerts":{},"email":{},"apprise":{},"webhooks":[],"system":{}}`)
	encrypted, err := encryptWithPassphrase(plaintext, "correct-pass")
	if err != nil {
		t.Fatalf("failed to create test data: %v", err)
	}
	encoded := base64.StdEncoding.EncodeToString(encrypted)

	// Try to import with wrong passphrase
	err = cp.ImportConfig(encoded, "wrong-pass")
	if err == nil {
		t.Error("expected error for wrong passphrase")
	}
}

func TestImportConfig_InvalidJSON(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	cp := NewConfigPersistence(tempDir)

	// Create valid encrypted data but with invalid JSON content
	plaintext := []byte(`{not valid json`)
	encrypted, err := encryptWithPassphrase(plaintext, "test-pass")
	if err != nil {
		t.Fatalf("failed to create test data: %v", err)
	}
	encoded := base64.StdEncoding.EncodeToString(encrypted)

	err = cp.ImportConfig(encoded, "test-pass")
	if err == nil {
		t.Error("expected error for invalid JSON")
	}
}

func TestExportPBKDF2ProductionDefaultsAndTestOverrideGuard(t *testing.T) {
	// Non-test executables must always use full production PBKDF2 iterations,
	// even if PULSE_TEST_EXPORT_PBKDF2_ITERATIONS is present in the environment.
	for _, executable := range []string{"/usr/local/bin/pulse", "pulse", "pulse.exe", "/opt/pulse/pulse-server"} {
		if got := resolveExportPBKDF2Iterations(executable, "1000"); got != currentExportPBKDF2Iterations {
			t.Fatalf("resolveExportPBKDF2Iterations(%q, \"1000\") = %d, want %d", executable, got, currentExportPBKDF2Iterations)
		}
	}

	// Out-of-range or malformed test overrides must fall back to production defaults.
	for _, raw := range []string{"", "   ", "abc", "0", "-1", "999", "600001"} {
		if got := resolveExportPBKDF2Iterations("/tmp/config.test", raw); got != currentExportPBKDF2Iterations {
			t.Fatalf("resolveExportPBKDF2Iterations(.test, %q) = %d, want %d", raw, got, currentExportPBKDF2Iterations)
		}
	}

	// Valid bounded overrides apply only to Go test binaries.
	for _, executable := range []string{"/tmp/config.test", `C:\temp\config.test.exe`} {
		if got := resolveExportPBKDF2Iterations(executable, "1000"); got != 1000 {
			t.Fatalf("resolveExportPBKDF2Iterations(%q, \"1000\") = %d, want 1000", executable, got)
		}
	}

	// Explicitly exercise real production 600,000-iteration encryption/decryption
	// and 100,000-iteration legacy fallback with the test override cleared.
	t.Setenv("PULSE_TEST_EXPORT_PBKDF2_ITERATIONS", "")
	if got := exportPBKDF2Iterations(); got != currentExportPBKDF2Iterations {
		t.Fatalf("default exportPBKDF2Iterations() = %d, want %d", got, currentExportPBKDF2Iterations)
	}
	wantDecrypt := []int{currentExportPBKDF2Iterations, legacyExportPBKDF2Iterations}
	if got := decryptExportPBKDF2Iterations(); !reflect.DeepEqual(got, wantDecrypt) {
		t.Fatalf("default decryptExportPBKDF2Iterations() = %v, want %v", got, wantDecrypt)
	}

	plaintext := []byte(`{"version":"4.4","production_kdf":true}`)
	passphrase := "production-kdf-check"
	encrypted, err := encryptWithPassphrase(plaintext, passphrase)
	if err != nil {
		t.Fatalf("encryptWithPassphrase (production iterations) failed: %v", err)
	}
	decrypted, err := decryptWithPassphrase(encrypted, passphrase)
	if err != nil {
		t.Fatalf("decryptWithPassphrase (production iterations) failed: %v", err)
	}
	if !bytes.Equal(decrypted, plaintext) {
		t.Fatalf("production roundtrip mismatch: got %q, want %q", decrypted, plaintext)
	}

	// Construct a real 100,000-iteration legacy payload and confirm fallback decrypts it.
	salt := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		t.Fatalf("generate legacy salt: %v", err)
	}
	legacyKey := pbkdf2.Key([]byte(passphrase), salt, legacyExportPBKDF2Iterations, 32, sha256.New)
	block, err := aes.NewCipher(legacyKey)
	if err != nil {
		t.Fatalf("legacy cipher: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("legacy gcm: %v", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		t.Fatalf("generate legacy nonce: %v", err)
	}
	legacyCiphertext := append(salt, gcm.Seal(nonce, nonce, plaintext, nil)...)
	legacyDecrypted, err := decryptWithPassphrase(legacyCiphertext, passphrase)
	if err != nil {
		t.Fatalf("decryptWithPassphrase (legacy 100000 iterations) failed: %v", err)
	}
	if !bytes.Equal(legacyDecrypted, plaintext) {
		t.Fatalf("legacy roundtrip mismatch: got %q, want %q", legacyDecrypted, plaintext)
	}
}
