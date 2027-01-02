package installtests

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestInstallPS1PreparedBinaryRuntime(t *testing.T) {
	powerShell := nativeInstallerPowerShell(t)
	for _, conflictingModule := range []bool{false, true} {
		name := "ambient environment"
		if conflictingModule {
			name = "conflicting parent module"
		}
		t.Run(name, func(t *testing.T) {
			if conflictingModule {
				// Model a parent engine's incompatible Utility module. A Go
				// child must not inherit it into Windows PowerShell 5.1.
				modules := t.TempDir()
				module := filepath.Join(modules, "Microsoft.PowerShell.Utility")
				if err := os.Mkdir(module, 0700); err != nil {
					t.Fatal(err)
				}
				for file, source := range map[string]string{
					"Microsoft.PowerShell.Utility.psd1": "@{ RootModule = 'Microsoft.PowerShell.Utility.psm1'; ModuleVersion = '99.0.0'; FunctionsToExport = @('Get-FileHash') }",
					"Microsoft.PowerShell.Utility.psm1": "function Get-FileHash { throw 'Unexpected parent Utility module' }\nExport-ModuleMember -Function Get-FileHash\n",
				} {
					if err := os.WriteFile(filepath.Join(module, file), []byte(source), 0600); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("PSModulePath", modules+string(os.PathListSeparator)+os.Getenv("PSModulePath"))
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cmd := nativeInstallerCommand(ctx, powerShell, "-NoLogo", "-NoProfile", "-NonInteractive", "-File",
				repoFile("scripts", "installtests", "windows_binary_preparation_controls.ps1"),
				"-InstallerPath", repoFile("scripts", "install.ps1"), "-TempDir", t.TempDir())
			output, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(output), "PASS all 10 Windows binary preparation controls and inherited-ACL/unique-stage controls") {
				t.Fatalf("production Windows binary preparation controls failed: %v\n%s", err, output)
			}
			t.Logf("%s", output)
		})
	}
}

// A Go process launched from PowerShell 7 can inherit that engine's module
// search path. Unlike a direct pwsh -> powershell.exe launch, Go does not
// remove it. Let Windows PowerShell 5.1 rebuild its own native module path;
// preserve all other environment entries, including fixture input variables.
func nativeInstallerEnvironment(inherited []string) []string {
	env := make([]string, 0, len(inherited))
	for _, entry := range inherited {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, "PSModulePath") {
			env = append(env, entry)
		}
	}
	return env
}

func nativeInstallerCommand(ctx context.Context, powerShell string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, powerShell, args...)
	cmd.Env = nativeInstallerEnvironment(os.Environ())
	return cmd
}

var errInstallerPowerShellPlatform = errors.New("installer runtime checks require native Windows PowerShell 5.1")

func findNativeInstallerPowerShell(goos string, lookPath func(string) (string, error)) (string, error) {
	// These Windows installer/SCM controls are not Unix runtime contracts. An
	// optional, rolling pwsh on a Unix image neither exercises nor substitutes
	// for Windows PowerShell 5.1. Keep portable source checks on every platform.
	if goos != "windows" {
		return "", errInstallerPowerShellPlatform
	}
	return lookPath("powershell.exe")
}

// Windows proof is specifically the supported legacy engine. Missing or newer
// PowerShell must fail on Windows, not skip or fall back to PowerShell 7.
func nativeInstallerPowerShell(t *testing.T) string {
	t.Helper()
	powerShell, err := findNativeInstallerPowerShell(runtime.GOOS, exec.LookPath)
	if errors.Is(err, errInstallerPowerShellPlatform) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatalf("native Windows installer proof requires Windows PowerShell 5.1: %v", err)
	}
	cmd := nativeInstallerCommand(context.Background(), powerShell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
		`if ($PSVersionTable.PSEdition -ne 'Desktop' -or $PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1) { throw 'Windows PowerShell 5.1 required' }; Write-Output $PSVersionTable.PSVersion.ToString()`)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Windows installer proof selected the wrong engine: %v\n%s", err, output)
	}
	t.Logf("Windows PowerShell %s", strings.TrimSpace(string(output)))
	return powerShell
}

// Observe the same process that parses the installer, not a separate version
// probe that could succeed while the parser fails. Only fixed runtime fields
// are emitted: no environment, command history, machine name or filesystem paths.
const powerShellParserCommand = `try {
  $pulseParserEngine = [System.Management.Automation.PSObject].Assembly
  $pulseParserIdentity = [ordered]@{
    powershell_version = $PSVersionTable.PSVersion.ToString()
    edition = $PSVersionTable.PSEdition
    dotnet_version = [Environment]::Version.ToString()
    process_bits = [IntPtr]::Size * 8
    process_architecture = if ($PSVersionTable.PSEdition -eq 'Core') { [System.Runtime.InteropServices.RuntimeInformation]::ProcessArchitecture.ToString() } else { 'unavailable' }
    engine_version = $pulseParserEngine.GetName().Version.ToString()
    engine_mvid = $pulseParserEngine.ManifestModule.ModuleVersionId.ToString()
    engine_sha256 = (Get-FileHash -LiteralPath $pulseParserEngine.Location -Algorithm SHA256 -ErrorAction Stop).Hash.ToLowerInvariant()
  }
  [Console]::Out.WriteLine('PULSE_PARSER_RUNTIME ' + (ConvertTo-Json -InputObject $pulseParserIdentity -Compress))
} catch {
  [Console]::Out.WriteLine('PULSE_PARSER_RUNTIME unavailable')
}
[Console]::Out.Flush()
$errors = $null; [System.Management.Automation.Language.Parser]::ParseFile($env:PULSE_PARSER_CHECK_PATH, [ref]$null, [ref]$errors) > $null; if ($errors.Count) { $errors | ForEach-Object { Write-Error $_.ToString() }; exit 1 }`

func newPowerShellParserCheck(powerShell, scriptPath string) *exec.Cmd {
	cmd := nativeInstallerCommand(context.Background(), powerShell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", powerShellParserCommand)
	// The path stays data even when a checkout name contains PowerShell syntax.
	cmd.Env = append(cmd.Environ(), "PULSE_PARSER_CHECK_PATH="+scriptPath)
	return cmd
}

func parserFileIdentity(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return "unavailable"
	}
	defer file.Close()
	digest := sha256.New()
	size, err := io.Copy(digest, file)
	if err != nil {
		return "unavailable"
	}
	return fmt.Sprintf("sha256=%x bytes=%d", digest.Sum(nil), size)
}

