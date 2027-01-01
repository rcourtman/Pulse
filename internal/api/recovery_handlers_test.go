package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/recovery"
	recoverymanager "github.com/rcourtman/pulse-go-rewrite/internal/recovery/manager"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	_ "modernc.org/sqlite"
)

func TestParseRecoveryPlatformQuery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		qs   url.Values
		want recovery.Provider
	}{
		{
			name: "prefers canonical platform query",
			qs: url.Values{
				"platform": []string{" truenas "},
				"provider": []string{"proxmox-pve"},
			},
			want: recovery.Provider("truenas"),
		},
		{
			name: "falls back to legacy provider query",
			qs: url.Values{
				"provider": []string{" proxmox-pbs "},
			},
			want: recovery.Provider("proxmox-pbs"),
		},
		{
			name: "returns empty when neither is present",
			qs:   url.Values{},
			want: recovery.Provider(""),
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := parseRecoveryPlatformQuery(tc.qs); got != tc.want {
				t.Fatalf("parseRecoveryPlatformQuery() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseRecoveryItemResourceIDQuery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		qs   url.Values
		want string
	}{
		{
			name: "prefers canonical item resource query",
			qs: url.Values{
				"itemResourceId":    []string{" vm-123 "},
				"subjectResourceId": []string{"legacy-vm"},
			},
			want: "vm-123",
		},
		{
			name: "falls back to legacy subject resource query",
			qs: url.Values{
				"subjectResourceId": []string{" vm-404 "},
			},
			want: "vm-404",
		},
		{
			name: "returns empty when neither is present",
			qs:   url.Values{},
			want: "",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := parseRecoveryItemResourceIDQuery(tc.qs); got != tc.want {
				t.Fatalf("parseRecoveryItemResourceIDQuery() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHandleListPointsAcceptsCanonicalPlatformQuery(t *testing.T) {
	setMockModeForTest(t, true)

	req := httptest.NewRequest(http.MethodGet, "/api/recovery/points?platform=truenas&limit=500", nil)
	rec := httptest.NewRecorder()

	NewRecoveryHandlers(nil).HandleListPoints(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("HandleListPoints() status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct {
		Data []struct {
			Platform string `json:"platform"`
			Provider string `json:"provider"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if len(resp.Data) == 0 {
		t.Fatal("expected recovery points for platform=truenas, got none")
	}
	for _, point := range resp.Data {
		if point.Platform != "truenas" {
			t.Fatalf("expected only truenas recovery points, got platform %q", point.Platform)
		}
		if point.Provider != "truenas" {
			t.Fatalf("expected compatibility provider field to remain aligned, got %q", point.Provider)
		}
	}
}

func TestBuildRecoveryPointPayloadExposesCanonicalItemResourceIDField(t *testing.T) {
	payload := buildRecoveryPointPayload(recovery.RecoveryPoint{
		ID:                "point-1",
		Provider:          recovery.Provider("truenas"),
		Kind:              recovery.Kind("snapshot"),
		Mode:              recovery.Mode("snapshot"),
		Outcome:           recovery.Outcome("success"),
		SubjectResourceID: "vm-123",
	})

	if payload.ItemResourceID != "vm-123" {
		t.Fatalf("payload.ItemResourceID = %q, want %q", payload.ItemResourceID, "vm-123")
	}
	if payload.SubjectResourceID != "vm-123" {
		t.Fatalf("payload.SubjectResourceID = %q, want %q", payload.SubjectResourceID, "vm-123")
	}
}

func TestBuildRecoveryPointPayloadExposesCanonicalItemRefField(t *testing.T) {
	payload := buildRecoveryPointPayload(recovery.RecoveryPoint{
		ID:       "point-1",
		Provider: recovery.Provider("truenas"),
		Kind:     recovery.Kind("snapshot"),
		Mode:     recovery.Mode("snapshot"),
		Outcome:  recovery.Outcome("success"),
		SubjectRef: &recovery.ExternalRef{
			Type: "truenas-dataset",
			Name: "tank/apps",
		},
	})

	if payload.ItemRef == nil || payload.ItemRef.Name != "tank/apps" {
		t.Fatalf("payload.ItemRef = %#v, want canonical item ref", payload.ItemRef)
	}
	if payload.SubjectRef == nil || payload.SubjectRef.Name != "tank/apps" {
		t.Fatalf("payload.SubjectRef = %#v, want compatibility subject ref", payload.SubjectRef)
	}
}

func TestHandleListRollupsExposeCanonicalPlatformsPayload(t *testing.T) {
	setMockModeForTest(t, true)

	req := httptest.NewRequest(http.MethodGet, "/api/recovery/rollups?platform=truenas&limit=500", nil)
	rec := httptest.NewRecorder()

	NewRecoveryHandlers(nil).HandleListRollups(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("HandleListRollups() status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct {
		Data []struct {
			Platforms []string `json:"platforms"`
			Providers []string `json:"providers"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if len(resp.Data) == 0 {
		t.Fatal("expected recovery rollups for platform=truenas, got none")
	}
	for _, rollup := range resp.Data {
		if len(rollup.Platforms) == 0 || rollup.Platforms[0] != "truenas" {
			t.Fatalf("expected canonical platforms payload to include truenas, got %#v", rollup.Platforms)
		}
		if len(rollup.Providers) == 0 || rollup.Providers[0] != "truenas" {
			t.Fatalf("expected compatibility providers payload to remain aligned, got %#v", rollup.Providers)
		}
	}
}

func TestNormalizeRecoveryLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		limit int
		want  int
	}{
		{name: "clamps above max to 500", limit: 1000, want: 500},
		{name: "zero falls back to default 100", limit: 0, want: 100},
		{name: "negative falls back to default 100", limit: -5, want: 100},
		{name: "in-range value passes through", limit: 250, want: 250},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := normalizeRecoveryLimit(tc.limit); got != tc.want {
				t.Fatalf("normalizeRecoveryLimit(%d) = %d, want %d", tc.limit, got, tc.want)
			}
		})
	}

	// The misreport this pins: 1200 rollups at requested limit=1000 are served
	// as 3 pages of 500, so meta must say 3, not ceil(1200/1000)=2.
	limit := normalizeRecoveryLimit(1000)
	if got := (1200 + limit - 1) / limit; got != 3 {
		t.Fatalf("totalPages for total=1200 at requested limit=1000 = %d, want 3", got)
	}

	// The handler bounds must be the shared recovery-model constants, not
	// re-hardcoded numbers that can drift from the store-side clamps.
	if recoveryDefaultPageLimit != recovery.DefaultListPageLimit {
		t.Fatalf(
			"recoveryDefaultPageLimit = %d, want shared recovery.DefaultListPageLimit %d",
			recoveryDefaultPageLimit, recovery.DefaultListPageLimit,
		)
	}
	if recoveryMaxPageLimit != recovery.MaxListPageLimit {
		t.Fatalf(
			"recoveryMaxPageLimit = %d, want shared recovery.MaxListPageLimit %d",
			recoveryMaxPageLimit, recovery.MaxListPageLimit,
		)
	}
}

func assertRecoveryMetaUsesNormalizedLimit(t *testing.T, body []byte, wantLimit int) {
	t.Helper()

	var resp struct {
		Meta struct {
			Page       int `json:"page"`
			Limit      int `json:"limit"`
			Total      int `json:"total"`
			TotalPages int `json:"totalPages"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if resp.Meta.Limit != wantLimit {
		t.Fatalf("meta.limit = %d, want normalized %d", resp.Meta.Limit, wantLimit)
	}
	if resp.Meta.Page != 1 {
		t.Fatalf("meta.page = %d, want 1", resp.Meta.Page)
	}
	wantPages := (resp.Meta.Total + wantLimit - 1) / wantLimit
	if resp.Meta.TotalPages != wantPages {
		t.Fatalf(
			"meta.totalPages = %d, want %d (total %d at effective limit %d)",
			resp.Meta.TotalPages, wantPages, resp.Meta.Total, wantLimit,
		)
	}
}

func TestHandleListRollupsMetaReportsNormalizedPagination(t *testing.T) {
	setMockModeForTest(t, true)

	tests := []struct {
		name      string
		rawLimit  string
		wantLimit int
	}{
		{name: "limit above max reports the 500 cap", rawLimit: "1000", wantLimit: 500},
		{name: "limit zero reports the default 100", rawLimit: "0", wantLimit: 100},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/recovery/rollups?limit="+tc.rawLimit, nil)
			rec := httptest.NewRecorder()

			NewRecoveryHandlers(nil).HandleListRollups(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("HandleListRollups() status = %d, want %d", rec.Code, http.StatusOK)
			}
			assertRecoveryMetaUsesNormalizedLimit(t, rec.Body.Bytes(), tc.wantLimit)
		})
	}
}

func TestHandleListPointsMetaReportsNormalizedPagination(t *testing.T) {
	setMockModeForTest(t, true)

	tests := []struct {
		name      string
		rawLimit  string
		wantLimit int
	}{
		{name: "limit above max reports the 500 cap", rawLimit: "1000", wantLimit: 500},
		{name: "limit zero reports the default 100", rawLimit: "0", wantLimit: 100},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/recovery/points?limit="+tc.rawLimit, nil)
			rec := httptest.NewRecorder()

			NewRecoveryHandlers(nil).HandleListPoints(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("HandleListPoints() status = %d, want %d", rec.Code, http.StatusOK)
			}
			assertRecoveryMetaUsesNormalizedLimit(t, rec.Body.Bytes(), tc.wantLimit)
		})
	}
}

func TestBuildRecoveryRollupPayloadExposesCanonicalItemResourceIDField(t *testing.T) {
	verifiedAt := time.Date(2026, 7, 19, 6, 0, 0, 0, time.UTC)
	payload := buildRecoveryRollupPayload(recovery.ProtectionRollup{
		RollupID:          "res:vm-123",
		SubjectResourceID: "vm-123",
		LastOutcome:       recovery.Outcome("success"),
		VerifyIntent:      recovery.VerifyIntentVerified,
		LastVerifiedAt:    &verifiedAt,
	})

	if payload.ItemResourceID != "vm-123" {
		t.Fatalf("payload.ItemResourceID = %q, want %q", payload.ItemResourceID, "vm-123")
	}
	if payload.SubjectResourceID != "vm-123" {
		t.Fatalf("payload.SubjectResourceID = %q, want %q", payload.SubjectResourceID, "vm-123")
	}
	if payload.VerifyIntent != recovery.VerifyIntentVerified {
		t.Fatalf("payload.VerifyIntent = %q, want verified", payload.VerifyIntent)
	}
	if payload.LastVerifiedAt == nil || !payload.LastVerifiedAt.Equal(verifiedAt) {
		t.Fatalf("payload.LastVerifiedAt = %v, want %v", payload.LastVerifiedAt, verifiedAt)
	}
}

func TestHandleListProtectionPosturesReturnsBoundedCanonicalBatch(t *testing.T) {
	t.Parallel()

	mtp := config.NewMultiTenantPersistence(t.TempDir())
	manager := recoverymanager.New(mtp)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	completedAt := now.Add(-time.Hour)
	verified := true
	point := recovery.RecoveryPoint{
		ID:                "pbs-backup:vm-123",
		Provider:          recovery.ProviderProxmoxPBS,
		Kind:              recovery.KindBackup,
		Mode:              recovery.ModeRemote,
		Outcome:           recovery.OutcomeSuccess,
		CompletedAt:       &completedAt,
		Verified:          &verified,
		SubjectResourceID: "vm-123",
		ProviderScope:     "pbs-main",
	}
	evidence, err := recovery.NewRecoveryPointEvidence(
		point,
		"pbs-backup-inventory",
		now,
	)
	if err != nil {
		t.Fatalf("NewRecoveryPointEvidence() error = %v", err)
	}
	point.Evidence = evidence
	observation, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPBS,
		"pbs-backup-enumeration",
		"pbs-main",
		recovery.OutcomeSuccess,
		recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient,
		true,
		now,
		now,
		nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation() error = %v", err)
	}
	if err := store.UpsertProtectionProviderObservations(
		context.Background(),
		[]recovery.ProtectionProviderObservation{observation},
	); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations() error = %v", err)
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	handler := NewRecoveryHandlers(manager)
	request := httptest.NewRequest(
		http.MethodGet,
		"/api/recovery/postures?resourceId=vm-123&resourceId=vm-missing",
		nil,
	)
	response := httptest.NewRecorder()
	handler.HandleListProtectionPostures(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf(
			"HandleListProtectionPostures() status = %d, want 200 body=%s",
			response.Code,
			response.Body.String(),
		)
	}
	var payload struct {
		Data   []recovery.ProtectionPosture `json:"data"`
		Policy struct {
			FreshnessWindowSeconds    int64 `json:"freshnessWindowSeconds"`
			VerificationWindowSeconds int64 `json:"verificationWindowSeconds"`
		} `json:"policy"`
		Meta struct {
			Total int `json:"total"`
			Limit int `json:"limit"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if payload.Meta.Total != 2 || len(payload.Data) != 2 {
		t.Fatalf("postures total=%d len=%d, want 2/2", payload.Meta.Total, len(payload.Data))
	}
	byID := make(map[string]recovery.ProtectionPosture)
	for _, posture := range payload.Data {
		byID[posture.SubjectResourceID] = posture
	}
	if byID["vm-123"].State != recovery.ProtectionStateProtected {
		t.Fatalf("vm-123 posture = %#v, want protected", byID["vm-123"])
	}
	if byID["vm-missing"].State != recovery.ProtectionStateUnknown {
		t.Fatalf("vm-missing posture = %#v, want unknown", byID["vm-missing"])
	}
	if payload.Policy.FreshnessWindowSeconds <= 0 ||
		payload.Policy.VerificationWindowSeconds <= 0 {
		t.Fatalf("policy = %#v, want positive server evaluation windows", payload.Policy)
	}
}

func TestHandleListProtectionPosturesRejectsUnboundedBatch(t *testing.T) {
	t.Parallel()

	values := url.Values{}
	for i := 0; i <= maxProtectionPostureResourceIDs; i++ {
		values.Add("resourceId", "resource-"+strconv.Itoa(i))
	}
	request := httptest.NewRequest(
		http.MethodGet,
		"/api/recovery/postures?"+values.Encode(),
		nil,
	)
	response := httptest.NewRecorder()
	NewRecoveryHandlers(nil).HandleListProtectionPostures(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 body=%s", response.Code, response.Body.String())
	}
}

func TestBuildRecoveryRollupPayloadExposesCanonicalItemRefField(t *testing.T) {
	payload := buildRecoveryRollupPayload(recovery.ProtectionRollup{
		RollupID: "ext:tank-apps",
		SubjectRef: &recovery.ExternalRef{
			Type: "truenas-dataset",
			Name: "tank/apps",
		},
		LastOutcome: recovery.Outcome("success"),
	})

	if payload.ItemRef == nil || payload.ItemRef.Name != "tank/apps" {
		t.Fatalf("payload.ItemRef = %#v, want canonical item ref", payload.ItemRef)
	}
	if payload.SubjectRef == nil || payload.SubjectRef.Name != "tank/apps" {
		t.Fatalf("payload.SubjectRef = %#v, want compatibility subject ref", payload.SubjectRef)
	}
}

func TestHandleListPointsToleratesMalformedPersistedMetadata(t *testing.T) {
	t.Parallel()

	handler, dbPath := newRecoveryHandlerWithPersistedPoint(t, recovery.RecoveryPoint{
		ID:          "point-bad-json",
		Provider:    recovery.ProviderKubernetes,
		Kind:        recovery.KindSnapshot,
		Mode:        recovery.ModeSnapshot,
		Outcome:     recovery.OutcomeSuccess,
		StartedAt:   timePtr(time.Date(2026, 2, 20, 12, 0, 0, 0, time.UTC)),
		CompletedAt: timePtr(time.Date(2026, 2, 20, 12, 0, 0, 0, time.UTC)),
		SubjectRef: &recovery.ExternalRef{
			Type:      "k8s-pvc",
			Namespace: "default",
			Name:      "data",
		},
		RepositoryRef: &recovery.ExternalRef{
			Type: "velero-backup-storage-location",
			Name: "repo-a",
		},
		Details: map[string]any{"foo": "bar"},
	})

	corruptRecoveryRowJSON(t, dbPath, "point-bad-json", true, true, true)

	req := httptest.NewRequest(http.MethodGet, "/api/recovery/points?limit=500", nil)
	rec := httptest.NewRecorder()

	handler.HandleListPoints(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("HandleListPoints() status = %d, want %d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Data []struct {
			ID            string         `json:"id"`
			ItemRef       map[string]any `json:"itemRef"`
			SubjectRef    map[string]any `json:"subjectRef"`
			RepositoryRef map[string]any `json:"repositoryRef"`
			Details       map[string]any `json:"details"`
			Display       struct {
				SubjectLabel string `json:"subjectLabel"`
				ItemType     string `json:"itemType"`
			} `json:"display"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if len(resp.Data) != 1 {
		t.Fatalf("expected exactly 1 point, got %d", len(resp.Data))
	}
	point := resp.Data[0]
	if point.ID != "point-bad-json" {
		t.Fatalf("point.ID = %q, want point-bad-json", point.ID)
	}
	if point.ItemRef != nil || point.SubjectRef != nil || point.RepositoryRef != nil || point.Details != nil {
		t.Fatalf("expected malformed metadata fields to be omitted, got itemRef=%#v subjectRef=%#v repositoryRef=%#v details=%#v", point.ItemRef, point.SubjectRef, point.RepositoryRef, point.Details)
	}
	if point.Display.SubjectLabel != "default/data" {
		t.Fatalf("display.subjectLabel = %q, want %q", point.Display.SubjectLabel, "default/data")
	}
	if point.Display.ItemType != "pvc" {
		t.Fatalf("display.itemType = %q, want %q", point.Display.ItemType, "pvc")
	}
}

func TestHandleListRollupsToleratesMalformedPersistedMetadata(t *testing.T) {
	t.Parallel()

	handler, dbPath := newRecoveryHandlerWithPersistedPoint(t, recovery.RecoveryPoint{
		ID:          "rollup-bad-json",
		Provider:    recovery.ProviderTrueNAS,
		Kind:        recovery.KindSnapshot,
		Mode:        recovery.ModeSnapshot,
		Outcome:     recovery.OutcomeSuccess,
		StartedAt:   timePtr(time.Date(2026, 2, 21, 12, 0, 0, 0, time.UTC)),
		CompletedAt: timePtr(time.Date(2026, 2, 21, 12, 0, 0, 0, time.UTC)),
		SubjectRef: &recovery.ExternalRef{
			Type: "truenas-dataset",
			Name: "tank/apps",
			ID:   "tank/apps",
		},
	})

	corruptRecoveryRowJSON(t, dbPath, "rollup-bad-json", true, false, false)

	req := httptest.NewRequest(http.MethodGet, "/api/recovery/rollups?limit=500", nil)
	rec := httptest.NewRecorder()

	handler.HandleListRollups(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("HandleListRollups() status = %d, want %d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Data []struct {
			RollupID    string         `json:"rollupId"`
			ItemRef     map[string]any `json:"itemRef"`
			SubjectRef  map[string]any `json:"subjectRef"`
			LastOutcome string         `json:"lastOutcome"`
			Display     struct {
				SubjectLabel string `json:"subjectLabel"`
				ItemType     string `json:"itemType"`
			} `json:"display"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if len(resp.Data) != 1 {
		t.Fatalf("expected exactly 1 rollup, got %d", len(resp.Data))
	}
	rollup := resp.Data[0]
	if rollup.ItemRef != nil || rollup.SubjectRef != nil {
		t.Fatalf("expected malformed item refs to be omitted, got itemRef=%#v subjectRef=%#v", rollup.ItemRef, rollup.SubjectRef)
	}
	if rollup.Display.SubjectLabel != "tank/apps" {
		t.Fatalf("display.subjectLabel = %q, want %q", rollup.Display.SubjectLabel, "tank/apps")
	}
	if rollup.Display.ItemType != "dataset" {
		t.Fatalf("display.itemType = %q, want %q", rollup.Display.ItemType, "dataset")
	}
	if rollup.LastOutcome != "success" {
		t.Fatalf("lastOutcome = %q, want %q", rollup.LastOutcome, "success")
	}
}

func newRecoveryHandlerWithPersistedPoint(t *testing.T, point recovery.RecoveryPoint) (*RecoveryHandlers, string) {
	t.Helper()

	baseDir := t.TempDir()
	mtp := config.NewMultiTenantPersistence(baseDir)
	manager := recoverymanager.New(mtp)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg(default): %v", err)
	}
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints(): %v", err)
	}

	persistence, err := mtp.GetPersistence("default")
	if err != nil {
		t.Fatalf("GetPersistence(default): %v", err)
	}

	return NewRecoveryHandlers(manager), filepath.Join(persistence.DataDir(), "recovery", "recovery.db")
}

func corruptRecoveryRowJSON(t *testing.T, dbPath string, rowID string, corruptSubject bool, corruptRepository bool, corruptDetails bool) {
	t.Helper()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open(%q): %v", dbPath, err)
	}
	t.Cleanup(func() { _ = db.Close() })

	assignments := make([]string, 0, 3)
	if corruptSubject {
		assignments = append(assignments, "subject_ref_json = '{'")
	}
	if corruptRepository {
		assignments = append(assignments, "repository_ref_json = '{'")
	}
	if corruptDetails {
		assignments = append(assignments, "details_json = '{'")
	}
	if len(assignments) == 0 {
		t.Fatal("corruptRecoveryRowJSON called without any fields to corrupt")
	}

	query := "UPDATE recovery_points SET " + joinCSV(assignments) + " WHERE id = ?"
	if _, err := db.ExecContext(context.Background(), query, rowID); err != nil {
		t.Fatalf("corrupt recovery row json: %v", err)
	}
}

func joinCSV(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	default:
		out := parts[0]
		for _, part := range parts[1:] {
			out += ", " + part
		}
		return out
	}
}

func timePtr(t time.Time) *time.Time {
	return &t
}

// Exercise the shared classifier through real persisted writes, tenant-scoped
// rollup reads and the public wire projection. Future source dates are evidence,
// not verified protection; ordinary date correction must recover in place.
func TestHandleListRollupsFutureClockEvidenceAndCorrection(t *testing.T) {
	setMockModeForTest(t, false)
	now := time.Now().UTC().Truncate(time.Millisecond)
	recent, future := now.Add(-time.Hour), now.Add(24*time.Hour)
	for _, provider := range []recovery.Provider{recovery.ProviderProxmoxPVE, recovery.ProviderProxmoxPBS} {
		for _, verified := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/verified=%t", provider, verified), func(t *testing.T) {
				manager := recoverymanager.New(config.NewMultiTenantPersistence(t.TempDir()))
				store, err := manager.StoreForOrg("default")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = store.Close() })
				other, err := manager.StoreForOrg("clock-other")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = other.Close() })
				point := recovery.RecoveryPoint{ID: "clock-point", Provider: provider, ProviderScope: "clock-source", Kind: recovery.KindBackup, Mode: recovery.ModeRemote,
					Outcome: recovery.OutcomeSuccess, CompletedAt: &future, Verified: &verified, SubjectResourceID: "clock-guest"}
				otherPoint := point
				otherPoint.CompletedAt = &recent
				if err := other.UpsertPoints(context.Background(), []recovery.RecoveryPoint{otherPoint}); err != nil {
					t.Fatal(err)
				}
				handler := NewRecoveryHandlers(manager)
				read := func(org string) recoveryRollupPayload {
					t.Helper()
					request := httptest.NewRequest(http.MethodGet, "/api/recovery/rollups?limit=500", nil)
					request = request.WithContext(context.WithValue(request.Context(), OrgIDContextKey, org))
					response := httptest.NewRecorder()
					handler.HandleListRollups(response, request)
					if response.Code != http.StatusOK {
						t.Fatalf("status=%d, body=%s", response.Code, response.Body.String())
					}
					var payload struct {
						Data []recoveryRollupPayload `json:"data"`
						Meta struct {
							Total int `json:"total"`
						} `json:"meta"`
					}
					if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
						t.Fatal(err)
					}
					if len(payload.Data) != 1 || payload.Meta.Total != 1 {
						t.Fatalf("response=%s", response.Body.String())
					}
					return payload.Data[0]
				}
				check := func(got recoveryRollupPayload, intent recovery.VerifyIntent, at time.Time) {
					t.Helper()
					if got.VerifyIntent != intent {
						t.Errorf("intent=%q, want %q", got.VerifyIntent, intent)
					}
					if got.RollupID != "res:clock-guest" || got.ItemResourceID != "clock-guest" || got.SubjectResourceID != got.ItemResourceID || len(got.Providers) != 1 || got.Providers[0] != provider || len(got.Platforms) != 1 || got.Platforms[0] != provider {
						t.Errorf("canonical/compatibility scope changed: %+v", got)
					}
					if got.LastSuccessAt == nil || !got.LastSuccessAt.Equal(at) || got.LastAttemptAt == nil || !got.LastAttemptAt.Equal(at) || got.LastOutcome != recovery.OutcomeSuccess {
						t.Errorf("source evidence changed: %+v", got)
					}
					if verified {
						if got.LastVerifiedAt == nil || !got.LastVerifiedAt.Equal(at) {
							t.Errorf("verification date changed: %+v", got)
						}
					} else if got.LastVerifiedAt != nil {
						t.Error("unobserved verification gained a timestamp")
					}
				}
				if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
					t.Fatal(err)
				}
				before, err := json.Marshal(point)
				if err != nil {
					t.Fatal(err)
				}
				check(read("default"), recovery.VerifyIntentUnknown, future)
				check(read("default"), recovery.VerifyIntentUnknown, future)
				wantCorrected := recovery.VerifyIntentStale
				if verified {
					wantCorrected = recovery.VerifyIntentVerified
				}
				check(read("clock-other"), wantCorrected, recent)
				stored, total, err := store.ListPoints(context.Background(), recovery.ListPointsOptions{Page: 1, Limit: 50})
				if err != nil || total != 1 || len(stored) != 1 {
					t.Fatalf("point read: %d/%d/%v", total, len(stored), err)
				}
				// Persistence adds a derived display projection, but the measured completion,
				// verification, source identity and scope must survive these read-only calls.
				if stored[0].CompletedAt == nil || !stored[0].CompletedAt.Equal(future) || stored[0].Verified == nil || *stored[0].Verified != verified || stored[0].ID != point.ID || stored[0].ProviderScope != point.ProviderScope {
					t.Fatalf("stored evidence changed: %+v", stored[0])
				}
				after, err := json.Marshal(point)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatal("read changed the source input")
				}
				point.CompletedAt = &recent
				if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
					t.Fatal(err)
				}
				check(read("default"), wantCorrected, recent)
				check(read("clock-other"), wantCorrected, recent)
			})
		}
	}
}

