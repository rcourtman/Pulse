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

var (
	stagedNameRE = regexp.MustCompile(`^-[0-9]+\.(tmp|exe)$`)
	// rollbackTempRE matches unfinished rollback copies and update records.
	rollbackTempRE = regexp.MustCompile(`^\.pulse-(rollback|update-trial\.json|update-failed\.json)-[0-9]+$`)
)

// removeStaleStaging deletes downloads left behind when an agent was killed
// part-way through an update. Only the updater's own temporary names are
// considered.
func (u *Updater) removeStaleStaging(dir, agentName string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), agentName)
		staged := ok && stagedNameRE.MatchString(suffix) || rollbackTempRE.MatchString(entry.Name())
		if !staged || !entry.Type().IsRegular() {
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
