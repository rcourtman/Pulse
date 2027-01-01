package tools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type stubBaselineProvider struct {
	baselines map[string]map[string]*MetricBaseline
}

func (s *stubBaselineProvider) GetBaseline(resourceID, metric string) *MetricBaseline {
	if s.baselines == nil {
		return nil
	}
	if metrics, ok := s.baselines[resourceID]; ok {
		return metrics[metric]
	}
	return nil
}

func (s *stubBaselineProvider) GetAllBaselines() map[string]map[string]*MetricBaseline {
	return s.baselines
}

type stubPatternProvider struct {
	patterns    []Pattern
	predictions []Prediction
}

func (s *stubPatternProvider) GetPatterns() []Pattern {
	return s.patterns
}

func (s *stubPatternProvider) GetPredictions() []Prediction {
	return s.predictions
}

type stubFindingsManager struct {
	resolveErr error
	dismissErr error
}

func (s *stubFindingsManager) ResolveFinding(string, string) error {
	return s.resolveErr
}

func (s *stubFindingsManager) DismissFinding(string, string, string) error {
	return s.dismissErr
}

func TestExecuteGetMetrics(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{StateProvider: &mockStateProvider{}})
	result, _ := executor.executeGetMetrics(context.Background(), map[string]interface{}{"period": "24h"})
	if result.IsError || result.Content[0].Text == "" {
		t.Fatal("expected metrics not available message")
	}

	metricsProv := &mockMetricsHistoryProvider{}
	metricsProv.On("GetAllMetricsSummary", mock.Anything).Return(map[string]ResourceMetricsSummary{
		"res1": {ResourceID: "res1"},
	}, nil)
	metricsProv.On("GetResourceMetrics", "res1", mock.Anything).Return([]MetricPoint{
		{CPU: 1, Memory: 2},
	}, nil)
	executor.metricsHistory = metricsProv
	result, _ = executor.executeGetMetrics(context.Background(), map[string]interface{}{
		"period":      "bad",
		"resource_id": "res1",
	})
	var resp MetricsResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &resp); err != nil {
		t.Fatalf("decode metrics response: %v", err)
	}
	if resp.ResourceID != "res1" || len(resp.Points) != 1 {
		t.Fatalf("unexpected metrics response: %+v", resp)
	}

	result, _ = executor.executeGetMetrics(context.Background(), map[string]interface{}{
		"period": "7d",
	})
	if err := json.Unmarshal([]byte(result.Content[0].Text), &resp); err != nil {
		t.Fatalf("decode metrics response: %v", err)
	}
	if resp.Summary == nil || resp.Period != "7d" {
		t.Fatalf("unexpected metrics summary: %+v", resp)
	}
}

func TestExecuteGetBaselinesAndPatterns(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{StateProvider: &mockStateProvider{}})
	result, _ := executor.executeGetBaselines(context.Background(), map[string]interface{}{})
	if result.IsError {
		t.Fatal("expected baselines not available message")
	}

	executor.baselineProvider = &stubBaselineProvider{
		baselines: map[string]map[string]*MetricBaseline{
			"res1": {"cpu": {Mean: 1}},
		},
	}
	result, _ = executor.executeGetBaselines(context.Background(), map[string]interface{}{
		"resource_id": "res1",
	})
	var baselines BaselinesResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &baselines); err != nil {
		t.Fatalf("decode baselines: %v", err)
	}
	if baselines.ResourceID != "res1" || baselines.Baselines["res1"]["cpu"].Mean != 1 {
		t.Fatalf("unexpected baselines: %+v", baselines)
	}

	result, _ = executor.executeGetPatterns(context.Background(), map[string]interface{}{})
	if result.IsError {
		t.Fatal("expected patterns not available message")
	}

	executor.patternProvider = &stubPatternProvider{
		patterns:    []Pattern{{ResourceID: "r1"}},
		predictions: []Prediction{{ResourceID: "r2"}},
	}
	result, _ = executor.executeGetPatterns(context.Background(), map[string]interface{}{})
	var patterns PatternsResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &patterns); err != nil {
		t.Fatalf("decode patterns: %v", err)
	}
	if len(patterns.Patterns) != 1 || len(patterns.Predictions) != 1 {
		t.Fatalf("unexpected patterns: %+v", patterns)
	}
}

