package updates

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentidentity"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/updatesignature"
	"github.com/rs/zerolog/log"
)

// updateStagedFileSuffix names the sibling a new file is written to before it
// is renamed over the installed one.
const updateStagedFileSuffix = ".new"

// replaceInstalledFile puts a complete copy of src at dest. The copy is written
// and synced beside dest and then renamed over it, so a killed process, a full
// disk or a power cut leaves either the old file or the new one, never a
// partial file.
func replaceInstalledFile(src, dest string, mode os.FileMode) error {
	file, err := stageInstalledFile(src, dest, mode)
	if err != nil {
		return err
	}
	defer file.discard()
	return file.install()
}

// The installation lock protects the sibling until publication or cleanup.
// Keeping the copy separate lets the server run its preflight on the exact
// file that will be installed, even when the download volume is noexec.
type stagedFile struct {
	path string
	dest string
}

func (f *stagedFile) discard() {
	if f.path != "" {
		_ = os.Remove(f.path)
	}
}

func (f *stagedFile) install() error {
	if err := os.Rename(f.path, f.dest); err != nil {
		return fmt.Errorf("replace %q: %w", f.dest, err)
	}
	f.path = ""
	return nil
}

func stageInstalledFile(src, dest string, mode os.FileMode) (*stagedFile, error) {
	in, err := os.Open(src)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", src, err)
	}
	defer in.Close()

	staged := dest + updateStagedFileSuffix
	// Drop what an interrupted attempt left, so its mode, owner or target
	// cannot carry over.
	if err := os.Remove(staged); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("remove stale %q: %w", staged, err)
	}
	out, err := os.OpenFile(staged, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, fmt.Errorf("create %q: %w", staged, err)
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Chmod(mode)
	}
	if err := errors.Join(err, out.Sync(), out.Close()); err != nil {
		_ = os.Remove(staged)
		return nil, fmt.Errorf("write %q: %w", staged, err)
	}
	return &stagedFile{path: staged, dest: dest}, nil
}

// syncDirectory makes completed renames in dir durable. Some filesystems do
// not support it, and the files themselves are already synced.
func syncDirectory(dir string) {
	handle, err := os.Open(dir)
	if err != nil {
		return
	}
	defer handle.Close()
	_ = handle.Sync()
}

// agentScripts are the installers this server hands to other machines.
var agentScripts = []string{
	"install-container-agent.sh",
	"install-docker.sh",
	"install.sh",
	"install.ps1",
}

// signatureSuffixes name the detached signatures kept beside a release file.
var signatureSuffixes = []string{".sig", ".sshsig"}

// replaceSignedScript installs a script together with its detached signatures.
// The old signatures go first: an attempt that stops part way leaves a script
// without a signature, never one with another release's signature, which
// installers refuse.
func replaceSignedScript(srcDir, destDir, script string) error {
	dest := filepath.Join(destDir, script)
	if err := removeSignatures(dest); err != nil {
		return err
	}
	if err := replaceInstalledFile(filepath.Join(srcDir, script), dest, 0755); err != nil {
		return err
	}
	for _, suffix := range signatureSuffixes {
		src := filepath.Join(srcDir, script+suffix)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := replaceInstalledFile(src, dest+suffix, 0644); err != nil {
			return err
		}
	}
	return nil
}

func removeSignatures(path string) error {
	for _, suffix := range signatureSuffixes {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove old signature: %w", err)
		}
	}
	return nil
}

// backupAgentScripts copies the installed agent scripts and their signatures.
func backupAgentScripts(installRoot, backupDir string) error {
	srcDir := filepath.Join(installRoot, "scripts")
	destDir := filepath.Join(backupDir, "scripts")
	for _, script := range agentScripts {
		if _, err := os.Stat(filepath.Join(srcDir, script)); err != nil {
			continue
		}
		if err := os.MkdirAll(destDir, 0755); err != nil {
			return err
		}
		if err := replaceSignedScript(srcDir, destDir, script); err != nil {
			return err
		}
	}
	return nil
}

