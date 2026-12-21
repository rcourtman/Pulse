package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	authpkg "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

type cacheTestSupplementalProvider struct {
	records []unified.IngestRecord
}

func (p cacheTestSupplementalProvider) GetCurrentRecords() []unified.IngestRecord {
	return append([]unified.IngestRecord(nil), p.records...)
}

func (p cacheTestSupplementalProvider) SupplementalRecords(*monitoring.Monitor, string) []unified.IngestRecord {
	return p.GetCurrentRecords()
}

func TestStateCache_ZeroValueRouterHitInvalidationAndGzip(t *testing.T) {
	now := time.Now().UTC()
	hashedPassword, err := authpkg.HashPassword("password")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	dataPath := t.TempDir()
	InitSessionStore(dataPath)
	InitCSRFStore(dataPath)
	cfg := &config.Config{DataPath: dataPath, AuthUser: "admin", AuthPass: hashedPassword}
	monitor, err := monitoring.New(cfg)
	if err != nil {
		t.Fatalf("new monitor: %v", err)
	}
	t.Cleanup(func() { monitor.Stop() })

	adapter := unified.NewMonitorAdapter(nil)
	monitor.SetResourceStore(adapter)
	monitor.SetSupplementalRecordsProvider(unified.SourceProxmox, cacheTestSupplementalProvider{records: []unified.IngestRecord{
		{
			SourceID: "pve-node-1",
			Resource: unified.Resource{
				Type: unified.ResourceTypeAgent, Name: "node-1", Status: unified.StatusOnline, LastSeen: now,
				Proxmox: &unified.ProxmoxData{SourceID: "pve-node-1", NodeName: "node-1", ClusterName: "cluster", Instance: "pve"},
			},
		},
	}})

	// Seed initial cold store so monitor is warm and cacheable.
	router := &Router{config: cfg, monitor: monitor}
	doStateReq := func(acceptEncoding string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
		req.SetBasicAuth("admin", "password")
		if acceptEncoding != "" {
			req.Header.Set("Accept-Encoding", acceptEncoding)
		}
		router.handleState(rec, req)
		return rec
	}

	// First request runs cold start; second populates warm cache if cold returned "".
	recWarmup := doStateReq("")
	if recWarmup.Code != http.StatusOK {
		t.Fatalf("warmup status = %d", recWarmup.Code)
	}

	// Ensure state timestamp is non-zero by triggering alert sync (or metadata write).
	if err := monitor.GuestMetadataStore().Set("pve:node-1:100", &config.GuestMetadata{
		ID:        "pve:node-1:100",
		CustomURL: "https://guest-v1.example.com",
	}); err != nil {
		t.Fatalf("seed guest metadata: %v", err)
	}
	// Also trigger a metric/alert sync or state update via alert manager so state.LastUpdate or cache key is warm.
	if am := monitor.GetAlertManager(); am != nil {
		// Force state.UpdateActiveAlerts by calling SyncAlertState after triggering nothing -> stateRevision bumps cleanly,
		// while ensuring non-zero LastUpdate in non-mock monitor via empty store rebuild check below.
		monitor.SyncAlertState()
	}

	rec1 := doStateReq("identity")
	if rec1.Code != http.StatusOK {
		t.Fatalf("identity request status = %d", rec1.Code)
	}
	if gotEnc := rec1.Header().Get("Content-Encoding"); gotEnc != "" {
		t.Fatalf("identity response unexpectedly encoded: %q", gotEnc)
	}
	if gotVary := rec1.Header().Get("Vary"); gotVary != "Accept-Encoding" {
		t.Fatalf("Vary = %q, want Accept-Encoding", gotVary)
	}
	var sf1 models.StateFrontend
	if err := json.Unmarshal(rec1.Body.Bytes(), &sf1); err != nil {
		t.Fatalf("unmarshal identity JSON: %v", err)
	}
	if len(rec1.Body.Bytes()) < stateGzipMinBytes {
		t.Fatalf("expected frontend state JSON >= %d bytes, got %d", stateGzipMinBytes, len(rec1.Body.Bytes()))
	}

	rec2 := doStateReq("gzip, deflate, br")
	if rec2.Code != http.StatusOK {
		t.Fatalf("gzip request status = %d", rec2.Code)
	}
	if gotEnc := rec2.Header().Get("Content-Encoding"); gotEnc != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", gotEnc)
	}
	gzr, err := gzip.NewReader(bytes.NewReader(rec2.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	decompressed, err := io.ReadAll(gzr)
	_ = gzr.Close()
	if err != nil {
		t.Fatalf("gzip read: %v", err)
	}
	var sf2 models.StateFrontend
	if err := json.Unmarshal(decompressed, &sf2); err != nil {
		t.Fatalf("unmarshal gunzipped JSON: %v", err)
	}
	if len(sf2.Resources) != len(sf1.Resources) {
		t.Fatalf("resource count mismatch after gzip roundtrip: %d vs %d", len(sf2.Resources), len(sf1.Resources))
	}

	// Test cache hit stability and invalidation on alert state mutation.
	keyBefore := fmt.Sprintf("key-%d", now.UnixNano())
	sentinelPayload := &cachedStatePayload{
		key:     keyBefore,
		rawJSON: bytes.Repeat([]byte("A"), 600),
	}
	router.setCachedStatePayload("org-hit", sentinelPayload)
	if got := router.getCachedStatePayload("org-hit", keyBefore); got != sentinelPayload {
		t.Fatalf("expected cache hit for matching key")
	}
	if got := router.getCachedStatePayload("org-hit", keyBefore+"-next"); got != nil {
		t.Fatalf("expected cache miss on version bump")
	}

	// Verify cache cap prevents unbounded per-tenant growth.
	for i := 0; i < maxCachedStateTenants+10; i++ {
		org := fmt.Sprintf("tenant-%d", i)
		router.setCachedStatePayload(org, &cachedStatePayload{key: "k", rawJSON: []byte(`{}`)})
	}
	router.stateCacheMu.RLock()
	count := len(router.stateCache)
	router.stateCacheMu.RUnlock()
	if count > maxCachedStateTenants {
		t.Fatalf("stateCache size = %d, exceeds max %d", count, maxCachedStateTenants)
	}

	// Verify monitor FrontendStateCacheKey changes on alert and metadata mutations when state has LastUpdate.
	if am := monitor.GetAlertManager(); am != nil {
		keyA := monitor.FrontendStateCacheKey()
		_ = am.ClearAlertHistory()
		if err := monitor.GuestMetadataStore().Set("pve:node-1:101", &config.GuestMetadata{ID: "pve:node-1:101", CustomURL: "https://changed.example.com"}); err != nil {
			t.Fatalf("set guest metadata: %v", err)
		}
		keyB := monitor.FrontendStateCacheKey()
		if keyA != "" && keyA == keyB {
			t.Fatalf("expected FrontendStateCacheKey to change after metadata mutation: %q", keyA)
		}
	}
	_ = alerts.Alert{}
}

func TestWriteStatePayload_RespectsMinBytesThreshold(t *testing.T) {
	router := &Router{}
	small := &cachedStatePayload{key: "small", rawJSON: []byte(`{"ok":true}`)}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	router.writeStatePayload(rec, req, small)
	if got := rec.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("expected small payload below threshold to skip gzip, got %q", got)
	}
	if rec.Body.String() != `{"ok":true}` {
		t.Fatalf("unexpected body %q", rec.Body.String())
	}
}
