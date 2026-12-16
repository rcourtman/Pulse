package main

import (
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/hostagent"
	"github.com/rs/zerolog"
)

func TestKernelInventoryLocalConsent(t *testing.T) {
	for _, tc := range []struct {
		name, apt, kernel string
		args              []string
		want              bool
	}{
		{"default", "", "", nil, false},
		{"APT only", "true", "", nil, false},
		{"kernel only", "", "true", nil, false},
		{"denied APT", "false", "true", []string{"--enable-apt-update-checks"}, false},
		{"local opt in", "true", "true", nil, true},
		{"malformed", "true", "1", nil, false},
		{"ambiguous", "true", "true", []string{"false"}, false},
		{"explicit flags", "", "", []string{"--enable-apt-update-checks", "--enable-kernel-inventory"}, true},
		{"environment veto", "true", "false", []string{"--enable-kernel-inventory"}, false},
		{"flag veto", "true", "true", []string{"--enable-kernel-inventory=false", "--enable-kernel-inventory"}, false},
		{"ambiguous argument", "true", "", []string{"--enable-kernel-inventory", "false"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dev := hostagent.DevelopmentPackageInspection(Version)
			cfg, err := loadConfig(append([]string{"--state-dir", t.TempDir()}, tc.args...), func(key string) string {
				switch key {
				case "PULSE_ENABLE_APT_UPDATE_CHECKS":
					return tc.apt
				case "PULSE_ENABLE_KERNEL_INVENTORY":
					return tc.kernel
				}
				return ""
			})
			if !dev && strings.Contains(strings.Join(tc.args, " "), "--enable-kernel-inventory") {
				if err == nil || !strings.Contains(err.Error(), "flag provided but not defined") {
					t.Fatalf("development flag available: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := dev && tc.want
			if cfg.EnableKernelInventory != want {
				t.Fatalf("kernel consent=%v, want %v", cfg.EnableKernelInventory, want)
			}
			logger := zerolog.Nop()
			applyRemoteSettings(&cfg, map[string]interface{}{"enable_kernel_inventory": !want, "enable_apt_update_checks": true, "enable_commands": true}, &logger)
			if cfg.EnableKernelInventory != want {
				t.Fatal("remote permission change")
			}
		})
	}
}