// restoreAgentScripts puts back the scripts that differ from the backup. It
// writes nothing when none do, as the directory can be unwritable.
func restoreAgentScripts(backupDir, installRoot string) error {
	srcDir := filepath.Join(backupDir, "scripts")
	destDir := filepath.Join(installRoot, "scripts")
	for _, script := range agentScripts {
		if _, err := os.Stat(filepath.Join(srcDir, script)); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		same := true
		for _, suffix := range append([]string{""}, signatureSuffixes...) {
			saved, savedErr := os.ReadFile(filepath.Join(srcDir, script+suffix))
			installed, installedErr := os.ReadFile(filepath.Join(destDir, script+suffix))
			same = same && os.IsNotExist(savedErr) == os.IsNotExist(installedErr) && bytes.Equal(saved, installed)
		}
		if same {
			continue
		}
		if err := replaceSignedScript(srcDir, destDir, script); err != nil {
			return fmt.Errorf("put back agent script %s: %w", script, err)
		}
	}
	return nil
}

// restoreAgentFiles makes the agent files match a restored server. Agents of
// the version being left are removed, because the restored server would hand
// out their helpers beside its own agent. It fetches its own release instead.
// Both versions can be equal, after switching between Community and Pro: then
// the agents belong to the restored server too and stay.
// Nothing here fails the restore: the server itself matters more.
func restoreAgentFiles(backupDir, installRoot, leavingVersion, restoredVersion string) {
	destDir := filepath.Join(installRoot, "scripts")
	for _, script := range agentScripts {
		if _, err := os.Stat(filepath.Join(backupDir, "scripts", script)); err == nil {
			if err := replaceSignedScript(filepath.Join(backupDir, "scripts"), destDir, script); err != nil {
				log.Warn().Err(err).Str("script", script).Msg("Failed to restore agent script")
			}
			continue
		}
		// Backups made before v6.12.0 hold no scripts, and the updater that
		// made them left the older signatures beside the newer script.
		installed := filepath.Join(destDir, script)
		if _, err := os.Stat(installed); err == nil && !updatesignature.FileMatchesSidecar(installed) {
			if err := removeSignatures(installed); err != nil {
				log.Warn().Err(err).Str("script", script).Msg("Failed to remove outdated script signature")
			}
		}
	}

	leaving, err := agentidentity.Version(leavingVersion)
	if err != nil {
		return
	}
	if restored, err := agentidentity.Version(restoredVersion); err != nil || restored == leaving {
		return
	}
	for _, agent := range installedAgents(installRoot) {
		if agentidentity.Validate(agent.files[0], leaving, agent.target) != nil {
			continue
		}
		for _, file := range agent.files {
			if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
				log.Warn().Err(err).Str("path", file).Msg("Failed to remove agent file of the version being left")
			}
		}
	}
}

// installedAgent is one platform's agent on this server. files starts with the
// agent and includes its helper, action runner, aliases and signatures.
type installedAgent struct {
	target string
	files  []string
}

// isAgentTarget reports whether Pulse publishes an agent for target. Other
// files with a similar name belong to somebody else.
func isAgentTarget(target string) bool {
	goos, goarch, _ := strings.Cut(target, "-")
	goarm := ""
	if level, ok := strings.CutPrefix(goarch, "armv"); ok {
		goarch, goarm = "arm", level
	}
	known, err := agentidentity.TargetForSettings(goos, goarch, goarm)
	return err == nil && known == target
}

func installedAgents(installRoot string) []installedAgent {
	binDir := filepath.Join(installRoot, "bin")
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return nil
	}
	var agents []installedAgent
	for _, entry := range entries {
		target, ok := strings.CutPrefix(entry.Name(), "pulse-agent-")
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		target = strings.TrimSuffix(target, ".exe")
		if !isAgentTarget(target) {
			continue
		}
		agent := installedAgent{target: target, files: []string{filepath.Join(binDir, entry.Name())}}
		for _, name := range []string{
			entry.Name(), "pulse-agent-" + target, "pulse-agent-helper-" + target, "pulse-agent-runner-" + target,
		} {
			for _, suffix := range append([]string{""}, signatureSuffixes...) {
				path := filepath.Join(binDir, name+suffix)
				if _, err := os.Lstat(path); err == nil && !slices.Contains(agent.files, path) {
					agent.files = append(agent.files, path)
				}
			}
		}
		agents = append(agents, agent)
	}
	return agents
}

