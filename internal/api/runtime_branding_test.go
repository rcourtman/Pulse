package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	pkglicensing "github.com/rcourtman/pulse-go-rewrite/pkg/licensing"
)

func TestRuntimeBrandingResponseRequiresEntitlement(t *testing.T) {
	settings := &config.ReportBrandSettings{
		DisplayName: "Acme Operations",
		LogoBase64:  base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n")),
		LogoFormat:  "png",
	}

	got := runtimeBrandingResponse(settings, false)
	if got.Enabled || got.DisplayName != "" || got.LogoDataURL != "" {
		t.Fatalf("unentitled branding leaked into runtime response: %+v", got)
	}
}

func TestRuntimeBrandingResponseBuildsCanonicalPresentationPayload(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n")
	settings := &config.ReportBrandSettings{
		DisplayName: "  Acme Operations  ",
		LogoBase64:  "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
	}

	got := runtimeBrandingResponse(settings, true)
	if !got.Enabled {
		t.Fatal("expected configured entitled branding to be enabled")
	}
	if got.DisplayName != "Acme Operations" {
		t.Fatalf("displayName = %q, want trimmed brand", got.DisplayName)
	}
	if !strings.HasPrefix(got.LogoDataURL, "data:image/png;base64,") {
		t.Fatalf("logoDataUrl = %q, want canonical PNG data URL", got.LogoDataURL)
	}
}

func TestRuntimeBrandingResponseKeepsNameWhenLogoIsNotAnImage(t *testing.T) {
	settings := &config.ReportBrandSettings{
		DisplayName: "Acme",
		LogoBase64:  base64.StdEncoding.EncodeToString([]byte("not an image")),
	}

	got := runtimeBrandingResponse(settings, true)
	if !got.Enabled || got.DisplayName != "Acme" || got.LogoDataURL != "" {
		t.Fatalf("unexpected name-only runtime branding: %+v", got)
	}
}

func TestRuntimeBrandingResponseRejectsMismatchedImageFormat(t *testing.T) {
	settings := &config.ReportBrandSettings{
		DisplayName: "Acme",
		LogoBase64:  base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n")),
		LogoFormat:  "gif",
	}

	got := runtimeBrandingResponse(settings, true)
	if !got.Enabled || got.DisplayName != "Acme" || got.LogoDataURL != "" {
		t.Fatalf("mismatched image format must be omitted: %+v", got)
	}
}

func TestHandleGetRuntimeBrandingRejectsUnsupportedMethod(t *testing.T) {
	handler := &SystemSettingsHandler{}
	request := httptest.NewRequest(http.MethodPost, "/api/runtime/branding", nil)
	response := httptest.NewRecorder()

	handler.HandleGetRuntimeBranding(response, request)

	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
}

func TestHandleGetRuntimeBrandingReturnsPersistedBrandForEntitledRuntime(t *testing.T) {
	service := pkglicensing.NewService()
	service.SetCurrentForTesting(&pkglicensing.License{
		Claims: pkglicensing.Claims{
			LicenseID: "lic_runtime_branding",
			Email:     "brand@example.test",
			Tier:      pkglicensing.TierEnterprise,
		},
		ValidatedAt: time.Now(),
	})
	SetLicenseServiceProvider(reportBrandLicenseProvider{service: service})
	t.Cleanup(func() { SetLicenseServiceProvider(nil) })

	persistence := config.NewConfigPersistence(t.TempDir())
	settings := config.DefaultSystemSettings()
	settings.ReportBranding = &config.ReportBrandSettings{
		DisplayName: "Acme Operations",
		LogoBase64:  base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n")),
		LogoFormat:  "png",
	}
	if err := persistence.SaveSystemSettings(*settings); err != nil {
		t.Fatalf("save system settings: %v", err)
	}

	handler := &SystemSettingsHandler{persistence: persistence}
	request := httptest.NewRequest(http.MethodGet, "/api/runtime/branding", nil)
	response := httptest.NewRecorder()

	handler.HandleGetRuntimeBranding(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	var got RuntimeBrandingResponse
	if err := json.NewDecoder(response.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !got.Enabled || got.DisplayName != "Acme Operations" ||
		!strings.HasPrefix(got.LogoDataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected runtime branding response: %+v", got)
	}
}

func newTestBrandingPersistence(t *testing.T) *config.ConfigPersistence {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".encryption.key"), []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n"), 0o600); err != nil {
		t.Fatalf("seed encryption key: %v", err)
	}
	return config.NewConfigPersistence(dir)
}

