package alerting

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// gapHistoryManager holds history newest first and, like the real manager,
// returns only the newest limit entries.
type gapHistoryManager struct {
	AlertManager
	history []alerts.Alert
}

func (m *gapHistoryManager) GetAlertHistory(limit int) []alerts.Alert {
	return m.GetAlertHistorySince(time.Time{}, limit)
}

func (m *gapHistoryManager) GetAlertHistorySince(since time.Time, limit int) []alerts.Alert {
	var out []alerts.Alert
	for _, alert := range m.history {
		if alert.StartTime.Before(since) {
			continue
		}
		if limit > 0 && len(out) == limit {
			break
		}
		out = append(out, alert)
	}
	return out
}

func gapHistoryHandlers() (*AlertHandlers, time.Time) {
	start := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	manager := &gapHistoryManager{}
	for i := 0; i < 6; i++ {
		alert := alerts.Alert{ID: fmt.Sprintf("a%d", i), Level: alerts.AlertLevelWarning, ResourceID: "busy", StartTime: start.Add(-time.Duration(i) * time.Hour)}
		if i >= 4 {
			alert.Level = alerts.AlertLevelCritical
			alert.ResourceID = "quiet"
		}
		manager.history = append(manager.history, alert)
	}
	return NewAlertHandlers(nil, &gapAlertMonitor{manager: manager}, nil), start
}

func gapHistoryIDs(t *testing.T, h *AlertHandlers, query string) string {
	t.Helper()
	rec := gapAlertRequest(h, http.MethodGet, "/api/alerts/history?"+query, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%s = %d: %s", query, rec.Code, rec.Body)
	}
	var got []alerts.Alert
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	ids := make([]string, len(got))
	for i, alert := range got {
		ids[i] = alert.ID
	}
	return strings.Join(ids, ",")
}

// Asking for critical alerts, or one resource's, must not come back empty just
// because newer alerts of another kind fill the page.
func TestAlertHistoryFiltersBeforeLimiting(t *testing.T) {
	h, start := gapHistoryHandlers()
	at := func(hours int) string { return start.Add(time.Duration(hours) * time.Hour).Format(time.RFC3339) }
	for query, want := range map[string]string{
		"limit=2&severity=critical":                              "a4,a5",
		"limit=1&resourceId=quiet":                               "a4",
		"limit=1&offset=1&severity=critical":                     "a5",
		"limit=2&endTime=" + at(-3):                              "a3,a4",
		"limit=1&severity=critical&startTime=" + at(-4):          "a4",
		"limit=2&startTime=" + at(-5) + "&endTime=" + at(-2):     "a2,a3",
		"limit=0&severity=critical&startTime=" + at(-3):          "",
		"limit=2&severity=warning&resourceId=quiet&offset=0":     "",
		"limit=10&resourceId=busy&severity=warning&offset=3":     "a3",
		"limit=3&severity=all&startTime=" + at(-5) + "&offset=1": "a1,a2,a3",
	} {
		if got := gapHistoryIDs(t, h, query); got != want {
			t.Errorf("%s returned %q, want %q", query, got, want)
		}
	}
}

// Walking the pages must show every alert once: none skipped, none repeated.
func TestAlertHistoryPagesCoverEveryAlertOnce(t *testing.T) {
	h, _ := gapHistoryHandlers()
	var pages []string
	for offset := 0; offset <= 6; offset += 2 {
		pages = append(pages, gapHistoryIDs(t, h, fmt.Sprintf("limit=2&offset=%d", offset)))
	}
	if got := strings.Join(pages, "|"); got != "a0,a1|a2,a3|a4,a5|" {
		t.Fatalf("pages = %q", got)
	}
}
