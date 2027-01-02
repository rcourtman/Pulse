package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// writeLegacyOIDCPair reproduces a v5.1 data directory: sso.enc copied from
// oidc.enc at startup, and oidc.enc saved again later from the OIDC panel.
func writeLegacyOIDCPair(t *testing.T, snapshot, live *OIDCConfig, oidcAge time.Duration) (*ConfigPersistence, string) {
	t.Helper()
	dir := t.TempDir()
	cp := NewConfigPersistence(dir)
	write := func(name string, value any, at time.Time) {
		raw, err := json.Marshal(value)
		require.NoError(t, err)
		raw, err = cp.crypto.Encrypt(raw)
		require.NoError(t, err)
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, raw, 0600))
		require.NoError(t, os.Chtimes(path, at, at))
	}
	at := time.Now().Add(-24 * time.Hour)
	sso := &SSOConfig{DefaultProviderID: LegacyOIDCProviderID, Providers: []SSOProvider{{ID: "saml-1", Name: "SAML", Type: SSOProviderTypeSAML}}}
	if snapshot != nil {
		provider, ok := LegacyOIDCProviderFromConfig(snapshot, "", false)
		require.True(t, ok)
		sso.Providers = append(sso.Providers, *provider)
	}
	write("sso.enc", sso, at)
	write("oidc.enc", live, at.Add(oidcAge))
	return cp, dir
}

func legacyOIDCForTest() *OIDCConfig {
	return &OIDCConfig{Enabled: true, IssuerURL: "https://idp.example.test", ClientID: "pulse", ClientSecret: "old"}
}

func TestLoadSSOConfigUsesNewerLegacyOIDCSettings(t *testing.T) {
	t.Run("replaced secret and added restriction", func(t *testing.T) {
		live := legacyOIDCForTest()
		live.ClientSecret = "new"
		live.AllowedDomains = []string{"example.test"}
		cp, dir := writeLegacyOIDCPair(t, legacyOIDCForTest(), live, time.Hour)

		cfg, err := cp.LoadSSOConfigReadOnly()
		require.NoError(t, err)
		require.Equal(t, "new", cfg.GetProvider(LegacyOIDCProviderID).OIDC.ClientSecret)
		persisted, err := cp.LoadPersistedSSOConfig()
		require.NoError(t, err)
		require.Equal(t, "old", persisted.GetProvider(LegacyOIDCProviderID).OIDC.ClientSecret, "read-only load must not write")

		_, err = cp.LoadSSOConfig()
		require.NoError(t, err)
		cfg, err = NewConfigPersistence(dir).LoadPersistedSSOConfig()
		require.NoError(t, err)
		provider := cfg.GetProvider(LegacyOIDCProviderID)
		require.Equal(t, "new", provider.OIDC.ClientSecret)
		require.Equal(t, []string{"example.test"}, provider.AllowedDomains)
		require.NotNil(t, cfg.GetProvider("saml-1"))
		require.Len(t, cfg.Providers, 2)
	})

	t.Run("switched off", func(t *testing.T) {
		live := legacyOIDCForTest()
		live.Enabled = false
		cp, _ := writeLegacyOIDCPair(t, legacyOIDCForTest(), live, time.Hour)
		cfg, err := cp.LoadSSOConfig()
		require.NoError(t, err)
		require.False(t, cfg.GetProvider(LegacyOIDCProviderID).Enabled)
	})

	t.Run("added after another provider", func(t *testing.T) {
		cp, _ := writeLegacyOIDCPair(t, nil, legacyOIDCForTest(), time.Hour)
		cfg, err := cp.LoadSSOConfig()
		require.NoError(t, err)
		require.NotNil(t, cfg.GetProvider(LegacyOIDCProviderID))
	})

	t.Run("older oidc file never replaces the saved provider", func(t *testing.T) {
		live := legacyOIDCForTest()
		live.ClientSecret = "older"
		cp, _ := writeLegacyOIDCPair(t, legacyOIDCForTest(), live, -time.Hour)
		cfg, err := cp.LoadSSOConfig()
		require.NoError(t, err)
		require.Equal(t, "old", cfg.GetProvider(LegacyOIDCProviderID).OIDC.ClientSecret)
	})

	t.Run("settings saved in v6 survive the next start", func(t *testing.T) {
		cp, dir := writeLegacyOIDCPair(t, legacyOIDCForTest(), legacyOIDCForTest(), time.Hour)
		cfg, err := cp.LoadSSOConfig()
		require.NoError(t, err)
		cfg.GetProvider(LegacyOIDCProviderID).OIDC.ClientSecret = "set-in-v6"
		require.NoError(t, cp.SaveSSOConfig(cfg))
		cfg, err = NewConfigPersistence(dir).LoadSSOConfig()
		require.NoError(t, err)
		require.Equal(t, "set-in-v6", cfg.GetProvider(LegacyOIDCProviderID).OIDC.ClientSecret)
	})
}

