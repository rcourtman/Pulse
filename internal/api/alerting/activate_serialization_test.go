package alerting

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/stretchr/testify/assert"
	testifymock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type blockingAlertConfigPersistence struct {
	mu          sync.Mutex
	saveEntered chan struct{}
	releaseSave chan struct{}
	saved       []alerts.AlertConfig
	saveCount   int
}

func (p *blockingAlertConfigPersistence) SaveAlertConfig(cfg alerts.AlertConfig) error {
	p.mu.Lock()
	p.saveCount++
	call := p.saveCount
	p.mu.Unlock()

	if call == 1 && p.saveEntered != nil {
		close(p.saveEntered)
		<-p.releaseSave
	}

	p.mu.Lock()
	p.saved = append(p.saved, cfg.Clone())
	p.mu.Unlock()
	return nil
}

func TestActivateAlertsSerializesWithUpdateAlertConfig(t *testing.T) {
	t.Parallel()

	alertMgr := alerts.NewManagerWithDataDir(t.TempDir())
	t.Cleanup(alertMgr.Stop)
	initial := alertMgr.GetConfig()
	initial.Enabled = true
	initial.ActivationState = alerts.ActivationPending
	alertMgr.UpdateConfig(initial)

	notificationMgr := notifications.NewNotificationManagerWithDataDir("", t.TempDir())
	t.Cleanup(notificationMgr.Stop)

	persist := &blockingAlertConfigPersistence{
		saveEntered: make(chan struct{}),
		releaseSave: make(chan struct{}),
	}

	mockMonitor := new(MockAlertMonitor)
	mockMonitor.On("GetAlertManager").Return(alertMgr)
	mockMonitor.On("GetConfigPersistence").Return(persist)
	mockMonitor.On("GetNotificationManager").Return(notificationMgr)

	h := NewAlertHandlers(nil, mockMonitor, nil)

	updateDone := make(chan int, 1)
	go func() {
		body := `{"overrides":{"node-1":{"cpu":{"trigger":91,"clear":85}}}}`
		req := httptest.NewRequest(http.MethodPut, "/api/alerts/config", bytes.NewBufferString(body))
		w := httptest.NewRecorder()
		h.UpdateAlertConfig(w, req)
		updateDone <- w.Code
	}()

	// Wait until UpdateAlertConfig is inside SaveAlertConfig while holding configSaveMu.
	<-persist.saveEntered

	activateDone := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/alerts/activate", nil)
		w := httptest.NewRecorder()
		h.ActivateAlerts(w, req)
		activateDone <- w.Code
	}()

	// ActivateAlerts must wait for UpdateAlertConfig to finish rather than
	// reading and persisting stale configuration concurrently.
	select {
	case code := <-activateDone:
		t.Fatalf("ActivateAlerts returned (%d) while UpdateAlertConfig held configSaveMu", code)
	case <-time.After(50 * time.Millisecond):
	}

	close(persist.releaseSave)

	require.Equal(t, http.StatusOK, <-updateDone)
	require.Equal(t, http.StatusOK, <-activateDone)

	live := alertMgr.GetConfig()
	assert.Equal(t, alerts.ActivationActive, live.ActivationState)
	if assert.Contains(t, live.Overrides, "node-1") && assert.NotNil(t, live.Overrides["node-1"].CPU) {
		assert.Equal(t, 91.0, live.Overrides["node-1"].CPU.Trigger)
	}

	persist.mu.Lock()
	require.Len(t, persist.saved, 2)
	finalPersisted := persist.saved[1]
	persist.mu.Unlock()
	assert.Equal(t, alerts.ActivationActive, finalPersisted.ActivationState)
	if assert.Contains(t, finalPersisted.Overrides, "node-1") && assert.NotNil(t, finalPersisted.Overrides["node-1"].CPU) {
		assert.Equal(t, 91.0, finalPersisted.Overrides["node-1"].CPU.Trigger)
	}
}

func TestActivateAlertsHandlesNilNotificationManager(t *testing.T) {
	t.Parallel()

	mockMonitor := new(MockAlertMonitor)
	mockManager := new(MockAlertManager)
	mockPersist := new(MockConfigPersistence)

	mockMonitor.On("GetAlertManager").Return(mockManager)
	mockMonitor.On("GetConfigPersistence").Return(mockPersist)
	mockMonitor.On("GetNotificationManager").Return((*notifications.NotificationManager)(nil))

	initialConfig := alerts.AlertConfig{Enabled: true, ActivationState: alerts.ActivationPending}
	mockManager.On("GetConfig").Return(initialConfig).Once()
	mockManager.On("UpdateConfig", testifymock.AnythingOfType("config.AlertConfig")).Return().Once()
	mockManager.On("NotifyOpenAlerts").Return().Once()
	mockPersist.On("SaveAlertConfig", testifymock.AnythingOfType("config.AlertConfig")).Return(nil).Once()

	h := NewAlertHandlers(nil, mockMonitor, nil)
	req := httptest.NewRequest(http.MethodPost, "/api/alerts/activate", nil)
	w := httptest.NewRecorder()
	h.ActivateAlerts(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	mockManager.AssertExpectations(t)
	mockPersist.AssertExpectations(t)
}

// The monitor migrates alert overrides on its own and saves the whole
// configuration. Both ways of changing it have to keep that out until saved.
func TestAlertConfigChangesHoldTheEditLockUntilSaved(t *testing.T) {
	for name, change := range map[string]func(*AlertHandlers, http.ResponseWriter){
		"update": func(h *AlertHandlers, w http.ResponseWriter) {
			h.UpdateAlertConfig(w, httptest.NewRequest(http.MethodPut, "/api/alerts/config", bytes.NewBufferString(`{"overrides":{"node-1":{"disabled":true}}}`)))
		},
		"activate": func(h *AlertHandlers, w http.ResponseWriter) {
			h.ActivateAlerts(w, httptest.NewRequest(http.MethodPost, "/api/alerts/activate", nil))
		},
	} {
		t.Run(name, func(t *testing.T) {
			alertMgr := alerts.NewManagerWithDataDir(t.TempDir())
			t.Cleanup(alertMgr.Stop)
			initial := alertMgr.GetConfig()
			initial.ActivationState = alerts.ActivationPending
			alertMgr.UpdateConfig(initial)
			persist := &blockingAlertConfigPersistence{saveEntered: make(chan struct{}), releaseSave: make(chan struct{})}
			monitor := new(MockAlertMonitor)
			monitor.On("GetAlertManager").Return(alertMgr)
			monitor.On("GetConfigPersistence").Return(persist)
			notificationMgr := notifications.NewNotificationManagerWithDataDir("", t.TempDir())
			t.Cleanup(notificationMgr.Stop)
			monitor.On("GetNotificationManager").Return(notificationMgr)

			w := httptest.NewRecorder()
			done := make(chan struct{})
			go func() {
				defer close(done)
				change(NewAlertHandlers(nil, monitor, nil), w)
			}()
			<-persist.saveEntered
			_, free := alertMgr.TryLockConfigEdits()
			close(persist.releaseSave)
			<-done
			assert.False(t, free, "a background change could start during the save")
			assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
			unlock, free := alertMgr.TryLockConfigEdits()
			require.True(t, free)
			unlock()
		})
	}
}
