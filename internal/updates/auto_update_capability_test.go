package updates

import (
	"errors"
	"os"
	"testing"
)

type fakeFileInfo struct{ os.FileInfo }

func TestDetectAutoUpdateCapability(t *testing.T) {
	modernHelper := []byte("#!/bin/bash\nPULSE_AUTO_UPDATE_CHANNELS=\"stable rc\"\n")
	legacyHelper := []byte("#!/bin/bash\n# stable only\n")

	baseSystemd := func() autoUpdateProbe {
		return autoUpdateProbe{
			getCurrentVersion: func() (*VersionInfo, error) {
				return &VersionInfo{Version: "6.10.0-beta.3", DeploymentType: "systemd"}, nil
			},
			isPro:  func() bool { return false },
			getenv: func(string) string { return "" },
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

	t.Run("community systemd with modern helper supports stable and preview", func(t *testing.T) {
		got := detectAutoUpdateCapabilityWithProbe(baseSystemd())
		if !got.Supported || !got.PreviewSupported || got.Reason != "" || got.PreviewReason != "" {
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

	t.Run("docker deployment is unsupported", func(t *testing.T) {
		p := baseSystemd()
		p.getCurrentVersion = func() (*VersionInfo, error) {
			return &VersionInfo{Version: "6.10.0-beta.3", IsDocker: true, DeploymentType: "docker"}, nil
		}
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.PreviewSupported || got.Reason != AutoUpdateReasonDocker {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("pro edition is unsupported", func(t *testing.T) {
		p := baseSystemd()
		p.isPro = func() bool { return true }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.PreviewSupported || got.Reason != AutoUpdateReasonPro {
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

	t.Run("missing timer reports timer_not_installed", func(t *testing.T) {
		p := baseSystemd()
		p.stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.Reason != AutoUpdateReasonTimerNotInstalled {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("disabled timer reports timer_disabled", func(t *testing.T) {
		p := baseSystemd()
		p.timerState = func(string) (string, error) { return "disabled", errors.New("exit 1") }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.Reason != AutoUpdateReasonTimerDisabled {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})

	t.Run("missing helper reports helper_missing", func(t *testing.T) {
		p := baseSystemd()
		p.readFile = func(string) ([]byte, error) { return nil, os.ErrNotExist }
		got := detectAutoUpdateCapabilityWithProbe(p)
		if got.Supported || got.Reason != AutoUpdateReasonHelperMissing {
			t.Fatalf("unexpected capability: %+v", got)
		}
	})
}
