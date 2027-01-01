package alerting

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
)

type unreadableHistoryManager struct{ *MockAlertManager }

func (unreadableHistoryManager) ReadAlertHistory(time.Time, int) ([]alerts.Alert, error) {
	return nil, alerts.ErrAlertHistoryUnavailable
}

func TestGetAlertHistoryAnswersErrorWhenItCannotBeRead(t *testing.T) {
	monitor := new(MockAlertMonitor)
	monitor.On("GetAlertManager").Return(unreadableHistoryManager{new(MockAlertManager)})
	h := NewAlertHandlers(nil, monitor, nil)

	w := httptest.NewRecorder()
	h.GetAlertHistory(w, httptest.NewRequest(http.MethodGet, "/api/alerts/history?limit=10", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unreadable history answered %d %q, want 503", w.Code, w.Body.String())
	}
}
