package hostagent

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
)

// fakeContainerNode is a Proxmox node whose containers 105 (Ubuntu) and 106
// (Alpine) are running. pending is what each package list shows as waiting.
type fakeContainerNode struct {
	updates *containerPackageUpdates
	pending string
	found   string
	listing string
	// audit is what dpkg says about packages that are only partly installed.
	audit string
	// restart is what head prints about the files that ask for a restart.
	restart string
	hangs   bool
	// hangsAt is the command from which nothing answers any more.
	hangsAt string
	// hangsAfterInstall stops every answer once packages are installed.
	hangsAfterInstall bool

	noLists  bool
	commands []string
}

func newFakeContainerNode(t *testing.T) *fakeContainerNode {
	t.Helper()
	node := &fakeContainerNode{}
	typed := &collectorTypedActions{ready: true, hasGuests: func() bool { return true }}
	typed.run = func(ctx context.Context, supervisor typedActionSupervisor, _ []string, catalog typedActionCatalog, name string, args ...string) typedActionCommandResult {
		if err := validateTypedActionInvocation(catalog, name, args); err != nil {
			t.Errorf("%s %v: %v", name, args, err)
		}
		if err := supervisor.allow(catalog, name, args); err != nil {
			t.Errorf("the collector may not run %s %v: %v", name, args, err)
		}
		command := strings.Join(args, " ")
		node.commands = append(node.commands, command)
		switch {
		case node.hangs, node.hangsAt != "" && strings.Contains(command, node.hangsAt):
			<-ctx.Done()
			return typedActionCommandResult{exitCode: -1, err: ctx.Err()}
		case strings.Contains(command, " ls ") && node.noLists:
			return typedActionCommandResult{exitCode: 2, err: errors.New("typed action exited with status 2")}
		case strings.Contains(command, " ls "):
			return typedActionCommandResult{stdout: node.listing}
		case strings.Contains(command, " head "):
			return typedActionCommandResult{stdout: node.restart, exitCode: 1, err: errors.New("typed action exited with status 1")}
		case strings.HasSuffix(command, "dpkg --audit"):
			return typedActionCommandResult{stdout: node.audit}
		case strings.Contains(command, " -s "):
			return typedActionCommandResult{stdout: node.pending}
		case strings.HasSuffix(command, "apt-get update"):
			node.pending += node.found
			node.found = ""
		case strings.HasSuffix(command, " upgrade"):
			node.pending = ""
			node.hangs = node.hangsAfterInstall
		}
		return typedActionCommandResult{}
	}
	node.updates = newContainerPackageUpdates(typed, newPackageManagerLease(), &sync.RWMutex{}, zerolog.Nop())
	node.updates.readConfig = func(vmid int) ([]byte, error) {
		switch vmid {
		case 105:
			return []byte("arch: amd64\nostype: ubuntu\n"), nil
		case 106:
			return []byte("ostype: alpine\n\n[before-upgrade]\nostype: debian\n"), nil
		}
		return nil, os.ErrNotExist
	}
	return node
}

func containerUpdateRequest(vmid int, hash string) agentexec.HostUpdatePayload {
	request := agentexec.HostUpdatePayload{
		RequestID: "request-1", ActionID: "action-1", Operation: agentexec.HostUpdateOperationInstall,
		ExpectedInventoryHash: hash, ContainerVMID: vmid,
	}
	_ = agentexec.BindHostUpdatePayload(&request)
	return request
}

const containerFixtureUpdate = "Inst openssl [1.0] (1.1 repo [amd64])\n"

func TestContainerPackageUpdatesReportAndInstallInsideOneContainer(t *testing.T) {
	node := newFakeContainerNode(t)
	node.pending = containerFixtureUpdate
	inventory := &agentshost.ProxmoxLXCInventory{Containers: []agentshost.ProxmoxLXCContainer{{VMID: 105}, {VMID: 106}}}
	node.updates.inspect(context.Background(), 105)
	node.updates.inspect(context.Background(), 106)
	node.updates.annotate(inventory)
	status := inventory.Containers[0].PackageUpdates
	if status == nil || status.PendingCount != 1 || !status.Supported {
		t.Fatalf("status = %+v", status)
	}
	if inventory.Containers[1].PackageUpdates != nil {
		t.Fatal("reported on a container without APT")
	}
	request := containerUpdateRequest(105, status.InventoryHash)
	if feasible, reason := node.updates.preflight(context.Background(), request); !feasible {
		t.Fatalf("refused: %s", reason)
	}
	result := node.updates.apply(context.Background(), request)
	if !result.Success || result.Verification != agentexec.HostUpdateVerificationVerified || result.After.PendingCount != 0 {
		t.Fatalf("result = %+v", result)
	}
	for _, command := range node.commands {
		if !strings.HasPrefix(command, "exec 105 -- ") {
			t.Errorf("ran outside the container: %s", command)
		}
	}
	node.updates.annotate(inventory)
	if inventory.Containers[0].PackageUpdates.PendingCount != 0 {
		t.Fatal("the next report still shows the installed update")
	}
}

