package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
)

const gapTransferPassphrase = "gap transfer passphrase"

// fillWithDistinctValues gives every settable field of v a non-zero value, so
// that a setting added later is covered without editing these tests.
func fillWithDistinctValues(v reflect.Value, n *int64) {
	*n++
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fillWithDistinctValues(v.Elem(), n)
	case reflect.Struct:
		if v.Type() == reflect.TypeOf(time.Time{}) {
			v.Set(reflect.ValueOf(time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC).Add(time.Duration(*n) * time.Hour)))
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Field(i).CanSet() {
				fillWithDistinctValues(v.Field(i), n)
			}
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillWithDistinctValues(v.Index(0), n)
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fillWithDistinctValues(key, n)
		fillWithDistinctValues(value, n)
		v.SetMapIndex(key, value)
	case reflect.String:
		v.SetString("secret-value-" + string(rune('a'+*n%26)) + string(rune('a'+*n/26%26)))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(100 + *n)
	}
}

// transferableConfig is everything an administrator expects a configuration
// backup to carry, read back from disk through a fresh handle.
func transferableConfig(t *testing.T, dir string) map[string]any {
	t.Helper()
	c := NewConfigPersistence(dir)
	out := map[string]any{"guest metadata": c.GetGuestMetadataStore().GetAll()}
	read := func(name string, value any, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		out[name] = value
	}
	nodes, err := c.LoadNodesConfig()
	read("nodes", nodes, err)
	alertConfig, err := c.LoadAlertConfig()
	read("alerts", alertConfig, err)
	intent, err := c.LoadAlertIntentPolicies()
	read("alert intent policies", intent, err)
	email, err := c.LoadEmailConfig()
	read("email", email, err)
	webhooks, err := c.LoadWebhooks()
	read("webhooks", webhooks, err)
	apprise, err := c.LoadAppriseConfig()
	read("apprise", apprise, err)
	deadMan, err := c.LoadDeadManConfig()
	read("external watchdog", deadMan, err)
	system, err := c.LoadSystemSettings()
	read("system settings", system, err)
	sso, err := c.LoadSSOConfig()
	read("SSO", sso, err)
	tokens, err := c.LoadAPITokens()
	read("API tokens", tokens, err)
	return out
}

