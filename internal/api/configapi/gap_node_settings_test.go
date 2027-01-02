package configapi

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func gapNodeRequest(t *testing.T, h *ConfigHandlers, method, id, body string, want int) string {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/config/nodes/"+id, strings.NewReader(body))
	switch method {
	case http.MethodPut:
		h.HandleUpdateNode(rec, req)
	case http.MethodDelete:
		h.HandleDeleteNode(rec, req)
	default:
		h.HandleGetNodes(rec, req)
	}
	if rec.Code != want {
		t.Fatalf("%s %s = %d, want %d: %s", method, id, rec.Code, want, rec.Body)
	}
	return rec.Body.String()
}

func gapSavedNodes(t *testing.T, cfg *config.Config) *config.NodesConfig {
	t.Helper()
	saved, err := config.NewConfigPersistence(cfg.DataPath).LoadNodesConfig()
	if err != nil {
		t.Fatalf("reload connections: %v", err)
	}
	return saved
}

// gapNodeConfig has every user-editable option away from its default, so a
// setting that is dropped on save shows up.
func gapNodeConfig(t *testing.T) *config.Config {
	t.Helper()
	off := false
	return &config.Config{
		DataPath: t.TempDir(),
		PVEInstances: []config.PVEInstance{{
			Name: "pve", Host: "https://192.0.2.10:8006", GuestURL: "https://pve.example.test",
			User: "pulse@pve", TokenName: "pulse@pve!monitor", TokenValue: "SECRET-pve", Fingerprint: "AA:BB",
			VerifySSL: true, VerifySSLExplicit: true, MonitorVMs: true, MonitorBackups: true,
			MonitorPhysicalDisks: &off, PhysicalDiskPollingMinutes: 45, PhysicalDiskAgentOnly: true,
			TemperatureMonitoringEnabled: &off, ExcludeNodes: []string{"lab"}, Disabled: true,
		}},
		PBSInstances: []config.PBSInstance{{
			Name: "pbs", Host: "https://192.0.2.20:8007", GuestURL: "https://pbs.example.test",
			TokenName: "pulse@pbs!monitor", TokenValue: "SECRET-pbs", Fingerprint: "CC:DD",
			VerifySSL: true, VerifySSLExplicit: true, MonitorDatastores: true, MonitorVerifyJobs: true,
			VerificationExpected: &off, TemperatureMonitoringEnabled: &off,
			ExcludeDatastores: []string{"usb"}, Disabled: true,
		}},
		PMGInstances: []config.PMGInstance{{
			Name: "pmg", Host: "https://192.0.2.30:8006", GuestURL: "https://pmg.example.test",
			User: "pulse@pmg", Password: "SECRET-pmg", Fingerprint: "EE:FF", VerifySSL: true,
			MonitoringConfigured: true, MonitorQueues: true, TemperatureMonitoringEnabled: &off, Disabled: true,
		}},
	}
}

// Renaming a connection must not reset anything else about it: not the
// credentials, the paused state, nor what it collects.
func TestRenamingConnectionKeepsEveryOtherSetting(t *testing.T) {
	cfg := gapNodeConfig(t)
	h := newTestConfigHandlers(t, cfg)
	pve, pbs, pmg := cfg.PVEInstances[0].DeepCopy(), cfg.PBSInstances[0], cfg.PMGInstances[0]
	for _, id := range []string{"pve-0", "pbs-0", "pmg-0"} {
		gapNodeRequest(t, h, http.MethodPut, id, `{"name":"renamed"}`, http.StatusOK)
	}
	pve.Name, pbs.Name, pmg.Name = "renamed", "renamed", "renamed"

	saved := gapSavedNodes(t, cfg)
	if len(saved.PVEInstances) != 1 || len(saved.PBSInstances) != 1 || len(saved.PMGInstances) != 1 {
		t.Fatalf("saved connections = %+v", saved)
	}
	for _, tc := range []struct {
		name              string
		live, saved, want any
	}{
		{"PVE", cfg.PVEInstances[0], saved.PVEInstances[0], pve},
		{"PBS", cfg.PBSInstances[0], saved.PBSInstances[0], pbs},
		{"PMG", cfg.PMGInstances[0], saved.PMGInstances[0], pmg},
	} {
		if !reflect.DeepEqual(tc.live, tc.want) {
			t.Errorf("%s running settings changed\ngot  %+v\nwant %+v", tc.name, tc.live, tc.want)
		}
		if !reflect.DeepEqual(tc.saved, tc.want) {
			t.Errorf("%s saved settings changed\ngot  %+v\nwant %+v", tc.name, tc.saved, tc.want)
		}
	}
}

