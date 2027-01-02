package config

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gapMarker is part of every text value these tests save, so a file that holds
// any of them unencrypted is easy to recognise.
const gapMarker = "gap-secret"

var gapTime = time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)

// openGapPersistence opens dir the way a fresh start of Pulse does.
func openGapPersistence(t *testing.T, dir string) *ConfigPersistence {
	t.Helper()
	cp, err := newConfigPersistence(dir)
	require.NoError(t, err)
	return cp
}

func newGapDir(t *testing.T) string {
	t.Helper()
	// A real /etc/pulse key on the test machine must not become the key here.
	t.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(t.TempDir(), "none", ".encryption.key"))
	t.Setenv("PULSE_RELAY_ENABLED", "")
	t.Setenv("PULSE_RELAY_SERVER", "")
	return t.TempDir()
}

func replaceGapKey(t *testing.T, dir string) {
	t.Helper()
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".encryption.key"), []byte(key), 0o600))
}

// gapNotSettings lists the fields that are deliberately never saved. A field
// that stops being saved without being listed here fails the tests.
var gapNotSettings = map[string]bool{
	"SSOProvider.RuntimeManaged":      true, // comes from the environment
	"OIDCProviderConfig.EnvOverrides": true, // comes from the environment
	"AIConfig.DataDir":                true, // is where the file was
}

// fillGapValue sets every saved field below v to a distinct non-default value.
// On/off choices become true, and optional ones an explicit false, because
// unset usually means on.
func fillGapValue(v reflect.Value, name string) {
	if v.Type() == reflect.TypeOf(time.Time{}) {
		v.Set(reflect.ValueOf(gapTime))
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(gapMarker + "-" + name)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(10 + len(name)))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(10 + len(name)))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(len(name)) + 0.5)
	case reflect.Interface:
		v.Set(reflect.ValueOf(gapMarker + "-" + name))
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		if v.Type().Elem().Kind() != reflect.Bool {
			fillGapValue(v.Elem(), name)
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillGapValue(v.Index(0), name)
	case reflect.Map:
		value := reflect.New(v.Type().Elem()).Elem()
		fillGapValue(value, name)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(reflect.ValueOf(name).Convert(v.Type().Key()), value)
	case reflect.Struct:
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if field.IsExported() && !gapNotSettings[v.Type().Name()+"."+field.Name] {
				fillGapValue(v.Field(i), field.Name)
			}
		}
	}
}

func filledGap[T any](adjust func(*T)) T {
	var value T
	fillGapValue(reflect.ValueOf(&value).Elem(), "value")
	if adjust != nil {
		adjust(&value)
	}
	return value
}

// gapStore is one encrypted settings file with every field set.
type gapStore struct {
	file     string
	want     any
	save     func(*ConfigPersistence) error
	load     func(*ConfigPersistence) (any, error)
	readOnly func(*ConfigPersistence) (any, error)
}

func gapAny[T any](value T, err error) (any, error) { return value, err }

