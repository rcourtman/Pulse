package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
)

// plantedSecret names the credential fields of the stored settings. Matching
// by name means a credential added to one of them later is covered as well.
var plantedSecret = regexp.MustCompile(`(Password|Secret|APIKey|TokenValue|BearerToken|PrivateKey|PrivateKeyPEM|AccessToken|RefreshToken|BrowserTokenHash)$`)

// plantSecrets puts a recognizable value in every credential field of settings,
// a pointer to a struct, and records it in planted.
func plantSecrets(t *testing.T, planted map[string]string, settings any) {
	t.Helper()
	count := len(planted)
	var fill func(path string, value reflect.Value)
	fill = func(path string, value reflect.Value) {
		if value.Kind() == reflect.Pointer && !value.IsNil() {
			value = value.Elem()
		}
		if value.Kind() != reflect.Struct {
			return
		}
		for i := range value.NumField() {
			name, field := path+"."+value.Type().Field(i).Name, value.Field(i)
			if !plantedSecret.MatchString(name) {
				if field.CanSet() {
					fill(name, field)
				}
				continue
			}
			secret := fmt.Sprintf("planted-%03d-secret", len(planted))
			switch {
			case field.Kind() == reflect.String:
				field.SetString(secret)
			case field.Type() == reflect.TypeFor[*string]():
				field.Set(reflect.ValueOf(&secret))
			default:
				continue
			}
			planted[secret] = name
		}
	}
	fill(reflect.TypeOf(settings).Elem().Name(), reflect.ValueOf(settings))
	if len(planted) == count {
		t.Fatalf("%T has no credential field to fill", settings)
	}
}

