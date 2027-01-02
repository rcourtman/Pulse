package reporting

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/metrics"
)

func mustLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	location, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("time zone %s is not available: %v", name, err)
	}
	return location
}

func TestReportPeriodLengthCountsCalendarDaysAcrossClockChanges(t *testing.T) {
	london := mustLocation(t, "Europe/London")
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, london)
	end := time.Date(2026, 4, 1, 0, 0, 0, 0, london)
	if got, want := reportPeriodLength(start, end), "31 days"; got != want {
		t.Fatalf("March = %q, want %q", got, want)
	}
	if got, want := reportPeriodNote(start, end), "(31 days, times in Europe/London)"; got != want {
		t.Fatalf("note = %q, want %q", got, want)
	}
	if got, want := reportPeriodLength(start, start.Add(6*time.Hour)), formatDuration(6*time.Hour); got != want {
		t.Fatalf("six hours = %q, want %q", got, want)
	}
}

func TestReportPrintsTimesInTheRequestedZone(t *testing.T) {
	tokyo := mustLocation(t, "Asia/Tokyo")
	now := time.Now().UTC().Truncate(time.Hour)
	engine := newOrgScopedTestEngine(t, now)
	data, err := engine.queryMetrics(MetricReportRequest{
		OrgID: "org-a", ResourceType: "node", ResourceID: "shared-node", Location: tokyo,
		Start: now.Add(-time.Hour), End: now,
		Alerts: []AlertInfo{{Type: "cpu", StartTime: now.Add(-time.Minute), ResolvedTime: ptrTime(now)}},
	})
	if err != nil {
		t.Fatalf("queryMetrics: %v", err)
	}
	for name, at := range map[string]time.Time{
		"start": data.Start, "end": data.End, "generated": data.GeneratedAt,
		"alert": data.Alerts[0].StartTime, "resolved": *data.Alerts[0].ResolvedTime,
		"point": data.Metrics["cpu"][0].Timestamp,
	} {
		if at.Location() != tokyo {
			t.Errorf("%s is in %s, want %s", name, at.Location(), tokyo)
		}
	}
}

func TestFleetReportShowsMissingMetricsAsUnknown(t *testing.T) {
	now := time.Now()
	resource := func(id, kind string, metrics map[string]MetricStats) *ReportData {
		return &ReportData{ResourceID: id, ResourceType: kind, Start: now.Add(-time.Hour), End: now, Summary: MetricSummary{ByMetric: metrics}}
	}
	storage := resource("tank", "storage", map[string]MetricStats{"usage": {Avg: 41.5, Max: 43}})
	if got, _ := averageLabel(storage, "cpu"); got != "-" {
		t.Errorf("storage CPU = %q, want a dash", got)
	}
	if got, _ := averageLabel(storage, "disk", "usage"); got != "41.5%" {
		t.Errorf("storage disk = %q, want 41.5%%", got)
	}
	silent := resource("vm-9", "vm", nil)
	in := buildFleetNarrativeInput(&MultiReportData{Start: now.Add(-time.Hour), End: now, Resources: []*ReportData{silent, silent}})
	if got := fleetHeuristicPatterns(in); len(got) != 1 || got[0].Text != "No resources reported metrics in the selected window" {
		t.Errorf("fleet without data = %+v, must not be called nominal", got)
	}
	in = buildFleetNarrativeInput(&MultiReportData{Start: now.Add(-time.Hour), End: now, Resources: []*ReportData{silent, storage}})
	if got := fleetHeuristicPatterns(in); len(got) != 1 || got[0].Text != "1 of 2 resources reported no metrics in this period" {
		t.Errorf("fleet with one silent resource = %+v", got)
	}
}

func TestFleetScopeLabelCountsEveryResource(t *testing.T) {
	var resources []*ReportData
	for _, kind := range []string{"node", "agent", "docker-host", "vm", "system-container", "app-container", "storage", "network-endpoint"} {
		resources = append(resources, &ReportData{ResourceType: kind})
	}
	if got, want := fleetScopeLabel(resources), "3 Machines, 1 VM, 2 Containers, 1 Storage Pool, 1 Other"; got != want {
		t.Fatalf("scope = %q, want %q", got, want)
	}
}

