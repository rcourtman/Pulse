package configapi

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func renameConnection(t *testing.T, cfg *config.Config, nodeID, newName string, overrides ...string) (*config.GuestMetadataStore, []string) {
	t.Helper()
	h := newTestConfigHandlers(t, cfg)
	persistence := h.getPersistence(t.Context())
	alertConfig := alerts.AlertConfig{Enabled: true, Overrides: map[string]alerts.ThresholdConfig{}}
	for _, key := range overrides {
		alertConfig.Overrides[key] = alerts.ThresholdConfig{Disabled: true}
	}
	if err := persistence.SaveAlertConfig(alertConfig); err != nil {
		t.Fatal(err)
	}
	store := persistence.GetGuestMetadataStore()
	for id, url := range map[string]string{
		"pve:n1:100":   "https://wiki",
		"pve:n1:x:100": "https://not-a-guest-id",
		"pve2:n1:100":  "https://other",
	} {
		if err := store.Set(id, &config.GuestMetadata{CustomURL: url}); err != nil {
			t.Fatal(err)
		}
	}
	// A record with nothing a person entered must not win over a real one.
	if err := store.Set("home:n1:100", &config.GuestMetadata{LastKnownName: "wiki"}); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	h.HandleUpdateNode(rec, httptest.NewRequest(http.MethodPut, "/api/config/nodes/"+nodeID, strings.NewReader(`{"name":"`+newName+`"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("rename status %d: %s", rec.Code, rec.Body)
	}
	saved, err := persistence.LoadAlertConfig()
	if err != nil {
		t.Fatal(err)
	}
	keys := slices.Sorted(maps.Keys(saved.Overrides))
	return config.NewGuestMetadataStore(cfg.DataPath, nil), keys
}

func TestRenamingProxmoxConnectionKeepsGuestLinksAndAlertOverrides(t *testing.T) {
	cfg := &config.Config{DataPath: t.TempDir(), PVEInstances: []config.PVEInstance{
		{Name: "pve", Host: "https://10.0.0.1:8006", User: "root@pam", Password: "x"},
		{Name: "pve2", Host: "https://10.0.0.2:8006", User: "root@pam", Password: "x"},
	}}
	store, keys := renameConnection(t, cfg, "pve:pve", "home",
		"guest:pve:100", "pve:n1:101", "guest-disk:guest:pve:100/disk:root", "guest:pve2:100", "pbs-pve")

	want := []string{"guest-disk:guest:home:100/disk:root", "guest:home:100", "guest:pve2:100", "home:n1:101", "pbs-pve"}
	if !slices.Equal(keys, want) {
		t.Errorf("overrides = %v, want %v", keys, want)
	}
	if meta := store.Get("home:n1:100"); meta == nil || meta.CustomURL != "https://wiki" {
		t.Errorf("guest link did not follow the rename: %+v", meta)
	}
	if store.Get("pve:n1:100") != nil {
		t.Error("the old record is still there")
	}
	for id, url := range map[string]string{"pve2:n1:100": "https://other", "pve:n1:x:100": "https://not-a-guest-id"} {
		if meta := store.Get(id); meta == nil || meta.CustomURL != url {
			t.Errorf("unrelated record %s changed: %+v", id, meta)
		}
	}
}

func TestRenamingOneOfTwoSameNamedConnectionsLeavesRecordsAlone(t *testing.T) {
	cfg := &config.Config{DataPath: t.TempDir(), PVEInstances: []config.PVEInstance{
		{Name: "pve", Host: "https://10.0.0.1:8006", User: "root@pam", Password: "x"},
		{Name: "pve", Host: "https://10.0.0.2:8006", User: "root@pam", Password: "x"},
	}}
	store, keys := renameConnection(t, cfg, "pve:pve", "home", "guest:pve:100")
	if !slices.Equal(keys, []string{"guest:pve:100"}) || store.Get("pve:n1:100") == nil {
		t.Errorf("records that may belong to the other connection moved: %v", keys)
	}
}

func TestRenamingBackupServerKeepsItsAlertOverrides(t *testing.T) {
	cfg := &config.Config{DataPath: t.TempDir(), PBSInstances: []config.PBSInstance{
		{Name: "pve", Host: "https://10.0.0.3:8007", User: "root@pam", Password: "x"},
	}}
	store, keys := renameConnection(t, cfg, "pbs:pve", "home", "pbs-pve", "pbs-pve/main", "pbs-pve2", "guest:pve:100")
	if want := []string{"guest:pve:100", "pbs-home", "pbs-home/main", "pbs-pve2"}; !slices.Equal(keys, want) {
		t.Errorf("overrides = %v, want %v", keys, want)
	}
	if store.Get("pve:n1:100") == nil {
		t.Error("renaming a backup server moved guest records")
	}
}
