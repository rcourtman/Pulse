package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func setPushChecksAvailable(t *testing.T, available bool) {
	t.Helper()
	previous := pushChecksAvailable
	pushChecksAvailable = func() bool { return available }
	t.Cleanup(func() { pushChecksAvailable = previous })
}

func TestAvailabilityPushHandlersCreatePingRotateAndBounds(t *testing.T) {
	setPushChecksAvailable(t, true)
	persistence := config.NewConfigPersistence(t.TempDir())
	handler := NewAvailabilityHandlers(
		func(context.Context) *config.ConfigPersistence { return persistence },
		nil,
		nil,
	)

	// Create a push check: server auto-generates a 256-bit token.
	createBody := bytes.NewBufferString(`{
		"name": "Nightly restic backup",
		"protocol": "push",
		"enabled": true,
		"push": {
			"scheduleType": "interval",
			"intervalSeconds": 86400,
			"graceSeconds": 300
		}
	}`)
	createRec := httptest.NewRecorder()
	handler.HandleAdd(createRec, httptest.NewRequest(http.MethodPost, "/api/availability-targets", createBody))
	if createRec.Code != http.StatusCreated {
		t.Fatalf("HandleAdd status = %d, body = %s", createRec.Code, createRec.Body.String())
	}

	var created availabilityTargetResponse
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if created.Push == nil || len(created.Push.Token) < 32 {
		t.Fatalf("expected server-generated push token, got %+v", created.Push)
	}
	if created.FailureThreshold != 1 {
		t.Fatalf("FailureThreshold = %d, want 1 so one missed run alerts", created.FailureThreshold)
	}
	originalToken := created.Push.Token

	// Updating the check's schedule preserves the existing token.
	updateBody := bytes.NewBufferString(`{
		"name": "Nightly restic backup",
		"protocol": "push",
		"enabled": true,
		"push": {
			"scheduleType": "cron",
			"cronExpression": "0 3 * * *",
			"graceSeconds": 600
		}
	}`)
	updateRec := httptest.NewRecorder()
	handler.HandleUpdate(updateRec, httptest.NewRequest(http.MethodPut, "/api/availability-targets/"+created.ID, updateBody))
	if updateRec.Code != http.StatusOK {
		t.Fatalf("HandleUpdate status = %d, body = %s", updateRec.Code, updateRec.Body.String())
	}
	var updated availabilityTargetResponse
	if err := json.Unmarshal(updateRec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode update response: %v", err)
	}
	if updated.Push == nil || updated.Push.Token != originalToken {
		t.Fatalf("expected PUT update to preserve token %q, got %+v", originalToken, updated.Push)
	}

	// Outbound test endpoint refuses push checks cleanly.
	testRec := httptest.NewRecorder()
	handler.HandleTestSavedConnection(testRec, httptest.NewRequest(http.MethodPost, "/api/availability-targets/"+created.ID+"/test", nil))
	if testRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on outbound test of push check, got %d", testRec.Code)
	}

	// Inbound ping with valid token succeeds (GET, /start, /fail, ?status=down, POST body).
	pingRec := httptest.NewRecorder()
	handler.HandlePushPing(pingRec, httptest.NewRequest(http.MethodGet, "/api/push/"+originalToken+"?status=up&msg=ok&ping=42", nil))
	if pingRec.Code != http.StatusOK {
		t.Fatalf("valid GET ping status = %d, body = %s", pingRec.Code, pingRec.Body.String())
	}

	startRec := httptest.NewRecorder()
	handler.HandlePushPing(startRec, httptest.NewRequest(http.MethodPost, "/api/push/"+originalToken+"/start", strings.NewReader("starting")))
	if startRec.Code != http.StatusOK {
		t.Fatalf("valid /start ping status = %d, body = %s", startRec.Code, startRec.Body.String())
	}

	failRec := httptest.NewRecorder()
	handler.HandlePushPing(failRec, httptest.NewRequest(http.MethodPost, "/api/push/"+originalToken+"/fail", strings.NewReader("backup exit 1")))
	if failRec.Code != http.StatusOK {
		t.Fatalf("valid /fail ping status = %d, body = %s", failRec.Code, failRec.Body.String())
	}

	// Oversized POST body (>1024 bytes) is rejected with 413.
	largeRec := httptest.NewRecorder()
	handler.HandlePushPing(largeRec, httptest.NewRequest(http.MethodPost, "/api/push/"+originalToken, strings.NewReader(strings.Repeat("x", 2048))))
	if largeRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized push body, got %d", largeRec.Code)
	}

	// Rotate push token: old token returns 404 immediately, new token returns 200.
	rotateRec := httptest.NewRecorder()
	handler.HandleRotatePushToken(rotateRec, httptest.NewRequest(http.MethodPost, "/api/availability-targets/"+created.ID+"/rotate-push-token", nil))
	if rotateRec.Code != http.StatusOK {
		t.Fatalf("HandleRotatePushToken status = %d, body = %s", rotateRec.Code, rotateRec.Body.String())
	}
	var rotated availabilityTargetResponse
	if err := json.Unmarshal(rotateRec.Body.Bytes(), &rotated); err != nil {
		t.Fatalf("decode rotate response: %v", err)
	}
	if rotated.Push == nil || rotated.Push.Token == "" || rotated.Push.Token == originalToken {
		t.Fatalf("expected fresh rotated token distinct from %q, got %+v", originalToken, rotated.Push)
	}

	oldPingRec := httptest.NewRecorder()
	handler.HandlePushPing(oldPingRec, httptest.NewRequest(http.MethodGet, "/api/push/"+originalToken, nil))
	if oldPingRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for revoked push token, got %d", oldPingRec.Code)
	}

	newPingRec := httptest.NewRecorder()
	handler.HandlePushPing(newPingRec, httptest.NewRequest(http.MethodGet, "/api/push/"+rotated.Push.Token, nil))
	if newPingRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for new rotated push token, got %d", newPingRec.Code)
	}
}

