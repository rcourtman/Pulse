//go:build linux && !release

package hostagent

import (
	"context"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
)

const (
	kernelQueryPath      = "/usr/bin/dpkg-query"
	kernelStatusFormat   = "-f=${binary:Package}\\t${db:Status-Status}\\t${db:Status-Eflag}\\t${Version}\\t${Architecture}\\n"
	maxKernelStatusBytes = 128 << 10
	maxKernelListBytes   = 4 << 20
)

// Restrict -L to actual versioned candidates. In particular, Proxmox's
// kernel helper owns diversions and must never be treated as an image.
var kernelCandidate = regexp.MustCompile(`^(linux-image-(unsigned-)?|proxmox-kernel-|pve-kernel-)[0-9][a-z0-9+.-]{0,140}(:[a-z0-9-]{1,31})?$`)
var kernelSeriesMeta = regexp.MustCompile(`^(proxmox|pve)-kernel-[0-9]+[.][0-9]+$`)

type kernelQuery func(context.Context, string, bool) (string, bool)

func inspectInstalledKernels(ctx context.Context) *agentshost.KernelInventory {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return readKernelInventory(ctx, runKernelQuery)
}

// Never use the action runner, a shell, the caller's PATH or package manager
// environment. Even the package operand must come from a fixed family.
func runKernelQuery(ctx context.Context, operand string, files bool) (string, bool) {
	if ctx.Err() != nil || validateTrustedExecutable(kernelQueryPath, 0) != nil {
		return "", false
	}
	var cmd *exec.Cmd
	limit := maxKernelStatusBytes
	if files {
		if !kernelCandidate.MatchString(operand) {
			return "", false
		}
		limit = maxKernelListBytes
		cmd = exec.CommandContext(ctx, kernelQueryPath, "-L", operand)
	} else {
		switch operand {
		case "linux-image-*", "proxmox-kernel-*", "pve-kernel-*":
		default:
			return "", false
		}
		cmd = exec.CommandContext(ctx, kernelQueryPath, "-W", kernelStatusFormat, operand)
	}
	cmd.Dir = "/"
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	configureCommandProcessGroup(cmd)
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
	cmd.WaitDelay = time.Second
	stdout, stderr := newCappedBuffer(limit), newCappedBuffer(4096)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if ctx.Err() != nil || stdout.truncated || stderr.truncated {
		return "", false
	}
	// A family can be absent. A warning from -L (even with exit 0) can
	// mean that dpkg is missing its manifest. Discard the entire check.
	if !files && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 1 && stdout.buf.Len() == 0 &&
		stderr.String() == "dpkg-query: no packages found matching "+operand+"\n" {
		return "", true
	}
	if err != nil || stderr.buf.Len() != 0 || stdout.buf.Len() == 0 {
		return "", false
	}
	return stdout.String(), true
}

func readKernelInventory(ctx context.Context, query kernelQuery) *agentshost.KernelInventory {
	unknown := &agentshost.KernelInventory{Unverified: true}
	candidates, ok := kernelCandidates(ctx, query)
	if !ok || len(candidates) == 0 {
		return unknown
	}
	inventory := &agentshost.KernelInventory{}
	for _, image := range candidates {
		paths, ok := query(ctx, image.Package, true)
		if !ok || !strings.HasSuffix(paths, "\n") {
			return unknown
		}
		image.Package, _, _ = strings.Cut(image.Package, ":")
		for path := range strings.SplitSeq(strings.TrimSuffix(paths, "\n"), "\n") {
			if !strings.HasPrefix(path, "/") {
				return unknown
			}
			if release, found := strings.CutPrefix(path, "/boot/vmlinuz-"); found {
				if image.Release != "" || release == "" {
					return unknown
				}
				image.Release = release
			}
		}
		if image.Release == "" {
			if kernelSeriesMeta.MatchString(image.Package) {
				continue
			}
			return unknown
		}
		inventory.Images = append(inventory.Images, image)
	}
	// dpkg may have changed under us. Never combine two different sets of
	// installed candidates or keep a partial result after cancellation.
	after, ok := kernelCandidates(ctx, query)
	if !ok || ctx.Err() != nil || !slices.Equal(candidates, after) {
		return unknown
	}
	return inventory.Validated()
}

func kernelCandidates(ctx context.Context, query kernelQuery) ([]agentshost.KernelImage, bool) {
	var rows []agentshost.KernelImage
	for _, pattern := range []string{"linux-image-*", "proxmox-kernel-*", "pve-kernel-*"} {
		output, ok := query(ctx, pattern, false)
		if !ok || (output != "" && !strings.HasSuffix(output, "\n")) {
			return nil, false
		}
		for output != "" {
			line, rest, _ := strings.Cut(output, "\n")
			output = rest
			fields := strings.SplitN(line, "\t", 6)
			if len(fields) != 5 || !strings.HasPrefix(fields[0], strings.TrimSuffix(pattern, "*")) {
				return nil, false
			}
			if fields[1] == "config-files" || fields[1] == "not-installed" {
				continue
			}
			if !kernelCandidate.MatchString(fields[0]) {
				continue
			}
			if fields[1] != "installed" || fields[2] != "ok" || len(rows) >= agentshost.MaxKernelImages {
				return nil, false
			}
			if _, arch, qualified := strings.Cut(fields[0], ":"); qualified && arch != fields[4] {
				return nil, false
			}
			rows = append(rows, agentshost.KernelImage{Package: fields[0], Version: fields[3], Architecture: fields[4]})
		}
	}
	return rows, true
}
