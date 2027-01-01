package hostagent

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
)

// A report over Pulse's size limit gets the same 413 on every replay, so it
// must not hold back the reports queued behind it.
func TestOversizedBufferedReportDoesNotBlockLaterReports(t *testing.T) {
	var accepted []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := gzip.NewReader(r.Body)
		var report agentshost.Report
		if err != nil || json.NewDecoder(body).Decode(&report) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if report.SequenceID == "oversized" {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		accepted = append(accepted, report.SequenceID)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
	}))
	defer server.Close()

	observer := &observerReporter{
		target:     ObserverTarget{Name: "second", ID: "second01", PulseURL: server.URL, APIToken: "token"},
		httpClient: server.Client(), reportBuffer: utils.New[agentshost.Report](10),
	}
	a := &Agent{
		cfg: Config{APIToken: "token"}, logger: zerolog.Nop(), httpClient: server.Client(),
		trimmedPulseURL: server.URL, reportBuffer: utils.New[agentshost.Report](10),
	}
	for name, deliver := range map[string]func(agentshost.Report){
		"primary":  func(r agentshost.Report) { _ = a.deliverPrimaryReport(context.Background(), r) },
		"observer": func(r agentshost.Report) { a.deliverObserverReport(context.Background(), observer, r) },
	} {
		t.Run(name, func(t *testing.T) {
			accepted = nil
			for _, id := range []string{"oversized", "next", "last"} {
				deliver(agentshost.Report{SequenceID: id})
			}
			if want := []string{"next", "last"}; !slices.Equal(accepted, want) {
				t.Fatalf("accepted reports = %v, want %v", accepted, want)
			}
		})
	}
}
