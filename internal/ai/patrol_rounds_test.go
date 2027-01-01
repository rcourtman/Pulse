package ai

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	recoverymodel "github.com/rcourtman/pulse-go-rewrite/internal/recovery/model"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

type roundHarness struct {
	t         *testing.T
	patrol    *PatrolService
	resources []unifiedresources.Resource
	now       time.Time
}

func newRoundHarness(t *testing.T, resources ...unifiedresources.Resource) *roundHarness {
	t.Helper()
	h := &roundHarness{t: t, resources: resources, now: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)}
	h.patrol = NewPatrolService(nil, nil)
	h.patrol.SetUnifiedResourceProvider(&mockUnifiedResourceProvider{getAllFunc: func() []unifiedresources.Resource { return h.resources }})
	return h
}

func (h *roundHarness) round(after time.Duration) *PatrolRound {
	h.now = h.now.Add(after)
	h.patrol.makeRound(h.now)
	return h.patrol.LatestRound()
}

func (h *roundHarness) check(resourceID string, id PatrolRoundCheckID) PatrolRoundCheck {
	h.t.Helper()
	for _, looked := range h.patrol.LatestRound().Resources {
		for _, check := range looked.Checks {
			if looked.ResourceID == resourceID && check.ID == id {
				return check
			}
		}
	}
	h.t.Fatalf("%s was not checked for %s", resourceID, id)
	return PatrolRoundCheck{}
}

func roundContainer() unifiedresources.Resource {
	return unifiedresources.Resource{
		ID: "pihole", Name: "pihole", Type: unifiedresources.ResourceTypeSystemContainer, Status: unifiedresources.StatusOnline,
		Proxmox: &unifiedresources.ProxmoxData{
			SourceID:   "pve:104",
			LastBackup: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
			PackageUpdates: &unifiedresources.AgentPackageUpdateMeta{
				Supported: true, PendingCount: 2, OSName: "debian", OSVersion: "12",
				Packages: []unifiedresources.AgentPackageUpdate{{Name: "openssl", Security: true}, {Name: "curl"}},
			},
		},
	}
}

func TestPatrolRoundTellsDisksWithTheSameNameApart(t *testing.T) {
	storage := func(id, name, on string) unifiedresources.Resource {
		return unifiedresources.Resource{
			ID: id, Name: name, ParentName: on, Type: unifiedresources.ResourceTypeStorage, Status: unifiedresources.StatusOnline,
			Storage: &unifiedresources.StorageMeta{Type: "dir"},
		}
	}
	shared := storage("e", "local", "")
	shared.Proxmox = &unifiedresources.ProxmoxData{Instance: "home", NodeName: "shared"}
	h := newRoundHarness(t, storage("a", "local", "pve1"), storage("b", "local", "pve2"), storage("c", "tank", "pve1"), storage("d", "local", ""), shared)
	var names []string
	for _, looked := range h.round(0).Resources {
		names = append(names, looked.Name)
	}
	if got := strings.Join(names, ", "); got != "local, local on home, local on pve1, local on pve2, tank" {
		t.Errorf("names: %s", got)
	}

	disk := func(id, device string) unifiedresources.Resource {
		return unifiedresources.Resource{
			ID: id, Name: "MX500", ParentName: "pve1", Type: unifiedresources.ResourceTypePhysicalDisk, Status: unifiedresources.StatusOnline,
			PhysicalDisk: &unifiedresources.PhysicalDiskMeta{DevPath: device},
		}
	}
	looked := newRoundHarness(t, disk("a", "/dev/sda"), disk("b", "/dev/sdb")).round(0).Resources
	if looked[0].Name != "MX500 on pve1, sda" || looked[1].Name != "MX500 on pve1, sdb" {
		t.Errorf("two in one machine: %q, %q", looked[0].Name, looked[1].Name)
	}
}

func TestPatrolRoundTellsSystemsWithTheSameNameApart(t *testing.T) {
	h := newRoundHarness(t,
		unifiedresources.Resource{
			ID: "one", Name: "cache", Type: unifiedresources.ResourceTypeVM, Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{NodeDisplayName: "West", NodeName: "pve1", Instance: "lab"},
		},
		unifiedresources.Resource{
			ID: "two", Name: "cache", Type: unifiedresources.ResourceTypeVM, Status: unifiedresources.StatusOnline,
			VMware: &unifiedresources.VMwareData{RuntimeHostName: "esxi1", ConnectionName: "vcenter"},
		},
		unifiedresources.Resource{
			ID: "three", Name: "proxy", Type: unifiedresources.ResourceTypeSystemContainer, Status: unifiedresources.StatusOnline,
			ParentName: "East", Proxmox: &unifiedresources.ProxmoxData{Instance: "lab"},
		},
		unifiedresources.Resource{
			ID: "four", Name: "proxy", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline,
		},
	)
	want := map[string]string{"one": "cache on West", "two": "cache on esxi1", "three": "proxy on East", "four": "proxy"}
	got := h.round(0).Resources
	if len(got) != len(want) {
		t.Fatalf("got %d systems, want %d", len(got), len(want))
	}
	for _, r := range got {
		if r.Name != want[r.ResourceID] {
			t.Errorf("resource %s named %q, want %q", r.ResourceID, r.Name, want[r.ResourceID])
		}
	}
}

func TestPatrolRoundKeepsSecurityAgeWhileListsAreMissing(t *testing.T) {
	h := newRoundHarness(t, roundContainer())
	guest := h.resources[0].Proxmox
	known := guest.PackageUpdates
	h.round(0)
	h.round(8 * 24 * time.Hour)
	guest.PackageUpdates = &unifiedresources.AgentPackageUpdateMeta{Supported: true, StaleLists: true}
	h.round(time.Minute)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundUnknown {
		t.Fatalf("missing lists: %+v", check)
	}
	guest.PackageUpdates = known
	h.round(24 * time.Hour)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundAttention || !strings.Contains(check.Summary, "9 days") {
		t.Fatalf("lost the age of the same package: %+v", check)
	}
	if entry := h.patrol.Log()[0]; entry.Kind != PatrolLogProblem {
		t.Fatalf("reported a false recovery: %+v", entry)
	}
	guest.PackageUpdates = &unifiedresources.AgentPackageUpdateMeta{Supported: true}
	h.round(time.Hour)
	if entry := h.patrol.Log()[0]; entry.Kind != PatrolLogCleared {
		t.Fatalf("missed a real recovery: %+v", entry)
	}
	guest.PackageUpdates = known
	h.round(time.Hour)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundNote {
		t.Fatalf("reused an old age after recovery: %+v", check)
	}
}

func TestPatrolRoundCountsWhatAPTKeptBackSeparately(t *testing.T) {
	h := newRoundHarness(t, roundContainer())
	updates := h.resources[0].Proxmox.PackageUpdates
	updates.KeptBackCount = 2
	h.round(0)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundNote || check.Summary != "1 security update waiting. APT kept 2 updates back." {
		t.Errorf("security: %+v", check)
	}
	updates.Packages, updates.PendingCount = updates.Packages[1:], 1
	h.round(time.Hour)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundOK || check.Summary != "1 update waiting. APT kept 2 updates back." {
		t.Errorf("ordinary: %+v", check)
	}
	updates.Packages, updates.PendingCount, updates.KeptBackCount = nil, 0, 1
	h.round(time.Hour)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundOK || check.Summary != "APT kept 1 update back." {
		t.Errorf("only kept back: %+v", check)
	}
}

