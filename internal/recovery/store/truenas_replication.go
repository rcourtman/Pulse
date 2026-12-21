package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
)

// Explicit terminal observations, scoped to a connection and native task ID.
type trueNASReplicationFinishes map[string][]string

func (finishes *trueNASReplicationFinishes) record(point recovery.RecoveryPoint, scope string) {
	if point.Provider != recovery.ProviderTrueNAS || point.Kind != recovery.KindBackup || point.Mode != recovery.ModeRemote {
		return
	}
	conn, _ := point.Details["connectionId"].(string)
	task, _ := point.Details["taskId"].(string)
	if conn == "" || conn != scope || task == "" {
		return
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

	if *finishes == nil {
		*finishes = make(trueNASReplicationFinishes)
	}
	(*finishes)[conn] = append((*finishes)[conn], task)
}

func (finishes trueNASReplicationFinishes) retireSuperseded(ctx context.Context, tx *sql.Tx, affectedSubjectKeys map[string]struct{}) error {
	for conn, tasks := range finishes {
		taskRows, err := json.Marshal(tasks)
		if err != nil {
			return err
		}
		// Retire only superseded Running observations. No inference from
		// absence (disabled, failed or capped reads), task names, datasets,
		// or clock comparisons. Terminal history and other providers remain.
		rows, err := tx.QueryContext(ctx, `
			DELETE FROM recovery_points
			WHERE provider = 'truenas' AND provider_scope = ?
				AND kind = 'backup' AND mode = 'remote' AND outcome = 'running'
				AND EXISTS (
					SELECT 1 FROM json_each(?) AS task
					WHERE task.value = json_extract(
						CASE WHEN json_valid(details_json) THEN details_json END, '$.taskId'
					)
				)
			RETURNING subject_key
		`, conn, string(taskRows))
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