// The connections list must say a credential exists without sending it.
func TestConnectionListNeverContainsCredentials(t *testing.T) {
	cfg := gapNodeConfig(t)
	h := newTestConfigHandlers(t, cfg)
	list := gapNodeRequest(t, h, http.MethodGet, "", "", http.StatusOK)
	if strings.Contains(list, "SECRET-") {
		t.Fatalf("connections list contains a stored credential: %s", list)
	}
	for _, name := range []string{"pve", "pbs", "pmg"} {
		if !strings.Contains(list, `"name":"`+name+`"`) {
			t.Fatalf("connections list is missing %s: %s", name, list)
		}
	}
}

// A refused edit must change nothing, even when valid changes came with it.
func TestRefusedConnectionEditChangesNothing(t *testing.T) {
	for id, body := range map[string]string{
		"pve-0": `{"name":"changed","enabled":true,"guestURL":"","excludeNodes":["bad\nname"]}`,
		"pbs-0": `{"name":"changed","enabled":true,"guestURL":"","tokenName":"other@pbs!token"}`,
		"pmg-0": `{"name":"changed","enabled":true,"guestURL":"","host":"https://192.0.2.99:8006"}`,
	} {
		t.Run(id, func(t *testing.T) {
			cfg := gapNodeConfig(t)
			h := newTestConfigHandlers(t, cfg)
			pve, pbs, pmg := cfg.PVEInstances[0].DeepCopy(), cfg.PBSInstances[0], cfg.PMGInstances[0]
			gapNodeRequest(t, h, http.MethodPut, id, body, http.StatusBadRequest)
			if !reflect.DeepEqual(cfg.PVEInstances[0], pve) || !reflect.DeepEqual(cfg.PBSInstances[0], pbs) || !reflect.DeepEqual(cfg.PMGInstances[0], pmg) {
				t.Fatalf("refused edit changed a connection: %+v %+v %+v", cfg.PVEInstances[0], cfg.PBSInstances[0], cfg.PMGInstances[0])
			}
		})
	}
}

// Removing one connection must leave its neighbours in place after a restart.
func TestDeletingConnectionKeepsItsNeighbours(t *testing.T) {
	cfg := &config.Config{DataPath: t.TempDir()}
	for _, name := range []string{"a", "b", "c"} {
		cfg.PVEInstances = append(cfg.PVEInstances, config.PVEInstance{Name: "pve-" + name, Host: "https://pve-" + name + ".example.test:8006"})
		cfg.PBSInstances = append(cfg.PBSInstances, config.PBSInstance{Name: "pbs-" + name, Host: "https://pbs-" + name + ".example.test:8007"})
		cfg.PMGInstances = append(cfg.PMGInstances, config.PMGInstance{Name: "pmg-" + name, Host: "https://pmg-" + name + ".example.test:8006"})
	}
	h := newTestConfigHandlers(t, cfg)
	for _, id := range []string{"pve-1", "pbs-0", "pmg-2"} {
		gapNodeRequest(t, h, http.MethodDelete, id, "", http.StatusOK)
	}
	saved := gapSavedNodes(t, cfg)
	var names []string
	for _, pve := range saved.PVEInstances {
		names = append(names, pve.Name)
	}
	for _, pbs := range saved.PBSInstances {
		names = append(names, pbs.Name)
	}
	for _, pmg := range saved.PMGInstances {
		names = append(names, pmg.Name)
	}
	if got := strings.Join(names, " "); got != "pve-a pve-c pbs-b pbs-c pmg-a pmg-b" {
		t.Fatalf("saved connections after removing three = %q", got)
	}
}
