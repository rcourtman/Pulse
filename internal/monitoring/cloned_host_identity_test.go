package monitoring

import (
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

// Two machines cloned from one image with the agent installed: one token, one
// machine ID, two hostnames. "first" holds the ID the machine ID gives.
const clonedMachineID = "machine-template"

type clonedPair struct {
	t     *testing.T
	dir   string
	m     *Monitor
	token *config.APITokenRecord
}

func newClonedPair(t *testing.T) *clonedPair {
	t.Helper()
	dir := t.TempDir()
	return &clonedPair{t: t, dir: dir, m: newClonedPairMonitor(t, dir), token: &config.APITokenRecord{ID: "token-template", Name: "Template"}}
}

func newClonedPairMonitor(t *testing.T, dir string) *Monitor {
	t.Helper()
	m := newTestMonitor(t)
	m.hostContinuityStore = config.NewHostContinuityStore(dir, nil)
	m.dockerCommands = make(map[string]*dockerHostCommand)
	m.dockerCommandIndex = make(map[string]string)
	return m
}

// restart drops everything a Pulse restart drops.
func (p *clonedPair) restart() {
	p.t.Helper()
	removed := p.m.state.GetRemovedHostAgents()
	if err := p.m.hostContinuityStore.Flush(); err != nil {
		p.t.Fatal(err)
	}
	p.m = newClonedPairMonitor(p.t, p.dir)
	p.m.startTime = time.Now()
	for _, entry := range removed {
		p.m.state.AddRemovedHostAgent(entry)
	}
}

func (p *clonedPair) tryReport(hostname string, token *config.APITokenRecord) (models.Host, error) {
	return p.m.ApplyHostReport(agentshost.Report{
		Agent:     agentshost.AgentInfo{ID: clonedMachineID, Type: "unified", IntervalSeconds: 30},
		Host:      agentshost.HostInfo{ID: clonedMachineID, MachineID: clonedMachineID, Hostname: hostname, Platform: "linux"},
		Timestamp: time.Now().UTC(),
	}, token)
}

func (p *clonedPair) report(hostname string) string {
	p.t.Helper()
	host, err := p.tryReport(hostname, p.token)
	if err != nil {
		p.t.Fatalf("report from %s: %v", hostname, err)
	}
	return host.ID
}

func (p *clonedPair) docker(hostname string) (models.DockerHost, error) {
	return p.m.ApplyDockerReport(agentsdocker.Report{
		Agent:      agentsdocker.AgentInfo{ID: clonedMachineID, Type: "unified", IntervalSeconds: 30},
		Host:       agentsdocker.HostInfo{Hostname: hostname, MachineID: clonedMachineID},
		Containers: []agentsdocker.Container{{ID: "container-" + hostname, Name: "app-" + hostname, State: "running"}},
		Timestamp:  time.Now().UTC(),
	}, p.token)
}

// silence makes a record's last report old, as if its machine had stopped.
func (p *clonedPair) silence(hostID string) {
	p.t.Helper()
	at := time.Now().UTC().Add(-time.Hour)
	if host, ok := p.m.hostByID(hostID); ok {
		host.LastSeen = at
		p.m.state.UpsertHost(host)
	}
	if entry, ok := p.m.hostContinuityStore.Get(hostID); ok {
		entry.LastSeen = at
		if err := p.m.hostContinuityStore.Upsert(entry); err != nil {
			p.t.Fatal(err)
		}
	}
}

func (p *clonedPair) established() (first, clone string) {
	p.t.Helper()
	first, clone = p.report("web02"), p.report("web01")
	p.report("web02")
	p.report("web01")
	if first != clonedMachineID || clone == first {
		p.t.Fatalf("records = %q and %q, want the clone under an ID of its own", first, clone)
	}
	if host, _ := p.m.hostByID(clone); !host.SharesMachineID {
		p.t.Fatal("two machines reporting in turn were not recognised as clones")
	}
	return first, clone
}

func TestClonedHostsKeepTheirRecordsAcrossRestart(t *testing.T) {
	for name, order := range map[string][]string{"first first": {"web02", "web01"}, "clone first": {"web01", "web02"}} {
		t.Run(name, func(t *testing.T) {
			p := newClonedPair(t)
			first, clone := p.established()
			want := map[string]string{"web02": first, "web01": clone}
			p.restart()
			for range 2 {
				for _, hostname := range order {
					if got := p.report(hostname); got != want[hostname] {
						t.Fatalf("%s reports under %q after a restart, want %q", hostname, got, want[hostname])
					}
				}
			}
		})
	}
}

// The release that folded both into one row had not recorded that they are
// clones, and Pulse may have been off for longer than a rename takes to settle.
func TestClonedHostsKeepTheirRecordsAcrossUpgrade(t *testing.T) {
	p := newClonedPair(t)
	first, clone := p.established()
	for _, id := range []string{first, clone} {
		entry, _ := p.m.hostContinuityStore.Get(id)
		entry.SharesMachineID = false
		if err := p.m.hostContinuityStore.Upsert(entry); err != nil {
			t.Fatal(err)
		}
		p.silence(id)
	}
	p.restart()
	// The first machine's silence is Pulse having been off, not a rename.
	p.report("web01")
	for range 3 {
		if got := p.report("web01"); got != clone {
			t.Fatalf("clone reports under %q, want %q", got, clone)
		}
		if got := p.report("web02"); got != first {
			t.Fatalf("first machine reports under %q, want %q", got, first)
		}
	}
	if host, _ := p.m.hostByID(clone); !host.SharesMachineID {
		t.Fatal("clones were not recognised after the upgrade")
	}
}

func TestCloneDoesNotTakeOverAMachineThatIsSwitchedOff(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		p := newClonedPair(t)
		first, clone := p.established()
		p.silence(first)
		if restarted {
			p.restart()
			p.m.startTime = time.Now().Add(-time.Hour)
		}
		for range 2 {
			if got := p.report("web01"); got != clone {
				t.Fatalf("restarted=%v: clone reports under %q, want %q", restarted, got, clone)
			}
		}
		if got := p.report("web02"); got != first {
			t.Fatalf("restarted=%v: first machine came back under %q, want %q", restarted, got, first)
		}
	}
}

