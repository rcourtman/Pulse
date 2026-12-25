package configapi

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestAutoRegisterSlowDNSDoesNotQueueChecks(t *testing.T) {
	const token = "fixture-registration-check.12345678"
	record := newTokenRecord(t, token, []string{config.ScopeAgentReport}, nil)
	h := newTestConfigHandlers(t, &config.Config{APITokens: []config.APITokenRecord{record}, PVEInstances: []config.PVEInstance{{Name: "node", Host: "https://192.0.2.5:8006"}}})
	started := make(chan struct{})
	var calls atomic.Int32
	h.registrationLookup = func(ctx context.Context, name string) ([]string, error) {
		if name == "alias" {
			return []string{"192.0.2.5"}, nil
		}
		if calls.Add(1) == 1 {
			close(started)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	check := func(ctx context.Context, host string) chan string {
		done := make(chan string, 1)
		req := httptest.NewRequestWithContext(ctx, "POST", "/api/auto-register", strings.NewReader(`{"type":"pve","host":"https://`+host+`:8006","serverName":"node","source":"agent","checkRegistration":true}`))
		req.Header.Set("X-API-Token", token)
		go func() {
			rec := httptest.NewRecorder()
			h.HandleAutoRegister(rec, req)
			done <- rec.Body.String()
		}()
		return done
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	slow := check(ctx, "missing")
	select {
	case <-started:
	case body := <-slow:
		t.Fatalf("no lookup: %s", body)
	case <-time.After(time.Second):
		t.Fatal("no lookup")
	}
	select {
	case body := <-check(t.Context(), "alias"):
		if !strings.Contains(body, `"registered":true`) {
			t.Fatal(body)
		}
	case <-time.After(time.Second):
		t.Fatal("peer queued behind DNS")
	}
	cancel()
	select {
	case body := <-slow:
		if body != "" || calls.Load() != 1 {
			t.Fatalf("cancelled check: %q, calls %d", body, calls.Load())
		}
	case <-time.After(time.Second):
		t.Fatal("DNS ignored cancellation")
	}
}

func TestAutoRegisterCancelledGate(t *testing.T) {
	var g registrationGate
	g.acquire(t.Context())
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan bool, 1)
	go func() { done <- g.acquire(ctx) }()
	cancel()
	select {
	case acquired := <-done:
		if acquired {
			t.Fatal("cancelled waiter entered")
		}
	case <-time.After(time.Second):
		t.Fatal("waiter stuck")
	}
	g.Unlock()
	if g.acquire(ctx) || !g.acquire(t.Context()) {
		t.Fatal("cancelled request acquired or leaked gate")
	}
	g.Unlock()
}

func TestAutoRegisterNegativeDNS(t *testing.T) {
	d := make(registrationDNS)
	var calls atomic.Int32
	lookup := func(context.Context, string) ([]string, error) { calls.Add(1); return nil, errors.New("no such host") }
	hosts := []string{"https://missing:8006", "https://missing:8007", "https://192.0.2.5:8006"}
	d.resolve(t.Context(), hosts, lookup)
	d.resolve(t.Context(), hosts, lookup)
	if calls.Load() != 1 || d.matches(hosts[0], hosts[2]) || !d.covers(hosts) || d.covers([]string{"https://new:8006"}) {
		t.Fatal("negative answers must be request-local misses, distinct from new hosts")
	}
}

func TestRegistrationResolvesPastManyDeadNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := &config.Config{}
		for i := range 65 {
			cfg.PVEInstances = append(cfg.PVEInstances, config.PVEInstance{Host: fmt.Sprintf("https://dead%d:8006", i)})
		}
		cfg.PVEInstances = append(cfg.PVEInstances, config.PVEInstance{Host: "https://live:8006"})
		h := &ConfigHandlers{defaultConfig: cfg}
		h.registrationLookup = func(ctx context.Context, name string) ([]string, error) {
			if name == "live" {
				return []string{"192.0.2.10"}, nil
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		start := time.Now()
		names := h.lockRegistration(t.Context(), &AutoRegisterRequest{Type: "pve"}, []string{"https://192.0.2.10:8006"})
		defer h.autoRegisterMutex.Unlock()
		if elapsed := time.Since(start); elapsed > 8*time.Second {
			t.Errorf("names took %v, too close to the 15s an agent waits", elapsed)
		}
		if !names.matches("https://live:8006", "https://192.0.2.10:8006") {
			t.Error("the configured machine no longer matches after many dead names")
		}
	})
}
