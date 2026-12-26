package api

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

func TestPatrolInvestigationMeasurementsDoNotRequireSurvivingFindings(t *testing.T) {
	p := config.NewConfigPersistence(t.TempDir())
	now := time.Now().UTC()
	if err := p.EnsurePatrolInvestigationTelemetry(now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	store := newTestInvestigationStore()
	session := store.Create("deleted-finding", "chat-session")
	session.Status = aicontracts.InvestigationStatusCompleted
	session.CompletedAt = &now
	session.Outcome = aicontracts.OutcomeFixQueued
	store.Update(session)
	h := &AISettingsHandler{defaultPersistence: p, investigationStores: map[string]aicontracts.InvestigationStore{"default": store}}
	closed := false
	h.closePatrolInvestigationRun("default", session, func(s *aicontracts.InvestigationSession) { closed = true })
	if !closed || p.PatrolInvestigationTelemetry(time.Now().UTC()).Runs != 1 {
		t.Fatal("close lost the measurement without a finding service")
	}
	// Later transitions must update the same closed run even though no finding
	// or Patrol service remains available to receive its UI projection.
	audit := unifiedresources.ActionAuditRecord{ID: "action", State: unifiedresources.ActionStateExpired,
		Origin: &unifiedresources.ActionOrigin{Surface: patrolActionOriginSurface, FindingID: session.FindingID, InvestigationID: session.ID, ProposalID: "proposal"}}
	h.applyPatrolActionAudit("default", audit)
	got := p.PatrolInvestigationTelemetry(time.Now().UTC())
	if !got.Available || got.Runs != 1 || got.Outcomes["fix_queued"] != 0 || got.Outcomes["needs_attention"] != 1 || got.Handoffs[aicontracts.HandoffActionExpired] != 1 {
		t.Fatalf("expired action projection: %+v", got)
	}
	// Replay must not add another outcome or rely on finding hydration.
	h.applyPatrolActionAudit("default", audit)
	if p.PatrolInvestigationTelemetry(time.Now().UTC()).Runs != 1 {
		t.Fatal("replayed transition double-counted")
	}
}

func TestPatrolInvestigationMeasurementClosesAfterFindingWasRemoved(t *testing.T) {
	p := config.NewConfigPersistence(t.TempDir())
	now := time.Now().UTC()
	if err := p.EnsurePatrolInvestigationTelemetry(now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	sessions := newTestInvestigationStore()
	s := sessions.Create("removed-finding", "session")
	s.Status = aicontracts.InvestigationStatusCompleted
	s.CompletedAt = &now
	s.Outcome = aicontracts.OutcomeNeedsAttention
	s.HandoffReason = aicontracts.HandoffHumanDecision
	sessions.Update(s)
	h := &AISettingsHandler{defaultPersistence: p}
	// No finding store at all: the closed-run measurement must still land.
	adapter := orchestratorFindingsAdapter{sessions: sessions, measured: func(s *aicontracts.InvestigationSession) { h.recordInvestigationMeasurement("tenant", s) }}
	if adapter.Update(&aicontracts.Finding{ID: s.FindingID, InvestigationSessionID: s.SessionID, InvestigationStatus: string(s.Status)}) {
		t.Fatal("missing finding unexpectedly updated")
	}
	got := p.PatrolInvestigationTelemetry(time.Now().UTC())
	if !got.Available || got.Runs != 1 || got.Handoffs[aicontracts.HandoffHumanDecision] != 1 {
		t.Fatalf("cleanup erased closing measurement: %+v", got)
	}
}

// First startup may create only the content-free ledger. It must neither
// rewrite retained customer state nor fabricate outcomes for old sessions.
func TestPatrolInvestigationMeasurementInitializationPreservesRetainedHistory(t *testing.T) {
	f := newHistoryReadFixture(t)
	p := f.handler.defaultPersistence
	ledger := filepath.Join(p.SharedInstallationDataDir(), "patrol_investigation_telemetry.json")
	if err := os.Remove(ledger); err != nil {
		t.Fatal(err)
	}
	before := historyFixtureFiles(t, f.root)
	f.handler.setupInvestigationOrchestrator("default", f.services["default"])
	after := historyFixtureFiles(t, f.root)
	relative, err := filepath.Rel(f.root, ledger)
	if err != nil {
		t.Fatal(err)
	}
	if _, created := after[relative]; !created {
		t.Fatal("first setup did not create measurement metadata")
	}
	delete(after, relative)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("measurement initialization changed retained history, chat or credentials")
	}
	info, err := os.Stat(ledger)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("measurement history must remain private to this installation")
	}
	got := p.PatrolInvestigationTelemetry(time.Now().UTC())
	if !got.Available || got.ObservationDays != 0 || got.Runs != 0 {
		t.Fatalf("old retained sessions were backfilled into a new observation window: %+v", got)
	}
}

