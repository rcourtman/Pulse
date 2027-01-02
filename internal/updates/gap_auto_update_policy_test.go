package updates

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// unattendedRig drives the nightly Pulse Pro updater the way its scheduler
// does: one tick at a chosen time, against state kept on disk.
type unattendedRig struct {
	cfg        *config.Config
	manager    *Manager
	licensed   bool
	envVeto    bool
	pro        bool
	running    VersionInfo
	offer      string
	duringLoad func() // runs while the archive downloads, before the final check
	installed  []ApplyUpdateRequest
	applyErr   error
}

func newUnattendedRig(t *testing.T, dataDir string) *unattendedRig {
	t.Helper()
	r := &unattendedRig{
		cfg: &config.Config{
			DataPath:                 dataDir,
			UpdateChannel:            "rc",
			AutoUpdateEnabled:        true,
			AutoUpdatePreviewConsent: true,
			AutoUpdateProConsent:     true,
		},
		licensed: true,
		pro:      true,
		running:  VersionInfo{Version: "6.10.0-rc.1", DeploymentType: "systemd"},
		offer:    "6.10.0-rc.2",
	}
	r.manager = NewManager(r.cfg)
	t.Cleanup(r.manager.Close)
	r.manager.SetProUpdateCredentialSource(func() (ProUpdateCredentials, bool) {
		return ProUpdateCredentials{LicenseServerURL: "https://license.invalid", InstallationToken: "tok"}, r.licensed
	})
	return r
}

func (r *unattendedRig) deps(now time.Time) ProAutoUpdateDeps {
	return ProAutoUpdateDeps{
		Now:           func() time.Time { return now },
		IsPro:         func() bool { return r.pro },
		IsEnvDisabled: func() bool { return r.envVeto },
		GetVersion:    func() (*VersionInfo, error) { v := r.running; return &v, nil },
		CheckForUpdate: func(context.Context, string) (*UpdateInfo, error) {
			return &UpdateInfo{Available: true, LatestVersion: r.offer, DownloadURL: "https://license.invalid/v1/downloads/pulse-pro"}, nil
		},
		ApplyUpdate: func(ctx context.Context, req ApplyUpdateRequest) error {
			if r.duringLoad != nil {
				r.duringLoad()
			}
			if r.applyErr != nil {
				return r.applyErr
			}
			if req.PreApplyCheck != nil {
				if err := req.PreApplyCheck(ctx, req.ExpectedVersion); err != nil {
					return err
				}
			}
			r.installed = append(r.installed, req)
			return nil
		},
	}
}

func (r *unattendedRig) tick(now time.Time) {
	r.manager.maybeRunProAutoUpdate(context.Background(), r.deps(now))
}

// overnight is the last minute of the nightly window, which every install's
// personal start slot has reached.
func overnight(day int) time.Time {
	return time.Date(2026, time.November, day, 5, 59, 0, 0, time.Local)
}

// Off means off: whichever switch says no, nothing may be installed overnight.
func TestUnattendedUpdateInstallsOnlyWhenEverySwitchAllowsIt(t *testing.T) {
	t.Setenv("PULSE_DISABLE_AUTO_UPDATE", "")
	for _, tc := range []struct {
		name string
		set  func(*unattendedRig)
		want int
	}{
		{name: "everything allowed", set: func(*unattendedRig) {}, want: 1},
		{name: "stable needs no preview consent", set: func(r *unattendedRig) {
			r.cfg.UpdateChannel, r.cfg.AutoUpdatePreviewConsent = "stable", false
		}, want: 1},
		{name: "automatic updates turned off", set: func(r *unattendedRig) { r.cfg.AutoUpdateEnabled = false }},
		{name: "host veto", set: func(r *unattendedRig) { r.envVeto = true }},
		{name: "preview channel without preview consent", set: func(r *unattendedRig) { r.cfg.AutoUpdatePreviewConsent = false }},
		{name: "no Pro consent", set: func(r *unattendedRig) { r.cfg.AutoUpdateProConsent = false }},
		{name: "licence not activated", set: func(r *unattendedRig) { r.licensed = false }},
		{name: "community build", set: func(r *unattendedRig) { r.pro = false }},
		{name: "container", set: func(r *unattendedRig) { r.running.IsDocker = true }},
		{name: "source build", set: func(r *unattendedRig) { r.running.IsSourceBuild = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newUnattendedRig(t, t.TempDir())
			tc.set(r)
			r.tick(overnight(10))
			if len(r.installed) != tc.want {
				t.Fatalf("installed %d updates, want %d", len(r.installed), tc.want)
			}
		})
	}
}