// seedTransferableConfig saves a value for every option of every section.
func seedTransferableConfig(t *testing.T, dir string) {
	t.Helper()
	c := NewConfigPersistence(dir)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	n := int64(0)

	var nodes NodesConfig
	fillWithDistinctValues(reflect.ValueOf(&nodes).Elem(), &n)
	nodes.PVEInstances[0].Host = "https://pve.source.invalid:8006"
	nodes.PVEInstances[0].ClusterEndpoints[0].Host = "https://pve-member.source.invalid:8006"
	nodes.PBSInstances[0].Host = "https://pbs.source.invalid:8007"
	nodes.PMGInstances[0].Host = "https://pmg.source.invalid:8006"
	must(c.SaveNodesConfig(nodes.PVEInstances, nodes.PBSInstances, nodes.PMGInstances))

	grace := 120
	intent := alerts.NewAlertIntentPolicyDocument()
	intent.Resources["vm:101"] = map[string]alerts.AlertIntentRule{
		string(alerts.AlertIntentSignalOffline): {GraceSeconds: &grace},
	}
	must(c.SaveAlertIntentPolicies(intent))
	must(c.SaveAlertConfig(alerts.AlertConfig{
		Enabled:          true,
		HysteresisMargin: 7,
		StorageDefault:   alerts.HysteresisThreshold{Trigger: 71, Clear: 61},
		Overrides: map[string]alerts.ThresholdConfig{
			"vm:101": {CPU: &alerts.HysteresisThreshold{Trigger: 93, Clear: 83}},
		},
	}))

	var email notifications.EmailConfig
	fillWithDistinctValues(reflect.ValueOf(&email).Elem(), &n)
	email.TagMode, email.MinimumSeverity = "any", "critical"
	must(c.SaveEmailConfig(email))

	var webhook notifications.WebhookConfig
	fillWithDistinctValues(reflect.ValueOf(&webhook).Elem(), &n)
	webhook.URL, webhook.TagMode, webhook.MinimumSeverity = "https://hooks.invalid/secret-value-hook", "any", "warning"
	must(c.SaveWebhooks([]notifications.WebhookConfig{webhook}))

	var apprise notifications.AppriseConfig
	fillWithDistinctValues(reflect.ValueOf(&apprise).Elem(), &n)
	apprise.Mode, apprise.ServerURL, apprise.MinimumSeverity = notifications.AppriseModeHTTP, "https://apprise.invalid", "critical"
	must(c.SaveAppriseConfig(apprise))
	must(c.SaveDeadManConfig(notifications.DeadManConfig{PingURL: "https://watchdog.invalid/ping/secret-value-ping"}))

	must(c.SaveSystemSettings(filledSystemSettings()))

	var oidc, saml SSOProvider
	fillWithDistinctValues(reflect.ValueOf(&oidc).Elem(), &n)
	oidc.ID, oidc.Type, oidc.SAML, oidc.RuntimeManaged = "oidc", SSOProviderTypeOIDC, nil, false
	fillWithDistinctValues(reflect.ValueOf(&saml).Elem(), &n)
	saml.ID, saml.Type, saml.OIDC, saml.RuntimeManaged = "saml", SSOProviderTypeSAML, nil, false
	must(c.SaveSSOConfig(&SSOConfig{Providers: []SSOProvider{oidc, saml}, DefaultProviderID: "saml", AllowMultipleProviders: true}))

	var token APITokenRecord
	fillWithDistinctValues(reflect.ValueOf(&token).Elem(), &n)
	token.Scopes = []string{ScopeMonitoringRead}
	token.OrgID, token.OrgIDs = "", []string{"default", "other"}
	must(c.SaveAPITokens([]APITokenRecord{token}))

	must(c.GetGuestMetadataStore().Set("cluster:pve1:101", &GuestMetadata{
		CustomURL: "https://guest.invalid", Description: "Billing database", Tags: []string{"prod"},
		Notes: []string{"Runs PBS in Docker"}, IgnoredMetrics: []string{"disk"}, LastKnownName: "billing", LastKnownType: "qemu",
	}))
}

// filledSystemSettings has a valid, non-default value for every system setting.
func filledSystemSettings() SystemSettings {
	n := int64(0)
	var s SystemSettings
	fillWithDistinctValues(reflect.ValueOf(&s).Elem(), &n)
	off := false
	s.BackupPollingEnabled, s.TelemetryEnabled = &off, &off
	s.AdaptivePollingMinInterval, s.AdaptivePollingBaseInterval, s.AdaptivePollingMaxInterval = 21, 42, 84
	s.UpdateChannel, s.LogLevel, s.Theme = "rc", "warn", "dark"
	s.AllowedOrigins, s.PublicURL = "https://dash.invalid", "https://pulse.source.invalid"
	s.DiscoverySubnet = "10.9.0.0/24"
	s.DiscoveryConfig = DiscoveryConfig{
		EnvironmentOverride: "native", SubnetAllowlist: []string{"10.9.0.0/24"}, SubnetBlocklist: []string{"10.8.0.0/24"},
		MaxHostsPerScan: 77, MaxConcurrent: 7, EnableReverseDNS: false, ScanGateways: false, DialTimeout: 1234, HTTPTimeout: 4321,
	}
	s.TemperatureMonitoringEnabled = false
	s.WebhookAllowedPrivateCIDRs = "192.168.7.0/24"
	return s
}

func gapExport(t *testing.T, dir string) string {
	t.Helper()
	archive, err := NewConfigPersistence(dir).ExportConfig(gapTransferPassphrase)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	return archive
}

