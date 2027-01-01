package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/updates"
)

// MockUpdateManager implements UpdateManager interface for testing
type MockUpdateManager struct {
	CheckOptionsFunc        func(context.Context, updates.UpdateCheckOptions) (*updates.UpdateInfo, error)
	CheckForUpdatesFunc     func(ctx context.Context, channel string) (*updates.UpdateInfo, error)
	GetReleaseNotesFunc     func(ctx context.Context, version string) (*updates.ReleaseNotesInfo, error)
	GetReleaseNoteImageFunc func(ctx context.Context, version, name string) ([]byte, error)
	ApplyUpdateFunc         func(ctx context.Context, req updates.ApplyUpdateRequest) error
	RollbackToBackupFunc    func(ctx context.Context, req updates.RollbackRequest) error
	GetStatusFunc           func() updates.UpdateStatus
	GetSSECachedStatusFunc  func() (updates.UpdateStatus, time.Time)
	AddSSEClientFunc        func(w http.ResponseWriter, clientID string) *updates.SSEClient
	RemoveSSEClientFunc     func(clientID string)
	CheckProRuntimeFunc     func(ctx context.Context, channel string) (*updates.ProRuntimeSwitch, error)
	ApplyProRuntimeFunc     func(ctx context.Context, channel string, by updates.InitiatedBy, via updates.InitiatedVia) error
}

func (m *MockUpdateManager) GetReleaseNoteImage(ctx context.Context, version, name string) ([]byte, error) {
	if m.GetReleaseNoteImageFunc != nil {
		return m.GetReleaseNoteImageFunc(ctx, version, name)
	}
	return nil, updates.ErrReleaseNotFound
}

func (m *MockUpdateManager) CheckProRuntimeSwitch(ctx context.Context, channel string) (*updates.ProRuntimeSwitch, error) {
	if m.CheckProRuntimeFunc != nil {
		return m.CheckProRuntimeFunc(ctx, channel)
	}
	return &updates.ProRuntimeSwitch{Reason: updates.ProRuntimeSwitchReasonNotActivated}, nil
}

func (m *MockUpdateManager) ApplyProRuntimeSwitch(ctx context.Context, channel string, by updates.InitiatedBy, via updates.InitiatedVia) error {
	if m.ApplyProRuntimeFunc != nil {
		return m.ApplyProRuntimeFunc(ctx, channel, by, via)
	}
	return nil
}

func (m *MockUpdateManager) GetReleaseNotes(ctx context.Context, version string) (*updates.ReleaseNotesInfo, error) {
	if m.GetReleaseNotesFunc != nil {
		return m.GetReleaseNotesFunc(ctx, version)
	}
	return nil, updates.ErrReleaseNotFound
}

func (m *MockUpdateManager) CheckForUpdatesWithOptions(ctx context.Context, options updates.UpdateCheckOptions) (*updates.UpdateInfo, error) {
	if m.CheckOptionsFunc != nil {
		return m.CheckOptionsFunc(ctx, options)
	}
	channel := options.Channel
	if m.CheckForUpdatesFunc != nil {
		return m.CheckForUpdatesFunc(ctx, channel)
	}
	return nil, nil
}

func (m *MockUpdateManager) ApplyUpdate(ctx context.Context, req updates.ApplyUpdateRequest) error {
	if m.ApplyUpdateFunc != nil {
		return m.ApplyUpdateFunc(ctx, req)
	}
	return nil
}

func (m *MockUpdateManager) RollbackToBackup(ctx context.Context, req updates.RollbackRequest) error {
	if m.RollbackToBackupFunc != nil {
		return m.RollbackToBackupFunc(ctx, req)
	}
	return nil
}

func (m *MockUpdateManager) GetStatus() updates.UpdateStatus {
	if m.GetStatusFunc != nil {
		return m.GetStatusFunc()
	}
	return updates.UpdateStatus{}
}

func (m *MockUpdateManager) GetSSECachedStatus() (updates.UpdateStatus, time.Time) {
	if m.GetSSECachedStatusFunc != nil {
		return m.GetSSECachedStatusFunc()
	}
	return updates.UpdateStatus{}, time.Time{}
}

func (m *MockUpdateManager) AddSSEClient(w http.ResponseWriter, clientID string) *updates.SSEClient {
	if m.AddSSEClientFunc != nil {
		return m.AddSSEClientFunc(w, clientID)
	}
	return nil
}

func (m *MockUpdateManager) RemoveSSEClient(clientID string) {
	if m.RemoveSSEClientFunc != nil {
		m.RemoveSSEClientFunc(clientID)
	}
}

