//go:build linux && !release

package dockeragent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/moby/moby/client"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"github.com/rs/zerolog"
	"golang.org/x/sys/unix"
)

type recoveryPlan struct {
	req       agentexec.DockerContainerUpdatePayload
	manifest  []recoveryMember
	created   map[string]string
	restoring bool
}

const maxRecoverySize = 1 << 20

func recoveryID(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// Never guess a replacement ID from a name. In particular, a crash between
// Docker create and recording its result requires manual inspection if that
// name is now occupied.
func readRecovery(data []byte) (*recoveryPlan, error) {
	bad := errors.New("incomplete or unsupported recovery record. Inspect the original and replacement IDs manually")
	if len(data) == 0 || len(data) > maxRecoverySize || data[len(data)-1] != '\n' {
		return nil, bad
	}
	p := &recoveryPlan{created: map[string]string{}}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&p.req) != nil || p.req.Network == nil || agentexec.ValidateDockerContainerUpdatePayload(&p.req) != nil {
		return nil, bad
	}
	members := p.req.Network.Group.Members
	if dec.Decode(&p.manifest) != nil || len(p.manifest) != len(members) {
		return nil, bad
	}
	ids := map[string]bool{}
	for i, m := range members {
		r := p.manifest[i]
		if !strings.HasPrefix(r.Config, "sha256:") || !recoveryID(strings.TrimPrefix(r.Config, "sha256:")) || !strings.HasPrefix(r.Image, "sha256:") || !recoveryID(strings.TrimPrefix(r.Image, "sha256:")) || p.req.Network.Upgrades(m) == (m.ImageID == r.Image) {
			return nil, bad
		}
		ids[m.ID] = true
	}
	pending := ""
	for {
		var entry []string
		err := dec.Decode(&entry)
		if err == io.EOF {
			return p, nil
		}
		if err != nil || len(entry) != 2 {
			return nil, bad
		}
		id := entry[1]
		switch entry[0] {
		case "create":
			if pending != "" || p.restoring || len(p.created) >= len(members) || members[len(p.created)].Name != id {
				return nil, bad
			}
			pending = id
		case "created":
			if pending == "" || p.restoring || ids[id] || !recoveryID(id) {
				return nil, bad
			}
			p.created[pending] = id
			ids[id] = true
			pending = ""
		case "recover":
			if id != p.req.ContainerID {
				return nil, bad
			}
			p.restoring = true
		case "backup", "policy", "start":
			if !ids[id] {
				return nil, bad
			}
		default:
			return nil, bad
		}
	}
}

// Rebuild the existing rollback transaction from immutable identities, never
// from a registry tag or a new create request. Do all checks before stopping
// any replacement. The fingerprint invalidates a stale operator review.
func (p *recoveryPlan) inspect(ctx context.Context, a *Agent) (*networkTransaction, string, error) {
	rows, err := a.docker.ContainerList(ctx, dockerContainerListOptions{All: true})
	if err != nil {
		return nil, "", err
	}
	names := map[string]string{}
	listed := map[string]bool{}
	deps := make(docker.NetworkDependents)
	for _, row := range rows {
		if row.ID == "" || len(row.Names) == 0 || listed[row.ID] {
			return nil, "", errors.New("incomplete container inventory")
		}
		name := strings.TrimPrefix(row.Names[0], "/")
		if names[name] != "" {
			return nil, "", errors.New("ambiguous container inventory")
		}
		listed[row.ID] = true
		names[name] = row.ID
		deps.Add(row.ID, name, row.HostConfig.NetworkMode)
	}
	tx := &networkTransaction{agent: a}
	fingerprint := sha256.New()
	fmt.Fprintln(fingerprint, p.req.RequestDigest)
	members := p.req.Network.Group.Members
	if members[1].StartupRuntime != docker.GluetunRuntime || !a.gluetunRuntimeAvailable(ctx) {
		return nil, "", errors.New("restore the enrolled client runtime first")
	}
	originals := map[string]bool{}
	replacements := map[string]bool{}
	for i, m := range members {
		s := networkSlot{member: m, backup: m.Name + backupContainerMarker + p.req.RequestDigest[7:23], replacement: p.created[m.Name], imageID: p.manifest[i].Image}
		if s.replacement != "" && !listed[s.replacement] && p.restoring {
			s.replacement = ""
		}
		in, err := a.docker.ContainerInspect(ctx, m.ID)
		if err != nil || !listed[m.ID] || in.ID != m.ID || in.Image != m.ImageID || in.Config == nil || in.HostConfig == nil || in.State == nil || in.State.Paused || in.State.Restarting || in.State.Dead || (!m.Running && in.State.Running) {
			return nil, "", fmt.Errorf("cannot verify original %s", m.Name)
		}
		h, err := recoveryConfig(in)
		if err != nil || h != p.manifest[i].Config || containerRestartPolicyName(in.HostConfig) != m.RestartPolicy ||
			i == 0 && !docker.GluetunProvider(in) || i > 0 && (in.HostConfig.Runtime != m.StartupRuntime || string(in.HostConfig.NetworkMode) != "container:"+p.req.ContainerID) {
			return nil, "", fmt.Errorf("original configuration changed for %s", m.Name)
		}
		s.policy = in.HostConfig.RestartPolicy
		if in.Name == "/"+s.backup {
			if names[s.backup] != m.ID || names[m.Name] != s.replacement || in.State.Running {
				return nil, "", fmt.Errorf("unsafe backup or occupied name for %s", m.Name)
			}
		} else if in.Name != "/"+m.Name || names[m.Name] != m.ID || names[s.backup] != "" || s.replacement != "" {
			return nil, "", fmt.Errorf("unexpected identity for %s", m.Name)
		}
		originals[strings.TrimPrefix(in.Name, "/")] = true
		fmt.Fprintln(fingerprint, in.ID, in.Name, in.State.Running, in.State.StartedAt, in.State.FinishedAt)
		tx.slots = append(tx.slots, s)
		if s.replacement != "" {
			replacement, err := tx.inspect(ctx, i, false)
			if err != nil || !listed[s.replacement] || !s.matchesClient(replacement.HostConfig, false) || (!m.Running && replacement.State.Running) {
				return nil, "", fmt.Errorf("cannot verify replacement %s", m.Name)
			}
			replacements[m.Name] = true
			fmt.Fprintln(fingerprint, replacement.ID, replacement.State.Running, replacement.State.StartedAt, replacement.State.FinishedAt)
		}
	}
	for i, s := range tx.slots {
		for _, ref := range []struct {
			id, name string
			users    map[string]bool
		}{
			{s.member.ID, s.backup, originals}, {s.member.ID, s.member.Name, originals}, {s.replacement, s.member.Name, replacements},
		} {
			if ref.id == "" {
				continue
			}
			for _, n := range deps.For(ref.id, ref.name) {
				if i != 0 || !ref.users[n] {
					return nil, "", fmt.Errorf("unexpected network user of %s", s.member.Name)
				}
			}
		}
	}
	return tx, fmt.Sprintf("%x", fingerprint.Sum(nil)), nil
}

