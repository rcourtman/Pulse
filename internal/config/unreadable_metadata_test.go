package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// unreadableFS fails reads the way a wrong owner or a bad disk does.
type unreadableFS struct {
	defaultFileSystem
	broken bool
}

func (f *unreadableFS) ReadFile(name string) ([]byte, error) {
	if f.broken {
		return nil, errors.New("input/output error")
	}
	return f.defaultFileSystem.ReadFile(name)
}

func (f *unreadableFS) Stat(name string) (os.FileInfo, error) {
	if f.broken {
		return nil, errors.New("input/output error")
	}
	return f.defaultFileSystem.Stat(name)
}

// Polling saves guest names within seconds of starting, which used to replace a
// damaged file, and with it every link and note people had entered.
func TestDamagedGuestMetadataSurvivesPolling(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "guest_metadata.json")
	damaged := []byte(`{"lab:pve1:100":{"id":"lab:pve1:100","customUrl":"http://nas.lan"`)
	require.NoError(t, os.WriteFile(path, damaged, 0o600))

	store := NewGuestMetadataStore(dir, nil)
	require.NoError(t, store.RememberIdentity("lab:pve1:100", "nas", "qemu"))
	require.True(t, store.WaitForPendingWrites(5*time.Second))

	require.Equal(t, [][]byte{damaged}, readPreservedCopies(t, path))
	require.Equal(t, "nas", NewGuestMetadataStore(dir, nil).Get("lab:pve1:100").LastKnownName)
}

func TestUnreadableGuestMetadataIsNotReplaced(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, NewGuestMetadataStore(dir, nil).Set("lab:pve1:100", &GuestMetadata{CustomURL: "http://nas.lan"}))

	fs := &unreadableFS{broken: true}
	store := NewGuestMetadataStore(dir, fs)
	require.NoError(t, store.RememberIdentity("lab:pve1:101", "web", "lxc"))
	require.True(t, store.WaitForPendingWrites(5*time.Second))
	require.Error(t, store.Set("lab:pve1:102", &GuestMetadata{CustomURL: "http://x.lan"}))
	require.Error(t, store.Delete("lab:pve1:100"))

	// It picks up the saved entries by itself once the file can be read.
	fs.broken = false
	require.NoError(t, store.Set("lab:pve1:102", &GuestMetadata{CustomURL: "http://x.lan"}))
	saved := NewGuestMetadataStore(dir, nil)
	require.Equal(t, "http://nas.lan", saved.Get("lab:pve1:100").CustomURL)
	require.Equal(t, "http://x.lan", saved.Get("lab:pve1:102").CustomURL)
}

func TestDamagedDockerMetadataSurvivesNextSave(t *testing.T) {
	for _, damaged := range []string{`{"containers":{"a":{"customUrl":"http://nas.lan"`, `{"containers":[1]}`, `{"a":1}`} {
		dir := t.TempDir()
		path := filepath.Join(dir, "docker_metadata.json")
		require.NoError(t, os.WriteFile(path, []byte(damaged), 0o600))

		store := NewDockerMetadataStore(dir, nil)
		require.NoError(t, store.Set("b", &DockerMetadata{CustomURL: "http://x.lan"}))

		require.Equal(t, [][]byte{[]byte(damaged)}, readPreservedCopies(t, path))
		require.NotNil(t, NewDockerMetadataStore(dir, nil).Get("b"))
	}
}

func TestUnreadableDockerMetadataIsNotReplaced(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, NewDockerMetadataStore(dir, nil).Set("a", &DockerMetadata{CustomURL: "http://nas.lan"}))

	fs := &unreadableFS{broken: true}
	store := NewDockerMetadataStore(dir, fs)
	require.Error(t, store.Set("b", &DockerMetadata{CustomURL: "http://x.lan"}))

	fs.broken = false
	require.NoError(t, store.Set("b", &DockerMetadata{CustomURL: "http://x.lan"}))
	saved := NewDockerMetadataStore(dir, nil)
	require.NotNil(t, saved.Get("a"))
	require.NotNil(t, saved.Get("b"))
}

// A file holding only null made every later entry panic, and with it polling.
func TestNullMetadataFilesAcceptEntries(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "guest_metadata.json"), []byte("null"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "docker_metadata.json"), []byte("null"), 0o600))
	require.NoError(t, NewGuestMetadataStore(dir, nil).Set("a", &GuestMetadata{}))
	require.NoError(t, NewDockerMetadataStore(dir, nil).Set("a", &DockerMetadata{}))
}
