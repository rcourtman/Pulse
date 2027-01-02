//go:build !windows

package installtests

import (
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/testutil/execfile"
)

// Execute the actual reference recipes against synthetic peers only. In
// particular, action examples must not acquire an automatic retry or emit a
// private response just because a POST failed or its response was incomplete.
type pulseAPIRequestContract struct {
	name, firstLine, method, uri, input string
}

// Match each copied request to its own transport contract, not its position in
// the guide. Each independent copy needs a contract, even when two sections use
// the same read. Do not deduplicate them out of the executable transport proof.
func pulseAPIRequestContracts() []pulseAPIRequestContract {
	return []pulseAPIRequestContract{
		{"summary", "pulse_api GET /api/state/summary", "GET", "/api/state/summary", ""},
		{"tokens", "pulse_api GET /api/security/tokens", "GET", "/api/security/tokens", ""},
		{"token-expiry", "pulse_api GET /api/security/tokens", "GET", "/api/security/tokens", ""},
		{"connections", "pulse_api GET /api/connections", "GET", "/api/connections", ""},
		{"capabilities", "pulse_api GET /api/agent/resource-capabilities/vm%3A42", "GET", "/api/agent/resource-capabilities/vm%3A42", ""},
		{"plan", "pulse_api POST /api/actions/plan <<'JSON'", "POST", "/api/actions/plan", "heredoc"},
		{"decision", "pulse_api POST /api/actions/act_.../decision <<'JSON'", "POST", "/api/actions/act_.../decision", "heredoc"},
		{"execute", "pulse_api POST /api/actions/act_.../execute <<'JSON'", "POST", "/api/actions/act_.../execute", "heredoc"},
		{"audit", "pulse_api GET '/api/audit/actions?resourceId=vm%3A42&limit=10'", "GET", "/api/audit/actions?resourceId=vm%3A42&limit=10", ""},
		{"events", "pulse_api GET /api/audit/actions/act_.../events", "GET", "/api/audit/actions/act_.../events", ""},
		{"add-node", `pulse_api POST /api/config/nodes < "$node_request_file"`, "POST", "/api/config/nodes", "file"},
		{"validate-token", `pulse_api POST /api/security/validate-token < "$body_file"`, "POST", "/api/security/validate-token", "editor"},
	}
}

type pulseAPIRecipe struct {
	contract pulseAPIRequestContract
	command  string
}

// A private-body recipe prepares its input and calls the helper in one
// subshell so preparation failure cannot fall through to a separate request.
// Catalogue that actual call, not the opening parenthesis, and reject extra
// calls rather than silently omitting them from the transport proof.
func pulseAPIRecipeRequestLine(block string) (string, error) {
	if strings.HasPrefix(block, "(\n") {
		matches := regexp.MustCompile(`(?m)^  (pulse_api .+)$`).FindAllStringSubmatch(block, -1)
		if len(matches) != 1 || strings.Count(block, "pulse_api ") != 1 {
			return "", fmt.Errorf("compound request must contain exactly one private-response helper call")
		}
		return matches[0][1], nil
	}
	firstLine, _, _ := strings.Cut(block, "\n")
	return firstLine, nil
}

func pulseAPIRecipes(doc string) (preparation, helper string, calls []pulseAPIRecipe, err error) {
	contracts := make(map[string][]pulseAPIRequestContract)
	for _, contract := range pulseAPIRequestContracts() {
		contracts[contract.firstLine] = append(contracts[contract.firstLine], contract)
	}
	seen := make(map[string]int)
	for _, match := range regexp.MustCompile("(?s)```bash\n(.*?)```").FindAllStringSubmatch(doc, -1) {
		block := match[1]
		switch {
		case strings.Contains(block, "api-header") && strings.Contains(block, "vi "):
			if preparation != "" {
				return "", "", nil, fmt.Errorf("duplicate credential preparation recipe")
			}
			preparation = block
		case strings.HasPrefix(block, "pulse_api() ("):
			if helper != "" {
				return "", "", nil, fmt.Errorf("duplicate private-response helper")
			}
			helper = block
		case strings.HasPrefix(block, "pulse_api ") || strings.HasPrefix(block, "(\n"):
			firstLine, lineErr := pulseAPIRecipeRequestLine(block)
			if lineErr != nil {
				return "", "", nil, lineErr
			}
			matches, ok := contracts[firstLine]
			if !ok {
				return "", "", nil, fmt.Errorf("request example lacks a transport fixture: %s", firstLine)
			}
			if seen[firstLine] == len(matches) {
				return "", "", nil, fmt.Errorf("duplicate request example: %s", matches[0].name)
			}
			contract := matches[seen[firstLine]]
			seen[firstLine]++
			calls = append(calls, pulseAPIRecipe{contract, block})
		case strings.Contains(block, "pulse_api "):
			return "", "", nil, fmt.Errorf("request example must start with the private-response helper")
		case strings.Contains(block, "curl "):
			return "", "", nil, fmt.Errorf("request bypasses the private-response helper")
		}
	}
	if preparation == "" || helper == "" {
		return "", "", nil, fmt.Errorf("missing credential preparation or private-response helper")
	}
	for firstLine, matches := range contracts {
		if seen[firstLine] != len(matches) {
			return "", "", nil, fmt.Errorf("missing request example: %s", matches[seen[firstLine]].name)
		}
	}
	return
}

