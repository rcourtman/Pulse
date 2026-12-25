package config

import "testing"

func TestLoadHonoursDoNotTrack(t *testing.T) {
	tests := []struct {
		name, doNotTrack, pulseTelemetry string
		wantEnabled, wantLock            bool
	}{
		{"unset", "", "", true, false},
		{"one", "1", "", false, true},
		{"true", "TRUE", "", false, true},
		{"zero is not an opt-out", "0", "", true, false},
		{"false is not an opt-out", "false", "", true, false},
		{"explicit telemetry wins", "1", "true", true, false},
		{"explicit opt-out names its own variable", "1", "false", false, false},
		{"unreadable telemetry value keeps the opt-out", "1", "enabled", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PULSE_DATA_DIR", dir)
			t.Setenv("DO_NOT_TRACK", tt.doNotTrack)
			t.Setenv("PULSE_TELEMETRY", tt.pulseTelemetry)

			cfg, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.TelemetryEnabled != tt.wantEnabled {
				t.Fatalf("TelemetryEnabled = %v, want %v", cfg.TelemetryEnabled, tt.wantEnabled)
			}
			if got := cfg.EnvOverrides[DoNotTrackEnvVar]; got != tt.wantLock {
				t.Fatalf("DO_NOT_TRACK lock = %v, want %v", got, tt.wantLock)
			}
			if tt.wantLock && !cfg.EnvOverrides["telemetryEnabled"] {
				t.Fatal("telemetryEnabled must be locked when DO_NOT_TRACK decides it")
			}
			if got := NewConfigPersistence(dir).isTelemetryEnvForcedOff(); got == tt.wantEnabled {
				t.Fatalf("isTelemetryEnvForcedOff = %v with TelemetryEnabled = %v", got, tt.wantEnabled)
			}
		})
	}
}
