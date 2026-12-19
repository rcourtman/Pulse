package api

import (
	"os"
	"strconv"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"
)

func TestMain(m *testing.M) {
	dataDir, err := os.MkdirTemp("", "pulse-internal-api-test-*")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("PULSE_TEST_BCRYPT_COST", strconv.Itoa(bcrypt.MinCost))
	if _, ok := os.LookupEnv("PULSE_TEST_EXPORT_PBKDF2_ITERATIONS"); !ok {
		_ = os.Setenv("PULSE_TEST_EXPORT_PBKDF2_ITERATIONS", "1000")
	}
	_ = os.Setenv("PULSE_UPDATE_SERVER", "http://127.0.0.1:1")
	_ = os.Setenv("PULSE_DATA_DIR", dataDir)
	allowLoopbackSSOFetch = true
	log.Logger = zerolog.New(testLogSink).Level(zerolog.DebugLevel)
	zerolog.SetGlobalLevel(zerolog.DebugLevel)
	initPackageAuthStores(dataDir)
	code := m.Run()
	packageAuthStores.session.Shutdown()
	packageAuthStores.csrf.Shutdown()
	packageAuthStores.recovery.Shutdown()
	_ = os.RemoveAll(dataDir)
	os.Exit(code)
}
