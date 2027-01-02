package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewHostMetadataStore(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	store := NewHostMetadataStore(tempDir, nil)
	assert.NotNil(t, store)
	assert.Empty(t, store.GetAll())
}

func TestHostMetadataStore_CRUD(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	store := NewHostMetadataStore(tempDir, nil)

	hostID := "host1"
	meta := &HostMetadata{
		ID:          hostID,
		Description: "Test Host",
		Tags:        []string{"tag1", "tag2"},
	}

	// Create
	err := store.Set(hostID, meta)
	require.NoError(t, err)

	// Read
	readMeta := store.Get(hostID)
	require.NotNil(t, readMeta)
	assert.Equal(t, meta.Description, readMeta.Description)
	assert.Equal(t, meta.Tags, readMeta.Tags)

	// Persistence Check
	store2 := NewHostMetadataStore(tempDir, nil)
	readMeta2 := store2.Get(hostID)
	require.NotNil(t, readMeta2)
	assert.Equal(t, meta.Description, readMeta2.Description)

	// Update
	meta.Description = "Updated Host"
	err = store.Set(hostID, meta)
	require.NoError(t, err)
	assert.Equal(t, "Updated Host", store.Get(hostID).Description)

	// GetAll
	all := store.GetAll()
	assert.Len(t, all, 1)
	assert.Contains(t, all, hostID)

	// Delete
	err = store.Delete(hostID)
	require.NoError(t, err)
	assert.Nil(t, store.Get(hostID))

	// Persistence Check after delete
	store3 := NewHostMetadataStore(tempDir, nil)
	assert.Nil(t, store3.Get(hostID))
}

func TestHostMetadataStore_ReplaceAll(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	store := NewHostMetadataStore(tempDir, nil)

	newMetadata := map[string]*HostMetadata{
		"host1": {Description: "Host 1"},
		"host2": {Description: "Host 2", Tags: nil}, // Test nil tags handling
	}

	err := store.ReplaceAll(newMetadata)
	require.NoError(t, err)

	assert.Equal(t, "Host 1", store.Get("host1").Description)
	assert.Equal(t, "Host 2", store.Get("host2").Description)
	assert.NotNil(t, store.Get("host2").Tags) // Should contain empty slice, not nil

	// Verify nil items strictly skipped or handled
	err = store.ReplaceAll(map[string]*HostMetadata{
		"host3": nil,
	})
	require.NoError(t, err)
	assert.Nil(t, store.Get("host3"))
}

func TestHostMetadataStore_Set_Nil(t *testing.T) {
	t.Parallel()
	store := NewHostMetadataStore(t.TempDir(), nil)
	err := store.Set("host1", nil)
	assert.Error(t, err)
}

func TestHostMetadataStore_Load_Error(t *testing.T) {
	tempDir := t.TempDir()
	filePath := filepath.Join(tempDir, "host_metadata.json")
	require.NoError(t, os.WriteFile(filePath, []byte("{invalid-json"), 0644))

	store := NewHostMetadataStore(tempDir, nil)
	// It logs warning but returns store.
	assert.NotNil(t, store)
	assert.Empty(t, store.GetAll())

	// Explicit load call
	err := store.Load()
	assert.Error(t, err)
}

func TestHostMetadataStore_Save_Error(t *testing.T) {
	t.Parallel()
	// Use a read-only directory to simulate save error
	tempDir := t.TempDir()
	readOnlyDir := filepath.Join(tempDir, "readonly")
	require.NoError(t, os.Mkdir(readOnlyDir, 0555))

	store := NewHostMetadataStore(readOnlyDir, nil)

	// Try to fail save
	// Making the directory strictly read-only might work,
	// but t.TempDir cleanup might fail if we don't fix permissions.
	// Alternative: Point to a file as directory.

	badPath := filepath.Join(tempDir, "file")
	require.NoError(t, os.WriteFile(badPath, []byte("content"), 0644))

	store.dataPath = badPath // Hack internal field for testing failure

	err := store.Set("host1", &HostMetadata{})
	assert.Error(t, err)
}

func TestHostMetadataStore_SetCommandsEnabledKeepsRecord(t *testing.T) {
	t.Parallel()
	store := NewHostMetadataStore(t.TempDir(), nil)
	off := false

	require.NoError(t, store.SetCommandsEnabled("host1", &off))
	got := store.Get("host1")
	require.NotNil(t, got)
	assert.Equal(t, HostMetadata{ID: "host1", CommandsEnabled: &off}, *got)

	require.NoError(t, store.Set("host2", &HostMetadata{Description: "edge host", Notes: []string{"note"}}))
	require.NoError(t, store.SetCommandsEnabled("host2", &off))
	off = true // the store keeps its own copy
	got = store.Get("host2")
	require.NotNil(t, got)
	assert.Equal(t, "edge host", got.Description)
	assert.Equal(t, []string{"note"}, got.Notes)
	require.NotNil(t, got.CommandsEnabled)
	assert.False(t, *got.CommandsEnabled)

	require.NoError(t, store.SetCommandsEnabled("host2", nil))
	got = store.Get("host2")
	require.NotNil(t, got)
	assert.Equal(t, "edge host", got.Description)
	assert.Nil(t, got.CommandsEnabled)
}

