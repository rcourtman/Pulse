package recovery

import "strings"

// TrueNASReplicationReportedOutcome describes the provider state before applying
// completion-time requirements. A task can be known to have stopped without
// supplying a date that would establish a usable copy.
func TrueNASReplicationReportedOutcome(state string, errText string) Outcome {
	if strings.TrimSpace(errText) != "" {
		return OutcomeFailed
	}
	normalized := strings.ToLower(strings.TrimSpace(state))
	switch normalized {
	case "success", "succeeded", "ok", "complete", "completed", "finished":
		return OutcomeSuccess
	case "warning", "partial", "partiallyfailed", "partially_failed":
		return OutcomeWarning
	case "failed", "error", "aborted":
		return OutcomeFailed
	case "running", "inprogress", "in_progress", "active":
		return OutcomeRunning
	default:
		return OutcomeUnknown
	}
}