// The recovery manager caches an open SQLite handle per org ID. Deleting an
// org must evict it: the next org created with that ID would otherwise read
// the deleted org's recovery points from the unlinked database.
func TestCleanupTenantReleasesDeletedOrgRecoveryStore(t *testing.T) {
	ctx := context.Background()
	mtp := config.NewMultiTenantPersistence(t.TempDir())
	manager := recoverymanager.New(mtp)
	router := &Router{recoveryHandlers: NewRecoveryHandlers(manager)}
	t.Cleanup(func() { _ = manager.CloseStoreForOrg("acme") })

	createOrg := func() {
		t.Helper()
		if err := mtp.SaveOrganization(&models.Organization{ID: "acme", DisplayName: "Acme"}); err != nil {
			t.Fatalf("SaveOrganization: %v", err)
		}
	}

	createOrg()
	store, err := manager.StoreForOrg("acme")
	if err != nil {
		t.Fatalf("StoreForOrg: %v", err)
	}
	completedAt := time.Now().UTC()
	if err := store.UpsertPoints(ctx, []recovery.RecoveryPoint{{
		ID:          "deleted-org-point",
		Provider:    recovery.ProviderKubernetes,
		Kind:        recovery.KindBackup,
		Mode:        recovery.ModeRemote,
		Outcome:     recovery.OutcomeSuccess,
		CompletedAt: &completedAt,
	}}); err != nil {
		t.Fatalf("UpsertPoints: %v", err)
	}

	if err := mtp.DeleteOrganization("acme"); err != nil {
		t.Fatalf("DeleteOrganization: %v", err)
	}
	if err := router.CleanupTenant(ctx, "acme"); err != nil {
		t.Fatalf("CleanupTenant: %v", err)
	}

	createOrg()
	points, total, err := manager.ListPointsForOrg(ctx, "acme", recovery.ListPointsOptions{})
	if err != nil {
		t.Fatalf("ListPointsForOrg: %v", err)
	}
	if total != 0 || len(points) != 0 {
		t.Fatalf("recreated org reads %d recovery point(s) of the deleted org", total)
	}

	var nilHandlers *RecoveryHandlers
	if err := nilHandlers.CloseTenantStore("acme"); err != nil {
		t.Fatalf("nil handler CloseTenantStore: %v", err)
	}
}

