package updates

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rs/zerolog/log"
)

// updateStagedFileSuffix names the sibling a new file is written to before it
// is renamed over the installed one.
const updateStagedFileSuffix = ".new"

// replaceInstalledFile puts a complete copy of src at dest. The copy is written
// and synced beside dest and then renamed over it, so a killed process, a full
// disk or a power cut leaves either the old file or the new one, never a
// partial file.
func replaceInstalledFile(src, dest string, mode os.FileMode) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open %q: %w", src, err)
	}
	defer in.Close()

	staged := dest + updateStagedFileSuffix
	// Drop what an interrupted attempt left, so its mode, owner or target
	// cannot carry over.
	if err := os.Remove(staged); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove stale %q: %w", staged, err)
	}
	out, err := os.OpenFile(staged, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return fmt.Errorf("create %q: %w", staged, err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(staged)
		}
	}()
	_, copyErr := io.Copy(out, in)
	if err := errors.Join(copyErr, out.Chmod(mode), out.Sync(), out.Close()); err != nil {
		return fmt.Errorf("write %q: %w", staged, err)
	}
	if err := os.Rename(staged, dest); err != nil {
		return fmt.Errorf("replace %q: %w", dest, err)
	}
	return nil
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

// deployAgentFiles installs the agent installation scripts and the agent
// binaries this server hands to remote hosts. A file that cannot be written
// fails the update: a server that reports the new version while serving
// missing or old agent files cannot be repaired by updating again.
func deployAgentFiles(extractDir, installRoot string) error {
	scriptsDir := filepath.Join(extractDir, "scripts")
	if _, err := os.Stat(scriptsDir); err == nil {
		destScriptsDir := filepath.Join(installRoot, "scripts")
		if err := os.MkdirAll(destScriptsDir, 0755); err != nil {
			log.Warn().Err(err).Msg("Failed to create scripts directory")
		} else {
			agentScripts := []string{
				"install-container-agent.sh",
				"install-docker.sh",
				"install.sh",
				"install.ps1",
			}
			deployed := 0
			for _, script := range agentScripts {
				srcPath := filepath.Join(scriptsDir, script)
				if _, err := os.Stat(srcPath); err != nil {
					continue
				}
				if err := replaceInstalledFile(srcPath, filepath.Join(destScriptsDir, script), 0755); err != nil {
					return fmt.Errorf("install agent script %s: %w", script, err)
				}
				deployed++
			}
			syncDirectory(destScriptsDir)
			if deployed > 0 {
				log.Info().Int("count", deployed).Msg("Deployed agent installation scripts")
			}
		}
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
	if err := os.MkdirAll(destBinDir, 0755); err != nil {
		log.Warn().Err(err).Msg("Failed to create bin directory")
		return nil
	}
	deployed := 0
	for _, entry := range entries {
		name := entry.Name()
		// The server binary is installed last, by applyUpdateFiles.
		if !entry.Type().IsRegular() || !strings.HasPrefix(name, "pulse-agent-") {
			continue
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
	syncDirectory(destBinDir)
	if deployed > 0 {
		log.Info().Int("count", deployed).Msg("Deployed agent binaries")
	}
	return nil
}
