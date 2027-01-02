package alerting

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
)

// watchdogStore is an alert monitor that keeps the watchdog URL and runs a hook
// between a handler reading the saved URL and using it.
type watchdogStore struct {
	MockAlertMonitor
	mu        sync.Mutex
	config    notifications.DeadManConfig
	once      sync.Once
	afterRead func()
}

func (s *watchdogStore) DeadManConfig() notifications.DeadManConfig {
	s.mu.Lock()
	config := s.config
	s.mu.Unlock()
	s.once.Do(s.afterRead)
	return config
}

func (s *watchdogStore) UpdateDeadManConfig(config notifications.DeadManConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config = config
	return nil
}

func TestUnchangedWatchdogSaveKeepsURLSavedMeanwhile(t *testing.T) {
	t.Parallel()
	const newURL = "https://watchdog.example.com/ping/new"
	store := &watchdogStore{config: notifications.DeadManConfig{PingURL: "https://watchdog.example.com/ping/old"}}
	h := NewAlertHandlers(nil, store, nil)
	put := func(pingURL string) int {
		response := httptest.NewRecorder()
		h.UpdateDeadManConfig(response, httptest.NewRequest(http.MethodPut, "/api/alerts/deadman/config",
			strings.NewReader(`{"pingUrl":"`+pingURL+`"}`)))
		return response.Code
	}

	saved := make(chan int, 1)
	store.afterRead = func() {
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			saved <- put(newURL)
		}()
		// The other save may finish here only if nothing orders the two.
		select {
		case <-finished:
		case <-time.After(100 * time.Millisecond):
		}
	}
	if code := put(deadManRedactedPingURL); code != http.StatusOK {
		t.Fatalf("unchanged save status = %d", code)
	}
	if code := <-saved; code != http.StatusOK {
		t.Fatalf("new URL save status = %d", code)
	}
	if got := store.config.PingURL; got != newURL {
		t.Fatalf("saved watchdog URL = %q, want the new one", got)
	}
}