func TestPatrolRoundGivesSecurityUpdatesAWeek(t *testing.T) {
	h := newRoundHarness(t, roundContainer())
	h.round(0)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundNote || check.Summary != "1 security update waiting." {
		t.Fatalf("first seen: %+v", check)
	}
	// A newer update does not restart the clock of one that keeps waiting.
	updates := h.resources[0].Proxmox.PackageUpdates
	updates.Packages = append(updates.Packages, unifiedresources.AgentPackageUpdate{Name: "sudo", Security: true})
	round := h.round(8 * 24 * time.Hour)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundAttention || check.Summary != "2 security updates waiting, for 8 days now." {
		t.Fatalf("after a week: %+v", check)
	}
	if round.Total != 1 || round.Attention != 1 {
		t.Fatalf("round counts %d, %d", round.Total, round.Attention)
	}

	updates.Packages = updates.Packages[1:2]
	h.round(time.Hour)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundOK {
		t.Fatalf("installed: %+v", check)
	}
	updates.Packages = append(updates.Packages, unifiedresources.AgentPackageUpdate{Name: "openssl", Security: true})
	h.round(time.Hour)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundNote {
		t.Fatalf("a new update starts at once as overdue: %+v", check)
	}
}

func TestPatrolRoundsRememberAcrossARestart(t *testing.T) {
	dir := t.TempDir()
	open := func(h *roundHarness) {
		t.Helper()
		rounds, err := openPatrolRounds(dir, false)
		if err != nil {
			t.Fatal(err)
		}
		h.patrol.rounds = rounds
	}
	container := roundContainer()
	container.Proxmox.PackageUpdates.OSVersion = "10"
	h := newRoundHarness(t, container)
	open(h)
	h.round(0)
	if err := h.patrol.AcceptRoundCheck("pihole", PatrolRoundSupport, true); err != nil {
		t.Fatal(err)
	}
	if round := h.patrol.LatestRound(); round.Attention != 0 {
		t.Fatalf("still asks after it was accepted: %+v", round)
	}

	later := newRoundHarness(t, container)
	open(later)
	round := later.round(8 * 24 * time.Hour)
	if check := later.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundAttention {
		t.Fatalf("forgot when the update was first seen: %+v", check)
	}
	if check := later.check("pihole", PatrolRoundSupport); !check.Accepted || check.State != PatrolRoundAttention {
		t.Fatalf("forgot what was accepted: %+v", check)
	}
	if len(round.Resources[0].Attention()) != 1 {
		t.Fatalf("attention = %+v", round.Resources[0].Attention())
	}
	if err := later.patrol.AcceptRoundCheck("pihole", PatrolRoundSupport, false); err != nil || len(later.patrol.LatestRound().Resources[0].Attention()) != 2 {
		t.Fatalf("taking it back: %v", err)
	}
	if err := later.patrol.AcceptRoundCheck("pihole", PatrolRoundRunning, true); err != ErrPatrolRoundNotFound {
		t.Fatalf("accepted a check that is fine: %v", err)
	}
}

// Everyday checks came with an update. They must not start for somebody who had
// already turned Patrol off, and nobody else was asked.
func TestPatrolRoundsStartOffOnlyWherePatrolWasTurnedOff(t *testing.T) {
	for name, test := range map[string]struct {
		settings func(*config.AIConfig)
		on       bool
	}{
		"AI never set up":           {nil, true},
		"AI on":                     {func(s *config.AIConfig) { s.Enabled = true }, true},
		"AI on, Patrol turned off":  {func(s *config.AIConfig) { s.Enabled, s.PatrolEnabled = true, false }, false},
		"AI off, Patrol turned off": {func(s *config.AIConfig) { s.Enabled, s.PatrolEnabled = false, false }, true},
	} {
		t.Run(name, func(t *testing.T) {
			persistence := config.NewConfigPersistence(t.TempDir())
			save := func(change func(*config.AIConfig)) {
				t.Helper()
				settings := config.NewDefaultAIConfig()
				change(settings)
				if err := persistence.SaveAIConfig(*settings); err != nil {
					t.Fatal(err)
				}
			}
			if test.settings != nil {
				save(test.settings)
			}
			h := newRoundHarness(t, roundContainer())
			h.patrol.rounds = NewService(persistence, nil).patrolRounds
			if h.patrol.RoundsOn() != test.on {
				t.Fatalf("rounds on = %v", h.patrol.RoundsOn())
			}
			if test.on {
				return
			}
			h.patrol.MakeRoundNow(h.now)
			if h.patrol.LatestRound() != nil {
				t.Fatal("made a round while the checks are off")
			}

			// The choice stands until somebody changes the checks themselves.
			save(func(s *config.AIConfig) { s.Enabled = true })
			h.patrol.rounds = NewService(persistence, nil).patrolRounds
			if h.patrol.RoundsOn() {
				t.Fatal("a restart turned the checks on")
			}
			if err := h.patrol.SetRoundsOn(true); err != nil {
				t.Fatal(err)
			}
			save(test.settings)
			h.patrol.rounds = NewService(persistence, nil).patrolRounds
			if !h.patrol.RoundsOn() {
				t.Fatal("a restart turned the checks off again")
			}
		})
	}
}

func TestPatrolRoundClosesAnOverdueRestart(t *testing.T) {
	h := newRoundHarness(t, roundContainer())
	updates := &unifiedresources.AgentPackageUpdateMeta{Supported: true, RebootRequired: true}
	h.resources[0].Proxmox.PackageUpdates = updates
	h.round(0)
	h.round(8 * 24 * time.Hour)
	if err := h.patrol.AcceptRoundCheck("pihole", PatrolRoundRestart, true); err != nil {
		t.Fatal(err)
	}
	updates.RebootRequired = false
	updates.Error = agentshost.APTInspectionFailed
	h.round(time.Minute)
	if entry := h.patrol.Log()[0]; entry.Kind != PatrolLogProblem || entry.Check != PatrolRoundRestart {
		t.Fatalf("a missing report cleared the restart: %+v", entry)
	}
	updates.Error = ""
	h.round(time.Minute)
	if entry := h.patrol.Log()[0]; entry.Kind != PatrolLogCleared || entry.Check != PatrolRoundRestart ||
		!strings.Contains(entry.Summary, "no longer") {
		t.Fatalf("restart not cleared: %+v", entry)
	}
	for _, check := range h.round(time.Minute).Resources[0].Checks {
		if check.ID == PatrolRoundRestart {
			t.Fatal("still reporting a restart on a healthy machine")
		}
	}
	updates.RebootRequired = true
	h.round(time.Hour)
	round := h.round(8 * 24 * time.Hour)
	if check := h.check("pihole", PatrolRoundRestart); check.Accepted || round.Attention != 1 {
		t.Fatalf("the earlier acceptance hid another restart: %+v", check)
	}
}

func TestPatrolRoundAcceptedProblemSpeaksUpWhenItReturns(t *testing.T) {
	app := unifiedresources.Resource{
		ID: "app", Name: "app", Type: unifiedresources.ResourceTypeAppContainer, Status: unifiedresources.StatusOnline,
		Docker: &unifiedresources.DockerData{ContainerState: "running", Health: "unhealthy"},
	}
	h := newRoundHarness(t, app)
	h.round(0)
	if err := h.patrol.AcceptRoundCheck("app", PatrolRoundRunning, true); err != nil {
		t.Fatal(err)
	}
	if round := h.round(time.Hour); round.Attention != 0 {
		t.Fatal("asked again while nothing changed")
	}
	h.resources[0].Docker.Health = "healthy"
	h.round(time.Hour)
	h.resources[0].Docker.Health = "unhealthy"
	if round := h.round(time.Hour); round.Attention != 1 {
		t.Fatal("stayed quiet about a problem that came back")
	}
}