// A build that holds push checks back offers no way to make one, but a check
// that is already saved keeps being watched and stays manageable.
func TestAvailabilityPushChecksHeldBackByBuild(t *testing.T) {
	setPushChecksAvailable(t, false)
	persistence := config.NewConfigPersistence(t.TempDir())
	handler := NewAvailabilityHandlers(
		func(context.Context) *config.ConfigPersistence { return persistence }, nil, nil,
	)
	const token = "saved-token-0123456789abcdef0123456789abcdef"
	saved := config.NewAvailabilityTarget()
	saved.ID, saved.Name, saved.Protocol = "job", "Nightly backup", config.AvailabilityProbePush
	saved.Push = &config.AvailabilityPushConfig{Token: token, IntervalSeconds: 3600}
	other := config.NewAvailabilityTarget()
	other.ID, other.Name, other.Address, other.Protocol = "web", "Web", "192.0.2.1", config.AvailabilityProbeICMP
	if err := persistence.SaveAvailabilityTargets([]config.AvailabilityTarget{saved, other}); err != nil {
		t.Fatal(err)
	}

	const push = `{"name":"New job","protocol":" PUSH ","enabled":true,"push":{"intervalSeconds":3600}}`
	const targets = "/api/availability-targets"
	for _, tc := range []struct {
		name, method, path, body string
		handle                   http.HandlerFunc
		status                   int
		contains                 string
	}{
		{"create", http.MethodPost, targets, push, handler.HandleAdd, http.StatusBadRequest, "unsupported availability protocol"},
		{"convert", http.MethodPut, targets + "/web", push, handler.HandleUpdate, http.StatusBadRequest, "unsupported availability protocol"},
		{"test unsaved", http.MethodPost, targets + "/test", push, handler.HandleTestConnection, http.StatusBadRequest, "unsupported availability protocol"},
		{"rotate another protocol", http.MethodPost, targets + "/web/rotate-push-token", "", handler.HandleRotatePushToken, http.StatusNotFound, `"Not found"`},
		{"unknown token", http.MethodGet, "/api/push/unknown-token-0123456789", "", handler.HandlePushPing, http.StatusNotFound, `"Not found"`},
		{"saved ping", http.MethodGet, "/api/push/" + token, "", handler.HandlePushPing, http.StatusOK, `"ok":true`},
		{"saved edit", http.MethodPut, targets + "/job", `{"name":"Weekly backup"}`, handler.HandleUpdate, http.StatusOK, token},
		{"saved rotate", http.MethodPost, targets + "/job/rotate-push-token", "", handler.HandleRotatePushToken, http.StatusOK, "Weekly backup"},
	} {
		rec := httptest.NewRecorder()
		tc.handle(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.contains) {
			t.Errorf("%s: status %d, body %s", tc.name, rec.Code, rec.Body)
		}
	}

	got, err := persistence.LoadAvailabilityTargets()
	if err != nil || len(got) != 2 || got[0].Name != "Weekly backup" || got[0].Push.Token == token || got[1].Protocol != config.AvailabilityProbeICMP {
		t.Fatalf("saved checks changed unexpectedly: %v %+v", err, got)
	}
	rec := httptest.NewRecorder()
	handler.HandleDelete(rec, httptest.NewRequest(http.MethodDelete, targets+"/job", nil))
	if got, err = persistence.LoadAvailabilityTargets(); rec.Code != http.StatusOK || err != nil || len(got) != 1 {
		t.Fatalf("delete: status %d, %v %+v", rec.Code, err, got)
	}
}
