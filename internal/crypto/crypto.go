package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/hkdf"
)

var defaultDataDirFn = utils.GetDataDir

var legacyKeyPath = "/etc/pulse/.encryption.key"

var randReader = rand.Reader

var newCipher = aes.NewCipher

var newGCM = cipher.NewGCM

const (
	encryptionKeyFileName    = ".encryption.key"
	encryptionKeyLength      = 32 // AES-256 key length in bytes
	encryptionKeyFilePerm    = 0o600
	encryptionKeyDirPerm     = 0o700
	maxEncryptionKeyFileSize = 4096
)

// sealedFilePatterns names every store sealed with this key, with its backups.
// It is a list because other *.enc files may sit in the data directory: the
// licence files have a key of their own, and "pulse config export" suggests
// pulse-config.enc, which must not stop a fresh installation from starting.
// API tokens keep a .json name and older releases wrote them as plain JSON, so
// a .json file counts only when it is not readable without the key. Agent-only
// installations may have no other store.
var sealedFilePatterns = []string{
	"nodes.enc*",
	"email.enc*",
	"webhooks.enc*",
	"apprise.enc*",
	"deadman.enc*",
	"sso.enc*",
	"oidc.enc*",
	"truenas.enc*",
	"vmware.enc*",
	"availability_*.enc*",
	"relay.enc*",
	"ai.enc*",
	"ai_*.enc*",
	"api_tokens.json*",
}

var errInvalidKeyMaterial = errors.New("invalid encryption key material")
var errUnsafeKeyPath = errors.New("unsafe encryption key path")

func ensureOwnerOnlyDir(dir string) error {
	return securityutil.EnsureSecureStorageDir(dir, encryptionKeyDirPerm)
}

func decodeEncryptionKey(data []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(data)
	decoded := make([]byte, base64.StdEncoding.DecodedLen(len(trimmed)))
	n, err := base64.StdEncoding.Decode(decoded, trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: decode base64: %v", errInvalidKeyMaterial, err)
	}
	if n != encryptionKeyLength {
		return nil, fmt.Errorf("%w: decoded %d bytes, expected %d", errInvalidKeyMaterial, n, encryptionKeyLength)
	}
	return decoded[:n], nil
}

func loadKeyFromFile(path string) ([]byte, error) {
	data, err := securityutil.ReadSecureStorageFile(path, maxEncryptionKeyFileSize)
	if err != nil {
		if errors.Is(err, securityutil.ErrUnsafeStorageFile) {
			return nil, fmt.Errorf("%w: %v", errUnsafeKeyPath, err)
		}
		return nil, err
	}
	return decodeEncryptionKey(data)
}

func isMissingPathError(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func writeKeyFile(path string, key []byte) error {
	if len(key) != encryptionKeyLength {
		return fmt.Errorf("refusing to write invalid key length %d", len(key))
	}

	encoded := base64.StdEncoding.EncodeToString(key)
	return securityutil.WriteSecureStorageFile(path, []byte(encoded), encryptionKeyDirPerm, encryptionKeyFilePerm)
}

// CryptoManager handles encryption/decryption of sensitive data
type CryptoManager struct {
	key     []byte
	keyPath string // Path to the encryption key file for runtime validation
}

func resolveDataDir(dataDir string) (string, error) {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		dir = strings.TrimSpace(defaultDataDirFn())
	}
	resolvedDir, err := securityutil.NormalizeStorageDir(dir)
	if err != nil {
		return "", fmt.Errorf("data directory is required: %w", err)
	}
	return resolvedDir, nil
}

func resolveEncryptionKeyPath(dataDir string) (string, string, error) {
	resolvedDataDir, err := resolveDataDir(dataDir)
	if err != nil {
		return "", "", err
	}

	keyPath, err := securityutil.JoinStorageLeaf(resolvedDataDir, encryptionKeyFileName)
	if err != nil {
		return "", "", fmt.Errorf("resolve encryption key path: %w", err)
	}

	return resolvedDataDir, keyPath, nil
}

func resolveLegacyKeyPath() string {
	oldKeyPath := legacyKeyPath
	if v, ok := os.LookupEnv("PULSE_LEGACY_KEY_PATH"); ok {
		trimmed := strings.TrimSpace(v)
		switch {
		case trimmed == "":
			return oldKeyPath
		case !filepath.IsAbs(trimmed):
			log.Warn().
				Str("legacyKeyPath", trimmed).
				Msg("Ignoring non-absolute PULSE_LEGACY_KEY_PATH override")
		default:
			oldKeyPath = filepath.Clean(trimmed)
		}
	}
	return oldKeyPath
}

