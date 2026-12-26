//go:build !release

package unifiedresources

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func guestIdentitySnapshot(kind ResourceType, instance, node string, number int, uid string) models.StateSnapshot {
	now := time.Now().UTC()
	s := models.StateSnapshot{}
	id := fmt.Sprintf("%s:%s:%d", instance, node, number)
	if kind == ResourceTypeVM {
		s.VMs = []models.VM{{ID: id, Instance: instance, Node: node, VMID: number, GuestUID: uid, Name: "database", Status: "running", LastSeen: now}}
	} else {
		s.Containers = []models.Container{{ID: id, Instance: instance, Node: node, VMID: number, GuestUID: uid, Name: "database", Type: "lxc", Status: "running", LastSeen: now}}
	}
	return s
}

func TestGuestIdentityUnverifiedLinkReplay(t *testing.T) {
	for _, kind := range []ResourceType{ResourceTypeVM, ResourceTypeSystemContainer} {
		t.Run(string(kind), func(t *testing.T) {
			dir := t.TempDir()
			open := func() *SQLiteResourceStore {
				store, err := NewSQLiteResourceStore(dir, "tenant")
				if err != nil {
					t.Fatal(err)
				}
				return store
			}
			store := open()
			defer func() { store.Close() }()
			now := time.Now().UTC()
			// The same VMID and name reappeared with a different UID. Both
			// occupants had polls without a UID while the old agent was visible.
			poll := func(uid string) (Resource, string) {
				t.Helper()
				s := guestIdentitySnapshot(kind, "test-lab", "pvea", 812, uid)
				s.Hosts = []models.Host{{
					ID: "retired", MachineID: "retired", Hostname: "database", Status: "online",
					LastSeen: now, APTCheckState: "enabled",
					PackageUpdates: &models.HostPackageUpdateStatus{Supported: true, Manager: "apt", PendingCount: 2, CheckedAt: now},
				}}
				a := NewMonitorAdapter(NewRegistry(store))
				a.PopulateFromSnapshot(s)
				guests, agents := a.GetByType(kind), a.GetByType(ResourceTypeAgent)
				if len(guests) != 1 || guests[0].Agent != nil || len(agents) != 1 || agents[0].Agent.PackageUpdates == nil {
					t.Fatalf("poll %q did not keep retired reporter separate", uid)
				}
				return guests[0], agents[0].ID
			}
			original, agent := poll("first")
			pending, _ := poll("")
			legacy := buildHashID(kind, "proxmox-unverified:"+original.ID)
			if pending.ID == original.ID || pending.ID == legacy {
				t.Fatal("temporary guest reused a linkable identity")
			}
			for _, id := range []string{pending.ID, " " + pending.ID + " "} {
				for _, link := range []ResourceLink{{ResourceA: agent, ResourceB: id}, {ResourceA: id, ResourceB: agent}} {
					for _, db := range []ResourceStore{store, NewMemoryStore()} {
						if err := db.AddLink(link); !errors.Is(err, ErrUnverifiedGuest) {
							t.Fatalf("%T accepted temporary link: %v", db, err)
						}
					}
				}
			}
			if links, err := store.GetLinks(); err != nil || len(links) != 0 {
				t.Fatal("failed link was persisted")
			}
			// Simulate a saved pre-fix decision and a restored invalid link.
			for _, id := range []string{legacy, pending.ID} {
				if _, err := store.db.Exec(`INSERT INTO resource_links
					(resource_a, resource_b, primary_id, reason, created_by, created_at)
					VALUES (?, ?, ?, ?, ?, ?)`, id, agent, id, "fixture", "test", now); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			store = open()
			links, err := store.GetLinks()
			if err != nil || len(links) != 2 {
				t.Fatalf("missing fixture links: %v", err)
			}
			replacement, _ := poll("second")
			if replacement.ID == original.ID {
				t.Fatal("replacement kept first identity")
			}
			for i := 0; i < 13; i++ {
				poll("")
			}
			restored, _ := poll("second")
			if restored.ID != replacement.ID {
				t.Fatal("restoring UID changed the replacement identity")
			}
		})
	}
}

func TestGuestIdentityAcrossMonitorRebuilds(t *testing.T) {
	for _, kind := range []ResourceType{ResourceTypeVM, ResourceTypeSystemContainer} {
		t.Run(string(kind), func(t *testing.T) {
			dir := t.TempDir()
			var store *SQLiteResourceStore
			var adapter *MonitorAdapter
			open := func() {
				if store != nil {
					if err := store.Close(); err != nil {
						t.Fatal(err)
					}
				}
				var err error
				store, err = NewSQLiteResourceStore(dir, "tenant")
				if err != nil {
					t.Fatal(err)
				}
				adapter = NewMonitorAdapter(NewRegistry(store))
			}
			open()
			defer func() { store.Close() }()
			now := time.Now().UTC()
			reporter := models.Host{ID: "inside", Hostname: "database", MachineID: "machine-one", Status: "online", LastSeen: now, APTCheckState: "enabled",
				StorageCleanup: &models.HostStorageCleanupStatus{Supported: true, Provider: "apt-package-cache"},
				PackageUpdates: &models.HostPackageUpdateStatus{Manager: "apt", Supported: true, CheckedAt: now, PendingCount: 12, APTRefreshMarkerAt: now}}
			poll := func(uid, node string, vmid int) Resource {
				t.Helper()
				s := guestIdentitySnapshot(kind, "lab", node, vmid, uid)
				s.Hosts = []models.Host{reporter}
				adapter.PopulateFromSnapshot(s)
				guests := adapter.GetByType(kind)
				if len(guests) != 1 {
					t.Fatalf("got %d guests", len(guests))
				}
				return guests[0]
			}
			original := poll("first", "a", 801)
			agent := adapter.GetByType(ResourceTypeAgent)[0]
			if original.ID != ProxmoxGuestCanonicalID(kind, "lab", 801) || original.Agent != nil {
				t.Fatal("first sighting changed the guest ID or inferred a link")
			}
			if err := store.AddLink(ResourceLink{ResourceA: original.ID, ResourceB: agent.ID, PrimaryID: original.ID}); err != nil {
				t.Fatal(err)
			}
			checkOriginal := func(r Resource) {
				t.Helper()
				if r.ID != original.ID || r.Agent == nil || r.Agent.PackageUpdates == nil || r.Agent.PackageUpdates.PendingCount != 12 {
					t.Fatalf("lost confirmed guest %q", r.ID)
				}
			}
			checkOriginal(poll("FIRST", "b", 801))
			open()
			checkOriginal(poll("first", "b", 801))
			adapter.PopulateFromSnapshot(models.StateSnapshot{Hosts: []models.Host{reporter}})
			checkSeparate := func(r Resource) {
				t.Helper()
				if r.ID == original.ID || r.Agent != nil || len(r.SupersededCanonicalIDs) != 0 || len(adapter.GetByType(ResourceTypeAgent)) != 1 {
					t.Fatalf("replacement %q inherited original identity or report", r.ID)
				}
			}
			second := poll("second", "b", 801)
			checkSeparate(second)
			if second.ID != ProxmoxGuestUIDCanonicalID(kind, "lab", "second") {
				t.Fatal("unexpected replacement ID")
			}
			open()
			moved := poll("second", "c", 801)
			checkSeparate(moved)
			if moved.ID != second.ID {
				t.Fatal("replacement changed identity on migration")
			}
			if got, _, ok := adapter.GetByReference("lab:b:801"); !ok || got.ID != second.ID {
				t.Fatal("migrated source reference resolved to the wrong guest")
			}
			checkSeparate(poll("", "c", 801))
			checkSeparate(poll("third", "c", 801))
			checkOriginal(poll("first", "d", 902))
			checkSeparate(poll("fourth", "d", 902))
			open()
			checkOriginal(poll("first", "a", 801))
			reporter.APTCheckState = "disabled"
			reporter.PackageUpdates = nil
			off := poll("first", "a", 801)
			if off.Agent == nil || off.Agent.APTCheckState != "disabled" || off.Agent.PackageUpdates != nil || off.Agent.CommandsEnabled {
				t.Fatal("link must not confer consent")
			}
			if err := store.AddExclusion(ResourceExclusion{ResourceA: original.ID, ResourceB: agent.ID}); err != nil {
				t.Fatal(err)
			}
			open()
			if poll("first", "a", 801).Agent != nil {
				t.Fatal("relink after explicit split")
			}
		})
	}
}

func TestGuestIdentityHistoryScope(t *testing.T) {
	for _, store := range []ResourceStore{nil, NewMemoryStore()} {
		m := NewMonitorAdapter(NewRegistry(store))
		poll := func(typ ResourceType, site, uid string) string {
			m.PopulateFromSnapshot(guestIdentitySnapshot(typ, site, "a", 801, uid))
			return m.GetByType(typ)[0].ID
		}
		old := poll(ResourceTypeVM, "lab", "")
		if poll(ResourceTypeVM, "lab", "first") != old {
			t.Fatal("first UID must preserve legacy ID")
		}
		if store != nil {
			m = NewMonitorAdapter(NewRegistry(store))
		}
		if poll(ResourceTypeVM, "lab", "other") == old {
			t.Fatal("reused slot retained old identity")
		}
		for _, other := range []struct {
			kind ResourceType
			site string
		}{{ResourceTypeSystemContainer, "lab"}, {ResourceTypeVM, "remote"}} {
			if poll(other.kind, other.site, "other") != ProxmoxGuestCanonicalID(other.kind, other.site, 801) {
				t.Fatal("UID crossed type or instance boundary")
			}
		}
	}
}

func TestGuestIdentityBindingFailure(t *testing.T) {
	dir := t.TempDir()
	db, err := NewSQLiteResourceStore(dir, "one")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.db.Exec("CREATE TRIGGER block_guest_pin BEFORE INSERT ON proxmox_guest_identity WHEN NEW.binding LIKE 'uid:%' BEGIN SELECT RAISE(ABORT, 'test failure'); END"); err != nil {
		t.Fatal(err)
	}
	adapter := NewMonitorAdapter(NewRegistry(db))
	s := guestIdentitySnapshot(ResourceTypeVM, "lab", "a", 801, "first")
	adapter.PopulateFromSnapshot(s)
	slot := ProxmoxGuestCanonicalID(ResourceTypeVM, "lab", 801)
	if adapter.GetByType(ResourceTypeVM)[0].ID == slot {
		t.Fatal("failed write trusted unconfirmed slot")
	}
	var n int
	if err = db.db.QueryRow("SELECT count(*) FROM proxmox_guest_identity").Scan(&n); err != nil || n != 0 {
		t.Fatalf("partial write: %d %v", n, err)
	}
	if _, err = db.db.Exec("DROP TRIGGER block_guest_pin"); err != nil {
		t.Fatal(err)
	}
	adapter.PopulateFromSnapshot(s)
	if adapter.GetByType(ResourceTypeVM)[0].ID != slot {
		t.Fatal("could not retry binding")
	}
	other, err := NewSQLiteResourceStore(dir, "two")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	rr := NewRegistry(other)
	rr.IngestSnapshot(guestIdentitySnapshot(ResourceTypeVM, "lab", "a", 801, "different"))
	if rr.ListByType(ResourceTypeVM)[0].ID != slot {
		t.Fatal("identity crossed tenant boundary")
	}
}

func TestGuestIdentityRehydratedSlot(t *testing.T) {
	seed := NewRegistry(nil)
	seed.IngestSnapshot(guestIdentitySnapshot(ResourceTypeVM, "lab", "a", 801, "first"))
	db, err := NewSQLiteResourceStore(t.TempDir(), "lab")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rr := NewRegistry(db)
	rr.IngestResources(seed.List())
	var count int
	if err := db.db.QueryRow("SELECT count(*) FROM proxmox_guest_identity").Scan(&count); err != nil || count != 0 {
		t.Fatalf("read projection wrote bindings %d %v", count, err)
	}
	rr.IngestSnapshot(guestIdentitySnapshot(ResourceTypeVM, "lab", "a", 801, "second"))
	want := ProxmoxGuestUIDCanonicalID(ResourceTypeVM, "lab", "second")
	if _, ok := rr.Get(want); !ok {
		t.Fatal("rehydrated slot taken by a replacement")
	}
}

func TestGuestIdentityRenumberedSlotReuse(t *testing.T) {
	adapter := NewMonitorAdapter(NewRegistry(NewMemoryStore()))
	s := guestIdentitySnapshot(ResourceTypeVM, "lab", "a", 801, "first")
	adapter.PopulateFromSnapshot(s)
	before := adapter.GetByType(ResourceTypeVM)[0].ID
	moved := guestIdentitySnapshot(ResourceTypeVM, "lab", "a", 802, "first")
	replacement := guestIdentitySnapshot(ResourceTypeVM, "lab", "a", 801, "second")
	moved.VMs = append(moved.VMs, replacement.VMs...)
	for range 2 {
		adapter.PopulateFromSnapshot(moved)
		if len(adapter.GetByType(ResourceTypeVM)) != 2 {
			t.Fatal("renumbering merged distinct guests")
		}
		for vmid, want := range map[int]string{801: ProxmoxGuestUIDCanonicalID(ResourceTypeVM, "lab", "second"), 802: before} {
			got, _, ok := adapter.GetByReference(fmt.Sprintf("lab:old-node:%d", vmid))
			if !ok || got.ID != want {
				t.Fatalf("VMID %d: expected %s", vmid, want)
			}
		}
		moved.VMs[0], moved.VMs[1] = moved.VMs[1], moved.VMs[0]
	}
}

func TestProxmoxSiteIdentityAcrossMigrationAndReuse(t *testing.T) {
	t.Parallel()
	adapter := NewMonitorAdapter(NewRegistry(NewMemoryStore()))
	first := ProxmoxGuestCanonicalID(ResourceTypeVM, "east", 100)
	replacement := ProxmoxGuestUIDCanonicalID(ResourceTypeVM, "east", "uid-new")
	remote := ProxmoxGuestCanonicalID(ResourceTypeVM, "west", 100)
	if first == replacement || first == remote || replacement == remote {
		t.Fatalf("expected distinct guest IDs: first=%q replacement=%q remote=%q", first, replacement, remote)
	}

	// The west guest stays put while east migrates, vacates the slot and
	// reuses it. Only the original east node has a confirmed agent.
	now := time.Now().UTC()
	var westParent string
	for i, step := range []struct {
		name, node, uid, wantID string
	}{
		{"initial", "pve", "uid-old", first},
		{"migration", "pve2", "uid-old", first},
		{"east absent", "", "", ""},
		{"reuse", "pve2", "uid-new", replacement},
		{"replacement migrates", "pve", "uid-new", replacement},
	} {
		seen := now.Add(time.Duration(i) * time.Second)
		nodes := []models.Node{
			siteNode("east", "pve", seen),
			siteNode("east", "pve2", seen),
			siteNode("west", "pve", seen),
		}
		nodes[0].LinkedAgentID = "agent-east"
		for j := range nodes {
			nodes[j].IsClusterMember = true
			nodes[j].ClusterName = "homelab"
			nodes[j].ClusterID = "cluster-" + nodes[j].Instance
		}
		east, target, west := nodes[0], nodes[1], nodes[2]
		host := models.Host{ID: east.LinkedAgentID, Hostname: "pve.east.example", MachineID: "machine-east",
			LinkedNodeID: east.ID, Status: "online", LastSeen: seen}
		vms := []models.VM{siteVM(west, "uid-west")}
		parent := map[string]models.Node{east.Name: east, target.Name: target}[step.node]
		if step.uid != "" {
			vms = append(vms, siteVM(parent, step.uid))
		}
		t.Log(step.name)
		adapter.PopulateFromSnapshot(models.StateSnapshot{Nodes: nodes, Hosts: []models.Host{host}, VMs: vms, LastUpdate: seen})
		if got := len(adapter.GetByType(ResourceTypeVM)); got != len(vms) {
			t.Fatalf("got %d VMs, want %d", got, len(vms))
		}
		gotWest := checkSiteVM(t, adapter, vms[0], remote, west)
		if i == 0 {
			westParent = gotWest
		} else if gotWest != westParent {
			t.Fatalf("west parent changed from %q to %q", westParent, gotWest)
		}
		if step.uid != "" {
			checkSiteVM(t, adapter, vms[1], step.wantID, parent)
		}
		if step.wantID == replacement {
			if _, id, ok := adapter.GetByReference(first); ok {
				t.Fatalf("retired east canonical ID %q still resolves to %q", first, id)
			}
		}
	}
}
