package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/forecast"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/reporting"
)

// cacheMemoryState holds a VM on Proxmox's own reading, which counts cache the
// guest can reuse, beside one whose guest agent reported its real usage.
func cacheMemoryState() models.StateSnapshot {
	now := time.Now().Add(-time.Second)
	vm := func(id string, vmid int, source string) models.VM {
		return models.VM{
			ID: id, VMID: vmid, Name: id, Node: "pve1", Instance: "pve", Status: "running", Type: "qemu", CPU: 0.1,
			Memory: models.Memory{Usage: 97, Used: 97, Total: 100, Observation: models.MemoryObservation{
				State: "current", Source: source, ObservedAt: now,
			}},
		}
	}
	return models.StateSnapshot{VMs: []models.VM{
		vm("cache-vm", 101, "status-mem"),
		vm("guest-vm", 102, "guest-agent-meminfo"),
	}}
}

func TestIssue2762AnomaliesSkipCacheInclusiveVMMemory(t *testing.T) {
	svc := newEnabledAIService(t)
	state := cacheMemoryState()
	svc.SetStateProvider(snapshotStateProvider{state: state})
	rs := newTestReadState(state)
	store := ai.NewBaselineStore(ai.BaselineConfig{MinSamples: 1})
	for _, vm := range rs.VMs() {
		addBaseline(t, store, vm.ID(), "vm", "memory", 10)
	}
	svc.SetBaselineStore(store)
	handler := &AISettingsHandler{defaultAIService: svc}
	handler.SetReadState(rs)

	rec := httptest.NewRecorder()
	handler.HandleGetAnomalies(rec, httptest.NewRequest("GET", "/api/ai/intelligence/anomalies", nil))
	var payload struct {
		Anomalies []struct {
			Name   string `json:"resource_name"`
			Metric string `json:"metric"`
		} `json:"anomalies"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Anomalies) != 1 || payload.Anomalies[0].Name != "guest-vm" || payload.Anomalies[0].Metric != "memory" {
		t.Fatalf("anomalies = %+v, want only guest-vm memory", payload.Anomalies)
	}
}

func TestIssue2762ForecastsSkipCacheInclusiveVMMemory(t *testing.T) {
	svc := forecast.NewService(forecast.DefaultForecastConfig())
	svc.SetDataProvider(stubForecastProvider{points: makeForecastPoints(60, time.Now().Add(-60*time.Hour), 80, 0.25)})
	svc.SetResourceIterator(&forecastResourceIterator{readState: newTestReadState(cacheMemoryState())})

	names := func(metric string) string {
		t.Helper()
		overview, err := svc.ForecastAll(metric, 7*24*time.Hour, 98)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, item := range overview.Forecasts {
			out = append(out, item.ResourceName)
		}
		return strings.Join(out, ",")
	}
	if got := names("memory"); got != "guest-vm" {
		t.Errorf("memory forecasts = %q, want guest-vm", got)
	}
	if got := names("disk"); !strings.Contains(got, "cache-vm") || !strings.Contains(got, "guest-vm") {
		t.Errorf("disk forecasts = %q, want both VMs", got)
	}

	context := svc.FormatKeyForecasts()
	if strings.Contains(context, "cache-vm (vm): memory") {
		t.Errorf("Patrol forecast context treats cache as pressure:\n%s", context)
	}
	for _, want := range []string{"cache-vm (vm): disk", "guest-vm (vm): memory"} {
		if !strings.Contains(context, want) {
			t.Errorf("Patrol forecast context lost %q:\n%s", want, context)
		}
	}
}

func TestIssue2762ReportsQualifyCacheInclusiveVMMemory(t *testing.T) {
	snapshot := reportingEnrichmentSnapshot{VMs: cacheMemoryState().VMs}
	narrate := func(id string) string {
		t.Helper()
		req := reporting.MetricReportRequest{ResourceType: "vm", ResourceID: id}
		now := time.Now()
		NewReportingHandlers(nil, nil).enrichVMReport(context.Background(), "default", &req, snapshot, now.Add(-time.Hour), now)
		out, err := reporting.HeuristicNarrator{}.Narrate(context.Background(), reporting.NarrativeInput{
			ResourceType: "vm", ResourceID: id, Resource: req.Resource,
			MetricStats: map[string]reporting.MetricStats{"memory": {Avg: 96, Max: 99}},
		})
		if err != nil {
			t.Fatal(err)
		}
		text, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}

	cache := narrate("cache-vm")
	if strings.Contains(cache, "consider scaling") || strings.Contains(cache, "adding memory") || strings.Contains(cache, `"critical"`) {
		t.Errorf("report calls cached memory pressure: %s", cache)
	}
	if !strings.Contains(cache, "Memory averaged 96.0%") || !strings.Contains(cache, "can include cache") {
		t.Errorf("report does not qualify the reading: %s", cache)
	}
	guest := narrate("guest-vm")
	if !strings.Contains(guest, "consider scaling") || !strings.Contains(guest, "adding memory") {
		t.Errorf("report lost real memory pressure: %s", guest)
	}
}
