package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
)

// savedStore is one kind of setting the user would have to enter again if it
// were lost. base returns a pointer to a valid value; save and load go through
// the same calls the server uses.
type savedStore struct {
	name string
	base func() any
	save func(*ConfigPersistence, any) error
	load func(*ConfigPersistence) (any, error)
	// section is the ExportData field that carries the setting, if any does.
	section string
	// secrets are fields that must not be readable in the data directory.
	secrets []string
	// values gives a valid value for a field whose content is checked.
	values map[string]any
	// keepsGoing marks metadata stores that set a damaged file aside and go on;
	// TestMetadataStoresKeepFileTheyCouldNotRead covers them.
	keepsGoing bool
	// notKept names the fields that are deliberately not saved as given.
	notKept map[string]string
}

// keeps reports whether the field at path, or what holds it, is meant to come
// back as given.
func (s savedStore) keeps(path string) bool {
	for field := range s.notKept {
		if rest, ok := strings.CutPrefix(path, field); ok && (rest == "" || strings.ContainsAny(rest[:1], ".[{")) {
			return false
		}
	}
	return true
}

var errNothingLoaded = errors.New("nothing was loaded")

func firstOf[T any](list []T, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, fmt.Errorf("%w: got %d records, want 1", errNothingLoaded, len(list))
	}
	return &list[0], nil
}