func TestPatrolLogFollowsProblems(t *testing.T) {
	app := roundDocker("running", 0)
	app.ID, app.Name, app.Status = "app", "app", unifiedresources.StatusOnline
	broken := app
	broken.ID, broken.Name = "old", "old"
	broken.Docker = &unifiedresources.DockerData{ContainerState: "restarting"}
	h := newRoundHarness(t, app, broken)
	h.round(0)
	h.resources[0].Docker.Health = "unhealthy"
	h.round(time.Hour)
	h.round(time.Hour)
	h.resources[0].Status = unifiedresources.StatusUnknown
	h.resources[0].Docker.Health = ""
	h.round(time.Hour)
	h.resources[0].Status = unifiedresources.StatusOnline
	h.round(time.Hour)
	h.patrol.logUpdate("app", "", PatrolUpdateRun{At: h.now, State: PatrolUpdateInstalled, Summary: "Installed 3 updates."})
	h.patrol.logUpdate("app", "", PatrolUpdateRun{At: h.now, State: PatrolUpdateChecked})

	var got []string
	for _, entry := range h.patrol.Log() {
		got = append(got, string(entry.Kind)+" "+entry.Name)
	}
	if want := "updated app, cleared app, problem app, started "; strings.Join(got, ", ") != want {
		t.Fatalf("log = %q, want %q", strings.Join(got, ", "), want)
	}
}

func TestPatrolRoundCountsAGuestAndItsAgentOnce(t *testing.T) {
	vm := unifiedresources.Resource{
		ID: "vm", Name: "web", Type: unifiedresources.ResourceTypeVM, Status: unifiedresources.StatusOnline,
		ParentName: "pve", Proxmox: &unifiedresources.ProxmoxData{SourceID: "pve:200"},
	}
	agent := unifiedresources.Resource{
		ID: "agent", Name: "web", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline,
		Agent: &unifiedresources.AgentData{
			LinkedVMID: "pve:200", OSName: "Ubuntu", OSVersion: "20.04",
			Disks:          []unifiedresources.DiskInfo{{Mountpoint: "/", Total: 100, Used: 95}},
			PackageUpdates: &unifiedresources.AgentPackageUpdateMeta{Supported: true},
		},
	}
	h := newRoundHarness(t, vm, agent)
	if round := h.round(0); round.Total != 1 || round.Attention != 1 {
		t.Fatalf("round counts %d, %d", round.Total, round.Attention)
	}
	for _, resource := range h.patrol.LatestRound().Resources {
		if resource.Name != "web" {
			t.Errorf("the agent inside a guest should not qualify its name: %q", resource.Name)
		}
	}
	// What the agent inside sees is true of the VM.
	if check := h.check("vm", PatrolRoundDisk); check.State != PatrolRoundAttention {
		t.Fatalf("disk: %+v", check)
	}
	if check := h.check("vm", PatrolRoundSupport); check.State != PatrolRoundAttention || !strings.Contains(check.Summary, "Ubuntu 20.04") {
		t.Fatalf("support: %+v", check)
	}
	if check := h.check("vm", PatrolRoundSecurity); check.State != PatrolRoundOK {
		t.Fatalf("security: %+v", check)
	}
}

func TestPatrolRoundRunning(t *testing.T) {
	offline := unifiedresources.StatusOffline
	tests := []struct {
		name     string
		resource unifiedresources.Resource
		settling bool
		want     PatrolRoundState
	}{
		{"machine gone quiet", unifiedresources.Resource{Type: unifiedresources.ResourceTypeAgent, Status: offline}, false, PatrolRoundAttention},
		{"just started", unifiedresources.Resource{Type: unifiedresources.ResourceTypeAgent, Status: offline}, true, PatrolRoundUnknown},
		{"guest stopped", unifiedresources.Resource{Type: unifiedresources.ResourceTypeVM, Status: offline}, false, PatrolRoundNote},
		{"container stopped by hand", roundDocker("exited", 137), false, PatrolRoundNote},
		{"container finished", roundDocker("exited", 0), false, PatrolRoundNote},
		{"container failed", roundDocker("exited", 1), false, PatrolRoundAttention},
		{"container restarting", roundDocker("restarting", 0), false, PatrolRoundAttention},
	}
	for _, test := range tests {
		if state, summary := patrolRoundRunning(test.resource, test.settling); state != test.want {
			t.Errorf("%s: %s, %s", test.name, state, summary)
		}
	}
}

func roundDocker(state string, exit int) unifiedresources.Resource {
	return unifiedresources.Resource{
		Type: unifiedresources.ResourceTypeAppContainer, Status: unifiedresources.StatusOffline,
		Docker: &unifiedresources.DockerData{ContainerState: state, ExitCode: exit},
	}
}

func TestPatrolRoundNeedsTheLocalDigestToCallAnImageCurrent(t *testing.T) {
	container := roundDocker("running", 0)
	container.ID, container.Name, container.Status = "web", "web", unifiedresources.StatusOnline
	h := newRoundHarness(t, container)
	for _, check := range h.round(0).Resources[0].Checks {
		if check.ID == PatrolRoundImage {
			t.Fatalf("image check without a report: %+v", check)
		}
	}

	for _, test := range []struct {
		name   string
		report unifiedresources.DockerUpdateStatusMeta
		want   PatrolRoundState
	}{
		{"no digest", unifiedresources.DockerUpdateStatusMeta{}, PatrolRoundUnknown},
		{"blank digest", unifiedresources.DockerUpdateStatusMeta{CurrentDigest: " \t "}, PatrolRoundUnknown},
		{"only registry digest", unifiedresources.DockerUpdateStatusMeta{LatestDigest: "sha256:new"}, PatrolRoundUnknown},
		{"current", unifiedresources.DockerUpdateStatusMeta{CurrentDigest: "sha256:local"}, PatrolRoundOK},
		{"update without local digest", unifiedresources.DockerUpdateStatusMeta{UpdateAvailable: true}, PatrolRoundNote},
		{"failed comparison", unifiedresources.DockerUpdateStatusMeta{CurrentDigest: "sha256:local", Error: "timeout"}, PatrolRoundUnknown},
		{"error overrides update", unifiedresources.DockerUpdateStatusMeta{UpdateAvailable: true, Error: "timeout"}, PatrolRoundUnknown},
	} {
		test.report.LastChecked = h.now.Add(time.Minute)
		container.Docker.UpdateStatus = &test.report
		round := h.round(time.Minute)
		if check := h.check("web", PatrolRoundImage); check.State != test.want {
			t.Errorf("%s: %+v, want %s", test.name, check, test.want)
		}
		if round.Resources[0].State() != PatrolRoundOK || round.Attention != 0 {
			t.Errorf("%s changed the running container's state: %+v", test.name, round.Resources[0])
		}
	}
}

func TestPatrolOSRelease(t *testing.T) {
	tests := []struct{ name, version, want string }{
		{"debian", "11", "Debian 11 2026-08-31"},
		{"Debian GNU/Linux", "12 (bookworm)", "Debian 12 2028-06-30"},
		{"Debian GNU/Linux 12 (bookworm)", "", "Debian 12 2028-06-30"},
		{"Ubuntu", "22.04.5 LTS (Jammy Jellyfish)", "Ubuntu 22.04 2027-06-01"},
		{"Alpine Linux", "3.20.3", "Alpine 3.20 2026-04-01"},
		{"CentOS Stream", "9", "CentOS Stream 9 2027-05-31"},
		{"Proxmox VE", patrolPVEVersion("pve-manager/8.4.1/2a5fa54a8503f96d"), "Proxmox VE 8 2026-08-31"},
		// Not known for certain, so nothing is said.
		{"Proxmox VE", "9.2.21", ""},
		{"Proxmox Backup Server", "3.4", ""},
		{"Microsoft Windows 10 Pro", "10", ""},
		{"debian", "", ""},
		{"Raspbian GNU/Linux", "10", ""},
	}
	for _, test := range tests {
		label, end, known := patrolOSRelease(test.name, test.version)
		got := ""
		if known {
			got = label + " " + end.Format(time.DateOnly)
		}
		if got != test.want {
			t.Errorf("%s %s: got %q, want %q", test.name, test.version, got, test.want)
		}
	}
}

