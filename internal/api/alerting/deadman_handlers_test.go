package alerting

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestDeadManConfigurationHandlersKeepCredentialSecretAndUpdatesAtomic(t *testing.T) {
	t.Parallel()
	const secretURL = "https://watchdog.example.com/ping/credential-token"

	t.Run("GET masks configured URL", func(t *testing.T) {
		monitor := new(MockAlertMonitor)
		monitor.On("DeadManConfig").Return(notifications.DeadManConfig{PingURL: secretURL}).Once()
		handler := NewAlertHandlers(nil, monitor, nil)
		response := httptest.NewRecorder()

		handler.GetDeadManConfig(response, httptest.NewRequest(http.MethodGet, "/api/alerts/deadman/config", nil))

		assert.Equal(t, http.StatusOK, response.Code)
		assert.NotContains(t, response.Body.String(), secretURL)
		assert.NotContains(t, response.Body.String(), "credential-token")
		assert.Contains(t, response.Body.String(), deadManRedactedPingURL)
		assert.Contains(t, response.Body.String(), `"configured":true`)
		monitor.AssertExpectations(t)
	})

	t.Run("redacted sentinel preserves stored URL", func(t *testing.T) {
		monitor := new(MockAlertMonitor)
		monitor.On("DeadManConfig").Return(notifications.DeadManConfig{PingURL: secretURL}).Once()
		monitor.On("UpdateDeadManConfig", notifications.DeadManConfig{PingURL: secretURL}).Return(nil).Once()
		handler := NewAlertHandlers(nil, monitor, nil)
		response := httptest.NewRecorder()

		handler.UpdateDeadManConfig(response, httptest.NewRequest(
			http.MethodPut,
			"/api/alerts/deadman/config",
			strings.NewReader(`{"pingUrl":"***REDACTED***"}`),
		))

		assert.Equal(t, http.StatusOK, response.Code)
		assert.NotContains(t, response.Body.String(), secretURL)
		monitor.AssertExpectations(t)
	})

	t.Run("empty URL explicitly removes destination", func(t *testing.T) {
		monitor := new(MockAlertMonitor)
		monitor.On("UpdateDeadManConfig", notifications.DeadManConfig{}).Return(nil).Once()
		handler := NewAlertHandlers(nil, monitor, nil)
		response := httptest.NewRecorder()

		handler.UpdateDeadManConfig(response, httptest.NewRequest(
			http.MethodPut,
			"/api/alerts/deadman/config",
			strings.NewReader(`{"pingUrl":""}`),
		))

		assert.Equal(t, http.StatusOK, response.Code)
		assert.Contains(t, response.Body.String(), `"configured":false`)
		monitor.AssertExpectations(t)
	})

	t.Run("invalid same-host URL never reaches persistence", func(t *testing.T) {
		monitor := new(MockAlertMonitor)
		handler := NewAlertHandlers(nil, monitor, nil)
		response := httptest.NewRecorder()

		handler.UpdateDeadManConfig(response, httptest.NewRequest(
			http.MethodPut,
			"/api/alerts/deadman/config",
			strings.NewReader(`{"pingUrl":"http://127.0.0.1/ping/token"}`),
		))

		assert.Equal(t, http.StatusBadRequest, response.Code)
		monitor.AssertNotCalled(t, "UpdateDeadManConfig", mock.Anything)
	})

	t.Run("persistence errors do not echo URL", func(t *testing.T) {
		monitor := new(MockAlertMonitor)
		monitor.On("UpdateDeadManConfig", notifications.DeadManConfig{PingURL: secretURL}).Return(errors.New("disk full near credential-token")).Once()
		handler := NewAlertHandlers(nil, monitor, nil)
		response := httptest.NewRecorder()

		handler.UpdateDeadManConfig(response, httptest.NewRequest(
			http.MethodPut,
			"/api/alerts/deadman/config",
			strings.NewReader(`{"pingUrl":"https://watchdog.example.com/ping/credential-token"}`),
		))

		assert.Equal(t, http.StatusInternalServerError, response.Code)
		assert.NotContains(t, response.Body.String(), "credential-token")
		monitor.AssertExpectations(t)
	})
}

