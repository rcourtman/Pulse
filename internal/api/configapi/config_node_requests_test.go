package configapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func sendNodeRequest(t *testing.T, h *ConfigHandlers, method, path string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	rec := httptest.NewRecorder()
	switch method {
	case http.MethodPost:
		h.HandleAddNode(rec, req)
	case http.MethodPut:
		h.HandleUpdateNode(rec, req)
	case http.MethodDelete:
		h.HandleDeleteNode(rec, req)
	default:
		t.Fatalf("unsupported method %s", method)
	}
	return rec
}

func TestNormalizeNodeHostScheme(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"HTTPS://pve.local":       "https://pve.local:8006",
		"Http://pve.local:81":     "http://pve.local:81",
		"pve.local":               "https://pve.local:8006",
		"https://pve.local:65535": "https://pve.local:65535",
	} {
		if got, err := normalizeNodeHost(raw, "pve"); err != nil || got != want {
			t.Errorf("normalizeNodeHost(%q) = %q, %v, want %q", raw, got, err, want)
		}
	}
	for raw, want := range map[string]error{
		"ftp://pve.local":         errInvalidNodeScheme,
		"https://pve.local:99999": errInvalidNodePort,
		"https://pve.local:0":     errInvalidNodePort,
	} {
		if got, err := normalizeNodeHost(raw, "pve"); !errors.Is(err, want) {
			t.Errorf("normalizeNodeHost(%q) = %q, %v, want error %v", raw, got, err, want)
		}
	}
}

func TestNodeIDWithTrailingTextIsNotAnotherNode(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir(), PVEInstances: []config.PVEInstance{
		{Name: "a", Host: "https://a.local:8006", TokenName: "root@pam!p", TokenValue: "s"},
	}}
	h := newTestConfigHandlers(t, cfg)
	for _, id := range []string{"pve-0x", "pve-0/junk", "pve-+0", "pve--0"} {
		if rec := sendNodeRequest(t, h, http.MethodDelete, "/api/config/nodes/"+id, nil); rec.Code == http.StatusOK {
			t.Errorf("DELETE %s = 200", id)
		}
		if rec := sendNodeRequest(t, h, http.MethodPut, "/api/config/nodes/"+id, map[string]any{"name": "changed"}); rec.Code == http.StatusOK {
			t.Errorf("PUT %s = 200", id)
		}
	}
	if len(cfg.PVEInstances) != 1 || cfg.PVEInstances[0].Name != "a" {
		t.Fatalf("instances = %+v", cfg.PVEInstances)
	}
}

func TestNodeNamesStayUniquePerType(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir(), PBSInstances: []config.PBSInstance{
		{Name: "backup", Host: "https://10.9.0.1:8007", TokenName: "a@pbs!p", TokenValue: "s"},
	}, PMGInstances: []config.PMGInstance{
		{Name: "mail", Host: "https://10.9.0.1:8006", TokenName: "a@pmg!p", TokenValue: "s"},
		{Name: "mail (10.9.0.1)", Host: "https://10.9.0.1:8106", TokenName: "a@pmg!p", TokenValue: "s"},
		{Name: "other", Host: "https://10.9.0.1:8206", TokenName: "a@pmg!p", TokenValue: "s"},
	}}
	h := newTestConfigHandlers(t, cfg)

	if rec := sendNodeRequest(t, h, http.MethodPut, "/api/config/nodes/pmg-2", map[string]any{"name": "mail"}); rec.Code != http.StatusOK {
		t.Fatalf("rename = %d: %s", rec.Code, rec.Body)
	}
	if got, want := cfg.PMGInstances[2].Name, "mail (10.9.0.1:8206)"; got != want {
		t.Errorf("renamed to %q, want %q", got, want)
	}
	// Sending back an unchanged name never alters it.
	if rec := sendNodeRequest(t, h, http.MethodPut, "/api/config/nodes/pmg-0", map[string]any{"name": "mail"}); rec.Code != http.StatusOK || cfg.PMGInstances[0].Name != "mail" {
		t.Errorf("unchanged name = %d, %q", rec.Code, cfg.PMGInstances[0].Name)
	}
	if got, want := uniqueNodeName("n", "https://h:1", []string{"N", "n (h)", "n (h:1)"}), "n (h:1) 2"; got != want {
		t.Errorf("uniqueNodeName = %q, want %q", got, want)
	}
}

func TestNodeBlankNameIsNotSaved(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir(), PBSInstances: []config.PBSInstance{
		{Name: "backup", Host: "https://10.9.0.1:8007", TokenName: "a@pbs!p", TokenValue: "s"},
	}}
	h := newTestConfigHandlers(t, cfg)
	if rec := sendNodeRequest(t, h, http.MethodPost, "/api/config/nodes", map[string]any{
		"type": "pbs", "name": "  ", "host": "10.9.0.2", "tokenName": "a@pbs!p", "tokenValue": "s",
	}); rec.Code != http.StatusBadRequest {
		t.Errorf("add with blank name = %d", rec.Code)
	}
	if rec := sendNodeRequest(t, h, http.MethodPut, "/api/config/nodes/pbs-0", map[string]any{"name": "  "}); rec.Code != http.StatusOK {
		t.Errorf("update = %d", rec.Code)
	}
	if cfg.PBSInstances[0].Name != "backup" {
		t.Errorf("name = %q", cfg.PBSInstances[0].Name)
	}
}

