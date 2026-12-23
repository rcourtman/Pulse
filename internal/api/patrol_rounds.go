package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

// patrolRoundResourceView carries only what needs somebody, so that a big
// installation stays cheap to list. One resource can be read in full.
type patrolRoundResourceView struct {
	ResourceID string                `json:"resource_id"`
	Name       string                `json:"name"`
	Type       string                `json:"type"`
	State      ai.PatrolRoundState   `json:"state"`
	Issues     []ai.PatrolRoundCheck `json:"issues,omitempty"`
	// Repeats is set for the agent inside a guest that is listed itself, so that
	// one machine isn't named twice.
	Repeats bool `json:"repeats,omitempty"`
}

// patrolRoundCheckTotals says how one check went everywhere.
type patrolRoundCheckTotals struct {
	ID        ai.PatrolRoundCheckID `json:"id"`
	OK        int                   `json:"ok"`
	Notes     int                   `json:"notes"`
	Attention int                   `json:"attention"`
	Unknown   int                   `json:"unknown"`
	// Gaps are the reasons Patrol couldn't check, most common first.
	Gaps []patrolRoundGap `json:"gaps,omitempty"`
	// Noted is what is worth knowing, and where.
	Noted []patrolRoundGap `json:"noted,omitempty"`
}

type patrolRoundGap struct {
	Summary     string   `json:"summary"`
	ResourceIDs []string `json:"resource_ids"`
}

type patrolRoundsView struct {
	Enabled bool `json:"enabled"`
	// CompletedAt is absent until the first round after a start.
	CompletedAt     *time.Time                `json:"completed_at,omitempty"`
	NextAt          *time.Time                `json:"next_at,omitempty"`
	IntervalSeconds int                       `json:"interval_seconds,omitempty"`
	Total           int                       `json:"total"`
	Attention       int                       `json:"attention"`
	Checks          []patrolRoundCheckTotals  `json:"checks"`
	Resources       []patrolRoundResourceView `json:"resources"`
	// Instructions and UpdateSchedules count what people gave Patrol to do. They
	// are there with the rounds off too, because a schedule keeps running then.
	Instructions    int `json:"instructions,omitempty"`
	UpdateSchedules int `json:"update_schedules,omitempty"`
}

type patrolRoundRequest struct {
	// Enabled turns the rounds on or off, and Now asks for one right away.
	// Without either, the other fields accept a problem.
	Enabled    *bool                 `json:"enabled,omitempty"`
	Now        bool                  `json:"now,omitempty"`
	ResourceID string                `json:"resource_id"`
	Check      ai.PatrolRoundCheckID `json:"check"`
	Accepted   bool                  `json:"accepted"`
}

func newPatrolRoundsView(round *ai.PatrolRound) patrolRoundsView {
	view := patrolRoundsView{Checks: []patrolRoundCheckTotals{}, Resources: []patrolRoundResourceView{}}
	if round == nil {
		return view
	}
	view.CompletedAt, view.NextAt = &round.CompletedAt, &round.NextAt
	view.IntervalSeconds = int(round.NextAt.Sub(round.CompletedAt).Seconds())
	view.Total, view.Attention = round.Total, round.Attention
	for _, looked := range round.Resources {
		item := patrolRoundResourceView{ResourceID: looked.ResourceID, Name: looked.Name, Type: string(looked.Type), State: looked.State(), Repeats: looked.Repeats()}
		for _, check := range looked.Checks {
			if check.State == ai.PatrolRoundAttention {
				item.Issues = append(item.Issues, check)
			}
		}
		view.Resources = append(view.Resources, item)
		if !looked.Repeats() {
			view.count(looked)
		}
	}
	for i := range view.Checks {
		slices.SortStableFunc(view.Checks[i].Gaps, func(a, b patrolRoundGap) int { return len(b.ResourceIDs) - len(a.ResourceIDs) })
	}
	return view
}

func (v *patrolRoundsView) count(looked ai.PatrolRoundResource) {
	for _, check := range looked.Checks {
		at := slices.IndexFunc(v.Checks, func(totals patrolRoundCheckTotals) bool { return totals.ID == check.ID })
		if at < 0 {
			at = len(v.Checks)
			v.Checks = append(v.Checks, patrolRoundCheckTotals{ID: check.ID})
		}
		totals := &v.Checks[at]
		switch {
		case check.State == ai.PatrolRoundAttention && !check.Accepted:
			totals.Attention++
		case check.State == ai.PatrolRoundAttention, check.State == ai.PatrolRoundNote:
			totals.Notes++
			totals.Noted = addPatrolRoundGap(totals.Noted, check.Summary, looked.ResourceID)
		case check.State == ai.PatrolRoundOK:
			totals.OK++
		default:
			totals.Unknown++
			totals.Gaps = addPatrolRoundGap(totals.Gaps, check.Summary, looked.ResourceID)
		}
	}
}

