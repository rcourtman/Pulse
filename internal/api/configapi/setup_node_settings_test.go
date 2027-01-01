package configapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	internalauth "github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

func postSetupScriptURL(t *testing.T, h *ConfigHandlers, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/setup-script-url", strings.NewReader(body))
	req.Host = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	h.HandleSetupScriptURL(rec, req)
	return rec
}

func registerWithSettings(t *testing.T, h *ConfigHandlers, nodeType string, settings *setupNodeSettings) {
	t.Helper()
	const rawToken = "SETUP-TOKEN-WITH-SETTINGS"
	h.codeMutex.Lock()
	h.setupTokens[internalauth.HashAPIToken(rawToken)] = &SetupTokenRecord{
		ExpiresAt:       time.Now().Add(5 * time.Minute),
		NodeType:        nodeType,
		DesiredSettings: settings,
	}
	h.codeMutex.Unlock()

	port, realm := "8006", "pve"
	if nodeType == "pbs" {
		port, realm = "8007", "pbs"
	}
	body, err := json.Marshal(AutoRegisterRequest{
		Type:       nodeType,
		Host:       "https://node01.local:" + port,
		TokenID:    "pulse-monitor@" + realm + "!pulse-node01-local",
		TokenValue: "secret-token",
		ServerName: "node01.local",
		AuthToken:  rawToken,
		Source:     "script",
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.HandleAutoRegister(rec, httptest.NewRequest(http.MethodPost, "/api/auto-register", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
}

func newSetupSettingsHandler(t *testing.T) (*ConfigHandlers, *config.Config) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{DataPath: dir, ConfigPath: dir, FrontendPort: 8080, PublicURL: "https://pulse.example.com"}
	h := newTestConfigHandlers(t, cfg)
	stubHandlerAutoRegisterNetworkDeps(h)
	return h, cfg
}

func TestHandleSetupScriptURL_StoresNormalizedSettingsOnSetupToken(t *testing.T) {
	h, _ := newSetupSettingsHandler(t)
	rec := postSetupScriptURL(t, h, `{"type":"pve","host":"pve1.local","settings":{"guestURL":"https://pve.example.com","monitorBackups":false,"includeNodes":[" pve1 ","pve1"]}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	h.codeMutex.Lock()
	defer h.codeMutex.Unlock()
	for _, record := range h.setupTokens {
		got := record.DesiredSettings
		if got == nil || got.GuestURL != "https://pve.example.com" || got.MonitorBackups == nil || *got.MonitorBackups {
			t.Fatalf("settings = %+v", got)
		}
		if !reflect.DeepEqual(got.IncludeNodes, []string{"pve1"}) {
			t.Fatalf("includeNodes = %v", got.IncludeNodes)
		}
	}
}

func TestHandleSetupScriptURL_RejectsSettingsItCannotApply(t *testing.T) {
	for name, body := range map[string]string{
		"pbs choice on pve":     `{"type":"pve","host":"pve1.local","settings":{"monitorSyncJobs":false}}`,
		"pve choice on pbs":     `{"type":"pbs","host":"pbs1.local","settings":{"monitorVMs":false}}`,
		"credential":            `{"type":"pve","host":"pve1.local","settings":{"tokenValue":"x"}}`,
		"certificate trust":     `{"type":"pve","host":"pve1.local","settings":{"verifySSL":false}}`,
		"negative polling":      `{"type":"pve","host":"pve1.local","settings":{"physicalDiskPollingMinutes":-1}}`,
		"control char in names": `{"type":"pve","host":"pve1.local","settings":{"excludeNodes":["a\nb"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := newSetupSettingsHandler(t)
			if rec := postSetupScriptURL(t, h, body); rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
			}
			if len(h.setupTokens) != 0 {
				t.Fatal("a rejected request must not mint a setup token")
			}
		})
	}
}

func TestHandleAutoRegisterAppliesSetupTokenSettingsToNewPVE(t *testing.T) {
	h, cfg := newSetupSettingsHandler(t)
	off, minutes := false, 60
	registerWithSettings(t, h, "pve", &setupNodeSettings{
		GuestURL:                   "https://pve.example.com",
		MonitorContainers:          &off,
		MonitorPhysicalDisks:       &off,
		PhysicalDiskPollingMinutes: &minutes,
		ExcludeNodes:               []string{"pve3"},
	})
	got := cfg.PVEInstances[0]
	if got.GuestURL != "https://pve.example.com" || got.MonitorContainers || !got.MonitorVMs ||
		got.MonitorPhysicalDisks == nil || *got.MonitorPhysicalDisks || got.PhysicalDiskPollingMinutes != 60 ||
		!reflect.DeepEqual(got.ExcludeNodes, []string{"pve3"}) {
		t.Fatalf("instance = %+v", got)
	}
}

func TestHandleAutoRegisterAppliesSetupTokenSettingsToNewPBS(t *testing.T) {
	h, cfg := newSetupSettingsHandler(t)
	on, off := true, false
	registerWithSettings(t, h, "pbs", &setupNodeSettings{
		MonitorSyncJobs:      &off,
		MonitorGarbageJobs:   &on,
		VerificationExpected: &off,
		ExcludeDatastores:    []string{"scratch*"},
	})
	got := cfg.PBSInstances[0]
	if got.MonitorSyncJobs || !got.MonitorGarbageJobs || !got.MonitorVerifyJobs ||
		got.VerificationExpected == nil || *got.VerificationExpected ||
		!reflect.DeepEqual(got.ExcludeDatastores, []string{"scratch*"}) {
		t.Fatalf("instance = %+v", got)
	}
}

// The setup script sends no choices of its own. It must collect what adding the
// server in Settings collects, garbage collection included.
func TestHandleAutoRegisterMonitorsEveryPBSJobByDefault(t *testing.T) {
	h, cfg := newSetupSettingsHandler(t)
	registerWithSettings(t, h, "pbs", nil)
	got := cfg.PBSInstances[0]
	if !got.MonitorBackups || !got.MonitorDatastores || !got.MonitorSyncJobs || !got.MonitorVerifyJobs || !got.MonitorPruneJobs || !got.MonitorGarbageJobs {
		t.Fatalf("instance = %+v, want every collector on", got)
	}
}

func TestHandleAutoRegisterSettingsNeverChangeASavedConnection(t *testing.T) {
	h, cfg := newSetupSettingsHandler(t)
	cfg.PVEInstances = []config.PVEInstance{{
		Name: "saved", Host: "https://node01.local:8006", GuestURL: "https://saved.example.com",
		TokenName: "pulse-monitor@pve!pulse-node01-local", TokenValue: "old", MonitorVMs: true, MonitorBackups: true,
	}}
	off := false
	registerWithSettings(t, h, "pve", &setupNodeSettings{GuestURL: "https://new.example.com", MonitorBackups: &off})
	if len(cfg.PVEInstances) != 1 {
		t.Fatalf("instances = %d", len(cfg.PVEInstances))
	}
	if got := cfg.PVEInstances[0]; got.TokenValue != "secret-token" || got.GuestURL != "https://saved.example.com" || !got.MonitorBackups {
		t.Fatalf("instance = %+v", got)
	}
}

func TestHandleAddNodeKeepsExcludedDatastoresOnNewPBS(t *testing.T) {
	h, cfg := newSetupSettingsHandler(t)
	body := `{"type":"pbs","name":"pbs1","host":"https://pbs1.local:8007","tokenName":"pulse@pbs!t","tokenValue":"secret","excludeDatastores":["scratch*"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/config/nodes", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.HandleAddNode(rec, req)
	if len(cfg.PBSInstances) != 1 {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if got := cfg.PBSInstances[0].ExcludeDatastores; !reflect.DeepEqual(got, []string{"scratch*"}) {
		t.Fatalf("excludeDatastores = %v", got)
	}
}
