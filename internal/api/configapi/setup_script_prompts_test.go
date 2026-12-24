package configapi

import (
	"strings"
	"testing"
)

// Reading one key from the terminal leaves the Enter people type after it, and
// the next question takes that Enter as its answer.
func TestSetupScriptQuestionsReadAWholeLine(t *testing.T) {
	for _, serverType := range []string{"pve", "pbs"} {
		script := RenderSetupScript(serverType, SetupScriptRenderContext{
			ServerName: "host", PulseURL: "https://pulse.example", ServerHost: "https://host.example",
			TokenName: "pulse-example", TokenMatchPrefix: "pulse-example", SensorsPublicKey: "ssh-ed25519 key",
		})
		if !strings.Contains(script, "read -p \"> \" -r REPLY </dev/tty") {
			t.Fatalf("%s setup script no longer asks about old tokens the way this test expects", serverType)
		}
		for _, line := range strings.Split(script, "\n") {
			// The timed fallback reads piped input, not a terminal.
			if strings.Contains(line, "-n 1 -r") && !strings.Contains(line, "read -t 2") {
				t.Errorf("%s setup script reads a single key: %s", serverType, strings.TrimSpace(line))
			}
		}
	}
}
