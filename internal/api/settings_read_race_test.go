package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Settings saves write the shared config under config.Mu while every open page
// keeps polling.
func TestRequestsReadLiveSettingsUnderTheConfigLock(t *testing.T) {
	router, cfg := newChangePasswordRouter(t)
	const session = "settings-race-session"
	GetSessionStore().CreateSession(session, time.Hour, "browser", "127.0.0.1", "admin")
	handler := router.Handler()

	done := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
			}
			config.Mu.Lock()
			cfg.AllowedOrigins = fmt.Sprintf("https://dashboard-%d.example.com", i)
			cfg.PublicURL = fmt.Sprintf("https://pulse-%d.example.com", i)
			config.Mu.Unlock()
		}
	}()
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range 15 {
				entitlementExpectedInstanceHost(cfg)
				for _, path := range []string{"/api/security/status", "/api/license/runtime-capabilities"} {
					req := httptest.NewRequest(http.MethodGet, path, nil)
					req.Header.Set("Origin", "https://dashboard-1.example.com")
					req.AddCookie(&http.Cookie{Name: sessionCookieName(false), Value: session})
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, req)
					if rec.Code != http.StatusOK {
						t.Errorf("%s = %d", path, rec.Code)
					}
				}
			}
		})
	}
	wg.Wait()
	close(done)
	<-writerDone
}
