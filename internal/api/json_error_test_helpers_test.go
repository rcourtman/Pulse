package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func decodeJSONError(t *testing.T, rec *httptest.ResponseRecorder) APIError {
	t.Helper()
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json (body=%q)", got, rec.Body.String())
	}
	var body APIError
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not JSON: %v (%q)", err, rec.Body.String())
	}
	if body.ErrorMessage == "" || body.StatusCode != rec.Code {
		t.Fatalf("error body = %+v, want a message and status_code %d", body, rec.Code)
	}
	return body
}