// Downloads take minutes. A setting changed meanwhile must still stop the
// install, because the answer that matters is the one at replacement time.
func TestUnattendedUpdateStopsWhenPermissionIsWithdrawnDuringDownload(t *testing.T) {
	t.Setenv("PULSE_DISABLE_AUTO_UPDATE", "")
	locked := func(change func(*config.Config)) func(*unattendedRig) {
		return func(r *unattendedRig) {
			config.Mu.Lock()
			defer config.Mu.Unlock()
			change(r.cfg)
		}
	}
	for name, change := range map[string]func(*unattendedRig){
		"moved to the stable channel": locked(func(c *config.Config) { c.UpdateChannel = "stable" }),
		"preview consent withdrawn":   locked(func(c *config.Config) { c.AutoUpdatePreviewConsent = false }),
		"licence removed":             func(r *unattendedRig) { r.licensed = false },
	} {
		t.Run(name, func(t *testing.T) {
			r := newUnattendedRig(t, t.TempDir())
			r.duringLoad = func() { change(r) }
			r.tick(overnight(10))
			if len(r.installed) != 0 {
				t.Fatal("the update was installed after permission was withdrawn")
			}
		})
	}
}

// The nightly run may only install the version it checked, may not cross a
// major version, and must appear in the history as automatic.
func TestUnattendedUpdateRequestIsPinnedToTheCheckedVersion(t *testing.T) {
	t.Setenv("PULSE_DISABLE_AUTO_UPDATE", "")
	r := newUnattendedRig(t, t.TempDir())
	r.tick(overnight(10))
	if len(r.installed) != 1 {
		t.Fatalf("installed %d updates, want 1", len(r.installed))
	}
	req := r.installed[0]
	if req.ExpectedVersion != "6.10.0-rc.2" || req.Channel != "rc" {
		t.Fatalf("request is for %q on %q, want 6.10.0-rc.2 on rc", req.ExpectedVersion, req.Channel)
	}
	if !req.RejectMajorUpgrade || req.AllowDowngrade {
		t.Fatalf("request allows a major upgrade or a downgrade: %+v", req)
	}
	if req.InitiatedBy != InitiatedByAuto {
		t.Fatalf("initiated by %q, want %q", req.InitiatedBy, InitiatedByAuto)
	}
}

// The scheduler ticks every minute. A failed update must wait for the next
// night instead of restarting its download each minute, and no tick outside
// the overnight window may install anything.
func TestUnattendedUpdateRunsAtMostOncePerNight(t *testing.T) {
	t.Setenv("PULSE_DISABLE_AUTO_UPDATE", "")
	r := newUnattendedRig(t, t.TempDir())
	attempts := 0
	r.duringLoad = func() { attempts++ }
	r.applyErr = errors.New("no space left on device")

	r.tick(time.Date(2026, time.November, 10, 1, 59, 0, 0, time.Local))
	r.tick(time.Date(2026, time.November, 10, 14, 0, 0, 0, time.Local))
	if attempts != 0 {
		t.Fatalf("%d attempts outside the overnight window", attempts)
	}
	r.tick(overnight(10))
	r.tick(overnight(10).Add(30 * time.Second))
	if attempts != 1 {
		t.Fatalf("%d attempts in one night, want 1", attempts)
	}
	r.applyErr = nil
	r.tick(overnight(11))
	if attempts != 2 || len(r.installed) != 1 {
		t.Fatalf("next night: %d attempts and %d installs, want 2 and 1", attempts, len(r.installed))
	}
}

// A release that never comes up after the restart must not be installed again
// the following night, or the server would break itself every night. A newer
// release is still taken.
func TestUnattendedUpdateDoesNotRepeatAReleaseThatDidNotStart(t *testing.T) {
	t.Setenv("PULSE_DISABLE_AUTO_UPDATE", "")
	dataDir := t.TempDir()
	first := newUnattendedRig(t, dataDir)
	first.tick(overnight(10))
	if len(first.installed) != 1 {
		t.Fatalf("installed %d updates, want 1", len(first.installed))
	}

	// The process restarts and the old version is what comes up.
	restarted := newUnattendedRig(t, dataDir)
	restarted.manager.reconcilePendingProAutoUpdateWithDeps(restarted.deps(overnight(10)))
	restarted.tick(overnight(11))
	if len(restarted.installed) != 0 {
		t.Fatal("the release that failed to start was installed again")
	}
	restarted.offer = "6.10.0-rc.3"
	restarted.tick(overnight(12))
	if len(restarted.installed) != 1 || restarted.installed[0].ExpectedVersion != "6.10.0-rc.3" {
		t.Fatalf("newer release was not installed: %+v", restarted.installed)
	}
}

