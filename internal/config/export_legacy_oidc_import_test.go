package config

import (
	"encoding/json"
	"testing"
)

const legacyOIDCImportPassphrase = "synthetic-import-validation-passphrase"

func importLegacyOIDCArchive(t *testing.T, sections map[string]any) *ConfigPersistence {
	t.Helper()
	data := map[string]any{"version": "4.1", "nodes": map[string]any{}, "alerts": map[string]any{"enabled": true}, "email": map[string]any{}, "system": map[string]any{}, "webhooks": nil}
	for name, section := range sections {
		data[name] = section
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	cp := NewConfigPersistence(t.TempDir())
	if err := cp.ImportConfig(encryptImportValidationData(t, encoded), legacyOIDCImportPassphrase); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	return cp
}

func TestImportConfigKeepsLegacyOIDCSignIn(t *testing.T) {
	cp := importLegacyOIDCArchive(t, map[string]any{"oidc": map[string]any{
		"enabled": true, "issuerUrl": "https://id.example", "clientId": "pulse",
		"clientSecret": "synthetic-secret", "allowedGroups": []string{"admins"},
	}})
	settings, err := cp.LoadSSOConfig()
	if err != nil {
		t.Fatal(err)
	}
	provider := settings.GetProvider(LegacyOIDCProviderID)
	if provider == nil || provider.OIDC == nil {
		t.Fatalf("v5 OIDC provider was dropped by the import: %+v", settings)
	}
	if provider.OIDC.ClientSecret != "synthetic-secret" || len(provider.AllowedGroups) != 1 || provider.AllowedGroups[0] != "admins" {
		t.Errorf("v5 OIDC provider was imported incompletely: %+v", provider)
	}
}

func TestImportConfigLeavesDisabledLegacyOIDCOff(t *testing.T) {
	cp := importLegacyOIDCArchive(t, map[string]any{"oidc": map[string]any{
		"enabled": false, "issuerUrl": "https://id.example", "clientId": "pulse",
	}})
	settings, err := cp.LoadSSOConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.Providers) != 0 {
		t.Errorf("disabled OIDC sign-in was imported as a provider: %+v", settings.Providers)
	}
}

// A domain limit that v5 took from the environment is not in the backup.
func TestImportConfigAppliesEnvironmentLimitToLegacyOIDC(t *testing.T) {
	t.Setenv("OIDC_ALLOWED_DOMAINS", "example.test")
	cp := importLegacyOIDCArchive(t, map[string]any{"oidc": map[string]any{
		"enabled": true, "issuerUrl": "https://id.example", "clientId": "pulse",
	}})
	settings, err := cp.LoadSSOConfig()
	if err != nil {
		t.Fatal(err)
	}
	provider := settings.GetProvider(LegacyOIDCProviderID)
	if provider == nil || len(provider.AllowedDomains) != 1 || provider.AllowedDomains[0] != "example.test" {
		t.Fatalf("provider = %+v, want the domain limit", provider)
	}
}

func TestImportConfigPrefersSSOSettingsOverLegacyOIDC(t *testing.T) {
	cp := importLegacyOIDCArchive(t, map[string]any{
		"version": "4.4", "sso": map[string]any{"providers": []any{}},
		"oidc": map[string]any{"enabled": true, "issuerUrl": "https://id.example", "clientId": "pulse"},
	})
	settings, err := cp.LoadSSOConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.Providers) != 0 {
		t.Fatalf("old OIDC provider replaced the backup's SSO settings: %+v", settings.Providers)
	}
}