func savedStores() []savedStore {
	nodes := func(pick func(*NodesConfig) (any, error)) func(*ConfigPersistence) (any, error) {
		return func(c *ConfigPersistence) (any, error) {
			n, err := c.LoadNodesConfig()
			if err != nil {
				return nil, err
			}
			return pick(n)
		}
	}
	severity := map[string]any{"MinimumSeverity": "critical", "TagMode": "any"}
	return []savedStore{
		{
			name:    "pve",
			section: "Nodes",
			secrets: []string{"Password", "TokenValue"},
			base: func() any {
				return &PVEInstance{Name: "pve", Host: "https://pve.test:8006", TokenName: "root@pam!pulse", TokenValue: "token", MonitorVMs: true, Source: "script"}
			},
			save: func(c *ConfigPersistence, v any) error {
				return c.SaveNodesConfig([]PVEInstance{*v.(*PVEInstance)}, nil, nil)
			},
			load: nodes(func(n *NodesConfig) (any, error) { return firstOf(n.PVEInstances, nil) }),
			values: map[string]any{"Host": "https://other.test:8006", "GuestURL": "https://guest.test", "Source": "agent",
				"OutboundPolicy": "tenant-lan", "ClusterEndpoints[0].Host": "https://node.test:8006"},
		},
		{
			name:    "pbs",
			section: "Nodes",
			secrets: []string{"Password", "TokenValue"},
			base: func() any {
				return &PBSInstance{Name: "pbs", Host: "https://pbs.test:8007", TokenName: "root@pam!pulse", TokenValue: "token", MonitorDatastores: true, Source: "script"}
			},
			save: func(c *ConfigPersistence, v any) error {
				return c.SaveNodesConfig(nil, []PBSInstance{*v.(*PBSInstance)}, nil)
			},
			load: nodes(func(n *NodesConfig) (any, error) { return firstOf(n.PBSInstances, nil) }),
			values: map[string]any{"Host": "https://other.test:8007", "GuestURL": "https://guest.test", "Source": "agent",
				"OutboundPolicy": "tenant-lan"},
		},
		{
			name:    "pmg",
			section: "Nodes",
			secrets: []string{"Password"},
			base: func() any {
				return &PMGInstance{Name: "pmg", Host: "https://pmg.test:8006", User: "root@pam", MonitorMailStats: true, MonitoringConfigured: true}
			},
			save: func(c *ConfigPersistence, v any) error {
				return c.SaveNodesConfig(nil, nil, []PMGInstance{*v.(*PMGInstance)})
			},
			load:   nodes(func(n *NodesConfig) (any, error) { return firstOf(n.PMGInstances, nil) }),
			values: map[string]any{"Host": "https://other.test:8006", "GuestURL": "https://guest.test", "OutboundPolicy": "tenant-lan"},
		},
		{
			name:    "email",
			section: "Email",
			secrets: []string{"Password"},
			base:    func() any { return &notifications.EmailConfig{Enabled: true, SMTPHost: "smtp.test", SMTPPort: 587} },
			save:    func(c *ConfigPersistence, v any) error { return c.SaveEmailConfig(*v.(*notifications.EmailConfig)) },
			load:    func(c *ConfigPersistence) (any, error) { return c.LoadEmailConfig() },
			values:  severity,
		},
		{
			name:    "webhook",
			section: "Webhooks",
			secrets: []string{"URL", "Headers{}", "CustomFields{}", "SigningSecret"},
			base: func() any {
				return &notifications.WebhookConfig{ID: "hook", Name: "hook", URL: "https://hook.test", Method: "POST", Enabled: true, Service: "generic", TagFilter: []string{"prod"}}
			},
			save: func(c *ConfigPersistence, v any) error {
				return c.SaveWebhooks([]notifications.WebhookConfig{*v.(*notifications.WebhookConfig)})
			},
			load:   func(c *ConfigPersistence) (any, error) { return firstOf(c.LoadWebhooks()) },
			values: severity,
		},
		{
			name:    "apprise",
			section: "Apprise",
			secrets: []string{"Targets[0]", "APIKey", "ConfigKey"},
			base: func() any {
				return &notifications.AppriseConfig{Enabled: true, Mode: notifications.AppriseModeCLI, Targets: []string{"a://b"}, CLIPath: "apprise", TimeoutSeconds: 15}
			},
			save:    func(c *ConfigPersistence, v any) error { return c.SaveAppriseConfig(*v.(*notifications.AppriseConfig)) },
			load:    func(c *ConfigPersistence) (any, error) { return c.LoadAppriseConfig() },
			values:  map[string]any{"MinimumSeverity": "critical", "Mode": "http", "ServerURL": "https://apprise.test"},
			notKept: map[string]string{"CLIPath": "always the apprise command, so settings cannot name a program to run"},
		},
		{
			name:    "deadman",
			section: "DeadMan",
			secrets: []string{"PingURL"},
			base:    func() any { return &notifications.DeadManConfig{PingURL: "https://ping.test/a"} },
			save:    func(c *ConfigPersistence, v any) error { return c.SaveDeadManConfig(*v.(*notifications.DeadManConfig)) },
			load:    func(c *ConfigPersistence) (any, error) { return c.LoadDeadManConfig() },
			values:  map[string]any{"PingURL": "https://ping.test/b"},
		},
		{
			name:    "system",
			section: "System",
			base:    func() any { return DefaultSystemSettings() },
			save:    func(c *ConfigPersistence, v any) error { return c.SaveSystemSettings(*v.(*SystemSettings)) },
			load:    func(c *ConfigPersistence) (any, error) { return c.LoadSystemSettings() },
			values: map[string]any{"DiscoveryConfig.EnvironmentOverride": "native", "DiscoveryConfig.SubnetAllowlist[0]": "10.1.0.0/24",
				"DiscoveryConfig.SubnetBlocklist[0]": "10.2.0.0/24", "DiscoveryConfig.IPBlocklist[0]": "10.3.0.1"},
		},
		{
			name:    "sso",
			section: "SSO",
			secrets: []string{"Providers[0].OIDC.ClientSecret", "Providers[0].SAML.SPPrivateKey"},
			base: func() any {
				return &SSOConfig{DefaultProviderID: "p", Providers: []SSOProvider{
					{ID: "p", Name: "p", Type: SSOProviderTypeOIDC, Enabled: true, OIDC: &OIDCProviderConfig{IssuerURL: "https://idp.test", ClientID: "id", ClientSecret: "secret"}, SAML: &SAMLProviderConfig{}},
					{ID: "q", Name: "q", Type: SSOProviderTypeSAML, Enabled: true, SAML: &SAMLProviderConfig{IDPMetadataURL: "https://idp.test"}},
				}}
			},
			save:   func(c *ConfigPersistence, v any) error { return c.SaveSSOConfig(v.(*SSOConfig)) },
			load:   func(c *ConfigPersistence) (any, error) { return c.LoadSSOConfig() },
			values: map[string]any{"DefaultProviderID": "q", "Providers[0].Type": "saml"},
			notKept: map[string]string{
				"Providers[0].RuntimeManaged":      "providers from the environment are not saved",
				"Providers[0].OIDC.EnvOverrides{}": "describes the running process",
			},
		},
		{
			name:    "api token",
			section: "APITokens",
			secrets: []string{"Hash", "Metadata{}"},
			base: func() any {
				return &APITokenRecord{ID: "id", Name: "token", Hash: strings.Repeat("a", 64), CreatedAt: time.Unix(1700000000, 0).UTC(), Scopes: []string{ScopeMonitoringRead}}
			},
			save: func(c *ConfigPersistence, v any) error {
				return c.SaveAPITokens([]APITokenRecord{*v.(*APITokenRecord)})
			},
			load:   func(c *ConfigPersistence) (any, error) { return firstOf(c.LoadAPITokens()) },
			values: map[string]any{"Hash": strings.Repeat("b", 64), "Scopes[0]": ScopeSettingsWrite},
		},
		{
			name:    "AI",
			secrets: []string{"AnthropicAPIKey", "OllamaPassword", "OAuthRefreshToken"},
			base:    func() any { return NewDefaultAIConfig() },
			save:    func(c *ConfigPersistence, v any) error { return c.SaveAIConfig(*v.(*AIConfig)) },
			load:    func(c *ConfigPersistence) (any, error) { return c.LoadAIConfig() },
			values:  map[string]any{"OllamaKeepAlive": "10m"},
			notKept: map[string]string{
				"DataDir":                         "the directory it was loaded from",
				"PatrolEventTriggersEnabled":      "derived from the two trigger settings beside it",
				"PatrolAutopilotAcknowledgements": "signed evidence, covered by TestAIConfigPatrolAutopilot",
				"PatrolAutopilotRevocations":      "signed evidence",
				"PatrolAutopilotActivation":       "signed evidence",
			},
		},
		{
			name:    "truenas",
			secrets: []string{"APIKey", "Password"},
			base: func() any {
				return &TrueNASInstance{ID: "nas", Name: "nas", Host: "nas.test", APIKey: "key", UseHTTPS: true, Enabled: true, MonitorPools: true}
			},
			save: func(c *ConfigPersistence, v any) error {
				return c.SaveTrueNASConfig([]TrueNASInstance{*v.(*TrueNASInstance)})
			},
			load: func(c *ConfigPersistence) (any, error) { return firstOf(c.LoadTrueNASConfig()) },
		},
		{
			name:    "vmware",
			secrets: []string{"Password"},
			base: func() any {
				return &VMwareVCenterInstance{ID: "vc", Name: "vc", Host: "vc.test", Username: "u", Password: "p", Enabled: true, MonitorVMs: true}
			},
			save: func(c *ConfigPersistence, v any) error {
				return c.SaveVMwareConfig([]VMwareVCenterInstance{*v.(*VMwareVCenterInstance)})
			},
			load: func(c *ConfigPersistence) (any, error) { return firstOf(c.LoadVMwareConfig()) },
		},
		{
			name:    "relay",
			secrets: []string{"InstanceSecret", "IdentityPrivateKey"},
			base:    func() any { return relay.DefaultConfig() },
			save:    func(c *ConfigPersistence, v any) error { return c.SaveRelayConfig(*v.(*relay.Config)) },
			load:    func(c *ConfigPersistence) (any, error) { return c.LoadRelayConfig() },
		},
		{
			name:    "alerts",
			section: "Alerts",
			base:    func() any { c := alerts.DefaultAlertConfig(); return &c },
			save:    func(c *ConfigPersistence, v any) error { return c.SaveAlertConfig(*v.(*alerts.AlertConfig)) },
			load:    func(c *ConfigPersistence) (any, error) { return c.LoadAlertConfig() },
			values: map[string]any{
				"DockerDefaults.ServiceCritGapPct": 60, "DockerDefaults.StatePoweredOffSeverity": "critical",
			},
			notKept: map[string]string{
				"AlertHygieneDefaultsMigrated": "records that the save upgraded the settings",
				"MetricEvaluationWindows":      "keyed by known metrics; the key below is not one",
			},
		},
		{
			name:       "guest metadata",
			keepsGoing: true,
			section:    "GuestMetadata",
			base:       func() any { return &GuestMetadata{ID: "pve:node:100", Notes: []string{"note"}} },
			save: func(c *ConfigPersistence, v any) error {
				return NewGuestMetadataStore(c.DataDir(), nil).Set("pve:node:100", v.(*GuestMetadata))
			},
			load: func(c *ConfigPersistence) (any, error) {
				return NewGuestMetadataStore(c.DataDir(), nil).Get("pve:node:100"), nil
			},
			values:  map[string]any{"IgnoredMetrics[0]": "cpu"},
			notKept: map[string]string{"ID": "the store's own key is used"},
		},
		{
			name:       "docker metadata",
			keepsGoing: true,
			base:       func() any { return &DockerMetadata{ID: "host:container:1", Notes: []string{"note"}} },
			save: func(c *ConfigPersistence, v any) error {
				return NewDockerMetadataStore(c.DataDir(), nil).Set("host:container:1", v.(*DockerMetadata))
			},
			load: func(c *ConfigPersistence) (any, error) {
				return NewDockerMetadataStore(c.DataDir(), nil).Get("host:container:1"), nil
			},
			notKept: map[string]string{"ID": "the store's own key is used"},
		},
		{
			name: "organization",
			base: func() any { return &models.Organization{ID: "default", DisplayName: "Org"} },
			save: func(c *ConfigPersistence, v any) error {
				org := v.(*models.Organization)
				if saved, err := c.LoadOrganization(); err == nil {
					org.PersistenceVersion = saved.PersistenceVersion
				}
				return c.SaveOrganization(org)
			},
			notKept: map[string]string{"PersistenceVersion": "identifies each save"},
			load:    func(c *ConfigPersistence) (any, error) { return c.LoadOrganization() },
		},
	}
}

