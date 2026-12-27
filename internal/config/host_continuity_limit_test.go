package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestFullAgentListStillAcceptsChangesToKnownHosts(t *testing.T) {
	store := NewHostContinuityStore(t.TempDir(), nil)
	entry := func(id string, size int64) HostContinuityEntry {
		return HostContinuityEntry{HostID: id, Hostname: id, DisplayName: strings.Repeat("a", int(size)), LastSeen: time.Now()}
	}
	known := entry("known", maxHostContinuityNewHostBytes-4096)
	if err := store.ObserveReport(known); err != nil {
		t.Fatalf("a host below the limit was refused: %v", err)
	}
	if err := store.ObserveReport(entry("new", 8192)); !errors.Is(err, ErrMetadataFileTooLarge) {
		t.Fatalf("new host above the limit = %v, want a refusal", err)
	}
	known.DisplayName += strings.Repeat("a", 8192)
	known.AgentVersion = "v6.12.0"
	if err := store.ObserveReport(known); err != nil {
		t.Fatalf("a known host could not change: %v", err)
	}

	// Reports can never use the last of the file, which a removal needs.
	grown := known
	grown.DisplayName = strings.Repeat("a", int(maxHostContinuityReportBytes))
	if err := store.ObserveReport(grown); !errors.Is(err, ErrMetadataFileTooLarge) {
		t.Fatalf("a report grew the list above its limit: %v", err)
	}
	if err := store.Upsert(grown); err != nil {
		t.Fatal(err)
	}
	grown.LastSeen = time.Now().Add(time.Minute)
	if err := store.ObserveReport(grown); err != nil {
		t.Fatalf("a report that adds nothing was refused: %v", err)
	}
	grown.RemovedAt, grown.RemovedTokenHash = time.Now(), strings.Repeat("a", 64)
	if err := store.UpsertDurable(grown); err != nil {
		t.Fatalf("a known host could not be removed: %v", err)
	}
	if err := store.Upsert(HostContinuityEntry{HostID: "known", Hostname: "known"}); err != nil {
		t.Fatal(err)
	}
	if err := store.ObserveReport(entry("new", 8192)); err != nil {
		t.Fatalf("a new host was refused after making room: %v", err)
	}
}