func TestBaselinesResponseUsesCanonicalEmptyCollections(t *testing.T) {
	payload, err := json.Marshal(EmptyBaselinesResponse())
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(payload, &decoded))

	values, ok := decoded["baselines"].(map[string]any)
	if !ok || len(values) != 0 {
		t.Fatalf("expected baselines to be an empty object, got %T (%v)", decoded["baselines"], decoded["baselines"])
	}
}

func TestExecuteListResolvedAlerts(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{})
	result, _ := executor.executeListResolvedAlerts(context.Background(), map[string]interface{}{})
	if result.Content[0].Text != "Alert provider not available." {
		t.Fatalf("unexpected response: %s", result.Content[0].Text)
	}

	alertProv := &mockAlertProvider{}
	executor.alertProvider = alertProv

	alertProv.On("GetRecentlyResolved", 24*60).Return([]models.ResolvedAlert{}).Once()
	result, _ = executor.executeListResolvedAlerts(context.Background(), map[string]interface{}{})
	if result.Content[0].Text != "No recently resolved alerts." {
		t.Fatalf("unexpected response: %s", result.Content[0].Text)
	}

	now := time.Now()
	alertProv.On("GetRecentlyResolved", 24*60).Return([]models.ResolvedAlert{
		{
			Alert: models.Alert{
				ID:           "a1",
				Type:         "cpu",
				Level:        "warning",
				ResourceID:   "r1",
				ResourceName: "node1",
				Node:         "node1",
				Instance:     "i1",
				Message:      "msg",
				Value:        1,
				Threshold:    2,
				StartTime:    now,
			},
			ResolvedTime: now,
		},
		{
			Alert: models.Alert{
				ID:           "a2",
				Type:         "disk",
				Level:        "critical",
				ResourceID:   "r2",
				ResourceName: "node2",
				Node:         "node2",
				Instance:     "i2",
				Message:      "msg2",
				Value:        3,
				Threshold:    4,
				StartTime:    now,
			},
			ResolvedTime: now,
		},
	})

	result, _ = executor.executeListResolvedAlerts(context.Background(), map[string]interface{}{
		"type":  "cpu",
		"level": "warning",
		"limit": 1,
	})

	var resp ResolvedAlertsResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &resp); err != nil {
		t.Fatalf("decode resolved alerts: %v", err)
	}
	if len(resp.Alerts) != 1 || resp.Alerts[0].ID != "a1" {
		t.Fatalf("unexpected resolved alerts: %+v", resp)
	}
	if resp.Alerts[0].Resolution != "" || resp.Alerts[0].SuccessorResourceID != "" {
		t.Fatalf("a recovery must not carry a resolution: %+v", resp.Alerts[0])
	}
}

// A node alert handed to its Pulse agent closes without recovering, so the
// assistant must see that, and where the condition went, instead of a plain
// resolve it would read as the node being healthy again.
func TestExecuteListResolvedAlertsReportsHandover(t *testing.T) {
	alertProv := &mockAlertProvider{}
	executor := NewPulseToolExecutor(ExecutorConfig{})
	executor.alertProvider = alertProv
	now := time.Now()
	summary := "Alert moved to pve1 (Host Agent). This is not a recovery: check the agent for the current reading."
	alertProv.On("GetRecentlyResolved", 24*60).Return([]models.ResolvedAlert{{
		Alert: models.Alert{
			ID:           "pve1-memory",
			Type:         "memory",
			Level:        "warning",
			ResourceID:   "pve1",
			ResourceName: "pve1",
			Message:      "Memory usage at 95%",
			StartTime:    now.Add(-time.Hour),
			Resolution: &models.AlertResolution{
				Reason:              "moved_to_agent",
				SuccessorResourceID: "agent-pve1",
				SuccessorName:       "pve1 (Host Agent)",
				Summary:             summary,
			},
		},
		ResolvedTime: now,
	}})

	result, _ := executor.executeListResolvedAlerts(context.Background(), map[string]interface{}{})
	var resp ResolvedAlertsResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &resp); err != nil {
		t.Fatalf("decode resolved alerts: %v", err)
	}
	if len(resp.Alerts) != 1 ||
		resp.Alerts[0].Resolution != summary ||
		resp.Alerts[0].SuccessorResourceID != "agent-pve1" {
		t.Fatalf("resolved alerts = %+v, want the handover and its successor", resp.Alerts)
	}
}

