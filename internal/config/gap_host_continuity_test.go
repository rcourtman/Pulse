package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Removing a host blocks its credentials, and forgetting it lifts the block.
// Both must hold after a restart, and a change that could not be written must
// be reported and not take effect until then only in memory.
func TestGapHostRemovalSurvivesRestartOrIsReported(t *testing.T) {
	dir := t.TempDir()
	removed := HostContinuityEntry{
		HostID: "host-1", Hostname: "one.lan", TokenID: "token-1",
		DeniedTokenIDs: []string{"token-1"}, RemovedTokenHash: "hash", RemovedAt: gapTime, LastSeen: gapTime,
	}
	store := NewHostContinuityStore(dir, nil)
	require.NoError(t, store.UpsertDurable(removed))
	reloaded := NewHostContinuityStore(dir, nil).RemovedEntries()
	require.Len(t, reloaded, 1)
	assert.Equal(t, "host-1", reloaded[0].HostID)
	assert.Equal(t, []string{"token-1"}, reloaded[0].DeniedTokenIDs)
	assert.Equal(t, "hash", reloaded[0].RemovedTokenHash)
	assert.True(t, reloaded[0].RemovedAt.Equal(gapTime))

	failing := NewHostContinuityStore(dir, gapFailRenameFS{defaultFileSystem{}, func(string, string) bool { return true }})
	require.Error(t, failing.DeleteDurable("host-1"))
	_, blocked := failing.Get("host-1")
	assert.True(t, blocked, "a removal that is still on disk must still apply")
	other := removed
	other.HostID = "host-2"
	require.Error(t, failing.UpsertDurable(other))
	_, blocked = failing.Get("host-2")
	assert.False(t, blocked)

	require.NoError(t, store.DeleteDurable("host-1"))
	assert.Empty(t, NewHostContinuityStore(dir, nil).RemovedEntries())
}

// A damaged journal still holds the list of removed hosts. Opening it must
// report the damage and leave the file for recovery.
func TestGapDamagedHostJournalIsReportedAndKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "host_continuity.json")
	damaged := []byte(`{"host-1":{"hostId":"host-1","removedAt":"2025-0`)
	require.NoError(t, os.WriteFile(path, damaged, 0o600))

	store := NewHostContinuityStore(dir, nil)
	assert.Error(t, store.LoadError())
	require.NoError(t, store.Close())
	kept, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, damaged, kept)
}

// A machine that was removed and enrolled again has two entries. The enrolled
// one must win even when the removed one was heard from later, or the host
// stays blocked. Another machine using the same token must never match.
func TestGapSameMachinePrefersEnrolledEntry(t *testing.T) {
	store := NewHostContinuityStore(t.TempDir(), nil)
	entry := func(id, machine string, seen, removedAt time.Time) {
		require.NoError(t, store.Upsert(HostContinuityEntry{
			HostID: id, MachineID: machine, Hostname: "web", TokenID: "token", LastSeen: seen, RemovedAt: removedAt,
		}))
	}
	entry("removed", "machine-1", gapTime.Add(3*time.Hour), gapTime.Add(3*time.Hour))
	entry("enrolled-old", "machine-1", gapTime, time.Time{})
	entry("enrolled", "machine-1", gapTime.Add(time.Hour), time.Time{})
	entry("other-machine", "machine-2", gapTime.Add(2*time.Hour), time.Time{})

	got, ok := store.SameMachine("token", "machine-1", "web")
	require.True(t, ok)
	assert.Equal(t, "enrolled", got.HostID)
	_, ok = store.SameMachine("other-token", "machine-1", "web")
	assert.False(t, ok)
	_, ok = store.SameMachine("", "machine-1", "web")
	assert.False(t, ok)
}
