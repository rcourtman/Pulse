package config

import "sync/atomic"

var telemetryConsentGeneration atomic.Uint64

// AdvanceTelemetryConsentGeneration increments the monotonic consent epoch
// whenever persisted or runtime telemetry consent is published (settings POST,
// system.json write, backup import, or monitor reload).
func AdvanceTelemetryConsentGeneration() {
	telemetryConsentGeneration.Add(1)
}

// TelemetryConsentGeneration returns the current monotonic consent epoch.
func TelemetryConsentGeneration() uint64 {
	return telemetryConsentGeneration.Load()
}
