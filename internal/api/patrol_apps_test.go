package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPatrolAppConnectsWithoutEverReturningTheSecret(t *testing.T) {
	radarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("X-Api-Key") != "very-secret":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, "internal detail")
		case strings.HasSuffix(r.URL.Path, "/health"):
			_, _ = io.WriteString(w, `[]`)
		default:
			_, _ = io.WriteString(w, `{"totalRecords":0,"records":[]}`)
		}
	}))
	defer radarr.Close()
	handler, _ := newWatchHandler(t)
	send := func(method, query, body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.HandlePatrolApp(response, httptest.NewRequest(method, "/api/ai/patrol/app"+query, strings.NewReader(body)))
		return response
	}
	body := func(secret string) string {
		return `{"resource_id":"pihole","app":"radarr","url":"` + radarr.URL + `","secret":"` + secret + `"}`
	}

	rejected := send(http.MethodPut, "", body("wrong"))
	if rejected.Code != http.StatusUnprocessableEntity || !strings.Contains(rejected.Body.String(), "patrol_app_rejected") || strings.Contains(rejected.Body.String(), "internal detail") {
		t.Fatalf("rejected: %d %s", rejected.Code, rejected.Body)
	}
	if connected := send(http.MethodPut, "", body("very-secret")); connected.Code != http.StatusOK || strings.Contains(connected.Body.String(), "very-secret") {
		t.Fatalf("connected: %d %s", connected.Code, connected.Body)
	}
	read := send(http.MethodGet, "?resource_id=pihole", "")
	if read.Code != http.StatusOK || strings.Contains(read.Body.String(), "very-secret") || !strings.Contains(read.Body.String(), `"has_secret":true`) {
		t.Fatalf("read: %d %s", read.Code, read.Body)
	}
	if removed := send(http.MethodDelete, "?resource_id=pihole", ""); removed.Code != http.StatusNoContent {
		t.Fatalf("removed: %d", removed.Code)
	}
	if read := send(http.MethodGet, "?resource_id=pihole", ""); strings.Contains(read.Body.String(), "connection") {
		t.Fatalf("after removal: %s", read.Body)
	}
	if missing := send(http.MethodGet, "?resource_id=nope", ""); missing.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", missing.Code)
	}
}