var timeType = reflect.TypeOf(time.Time{})

// leafPaths lists every field that holds a value, entering structs, pointers,
// and one element of each list and map.
func leafPaths(t reflect.Type, path string, out *[]string) {
	switch {
	case t == timeType:
	case t.Kind() == reflect.Pointer:
		leafPaths(t.Elem(), path, out)
		return
	case t.Kind() == reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if f := t.Field(i); f.IsExported() {
				leafPaths(f.Type, strings.TrimPrefix(path+"."+f.Name, "."), out)
			}
		}
		return
	case t.Kind() == reflect.Slice && t.Elem().Kind() != reflect.Uint8:
		leafPaths(t.Elem(), path+"[0]", out)
		return
	case t.Kind() == reflect.Map:
		leafPaths(t.Elem(), path+"{}", out)
		return
	}
	*out = append(*out, path)
}

const savedMapKey = "key"

// changeLeaf gives the field at path a value it did not have, creating what
// leads to it, and returns that value.
func changeLeaf(v reflect.Value, path string, given any) any {
	switch {
	case v.Type() == timeType:
		v.Set(reflect.ValueOf(time.Unix(1750000000, 0).UTC()))
		return v.Interface()
	case v.Kind() == reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		return changeLeaf(v.Elem(), path, given)
	case v.Kind() == reflect.Slice && strings.HasPrefix(path, "[0]"):
		if v.Len() == 0 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		}
		return changeLeaf(v.Index(0), path[3:], given)
	case v.Kind() == reflect.Map && strings.HasPrefix(path, "{}"):
		elem := reflect.New(v.Type().Elem()).Elem()
		got := changeLeaf(elem, path[2:], given)
		if v.IsNil() {
			v.Set(reflect.MakeMap(v.Type()))
		}
		v.SetMapIndex(reflect.ValueOf(savedMapKey).Convert(v.Type().Key()), elem)
		return got
	case v.Kind() == reflect.Struct:
		name, rest := splitLeaf(path)
		if name == "Clear" && given == nil && v.FieldByName(name).Float() > 0 {
			// An alert clears below the level that raised it.
			given = v.FieldByName(name).Float() - 1
		}
		return changeLeaf(v.FieldByName(name), rest, given)
	}
	if given != nil {
		v.Set(reflect.ValueOf(given).Convert(v.Type()))
		return v.Interface()
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString("changed")
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(v.Int() + 7)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(v.Uint() + 7)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(v.Float() + 7)
	case reflect.Slice:
		v.SetBytes([]byte("changed"))
	case reflect.Interface:
		v.Set(reflect.ValueOf("changed"))
	default:
		panic("no change known for " + v.Type().String())
	}
	return v.Interface()
}