func TestHandleCheckUpdates_Success(t *testing.T) {
	mockManager := &MockUpdateManager{
		CheckForUpdatesFunc: func(ctx context.Context, channel string) (*updates.UpdateInfo, error) {
			return &updates.UpdateInfo{
				Available:      true,
				LatestVersion:  "v1.2.3",
				CurrentVersion: "v1.0.0",
			}, nil
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/updates/check", nil)

	h.HandleCheckUpdates(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	var info updates.UpdateInfo
	_ = json.NewDecoder(w.Body).Decode(&info)
	if !info.Available || info.LatestVersion != "v1.2.3" {
		t.Errorf("Unexpected response: %+v", info)
	}
}

func TestHandleCheckUpdates_Error(t *testing.T) {
	mockManager := &MockUpdateManager{
		CheckForUpdatesFunc: func(ctx context.Context, channel string) (*updates.UpdateInfo, error) {
			return nil, errors.New("github down")
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/updates/check", nil)

	h.HandleCheckUpdates(w, r)

	if w.Code != http.StatusInternalServerError {
		t.Errorf("Expected status 500, got %d", w.Code)
	}
	body := strings.TrimSpace(w.Body.String())
	if want := updates.UpdateCheckFailureMessage(errors.New("github down")); body != want {
		t.Errorf("body = %q, want %q", body, want)
	}
	if strings.Contains(body, "github down") {
		t.Errorf("response exposes the underlying error: %q", body)
	}
}

func TestHandleCheckUpdates_InvalidChannel(t *testing.T) {
	mockManager := &MockUpdateManager{
		CheckForUpdatesFunc: func(ctx context.Context, channel string) (*updates.UpdateInfo, error) {
			t.Fatalf("CheckForUpdatesWithChannel should not be called for invalid channels")
			return nil, nil
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/updates/check?channel=beta", nil)

	h.HandleCheckUpdates(w, r)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
	}
}

func TestHandleGetReleaseNotes(t *testing.T) {
	publishedAt := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	mockManager := &MockUpdateManager{
		GetReleaseNotesFunc: func(_ context.Context, version string) (*updates.ReleaseNotesInfo, error) {
			if version != "6.1.0-rc.1" {
				t.Fatalf("expected running version 6.1.0-rc.1, got %q", version)
			}
			return &updates.ReleaseNotesInfo{
				Version:      version,
				ReleaseNotes: "## Highlights\n- Reviewed actions",
				ReleaseDate:  publishedAt,
				IsPrerelease: true,
			}, nil
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	h.getCurrentVersion = func() (*updates.VersionInfo, error) {
		return &updates.VersionInfo{Version: "6.1.0-rc.1"}, nil
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/updates/release-notes", nil)

	h.HandleGetReleaseNotes(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
	}
	var info updates.ReleaseNotesInfo
	if err := json.NewDecoder(w.Body).Decode(&info); err != nil {
		t.Fatalf("decode release notes response: %v", err)
	}
	if info.Version != "6.1.0-rc.1" || info.ReleaseNotes == "" || !info.IsPrerelease {
		t.Fatalf("unexpected release notes response: %+v", info)
	}
	if !info.ReleaseDate.Equal(publishedAt) {
		t.Fatalf("expected release date %v, got %v", publishedAt, info.ReleaseDate)
	}
}

func TestHandleGetReleaseNotesRejectsDevelopmentBuild(t *testing.T) {
	h := NewUpdateHandlers(&MockUpdateManager{}, nil)
	h.getCurrentVersion = func() (*updates.VersionInfo, error) {
		return &updates.VersionInfo{Version: "6.1.0-rc.1+git.1", IsDevelopment: true}, nil
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/updates/release-notes", nil)

	h.HandleGetReleaseNotes(w, r)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected status 404, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHandleGetReleaseNoteImage(t *testing.T) {
	for _, tc := range []struct {
		name        string
		tag         string
		development bool
		source      bool
		upstream    error
		status      int
	}{
		{name: "running release", tag: "v6.6.0", status: 200},
		{name: "other release", tag: "v6.5.0", status: 404},
		{name: "development build", tag: "v6.6.0", development: true, status: 404},
		{name: "source build", tag: "v6.6.0", source: true, status: 404},
		{name: "missing image", tag: "v6.6.0", upstream: updates.ErrReleaseNotFound, status: 404},
		{name: "upstream failure", tag: "v6.6.0", upstream: errors.New("offline"), status: 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			manager := &MockUpdateManager{GetReleaseNoteImageFunc: func(_ context.Context, version, name string) ([]byte, error) {
				calls++
				if version != "6.6.0" || name != "release-note-backups-now.png" {
					t.Fatal("wrong release asset")
				}
				return []byte("PNG fixture"), tc.upstream
			}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h := NewUpdateHandlersWithContext(manager, nil, ctx)
			h.getCurrentVersion = func() (*updates.VersionInfo, error) {
				return &updates.VersionInfo{Version: "6.6.0", IsDevelopment: tc.development, IsSourceBuild: tc.source}, nil
			}
			w := httptest.NewRecorder()
			h.HandleGetReleaseNoteImage(w, httptest.NewRequest(http.MethodGet, "/api/updates/release-notes/assets/"+tc.tag+"/release-note-backups-now.png", nil))
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d", w.Code, tc.status)
			}
			if tc.development || tc.source || tc.tag != "v6.6.0" {
				if calls != 0 {
					t.Fatal("ineligible build fetched screenshots")
				}
			}
			if tc.status == 200 && (w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "private, max-age=86400, immutable") {
				t.Fatal("missing PNG/cache headers")
			}
		})
	}
}

func TestHandleApplyUpdate_Success(t *testing.T) {
	mockManager := &MockUpdateManager{
		ApplyUpdateFunc: func(ctx context.Context, req updates.ApplyUpdateRequest) error {
			if req.DownloadURL != "http://example.com/update.tar.gz" {
				return errors.New("wrong url")
			}
			return nil
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	body := `{"downloadUrl": "http://example.com/update.tar.gz"}`
	r := httptest.NewRequest("POST", "/updates/apply", strings.NewReader(body))

	h.HandleApplyUpdate(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	// Note: ApplyUpdate runs in background, so we just check it was accepted
}

func TestHandleApplyUpdate_PassesAllowDowngrade(t *testing.T) {
	received := make(chan updates.ApplyUpdateRequest, 1)
	mockManager := &MockUpdateManager{
		ApplyUpdateFunc: func(ctx context.Context, req updates.ApplyUpdateRequest) error {
			received <- req
			return nil
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	body := `{"downloadUrl": "https://example.com/update.tar.gz", "allowDowngrade": true}`
	r := httptest.NewRequest(http.MethodPost, "/updates/apply", strings.NewReader(body))

	h.HandleApplyUpdate(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", w.Code, w.Body.String())
	}
	select {
	case req := <-received:
		if !req.AllowDowngrade {
			t.Fatal("expected AllowDowngrade to be passed through to the manager request")
		}
	case <-time.After(time.Second):
		t.Fatal("ApplyUpdate was not invoked")
	}
}

func TestHandleRollbackUpdate_Success(t *testing.T) {
	received := make(chan updates.RollbackRequest, 1)
	mockManager := &MockUpdateManager{
		RollbackToBackupFunc: func(ctx context.Context, req updates.RollbackRequest) error {
			received <- req
			return nil
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	body := `{"eventId": "01JZEXAMPLE"}`
	r := httptest.NewRequest(http.MethodPost, "/updates/rollback", strings.NewReader(body))

	h.HandleRollbackUpdate(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]string
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["status"] != "started" {
		t.Fatalf("expected started status, got %q", resp["status"])
	}
	select {
	case req := <-received:
		if req.EventID != "01JZEXAMPLE" {
			t.Fatalf("expected event ID to be passed through, got %q", req.EventID)
		}
		if req.InitiatedBy != updates.InitiatedByUser || req.InitiatedVia != updates.InitiatedViaUI {
			t.Fatalf("expected user/ui initiation, got %q/%q", req.InitiatedBy, req.InitiatedVia)
		}
	case <-time.After(time.Second):
		t.Fatal("RollbackToBackup was not invoked")
	}
}

func TestHandleRollbackUpdate_InvalidRequests(t *testing.T) {
	mockManager := &MockUpdateManager{
		RollbackToBackupFunc: func(ctx context.Context, req updates.RollbackRequest) error {
			t.Fatal("RollbackToBackup should not be called for invalid requests")
			return nil
		},
	}
	h := NewUpdateHandlers(mockManager, nil)

	t.Run("rejects non-POST", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/updates/rollback", nil)
		h.HandleRollbackUpdate(w, r)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("Expected status %d, got %d", http.StatusMethodNotAllowed, w.Code)
		}
	})

	t.Run("rejects unknown fields", func(t *testing.T) {
		w := httptest.NewRecorder()
		body := `{"eventId":"01JZEXAMPLE","unexpected":true}`
		r := httptest.NewRequest(http.MethodPost, "/updates/rollback", strings.NewReader(body))
		h.HandleRollbackUpdate(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})

	t.Run("rejects missing event ID", func(t *testing.T) {
		w := httptest.NewRecorder()
		body := `{"eventId":"   "}`
		r := httptest.NewRequest(http.MethodPost, "/updates/rollback", strings.NewReader(body))
		h.HandleRollbackUpdate(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})
}

func TestHandleRollbackUpdate_ErrorMapping(t *testing.T) {
	cases := []struct {
		name       string
		managerErr error
		wantCode   int
	}{
		{"entry not found", errors.New("update history entry not found: x"), http.StatusNotFound},
		{"earlier data format", updates.ErrIncompatibleRollback, http.StatusConflict},
		{"backup pruned", errors.New("no retained backup for this update; it may have been pruned by backup retention"), http.StatusConflict},
		{"backup missing on disk", errors.New("backup no longer exists on disk: /var/lib/pulse/backup-1"), http.StatusConflict},
		{"unmanaged path", errors.New("backup path is not a managed update backup: /etc/passwd"), http.StatusConflict},
		{"docker", errors.New("rollback cannot be applied in Docker environment"), http.StatusConflict},
		{"in progress", errors.New("update already in progress"), http.StatusConflict},
		{"unexpected", errors.New("disk exploded"), http.StatusInternalServerError},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockManager := &MockUpdateManager{
				RollbackToBackupFunc: func(ctx context.Context, req updates.RollbackRequest) error {
					return tc.managerErr
				},
			}
			h := NewUpdateHandlers(mockManager, nil)
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/updates/rollback", strings.NewReader(`{"eventId":"01JZEXAMPLE"}`))
			h.HandleRollbackUpdate(w, r)
			if w.Code != tc.wantCode {
				t.Fatalf("expected status %d, got %d: %s", tc.wantCode, w.Code, w.Body.String())
			}
		})
	}
}

func TestHandleApplyUpdate_AlreadyInProgress(t *testing.T) {
	mockManager := &MockUpdateManager{
		ApplyUpdateFunc: func(ctx context.Context, req updates.ApplyUpdateRequest) error {
			return errors.New("update already in progress")
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	body := `{"downloadUrl": "https://example.com/update.tar.gz"}`
	r := httptest.NewRequest(http.MethodPost, "/updates/apply", strings.NewReader(body))

	h.HandleApplyUpdate(w, r)

	if w.Code != http.StatusConflict {
		t.Fatalf("Expected status %d, got %d", http.StatusConflict, w.Code)
	}
	if !strings.Contains(strings.ToLower(w.Body.String()), "already in progress") {
		t.Fatalf("expected conflict message, got %q", w.Body.String())
	}
}

// An update that stops within the start window must name the step, and must not
// blame a step that an earlier update failed at.
func TestHandleApplyUpdate_QuickFailureNamesTheStep(t *testing.T) {
	earlier := updates.UpdateStatus{Status: "error", Message: "Failed to create backup", UpdatedAt: "2026-12-23T10:00:00Z"}
	stopped := updates.UpdateStatus{Status: "error", Message: "Not enough disk space to extract update", UpdatedAt: "2026-12-24T10:00:00Z"}
	for _, tc := range []struct {
		name  string
		after updates.UpdateStatus
		want  string
	}{
		{"this attempt's step", stopped, "Not enough disk space to extract update. The Pulse server log has the details."},
		{"only an earlier failure", earlier, "Failed to start update"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ran atomic.Bool
			manager := &MockUpdateManager{
				ApplyUpdateFunc: func(context.Context, updates.ApplyUpdateRequest) error {
					ran.Store(true)
					return errors.New("open /var/lib/pulse/secret-path: no space left on device")
				},
				GetStatusFunc: func() updates.UpdateStatus {
					if ran.Load() {
						return tc.after
					}
					return earlier
				},
			}
			w := httptest.NewRecorder()
			NewUpdateHandlers(manager, nil).HandleApplyUpdate(w, httptest.NewRequest(http.MethodPost, "/updates/apply",
				strings.NewReader(`{"downloadUrl": "https://example.com/update.tar.gz"}`)))
			if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusInternalServerError || got != tc.want {
				t.Fatalf("got %d %q, want 500 %q", w.Code, got, tc.want)
			}
		})
	}
}

func TestHandleApplyUpdate_InvalidRequestBody(t *testing.T) {
	mockManager := &MockUpdateManager{
		ApplyUpdateFunc: func(ctx context.Context, req updates.ApplyUpdateRequest) error {
			t.Fatalf("ApplyUpdate should not be called for invalid request bodies")
			return nil
		},
	}

	h := NewUpdateHandlers(mockManager, nil)

	t.Run("rejects unknown fields", func(t *testing.T) {
		w := httptest.NewRecorder()
		body := `{"downloadUrl":"https://example.com/update.tar.gz","unexpected":"x"}`
		r := httptest.NewRequest(http.MethodPost, "/updates/apply", strings.NewReader(body))

		h.HandleApplyUpdate(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})

	t.Run("rejects trailing json", func(t *testing.T) {
		w := httptest.NewRecorder()
		body := `{"downloadUrl":"https://example.com/update.tar.gz"} {"extra":true}`
		r := httptest.NewRequest(http.MethodPost, "/updates/apply", strings.NewReader(body))

		h.HandleApplyUpdate(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
	})

	t.Run("rejects whitespace download url", func(t *testing.T) {
		w := httptest.NewRecorder()
		body := `{"downloadUrl":"   "}`
		r := httptest.NewRequest(http.MethodPost, "/updates/apply", strings.NewReader(body))

		h.HandleApplyUpdate(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
		}
		if !strings.Contains(strings.ToLower(w.Body.String()), "download url is required") {
			t.Fatalf("expected missing URL error, got %q", w.Body.String())
		}
	})
}

func TestHandleApplyUpdate_InvalidChannel(t *testing.T) {
	mockManager := &MockUpdateManager{
		ApplyUpdateFunc: func(ctx context.Context, req updates.ApplyUpdateRequest) error {
			t.Fatalf("ApplyUpdate should not be called for invalid channels")
			return nil
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	body := `{"downloadUrl":"https://github.com/rcourtman/Pulse/releases/download/v6.0.0/pulse-v6.0.0-linux-amd64.tar.gz"}`
	r := httptest.NewRequest(http.MethodPost, "/updates/apply?channel=beta", strings.NewReader(body))

	h.HandleApplyUpdate(w, r)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
	}
}

func TestHandleApplyUpdate_StableRejectsPrereleaseTarget(t *testing.T) {
	mockManager := &MockUpdateManager{
		ApplyUpdateFunc: func(ctx context.Context, req updates.ApplyUpdateRequest) error {
			return errors.New("stable channel cannot install prerelease builds")
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	body := `{"downloadUrl":"https://github.com/rcourtman/Pulse/releases/download/v6.0.0-rc.1/pulse-v6.0.0-rc.1-linux-amd64.tar.gz"}`
	r := httptest.NewRequest(http.MethodPost, "/updates/apply?channel=stable", strings.NewReader(body))

	h.HandleApplyUpdate(w, r)

	if w.Code != http.StatusConflict {
		t.Fatalf("Expected status %d, got %d", http.StatusConflict, w.Code)
	}
	if !strings.Contains(strings.ToLower(w.Body.String()), "prerelease") {
		t.Fatalf("expected prerelease conflict message, got %q", w.Body.String())
	}
}

func TestHandleApplyUpdate_BlocksWhenReadinessBlocked(t *testing.T) {
	setMockModeForTest(t, true)

	now := time.Date(2026, 5, 28, 12, 0, 0, 0, time.UTC)
	applyCalled := false
	mockManager := &MockUpdateManager{
		ApplyUpdateFunc: func(ctx context.Context, req updates.ApplyUpdateRequest) error {
			applyCalled = true
			return nil
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	h.now = func() time.Time { return now }
	h.SetUpdateReadinessSources(
		func(context.Context) *config.Config {
			return &config.Config{}
		},
		func(context.Context) []models.Host {
			return []models.Host{{
				ID:           "host-1",
				Hostname:     "host-1",
				LastSeen:     now.Add(-30 * time.Second),
				AgentVersion: "5.1.23",
				IsLegacy:     true,
			}}
		},
	)
	h.registry.Register("mock", &mockUpdater{
		prepareFunc: func(ctx context.Context, req updates.UpdateRequest) (*updates.UpdatePlan, error) {
			if req.Version != "v6.0.0" {
				t.Fatalf("PrepareUpdate version = %q, want v6.0.0", req.Version)
			}
			return &updates.UpdatePlan{
				CanAutoUpdate:   true,
				RollbackSupport: true,
				Instructions:    []string{"install"},
			}, nil
		},
	})

	w := httptest.NewRecorder()
	body := `{"downloadUrl":"https://github.com/rcourtman/Pulse/releases/download/v6.0.0/pulse-v6.0.0-linux-amd64.tar.gz"}`
	r := httptest.NewRequest(http.MethodPost, "/updates/apply?channel=stable", strings.NewReader(body))

	h.HandleApplyUpdate(w, r)

	if w.Code != http.StatusConflict {
		t.Fatalf("Expected status %d, got %d: %s", http.StatusConflict, w.Code, w.Body.String())
	}
	if applyCalled {
		t.Fatal("ApplyUpdate should not be called when readiness is blocked")
	}
	if !strings.Contains(w.Body.String(), "Resolve 1 blocked upgrade check") {
		t.Fatalf("expected readiness summary, got %q", w.Body.String())
	}
}

func TestHandleUpdateStatus_Fresh(t *testing.T) {
	mockManager := &MockUpdateManager{
		GetStatusFunc: func() updates.UpdateStatus {
			return updates.UpdateStatus{Status: "idle"}
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/updates/status", nil)

	h.HandleUpdateStatus(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}
	if w.Header().Get("X-Cache") != "MISS" {
		t.Error("Expected X-Cache: MISS")
	}
}

func TestHandleUpdateStatus_Cached(t *testing.T) {
	mockManager := &MockUpdateManager{
		GetStatusFunc: func() updates.UpdateStatus {
			return updates.UpdateStatus{Status: "fresh"}
		},
		GetSSECachedStatusFunc: func() (updates.UpdateStatus, time.Time) {
			return updates.UpdateStatus{Status: "cached"}, time.Now()
		},
	}

	h := NewUpdateHandlers(mockManager, nil)

	// First request - MISS
	r1 := httptest.NewRequest("GET", "/updates/status", nil)
	r1.RemoteAddr = "1.2.3.4:1234"
	w1 := httptest.NewRecorder()
	h.HandleUpdateStatus(w1, r1)

	if w1.Header().Get("X-Cache") != "MISS" {
		t.Error("Expected first request to be MISS")
	}

	// Second request immediately after - HIT
	r2 := httptest.NewRequest("GET", "/updates/status", nil)
	r2.RemoteAddr = "1.2.3.4:5678" // Same IP
	w2 := httptest.NewRecorder()
	h.HandleUpdateStatus(w2, r2)

	if w2.Header().Get("X-Cache") != "HIT" {
		t.Error("Expected second request to be HIT")
	}

	var status updates.UpdateStatus
	_ = json.NewDecoder(w2.Body).Decode(&status)
	if status.Status != "cached" {
		t.Errorf("Expected cached status, got %s", status.Status)
	}
}

func TestHandleUpdateStream(t *testing.T) {
	mockManager := &MockUpdateManager{
		AddSSEClientFunc: func(w http.ResponseWriter, clientID string) *updates.SSEClient {
			return &updates.SSEClient{
				ID:      clientID,
				Done:    make(chan bool),
				Flusher: w.(http.Flusher),
			}
		},
		RemoveSSEClientFunc: func(clientID string) {},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/updates/stream", nil)

	// Create context that we can cancel to simulate client disconnect
	ctx, cancel := context.WithCancel(context.Background())
	r = r.WithContext(ctx)

	// This blocks until context cancel, so run in goroutine
	done := make(chan bool)
	go func() {
		h.HandleUpdateStream(w, r)
		close(done)
	}()

	// Give it a moment to establish
	time.Sleep(50 * time.Millisecond)

	// Cancel/Disconnect
	cancel()

	select {
	case <-done:
		// Success
	case <-time.After(1 * time.Second):
		t.Fatal("HandleUpdateStream didn't return after context cancel")
	}

	if w.Header().Get("Content-Type") != "text/event-stream" {
		t.Error("Expected text/event-stream content type")
	}
}

// streamFlushRecorder is a goroutine-safe ResponseWriter that records what
// had actually been flushed to the wire at each Flush, so tests can tell a
// flushed SSE frame from one sitting in a buffer.
type streamFlushRecorder struct {
	mu      sync.Mutex
	header  http.Header
	code    int
	written bytes.Buffer
	flushed string
	flushCh chan struct{}
}

func newStreamFlushRecorder() *streamFlushRecorder {
	return &streamFlushRecorder{header: make(http.Header), flushCh: make(chan struct{}, 64)}
}

func (r *streamFlushRecorder) Header() http.Header { return r.header }

func (r *streamFlushRecorder) WriteHeader(code int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.code == 0 {
		r.code = code
	}
}

func (r *streamFlushRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.written.Write(p)
}

func (r *streamFlushRecorder) Flush() {
	r.mu.Lock()
	r.flushed = r.written.String()
	r.mu.Unlock()
	select {
	case r.flushCh <- struct{}{}:
	default:
	}
}

func (r *streamFlushRecorder) flushedBody() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.flushed
}

// waitForFlushed blocks until the flushed body contains every needle.
func (r *streamFlushRecorder) waitForFlushed(t *testing.T, needles ...string) string {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		body := r.flushedBody()
		missing := false
		for _, needle := range needles {
			if !strings.Contains(body, needle) {
				missing = true
				break
			}
		}
		if !missing {
			return body
		}
		select {
		case <-r.flushCh:
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out waiting for flushed %q, flushed so far:\n%s", needles, body)
		}
	}
}

// The update modal stalled at "Downloading 10%" when the progress stream
// went quiet. The stream must advertise itself as unbufferable, put the
// current status on the wire the moment a client connects, and flush every
// later stage in order.
func TestHandleUpdateStream_HeadersImmediateStatusAndFlushedStages(t *testing.T) {
	broadcaster := updates.NewSSEBroadcaster()
	defer broadcaster.Close()

	broadcaster.Broadcast(updates.UpdateStatus{Status: "downloading", Progress: 10, Message: "Downloading update..."})

	h := NewUpdateHandlers(&MockUpdateManager{
		AddSSEClientFunc:    broadcaster.AddClient,
		RemoveSSEClientFunc: broadcaster.RemoveClient,
	}, nil)

	rec := newStreamFlushRecorder()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/updates/stream", nil).WithContext(ctx)

	done := make(chan struct{})
	go func() {
		h.HandleUpdateStream(rec, req)
		close(done)
	}()

	first := rec.waitForFlushed(t, ": connected", `"status":"downloading"`, `"progress":10`)
	if !strings.Contains(first, "data: {") || !strings.HasSuffix(first, "\n\n") {
		t.Fatalf("initial status must be a complete, flushed SSE data frame, got:\n%s", first)
	}

	if got := rec.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", got)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "no-cache") || !strings.Contains(got, "no-transform") {
		t.Fatalf("Cache-Control = %q, want no-cache and no-transform", got)
	}
	if got := rec.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", got)
	}
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("Content-Encoding = %q, the stream must never be compressed", got)
	}

	stages := []updates.UpdateStatus{
		{Status: "verifying", Progress: 25, Message: "Verifying signature..."},
		{Status: "verifying", Progress: 30, Message: "Verifying download..."},
		{Status: "extracting", Progress: 40, Message: "Extracting update..."},
		{Status: "verifying", Progress: 50, Message: "Validating new binary..."},
		{Status: "backing-up", Progress: 60, Message: "Creating backup..."},
		{Status: "applying", Progress: 80, Message: "Applying update..."},
		{Status: "restarting", Progress: 95, Message: "Restarting service..."},
		{Status: "completed", Progress: 100, Message: "Update completed, restarting..."},
	}
	for _, stage := range stages {
		broadcaster.Broadcast(stage)
	}

	body := rec.waitForFlushed(t, `"status":"completed"`)
	last := strings.Index(body, `"progress":10,`)
	for _, stage := range stages {
		marker := fmt.Sprintf(`"progress":%d,`, stage.Progress)
		idx := strings.Index(body, marker)
		if idx < 0 {
			t.Fatalf("stage %s %d never reached the wire:\n%s", stage.Status, stage.Progress, body)
		}
		if idx < last {
			t.Fatalf("stage %s %d was delivered out of order:\n%s", stage.Status, stage.Progress, body)
		}
		last = idx
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("HandleUpdateStream didn't return after client disconnect")
	}
	if n := broadcaster.GetClientCount(); n != 0 {
		t.Fatalf("expected disconnected client to be removed, %d remain", n)
	}
}

func TestHandleUpdateStream_StreamingNotSupported(t *testing.T) {
	mockManager := &MockUpdateManager{
		AddSSEClientFunc: func(w http.ResponseWriter, clientID string) *updates.SSEClient {
			return nil
		},
	}

	h := NewUpdateHandlers(mockManager, nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/updates/stream", nil)

	h.HandleUpdateStream(w, r)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("Expected status 500, got %d", w.Code)
	}
}

func TestApplyCannotOverrideDataCompatibility(t *testing.T) {
	code, message := classifyApplyUpdateStartError(updates.ErrIncompatibleRollback)
	if code != http.StatusConflict || message != updates.ErrIncompatibleRollback.Error() {
		t.Fatalf("expected the matching-data warning, got %d %q", code, message)
	}
}

func TestUpdateHistoryRequiresMatchingStateForLegacyBackups(t *testing.T) {
	history, err := updates.NewUpdateHistory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	kept := filepath.Join(dataDir, "backup-20261130-031500")
	if err := os.Mkdir(kept, 0o755); err != nil {
		t.Fatal(err)
	}
	handler := NewUpdateHandlers(&MockUpdateManager{}, history)
	for _, tc := range []struct {
		from, path string
		blocked    string
	}{
		{"v5.1.36", "/managed/pre-v6", "matching data"},
		{"6.10.0", kept, ""},
		// A backup in a cleared /tmp, or one removed by hand.
		{"6.10.0", filepath.Join(dataDir, "backup-20261129-031500"), "no longer on this server"},
		{"5.1.35", "", ""},
	} {
		id, err := history.CreateEntry(context.Background(), updates.UpdateHistoryEntry{
			Action: "update", Status: updates.StatusSuccess, VersionFrom: tc.from,
			VersionTo: "6.12.0", BackupPath: tc.path,
		})
		if err != nil {
			t.Fatal(err)
		}
		get := httptest.NewRecorder()
		handler.HandleGetUpdateHistoryEntry(get, httptest.NewRequest("GET", "/updates/history/entry?id="+id, nil))
		list := httptest.NewRecorder()
		handler.HandleListUpdateHistory(list, httptest.NewRequest("GET", "/updates/history?limit=1", nil))
		if get.Code != http.StatusOK || list.Code != http.StatusOK {
			t.Fatalf("get=%v list=%v", get.Code, list.Code)
		}
		var row map[string]any
		var rows []map[string]any
		if json.Unmarshal(get.Body.Bytes(), &row) != nil || json.Unmarshal(list.Body.Bytes(), &rows) != nil || len(rows) != 1 {
			t.Fatalf("get=%s list=%s", get.Body, list.Body)
		}
		for _, entry := range []map[string]any{row, rows[0]} {
			reason, present := entry["rollback_blocked_reason"].(string)
			if entry["event_id"] != id || present != (tc.blocked != "") || !strings.Contains(reason, tc.blocked) {
				t.Fatalf("incorrect rollback advice: %+v", entry)
			}
			if tc.path != "" && entry["backup_path"] != tc.path {
				t.Fatalf("lost snapshot reference for %s", tc.from)
			}
		}
	}
}

func TestHandleListUpdateHistory(t *testing.T) {
	tmp := t.TempDir()
	history, _ := updates.NewUpdateHistory(tmp)

	// Pre-populate history
	if _, err := history.CreateEntry(context.Background(), updates.UpdateHistoryEntry{
		EventID:   "test-entry",
		Status:    updates.StatusSuccess,
		VersionTo: "v1.2.3",
	}); err != nil {
		t.Fatalf("Failed to create history entry: %v", err)
	}

	h := NewUpdateHandlers(&MockUpdateManager{}, history)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/updates/history", nil)

	h.HandleListUpdateHistory(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	var entries []updates.UpdateHistoryEntry
	_ = json.NewDecoder(w.Body).Decode(&entries)
	if len(entries) != 1 {
		t.Errorf("Expected 1 entry, got %d", len(entries))
	}
}

// #5422: after a forced container restart the update that the restart killed
// must not be served as still running beside the attempt that later succeeded.
func TestHandleListUpdateHistoryReportsAttemptStoppedByRestartAsInterrupted(t *testing.T) {
	tmp := t.TempDir()
	journal := strings.Join([]string{
		`{"event_id":"killed-by-restart","timestamp":"2026-12-01T10:00:00Z","action":"update","channel":"stable","version_from":"6.9.0","version_to":"6.10.0","deployment_type":"proxmoxve","initiated_by":"user","initiated_via":"ui","status":"in_progress","duration_ms":0,"dry_run":false}`,
		`{"event_id":"retried","timestamp":"2026-12-01T10:20:00Z","action":"update","channel":"stable","version_from":"6.9.0","version_to":"6.10.0","deployment_type":"proxmoxve","initiated_by":"user","initiated_via":"ui","status":"success","duration_ms":41000,"dry_run":false}`,
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(tmp, "update-history.jsonl"), []byte(journal), 0o600); err != nil {
		t.Fatalf("write history journal: %v", err)
	}

	history, err := updates.NewUpdateHistory(tmp)
	if err != nil {
		t.Fatalf("NewUpdateHistory: %v", err)
	}
	h := NewUpdateHandlers(&MockUpdateManager{}, history)
	w := httptest.NewRecorder()
	h.HandleListUpdateHistory(w, httptest.NewRequest(http.MethodGet, "/updates/history", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}

	var entries []struct {
		EventID string `json:"event_id"`
		Status  string `json:"status"`
		Error   *struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &entries); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	if len(entries) != 2 || entries[0].EventID != "retried" || entries[1].EventID != "killed-by-restart" {
		t.Fatalf("entries = %+v, want retried then killed-by-restart", entries)
	}
	if entries[0].Status != "success" || entries[0].Error != nil {
		t.Fatalf("retried attempt = %+v, want success without error", entries[0])
	}
	killed := entries[1]
	if killed.Status != "failed" || killed.Error == nil || killed.Error.Code != "interrupted" ||
		!strings.Contains(killed.Error.Message, "Pulse stopped before this update finished") {
		t.Fatalf("attempt stopped by the restart = %+v (error %+v), want failed with interrupted reason", killed, killed.Error)
	}
	if strings.Contains(w.Body.String(), `"in_progress"`) {
		t.Fatalf("history still reports an in_progress attempt after restart: %s", w.Body.String())
	}
}

func TestHandleListUpdateHistory_ErrorPaths(t *testing.T) {
	h := NewUpdateHandlers(&MockUpdateManager{}, nil)

	t.Run("method not allowed", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/updates/history", nil)
		h.HandleListUpdateHistory(w, r)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("Expected status 405, got %d", w.Code)
		}
	})

	t.Run("history unavailable", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/updates/history", nil)
		h.HandleListUpdateHistory(w, r)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("Expected status 503, got %d", w.Code)
		}
	})
}

func TestHandleGetUpdateHistoryEntry(t *testing.T) {
	tmp := t.TempDir()
	history, _ := updates.NewUpdateHistory(tmp)

	// Pre-populate history
	if _, err := history.CreateEntry(context.Background(), updates.UpdateHistoryEntry{
		EventID:   "test-entry-1",
		Status:    updates.StatusSuccess,
		VersionTo: "v1.2.3",
	}); err != nil {
		t.Fatalf("Failed to create history entry: %v", err)
	}

	h := NewUpdateHandlers(&MockUpdateManager{}, history)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/updates/history/entry?id=test-entry-1", nil)

	h.HandleGetUpdateHistoryEntry(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	var entry updates.UpdateHistoryEntry
	_ = json.NewDecoder(w.Body).Decode(&entry)
	if entry.EventID != "test-entry-1" {
		t.Errorf("Expected EventID test-entry-1, got %s", entry.EventID)
	}
}

func TestHandleGetUpdateHistoryEntry_ErrorPaths(t *testing.T) {
	tmp := t.TempDir()
	history, err := updates.NewUpdateHistory(tmp)
	if err != nil {
		t.Fatalf("failed to create update history: %v", err)
	}

	h := NewUpdateHandlers(&MockUpdateManager{}, history)

	t.Run("method not allowed", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/updates/history/entry?id=test-entry", nil)
		h.HandleGetUpdateHistoryEntry(w, r)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("Expected status 405, got %d", w.Code)
		}
	})

	t.Run("missing id", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/updates/history/entry", nil)
		h.HandleGetUpdateHistoryEntry(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("Expected status 400, got %d", w.Code)
		}
	})

	t.Run("entry not found", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/updates/history/entry?id=does-not-exist", nil)
		h.HandleGetUpdateHistoryEntry(w, r)
		if w.Code != http.StatusNotFound {
			t.Fatalf("Expected status 404, got %d", w.Code)
		}
	})

	t.Run("history unavailable", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/updates/history/entry?id=test-entry", nil)
		NewUpdateHandlers(&MockUpdateManager{}, nil).HandleGetUpdateHistoryEntry(w, r)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("Expected status 503, got %d", w.Code)
		}
	})
}

func TestDoCleanupRateLimits(t *testing.T) {
	h := NewUpdateHandlers(nil, nil)
	now := time.Now()
	h.statusRateLimits["old"] = now.Add(-15 * time.Minute)
	h.statusRateLimits["new"] = now.Add(-5 * time.Minute)

	h.doCleanupRateLimits(now)

	if _, ok := h.statusRateLimits["old"]; ok {
		t.Error("Old entry not cleaned up")
	}
	if _, ok := h.statusRateLimits["new"]; !ok {
		t.Error("New entry cleaned up prematurely")
	}
}

type mockUpdater struct {
	updates.Updater
	prepareFunc func(ctx context.Context, req updates.UpdateRequest) (*updates.UpdatePlan, error)
}

func (m *mockUpdater) PrepareUpdate(ctx context.Context, req updates.UpdateRequest) (*updates.UpdatePlan, error) {
	return m.prepareFunc(ctx, req)
}

func TestHandleGetUpdatePlan(t *testing.T) {
	// Set mock mode so GetCurrentVersion returns "mock"
	setMockModeForTest(t, true)

	mu := &mockUpdater{
		prepareFunc: func(ctx context.Context, req updates.UpdateRequest) (*updates.UpdatePlan, error) {
			return &updates.UpdatePlan{
				Instructions: []string{"test"},
			}, nil
		},
	}

	h := NewUpdateHandlers(nil, nil)
	h.registry.Register("mock", mu)

	// Test missing version
	r := httptest.NewRequest("GET", "/api/updates/plan", nil)
	w := httptest.NewRecorder()
	h.HandleGetUpdatePlan(w, r)
	if w.Code != http.StatusBadRequest {
		t.Errorf("Expected 400, got %d", w.Code)
	}

	// Test success
	r = httptest.NewRequest("GET", "/api/updates/plan?version=v1.2.3", nil)
	w = httptest.NewRecorder()
	h.HandleGetUpdatePlan(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("Expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var plan updates.UpdatePlan
	_ = json.NewDecoder(w.Body).Decode(&plan)
	if len(plan.Instructions) != 1 {
		t.Errorf("Expected 1 instruction, got %d", len(plan.Instructions))
	}
	if plan.Prerequisites == nil {
		t.Fatal("expected prerequisites to normalize to an empty slice")
	}
}

// TestUpdateHandlersRegistryProvidesPlans pins the registry wiring behind
// GET /api/updates/plan: every registered deployment adapter is a plan
// provider that yields usable instructions. The adapters own no apply or
// rollback machinery; the real apply runs through the manager pipeline.
func TestUpdateHandlersRegistryProvidesPlans(t *testing.T) {
	h := NewUpdateHandlers(nil, nil)

	cases := []struct {
		deploymentType string
		supportsApply  bool
	}{
		{"systemd", true},
		{"proxmoxve", true},
		{"docker", false},
		{"aur", false},
	}

	for _, tc := range cases {
		t.Run(tc.deploymentType, func(t *testing.T) {
			updater, err := h.registry.Get(tc.deploymentType)
			if err != nil {
				t.Fatalf("registry.Get(%q): %v", tc.deploymentType, err)
			}
			if updater.SupportsApply() != tc.supportsApply {
				t.Errorf("SupportsApply() = %v, want %v", updater.SupportsApply(), tc.supportsApply)
			}
			plan, err := updater.PrepareUpdate(context.Background(), updates.UpdateRequest{Version: "v6.0.5"})
			if err != nil {
				t.Fatalf("PrepareUpdate: %v", err)
			}
			if len(plan.Instructions) == 0 {
				t.Errorf("expected plan instructions for %q", tc.deploymentType)
			}
			if plan.CanAutoUpdate != tc.supportsApply {
				t.Errorf("CanAutoUpdate = %v, want %v", plan.CanAutoUpdate, tc.supportsApply)
			}
		})
	}
}

func TestHandleGetUpdatePlan_DockerSavedDeployment(t *testing.T) {
	setMockModeForTest(t, true)
	t.Setenv("PULSE_DOCKER_IMAGE_REPO", "registry.example:5000/team/pulse")
	h := NewUpdateHandlers(nil, nil)
	// Exercise the real registered adapter through the handler, independent
	// of the test host's deployment detection and without a Docker daemon.
	h.registry.Register("mock", updates.NewDockerUpdater())
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/updates/plan?version=v6.5.0", nil)
	h.HandleGetUpdatePlan(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("plan status = %d: %s", w.Code, w.Body.String())
	}
	var plan updates.UpdatePlan
	if err := json.NewDecoder(w.Body).Decode(&plan); err != nil {
		t.Fatal(err)
	}
	if plan.CanAutoUpdate || plan.RequiresRoot || !plan.RollbackSupport {
		t.Fatalf("Docker plan capabilities changed: %+v", plan)
	}
	if len(plan.Instructions) == 0 || plan.Instructions[0] != "docker pull 'registry.example:5000/team/pulse:6.5.0'" {
		t.Fatalf("copyable Docker plan = %v", plan.Instructions)
	}
	for _, instruction := range plan.Instructions[1:] {
		if strings.HasPrefix(instruction, "docker ") || strings.Contains(instruction, "--name pulse") {
			t.Fatalf("wire plan guesses a deployment mutation: %q", instruction)
		}
	}
	// Recovery must precede recreation even when the adapter splits the
	// instructions for memory mounts and the writable container layer.
	remaining := strings.Join(plan.Instructions[1:], "\n")
	for _, step := range []string{
		"consistent private backup",
		"leave it running until a complete copy is safe",
		"copy the entire data directory with Pulse safely stopped",
		"Verify the copy on persistent storage",
		"original Compose file",
		"leave the running container unchanged",
		"Check the running image",
		"does not undo data migrations",
	} {
		_, rest, found := strings.Cut(remaining, step)
		if !found {
			t.Fatalf("Docker plan missing or out of order at %q: %v", step, plan.Instructions)
		}
		remaining = rest
	}
	if len(plan.Prerequisites) != 2 {
		t.Fatalf("saved-deployment prerequisites did not reach the API: %v", plan.Prerequisites)
	}
}

func TestHandleGetUpdatePlan_IncludesUpgradeReadiness(t *testing.T) {
	setMockModeForTest(t, true)

	now := time.Date(2026, 5, 28, 12, 0, 0, 0, time.UTC)
	rawToken := "abcdef1234567890abcdef1234567890"
	record, err := config.NewAPITokenRecord(rawToken, "agent", []string{config.ScopeAgentReport})
	if err != nil {
		t.Fatalf("NewAPITokenRecord: %v", err)
	}

	h := NewUpdateHandlers(nil, nil)
	h.now = func() time.Time { return now }
	h.SetUpdateReadinessSources(
		func(context.Context) *config.Config {
			return &config.Config{APITokens: []config.APITokenRecord{*record}}
		},
		func(context.Context) []models.Host {
			return []models.Host{{
				ID:           "host-1",
				Hostname:     "host-1",
				LastSeen:     now.Add(-30 * time.Second),
				AgentVersion: "5.1.23",
				IsLegacy:     true,
			}}
		},
	)
	h.registry.Register("mock", &mockUpdater{
		prepareFunc: func(ctx context.Context, req updates.UpdateRequest) (*updates.UpdatePlan, error) {
			return &updates.UpdatePlan{
				CanAutoUpdate:   true,
				RollbackSupport: true,
				Instructions:    []string{"install"},
			}, nil
		},
	})

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/updates/plan?version=v6.0.0", nil)
	h.HandleGetUpdatePlan(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", w.Code, w.Body.String())
	}

	var plan updates.UpdatePlan
	if err := json.NewDecoder(w.Body).Decode(&plan); err != nil {
		t.Fatalf("decode plan: %v", err)
	}
	if plan.Readiness == nil {
		t.Fatal("expected readiness on update plan")
	}
	if plan.Readiness.Status != "attention" {
		t.Fatalf("readiness status = %q, want attention: %#v", plan.Readiness.Status, plan.Readiness)
	}
	if len(plan.Readiness.Checks) != 4 {
		t.Fatalf("readiness checks = %d, want 4", len(plan.Readiness.Checks))
	}
	if got := plan.Readiness.Checks[2].ID; got != "agent-migration-security" {
		t.Fatalf("readiness check[2] id = %q, want agent-migration-security", got)
	}
	if got := plan.Readiness.Checks[2].Status; got != "warning" {
		t.Fatalf("agent migration security status = %q, want warning", got)
	}
}

func TestHandleGetUpdatePlan_InvalidChannel(t *testing.T) {
	setMockModeForTest(t, true)

	h := NewUpdateHandlers(nil, nil)
	h.registry.Register("mock", &mockUpdater{
		prepareFunc: func(ctx context.Context, req updates.UpdateRequest) (*updates.UpdatePlan, error) {
			t.Fatalf("PrepareUpdate should not be called for invalid channels")
			return nil, nil
		},
	})

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/updates/plan?version=v1.2.3&channel=beta", nil)
	h.HandleGetUpdatePlan(w, r)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
	}
}

func TestHandleGetUpdatePlan_PrepareError(t *testing.T) {
	setMockModeForTest(t, true)

	h := NewUpdateHandlers(nil, nil)
	h.registry.Register("mock", &mockUpdater{
		prepareFunc: func(ctx context.Context, req updates.UpdateRequest) (*updates.UpdatePlan, error) {
			return nil, errors.New("prepare failed")
		},
	})

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/updates/plan?version=v1.2.3", nil)
	h.HandleGetUpdatePlan(w, r)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("Expected status 500, got %d", w.Code)
	}
}

func TestManualServerUpdateKeepsPulseRunningUntilVerification(t *testing.T) {
	plan, ok := fallbackManualUpdatePlan("manual", "v6.11.0")
	if !ok || plan.CanAutoUpdate {
		t.Fatal("expected manual update guidance")
	}
	steps := strings.Join(plan.Instructions, " ")
	download := strings.Index(steps, "Pulse v6.11.0")
	verify := strings.Index(steps, "Verify the signature")
	stop := strings.Index(steps, "stopping Pulse")
	if download < 0 || verify <= download || stop <= verify || !strings.Contains(steps, "data and keys") ||
		!strings.Contains(steps, "same edition") || !strings.Contains(steps, "existing service") {
		t.Errorf("unsafe installation order or missing deployment guidance: %v", plan.Instructions)
	}
}

func TestHandleGetUpdatePlan_ManualFallback(t *testing.T) {
	h := NewUpdateHandlers(nil, nil)

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/updates/plan?version=v6.0.0-rc.1", nil)
	h.HandleGetUpdatePlan(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", w.Code, w.Body.String())
	}

	var plan updates.UpdatePlan
	if err := json.NewDecoder(w.Body).Decode(&plan); err != nil {
		t.Fatalf("decode plan: %v", err)
	}

	if plan.CanAutoUpdate {
		t.Fatalf("Expected manual fallback plan to disable auto updates")
	}
	if len(plan.Instructions) == 0 {
		t.Fatalf("Expected manual fallback plan to include instructions")
	}
	if len(plan.Prerequisites) == 0 {
		t.Fatalf("Expected manual fallback plan to include prerequisites")
	}
}

// TestClassifyApplyUpdateStartError_ProActivation guards the update transport
// contract for the Pro broker path: an unactivated Pro binary's refusal is a
// client-resolvable conflict whose actionable message (activate, or use the
// portal archive path) must reach the UI verbatim, not collapse into the
// generic 500 "Failed to start update".
func TestClassifyApplyUpdateStartError_ProActivation(t *testing.T) {
	err := errors.New("Pulse Pro updates need an activated license: activate in Settings → License, or download the archive from https://pulserelay.pro/download.html and run install.sh --archive")

	status, msg := classifyApplyUpdateStartError(err)
	if status != http.StatusConflict {
		t.Fatalf("expected 409 for the unactivated Pro refusal, got %d", status)
	}
	if !strings.Contains(msg, "activated license") {
		t.Fatalf("expected the actionable refusal message to pass through, got %q", msg)
	}
}

// TestClassifyApplyUpdateStartError_ProStablePrerelease keeps the Pro broker's
// stable-channel refusal (also reached by the Pro runtime switch) a 409 whose
// explanation reaches the UI, not the generic 500 "Failed to start update".
func TestClassifyApplyUpdateStartError_ProStablePrerelease(t *testing.T) {
	err := errors.New("stable channel cannot install prerelease builds (the private Pulse Pro channel currently serves 6.1.0-rc.1)")

	status, msg := classifyApplyUpdateStartError(err)
	if status != http.StatusConflict {
		t.Fatalf("expected 409 for the stable-channel prerelease refusal, got %d", status)
	}
	if !strings.Contains(msg, "6.1.0-rc.1") {
		t.Fatalf("expected the refusal message to pass through, got %q", msg)
	}
}

func TestHandleCheckUpdatesFreshness(t *testing.T) {
	for _, tc := range []struct {
		query  string
		status int
		force  bool
	}{
		{"", 200, false}, {"?force=true", 200, true}, {"?channel=rc&force=true", 200, true}, {"?force=false", 200, false}, {"?force=maybe", 400, false}, {"?force=true&force=false", 400, false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			called := false
			m := &MockUpdateManager{CheckOptionsFunc: func(_ context.Context, options updates.UpdateCheckOptions) (*updates.UpdateInfo, error) {
				called = true
				if options.Force != tc.force {
					t.Fatalf("force=%v", options.Force)
				}
				if strings.Contains(tc.query, "channel=rc") && options.Channel != "rc" {
					t.Fatalf("channel=%q", options.Channel)
				}
				return &updates.UpdateInfo{}, nil
			}}
			w := httptest.NewRecorder()
			NewUpdateHandlers(m, nil).HandleCheckUpdates(w, httptest.NewRequest("GET", "/updates/check"+tc.query, nil))
			if w.Code != tc.status || called != (tc.status == 200) {
				t.Fatalf("status=%d called=%v", w.Code, called)
			}
			if tc.status == 200 && w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("missing no-store")
			}
		})
	}
}

// TestHandleProRuntimeSwitch covers GET /api/updates/pro-runtime and
// POST /api/updates/pro-runtime/apply: the apply re-checks eligibility and only
// starts an in-place switch.
func TestHandleProRuntimeSwitch(t *testing.T) {
	inPlace := &updates.ProRuntimeSwitch{Available: true, InstallInPlace: true, CurrentVersion: "6.5.0", Version: "6.5.0"}

	t.Run("check returns the manager result", func(t *testing.T) {
		var gotChannel string
		h := NewUpdateHandlers(&MockUpdateManager{CheckProRuntimeFunc: func(ctx context.Context, channel string) (*updates.ProRuntimeSwitch, error) {
			gotChannel = channel
			return inPlace, nil
		}}, nil)
		rec := httptest.NewRecorder()
		h.HandleCheckProRuntimeSwitch(rec, httptest.NewRequest(http.MethodGet, "/api/updates/pro-runtime?channel=stable", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
		}
		var got updates.ProRuntimeSwitch
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !got.Available || !got.InstallInPlace || got.Version != "6.5.0" || gotChannel != "stable" {
			t.Fatalf("unexpected result %+v (channel %q)", got, gotChannel)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("check must not be cached, got %q", rec.Header().Get("Cache-Control"))
		}
	})

	t.Run("check rejects other methods and bad channels", func(t *testing.T) {
		h := NewUpdateHandlers(&MockUpdateManager{}, nil)
		rec := httptest.NewRecorder()
		h.HandleCheckProRuntimeSwitch(rec, httptest.NewRequest(http.MethodPost, "/api/updates/pro-runtime", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST status = %d", rec.Code)
		}
		rec = httptest.NewRecorder()
		h.HandleCheckProRuntimeSwitch(rec, httptest.NewRequest(http.MethodGet, "/api/updates/pro-runtime?channel=beta", nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bad channel status = %d", rec.Code)
		}
	})

	t.Run("manager without the switch reports not implemented", func(t *testing.T) {
		h := NewUpdateHandlers(struct{ UpdateManager }{&MockUpdateManager{}}, nil)
		rec := httptest.NewRecorder()
		h.HandleCheckProRuntimeSwitch(rec, httptest.NewRequest(http.MethodGet, "/api/updates/pro-runtime", nil))
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("apply refuses when no in-place switch is offered", func(t *testing.T) {
		for _, result := range []*updates.ProRuntimeSwitch{
			{Reason: updates.ProRuntimeSwitchReasonNotEligible},
			{Available: true, Docker: &updates.DockerUpdateCommands{Version: "v6.5.0"}},
		} {
			applied := false
			h := NewUpdateHandlers(&MockUpdateManager{
				CheckProRuntimeFunc: func(context.Context, string) (*updates.ProRuntimeSwitch, error) { return result, nil },
				ApplyProRuntimeFunc: func(context.Context, string, updates.InitiatedBy, updates.InitiatedVia) error {
					applied = true
					return nil
				},
			}, nil)
			rec := httptest.NewRecorder()
			h.HandleApplyProRuntimeSwitch(rec, httptest.NewRequest(http.MethodPost, "/api/updates/pro-runtime/apply", nil))
			if rec.Code != http.StatusConflict || applied {
				t.Fatalf("expected 409 without apply for %+v, got %d (applied=%v)", result, rec.Code, applied)
			}
		}
	})

	t.Run("apply starts an in-place switch as a user action", func(t *testing.T) {
		applied := make(chan [2]string, 1)
		h := NewUpdateHandlers(&MockUpdateManager{
			CheckProRuntimeFunc: func(context.Context, string) (*updates.ProRuntimeSwitch, error) { return inPlace, nil },
			ApplyProRuntimeFunc: func(_ context.Context, _ string, by updates.InitiatedBy, via updates.InitiatedVia) error {
				applied <- [2]string{string(by), string(via)}
				return nil
			},
		}, nil)
		rec := httptest.NewRecorder()
		h.HandleApplyProRuntimeSwitch(rec, httptest.NewRequest(http.MethodPost, "/api/updates/pro-runtime/apply", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"started"`) {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
		}
		select {
		case got := <-applied:
			if got != [2]string{string(updates.InitiatedByUser), string(updates.InitiatedViaUI)} {
				t.Fatalf("initiated as %v", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("switch was not started")
		}
	})

	t.Run("apply surfaces an immediate refusal as a conflict", func(t *testing.T) {
		h := NewUpdateHandlers(&MockUpdateManager{
			CheckProRuntimeFunc: func(context.Context, string) (*updates.ProRuntimeSwitch, error) { return inPlace, nil },
			ApplyProRuntimeFunc: func(context.Context, string, updates.InitiatedBy, updates.InitiatedVia) error {
				return errors.New("the Pulse Pro runtime is at 6.4.0, older than this install's 6.5.0; switch after the next Pulse Pro release")
			},
		}, nil)
		rec := httptest.NewRecorder()
		h.HandleApplyProRuntimeSwitch(rec, httptest.NewRequest(http.MethodPost, "/api/updates/pro-runtime/apply", nil))
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "older than this install") {
			t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
		}
	})
}