func observePowerShellParser(cmd *exec.Cmd, scriptPath string, logf func(string, ...any)) error {
	// These on-disk identities survive a failure before PowerShell can report
	// its loaded engine. They do not claim that the engine started or parsed.
	logf("PowerShell parser input: os=%s arch=%s executable=(%s) script=(%s)",
		runtime.GOOS, runtime.GOARCH, parserFileIdentity(cmd.Path), parserFileIdentity(scriptPath))
	started := time.Now()
	output, err := cmd.CombinedOutput()
	state := "unavailable"
	exitCode := -1
	if cmd.ProcessState != nil {
		state = cmd.ProcessState.String()
		exitCode = cmd.ProcessState.ExitCode()
	}
	logf("PowerShell parser completion: elapsed_ms=%d exit_code=%d state=%s output_bytes=%d",
		time.Since(started).Milliseconds(), exitCode, state, len(output))
	if len(output) > 0 {
		logf("%s", output)
	}
	// Diagnostics neither retry a failed process nor replace its actual result.
	return err
}

func TestInstallPS1ParsesWithPowerShell(t *testing.T) {
	t.Parallel()
	pwsh := nativeInstallerPowerShell(t)

	scriptPath := repoFile("scripts", "install.ps1")
	if err := observePowerShellParser(newPowerShellParserCheck(pwsh, scriptPath), scriptPath, t.Logf); err != nil {
		t.Fatalf("install.ps1 failed PowerShell parser check: %v", err)
	}
}

func TestInstallPS1KeepsTLS13OptionalOnLegacyWindowsPowerShell(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	tls12Fallback := `[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12`
	optionalTLS13 := `[Net.SecurityProtocolType]::Tls12 -bor [Net.SecurityProtocolType]::Tls13`
	tls12Index := strings.Index(script, tls12Fallback)
	tls13Index := strings.Index(script, optionalTLS13)
	if tls12Index == -1 {
		t.Fatal("install.ps1 must establish TLS 1.2 before probing optional TLS 1.3 support")
	}
	if tls13Index == -1 {
		t.Fatal("install.ps1 must enable TLS 1.3 when the runtime exposes it")
	}
	if tls12Index >= tls13Index {
		t.Fatal("install.ps1 must establish the TLS 1.2 fallback before referencing the optional TLS 1.3 enum")
	}

	compatibilityBlock := script[tls12Index:tls13Index]
	if !strings.Contains(compatibilityBlock, "try {") {
		t.Fatal("install.ps1 must guard the optional TLS 1.3 enum behind a compatibility try block")
	}
	if !strings.Contains(script[tls13Index:], "} catch {") {
		t.Fatal("install.ps1 must retain TLS 1.2 when the optional TLS 1.3 enum is unavailable")
	}
}

func TestWindowsAgentLifecycleHarnessParsesWithPowerShell(t *testing.T) {
	t.Parallel()
	pwsh := nativeInstallerPowerShell(t)

	scriptPath := repoFile("scripts", "installtests", "windows_agent_lifecycle.ps1")
	if err := observePowerShellParser(newPowerShellParserCheck(pwsh, scriptPath), scriptPath, t.Logf); err != nil {
		t.Fatalf("Windows lifecycle harness failed PowerShell parser check: %v", err)
	}
}

func TestWindowsAgentLifecycleHarnessPinsCompleteServiceProof(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "installtests", "windows_agent_lifecycle.ps1"))
	if err != nil {
		t.Fatalf("read Windows lifecycle harness: %v", err)
	}

	script := string(content)
	required := []string{
		`[ValidateSet('Full', 'InstallUpdate', 'PostRebootUninstall')]`,
		`Pass -ConfirmLifecycleMutation`,
		`-PreflightOnly ` + "`" + `$true`,
		`Assert-AgentRuntime -ExpectedVersion $versionV1`,
		`Assert-AgentRuntime -ExpectedVersion $versionV2`,
		`Assert-CrashRecovery -ExpectedVersion $versionV2`,
		`Post-reboot persistence and uninstall proof passed.`,
		`PulseAgent service still exists after uninstall.`,
		`Pulse Agent state directory still exists after uninstall.`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("Windows lifecycle harness missing proof contract: %s", needle)
		}
	}
}

// Pull requests prove the source before it merges, so main repeats the matrix
// on a schedule rather than after every merge. Losing the schedule would leave
// a break that only appears once changes are combined with no native check.
func TestNativeAgentWorkflowChecksMainDaily(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile(".github", "workflows", "unified-agent-native.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		On struct {
			Push     *yaml.Node
			Schedule []struct{ Cron string }
		}
	}
	if err := yaml.Unmarshal(content, &workflow); err != nil {
		t.Fatal(err)
	}
	if workflow.On.Push != nil {
		t.Fatal("native verification must not repeat the pull request matrix after each merge")
	}
	if len(workflow.On.Schedule) != 1 {
		t.Fatalf("native verification must check main on one schedule, got %d", len(workflow.On.Schedule))
	}
	fields := strings.Fields(workflow.On.Schedule[0].Cron)
	if len(fields) != 5 || strings.Join(fields[2:], " ") != "* * *" || strings.ContainsAny(fields[0]+fields[1], "*/,-") {
		t.Fatalf("native verification must run once every day, got %q", workflow.On.Schedule[0].Cron)
	}
}

func TestNativeWindowsSelfTestDoesNotPreseedLifecycleState(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile(".github", "workflows", "unified-agent-native.yml"))
	if err != nil {
		t.Fatalf("read native agent workflow: %v", err)
	}

	workflow := string(content)
	required := []string{
		`uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1`,
		`node-version: '24'`,
		`$selfTestStateDir = Join-Path $env:RUNNER_TEMP 'pulse-agent-self-test'`,
		`$selfTestLogFile = Join-Path $selfTestStateDir 'pulse-agent.log'`,
		`--self-test --state-dir $selfTestStateDir --log-file $selfTestLogFile`,
	}
	for _, needle := range required {
		if !strings.Contains(workflow, needle) {
			t.Fatalf("native Windows workflow must keep its governed lifecycle proof intact: %s", needle)
		}
	}
	if strings.Contains(workflow, "Remove-Item -Path $lifecycleStateDir") ||
		strings.Contains(workflow, "Get-Service -Name 'PulseAgent' -ErrorAction SilentlyContinue") {
		t.Fatal("native proof must reject pre-existing or unknown state, not erase it")
	}

}

func TestNativeWindowsExecutesGeneratedInstallCommand(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile(".github", "workflows", "unified-agent-native.yml"))
	if err != nil {
		t.Fatalf("read native agent workflow: %v", err)
	}

	workflow := string(content)
	assertPinnedActionUse(t, workflow, "actions/setup-node")
	for _, needle := range []string{
		`frontend-modern/src/utils/agentInstallCommand.ts`,
		`Execute generated command with Windows PowerShell 5.1`,
		`node-version: '24'`,
		`cache-dependency-path: 'frontend-modern/package-lock.json'`,
		`agentInstallCommand.windows.test.ts`,
	} {
		if !strings.Contains(workflow, needle) {
			t.Fatalf("native Windows workflow missing generated install-command proof: %s", needle)
		}
	}
}

