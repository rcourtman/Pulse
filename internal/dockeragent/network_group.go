package dockeragent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	ct "github.com/moby/moby/api/types/container"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

type networkSlot struct {
	member                       docker.NetworkMember
	plan                         containerRecreatePlan
	imageID, backup, replacement string
	policy                       ct.RestartPolicy
}

type networkTransaction struct {
	agent           *Agent
	slots           []networkSlot
	journal         *os.File
	providerStarted string
	readback        []agentexec.DockerNetworkReadback
	mutated         bool
}

func (a *Agent) prepareNetworkSlot(ctx context.Context, in ct.InspectResponse, m docker.NetworkMember, upgrade bool) (networkSlot, error) {
	s := networkSlot{member: m, policy: in.HostConfig.RestartPolicy}
	old := a.inspectOldContainerImage(ctx, in.Image)
	if old == nil {
		return s, errors.New("original image unavailable")
	}
	plan, err := buildContainerRecreatePlanWithOldImage(in, old)
	if err != nil || len(plan.additionalNetworks) != 0 {
		return s, errors.New("unsupported network configuration")
	}
	s.plan = plan
	// Keep replacements from starting on their own during a partial change.
	s.plan.hostConfig.RestartPolicy = ct.RestartPolicy{Name: ct.RestartPolicyDisabled}
	if upgrade {
		if err := a.pullUpdateImage(ctx, m.Image, nil); err != nil {
			return s, errors.New("pull failed")
		}
	}
	image, _, err := a.docker.ImageInspectWithRaw(ctx, m.Image)
	if err != nil || image.ID == "" {
		return s, errors.New("cannot verify image")
	}
	s.imageID = image.ID
	if !upgrade {
		if s.imageID != in.Image {
			return s, errors.New("the local tag changed for a reconnect-only client")
		}
		return s, nil
	}
	for _, ref := range image.RepoDigests {
		repo, digest, _ := strings.Cut(ref, "@")
		if digest == m.Target && matchesImageReference(m.Image, repo) && image.ID != in.Image {
			return s, nil
		}
	}
	return s, errors.New("image no longer matches the reviewed update")
}

// The receipt store prevents replay. A separate write-ahead record survives
// a lost process and keeps further mutations out until recovery is verified.
// It contains only public review facts, backup names and immutable IDs.
func (tx *networkTransaction) record(step, id string) error {
	if err := json.NewEncoder(tx.journal).Encode([]string{step, id}); err != nil {
		return err
	}
	return tx.journal.Sync()
}

// The review hash includes live state and cannot be compared after a
// stop. Bind the configuration separately without persisting credentials.
type recoveryMember struct {
	Config string `json:"originalConfig"`
	Image  string `json:"replacementImage"`
}

func recoveryConfig(in ct.InspectResponse) (string, error) {
	mounts := slices.Clone(in.Mounts)
	slices.SortFunc(mounts, func(a, b ct.MountPoint) int { return strings.Compare(a.Destination, b.Destination) })
	data, err := json.Marshal([]any{in.ID, in.Image, in.Config, in.HostConfig, mounts})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data)), nil
}

func syncNetworkDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (a *Agent) TypedNetworkUpdate(ctx context.Context, req agentexec.DockerContainerUpdatePayload, stateDir string) (agentexec.DockerContainerUpdateOutcome, error) {
	var result agentexec.DockerContainerUpdateOutcome
	before, err := a.reviewedGroup(ctx, req)
	if err != nil {
		return result, err
	}
	if stateDir == "" {
		return result, errors.New("safe group update storage unavailable")
	}
	tx := networkTransaction{agent: a}
	for i, m := range req.Network.Group.Members {
		slot, err := a.prepareNetworkSlot(ctx, before[i], m, req.Network.Upgrades(m))
		if err != nil {
			return result, fmt.Errorf("%s: %w", m.Name, err)
		}
		slot.backup = m.Name + backupContainerMarker + req.RequestDigest[7:23]
		tx.slots = append(tx.slots, slot)
	}
	if _, err := a.reviewedGroup(ctx, req); err != nil {
		return result, err
	}
	release, ok := a.holdSelfUpdate()
	if !ok {
		return result, errAgentUpdatingItself
	}
	defer release()
	path := filepath.Join(stateDir, docker.NetworkJournal)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return result, errors.New("cannot reserve group recovery record. Check for an interrupted update")
	}
	tx.journal = f
	if err := lockNetworkJournal(f); err != nil {
		_ = f.Close()
		return result, errors.New("cannot lock group recovery record")
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
			_ = syncNetworkDirectory(stateDir)
		}
		_ = f.Close()
	}()
	manifest := make([]recoveryMember, len(before))
	for i, in := range before {
		hash, err := recoveryConfig(in)
		if err != nil {
			return result, errors.New("cannot bind original configuration")
		}
		manifest[i] = recoveryMember{Config: hash, Image: tx.slots[i].imageID}
	}
	enc := json.NewEncoder(f)
	if err := enc.Encode(req); err != nil || enc.Encode(manifest) != nil || f.Sync() != nil || syncNetworkDirectory(stateDir) != nil {
		return result, errors.New("cannot save group recovery record")
	}
	root := &tx.slots[0]
	result.ContainerName = root.member.Name
	result.OldContainerID = root.member.ID
	result.OldImageDigest = root.member.ImageID
	if err := tx.replace(ctx); err != nil {
		if !tx.mutated {
			return result, err
		}
		result.Error = err.Error()
		result.RollbackAttempted = true
		recoveryBudget := 5 * time.Minute
		for _, in := range before {
			if in.State.Running && slowByparrStart(in.Config) {
				recoveryBudget += 15 * time.Minute
				break
			}
		}
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), recoveryBudget)
		defer cancel()
		if restoreErr := tx.restore(recovery); restoreErr != nil {
			keep = true
			// Stop any reviewed clients left up by partial recovery. Never
			// infer success if the daemon cannot confirm their state.
			stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer stopCancel()
			if !tx.stopClients(stopCtx) {
				result.Error += ". Could not confirm that all clients stopped"
			}
			result.Error += ". Recovery incomplete. " + restoreErr.Error() + ". Check docker-network-update.json in the agent state directory. Verify the original VPN and each network attachment before starting clients."
		} else {
			result.RolledBack = true
			result.NetworkResults = tx.readback
		}
		return result, nil
	}
	result.Success = true
	result.NetworkResults = tx.readback
	result.NewContainerID = root.replacement
	result.NewImageDigest = root.imageID
	result.BackupCreated = true
	result.BackupContainer = root.backup
	// Remove only stopped originals, clients first, after a fresh group check.
	// A cleanup failure keeps the restore point, never force-remove a container.
	a.runAsync(func(clean context.Context) {
		if !a.waitForAsyncDelay(5*time.Minute) || tx.verify(clean, false) != nil {
			return
		}
		for i := len(tx.slots) - 1; i >= 0; i-- {
			s := tx.slots[i]
			if !a.backupReadyForRemoval(clean, s.member.ID, s.backup, before[i].State.StartedAt) {
				return
			}
			if err := a.docker.ContainerRemove(clean, s.member.ID, dockerContainerRemoveOptions{}); err != nil {
				return
			}
		}
	})
	return result, nil
}