func gapStores() []gapStore {
	email := filledGap[notifications.EmailConfig](nil)
	webhooks := []notifications.WebhookConfig{filledGap(func(w *notifications.WebhookConfig) {
		w.TagMode, w.MinimumSeverity = "any", "critical"
	})}
	apprise := filledGap(func(a *notifications.AppriseConfig) {
		// The command is fixed by Pulse on purpose; everything else is a choice.
		a.Mode, a.CLIPath, a.MinimumSeverity = notifications.AppriseModeHTTP, "apprise", "critical"
	})
	deadMan := notifications.DeadManConfig{PingURL: "https://watch.example.com/" + gapMarker}
	trueNAS := []TrueNASInstance{filledGap[TrueNASInstance](nil), filledGap(func(i *TrueNASInstance) {
		i.ID, i.Enabled, i.UseHTTPS, i.InsecureSkipVerify = "second", false, false, false
		i.MonitorDatasets, i.MonitorPools, i.MonitorReplication = false, false, false
	})}
	vmware := []VMwareVCenterInstance{filledGap[VMwareVCenterInstance](nil), filledGap(func(i *VMwareVCenterInstance) {
		i.ID, i.Enabled, i.InsecureSkipVerify, i.MonitorHosts = "second", false, false, false
	})}
	sso := filledGap[SSOConfig](nil)
	sso.DefaultProviderID = sso.Providers[0].ID
	relayConfig := filledGap[relay.Config](nil)
	ai := filledGap(func(a *AIConfig) {
		a.OllamaKeepAlive, a.ControlLevel = "7m", ControlLevelReadOnly
		// Unattended-mode consent is a validated ledger with its own tests.
		a.PatrolAutopilotAcknowledgements, a.PatrolAutopilotRevocations, a.PatrolAutopilotActivation = nil, nil, nil
	})
	profiles := []models.AgentProfile{filledGap[models.AgentProfile](nil)}
	assignments := []models.AgentProfileAssignment{filledGap[models.AgentProfileAssignment](nil)}
	versions := []models.AgentProfileVersion{filledGap[models.AgentProfileVersion](nil)}
	deployments := []models.ProfileDeploymentStatus{filledGap[models.ProfileDeploymentStatus](nil)}
	checks := gapAvailabilityTargets()

	return []gapStore{
		{"email.enc", &email,
			func(c *ConfigPersistence) error { return c.SaveEmailConfig(email) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadEmailConfig()) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadEmailConfigReadOnly()) }},
		{"webhooks.enc", webhooks,
			func(c *ConfigPersistence) error { return c.SaveWebhooks(webhooks) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadWebhooks()) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadWebhooksReadOnly()) }},
		{"apprise.enc", &apprise,
			func(c *ConfigPersistence) error { return c.SaveAppriseConfig(apprise) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadAppriseConfig()) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadAppriseConfigReadOnly()) }},
		{"deadman.enc", &deadMan,
			func(c *ConfigPersistence) error { return c.SaveDeadManConfig(deadMan) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadDeadManConfig()) }, nil},
		{"truenas.enc", trueNAS,
			func(c *ConfigPersistence) error { return c.SaveTrueNASConfig(trueNAS) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadTrueNASConfig()) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadTrueNASConfigReadOnly()) }},
		{"vmware.enc", vmware,
			func(c *ConfigPersistence) error { return c.SaveVMwareConfig(vmware) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadVMwareConfig()) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadVMwareConfigReadOnly()) }},
		{"availability_targets.enc", checks,
			func(c *ConfigPersistence) error { return c.SaveAvailabilityTargets(checks) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadAvailabilityTargets()) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadAvailabilityTargetsReadOnly()) }},
		{"sso.enc", &sso,
			func(c *ConfigPersistence) error { return c.SaveSSOConfig(&sso) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadSSOConfig()) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadSSOConfigReadOnly()) }},
		{"relay.enc", &relayConfig,
			func(c *ConfigPersistence) error { return c.SaveRelayConfig(relayConfig) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadRelayConfig()) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadRelayConfigReadOnly()) }},
		{"ai.enc", &ai,
			func(c *ConfigPersistence) error { return c.SaveAIConfig(ai) },
			func(c *ConfigPersistence) (any, error) { return loadGapAI(c.LoadAIConfig()) },
			func(c *ConfigPersistence) (any, error) { return loadGapAI(c.LoadAIConfigReadOnly()) }},
		{"agent_profiles.json", profiles,
			func(c *ConfigPersistence) error { return c.SaveAgentProfiles(profiles) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadAgentProfiles()) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadAgentProfilesReadOnly()) }},
		{"agent_profile_assignments.json", assignments,
			func(c *ConfigPersistence) error { return c.SaveAgentProfileAssignments(assignments) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadAgentProfileAssignments()) }, nil},
		{"profile-versions.json", versions,
			func(c *ConfigPersistence) error { return c.SaveAgentProfileVersions(versions) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadAgentProfileVersions()) }, nil},
		{"profile-deployments.json", deployments,
			func(c *ConfigPersistence) error { return c.SaveProfileDeploymentStatus(deployments) },
			func(c *ConfigPersistence) (any, error) { return gapAny(c.LoadProfileDeploymentStatus()) }, nil},
	}
}

// loadGapAI drops the data directory, which is where the file was, not a setting.
func loadGapAI(settings *AIConfig, err error) (any, error) {
	if settings != nil {
		settings.DataDir = ""
	}
	return settings, err
}

