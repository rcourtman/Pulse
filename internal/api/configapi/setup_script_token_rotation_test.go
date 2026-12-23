package configapi

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTokenPveum answers token commands the way Proxmox VE does: 9.3 with a
// token policy, or a release that cannot regenerate a secret. The secret
// Proxmox holds is in $STATE/secret.
const fakeTokenPveum = `
pveum() {
    [ "$1 $2" = "user token" ] || return 0
    echo "$3" >> "$STATE/calls"
    case "$3" in
        list)
            [ "$4" = pulse-monitor@pve ] && [ -f "$STATE/secret" ] || return 0
            printf '┌─┐\n│ tokenid │ expire │\n╞═╡\n│ %s │ 0 │\n└─┘\n' "$TOKEN" ;;
        add)
            if [ -f "$STATE/secret" ]; then
                printf '400 Parameter verification failed.\ntokenid: Token already exists.\n' >&2; return 255
            fi
            if [ "$REQUIRE_EXPIRY" = 1 ]; then
                echo 'generating token failed: the datacenter token policy requires an expiration date' >&2; return 255
            fi
            echo added-secret > "$STATE/secret"
            echo '{"full-tokenid":"pulse-monitor@pve!t","info":{"privsep":1},"value":"added-secret"}' ;;
        modify)
            if [ "$CAN_REGENERATE" != 1 ]; then
                printf 'Unknown option: regenerate\n400 unable to parse option\n' >&2; return 255
            fi
            if [ -n "$REGENERATE_ERROR" ]; then
                echo "$REGENERATE_ERROR" >&2; return 255
            fi
            echo regenerated-secret > "$STATE/secret"
            echo '{"expire":'"$EXPIRE"',"full-tokenid":"pulse-monitor@pve!t","privsep":1,"value":"regenerated-secret"}' ;;
        remove)
            rm -f "$STATE/secret" ;;
    esac
}
`

type tokenRotationCase struct {
	name       string
	exists     bool
	env        []string
	wantValue  string
	wantCalls  string
	wantOutput string
	wantKept   string
}

func tokenRotationCases() []tokenRotationCase {
	const past, future = "EXPIRE=1000000000", "EXPIRE=9999999999"
	return []tokenRotationCase{
		{"policy requires expiry", true, []string{"REQUIRE_EXPIRY=1", "CAN_REGENERATE=1", "EXPIRE=0"}, "regenerated-secret", "add modify", "", "regenerated-secret"},
		{"unexpired date is kept", true, []string{"REQUIRE_EXPIRY=1", "CAN_REGENERATE=1", future}, "regenerated-secret", "add modify", "", "regenerated-secret"},
		{"older Proxmox VE", true, []string{"EXPIRE=0"}, "added-secret", "add modify remove add", "", "added-secret"},
		{"expired token is replaced", true, []string{"CAN_REGENERATE=1", past}, "added-secret", "add modify remove add", "", "added-secret"},
		{"failed regeneration keeps the token", true, []string{"CAN_REGENERATE=1", "EXPIRE=0", "REGENERATE_ERROR=cluster not ready - no quorum?"}, "", "add modify", "cluster not ready - no quorum?", "old"},
		{"first setup", false, []string{"CAN_REGENERATE=1", "EXPIRE=0"}, "added-secret", "add", "", "added-secret"},
		{"first setup refused", false, []string{"REQUIRE_EXPIRY=1", "CAN_REGENERATE=1", "EXPIRE=0"}, "", "add", "the datacenter token policy requires an expiration date", ""},
	}
}

