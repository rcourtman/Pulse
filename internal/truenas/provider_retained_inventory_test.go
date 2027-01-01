package truenas

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type sequenceFetcher struct{ snapshots []FixtureSnapshot }

func (f *sequenceFetcher) Fetch(context.Context) (*FixtureSnapshot, error) {
	next := f.snapshots[0]
	f.snapshots = f.snapshots[1:]
	return copyFixtureSnapshot(&next), nil
}

// One failed optional call used to remove every app, VM or share until the next
// poll that could read them.
func TestProviderKeepsLastKnownAppsVMsAndSharesWhenTheirReadFails(t *testing.T) {
	previous := IsFeatureEnabled()
	SetFeatureEnabled(true)
	t.Cleanup(func() { SetFeatureEnabled(previous) })

	start := time.Now().UTC().Truncate(time.Second)
	full := func(at time.Duration) FixtureSnapshot {
		return FixtureSnapshot{
			CollectedAt: start.Add(at),
			System:      SystemInfo{Hostname: "nas", MachineID: "SERIAL-1"},
			Apps:        []App{{ID: "plex", Name: "plex", State: "RUNNING"}},
			VMs:         []VirtualMachine{{ID: "1", Name: "vm", State: "RUNNING"}},
			Shares:      []NetworkShare{{ID: "1", Name: "media", Protocol: "SMB", Enabled: true}, {ID: "1", Name: "backup", Protocol: "NFS", Enabled: true}},
		}
	}
	failed := func(at time.Duration, denied bool) FixtureSnapshot {
		snapshot := full(at)
		snapshot.Apps, snapshot.VMs, snapshot.Shares = nil, nil, snapshot.Shares[:1]
		for _, kind := range []string{"apps", "vms", "nfs-shares"} {
			snapshot.Unread = append(snapshot.Unread, UnreadInventory{Kind: kind, AccessDenied: denied})
		}
		return snapshot
	}
	replaced := failed(5*time.Minute, false)
	replaced.System.MachineID = "SERIAL-2"
	empty := full(4 * time.Minute)
	empty.Apps, empty.VMs, empty.Shares = nil, nil, nil

	provider := NewLiveProviderForConnection(&sequenceFetcher{snapshots: []FixtureSnapshot{
		full(0), failed(time.Minute, false), failed(3*time.Minute, false), empty,
		full(0), replaced, full(0), failed(time.Minute, true),
	}}, "conn")
	refresh := func() map[string]unifiedresources.Resource {
		t.Helper()
		if err := provider.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		byName := map[string]unifiedresources.Resource{}
		for _, record := range provider.Records() {
			byName[record.Resource.Name] = record.Resource
		}
		return byName
	}

	if got := refresh(); len(got) != 5 {
		t.Fatalf("seed: %d resources", len(got))
	}
	for range 2 { // Repeated failures keep the time of the last real read.
		got := refresh()
		if len(got) != 5 {
			t.Fatalf("failed reads left %d of 5 resources", len(got))
		}
		for _, name := range []string{"plex", "vm", "backup"} {
			if !got[name].LastSeen.Equal(start) {
				t.Errorf("%s last seen %v, want the last real read %v", name, got[name].LastSeen, start)
			}
		}
		if !got["media"].LastSeen.After(start) || !got["nas"].LastSeen.After(start) {
			t.Error("readings that did succeed were not renewed")
		}
	}

	registry := unifiedresources.NewRegistry(nil)
	registry.IngestRecords(unifiedresources.SourceTrueNAS, provider.Records())
	registry.MarkStale(start.Add(3*time.Minute), nil)
	for _, resource := range registry.List() {
		want := "online"
		if name := resource.Name; name == "plex" || name == "vm" || name == "backup" {
			want = "stale"
		}
		if got := resource.SourceStatus[unifiedresources.SourceTrueNAS].Status; got != want {
			t.Errorf("%s is %q, want %q", resource.Name, got, want)
		}
	}

	if got := refresh(); len(got) != 1 {
		t.Fatalf("apps, VMs and shares that are really gone were kept: %d resources", len(got))
	}
	refresh()
	if got := refresh(); len(got) != 2 {
		t.Fatalf("another machine at the same address inherited inventory: %d resources", len(got))
	}
	refresh()
	if got := refresh(); len(got) != 2 {
		t.Fatalf("inventory kept after TrueNAS refused the read: %d resources", len(got))
	}
}
