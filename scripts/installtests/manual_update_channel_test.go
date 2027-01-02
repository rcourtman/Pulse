package installtests

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

// Exercise the generated helper, not a second copy of its channel parser. The
// transport is local-only, but the installer and sidecar use real SSH signatures.
func TestManualUpdateChannelAdmission(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bash", "jq", "ssh-keygen"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("manual update proof requires %s: %v", tool, err)
		}
	}
	source, err := filepath.Abs(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}

	assets := t.TempDir()
	key := filepath.Join(assets, "signing-key")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("create fixture key: %v\n%s", err, out)
	}
	publicKey, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	rootSource, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	selectionFunctions := ""
	for _, name := range []string{"read_configured_update_channel", "selected_update_channel"} {
		body := regexp.MustCompile(`(?ms)^` + name + `\(\) \{\n.*?^\}`).Find(rootSource)
		if body == nil {
			t.Fatalf("cannot find actual installer channel function %s", name)
		}
		selectionFunctions += string(body) + "\n"
	}
	// The real installer reads configuration again unless the helper forwards
	// an explicit channel. Use its actual selection functions to catch that
	// crossing rather than accepting helper arguments alone as the outcome.
	fixture := `#!/bin/bash
set -eu
PULSE_RELEASE_ASSET="install.sh"
CONFIG_DIR="$PULSE_CONFIG_DIR"
FORCE_CHANNEL=""
FORCE_VERSION=""
UPDATE_CHANNEL=""
IGNORE_CONFIGURED_UPDATE_CHANNEL=false
` + selectionFunctions + `
for arg in "$@"; do
    case "$arg" in
        --stable) FORCE_CHANNEL=stable ;;
        --rc|--pre|--prerelease) FORCE_CHANNEL=rc ;;
    esac
done
printf '%s\n' EXECUTED "$@" > "$MANUAL_UPDATE_CALLS"
selected_update_channel > "$MANUAL_UPDATE_CHANNEL"
if [[ -n "$MANUAL_UPDATE_OUTPUT" ]]; then
    printf '%s\n' "$MANUAL_UPDATE_OUTPUT"
fi
exit "$MANUAL_UPDATE_EXIT"
`
	// Every release asset carries a signature from the same key and namespace.
	// Signed assets declaring another release asset must be refused, while
	// unstamped pre-rollout installers remain accepted until a stamped stable
	// release is published as releases/latest.
	const identity = `PULSE_RELEASE_ASSET="install.sh"` + "\n"
	signedAssets := map[string]string{
		"install.sh":           fixture,
		"earlier-install.sh":   strings.Replace(fixture, identity, "", 1),
		"pulse-auto-update.sh": strings.Replace(fixture, identity, `PULSE_RELEASE_ASSET="pulse-auto-update.sh"`+"\n", 1),
	}
	for name, body := range signedAssets {
		if name != "install.sh" && body == fixture {
			t.Fatalf("fixture %s still declares the installer identity", name)
		}
		if err := os.WriteFile(filepath.Join(assets, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("ssh-keygen", "-q", "-Y", "sign", "-f", key, "-n", "pulse-install", filepath.Join(assets, name)).CombinedOutput(); err != nil {
			t.Fatalf("sign fixture %s: %v\n%s", name, err, out)
		}
	}

	cases := []struct {
		name, config, marker string
		args, want           []string
		blocked              bool
		missingConfig        bool
		missingJQ            bool
		directory            bool
		brokenLink           bool
		badSignature         bool
		servedAsset          string
		installerOutput      string
		installerExit        int
	}{
		{name: "stable", config: `{"updateChannel":"stable"}`, want: []string{"--stable"}},
		{name: "rc", config: `{"updateChannel":"rc"}`, want: []string{"--rc"}},
		{name: "normalized_rc", config: `{"updateChannel":" RC "}`, want: []string{"--rc"}},
		{name: "normalized_stable", config: `{"updateChannel":" STABLE "}`, want: []string{"--stable"}},
		{name: "missing_setting", config: `{}`, want: []string{"--stable"}},
		{name: "null_setting", config: `{"updateChannel":null}`, want: []string{"--stable"}},
		{name: "empty_setting", config: `{"updateChannel":" "}`, want: []string{"--stable"}},
		{name: "missing_file", missingConfig: true},
		{name: "nested_only", config: `{"other":{"updateChannel":"rc"}}`, want: []string{"--stable"}},
		{name: "stable_with_nested_rc", config: `{"updateChannel":"stable","other":{"updateChannel":"rc"}}`, want: []string{"--stable"}},
		{name: "rc_with_nested_stable", config: `{"updateChannel":"rc","other":{"updateChannel":"stable"}}`, want: []string{"--rc"}},
		{name: "escaped_setting_name", config: `{"update\u0043hannel":"rc"}`, want: []string{"--rc"}},
		{name: "quoted_only", config: `{"note":"\"updateChannel\":\"rc\""}`, want: []string{"--stable"}},
		{name: "truncated", config: `{"updateChannel":"rc"`, blocked: true},
		{name: "valid_object_then_garbage", config: `{"updateChannel":"rc"} trailing`, blocked: true},
		{name: "two_objects", config: `{"updateChannel":"stable"} {"updateChannel":"rc"}`, blocked: true},
		{name: "empty_file", blocked: true},
		{name: "array", config: `[{"updateChannel":"rc"}]`, blocked: true},
		{name: "string", config: `"rc"`, blocked: true},
		{name: "boolean", config: `{"updateChannel":false}`, blocked: true},
		{name: "number", config: `{"updateChannel":1}`, blocked: true},
		{name: "channel_array", config: `{"updateChannel":["rc"]}`, blocked: true},
		{name: "unknown_channel", config: `{"updateChannel":"beta"}`, blocked: true},
		{name: "missing_jq", config: `{"updateChannel":"rc"}`, missingJQ: true, blocked: true},
		{name: "directory", directory: true, blocked: true},
		{name: "broken_link", brokenLink: true, blocked: true},
		{name: "explicit_stable_over_rc", config: `{"updateChannel":"rc"}`, args: []string{"--stable"}, want: []string{"--stable"}},
		{name: "explicit_rc_over_stable", config: `{"updateChannel":"stable"}`, args: []string{"--rc"}, want: []string{"--rc"}},
		{name: "explicit_prerelease_over_invalid", config: `{"updateChannel":false}`, args: []string{"--prerelease"}, want: []string{"--prerelease"}},
		{name: "explicit_version_over_invalid", config: `{`, args: []string{"--version", "v6.5.0"}, want: []string{"--version", "v6.5.0"}},
		{name: "explicit_source_over_invalid", config: `{`, args: []string{"--source", "main"}, want: []string{"--source", "main"}},
		{name: "explicit_archive_over_invalid", config: `{`, args: []string{"--archive", "/tmp/signed-release.tar.gz"}, want: []string{"--archive", "/tmp/signed-release.tar.gz"}},
		{name: "ordinary_options_keep_rc", config: `{"updateChannel":"rc"}`, args: []string{"--no-auto-update"}, want: []string{"--rc", "--no-auto-update"}},
		{name: "source_marker_over_invalid", config: `{`, marker: "maintenance\n", want: []string{"--source", "maintenance"}},
		{name: "explicit_channel_over_source_marker", config: `{`, marker: "main\n", args: []string{"--stable"}, want: []string{"--stable"}},
		{name: "signature_still_required", config: `{"updateChannel":"rc"}`, badSignature: true, blocked: true},
		{name: "signed_unstamped_latest_still_allowed", config: `{"updateChannel":"rc"}`, servedAsset: "earlier-install.sh", want: []string{"--rc"}},
		{name: "signed_other_asset_is_refused", config: `{"updateChannel":"stable"}`, servedAsset: "pulse-auto-update.sh", blocked: true},
		{name: "help_is_not_an_update", config: `{`, args: []string{"--help"}, want: []string{"--help"}, installerOutput: "Usage: fixture installer [OPTIONS]"},
		{name: "cancel_is_not_an_update", missingConfig: true, installerOutput: "Installation cancelled"},
		{name: "removal_does_not_promise_restart", missingConfig: true, installerOutput: "Pulse removed successfully"},
		{name: "actual_update_keeps_installer_result", args: []string{"--stable"}, want: []string{"--stable"}, installerOutput: "Pulse health confirmed after update"},
		{name: "failed_update_keeps_installer_exit", missingConfig: true, installerOutput: "Pulse restart could not be confirmed", installerExit: 23},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			configDir := filepath.Join(dir, "config")
			if err := os.Mkdir(configDir, 0700); err != nil {
				t.Fatal(err)
			}
			configPath := filepath.Join(configDir, "system.json")
			var configErr error
			switch {
			case tc.directory:
				configErr = os.Mkdir(configPath, 0700)
			case tc.brokenLink:
				configErr = os.Symlink(filepath.Join(dir, "absent"), configPath)
			case !tc.missingConfig:
				configErr = os.WriteFile(configPath, []byte(tc.config), 0600)
			}
			if configErr != nil {
				t.Fatal(configErr)
			}
			if tc.marker != "" {
				if err := os.WriteFile(filepath.Join(dir, "BUILD_FROM_SOURCE"), []byte(tc.marker), 0600); err != nil {
					t.Fatal(err)
				}
			}
			helper := filepath.Join(dir, "update")
			generate := exec.Command(bash, "-c", `source "$INSTALLER_SOURCE"
PINNED_RELEASE_SSH_PUBLIC_KEY="$FIXTURE_PUBLIC_KEY"
setup_update_command
`)
			generate.Env = append(os.Environ(), "INSTALLER_SOURCE="+source, "FIXTURE_PUBLIC_KEY="+strings.TrimSpace(string(publicKey)),
				"PULSE_INSTALL_DIR="+dir, "PULSE_CONFIG_DIR="+configDir, "PULSE_UPDATE_HELPER_PATH="+helper,
				"PULSE_PROFILE_PATH="+filepath.Join(dir, "profile"), "PULSE_BASHRC_PATH="+filepath.Join(dir, "bashrc"))
			if out, err := generate.CombinedOutput(); err != nil {
				t.Fatalf("generate helper: %v\n%s", err, out)
			}
			if out, err := exec.Command(bash, "-n", helper).CombinedOutput(); err != nil {
				t.Fatalf("generated Bash syntax: %v\n%s", err, out)
			}
			curl := `#!/bin/bash
set -eu
url=""
dest=""
https_only=false
https_redirects_only=false
while [[ $# -gt 0 ]]; do
    case "$1" in
        -o) dest="$2"; shift 2 ;;
        https://github.com/rcourtman/Pulse/releases/latest/download/install.sh*) url="$1"; shift ;;
        -q|-fsSL) shift ;;
        --connect-timeout|--max-time) shift 2 ;;
        --proto) [[ "$2" == '=https' ]] || exit 95; https_only=true; shift 2 ;;
        --proto-redir) [[ "$2" == '=https' ]] || exit 95; https_redirects_only=true; shift 2 ;;
        *) exit 98 ;;
    esac
done
[[ -n "$url" && -n "$dest" && "$https_only" == true && "$https_redirects_only" == true ]] || exit 97
printf '%s\n' "$url" >> "$MANUAL_UPDATE_TRANSPORT"
case "$url" in
    *.sshsig) if [[ "$BAD_SIGNATURE" == true ]]; then printf invalid > "$dest"; else cp "$FIXTURE_ASSETS/$SERVED_ASSET.sig" "$dest"; fi ;;
    */install.sh) cp "$FIXTURE_ASSETS/$SERVED_ASSET" "$dest" ;;
    *) exit 96 ;;
esac
`
			if err := execfile.Write(filepath.Join(dir, "curl"), []byte(curl), 0700); err != nil {
				t.Fatal(err)
			}
			path := dir + string(os.PathListSeparator) + os.Getenv("PATH")
			if tc.missingJQ {
				path = dir // parser fails before any non-builtin operation
			}
			calls := filepath.Join(dir, "calls")
			transport := filepath.Join(dir, "transport")
			channel := filepath.Join(dir, "channel")
			servedAsset := tc.servedAsset
			if servedAsset == "" {
				servedAsset = "install.sh"
			}
			cmd := exec.Command(bash, append([]string{helper}, tc.args...)...)
			cmd.Env = append(os.Environ(), "PATH="+path, "FIXTURE_ASSETS="+assets, "MANUAL_UPDATE_CALLS="+calls, "MANUAL_UPDATE_TRANSPORT="+transport, "MANUAL_UPDATE_CHANNEL="+channel,
				"BAD_SIGNATURE="+map[bool]string{true: "true", false: "false"}[tc.badSignature], "SERVED_ASSET="+servedAsset,
				"MANUAL_UPDATE_OUTPUT="+tc.installerOutput, "MANUAL_UPDATE_EXIT="+strconv.Itoa(tc.installerExit))
			out, runErr := cmd.CombinedOutput()
			if tc.blocked {
				if runErr == nil {
					t.Fatalf("invalid preference/signature admitted: %s", out)
				}
				if _, err := os.Stat(calls); !os.IsNotExist(err) {
					t.Fatalf("rejected helper executed installer: %v\n%s", err, out)
				}
				if tc.badSignature || tc.servedAsset != "" {
					// A transport-fixture refusal must not masquerade as proof
					// that the actual SSH verifier rejected a bad signature.
					got, err := os.ReadFile(transport)
					const assetURL = "https://github.com/rcourtman/Pulse/releases/latest/download/install.sh"
					if err != nil || string(got) != assetURL+"\n"+assetURL+".sshsig\n" {
						t.Fatalf("signature control did not fetch both signed inputs: %v, %q\n%s", err, got, out)
					}
					signatureRefused := strings.Contains(string(out), "Cryptographic signature verification failed")
					identityRefused := strings.Contains(string(out), "does not declare itself as the install.sh release asset")
					if tc.badSignature && !signatureRefused {
						t.Fatalf("signature control did not reach the actual verifier: %s", out)
					}
					if tc.servedAsset != "" && (signatureRefused || !identityRefused) {
						t.Fatalf("validly signed %s was not refused for its identity: %s", tc.servedAsset, out)
					}
				} else {
					if _, err := os.Stat(transport); !os.IsNotExist(err) {
						t.Fatalf("invalid preference reached download: %v\n%s", err, out)
					}
					if !strings.Contains(string(out), "saved update channel") || !strings.Contains(string(out), "--stable or --rc") {
						t.Fatalf("missing safe recovery guidance: %s", out)
					}
				}
			} else {
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.installerExit {
					t.Fatalf("helper did not preserve installer exit %d: %v\n%s", tc.installerExit, runErr, out)
				}
				wantOutput := "Updating Pulse...\n"
				if tc.installerOutput != "" {
					wantOutput += tc.installerOutput + "\n"
				}
				if string(out) != wantOutput {
					t.Fatalf("helper altered the installer outcome: got %q, want %q", out, wantOutput)
				}
				got, err := os.ReadFile(calls)
				if err != nil {
					t.Fatal(err)
				}
				want := append([]string{"EXECUTED"}, tc.want...)
				if !reflect.DeepEqual(strings.Split(strings.TrimSuffix(string(got), "\n"), "\n"), want) {
					t.Fatalf("installer args %q, want %q", got, want)
				}
				selected, err := os.ReadFile(channel)
				wantChannel := "stable"
				for _, arg := range tc.want {
					if arg == "--rc" || arg == "--prerelease" {
						wantChannel = "rc"
					}
				}
				if err != nil || strings.TrimSpace(string(selected)) != wantChannel {
					t.Fatalf("installer selected %q: %v, want %s", selected, err, wantChannel)
				}
			}
			if !tc.missingConfig && !tc.directory && !tc.brokenLink {
				got, err := os.ReadFile(configPath)
				if err != nil || string(got) != tc.config {
					t.Fatalf("helper changed configuration: %v, %q", err, got)
				}
			}
		})
	}
}
