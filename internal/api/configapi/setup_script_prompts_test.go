package configapi

import (
	"os"
	"os/exec"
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

// answerOnTerminal runs a script on a new terminal and types the next line each
// time the script asks for one ("]: " or "4: "). "^D" closes the input.
const answerOnTerminal = `
import os, pty, signal, sys
signal.alarm(20)
pid, fd = pty.fork()
if pid == 0:
    os.execvp("bash", ["bash", "-c", os.environ["SCRIPT"]])
answers, out = sys.argv[1:], b""
while True:
    try: chunk = os.read(fd, 4096)
    except OSError: break
    if not chunk: break
    out += chunk
    if out.endswith(b": ") and answers:
        answer = answers.pop(0)
        os.write(fd, b"\x04" if answer == "^D" else answer.encode() + b"\n")
os.waitpid(pid, 0)
sys.stdout.buffer.write(out)
`

func setupScriptSection(t *testing.T, serverType, start, end string) string {
	t.Helper()
	script := RenderSetupScript(serverType, SetupScriptRenderContext{
		ServerName: "host", PulseURL: "https://pulse.example", ServerHost: "https://host.example",
		TokenName: "pulse-example", TokenMatchPrefix: "pulse-example",
	})
	_, rest, okStart := strings.Cut(script, start)
	body, _, okEnd := strings.Cut(rest, end)
	if !okStart || !okEnd {
		t.Fatalf("%s setup script has no section %q to %q", serverType, start, end)
	}
	return body
}

// An answer that is not on the menu used to install.
func TestPVESetupScriptMenuOnlyActsOnAMenuChoice(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is required for a terminal")
	}
	menu := "run_pve_setup_doctor() { echo AUDIT; exit 0; }\n" +
		setupScriptSection(t, "pve", "# Main Menu\n", "# Handle Remove All\n") +
		`[[ $MAIN_ACTION =~ ^(3|[Rr]|remove)$ ]] && echo REMOVE || echo INSTALL`
	for _, tc := range []struct {
		name    string
		answers []string
		piped   bool
		want    string
		asked   int
	}{
		{"install", []string{"1"}, false, "INSTALL", 0},
		{"unknown answer then cancel", []string{"exit", "4"}, false, "Cancelled. No changes made.", 1},
		{"plain Enter then audit", []string{"", "2"}, false, "AUDIT", 1},
		{"closed input", []string{"^D"}, false, "Cancelled. No changes made.", 0},
		{"piped script reads the terminal", []string{"no", "3"}, true, "REMOVE", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := menu
			if tc.piped {
				script = "exec </dev/null\n" + menu
			}
			cmd := exec.Command("python3", append([]string{"-c", answerOnTerminal}, tc.answers...)...)
			cmd.Env = append(os.Environ(), "SCRIPT="+script, "PULSE_SETUP_ACTION=")
			raw, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("terminal run failed: %v\n%s", err, raw)
			}
			out := strings.TrimSpace(string(raw))
			if !strings.HasSuffix(out, tc.want) || strings.Count(out, "Please type 1, 2, 3 or 4") != tc.asked {
				t.Fatalf("got:\n%s\nwant %q after asking again %d time(s)", out, tc.want, tc.asked)
			}
		})
	}
}

func TestPVESetupScriptPresetActionIsUnchanged(t *testing.T) {
	menu := setupScriptSection(t, "pve", "# Main Menu\n", "# Handle Cancel\n") + `echo "action=$MAIN_ACTION"`
	for _, action := range []string{"1", "audit", "other"} {
		cmd := exec.Command("bash", "-c", menu)
		cmd.Env = append(os.Environ(), "PULSE_SETUP_ACTION="+action)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "action="+action+"\n") {
			t.Fatalf("preset action %q changed: %v\n%s", action, err, out)
		}
	}
}

// Registration hands Pulse the token, so the secret belongs on screen only when
// the user has to finish by hand.
func TestPBSSetupScriptPrintsTokenOnlyWhenRegistrationFailed(t *testing.T) {
	const fakes = `
proxmox-backup-manager() { [ "$2" != generate-token ] || printf '{\n  "value": "pbs-secret"\n}\n'; }
curl() { cat >/dev/null; printf '%s' "$REPLY_BODY"; }
hostname() { echo pbs; }
`
	section := `HOST_URL=https://host.example TOKEN_NAME=pulse-example PULSE_TOKEN_ID='pulse-monitor@pbs!pulse-example'` + "\n" +
		setupScriptSection(t, "pbs", "# Generate API token\n", "if [ \"${SETUP_TOKEN_INVALID:-false}\" = true ] || ")
	for name, tc := range map[string]struct {
		reply string
		shown int
	}{
		"registered":            {"{\"status\":\"success\"}\n200", 0},
		"registration refused":  {"{\"error\":\"no\"}\n500", 1},
		"setup token not valid": {"{\"error\":\"no\"}\n401", 0},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("bash", "-c", fakes+section)
			cmd.Env = append(os.Environ(), "PULSE_SETUP_TOKEN=setup", "REPLY_BODY="+tc.reply)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("script failed: %v\n%s", err, out)
			}
			if got := strings.Count(string(out), "pbs-secret"); got != tc.shown {
				t.Fatalf("token value shown %d time(s), want %d:\n%s", got, tc.shown, out)
			}
			if strings.Contains(string(out), "Copy the token value below") {
				t.Fatalf("copy banner shown although the token could be read:\n%s", out)
			}
		})
	}
}