func TestExecuteListAlertsAndFindings(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{StateProvider: &mockStateProvider{}})
	result, _ := executor.executeListAlerts(context.Background(), map[string]interface{}{})
	if result.IsError {
		t.Fatal("expected alerts not available message")
	}

	alertProv := &mockAlertProvider{}
	alertProv.On("GetActiveAlerts").Return([]ActiveAlert{
		{ID: "a1", Severity: "warning"},
		{ID: "a2", Severity: "critical"},
	})
	alertProv.On("GetRecentlyResolved", mock.Anything).Return([]models.ResolvedAlert{})
	executor.alertProvider = alertProv
	result, _ = executor.executeListAlerts(context.Background(), map[string]interface{}{
		"severity": "critical",
		"limit":    float64(1),
	})
	var alerts AlertsResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &alerts); err != nil {
		t.Fatalf("decode alerts: %v", err)
	}
	if alerts.Count != 1 || alerts.Alerts[0].ID != "a2" {
		t.Fatalf("unexpected alerts: %+v", alerts)
	}

	findingsProv := &mockFindingsProvider{}
	findingsProv.On("GetActiveFindings").Return([]Finding{{ID: "f1", Severity: "warning"}})
	findingsProv.On("GetDismissedFindings").Return([]Finding{{ID: "f2", Severity: "info"}})
	executor.findingsProvider = findingsProv
	result, _ = executor.executeListFindings(context.Background(), map[string]interface{}{
		"include_dismissed": true,
		"severity":          "warning",
	})
	var findings FindingsResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &findings); err != nil {
		t.Fatalf("decode findings: %v", err)
	}
	if findings.Counts.Active != 1 || findings.Counts.Dismissed != 0 {
		t.Fatalf("unexpected counts: %+v", findings.Counts)
	}
	if len(findings.Active) != 1 || len(findings.Dismissed) != 0 {
		t.Fatalf("unexpected findings: %+v", findings)
	}
}

func TestExecuteResolveAndDismissFinding(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{StateProvider: &mockStateProvider{}})
	result, _ := executor.executeResolveFinding(context.Background(), map[string]interface{}{})
	if !result.IsError {
		t.Fatal("expected error without findings manager")
	}

	executor.findingsManager = &stubFindingsManager{resolveErr: errors.New("resolve")}
	result, _ = executor.executeResolveFinding(context.Background(), map[string]interface{}{
		agentcapabilities.FindingIDArgumentName:      "f1",
		agentcapabilities.ResolutionNoteArgumentName: "note",
	})
	if !result.IsError {
		t.Fatal("expected resolve error")
	}

	executor.findingsManager = &stubFindingsManager{}
	result, _ = executor.executeResolveFinding(context.Background(), map[string]interface{}{
		agentcapabilities.FindingIDArgumentName: "f1",
	})
	var resolveResp map[string]interface{}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &resolveResp); err != nil {
		t.Fatalf("decode resolve response: %v", err)
	}
	if resolveResp["success"] != true {
		t.Fatalf("unexpected resolve response without note: %+v", resolveResp)
	}

	executor.findingsManager = &stubFindingsManager{dismissErr: errors.New("dismiss")}
	result, _ = executor.executeDismissFinding(context.Background(), map[string]interface{}{
		agentcapabilities.FindingIDArgumentName: "f1",
		agentcapabilities.ReasonArgumentName:    "not_an_issue",
		agentcapabilities.NoteArgumentName:      "note",
	})
	if !result.IsError {
		t.Fatal("expected dismiss error")
	}

	executor.findingsManager = &stubFindingsManager{}
	result, _ = executor.executeDismissFinding(context.Background(), map[string]interface{}{
		agentcapabilities.FindingIDArgumentName: "f1",
		agentcapabilities.ReasonArgumentName:    "not_an_issue",
	})
	var dismissWithoutNoteResp map[string]interface{}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &dismissWithoutNoteResp); err != nil {
		t.Fatalf("decode dismiss response without note: %v", err)
	}
	if dismissWithoutNoteResp["success"] != true {
		t.Fatalf("unexpected dismiss response without note: %+v", dismissWithoutNoteResp)
	}

	result, _ = executor.executeDismissFinding(context.Background(), map[string]interface{}{
		agentcapabilities.FindingIDArgumentName: "f1",
		agentcapabilities.ReasonArgumentName:    "not_an_issue",
		agentcapabilities.NoteArgumentName:      "note",
	})
	var okResp map[string]interface{}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &okResp); err != nil {
		t.Fatalf("decode dismiss response: %v", err)
	}
	if okResp["success"] != true {
		t.Fatalf("unexpected dismiss response: %+v", okResp)
	}
}