// gapAvailabilityTargets has one check per kind of settings a check can carry,
// since a check only keeps the settings of its own protocol.
func gapAvailabilityTargets() []AvailabilityTarget {
	check := func(protocol AvailabilityProbeProtocol, adjust func(*AvailabilityTarget)) AvailabilityTarget {
		return filledGap(func(target *AvailabilityTarget) {
			target.ID, target.Protocol = string(protocol), protocol
			target.TargetKind = AvailabilityTargetRouter
			target.ProbeAgentID = ""
			target.ObservationLocationIDs = []string{AvailabilityObservationLocationLocal, AvailabilityAgentObservationLocationID("agent-1")}
			target.UDPMode, target.UDPRequest, target.UDPExpected = "", "", ""
			http, dns, push := target.HTTP, target.DNS, target.Push
			target.HTTP, target.DNS, target.Push = nil, nil, nil
			switch protocol {
			case AvailabilityProbeHTTP, AvailabilityProbeHTTPS:
				target.HTTP = http
				http.Method = AvailabilityHTTPMethodPOST
				http.Authentication.Type = AvailabilityHTTPAuthBasic
				http.Authentication.BearerToken = nil
			case AvailabilityProbeDNS:
				target.DNS = dns
				dns.RecordType, dns.Transport = "TXT", AvailabilityDNSTransportTCP
			case AvailabilityProbePush:
				target.Push = push
				push.ScheduleType, push.IntervalSeconds, push.CronExpression = AvailabilityPushScheduleCron, 0, "*/5 * * * *"
				target.Port, target.Path = 0, ""
				target.ObservationLocationIDs = []string{AvailabilityObservationLocationLocal}
			case AvailabilityProbeUDP:
				target.UDPMode = AvailabilityUDPOpenOrFiltered
				target.UDPRequest, target.UDPExpected = gapMarker+"-ask", gapMarker+"-answer"
			}
			if adjust != nil {
				adjust(target)
			}
		})
	}
	return []AvailabilityTarget{
		check(AvailabilityProbeHTTPS, nil),
		check(AvailabilityProbeHTTP, func(target *AvailabilityTarget) {
			token := gapMarker + "-bearer"
			target.HTTP.Method, target.HTTP.Body = AvailabilityHTTPMethodGET, nil
			target.HTTP.Authentication = AvailabilityHTTPAuthentication{Type: AvailabilityHTTPAuthBearer, BearerToken: &token}
			target.Enabled = false
		}),
		check(AvailabilityProbeDNS, nil),
		check(AvailabilityProbePush, nil),
		check(AvailabilityProbeUDP, nil),
		check(AvailabilityProbeTCP, nil),
	}
}

func readGapFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return data
}

// A setting that is dropped or changed on the way to disk only shows after a
// restart. Every field of every encrypted settings file must come back as it
// was saved, from a file nobody else can read and that shows none of it.
func TestGapEverySettingSurvivesRestartEncrypted(t *testing.T) {
	dir := newGapDir(t)
	openGapPersistence(t, dir) // the first start makes the key
	for _, store := range gapStores() {
		t.Run(store.file, func(t *testing.T) {
			// A file left readable by an older version or a manual copy must
			// not stay readable once credentials are saved to it.
			path := filepath.Join(dir, store.file)
			require.NoError(t, os.WriteFile(path, []byte("{}"), 0o644))
			require.NoError(t, store.save(openGapPersistence(t, dir)))

			info, err := os.Stat(path)
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
			assert.NotContains(t, string(readGapFile(t, dir, store.file)), gapMarker)

			got, err := store.load(openGapPersistence(t, dir))
			require.NoError(t, err)
			assert.Equal(t, store.want, got)
		})
	}
}

// Starting with the wrong encryption key must not cost anyone their settings:
// the load reports the problem, leaves the file as it was, and the settings
// are back once the right key is.
func TestGapWrongKeyLeavesSettingsRecoverable(t *testing.T) {
	dir := newGapDir(t)
	rightHandle := openGapPersistence(t, dir)
	stores := gapStores()
	before := make(map[string][]byte)
	for _, store := range stores {
		require.NoError(t, store.save(rightHandle), store.file)
		before[store.file] = readGapFile(t, dir, store.file)
	}
	rightKey := readGapFile(t, dir, ".encryption.key")

	replaceGapKey(t, dir)
	wrong := openGapPersistence(t, dir)
	for _, store := range stores {
		_, err := store.load(wrong)
		assert.Error(t, err, "%s: unreadable settings must not look like no settings", store.file)
		assert.Equal(t, before[store.file], readGapFile(t, dir, store.file), store.file)
	}

	require.NoError(t, os.WriteFile(filepath.Join(dir, ".encryption.key"), rightKey, 0o600))
	restored := openGapPersistence(t, dir)
	for _, store := range stores {
		got, err := store.load(restored)
		require.NoError(t, err, store.file)
		assert.Equal(t, store.want, got, store.file)
	}
}

