package configapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestRegistrationCheckMetrics(t *testing.T) {
	// This test owns the process-wide metrics while its fixture requests run.
	const token = "fixture-registration-check.12345678"
	record := newTokenRecord(t, token, []string{config.ScopeAgentReport}, nil)
	handler := newTestConfigHandlers(t, &config.Config{APITokens: []config.APITokenRecord{record}})

	request := func(kind string, check, authorized bool) *http.Request {
		t.Helper()
		body, err := json.Marshal(AutoRegisterRequest{
			Type:              kind,
			Host:              "https://192.0.2.5:8006",
			ServerName:        "fixture",
			Source:            "agent",
			CheckRegistration: check,
		})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/auto-register", strings.NewReader(string(body)))
		if authorized {
			req.Header.Set("X-API-Token", token)
		}
		return req
	}

	responsesBefore := map[string]float64{}
	for _, kind := range []string{"pve", "pbs"} {
		responsesBefore[kind] = testutil.ToFloat64(registrationCheckMetrics.responses.WithLabelValues(kind))
	}
	assertScrape := func(inflight, responseIncrease map[string]int) {
		t.Helper()
		rec := httptest.NewRecorder()
		promhttp.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("scrape returned HTTP %d", rec.Code)
		}
		lines := "\n" + rec.Body.String()
		for _, kind := range []string{"pve", "pbs"} {
			for _, want := range []string{
				fmt.Sprintf("\npulse_monitor_proxmox_registration_check_inflight{instance_type=%q} %d\n", kind, inflight[kind]),
				fmt.Sprintf("\npulse_monitor_proxmox_registration_check_responses_total{instance_type=%q} %g\n", kind, responsesBefore[kind]+float64(responseIncrease[kind])),
			} {
				if !strings.Contains(lines, want) {
					t.Errorf("scrape missing %q", strings.TrimSpace(want))
				}
			}
		}
	}

	assertScrape(nil, nil)
	checks := map[string]*httptest.ResponseRecorder{}
	var pending sync.WaitGroup
	handler.autoRegisterMutex.acquire(t.Context())
	var unlocked sync.Once
	release := func() { unlocked.Do(handler.autoRegisterMutex.Unlock) }
	defer func() {
		release()
		pending.Wait()
	}()
	for _, kind := range []string{"pve", "pbs"} {
		req, rec := request(kind, true, true), httptest.NewRecorder()
		checks[kind] = rec
		pending.Go(func() { handler.HandleAutoRegister(rec, req) })
	}
	deadline := time.Now().Add(5 * time.Second)
	for testutil.ToFloat64(registrationCheckMetrics.inflight.WithLabelValues("pve")) != 1 ||
		testutil.ToFloat64(registrationCheckMetrics.inflight.WithLabelValues("pbs")) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("checks were not visible while the registration lock was held")
		}
		time.Sleep(time.Millisecond)
	}
	assertScrape(map[string]int{"pve": 1, "pbs": 1}, nil)
	release()
	pending.Wait()

	for kind, rec := range checks {
		var response autoRegisterCheckResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &response); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("%s check: HTTP %d, decode error %v", kind, rec.Code, err)
		}
		if response.Registered || response.SourceExists || response.CanRegister {
			t.Fatalf("%s check for a missing source returned %+v", kind, response)
		}
	}
	wantResponses := map[string]int{"pve": 1, "pbs": 1}
	assertScrape(nil, wantResponses)

	// An ordinary check response is distinct from rejected requests and from
	// a response that the handler could not write.
	for _, tc := range []struct {
		name string
		req  *http.Request
		want int
	}{
		{"unauthenticated check", request("pve", true, false), http.StatusUnauthorized},
		{"invalid type", request("other", true, true), http.StatusBadRequest},
		{"incomplete registration", request("pve", false, true), http.StatusBadRequest},
	} {
		rec := httptest.NewRecorder()
		handler.HandleAutoRegister(rec, tc.req)
		if rec.Code != tc.want {
			t.Errorf("%s: got HTTP %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
	writer := &registrationCheckFailWriter{ResponseRecorder: httptest.NewRecorder()}
	handler.HandleAutoRegister(writer, request("pve", true, true))
	if !writer.attempted {
		t.Fatal("check did not attempt to write the response")
	}
	assertScrape(nil, wantResponses)
}

type registrationCheckFailWriter struct {
	*httptest.ResponseRecorder
	attempted bool
}

func (w *registrationCheckFailWriter) Write([]byte) (int, error) {
	w.attempted = true
	return 0, io.ErrClosedPipe
}
