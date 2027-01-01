package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A power cut can leave these files empty or cut short, and monitoring does not
// start without them.
func TestAgentRecordsSurviveADamagedFile(t *testing.T) {
	now := time.Now().UTC()
	for name, damage := range map[string]func(string) error{
		"empty":   func(path string) error { return os.WriteFile(path, nil, 0o600) },
		"cut":     func(path string) error { return os.Truncate(path, 20) },
		"missing": os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			hosts := NewHostContinuityStore(dir, nil)
			require.NoError(t, hosts.Upsert(HostContinuityEntry{HostID: "kept", LastSeen: now}))
			require.NoError(t, hosts.UpsertDurable(HostContinuityEntry{HostID: "gone", RemovedAt: now}))
			docker := NewDockerReportOrderStore(dir, nil)
			require.NoError(t, docker.Upsert(DockerReportOrderEntry{HostID: "box", TokenID: "t", LastReceivedAt: now}))

			for _, file := range []string{hostContinuityFileName, dockerReportOrderFileName} {
				require.NoError(t, damage(filepath.Join(dir, file)))
			}

			hosts = NewHostContinuityStore(dir, nil)
			require.NoError(t, hosts.LoadError())
			require.Len(t, hosts.RecentEntries(time.Time{}), 1)
			require.Len(t, hosts.RemovedEntries(), 1, "a removed agent must stay removed")
			docker = NewDockerReportOrderStore(dir, nil)
			require.NoError(t, docker.LoadError())
			entry, ok := docker.Get("box")
			require.True(t, ok)
			require.Equal(t, "t", entry.TokenID)

			kept, err := filepath.Glob(filepath.Join(dir, "*.corrupt-*"))
			require.NoError(t, err)
			require.Len(t, kept, map[bool]int{true: 0, false: 2}[name == "missing"])
		})
	}
}

// Monitoring must not start from an older or empty record when the copy is no
// good either.
func TestAgentRecordStaysUnavailableWithoutAGoodCopy(t *testing.T) {
	for _, recordGone := range []bool{false, true} {
		dir := t.TempDir()
		require.NoError(t, NewHostContinuityStore(dir, nil).Upsert(HostContinuityEntry{HostID: "a"}))
		path := filepath.Join(dir, hostContinuityFileName)
		require.NoError(t, os.WriteFile(path+journalCopySuffix, []byte("{"), 0o600))
		if recordGone {
			require.NoError(t, os.Remove(path))
		} else {
			require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
		}
		require.Error(t, NewHostContinuityStore(dir, nil).LoadError())
	}
}

// Every report moves a receipt time. Syncing each of those writes would wear
// out an SD card.
func TestAgentRecordCopyIsNotRewrittenForEveryReport(t *testing.T) {
	dir := t.TempDir()
	store := NewDockerReportOrderStore(dir, nil)
	path := filepath.Join(dir, dockerReportOrderFileName+journalCopySuffix)
	report := func(sequence uint64, token string) string {
		require.NoError(t, store.Upsert(DockerReportOrderEntry{HostID: "box", StreamID: "s", Sequence: sequence, TokenID: token, LastReceivedAt: time.Now()}))
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		return string(data)
	}
	first := report(1, "t")
	require.Equal(t, first, report(2, "t"))
	require.NotEqual(t, first, report(3, "other"))

	store.copy.written = time.Now().Add(-2 * journalCopyMaxAge)
	require.Contains(t, report(4, "other"), `"sequence":4`)
}