type replayStore struct {
	aicontracts.InvestigationStore
	rows        []*aicontracts.InvestigationSession
	full, light int
}

func (s *replayStore) GetAll() []*aicontracts.InvestigationSession {
	s.full++
	return s.rows
}

type measurementStore struct{ *replayStore }

func (s measurementStore) InvestigationMeasurementSessions() []*aicontracts.InvestigationSession {
	s.light++
	return s.rows
}

func TestPatrolInvestigationMeasurementReplay(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		lightweight, enabled bool
		wantFull, wantLight  int
	}{
		{"legacy", false, true, 1, 0},
		{"lightweight", true, true, 0, 1},
		{"opted out", true, false, 0, 0},
		{"legacy opted out", false, false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := config.NewConfigPersistence(t.TempDir())
			if err := p.SaveSystemSettings(config.SystemSettings{TelemetryEnabled: &tc.enabled}); err != nil {
				t.Fatal(err)
			}
			if ok, err := p.EnsurePatrolInvestigationTelemetryWithRootConsent(p, time.Now(), config.TelemetryConsentGeneration()); err != nil || ok != tc.enabled {
				t.Fatalf("consent: %v, %v", ok, err)
			}
			now := time.Now().UTC()
			s := &replayStore{rows: []*aicontracts.InvestigationSession{
				{ID: "closed", Status: "completed", CompletedAt: &now, Outcome: aicontracts.OutcomeCannotFix, CommandsDisabled: &aicontracts.CommandsDisabledHost{}},
				{ID: "expired", Status: "needs_attention", CompletedAt: &now, Outcome: aicontracts.OutcomeNeedsAttention, Action: &aicontracts.ActionReference{State: "expired"}},
				{ID: "open", Status: "running", CompletedAt: &now},
			}}
			var store aicontracts.InvestigationStore = s
			if tc.lightweight {
				store = measurementStore{s}
			}
			h := &AISettingsHandler{defaultPersistence: p}
			h.initializeInvestigationMeasurements("site", store)
			if s.full != tc.wantFull || s.light != tc.wantLight {
				t.Fatalf("full reads %d, measurement reads %d", s.full, s.light)
			}
			if !tc.enabled {
				return
			}
			got := p.PatrolInvestigationTelemetryReadOnly(time.Now())
			if !got.Available || got.Runs != 2 || got.Outcomes["cannot_fix"] != 1 || got.Outcomes["needs_attention"] != 1 || got.Handoffs[aicontracts.HandoffCommandsDisabled] != 1 || got.Handoffs[aicontracts.HandoffActionExpired] != 1 {
				t.Fatalf("replay: %+v", got)
			}
			h.initializeInvestigationMeasurements("site", store)
			h.initializeInvestigationMeasurements("second", store)
			if got := p.PatrolInvestigationTelemetryReadOnly(time.Now()); got.Runs != 4 {
				t.Fatalf("replay not deduplicated per organization: %+v", got)
			}
		})
	}
}