func TestRemovingOneCloneLeavesTheOtherReporting(t *testing.T) {
	for _, removedName := range []string{"web02", "web01"} {
		for _, restarted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s restarted=%v", removedName, restarted), func(t *testing.T) {
				p := newClonedPair(t)
				first, clone := p.established()
				removed, kept, keptName := first, clone, "web01"
				if removedName == "web01" {
					removed, kept, keptName = clone, first, "web02"
				}
				for _, hostname := range []string{"web02", "web01"} {
					if _, err := p.docker(hostname); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := p.m.RemoveHostAgent(removed); err != nil {
					t.Fatal(err)
				}
				if hosts := p.m.state.GetDockerHosts(); len(hosts) != 1 || hosts[0].Hostname != keptName {
					t.Fatalf("Docker hosts after the removal = %+v, want only %s's", hosts, keptName)
				}
				if restarted {
					p.restart()
				}
				if got := p.report(keptName); got != kept {
					t.Fatalf("%s reports under %q, want %q", keptName, got, kept)
				}
				if _, err := p.docker(keptName); err != nil {
					t.Fatalf("Docker report from %s: %v", keptName, err)
				}
				if _, err := p.tryReport(removedName, p.token); err == nil {
					t.Fatalf("%s was removed and still reports", removedName)
				}
				if _, err := p.docker(removedName); err == nil {
					t.Fatalf("%s was removed and still reports Docker", removedName)
				}

				// Reinstalling it with a new token brings its record back.
				back, err := p.tryReport(removedName, &config.APITokenRecord{ID: "token-new", CreatedAt: time.Now().Add(time.Second)})
				if err != nil || back.ID != removed {
					t.Fatalf("reinstalled %s reports under %q (%v), want %q", removedName, back.ID, err, removed)
				}
				if got := p.report(keptName); got != kept {
					t.Fatalf("%s reports under %q after the reinstall, want %q", keptName, got, kept)
				}
			})
		}
	}
}

