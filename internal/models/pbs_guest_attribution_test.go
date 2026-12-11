package models

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPBSBackupGuestInstancesOmitsUnownedRows(t *testing.T) {
	state := NewState()
	state.PBSBackups = []PBSBackup{
		{ID: "duplicate", BackupType: "vm", VMID: "100"},
		{ID: "duplicate", BackupType: "vm", VMID: "101"},
		{ID: "duplicate", BackupType: "vm", VMID: "102"},
		{ID: "different-type", BackupType: "ct", VMID: "101"},
	}
	check := func(want map[string]string) {
		t.Helper()
		for i, got := range []map[string]string{
			state.PBSBackupGuestInstances(),
			state.GetSnapshot().PBSBackupGuestInstances(),
		} {
			if got == nil || !maps.Equal(got, want) {
				t.Errorf("lookup %d = %#v, want %#v", i, got, want)
			}
		}
	}
	check(map[string]string{})
	state.VMs = []VM{{VMID: 100, Instance: "first"}, {VMID: 101, Instance: "second"}}
	// Preserve row order for duplicate IDs, ignoring the unowned last row.
	check(map[string]string{"duplicate": "second"})
}

func TestPBSExclusiveConfirmersFiltersWholeSharedViews(t *testing.T) {
	overlap := PBSSnapshotRef{BackupType: "vm", VMID: 100, Time: 10}
	mirrorOnly := PBSSnapshotRef{BackupType: "vm", VMID: 101, Time: 10}
	aliasOnly := PBSSnapshotRef{BackupType: "vm", VMID: 102, Time: 10}
	peerMirrorOnly := PBSSnapshotRef{BackupType: "vm", VMID: 103, Time: 10}
	later := PBSSnapshotRef{BackupType: "vm", VMID: 100, Time: 20}
	container := PBSSnapshotRef{BackupType: "ct", VMID: 100, Time: 10}
	view := func(storage string, refs ...PBSSnapshotRef) []PBSGuestConfirmation {
		rows := make([]PBSGuestConfirmation, 0, len(refs))
		for _, ref := range refs {
			rows = append(rows, PBSGuestConfirmation{Storage: storage, BackupType: ref.BackupType, VMID: ref.VMID, Time: ref.Time})
		}
		return rows
	}

	state := NewState()
	// Both aliases on alpha see the overlap, but its private view still
	// confirms a later snapshot even though the mirror also lists it.
	alpha := view("mirror", overlap, mirrorOnly, later)
	alpha = append(alpha, view("alias", overlap, aliasOnly)...)
	alpha = append(alpha, view("private", later)...)
	state.UpdatePBSGuestConfirmationsForInstance("alpha", alpha)
	state.UpdatePBSGuestConfirmationsForInstance("beta", view("mirror", overlap, peerMirrorOnly))
	// An identically named storage on gamma does not share this view, and
	// its container is not the VM with the same numeric ID and timestamp.
	state.UpdatePBSGuestConfirmationsForInstance("gamma", view("mirror", container))

	want := map[PBSSnapshotRef]string{later: "alpha", container: "gamma"}
	if got := state.PBSExclusiveConfirmers(); !maps.Equal(got, want) {
		t.Fatalf("confirmers with overlap = %v, want %v", got, want)
	}

	state.UpdatePBSGuestConfirmationsForInstance("beta", nil)
	// Once the remaining evidence is uncontested, aliases on the same
	// connection agree and must not suppress each other.
	want[overlap], want[mirrorOnly], want[aliasOnly] = "alpha", "alpha", "alpha"
	if got := state.PBSExclusiveConfirmers(); !maps.Equal(got, want) {
		t.Fatalf("confirmers after removal = %v, want %v", got, want)
	}
}

var pbsAttributionTime = time.Date(2026, time.October, 7, 12, 0, 0, 0, time.UTC)

func collidingPBSGuests() []PBSGuestCandidate {
	return []PBSGuestCandidate{
		{BackupType: "vm", VMID: 100, Instance: "home", Node: "pmx1", Name: "docker1"},
		{BackupType: "vm", VMID: 100, Instance: "hetzner", Node: "pmx1", Name: "docker1"},
		// Only one connection has these, so their snapshots teach the sources.
		{BackupType: "vm", VMID: 200, Instance: "home", Node: "pmx2", Name: "web"},
		{BackupType: "vm", VMID: 300, Instance: "hetzner", Node: "pmx3", Name: "mail"},
	}
}

