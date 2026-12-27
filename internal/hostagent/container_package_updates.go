package hostagent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
)

// containerInspectionTimeout bounds one container, so that a slow one can't
// use up the time of the others. Starting a command in a container takes a
// second, but many times that on a busy node.
const containerInspectionTimeout = time.Minute

// APT's messages are read, so it must not translate them.
var containerPackageCommands = [][]string{
	append([]string{"env", "LC_ALL=C", "apt-get"}, aptSimulateArgs...),
	append([]string{"env", "LC_ALL=C", "apt-get"}, aptUpdateArgs...),
	append([]string{"env", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive", "APT_LISTCHANGES_FRONTEND=none", "NEEDRESTART_MODE=a", "apt-get"}, aptInstallArgs...),
	{"dpkg", "--audit"},
	{"cat", "/etc/os-release"},
	{"ls", "-lan", "--time-style=+%s", aptListsDir},
	containerRestartCommand,
}

// containerRestartCommand names each of the two files that is there, also an
// empty one.
var containerRestartCommand = []string{"head", "-v", "-c", "8192", "/run/reboot-required", "/run/reboot-required.pkgs"}

// containerNeedsRestart reads which packages asked for a restart. A container
// runs the node's kernel, so a kernel in that list asks for nothing here.
func containerNeedsRestart(output string) bool {
	_, listed, found := strings.Cut(output, "==> /run/reboot-required.pkgs <==")
	packages := strings.Fields(listed)
	if !found || len(packages) == 0 {
		return strings.Contains(output, "==> /run/reboot-required <==")
	}
	return slices.ContainsFunc(packages, func(name string) bool {
		return !strings.HasPrefix(name, "linux-") && !strings.HasPrefix(name, "pve-kernel") &&
			!strings.HasPrefix(name, "proxmox-kernel") && !strings.HasSuffix(name, "-microcode")
	})
}

// isContainerPackageInvocation accepts `pct exec <vmid> -- ` followed by one of
// the fixed package commands, and nothing else.
func isContainerPackageInvocation(name string, args []string) bool {
	if name != "pct" || len(args) < 4 || args[0] != "exec" || !isPositiveDecimalID(args[1]) || args[2] != "--" {
		return false
	}
	return slices.ContainsFunc(containerPackageCommands, func(command []string) bool { return slices.Equal(command, args[3:]) })
}

// containerPackageUpdates checks and installs the package updates of the LXC
// containers on this Proxmox node from outside, so that nothing has to be
// installed in them. It exists only where this machine allows both APT checks
// and commands, and each container has a packageUpdateManager of its own.
type containerPackageUpdates struct {
	typed       *collectorTypedActions
	maintenance *sync.RWMutex
	logger      zerolog.Logger
	readConfig  func(vmid int) ([]byte, error)
	// lease is the host's. Holding it keeps an inspection from waiting behind
	// an install, and package work on this machine to one thing at a time.
	lease *packageManagerLease

	mu       sync.Mutex
	managers map[int]*packageUpdateManager

	inspecting sync.Mutex
	latestMu   sync.Mutex
	latest     map[int]agentexec.HostPackageUpdateSnapshot
}

func newContainerPackageUpdates(typed *collectorTypedActions, lease *packageManagerLease, maintenance *sync.RWMutex, logger zerolog.Logger) *containerPackageUpdates {
	return &containerPackageUpdates{
		typed: typed, lease: lease, maintenance: maintenance, logger: logger,
		readConfig: func(vmid int) ([]byte, error) {
			return os.ReadFile(filepath.Join(proxmoxLXCConfigDir, strconv.Itoa(vmid)+".conf"))
		},
		managers: make(map[int]*packageUpdateManager),
		latest:   make(map[int]agentexec.HostPackageUpdateSnapshot),
	}
}

// available says whether this machine is a Proxmox node whose containment is
// ready.
func (c *containerPackageUpdates) available() bool {
	return c != nil && c.typed != nil && c.typed.hasGuests() && c.typed.isReady()
}

// needsService says whether this node's containers are left out because the
// agent doesn't run as the service its commands are bound to.
func (c *containerPackageUpdates) needsService() bool {
	if c == nil || c.typed == nil || !c.typed.hasGuests() {
		return false
	}
	ready, unavailable := c.typed.state()
	return !ready && unavailable == agentexec.ProxmoxGuestStartUnavailableNotSystemdService
}

func (c *containerPackageUpdates) usesAPT(vmid int) bool {
	raw, err := c.readConfig(vmid)
	return err == nil && proxmoxLXCUsesAPT(string(raw))
}

// manager returns a container's manager, or nil when the container isn't on
// this node or its system doesn't use APT.
func (c *containerPackageUpdates) manager(vmid int) *packageUpdateManager {
	if !c.available() {
		return nil
	}
	if !c.usesAPT(vmid) {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if manager := c.managers[vmid]; manager != nil {
		return manager
	}
	id := strconv.Itoa(vmid)
	manager := newPackageUpdateManager("linux", newPackageManagerLease())
	manager.scope = "lxc:" + id
	manager.maintenance = c.maintenance
	manager.logger = c.logger.With().Int("container", vmid).Logger()
	manager.lookPath = func(name string) (string, error) { return name, nil }
	// The files of the node say nothing about the container.
	manager.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	manager.restartNeeded = func(ctx context.Context) (bool, bool) {
		result := manager.run(ctx, nil, containerRestartCommand[0], containerRestartCommand[1:]...)
		// head answers 1 when one of the files is not there.
		if result.exitCode != 0 && result.exitCode != 1 {
			return false, false
		}
		return containerNeedsRestart(result.stdout), true
	}
	manager.run = func(ctx context.Context, env []string, name string, args ...string) packageUpdateCommandResult {
		if name == "apt-get" {
			env = append([]string{"LC_ALL=C"}, env...)
		}
		command := append([]string{"exec", id, "--"}, containerEnvironment(env)...)
		command = append(append(command, name), args...)
		return packageCommandResult(c.typed.runCommand(ctx, nil, typedActionCatalogContainerPackage, "pct", command...))
	}
	// Proxmox knows only which family the system belongs to, not its version.
	manager.osRelease = func(ctx context.Context) (string, string) {
		result := manager.run(ctx, nil, "cat", "/etc/os-release")
		if result.err != nil || result.exitCode != 0 {
			return "", ""
		}
		return parseOSRelease(result.stdout)
	}
	manager.needsRepair = func(ctx context.Context) bool {
		checked, healthy := manager.checkPackageManagerHealth(ctx)
		return checked && !healthy
	}
	manager.staleLists = func(ctx context.Context, now time.Time) (bool, error) {
		result := manager.run(ctx, nil, "ls", "-lan", "--time-style=+%s", aptListsDir)
		switch {
		case result.exitCode == 2:
			// What ls answers when the directory itself is not there.
			return true, nil
		case result.err != nil:
			return false, result.err
		case result.exitCode != 0:
			return false, fmt.Errorf("listing the package lists: exit code %d", result.exitCode)
		}
		return aptListingStale(result.stdout, now), nil
	}
	c.managers[vmid] = manager
	return manager
}

func containerEnvironment(env []string) []string {
	if len(env) == 0 {
		return nil
	}
	return append([]string{"env"}, env...)
}

// proxmoxLXCUsesAPT reads what kind of system Proxmox manages the container as.
func proxmoxLXCUsesAPT(config string) bool {
	for line := range strings.Lines(config) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			return false
		}
		if value, found := strings.CutPrefix(line, "ostype:"); found {
			switch strings.TrimSpace(value) {
			case "debian", "devuan", "ubuntu":
				return true
			}
			return false
		}
	}
	return false
}

// parseOSRelease reads the ID and version of a system. The file is data from
// inside a container, so anything but a plain word is left out.
func parseOSRelease(content string) (id, version string) {
	value := func(raw string) string {
		raw = strings.Trim(strings.TrimSpace(raw), `"'`)
		if len(raw) > 32 || strings.ContainsFunc(raw, func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.' && r != '-' && r != '_'
		}) {
			return ""
		}
		return raw
	}
	for line := range strings.Lines(content) {
		if raw, found := strings.CutPrefix(line, "ID="); found {
			id = value(raw)
		} else if raw, found := strings.CutPrefix(line, "VERSION_ID="); found {
			version = value(raw)
		}
	}
	return id, version
}

