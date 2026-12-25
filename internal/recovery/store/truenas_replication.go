package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

// Native task IDs that this write proves something about, by connection.
type trueNASReplicationEvidence struct {
	// finished tasks reported a terminal state, so they are not running.
	finished map[string][]string
	// ran tasks reported a run with a time, so they are not waiting for one.
	ran map[string][]string
}

func (evidence *trueNASReplicationEvidence) record(point recovery.RecoveryPoint, scope string) {
	if point.Provider != recovery.ProviderTrueNAS || point.Kind != recovery.KindBackup || point.Mode != recovery.ModeRemote {
		return
	}
	conn, _ := point.Details["connectionId"].(string)
	task, _ := point.Details["taskId"].(string)
	if conn == "" || conn != scope || task == "" {
		return
	}

	if point.CompletedAt != nil && !point.CompletedAt.IsZero() {
		if evidence.ran == nil {
			evidence.ran = make(map[string][]string)
		}
		evidence.ran[conn] = append(evidence.ran[conn], task)
	}

	switch point.Outcome {
	case recovery.OutcomeSuccess, recovery.OutcomeFailed, recovery.OutcomeWarning:
		// A terminal observation supersedes the active one.
	case recovery.OutcomeUnknown:
		// An explicitly finished run without a usable timestamp is still
		// not running. A missing or unfamiliar state proves neither.
		state, _ := point.Details["lastState"].(string)
		if recovery.TrueNASReplicationReportedOutcome(state, "") != recovery.OutcomeSuccess {
			return
		}
	default:
		return
	}

	if evidence.finished == nil {
		evidence.finished = make(map[string][]string)
	}
	evidence.finished[conn] = append(evidence.finished[conn], task)
}

// retireSuperseded removes Running observations of tasks that finished, and
// undated Pending ones, which a task leaves while it is new or switched off, of
// tasks that have run since.
func (evidence trueNASReplicationEvidence) retireSuperseded(ctx context.Context, tx *sql.Tx, affectedSubjectKeys map[string]struct{}) error {
	if err := retireTrueNASReplications(ctx, tx, evidence.finished, "running", "", affectedSubjectKeys); err != nil {
		return err
	}
	return retireTrueNASReplications(ctx, tx, evidence.ran, "unknown", "PENDING", affectedSubjectKeys)
}

// retireTrueNASReplications deletes observations with the outcome. A state also
// limits them to undated ones that reported that state.
func retireTrueNASReplications(ctx context.Context, tx *sql.Tx, tasksByConnection map[string][]string, outcome, state string, affectedSubjectKeys map[string]struct{}) error {
	for conn, tasks := range tasksByConnection {
		taskRows, err := json.Marshal(tasks)
		if err != nil {
			return err
		}
		// Retire only superseded observations. No inference from
		// absence (disabled, failed or capped reads), task names, datasets,
		// or clock comparisons. Terminal history and other providers remain.
		rows, err := tx.QueryContext(ctx, `
			DELETE FROM recovery_points
			WHERE provider = 'truenas' AND provider_scope = ?
				AND kind = 'backup' AND mode = 'remote' AND outcome = ?
				AND (? = '' OR (completed_at_ms IS NULL AND upper(json_extract(
					CASE WHEN json_valid(details_json) THEN details_json END, '$.lastState'
				)) = ?))
				AND EXISTS (
					SELECT 1 FROM json_each(?) AS task
					WHERE task.value = json_extract(
						CASE WHEN json_valid(details_json) THEN details_json END, '$.taskId'
					)
				)
			RETURNING subject_key
		`, conn, outcome, state, state, string(taskRows))
		if err != nil {
			return err
		}
		for rows.Next() {
			var subjectKey sql.NullString
			if err := rows.Scan(&subjectKey); err != nil {
				_ = rows.Close()
				return err
			}
			if key := strings.TrimSpace(subjectKey.String); key != "" {
				affectedSubjectKeys[key] = struct{}{}
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}
