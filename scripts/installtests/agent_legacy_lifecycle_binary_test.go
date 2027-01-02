package installtests

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

// legacyAgentStub behaves like a v5.1.x (or pre-v6.4.3) pulse-agent given an
// installer lifecycle subcommand: Go's flag package stops at the unknown word,
// so the binary starts a full foreground agent that logs to stdout and never
// exits by itself (#5901). The stub must not embed any lifecycle command name.
func writeLegacyAgentStub(t *testing.T, path, invocationLog string) {
	t.Helper()
	mustWrite(t, path, "#!/bin/sh\n"+
		"printf 'argv:%s\\n' \"$*\" >> '"+invocationLog+"'\n"+
		"printf '{\"level\":\"info\",\"message\":\"Starting Pulse agent\"}\\n'\n"+
		"exec sleep 30\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func runLegacyLifecycleScript(t *testing.T, script string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", script)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("installer lifecycle read hung on a legacy agent binary:\n%s", out)
	}
	if err != nil {
		t.Fatalf("bash: %v\n%s", err, out)
	}
	return string(out)
}

func TestInstallSHNeverRunsLifecycleCommandsOnLegacyInstalledAgent(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	installDir := filepath.Join(root, "bin")
	stateDir := filepath.Join(root, "state")
	for _, dir := range []string{installDir, stateDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	invocationLog := filepath.Join(root, "legacy-invocations")
	writeLegacyAgentStub(t, filepath.Join(installDir, "pulse-agent"), invocationLog)
	// v5 wrote the bootstrap token with echo -n into a root-only file.
	token := strings.Repeat("ab12", 16)
	mustWrite(t, filepath.Join(stateDir, "token"), token)
	mustWrite(t, filepath.Join(stateDir, "agent-id"), "agent-v5-host\n")
	for _, name := range []string{"token", "agent-id"} {
		if err := os.Chmod(filepath.Join(stateDir, name), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	script := `
set -uo pipefail
INSTALL_DIR="` + installDir + `"
BINARY_NAME="pulse-agent"
TMP_BIN=""
COLLECTOR_LIFECYCLE_BINARY_PATH=""
STATE_DIR="` + stateDir + `"
STATE_DIR_SOURCE="explicit"
RUNTIME_TOKEN_FILE=""
PRIVILEGED_HELPER_CREDENTIAL_DIR="` + filepath.Join(root, "helper") + `"
LEAST_PRIVILEGE_USER="$(id -un)"
PULSE_URL="https://pulse.example"
PULSE_TOKEN=""
AGENT_ID=""
HOSTNAME_OVERRIDE="v5-host"
ACTION_RUNNER_ENV_FILE="` + filepath.Join(root, "missing-runner.env") + `"
CURL_CA_BUNDLE=""
SERVER_FINGERPRINT=""
` + extractTokenRecoveryShellFunctions(t) + `
` + extractInstallShellFunction(t, "trusted_private_lifecycle_regular_file") + `
` + extractInstallShellFunction(t, "read_agent_id_file_safely") + `
` + extractInstallShellFunction(t, "read_action_runner_env_value") + `
` + extractInstallShellFunction(t, "resolve_action_runner_agent_id") + `
` + extractInstallShellFunction(t, "prepare_collector_lifecycle_token_file") + `
` + extractInstallShellFunction(t, "run_collector_lifecycle_command") + `
for command_name in collector-read-token collector-read-agent-id collector-download-installer \
    collector-uninstall collector-verify-registration collector-reduce-authority; do
    if selected=$(collector_lifecycle_binary "$command_name"); then
        printf 'selected:%s:%s\n' "$command_name" "$selected"
    fi
done
printf 'token=%s\n' "$(read_collector_token_file_safely "$STATE_DIR/token" || true)"
recover_token_from_default_agent_token_file || true
printf 'recovered=%s\n' "$PULSE_TOKEN"
printf 'agent=%s\n' "$(read_agent_id_file_safely "$STATE_DIR/agent-id" || true)"
printf 'runner_agent=%s\n' "$(resolve_action_runner_agent_id || printf refused)"
run_collector_lifecycle_command collector-uninstall --agent-id agent-v5-host >/dev/null 2>&1
printf 'uninstall_rc=%s\n' "$?"
`
	out := runLegacyLifecycleScript(t, script)
	for _, want := range []string{
		"token=" + token + "\n",
		"recovered=" + token + "\n",
		"agent=agent-v5-host\n",
		"runner_agent=refused\n",
		"uninstall_rc=1\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("legacy agent state was not read through the trusted file path (want %q):\n%s", want, out)
		}
	}
	if strings.Contains(out, "selected:") || strings.Contains(out, "Starting Pulse agent") {
		t.Fatalf("installer selected or ran a binary that predates lifecycle commands:\n%s", out)
	}
	if invocations, err := os.ReadFile(invocationLog); err == nil {
		t.Fatalf("legacy agent binary was executed:\n%s", invocations)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestInstallSHSelectsInstalledAgentThatServesLifecycleCommands(t *testing.T) {
	t.Parallel()
	pulseAgent := buildPulseAgentLifecycleBinary(t)
	root := t.TempDir()
	installDir := filepath.Join(root, "bin")
	stateDir := filepath.Join(root, "state")
	for _, dir := range []string{installDir, stateDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	payload, err := os.ReadFile(pulseAgent)
	if err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(installDir, "pulse-agent")
	if err := execfile.Write(installed, payload, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(installed, 0o755); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("cd34", 16)
	mustWrite(t, filepath.Join(stateDir, "token"), token+"\n")
	if err := os.Chmod(filepath.Join(stateDir, "token"), 0o600); err != nil {
		t.Fatal(err)
	}

	script := `
set -uo pipefail
INSTALL_DIR="` + installDir + `"
BINARY_NAME="pulse-agent"
TMP_BIN=""
COLLECTOR_LIFECYCLE_BINARY_PATH=""
` + extractLifecycleTrustShellFunctions(t) + `
` + extractInstallShellFunction(t, "collector_lifecycle_binary") + `
for command_name in collector-read-token collector-read-agent-id collector-download-installer \
    collector-uninstall collector-verify-registration collector-reduce-authority; do
    selected=$(collector_lifecycle_binary "$command_name") || selected=none
    printf 'selected:%s:%s\n' "$command_name" "$selected"
done
printf 'unnamed:%s\n' "$(collector_lifecycle_binary || printf none)"
printf 'token=%s\n' "$(run_collector_lifecycle_read "$INSTALL_DIR/pulse-agent" collector-read-token \
    --token-file "` + filepath.Join(stateDir, "token") + `" --token-owner-uid "$(id -u)" || printf failed)"
`
	out := runLegacyLifecycleScript(t, script)
	for _, command := range []string{"collector-read-token", "collector-read-agent-id", "collector-download-installer",
		"collector-uninstall", "collector-verify-registration", "collector-reduce-authority"} {
		if !strings.Contains(out, "selected:"+command+":"+installed+"\n") {
			t.Fatalf("installed lifecycle-capable agent was not selected for %s:\n%s", command, out)
		}
	}
	if !strings.Contains(out, "unnamed:none\n") {
		t.Fatalf("an installed agent was selected without naming the lifecycle command:\n%s", out)
	}
	if !strings.Contains(out, "token="+token+"\n") {
		t.Fatalf("installed agent did not serve the bounded token read:\n%s", out)
	}
}

func TestInstallSHLifecycleReadRejectsHangsAndStrayOutput(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	hanging := filepath.Join(root, "hanging")
	chatty := filepath.Join(root, "chatty")
	stdinReader := filepath.Join(root, "stdin-reader")
	mustWrite(t, hanging, "#!/bin/sh\nprintf 'partial\\n'\nexec sleep 30\n")
	mustWrite(t, chatty, "#!/bin/sh\nprintf 'line one\\nline two\\n'\n")
	mustWrite(t, stdinReader, "#!/bin/sh\nIFS= read -r line || line=empty\nprintf '%s\\n' \"$line\"\n")
	for _, path := range []string{hanging, chatty, stdinReader} {
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := `
set -uo pipefail
COLLECTOR_LIFECYCLE_READ_TIMEOUT_SECONDS=1
` + extractInstallShellFunction(t, "run_collector_lifecycle_read") + `
start=$SECONDS
printf 'hanging=%s\n' "$(run_collector_lifecycle_read "` + hanging + `" collector-read-token || printf refused)"
printf 'bounded=%s\n' "$(( SECONDS - start <= 5 ))"
printf 'chatty=%s\n' "$(run_collector_lifecycle_read "` + chatty + `" collector-read-token || printf refused)"
printf 'stdin=%s\n' "$(printf 'installer-body\n' | run_collector_lifecycle_read "` + stdinReader + `" collector-read-token)"
`
	out := runLegacyLifecycleScript(t, script)
	for _, want := range []string{"hanging=refused\n", "bounded=1\n", "chatty=refused\n", "stdin=empty\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("bounded lifecycle read result missing %q:\n%s", want, out)
		}
	}
}