func (tx *networkTransaction) replace(ctx context.Context) error {
	members := make([]docker.NetworkMember, len(tx.slots))
	for i := range tx.slots {
		members[i] = tx.slots[i].member
	}
	d := tx.agent.docker
	for i := len(tx.slots) - 1; i >= 0; i-- {
		s := &tx.slots[i]
		if i == 0 {
			if err := tx.checkStoppedClients(ctx); err != nil {
				return err
			}
		}
		in, err := tx.inspect(ctx, i, true)
		if err != nil {
			return err
		}
		current, err := networkMember(in, s.member.Target)
		if err != nil || current != s.member {
			return fmt.Errorf("%s changed during the update", s.member.Name)
		}
		if err := tx.record("backup", s.member.ID); err != nil {
			return errors.New("cannot record backup")
		}
		if err := checkNetworkOwnership("/", members); err != nil {
			return err
		}
		tx.mutated = true
		if s.member.Running {
			timeout := 30
			// Docker finishes a stop whose caller went away. Wait for it, or
			// recovery would find the container running and leave it to stop.
			stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dockerUpdateCallTimeout)
			err := d.ContainerStop(stopCtx, s.member.ID, dockerContainerStopOptions{Timeout: &timeout})
			cancel()
			if err != nil {
				return fmt.Errorf("could not stop %s", s.member.Name)
			}
		}
		if err := checkNetworkOwnership("/", members); err != nil {
			return err
		}
		if d.ContainerRename(ctx, s.member.ID, s.backup) != nil {
			return fmt.Errorf("could not back up %s", s.member.Name)
		}
	}
	for i := range tx.slots {
		s := &tx.slots[i]
		if i > 0 {
			s.plan.hostConfig.NetworkMode = ct.NetworkMode("container:" + tx.slots[0].replacement)
		}
		if err := tx.record("create", s.member.Name); err != nil {
			return errors.New("cannot record replacement")
		}
		if err := checkNetworkOwnership("/", members); err != nil {
			return err
		}
		created, err := d.ContainerCreate(ctx, s.plan.config, s.plan.hostConfig, s.plan.networkingConfig, nil, s.member.Name)
		if err != nil || created.ID == "" {
			return fmt.Errorf("could not create %s", s.member.Name)
		}
		s.replacement = created.ID
		if err := tx.record("created", created.ID); err != nil {
			return errors.New("cannot record replacement identity")
		}
		if err := tx.activate(ctx, i, false); err != nil {
			return err
		}
	}
	if err := tx.verify(ctx, false); err != nil {
		return err
	}
	for _, s := range tx.slots {
		if s.policy.IsNone() {
			continue
		}
		if err := tx.record("policy", s.replacement); err != nil {
			return errors.New("cannot record restart policy change")
		}
		if err := d.SetContainerRestartPolicy(ctx, s.replacement, s.policy); err != nil {
			return fmt.Errorf("failed to restore restart policy for %s", s.member.Name)
		}
	}
	if err := tx.stableReadback(ctx, false); err != nil {
		return err
	}
	return checkNetworkOwnership("/", members)
}

func (tx *networkTransaction) checkStoppedClients(ctx context.Context) error {
	d := tx.agent.docker
	root := tx.slots[0].member
	users, err := d.ContainerList(ctx, dockerContainerListOptions{All: true})
	if err != nil {
		return errors.New("cannot recheck clients")
	}
	deps := make(docker.NetworkDependents)
	for _, item := range users {
		if len(item.Names) == 0 {
			return errors.New("incomplete membership")
		}
		deps.Add(item.ID, listedContainerName(item.Names), item.HostConfig.NetworkMode)
	}
	if len(deps.For(root.ID, root.Name)) != len(tx.slots)-1 {
		return errors.New("client membership changed")
	}
	for _, s := range tx.slots[1:] {
		in, err := d.ContainerInspect(ctx, s.member.ID)
		if err != nil || in.State == nil || in.State.Running || in.HostConfig == nil || !s.matchesClient(in.HostConfig, true) || in.Name != "/"+s.backup || string(in.HostConfig.NetworkMode) != "container:"+root.ID || len(deps.For(s.member.ID, s.backup)) != 0 || len(deps.For(s.member.ID, s.member.Name)) != 0 {
			return errors.New("client state changed")
		}
	}
	return nil
}

// Replacement policies stay disabled until all members have been verified.
// The runtime, unlike the restart policy, must be present even during creation.
func (s networkSlot) matchesClient(h *ct.HostConfig, original bool) bool {
	if s.member.StartupRuntime != "" && h.Runtime != s.member.StartupRuntime {
		return false
	}
	return h.RestartPolicy == s.policy || !original && containerRestartPolicyName(h) == "no"
}

