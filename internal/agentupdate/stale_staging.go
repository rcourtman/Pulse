package agentupdate

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// stagingMaxAge is well past downloadTimeout, so an older staged download
// belongs to an agent that was killed.
const stagingMaxAge = time.Hour

var stagedNameRE = regexp.MustCompile(`^-[0-9]+\.(tmp|exe)$`)

// removeStaleStaging deletes downloads left behind when an agent was killed
// part-way through an update. Only names createTempFn makes are considered.
func (u *Updater) removeStaleStaging(dir, agentName string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), agentName)
		if !ok || !entry.Type().IsRegular() || !stagedNameRE.MatchString(suffix) {
			continue
		}
		info, err := entry.Info()
		if err != nil || time.Since(info.ModTime()) < stagingMaxAge {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
			u.logger.Warn().Err(err).Str("path", filepath.Join(dir, entry.Name())).Msg("Could not remove an interrupted agent download")
		}
	}
}
