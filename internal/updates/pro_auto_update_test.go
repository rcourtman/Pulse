package updates

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestProAutoUpdate_ReconcilePendingStartup(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfg := &config.Config{DataPath: dir}
	m := NewManager(cfg)
	defer m.Close()

	statePath := m.proAutoUpdateStatePath()
	seed := ProAutoUpdateState{
		InstallID: "install-abc",
		Pending: &ProAutoUpdatePending{
			TargetVersion:   "6.10.0-beta.4",
			PreviousVersion: "6.10.0-beta.3",
			Channel:         "rc",
			StartedAt:       time.Now().UTC(),
		},
	}
	if err := saveProAutoUpdateState(statePath, seed); err != nil {
		t.Fatal(err)
	}

	// Startup mismatch (previous version still running) suppresses target version.
	m.reconcilePendingProAutoUpdateWithDeps(ProAutoUpdateDeps{
		IsPro: func() bool { return true },
		GetVersion: func() (*VersionInfo, error) {
			return &VersionInfo{Version: "6.10.0-beta.3"}, nil
		},
	})
	got, err := loadProAutoUpdateState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Pending != nil || got.SuppressedVersion != "6.10.0-beta.4" {
		t.Fatalf("expected mismatch to suppress 6.10.0-beta.4, got %+v", got)
	}

	// Matching version on restart confirms startup and clears suppression.
	seed.Pending.TargetVersion = "6.10.0-beta.5"
	seed.SuppressedVersion = "6.10.0-beta.4"
	if err := saveProAutoUpdateState(statePath, seed); err != nil {
		t.Fatal(err)
	}
	m.reconcilePendingProAutoUpdateWithDeps(ProAutoUpdateDeps{
		IsPro: func() bool { return true },
		GetVersion: func() (*VersionInfo, error) {
			return &VersionInfo{Version: "6.10.0-beta.5"}, nil
		},
	})
	got, err = loadProAutoUpdateState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Pending != nil || got.SuppressedVersion != "" {
		t.Fatalf("expected matching boot to confirm and clear suppression, got %+v", got)
	}
}