func TestContainerNeedsRestart(t *testing.T) {
	const flag, list = "==> /run/reboot-required <==\n", "\n==> /run/reboot-required.pkgs <==\n"
	for output, want := range map[string]bool{
		"":   false,
		flag: true,
		flag + "*** System restart required ***\n":                                      true,
		flag + "*** System restart required ***\n" + list + "libc6\n":                   true,
		flag + "*** System restart required ***\n" + list + "linux-image-x\nlibc6\n":    true,
		flag + "*** System restart required ***\n" + list + "linux-image-x\nlinux-base": false,
	} {
		if got := containerNeedsRestart(output); got != want {
			t.Errorf("%q: %t", output, got)
		}
	}
}

func TestContainerSaysItNeedsARestartUntilItHadOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeContainerNode(t)
		needed := func() bool {
			t.Helper()
			node.updates.inspect(t.Context(), 105)
			inventory := &agentshost.ProxmoxLXCInventory{Containers: []agentshost.ProxmoxLXCContainer{{VMID: 105}}}
			node.updates.annotate(inventory)
			return inventory.Containers[0].PackageUpdates.RebootRequired
		}
		if needed() {
			t.Fatal("asks for a restart that nothing needs")
		}
		node.pending = containerFixtureUpdate
		node.restart = "==> /run/reboot-required <==\n\n==> /run/reboot-required.pkgs <==\nlibc6\n"
		request := containerUpdateRequest(105, scopedAPTUpgradeInventoryHash("lxc:105", node.pending))
		if result := node.updates.apply(t.Context(), request); !result.Success || !result.After.RebootRequired || !needed() {
			t.Fatalf("result = %+v", result)
		}
		node.restart = ""
		time.Sleep(packageUpdateSlowRetry)
		asked := len(node.commands)
		if needed() {
			t.Fatal("still asks for a restart after it had one")
		}
		if got := len(node.commands) - asked; got != 1 {
			t.Fatalf("ran %d commands for one question", got)
		}
	})
}

func TestContainerPackageUpdatesBelongToOneContainer(t *testing.T) {
	node := newFakeContainerNode(t)
	node.pending = containerFixtureUpdate
	for name, request := range map[string]agentexec.HostUpdatePayload{
		// The same packages wait on the node itself, or in another container.
		"approved for the node":      containerUpdateRequest(105, aptUpgradeInventoryHash(node.pending)),
		"approved for another":       containerUpdateRequest(105, scopedAPTUpgradeInventoryHash("lxc:104", node.pending)),
		"a container without APT":    containerUpdateRequest(106, scopedAPTUpgradeInventoryHash("lxc:106", node.pending)),
		"a container somewhere else": containerUpdateRequest(107, scopedAPTUpgradeInventoryHash("lxc:107", node.pending)),
	} {
		if feasible, _ := node.updates.preflight(context.Background(), request); feasible {
			t.Errorf("%s: preflight passed", name)
		}
		if result := node.updates.apply(context.Background(), request); result.Success || result.MutationStarted {
			t.Errorf("%s: result = %+v", name, result)
		}
	}
	for _, command := range node.commands {
		if strings.Contains(command, "--no-remove") {
			t.Fatalf("installed: %s", command)
		}
	}
}

// Pulse looks for new updates with a request for an empty inventory. What the
// refresh then finds has been reviewed by nobody.
func TestLookingForUpdatesInstallsNothing(t *testing.T) {
	node := newFakeContainerNode(t)
	node.found = containerFixtureUpdate
	result := node.updates.apply(context.Background(), containerUpdateRequest(105, scopedAPTUpgradeInventoryHash("lxc:105", "")))
	if result.MutationStarted || result.ReasonCode != agentexec.ActionRefusalPackageInventoryChanged || result.After.PendingCount != 1 {
		t.Fatalf("result = %+v", result)
	}
	result = node.updates.apply(context.Background(), containerUpdateRequest(105, result.After.InventoryHash))
	if !result.Success || !result.MutationStarted {
		t.Fatalf("result = %+v", result)
	}
}

