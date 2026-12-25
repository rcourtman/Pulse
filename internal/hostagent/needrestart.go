package hostagent

import (
	"os"
	"path/filepath"

	"github.com/rs/zerolog"
)

// needrestart restarts the services that use a library an update replaced.
// While APT runs, the agent has a child that uses the old one, so needrestart
// would restart the agent, and stop the install with it.
const (
	needrestartConfigName = "pulse-agent.conf"
	needrestartConfig     = "# Written by the Pulse agent, which installs updates and must not be restarted by one.\n" +
		"$nrconf{override_rc}{qr(^pulse-agent)} = 0;\n"
)

// needrestartModeFor returns a function that keeps needrestart from restarting
// the agent. Where that isn't possible it only lists services, and restarts none.
func needrestartModeFor(logger zerolog.Logger) func() string {
	return func() string { return prepareNeedrestart("/etc/needrestart", logger) }
}

func prepareNeedrestart(dir string, logger zerolog.Logger) string {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return "a"
	}
	path := filepath.Join(dir, "conf.d", needrestartConfigName)
	if current, err := os.ReadFile(path); err == nil && string(current) == needrestartConfig {
		return "a"
	}
	if err := os.WriteFile(path, []byte(needrestartConfig), 0o644); err != nil {
		logger.Warn().Err(err).Msg("needrestart could not be told to leave the Pulse agent running. Services that use updated libraries will not be restarted")
		return "l"
	}
	return "a"
}