// DeriveKey derives a purpose-specific key from the master encryption key using HKDF-SHA256.
// This avoids reusing the raw encryption key across unrelated cryptographic contexts.
func (c *CryptoManager) DeriveKey(purpose string, length int) ([]byte, error) {
	if c == nil || len(c.key) == 0 {
		return nil, fmt.Errorf("crypto manager not initialized")
	}
	if length <= 0 {
		return nil, fmt.Errorf("invalid derived key length: %d", length)
	}
	if purpose == "" {
		return nil, fmt.Errorf("purpose is required")
	}

	out := make([]byte, length)
	hkdfReader := hkdf.New(sha256.New, c.key, nil, []byte(purpose))
	if _, err := io.ReadFull(hkdfReader, out); err != nil {
		return nil, fmt.Errorf("hkdf read: %w", err)
	}
	return out, nil
}

// NewCryptoManagerAt creates a new crypto manager with an explicit data directory override.
func NewCryptoManagerAt(dataDir string) (*CryptoManager, error) {
	resolvedDataDir, keyPath, err := resolveEncryptionKeyPath(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data directory: %w", err)
	}

	key, err := getOrCreateKeyAt(resolvedDataDir)
	if err != nil {
		return nil, fmt.Errorf("crypto.NewCryptoManagerAt: get or create encryption key at %q: %w", keyPath, err)
	}

	return &CryptoManager{
		key:     key,
		keyPath: keyPath,
	}, nil
}

