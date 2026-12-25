package config

import (
	"testing"
	"time"
)

func TestAllowRemovedDockerSurvivesReloadAndEndsWithTheRemoval(t *testing.T) {
	dir := t.TempDir()
	store := NewHostContinuityStore(dir, nil)
	now := time.Now().UTC()
	for _, entry := range []HostContinuityEntry{
		{HostID: "removed", MachineID: "machine-1", LastSeen: now, RemovedAt: now},
		{HostID: "enrolled", MachineID: "machine-1", LastSeen: now},
		{HostID: "elsewhere", MachineID: "machine-2", LastSeen: now, RemovedAt: now},
	} {
		if err := store.Upsert(entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AllowRemovedDocker("removed"); err != nil {
		t.Fatal(err)
	}
	if err := store.AllowRemovedDocker("enrolled"); err != nil {
		t.Fatal(err)
	}

	store = NewHostContinuityStore(dir, nil)
	for id, want := range map[string]bool{"removed": true, "enrolled": false, "elsewhere": false} {
		if entry, ok := store.Get(id); !ok || entry.DockerAllowed != want {
			t.Fatalf("%s: DockerAllowed = %v (%v), want %v", id, entry.DockerAllowed, ok, want)
		}
	}
	if _, err := store.ClearRemoval("removed", "", false); err != nil {
		t.Fatal(err)
	}
	if entry, _ := store.Get("removed"); entry.DockerAllowed {
		t.Fatal("the next removal would start with Docker allowed")
	}
}