// addPatrolRoundGap keeps one entry for everything that says the same.
func addPatrolRoundGap(gaps []patrolRoundGap, summary, resourceID string) []patrolRoundGap {
	at := slices.IndexFunc(gaps, func(gap patrolRoundGap) bool { return gap.Summary == summary })
	if at < 0 {
		at = len(gaps)
		gaps = append(gaps, patrolRoundGap{Summary: summary})
	}
	gaps[at].ResourceIDs = append(gaps[at].ResourceIDs, resourceID)
	return gaps
}

// HandlePatrolRounds shows what Patrol found on its last round. It needs no AI
// and no Pro license.
func (h *AISettingsHandler) HandlePatrolRounds(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	patrol := h.patrolServiceForRequest(r)
	if patrol == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "patrol_rounds_unavailable", "Patrol is unavailable")
		return
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var request patrolRoundRequest
		if err := decodePatrolObjectiveRequest(w, r, &request); err != nil {
			writeJSONError(w, http.StatusBadRequest, "patrol_rounds_invalid", "Invalid request")
			return
		}
		if request.Enabled != nil {
			err := patrol.SetRoundsOn(*request.Enabled)
			event := "patrol_rounds_turned_off"
			if *request.Enabled {
				event = "patrol_rounds_turned_on"
			}
			LogAuditEventForTenant(GetOrgID(r.Context()), event, auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, err == nil, "")
			if err != nil {
				log.Error().Err(err).Msg("Patrol rounds could not be turned on or off")
				writeJSONError(w, http.StatusInternalServerError, "patrol_rounds_not_saved", "Pulse could not save that. Try again.")
				return
			}
			if *request.Enabled {
				patrol.MakeRoundNow(time.Now().UTC())
			}
			break
		}
		if request.Now {
			patrol.MakeRoundNow(time.Now().UTC())
			break
		}
		err := patrol.AcceptRoundCheck(strings.TrimSpace(request.ResourceID), request.Check, request.Accepted)
		detail := "Accepted " + string(request.Check) + " on " + request.ResourceID
		if !request.Accepted {
			detail = "No longer accepts " + string(request.Check) + " on " + request.ResourceID
		}
		LogAuditEventForTenant(GetOrgID(r.Context()), "patrol_round_check_accepted", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, err == nil, detail)
		switch {
		case errors.Is(err, ai.ErrPatrolRoundNotFound):
			writeJSONError(w, http.StatusNotFound, "patrol_round_check_not_found", "That is no longer a problem.")
			return
		case err != nil:
			log.Error().Err(err).Msg("Patrol could not save what was accepted")
			writeJSONError(w, http.StatusInternalServerError, "patrol_rounds_not_saved", "Pulse could not save that. Try again.")
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
		return
	}

	round := patrol.LatestRound()
	if r.URL.Query().Has("log") {
		entries := patrol.Log()
		if entries == nil {
			entries = []ai.PatrolLogEntry{}
		}
		writePatrolObjectiveJSON(w, http.StatusOK, map[string]any{"log": entries})
		return
	}
	resourceID := strings.TrimSpace(r.URL.Query().Get("resource_id"))
	if resourceID == "" {
		view := newPatrolRoundsView(round)
		view.Enabled = patrol.RoundsOn()
		view.Instructions = len(patrol.GetObjectiveStore().List(false, time.Now().UTC()))
		view.UpdateSchedules = len(patrol.GetUpdatePlanStore().List())
		writePatrolObjectiveJSON(w, http.StatusOK, view)
		return
	}
	response := struct {
		CompletedAt *time.Time            `json:"completed_at,omitempty"`
		Checks      []ai.PatrolRoundCheck `json:"checks"`
	}{Checks: []ai.PatrolRoundCheck{}}
	if round != nil {
		response.CompletedAt = &round.CompletedAt
		for _, looked := range round.Resources {
			if looked.ResourceID == resourceID {
				response.Checks = looked.Checks
			}
		}
	}
	writePatrolObjectiveJSON(w, http.StatusOK, response)
}
