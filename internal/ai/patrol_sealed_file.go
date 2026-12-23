package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rcourtman/pulse-go-rewrite/internal/crypto"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
)

// patrolSealedFile keeps one JSON document encrypted on disk and replaces it
// whole. A nil file keeps nothing, for stores that live in memory.
type patrolSealedFile struct {
	path   string
	crypto *crypto.CryptoManager
}

// openPatrolSealedFile opens name in dataDir and reads what it holds into
// document, which stays as it is when there is no file yet.
func openPatrolSealedFile(dataDir, name string, document any) (*patrolSealedFile, error) {
	dir, err := securityutil.NormalizeStorageDir(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve storage for %s: %w", name, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("prepare storage for %s: %w", name, err)
	}
	path, err := securityutil.JoinStorageLeaf(dir, name)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", name, err)
	}
	manager, err := crypto.NewCryptoManagerAt(dir)
	if err != nil {
		return nil, fmt.Errorf("initialize encryption for %s: %w", name, err)
	}
	file := &patrolSealedFile{path: path, crypto: manager}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if data, err = manager.Decrypt(data); err != nil {
		return nil, fmt.Errorf("decrypt %s: %w", name, err)
	}
	if err := json.Unmarshal(data, document); err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	return file, nil
}

func (f *patrolSealedFile) save(document any) error {
	if f == nil {
		return nil
	}
	name := filepath.Base(f.path)
	data, err := json.Marshal(document)
	if err != nil {
		return fmt.Errorf("encode %s: %w", name, err)
	}
	if data, err = f.crypto.Encrypt(data); err != nil {
		return fmt.Errorf("encrypt %s: %w", name, err)
	}
	temp, err := os.CreateTemp(filepath.Dir(f.path), "."+name+"-*.tmp")
	if err != nil {
		return fmt.Errorf("create transaction for %s: %w", name, err)
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if err := temp.Chmod(0o600); err != nil {
		return fmt.Errorf("protect %s: %w", name, err)
	}
	if _, err := temp.Write(data); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	if err := temp.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", name, err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", name, err)
	}
	if err := os.Rename(temp.Name(), f.path); err != nil {
		return fmt.Errorf("replace %s: %w", name, err)
	}
	return nil
}