func pulseAPIReferenceDocument(t *testing.T) string {
	t.Helper()
	doc, err := os.ReadFile(repoFile("docs", "API.md"))
	if err != nil {
		t.Fatal(err)
	}
	mirror, err := os.ReadFile(repoFile("frontend-modern", "public", "docs", "API.md"))
	if err != nil || string(doc) != string(mirror) {
		t.Fatal("shipped API reference differs from the tested recipes")
	}
	return string(doc)
}

func pulseAPIReference(t *testing.T) (string, string, []pulseAPIRecipe) {
	t.Helper()
	prep, helper, calls, err := pulseAPIRecipes(pulseAPIReferenceDocument(t))
	if err != nil {
		t.Fatal(err)
	}
	return prep, helper, calls
}

func TestPulseAPIGuidanceRecipeCatalogueIsCompleteAndOrderIndependent(t *testing.T) {
	t.Parallel()
	doc := pulseAPIReferenceDocument(t)
	prep, helper, calls := pulseAPIReference(t)
	fence := func(block string) string { return "```bash\n" + block + "```\n" }
	reordered := fence(prep) + fence(helper)
	for i := len(calls) - 1; i >= 0; i-- {
		reordered += fence(calls[i].command)
	}
	// Change the second copy specifically. A valid recovery read must not hide
	// an unsafe expiry example just because both normally call the same route.
	beforeExpiry, expiry, found := strings.Cut(doc, "## Checking a saved token’s expiry\n")
	if !found {
		t.Fatal("saved-expiry section is missing")
	}
	withExpiry := func(section string) string {
		return beforeExpiry + "## Checking a saved token’s expiry\n" + section
	}
	cases := []struct{ name, doc, wantError string }{
		{"current", doc, ""},
		{"reordered", reordered, ""},
		{"missing preparation", strings.Replace(doc, prep, "", 1), "missing credential preparation"},
		{"missing helper", strings.Replace(doc, helper, "", 1), "missing credential preparation"},
		{"duplicate preparation", doc + fence(prep), "duplicate credential preparation"},
		{"duplicate helper", doc + fence(helper), "duplicate private-response helper"},
		{"unqualified request", doc + fence("pulse_api GET /api/unqualified\n"), "lacks a transport fixture"},
		{"hidden request", doc + fence("# Request\npulse_api GET /api/state/summary\n"), "must start with"},
		{"direct curl", doc + fence("curl --disable http://127.0.0.1:7655/api/state/summary\n"), "bypasses"},
		{"changed method", strings.Replace(doc, "pulse_api GET /api/state/summary\n", "pulse_api PUT /api/state/summary\n", 1), "lacks a transport fixture"},
		{"changed recovery method", strings.Replace(doc, "pulse_api GET /api/security/tokens\n", "pulse_api POST /api/security/tokens\n", 1), "lacks a transport fixture"},
		{"changed recovery endpoint", strings.Replace(doc, "pulse_api GET /api/security/tokens\n", "pulse_api GET /api/security/tokens/another-id\n", 1), "lacks a transport fixture"},
		{"changed expiry method", withExpiry(strings.Replace(expiry, "pulse_api GET /api/security/tokens\n", "pulse_api POST /api/security/tokens\n", 1)), "lacks a transport fixture"},
		{"changed expiry endpoint", withExpiry(strings.Replace(expiry, "pulse_api GET /api/security/tokens\n", "pulse_api GET /api/security/tokens/another-id\n", 1)), "lacks a transport fixture"},
		{"missing expiry read", withExpiry(strings.Replace(expiry, "pulse_api GET /api/security/tokens\n", "", 1)), "missing request example"},
		{"changed node input", strings.Replace(doc, `pulse_api POST /api/config/nodes < "$node_request_file"`, "pulse_api POST /api/config/nodes", 1), "lacks a transport fixture"},
		{"changed validation method", strings.Replace(doc, "pulse_api POST /api/security/validate-token", "pulse_api GET /api/security/validate-token", 1), "lacks a transport fixture"},
		{"changed validation input", strings.Replace(doc, `pulse_api POST /api/security/validate-token < "$body_file"`, "pulse_api POST /api/security/validate-token", 1), "lacks a transport fixture"},
		{"extra compound request", strings.Replace(doc, "  pulse_api POST /api/security/validate-token", "  pulse_api GET /api/state/summary\n  pulse_api POST /api/security/validate-token", 1), "exactly one"},
		{"missing compound request", strings.Replace(doc, `  pulse_api POST /api/security/validate-token < "$body_file"`, "  :", 1), "exactly one"},
	}
	for _, call := range calls {
		cases = append(cases,
			struct{ name, doc, wantError string }{"missing " + call.contract.name, strings.Replace(doc, call.command, "", 1), "missing request example"},
			struct{ name, doc, wantError string }{"duplicate " + call.contract.name, doc + fence(call.command), "duplicate request example"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, got, err := pulseAPIRecipes(tc.doc)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("recipe catalogue error = %v, want %q", err, tc.wantError)
				}
				return
			}
			if err != nil || len(got) != len(pulseAPIRequestContracts()) {
				t.Fatalf("complete catalogue rejected: %v", err)
			}
			for _, call := range got {
				line, lineErr := pulseAPIRecipeRequestLine(call.command)
				if lineErr != nil || line != call.contract.firstLine {
					t.Fatal("request was bound to another example's transport contract")
				}
			}
		})
	}
}

