package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestGuestMetadataHandler_IgnoredMetricsCRUDValidationAndPartialUpdates(t *testing.T) {
	t.Parallel()

	mtp := config.NewMultiTenantPersistence(t.TempDir())
	handler := NewGuestMetadataHandler(mtp)
	guestPath := "/api/guests/metadata/pve1:node1:100"

	// 1. Setting ignoredMetrics normalizes case/whitespace/duplicates and sorts keys.
	req := httptest.NewRequest(http.MethodPut, guestPath, strings.NewReader(`{
		"description": "Cisco C9800-CL",
		"ignoredMetrics": [" Memory ", "CPU", "memory"]
	}`))
	resp := httptest.NewRecorder()
	handler.HandleUpdateMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("PUT normalized ignoredMetrics status = %d, want 200 (body=%s)", resp.Code, resp.Body.String())
	}
	var got config.GuestMetadata
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !reflect.DeepEqual(got.IgnoredMetrics, []string{"cpu", "memory"}) {
		t.Fatalf("PUT response IgnoredMetrics = %#v, want [cpu memory]", got.IgnoredMetrics)
	}

	// 2. Partial update omitting ignoredMetrics preserves existing ignoredMetrics.
	req = httptest.NewRequest(http.MethodPut, guestPath, strings.NewReader(`{"customUrl":"https://wlc.internal"}`))
	resp = httptest.NewRecorder()
	handler.HandleUpdateMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("PUT partial preserve status = %d, want 200 (body=%s)", resp.Code, resp.Body.String())
	}
	got = config.GuestMetadata{}
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode preserve response: %v", err)
	}
	if got.CustomURL != "https://wlc.internal" || got.Description != "Cisco C9800-CL" ||
		!reflect.DeepEqual(got.IgnoredMetrics, []string{"cpu", "memory"}) {
		t.Fatalf("partial update did not preserve fields: %+v", got)
	}

	// 3. RememberIdentity on the store preserves ignoredMetrics and GET round-trips them.
	if err := handler.Store().RememberIdentity("pve1:node1:100", "c9800-cl", "qemu"); err != nil {
		t.Fatalf("RememberIdentity() error = %v", err)
	}
	if !handler.Store().WaitForPendingWrites(2 * time.Second) {
		t.Fatal("timed out waiting for RememberIdentity write")
	}
	req = httptest.NewRequest(http.MethodGet, guestPath, nil)
	resp = httptest.NewRecorder()
	handler.HandleGetMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", resp.Code)
	}
	got = config.GuestMetadata{}
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET response: %v", err)
	}
	if got.LastKnownName != "c9800-cl" || !reflect.DeepEqual(got.IgnoredMetrics, []string{"cpu", "memory"}) {
		t.Fatalf("GET after RememberIdentity = %+v", got)
	}

	// 4. Unknown, blank, control-char, or wrong-type ignoredMetrics return HTTP 400 without mutating stored data.
	invalidPayloads := []string{
		`{"ignoredMetrics":["network"]}`,
		`{"ignoredMetrics":["cpu","iops"]}`,
		`{"ignoredMetrics":[""]}`,
		`{"ignoredMetrics":["memory\n"]}`,
		`{"ignoredMetrics":"memory"}`,
	}
	for _, body := range invalidPayloads {
		req = httptest.NewRequest(http.MethodPut, guestPath, strings.NewReader(body))
		resp = httptest.NewRecorder()
		handler.HandleUpdateMetadata(resp, req)
		if resp.Code != http.StatusBadRequest {
			t.Fatalf("PUT invalid payload %s status = %d, want 400 (body=%s)", body, resp.Code, resp.Body.String())
		}
	}
	stored := handler.Store().Get("pve1:node1:100")
	if stored == nil || !reflect.DeepEqual(stored.IgnoredMetrics, []string{"cpu", "memory"}) {
		t.Fatalf("invalid update mutated stored IgnoredMetrics: %+v", stored)
	}

	// 5. Empty array clears ignoredMetrics and omits the field in JSON.
	req = httptest.NewRequest(http.MethodPut, guestPath, strings.NewReader(`{"ignoredMetrics":[]}`))
	resp = httptest.NewRecorder()
	handler.HandleUpdateMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("PUT clear [] status = %d, want 200 (body=%s)", resp.Code, resp.Body.String())
	}
	if strings.Contains(resp.Body.String(), `"ignoredMetrics"`) {
		t.Fatalf("expected cleared ignoredMetrics to be omitted, got %s", resp.Body.String())
	}
	if stored := handler.Store().Get("pve1:node1:100"); stored == nil || stored.IgnoredMetrics != nil {
		t.Fatalf("expected nil IgnoredMetrics after [], got %+v", stored)
	}

	// 6. Re-set then clear with null.
	req = httptest.NewRequest(http.MethodPut, guestPath, strings.NewReader(`{"ignoredMetrics":["disk"]}`))
	resp = httptest.NewRecorder()
	handler.HandleUpdateMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("PUT disk status = %d, want 200", resp.Code)
	}
	req = httptest.NewRequest(http.MethodPut, guestPath, strings.NewReader(`{"ignoredMetrics":null}`))
	resp = httptest.NewRecorder()
	handler.HandleUpdateMetadata(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("PUT clear null status = %d, want 200 (body=%s)", resp.Code, resp.Body.String())
	}
	if stored := handler.Store().Get("pve1:node1:100"); stored == nil || stored.IgnoredMetrics != nil {
		t.Fatalf("expected nil IgnoredMetrics after null, got %+v", stored)
	}
}
