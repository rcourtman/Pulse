package main

import (
	"testing"
	"time"
)

func TestIntervalFromTheEnvironmentMayLeaveOutTheUnit(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"60": time.Minute, "1m30s": 90 * time.Second, "": 30 * time.Second, "often": 30 * time.Second,
	} {
		cfg, err := loadConfig([]string{"-token", "t"}, func(name string) string {
			if name == "PULSE_INTERVAL" {
				return value
			}
			return ""
		})
		if err != nil || cfg.Interval != want {
			t.Errorf("PULSE_INTERVAL=%q: interval = %v, %v, want %v", value, cfg.Interval, err, want)
		}
	}
}