func TestHandleListProtectionPosturesRespectsCoverageExclusions(t *testing.T) {
	t.Parallel()

	persistence := config.NewMultiTenantPersistence(t.TempDir())
	manager := recoverymanager.New(persistence)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg() error = %v", err)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	recent := now.Add(-2 * time.Hour)
	verified := true
	obs, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPBS, "pbs-backup-enumeration", "pbs-1",
		recovery.OutcomeSuccess, recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient, true, now, now, nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation() error = %v", err)
	}
	if err := store.UpsertProtectionProviderObservations(context.Background(), []recovery.ProtectionProviderObservation{obs}); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations() error = %v", err)
	}
	backedExcluded := "vm-backed-excluded"
	point := recovery.RecoveryPoint{
		ID: "pbs:backed-excluded", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup,
		Mode: recovery.ModeRemote, Outcome: recovery.OutcomeSuccess, StartedAt: &recent, CompletedAt: &recent,
		Verified: &verified, SubjectResourceID: backedExcluded, ProviderScope: "pbs-1",
	}
	ev, err := recovery.NewRecoveryPointEvidence(point, "pbs-backup-enumeration", now)
	if err != nil {
		t.Fatalf("NewRecoveryPointEvidence() error = %v", err)
	}
	point.Evidence = ev
	if err := store.UpsertPoints(context.Background(), []recovery.RecoveryPoint{point}); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	clusterAVM := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, "cluster-a", 100)
	clusterBVM := unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, "cluster-b", 100)

	handler := NewRecoveryHandlers(manager)
	handler.SetAlertConfigProvider(func(context.Context) (alerts.AlertConfig, bool) {
		return alerts.AlertConfig{
			Overrides: map[string]alerts.ThresholdConfig{
				backedExcluded:        {Backup: &alerts.BackupAlertConfig{Enabled: true, ExcludeFromCoverage: true}},
				"guest:cluster-a:100": {Backup: &alerts.BackupAlertConfig{Enabled: false, ExcludeFromCoverage: true}},
			},
		}, true
	})

	query := url.Values{}
	query.Add("resourceId", backedExcluded)
	query.Add("resourceId", clusterAVM)
	query.Add("resourceId", clusterBVM)

	rec := httptest.NewRecorder()
	handler.HandleListProtectionPostures(rec, httptest.NewRequest(http.MethodGet, "/api/recovery/postures?"+query.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleListProtectionPostures() = %d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Data []recovery.ProtectionPosture `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	byID := make(map[string]recovery.ProtectionPosture, len(payload.Data))
	for _, posture := range payload.Data {
		byID[posture.SubjectResourceID] = posture
	}
	if p := byID[backedExcluded]; p.State != recovery.ProtectionStateExcluded || p.Reason != recovery.ProtectionReasonExcluded || p.LastSuccessfulPointAt == nil || len(p.ProviderStates) != 1 {
		t.Fatalf("backed-excluded posture = %+v, want excluded with preserved evidence", p)
	}
	if p := byID[clusterAVM]; p.State != recovery.ProtectionStateExcluded || p.Reason != recovery.ProtectionReasonExcluded {
		t.Fatalf("cluster-a VM 100 posture = %+v, want excluded", p)
	}
	if p := byID[clusterBVM]; p.State != recovery.ProtectionStateUnknown {
		t.Fatalf("cluster-b VM 100 posture = %+v, want unknown (no cross-cluster VMID collision)", p)
	}

	// state=excluded filter returns only the two excluded workloads.
	exclQuery := url.Values{}
	exclQuery.Add("resourceId", backedExcluded)
	exclQuery.Add("resourceId", clusterAVM)
	exclQuery.Add("resourceId", clusterBVM)
	exclQuery.Set("state", "excluded")
	exclRec := httptest.NewRecorder()
	handler.HandleListProtectionPostures(exclRec, httptest.NewRequest(http.MethodGet, "/api/recovery/postures?"+exclQuery.Encode(), nil))
	if exclRec.Code != http.StatusOK {
		t.Fatalf("state=excluded status = %d body=%s", exclRec.Code, exclRec.Body.String())
	}
	var exclPayload struct {
		Data []recovery.ProtectionPosture `json:"data"`
	}
	if err := json.Unmarshal(exclRec.Body.Bytes(), &exclPayload); err != nil {
		t.Fatalf("json.Unmarshal(state=excluded) error = %v", err)
	}
	if len(exclPayload.Data) != 2 {
		t.Fatalf("state=excluded returned %d postures (%+v), want 2", len(exclPayload.Data), exclPayload.Data)
	}

	// Invalid state still returns 400.
	badRec := httptest.NewRecorder()
	handler.HandleListProtectionPostures(badRec, httptest.NewRequest(http.MethodGet, "/api/recovery/postures?state=bogus", nil))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid state status = %d, want 400", badRec.Code)
	}
}

func TestHandleListProtectionPosturesSerializesFalseVerificationExpected(t *testing.T) {
	t.Parallel()

	persistence := config.NewMultiTenantPersistence(t.TempDir())
	manager := recoverymanager.New(persistence)
	store, err := manager.StoreForOrg("default")
	if err != nil {
		t.Fatalf("StoreForOrg() error = %v", err)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	recent := now.Add(-time.Hour)
	unverified := false
	verified := true

	pbsOptionalObs, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPBS, "pbs-backup-enumeration", "pbs-s3",
		recovery.OutcomeSuccess, recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient, false, now, now, nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation(pbs-s3) error = %v", err)
	}
	pbsRequiredObs, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPBS, "pbs-backup-enumeration", "pbs-local",
		recovery.OutcomeSuccess, recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient, true, now, now, nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation(pbs-local) error = %v", err)
	}
	pveObs, err := recovery.NewProtectionProviderObservation(
		recovery.ProviderProxmoxPVE, "pve-backup-enumeration", "pve-main",
		recovery.OutcomeSuccess, recovery.ProtectionHistoryComplete,
		operationaltrust.EvidencePermissionsSufficient, false, now, now, nil,
	)
	if err != nil {
		t.Fatalf("NewProtectionProviderObservation(pve-main) error = %v", err)
	}

	rawObsBytes, err := json.Marshal(pbsOptionalObs)
	if err != nil {
		t.Fatalf("json.Marshal(pbsOptionalObs) error = %v", err)
	}
	var rawObs map[string]any
	if err := json.Unmarshal(rawObsBytes, &rawObs); err != nil {
		t.Fatalf("json.Unmarshal(pbsOptionalObs) error = %v", err)
	}
	if val, present := rawObs["verificationExpected"]; !present || val != false {
		t.Fatalf("observation wire verificationExpected = %v (present=%v), want false", val, present)
	}

	if err := store.UpsertProtectionProviderObservations(
		context.Background(),
		[]recovery.ProtectionProviderObservation{pbsOptionalObs, pbsRequiredObs, pveObs},
	); err != nil {
		t.Fatalf("UpsertProtectionProviderObservations() error = %v", err)
	}

	points := []recovery.RecoveryPoint{
		{
			ID: "pbs:opt:vm-1", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup,
			Mode: recovery.ModeRemote, Outcome: recovery.OutcomeSuccess, StartedAt: &recent, CompletedAt: &recent,
			Verified: &unverified, SubjectResourceID: "vm-opt", ProviderScope: "pbs-s3",
		},
		{
			ID: "pve:vm-1", Provider: recovery.ProviderProxmoxPVE, Kind: recovery.KindBackup,
			Mode: recovery.ModeLocal, Outcome: recovery.OutcomeSuccess, StartedAt: &recent, CompletedAt: &recent,
			SubjectResourceID: "vm-opt", ProviderScope: "pve-main",
		},
		{
			ID: "pbs:req:vm-2", Provider: recovery.ProviderProxmoxPBS, Kind: recovery.KindBackup,
			Mode: recovery.ModeRemote, Outcome: recovery.OutcomeSuccess, StartedAt: &recent, CompletedAt: &recent,
			Verified: &verified, SubjectResourceID: "vm-req", ProviderScope: "pbs-local",
		},
	}
	for i := range points {
		ev, err := recovery.NewRecoveryPointEvidence(points[i], "backup-enumeration", now)
		if err != nil {
			t.Fatalf("NewRecoveryPointEvidence(%s) error = %v", points[i].ID, err)
		}
		points[i].Evidence = ev
	}
	if err := store.UpsertPoints(context.Background(), points); err != nil {
		t.Fatalf("UpsertPoints() error = %v", err)
	}

	handler := NewRecoveryHandlers(manager)
	rec := httptest.NewRecorder()
	handler.HandleListProtectionPostures(rec, httptest.NewRequest(http.MethodGet, "/api/recovery/postures?resourceId=vm-opt&resourceId=vm-req", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("HandleListProtectionPostures() = %d body=%s", rec.Code, rec.Body.String())
	}

	var raw struct {
		Data []struct {
			SubjectResourceID string           `json:"subjectResourceId"`
			ProviderStates    []map[string]any `json:"providerStates"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("json.Unmarshal(response) error = %v", err)
	}
	got := map[string]map[string]any{}
	for _, row := range raw.Data {
		for _, provider := range row.ProviderStates {
			scope, _ := provider["scope"].(string)
			got[row.SubjectResourceID+":"+scope] = provider
		}
	}
	for _, tc := range []struct {
		key  string
		want bool
	}{
		{key: "vm-opt:pbs-s3", want: false},
		{key: "vm-opt:pve-main", want: false},
		{key: "vm-req:pbs-local", want: true},
	} {
		provider, ok := got[tc.key]
		if !ok {
			t.Fatalf("missing provider state %q in %+v", tc.key, got)
		}
		val, present := provider["verificationExpected"]
		if !present || val != tc.want {
			t.Fatalf("%s wire verificationExpected = %v (present=%v), want %v", tc.key, val, present, tc.want)
		}
	}
}

