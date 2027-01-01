package workspaceorg

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/require"
)

func testWorkspace(t *testing.T, record string) (*Workspace, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "orgs", "acme")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "org.json"), []byte(record), 0o600))
	workspace, err := Open(root)
	require.NoError(t, err)
	t.Cleanup(func() { _ = workspace.Close() })
	return workspace, dir
}

// The workspace may save between the read and the rename.
func TestUpdateKeepsASaveItDidNotSee(t *testing.T) {
	workspace, dir := testWorkspace(t, `{"id":"acme","displayName":"Before"}`)
	runs := 0
	require.NoError(t, workspace.Update(context.Background(), "acme", func(org *models.Organization) (bool, error) {
		if runs++; runs == 1 {
			saved := filepath.Join(dir, "new")
			require.NoError(t, os.WriteFile(saved, []byte(`{"id":"acme","displayName":"Renamed"}`), 0o600))
			require.NoError(t, os.Rename(saved, filepath.Join(dir, "org.json")))
		}
		org.OwnerUserID = "owner"
		return true, nil
	}))
	require.Equal(t, 2, runs)
	data, err := os.ReadFile(filepath.Join(dir, "org.json"))
	require.NoError(t, err)
	var org models.Organization
	require.NoError(t, json.Unmarshal(data, &org))
	require.Equal(t, "Renamed", org.DisplayName)
	require.Equal(t, "owner", org.OwnerUserID)
	names, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, names, 1, "a temporary file was left behind")
}

func TestUpdateWithoutAChangeLeavesTheFile(t *testing.T) {
	const record = `{"displayName":"A","unknown":[1]}`
	workspace, dir := testWorkspace(t, record)
	require.NoError(t, workspace.Update(context.Background(), "acme", func(org *models.Organization) (bool, error) {
		org.DisplayName = "B"
		return false, nil
	}))
	data, err := os.ReadFile(filepath.Join(dir, "org.json"))
	require.NoError(t, err)
	require.Equal(t, record, string(data))
	err = workspace.Update(context.Background(), "other", func(*models.Organization) (bool, error) { return true, nil })
	require.ErrorIs(t, err, os.ErrNotExist)
}

// Member removal takes a missing organization to mean that nobody has access, so a
// file that vanishes during the save must not look like one.
func TestUpdateReportsAFileThatVanishesDuringTheSave(t *testing.T) {
	workspace, dir := testWorkspace(t, `{"id":"acme"}`)
	file := filepath.Join(dir, "org.json")
	err := workspace.updateOnce(context.Background(), "acme", time.Now(), func(*models.Organization) (bool, error) {
		return true, os.Remove(file)
	})
	require.ErrorIs(t, err, ErrChanged)
	require.NotErrorIs(t, err, os.ErrNotExist)
}

func TestUpdateKeepsTheWorkspaceUserAsOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give files away")
	}
	for _, tc := range []struct{ dir, file, want int }{{1000, 0, 1000}, {0, 1000, 1000}, {1000, 1000, 1000}} {
		workspace, dir := testWorkspace(t, `{"id":"acme"}`)
		file := filepath.Join(dir, "org.json")
		require.NoError(t, os.Chown(dir, tc.dir, tc.dir))
		require.NoError(t, os.Chown(file, tc.file, tc.file))
		require.NoError(t, workspace.Update(context.Background(), "acme", func(*models.Organization) (bool, error) { return true, nil }))
		info, err := os.Stat(file)
		require.NoError(t, err)
		require.EqualValues(t, tc.want, info.Sys().(*syscall.Stat_t).Uid)
	}
}

func TestUpdateUsesOnlyPlainFilesAndDirectories(t *testing.T) {
	const record = `{"id":"acme"}`
	change := func(org *models.Organization) (bool, error) {
		org.DisplayName = "Changed"
		return true, nil
	}
	for _, name := range []string{"orgs", "orgs/acme", "orgs/acme/org.json"} {
		workspace, dir := testWorkspace(t, record)
		path := filepath.Join(filepath.Dir(filepath.Dir(dir)), name)
		moved := filepath.Join(t.TempDir(), "moved")
		require.NoError(t, os.Rename(path, moved))
		require.NoError(t, os.Symlink(moved, path))
		require.Error(t, workspace.Update(context.Background(), "acme", change), name)
		data, err := os.ReadFile(filepath.Join(dir, "org.json"))
		require.NoError(t, err)
		require.Equal(t, record, string(data), name)
	}
	workspace, dir := testWorkspace(t, record)
	file := filepath.Join(dir, "org.json")
	require.NoError(t, os.Remove(file))
	require.NoError(t, syscall.Mkfifo(file, 0o600))
	require.Error(t, workspace.Update(context.Background(), "acme", change))
}

func TestReadAndNamesCoverEveryOrganization(t *testing.T) {
	workspace, dir := testWorkspace(t, `{"id":"acme","displayName":"Acme"}`)
	require.NoError(t, os.Mkdir(filepath.Join(filepath.Dir(dir), "empty"), 0o755))
	names, err := workspace.Names()
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"acme", "empty"}, names)
	org, err := workspace.Read("acme")
	require.NoError(t, err)
	require.Equal(t, "Acme", org.DisplayName)
	_, err = workspace.Read("empty")
	require.ErrorIs(t, err, os.ErrNotExist)
}