func TestPatrolRoundSaysWhatAnEmptyPackageListProves(t *testing.T) {
	h := newRoundHarness(t, roundContainer())
	updates := h.resources[0].Proxmox.PackageUpdates
	updates.PendingCount, updates.Packages = 0, nil
	updates.APTMetadataIssue = agentshost.APTRefreshUnknown
	h.round(0)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundOK || !strings.Contains(check.Summary, "local package lists") || !strings.Contains(check.Summary, "can't tell") {
		t.Errorf("local result only: %+v", check)
	}
	updates.APTRefreshMarkerAt, updates.APTMetadataIssue = h.now, ""
	h.round(time.Minute)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundOK || check.Summary != "No updates waiting." {
		t.Errorf("after a confirmed refresh: %+v", check)
	}
	updates.NeedsRepair = true
	h.round(time.Minute)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundUnknown || !strings.Contains(check.Summary, "unfinished") {
		t.Errorf("incomplete install: %+v", check)
	}
	updates.KeptBackCount = 1
	h.round(time.Minute)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundUnknown || !strings.Contains(check.Summary, "unfinished") {
		t.Errorf("incomplete install with a held package: %+v", check)
	}
}

func TestPatrolRoundDoesNotVouchForWhatNobodyChecked(t *testing.T) {
	container := roundContainer()
	updates := container.Proxmox.PackageUpdates
	updates.PendingCount, updates.Packages, updates.StaleLists = 0, nil, true
	h := newRoundHarness(t, container)
	h.round(0)
	if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundUnknown || !strings.Contains(check.Summary, "package lists") {
		t.Fatalf("old lists: %+v", check)
	}
	for reported, says := range map[string]string{
		agentshost.APTInspectionTimedOut:     "took too long",
		agentshost.APTInspectionNeedsService: "pulse-agent systemd service",
		agentshost.APTInspectionFailed:       "package manager reports a problem",
	} {
		updates.Error = reported
		h.round(time.Minute)
		if check := h.check("pihole", PatrolRoundSecurity); check.State != PatrolRoundUnknown || !strings.Contains(check.Summary, says) {
			t.Fatalf("%s: %+v", reported, check)
		}
	}
}

func TestPatrolRoundDistinguishesMissingPackageReports(t *testing.T) {
	var rounds patrolRounds
	for _, tc := range []struct {
		resource unifiedresources.Resource
		want     string
	}{
		{unifiedresources.Resource{Type: unifiedresources.ResourceTypeVM}, "guest needs its own Pulse agent"},
		{unifiedresources.Resource{Type: unifiedresources.ResourceTypeSystemContainer}, "Proxmox host needs commands"},
		{unifiedresources.Resource{Type: unifiedresources.ResourceTypeAgent}, "machine needs a Pulse agent"},
		{unifiedresources.Resource{Agent: &unifiedresources.AgentData{}}, "No update report"},
		{unifiedresources.Resource{Agent: &unifiedresources.AgentData{APTCheckState: "disabled"}}, "Settings > Infrastructure > Package update checks (APT)"},
	} {
		state, summary := rounds.securityUpdates(tc.resource, nil, time.Time{})
		if state != PatrolRoundUnknown || !strings.Contains(summary, tc.want) {
			t.Errorf("want an unchecked result with %q, got %s %q", tc.want, state, summary)
		}
	}
}

func TestPatrolRoundSaysWhyAMachineCannotBeChecked(t *testing.T) {
	h := newRoundHarness(t, unifiedresources.Resource{
		ID: "pve", Name: "pve", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline,
		Agent: &unifiedresources.AgentData{PackageUpdates: &unifiedresources.AgentPackageUpdateMeta{
			Supported: true, Manager: "apt", Error: agentshost.APTInspectionFailed,
		}},
	})
	h.round(0)
	if check := h.check("pve", PatrolRoundSecurity); check.State != PatrolRoundUnknown || !strings.Contains(check.Summary, "The last check failed") {
		t.Fatalf("a failed check on the machine itself: %+v", check)
	}
}

// A Proxmox node and the agent on it can be two resources. They are one
// machine, and what one of them lacks must not be reported as missing.
func TestPatrolRoundLooksAtANodeAndItsAgentOnce(t *testing.T) {
	h := newRoundHarness(t,
		unifiedresources.Resource{
			ID: "agent-node", Name: "pvelab", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline,
			Sources:  []unifiedresources.DataSource{unifiedresources.SourceProxmox},
			Identity: unifiedresources.ResourceIdentity{Hostnames: []string{"pvelab"}},
			Proxmox:  &unifiedresources.ProxmoxData{SourceID: "lab-pvelab", NodeName: "pvelab", Instance: "lab"},
		},
		unifiedresources.Resource{
			ID: "agent-inside", Name: "pvelab", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline,
			Sources:  []unifiedresources.DataSource{unifiedresources.SourceAgent},
			Identity: unifiedresources.ResourceIdentity{MachineID: "machine-1", Hostnames: []string{"pvelab"}},
			Agent: &unifiedresources.AgentData{AgentID: "agent-1", Hostname: "pvelab", PackageUpdates: &unifiedresources.AgentPackageUpdateMeta{
				Supported: true, OSName: "debian", OSVersion: "13",
			}},
		},
	)
	round := h.round(0)
	if len(round.Resources) != 1 {
		t.Fatalf("looked at %+v", round.Resources)
	}
	if check := h.check(round.Resources[0].ResourceID, PatrolRoundSecurity); check.State != PatrolRoundOK {
		t.Fatalf("updates = %+v", check)
	}
}

func TestPatrolRoundNamesFailedDisksAndPools(t *testing.T) {
	disk := func(id, health string) unifiedresources.Resource {
		return unifiedresources.Resource{
			ID: id, Name: id, Type: unifiedresources.ResourceTypePhysicalDisk, Status: unifiedresources.StatusWarning,
			PhysicalDisk: &unifiedresources.PhysicalDiskMeta{
				Health: health,
				Risk: unifiedresources.PhysicalDiskRiskFromAssessment(
					storagehealth.AssessPhysicalDisk(models.PhysicalDisk{Model: "WD Red", Type: "sata", Health: health, Wearout: -1})),
			},
		}
	}
	storage := func(id string, assessment storagehealth.Assessment) unifiedresources.Resource {
		return unifiedresources.Resource{
			ID: id, Name: id, Type: unifiedresources.ResourceTypeStorage, Status: unifiedresources.StatusWarning,
			Storage: &unifiedresources.StorageMeta{Risk: unifiedresources.StorageRiskFromAssessment(assessment)},
		}
	}
	h := newRoundHarness(t,
		disk("failed-disk", "FAILED"),
		disk("good-disk", "PASSED"),
		storage("faulted-pool", storagehealth.AssessZFSPool(models.ZFSPool{
			Name: "tank", State: "DEGRADED", Devices: []models.ZFSDevice{{Name: "sdb2", State: "FAULTED"}},
		})),
		storage("full-datastore", storagehealth.AssessPBSDatastore(models.PBSDatastore{Name: "vault", Status: "available", Usage: 97})),
		storage("syncing-array", storagehealth.Assessment{Level: storagehealth.RiskWarning, Reasons: []storagehealth.Reason{
			{Code: "unraid_sync_active", Severity: storagehealth.RiskWarning, Summary: "Unraid parity check is running"},
		}}),
	)
	h.round(0)
	for id, want := range map[string]struct {
		state PatrolRoundState
		says  string
	}{
		"failed-disk":    {PatrolRoundAttention, "FAILED"},
		"good-disk":      {PatrolRoundOK, "No sign of trouble."},
		"faulted-pool":   {PatrolRoundAttention, "sdb2 is FAULTED"},
		"full-datastore": {PatrolRoundOK, "No sign of trouble."},
		"syncing-array":  {PatrolRoundNote, "parity check is running"},
	} {
		if got := h.check(id, PatrolRoundHealth); got.State != want.state || !strings.Contains(got.Summary, want.says) {
			t.Errorf("%s: got %s %q, want %s mentioning %q", id, got.State, got.Summary, want.state, want.says)
		}
	}
}

