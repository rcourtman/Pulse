package updates

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/edition"
)

const (
	AutoUpdateReasonSourceBuild           = "source_build"
	AutoUpdateReasonDocker                = "docker"
	AutoUpdateReasonPro                   = "pro"
	AutoUpdateReasonUnsupportedDeployment = "unsupported_deployment"
	AutoUpdateReasonTimerNotInstalled     = "timer_not_installed"
	AutoUpdateReasonTimerDisabled         = "timer_disabled"
	AutoUpdateReasonHelperMissing         = "helper_missing"
	AutoUpdatePreviewReasonHelperOutdated = "helper_outdated"
	autoUpdatePreviewChannelsMarker       = `PULSE_AUTO_UPDATE_CHANNELS="stable rc"`
)

// AutoUpdateCapability reports whether the running installation can actually
// perform unattended host updates on stable and preview channels.
type AutoUpdateCapability struct {
	Supported        bool   `json:"supported"`
	PreviewSupported bool   `json:"previewSupported"`
	Reason           string `json:"reason,omitempty"`
	PreviewReason    string `json:"previewReason,omitempty"`
}

type autoUpdateProbe struct {
	getCurrentVersion func() (*VersionInfo, error)
	isPro             func() bool
	getenv            func(string) string
	stat              func(string) (os.FileInfo, error)
	readFile          func(string) ([]byte, error)
	timerState        func(unit string) (string, error)
}

func defaultAutoUpdateProbe() autoUpdateProbe {
	return autoUpdateProbe{
		getCurrentVersion: GetCurrentVersion,
		isPro:             edition.IsPro,
		getenv:            os.Getenv,
		stat:              os.Stat,
		readFile:          os.ReadFile,
		timerState:        readSystemdTimerEnabledState,
	}
}

func readSystemdTimerEnabledState(unit string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "is-enabled", "--", unit).Output()
	return strings.TrimSpace(string(out)), err
}

// DetectAutoUpdateCapability inspects the running edition, deployment type,
// systemd update timer, and installed host auto-update helper.
func DetectAutoUpdateCapability() AutoUpdateCapability {
	return detectAutoUpdateCapabilityWithProbe(defaultAutoUpdateProbe())
}

func detectAutoUpdateCapabilityWithProbe(p autoUpdateProbe) AutoUpdateCapability {
	versionInfo, err := p.getCurrentVersion()
	if err != nil || versionInfo == nil {
		return AutoUpdateCapability{
			Supported: false,
			Reason:    AutoUpdateReasonUnsupportedDeployment,
		}
	}
	if versionInfo.IsSourceBuild {
		return AutoUpdateCapability{
			Supported: false,
			Reason:    AutoUpdateReasonSourceBuild,
		}
	}
	if versionInfo.IsDocker || strings.EqualFold(versionInfo.DeploymentType, "docker") {
		return AutoUpdateCapability{
			Supported: false,
			Reason:    AutoUpdateReasonDocker,
		}
	}
	if p.isPro() {
		return AutoUpdateCapability{
			Supported: false,
			Reason:    AutoUpdateReasonPro,
		}
	}
	deployment := strings.ToLower(strings.TrimSpace(versionInfo.DeploymentType))
	if deployment != "systemd" && deployment != "proxmoxve" {
		return AutoUpdateCapability{
			Supported: false,
			Reason:    AutoUpdateReasonUnsupportedDeployment,
		}
	}

	serviceName := strings.TrimSpace(p.getenv("PULSE_SERVICE_NAME"))
	if serviceName == "" {
		_, hasBackend := p.stat("/etc/systemd/system/pulse-backend.service")
		_, hasPulse := p.stat("/etc/systemd/system/pulse.service")
		if hasBackend == nil && hasPulse != nil {
			serviceName = "pulse-backend"
		} else {
			serviceName = "pulse"
		}
	}

	timerUnit := strings.TrimSpace(p.getenv("PULSE_UPDATE_TIMER_UNIT"))
	if timerUnit == "" {
		timerUnit = serviceName + "-update.timer"
	}
	timerPath := strings.TrimSpace(p.getenv("PULSE_UPDATE_TIMER_PATH"))
	timerFound := false
	if timerPath != "" {
		if _, err := p.stat(timerPath); err == nil {
			timerFound = true
		}
	} else {
		for _, candidate := range []string{
			filepath.Join("/etc/systemd/system", timerUnit),
			filepath.Join("/lib/systemd/system", timerUnit),
			filepath.Join("/usr/lib/systemd/system", timerUnit),
		} {
			if _, err := p.stat(candidate); err == nil {
				timerFound = true
				break
			}
		}
	}
	if !timerFound {
		return AutoUpdateCapability{
			Supported: false,
			Reason:    AutoUpdateReasonTimerNotInstalled,
		}
	}

	if p.timerState != nil {
		state, _ := p.timerState(timerUnit)
		switch state {
		case "disabled", "masked", "masked-runtime":
			return AutoUpdateCapability{
				Supported: false,
				Reason:    AutoUpdateReasonTimerDisabled,
			}
		}
	}

	helperPath := strings.TrimSpace(p.getenv("PULSE_AUTO_UPDATE_DEST"))
	if helperPath == "" {
		if serviceName == "pulse" {
			helperPath = "/usr/local/bin/pulse-auto-update.sh"
		} else {
			helperPath = filepath.Join("/usr/local/bin", serviceName+"-auto-update.sh")
		}
	}
	helperBytes, err := p.readFile(helperPath)
	if err != nil {
		return AutoUpdateCapability{
			Supported: false,
			Reason:    AutoUpdateReasonHelperMissing,
		}
	}

	if strings.Contains(string(helperBytes), autoUpdatePreviewChannelsMarker) {
		return AutoUpdateCapability{
			Supported:        true,
			PreviewSupported: true,
		}
	}
	return AutoUpdateCapability{
		Supported:        true,
		PreviewSupported: false,
		PreviewReason:    AutoUpdatePreviewReasonHelperOutdated,
	}
}