func TestProAutoUpdate_EnforcesConsentEnvVetoMajorUpgradeAndSuppression(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfg := &config.Config{
		DataPath:                 dir,
		UpdateChannel:            "rc",
		AutoUpdateEnabled:        true,
		AutoUpdatePreviewConsent: true,
		AutoUpdateProConsent:     false, // dormant Pro config!
	}
	m := NewManager(cfg)
	defer m.Close()
	m.SetProUpdateCredentialSource(func() (ProUpdateCredentials, bool) {
		return ProUpdateCredentials{
			LicenseServerURL:  "https://license.pulserelay.pro",
			InstallationToken: "tok",
		}, true
	})

	applyCalled := 0
	baseDeps := func(info *UpdateInfo, applyErr error) ProAutoUpdateDeps {
		return ProAutoUpdateDeps{
			Now:           func() time.Time { return time.Date(2026, 11, 30, 3, 15, 0, 0, time.Local) },
			IsPro:         func() bool { return true },
			IsEnvDisabled: func() bool { return false },
			GetVersion: func() (*VersionInfo, error) {
				return &VersionInfo{Version: "6.10.0-beta.3", DeploymentType: "systemd"}, nil
			},
			CheckForUpdate: func(context.Context, string) (*UpdateInfo, error) { return info, nil },
			ApplyUpdate: func(ctx context.Context, req ApplyUpdateRequest) error {
				applyCalled++
				if req.PreApplyCheck != nil {
					if err := req.PreApplyCheck(ctx, req.ExpectedVersion); err != nil {
						return err
					}
				}
				return applyErr
			},
		}
	}

	offer := &UpdateInfo{
		Available:     true,
		LatestVersion: "6.10.0-beta.4",
		DownloadURL:   "https://license.pulserelay.pro/v1/downloads/pulse-pro?version=6.10.0-beta.4",
	}

	// 1. Dormant Pro config (AutoUpdateProConsent=false) must NOT run.
	if err := m.runProAutoUpdateOnce(context.Background(), baseDeps(offer, nil)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if applyCalled != 0 {
		t.Fatalf("dormant Pro config must not apply updates, got %d calls", applyCalled)
	}

	// 2. Enable explicit Pro consent -> major upgrade must still be skipped.
	cfg.AutoUpdateProConsent = true
	majorOffer := &UpdateInfo{Available: true, LatestVersion: "7.0.0", DownloadURL: offer.DownloadURL, IsMajorUpgrade: true}
	if err := m.runProAutoUpdateOnce(context.Background(), baseDeps(majorOffer, nil)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if applyCalled != 0 {
		t.Fatalf("major upgrade must be skipped, got %d calls", applyCalled)
	}

	// 3. Consent revocation during download aborts inside PreApplyCheck with zero apply.
	depsRevoked := baseDeps(offer, nil)
	depsRevoked.ApplyUpdate = func(ctx context.Context, req ApplyUpdateRequest) error {
		config.Mu.Lock()
		cfg.AutoUpdateEnabled = false
		config.Mu.Unlock()
		return req.PreApplyCheck(ctx, req.ExpectedVersion)
	}
	if err := m.runProAutoUpdateOnce(context.Background(), depsRevoked); err == nil || !strings.Contains(err.Error(), "consent or channel changed") {
		t.Fatalf("expected consent-changed abort, got: %v", err)
	}

	// 4. Failed binary self-test suppresses the target version so a second run skips it.
	cfg.AutoUpdateEnabled = true
	applyCalled = 0
	badErr := errors.New("new binary failed pre-install validation: expected Pulse Pro edition")
	if err := m.runProAutoUpdateOnce(context.Background(), baseDeps(offer, badErr)); err == nil {
		t.Fatal("expected self-test error")
	}
	if applyCalled != 1 {
		t.Fatalf("expected 1 apply call, got %d", applyCalled)
	}
	// Subsequent run for same version must skip it.
	if err := m.runProAutoUpdateOnce(context.Background(), baseDeps(offer, nil)); err != nil {
		t.Fatalf("unexpected error on suppressed version: %v", err)
	}
	if applyCalled != 1 {
		t.Fatalf("suppressed version must not retry, got %d calls", applyCalled)
	}

	// 5. Drain timeout defers unattended update cleanly without suppressing the release.
	newerOffer := &UpdateInfo{Available: true, LatestVersion: "6.10.0-beta.5", DownloadURL: offer.DownloadURL}
	depsDrain := baseDeps(newerOffer, nil)
	depsDrain.DrainBeforeApply = func(context.Context) error { return context.DeadlineExceeded }
	if err := m.runProAutoUpdateOnce(context.Background(), depsDrain); err == nil || !strings.Contains(err.Error(), "did not drain") {
		t.Fatalf("expected drain deferral error, got: %v", err)
	}
	state, _ := loadProAutoUpdateState(m.proAutoUpdateStatePath())
	if state.SuppressedVersion == "6.10.0-beta.5" {
		t.Fatalf("drain deferral must not permanently suppress version: %+v", state)
	}
}

func TestProAutoUpdate_InstallDirLockAndOvernightSlot(t *testing.T) {
	t.Parallel()

	lockDir := t.TempDir()
	unlock, err := acquireInstallDirLock(lockDir)
	if err != nil {
		t.Fatalf("first lock acquisition failed: %v", err)
	}
	if _, err := acquireInstallDirLock(lockDir); err == nil || !strings.Contains(err.Error(), "holds the installation directory lock") {
		t.Fatalf("expected second lock acquisition to fail while held, got: %v", err)
	}
	unlock()
	unlock2, err := acquireInstallDirLock(lockDir)
	if err != nil {
		t.Fatalf("re-acquiring lock after release failed: %v", err)
	}
	unlock2()

	slot := proAutoUpdateSlotMinute("install-id-12345")
	if slot < 0 || slot >= proAutoUpdateWindowMinutes {
		t.Fatalf("slot out of bounds: %d", slot)
	}
	before := time.Date(2026, 11, 30, 1, 59, 0, 0, time.Local)
	if isWithinOvernightSlot(before, slot) {
		t.Fatal("01:59 must never be inside overnight window")
	}
	atSlot := time.Date(2026, 11, 30, 2, 0, 0, 0, time.Local).Add(time.Duration(slot) * time.Minute)
	if !isWithinOvernightSlot(atSlot, slot) {
		t.Fatalf("exact slot minute %v must be inside overnight window", atSlot)
	}
	after := time.Date(2026, 11, 30, 6, 0, 0, 0, time.Local)
	if isWithinOvernightSlot(after, slot) {
		t.Fatal("06:00 must be outside overnight window")
	}
}

func TestProAutoUpdate_AttemptIsRecordedBeforeItStarts(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{
		DataPath:             t.TempDir(),
		UpdateChannel:        "stable",
		AutoUpdateEnabled:    true,
		AutoUpdateProConsent: true,
	}
	m := NewManager(cfg)
	defer m.Close()
	m.SetProUpdateCredentialSource(func() (ProUpdateCredentials, bool) {
		return ProUpdateCredentials{LicenseServerURL: "https://license.pulserelay.pro", InstallationToken: "tok"}, true
	})

	var duringApply ProAutoUpdateState
	err := m.runProAutoUpdateOnce(context.Background(), ProAutoUpdateDeps{
		Now:           func() time.Time { return time.Date(2026, 11, 30, 3, 15, 0, 0, time.Local) },
		IsPro:         func() bool { return true },
		IsEnvDisabled: func() bool { return false },
		GetVersion: func() (*VersionInfo, error) {
			return &VersionInfo{Version: "6.10.0", DeploymentType: "systemd"}, nil
		},
		CheckForUpdate: func(context.Context, string) (*UpdateInfo, error) {
			return &UpdateInfo{Available: true, LatestVersion: "6.11.0", DownloadURL: "https://license.pulserelay.pro/v1/downloads/pulse-pro"}, nil
		},
		// What a process killed during the download would leave on disk.
		ApplyUpdate: func(context.Context, ApplyUpdateRequest) error {
			var loadErr error
			duringApply, loadErr = loadProAutoUpdateState(m.proAutoUpdateStatePath())
			if loadErr != nil {
				t.Errorf("load state during apply: %v", loadErr)
			}
			return errors.New("failed to apply update: no space left on device")
		},
	})
	if err == nil {
		t.Fatal("expected the apply error")
	}
	if duringApply.LastAttemptDate != "2026-11-30" {
		t.Fatalf("attempt date during apply = %q; a killed process would retry all night", duringApply.LastAttemptDate)
	}
	state, err := loadProAutoUpdateState(m.proAutoUpdateStatePath())
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	if state.SuppressedVersion != "" {
		t.Fatalf("a full disk suppressed version %s", state.SuppressedVersion)
	}
}

func TestProAutoUpdate_DoesNotReinstallAVersionTheUserRolledBackFrom(t *testing.T) {
	t.Setenv("PULSE_ALLOW_DOCKER_UPDATES", "true")
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	t.Setenv("PULSE_INSTALL_DIR", t.TempDir())
	withBuildVersion(t, "6.11.0")

	m := NewManager(&config.Config{
		DataPath:             dataDir,
		UpdateChannel:        "stable",
		AutoUpdateEnabled:    true,
		AutoUpdateProConsent: true,
	})
	defer m.Close()
	m.SetProUpdateCredentialSource(func() (ProUpdateCredentials, bool) {
		return ProUpdateCredentials{LicenseServerURL: "https://license.pulserelay.pro", InstallationToken: "tok"}, true
	})
	history, err := NewUpdateHistory(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	m.SetHistory(history)

	// The overnight update to 6.11.0 landed, and the user then rolled it back.
	backupDir := filepath.Join(dataDir, "backup-20261130-031500")
	useFakeServerBinary(t, m, backupDir, "6.10.0")
	eventID, err := history.CreateEntry(context.Background(), UpdateHistoryEntry{
		Action: "update", Status: StatusSuccess, VersionFrom: "6.10.0", VersionTo: "6.11.0", BackupPath: backupDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.RollbackToBackup(context.Background(), RollbackRequest{EventID: eventID}); err != nil {
		t.Fatalf("RollbackToBackup: %v", err)
	}

	// The restarted server reads its history back from disk.
	history, err = NewUpdateHistory(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	m.SetHistory(history)

	var applied []string
	night := func(day int, offered string) {
		t.Helper()
		if err := m.runProAutoUpdateOnce(context.Background(), ProAutoUpdateDeps{
			Now:   func() time.Time { return time.Date(2026, 12, day, 3, 15, 0, 0, time.Local) },
			IsPro: func() bool { return true },
			GetVersion: func() (*VersionInfo, error) {
				return &VersionInfo{Version: "6.10.0", DeploymentType: "systemd"}, nil
			},
			CheckForUpdate: func(context.Context, string) (*UpdateInfo, error) {
				return &UpdateInfo{Available: true, LatestVersion: offered, DownloadURL: "https://license.pulserelay.pro/v1/downloads/pulse-pro"}, nil
			},
			ApplyUpdate: func(_ context.Context, req ApplyUpdateRequest) error {
				applied = append(applied, req.ExpectedVersion)
				return nil
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	night(1, "6.11.0")
	if len(applied) != 0 {
		t.Fatalf("overnight update reinstalled %v right after the user rolled it back", applied)
	}
	night(2, "6.11.1")
	if len(applied) != 1 || applied[0] != "6.11.1" {
		t.Fatalf("applied %v, want the newer release 6.11.1", applied)
	}
}

func TestProAutoUpdate_RefusedLicenceIsCheckedOncePerNight(t *testing.T) {
	withBuildVersion(t, "6.10.0")
	setRetrySettingsForTest(t, 1, time.Millisecond, time.Millisecond)

	for _, tc := range []struct {
		status int
		want   int32
	}{
		{http.StatusForbidden, 1},
		{http.StatusBadGateway, 2}, // An outage is worth another try.
	} {
		var requests atomic.Int32
		broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			w.WriteHeader(tc.status)
		}))
		defer broker.Close()

		m := NewManager(&config.Config{
			DataPath:             t.TempDir(),
			UpdateChannel:        "stable",
			AutoUpdateEnabled:    true,
			AutoUpdateProConsent: true,
		})
		defer m.Close()
		m.SetProUpdateCredentialSource(func() (ProUpdateCredentials, bool) {
			return ProUpdateCredentials{LicenseServerURL: broker.URL, InstallationToken: "tok"}, true
		})
		if err := saveProAutoUpdateState(m.proAutoUpdateStatePath(), ProAutoUpdateState{InstallID: "install-abc"}); err != nil {
			t.Fatal(err)
		}

		now := time.Date(2026, 11, 30, 2, 0, 0, 0, time.Local).
			Add(time.Duration(proAutoUpdateSlotMinute("install-abc")) * time.Minute)
		info := &VersionInfo{Version: "6.10.0", DeploymentType: "systemd"}
		current, err := ParseVersion(info.Version)
		if err != nil {
			t.Fatal(err)
		}
		deps := ProAutoUpdateDeps{
			Now:        func() time.Time { return now },
			IsPro:      func() bool { return true },
			GetVersion: func() (*VersionInfo, error) { return info, nil },
			CheckForUpdate: func(ctx context.Context, channel string) (*UpdateInfo, error) {
				return m.checkProUpdates(ctx, channel, info, current)
			},
		}
		m.maybeRunProAutoUpdate(context.Background(), deps)
		now = now.Add(time.Minute)
		m.maybeRunProAutoUpdate(context.Background(), deps)
		if got := requests.Load(); got != tc.want {
			t.Errorf("status %d: %d licence server requests in two minutes, want %d", tc.status, got, tc.want)
		}
	}
}