// LoadCryptoManagerReadOnlyAt loads an existing encryption key from dataDir
// without ever creating, chmodding, or migrating any file or directory. If no
// key exists yet in dataDir, it returns (nil, nil).
func LoadCryptoManagerReadOnlyAt(dataDir string) (*CryptoManager, error) {
	_, keyPath, err := resolveEncryptionKeyPath(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data directory: %w", err)
	}
	key, err := loadKeyFromFile(keyPath)
	if err != nil {
		if isMissingPathError(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("load encryption key %q: %w", keyPath, err)
	}
	return &CryptoManager{
		key:     key,
		keyPath: keyPath,
	}, nil
}

// getOrCreateKeyAt gets the encryption key or creates one if it doesn't exist
func getOrCreateKeyAt(dataDir string) ([]byte, error) {
	resolvedDataDir, keyPath, err := resolveEncryptionKeyPath(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data directory: %w", err)
	}
	// Test/ops hook: allow overriding the legacy key location to avoid touching /etc/pulse in unit tests.
	// Invalid overrides are ignored to avoid accidentally reading from relative CWD paths.
	oldKeyPath := resolveLegacyKeyPath()
	oldKeyDir := filepath.Dir(oldKeyPath)

	log.Debug().
		Str("dataDir", resolvedDataDir).
		Str("keyPath", keyPath).
		Msg("looking for encryption key")

	// Try to read existing key from new location.
	if key, err := loadKeyFromFile(keyPath); err == nil {
		if err := ensureOwnerOnlyDir(filepath.Dir(keyPath)); err != nil {
			return nil, fmt.Errorf("failed to harden encryption key directory: %w", err)
		}
		if err := os.Chmod(keyPath, encryptionKeyFilePerm); err != nil {
			return nil, fmt.Errorf("failed to harden encryption key file: %w", err)
		}
		log.Debug().Msg("Found and loaded existing encryption key")
		return key, nil
	} else if isMissingPathError(err) {
		log.Debug().Err(err).Str("path", keyPath).Msg("Could not read encryption key file")
	} else if errors.Is(err, errInvalidKeyMaterial) {
		// An existing key is evidence of saved authority, even if no older
		// .enc file is present. Neither a legacy key nor newly generated
		// material can be assumed to recover what this key protected.
		return nil, fmt.Errorf("existing encryption key %q is invalid; refusing to replace it; restore the original key from a trusted backup: %w", keyPath, err)
	} else if errors.Is(err, errUnsafeKeyPath) {
		return nil, fmt.Errorf("unsafe encryption key path %q: %w", keyPath, err)
	} else {
		return nil, fmt.Errorf("failed to read encryption key file %q: %w", keyPath, err)
	}

	// Check for key in old location and migrate if found (only if paths differ)
	// CRITICAL: This code deletes the encryption key at oldKeyPath after migrating it.
	// Adding extensive logging to diagnose recurring key deletion bug.
	if resolvedDataDir != oldKeyDir && keyPath != oldKeyPath {
		log.Warn().
			Str("dataDir", resolvedDataDir).
			Str("keyPath", keyPath).
			Str("oldKeyPath", oldKeyPath).
			Msg("checking for legacy encryption key migration")

		if key, err := loadKeyFromFile(oldKeyPath); err == nil {
			// Migrate key to new location
			if err := writeKeyFile(keyPath, key); err != nil {
				// Migration failed, but we can still use the old key
				log.Warn().
					Err(err).
					Str("from", oldKeyPath).
					Str("to", keyPath).
					Msg("Failed to migrate encryption key, using old location")
				return key, nil
			}
			log.Info().
				Str("from", oldKeyPath).
				Str("to", keyPath).
				Msg("migrated encryption key to data directory")

			// CRITICAL: This is the ONLY place in the codebase that deletes the encryption key!
			// BUG FIX: Disabling key deletion to prevent key loss.
			// Keeping both copies is safe - the old key at /etc/pulse will just be unused.
			log.Info().
				Str("oldKeyPath", oldKeyPath).
				Str("newKeyPath", keyPath).
				Str("dataDir", resolvedDataDir).
				Msg("Key migration complete - PRESERVING old key at original location for safety")

			// DISABLED: Key deletion was causing mysterious key loss bugs.
			// The old key is now preserved. This is safe because:
			// 1. We just successfully wrote the key to the new location
			// 2. Future reads will use the new location (checked first)
			// 3. Keeping the backup prevents data loss if something goes wrong
			//
			// if err := os.Remove(oldKeyPath); err != nil {
			// 	log.Debug().Err(err).Msg("Could not remove old encryption key (may lack permissions)")
			// } else {
			// 	log.Error().
			// 		Str("deletedPath", oldKeyPath).
			// 		Msg("CRITICAL: ENCRYPTION KEY HAS BEEN DELETED")
			// }
			return key, nil
		} else if errors.Is(err, errUnsafeKeyPath) {
			return nil, fmt.Errorf("unsafe legacy encryption key path %q: %w", oldKeyPath, err)
		} else if errors.Is(err, errInvalidKeyMaterial) {
			return nil, fmt.Errorf("existing legacy encryption key %q is invalid; refusing to replace it or generate a new key; restore the original key from a trusted backup: %w", oldKeyPath, err)
		} else if !isMissingPathError(err) {
			return nil, fmt.Errorf("failed to read legacy encryption key %q; refusing to generate a new key: %w", oldKeyPath, err)
		}
	} else {
		log.Debug().
			Str("dataDir", resolvedDataDir).
			Str("keyPath", keyPath).
			Bool("sameAsOldPath", resolvedDataDir == oldKeyDir).
			Msg("skipping key migration check (legacy and current paths are equivalent)")
	}

	// Before generating a new key, check if encrypted data exists OR if there are any backup/corrupted files
	// This prevents silently orphaning existing encrypted configurations
	// CRITICAL: Also check for .backup and .corrupted files to prevent data loss
	// Every store counts, not just Proxmox nodes: an installation that only has
	// TrueNAS, vSphere, availability checks or AI settings loses just as much.
	var foundFiles []string
	for _, pattern := range sealedFilePatterns {
		globPattern := filepath.Join(resolvedDataDir, pattern)
		matches, err := filepath.Glob(globPattern)
		if err != nil {
			return nil, fmt.Errorf("crypto.getOrCreateKeyAt: glob encrypted-data pattern %q: %w", globPattern, err)
		}
		for _, file := range matches {
			info, err := os.Stat(file)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return nil, fmt.Errorf("crypto.getOrCreateKeyAt: stat encrypted-data candidate %q: %w", file, err)
			}
			if info.Size() == 0 {
				continue
			}
			if strings.Contains(filepath.Base(file), ".json") {
				if data, err := os.ReadFile(file); err == nil && json.Valid(data) {
					continue
				}
			}
			foundFiles = append(foundFiles, filepath.Base(file))
		}
	}

	if len(foundFiles) > 0 {
		log.Error().
			Strs("foundFiles", foundFiles).
			Str("dataDir", resolvedDataDir).
			Msg("CRITICAL: Encryption key not found but encrypted/backup/corrupted files exist")
		return nil, fmt.Errorf("encryption key not found but encrypted data exists (%v) - cannot generate new key as it would orphan existing data. Restore the encryption key from a backup to %q. Do not delete the listed files: they hold your saved connections and credentials, and only the original key can read them. To start fresh, move them out of the data directory", foundFiles, keyPath)
	}

	// Generate new key (only if no encrypted data exists)
	key := make([]byte, encryptionKeyLength) // AES-256
	if _, err := io.ReadFull(randReader, key); err != nil {
		return nil, fmt.Errorf("crypto.getOrCreateKeyAt: generate key bytes: %w", err)
	}

	if err := writeKeyFile(keyPath, key); err != nil {
		return nil, fmt.Errorf("crypto.getOrCreateKeyAt: save key file %q: %w", keyPath, err)
	}

	log.Info().
		Str("keyPath", keyPath).
		Msg("generated new encryption key")
	return key, nil
}