func TestInstallPS1OwnsWindowsServiceLoggingAndRecovery(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`$ServiceArgs += @("--log-file", "` + "`" + `"$LogFile` + "`" + `"")`,
		`"--state-dir", "` + "`" + `"$StateDir` + "`" + `"`,
		`$scOutput = sc.exe failure $AgentName reset= 86400 actions= restart/5000/restart/5000/restart/5000`,
		`Show-Error "Failed to configure service recovery actions: $scOutput"`,
		`$scOutput = sc.exe failureflag $AgentName 1`,
		`Show-Error "Failed to enable service recovery for non-crash failures: $scOutput"`,
		`$logReady = (Test-Path $LogFile) -and ((Get-Item $LogFile).Length -gt 0)`,
		`if ($response.StatusCode -eq 200 -and $logReady)`,
		`Installation did not reach a healthy, logged runtime.`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing Windows service logging/recovery contract: %s", needle)
		}
	}
}

func TestInstallPS1DockerModeDefaultsHostOff(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`if ($EnableDocker -and -not $PSBoundParameters.ContainsKey('EnableHost') -and [string]::IsNullOrWhiteSpace($env:PULSE_ENABLE_HOST)) {`,
		`$EnableHost = $false`,
		`if ($EnableHost) { $ServiceArgs += "--enable-host" } else { $ServiceArgs += "--enable-host=false" }`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing docker/host parity guard: %s", needle)
		}
	}
}

func TestInstallPS1PersistsAndVerifiesServerFingerprint(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`[string]$ServerFingerprint = $env:PULSE_SERVER_FINGERPRINT,`,
		`sha256.ComputeHash(certificate.GetRawCertData())`,
		`$lines += "PULSE_SERVER_FINGERPRINT='$ServerFingerprint'"`,
		`$ServerFingerprint = Get-ConnectionStateValue "PULSE_SERVER_FINGERPRINT"`,
		`$ServiceArgs += @("--server-fingerprint", "` + "`" + `"$ServerFingerprint` + "`" + `"")`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing server-fingerprint lifecycle contract: %s", needle)
		}
	}
}

func TestInstallPS1PreservesObserverDestinationConfig(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`[string]$ObserversFile = $env:PULSE_OBSERVERS_FILE,`,
		`$lines += "PULSE_OBSERVERS_FILE='$ObserversFile'"`,
		`[System.IO.Path]::IsPathRooted($ObserversFile)`,
		`Test-Path $ObserversFile -PathType Leaf`,
		`$ServiceArgs += @("--observers-file", "` + "`" + `"$ObserversFile` + "`" + `"")`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing observer-config lifecycle contract: %s", needle)
		}
	}
}

func TestInstallPS1AllowsMissingTokenForOptionalAuth(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`[string]$TokenFile = $env:PULSE_TOKEN_FILE,`,
		`if (-not [string]::IsNullOrWhiteSpace($Token) -and -not (Test-ValidToken $Token)) {`,
		`if ([string]::IsNullOrWhiteSpace($Token) -and -not [string]::IsNullOrWhiteSpace($TokenFile)) {`,
		`$Token = (Get-Content -Path $resolvedTokenFile -Raw -ErrorAction Stop).Trim()`,
		`function Write-RuntimeTokenFile {`,
		`if (-not [string]::IsNullOrWhiteSpace($Token)) { $ServiceArgs += @("--token-file", "` + "`" + `"$TokenFilePath` + "`" + `"") }`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing optional-token handling: %s", needle)
		}
	}
}

func TestInstallPS1AgentDownloadIsServerVersionAware(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`Invoke-WebRequest -Uri "$Url/api/version"`,
		`$versionInfo = $versionResponse.Content | ConvertFrom-Json`,
		`$ServerVersion = [string]$versionInfo.version`,
		`$escapedServerVersion = [Uri]::EscapeDataString($ServerVersion)`,
		`$DownloadUrl = "$DownloadUrl&serverVersion=$escapedServerVersion"`,
		`downloaded agent version ($DownloadedVersion) does not match Pulse server version ($ServerVersion)`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing version-aware agent download behavior: %s", needle)
		}
	}
	// Others may write to the temporary folder, so nothing there is run.
	prepared := strings.Index(script, "$PreparedBinaryPath = New-PulsePreparedBinary")
	versionRun := strings.Index(script, "& $PreparedBinaryPath --version")
	if strings.Contains(script, "& $TempPath") || prepared < 0 || versionRun < prepared {
		t.Fatal("install.ps1 must ask the prepared copy for its version, not the download")
	}
}

func TestInstallPS1AllowsOptionalAuthUninstallWithoutToken(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`$invokeArgs = @{`,
		`if (-not [string]::IsNullOrWhiteSpace($Token)) {`,
		`$invokeArgs.Headers = @{ "X-API-Token" = $Token }`,
		`Invoke-RestMethod @invokeArgs`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing optional-auth uninstall handling: %s", needle)
		}
	}
}

func windowsUninstallRegistrationContract(script string) error {
	start := strings.Index(script, "function Remove-PulseAgentRegistration {")
	end := strings.Index(script, "# --- Uninstall Logic ---")
	if start < 0 || end <= start {
		return fmt.Errorf("missing production unregistration boundary")
	}
	registration := script[start:end]
	for _, needle := range []string{
		`$savedTokenFile = $TokenFile`,
		`$Token = (Get-Content -LiteralPath $savedTokenFile -Raw -ErrorAction Stop).Trim()`,
		`$AgentId = (Get-Content -LiteralPath "$StateDir\agent-id" -Raw -ErrorAction Stop).Trim()`,
		`throw "The original Pulse URL is missing."`,
		`throw "The saved agent ID is missing; do not select another agent by hostname."`,
		`$customCaCertificate = Load-CustomCaCertificate $CACertPath`,
		`$body = @{ agentId = $AgentId } | ConvertTo-Json`,
		`ErrorAction = "Stop"`,
		`$result.success -isnot [bool]`,
		`$result.success -ne $true`,
		`$result.agentId -isnot [string]`,
		`$result.agentId -cne $AgentId`,
		`$customCaCertificate.Dispose()`,
	} {
		if !strings.Contains(registration, needle) {
			return fmt.Errorf("missing exact-ID unregistration boundary %q", needle)
		}
	}
	if strings.Contains(registration, "SilentlyContinue") || strings.Contains(registration, "/lookup?") ||
		strings.Count(registration, "Invoke-RestMethod @invokeArgs") != 1 {
		return fmt.Errorf("unregistration can suppress errors, select by hostname or repeat a POST")
	}
	branch := script[end:]
	service := strings.Index(branch, "Remove-PulseService")
	call := strings.Index(branch, "Remove-PulseAgentRegistration")
	cleanup := strings.Index(branch, `Remove-Item "$InstallDir\$BinaryName"`)
	if service < 0 || call <= service || cleanup <= call {
		return fmt.Errorf("unregistration must follow service absence and precede erasure")
	}
	failure := branch[call:cleanup]
	if !strings.Contains(failure, "} catch {") || !strings.Contains(failure, "Exit 1") ||
		!strings.Contains(failure, "credentials and logs have been retained") || strings.Contains(failure, "$_") {
		return fmt.Errorf("unregistration failure must preserve local state and withhold private HTTP errors")
	}
	return nil
}