// gapFailRenameFS fails to move files into place while fail says so, as a full
// or read-only disk does.
type gapFailRenameFS struct {
	FileSystem
	fail func(oldPath, newPath string) bool
}

func (fs gapFailRenameFS) Rename(oldPath, newPath string) error {
	if fs.fail(oldPath, newPath) {
		return errors.New("synthetic rename failure")
	}
	return fs.FileSystem.Rename(oldPath, newPath)
}

// A save that fails must say so and leave the previous settings, with no
// half-written copy of the credentials beside them.
func TestGapFailedSaveIsReportedAndKeepsPreviousSettings(t *testing.T) {
	dir := newGapDir(t)
	cp := openGapPersistence(t, dir)
	stores := gapStores()
	for _, store := range stores {
		require.NoError(t, store.save(cp), store.file)
	}
	system := filledGap(func(s *SystemSettings) { s.Theme = "dark" })
	require.NoError(t, cp.SaveSystemSettings(system))
	stores = append(stores, gapStore{file: "system.json",
		save: func(c *ConfigPersistence) error {
			changed := system
			changed.Theme = "light"
			return c.SaveSystemSettings(changed)
		}})

	cp.SetFileSystem(gapFailRenameFS{defaultFileSystem{}, func(string, string) bool { return true }})
	for _, store := range stores {
		before := readGapFile(t, dir, store.file)
		assert.Error(t, store.save(cp), "%s: a failed save must not look saved", store.file)
		assert.Equal(t, before, readGapFile(t, dir, store.file), store.file)
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, ".*.tmp"))
	require.NoError(t, err)
	assert.Empty(t, leftovers)
}

// Older versions kept these files as plain JSON. Looking at them must not
// write to the data directory; loading them for use must keep every value and
// encrypt the credentials.
func TestGapPlaintextSettingsAreKeptAndEncryptedOnUse(t *testing.T) {
	dir := newGapDir(t)
	cp := openGapPersistence(t, dir)
	for _, store := range gapStores() {
		t.Run(store.file, func(t *testing.T) {
			require.NoError(t, store.save(cp))
			plaintext, err := cp.crypto.Decrypt(readGapFile(t, dir, store.file))
			require.NoError(t, err)
			require.Contains(t, string(plaintext), gapMarker)
			require.NoError(t, os.WriteFile(filepath.Join(dir, store.file), plaintext, 0o600))

			if store.readOnly != nil {
				got, err := store.readOnly(cp)
				require.NoError(t, err)
				assert.Equal(t, store.want, got)
				assert.Equal(t, plaintext, readGapFile(t, dir, store.file), "a read-only load must not write")
			}

			got, err := store.load(cp)
			require.NoError(t, err)
			assert.Equal(t, store.want, got)
			assert.NotContains(t, string(readGapFile(t, dir, store.file)), gapMarker)

			got, err = store.load(openGapPersistence(t, dir))
			require.NoError(t, err)
			assert.Equal(t, store.want, got, "values must survive the encrypting rewrite")
		})
	}
}

// Every choice on the system settings pages must still be there after a
// restart, including options that default to on and were turned off.
func TestGapEverySystemSettingSurvivesRestart(t *testing.T) {
	dir := newGapDir(t)
	want := filledGap(func(s *SystemSettings) {
		s.DiscoveryConfig.EnvironmentOverride = "docker-host"
		// Pulse works this list out from the connections; it is not a choice.
		s.DiscoveryConfig.IPBlocklist = nil
	})
	require.NoError(t, openGapPersistence(t, dir).SaveSystemSettings(want))
	got, err := openGapPersistence(t, dir).LoadSystemSettings()
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, want, *got)
}