func TestAddNodeHonoursEnabled(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir()}
	h := newTestConfigHandlers(t, cfg)
	rec := sendNodeRequest(t, h, http.MethodPost, "/api/config/nodes", map[string]any{
		"type": "pmg", "name": "mail", "host": "127.0.0.1:1", "tokenName": "a@pmg!p", "tokenValue": "s", "enabled": false,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("add = %d: %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	if !cfg.PMGInstances[0].Disabled {
		t.Error("connection added with enabled=false is enabled")
	}
}

func TestPasswordOnlyUpdateKeepsSavedUser(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir(), PBSInstances: []config.PBSInstance{
		{Name: "a", Host: "https://10.9.0.1:8007", User: "backup@pbs", Password: "old"},
		{Name: "b", Host: "https://10.9.0.2:8007", TokenName: "a@pbs!p", TokenValue: "keep"},
	}}
	h := newTestConfigHandlers(t, cfg)
	if rec := sendNodeRequest(t, h, http.MethodPut, "/api/config/nodes/pbs-0", map[string]any{"password": "new"}); rec.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", rec.Code, rec.Body)
	}
	if got := cfg.PBSInstances[0]; got.User != "backup@pbs" || got.Password != "new" {
		t.Errorf("user %q password %q", got.User, got.Password)
	}
	if rec := sendNodeRequest(t, h, http.MethodPut, "/api/config/nodes/pbs-1", map[string]any{"password": "new"}); rec.Code != http.StatusBadRequest {
		t.Errorf("password without any user = %d", rec.Code)
	}
	if cfg.PBSInstances[1].TokenValue != "keep" {
		t.Error("refused update dropped the saved token")
	}
}

func TestPhysicalDiskPollingMinutesRange(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{DataPath: t.TempDir(), PVEInstances: []config.PVEInstance{
		{Name: "a", Host: "https://a.local:8006", TokenName: "root@pam!p", TokenValue: "s", PhysicalDiskPollingMinutes: 30},
	}}
	h := newTestConfigHandlers(t, cfg)
	for _, minutes := range []int{-1, 10081} {
		if rec := sendNodeRequest(t, h, http.MethodPut, "/api/config/nodes/pve-0", map[string]any{"physicalDiskPollingMinutes": minutes}); rec.Code != http.StatusBadRequest {
			t.Errorf("%d minutes = %d", minutes, rec.Code)
		}
	}
	if got := cfg.PVEInstances[0].PhysicalDiskPollingMinutes; got != 30 {
		t.Errorf("saved %d", got)
	}
	if rec := sendNodeRequest(t, h, http.MethodPut, "/api/config/nodes/pve-0", map[string]any{"physicalDiskPollingMinutes": 0}); rec.Code != http.StatusOK || cfg.PVEInstances[0].PhysicalDiskPollingMinutes != 0 {
		t.Errorf("0 minutes = %d, saved %d", rec.Code, cfg.PVEInstances[0].PhysicalDiskPollingMinutes)
	}
}

func TestImportAcceptsArchiveLargerThanOneMegabyte(t *testing.T) {
	t.Parallel()
	h := newTestConfigHandlers(t, &config.Config{DataPath: t.TempDir()})
	send := func(size int) *httptest.ResponseRecorder {
		body := `{"passphrase":"a long enough passphrase","data":"` + strings.Repeat("A", size) + `"}`
		rec := httptest.NewRecorder()
		h.HandleImportConfig(rec, httptest.NewRequest(http.MethodPost, "/api/config/import", strings.NewReader(body)))
		return rec
	}
	// Not a real archive, so it is refused, but only after it was read whole.
	if rec := send(2 << 20); strings.Contains(rec.Body.String(), "Invalid request body") || rec.Code == http.StatusRequestEntityTooLarge {
		t.Errorf("2 MB archive = %d: %s", rec.Code, rec.Body)
	}
	if rec := send(maxConfigImportBytes); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized archive = %d: %s", rec.Code, rec.Body)
	}
}

func TestConnectionsChangedTogetherAreAllKept(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := &config.Config{DataPath: dir}
	h := newTestConfigHandlers(t, cfg)
	const perType = 6
	var wg sync.WaitGroup
	for i := range perType {
		for nodeType, realm := range map[string]string{"pve": "pam", "pbs": "pbs", "pmg": "pmg"} {
			wg.Go(func() {
				// "test-" names are not looked up as cluster members.
				rec := sendNodeRequest(t, h, http.MethodPost, "/api/config/nodes", map[string]any{
					"type": nodeType, "name": "test-box", "host": fmt.Sprintf("127.0.0.1:%d", 9000+i),
					"tokenName": "root@" + realm + "!p", "tokenValue": "s",
				})
				if rec.Code != http.StatusCreated {
					t.Errorf("add %s %d = %d: %s", nodeType, i, rec.Code, rec.Body)
				}
			})
		}
	}
	wg.Wait()
	check := func(want int) {
		t.Helper()
		saved, err := config.NewConfigPersistence(dir).LoadNodesConfig()
		if err != nil {
			t.Fatal(err)
		}
		if a, b, c := len(saved.PVEInstances), len(saved.PBSInstances), len(saved.PMGInstances); a != want || b != want || c != want {
			t.Errorf("saved %d PVE, %d PBS, %d PMG, want %d of each", a, b, c, want)
		}
		if a, b, c := len(cfg.PVEInstances), len(cfg.PBSInstances), len(cfg.PMGInstances); a != want || b != want || c != want {
			t.Errorf("in use %d PVE, %d PBS, %d PMG, want %d of each", a, b, c, want)
		}
	}
	check(perType)

	for range perType - 1 {
		for _, nodeType := range []string{"pve", "pbs", "pmg"} {
			wg.Go(func() {
				if rec := sendNodeRequest(t, h, http.MethodDelete, "/api/config/nodes/"+nodeType+"-0", nil); rec.Code != http.StatusOK {
					t.Errorf("delete %s = %d: %s", nodeType, rec.Code, rec.Body)
				}
			})
		}
	}
	wg.Wait()
	check(1)
}