// Moving to a new server must not quietly drop a credential, an alert rule, a
// sign-in provider or any other option of a section the backup covers. The
// destination has its own encryption key and settings of its own.
func TestConfigTransferCarriesEveryOptionToAnotherServer(t *testing.T) {
	source, destination := t.TempDir(), t.TempDir()
	seedTransferableConfig(t, source)
	old := NewConfigPersistence(destination)
	if err := old.SaveNodesConfig([]PVEInstance{{Name: "old", Host: "https://old.invalid:8006"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := old.GetGuestMetadataStore().Set("old:1", &GuestMetadata{Description: "old"}); err != nil {
		t.Fatal(err)
	}
	want := transferableConfig(t, source)

	if err := old.ImportConfig(gapExport(t, source), gapTransferPassphrase); err != nil {
		t.Fatalf("import: %v", err)
	}

	// The fixture's credentials all contain "secret-value"; none may be left
	// readable in the destination's sealed files. Look before anything loads
	// them, because loading seals a file it finds readable.
	for _, name := range []string{"nodes.enc", "email.enc", "webhooks.enc", "apprise.enc", "deadman.enc", "sso.enc"} {
		data, err := os.ReadFile(filepath.Join(destination, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(string(data), "secret-value") {
			t.Errorf("import left credentials readable in %s", name)
		}
	}

	got := transferableConfig(t, destination)
	for section, value := range want {
		if !reflect.DeepEqual(got[section], value) {
			t.Errorf("%s did not survive the transfer:\n got %+v\nwant %+v", section, got[section], value)
		}
	}
}

// An import that stops part way must leave every saved section as it was,
// whichever file stopped it, and must not leave sign-in or settings locked:
// Pulse still starts, and the same backup works once the cause is fixed.
func TestFailedConfigImportUndoesEverySectionAndCanBeRetried(t *testing.T) {
	source := t.TempDir()
	seedTransferableConfig(t, source)
	archive := gapExport(t, source)
	probe := NewConfigPersistence(source)

	for _, blockedPath := range []string{probe.alertFile, probe.nodesFile, probe.ssoFile, probe.webhookFile} {
		name := filepath.Base(blockedPath)
		t.Run(name, func(t *testing.T) {
			destination := t.TempDir()
			t.Setenv("PULSE_DATA_DIR", destination)
			t.Setenv("PULSE_PUBLIC_URL", "https://pulse.invalid") // no address detection
			c := NewConfigPersistence(destination)
			optIn := true
			settings := DefaultSystemSettings()
			settings.TelemetryEnabled = &optIn
			if err := c.SaveSystemSettings(*settings); err != nil {
				t.Fatal(err)
			}
			if err := c.SaveEmailConfig(notifications.EmailConfig{From: "original@invalid"}); err != nil {
				t.Fatal(err)
			}
			if err := c.SaveAPITokens([]APITokenRecord{{ID: "original", Name: "original", Hash: "original-hash", CreatedAt: time.Unix(1, 0).UTC(), Scopes: []string{ScopeWildcard}, OrgID: "default"}}); err != nil {
				t.Fatal(err)
			}
			blocker := filepath.Join(destination, name)
			if err := os.Mkdir(blocker, 0o700); err != nil {
				t.Fatal(err)
			}
			before := importValidationFiles(t, destination)

			err := c.ImportConfig(archive, gapTransferPassphrase)
			if err == nil {
				t.Fatal("import reported success although a section could not be written")
			}
			if errors.Is(err, ErrImportRollbackIncomplete) {
				t.Fatalf("import could not be undone: %v", err)
			}
			if after := importValidationFiles(t, destination); !reflect.DeepEqual(before, after) {
				for path := range after {
					if !reflect.DeepEqual(before[path], after[path]) {
						t.Errorf("failed import left %s changed", filepath.Base(path))
					}
				}
				t.Fatal("failed import did not restore the saved files")
			}

			if err := os.Remove(blocker); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadWithoutLoggingInit()
			if err != nil {
				t.Fatalf("Pulse does not start after a failed import: %v", err)
			}
			if len(cfg.APITokens) != 1 || cfg.APITokens[0].ID != "original" {
				t.Fatalf("tokens after failed import = %+v, want the original one", cfg.APITokens)
			}
			if err := c.ImportConfig(archive, gapTransferPassphrase); err != nil {
				t.Fatalf("retry after repair: %v", err)
			}
			if got, want := transferableConfig(t, destination), transferableConfig(t, source); !reflect.DeepEqual(got, want) {
				t.Error("retried import did not restore the whole backup")
			}
		})
	}
}