// Only count verified older downloads. A failed lookup can also mean a file
// belongs to another platform or cannot be read. The helper, runner and
// signatures beside a download have independent contents.
func unusedAgentsHint(installRoot, currentVersion string) string {
	current, err := ParseVersion(currentVersion)
	if err != nil || !current.IsPublishedReleaseAssetVersion() {
		return ""
	}
	var bytes int64
	var downloads []os.FileInfo
	for _, agent := range installedAgents(installRoot) {
		path := agent.files[0]
		var mismatch *agentidentity.VersionMismatchError
		if !errors.As(agentidentity.Validate(path, currentVersion, agent.target), &mismatch) {
			continue
		}
		release, err := ParseVersion(mismatch.Actual)
		if err != nil || !release.IsPublishedReleaseAssetVersion() || !current.IsNewerThan(release) {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || slices.ContainsFunc(downloads, func(f os.FileInfo) bool {
			return os.SameFile(f, info)
		}) {
			continue
		}
		downloads = append(downloads, info)
		bytes += info.Size()
	}
	binDir := filepath.Join(installRoot, "bin")
	switch len(downloads) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("An older agent download at %s uses %s.", filepath.Join(binDir, downloads[0].Name()), formatUpdateBytes(bytes))
	default:
		return fmt.Sprintf("%d older agent downloads in %s total %s.", len(downloads), binDir, formatUpdateBytes(bytes))
	}
}

// deployAgentFiles installs the agent installation scripts and the agent
// binaries this server hands to remote hosts. A file that cannot be written
// fails the update: a server that reports the new version while serving
// missing or old agent files cannot be repaired by updating again.
func deployAgentFiles(extractDir, installRoot string) error {
	scriptsDir := filepath.Join(extractDir, "scripts")
	destScriptsDir := filepath.Join(installRoot, "scripts")
	scripts := 0
	for _, script := range agentScripts {
		if _, err := os.Stat(filepath.Join(scriptsDir, script)); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("read agent script %s: %w", script, err)
		}
		if scripts == 0 {
			if err := os.MkdirAll(destScriptsDir, 0755); err != nil {
				return fmt.Errorf("create agent scripts directory: %w", err)
			}
		}
		if err := replaceSignedScript(scriptsDir, destScriptsDir, script); err != nil {
			return fmt.Errorf("install agent script %s: %w", script, err)
		}
		scripts++
	}
	if scripts > 0 {
		syncDirectory(destScriptsDir)
		log.Info().Int("count", scripts).Msg("Deployed agent installation scripts")
	}

	binDir := filepath.Join(extractDir, "bin")
	entries, err := os.ReadDir(binDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read extracted agent binaries: %w", err)
	}
	destBinDir := filepath.Join(installRoot, "bin")
	deployed := 0
	for _, entry := range entries {
		name := entry.Name()
		// The server binary is installed last, by applyUpdateFiles.
		if !entry.Type().IsRegular() || !strings.HasPrefix(name, "pulse-agent-") {
			continue
		}
		if deployed == 0 {
			if err := os.MkdirAll(destBinDir, 0755); err != nil {
				return fmt.Errorf("create agent binary directory: %w", err)
			}
		}
		srcPath, err := securityutil.JoinStorageLeaf(binDir, name)
		if err != nil {
			log.Warn().Err(err).Str("binary", name).Msg("Skipping invalid agent binary path")
			continue
		}
		destPath, err := securityutil.JoinStorageLeaf(destBinDir, name)
		if err != nil {
			log.Warn().Err(err).Str("binary", name).Msg("Skipping invalid destination binary path")
			continue
		}
		if err := replaceInstalledFile(srcPath, destPath, 0755); err != nil {
			return fmt.Errorf("install agent binary %s: %w", name, err)
		}
		deployed++
	}
	if deployed > 0 {
		syncDirectory(destBinDir)
		log.Info().Int("count", deployed).Msg("Deployed agent binaries")
	}
	return nil
}