func TestInstallPS1UninstallRequiresExactServerConfirmationBeforeErasure(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	// Git can check PowerShell out with CRLF on Windows. Exercise both forms
	// without depending on the checkout's core.autocrlf setting, and remove
	// the call itself rather than assuming the line terminator is LF.
	canonical := strings.ReplaceAll(string(content), "\r\n", "\n")
	callLine := regexp.MustCompile(`(?m)^[ \t]*Remove-PulseAgentRegistration[ \t]*\r?$`)
	for _, ending := range []struct{ name, separator string }{
		{"LF", "\n"}, {"CRLF", "\r\n"},
	} {
		t.Run(ending.name, func(t *testing.T) {
			script := strings.ReplaceAll(canonical, "\n", ending.separator)
			if err := windowsUninstallRegistrationContract(script); err != nil {
				t.Fatal(err)
			}
			for _, boundary := range []string{
				`$result.success -isnot [bool]`, `$result.success -ne $true`,
				`$result.agentId -isnot [string]`, `$result.agentId -cne $AgentId`,
				`throw "The original Pulse URL is missing."`,
				`throw "The saved agent ID is missing; do not select another agent by hostname."`,
				`ErrorAction = "Stop"`, "Remove-PulseAgentRegistration",
			} {
				t.Run(boundary, func(t *testing.T) {
					mutated := strings.Replace(script, boundary, "", 1)
					if boundary == "Remove-PulseAgentRegistration" {
						if len(callLine.FindAllStringIndex(script, -1)) != 1 {
							t.Fatal("expected one complete production unregistration call")
						}
						mutated = callLine.ReplaceAllString(script, "")
					}
					if mutated == script {
						t.Fatal("negative control did not remove the selected boundary")
					}
					if err := windowsUninstallRegistrationContract(mutated); err == nil {
						t.Fatal("accepted missing unregistration boundary")
					}
				})
			}
		})
	}
	if path := os.Getenv("PULSE_WINDOWS_UNREGISTRATION_PARENT"); path != "" {
		parent, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := windowsUninstallRegistrationContract(string(parent)); err == nil {
			t.Fatal("accepted the actual parent's ignored unregistration failures")
		}
		t.Log("rejected the complete supplied parent installer")
	}
}

func TestInstallPS1PreservesProxmoxProfileParity(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`[bool]$EnableProxmox = $false,`,
		`[string]$ProxmoxType = "",`,
		`if (-not $PSBoundParameters.ContainsKey('EnableProxmox') -and -not [string]::IsNullOrWhiteSpace($env:PULSE_ENABLE_PROXMOX)) {`,
		`$EnableProxmox = Parse-Bool $env:PULSE_ENABLE_PROXMOX $EnableProxmox`,
		`if (-not $PSBoundParameters.ContainsKey('ProxmoxType') -and -not [string]::IsNullOrWhiteSpace($env:PULSE_PROXMOX_TYPE)) {`,
		`$ProxmoxType = $env:PULSE_PROXMOX_TYPE`,
		`if ($EnableProxmox) { $ServiceArgs += "--enable-proxmox" }`,
		`if (-not [string]::IsNullOrWhiteSpace($NormalizedProxmoxType)) { $ServiceArgs += @("--proxmox-type", "` + "`" + `"$NormalizedProxmoxType` + "`" + `"") }`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing proxmox profile parity: %s", needle)
		}
	}
}

func TestInstallPS1PreservesCommandExecutionParity(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`[bool]$EnableCommands = $false,`,
		`[string]$CommandAuthority = $env:PULSE_COMMAND_AUTHORITY,`,
		`if (-not $PSBoundParameters.ContainsKey('EnableCommands') -and -not [string]::IsNullOrWhiteSpace($env:PULSE_ENABLE_COMMANDS)) {`,
		`$EnableCommands = Parse-Bool $env:PULSE_ENABLE_COMMANDS $EnableCommands`,
		`if ($EnableCommands) { $ServiceArgs += "--enable-commands" }`,
		`$ServiceArgs += @("--command-authority", "` + "`" + `"$CommandAuthority` + "`" + `"")`,
		`$CommandAuthority = 'monitoring-only'`,
		`$CommandAuthority = 'legacy'`,
		`$CommandAuthority = 'command-capable'`,
		`if ($CommandAuthority -eq 'monitoring-only' -and $EnableCommands -and $EnableCommandsExplicit) {`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing command-execution parity: %s", needle)
		}
	}
}

// The Windows installer rebuilds the service arguments on every run, so it has
// to carry the opt-outs an owner added to the service by hand.
func TestInstallPS1KeepsServiceOptOuts(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}
	// Git can check PowerShell out with CRLF on Windows.
	script := strings.ReplaceAll(string(content), "\r\n", "\n")
	if !strings.Contains(script, "\n$ServiceArgs += $KeptOptOuts\n") {
		t.Fatal("install.ps1 does not write the kept opt-outs")
	}
	found := regexp.MustCompile(`\$KeptOptOuts = @\((.*) \|\s+Where-Object \{ \$ExistingServicePath -match \('(.*)' \+ \$_ \+ '(.*)'\) \} \|\s+ForEach-Object \{ "--\$_" \}\)`).FindStringSubmatch(script)
	if found == nil {
		t.Fatal("install.ps1 does not read the opt-outs from the installed service")
	}
	for _, name := range []string{"disable-auto-update", "disable-docker-update-checks", "disable-registry-credentials"} {
		if !strings.Contains(found[1], "'"+name+"'") {
			t.Errorf("install.ps1 does not keep --%s", name)
		}
		pattern := regexp.MustCompile(found[2] + name + found[3])
		for argument, want := range map[string]bool{
			"--" + name:            true,
			"-" + name + "=true":   true,
			"--" + name + "=false": false,
			"--" + name + "-other": false,
			"--enable-docker":      false,
		} {
			if got := pattern.MatchString(`"C:\Pulse\pulse-agent.exe" --enable-host ` + argument + ` --log-file "C:\Pulse\agent.log"`); got != want {
				t.Errorf("%s: opt-out read as %t, want %t", argument, got, want)
			}
		}
	}
}

