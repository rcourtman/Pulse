//go:build linux

package hostagent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	localGuestExecQM         = "/usr/sbin/qm"
	localGuestExecPvesh      = "/usr/bin/pvesh"
	localReplicationJobsPath = "/etc/pve/replication.cfg"
)

func readLocalGuestExecConfig(ctx context.Context, vmid string) ([]byte, error) {
	// qm can read a remote node's cluster config too. Require the VM to be
	// owned by this node before AND after the non-QGA config query.
	configPath := filepath.Join("/etc/pve/local/qemu-server", vmid+".conf")
	isLocal := func() bool {
		info, err := os.Lstat(configPath)
		return err == nil && info.Mode().IsRegular()
	}
	if !isLocal() {
		return nil, errors.New("local guest config unavailable")
	}
	resolved, err := filepath.EvalSymlinks(localGuestExecQM)
	if err != nil || validateTrustedExecutable(resolved, 0) != nil {
		return nil, errors.New("trusted qm unavailable")
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(readCtx, resolved, "config", vmid, "--current")
	configureCommandProcessGroup(cmd)
	cmd.WaitDelay = time.Second
	stdout, stderr := newCappedBuffer(guestExecConfigLimit), newCappedBuffer(1024)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil || stdout.truncated || readCtx.Err() != nil || !isLocal() {
		return nil, errors.New("local guest config unverified")
	}
	return []byte(stdout.String()), nil
}

// readLocalGuestReplication starts pvesh only for a VM with a replication job.
// A missing replication.cfg means the cluster has none. An unmounted /etc/pve
// looks the same, but then the config read that follows fails.
func readLocalGuestReplication(ctx context.Context, vmid string) ([]byte, error) {
	config, err := os.ReadFile(localReplicationJobsPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("local replication jobs unavailable")
	}
	if !guestHasReplicationJob(config, vmid) {
		return nil, nil
	}
	resolved, err := filepath.EvalSymlinks(localGuestExecPvesh)
	if err != nil || validateTrustedExecutable(resolved, 0) != nil {
		return nil, errors.New("trusted pvesh unavailable")
	}
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(readCtx, resolved, "get", "/nodes/localhost/replication", "--guest", vmid, "--output-format", "json")
	configureCommandProcessGroup(cmd)
	cmd.WaitDelay = time.Second
	stdout, stderr := newCappedBuffer(guestExecConfigLimit), newCappedBuffer(1024)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil || stdout.truncated || readCtx.Err() != nil {
		return nil, errors.New("local replication status unverified")
	}
	return []byte(stdout.String()), nil
}
