package config

import (
	"strconv"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
)

// DoNotTrackEnvVar is the cross-tool telemetry opt-out convention.
const DoNotTrackEnvVar = "DO_NOT_TRACK"

// TelemetryDisabledByDoNotTrack reports whether DO_NOT_TRACK turns outbound
// usage telemetry off. A valid PULSE_TELEMETRY value is the more specific
// choice and wins in either direction. An unreadable one does not, so a typo
// there cannot cancel an opt-out.
func TelemetryDisabledByDoNotTrack() bool {
	switch strings.ToLower(utils.GetenvTrim(DoNotTrackEnvVar)) {
	case "", "0", "false", "no", "off":
		return false
	}
	_, err := strconv.ParseBool(utils.GetenvTrim("PULSE_TELEMETRY"))
	return err != nil
}