func splitLeaf(path string) (name, rest string) {
	path = strings.TrimPrefix(path, ".")
	if i := strings.IndexAny(path, ".[{"); i >= 0 {
		return path[:i], path[i:]
	}
	return path, ""
}

// readLeaf returns the value at path, or nil when nothing leads there.
func readLeaf(v reflect.Value, path string) any {
	switch {
	case v.Type() == timeType:
		return v.Interface().(time.Time).UTC()
	case v.Kind() == reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		return readLeaf(v.Elem(), path)
	case v.Kind() == reflect.Slice && strings.HasPrefix(path, "[0]"):
		if v.Len() == 0 {
			return nil
		}
		return readLeaf(v.Index(0), path[3:])
	case v.Kind() == reflect.Map && strings.HasPrefix(path, "{}"):
		elem := v.MapIndex(reflect.ValueOf(savedMapKey).Convert(v.Type().Key()))
		if !elem.IsValid() {
			return nil
		}
		return readLeaf(elem, path[2:])
	case v.Kind() == reflect.Struct:
		name, rest := splitLeaf(path)
		return readLeaf(v.FieldByName(name), rest)
	}
	return v.Interface()
}

// Every field of every saved setting has to come back after a restart. Each is
// changed on its own, saved, and read by a fresh process, so a field added to a
// struct but lost by a hand-written copy, a tag or a migration fails here under
// its own name.
func TestEverySavedFieldSurvivesARestart(t *testing.T) {
	for _, store := range savedStores() {
		t.Run(store.name, func(t *testing.T) {
			var paths []string
			leafPaths(reflect.TypeOf(store.base()).Elem(), "", &paths)
			root := t.TempDir()
			for i, path := range paths {
				dir := filepath.Join(root, fmt.Sprint(i))
				if !store.keeps(path) {
					continue
				}
				value := store.base()
				want := changeLeaf(reflect.ValueOf(value), path, store.values[path])
				if err := store.save(NewConfigPersistence(dir), value); err != nil {
					t.Errorf("%s = %v: save: %v", path, want, err)
					continue
				}
				loaded, err := store.load(NewConfigPersistence(dir))
				if err != nil {
					t.Errorf("%s = %v: load: %v", path, want, err)
					continue
				}
				if got := readLeaf(reflect.ValueOf(loaded), path); !reflect.DeepEqual(got, want) {
					t.Errorf("%s: saved %v, loaded %v", path, want, got)
				}
			}
		})
	}
}

