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
	// running holds the point IDs of tasks that reported an active run, by
	// task. TrueNAS moves that run's time forward with every progress report.
	running map[string]map[string]string
	// held holds the point IDs of tasks that are waiting or on hold, by task.
	// They are not running, and TrueNAS dates them by when that began.
	held map[string]map[string]string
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
	case recovery.OutcomeRunning:
		recordTrueNASReplicationPoint(&evidence.running, conn, task, point.ID)
		return
	case recovery.OutcomeUnknown:
		// An explicitly finished run without a usable timestamp is still
		// not running. A missing or unfamiliar state proves neither.
		state, _ := point.Details["lastState"].(string)
		switch strings.ToUpper(strings.TrimSpace(state)) {
		case "WAITING", "HOLD":
			recordTrueNASReplicationPoint(&evidence.held, conn, task, point.ID)
		default:
			if recovery.TrueNASReplicationReportedOutcome(state, "") != recovery.OutcomeSuccess {
				return
			}
		}
	default:
		return
	}

	if evidence.finished == nil {
		evidence.finished = make(map[string][]string)
	}
	evidence.finished[conn] = append(evidence.finished[conn], task)
}

func recordTrueNASReplicationPoint(points *map[string]map[string]string, conn, task, id string) {
	if *points == nil {
		*points = make(map[string]map[string]string)
	}
	if (*points)[conn] == nil {
		(*points)[conn] = make(map[string]string)
	}
	(*points)[conn][task] = strings.TrimSpace(id)
}

// retireSuperseded removes Running observations of tasks that finished, wait or
// reported their run again under a later time. It also removes what a task
// leaves while it is new, switched off, waiting or on hold once it has run, and
// earlier waits of a task that waits again.
func (evidence trueNASReplicationEvidence) retireSuperseded(ctx context.Context, tx *sql.Tx, affectedSubjectKeys map[string]struct{}) error {
	if err := retireTrueNASReplications(ctx, tx, evidence.finished, "running", "", nil, affectedSubjectKeys); err != nil {
		return err
	}
	retireOthers := func(current map[string]map[string]string, outcome, state string) error {
		for conn, points := range current {
			tasks := make([]string, 0, len(points))
			keep := make([]string, 0, len(points))
			for task, id := range points {
				tasks = append(tasks, task)
				keep = append(keep, id)
			}
			if err := retireTrueNASReplications(ctx, tx, map[string][]string{conn: tasks}, outcome, state, keep, affectedSubjectKeys); err != nil {
				return err
			}
		}
		return nil
	}
	if err := retireOthers(evidence.running, "running", ""); err != nil {
		return err
	}
	for _, state := range []string{"WAITING", "HOLD"} {
		if err := retireOthers(evidence.held, "unknown", state); err != nil {
			return err
		}
	}
	for _, state := range []string{"PENDING", "WAITING", "HOLD"} {
		if err := retireTrueNASReplications(ctx, tx, evidence.ran, "unknown", state, nil, affectedSubjectKeys); err != nil {
			return err
		}
	}
	return nil
}

// retireTrueNASReplications deletes observations with the outcome. A state also
// limits them to ones that reported that state and do not date a run. The date
// of a wait or hold, which earlier versions stored, is not a run's. Points in
// keep stay.
func retireTrueNASReplications(ctx context.Context, tx *sql.Tx, tasksByConnection map[string][]string, outcome, state string, keep []string, affectedSubjectKeys map[string]struct{}) error {
	if keep == nil {
		keep = []string{}
	}
	keepRows, err := json.Marshal(keep)
	if err != nil {
		return err
	}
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
				AND (? = '' OR ((completed_at_ms IS NULL OR ? IN ('WAITING', 'HOLD')) AND upper(json_extract(
					CASE WHEN json_valid(details_json) THEN details_json END, '$.lastState'
				)) = ?))
				AND id NOT IN (SELECT value FROM json_each(?))
				AND EXISTS (
					SELECT 1 FROM json_each(?) AS task
					WHERE task.value = json_extract(
						CASE WHEN json_valid(details_json) THEN details_json END, '$.taskId'
					)
				)
			RETURNING subject_key
		`, conn, outcome, state, state, state, string(keepRows), string(taskRows))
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