func TestAlertsToolUsesSharedFindingLifecycleVocabulary(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{StateProvider: &mockStateProvider{}})
	var alerts Tool
	for _, tool := range executor.ListTools() {
		if tool.Name == "pulse_alerts" {
			alerts = tool
			break
		}
	}
	if alerts.Name == "" {
		t.Fatal("pulse_alerts tool not registered")
	}

	for _, field := range []string{
		agentcapabilities.FindingIDArgumentName,
		agentcapabilities.ResolutionNoteArgumentName,
		agentcapabilities.ReasonArgumentName,
		agentcapabilities.NoteArgumentName,
	} {
		if _, ok := alerts.InputSchema.Properties[field]; !ok {
			t.Fatalf("pulse_alerts schema missing shared field %q: %#v", field, alerts.InputSchema.Properties)
		}
	}
}

func TestExecuteGetMetrics_InvalidResourceType(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{})
	result, _ := executor.executeGetMetrics(context.Background(), map[string]interface{}{
		"period":        "24h",
		"resource_type": "bad",
	})
	if !result.IsError {
		t.Fatal("expected error for invalid resource_type")
	}
}

func TestExecuteGetMetrics_RejectsLegacyUnderscoreResourceTypeAlias(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{})
	result, _ := executor.executeGetMetrics(context.Background(), map[string]interface{}{
		"period":        "24h",
		"resource_type": "system_container",
	})
	if !result.IsError {
		t.Fatal("expected error for legacy system_container resource_type")
	}

	result, _ = executor.executeGetMetrics(context.Background(), map[string]interface{}{
		"period":        "24h",
		"resource_type": "host",
	})
	if !result.IsError {
		t.Fatal("expected error for legacy host resource_type")
	}

	result, _ = executor.executeGetMetrics(context.Background(), map[string]interface{}{
		"period":        "24h",
		"resource_type": "container",
	})
	if !result.IsError {
		t.Fatal("expected error for legacy container resource_type")
	}
}

func TestExecuteGetMetrics_FilterAndPagination(t *testing.T) {
	metricsProv := &mockMetricsHistoryProvider{}
	metricsProv.On("GetAllMetricsSummary", mock.Anything).Return(map[string]ResourceMetricsSummary{
		"vm1": {ResourceID: "vm1", ResourceType: "vm"},
		"vm2": {ResourceID: "vm2", ResourceType: "vm"},
		"ct1": {ResourceID: "ct1", ResourceType: "container"},
	}, nil)

	executor := NewPulseToolExecutor(ExecutorConfig{
		StateProvider:  &mockStateProvider{},
		MetricsHistory: metricsProv,
	})

	result, _ := executor.executeGetMetrics(context.Background(), map[string]interface{}{
		"period":        "24h",
		"resource_type": "vm",
		"limit":         1,
		"offset":        1,
	})
	var resp MetricsResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &resp); err != nil {
		t.Fatalf("decode metrics response: %v", err)
	}
	if len(resp.Summary) != 1 {
		t.Fatalf("unexpected summary: %+v", resp.Summary)
	}
	if resp.Pagination == nil || resp.Pagination.Total != 2 || resp.Pagination.Offset != 1 {
		t.Fatalf("unexpected pagination: %+v", resp.Pagination)
	}

	result, _ = executor.executeGetMetrics(context.Background(), map[string]interface{}{
		"period":        "24h",
		"resource_type": "system-container",
	})
	resp = MetricsResponse{}
	if err := json.Unmarshal([]byte(result.Content[0].Text), &resp); err != nil {
		t.Fatalf("decode metrics response (system-container): %v", err)
	}
	if len(resp.Summary) != 1 {
		t.Fatalf("expected one system-container summary, got %+v", resp.Summary)
	}
	for _, metric := range resp.Summary {
		if metric.ResourceType != "system-container" {
			t.Fatalf("expected canonical system-container output type, got %q", metric.ResourceType)
		}
	}
}

