package telemetry

import (
	"regexp"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/updates"
)

// The update failure category is derived from the stage the updater itself
// names at the head of the recorded error, not from words found anywhere in
// it.
//
// The updater records a failed apply as "<stage wrapper>: <cause>". The cause
// carries file paths, release URLs and the new binary's own output, so the
// first version of this classifier, which searched the whole message for
// words, let that text choose the bucket. A failed apply that mentioned the
// rollback backup it restored counted as "backup", and a full disk was
// reported as whatever stage happened to hit it. A staging directory that
// filled up mid-download (the RAM-backed /tmp case) counted as "download",
// and the free-space preflight refusal counted as "unknown". The wrapper is
// Pulse's own text and names the stage that failed, so the stage is read from
// there. Running out of disk is reported as disk_space whatever stage
// hit it, because that is the condition an operator can act on.
//
// The category set is closed and shared with the licence server, which turns
// any value it does not recognise into "unknown". A stage with no bucket of
// its own, such as pre-install validation, reports "unknown" rather than
// borrowing a bucket that is wrong.
//
// An attempt that Pulse settled after it stopped mid-update (a forced
// restart, an out-of-memory kill or a host reboot) reports "interrupted".
// That is the one fact the record holds: no stage was recorded, but the
// attempt was cut off rather than failing at an unknown point. The licence
// server has accepted "interrupted" since pulse-pro #1453.

const (
	updateFailureCategoryUnknown   = "unknown"
	updateFailureCategoryDiskSpace = "disk_space"
	// updateFailureCategoryInterrupted is an attempt settled after Pulse
	// stopped before it finished; see updates.settleInterruptedEntries.
	updateFailureCategoryInterrupted = "interrupted"
	// updateFailureStageStaging is internal only: staging failures report
	// disk_space when the disk is the cause, and unknown otherwise.
	updateFailureStageStaging = "staging"
)

// updateFailureStages maps the updater's stage wrappers in
// internal/updates/manager.go to their category. Order does not matter
// because the prefixes do not share a leading string. Keep this table in step
// when a wrapper there is reworded: a wrapper missing from it falls back to
// the word heuristic below rather than failing.
var updateFailureStages = []struct {
	prefix   string
	category string
}{
	{"failed to create temp directory:", updateFailureStageStaging},
	{"failed to download update:", "download"},
	{"signature verification failed:", "signature"},
	{"checksum verification failed:", "checksum"},
	{"failed to size update archive:", "extract"},
	{"insufficient disk space for update extraction:", updateFailureCategoryDiskSpace},
	{"failed to extract update:", "extract"},
	{"new binary failed pre-install validation:", updateFailureCategoryUnknown},
	{"failed to create backup:", "backup"},
	{"failed to apply update:", "apply"},
}

// updateFreeSpaceShortfall matches the updater's own free-space refusals,
// "need 1.2 GiB free, candidates: ..." and "... needs 1.2 GiB free at ...".
var updateFreeSpaceShortfall = regexp.MustCompile(`\bneeds? [0-9]+(\.[0-9]+)? (b|kib|mib|gib|tib) free\b`)

func classifyUpdateFailureCategory(entry updates.UpdateHistoryEntry) string {
	switch entry.Status {
	case updates.StatusRolledBack:
		return "rolled_back"
	case updates.StatusCancelled:
		return "cancelled"
	}
	if entry.Error == nil {
		return updateFailureCategoryUnknown
	}
	// An entry settled after Pulse stopped mid-update has no recorded stage.
	// Its message is Pulse's own explanation and names no stage, so it is
	// reported by the interruption itself, never by a bucket picked from
	// words in that text.
	if strings.TrimSpace(entry.Error.Code) == "interrupted" {
		return updateFailureCategoryInterrupted
	}

	message := strings.ToLower(strings.TrimSpace(entry.Error.Message))
	diskExhausted := updateFailureShowsDiskExhaustion(message)
	for _, stage := range updateFailureStages {
		if !strings.HasPrefix(message, stage.prefix) {
			continue
		}
		if diskExhausted {
			return updateFailureCategoryDiskSpace
		}
		if stage.category == updateFailureStageStaging {
			return updateFailureCategoryUnknown
		}
		return stage.category
	}

	// No recognised stage wrapper: an entry from another failure path or an
	// older writer. Disk exhaustion still wins, then the word heuristic.
	text := strings.ToLower(strings.TrimSpace(entry.Error.Code + " " + entry.Error.Message + " " + entry.Error.Details))
	if updateFailureShowsDiskExhaustion(text) {
		return updateFailureCategoryDiskSpace
	}
	return classifyUnstagedUpdateFailureText(text)
}

// updateFailureShowsDiskExhaustion reports whether lowercased failure text
// carries the kernel's out-of-space or out-of-quota error (ENOSPC, EDQUOT)
// or the updater's own free-space refusal. History stores error text, not
// error values, so errors.Is cannot be used once an entry is persisted.
func updateFailureShowsDiskExhaustion(text string) bool {
	return strings.Contains(text, "no space left on device") ||
		strings.Contains(text, "disk quota exceeded") ||
		strings.Contains(text, "insufficient disk space") ||
		strings.Contains(text, "not enough disk space") ||
		updateFreeSpaceShortfall.MatchString(text)
}

// classifyUnstagedUpdateFailureText is the original word heuristic. It is
// used only for failures that name no stage the updater is known to record.
func classifyUnstagedUpdateFailureText(text string) string {
	switch {
	case strings.Contains(text, "signature"):
		return "signature"
	case strings.Contains(text, "checksum"):
		return "checksum"
	case strings.Contains(text, "download"):
		return "download"
	case strings.Contains(text, "disk space") || strings.Contains(text, "insufficient disk"):
		return updateFailureCategoryDiskSpace
	case strings.Contains(text, "extract") || strings.Contains(text, "archive"):
		return "extract"
	case strings.Contains(text, "backup"):
		return "backup"
	case strings.Contains(text, "apply"):
		return "apply"
	case strings.Contains(text, "restart"):
		return "restart"
	default:
		return updateFailureCategoryUnknown
	}
}