// A registry allowed over plain HTTP is part of the same hand-edited service.
func TestInstallPS1KeepsPlainHTTPRegistries(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}
	script := strings.ReplaceAll(string(content), "\r\n", "\n")
	if !strings.Contains(script, "\n$ServiceArgs += $KeptHttpRegistries\n") {
		t.Fatal("install.ps1 does not write the kept plain HTTP registries")
	}
	found := regexp.MustCompile(`\[regex\]::Matches\(\$ExistingServicePath, '(.*docker-http-registry.*)'\)`).FindStringSubmatch(script)
	if found == nil {
		t.Fatal("install.ps1 does not read the plain HTTP registries from the installed service")
	}
	// Go has no lookahead; consuming the separator is equivalent for one flag.
	pattern := regexp.MustCompile(strings.Replace(found[1], "(?=", "(?:", 1))
	for argument, want := range map[string]string{
		`--docker-http-registry registry.lan:5000`:    "registry.lan:5000",
		`--docker-http-registry "registry.lan:5000"`:  "registry.lan:5000",
		`-docker-http-registry=nas.lan`:               "nas.lan",
		`--docker-http-registry [fd00::1]:5000`:       "[fd00::1]:5000",
		`--docker-http-registry-other registry.lan`:   "",
		`--docker-http-registry "nas.lan & calc.exe"`: "",
		`--enable-docker`:                             "",
	} {
		got := ""
		if match := pattern.FindStringSubmatch(`"C:\Pulse\pulse-agent.exe" ` + argument + ` --log-file "C:\Pulse\agent.log"`); match != nil {
			got = match[1] + match[2]
		}
		if got != want {
			t.Errorf("%s: registry read as %q, want %q", argument, got, want)
		}
	}
}

// Failure logs are a local opt-in on Windows as on Unix: off unless asked for,
// passed to the service, and kept by an update that does not name the choice.
func TestInstallPS1CarriesFailureLogsOptIn(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`[bool]$EnableFailureLogs = $false,`,
		`$EnableFailureLogs = Parse-Bool $env:PULSE_ENABLE_FAILURE_LOGS $EnableFailureLogs`,
		`$ExistingServicePath -match '(?i)(?:^|\s)--enable-failure-logs(?:\s|$)') {`,
		`if ($EnableFailureLogs) { $ServiceArgs += "--enable-failure-logs" }`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing failure-logs opt-in: %s", needle)
		}
	}
}

func TestInstallPS1UsesInsecureTlsForRuntimeTransport(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`function Invoke-WithOptionalInsecureTls {`,
		`$needsCallback = $AllowInsecure -or $null -ne $CustomCaCertificate -or -not [string]::IsNullOrWhiteSpace($ServerFingerprint)`,
		// The callback must be a compiled delegate, not a scriptblock:
		// ServicePointManager can invoke it on a worker thread with no
		// PowerShell runspace, where a scriptblock fails closed.
		`[System.Net.ServicePointManager]::ServerCertificateValidationCallback = [PulseAgentInstallTlsValidator]::Callback`,
		`[PulseAgentInstallTlsValidator]::AllowInsecure = $AllowInsecure`,
		`if ($Url.ToLowerInvariant().StartsWith("http://") -and -not $Insecure) {`,
		`Plain HTTP Pulse URL detected; enabling insecure mode for persisted agent update checks.`,
		`Invoke-WithOptionalInsecureTls -AllowInsecure $Insecure -CustomCaCertificate $CustomCaCertificate -Action {`,
		`Invoke-RestMethod @invokeArgs`,
		`$downloadTask = $webClient.DownloadFileTaskAsync($DownloadUrl, $TempPath)`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing insecure runtime transport handling: %s", needle)
		}
	}
}

func TestInstallPS1SupportsDownloadPreflightBeforeAdministratorInstall(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`[bool]$PreflightOnly = $false,`,
		`[string]$Output = $env:PULSE_OUTPUT,`,
		`[bool]$NonInteractive = $false`,
		`if (-not $isAdmin -and -not $PreflightOnly) {`,
		`function Write-InstallerEvent {`,
		`function Get-ResponseHeaderValue {`,
		`function Get-ReleaseFetchHelp {`,
		`$retryAfter = Get-RetryAfterSeconds -ErrorRecord $_`,
		`function Get-FailedResponseHeader {`,
		`Get-FailedResponseHeader -ErrorRecord $ErrorRecord -Name "X-Pulse-Agent-Unavailable"`,
		`Get-ReleaseFetchHelp -ErrorRecord $_ -AssetName "pulse-agent-$ArchParam.exe"`,
		`function Invoke-AgentDownloadPreflight {`,
		`Invoke-WebRequest -Uri $Uri -Method Head -UseBasicParsing -TimeoutSec 10 -ErrorAction Stop`,
		`$checksum = Get-ResponseHeaderValue -Headers $preflightResponse.Headers -Name "X-Checksum-Sha256"`,
		`$downloadPreflightResponse = Invoke-WithOptionalInsecureTls -AllowInsecure $Insecure -CustomCaCertificate $CustomCaCertificate -Action {`,
		`Invoke-WebRequest -Uri $DownloadUrl -Method Head -UseBasicParsing -TimeoutSec 10 -ErrorAction Stop`,
		`$serverChecksum = Get-ResponseHeaderValue -Headers $downloadPreflightResponse.Headers -Name "X-Checksum-Sha256"`,
		`$downloadMetadata = Invoke-WithOptionalInsecureTls -AllowInsecure $Insecure -CustomCaCertificate $CustomCaCertificate -Action {`,
		`$downloadChecksum = Get-ResponseHeaderValue -Headers $webClient.ResponseHeaders -Name "X-Checksum-Sha256"`,
		`agent_download_checksum_missing`,
		`agent_download_available`,
		`agent_download_unavailable`,
		`if ($PreflightOnly) {`,
		`Invoke-AgentDownloadPreflight $DownloadUrl`,
		`if (-not $NonInteractive) {`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing download preflight handling: %s", needle)
		}
	}
}

func TestInstallPS1ReadsAgentIdentityFromEnvironment(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`[string]$AgentId = $env:PULSE_AGENT_ID,`,
		`[string]$Hostname = $env:PULSE_HOSTNAME`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing agent identity env handling: %s", needle)
		}
	}
}

func TestInstallPS1RefusesHostnameOnlyUninstall(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	start := strings.Index(script, "function Remove-PulseAgentRegistration {")
	end := strings.Index(script, "# --- Uninstall Logic ---")
	if start < 0 || end <= start {
		t.Fatal("missing unregistration boundary")
	}
	registration := script[start:end]
	if strings.Contains(registration, "/lookup?") || !strings.Contains(registration, `throw "The saved agent ID is missing; do not select another agent by hostname."`) {
		t.Fatal("unregistration can choose a different same-name agent")
	}
}