func TestExecuteGetBaselines_FilterAndErrors(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{})
	result, _ := executor.executeGetBaselines(context.Background(), map[string]interface{}{
		"resource_type": "bad",
	})
	if !result.IsError {
		t.Fatal("expected error for invalid resource_type")
	}

	result, _ = executor.executeGetBaselines(context.Background(), map[string]interface{}{
		"resource_type": "system_container",
	})
	if !result.IsError {
		t.Fatal("expected error for legacy system_container resource_type")
	}
	result, _ = executor.executeGetBaselines(context.Background(), map[string]interface{}{
		"resource_type": "container",
	})
	if !result.IsError {
		t.Fatal("expected error for legacy container resource_type")
	}

	executor = NewPulseToolExecutor(ExecutorConfig{
		BaselineProvider: &stubBaselineProvider{
			baselines: map[string]map[string]*MetricBaseline{"100": {"cpu": {Mean: 1}}},
		},
	})
	result, _ = executor.executeGetBaselines(context.Background(), map[string]interface{}{
		"resource_type": "vm",
	})
	if !result.IsError {
		t.Fatal("expected error without state provider")
	}

	executor = NewPulseToolExecutor(ExecutorConfig{
		StateProvider: &mockStateProvider{state: models.StateSnapshot{
			VMs: []models.VM{{ID: "vm100", VMID: 100, Name: "vm-100"}, {ID: "vm101", VMID: 101, Name: "vm-101"}},
		}},
		BaselineProvider: &stubBaselineProvider{
			baselines: map[string]map[string]*MetricBaseline{
				"100": {"cpu": {Mean: 1}},
				"101": {"cpu": {Mean: 2}},
			},
		},
	})
	result, _ = executor.executeGetBaselines(context.Background(), map[string]interface{}{
		"resource_type": "vm",
		"limit":         1,
		"offset":        1,
	})
	var baselines BaselinesResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &baselines); err != nil {
		t.Fatalf("decode baselines: %v", err)
	}
	if len(baselines.Baselines) != 1 {
		t.Fatalf("unexpected baselines: %+v", baselines.Baselines)
	}
	if baselines.Pagination == nil || baselines.Pagination.Total != 2 || baselines.Pagination.Offset != 1 {
		t.Fatalf("unexpected pagination: %+v", baselines.Pagination)
	}
}

func TestExecuteGetPatterns_EmptySlices(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{})
	executor.patternProvider = &stubPatternProvider{}
	result, _ := executor.executeGetPatterns(context.Background(), map[string]interface{}{})
	var resp PatternsResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &resp); err != nil {
		t.Fatalf("decode patterns: %v", err)
	}
	if resp.Patterns == nil || resp.Predictions == nil {
		t.Fatal("expected non-nil slices")
	}
	if len(resp.Patterns) != 0 || len(resp.Predictions) != 0 {
		t.Fatalf("unexpected patterns: %+v", resp)
	}
}

func TestAlertAndMetricsResponsesUseCanonicalEmptyCollections(t *testing.T) {
	tests := []struct {
		name string
		raw  any
		keys []string
	}{
		{name: "alerts", raw: EmptyAlertsResponse(), keys: []string{"alerts"}},
		{name: "findings", raw: EmptyFindingsResponse(), keys: []string{"active", "dismissed"}},
		{name: "metrics", raw: EmptyMetricsResponse(), keys: []string{"points", "summary"}},
		{name: "patterns", raw: EmptyPatternsResponse(), keys: []string{"patterns", "predictions"}},
		{name: "resolved_alerts", raw: EmptyResolvedAlertsResponse(), keys: []string{"alerts"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := json.Marshal(tc.raw)
			if err != nil {
				t.Fatalf("marshal %s: %v", tc.name, err)
			}

			var decoded map[string]any
			if err := json.Unmarshal(payload, &decoded); err != nil {
				t.Fatalf("decode %s: %v", tc.name, err)
			}

			for _, key := range tc.keys {
				value, ok := decoded[key]
				if !ok {
					t.Fatalf("expected %s key %q to be present", tc.name, key)
				}
				switch key {
				case "summary":
					if object, ok := value.(map[string]any); !ok || len(object) != 0 {
						t.Fatalf("expected %s.%s to be an empty object, got %T (%v)", tc.name, key, value, value)
					}
				default:
					if values, ok := value.([]any); !ok || len(values) != 0 {
						t.Fatalf("expected %s.%s to be an empty array, got %T (%v)", tc.name, key, value, value)
					}
				}
			}
		})
	}
}