func runTokenRotation(t *testing.T, tc tokenRotationCase, script string, extraEnv ...string) (string, string, string) {
	t.Helper()
	state := t.TempDir()
	if tc.exists {
		if err := os.WriteFile(filepath.Join(state, "secret"), []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", "-c", fakeTokenPveum+script)
	cmd.Stdin = nil
	cmd.Env = append(append(append(os.Environ(), "STATE="+state, "REQUIRE_EXPIRY=", "CAN_REGENERATE=", "REGENERATE_ERROR="), tc.env...), extraEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, out)
	}
	read := func(name string) string {
		body, err := os.ReadFile(filepath.Join(state, name))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(string(body)), " ")
	}
	return string(out), read("calls"), read("secret")
}

// setupScriptTokenSection is the part of the rendered script that cleans up old
// tokens and creates or rotates the current one.
func setupScriptTokenSection(t *testing.T) string {
	t.Helper()
	script := RenderSetupScript("pve", SetupScriptRenderContext{
		ServerName: "pve", PulseURL: "https://pulse.example", ServerHost: "https://pve.example:8006",
		TokenName: "pulse-example", TokenMatchPrefix: "pulse-example",
	})
	between := func(start, end string) string {
		_, rest, ok := strings.Cut(script, start)
		if !ok {
			t.Fatalf("setup script has no %q", start)
		}
		body, _, ok := strings.Cut(rest, end)
		if !ok {
			t.Fatalf("setup script has no %q after %q", end, start)
		}
		return start + body
	}
	return "TOKEN_NAME=pulse-example\nTOKEN_MATCH_PREFIX=pulse-example\n" +
		between("trim_field() {", "pulse_pve_acl_has() {") +
		between("# Check for old Pulse tokens", "# Set up permissions\n") +
		"echo \"ready=$TOKEN_READY value=$TOKEN_VALUE\"\n"
}

func TestPVESetupScript_TokenRotationKeepsAWorkingToken(t *testing.T) {
	script := setupScriptTokenSection(t)
	for _, tc := range tokenRotationCases() {
		// Border characters depend on the host locale. With ASCII borders the
		// token list is not recognised and "already exists" has to be enough.
		for listing, token := range map[string]string{"listed": "pulse-example", "not listed": "other"} {
			t.Run(tc.name+"/"+listing, func(t *testing.T) {
				output, calls, secret := runTokenRotation(t, tc, script, "TOKEN="+token)
				want := "ready=true value=" + tc.wantValue
				if tc.wantValue == "" {
					want = "ready=false value="
				}
				if !strings.Contains(output, want+"\n") {
					t.Errorf("want %q, got output:\n%s", want, output)
				}
				if tc.wantOutput != "" && (!strings.Contains(output, tc.wantOutput) || !strings.Contains(output, "Manual Token Setup")) {
					t.Errorf("want Proxmox's reason %q and the manual steps, got:\n%s", tc.wantOutput, output)
				}
				wantCalls := tc.wantCalls
				if tc.exists && listing == "listed" {
					wantCalls = strings.TrimPrefix(wantCalls, "add ")
				}
				if got := strings.TrimSpace(strings.ReplaceAll(" "+calls, " list", "")); got != wantCalls {
					t.Errorf("token commands = %q, want %q", got, wantCalls)
				}
				if secret != tc.wantKept {
					t.Errorf("secret held by Proxmox = %q, want %q", secret, tc.wantKept)
				}
				if strings.Contains(output, "old Pulse monitoring token(s)") {
					t.Errorf("the current token was offered for removal:\n%s", output)
				}
			})
		}
	}
}

func TestPVESetupScript_RemovesOldTokensOnlyOnceTheNewOneIsReady(t *testing.T) {
	script := setupScriptTokenSection(t)
	ready := strings.Index(script, "        TOKEN_READY=true\n")
	remove := strings.LastIndex(script, "            remove_old_pulse_tokens\n")
	if ready < 0 || remove < ready {
		t.Fatalf("old tokens must be removed after the new token is ready (ready=%d remove=%d)", ready, remove)
	}
	if got := strings.Count(script, "remove_old_pulse_tokens"); got != 2 {
		t.Fatalf("remove_old_pulse_tokens appears %d times, want its definition and one call", got)
	}
}