func TestHandleUpdateRuntimeBrandingPersistsAndClearsBrandForEntitledRuntime(t *testing.T) {
	service := pkglicensing.NewService()
	service.SetCurrentForTesting(&pkglicensing.License{
		Claims: pkglicensing.Claims{
			LicenseID: "lic_runtime_branding_write",
			Email:     "msp@example.test",
			Tier:      pkglicensing.TierEnterprise,
		},
		ValidatedAt: time.Now(),
	})
	SetLicenseServiceProvider(reportBrandLicenseProvider{service: service})
	t.Cleanup(func() { SetLicenseServiceProvider(nil) })

	persistence := newTestBrandingPersistence(t)
	handler := &SystemSettingsHandler{persistence: persistence}

	pngB64 := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n"))
	putBody := `{"displayName":"Northwind Client Ops","logoBase64":"data:image/png;base64,` + pngB64 + `","logoFormat":"png"}`
	putReq := httptest.NewRequest(http.MethodPut, "/api/runtime/branding", strings.NewReader(putBody))
	putRec := httptest.NewRecorder()
	handler.HandleUpdateRuntimeBranding(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200: %s", putRec.Code, putRec.Body.String())
	}

	var putResp RuntimeBrandingResponse
	if err := json.NewDecoder(putRec.Body).Decode(&putResp); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if !putResp.Enabled || putResp.DisplayName != "Northwind Client Ops" || !strings.HasPrefix(putResp.LogoDataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected PUT response: %+v", putResp)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/runtime/branding", nil)
	getRec := httptest.NewRecorder()
	handler.HandleGetRuntimeBranding(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", getRec.Code)
	}
	var getResp RuntimeBrandingResponse
	if err := json.NewDecoder(getRec.Body).Decode(&getResp); err != nil {
		t.Fatalf("decode GET response: %v", err)
	}
	if getResp != putResp {
		t.Fatalf("GET response %+v != PUT response %+v", getResp, putResp)
	}

	clearReq := httptest.NewRequest(http.MethodPut, "/api/runtime/branding", strings.NewReader(`{"displayName":"","logoBase64":"","logoFormat":""}`))
	clearRec := httptest.NewRecorder()
	handler.HandleUpdateRuntimeBranding(clearRec, clearReq)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("clear PUT status = %d, want 200: %s", clearRec.Code, clearRec.Body.String())
	}
	var cleared RuntimeBrandingResponse
	if err := json.NewDecoder(clearRec.Body).Decode(&cleared); err != nil {
		t.Fatalf("decode clear response: %v", err)
	}
	if cleared.Enabled || cleared.DisplayName != "" || cleared.LogoDataURL != "" {
		t.Fatalf("expected cleared branding, got %+v", cleared)
	}
}

func TestHandleUpdateRuntimeBrandingRequiresWhiteLabelEntitlement(t *testing.T) {
	service := pkglicensing.NewService()
	SetLicenseServiceProvider(reportBrandLicenseProvider{service: service})
	t.Cleanup(func() { SetLicenseServiceProvider(nil) })

	handler := &SystemSettingsHandler{persistence: newTestBrandingPersistence(t)}
	req := httptest.NewRequest(http.MethodPut, "/api/runtime/branding", strings.NewReader(`{"displayName":"Acme"}`))
	rec := httptest.NewRecorder()
	handler.HandleUpdateRuntimeBranding(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestHandleUpdateRuntimeBrandingRejectsInvalidPayload(t *testing.T) {
	service := pkglicensing.NewService()
	service.SetCurrentForTesting(&pkglicensing.License{
		Claims: pkglicensing.Claims{
			LicenseID: "lic_runtime_branding_invalid",
			Email:     "msp@example.test",
			Tier:      pkglicensing.TierEnterprise,
		},
		ValidatedAt: time.Now(),
	})
	SetLicenseServiceProvider(reportBrandLicenseProvider{service: service})
	t.Cleanup(func() { SetLicenseServiceProvider(nil) })

	handler := &SystemSettingsHandler{persistence: newTestBrandingPersistence(t)}
	req := httptest.NewRequest(http.MethodPut, "/api/runtime/branding", strings.NewReader(`{"displayName":"Acme","unknownField":"bad"}`))
	rec := httptest.NewRecorder()
	handler.HandleUpdateRuntimeBranding(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}