// A Linux software array has no storage of its own, so its machine speaks for it.
func TestPatrolRoundNamesADegradedSoftwareArray(t *testing.T) {
	arrays := map[string]models.HostRAIDArray{
		"degraded":   {Device: "/dev/md0", Level: "raid1", State: "clean, degraded", RequiredDevices: 2, TotalDevices: 1, ActiveDevices: 1, WorkingDevices: 1},
		"rebuilding": {Device: "/dev/md0", Level: "raid1", State: "clean, degraded, recovering", RequiredDevices: 2, TotalDevices: 2, ActiveDevices: 1, WorkingDevices: 2, SpareDevices: 1, RebuildPercent: 40, Operation: "recovery"},
		"checking":   {Device: "/dev/md0", Level: "raid1", State: "clean, checking", RequiredDevices: 2, TotalDevices: 2, ActiveDevices: 2, WorkingDevices: 2, RebuildPercent: 40, Operation: "check"},
	}
	var hosts []models.Host
	for name, array := range arrays {
		hosts = append(hosts, models.Host{ID: name, Hostname: name, MachineID: "machine-" + name, Status: "online", LastSeen: time.Now(), RAID: []models.HostRAIDArray{array}})
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{Hosts: hosts})
	h := newRoundHarness(t, registry.List()...)
	h.round(0)
	for name, want := range map[string]PatrolRoundState{"degraded": PatrolRoundAttention, "rebuilding": PatrolRoundAttention, "checking": PatrolRoundOK} {
		_, id, found := registry.GetByReference(name)
		if !found {
			t.Fatalf("%s is not in the inventory", name)
		}
		if got := h.check(id, PatrolRoundHealth); got.State != want {
			t.Errorf("%s: got %+v, want %s", name, got, want)
		}
	}
}

func TestPatrolRoundSeesANodeKubernetesCallsNotReady(t *testing.T) {
	now := time.Now()
	host := func(name string) models.Host {
		return models.Host{ID: name, Hostname: name, MachineID: name, Status: "online", LastSeen: now, IntervalSeconds: 30}
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{
		Hosts: []models.Host{host("down"), host("cordoned")},
		KubernetesClusters: []models.KubernetesCluster{{
			ID: "c1", Name: "prod", Status: "online", LastSeen: now, IntervalSeconds: 30,
			Nodes: []models.KubernetesNode{
				{UID: "n1", Name: "down", MachineID: "down"},
				{UID: "n2", Name: "cordoned", MachineID: "cordoned", Ready: true, Unschedulable: true},
			},
		}},
	})
	h := newRoundHarness(t, registry.List()...)
	states := map[string]PatrolRoundState{}
	for _, looked := range h.round(0).Resources {
		if looked.Type == unifiedresources.ResourceTypeAgent {
			states[looked.Name] = h.check(looked.ResourceID, PatrolRoundRunning).State
		}
	}
	if states["down"] != PatrolRoundAttention || states["cordoned"] != PatrolRoundOK || len(states) != 2 {
		t.Errorf("states: %+v", states)
	}
}

func TestPatrolRoundDiskCountsReservedSpaceAsUsed(t *testing.T) {
	h := newRoundHarness(t, unifiedresources.Resource{
		ID: "nas", Name: "nas", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline,
		// df says 94% here, because ext4 keeps 5% back for root.
		Agent: &unifiedresources.AgentData{Disks: []unifiedresources.DiskInfo{{Mountpoint: "/", Total: 1000, Used: 893, Free: 57, Usage: 94}}},
	})
	h.round(0)
	if check := h.check("nas", PatrolRoundDisk); check.State != PatrolRoundAttention || check.Summary != "The disk on / is 94% full." {
		t.Fatalf("disk: %+v", check)
	}
}

func TestPatrolRoundNamesOnlyTheDiskThatIsFull(t *testing.T) {
	agent := &unifiedresources.AgentData{Disks: []unifiedresources.DiskInfo{
		{Mountpoint: "/mnt/data", Total: 100, Used: 42},
		{Device: "/dev/vdb", Total: 100, Used: 96},
	}}
	h := newRoundHarness(t, unifiedresources.Resource{
		ID: "nas", Name: "nas", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline, Agent: agent,
	})
	h.round(0)
	if check := h.check("nas", PatrolRoundDisk); check.Summary != "The disk on /dev/vdb is 96% full." {
		t.Fatalf("wrong disk: %+v", check)
	}
	agent.Disks[1].Device = ""
	h.round(time.Minute)
	if check := h.check("nas", PatrolRoundDisk); check.Summary != "The disk is 96% full." {
		t.Fatalf("borrowed another disk's name: %+v", check)
	}
}

func TestPatrolLogDoesNotCallAStoppedContainerFineAgain(t *testing.T) {
	container := unifiedresources.Resource{
		ID: "web", Name: "web", Type: unifiedresources.ResourceTypeAppContainer, Status: unifiedresources.StatusOnline,
		Docker: &unifiedresources.DockerData{ContainerState: "running"},
	}
	h := newRoundHarness(t, container)
	h.round(0)
	last := func() PatrolLogEntry {
		t.Helper()
		if len(h.patrol.rounds.log) == 0 {
			t.Fatal("nothing was logged")
		}
		return h.patrol.rounds.log[len(h.patrol.rounds.log)-1]
	}

	h.resources[0].Docker.Health = "unhealthy"
	h.round(5 * time.Minute)
	if last().Kind != PatrolLogProblem {
		t.Fatalf("unhealthy: %+v", last())
	}
	h.resources[0].Docker.ContainerState, h.resources[0].Docker.Health = "exited", ""
	h.resources[0].Status = unifiedresources.StatusOffline
	h.round(5 * time.Minute)
	if got := last(); got.Kind != PatrolLogChanged || got.Summary != "Not running." {
		t.Fatalf("stopped: %+v", got)
	}
}

// A container in a crash loop is running in most of Docker's reports.
func TestPatrolRoundFollowsACrashLoopBetweenRestarts(t *testing.T) {
	container := unifiedresources.Resource{
		ID: "web", Name: "web", Type: unifiedresources.ResourceTypeAppContainer, Status: unifiedresources.StatusOnline,
		Docker: &unifiedresources.DockerData{ContainerState: "running"},
	}
	h := newRoundHarness(t, container)
	report := func(state string, restarts int, up time.Duration) PatrolRoundCheck {
		started := h.now.Add(-up)
		h.resources[0].Status = unifiedresources.StatusOnline
		if state == "restarting" {
			h.resources[0].Status = unifiedresources.StatusWarning
		}
		h.resources[0].Docker = &unifiedresources.DockerData{ContainerState: state, RestartCount: restarts, StartedAt: &started, UptimeSeconds: int64(up.Seconds())}
		h.round(5 * time.Minute)
		return h.check("web", PatrolRoundRunning)
	}
	logged := func() (kinds []PatrolLogKind) {
		for _, entry := range h.patrol.rounds.log {
			if entry.Kind != PatrolLogStarted {
				kinds = append(kinds, entry.Kind)
			}
		}
		return kinds
	}

	if check := report("running", 7, 30*24*time.Hour); check.State != PatrolRoundOK {
		t.Fatalf("restarts long ago: %+v", check)
	}
	if check := report("running", 8, 20*time.Second); check.State != PatrolRoundOK {
		t.Fatalf("one restart: %+v", check)
	}
	if check := report("running", 20, 20*time.Second); check.State != PatrolRoundAttention || check.Summary != "It keeps restarting." {
		t.Fatalf("restarting again and again: %+v", check)
	}
	if err := h.patrol.AcceptRoundCheck("web", PatrolRoundRunning, true); err != nil {
		t.Fatal(err)
	}
	report("restarting", 25, 0)
	if check := report("running", 25, 10*time.Second); check.State == PatrolRoundOK {
		t.Fatalf("called fine between two restarts: %+v", check)
	}
	if check := report("restarting", 30, 0); !check.Accepted {
		t.Fatalf("forgot that somebody is fine with it: %+v", check)
	}
	if got := logged(); len(got) != 1 || got[0] != PatrolLogProblem {
		t.Fatalf("one crash loop was logged as %v", got)
	}
	if check := report("running", 30, 6*time.Minute); check.State != PatrolRoundOK {
		t.Fatalf("stays up: %+v", check)
	}
	if got := logged(); len(got) != 2 || got[1] != PatrolLogCleared {
		t.Fatalf("after it stayed up: %v", got)
	}
}

