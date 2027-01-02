package reporting

import (
	"strings"
	"testing"
	"time"
)

func TestCoverNamesTheClientTheReportIsFor(t *testing.T) {
	now := time.Now()
	brand := &ReportBrand{DisplayName: "Northwind IT"}
	single := func(client string) *ReportData {
		return &ReportData{Title: "Weekly", ResourceType: "agent", ResourceID: "pve1", ClientName: client, Brand: brand,
			Start: now.Add(-time.Hour), End: now, GeneratedAt: now,
			Metrics: map[string][]MetricDataPoint{}, Summary: MetricSummary{ByMetric: map[string]MetricStats{}}}
	}
	fleet := func(client string) *MultiReportData {
		return &MultiReportData{Title: "Weekly", ClientName: client, Brand: brand,
			Start: now.Add(-time.Hour), End: now, GeneratedAt: now, Resources: []*ReportData{single(client)}}
	}
	for kind, render := range map[string]func(client string) string{
		"single": func(c string) string { return renderExecutiveSummaryText(t, single(c)) },
		"fleet":  func(c string) string { return renderFleetSummaryText(t, fleet(c)) },
	} {
		if text := render("Acme Dental"); !strings.Contains(text, "Infrastructure Monitoring for Acme Dental") {
			t.Errorf("%s cover does not name the client", kind)
		}
		if text := render(""); !strings.Contains(text, "Infrastructure Monitoring ") || strings.Contains(text, "Monitoring for") {
			t.Errorf("%s cover changed without a client name", kind)
		}
	}
}