func TestInstallPS1PersistsAndRecoversConnectionIdentity(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`$ConnectionStatePath = "$StateDir\connection.env"`,
		`$TokenFilePath = "$StateDir\token"`,
		`Set-Content -Path $ConnectionStatePath -Value ($lines -join "` + "`n" + `") -Encoding UTF8`,
		`$lines += "PULSE_TOKEN_FILE='$TokenFilePath'"`,
		`$Url = Get-ConnectionStateValue "PULSE_URL"`,
		`$Token = Get-ConnectionStateValue "PULSE_TOKEN"`,
		`$savedTokenFile = Get-ConnectionStateValue "PULSE_TOKEN_FILE"`,
		`$AgentId = Get-ConnectionStateValue "PULSE_AGENT_ID"`,
		`$Insecure = Parse-Bool (Get-ConnectionStateValue "PULSE_INSECURE_SKIP_VERIFY") $Insecure`,
		`$CACertPath = Get-ConnectionStateValue "PULSE_CACERT"`,
		`$lines += "PULSE_INSECURE_SKIP_VERIFY='true'"`,
		`$lines += "PULSE_CACERT='$CACertPath'"`,
		`Write-RuntimeTokenFile`,
		`Save-ConnectionState`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing persisted connection identity handling: %s", needle)
		}
	}
}

func TestInstallPS1SupportsCustomCATransport(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`[string]$CACertPath = $env:PULSE_CACERT,`,
		`function Load-CustomCaCertificate {`,
		`return [System.Security.Cryptography.X509Certificates.X509Certificate2]::new($resolvedPath)`,
		`public static class PulseAgentInstallTlsValidator`,
		`candidateChain.ChainPolicy.ExtraStore.Add(CustomCa);`,
		`Invoke-WithOptionalInsecureTls -AllowInsecure $Insecure -CustomCaCertificate $CustomCaCertificate -Action {`,
		`Show-Error "Invalid CA certificate path. File does not exist.`,
		`Show-Error "Invalid CA certificate file. Provide a PEM, CRT, or CER certificate.`,
		`if (-not [string]::IsNullOrWhiteSpace($CACertPath)) { $ServiceArgs += @("--cacert", "` + "`" + `"$CACertPath` + "`" + `"") }`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing custom CA transport handling: %s", needle)
		}
	}
}

func TestInstallPS1ClearsPersistedStateAfterUninstall(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`if (Test-Path $StateDir) {`,
		`Remove-Item $StateDir -Recurse -Force -ErrorAction Stop`,
		`Write-Host "Uninstallation complete." -ForegroundColor Green`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing persisted state cleanup after uninstall: %s", needle)
		}
	}
}

func TestInstallPS1RequiresPinnedSignatureVerificationForReleaseDownloads(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatalf("read install.ps1: %v", err)
	}

	script := string(content)
	required := []string{
		`$PinnedInstallerSshPublicKey = "__PULSE_INSTALLER_SSH_PUBLIC_KEY__"`,
		`function Test-HasPinnedInstallerSignatureKey {`,
		`function Initialize-SshSigVerifier {`,
		`function Invoke-InstallerSignatureVerification {`,
		`[PulseSshSigVerifier]::VerifyFile($FilePath, $armoredSignature, $PinnedInstallerSshPublicKey, $InstallerSignatureNamespace)`,
		`$serverSshSignature = Get-ResponseHeaderValue -Headers $downloadPreflightResponse.Headers -Name $InstallerSignatureHeaderName`,
		`Show-Error "Server did not provide checksum header; refusing signed install."`,
		`Show-Error "Server did not provide SSH signature header; refusing signed install."`,
		`Invoke-InstallerSignatureVerification -FilePath $TempPath -SignatureHeader $serverSshSignature`,
	}
	for _, needle := range required {
		if !strings.Contains(script, needle) {
			t.Fatalf("install.ps1 missing signed-download verification contract: %s", needle)
		}
	}
	for _, forbidden := range []string{`Get-Command ssh-keygen`, `-Y verify -f`} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("install.ps1 still shells out to Win32-OpenSSH ssh-keygen (%s), which hangs on payloads larger than 8 KiB", forbidden)
		}
	}
}

// These native exit checks live with the registry-named Windows lifecycle
// completion proof. Their shared parsers and native execution controls remain
// in native_windows_exit_test.go; no check or adverse control is removed.
func TestWindowsAgentLifecycleWorkflowChecksEveryNativeExit(t *testing.T) {
	t.Parallel()
	steps := nativeWindowsExitSteps(t)
	guards, err := nativeWindowsExitGuards(steps)
	if err != nil {
		t.Fatal(err)
	}
	for _, guard := range guards {
		t.Run(guard, func(t *testing.T) {
			changed := append([]nativeWindowsExitStep(nil), steps...)
			for i := range changed {
				// Reproduce the parent's unchecked command at each boundary.
				changed[i].Run = strings.Replace(changed[i].Run, guard, "", 1)
			}
			if _, err := nativeWindowsExitGuards(changed); err == nil {
				t.Fatal("accepted a native failure that a later successful command could hide")
			}
		})
	}
	for _, stepName := range []string{"Build and execute native Windows agent", "Exercise native Windows service lifecycle"} {
		t.Run(stepName+" cannot tolerate failure", func(t *testing.T) {
			changed := append([]nativeWindowsExitStep(nil), steps...)
			for i := range changed {
				if changed[i].Name == stepName {
					changed[i].ContinueOnError = true
				}
			}
			if _, err := nativeWindowsExitGuards(changed); err == nil {
				t.Fatal("accepted a continue-on-error native Windows proof")
			}
		})
	}
}

func TestWindowsAgentLifecycleKeepsLinuxRemovalProofIsolated(t *testing.T) {
	t.Parallel()
	steps := nativeWindowsExitSteps(t)
	validate := func(steps []nativeWindowsExitStep) error {
		wanted := map[string]string{
			"Check agent removal on native systemd":       "runner.os == 'Linux'",
			"Retain bounded native agent removal receipt": "always() && runner.os == 'Linux'",
		}
		for _, step := range steps {
			condition, found := wanted[step.Name]
			if !found {
				continue
			}
			if step.If != condition || step.ContinueOnError {
				return fmt.Errorf("Linux removal must not run on or replace Windows lifecycle: %s", step.Name)
			}
			delete(wanted, step.Name)
		}
		if len(wanted) != 0 {
			return fmt.Errorf("missing isolated Linux removal proof: %v", wanted)
		}
		_, err := nativeWindowsExitGuards(steps)
		return err
	}
	if err := validate(steps); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Check agent removal on native systemd", "Retain bounded native agent removal receipt"} {
		for _, condition := range []string{"", "true", "${{ !matrix.unix }}"} {
			changed := append([]nativeWindowsExitStep(nil), steps...)
			for i := range changed {
				if changed[i].Name == name {
					changed[i].If = condition
				}
			}
			if err := validate(changed); err == nil {
				t.Fatalf("admitted unbounded Linux proof on Windows: %s / %q", name, condition)
			}
		}
	}
}