// RecoverGluetun is available only to a local administrator in a development
// build. With no confirmation it only prints the operation and review token.
func RecoverGluetun(ctx context.Context, dir, confirm string, out io.Writer) error {
	if !featurerelease.DockerNetworkUpdate() || os.Geteuid() != 0 || !filepath.IsAbs(dir) {
		return errors.New("use a development build as root with an absolute agent state directory")
	}
	path := filepath.Join(dir, docker.NetworkJournal)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if lockNetworkJournal(f) != nil {
		return errors.New("an update or recovery is active")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("expected a private root-owned recovery record")
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(current, info) {
		return errors.New("recovery record changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRecoverySize+1))
	if err != nil {
		return err
	}
	p, err := readRecovery(data)
	if err != nil {
		return err
	}
	d, err := newMobyDockerClient(client.WithHost("unix:///var/run/docker.sock"), client.WithAPIVersionNegotiation())
	if err != nil {
		return err
	}
	defer d.Close()
	a := &Agent{runtime: RuntimeDocker, docker: newSwappableDockerClient(d), logger: zerolog.Nop()}
	tx, token, err := p.inspect(ctx, a)
	if err != nil {
		return err
	}
	if confirm == "" {
		fmt.Fprintln(out, "Restoring may interrupt these services. Listed replacements will be removed. Volume changes cannot be undone.")
		for _, s := range tx.slots {
			state := "leave stopped"
			if s.member.Running {
				state = "restore running"
			}
			fmt.Fprintf(out, "%s  %s  original %s", s.member.Name, state, s.member.ID)
			if s.replacement != "" {
				fmt.Fprint(out, "  remove ", s.replacement)
			}
			fmt.Fprintln(out)
		}
		fmt.Fprintln(out, "To confirm, repeat with --restore", token)
		return nil
	}
	if confirm != token {
		return errors.New("recovery review changed. Inspect again")
	}
	archive := path + ".recovered-" + p.req.RequestDigest[7:]
	if _, err := os.Lstat(archive); !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot reserve recovery archive")
	}
	if err := checkNetworkOwnership("/", p.req.Network.Group.Members); err != nil {
		return err
	}
	tx.journal = f
	if err := tx.restore(ctx); err != nil {
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if !tx.stopClients(stop) {
			return fmt.Errorf("cannot confirm all clients stopped, record retained: %w", err)
		}
		return fmt.Errorf("recovery incomplete, record retained: %w", err)
	}
	p.restoring = true
	if _, _, err := p.inspect(ctx, a); err != nil {
		return err
	}
	if current, err := os.Lstat(path); err != nil || !os.SameFile(current, info) {
		return errors.New("recovery record changed")
	}
	if err := unix.Renameat2(unix.AT_FDCWD, path, unix.AT_FDCWD, archive, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	if err := syncNetworkDirectory(dir); err != nil {
		return err
	}
	fmt.Fprintln(out, "Verified original containers, policies and VPN path. Recovery record archived.")
	return nil
}
