package telemetry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/updates"
)

func failedUpdateEntry(code, message string) updates.UpdateHistoryEntry {
	return updates.UpdateHistoryEntry{
		Action: "update",
		Status: updates.StatusFailed,
		Error:  &updates.UpdateError{Code: code, Message: message},
	}
}

func TestClassifyUpdateFailureCategoryReadsTheRecordedStage(t *testing.T) {
	cases := []struct {
		name    string
		message string
		want    string
	}{
		{
			name:    "download timeout",
			message: `failed to download update: download "https://github.com/rcourtman/Pulse/releases/download/v6.11.0/pulse-v6.11.0-linux-amd64.tar.gz": context deadline exceeded`,
			want:    "download",
		},
		{
			name:    "signature mismatch",
			message: "signature verification failed: sshsig: signature does not verify",
			want:    "signature",
		},
		{
			name:    "checksum mismatch whose URL mentions download",
			message: "checksum verification failed: sha256 mismatch for https://example.test/download/SHA256SUMS",
			want:    "checksum",
		},
		{
			name:    "extract failure on a path that mentions backup",
			message: "failed to extract update: open /var/lib/pulse/backup-staging/pulse-update-1/extracted/bin/pulse: permission denied",
			want:    "extract",
		},
		{
			name:    "apply failure whose cause names the restored backup",
			message: "failed to apply update: failed to replace pulse binary: rename /opt/pulse/bin/pulse.new /opt/pulse/bin/pulse: text file busy (restored from /var/lib/pulse/pulse-backup-20261219)",
			want:    "apply",
		},
		{
			name:    "backup failure",
			message: `failed to create backup: create backup directory "/var/lib/pulse/pulse-backup-20261219": permission denied`,
			want:    "backup",
		},
		{
			name:    "pre-install validation output cannot pick a bucket",
			message: "new binary failed pre-install validation: exit status 1: signature download checksum restart",
			want:    "unknown",
		},
		{
			name:    "staging directory unavailable for another reason",
			message: `failed to create temp directory: create temp directory in "/var/lib/pulse": permission denied`,
			want:    "unknown",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyUpdateFailureCategory(failedUpdateEntry("update_failed", tc.message))
			if got != tc.want {
				t.Fatalf("category = %q, want %q for %q", got, tc.want, tc.message)
			}
		})
	}
}

func TestClassifyUpdateFailureCategoryReportsDiskExhaustionAtAnyStage(t *testing.T) {
	messages := []string{
		// A RAM-backed /tmp filling up mid-download, the #5422 shape.
		`failed to download update: copy download response to "/tmp/pulse-update-123/update.tar.gz": write /tmp/pulse-update-123/update.tar.gz: no space left on device`,
		"failed to extract update: write /var/lib/pulse/pulse-update-9/extracted/bin/pulse: no space left on device",
		"failed to create backup: copy /opt/pulse/bin/pulse: write /var/lib/pulse/pulse-backup-1/pulse: disk quota exceeded",
		"failed to apply update: failed to copy pulse binary: write /opt/pulse/bin/pulse.new: no space left on device",
		// The updater's own preflight refusals.
		"failed to create temp directory: need 1.2 GiB free, candidates: /var/lib/pulse has 310.0 MiB free; /tmp has 512.0 MiB free; . has 310.0 MiB free",
		"failed to create backup: select backup directory: need 812.4 MiB free, candidates: /var/lib/pulse has 100.0 MiB free",
		"insufficient disk space for update extraction: extract update archive needs 900.0 MiB free at /var/lib/pulse, only 120.0 MiB available",
	}
	for _, message := range messages {
		if got := classifyUpdateFailureCategory(failedUpdateEntry("update_failed", message)); got != "disk_space" {
			t.Fatalf("category = %q, want disk_space for %q", got, message)
		}
	}
}

func TestClassifyUpdateFailureCategorySettledInterruptionIsUnknown(t *testing.T) {
	entry := failedUpdateEntry("interrupted", "Pulse stopped before this update finished, so no result was recorded. Check the version Pulse is running now and start the update again if it is still needed.")
	if got := classifyUpdateFailureCategory(entry); got != "unknown" {
		t.Fatalf("category = %q, want unknown", got)
	}
}

func TestClassifyUpdateFailureCategoryStatusAndUnstagedFallback(t *testing.T) {
	if got := classifyUpdateFailureCategory(updates.UpdateHistoryEntry{Status: updates.StatusRolledBack}); got != "rolled_back" {
		t.Fatalf("rolled back category = %q", got)
	}
	if got := classifyUpdateFailureCategory(updates.UpdateHistoryEntry{Status: updates.StatusFailed}); got != "unknown" {
		t.Fatalf("failed entry without error category = %q, want unknown", got)
	}
	// Failure paths that record no known stage keep the word heuristic, with
	// disk exhaustion taking priority over it.
	if got := classifyUpdateFailureCategory(failedUpdateEntry("", "restart of pulse.service timed out")); got != "restart" {
		t.Fatalf("unstaged restart category = %q, want restart", got)
	}
	if got := classifyUpdateFailureCategory(failedUpdateEntry("", "download staging: write /tmp/x: no space left on device")); got != "disk_space" {
		t.Fatalf("unstaged ENOSPC category = %q, want disk_space", got)
	}
}

func TestClassifyUpdateFailureCategoryStaysInsideLicenceServerVocabulary(t *testing.T) {
	// Mirrors the closed set the licence server accepts for
	// update_last_failure_category; anything else is stored as unknown there.
	accepted := map[string]bool{
		"download": true, "signature": true, "checksum": true, "disk_space": true,
		"extract": true, "backup": true, "apply": true, "restart": true,
		"rolled_back": true, "cancelled": true, "unknown": true,
	}
	for _, stage := range updateFailureStages {
		got := classifyUpdateFailureCategory(failedUpdateEntry("update_failed", stage.prefix+" cause"))
		if !accepted[got] {
			t.Fatalf("stage %q produced %q, outside the accepted vocabulary", stage.prefix, got)
		}
		if strings.Contains(got, " ") {
			t.Fatalf("stage %q produced free text %q", stage.prefix, got)
		}
	}
}

func TestUpdateFailureStagesMatchTheUpdaterWrappers(t *testing.T) {
	// The stage table is only truthful while the updater still writes these
	// wrappers. A reworded wrapper must fail here instead of silently moving
	// that stage's failures to the word heuristic.
	source, err := os.ReadFile(filepath.Join("..", "updates", "manager.go"))
	if err != nil {
		t.Fatalf("read updater source: %v", err)
	}
	for _, stage := range updateFailureStages {
		format := strings.TrimSuffix(stage.prefix, ":") + `: %w"`
		if !strings.Contains(string(source), `"`+format) {
			t.Fatalf("internal/updates/manager.go no longer records the %q stage wrapper", stage.prefix)
		}
	}
}