// Copying a data directory can leave oidc.enc with the newer file time. What was
// saved in v6, including a provider that was switched off or removed, stays.
func TestSSOChoicesMadeInV6SurviveReorderedFileTimes(t *testing.T) {
	for name, change := range map[string]func(*SSOConfig){
		"switched off": func(c *SSOConfig) { c.GetProvider(LegacyOIDCProviderID).Enabled = false },
		"removed": func(c *SSOConfig) {
			if err := c.RemoveProvider(LegacyOIDCProviderID); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cp, dir := writeLegacyOIDCPair(t, legacyOIDCForTest(), legacyOIDCForTest(), time.Hour)
			cfg, err := cp.LoadSSOConfig()
			require.NoError(t, err)
			change(cfg)
			require.NoError(t, cp.SaveSSOConfig(cfg))
			later := time.Now().Add(time.Hour)
			require.NoError(t, os.Chtimes(filepath.Join(dir, "oidc.enc"), later, later))
			for start := 1; start <= 2; start++ {
				cfg, err = NewConfigPersistence(dir).LoadSSOConfig()
				require.NoError(t, err)
				provider := cfg.GetProvider(LegacyOIDCProviderID)
				require.True(t, provider == nil || !provider.Enabled, "start %d: the provider came back", start)
			}
		})
	}
}

func TestLegacyOIDCMigrationKeepsEnvironmentOverrides(t *testing.T) {
	load := func(t *testing.T) *SSOConfig {
		dir := t.TempDir()
		cp := NewConfigPersistence(dir)
		raw, err := json.Marshal(legacyOIDCForTest())
		require.NoError(t, err)
		raw, err = cp.crypto.Encrypt(raw)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "oidc.enc"), raw, 0600))
		cfg, err := cp.LoadSSOConfig()
		require.NoError(t, err)
		return cfg
	}

	t.Run("restriction and secret", func(t *testing.T) {
		t.Setenv("OIDC_ALLOWED_DOMAINS", "example.test")
		t.Setenv("OIDC_CLIENT_SECRET", "from-env")
		provider := load(t).GetProvider(LegacyOIDCProviderID)
		require.Equal(t, []string{"example.test"}, provider.AllowedDomains)
		require.Equal(t, "from-env", provider.OIDC.ClientSecret)
		require.Equal(t, "https://idp.example.test", provider.OIDC.IssuerURL)
	})

	t.Run("switched off", func(t *testing.T) {
		t.Setenv("OIDC_ENABLED", "false")
		require.Nil(t, load(t))
	})
}

// Values set by OIDC_ALLOWED_* are not part of the copy v5.1 made in sso.enc.
func TestLoadSSOConfigRestoresLimitsThatV5TookFromTheEnvironment(t *testing.T) {
	load := func(t *testing.T, dir string) *SSOProvider {
		t.Helper()
		cfg, err := NewConfigPersistence(dir).LoadSSOConfig()
		require.NoError(t, err)
		return cfg.GetProvider(LegacyOIDCProviderID)
	}

	t.Run("untouched copy", func(t *testing.T) {
		t.Setenv("OIDC_ALLOWED_DOMAINS", "example.test")
		_, dir := writeLegacyOIDCPair(t, legacyOIDCForTest(), legacyOIDCForTest(), -time.Hour)
		require.Equal(t, []string{"example.test"}, load(t, dir).AllowedDomains)
		require.Equal(t, []string{"example.test"}, load(t, dir).AllowedDomains, "second start")
	})

	t.Run("limits chosen in v6 stay", func(t *testing.T) {
		t.Setenv("OIDC_ALLOWED_DOMAINS", "example.test")
		chosen := legacyOIDCForTest()
		chosen.AllowedDomains = []string{"chosen.test"}
		_, dir := writeLegacyOIDCPair(t, chosen, legacyOIDCForTest(), -time.Hour)
		require.Equal(t, []string{"chosen.test"}, load(t, dir).AllowedDomains)
	})

	t.Run("limit removed in v6 after the move stays removed", func(t *testing.T) {
		t.Setenv("OIDC_ALLOWED_DOMAINS", "example.test")
		cp, dir := writeLegacyOIDCPair(t, legacyOIDCForTest(), legacyOIDCForTest(), -time.Hour)
		cfg, err := cp.LoadSSOConfig()
		require.NoError(t, err)
		cfg.GetProvider(LegacyOIDCProviderID).AllowedDomains = nil
		require.NoError(t, cp.SaveSSOConfig(cfg))
		require.Empty(t, load(t, dir).AllowedDomains)
	})

	t.Run("no variables", func(t *testing.T) {
		_, dir := writeLegacyOIDCPair(t, legacyOIDCForTest(), legacyOIDCForTest(), -time.Hour)
		provider := load(t, dir)
		require.True(t, provider.Enabled)
		require.Empty(t, provider.AllowedDomains)
	})
}