func TestExecuteListFindings_ResourceTypeFilter(t *testing.T) {
	executor := NewPulseToolExecutor(ExecutorConfig{})
	result, _ := executor.executeListFindings(context.Background(), map[string]interface{}{
		"resource_type": "bad",
	})
	if !result.IsError {
		t.Fatal("expected error for invalid resource_type")
	}

	result, _ = executor.executeListFindings(context.Background(), map[string]interface{}{
		"resource_type": "app_container",
	})
	if !result.IsError {
		t.Fatal("expected error for legacy app_container resource_type")
	}
	result, _ = executor.executeListFindings(context.Background(), map[string]interface{}{
		"resource_type": "container",
	})
	if !result.IsError {
		t.Fatal("expected error for legacy container resource_type")
	}
	result, _ = executor.executeListFindings(context.Background(), map[string]interface{}{
		"resource_type": "docker",
	})
	if !result.IsError {
		t.Fatal("expected error for legacy docker resource_type")
	}

	findingsProv := &mockFindingsProvider{}
	findingsProv.On("GetActiveFindings").Return([]Finding{
		{ID: "f1", Severity: "warning", ResourceType: "app-container", ResourceID: "r1"},
		{ID: "f2", Severity: "warning", ResourceType: "system-container", ResourceID: "r2"},
	})
	findingsProv.On("GetDismissedFindings").Return([]Finding{
		{ID: "f3", Severity: "warning", ResourceType: "app-container", ResourceID: "r3"},
	})

	executor.findingsProvider = findingsProv
	result, _ = executor.executeListFindings(context.Background(), map[string]interface{}{
		"resource_type":     "app-container",
		"include_dismissed": true,
		"limit":             1,
		"offset":            1,
	})
	var resp FindingsResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &resp); err != nil {
		t.Fatalf("decode findings: %v", err)
	}
	if resp.Counts.Active != 1 || resp.Counts.Dismissed != 1 {
		t.Fatalf("unexpected counts: %+v", resp.Counts)
	}
	if resp.Pagination == nil || resp.Pagination.Offset != 1 {
		t.Fatalf("unexpected pagination: %+v", resp.Pagination)
	}
}

func TestExecuteListFindings_SystemContainerFilterDoesNotMatchLegacyLXCLabel(t *testing.T) {
	findingsProv := &mockFindingsProvider{}
	findingsProv.On("GetActiveFindings").Return([]Finding{
		{ID: "f1", Severity: "warning", ResourceType: "system-container", ResourceID: "ct1"},
		{ID: "f2", Severity: "warning", ResourceType: "lxc container", ResourceID: "ct2"},
	})
	findingsProv.On("GetDismissedFindings").Return([]Finding{})

	executor := NewPulseToolExecutor(ExecutorConfig{})
	executor.findingsProvider = findingsProv

	result, _ := executor.executeListFindings(context.Background(), map[string]interface{}{
		"resource_type": "system-container",
	})
	var resp FindingsResponse
	if err := json.Unmarshal([]byte(result.Content[0].Text), &resp); err != nil {
		t.Fatalf("decode findings response: %v", err)
	}
	if len(resp.Active) != 1 {
		t.Fatalf("expected exactly one system-container finding, got %d (%+v)", len(resp.Active), resp.Active)
	}
	if resp.Active[0].ID != "f1" {
		t.Fatalf("expected finding f1, got %+v", resp.Active[0])
	}
}

func TestExecuteGetBaselines_SourceIDsAndDisk(t *testing.T) {
	const sourceID = "pve-lab:node1:102"
	executor := NewPulseToolExecutor(ExecutorConfig{
		StateProvider: &mockStateProvider{state: models.StateSnapshot{
			Containers: []models.Container{{ID: sourceID, Instance: "pve-lab", Node: "node1", VMID: 102, Name: "app-ct", Type: "lxc"}},
		}},
		BaselineProvider: &stubBaselineProvider{
			baselines: map[string]map[string]*MetricBaseline{
				sourceID: {"cpu": {Mean: 1}, "disk": {Mean: 40}},
			},
		},
	})
	for _, args := range []map[string]interface{}{
		{"resource_type": "system-container"},
		{"resource_id": sourceID},
	} {
		result, _ := executor.executeGetBaselines(context.Background(), args)
		var got BaselinesResponse
		if err := json.Unmarshal([]byte(result.Content[0].Text), &got); err != nil {
			t.Fatal(err)
		}
		if got.Baselines[sourceID]["cpu"] == nil || got.Baselines[sourceID]["disk"] == nil {
			t.Errorf("baselines for %v = %+v, want cpu and disk", args, got.Baselines)
		}
	}
}