// Nobody but the owner may open the data directory, and no credential may be
// readable in it. Everything is saved twice, so backups are covered too.
func TestSavedConfigIsOwnerOnlyAndHidesSecrets(t *testing.T) {
	const secret = "https://secret.test/do-not-store-this-in-the-clear"
	dir := t.TempDir()

	for round := 0; round < 2; round++ {
		c := NewConfigPersistence(dir)
		for _, store := range savedStores() {
			value := store.base()
			for _, path := range store.secrets {
				changeLeaf(reflect.ValueOf(value), path, secret)
			}
			if err := store.save(c, value); err != nil {
				t.Fatalf("save %s: %v", store.name, err)
			}
		}
		now := time.Now()
		for name, err := range map[string]error{
			"chat":             c.SaveAIChatSession(&AIChatSession{ID: "s", Title: secret, CreatedAt: now, UpdatedAt: now}),
			"findings":         c.SaveAIFindings(map[string]*AIFindingRecord{"f": {ID: "f", Title: secret, DetectedAt: now, LastSeenAt: now}}),
			"patrol runs":      c.SavePatrolRunHistory([]PatrolRunRecord{{ID: "r", StartedAt: now, FindingsSummary: secret}}),
			"assistant usage":  c.SaveAIUsageHistory([]AIUsageEventRecord{{Timestamp: now, TargetID: secret}}),
			"agent profiles":   c.SaveAgentProfiles([]models.AgentProfile{{ID: "a", Name: "a", Config: map[string]any{"k": secret}}}),
			"profile versions": c.SaveAgentProfileVersions([]models.AgentProfileVersion{{ProfileID: "a", Version: 1, Config: map[string]any{"k": secret}}}),
		} {
			if err != nil {
				t.Fatalf("save %s: %v", name, err)
			}
		}
	}

	files := 0
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is open to other users: %v", entry.Name(), info.Mode().Perm())
		}
		if entry.IsDir() {
			return nil
		}
		files++
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), secret) {
			t.Errorf("%s holds a secret in clear text", entry.Name())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < len(savedStores()) {
		t.Fatalf("only %d files were saved", files)
	}
}