func TestContainerPackageUpdatesNeedAReadyProxmoxNode(t *testing.T) {
	var none *containerPackageUpdates
	if none.available() {
		t.Fatal("available without APT checks")
	}
	for name, typed := range map[string]*collectorTypedActions{
		"not a node": {ready: true, hasGuests: func() bool { return false }},
		"not ready":  {hasGuests: func() bool { return true }},
	} {
		updates := newContainerPackageUpdates(typed, newPackageManagerLease(), nil, zerolog.Nop())
		if updates.available() {
			t.Errorf("%s: available", name)
		}
		if feasible, _ := updates.preflight(context.Background(), containerUpdateRequest(105, aptUpgradeInventoryHash(""))); feasible {
			t.Errorf("%s: feasible", name)
		}
	}
}

func TestContainersSayWhenTheAgentIsNotThePulseAgentService(t *testing.T) {
	node := newFakeContainerNode(t)
	node.updates.typed.ready = false
	report := func(unavailable string) []agentshost.ProxmoxLXCContainer {
		node.updates.typed.unavailable = unavailable
		inventory := &agentshost.ProxmoxLXCInventory{Containers: []agentshost.ProxmoxLXCContainer{{VMID: 105}, {VMID: 106}}}
		node.updates.annotate(inventory)
		return inventory.Containers
	}

	containers := report(agentexec.ProxmoxGuestStartUnavailableNotSystemdService)
	if got := containers[0].PackageUpdates; got == nil || got.Error != agentshost.APTInspectionNeedsService {
		t.Errorf("APT container = %+v, want the reason it was skipped", got)
	}
	if got := containers[1].PackageUpdates; got != nil {
		t.Errorf("container without APT = %+v, want nothing", got)
	}
	// Containment can still be on its way, so it is not a reason to report.
	if got := report(agentexec.ProxmoxGuestStartUnavailableContainment)[0].PackageUpdates; got != nil {
		t.Errorf("while preparing = %+v, want nothing", got)
	}
	if len(node.commands) != 0 {
		t.Errorf("commands ran: %v", node.commands)
	}
}

func TestParseOSRelease(t *testing.T) {
	id, version := parseOSRelease("PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nID=debian\nVERSION_ID=\"12\"\n")
	if id != "debian" || version != "12" {
		t.Fatalf("got %q, %q", id, version)
	}
	if id, version = parseOSRelease("ID=$(reboot)\nVERSION_ID=<b>12</b>\n"); id != "" || version != "" {
		t.Fatalf("kept %q, %q", id, version)
	}
}

// A container that never fetched its package lists has nothing waiting as far
// as APT knows. That is not the same as being up to date.
func TestContainerPackageUpdatesSayWhenTheListsAreOld(t *testing.T) {
	now := time.Now()
	entry := func(size string, at time.Time, name string) string {
		return "drwxr-xr-x 3 0 0 " + size + " " + strconv.FormatInt(at.Unix(), 10) + " " + name + "\n"
	}
	fetched := entry("812", now, "deb.debian.org_debian_dists_bookworm_main_binary-amd64_Packages")
	for name, test := range map[string]struct {
		listing string
		pending string
		stale   bool
	}{
		"never fetched":    {listing: "total 8\n" + entry("4096", now, ".") + entry("0", now, "lock"), stale: true},
		"a month ago":      {listing: entry("4096", now.Add(-40*24*time.Hour), ".") + fetched, stale: true},
		"yesterday":        {listing: entry("4096", now.Add(-24*time.Hour), ".") + fetched},
		"can't tell":       {listing: "ls: unrecognized option\n"},
		"updates do wait":  {listing: "total 0\n" + entry("4096", now, "."), pending: containerFixtureUpdate},
		"no usable answer": {},
	} {
		node := newFakeContainerNode(t)
		node.listing, node.pending = test.listing, test.pending
		node.updates.inspect(context.Background(), 105)
		inventory := &agentshost.ProxmoxLXCInventory{Containers: []agentshost.ProxmoxLXCContainer{{VMID: 105}}}
		node.updates.annotate(inventory)
		if got := inventory.Containers[0].PackageUpdates.StaleLists; got != test.stale {
			t.Errorf("%s: stale = %t", name, got)
		}
	}
}

func TestSlowContainerIsNotReportedAsBroken(t *testing.T) {
	node := newFakeContainerNode(t)
	node.hangs = true
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if snapshot := node.updates.manager(105).Snapshot(ctx, true); snapshot.Error != agentshost.APTInspectionTimedOut {
		t.Fatalf("error = %q", snapshot.Error)
	}
}