func TestRecoveryPagesFarPastTheEndAreEmpty(t *testing.T) {
	setMockModeForTest(t, true)
	h := NewRecoveryHandlers(nil)
	for name, handler := range map[string]http.HandlerFunc{
		"points": h.HandleListPoints, "rollups": h.HandleListRollups, "postures": h.HandleListProtectionPostures,
	} {
		for _, page := range []string{"9223372036854775807", "184467440737095518"} {
			rec := httptest.NewRecorder()
			handler(rec, httptest.NewRequest(http.MethodGet, "/?limit=100&page="+page, nil))
			var body struct {
				Data []json.RawMessage
				Meta struct{ Total int }
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("%s page %s: %v", name, page, err)
			}
			if rec.Code != http.StatusOK || len(body.Data) != 0 || body.Meta.Total == 0 {
				t.Errorf("%s page %s = %d, %d rows of %d", name, page, rec.Code, len(body.Data), body.Meta.Total)
			}
		}
	}
}

func TestRecoveryFiltersRejectValuesTheyCannotHonor(t *testing.T) {
	setMockModeForTest(t, true)
	h := NewRecoveryHandlers(nil)
	handlers := map[string]http.HandlerFunc{
		"points": h.HandleListPoints, "rollups": h.HandleListRollups, "series": h.HandleListSeries, "facets": h.HandleListFacets,
	}
	get := func(name, query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handlers[name](rec, httptest.NewRequest(http.MethodGet, "/?"+query, nil))
		return rec
	}
	for name := range handlers {
		for query, code := range map[string]string{"verification=bogus": "invalid_verification", "scope=bogus": "invalid_scope"} {
			rec := get(name, query)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), code) {
				t.Errorf("%s?%s = %d %.200s, want 400 %s", name, query, rec.Code, rec.Body, code)
			}
		}
		for _, query := range []string{"verification=Verified", "verification=unknown", "scope=workload"} {
			if rec := get(name, query); rec.Code != http.StatusOK {
				t.Errorf("%s?%s = %d", name, query, rec.Code)
			}
		}
	}

	all := get("points", "limit=500").Body.String()
	for legacy, canonical := range map[string]string{
		"verified=true": "verification=verified", "verified=false": "verification=unverified", "workloadOnly=1": "scope=workload",
	} {
		got := get("points", "limit=500&"+legacy).Body.String()
		if got != get("points", "limit=500&"+canonical).Body.String() || got == all {
			t.Errorf("%s does not filter like %s", legacy, canonical)
		}
	}
}
