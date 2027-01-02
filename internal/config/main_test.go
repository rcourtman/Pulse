package config

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestMain(m *testing.M) {
	if _, ok := os.LookupEnv("PULSE_TEST_BCRYPT_COST"); !ok {
		_ = os.Setenv("PULSE_TEST_BCRYPT_COST", strconv.Itoa(bcrypt.MinCost))
	}
	if _, ok := os.LookupEnv("PULSE_TEST_EXPORT_PBKDF2_ITERATIONS"); !ok {
		_ = os.Setenv("PULSE_TEST_EXPORT_PBKDF2_ITERATIONS", strconv.Itoa(minTestExportPBKDF2Iterations))
	}
	// A key that Pulse, or another test run, left in /etc/pulse would otherwise
	// be shared by every temp directory here, and tests about a lost or
	// different key would silently get the same one.
	if _, ok := os.LookupEnv("PULSE_LEGACY_KEY_PATH"); !ok {
		_ = os.Setenv("PULSE_LEGACY_KEY_PATH", filepath.Join(os.TempDir(), "pulse-config-tests-no-legacy-key", ".encryption.key"))
	}
	os.Exit(m.Run())
}