func TestHostMetadataStore_UserMetadataAndCommandPolicyAreSeparateWriters(t *testing.T) {
	t.Parallel()
	tempDir := t.TempDir()
	store := NewHostMetadataStore(tempDir, nil)
	enabled, disabled := true, false

	// A metadata write cannot create or change the command override.
	require.NoError(t, store.SetUserMetadata("host1", &HostMetadata{Description: "edge", CommandsEnabled: &enabled}))
	assert.Nil(t, store.Get("host1").CommandsEnabled)

	require.NoError(t, store.SetCommandsEnabled("host1", &disabled))
	require.NoError(t, store.SetUserMetadata("host1", &HostMetadata{
		CustomURL:       "https://host1.internal",
		Tags:            []string{"edge"},
		Notes:           []string{"maintenance Sunday"},
		CommandsEnabled: &enabled,
	}))
	got := store.Get("host1")
	require.NotNil(t, got.CommandsEnabled)
	assert.False(t, *got.CommandsEnabled)
	assert.Equal(t, "https://host1.internal", got.CustomURL)
	assert.Empty(t, got.Description)

	// A policy write keeps the metadata, and the caller's pointer is not retained.
	require.NoError(t, store.SetCommandsEnabled("host1", &enabled))
	enabled = false
	got = store.Get("host1")
	require.NotNil(t, got.CommandsEnabled)
	assert.True(t, *got.CommandsEnabled)
	assert.Equal(t, "https://host1.internal", got.CustomURL)
	assert.Equal(t, []string{"edge"}, got.Tags)
	assert.Equal(t, []string{"maintenance Sunday"}, got.Notes)

	// Deleting the metadata keeps the override, on disk too.
	require.NoError(t, store.DeleteUserMetadata("host1"))
	for _, s := range []*HostMetadataStore{store, NewHostMetadataStore(tempDir, nil)} {
		got = s.Get("host1")
		require.NotNil(t, got)
		require.NotNil(t, got.CommandsEnabled)
		assert.True(t, *got.CommandsEnabled)
		assert.Empty(t, got.CustomURL)
		assert.Empty(t, got.Tags)
		assert.Empty(t, got.Notes)
	}

	// Clearing the override (nil = agent default) leaves nothing to keep.
	require.NoError(t, store.SetCommandsEnabled("host1", nil))
	require.NoError(t, store.DeleteUserMetadata("host1"))
	assert.Nil(t, store.Get("host1"))

	assert.Error(t, store.SetUserMetadata("host1", nil))
}

func TestHostMetadataStore_CustomDisplayNameSurvivesRestartAndClears(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store := NewHostMetadataStore(dir, nil)
	require.NoError(t, store.SetUserMetadata("host1", &HostMetadata{
		CustomDisplayName: "Basement NAS",
		CustomURL:         "https://nas.internal",
	}))

	// The command policy shares the record and must not drop the name.
	enabled := true
	require.NoError(t, store.SetCommandsEnabled("host1", &enabled))

	restarted := NewHostMetadataStore(dir, nil)
	got := restarted.Get("host1")
	require.NotNil(t, got)
	assert.Equal(t, "Basement NAS", got.CustomDisplayName)
	assert.Equal(t, "Basement NAS", got.PublicView().CustomDisplayName)

	got.CustomDisplayName = ""
	require.NoError(t, restarted.SetUserMetadata("host1", got))
	cleared := NewHostMetadataStore(dir, nil).Get("host1")
	require.NotNil(t, cleared)
	assert.Empty(t, cleared.CustomDisplayName)
	assert.Equal(t, "https://nas.internal", cleared.CustomURL)
}

func TestHostMetadataStore_SensorPreferencesSurviveRestartAndCommandPolicy(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	preferences := map[string]HostSensorPreference{"applesmc-isa-0300/temp1": {Name: "Battery", History: true}}
	store := NewHostMetadataStore(dir, nil)
	require.NoError(t, store.SetUserMetadata("host1", &HostMetadata{SensorPreferences: preferences}))
	enabled := true
	require.NoError(t, store.SetCommandsEnabled("host1", &enabled))

	got := NewHostMetadataStore(dir, nil).Get("host1")
	require.NotNil(t, got)
	assert.Equal(t, preferences, got.SensorPreferences)
	assert.Equal(t, preferences, got.PublicView().SensorPreferences)

	// A returned record is a copy.
	store.Get("host1").SensorPreferences["applesmc-isa-0300/temp1"] = HostSensorPreference{}
	assert.Equal(t, preferences, store.Get("host1").SensorPreferences)

	require.NoError(t, store.DeleteUserMetadata("host1"))
	assert.Empty(t, store.Get("host1").SensorPreferences)
}
