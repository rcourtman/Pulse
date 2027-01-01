package updates

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/edition"
)

const (
	AutoUpdateReasonEnvDisabled           = "env_disabled"
	AutoUpdateReasonSourceBuild           = "source_build"
	AutoUpdateReasonDocker                = "docker"
	AutoUpdateReasonPro                   = "pro"
	AutoUpdateReasonProNotActivated       = "pro_not_activated"
	AutoUpdateReasonBinaryNotWritable     = "binary_not_writable"
	AutoUpdateReasonUnsupportedDeployment = "unsupported_deployment"
	AutoUpdateReasonTimerNotInstalled     = "timer_not_installed"
	AutoUpdateReasonTimerDisabled         = "timer_disabled"
	AutoUpdateReasonHelperMissing         = "helper_missing"
	AutoUpdatePreviewReasonHelperOutdated = "helper_outdated"
	AutoUpdateMechanismSystemdTimer       = "systemd_timer"
	AutoUpdateMechanismInApp              = "in_app"
	autoUpdatePreviewChannelsMarker       = `PULSE_AUTO_UPDATE_CHANNELS="stable rc"`
	// Helpers without this function ignore PULSE_DISABLE_AUTO_UPDATE when it is
	// set on the Pulse service.
	autoUpdateEnvAwareMarker = "server_disables_auto_updates()"
)

// AutoUpdateCapability reports whether the running installation can actually
// perform unattended host updates on stable and preview channels.
type AutoUpdateCapability struct {
	Supported        bool   `json:"supported"`
	PreviewSupported bool   `json:"previewSupported"`
	Mechanism        string `json:"mechanism,omitempty"`
	Reason           string `json:"reason,omitempty"`
	PreviewReason    string `json:"previewReason,omitempty"`
}

type autoUpdateProbe struct {
	getCurrentVersion func() (*VersionInfo, error)
	isPro             func() bool
	isEnvDisabled     func() bool
	hasProCredentials func() bool
	binaryDirWritable func() bool
	getenv            func(string) string
	stat              func(string) (os.FileInfo, error)
	readFile          func(string) ([]byte, error)
	timerState        func(unit string) (string, error)
}

func defaultBinaryDirWritable() bool {
	exePath, err := os.Executable()
	if err != nil || strings.TrimSpace(exePath) == "" {
		return false
	}
	dir := filepath.Dir(exePath)
	f, err := os.CreateTemp(dir, ".pulse-auto-update-write-check-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func defaultAutoUpdateProbe(hasProCredentials func() bool) autoUpdateProbe {
	return autoUpdateProbe{
		getCurrentVersion: GetCurrentVersion,
		isPro:             edition.IsPro,
		isEnvDisabled:     config.IsAutoUpdateDisabledByEnv,
		hasProCredentials: hasProCredentials,
		binaryDirWritable: defaultBinaryDirWritable,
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
	return DetectAutoUpdateCapabilityWithOptions(nil)
}

// DetectAutoUpdateCapabilityWithOptions inspects host auto-update support,
// consulting hasProCredentials on Pulse Pro builds to verify license activation.
func DetectAutoUpdateCapabilityWithOptions(hasProCredentials func() bool) AutoUpdateCapability {
	return detectAutoUpdateCapabilityWithProbe(defaultAutoUpdateProbe(hasProCredentials))
}

func detectAutoUpdateCapabilityWithProbe(p autoUpdateProbe) AutoUpdateCapability {
	if p.isEnvDisabled != nil && p.isEnvDisabled() {
		return AutoUpdateCapability{
			Supported: false,
			Reason:    AutoUpdateReasonEnvDisabled,
		}
	}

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

	deployment := strings.ToLower(strings.TrimSpace(versionInfo.DeploymentType))
	if deployment != "systemd" && deployment != "proxmoxve" {
		return AutoUpdateCapability{
			Supported: false,
			Reason:    AutoUpdateReasonUnsupportedDeployment,
		}
	}

	// Compiled Pulse Pro systemd/Proxmox VE builds update in-process through
	// the authenticated license download broker rather than pulse-auto-update.sh.
	if p.isPro != nil && p.isPro() {
		if p.binaryDirWritable != nil && !p.binaryDirWritable() {
			return AutoUpdateCapability{
				Supported: false,
				Mechanism: AutoUpdateMechanismInApp,
				Reason:    AutoUpdateReasonBinaryNotWritable,
			}
		}
		if p.hasProCredentials == nil || !p.hasProCredentials() {
			return AutoUpdateCapability{
				Supported: false,
				Mechanism: AutoUpdateMechanismInApp,
				Reason:    AutoUpdateReasonProNotActivated,
			}
		}
		return AutoUpdateCapability{
			Supported:        true,
			PreviewSupported: true,
			Mechanism:        AutoUpdateMechanismInApp,
		}
	}

	serviceName := p.serviceName()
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
			Mechanism: AutoUpdateMechanismSystemdTimer,
			Reason:    AutoUpdateReasonTimerNotInstalled,
		}
	}

	if p.timerState != nil {
		state, _ := p.timerState(timerUnit)
		switch state {
		case "disabled", "masked", "masked-runtime":
			return AutoUpdateCapability{
				Supported: false,
				Mechanism: AutoUpdateMechanismSystemdTimer,
				Reason:    AutoUpdateReasonTimerDisabled,
			}
		}
	}

	helperBytes, err := p.readFile(p.helperPath())
	if err != nil {
		return AutoUpdateCapability{
			Supported: false,
			Mechanism: AutoUpdateMechanismSystemdTimer,
			Reason:    AutoUpdateReasonHelperMissing,
		}
	}

	if strings.Contains(string(helperBytes), autoUpdatePreviewChannelsMarker) {
		return AutoUpdateCapability{
			Supported:        true,
			PreviewSupported: true,
			Mechanism:        AutoUpdateMechanismSystemdTimer,
		}
	}
	return AutoUpdateCapability{
		Supported:        true,
		PreviewSupported: false,
		Mechanism:        AutoUpdateMechanismSystemdTimer,
		PreviewReason:    AutoUpdatePreviewReasonHelperOutdated,
	}
}

func (p autoUpdateProbe) serviceName() string {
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
	return serviceName
}

// helperPath is where the installer puts the script that the timer runs.
func (p autoUpdateProbe) helperPath() string {
	helperPath := strings.TrimSpace(p.getenv("PULSE_AUTO_UPDATE_DEST"))
	if helperPath == "" {
		serviceName := p.serviceName()
		if serviceName == "pulse" {
			helperPath = "/usr/local/bin/pulse-auto-update.sh"
		} else {
			helperPath = filepath.Join("/usr/local/bin", serviceName+"-auto-update.sh")
		}
	}
	return helperPath
}

// OldTimerIgnoresEnvVeto reports whether PULSE_DISABLE_AUTO_UPDATE is set but the
// installed helper predates reading it from the Pulse service. Updating from
// inside Pulse replaces the server and leaves that helper in place, so it would
// go on installing updates overnight.
func OldTimerIgnoresEnvVeto() bool {
	return defaultAutoUpdateProbe(nil).oldTimerIgnoresEnvVeto()
}

func (p autoUpdateProbe) oldTimerIgnoresEnvVeto() bool {
	// Pulse Pro updates itself, and the helper never touches a Pro server.
	if !p.isEnvDisabled() || p.isPro() {
		return false
	}
	helper, err := p.readFile(p.helperPath())
	return err == nil && !strings.Contains(string(helper), autoUpdateEnvAwareMarker)
}
