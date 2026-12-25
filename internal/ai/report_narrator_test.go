package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/reporting"
)

func TestParseReportNarratorResponse_Plain(t *testing.T) {
	t.Parallel()
	raw := `{
  "health_status": "WARNING",
  "health_message": "Memory pressure",
  "executive_summary": "Memory ran hot all week.",
  "observations": [{"text": "Mem averaged 92%", "severity": "warning"}],
  "recommendations": ["Add RAM"],
  "period_comparison": "Up from 65% last week."
}`
	got, err := parseReportNarratorResponse(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.HealthStatus != "WARNING" {
		t.Errorf("HealthStatus = %q", got.HealthStatus)
	}
	if len(got.Observations) != 1 || got.Observations[0].Text != "Mem averaged 92%" {
		t.Errorf("Observations = %#v", got.Observations)
	}
	if got.PeriodComparison != "Up from 65% last week." {
		t.Errorf("PeriodComparison = %q", got.PeriodComparison)
	}
}

func TestParseReportNarratorResponse_StripsCodeFence(t *testing.T) {
	t.Parallel()
	raw := "```json\n{\"health_status\":\"HEALTHY\",\"health_message\":\"ok\",\"observations\":[],\"recommendations\":[]}\n```"
	got, err := parseReportNarratorResponse(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.HealthStatus != "HEALTHY" {
		t.Errorf("HealthStatus = %q", got.HealthStatus)
	}
}

func TestParseReportNarratorResponse_StripsBareFence(t *testing.T) {
	t.Parallel()
	raw := "```\n{\"health_status\":\"CRITICAL\",\"health_message\":\"x\",\"observations\":[],\"recommendations\":[]}\n```"
	got, err := parseReportNarratorResponse(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.HealthStatus != "CRITICAL" {
		t.Errorf("HealthStatus = %q", got.HealthStatus)
	}
}

func TestParseReportNarratorResponse_RejectsGarbage(t *testing.T) {
	t.Parallel()
	if _, err := parseReportNarratorResponse("not json at all"); err == nil {
		t.Fatal("expected error on non-JSON input")
	}
}

func TestNormalizeBulletSeverity(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"critical": reporting.NarrativeSeverityCritical,
		"HIGH":     reporting.NarrativeSeverityCritical,
		"danger":   reporting.NarrativeSeverityCritical,
		"warning":  reporting.NarrativeSeverityWarning,
		"medium":   reporting.NarrativeSeverityWarning,
		"info":     reporting.NarrativeSeverityInfo,
		"ok":       reporting.NarrativeSeverityOK,
		"good":     reporting.NarrativeSeverityOK,
		"healthy":  reporting.NarrativeSeverityOK,
		"":         reporting.NarrativeSeverityInfo, // unknown defaults to info
		"banana":   reporting.NarrativeSeverityInfo,
	}
	for input, want := range cases {
		if got := normalizeBulletSeverity(input); got != want {
			t.Errorf("normalizeBulletSeverity(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizeReportHealthStatus(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"HEALTHY":  "HEALTHY",
		"healthy":  "HEALTHY",
		"WARNING":  "WARNING",
		"Critical": "CRITICAL",
		"":         "",
		"unknown":  "",
	}
	for input, want := range cases {
		if got := normalizeReportHealthStatus(input); got != want {
			t.Errorf("normalizeReportHealthStatus(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestBuildReportNarratorPayload_PopulatesPriorAndFindings(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	in := reporting.NarrativeInput{
		Title:        "Node Report",
		ResourceType: "node",
		ResourceID:   "pve1",
		Period:       reporting.TimeRange{Start: now.Add(-time.Hour), End: now},
		PriorPeriod: &reporting.PriorPeriodInput{
			Period: reporting.TimeRange{Start: now.Add(-2 * time.Hour), End: now.Add(-time.Hour)},
			MetricStats: map[string]reporting.MetricStats{
				"cpu": {Avg: 50, Max: 60},
			},
		},
		Resource: &reporting.ResourceInfo{
			Name:        "pve1",
			DisplayName: "PVE 1",
			Status:      "online",
			Uptime:      3 * 86400,
			MemoryTotal: 16 * 1024 * 1024 * 1024,
			CPUCores:    8,
		},
		MetricStats: map[string]reporting.MetricStats{
			"cpu": {Avg: 70, Max: 95, Min: 30, Current: 80, Count: 12},
		},
		Alerts: []reporting.AlertInfo{
			{Type: "cpu", Level: "critical", Message: "spike"},
		},
		Findings: []reporting.FindingSummary{
			{Severity: "high", Title: "Patrol thing", Resolved: false},
		},
	}
	payload := buildReportNarratorPayload(in)
	if payload.Title != "Node Report" || payload.ResourceID != "pve1" {
		t.Fatalf("payload basics: %+v", payload)
	}
	if payload.Resource == nil || payload.Resource.UptimeDays != 3 {
		t.Errorf("Resource uptime: %#v", payload.Resource)
	}
	if payload.Resource.MemoryGB != 16 {
		t.Errorf("Resource memory: %v", payload.Resource.MemoryGB)
	}
	if payload.PriorPeriod == nil || payload.PriorPeriod.MetricStats["cpu"].Avg != 50 {
		t.Errorf("PriorPeriod: %#v", payload.PriorPeriod)
	}
	if len(payload.Alerts) != 1 || payload.Alerts[0].Resolved {
		t.Errorf("Alerts: %#v", payload.Alerts)
	}
	if len(payload.Findings) != 1 || payload.Findings[0].Title != "Patrol thing" {
		t.Errorf("Findings: %#v", payload.Findings)
	}
	if payload.MetricStats["cpu"].Max != 95 {
		t.Errorf("MetricStats: %#v", payload.MetricStats)
	}
}

func TestBuildReportNarratorPayload_OmitsEmptySections(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	payload := buildReportNarratorPayload(reporting.NarrativeInput{
		Period: reporting.TimeRange{Start: now.Add(-time.Hour), End: now},
	})
	if payload.Resource != nil {
		t.Errorf("Resource should be nil: %#v", payload.Resource)
	}
	if payload.PriorPeriod != nil {
		t.Errorf("PriorPeriod should be nil: %#v", payload.PriorPeriod)
	}
	if len(payload.Alerts) != 0 || len(payload.Findings) != 0 || len(payload.Disks) != 0 || len(payload.Storage) != 0 {
		t.Errorf("expected empty collections, got %#v", payload)
	}
}

func TestNarrate_RecordsCostEvent(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	svc := NewService(persistence, nil)
	svc.cfg = &config.AIConfig{Enabled: true, Model: "anthropic:claude-test"}
	svc.provider = &mockProvider{
		chatFunc: func(_ context.Context, _ providers.ChatRequest) (*providers.ChatResponse, error) {
			return &providers.ChatResponse{
				Content: `{
                                  "health_status": "HEALTHY",
                                  "health_message": "Quiet",
                                  "executive_summary": "All clear.",
                                  "observations": [{"text": "CPU steady at 30%", "severity": "ok"}],
                                  "recommendations": ["Carry on"],
                                  "period_comparison": ""
                                }`,
				Model:        "anthropic:claude-test",
				InputTokens:  120,
				OutputTokens: 45,
			}, nil
		},
	}

	in := reporting.NarrativeInput{
		ResourceType: "node",
		ResourceID:   "pve1",
		Period: reporting.TimeRange{
			Start: time.Now().Add(-time.Hour),
			End:   time.Now(),
		},
		MetricStats: map[string]reporting.MetricStats{
			"cpu": {Avg: 30, Max: 40},
		},
	}

	if _, err := svc.Narrate(context.Background(), in); err != nil {
		t.Fatalf("Narrate: %v", err)
	}

	events := svc.ListCostEvents(1)
	if len(events) != 1 {
		t.Fatalf("expected 1 cost event, got %d", len(events))
	}
	ev := events[0]
	if ev.UseCase != reportNarratorUseCase {
		t.Errorf("UseCase = %q, want %q", ev.UseCase, reportNarratorUseCase)
	}
	if ev.InputTokens != 120 || ev.OutputTokens != 45 {
		t.Errorf("tokens = (%d, %d), want (120, 45)", ev.InputTokens, ev.OutputTokens)
	}
	if ev.TargetType != "node" || ev.TargetID != "pve1" {
		t.Errorf("target = (%q, %q), want (node, pve1)", ev.TargetType, ev.TargetID)
	}
	if ev.Provider != "anthropic" {
		t.Errorf("Provider = %q, want anthropic", ev.Provider)
	}
}

func TestNarrate_RecordsCostEvenOnParseFailure(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	svc := NewService(persistence, nil)
	svc.cfg = &config.AIConfig{Enabled: true, Model: "anthropic:claude-test"}
	svc.provider = &mockProvider{
		chatFunc: func(_ context.Context, _ providers.ChatRequest) (*providers.ChatResponse, error) {
			return &providers.ChatResponse{
				Content:      "not json",
				Model:        "anthropic:claude-test",
				InputTokens:  100,
				OutputTokens: 10,
			}, nil
		},
	}

	in := reporting.NarrativeInput{ResourceType: "node", ResourceID: "pve1"}
	if _, err := svc.Narrate(context.Background(), in); err == nil {
		t.Fatal("expected parse error, got nil")
	}

	events := svc.ListCostEvents(1)
	if len(events) != 1 {
		t.Fatalf("failed parse should still record cost (provider was billed); got %d events", len(events))
	}
	if events[0].InputTokens != 100 || events[0].OutputTokens != 10 {
		t.Errorf("tokens = (%d, %d), want (100, 10)", events[0].InputTokens, events[0].OutputTokens)
	}
}

func TestBuildReportNarratorPayload_PeriodFormatting(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	payload := buildReportNarratorPayload(reporting.NarrativeInput{
		Period: reporting.TimeRange{Start: start, End: end},
	})
	if !strings.HasPrefix(payload.Period.Start, "2026-01-15") {
		t.Errorf("Period.Start = %q", payload.Period.Start)
	}
	if payload.Period.Hours != 24 {
		t.Errorf("Period.Hours = %d, want 24", payload.Period.Hours)
	}
}

// A node alert that moved to its Pulse agent closed without recovering, so the
// model must not see it as resolved: it gets the engine's account instead.
func TestBuildReportNarratorPayload_HandoverIsNotARecovery(t *testing.T) {
	t.Parallel()
	resolvedAt := time.Date(2026, 10, 6, 15, 0, 0, 0, time.UTC)
	summary := "Alert moved to pve1 (Host Agent). This is not a recovery: check the agent for the current reading."
	payload := buildReportNarratorPayload(reporting.NarrativeInput{
		Alerts: []reporting.AlertInfo{
			{
				Type:         "memory",
				Level:        "warning",
				Message:      "Node memory at 95%",
				ResolvedTime: &resolvedAt,
				Resolution: &reporting.AlertResolution{
					Reason:              reporting.AlertResolutionMovedToAgent,
					SuccessorResourceID: "agent:host-1",
					SuccessorName:       "pve1 (Host Agent)",
					Summary:             summary,
				},
			},
			{Type: "cpu", Level: "warning", Message: "Node CPU at 91%", ResolvedTime: &resolvedAt},
			{Type: "memory", Level: "warning", Message: "Agent memory at 94%", ResourceID: "agent:host-1"},
		},
	})
	if len(payload.Alerts) != 3 {
		t.Fatalf("alerts = %+v", payload.Alerts)
	}
	moved, recovered, successor := payload.Alerts[0], payload.Alerts[1], payload.Alerts[2]
	if moved.Resolved || moved.Resolution != summary || !moved.SuccessorAlertListed {
		t.Fatalf("moved alert must carry its resolution, point at the listed agent alert and not read as resolved, got %+v", moved)
	}
	if successor.Resolved || successor.Resolution != "" || successor.SuccessorAlertListed {
		t.Fatalf("the agent's open alert is an ordinary open alert, got %+v", successor)
	}
	if !recovered.Resolved || recovered.Resolution != "" {
		t.Fatalf("an ordinary recovery stays resolved, got %+v", recovered)
	}
	if !strings.Contains(reportNarratorSystemPrompt, `An alert with a "resolution" closed without recovering`) ||
		!strings.Contains(reportNarratorSystemPrompt, `"successor_alert_listed": true`) {
		t.Fatal("system prompt must tell the model a resolution is not a recovery and how to count it once")
	}
}

// A disk that reports no wear is stored as -1. Sent as a number it met the
// prompt's "life left <= 30" rule, so an ordinary hard drive could be written
// up as worn out.
func TestBuildReportNarratorPayload_UnreportedDiskWearIsAbsent(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(buildReportNarratorPayload(reporting.NarrativeInput{Disks: []reporting.DiskInfo{
		{Device: "/dev/sda", Type: "hdd", Health: "PASSED", WearLevel: -1},
		{Device: "/dev/nvme0n1", Type: "nvme", Health: "PASSED", WearLevel: 22},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "-1") {
		t.Fatalf("unreported wear reached the model as a number: %s", raw)
	}
	if !strings.Contains(string(raw), `"life_remaining_percent":22`) {
		t.Fatalf("reported life left is missing: %s", raw)
	}
	if !strings.Contains(reportNarratorSystemPrompt, "life_remaining_percent <= 30") {
		t.Fatal("prompt rule does not name the payload's field")
	}
}