func TestDeadManStatusHandlerReturnsOnlyOperationalReadModel(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)
	monitor := new(MockAlertMonitor)
	monitor.On("DeadManStatus").Return(monitoring.DeadManStatus{
		Configured:             true,
		State:                  "healthy",
		HeartbeatIntervalSecs:  60,
		RecommendedGraceSecs:   180,
		LastMonitoringProgress: &now,
		LastSuccessAt:          &now,
	}).Once()
	handler := NewAlertHandlers(nil, monitor, nil)
	response := httptest.NewRecorder()

	handler.GetDeadManStatus(response, httptest.NewRequest(http.MethodGet, "/api/alerts/deadman/status", nil))

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"state":"healthy"`)
	assert.NotContains(t, response.Body.String(), "pingUrl")
	assert.NotContains(t, response.Body.String(), "fingerprint")
	monitor.AssertExpectations(t)
}

// TestDeadManConfigurationHonoursTenantOutboundPolicy covers the External
// watchdog save path for organization administrators without instance
// authority: the watchdog worker pings the URL from the Pulse server, so a
// tenant on Pulse Cloud must not aim it at a private address.
func TestDeadManConfigurationHonoursTenantOutboundPolicy(t *testing.T) {
	t.Parallel()
	const privateURL = "http://10.0.0.5:8000/ping/credential-token"

	t.Run("tenant without private networks is refused before persistence", func(t *testing.T) {
		monitor := new(MockAlertMonitor)
		handler := NewAlertHandlers(nil, monitor, nil)
		response := httptest.NewRecorder()
		request := httptest.NewRequest(
			http.MethodPut,
			"/api/alerts/deadman/config",
			strings.NewReader(`{"pingUrl":"`+privateURL+`"}`),
		)
		request = request.WithContext(securityutil.WithTenantOutboundPolicy(
			request.Context(),
			securityutil.TenantOutboundPolicy{AllowPrivateNetworks: false},
		))

		handler.UpdateDeadManConfig(response, request)

		assert.Equal(t, http.StatusForbidden, response.Code)
		assert.NotContains(t, response.Body.String(), "credential-token")
		monitor.AssertNotCalled(t, "UpdateDeadManConfig", mock.Anything)
	})

	t.Run("self-hosted tenant keeps private watchdogs", func(t *testing.T) {
		monitor := new(MockAlertMonitor)
		monitor.On("UpdateDeadManConfig", notifications.DeadManConfig{PingURL: privateURL}).Return(nil).Once()
		handler := NewAlertHandlers(nil, monitor, nil)
		response := httptest.NewRecorder()
		request := httptest.NewRequest(
			http.MethodPut,
			"/api/alerts/deadman/config",
			strings.NewReader(`{"pingUrl":"`+privateURL+`"}`),
		)
		request = request.WithContext(securityutil.WithTenantOutboundPolicy(
			request.Context(),
			securityutil.TenantOutboundPolicy{AllowPrivateNetworks: true},
		))

		handler.UpdateDeadManConfig(response, request)

		assert.Equal(t, http.StatusOK, response.Code)
		monitor.AssertExpectations(t)
	})

	t.Run("instance authority without a policy keeps private watchdogs", func(t *testing.T) {
		monitor := new(MockAlertMonitor)
		monitor.On("UpdateDeadManConfig", notifications.DeadManConfig{PingURL: privateURL}).Return(nil).Once()
		handler := NewAlertHandlers(nil, monitor, nil)
		response := httptest.NewRecorder()

		handler.UpdateDeadManConfig(response, httptest.NewRequest(
			http.MethodPut,
			"/api/alerts/deadman/config",
			strings.NewReader(`{"pingUrl":"`+privateURL+`"}`),
		))

		assert.Equal(t, http.StatusOK, response.Code)
		monitor.AssertExpectations(t)
	})

	t.Run("cloud metadata URL is refused for everyone", func(t *testing.T) {
		monitor := new(MockAlertMonitor)
		handler := NewAlertHandlers(nil, monitor, nil)
		response := httptest.NewRecorder()

		handler.UpdateDeadManConfig(response, httptest.NewRequest(
			http.MethodPut,
			"/api/alerts/deadman/config",
			strings.NewReader(`{"pingUrl":"http://168.63.129.16/ping/credential-token"}`),
		))

		assert.Equal(t, http.StatusBadRequest, response.Code)
		assert.NotContains(t, response.Body.String(), "credential-token")
		monitor.AssertNotCalled(t, "UpdateDeadManConfig", mock.Anything)
	})
}

// A body without the URL says nothing about the watchdog, so it must not be
// read as a request to remove it.
func TestDeadManUpdateWithoutURLIsRefused(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{}`, `null`, `{"configured":true}`, `{"pingUrl":null}`} {
		response := httptest.NewRecorder()
		NewAlertHandlers(nil, new(MockAlertMonitor), nil).UpdateDeadManConfig(response, httptest.NewRequest(
			http.MethodPut, "/api/alerts/deadman/config", strings.NewReader(body)))
		assert.Equal(t, http.StatusBadRequest, response.Code, body)
		assert.Contains(t, response.Body.String(), "pingUrl is required")
	}
}