// Without a durable record of the attempt, a broken release could not be
// recognised after the restart. When the record cannot be read or written the
// update must not go ahead.
func TestUnattendedUpdateNeedsItsAttemptRecord(t *testing.T) {
	t.Setenv("PULSE_DISABLE_AUTO_UPDATE", "")
	t.Run("unreadable record", func(t *testing.T) {
		r := newUnattendedRig(t, t.TempDir())
		if err := os.WriteFile(filepath.Join(r.cfg.DataPath, proAutoUpdateStateFileName), []byte(`{"suppressed`), 0o600); err != nil {
			t.Fatal(err)
		}
		r.tick(overnight(10))
		if len(r.installed) != 0 {
			t.Fatal("installed an update although its earlier attempts are unknown")
		}
	})
	t.Run("record cannot be written before installing", func(t *testing.T) {
		r := newUnattendedRig(t, filepath.Join(t.TempDir(), "data"))
		r.duringLoad = func() {
			// A file where the data directory was fails for root as well.
			if err := os.RemoveAll(r.cfg.DataPath); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(r.cfg.DataPath, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r.tick(overnight(10))
		if len(r.installed) != 0 {
			t.Fatal("installed an update without recording the attempt")
		}
	})
}

// Settings must not promise automatic updates that will never run on this
// kind of install, and must look at this service's own timer and helper.
func TestAutoUpdateCapabilityPerInstallKind(t *testing.T) {
	const modernHelper = `PULSE_AUTO_UPDATE_CHANNELS="stable rc"`
	type host struct {
		deployment string
		versionErr error
		env        map[string]string
		files      map[string]string
		timers     map[string]string
	}
	const unitDir = "/etc/systemd/system/"
	standard := map[string]string{
		unitDir + "pulse.service":             "",
		unitDir + "pulse-update.timer":        "",
		"/usr/local/bin/pulse-auto-update.sh": modernHelper,
	}
	legacyName := map[string]string{
		unitDir + "pulse-backend.service":             "",
		unitDir + "pulse-backend-update.timer":        "",
		"/usr/local/bin/pulse-backend-auto-update.sh": modernHelper,
	}
	second := map[string]string{"PULSE_SERVICE_NAME": "pulse-two"}
	for _, tc := range []struct {
		name       string
		host       host
		supported  bool
		wantReason string
	}{
		{name: "manual binary", host: host{deployment: "manual", files: standard}, wantReason: AutoUpdateReasonUnsupportedDeployment},
		{name: "unknown version", host: host{deployment: "systemd", files: standard, versionErr: errors.New("unknown")}, wantReason: AutoUpdateReasonUnsupportedDeployment},
		{name: "proxmox container", host: host{deployment: "proxmoxve", files: standard}, supported: true},
		{name: "masked timer", host: host{deployment: "systemd", files: standard, timers: map[string]string{"pulse-update.timer": "masked"}}, wantReason: AutoUpdateReasonTimerDisabled},
		{name: "helper script missing", host: host{deployment: "systemd", files: map[string]string{unitDir + "pulse.service": "", unitDir + "pulse-update.timer": ""}}, wantReason: AutoUpdateReasonHelperMissing},
		{name: "legacy service name", host: host{deployment: "systemd", files: legacyName}, supported: true},
		{name: "legacy service name with its timer off", host: host{deployment: "systemd", files: legacyName, timers: map[string]string{"pulse-backend-update.timer": "disabled"}}, wantReason: AutoUpdateReasonTimerDisabled},
		{name: "second instance without its own timer", host: host{deployment: "systemd", files: standard, env: second}, wantReason: AutoUpdateReasonTimerNotInstalled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := detectAutoUpdateCapabilityWithProbe(autoUpdateProbe{
				getCurrentVersion: func() (*VersionInfo, error) {
					return &VersionInfo{Version: "6.10.0", DeploymentType: tc.host.deployment}, tc.host.versionErr
				},
				getenv: func(key string) string { return tc.host.env[key] },
				stat: func(path string) (os.FileInfo, error) {
					if _, ok := tc.host.files[path]; ok {
						return fakeFileInfo{}, nil
					}
					return nil, os.ErrNotExist
				},
				readFile: func(path string) ([]byte, error) {
					if content, ok := tc.host.files[path]; ok {
						return []byte(content), nil
					}
					return nil, os.ErrNotExist
				},
				timerState: func(unit string) (string, error) {
					if state, ok := tc.host.timers[unit]; ok {
						return state, nil
					}
					return "enabled", nil
				},
			})
			if got.Supported != tc.supported || got.PreviewSupported != tc.supported || got.Reason != tc.wantReason {
				t.Fatalf("capability = %+v, want supported %v, reason %q", got, tc.supported, tc.wantReason)
			}
		})
	}
}
