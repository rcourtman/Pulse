package alerting

import (
	"errors"
	"net/http"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

// Turning alerts on while the disk is full must not leave a later attempt
// claiming success with nothing saved: alerts would go silent on restart.
func TestActivateAlertsRetryAfterFailedSaveIsDurable(t *testing.T) {
	h, monitor := newGapAlertHandlers(t, alerts.ActivationPending)
	monitor.persistence.saveErr = errors.New("no space left on device")

	if rec := gapAlertRequest(h, http.MethodPost, "/api/alerts/activate", ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("activation with a failed save = %d, want 500: %s", rec.Code, rec.Body)
	}
	if got := monitor.manager.GetConfig().ActivationState; got != alerts.ActivationPending {
		t.Fatalf("a refused activation left alerts %q", got)
	}
	if monitor.notifier.IsEnabled() {
		t.Fatal("a refused activation left delivery on")
	}

	monitor.persistence.saveErr = nil
	if rec := gapAlertRequest(h, http.MethodPost, "/api/alerts/activate", ""); rec.Code != http.StatusOK {
		t.Fatalf("retry = %d: %s", rec.Code, rec.Body)
	}
	if !monitor.notifier.IsEnabled() {
		t.Fatal("delivery is off after a successful activation")
	}
	if saved := monitor.savedConfig(t); saved.ActivationState != alerts.ActivationActive || saved.ActivationTime == nil {
		t.Fatalf("saved activation after a successful retry = %q at %v, want active", saved.ActivationState, saved.ActivationTime)
	}
}
