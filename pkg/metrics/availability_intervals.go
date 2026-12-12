package metrics

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// AvailabilityWindow includes its start and excludes its end.
type AvailabilityWindow struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// AvailabilityInterval records continuous coverage by one outcome and check
// revision. Time between intervals has no valid reading.
type AvailabilityInterval struct {
	Start    time.Time           `json:"start"`
	End      time.Time           `json:"end"`
	Outcome  AvailabilityOutcome `json:"outcome"`
	Revision int64               `json:"revision"`
	// WindowReadings counts accepted timeline readings inside the requested
	// window only. A valid predecessor can cover the window with zero readings.
	WindowReadings int `json:"windowReadings"`
}

var ErrAvailabilityDetailLimit = errors.New("too many availability intervals")

// AvailabilityDetailStart is the earliest supported instant for raw evidence.
// Rows awaiting retention cleanup must not extend the public window.
func AvailabilityDetailStart(now time.Time) time.Time {
	return now.Add(-availabilityRawRetention)
}

// QueryAvailabilityIntervals reads the predecessor and the window from one
// indexed snapshot. A later reading supersedes an earlier one even if that
// later reading expires first. Equal timestamps use the last accepted row.
func (s *Store) QueryAvailabilityIntervals(ctx context.Context, targetID string, bounds, window AvailabilityWindow) ([]AvailabilityInterval, error) {
	start, end := bounds.Start, bounds.End
	if !window.End.After(window.Start) || window.Start.Before(start) || window.End.After(end) {
		return nil, fmt.Errorf("requested window must lie within availability bounds")
	}
	if targetID == "" || !end.After(start) || end.Sub(start) > availabilityRawRetention {
		return nil, fmt.Errorf("invalid availability detail window")
	}
	rows, err := s.db.QueryContext(ctx, `
 SELECT timeline_at_ns, valid_until_ns, outcome, config_revision
 FROM availability_observations
 WHERE target_id = ? AND timeline_at_ns >= COALESCE((
    SELECT MAX(timeline_at_ns) FROM availability_observations
    WHERE target_id = ? AND timeline_at_ns < ?
 ), ?) AND timeline_at_ns < ?
 ORDER BY timeline_at_ns, id`, targetID, targetID, start.UnixNano(), start.UnixNano(), end.UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	const maxIntervals = 1024
	result := make([]AvailabilityInterval, 0)
	var pending AvailabilityInterval
	flush := func(until time.Time) error {
		if pending.End.After(until) {
			pending.End = until
		}
		if !pending.End.After(pending.Start) {
			return nil
		}
		if n := len(result); n > 0 {
			last := &result[n-1]
			if last.End.Equal(pending.Start) && last.Revision == pending.Revision && last.Outcome == pending.Outcome {
				last.End = pending.End
				last.WindowReadings += pending.WindowReadings
				return nil
			}
		}
		if len(result) >= maxIntervals {
			return ErrAvailabilityDetailLimit
		}
		result = append(result, pending)
		return nil
	}
	for rows.Next() {
		var at, expiry int64
		var next AvailabilityInterval
		if err := rows.Scan(&at, &expiry, &next.Outcome, &next.Revision); err != nil {
			return nil, err
		}
		next.Start = time.Unix(0, at).UTC()
		next.End = time.Unix(0, expiry).UTC()
		if err := flush(next.Start); err != nil {
			return nil, err
		}
		// Count the original timestamp before clipping. A superseded row
		// with the same timestamp has zero duration and never reaches the sum.
		if !next.Start.Before(window.Start) && next.Start.Before(window.End) {
			next.WindowReadings = 1
		}
		if next.Start.Before(start) {
			next.Start = start.UTC()
		}
		pending = next
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := flush(end.UTC()); err != nil {
		return nil, err
	}
	return result, nil
}
