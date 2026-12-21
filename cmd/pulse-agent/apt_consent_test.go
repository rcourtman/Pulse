package main

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/hostagent"
	"github.com/rs/zerolog"
)

func TestAPTUpdateChecksLocalConsent(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  string
		args []string
		want bool
	}{
		{"upgrade without a decision", "", nil, false},
		{"commands are independent", "", []string{"--enable-commands"}, false},
		{"explicit flag", "", []string{"--enable-apt-update-checks"}, true},
		{"local environment", "true", []string{"--command-authority=monitoring-only"}, true},
		{"malformed", "enabled", nil, false},
		{"revoked flag", "true", []string{"--enable-apt-update-checks=false"}, false},
		{"revoked environment", "false", []string{"--enable-apt-update-checks"}, false},
		{"conflicting flags", "", []string{"--enable-apt-update-checks=false", "--enable-apt-update-checks"}, false},
		{"separate false argument", "", []string{"--enable-apt-update-checks", "false"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadConfig(append([]string{"--state-dir", t.TempDir()}, tc.args...), func(key string) string {
				if key == "PULSE_ENABLE_APT_UPDATE_CHECKS" {
					return tc.env
				}
				return ""
			})
			if err != nil {
				t.Fatal(err)
			}
			if cfg.EnableAPTUpdateChecks != tc.want {
				t.Fatalf("local permission = %t", cfg.EnableAPTUpdateChecks)
			}
			logger := zerolog.Nop()
			applyRemoteSettings(&cfg, map[string]interface{}{
				"enable_host": true, "enable_apt_update_checks": !tc.want, "enable_commands": true,
			}, &logger)
			if cfg.EnableAPTUpdateChecks != tc.want {
				t.Fatal("remote configuration changed local permission")
			}
		})
	}
}

func TestAPTUpdateChecksReachMonitoringOnlyHost(t *testing.T) {
	original := newHostAgent
	t.Cleanup(func() { newHostAgent = original })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var received bool
	newHostAgent = func(cfg hostagent.Config) (Runnable, error) {
		received = cfg.EnableAPTUpdateChecks && !cfg.EnableCommands
		cancel()
		return &mockRunnable{}, nil
	}
	err := run(ctx, []string{
		"--state-dir", t.TempDir(), "--token", "fixture",
		"--enable-docker=false", "--enable-kubernetes=false", "--disable-auto-update",
		"--health-addr", "127.0.0.1:0", "--command-authority=monitoring-only", "--enable-apt-update-checks",
	}, func(string) string { return "" })
	if err != nil && err != context.Canceled {
		t.Fatal(err)
	}
	if !received {
		t.Fatal("host did not receive the independent local APT permission")
	}
}