// refresh inspects the running containers in the background, one at a time.
// Each one's result is kept for as long as the host's own.
func (c *containerPackageUpdates) refresh(ctx context.Context, running []agentshost.ProxmoxLXCContainer) {
	if !c.available() || len(running) == 0 || !c.inspecting.TryLock() {
		return
	}
	vmids := make([]int, len(running))
	for i, container := range running {
		vmids[i] = container.VMID
	}
	go func() {
		defer c.inspecting.Unlock()
		for _, vmid := range vmids {
			if ctx.Err() != nil {
				return
			}
			c.inspect(ctx, vmid)
		}
	}()
}

func (c *containerPackageUpdates) inspect(ctx context.Context, vmid int) {
	manager := c.manager(vmid)
	if manager == nil {
		c.latestMu.Lock()
		delete(c.latest, vmid)
		c.latestMu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(ctx, containerInspectionTimeout)
	defer cancel()
	release, err := c.lease.acquire(ctx)
	if err != nil {
		return
	}
	defer release()
	snapshot := manager.Snapshot(ctx, false)
	c.latestMu.Lock()
	c.latest[vmid] = snapshot
	c.latestMu.Unlock()
}

// annotate adds the latest results to the containers of a report. Where the
// agent can't look into any container, each one it would have checked says so.
func (c *containerPackageUpdates) annotate(inventory *agentshost.ProxmoxLXCInventory) {
	if inventory == nil {
		return
	}
	if c.needsService() {
		for i := range inventory.Containers {
			if c.usesAPT(inventory.Containers[i].VMID) {
				inventory.Containers[i].PackageUpdates = &agentshost.PackageUpdateStatus{
					Supported: true, Manager: "apt", CheckedAt: time.Now().UTC(),
					Error: agentshost.APTInspectionNeedsService,
				}
			}
		}
		return
	}
	if !c.available() {
		return
	}
	c.latestMu.Lock()
	defer c.latestMu.Unlock()
	for i := range inventory.Containers {
		if snapshot, found := c.latest[inventory.Containers[i].VMID]; found {
			inventory.Containers[i].PackageUpdates = packageUpdateStatusFromSnapshot(snapshot)
		}
	}
}

func (c *containerPackageUpdates) preflight(ctx context.Context, req agentexec.HostUpdatePayload) (bool, string) {
	manager := c.manager(req.ContainerVMID)
	if manager == nil {
		return false, agentexec.ActionRefusalCapabilityUnavailable
	}
	release, err := c.lease.acquire(ctx)
	if err != nil {
		return false, agentexec.ActionRefusalPackageManagerBusy
	}
	defer release()
	return manager.Preflight(ctx, req)
}

func (c *containerPackageUpdates) apply(ctx context.Context, req agentexec.HostUpdatePayload) agentexec.HostUpdateResultPayload {
	refuse := func(reason, message string) agentexec.HostUpdateResultPayload {
		return agentexec.HostUpdateResultPayload{
			RequestID: strings.TrimSpace(req.RequestID), ActionID: strings.TrimSpace(req.ActionID),
			ExecutionPhase: agentexec.HostUpdatePhasePreflight, Verification: agentexec.HostUpdateVerificationInconclusive,
			ReasonCode: reason, Error: message,
		}
	}
	manager := c.manager(req.ContainerVMID)
	if manager == nil {
		return refuse(agentexec.ActionRefusalCapabilityUnavailable, "package updates are not supported for this container")
	}
	release, err := c.lease.acquire(ctx)
	if err != nil {
		return refuse(agentexec.ActionRefusalPackageManagerBusy, "package manager lease unavailable")
	}
	defer release()
	result := manager.Apply(ctx, req)
	c.latestMu.Lock()
	c.latest[req.ContainerVMID] = result.After
	c.latestMu.Unlock()
	return result
}