// Saved credentials go in through the API and never come back out, to the
// administrator included: a page, browser extension or read-only token that can
// open a settings screen must not be able to collect them.
func TestStoredSecretsAreNeverReturned(t *testing.T) {
	planted := map[string]string{}
	secret := func(name string) string {
		value := fmt.Sprintf("planted-%03d-secret", len(planted))
		planted[value] = name
		return value
	}

	// Refuses at once, should a screen probe what it shows.
	const nowhere = "https://127.0.0.1:1"
	pve := config.PVEInstance{Name: "shown-pve", Host: nowhere, User: "root@pam", TokenName: "root@pam!pulse"}
	pbs := config.PBSInstance{Name: "shown-pbs", Host: nowhere, User: "root@pam", TokenName: "root@pam!pulse"}
	pmg := config.PMGInstance{Name: "shown-pmg", Host: nowhere, User: "root@pam"}
	nas := config.TrueNASInstance{ID: "nas", Name: "shown-truenas", Host: "127.0.0.1", Port: 1}
	vcenter := config.VMwareVCenterInstance{ID: "vcenter", Name: "shown-vcenter", Host: "127.0.0.1", Port: 1, Username: "pulse"}
	ai := config.AIConfig{Model: "anthropic:shown-model"}
	oidc := config.OIDCProviderConfig{IssuerURL: "https://sso.invalid", ClientID: "pulse"}
	saml := config.SAMLProviderConfig{IDPSSOURL: "https://sso.invalid/saml", IDPEntityID: "idp"}
	tunnel := relay.Config{ServerURL: "wss://shown-relay.invalid"}
	httpCheck := config.AvailabilityHTTPConfig{
		Method:         "GET",
		Headers:        []config.AvailabilityHTTPHeader{{ID: "h", Name: "X-Key", Value: new(secret("availability header"))}},
		Authentication: config.AvailabilityHTTPAuthentication{Type: "bearer"},
		Body:           new(secret("availability body")),
	}
	email := notifications.EmailConfig{SMTPHost: "shown-smtp.invalid", SMTPPort: 25, From: "pulse@shown-smtp.invalid", To: []string{"a@shown-smtp.invalid"}}
	apprise := notifications.AppriseConfig{Mode: notifications.AppriseModeHTTP, ServerURL: "https://shown-apprise.invalid"}
	webhook := notifications.WebhookConfig{
		ID: "hook", Name: "shown-webhook", URL: "https://hook.invalid/in", Method: "POST", Service: "generic",
		Headers:      map[string]string{"Authorization": secret("webhook header")},
		CustomFields: map[string]string{"token": secret("webhook custom field")},
	}
	for _, settings := range []any{&pve, &pbs, &pmg, &nas, &vcenter, &ai, &oidc, &saml, &tunnel, &httpCheck, &email, &apprise, &webhook} {
		plantSecrets(t, planted, settings)
	}

	dataDir := t.TempDir()
	organizations := notificationAuthorityRouterAt(t, dataDir)
	store := config.NewConfigPersistence(dataDir)
	for name, err := range map[string]error{
		"nodes":        store.SaveNodesConfig([]config.PVEInstance{pve}, []config.PBSInstance{pbs}, []config.PMGInstance{pmg}),
		"truenas":      store.SaveTrueNASConfig([]config.TrueNASInstance{nas}),
		"vmware":       store.SaveVMwareConfig([]config.VMwareVCenterInstance{vcenter}),
		"ai":           store.SaveAIConfig(ai),
		"relay":        store.SaveRelayConfig(tunnel),
		"availability": store.SaveAvailabilityTargets([]config.AvailabilityTarget{{ID: "check", Name: "shown-check", Address: nowhere, Protocol: "http", HTTP: &httpCheck}}),
		"sso": store.SaveSSOConfig(&config.SSOConfig{Providers: []config.SSOProvider{
			{ID: "oidc", Name: "shown-oidc", Type: config.SSOProviderTypeOIDC, Enabled: true, OIDC: &oidc},
			{ID: "saml", Name: "shown-saml", Type: config.SSOProviderTypeSAML, SAML: &saml},
		}}),
	} {
		if err != nil {
			t.Fatalf("save %s settings: %v", name, err)
		}
	}
	cfg := organizations.config
	cfg.PVEInstances, cfg.PBSInstances, cfg.PMGInstances = []config.PVEInstance{pve}, []config.PBSInstance{pbs}, []config.PMGInstance{pmg}
	cfg.ProxyAuthSecret = secret("PROXY_AUTH_SECRET")
	cfg.MetricsToken = secret("PULSE_METRICS_TOKEN")
	planted[cfg.AuthPass] = "password hash"

	monitor, state, _ := newTestMonitor(t)
	syncTestResourceStore(t, monitor, state)
	notifier := notifications.NewNotificationManagerWithDataDir("", t.TempDir())
	t.Cleanup(notifier.Stop)
	setUnexportedField(t, monitor, "notificationMgr", notifier)
	if err := notifier.SetEmailConfig(email); err != nil {
		t.Fatal(err)
	}
	if err := notifier.SetAppriseConfig(apprise); err != nil {
		t.Fatal(err)
	}
	notifier.AddWebhook(webhook)
	router := newTestRouter(t, cfg, monitor, nil, nil, nil, "1.0.0")

	const rawToken = "stored-secrets-everything.12345678"
	record := newTokenRecord(t, rawToken, []string{config.ScopeWildcard}, nil)
	record.Name = "shown-token"
	planted[record.Hash] = "API token hash"
	planted[rawToken] = "API token"
	config.Mu.Lock()
	cfg.APITokens = []config.APITokenRecord{record}
	cfg.SortAPITokens()
	config.Mu.Unlock()

	// These run git or read a build to answer, and hold no settings.
	slow := regexp.MustCompile(`^/(install|download|api/updates/|api/version|api/server/info|api/agent/version)`)
	// Settings screens also open from one saved item.
	paths := []string{
		"/api/security/sso/providers/oidc", "/api/security/sso/providers/saml", "/api/config/nodes/pve-0",
		"/api/truenas/connections/nas", "/api/vmware/connections/vcenter", "/api/availability-targets/check",
		"/api/notifications/email", "/api/notifications/apprise", "/api/notifications/webhooks", "/api/notifications/webhooks/hook",
	}
	for _, probe := range sweepProbes(registeredPatterns(router.mux)) {
		if probe.method == http.MethodGet && !slow.MatchString(probe.path) {
			paths = append(paths, probe.path)
		}
	}
	shown := map[string]bool{}
	marker := regexp.MustCompile(`shown-[a-z]+`)
	ended, end := context.WithCancel(context.Background())
	end()
	for i, path := range paths {
		req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ended)
		req.RemoteAddr = fmt.Sprintf("198.18.%d.%d:4000", i/250, i%250+1)
		req.Header.Set("X-API-Token", rawToken)
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		body := rec.Body.String()
		for value, name := range planted {
			if strings.Contains(body, value) {
				t.Errorf("GET %s returned the stored %s", path, name)
			}
		}
		for _, name := range marker.FindAllString(body, -1) {
			shown[name] = true
		}
	}
	// Without this, settings the routes never read would pass unnoticed.
	for _, name := range []string{
		"pve", "pbs", "pmg", "truenas", "vcenter", "model", "oidc", "saml", "relay", "check", "smtp", "apprise", "webhook", "token",
	} {
		if !shown["shown-"+name] {
			t.Errorf("no route returned the %s settings, so their secrets were not checked", name)
		}
	}
}