func TestWindowsAgentLifecycleExcludesDockerDaemonProof(t *testing.T) {
	t.Parallel()
	for _, step := range nativeWindowsExitSteps(t) {
		if step.Name != "Verify Docker container replacement and rollback" {
			continue
		}
		if step.If != "runner.os == 'Linux' && runner.arch == 'X64'" || step.ContinueOnError {
			t.Fatal("the real Docker proof requires the hosted Linux x64 daemon")
		}
		if !strings.Contains(step.Run, "-run '^TestIntegrationContainerUpdateComposeNetworkLifecycle$'") ||
			!strings.Contains(step.Run, "grep -q '^--- PASS: TestIntegrationContainerUpdateComposeNetworkLifecycle '") {
			t.Fatal("a skipped live Docker lifecycle must fail native verification")
		}
		return
	}
	t.Fatal("missing native Docker update proof")
}

func TestWindowsAgentLifecycleHarnessChecksEveryNativeExit(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "installtests", "windows_agent_lifecycle.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	guards, err := nativeWindowsHarnessExitGuards(string(content))
	if err != nil {
		t.Fatal(err)
	}
	for _, guard := range guards {
		t.Run(guard, func(t *testing.T) {
			changed := strings.Replace(string(content), guard, "", 1)
			if _, err := nativeWindowsHarnessExitGuards(changed); err == nil {
				t.Fatal("accepted failed version/installer/service query evidence")
			}
		})
	}
}