func gapNodes() NodesConfig {
	pve := filledGap(func(i *PVEInstance) {
		i.Host = "https://pve.lan:8006"
		endpoint, identity := &i.ClusterEndpoints[0], &i.ClusterNodeIdentities[0]
		endpoint.Host = "https://node.lan:8006"
		endpoint.NodeIdentity = identity.ID
		endpoint.NativeNodeID = identity.NativeNodeID
		endpoint.NodeName = identity.NativeName
	})
	pbs := filledGap(func(i *PBSInstance) { i.Host, i.Password = "https://pbs.lan:8007", "" })
	pmg := filledGap(func(i *PMGInstance) { i.Host, i.Password = "https://pmg.lan:8006", "" })
	passwordPBS, passwordPMG := pbs, pmg
	passwordPBS.Name, passwordPBS.TokenName, passwordPBS.TokenValue, passwordPBS.Password = "pbs-2", "", "", gapMarker
	passwordPMG.Name, passwordPMG.TokenName, passwordPMG.TokenValue, passwordPMG.Password = "pmg-2", "", "", gapMarker
	return NodesConfig{
		PVEInstances: []PVEInstance{pve},
		PBSInstances: []PBSInstance{pbs, passwordPBS},
		PMGInstances: []PMGInstance{pmg, passwordPMG},
	}
}

func saveGapNodes(cp *ConfigPersistence, nodes NodesConfig) error {
	return cp.SaveNodesConfig(nodes.PVEInstances, nodes.PBSInstances, nodes.PMGInstances)
}

// Loading connections normalizes and migrates them. None of that may change or
// drop a field of a connection that is already in the current form.
func TestGapEveryConnectionSettingSurvivesRestart(t *testing.T) {
	dir := newGapDir(t)
	want := gapNodes()
	require.NoError(t, saveGapNodes(openGapPersistence(t, dir), want))
	assert.NotContains(t, string(readGapFile(t, dir, "nodes.enc")), gapMarker)

	got, err := openGapPersistence(t, dir).LoadNodesConfig()
	require.NoError(t, err)
	assert.Equal(t, want, *got)
}

// Before per-provider keys, one key and address belonged to a named provider,
// or to the provider of the chosen model. An upgrade must hand them to that
// provider only, and keep them there after the next restart.
func TestGapLegacyAIKeyMovesToItsProvider(t *testing.T) {
	for name, tc := range map[string]struct {
		legacy map[string]any
		want   func(*AIConfig)
	}{
		"openai with address": {
			map[string]any{"provider": "OpenAI", "api_key": "k", "base_url": "https://llm.lan/v1"},
			func(c *AIConfig) { c.OpenAIAPIKey, c.OpenAIBaseURL = "k", "https://llm.lan/v1" }},
		"openrouter": {
			map[string]any{"provider": "openrouter", "api_key": "k"},
			func(c *AIConfig) { c.OpenRouterAPIKey = "k" }},
		"deepseek": {
			map[string]any{"provider": "deepseek", "api_key": "k"},
			func(c *AIConfig) { c.DeepSeekAPIKey = "k" }},
		"gemini": {
			map[string]any{"provider": "gemini", "api_key": "k"},
			func(c *AIConfig) { c.GeminiAPIKey = "k" }},
		"ollama address": {
			map[string]any{"provider": "ollama", "base_url": "http://ollama.lan:11434"},
			func(c *AIConfig) { c.OllamaBaseURL = "http://ollama.lan:11434" }},
		"provider taken from the model": {
			map[string]any{"model": "gemini:gemini-pro", "api_key": "k"},
			func(c *AIConfig) { c.Model, c.GeminiAPIKey = "gemini:gemini-pro", "k" }},
		"newer key wins": {
			map[string]any{"provider": "openai", "api_key": "old", "openai_api_key": "new"},
			func(c *AIConfig) { c.OpenAIAPIKey = "new" }},
	} {
		t.Run(name, func(t *testing.T) {
			dir := newGapDir(t)
			raw, err := json.Marshal(tc.legacy)
			require.NoError(t, err)
			cp := openGapPersistence(t, dir)
			sealed, err := cp.crypto.Encrypt(raw)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "ai.enc"), sealed, 0o600))

			credentials := func(c *AIConfig) [9]string {
				return [9]string{c.Model, c.AnthropicAPIKey, c.OpenAIAPIKey, c.OpenAIBaseURL, c.OpenRouterAPIKey,
					c.DeepSeekAPIKey, c.GeminiAPIKey, c.OllamaBaseURL, c.ZaiAPIKey}
			}
			want := NewDefaultAIConfig()
			tc.want(want)
			for _, pass := range []string{"upgrade", "restart"} {
				got, err := openGapPersistence(t, dir).LoadAIConfig()
				require.NoError(t, err, pass)
				assert.Equal(t, credentials(want), credentials(got), pass)
			}
		})
	}
}

