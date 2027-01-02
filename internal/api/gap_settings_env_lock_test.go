package api

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// The settings page resends the saved copy of fields it shows as locked. That
// must not switch the running server away from the deployment's own values: a
// blank address breaks alert links and sign-in redirects until a restart.
func TestSavingSettingsKeepsEnvironmentLockedValuesInForce(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		DataPath: dir, ConfigPath: dir,
		PublicURL: "https://pulse.env.invalid", DiscoveryEnabled: true, DiscoverySubnet: "10.7.0.0/24",
		EnvOverrides: map[string]bool{"publicURL": true, "discoveryEnabled": true, "discoverySubnet": true},
	}
	handler, persistence, token := gapSettingsHandler(cfg)
	if err := persistence.SaveSystemSettings(*config.DefaultSystemSettings()); err != nil {
		t.Fatal(err)
	}
	before := gapSavedSettings(t, dir)

	rec := gapPostSettings(t, handler, token, map[string]any{
		"theme": "dark", "publicURL": "", "discoveryEnabled": false, "discoverySubnet": "auto",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", rec.Code, rec.Body)
	}
	if cfg.PublicURL != "https://pulse.env.invalid" {
		t.Errorf("running public URL = %q, want the one PULSE_PUBLIC_URL sets", cfg.PublicURL)
	}
	if !cfg.DiscoveryEnabled || cfg.DiscoverySubnet != "10.7.0.0/24" {
		t.Errorf("running discovery = %v on %q, want what the environment sets", cfg.DiscoveryEnabled, cfg.DiscoverySubnet)
	}
	after := gapSavedSettings(t, dir)
	if after["theme"] != "dark" {
		t.Errorf("theme = %v, want the unlocked change saved", after["theme"])
	}
	for _, field := range []string{"publicURL", "discoveryEnabled", "discoverySubnet"} {
		if !reflect.DeepEqual(before[field], after[field]) {
			t.Errorf("saved %s changed from %v to %v while locked", field, before[field], after[field])
		}
	}
}