// The clone's removal must not name the ID it only shared with the first
// machine, or it refuses the first machine's reinstall.
func TestReinstallingBothRemovedClonesBringsBackTheirRecords(t *testing.T) {
	p := newClonedPair(t)
	first, clone := p.established()
	for _, id := range []string{first, clone} {
		if _, err := p.m.RemoveHostAgent(id); err != nil {
			t.Fatal(err)
		}
	}
	for i, machine := range []struct{ hostname, id string }{{"web02", first}, {"web01", clone}} {
		token := &config.APITokenRecord{ID: fmt.Sprintf("token-new-%d", i), CreatedAt: time.Now().Add(time.Second)}
		if back, err := p.tryReport(machine.hostname, token); err != nil || back.ID != machine.id {
			t.Fatalf("reinstalled %s reports under %q (%v), want %q", machine.hostname, back.ID, err, machine.id)
		}
	}
}

func TestRemovingARenamedMachinesOldRecordLeavesItReporting(t *testing.T) {
	p := newClonedPair(t)
	old := p.report("old")
	renamed := p.report("new")
	if _, err := p.docker("new"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.m.RemoveHostAgent(old); err != nil {
		t.Fatal(err)
	}
	if _, err := p.docker("new"); err != nil {
		t.Fatalf("Docker on the renamed machine: %v", err)
	}
	if got := p.report("new"); got != renamed {
		t.Fatalf("renamed machine reports under %q, want %q", got, renamed)
	}
	if host, _ := p.m.hostByID(renamed); host.SharesMachineID {
		t.Fatal("a renamed machine was taken for a clone")
	}
}

func TestRenameSettlesAcrossRestart(t *testing.T) {
	p := newClonedPair(t)
	old := p.report("old")
	renamed := p.report("new")
	p.restart()
	if got := p.report("new"); got != renamed {
		t.Fatalf("renamed machine reports under %q before the rename settles, want %q", got, renamed)
	}
	p.m.startTime = time.Now().Add(-time.Hour)
	p.silence(old)
	if got := p.report("new"); got != old {
		t.Fatalf("renamed machine reports under %q once settled, want %q", got, old)
	}
	if _, ok := p.m.hostContinuityStore.Get(renamed); ok {
		t.Fatal("the temporary record was left behind")
	}
}

func TestClonedHostsKeepTheirOwnDocker(t *testing.T) {
	p := newClonedPair(t)
	// Both land in one record until Pulse has seen both machines report.
	p.report("web02")
	p.report("web01")
	if _, err := p.docker("web01"); err != nil {
		t.Fatal(err)
	}
	first, clone := p.report("web02"), p.report("web01")
	if _, err := p.docker("web01"); err != nil {
		t.Fatal(err)
	}
	if hosts := p.m.state.GetDockerHosts(); len(hosts) != 1 || hosts[0].ID != clone {
		t.Fatalf("Docker hosts = %+v, want only the clone's under %q", hosts, clone)
	}

	for round := range 3 {
		for hostname, want := range map[string]string{"web02": first, "web01": clone} {
			host, err := p.docker(hostname)
			if err != nil || host.ID != want || host.AgentID != want {
				t.Fatalf("round %d: Docker on %s = %q (agent %q, %v), want %q", round, hostname, host.ID, host.AgentID, err, want)
			}
			if len(host.Containers) != 1 || host.Containers[0].Name != "app-"+hostname {
				t.Fatalf("round %d: %s has containers %+v", round, hostname, host.Containers)
			}
		}
	}

	command, err := p.m.QueueDockerHostStop(clone)
	if err != nil {
		t.Fatal(err)
	}
	for _, tokenID := range []string{"", "token-other"} {
		if _, _, _, err := p.m.AcknowledgeDockerHostCommandWithToken(command.ID, clonedMachineID, DockerCommandStatusAcknowledged, "", tokenID); err == nil {
			t.Fatalf("token %q acknowledges the clone's command", tokenID)
		}
	}
	if _, _, _, err := p.m.AcknowledgeDockerHostCommandWithToken(command.ID, clonedMachineID, DockerCommandStatusAcknowledged, "", p.token.ID); err != nil {
		t.Fatalf("the clone's module acknowledges under the ID it was cloned with: %v", err)
	}
}

// Before the other machine reports again after a restart, only its continuity
// entry shows that the token is still in use.
func TestRemovingOneCloneAfterRestartKeepsTheSharedToken(t *testing.T) {
	p := newClonedPair(t)
	first, _ := p.established()
	p.restart()
	p.m.config = &config.Config{APITokens: []config.APITokenRecord{*p.token}}
	if _, err := p.m.RemoveHostAgent(first); err != nil {
		t.Fatal(err)
	}
	if len(p.m.config.APITokens) != 1 {
		t.Fatal("removing one machine revoked the token the other reports with")
	}
}

// A removed machine stays removed when its hostname changes, and must not land
// on the record of the machine that is still enrolled.
func TestRemovedMachineStaysRemovedUnderANewHostname(t *testing.T) {
	refused := func(t *testing.T, p *clonedPair, hostname string) {
		t.Helper()
		if host, err := p.tryReport(hostname, p.token); err == nil {
			t.Fatalf("removed machine reports as %s under %q", hostname, host.ID)
		}
		if host, err := p.docker(hostname); err == nil {
			t.Fatalf("removed machine reports Docker as %s under %q", hostname, host.ID)
		}
	}
	for _, restarted := range []bool{false, true} {
		t.Run(fmt.Sprintf("clone restarted=%v", restarted), func(t *testing.T) {
			p := newClonedPair(t)
			first, clone := p.established()
			for _, hostname := range []string{"web02", "web01"} {
				if _, err := p.docker(hostname); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := p.m.RemoveHostAgent(clone); err != nil {
				t.Fatal(err)
			}
			if restarted {
				p.restart()
			}
			refused(t, p, "web03")
			if got := p.report("web02"); got != first {
				t.Fatalf("web02 reports under %q, want %q", got, first)
			}
			if host, err := p.docker("web02"); err != nil || host.ID != first {
				t.Fatalf("Docker on web02 = %q (%v), want %q", host.ID, err, first)
			}
			refused(t, p, "web03")
		})
		t.Run(fmt.Sprintf("renamed restarted=%v", restarted), func(t *testing.T) {
			p := newClonedPair(t)
			p.report("box")
			if _, err := p.docker("box"); err != nil {
				t.Fatal(err)
			}
			renamed := p.report("box2")
			if _, err := p.docker("box2"); err != nil {
				t.Fatal(err)
			}
			if _, err := p.m.RemoveHostAgent(renamed); err != nil {
				t.Fatal(err)
			}
			if restarted {
				p.restart()
			}
			refused(t, p, "box3")
			refused(t, p, "box2")
		})
	}
}

// The enrolled machine being switched off is not proof that the removed one is
// it under a new hostname.
func TestRemovedCloneDoesNotDropAMachineThatIsSwitchedOff(t *testing.T) {
	p := newClonedPair(t)
	first, clone := p.established()
	if _, err := p.m.RemoveHostAgent(clone); err != nil {
		t.Fatal(err)
	}
	p.silence(first)
	for range 2 {
		if host, err := p.tryReport("web03", p.token); err == nil {
			t.Fatalf("removed machine reports as web03 under %q", host.ID)
		}
		if host, ok := p.m.hostByID(first); !ok || host.Hostname != "web02" {
			t.Fatalf("web02's record = %+v (%v) after the removed machine reported", host.Hostname, ok)
		}
	}
	if got := p.report("web02"); got != first {
		t.Fatalf("web02 reports under %q, want %q", got, first)
	}
}

func TestRemovedMachinesDockerStaysRefusedAfterRestart(t *testing.T) {
	p := newClonedPair(t)
	id := p.report("solo")
	if _, err := p.docker("solo"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.m.RemoveHostAgent(id); err != nil {
		t.Fatal(err)
	}
	// Allowing Docker alone still works.
	if err := p.m.AllowDockerHostReenroll(clonedMachineID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.docker("solo"); err != nil {
		t.Fatalf("Docker was allowed to reconnect: %v", err)
	}
	p.restart()
	if _, err := p.docker("solo"); err != nil {
		t.Fatalf("Docker was allowed to reconnect before the restart: %v", err)
	}
	if _, err := p.tryReport("solo", p.token); err == nil {
		t.Fatal("allowing Docker brought back the removed host agent")
	}

	// Removing it again takes the permission back, and Docker's own allow
	// lifts the block that is left after a restart.
	if err := p.m.AllowHostAgentReenroll(id); err != nil {
		t.Fatal(err)
	}
	p.report("solo")
	if _, err := p.m.RemoveHostAgent(id); err != nil {
		t.Fatal(err)
	}
	p.restart()
	if _, err := p.docker("solo"); err == nil {
		t.Fatal("solo was removed and reports Docker after a restart")
	}
	if err := p.m.AllowDockerHostReenroll(clonedMachineID); err != nil {
		t.Fatal(err)
	}
	if _, err := p.docker("solo"); err != nil {
		t.Fatalf("Docker was allowed to reconnect after the restart: %v", err)
	}
}

// The clone's reports do not say whether the first machine was renamed.
func TestRenamingTheFirstOfTwoClonesKeepsItsRecord(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		t.Run(fmt.Sprintf("restarted=%v", restarted), func(t *testing.T) {
			p := newClonedPair(t)
			first, clone := p.established()
			renamed := p.report("web03")
			for range 2 {
				p.report("web01")
				if got := p.report("web03"); got != renamed {
					t.Fatalf("web03 reports under %q, want %q", got, renamed)
				}
			}
			if host, _ := p.m.hostByID(renamed); host.SharesMachineID {
				t.Fatal("the renamed machine was taken for a third one")
			}
			if restarted {
				p.restart()
				p.report("web01")
				if got := p.report("web03"); got != renamed {
					t.Fatalf("web03 reports under %q before the rename settles, want %q", got, renamed)
				}
				p.m.startTime = time.Now().Add(-time.Hour)
			}
			p.silence(first)
			if got := p.report("web03"); got != first {
				t.Fatalf("web03 reports under %q, want its old record %q", got, first)
			}
			if got := p.report("web01"); got != clone {
				t.Fatalf("web01 reports under %q, want %q", got, clone)
			}
			if _, ok := p.m.hostContinuityStore.Get(renamed); ok {
				t.Fatal("the record web03 had in the meantime is still there")
			}
		})
	}
}

// A machine whose saved record has an ID of its own is still the first one.
func TestOnlyTheCloneIsMarkedBesideAnOlderRecord(t *testing.T) {
	p := newClonedPair(t)
	if err := p.m.hostContinuityStore.Upsert(config.HostContinuityEntry{
		HostID: "legacy-id", ReportHostID: clonedMachineID, MachineID: clonedMachineID,
		Hostname: "web02", TokenID: p.token.ID, LastSeen: time.Now().UTC(), IntervalSeconds: 30,
	}); err != nil {
		t.Fatal(err)
	}
	first, clone := p.report("web02"), p.report("web01")
	for range 2 {
		p.report("web02")
		p.report("web01")
	}
	if first != "legacy-id" || clone == first {
		t.Fatalf("records = %q and %q", first, clone)
	}
	if host, _ := p.m.hostByID(first); host.SharesMachineID {
		t.Fatal("the first machine was marked as the clone")
	}
	if host, _ := p.m.hostByID(clone); !host.SharesMachineID {
		t.Fatal("the clone was not recognised")
	}
}

// A machine that went back to its old hostname for a while has two records that
// reported in turn, but not both at once.
func TestRenamingBackAndForthIsNotAClone(t *testing.T) {
	p := newClonedPair(t)
	p.report("old")
	renamed := p.report("new")
	p.silence(renamed)
	p.report("old")
	p.report("new")
	if host, _ := p.m.hostByID(renamed); host.SharesMachineID {
		t.Fatal("a renamed machine was taken for a clone")
	}
}

// Rebuilding must not bind the shared token to the clone's Docker module, or
// the first machine's is refused.
func TestRebuildTokenBindingsLeavesTheTokenToTheFirstMachine(t *testing.T) {
	p := newClonedPair(t)
	p.established()
	if _, err := p.docker("web01"); err != nil {
		t.Fatal(err)
	}
	p.m.config = &config.Config{APITokens: []config.APITokenRecord{*p.token}}
	p.m.RebuildTokenBindings()
	if _, err := p.docker("web02"); err != nil {
		t.Fatalf("Docker on the first machine after a rebuild: %v", err)
	}
}

// Every report asks this, so an ordinary machine must not copy the whole store.
func TestRenameCheckDoesNotCopyTheStoreForOrdinaryMachines(t *testing.T) {
	p := newClonedPair(t)
	id := p.report("solo")
	for i := range 50 {
		if err := p.m.hostContinuityStore.Upsert(config.HostContinuityEntry{HostID: fmt.Sprintf("other-%d", i), LastSeen: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	hosts := p.m.state.GetHosts()
	now := time.Now()
	result := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			p.m.renamedHostRecord(hosts, id, id, p.token.ID, clonedMachineID, "solo", now)
		}
	})
	if got := result.AllocedBytesPerOp(); got > 1024 {
		t.Fatalf("rename check allocates %d bytes for an ordinary machine", got)
	}
}

// Two clones can outlive the machine that holds the ID their machine ID gives.
func TestClonesAreRecognisedWithoutTheFirstMachine(t *testing.T) {
	p := newClonedPair(t)
	first, second, third := p.report("web01"), p.report("web02"), p.report("web03")
	if _, err := p.m.RemoveHostAgent(first); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got := p.report("web02"); got != second {
			t.Fatalf("web02 reports under %q, want %q", got, second)
		}
		if got := p.report("web03"); got != third {
			t.Fatalf("web03 reports under %q, want %q", got, third)
		}
	}
	for _, id := range []string{second, third} {
		if host, _ := p.m.hostByID(id); !host.SharesMachineID {
			t.Fatalf("%s was not recognised as a clone", host.Hostname)
		}
	}
}

// A clone that lost its own first machine can itself be the one a later clone
// is split from.
func TestLaterCloneDoesNotTakeOverTheCloneItWasSplitFrom(t *testing.T) {
	p := newClonedPair(t)
	first, second := p.established()
	p.m.state.RemoveHost(first)
	if err := p.m.hostContinuityStore.Delete(first); err != nil {
		t.Fatal(err)
	}
	third := forkedHostIdentifier(p.token.ID, "web05", second)
	if err := p.m.hostContinuityStore.Upsert(config.HostContinuityEntry{
		HostID: third, ReportHostID: clonedMachineID, MachineID: clonedMachineID,
		Hostname: "web05", TokenID: p.token.ID, LastSeen: time.Now().UTC(), IntervalSeconds: 30,
	}); err != nil {
		t.Fatal(err)
	}
	p.report("web01")
	if !p.m.hostSharesMachineID(third, time.Now()) {
		t.Fatal("web05 and web01 reported in turn, and web05 still counts as a rename")
	}
}

func TestAllowingOneClonesDockerLeavesTheOtherRefused(t *testing.T) {
	p := newClonedPair(t)
	first, clone := p.established()
	for _, id := range []string{first, clone} {
		if _, err := p.m.RemoveHostAgent(id); err != nil {
			t.Fatal(err)
		}
	}
	p.restart()
	if err := p.m.AllowDockerHostReenroll(first); err != nil {
		t.Fatal(err)
	}
	if _, err := p.docker("web02"); err != nil {
		t.Fatalf("web02's Docker was allowed: %v", err)
	}
	if _, err := p.docker("web01"); err == nil {
		t.Fatal("web01's Docker came back with web02's")
	}
}

// A Docker host can be known by an ID the host agent never reported.
func TestAllowingDockerWorksUnderTheIDItIsBlockedAs(t *testing.T) {
	for _, restartBeforeAllow := range []bool{false, true} {
		t.Run(fmt.Sprintf("restarted before allow=%v", restartBeforeAllow), func(t *testing.T) {
			p := newClonedPair(t)
			daemon := func() error {
				_, err := p.m.ApplyDockerReport(agentsdocker.Report{
					Agent:     agentsdocker.AgentInfo{ID: "daemon-id", IntervalSeconds: 30},
					Host:      agentsdocker.HostInfo{Hostname: "solo", MachineID: clonedMachineID},
					Timestamp: time.Now().UTC(),
				}, p.token)
				return err
			}
			id := p.report("solo")
			if err := daemon(); err != nil {
				t.Fatal(err)
			}
			if _, err := p.m.RemoveHostAgent(id); err != nil {
				t.Fatal(err)
			}
			if restartBeforeAllow {
				p.restart()
			}
			if err := daemon(); err == nil {
				t.Fatal("solo was removed and reports Docker")
			}
			if err := p.m.AllowDockerHostReenroll("daemon-id"); err != nil {
				t.Fatal(err)
			}
			if err := daemon(); err != nil {
				t.Fatalf("Docker was allowed to reconnect: %v", err)
			}
			p.restart()
			if err := daemon(); err != nil {
				t.Fatalf("Docker was allowed to reconnect before the restart: %v", err)
			}
		})
	}
}

// Docker hosts are not restored after a restart, so there may be none to block
// when their host agent is removed. That is not the operator allowing them.
func TestDockerDoesNotAllowItselfWhenItsMachineIsRemovedAfterARestart(t *testing.T) {
	p := newClonedPair(t)
	id := p.report("solo")
	if _, err := p.docker("solo"); err != nil {
		t.Fatal(err)
	}
	p.restart()
	p.report("solo")
	if _, err := p.m.RemoveHostAgent(id); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := p.docker("solo"); err == nil {
			t.Fatal("solo was removed and reports Docker")
		}
		p.restart()
	}
}

// Every report from a clone asks this, however many machines there are.
func TestCloneCheckStaysCheapWithManyMachines(t *testing.T) {
	p := newClonedPair(t)
	p.report("web02")
	clone := p.report("web01")
	for i := range 500 {
		if err := p.m.hostContinuityStore.Upsert(config.HostContinuityEntry{
			HostID: fmt.Sprintf("other-%d", i), MachineID: fmt.Sprintf("machine-%d", i),
			Hostname: fmt.Sprintf("host-%d", i), TokenID: p.token.ID, LastSeen: time.Now().Add(time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	result := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			p.m.hostSharesMachineID(clone, time.Now())
		}
	})
	// Two copies of the store, where one for each machine would be 500.
	if got := result.AllocedBytesPerOp(); got > 4<<20 {
		t.Fatalf("clone check allocates %d bytes with 500 other machines", got)
	}
}