func TestSlowContainerIsAskedAgainSoonAndThenLessOften(t *testing.T) {
	node := newFakeContainerNode(t)
	manager := node.updates.manager(105)
	now := time.Now()
	manager.now = func() time.Time { return now }
	asks := func(after time.Duration) bool {
		now = now.Add(after)
		before := len(node.commands)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		manager.Snapshot(ctx, false)
		return len(node.commands) > before
	}
	node.hangs = true
	asks(0)
	for _, wait := range []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute, 30 * time.Minute} {
		if asks(wait - time.Second) {
			t.Fatalf("asked again before %s", wait)
		}
		if !asks(time.Second) {
			t.Fatalf("not asked again after %s", wait)
		}
	}
	node.hangs = false
	if !asks(packageUpdateCacheTTL) || asks(packageUpdateCacheTTL-time.Second) {
		t.Fatal("an answer stands for as long as any other")
	}
	node.hangs = true
	asks(time.Second)
	if !asks(packageUpdateSlowRetry) {
		t.Fatal("a machine that answered starts over")
	}
}

// Nothing seems to wait in a container whose lists were never fetched. When
// the node is too slow to look at the lists, that is not known to be good news.
func TestContainerIsNotUpToDateWhenItsListsCouldNotBeRead(t *testing.T) {
	node := newFakeContainerNode(t)
	node.hangsAt = " ls "
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	manager := node.updates.manager(105)
	if snapshot := manager.Snapshot(ctx, false); snapshot.Error != agentshost.APTInspectionTimedOut {
		t.Fatalf("error = %q", snapshot.Error)
	}

	node = newFakeContainerNode(t)
	node.noLists = true
	if snapshot := node.updates.manager(105).Snapshot(context.Background(), false); !snapshot.StaleLists || snapshot.Error != "" {
		t.Fatalf("without the directory: %+v", snapshot)
	}
}

func TestSlowPreflightDoesNotBlameThePackageManager(t *testing.T) {
	for _, slow := range []string{" -s ", "dpkg --audit"} {
		node := newFakeContainerNode(t)
		node.pending, node.hangsAt = containerFixtureUpdate, slow
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		feasible, reason := node.updates.preflight(ctx, containerUpdateRequest(105, scopedAPTUpgradeInventoryHash("lxc:105", node.pending)))
		cancel()
		if feasible || reason != agentexec.ActionRefusalPackagePreflightTimedOut {
			t.Errorf("slow at %q: feasible = %t, reason = %q", slow, feasible, reason)
		}
	}
	// It has seconds, so it starts only what it needs to decide.
	node := newFakeContainerNode(t)
	node.updates.preflight(context.Background(), containerUpdateRequest(105, scopedAPTUpgradeInventoryHash("lxc:105", "")))
	if len(node.commands) != 2 {
		t.Fatalf("ran %v", node.commands)
	}
}

// An install that stopped halfway leaves nothing waiting, as far as APT knows.
func TestContainerPackageUpdatesSayWhenAnInstallStoppedHalfway(t *testing.T) {
	node := newFakeContainerNode(t)
	node.listing = "drwxr-xr-x 3 0 0 812 " + strconv.FormatInt(time.Now().Unix(), 10) + " deb.debian.org_debian_dists_bookworm_main_binary-amd64_Packages\n"
	manager := node.updates.manager(105)
	now := time.Now()
	manager.now = func() time.Time { return now }
	look := func(after time.Duration) *agentshost.PackageUpdateStatus {
		now = now.Add(after)
		node.updates.inspect(context.Background(), 105)
		inventory := &agentshost.ProxmoxLXCInventory{Containers: []agentshost.ProxmoxLXCContainer{{VMID: 105}}}
		node.updates.annotate(inventory)
		return inventory.Containers[0].PackageUpdates
	}
	node.audit = "The following packages are only half configured:\n demo\n"
	if status := look(0); !status.NeedsRepair || status.PendingCount != 0 || status.Error != "" {
		t.Fatalf("status = %+v", status)
	}
	// Whoever repairs it doesn't have to wait for the usual half hour.
	node.audit = ""
	if status := look(packageUpdateSlowRetry); status.NeedsRepair {
		t.Fatalf("after the repair: %+v", status)
	}
	node.audit, node.hangsAt = "broken", "dpkg --audit"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	now = now.Add(packageUpdateCacheTTL)
	if snapshot := manager.Snapshot(ctx, false); snapshot.NeedsRepair {
		t.Fatal("claimed what it could not check")
	}
}

// Nothing else on the node can install packages while the result is checked.
func TestContainerPackageUpdateChecksAfterAnInstallEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := newFakeContainerNode(t)
		node.pending, node.hangsAfterInstall = containerFixtureUpdate, true
		started := time.Now()
		result := node.updates.apply(context.Background(), containerUpdateRequest(105, scopedAPTUpgradeInventoryHash("lxc:105", node.pending)))
		if took := time.Since(started); took > packageUpdateVerifyTimeout {
			t.Fatalf("the checks took %s", took)
		}
		if !result.MutationStarted || result.Verification == agentexec.HostUpdateVerificationVerified {
			t.Fatalf("result = %+v", result)
		}
	})
}