// newAEAD creates an AES-GCM cipher.AEAD from the manager's key.
func (c *CryptoManager) newAEAD() (cipher.AEAD, error) {
	block, err := newCipher(c.key)
	if err != nil {
		return nil, fmt.Errorf("create AES cipher: %w", err)
	}
	gcm, err := newGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create GCM: %w", err)
	}
	return gcm, nil
}

// Encrypt encrypts data using AES-GCM
// SAFETY: Verifies the encryption key file still exists on disk before encrypting.
// This prevents orphaned encrypted data if the key was deleted while Pulse was running.
func (c *CryptoManager) Encrypt(plaintext []byte) ([]byte, error) {
	if c == nil {
		return nil, fmt.Errorf("crypto.Encrypt: crypto manager not initialized")
	}

	// CRITICAL: Verify the key file still exists on disk, is not a symlink,
	// and contains the same key material we loaded at startup.
	// This prevents creating orphaned encrypted data that can never be decrypted.
	if c.keyPath != "" {
		diskKey, loadErr := loadKeyFromFile(c.keyPath)
		if loadErr != nil {
			if os.IsNotExist(loadErr) {
				log.Error().
					Str("keyPath", c.keyPath).
					Msg("CRITICAL: Encryption key file has been deleted - refusing to encrypt to prevent orphaned data")
				return nil, fmt.Errorf("encryption key file deleted - cannot encrypt (would create orphaned data)")
			}
			return nil, fmt.Errorf("crypto.Encrypt: verify key file %q: %w", c.keyPath, loadErr)
		}
		if !bytes.Equal(diskKey, c.key) {
			return nil, fmt.Errorf("crypto.Encrypt: key file %q contents changed since load - refusing to encrypt", c.keyPath)
		}
	}

	gcm, err := c.newAEAD()
	if err != nil {
		return nil, fmt.Errorf("crypto.Encrypt: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(randReader, nonce); err != nil {
		return nil, fmt.Errorf("crypto.Encrypt: generate nonce: %w", err)
	}

	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)
	return ciphertext, nil
}

// Decrypt decrypts data using AES-GCM
func (c *CryptoManager) Decrypt(ciphertext []byte) ([]byte, error) {
	if c == nil {
		return nil, fmt.Errorf("crypto.Decrypt: crypto manager not initialized")
	}

	block, err := newCipher(c.key)
	if err != nil {
		return nil, fmt.Errorf("crypto.Decrypt: create AES cipher: %w", err)
	}

	gcm, err := newGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto.Decrypt: create GCM: %w", err)
	}

	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, fmt.Errorf("crypto.Decrypt: ciphertext too short: got %d bytes, need at least %d", len(ciphertext), nonceSize)
	}

	nonce, ciphertext := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("crypto.Decrypt: open ciphertext: %w", err)
	}

	return plaintext, nil
}

// EncryptString encrypts a string and returns base64
func (c *CryptoManager) EncryptString(plaintext string) (string, error) {
	encrypted, err := c.Encrypt([]byte(plaintext))
	if err != nil {
		return "", fmt.Errorf("crypto.EncryptString: encrypt bytes: %w", err)
	}
	return base64.StdEncoding.EncodeToString(encrypted), nil
}

// DecryptString decrypts a base64 string
func (c *CryptoManager) DecryptString(ciphertext string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", fmt.Errorf("crypto.DecryptString: decode base64: %w", err)
	}

	decrypted, err := c.Decrypt(data)
	if err != nil {
		return "", fmt.Errorf("crypto.DecryptString: decrypt bytes: %w", err)
	}

	return string(decrypted), nil
}

// Note: Password hashing has been moved to the auth package
// which uses bcrypt for secure password hashing.
// Never use SHA256 or other fast hashes for passwords!