func (s networkSlot) identity(original bool) (string, string) {
	if original {
		return s.member.ID, s.member.ImageID
	}
	return s.replacement, s.imageID
}

func (tx *networkTransaction) inspect(ctx context.Context, i int, original bool) (ct.InspectResponse, error) {
	s := tx.slots[i]
	id, image := s.identity(original)
	in, err := tx.agent.docker.ContainerInspect(ctx, id)
	if err != nil || in.ID != id || in.Name != "/"+s.member.Name || in.Image != image || in.State == nil || in.HostConfig == nil || in.State.Restarting || in.State.Paused || in.State.Dead {
		return in, fmt.Errorf("cannot verify %s", s.member.Name)
	}
	provider, _ := tx.slots[0].identity(original)
	if i == 0 && (!docker.GluetunProvider(in) || tx.providerStarted != "" && in.State.StartedAt != tx.providerStarted) || i != 0 && (string(in.HostConfig.NetworkMode) != "container:"+provider || !s.matchesClient(in.HostConfig, original)) {
		return in, fmt.Errorf("network verification failed for %s", s.member.Name)
	}
	return in, nil
}

func (tx *networkTransaction) ready(ctx context.Context, i int, original bool) error {
	_, err := tx.observe(ctx, i, original)
	return err
}

func (tx *networkTransaction) observe(ctx context.Context, i int, original bool) (agentexec.DockerNetworkReadback, error) {
	var seen agentexec.DockerNetworkReadback
	in, err := tx.inspect(ctx, i, original)
	if err != nil {
		return seen, err
	}
	m := tx.slots[i].member
	if in.State.Running != m.Running || m.Running && (i == 0 && in.State.Health == nil || !networkReady(in)) {
		return seen, fmt.Errorf("%s is not ready", m.Name)
	}
	seen.OriginalID = m.ID
	seen.ContainerID = in.ID
	seen.ImageID = in.Image
	seen.Running = in.State.Running
	if i != 0 {
		seen.ProviderID = strings.TrimPrefix(string(in.HostConfig.NetworkMode), "container:")
	}
	if m.Running && in.State.Health != nil {
		seen.Health = string(in.State.Health.Status)
	}
	return seen, nil
}

func (tx *networkTransaction) checkTunnel(ctx context.Context, original bool, clients ...int) error {
	root, err := tx.inspect(ctx, 0, original)
	if err != nil {
		return err
	}
	if !tx.agent.liveTunnel(ctx, root, clients...) {
		return errors.New("could not confirm traffic through the VPN")
	}
	return nil
}

func (tx *networkTransaction) activate(ctx context.Context, i int, original bool) error {
	in, err := tx.inspect(ctx, i, original)
	if err != nil {
		return err
	}
	m := tx.slots[i].member
	if !m.Running {
		return tx.ready(ctx, i, original)
	}
	if i != 0 {
		if err := tx.checkTunnel(ctx, original); err != nil {
			return err
		}
	}
	if !in.State.Running {
		if err := tx.record("start", in.ID); err != nil && !original {
			return errors.New("cannot record container start")
		}
		if tx.agent.docker.ContainerStart(ctx, in.ID, dockerContainerStartOptions{}) != nil {
			return fmt.Errorf("could not start %s", m.Name)
		}
	}
	wait, cancel := context.WithTimeout(ctx, readinessTimeout(in))
	defer cancel()
	nextProbe := time.Now().Add(15 * time.Second)
	for {
		if i != 0 {
			if err := tx.ready(wait, 0, original); err != nil {
				return err
			}
			if !time.Now().Before(nextProbe) {
				if err := tx.checkTunnel(wait, original); err != nil {
					return err
				}
				nextProbe = time.Now().Add(15 * time.Second)
			}
		}
		now, err := tx.inspect(wait, i, original)
		if err != nil {
			return err
		}
		if !now.State.Running || now.State.Health == nil || now.State.Health.Status != ct.Starting {
			if i == 0 {
				if now.State.StartedAt == "" {
					return errors.New("cannot verify VPN start time")
				}
				tx.providerStarted = now.State.StartedAt
			}
			return tx.ready(wait, i, original)
		}
		select {
		case <-wait.Done():
			return fmt.Errorf("%s health check timed out", m.Name)
		case <-time.After(time.Second):
		}
	}
}

