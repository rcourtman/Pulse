package config

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadNodesConfig_Recovery_RealCrypto(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	cp := NewConfigPersistence(tempDir)
	nodesFile := filepath.Join(tempDir, "nodes.enc")
	backupFile := nodesFile + ".backup"

	// Create a real crypto manager
	cm, err := crypto.NewCryptoManagerAt(tempDir)
	require.NoError(t, err)
	cp.crypto = cm

	// 1. Decryption failure (invalid data) with NO backup
	_ = os.WriteFile(nodesFile, []byte("too short"), 0600)

	nodes, err := cp.LoadNodesConfig()
	assert.NoError(t, err) // Returns empty config on critical failure
	assert.Empty(t, nodes.PVEInstances)
	// Verify corrupted file moved
	matches, _ := filepath.Glob(nodesFile + ".corrupted-*")
	assert.NotEmpty(t, matches)

	// 2. Decryption failure (invalid data) with corrupted backup
	_ = os.WriteFile(nodesFile, []byte("too short data"), 0600)
	_ = os.WriteFile(backupFile, []byte("too short backup"), 0600)

	nodes, err = cp.LoadNodesConfig()
	assert.NoError(t, err)
	assert.Empty(t, nodes.PVEInstances)

	// 3. Decryption failure with VALID backup
	validConfig := NodesConfig{PVEInstances: []PVEInstance{{Host: "valid"}}}
	validData, _ := json.Marshal(validConfig)
	encryptedValid, _ := cm.Encrypt(validData)

	_ = os.WriteFile(nodesFile, []byte("too short again"), 0600)
	_ = os.WriteFile(backupFile, encryptedValid, 0600)

	nodes, err = cp.LoadNodesConfig()
	assert.NoError(t, err)
	assert.Equal(t, "https://valid:8006", nodes.PVEInstances[0].Host)
}

func TestLoadNodesConfig_MigratesPlaintextFile(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	cp := NewConfigPersistence(tempDir)
	nodesFile := filepath.Join(tempDir, "nodes.enc")

	plaintext := NodesConfig{
		PVEInstances: []PVEInstance{{
			Name:       "pve-1",
			Host:       "https://pve.example.com",
			User:       "root@pam",
			TokenName:  "pulse-token",
			TokenValue: "pve-secret",
		}},
		PBSInstances: []PBSInstance{{
			Name:       "pbs-1",
			Host:       "https://pbs.example.com",
			TokenName:  "pulse-token",
			TokenValue: "pbs-secret",
		}},
		PMGInstances: []PMGInstance{{
			Name:       "pmg-1",
			Host:       "https://pmg.example.com",
			TokenName:  "pulse-token",
			TokenValue: "pmg-secret",
		}},
	}
	raw, err := json.Marshal(plaintext)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(nodesFile, raw, 0o600))

	nodes, err := cp.LoadNodesConfig()
	require.NoError(t, err)
	require.Len(t, nodes.PVEInstances, 1)
	require.Len(t, nodes.PBSInstances, 1)
	require.Len(t, nodes.PMGInstances, 1)
	assert.Equal(t, "pve-secret", nodes.PVEInstances[0].TokenValue)
	assert.Equal(t, "pbs-secret", nodes.PBSInstances[0].TokenValue)
	assert.Equal(t, "pmg-secret", nodes.PMGInstances[0].TokenValue)

	rewritten, err := os.ReadFile(nodesFile)
	require.NoError(t, err)
	assert.False(t, bytes.Equal(rewritten, raw), "expected plaintext nodes.enc to be rewritten encrypted")
	assert.NotContains(t, string(rewritten), "pve-secret")
	assert.NotContains(t, string(rewritten), "pbs-secret")
	assert.NotContains(t, string(rewritten), "pmg-secret")
}

// Starting once with the wrong key sets nodes.enc aside. Putting the right key
// back must bring back the newest nodes, not the older .backup without the
// last one added.
func TestLoadNodesConfig_RightKeyRestoresNewestNodes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	keyFile := filepath.Join(dir, ".encryption.key")
	source := NewConfigPersistence(dir)
	first := PVEInstance{Name: "first", Host: "https://first:8006"}
	require.NoError(t, source.SaveNodesConfig([]PVEInstance{first}, nil, nil))
	require.NoError(t, source.SaveNodesConfig([]PVEInstance{first, {Name: "second", Host: "https://second:8006"}}, nil, nil))
	rightKey, err := os.ReadFile(keyFile)
	require.NoError(t, err)
	// Both files of one save usually carry the same coarse timestamp.
	saved := time.Now().Truncate(time.Second)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "nodes.enc.backup"), saved, saved))
	require.NoError(t, os.Chtimes(filepath.Join(dir, "nodes.enc"), saved, saved))

	wrongKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	require.NoError(t, os.WriteFile(keyFile, []byte(wrongKey), 0o600))
	_, err = NewConfigPersistence(dir).LoadNodesConfig()
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(keyFile, rightKey, 0o600))
	nodes, err := NewConfigPersistence(dir).LoadNodesConfig()
	require.NoError(t, err)
	require.Len(t, nodes.PVEInstances, 2)
}