// A backup taken on one machine has to restore everything on another, which
// has a key of its own. Each setting is exported with every field set.
func TestExportRestoresEverySettingOnAnotherMachine(t *testing.T) {
	carried := map[string]bool{"Version": true, "ExportedAt": true}
	for _, store := range savedStores() {
		if store.section == "" {
			continue
		}
		carried[store.section] = true
		t.Run(store.name, func(t *testing.T) {
			value := store.base()
			var paths []string
			leafPaths(reflect.TypeOf(value).Elem(), "", &paths)
			for _, path := range paths {
				if store.keeps(path) {
					changeLeaf(reflect.ValueOf(value), path, store.values[path])
				}
			}
			source, target := NewConfigPersistence(t.TempDir()), NewConfigPersistence(t.TempDir())
			if err := store.save(source, value); err != nil {
				t.Fatal(err)
			}
			want, err := store.load(source)
			if err != nil {
				t.Fatal(err)
			}
			if reflect.DeepEqual(want, store.base()) {
				t.Fatal("nothing was changed, so a lost section would go unnoticed")
			}
			archive, err := source.ExportConfig("passphrase")
			if err != nil {
				t.Fatal(err)
			}
			if err := target.ImportConfig(archive, "passphrase"); err != nil {
				t.Fatal(err)
			}
			got, err := store.load(target)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("restored\n%+v\nwant\n%+v", got, want)
			}
		})
	}
	archive := reflect.TypeOf(ExportData{})
	for i := 0; i < archive.NumField(); i++ {
		if name := archive.Field(i).Name; !carried[name] && name != "AlertIntent" {
			t.Errorf("ExportData.%s has no saved store here, so nothing checks that it is restored", name)
		}
	}
}

// A settings file that is damaged or cannot be read must be reported. Taken for
// an empty one, the next save would replace what the user had.
func TestDamagedSettingsAreReportedNotEmptied(t *testing.T) {
	for _, store := range savedStores() {
		if store.keepsGoing {
			continue
		}
		for name, damage := range map[string]func(t *testing.T, path string){
			"cut short": func(t *testing.T, path string) {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Truncate(path, info.Size()/2); err != nil {
					t.Fatal(err)
				}
			},
			"unreadable": func(t *testing.T, path string) {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			},
		} {
			t.Run(store.name+"/"+name, func(t *testing.T) {
				dir := t.TempDir()
				if err := store.save(NewConfigPersistence(dir), store.base()); err != nil {
					t.Fatal(err)
				}
				damaged := 0
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if entry.IsDir() || entry.Name() == ".encryption.key" {
						continue
					}
					damage(t, filepath.Join(dir, entry.Name()))
					damaged++
				}
				if damaged == 0 {
					t.Fatal("nothing was saved")
				}
				got, err := store.load(NewConfigPersistence(dir))
				if aside, _ := filepath.Glob(filepath.Join(dir, "nodes.enc.corrupted-*")); len(aside) == 1 && name == "cut short" {
					return // connections are kept there, and Pulse starts without them
				}
				if err == nil || errors.Is(err, errNothingLoaded) {
					t.Errorf("loaded %+v (%v) without reporting the damage", got, err)
				}
			})
		}
	}
}