func runPulseAPIRecipe(t *testing.T, script, home, bin string, extraEnv ...string) (string, int) {
	t.Helper()
	result, err := observeGuidanceRecipe(t, script, home, bin, guidanceRecipeLimits(20*time.Second), extraEnv...)
	if err != nil {
		t.Fatalf("API recipe observation failed: %v; %s", err, result.summary())
	}
	return result.output, result.exit
}

// These cases own their files, command environments and synthetic peers. Use
// Go's existing -parallel budget; retain the real request/TERM/KILL deadlines
// and begin each fixture watchdog only after its case is admitted.
func TestPulseAPIGuidancePreparationIsPrivateAndFailClosed(t *testing.T) {
	t.Parallel()
	prep, _, _ := pulseAPIReference(t)
	for _, mode := range []string{"new", "existing", "config symlink", "directory symlink", "file symlink", "dangling symlink", "non-regular", "mkdir failure", "chmod failure", "touch failure", "editor failure"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			home, bin := t.TempDir(), t.TempDir()
			dir := filepath.Join(home, ".config", "pulse")
			file := filepath.Join(dir, "api-header")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if mode == "new" || mode == "mkdir failure" {
				if err := os.Remove(dir); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "existing" {
				if err := os.WriteFile(file, []byte("synthetic-existing-header"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "non-regular" {
				if err := os.Mkdir(file, 0700); err != nil {
					t.Fatal(err)
				}
			}
			target := filepath.Join(home, "unchanged")
			if strings.Contains(mode, "symlink") {
				link := file
				if mode == "config symlink" || mode == "directory symlink" {
					link = dir
					if mode == "config symlink" {
						link = filepath.Join(home, ".config")
					}
					if err := os.Remove(dir); err != nil {
						t.Fatal(err)
					}
					if mode == "config symlink" {
						if err := os.Remove(link); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.Mkdir(target, 0755); err != nil {
						t.Fatal(err)
					}
				} else if mode == "file symlink" {
					if err := os.WriteFile(target, []byte("synthetic-existing-header"), 0644); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
			}
			edited := filepath.Join(home, "editor-started")
			editor := "#!/bin/sh\nprintf started > \"$API_EDITED\"\n"
			if mode == "editor failure" {
				editor += "exit 7\n"
			}
			if err := execfile.Write(filepath.Join(bin, "vi"), []byte(editor), 0700); err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(mode, " failure") && mode != "editor failure" {
				name := strings.TrimSuffix(mode, " failure")
				if err := execfile.Write(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 7\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			output, exit := runPulseAPIRecipe(t, prep, home, bin, "API_EDITED="+edited)
			_, editorErr := os.Stat(edited)
			if mode == "new" || mode == "existing" {
				if exit != 0 || editorErr != nil {
					t.Fatalf("safe preparation failed: exit %d", exit)
				}
				for path, perm := range map[string]os.FileMode{dir: 0700, file: 0600} {
					info, err := os.Stat(path)
					if err != nil || info.Mode().Perm() != perm {
						t.Fatal("credential paths are not private")
					}
				}
				if mode == "existing" {
					data, err := os.ReadFile(file)
					if err != nil || string(data) != "synthetic-existing-header" {
						t.Fatal("preparation did not preserve the existing header")
					}
				}
			} else if exit == 0 || (mode != "editor failure" && !os.IsNotExist(editorErr)) {
				t.Fatal("unsafe or failed preparation reached the editor or succeeded")
			}
			if mode == "file symlink" {
				data, err := os.ReadFile(target)
				info, statErr := os.Stat(target)
				if err != nil || statErr != nil || string(data) != "synthetic-existing-header" || info.Mode().Perm() != 0644 {
					t.Fatal("preparation modified the symlink target")
				}
			}
			if mode == "config symlink" || mode == "directory symlink" {
				info, err := os.Stat(target)
				if err != nil || info.Mode().Perm() != 0755 {
					t.Fatal("preparation changed the target directory")
				}
			}
			if strings.Contains(output, "synthetic-existing-header") {
				t.Fatal("preparation disclosed a header")
			}
		})
	}
}

func TestPulseAPIGuidanceHelperStopsBeforeCurlOnUnsafeFilesOrPreparation(t *testing.T) {
	t.Parallel()
	_, helper, _ := pulseAPIReference(t)
	for _, mode := range []string{"missing", "file symlink", "config symlink", "directory symlink", "non-regular", "chmod failure", "mktemp failure", "unsupported method", "unsupported standard method", "full URL", "extra argument"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			home, bin := t.TempDir(), t.TempDir()
			dir := filepath.Join(home, ".config", "pulse")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "api-header")
			if mode != "missing" && mode != "file symlink" && mode != "non-regular" {
				if err := os.WriteFile(file, []byte("synthetic-header"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "file symlink" {
				if err := os.Symlink(filepath.Join(home, "absent"), file); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "config symlink" || mode == "directory symlink" {
				link := dir
				if mode == "config symlink" {
					link = filepath.Join(home, ".config")
				}
				if err := os.Rename(link, link+"-retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(link+"-retained", link); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "non-regular" {
				if err := os.Mkdir(file, 0700); err != nil {
					t.Fatal(err)
				}
			}
			called := filepath.Join(home, "curl-called")
			if err := execfile.Write(filepath.Join(bin, "curl"), []byte("#!/bin/sh\nprintf started > \"$API_CALLED\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(mode, " failure") {
				if err := execfile.Write(filepath.Join(bin, strings.TrimSuffix(mode, " failure")), []byte("#!/bin/sh\nexit 7\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			call := "pulse_api GET /api/state/summary"
			switch mode {
			case "unsupported method":
				// Use a sentinel rather than a standard HTTP verb: existing
				// token-edit and RBAC recipes legitimately support PATCH/PUT/DELETE.
				call = "pulse_api UNSUPPORTED /api/actions/act_example"
			case "unsupported standard method":
				call = "pulse_api TRACE /api/actions/act_example"
			case "full URL":
				call = "pulse_api GET https://not-this-instance.invalid/api/state"
			case "extra argument":
				call += " --location"
			}
			// Bash disables implicit errexit inside functions used as conditions.
			// The documented helper must still stop on chmod/mktemp failure.
			script := helper + "\nif " + call + "; then exit 0; else exit $?; fi\n"
			_, exit := runPulseAPIRecipe(t, script, home, bin, "API_CALLED="+called)
			if mode == "unsupported method" && exit != 2 {
				t.Fatalf("unsupported method exit %d, want usage rejection 2", exit)
			}
			_, err := os.Stat(called)
			if exit == 0 || !os.IsNotExist(err) {
				t.Fatal("invalid input or failed preparation reached curl")
			}
		})
	}
}

type apiRecipeRequest struct{ method, uri, token, contentType, body string }

func TestPulseAPIGuidanceCopiedRequestsKeepResponsesPrivateAndOneShot(t *testing.T) {
	t.Parallel()
	_, helper, calls := pulseAPIReference(t)
	for _, call := range calls {
		for _, scenario := range []string{"success", "401", "403", "redirect", "partial", "untrusted HTTPS", "trusted HTTPS"} {
			t.Run(call.contract.name+"/"+scenario, func(t *testing.T) {
				t.Parallel()
				home, bin := t.TempDir(), t.TempDir()
				dir := filepath.Join(home, ".config", "pulse")
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				const token = "synthetic-fixture-secret"
				const response = `{"token":"synthetic-fixture-secret","resource":"private-fixture-name","audit":"private-fixture-event"}`
				if err := os.WriteFile(filepath.Join(dir, "api-header"), []byte("X-API-Token: "+token+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
				retained := filepath.Join(dir, "api-response.retained")
				if err := os.WriteFile(retained, []byte("previous-result"), 0600); err != nil {
					t.Fatal(err)
				}
				capture, trace := filepath.Join(home, "argv"), filepath.Join(home, "trace")
				realCurl, err := exec.LookPath("curl")
				if err != nil {
					t.Fatal("curl is required to verify copied API requests")
				}
				wrapper := "#!/bin/sh\nprintf '%s\\0' \"$@\" > \"$API_ARGV\"\nexec \"$API_CURL\" \"$@\"\n"
				if err := execfile.Write(filepath.Join(bin, "curl"), []byte(wrapper), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(home, ".curlrc"), []byte("insecure\nlocation\ntrace = "+trace+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				requests := make(chan apiRecipeRequest, 4)
				handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					requests <- apiRecipeRequest{r.Method, r.URL.RequestURI(), r.Header.Get("X-API-Token"), r.Header.Get("Content-Type"), string(body)}
					switch scenario {
					case "401":
						w.WriteHeader(http.StatusUnauthorized)
					case "403":
						w.WriteHeader(http.StatusForbidden)
					case "redirect":
						w.Header().Set("Location", "/should-not-receive-header")
						w.WriteHeader(http.StatusFound)
					case "partial":
						w.Header().Set("Content-Length", fmt.Sprint(len(response)+100))
					}
					_, _ = io.WriteString(w, response)
				})
				var server *httptest.Server
				recipe := helper
				if strings.Contains(scenario, "HTTPS") {
					server = httptest.NewUnstartedServer(handler)
					server.Config.ErrorLog = log.New(io.Discard, "", 0)
					server.StartTLS()
					recipe = strings.Replace(recipe, "--proto '=http' --noproxy 127.0.0.1", "--proto '=https'", 1)
					if scenario == "trusted HTTPS" {
						ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
						if err := os.WriteFile(filepath.Join(home, "ca.pem"), ca, 0600); err != nil {
							t.Fatal(err)
						}
						recipe = strings.Replace(recipe, "curl --disable ", `curl --disable --cacert "$HOME/ca.pem" `, 1)
					}
				} else {
					server = httptest.NewServer(handler)
				}
				t.Cleanup(server.Close)
				recipe = strings.Replace(recipe, "http://127.0.0.1:7655", server.URL, 1)
				extra := []string{"API_ARGV=" + capture, "API_CURL=" + realCurl}
				contentType, body := "", ""
				var nodeInput string
				switch call.contract.input {
				case "heredoc":
					contentType = "application/json"
					_, body, _ = strings.Cut(call.command, "<<'JSON'\n")
					body = strings.TrimSuffix(body, "JSON\n")
				case "file":
					// Fixed, non-credential body bytes test the private-file
					// transport. The node guide's schema/trust specimen and
					// preparation are independently covered by test_node_api_docs.py.
					contentType, body = "application/json", "{\"fixture\":\"node-api-doc-fixture\"}\n"
					file, err := os.CreateTemp(home, "node-request-*.json")
					if err != nil {
						t.Fatal(err)
					}
					info, err := file.Stat()
					if err != nil || info.Mode().Perm() != 0600 {
						_ = file.Close()
						t.Fatal("node input must be private before writing")
					}
					_, writeErr := io.WriteString(file, body)
					closeErr := file.Close()
					if writeErr != nil || closeErr != nil {
						t.Fatal("could not prepare the synthetic node input")
					}
					nodeInput = file.Name()
					extra = append(extra, "node_request_file="+nodeInput)
				case "editor":
					contentType, body = "application/json", "{\"token\":\"synthetic-body-token\"}\n"
					// Exercise the complete copied preparation, including its
					// fresh private file, without opening an interactive editor.
					editor := "#!/bin/sh\n[ \"$#\" -eq 1 ] || exit 7\n" +
						"[ \"$(stat -c %a \"$1\")\" = 600 ] || exit 8\n" +
						"[ ! -s \"$1\" ] || exit 9\n" +
						"printf '%s' \"$API_BODY\" > \"$1\"\n"
					if err := execfile.Write(filepath.Join(bin, "vi"), []byte(editor), 0700); err != nil {
						t.Fatal(err)
					}
					extra = append(extra, "API_BODY="+body)
				}
				if !strings.Contains(scenario, "HTTPS") {
					// The local recipe must not send credentials to an ambient proxy.
					extra = append(extra, "http_proxy=http://127.0.0.1:1", "ALL_PROXY=http://127.0.0.1:1")
				}
				output, exit := runPulseAPIRecipe(t, recipe+"\n"+call.command, home, bin, extra...)
				wantExit := map[string]int{"success": 0, "401": 22, "403": 22, "redirect": 1, "partial": 18, "untrusted HTTPS": 60, "trusted HTTPS": 0}[scenario]
				if exit != wantExit {
					t.Fatalf("request exit %d, want %d", exit, wantExit)
				}
				argv, err := os.ReadFile(capture)
				if err != nil || !strings.HasPrefix(string(argv), "--disable\x00") {
					t.Fatal("curl did not ignore configuration first")
				}
				for _, sensitive := range []string{token, "private-fixture-name", "private-fixture-event", "node-api-doc-fixture", "synthetic-body-token"} {
					if strings.Contains(output, sensitive) || strings.Contains(string(argv), sensitive) {
						t.Fatal("request printed private credentials or response data")
					}
				}
				if _, err := os.Stat(trace); !os.IsNotExist(err) {
					t.Fatal("local curl configuration enabled tracing")
				}
				responses, err := filepath.Glob(filepath.Join(dir, "api-response.??????"))
				if err != nil || len(responses) != 1 || !strings.Contains(output, responses[0]) {
					t.Fatal("response was not saved to one new, reported private file")
				}
				for path, perm := range map[string]os.FileMode{dir: 0700, filepath.Join(dir, "api-header"): 0600, responses[0]: 0600} {
					info, err := os.Stat(path)
					if err != nil || info.Mode().Perm() != perm {
						t.Fatal("request paths are not private")
					}
				}
				if data, err := os.ReadFile(retained); err != nil || string(data) != "previous-result" {
					t.Fatal("request replaced an earlier response")
				}
				if nodeInput != "" {
					data, readErr := os.ReadFile(nodeInput)
					info, statErr := os.Stat(nodeInput)
					if readErr != nil || statErr != nil || string(data) != body || info.Mode().Perm() != 0600 {
						t.Fatal("request changed its private node input")
					}
				}
				if call.contract.input == "editor" {
					files, err := filepath.Glob(filepath.Join(dir, "api-body.??????"))
					if err != nil || len(files) != 1 || !strings.Contains(output, files[0]) {
						t.Fatal("secret body was not saved to one new, reported private file")
					}
					data, readErr := os.ReadFile(files[0])
					info, statErr := os.Stat(files[0])
					if readErr != nil || statErr != nil || string(data) != body || info.Mode().Perm() != 0600 {
						t.Fatal("request changed or exposed its private validation input")
					}
				}
				if scenario == "untrusted HTTPS" {
					if len(requests) != 0 {
						t.Fatal("untrusted TLS peer received credentials")
					}
				} else {
					if len(requests) != 1 {
						t.Fatal("request was missing, redirected or retried")
					}
					got := <-requests
					if got != (apiRecipeRequest{call.contract.method, call.contract.uri, token, contentType, body}) {
						t.Fatal("request method, endpoint, private header or JSON body differs from the example")
					}
					if data, err := os.ReadFile(responses[0]); err != nil || string(data) != response {
						t.Fatal("HTTP response, including failure or partial body, was not retained privately")
					}
				}
			})
		}
	}
}

func TestPulseAPIGuidanceMissingNodeInputStopsBeforeCurl(t *testing.T) {
	t.Parallel()
	_, helper, calls := pulseAPIReference(t)
	home, bin := t.TempDir(), t.TempDir()
	dir := filepath.Join(home, ".config", "pulse")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "api-header"), []byte("X-API-Token: synthetic-header\n"), 0600); err != nil {
		t.Fatal(err)
	}
	called := filepath.Join(home, "curl-called")
	if err := execfile.Write(filepath.Join(bin, "curl"), []byte("#!/bin/sh\nprintf started > \"$API_CALLED\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, call := range calls {
		if call.contract.name != "add-node" {
			continue
		}
		_, exit := runPulseAPIRecipe(t, helper+"\n"+call.command, home, bin,
			"node_request_file="+filepath.Join(home, "absent.json"), "API_CALLED="+called)
		if _, err := os.Stat(called); exit == 0 || !os.IsNotExist(err) {
			t.Fatal("missing private node input reached curl or succeeded")
		}
		responses, err := filepath.Glob(filepath.Join(dir, "api-response.*"))
		if err != nil || len(responses) != 0 {
			t.Fatal("missing node input entered the request helper")
		}
		return
	}
	t.Fatal("node request recipe is missing")
}

// Only the stalled loopback fixture can use this clock. Validate the actual
// curl invocation from the copied recipe before changing its transfer limit
// from the documented 20 seconds to 5. Any additional option, including a
// retry, must fail before real curl runs.
const timedOutAPIPOSTFixture = `#!/usr/bin/env bash
set -euo pipefail
args=("$@")
response_file=${args[16]-}
expected=(--disable --fail-with-body --silent --show-error --globoff
  --proto '=http' --noproxy 127.0.0.1 --connect-timeout 5 --max-time 20
  --header "@$HOME/.config/pulse/api-header" --output "$response_file" --write-out '%{http_code}'
  --header 'Content-Type: application/json' --request POST --data-binary @- "$PULSE_API_FIXTURE_URL")
reject() { printf 'Unexpected copied API curl arguments.\n' >&2; exit 97; }
[[ "$response_file" == "$HOME"/.config/pulse/api-response.?????? ]] || reject
[[ "${#args[@]}" == "${#expected[@]}" ]] || reject
for i in "${!expected[@]}"; do
  [[ "${args[i]}" == "${expected[i]}" ]] || reject
done
args[12]=5 # Replace only the admitted --max-time value.
exec "$PULSE_API_FIXTURE_CURL" "${args[@]}"
`

func TestPulseAPIGuidanceTimedOutPOSTIsNotRepeated(t *testing.T) {
	t.Parallel()
	_, helper, calls := pulseAPIReference(t)
	var execute string
	for _, call := range calls {
		if call.contract.name == "execute" {
			execute = call.command
		}
	}
	if execute == "" {
		t.Fatal("execution request recipe is missing")
	}
	realCurl, err := exec.LookPath("curl")
	if err != nil {
		t.Fatal("curl is required for the copied API POST")
	}

	for _, tc := range []struct {
		name, old, replacement string
	}{
		{name: "stalled_response"},
		{"changed_connect_limit", "--connect-timeout 5", "--connect-timeout 4"},
		{"changed_transfer_limit", "--max-time 20", "--max-time 30"},
		{"added_retry", "--max-time 20", "--max-time 20 --retry 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const token, partial = "synthetic-timeout-secret", "private-partial-response"
			home, bin := t.TempDir(), t.TempDir()
			dir := filepath.Join(home, ".config", "pulse")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "api-header"), []byte("X-API-Token: "+token+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := execfile.Write(filepath.Join(bin, "curl"), []byte(timedOutAPIPOSTFixture), 0700); err != nil {
				t.Fatal(err)
			}
			const endpoint = "/api/actions/act_.../execute"
			var requests, invalid atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				_, err := io.Copy(io.Discard, r.Body)
				if err != nil || r.Method != http.MethodPost || r.URL.RequestURI() != endpoint ||
					r.Header.Get("X-API-Token") != token || r.Header.Get("Content-Type") != "application/json" {
					invalid.Add(1)
				}
				w.Header().Set("Content-Length", "100")
				_, _ = io.WriteString(w, partial)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer server.Close()
			recipe := strings.Replace(helper, "http://127.0.0.1:7655", server.URL, 1)
			if tc.old != "" {
				recipe = strings.Replace(recipe, tc.old, tc.replacement, 1)
			}
			// Delayed preparation is covered separately by the observer's
			// phase-separation test, not by sleeping before each real request.
			result, err := observeGuidanceRecipe(t, recipe+"\n"+execute, home, bin, guidanceRecipeLimits(5*time.Second),
				"PULSE_API_FIXTURE_URL="+server.URL+endpoint, "PULSE_API_FIXTURE_CURL="+realCurl)
			if err != nil || !result.terminal || !result.outputComplete || result.signal != "" ||
				result.curlStarts != 1 || result.curlEnds != 1 {
				t.Fatalf("copied POST did not reach a complete terminal observation: %v; %s", err, result.summary())
			}
			t.Log(result.summary())
			if strings.Contains(result.output, partial) || strings.Contains(result.output, token) {
				t.Fatal("POST disclosed a private body or credential")
			}
			if tc.old != "" {
				if result.exit != 97 || requests.Load() != 0 || !strings.Contains(result.output, "Unexpected copied API curl arguments.") {
					t.Fatal("fixture did not reject changed request arguments before sending")
				}
				return
			}
			if result.exit != 28 || requests.Load() != 1 || invalid.Load() != 0 {
				t.Fatalf("real curl did not time out on exactly one copied POST: requests=%d invalid=%d; %s",
					requests.Load(), invalid.Load(), result.summary())
			}
			responses, err := filepath.Glob(filepath.Join(dir, "api-response.??????"))
			if err != nil || len(responses) != 1 || !strings.Contains(result.output, responses[0]) {
				t.Fatal("timed-out POST did not report one retained response")
			}
			info, err := os.Stat(responses[0])
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("timed-out POST did not retain a private response")
			}
			if data, err := os.ReadFile(responses[0]); err != nil || string(data) != partial {
				t.Fatal("partial response was not retained for private reconciliation")
			}
			t.Log("documented 5s connect and 20s request bounds admitted; real curl exit 28 on the 5s fixture clock, one POST and exact private partial bytes")
		})
	}
}

func TestPulseAPIGuidanceExactParentPrintsPrivateResponse(t *testing.T) {
	t.Parallel()
	inputs := os.Getenv("PULSE_PROOF_INPUTS")
	if inputs == "" {
		t.Skip("exact-parent input is provided by the candidate source proof")
	}
	old, err := os.ReadFile(filepath.Join(inputs, "api-parent.md"))
	if os.IsNotExist(err) {
		t.Skip("unrelated proof input does not supply the exact parent")
	}
	if err != nil {
		t.Fatal(err)
	}
	var request string
	for _, match := range regexp.MustCompile("(?s)```bash\n(.*?)```").FindAllStringSubmatch(string(old), -1) {
		if strings.Contains(match[1], "/api/state/summary") && strings.Contains(match[1], "curl ") {
			request = match[1]
			break
		}
	}
	if request == "" {
		t.Fatal("exact old reference summary command is missing")
	}
	home, bin := t.TempDir(), t.TempDir()
	dir := filepath.Join(home, ".config", "pulse")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "api-header"), []byte("X-API-Token: synthetic-parent-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const response = "synthetic-parent-secret private-parent-resource"
	requests := make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- struct{}{}
		if r.Header.Get("X-API-Token") != "synthetic-parent-secret" {
			w.WriteHeader(http.StatusUnauthorized)
		}
		_, _ = io.WriteString(w, response)
	}))
	defer server.Close()
	request = strings.Replace(request, "http://127.0.0.1:7655", server.URL, 1)
	output, exit := runPulseAPIRecipe(t, request, home, bin)
	if exit != 0 || len(requests) != 1 || !strings.Contains(output, response) {
		t.Fatal("exact parent did not reproduce the private-response console exposure")
	}
}

func TestPulseAPIGuidanceRejectsExactOldReference(t *testing.T) {
	t.Parallel()
	inputs := os.Getenv("PULSE_PROOF_INPUTS")
	if inputs == "" {
		t.Skip("exact-parent input is provided by the candidate source proof")
	}
	old, err := os.ReadFile(filepath.Join(inputs, "api-parent.md"))
	if os.IsNotExist(err) {
		t.Skip("unrelated proof input does not supply the exact parent")
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := pulseAPIRecipes(string(old)); err == nil {
		t.Fatal("old direct, unbounded console-response examples were accepted")
	}
}