func TestPatrolRoundNoticesAFailedBackup(t *testing.T) {
	h := newRoundHarness(t, roundContainer())
	postures, complete := map[string]recoverymodel.ProtectionPosture{}, true
	h.patrol.SetBackupPostures(func(_ context.Context, ids []string) (map[string]recoverymodel.ProtectionPosture, bool) {
		if len(ids) != 1 || ids[0] != "pihole" {
			t.Errorf("asked about %v", ids)
		}
		return postures, complete
	})
	look := func() PatrolRoundCheck {
		h.round(patrolRoundInterval)
		return h.check("pihole", PatrolRoundBackup)
	}
	if check := look(); check.State != PatrolRoundOK {
		t.Fatalf("nothing known against it: %+v", check)
	}
	postures["pihole"] = recoverymodel.ProtectionPosture{State: recoverymodel.ProtectionStateAttention, Reason: recoverymodel.ProtectionReasonSourceFailed}
	if check := look(); check.State != PatrolRoundAttention || !check.Failed || check.Summary != "Its last backup failed. The last good one is 24 hours old." {
		t.Fatalf("a failed backup: %+v", check)
	}
	// Not being able to look doesn't mean that it is over.
	postures, complete = nil, false
	if check := look(); check.State != PatrolRoundUnknown {
		t.Fatalf("without the history: %+v", check)
	}
	postures, complete = map[string]recoverymodel.ProtectionPosture{"pihole": {State: recoverymodel.ProtectionStateExcluded, Reason: recoverymodel.ProtectionReasonExcluded}}, true
	if check := look(); check.State != PatrolRoundOK || check.Summary != "You left it out of the backup checks." {
		t.Fatalf("a guest that needs no backup: %+v", check)
	}
	if entries := h.patrol.Log(); len(entries) != 3 {
		t.Fatalf("log: %+v", entries)
	}
	// A guest's own backup age limit replaces the 30 days, either way.
	last24h := h.resources[0].Proxmox.LastBackup
	postures = map[string]recoverymodel.ProtectionPosture{"pihole": {FreshnessWindowSeconds: 12 * 3600}}
	if check := look(); check.State != PatrolRoundAttention {
		t.Fatalf("past its own limit: %+v", check)
	}
	h.resources[0].Proxmox.LastBackup = last24h.Add(-32 * 24 * time.Hour)
	postures = map[string]recoverymodel.ProtectionPosture{"pihole": {FreshnessWindowSeconds: 40 * 24 * 3600}}
	if check := look(); check.State != PatrolRoundOK {
		t.Fatalf("a monthly guest within its own limit: %+v", check)
	}
	h.resources[0].Proxmox.LastBackup = time.Time{}
	postures = map[string]recoverymodel.ProtectionPosture{"pihole": {Reason: recoverymodel.ProtectionReasonSourceFailed}}
	if check := look(); check.Summary != "Its last backup failed, and Pulse can't see an earlier good one." {
		t.Fatalf("none ever worked: %+v", check)
	}
}

func TestPatrolRoundForgetsAFailedBackupOnceOneWorks(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	ago := func(age time.Duration) *time.Time { at := now.Add(-age); return &at }
	const day = 24 * time.Hour
	failure := recoverymodel.ProtectionPosture{Reason: recoverymodel.ProtectionReasonSourceFailed, LatestBackupFailed: true, LatestFailureAt: ago(5 * time.Hour)}
	hidden := failure
	hidden.Reason = recoverymodel.ProtectionReasonHistoryPartial
	for name, test := range map[string]struct {
		good    time.Time
		posture recoverymodel.ProtectionPosture
		state   PatrolRoundState
		failed  bool
	}{
		"the last one failed":                   {*ago(2 * day), failure, PatrolRoundAttention, true},
		"it failed behind a partial history":    {*ago(2 * day), hidden, PatrolRoundAttention, true},
		"the same job worked since":             {*ago(time.Hour), recoverymodel.ProtectionPosture{Reason: recoverymodel.ProtectionReasonRecent}, PatrolRoundOK, false},
		"another job worked since":              {*ago(time.Hour), failure, PatrolRoundNote, false},
		"only old":                              {*ago(40 * day), recoverymodel.ProtectionPosture{Reason: recoverymodel.ProtectionReasonStale}, PatrolRoundAttention, false},
		"none that Pulse can see":               {time.Time{}, recoverymodel.ProtectionPosture{}, PatrolRoundNote, false},
		"left out of the checks, though failed": {*ago(2 * day), recoverymodel.ProtectionPosture{State: recoverymodel.ProtectionStateExcluded, LatestBackupFailed: true}, PatrolRoundOK, false},
		"latest failed verification":            {*ago(time.Hour), recoverymodel.ProtectionPosture{LastDamagedAt: ago(time.Hour), LastSuccessfulPointAt: ago(2 * day)}, PatrolRoundAttention, true},
		"damaged after earlier failure":         {*ago(time.Hour), recoverymodel.ProtectionPosture{LatestBackupFailed: true, LatestFailureAt: ago(5 * time.Hour), LastDamagedAt: ago(time.Hour), LastSuccessfulPointAt: ago(2 * day)}, PatrolRoundAttention, true},
		"outright failure after damaged":        {*ago(4 * time.Hour), recoverymodel.ProtectionPosture{LatestBackupFailed: true, LatestFailureAt: ago(time.Hour), LastDamagedAt: ago(4 * time.Hour), LastSuccessfulPointAt: ago(2 * day)}, PatrolRoundAttention, true},
		"good backup after damaged":             {*ago(time.Hour), recoverymodel.ProtectionPosture{LastDamagedAt: ago(4 * time.Hour), LastSuccessfulPointAt: ago(time.Hour)}, PatrolRoundOK, false},
	} {
		if check := patrolRoundBackup(test.good, test.posture, now); check.State != test.state || check.Failed != test.failed {
			t.Errorf("%s: %+v", name, check)
		}
	}
	if check := patrolRoundBackup(*ago(4 * time.Hour), recoverymodel.ProtectionPosture{
		LatestBackupFailed:    true,
		LatestFailureAt:       ago(time.Hour),
		LastDamagedAt:         ago(4 * time.Hour),
		LastSuccessfulPointAt: ago(2 * day),
	}, now); strings.Contains(check.Summary, "failed verification") || !strings.Contains(check.Summary, "last backup failed") {
		t.Fatalf("newer outright failure should take precedence over older verification failure: %+v", check)
	}
}