// Native PowerShell controls execute the production functions, not a separate
// model. The Linux proof's missing runtime remains an explicit skip; the
// existing Windows native workflow selects these tests and uses PowerShell 5.1.
func TestInstallPS1ServiceRemovalRuntime(t *testing.T) {
	t.Parallel()
	powerShell := nativeInstallerPowerShell(t)
	cmd := nativeInstallerCommand(context.Background(), powerShell, "-NoLogo", "-NoProfile", "-NonInteractive", "-File",
		repoFile("scripts", "installtests", "windows_service_removal_controls.ps1"),
		"-InstallerPath", repoFile("scripts", "install.ps1"))
	output, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "PASS all 13 production service-removal controls") {
		t.Fatalf("production service-removal controls failed: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}

func windowsRemovalFixtureContract(fixture string) error {
	load := strings.Index(fixture, "Add-Type -AssemblyName System.ServiceProcess")
	extract := strings.Index(fixture, "foreach ($name in @('Get-PulseService', 'Remove-PulseService'))")
	if load < 0 || extract <= load ||
		!strings.Contains(fixture, "$ExpectedStatus -is [System.ServiceProcess.ServiceControllerStatus]") {
		return fmt.Errorf("SCM double must load and check the real service-status enum before production controls")
	}
	return nil
}

func TestInstallPS1ServiceRemovalFixtureLoadsRealControllerEnum(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "installtests", "windows_service_removal_controls.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	fixture := string(content)
	if err := windowsRemovalFixtureContract(fixture); err != nil {
		t.Fatal(err)
	}
	for _, boundary := range []string{"Add-Type -AssemblyName System.ServiceProcess", "$ExpectedStatus -is [System.ServiceProcess.ServiceControllerStatus]"} {
		t.Run(boundary, func(t *testing.T) {
			if err := windowsRemovalFixtureContract(strings.Replace(fixture, boundary, "", 1)); err == nil {
				t.Fatal("accepted an unloaded or simulated enum")
			}
		})
	}
	if parentPath := os.Getenv("PULSE_WINDOWS_REMOVAL_FIXTURE_PARENT"); parentPath != "" {
		parent, err := os.ReadFile(parentPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := windowsRemovalFixtureContract(string(parent)); err == nil {
			t.Fatal("accepted the exact parent's missing assembly precondition")
		}
		t.Log("rejected supplied parent fixture without the real enum precondition")
	}
}

func windowsRemovalContract(script string) error {
	for _, needle := range []string{
		`return Get-Service -Name $AgentName -ErrorAction Stop`,
		`$_.FullyQualifiedErrorId.Split(',')[0] -eq 'NoServiceFoundForGivenName'`,
		`$_.CategoryInfo.Category -eq [System.Management.Automation.ErrorCategory]::ObjectNotFound`,
		`param([int]$TimeoutSeconds = 30)`,
		`$service.Stop()`,
		`$service.WaitForStatus([System.ServiceProcess.ServiceControllerStatus]::Stopped,`,
		`[TimeSpan]::FromSeconds($TimeoutSeconds))`,
		`$service.Refresh()`,
		`throw "Service '$AgentName' is not confirmed stopped."`,
		`} finally {`,
		`$service.Dispose()`,
		`throw "Failed to delete service '$AgentName': $scOutput"`,
		`$remaining = Get-PulseService`,
		`$remaining.Dispose()`,
		`$elapsed.Elapsed.TotalSeconds -ge $TimeoutSeconds`,
		`throw "Service '$AgentName' is still present after deletion.`,
	} {
		if !strings.Contains(script, needle) {
			return fmt.Errorf("missing removal boundary %q", needle)
		}
	}
	if strings.Contains(script, "Stop-Service") && strings.Contains(script, "Stop-Service $AgentName") {
		return fmt.Errorf("unbounded or suppressed stop bypasses the shared boundary")
	}
	// Pin each real caller's refusal before any remote deregistration, binary
	// mutation or state mutation. A helper test alone cannot prove its wiring.
	for _, boundary := range []struct{ start, end, refusal string }{
		{"# --- Uninstall Logic ---", "# Try to notify the Pulse server", "Cannot uninstall"},
		{"# Confirm existing service stopped and absent", "# Move temp file to final location", "Cannot replace"},
	} {
		start := strings.Index(script, boundary.start)
		end := strings.Index(script, boundary.end)
		if start < 0 || end <= start {
			return fmt.Errorf("missing caller mutation boundary %s", boundary.start)
		}
		gate := script[start:end]
		call := strings.Index(gate, "Remove-PulseService")
		refusal := strings.Index(gate, boundary.refusal)
		if call < 0 || refusal <= call || !strings.Contains(gate[call:refusal], "} catch {") ||
			!strings.Contains(gate[refusal:], "Exit 1") {
			return fmt.Errorf("caller can continue after removal failure: %s", boundary.start)
		}
	}
	return nil
}

func TestInstallPS1ServiceRemovalRefusesUnknownRuntimeBeforeMutation(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	if err := windowsRemovalContract(script); err != nil {
		t.Fatal(err)
	}
	for name, needle := range map[string]string{
		"unknown is not absent":     `return Get-Service -Name $AgentName -ErrorAction Stop`,
		"stop is observed":          `$service.WaitForStatus([System.ServiceProcess.ServiceControllerStatus]::Stopped,`,
		"stopped is rechecked":      `throw "Service '$AgentName' is not confirmed stopped."`,
		"delete exit is retained":   `throw "Failed to delete service '$AgentName': $scOutput"`,
		"delete is not absence":     `$remaining = Get-PulseService`,
		"pending delete is bounded": `$elapsed.Elapsed.TotalSeconds -ge $TimeoutSeconds`,
		"uninstall refuses":         `Cannot uninstall`,
		"replacement refuses":       `Cannot replace`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := windowsRemovalContract(strings.Replace(script, needle, "", 1)); err == nil {
				t.Fatal("accepted a removed safety boundary")
			}
		})
	}
	// An exact-source proof can supply the complete actual parent as an
	// independently hash-bound input. Do not make future CI depend on HEAD^.
	if parentPath := os.Getenv("PULSE_WINDOWS_REMOVAL_PARENT"); parentPath != "" {
		parent, err := os.ReadFile(parentPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := windowsRemovalContract(string(parent)); err == nil {
			t.Fatal("accepted the parent's suppressed stop/delete failures")
		}
		t.Log("rejected the complete supplied parent installer")
	}
}

func TestNativeLifecycleCollectorsUseCanonicalReleaseRecipe(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile(repoFile(".github", "workflows", "unified-agent-native.yml"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(source)
	// Versioned lifecycle artifacts must exercise the same release identity as
	// shipped agents; a main.Version-only fixture would be refused by activation.
	for _, required := range []string{
		`./scripts/release_ldflags.sh agent --version "6.0.0-native-profile.${version}"`,
		`bash ./scripts/release_ldflags.sh agent --version 6.0.5-ci.1`,
		`bash ./scripts/release_ldflags.sh agent --version 6.0.5-ci.2`,
	} {
		if !strings.Contains(workflow, required) {
			t.Fatalf("native collector release recipe missing %q", required)
		}
	}
	if strings.Contains(workflow, `-ldflags="-s -w -X main.Version=6.0`) {
		t.Fatal("version-only native collector fixture bypasses canonical executable identity")
	}
}

// A token file left by an earlier install, or placed there by another user, can
// carry any permissions. The installer must replace it with one that only
// SYSTEM and Administrators can read, on every Windows language.
func TestInstallPS1LimitsRuntimeTokenFile(t *testing.T) {
	powerShell := nativeInstallerPowerShell(t)
	installer, err := filepath.Abs(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	const command = `$ErrorActionPreference = 'Stop'
$tree = [System.Management.Automation.Language.Parser]::ParseFile($env:PULSE_TEST_INSTALLER, [ref]$null, [ref]$null)
$found = $tree.Find({ param($node) $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Write-RuntimeTokenFile' }, $true)
. ([scriptblock]::Create($found.Extent.Text))
$StateDir = $env:PULSE_TEST_STATE_DIR
$TokenFilePath = Join-Path $StateDir 'token'
$Token = 'synthetic-token'
Set-Content -LiteralPath $TokenFilePath -Value 'old'
icacls.exe $TokenFilePath /grant '*S-1-1-0:F' | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'fixture permissions failed' }
$output = Write-RuntimeTokenFile 6>&1
if ("$output" -match 'Warning') { throw "$output" }
$acl = Get-Acl -LiteralPath $TokenFilePath
if (-not $acl.AreAccessRulesProtected) { throw 'token file still inherits permissions' }
$sids = @($acl.GetAccessRules($true, $true, [Security.Principal.SecurityIdentifier]) | ForEach-Object { $_.IdentityReference.Value } | Sort-Object -Unique)
if (($sids -join ',') -ne 'S-1-5-18,S-1-5-32-544') { throw "token file is open to other accounts: $sids" }
$stored = [IO.File]::ReadAllText($TokenFilePath)
if ($stored -ne $Token) { throw 'token was not stored' }
# A file that stays locked keeps its old token, so its limits must not be reset.
$script:icaclsCalls = @()
function icacls.exe { $script:icaclsCalls += ($args -join ' ') }
function Start-Sleep { }
$Token = 'second-token'
$held = [IO.File]::Open($TokenFilePath, 'Open', 'Read', 'ReadWrite')
try { Write-RuntimeTokenFile 6>&1 | Out-Null } finally { $held.Dispose() }
if (-not ($script:icaclsCalls -match '/inheritance:r')) { throw 'locked token file was not limited' }
if ($script:icaclsCalls -match '/reset') { throw 'locked token file was opened up' }
if ([IO.File]::ReadAllText($TokenFilePath) -ne $Token) { throw 'token was not stored in the locked file' }
[Console]::Out.WriteLine('TOKEN FILE CHECKED')`
	cmd := nativeInstallerCommand(context.Background(), powerShell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", command)
	cmd.Env = append(cmd.Environ(), "PULSE_TEST_INSTALLER="+installer, "PULSE_TEST_STATE_DIR="+t.TempDir())
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("token file check failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "TOKEN FILE CHECKED") {
		t.Fatalf("token file check did not finish:\n%s", output)
	}
}

// Windows PowerShell and .NET report a refused download through different
// exceptions, so read the header with the engine that runs the installer.
func TestInstallPS1ReadsHowLongABusyPulseAsksToWait(t *testing.T) {
	powerShell := nativeInstallerPowerShell(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wait := strings.TrimPrefix(r.URL.Path, "/"); wait != "none" {
			w.Header().Set("Retry-After", wait)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	scriptPath, err := filepath.Abs(repoFile("scripts", "install.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	const command = `$ErrorActionPreference = 'Stop'
$ast = [System.Management.Automation.Language.Parser]::ParseFile($env:PULSE_TEST_SCRIPT, [ref]$null, [ref]$null)
foreach ($name in 'Get-FailedResponseHeader', 'Get-RetryAfterSeconds') {
  $found = $ast.FindAll({ param($node) $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name }, $true)
  Invoke-Expression $found[0].Extent.Text
}
$waits = foreach ($path in '30', '9999', 'none') {
  try { (New-Object System.Net.WebClient).DownloadFileTaskAsync("$env:PULSE_TEST_URL/$path", $env:PULSE_TEST_OUTPUT).Wait() } catch { Get-RetryAfterSeconds -ErrorRecord $_ }
}
Write-Output ('waits=' + ($waits -join ','))`
	cmd := nativeInstallerCommand(context.Background(), powerShell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", command)
	cmd.Env = append(cmd.Env, "PULSE_TEST_SCRIPT="+scriptPath, "PULSE_TEST_URL="+server.URL, "PULSE_TEST_OUTPUT="+filepath.Join(t.TempDir(), "agent"))
	output, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "waits=30,0,0") {
		t.Fatalf("got %s, %v; want waits=30,0,0", output, err)
	}
}