func (tx *networkTransaction) verify(ctx context.Context, original bool) error {
	for i := range tx.slots {
		if err := tx.ready(ctx, i, original); err != nil {
			return err
		}
	}
	return tx.checkTunnel(ctx, original)
}

func (tx *networkTransaction) stop(ctx context.Context, id string) bool {
	d := tx.agent.docker
	in, err := d.ContainerInspect(ctx, id)
	if err != nil || in.ID != id || in.State == nil {
		return false
	}
	if !in.State.Running && !in.State.Restarting {
		return true
	}
	timeout := 10
	return d.ContainerStop(ctx, id, dockerContainerStopOptions{Timeout: &timeout}) == nil
}

func (tx *networkTransaction) stopClients(ctx context.Context) bool {
	ok := true
	for _, slot := range tx.slots[1:] {
		if slot.replacement != "" && !tx.stop(ctx, slot.replacement) {
			ok = false
		}
		if !tx.stop(ctx, slot.member.ID) {
			ok = false
		}
	}
	return ok
}

func (tx *networkTransaction) restore(ctx context.Context) error {
	d := tx.agent.docker
	tx.providerStarted = ""
	if err := tx.record("recover", tx.slots[0].member.ID); err != nil && !tx.mutated {
		return err
	}
	// Never take down a provider while a replacement client might still run.
	for i := len(tx.slots) - 1; i >= 0; i-- {
		s := tx.slots[i]
		if s.replacement != "" {
			if !tx.stop(ctx, s.replacement) {
				return fmt.Errorf("cannot stop replacement %s", s.member.Name)
			}
			if err := d.ContainerRemove(ctx, s.replacement, dockerContainerRemoveOptions{}); err != nil {
				return fmt.Errorf("check replacement %s", s.member.Name)
			}
			tx.slots[i].replacement = ""
		}
	}
	for _, s := range tx.slots {
		in, err := d.ContainerInspect(ctx, s.member.ID)
		if err != nil || in.ID != s.member.ID {
			return fmt.Errorf("cannot identify original %s", s.member.Name)
		}
		if in.Name == "/"+s.backup {
			if d.ContainerRename(ctx, s.member.ID, s.member.Name) != nil {
				return fmt.Errorf("restore the name of %s", s.member.Name)
			}
		} else if in.Name != "/"+s.member.Name {
			return fmt.Errorf("name changed for %s", s.member.Name)
		}
	}
	// Restore names even if the original provider cannot start.
	for i := range tx.slots {
		if err := tx.activate(ctx, i, true); err != nil {
			return err
		}
	}
	return tx.stableReadback(ctx, true)
}

// Catch quick exits even on clients with no healthcheck. A provider restart
// invalidates namespace sharing, even if it has already become healthy again.
func (tx *networkTransaction) stableReadback(ctx context.Context, original bool) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
	}
	if tx.slots[1].member.StartupRuntime != "" && !tx.agent.gluetunRuntimeAvailable(ctx) {
		return errors.New("Gluetun startup runtime changed")
	}
	var results []agentexec.DockerNetworkReadback
	var clients []int
	for i := range tx.slots {
		seen, err := tx.observe(ctx, i, original)
		if err != nil {
			return err
		}
		in, err := tx.inspect(ctx, i, original)
		if err != nil {
			return err
		}
		if in.HostConfig.RestartPolicy != tx.slots[i].policy {
			return fmt.Errorf("restart policy changed for %s", tx.slots[i].member.Name)
		}
		if i > 0 && seen.Running {
			clients = append(clients, in.State.Pid)
		}
		results = append(results, seen)
	}
	if err := tx.checkTunnel(ctx, original, clients...); err != nil {
		return err
	}
	tx.readback = results
	return nil
}
