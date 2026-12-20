package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
)

func TestHandleListPBSBackupsReturnsArtifacts(t *testing.T) {
	state := models.NewState()
	backupTime := time.Date(2026, 5, 25, 1, 34, 25, 0, time.UTC)
	state.UpdatePBSBackups("pbs-main", []models.PBSBackup{
		{
			ID:         "pbs-main/main/minipc/ct/112/2026-05-25T01:34:25Z",
			Instance:   "pbs-main",
			Datastore:  "main",
			Namespace:  "minipc",
			BackupType: "ct",
			VMID:       "112",
			BackupTime: backupTime,
			Size:       8_589_934_592,
			Protected:  true,
			Verified:   true,
			Files:      []string{"index.json.blob", "root.pxar.didx"},
			Owner:      "backup@pbs",
		},
		{
			ID:         "pbs-main/main/delly/vm/101/2026-05-24T01:00:00Z",
			Instance:   "pbs-main",
			Datastore:  "main",
			Namespace:  "delly",
			BackupType: "vm",
			VMID:       "101",
			BackupTime: backupTime.Add(-24 * time.Hour),
			Size:       2_147_483_648,
			Verified:   true,
			Files:      []string{"index.json.blob", "drive-scsi0.img.fidx"},
		},
	})

	monitor := &monitoring.Monitor{}
	setUnexportedField(t, monitor, "state", state)

	router := &Router{monitor: monitor}
	req := httptest.NewRequest(http.MethodGet, "/api/backups/pbs?namespace=minipc", nil)
	rec := httptest.NewRecorder()

	router.handleListPBSBackups(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var response PBSBackupsResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if response.Meta.TotalBackups != 1 {
		t.Fatalf("expected one filtered backup, got %d", response.Meta.TotalBackups)
	}
	if len(response.Data.Backups) != 1 {
		t.Fatalf("expected one backup row, got %d", len(response.Data.Backups))
	}

	got := response.Data.Backups[0]
	if got.Namespace != "minipc" || got.VMID != "112" {
		t.Fatalf("unexpected backup row: %+v", got)
	}
	if got.Size != 8_589_934_592 || !got.Protected || !got.Verified {
		t.Fatalf("PBS artifact fields were not preserved: %+v", got)
	}
	if len(got.Files) != 2 {
		t.Fatalf("expected normalized file list, got %#v", got.Files)
	}
}

// The route reports the guest each snapshot belongs to, and says nothing when the
// evidence does not settle it, so the Backups table never works it out itself.
func TestHandleListPBSBackupsReportsAttributedGuest(t *testing.T) {
	backupTime := time.Date(2026, 5, 25, 1, 34, 25, 0, time.UTC)
	state := models.NewState()
	state.UpdateVMs([]models.VM{
		{ID: "home:pmx1:100", VMID: 100, Instance: "home", Node: "pmx1", Name: "docker1"},
		{ID: "hetzner:pmx1:100", VMID: 100, Instance: "hetzner", Node: "pmx1", Name: "docker1"},
		{ID: "home:pmx2:101", VMID: 101, Instance: "home", Node: "pmx2", Name: "web"},
	})
	state.UpdatePBSBackups("pbs-main", []models.PBSBackup{
		{ID: "unique", Instance: "pbs-main", Datastore: "main", BackupType: "vm", VMID: "101", BackupTime: backupTime, Files: []string{}},
		{ID: "tied", Instance: "pbs-main", Datastore: "main", BackupType: "vm", VMID: "100", BackupTime: backupTime, Comment: "docker1", Files: []string{}},
		{ID: "gone", Instance: "pbs-main", Datastore: "main", BackupType: "vm", VMID: "999", BackupTime: backupTime, Files: []string{}},
	})
	monitor := &monitoring.Monitor{}
	setUnexportedField(t, monitor, "state", state)
	router := &Router{monitor: monitor}

	for _, tc := range []struct {
		path string
		want map[string]string
	}{
		{path: "/api/backups/pbs", want: map[string]string{"unique": "home", "tied": "", "gone": ""}},
		{path: "/api/backups/pbs?vmid=101", want: map[string]string{"unique": "home"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.handleListPBSBackups(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			var body struct {
				Data struct {
					Backups []map[string]any `json:"backups"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Data.Backups) != len(tc.want) {
				t.Fatalf("rows = %d, want %d", len(body.Data.Backups), len(tc.want))
			}
			for _, row := range body.Data.Backups {
				id, _ := row["id"].(string)
				got, present := row["guestInstance"]
				if want := tc.want[id]; want == "" {
					if present {
						t.Errorf("%s reports guest %v, want the field omitted", id, got)
					}
				} else if got != want {
					t.Errorf("%s reports guest %v, want %s", id, got, want)
				}
			}
		})
	}
}

func TestHandleListPBSBackupsInitializesEmptyCollections(t *testing.T) {
	monitor := &monitoring.Monitor{}
	setUnexportedField(t, monitor, "state", models.NewState())

	router := &Router{monitor: monitor}
	req := httptest.NewRequest(http.MethodGet, "/api/backups/pbs", nil)
	rec := httptest.NewRecorder()

	router.handleListPBSBackups(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d: %s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var response PBSBackupsResponse
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Data.Backups == nil {
		t.Fatalf("expected empty PBS backups list to be encoded as []")
	}
	if response.Meta.TotalBackups != 0 {
		t.Fatalf("expected zero backups, got %d", response.Meta.TotalBackups)
	}
	if response.Meta.Collection != nil {
		t.Fatalf("expected nil collection status without attached monitor config, got %+v", response.Meta.Collection)
	}
}

func TestHandleListBackupCollectionStatusReflectsConfigAndRuntimeOverrides(t *testing.T) {
	cfg := &config.Config{
		EnableBackupPolling: true,
		PVEInstances: []config.PVEInstance{
			{Name: "pve-prod", MonitorBackups: true},
			{Name: "pve-lab", MonitorBackups: false},
			{Name: "pve-archive", MonitorBackups: false},
		},
		PBSInstances: []config.PBSInstance{
			{Name: "pbs-main", MonitorBackups: true, MonitorDatastores: true},
			{Name: "pbs-dr", MonitorBackups: false, MonitorDatastores: true},
			{Name: "pbs-cold", MonitorBackups: true, MonitorDatastores: false},
		},
	}

	monitor := &monitoring.Monitor{}
	setUnexportedField(t, monitor, "state", models.NewState())
	setUnexportedField(t, monitor, "config", cfg)
	router := &Router{monitor: monitor}

	// Unfiltered PVE response lists disabled PVE connections deterministically.
	pveRec := httptest.NewRecorder()
	router.handleListPVEBackups(pveRec, httptest.NewRequest(http.MethodGet, "/api/backups/pve", nil))
	if pveRec.Code != http.StatusOK {
		t.Fatalf("PVE status %d: %s", pveRec.Code, pveRec.Body.String())
	}
	var pveResp PVEBackupsResponse
	if err := json.NewDecoder(pveRec.Body).Decode(&pveResp); err != nil {
		t.Fatalf("decode PVE response: %v", err)
	}
	if pveResp.Meta.Collection == nil || !pveResp.Meta.Collection.PollingEnabled {
		t.Fatalf("expected PVE pollingEnabled=true, got %+v", pveResp.Meta.Collection)
	}
	if got := pveResp.Meta.Collection.DisabledConnections; len(got) != 2 ||
		got[0].Instance != "pve-archive" || got[0].Reason != monitoring.BackupCollectionDisabledReasonBackups ||
		got[1].Instance != "pve-lab" || got[1].Reason != monitoring.BackupCollectionDisabledReasonBackups {
		t.Fatalf("unexpected PVE disabled connections: %+v", got)
	}

	// Instance-filtered PVE request scopes disabled connections to that instance.
	pveFilteredRec := httptest.NewRecorder()
	router.handleListPVEBackups(pveFilteredRec, httptest.NewRequest(http.MethodGet, "/api/backups/pve?instance=PVE-PROD", nil))
	var pveFilteredResp PVEBackupsResponse
	if err := json.NewDecoder(pveFilteredRec.Body).Decode(&pveFilteredResp); err != nil {
		t.Fatalf("decode filtered PVE response: %v", err)
	}
	if pveFilteredResp.Meta.Collection == nil || len(pveFilteredResp.Meta.Collection.DisabledConnections) != 0 {
		t.Fatalf("expected no disabled connections for pve-prod, got %+v", pveFilteredResp.Meta.Collection)
	}

	// Unfiltered PBS response distinguishes backups_disabled and datastores_disabled.
	pbsRec := httptest.NewRecorder()
	router.handleListPBSBackups(pbsRec, httptest.NewRequest(http.MethodGet, "/api/backups/pbs", nil))
	if pbsRec.Code != http.StatusOK {
		t.Fatalf("PBS status %d: %s", pbsRec.Code, pbsRec.Body.String())
	}
	var pbsResp PBSBackupsResponse
	if err := json.NewDecoder(pbsRec.Body).Decode(&pbsResp); err != nil {
		t.Fatalf("decode PBS response: %v", err)
	}
	if pbsResp.Meta.Collection == nil || !pbsResp.Meta.Collection.PollingEnabled {
		t.Fatalf("expected PBS pollingEnabled=true, got %+v", pbsResp.Meta.Collection)
	}
	if got := pbsResp.Meta.Collection.DisabledConnections; len(got) != 2 ||
		got[0].Instance != "pbs-cold" || got[0].Reason != monitoring.BackupCollectionDisabledReasonDatastores ||
		got[1].Instance != "pbs-dr" || got[1].Reason != monitoring.BackupCollectionDisabledReasonBackups {
		t.Fatalf("unexpected PBS disabled connections: %+v", got)
	}

	// Runtime global backup polling override shadows static config immediately.
	monitor.SetBackupPollingEnabled(false)
	pbsOffRec := httptest.NewRecorder()
	router.handleListPBSBackups(pbsOffRec, httptest.NewRequest(http.MethodGet, "/api/backups/pbs?instance=pbs-dr", nil))
	var pbsOffResp PBSBackupsResponse
	if err := json.NewDecoder(pbsOffRec.Body).Decode(&pbsOffResp); err != nil {
		t.Fatalf("decode overridden PBS response: %v", err)
	}
	if pbsOffResp.Meta.Collection == nil || pbsOffResp.Meta.Collection.PollingEnabled {
		t.Fatalf("expected pollingEnabled=false after runtime override, got %+v", pbsOffResp.Meta.Collection)
	}
	if got := pbsOffResp.Meta.Collection.DisabledConnections; len(got) != 1 || got[0].Instance != "pbs-dr" {
		t.Fatalf("expected only pbs-dr in filtered response, got %+v", got)
	}
}