func pbsAttributionBackup(id, vmid string, extra PBSBackup) PBSBackup {
	extra.ID = id
	extra.VMID = vmid
	extra.BackupType = "vm"
	extra.BackupTime = pbsAttributionTime
	if extra.Instance == "" {
		extra.Instance = "pbs-main"
	}
	return extra
}

func teachingPBSBackups() []PBSBackup {
	return []PBSBackup{
		pbsAttributionBackup("home-own", "200", PBSBackup{Datastore: "home-store", Owner: "home@pbs!token"}),
		pbsAttributionBackup("hetzner-own", "300", PBSBackup{Datastore: "hetzner-store", Owner: "hetzner@pbs!token"}),
	}
}

func attributedOf(t *testing.T, backups []PBSBackup, guests []PBSGuestCandidate, confirmers map[PBSSnapshotRef]string, id string) string {
	t.Helper()
	attributed := AttributePBSBackups(backups, guests, confirmers)
	if len(attributed) != len(backups) {
		t.Fatalf("attributions = %d, want one per backup (%d)", len(attributed), len(backups))
	}
	for i, backup := range backups {
		if backup.ID == id {
			return attributed[i]
		}
	}
	t.Fatalf("no backup %q", id)
	return ""
}

func TestAttributePBSBackups(t *testing.T) {
	ref := PBSSnapshotRef{BackupType: "vm", VMID: 100, Time: pbsAttributionTime.Unix()}
	for _, tc := range []struct {
		name       string
		backup     PBSBackup
		guests     []PBSGuestCandidate
		confirmers map[PBSSnapshotRef]string
		want       string
	}{
		{
			name:   "a VMID only one connection has belongs to it",
			backup: pbsAttributionBackup("b", "200", PBSBackup{}),
			want:   "home",
		},
		{
			name:   "no guest of that VMID",
			backup: pbsAttributionBackup("b", "999", PBSBackup{}),
		},
		{
			name:   "a VM snapshot cannot take a container's VMID",
			backup: pbsAttributionBackup("b", "100", PBSBackup{}),
			guests: []PBSGuestCandidate{{BackupType: "ct", VMID: 100, Instance: "home", Node: "pmx1"}},
		},
		{
			name:   "a connection's own stale duplicates are still one connection",
			backup: pbsAttributionBackup("b", "400", PBSBackup{}),
			guests: []PBSGuestCandidate{
				{BackupType: "vm", VMID: 400, Instance: "home", Node: "pmx1"},
				{BackupType: "vm", VMID: 400, Instance: "home", Node: "pmx2"},
			},
			want: "home",
		},
		{
			name:   "the stronger label match wins",
			backup: pbsAttributionBackup("b", "100", PBSBackup{Comment: "web-b"}),
			guests: []PBSGuestCandidate{
				{BackupType: "vm", VMID: 100, Instance: "home", Node: "pmx1", Name: "web-a"},
				{BackupType: "vm", VMID: 100, Instance: "hetzner", Node: "pmx1", Name: "web-b"},
			},
			want: "hetzner",
		},
		{
			name:   "tied labels with no other evidence stay unattributed",
			backup: pbsAttributionBackup("b", "100", PBSBackup{Comment: "docker1"}),
		},
		{
			name:       "an exclusive view settles tied labels",
			backup:     pbsAttributionBackup("b", "100", PBSBackup{Comment: "docker1"}),
			confirmers: map[PBSSnapshotRef]string{ref: "home"},
			want:       "home",
		},
		{
			name:       "an exclusive view settles a snapshot with no labels",
			backup:     pbsAttributionBackup("b", "100", PBSBackup{}),
			confirmers: map[PBSSnapshotRef]string{ref: "hetzner"},
			want:       "hetzner",
		},
		{
			name:       "an exclusive view does not outvote a stronger match",
			backup:     pbsAttributionBackup("b", "100", PBSBackup{Comment: "web-b"}),
			confirmers: map[PBSSnapshotRef]string{ref: "home"},
			guests: []PBSGuestCandidate{
				{BackupType: "vm", VMID: 100, Instance: "home", Node: "pmx1", Name: "web-a"},
				{BackupType: "vm", VMID: 100, Instance: "hetzner", Node: "pmx1", Name: "web-b"},
			},
			want: "hetzner",
		},
		{
			name:       "an exclusive view from a connection with no such guest takes nothing",
			backup:     pbsAttributionBackup("b", "100", PBSBackup{}),
			confirmers: map[PBSSnapshotRef]string{ref: "elsewhere"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guests := tc.guests
			if guests == nil {
				guests = collidingPBSGuests()
			}
			got := attributedOf(t, []PBSBackup{tc.backup}, guests, tc.confirmers, "b")
			if got != tc.want {
				t.Errorf("attributed to %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAttributePBSBackupsUncontestedPreservesRowOrderAndKind(t *testing.T) {
	guests := []PBSGuestCandidate{
		{BackupType: "vm", VMID: 100, Instance: "home", Node: "old-node"},
		{BackupType: "vm", VMID: 100, Instance: "home", Node: "new-node"},
		{BackupType: "ct", VMID: 100, Instance: "peer"},
		{BackupType: "ct", VMID: 200, Instance: "peer"},
	}
	backups := []PBSBackup{
		{VMID: "100", BackupType: "host"},
		{VMID: " 100 ", BackupType: " CT ", CarriedOver: true},
		{VMID: "100", BackupType: "vm", BackupTime: pbsAttributionTime, InProgress: true},
		{VMID: "200", BackupType: "vm"},
		{VMID: "invalid", BackupType: "ct"},
		{VMID: "200", BackupType: "ct"},
	}
	// An exclusive view cannot displace a sole connection, even when a VM
	// has two observations or a container on another connection shares its ID.
	confirmers := map[PBSSnapshotRef]string{
		{BackupType: "vm", VMID: 100, Time: pbsAttributionTime.Unix()}: "peer",
	}
	if got, want := AttributePBSBackups(backups, guests, confirmers), []string{"", "peer", "home", "", "", "peer"}; !slices.Equal(got, want) {
		t.Fatalf("attributed = %q, want %q in snapshot order", got, want)
	}
}

func TestAttributePBSBackupsUncontestedHistoryAllocation(t *testing.T) {
	guests := []PBSGuestCandidate{{BackupType: "vm", VMID: 100, Instance: "home"}}
	backups := make([]PBSBackup, 1024)
	for i := range backups {
		backups[i] = PBSBackup{VMID: "100", BackupType: "vm"}
	}
	var attributed []string
	allocs := testing.AllocsPerRun(10, func() {
		attributed = AttributePBSBackups(backups, guests, nil)
	})
	// Budget for the result and the small guest index, not an additional
	// history-sized learner buffer or per-row allocation.
	if allocs > 2 {
		t.Fatalf("uncontested history attribution allocated %.0f times, want at most 2", allocs)
	}
	if len(attributed) != len(backups) || attributed[len(backups)-1] != "home" {
		t.Fatal("uncontested history lost the last row's attribution")
	}
}

// The unmatched Backups row tells people that a PBS namespace named after each
// connection keeps colliding guests apart, whatever else they share.
func TestAttributePBSBackupsNamespaceNamedAfterConnectionSettlesCollision(t *testing.T) {
	for _, tc := range []struct{ namespace, want string }{
		{namespace: "home", want: "home"},
		{namespace: "Hetzner", want: "hetzner"},
	} {
		backup := pbsAttributionBackup("b", "100", PBSBackup{Namespace: tc.namespace, Comment: "docker1"})
		if got := attributedOf(t, []PBSBackup{backup}, collidingPBSGuests(), nil, "b"); got != tc.want {
			t.Errorf("namespace %q attributed to %q, want %q", tc.namespace, got, tc.want)
		}
	}
}

// With both clusters visible through their own snapshots, a source only one of
// them uses identifies a collision snapshot that has no labels of its own (#1639).
func TestAttributePBSBackupsLearnsSubmissionSources(t *testing.T) {
	collision := pbsAttributionBackup("collision", "100", PBSBackup{Datastore: "home-store", Owner: "home@pbs!token"})
	unknownSource := pbsAttributionBackup("unknown", "100", PBSBackup{Datastore: "other-store", Owner: "mystery@pbs!token"})
	backups := append(teachingPBSBackups(), collision, unknownSource)

	if got := attributedOf(t, backups, collidingPBSGuests(), nil, "collision"); got != "home" {
		t.Errorf("collision attributed to %q, want home through its source", got)
	}
	if got := attributedOf(t, backups, collidingPBSGuests(), nil, "unknown"); got != "" {
		t.Errorf("unknown source attributed to %q, want none", got)
	}
}

// A cluster that has contributed no attributable snapshot is invisible, so a
// source that looks exclusive to the other cluster proves nothing (#1639).
func TestAttributePBSBackupsInvisibleClusterKeepsCollisionUnattributed(t *testing.T) {
	backups := []PBSBackup{
		pbsAttributionBackup("home-own", "200", PBSBackup{Datastore: "shared", Owner: "shared@pbs!token"}),
		pbsAttributionBackup("collision", "100", PBSBackup{Datastore: "shared", Owner: "shared@pbs!token"}),
	}
	if got := attributedOf(t, backups, collidingPBSGuests(), nil, "collision"); got != "" {
		t.Errorf("collision attributed to %q, want none while hetzner is unobserved", got)
	}
}

// Source inference does not break a tie between labels, even when it is decisive
// (#2292). Recovery points used to, so they could disagree with the badge.
func TestAttributePBSBackupsInferenceDoesNotBreakATie(t *testing.T) {
	backups := append(teachingPBSBackups(),
		pbsAttributionBackup("tied", "100", PBSBackup{Comment: "docker1", Datastore: "home-store", Owner: "home@pbs!token"}))
	if got := attributedOf(t, backups, collidingPBSGuests(), nil, "tied"); got != "" {
		t.Errorf("tied snapshot attributed to %q, want none", got)
	}
}

// Where an exclusive view and the learned source both speak, they must agree,
// whether or not the labels tie. A view normally teaches the learner its own
// source, so they can only disagree over a row that teaches nothing.
func TestAttributePBSBackupsViewAndInferenceMustAgree(t *testing.T) {
	ref := PBSSnapshotRef{BackupType: "vm", VMID: 100, Time: pbsAttributionTime.Add(time.Hour).Unix()}
	for _, comment := range []string{"", "docker1"} {
		backup := pbsAttributionBackup("disputed", "100", PBSBackup{Comment: comment, Datastore: "hetzner-store", Owner: "hetzner@pbs!token", CarriedOver: true})
		backup.BackupTime = pbsAttributionTime.Add(time.Hour)
		backups := append(teachingPBSBackups(), backup)
		if got := attributedOf(t, backups, collidingPBSGuests(), map[PBSSnapshotRef]string{ref: "home"}, "disputed"); got != "" {
			t.Errorf("comment %q: attributed to %q, want none when they disagree", comment, got)
		}
		if got := attributedOf(t, backups, collidingPBSGuests(), map[PBSSnapshotRef]string{ref: "hetzner"}, "disputed"); got != "hetzner" {
			t.Errorf("comment %q: attributed to %q, want hetzner when they agree", comment, got)
		}
	}
}

// A snapshot confirmed by a connection that no longer has the guest still shows
// that connection uses the source, so the source stops identifying anyone else.
func TestAttributePBSBackupsConfirmerWithNoSuchGuestStillTeaches(t *testing.T) {
	gone := pbsAttributionBackup("gone", "100", PBSBackup{Datastore: "home-store", Owner: "home@pbs!token"})
	gone.BackupTime = pbsAttributionTime.Add(time.Hour)
	collision := pbsAttributionBackup("collision", "100", PBSBackup{Datastore: "home-store", Owner: "home@pbs!token"})
	backups := append(teachingPBSBackups(), gone, collision)
	confirmers := map[PBSSnapshotRef]string{{BackupType: "vm", VMID: 100, Time: gone.BackupTime.Unix()}: "elsewhere"}
	if got := attributedOf(t, backups, collidingPBSGuests(), confirmers, "gone"); got != "" {
		t.Errorf("gone attributed to %q, want none", got)
	}
	if got := attributedOf(t, backups, collidingPBSGuests(), confirmers, "collision"); got != "" {
		t.Errorf("collision attributed to %q, want none: its source also serves another connection", got)
	}
}

// A row carried over a failed read, and an in-flight snapshot, are attributed
// like any other but teach nothing about other snapshots.
func TestAttributePBSBackupsOnlyCompletedReadRowsTeach(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*PBSBackup)
	}{
		{name: "carried over a failed read", mutate: func(b *PBSBackup) { b.CarriedOver = true }},
		{name: "in flight", mutate: func(b *PBSBackup) { b.InProgress = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backups := append(teachingPBSBackups(),
				pbsAttributionBackup("collision", "100", PBSBackup{Datastore: "home-store", Owner: "home@pbs!token"}))
			tc.mutate(&backups[0])
			if got := attributedOf(t, backups, collidingPBSGuests(), nil, "home-own"); got != "home" {
				t.Errorf("the row itself attributed to %q, want home", got)
			}
			if got := attributedOf(t, backups, collidingPBSGuests(), nil, "collision"); got != "" {
				t.Errorf("collision attributed to %q, want none: the only teacher of its source did not count", got)
			}
		})
	}
}

func TestAttributePBSBackupsIgnoresOtherSubjects(t *testing.T) {
	backups := []PBSBackup{
		{ID: "host", VMID: "200", BackupType: "host", BackupTime: pbsAttributionTime},
		{ID: "name", VMID: "not-a-vmid", BackupType: "vm", BackupTime: pbsAttributionTime},
		{ID: "zero", VMID: "0", BackupType: "vm", BackupTime: pbsAttributionTime},
	}
	for _, id := range []string{"host", "name", "zero"} {
		if got := attributedOf(t, backups, collidingPBSGuests(), nil, id); got != "" {
			t.Errorf("%s attributed to %q, want none", id, got)
		}
	}
}

// The badge and the API answer come from one rule over one state.
func TestStateAttributionMatchesGuestBackupBadge(t *testing.T) {
	state := issue2681State("", "", pbsAttributionTime)
	state.UpdatePBSGuestConfirmationsForInstance("home", []PBSGuestConfirmation{
		{Storage: "pbs", BackupType: "vm", VMID: 100, Time: pbsAttributionTime.Unix()},
	})
	state.SyncGuestBackupTimes()
	home, hetzner := issue2681LastBackups(state)
	if !home.Equal(pbsAttributionTime) || !hetzner.IsZero() {
		t.Fatalf("badge home=%v hetzner=%v, want only home", home, hetzner)
	}
	byID := state.PBSBackupGuestInstances()
	if byID["home-100"] != "home" || byID["home-101"] != "home" {
		t.Fatalf("attributions = %+v, want both on home", byID)
	}
	for _, backup := range state.GetAttributedPBSBackups() {
		if backup.GuestInstance != byID[backup.ID] {
			t.Errorf("%s reads %q, want %q", backup.ID, backup.GuestInstance, byID[backup.ID])
		}
	}
}

func TestAttributedPBSBackupSerializesGuestBesideTheSnapshot(t *testing.T) {
	encoded, err := json.Marshal(AttributedPBSBackup{
		PBSBackup:     PBSBackup{ID: "b", VMID: "100", CarriedOver: true},
		GuestInstance: "home",
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	if !strings.Contains(text, `"id":"b"`) || !strings.Contains(text, `"guestInstance":"home"`) {
		t.Errorf("encoded = %s, want the snapshot fields and guestInstance side by side", text)
	}
	if strings.Contains(strings.ToLower(text), "carriedover") {
		t.Errorf("encoded = %s, the carried-over mark is internal", text)
	}
	encoded, err = json.Marshal(AttributedPBSBackup{PBSBackup: PBSBackup{ID: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "guestInstance") {
		t.Errorf("encoded = %s, an unattributed snapshot omits guestInstance", encoded)
	}
}

// Registry rollups and Patrol read from snapshots, so a snapshot has to see the
// PVE storage evidence State does, and keep what it captured.
func TestStateSnapshotAttributesLikeState(t *testing.T) {
	state := NewState()
	state.UpdateVMsForInstance("home", []VM{{ID: "home:pmx1:100", VMID: 100, Name: "docker1", Node: "pmx1", Instance: "home"}})
	state.UpdateVMsForInstance("hetzner", []VM{{ID: "hetzner:pmx1:100", VMID: 100, Name: "docker1", Node: "pmx1", Instance: "hetzner"}})
	backup := pbsAttributionBackup("colliding", "100", PBSBackup{Datastore: "shared"})
	state.UpdatePBSBackups("pbs-main", []PBSBackup{backup})
	if got := state.GetSnapshot().PBSBackupGuestInstances()["colliding"]; got != "" {
		t.Fatalf("no evidence yet, but the snapshot names %q", got)
	}

	state.UpdatePBSGuestConfirmationsForInstance("hetzner", []PBSGuestConfirmation{{Storage: "pbs-h", BackupType: "vm", VMID: 100, Time: backup.BackupTime.Unix()}})
	captured := state.GetSnapshot()
	if got, want := captured.PBSBackupGuestInstances()["colliding"], state.PBSBackupGuestInstances()["colliding"]; got != want || got != "hetzner" {
		t.Fatalf("snapshot names %q, state names %q; want hetzner", got, want)
	}
	if got := captured.Clone().AttributedPBSBackups()[0].GuestInstance; got != "hetzner" {
		t.Fatalf("a clone names %q, want hetzner", got)
	}
	if got := state.GetAgentLookupSnapshot().PBSBackupGuestInstances()["colliding"]; got != "hetzner" {
		t.Fatalf("the agent lookup snapshot names %q, want hetzner", got)
	}

	state.UpdatePBSGuestConfirmationsForInstance("hetzner", nil)
	if got := captured.PBSBackupGuestInstances()["colliding"]; got != "hetzner" {
		t.Fatalf("later evidence changed a captured snapshot's answer to %q", got)
	}
	if got := state.GetSnapshot().PBSBackupGuestInstances()["colliding"]; got != "" {
		t.Fatalf("a new snapshot kept withdrawn evidence and names %q", got)
	}
}

func TestAttributedPBSBackupGuest(t *testing.T) {
	settled := AttributedPBSBackup{GuestInstance: " home ", PBSBackup: PBSBackup{BackupType: "CT", VMID: " 100 "}}
	if got, ok := settled.Guest(); !ok || got != (PBSGuestRef{Instance: "home", BackupType: "ct", VMID: 100}) {
		t.Fatalf("Guest() = %+v, %v", got, ok)
	}
	for name, backup := range map[string]AttributedPBSBackup{
		"unsettled":   {PBSBackup: PBSBackup{BackupType: "vm", VMID: "100"}},
		"host backup": {GuestInstance: "home", PBSBackup: PBSBackup{BackupType: "host", VMID: "100"}},
		"non-numeric": {GuestInstance: "home", PBSBackup: PBSBackup{BackupType: "vm", VMID: "web"}},
		"zero vmid":   {GuestInstance: "home", PBSBackup: PBSBackup{BackupType: "vm", VMID: "0"}},
	} {
		if got, ok := backup.Guest(); ok {
			t.Errorf("%s: Guest() = %+v, want none", name, got)
		}
	}
}

func TestStateSnapshotPBSBackupGuestsLineUpWithItsRows(t *testing.T) {
	snapshot := StateSnapshot{
		VMs:        []VM{{VMID: 200, Instance: "home", Node: "pmx2", Name: "web"}},
		Containers: []Container{{VMID: 200, Instance: "other", Node: "pmx2", Name: "db"}},
		PBSBackups: []PBSBackup{
			pbsAttributionBackup("nobody", "999", PBSBackup{}),
			pbsAttributionBackup("web", "200", PBSBackup{}),
			{ID: "host", BackupType: "host", VMID: "200"},
			{ID: "db", BackupType: "ct", VMID: "200"},
		},
	}

	var rows []int
	var guests []PBSGuestRef
	for i, guest := range snapshot.PBSBackupGuests {
		rows = append(rows, i)
		guests = append(guests, guest)
	}
	wantGuests := []PBSGuestRef{
		{Instance: "home", BackupType: "vm", VMID: 200},
		{Instance: "other", BackupType: "ct", VMID: 200},
	}
	if !slices.Equal(rows, []int{1, 3}) || !slices.Equal(guests, wantGuests) {
		t.Fatalf("rows %v yielded guests %+v, want rows [1 3] with %+v", rows, guests, wantGuests)
	}
	for i, guest := range snapshot.PBSBackupGuests {
		if i != rows[0] || guest != guests[0] {
			t.Fatalf("early stop did not return the first settled guest: %d %+v", i, guest)
		}
		break
	}
}

func TestStorageBackupGuestKind(t *testing.T) {
	for kind, want := range map[string]string{"qemu": "vm", "VM": "vm", " lxc ": "ct", "ct": "ct", "": "", "iso": "unknown"} {
		if got := (StorageBackup{Type: kind}).GuestKind(); got != want {
			t.Errorf("GuestKind(%q) = %q, want %q", kind, got, want)
		}
	}
}
