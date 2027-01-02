package updates

import (
	"errors"
	"os"
	"testing"
)

type fakeFileInfo struct{ os.FileInfo }

func TestDetectAutoUpdateCapability(t *testing.T) {
	t.Parallel()

	modernHelper := []byte("#!/bin/bash\nPULSE_AUTO_UPDATE_CHANNELS=\"stable rc\"\n")
	legacyHelper := []byte("#!/bin/bash\n# stable only\n")

	baseSystemd := func() autoUpdateProbe {
		return autoUpdateProbe{
			getCurrentVersion: func() (*VersionInfo, error) {
				return &VersionInfo{Version: "6.10.0-beta.3", DeploymentType: "systemd"}, nil
			},
			isPro:             func() bool { return false },
			isEnvDisabled:     func() bool { return false },
			hasProCredentials: func() bool { return false },
			binaryDirWritable: func() bool { return true },
			getenv:            func(string) string { return "" },
			stat: func(path string) (os.FileInfo, error) {
				if path == "/etc/systemd/system/pulse-update.timer" || path == "/etc/systemd/system/pulse.service" {
					return fakeFileInfo{}, nil
				}
				return nil, os.ErrNotExist
			},
			readFile: func(path string) ([]byte, error) {
				if path == "/usr/local/bin/pulse-auto-update.sh" {
					return modernHelper, nil
				}
				return nil, os.ErrNotExist
			},
			timerState: func(string) (string, error) { return "enabled", nil },
		}
	}

	t.Run("env veto disables auto-updates on any edition", func(t *testing.T) {
		p := baseSystemd()
		p.isEnvDisabled = func() bool { return true }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.PreviewSupported || got.Reason != AutoUpdateReasonEnvDisabled {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("community systemd with modern helper supports stable and preview", func(t *testing.T) {
		got := detectAutoUpdateCapabilityWithProbe(baseSystemd())
		if !got.Supported || !got.PreviewSupported || got.Mechanism != AutoUpdateMechanismSystemdTimer || got.Reason != "" {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("community systemd with legacy helper flags helper_outdated for preview", func(t *testing.T) {
		p := baseSystemd()
		p.readFile = func(string) ([]byte, error) { return legacyHelper, nil }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if !got.Supported || got.PreviewSupported || got.PreviewReason != AutoUpdatePreviewReasonHelperOutdated {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("activated Pro systemd install supports in-app stable and preview updates", func(t *testing.T) {
		p := baseSystemd()
		p.isPro = func() bool { return true }
		p.hasProCredentials = func() bool { return true }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if !got.Supported || !got.PreviewSupported || got.Mechanism != AutoUpdateMechanismInApp || got.Reason != "" {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("unactivated Pro install reports pro_not_activated", func(t *testing.T) {
		p := baseSystemd()
		p.isPro = func() bool { return true }
		p.hasProCredentials = func() bool { return false }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.Reason != AutoUpdateReasonProNotActivated || got.Mechanism != AutoUpdateMechanismInApp {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("Pro install with read-only binary dir reports binary_not_writable", func(t *testing.T) {
		p := baseSystemd()
		p.isPro = func() bool { return true }
		p.hasProCredentials = func() bool { return true }
		p.binaryDirWritable = func() bool { return false }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.Reason != AutoUpdateReasonBinaryNotWritable {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("docker deployment is unsupported on Pro and Community", func(t *testing.T) {
		p := baseSystemd()
		p.isPro = func() bool { return true }
		p.getCurrentVersion = func() (*VersionInfo, error) {
			return &VersionInfo{Version: "6.10.0-beta.3", IsDocker: true, DeploymentType: "docker"}, nil
		}
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.PreviewSupported || got.Reason != AutoUpdateReasonDocker {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("source build is unsupported", func(t *testing.T) {
		p := baseSystemd()
		p.getCurrentVersion = func() (*VersionInfo, error) {
			return &VersionInfo{Version: "6.10.0", IsSourceBuild: true, DeploymentType: "systemd"}, nil
		}
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.Reason != AutoUpdateReasonSourceBuild {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("missing timer reports timer_not_installed on Community", func(t *testing.T) {
		p := baseSystemd()
		p.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.Reason != AutoUpdateReasonTimerNotInstalled {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("disabled timer reports timer_disabled on Community", func(t *testing.T) {
		p := baseSystemd()
		p.timerState = func(string) (string, error) { return "disabled", errors.New("exit 1") }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.Reason != AutoUpdateReasonTimerDisabled {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})
}

func TestOldTimerIgnoresEnvVeto(t *testing.T) {
	t.Parallel()
	script, err := os.ReadFile("../../scripts/pulse-auto-update.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		veto, pro bool
		helper    string
		want      bool
	}{
		{"old helper", true, false, "#!/bin/bash\n", true},
		{"this release's helper", true, false, string(script), false},
		{"no helper", true, false, "", false},
		{"variable not set", false, false, "#!/bin/bash\n", false},
		{"Pulse Pro", true, true, "#!/bin/bash\n", false},
	} {
		p := autoUpdateProbe{
			isEnvDisabled: func() bool { return tc.veto },
			isPro:         func() bool { return tc.pro },
			getenv:        func(string) string { return "" },
			stat:          func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
			readFile: func(path string) ([]byte, error) {
				if path != "/usr/local/bin/pulse-auto-update.sh" || tc.helper == "" {
					return nil, os.ErrNotExist
				}
				return []byte(tc.helper), nil
			},
		}
		if got := p.oldTimerIgnoresEnvVeto(); got != tc.want {
			t.Errorf("%s: got %t, want %t", tc.name, got, tc.want)
		}
	}
}
