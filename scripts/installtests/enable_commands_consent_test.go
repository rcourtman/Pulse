package installtests

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The command Pulse copies from "Enable remote commands" is an update with
// --enable-commands. Agents installed for monitoring only saved that ceiling,
// and the installer used to refuse the very command meant to change it.
func TestInstallSHEnableCommandsChangesASavedMonitoringOnlyAgent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell installer")
	}
	source, err := installShellSource()
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(source, "# --- Parse Arguments ---")
	end := strings.Index(source, `if [[ "$RETARGET_ONLY" == "true" && -z "$PULSE_URL" ]]; then`)
	if start < 0 || end < start {
		t.Fatal("could not find the argument parser in install.sh")
	}
	script := `set -euo pipefail
AGENT_NAME=pulse-agent
LEAST_PRIVILEGE_USER=pulse-agent
EXIT_MISSING_ARGS=2
UPDATE_ONLY=false
ENABLE_COMMANDS=false
COMMAND_AUTHORITY=""
COMMAND_AUTHORITY_SOURCE=""
fail() { echo "FAILED: $1"; exit 1; }
log_info() { :; }
` + extractInstallShellFunction(t, "resolve_command_authority_profile") + "\n" + source[start:end] + `
# What update recovery does with the saved service arguments.
if [[ "$UPDATE_ONLY" == "true" && -z "$COMMAND_AUTHORITY_SOURCE" && -n "$SAVED_AUTHORITY" ]]; then
    COMMAND_AUTHORITY="$SAVED_AUTHORITY"
    COMMAND_AUTHORITY_SOURCE="recovered"
fi
if [[ "$SAVED_COMMANDS" == "true" ]]; then ENABLE_COMMANDS="true"; fi
resolve_command_authority_profile
echo "$COMMAND_AUTHORITY/$ENABLE_COMMANDS"
`
	const conflict = "FAILED: --enable-commands conflicts with --command-authority monitoring-only"
	for _, tc := range []struct {
		name, args, saved, unit, want string
		savedCommands                 bool
	}{
		{name: "the copied command", args: "--update --enable-commands", saved: "monitoring-only", want: "command-capable/true"},
		{name: "an ordinary update keeps the ceiling", args: "--update", saved: "monitoring-only", want: "monitoring-only/false"},
		{name: "a saved option is not consent", args: "--update", saved: "monitoring-only", savedCommands: true, want: conflict},
		{name: "a ceiling named in this run wins", args: "--update --enable-commands --command-authority monitoring-only", saved: "monitoring-only", want: conflict},
		{name: "least privilege is refused", args: "--update --enable-commands", saved: "monitoring-only", unit: "User=pulse-agent\n", want: "FAILED: This agent runs the least-privilege profile; --enable-commands requires reinstalling the root profile first"},
		{name: "root service", args: "--update --enable-commands", saved: "monitoring-only", unit: "User=root\n", want: "command-capable/true"},
		{name: "legacy stays legacy", args: "--update --enable-commands", saved: "legacy", want: "legacy/true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unit := filepath.Join(t.TempDir(), "pulse-agent.service")
			if err := os.WriteFile(unit, []byte("[Service]\n"+tc.unit), 0o600); err != nil {
				t.Fatal(err)
			}
			savedCommands := "false"
			if tc.savedCommands {
				savedCommands = "true"
			}
			cmd := exec.Command("bash", append([]string{"-c", script, "install.sh"}, strings.Fields(tc.args)...)...)
			cmd.Env = append(os.Environ(), "PULSE_AGENT_SYSTEMD_UNIT_PATH="+unit,
				"SAVED_AUTHORITY="+tc.saved, "SAVED_COMMANDS="+savedCommands)
			out, _ := cmd.CombinedOutput()
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