func gapDuplicateClusters() (PVEInstance, PVEInstance) {
	disks, temperature := false, false
	first := PVEInstance{
		Name: "first", Host: "https://10.0.0.5:8006", ClusterName: "lab", IsCluster: true, MonitorBackups: true,
		ClusterEndpoints: []ClusterEndpoint{
			{NodeName: "n1", NodeIdentity: "lab-n1", Host: "https://10.0.0.5:8006"},
			{NodeName: "n2", NodeIdentity: "lab-n2", Host: "https://10.0.0.6:8006"},
		},
		ClusterNodeIdentities: []PVEClusterNodeIdentity{
			{ID: "lab-n1", NativeName: "n1"}, {ID: "lab-n2", NativeName: "n2", DisplayName: "Kept label"},
		},
	}
	second := PVEInstance{
		Name: "second", Host: "https://10.0.0.6:8006", ClusterName: "lab", IsCluster: true, MonitorBackups: true,
		TokenName: "pulse@pve!pulse", TokenValue: "secret", SSHPort: 2222, PhysicalDiskPollingMinutes: 45,
		MonitorPhysicalDisks: &disks, TemperatureMonitoringEnabled: &temperature, ExcludeNodes: []string{"n9"},
		ClusterEndpoints: []ClusterEndpoint{
			{NodeName: "N1", NodeIdentity: "lab-n1", Host: "https://10.0.0.5:8006", IPOverride: "192.168.1.5", GuestURL: "https://n1.example.com"},
			{NodeName: "n2", NodeIdentity: "lab-n2", Host: "https://10.0.0.6:8006"},
		},
		ClusterNodeIdentities: []PVEClusterNodeIdentity{
			{ID: "lab-n1", NativeName: "n1", NativeAliases: []string{"old-n1"}, DisplayName: "Rack top"},
			{ID: "lab-n2", NativeName: "n2", DisplayName: "Other label"},
		},
	}
	return first, second
}

// Two saved entries for one cluster are folded together on load. What the
// person had set only on the entry that goes away, such as a node's label or
// address, must move to the one that stays.
func TestGapFoldingDuplicateClusterKeepsWhatWasSetOnIt(t *testing.T) {
	dir := newGapDir(t)
	first, second := gapDuplicateClusters()
	require.NoError(t, openGapPersistence(t, dir).SaveNodesConfig([]PVEInstance{first, second}, nil, nil))

	_, err := openGapPersistence(t, dir).LoadNodesConfig()
	require.NoError(t, err)
	nodes, err := openGapPersistence(t, dir).LoadNodesConfig()
	require.NoError(t, err)
	require.Len(t, nodes.PVEInstances, 1)
	got := nodes.PVEInstances[0]

	id, label := PVEClusterNodePresentation(&got, "n1")
	assert.Equal(t, "lab-n1", id)
	assert.Equal(t, "Rack top", label)
	assert.Contains(t, PVEClusterNodeNativeAliases(&got, "n1"), "old-n1")
	_, label = PVEClusterNodePresentation(&got, "n2")
	assert.Equal(t, "Kept label", label, "a label already on the entry that stays wins")

	require.Len(t, got.ClusterEndpoints, 2)
	assert.Equal(t, "192.168.1.5", got.ClusterEndpoints[0].IPOverride)
	assert.Equal(t, "https://n1.example.com", got.ClusterEndpoints[0].GuestURL)
	assert.Equal(t, "secret", got.TokenValue)
	assert.Equal(t, 2222, got.SSHPort)
	assert.Equal(t, 45, got.PhysicalDiskPollingMinutes)
	assert.Equal(t, []string{"n9"}, got.ExcludeNodes)
	if assert.NotNil(t, got.MonitorPhysicalDisks) {
		assert.False(t, *got.MonitorPhysicalDisks)
	}
	if assert.NotNil(t, got.TemperatureMonitoringEnabled) {
		assert.False(t, *got.TemperatureMonitoringEnabled)
	}
}