func TestChartValueRangeFitsEverySeries(t *testing.T) {
	low := []MetricDataPoint{{Value: 2}, {Value: 5}}
	high := []MetricDataPoint{{Value: 70}, {Value: 82}}
	minVal, maxVal := chartValueRange(low, high)
	if minVal > 2 || maxVal < 82 {
		t.Fatalf("range = %v to %v, want it to hold 2 to 82", minVal, maxVal)
	}
	if got, want := chartAxisLabel(5*1024*1024, "netin"), "5.0 M"; got != want {
		t.Errorf("byte label = %q, want %q", got, want)
	}
	if got, want := chartAxisLabel(40, "cpu"), "40"; got != want {
		t.Errorf("percent label = %q, want %q", got, want)
	}
}

func TestAlertsTableListsOpenAlertsFirstAndSaysWhatItLeavesOut(t *testing.T) {
	now := time.Now()
	data := createTestReportData()
	data.Alerts = []AlertInfo{{Type: "disk", Level: "warning", Message: "open since long ago", StartTime: now.AddDate(0, 0, -20)}}
	for i := 0; i < alertTableLimit+9; i++ {
		start := now.Add(-time.Duration(i+1) * time.Hour)
		data.Alerts = append(data.Alerts, AlertInfo{Type: "cpu", Level: "warning", Message: fmt.Sprintf("flap %d", i), StartTime: start, ResolvedTime: ptrTime(start.Add(time.Minute))})
	}
	listed := alertsForTable(data.Alerts)
	if len(listed) != alertTableLimit || listed[0].Message != "open since long ago" || listed[1].Message != "flap 0" {
		t.Fatalf("listed %d alerts starting %q, %q", len(listed), listed[0].Message, listed[1].Message)
	}
	pdf, err := NewPDFGenerator().Generate(data)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if text := extractPDFText(t, pdf); !strings.Contains(text, "and 10 earlier alerts in this period") {
		t.Fatal("the report does not say how many alerts it left out")
	}
}

func TestResolvedAlertsCountOnlyThoseResolvedInThePeriod(t *testing.T) {
	end := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	period := TimeRange{Start: end.AddDate(0, -1, 0), End: end}
	during := AlertInfo{StartTime: end.Add(-2 * time.Hour), ResolvedTime: ptrTime(end.Add(-time.Hour))}
	after := AlertInfo{StartTime: end.Add(-2 * time.Hour), ResolvedTime: ptrTime(end.Add(time.Hour))}
	if !during.recoveredWithin(period) || after.recoveredWithin(period) {
		t.Fatal("only the alert resolved before the period ended counts as resolved in it")
	}
}

// Long windows read hourly or daily averages. The peak is the highest reading,
// not the highest average.
func TestReportPeakComesFromTheHighestReading(t *testing.T) {
	config := metrics.DefaultConfig(t.TempDir())
	config.DBPath = filepath.Join(t.TempDir(), "metrics.db")
	store, err := metrics.NewStore(config)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	db, err := sql.Open("sqlite", "file:"+config.DBPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	end := time.Now().UTC().Truncate(24 * time.Hour)
	for day := 1; day <= 20; day++ {
		for hour := 0; hour < 24; hour++ {
			at := end.AddDate(0, 0, -day).Add(time.Duration(hour) * time.Hour).Unix()
			if _, err := db.Exec(`INSERT INTO metrics (resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier) VALUES ('node', 'n1', 'cpu', 20, 3, 97, ?, 'hourly')`, at); err != nil {
				t.Fatalf("insert: %v", err)
			}
		}
	}
	data, err := NewReportEngine(EngineConfig{MetricsStore: store}).queryMetrics(MetricReportRequest{
		OrgID: "default", ResourceType: "node", ResourceID: "n1", Start: end.AddDate(0, 0, -21), End: end,
	})
	if err != nil {
		t.Fatalf("queryMetrics: %v", err)
	}
	stats := data.Summary.ByMetric["cpu"]
	if stats.Avg != 20 || stats.Min != 3 || stats.Max != 97 {
		t.Fatalf("avg %v, min %v, max %v, want 20, 3 and 97", stats.Avg, stats.Min, stats.Max)
	}
}