func TestPatrolRoundAcceptingAnOldBackupDoesNotCoverAFailure(t *testing.T) {
	const day = 24 * time.Hour
	h := newRoundHarness(t, roundContainer())
	postures, complete := map[string]recoverymodel.ProtectionPosture{}, true
	h.patrol.SetBackupPostures(func(context.Context, []string) (map[string]recoverymodel.ProtectionPosture, bool) {
		return postures, complete
	})
	fail := func() {
		at := h.now
		postures = map[string]recoverymodel.ProtectionPosture{"pihole": {Reason: recoverymodel.ProtectionReasonSourceFailed, LatestBackupFailed: true, LatestFailureAt: &at}}
	}
	fine := func(accepted bool) {
		t.Helper()
		if err := h.patrol.AcceptRoundCheck("pihole", PatrolRoundBackup, accepted); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(when string, state PatrolRoundState, failed, accepted bool) {
		t.Helper()
		h.round(patrolRoundInterval)
		if check := h.check("pihole", PatrolRoundBackup); check.State != state || check.Failed != failed || check.Accepted != accepted {
			t.Fatalf("%s: %+v", when, check)
		}
	}

	h.resources[0].Proxmox.LastBackup = h.now.Add(-40 * day)
	expect("old", PatrolRoundAttention, false, false)
	fine(true)
	expect("old, and that is fine", PatrolRoundAttention, false, true)
	fail()
	expect("then one fails", PatrolRoundAttention, true, false)
	fine(true)
	expect("the failure is fine too", PatrolRoundAttention, true, true)
	old := h.resources[0].Proxmox.LastBackup
	damaged := h.now
	h.resources[0].Proxmox.LastBackup = damaged
	postures["pihole"] = recoverymodel.ProtectionPosture{LastDamagedAt: &damaged, LastSuccessfulPointAt: &old}
	expect("a damaged copy does not end acceptance", PatrolRoundAttention, true, true)
	if check := h.check("pihole", PatrolRoundBackup); !strings.Contains(check.Summary, "failed verification") {
		t.Fatalf("damage: %+v", check)
	}
	h.resources[0].Proxmox.LastBackup = old
	postures, complete = nil, false
	expect("Pulse can't read the history", PatrolRoundAttention, false, true)
	fail()
	complete = true
	expect("the same failure", PatrolRoundAttention, true, true)
	fine(false)
	expect("ask me again about the failure", PatrolRoundAttention, true, false)
	postures = nil
	expect("old again, which was fine", PatrolRoundAttention, false, true)

	// A good backup ends both answers, also when another job made it.
	fail()
	h.round(patrolRoundInterval)
	fine(true)
	h.resources[0].Proxmox.LastBackup = h.now.Add(time.Minute)
	expect("another job works", PatrolRoundNote, false, false)
	if entry := h.patrol.Log()[0]; entry.Kind != PatrolLogCleared {
		t.Fatalf("log: %+v", entry)
	}
	fail()
	expect("a new failure", PatrolRoundAttention, true, false)
	postures = nil
	h.resources[0].Proxmox.LastBackup = h.now.Add(-40 * day)
	expect("old once more", PatrolRoundAttention, false, false)
}

func TestPatrolRoundLeavesAloneWhatSomebodySetAside(t *testing.T) {
	window := &ResourceOperatorStateMaintenanceWindow{}
	for name, test := range map[string]struct {
		state ResourceOperatorStateProjection
		quiet bool
		says  string
	}{
		"muted":            {ResourceOperatorStateProjection{MonitoringMode: "muted"}, true, "You muted this."},
		"retired":          {ResourceOperatorStateProjection{LifecycleState: "retired"}, true, "You marked this as retired."},
		"maintenance":      {ResourceOperatorStateProjection{MaintenanceWindow: window}, true, "This is in maintenance."},
		"expected offline": {ResourceOperatorStateProjection{MonitoringMode: "expected_offline"}, true, "You expect this to be off."},
		"normal":           {ResourceOperatorStateProjection{MonitoringMode: "normal", IntentionallyOffline: true}, false, ""},
	} {
		const id = "radarr"
		running, broken := roundDocker("running", 0), roundDocker("restarting", 0)
		running.ID, broken.ID, running.Status = id, id, unifiedresources.StatusOnline
		h := newRoundHarness(t, running)
		h.round(0)
		var state *ResourceOperatorStateProjection
		h.patrol.findings.SetResourceOperatorStateProvider(ResourceOperatorStateProviderFunc(func(asked string, _ time.Time) (ResourceOperatorStateProjection, bool) {
			if state == nil || asked != id {
				return ResourceOperatorStateProjection{}, false
			}
			return *state, true
		}))
		written := len(h.patrol.Log())

		h.resources[0] = broken
		state = &test.state
		round := h.round(patrolRoundInterval)
		if quiet := round.Attention == 0 && len(h.patrol.Log()) == written; quiet != test.quiet {
			t.Errorf("%s: %d need somebody, log %+v", name, round.Attention, h.patrol.Log())
		}
		if check := h.check(id, PatrolRoundRunning); !strings.HasPrefix(check.Summary, test.says) {
			t.Errorf("%s: %+v", name, check)
		}

		// What is still wrong afterwards is said then, once.
		state = nil
		h.round(patrolRoundInterval)
		if round := h.round(patrolRoundInterval); round.Attention != 1 || len(h.patrol.Log()) != written+1 {
			t.Errorf("%s, afterwards: %d need somebody, log %+v", name, round.Attention, h.patrol.Log())
		}

		// Setting it aside later neither ends the problem nor starts it again.
		state = &test.state
		h.round(patrolRoundInterval)
		state = nil
		if h.round(patrolRoundInterval); len(h.patrol.Log()) != written+1 {
			t.Errorf("%s, set aside later: %+v", name, h.patrol.Log())
		}
	}
}

func TestPatrolRoundStillChecksWhatIsExpectedToBeOff(t *testing.T) {
	state := ResourceOperatorStateProjection{MonitoringMode: "expected_offline"}
	checks := []PatrolRoundCheck{{ID: PatrolRoundRunning, State: PatrolRoundNote}, {ID: PatrolRoundBackup, State: PatrolRoundAttention}}
	h := newRoundHarness(t)
	h.patrol.findings.SetResourceOperatorStateProvider(ResourceOperatorStateProviderFunc(func(string, time.Time) (ResourceOperatorStateProjection, bool) { return state, true }))
	h.patrol.leaveAlone("vm-1", checks, h.now)
	if checks[0].State != PatrolRoundOK || checks[1].State != PatrolRoundAttention {
		t.Fatalf("checks = %+v", checks)
	}
}

func TestPatrolRoundOnlyAsksWhatWasSetWhereSomethingIsWrong(t *testing.T) {
	asked := map[string]int{}
	h := newRoundHarness(t)
	h.patrol.findings.SetResourceOperatorStateProvider(ResourceOperatorStateProviderFunc(func(id string, _ time.Time) (ResourceOperatorStateProjection, bool) {
		asked[id]++
		return ResourceOperatorStateProjection{MonitoringMode: "muted"}, true
	}))
	for id, state := range map[string]PatrolRoundState{"fine": PatrolRoundOK, "unseen": PatrolRoundUnknown, "note": PatrolRoundNote, "wrong": PatrolRoundAttention} {
		h.patrol.leaveAlone(id, []PatrolRoundCheck{{ID: PatrolRoundRunning, State: PatrolRoundOK}, {ID: PatrolRoundDisk, State: state}}, h.now)
	}
	if len(asked) != 2 || asked["note"] != 1 || asked["wrong"] != 1 {
		t.Fatalf("asked %v, want once each for note and wrong", asked)
	}
}

func TestPatrolRoundNoticesAnInstallThatStoppedHalfway(t *testing.T) {
	container := roundContainer()
	updates := &unifiedresources.AgentPackageUpdateMeta{Supported: true, Manager: "apt", NeedsRepair: true}
	container.Agent, container.Proxmox = nil, &unifiedresources.ProxmoxData{PackageUpdates: updates}
	h := newRoundHarness(t, container)
	h.round(0)
	if check := h.check(container.ID, PatrolRoundPackages); check.State != PatrolRoundNote {
		t.Fatalf("while it may still be installing: %+v", check)
	}
	h.round(patrolRoundRepairGrace)
	if check := h.check(container.ID, PatrolRoundPackages); check.State != PatrolRoundAttention || !strings.Contains(check.Summary, "dpkg --audit") {
		t.Fatalf("afterwards: %+v", check)
	}
	updates.NeedsRepair = false
	h.round(patrolRoundInterval)
	if check := h.check(container.ID, PatrolRoundPackages); check.State != PatrolRoundOK {
		t.Fatalf("once repaired: %+v", check)
	}
}

// Without an agent of its own, all Pulse knows is what the cluster says.
func TestPatrolRoundSaysWhyANodeWithoutAnAgentNeedsSomebody(t *testing.T) {
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(models.StateSnapshot{KubernetesClusters: []models.KubernetesCluster{{
		ID: "c1", Name: "prod", Status: "online", LastSeen: time.Now(),
		Nodes: []models.KubernetesNode{{UID: "n1", Name: "k1"}},
	}}})
	h := newRoundHarness(t, registry.List()...)
	for _, looked := range h.round(0).Resources {
		if looked.Type != unifiedresources.ResourceTypeK8sNode {
			continue
		}
		if check := h.check(looked.ResourceID, PatrolRoundRunning); check.State != PatrolRoundAttention || check.Summary != "Kubernetes says this node isn't ready." {
			t.Fatalf("node: %+v", check)
		}
		return
	}
	t.Fatal("the node was not checked")
}

func TestPatrolRoundMissingBackupIsNotFineAgain(t *testing.T) {
	h := newRoundHarness(t, roundContainer())
	h.resources[0].Proxmox.LastBackup = time.Time{}
	failed := map[string]recoverymodel.ProtectionPosture{"pihole": {Reason: recoverymodel.ProtectionReasonSourceFailed}}
	postures, complete := failed, true
	h.patrol.SetBackupPostures(func(context.Context, []string) (map[string]recoverymodel.ProtectionPosture, bool) {
		return postures, complete
	})
	h.round(0)
	postures, complete = nil, false
	h.round(patrolRoundInterval)
	if check := h.check("pihole", PatrolRoundBackup); check.State != PatrolRoundUnknown || len(h.patrol.Log()) != 1 {
		t.Fatalf("without the history: %+v, log %+v", check, h.patrol.Log())
	}

	// The only backup, which was too old, is deleted.
	postures, complete = nil, true
	h.resources[0].Proxmox.LastBackup = h.now.Add(-40 * 24 * time.Hour)
	h.round(patrolRoundInterval)
	h.resources[0].Proxmox.LastBackup = time.Time{}
	h.round(patrolRoundInterval)
	if entry := h.patrol.Log()[0]; entry.Kind != PatrolLogChanged || entry.Check != PatrolRoundBackup {
		t.Fatalf("deleted: %+v", h.patrol.Log())
	}
}

func TestPatrolRoundDoesNotCallSomethingFineForItsBackup(t *testing.T) {
	container := roundContainer()
	container.Status = unifiedresources.StatusUnknown
	h := newRoundHarness(t, container)
	looked := h.round(0).Resources[0]
	if check := h.check("pihole", PatrolRoundBackup); check.State != PatrolRoundOK {
		t.Fatalf("backup: %+v", check)
	}
	if looked.State() != PatrolRoundUnknown {
		t.Fatalf("Pulse can't tell whether it runs, and calls it %s: %+v", looked.State(), looked.Checks)
	}
}

func TestPatrolRoundLinkedDisks(t *testing.T) {
	for _, kind := range []unifiedresources.ResourceType{unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer} {
		t.Run(string(kind), func(t *testing.T) {
			guest := unifiedresources.Resource{ID: "guest", Type: kind, Status: unifiedresources.StatusOnline,
				Proxmox: &unifiedresources.ProxmoxData{SourceID: "site:100"},
				Metrics: &unifiedresources.ResourceMetrics{Disk: &unifiedresources.MetricValue{Percent: 30}}}
			data := &unifiedresources.AgentData{Disks: []unifiedresources.DiskInfo{{Mountpoint: "/data", Total: 100, Used: 98}}}
			if kind == unifiedresources.ResourceTypeVM {
				data.LinkedVMID = "site:100"
			} else {
				data.LinkedContainerID = "site:100"
			}
			agent := unifiedresources.Resource{ID: "agent", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline, Agent: data}
			other := agent
			other.ID = "second"
			copyData := *data
			copyData.Disks = []unifiedresources.DiskInfo{{Mountpoint: "/", Total: 100, Used: 22}}
			other.Agent = &copyData
			h := newRoundHarness(t, guest, agent, other)
			check := func(state PatrolRoundState, summary string) {
				t.Helper()
				round := h.round(time.Hour)
				disk := h.check("guest", PatrolRoundDisk)
				if round.Total != 1 || disk.State != state || disk.Summary != summary {
					t.Fatalf("total %d, disk %+v", round.Total, disk)
				}
			}
			check(PatrolRoundAttention, "The disk on /data is 98% full.")
			guest.Metrics.Disk.Percent = 99
			check(PatrolRoundAttention, "The disk is 99% full.")
			guest.Metrics.Disk.Percent = 30
			data.Disks[0].Used = 40
			check(PatrolRoundOK, "40% full on /data.")
			data.Disks[0].Used = 101
			check(PatrolRoundOK, "30% full.")
			guest.Metrics.Disk.Percent = 85
			data.Disks[0].Used = 87
			h.patrol.SetWatchHistory(func(id string, _ time.Duration) []MetricPoint {
				if id == "guest" {
					return diskHistory(h.now, 6, 61, 4)
				}
				return nil
			})
			check(PatrolRoundAttention, "85% full. At this rate it fills in about 4 days.")
		})
	}
}

// Proxmox still says that a machine runs when the agent on it has gone quiet.
func TestPatrolRoundDoesNotVouchForASilentAgent(t *testing.T) {
	agent := func() *unifiedresources.AgentData {
		return &unifiedresources.AgentData{
			OSName: "Debian GNU/Linux", OSVersion: "13", APTCheckState: "enabled",
			Disks:          []unifiedresources.DiskInfo{{Mountpoint: "/", Total: 100, Used: 40}},
			PackageUpdates: &unifiedresources.AgentPackageUpdateMeta{Supported: true},
		}
	}
	node := unifiedresources.Resource{
		ID: "pve", Name: "pve", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline,
		Proxmox: &unifiedresources.ProxmoxData{SourceID: "home-pve", NodeName: "pve"}, Agent: agent(),
	}
	vm := unifiedresources.Resource{
		ID: "vm", Name: "web", Type: unifiedresources.ResourceTypeVM, Status: unifiedresources.StatusOnline,
		Proxmox: &unifiedresources.ProxmoxData{SourceID: "home:pve:200"},
	}
	inside := unifiedresources.Resource{
		ID: "agent", Name: "web", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline, Agent: agent(),
	}
	inside.Agent.LinkedVMID = "home:pve:200"
	h := newRoundHarness(t, node, vm, inside)
	h.round(0)
	for _, id := range []string{"pve", "vm"} {
		for _, check := range []PatrolRoundCheckID{PatrolRoundDisk, PatrolRoundSecurity} {
			if got := h.check(id, check); got.State != PatrolRoundOK {
				t.Errorf("%s, reporting: %+v", id, got)
			}
		}
	}

	h.resources[0].Agent.Stale, h.resources[2].Agent.Stale = true, true
	h.resources[2].Status = unifiedresources.StatusOffline
	h.round(30 * 24 * time.Hour)
	for _, id := range []string{"pve", "vm"} {
		if got := h.check(id, PatrolRoundDisk); got.State != PatrolRoundUnknown {
			t.Errorf("%s: %+v", id, got)
		}
		if got := h.check(id, PatrolRoundSecurity); got.State != PatrolRoundUnknown || !strings.Contains(got.Summary, "stopped reporting") {
			t.Errorf("%s: %+v", id, got)
		}
		// Its system doesn't change by itself.
		if got := h.check(id, PatrolRoundSupport); got.State != PatrolRoundOK {
			t.Errorf("%s: %+v", id, got)
		}
	}
}

func TestPatrolRoundDoesNotTrustABackupFromTheFuture(t *testing.T) {
	h := newRoundHarness(t, roundContainer())
	look := func(ahead time.Duration) PatrolRoundCheck {
		h.resources[0].Proxmox.LastBackup = h.now.Add(ahead)
		h.round(0)
		return h.check("pihole", PatrolRoundBackup)
	}
	if check := look(time.Minute); check.State != PatrolRoundOK || check.Summary != "Just backed up." {
		t.Errorf("clocks a minute apart: %+v", check)
	}
	if check := look(400 * 24 * time.Hour); check.State != PatrolRoundNote || !strings.HasPrefix(check.Summary, "Its last backup is dated in the future") {
		t.Errorf("a year ahead: %+v", check)
	}
}
