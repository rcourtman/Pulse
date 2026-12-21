package installtests

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	// The Unix installer inventory and its GNU fixture preparation run on the
	// matrix legs that own installer execution, not on every native Unix leg.
	nativeInstallerContractsIf  = "matrix.installer_contracts"
	nativeMacOSInstallerToolsIf = "runner.os == 'macOS' && matrix.installer_contracts"
)

type nativeMatrixLeg struct {
	Name               string
	Runner             string
	Unix               bool
	InstallerContracts *bool `yaml:"installer_contracts"`
}

func validateNativeInstallerMatrix(legs []nativeMatrixLeg) []string {
	// Hosted macOS Intel is Homebrew Tier 3: GNU fixture tools build from
	// source. It retains darwin/amd64 runtime and build/self-test coverage;
	// every other Unix leg, including native macOS, owns installer contracts.
	want := map[string]bool{
		"ubuntu-24.04":     true,
		"ubuntu-24.04-arm": true,
		"macos-15":         true,
		"macos-15-intel":   false,
		"windows-2025":     false,
	}
	var problems []string
	seen := map[string]bool{}
	for _, leg := range legs {
		expected, known := want[leg.Runner]
		switch {
		case !known:
			problems = append(problems, "unclassified native runner "+leg.Runner)
		case leg.InstallerContracts == nil:
			problems = append(problems, leg.Name+" must declare installer_contracts explicitly")
		case *leg.InstallerContracts != expected:
			problems = append(problems, leg.Name+" has the wrong installer_contracts ownership")
		case *leg.InstallerContracts && !leg.Unix:
			problems = append(problems, leg.Name+" cannot run Unix installer contracts")
		}
		seen[leg.Runner] = true
	}
	for runner := range want {
		if !seen[runner] {
			problems = append(problems, "missing native runner "+runner)
		}
	}
	return problems
}

func TestNativeInstallerContractsKeepLinuxAndMacOSOwnership(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(repoFile(".github", "workflows", "unified-agent-native.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Strategy struct {
				Matrix struct{ Include []nativeMatrixLeg }
			}
		}
	}
	if err := yaml.Unmarshal(content, &workflow); err != nil {
		t.Fatal(err)
	}
	legs := workflow.Jobs["native-agent"].Strategy.Matrix.Include
	if problems := validateNativeInstallerMatrix(legs); len(problems) != 0 {
		t.Fatalf("native installer matrix: %v", problems)
	}
	no, yes := false, true
	for _, scenario := range []string{"macOS ARM64 dropped", "Linux dropped", "implicit", "Windows Unix contracts", "missing leg"} {
		changed := append([]nativeMatrixLeg(nil), legs...)
		for i := range changed {
			leg := &changed[i]
			switch {
			case scenario == "macOS ARM64 dropped" && leg.Runner == "macos-15":
				leg.InstallerContracts = &no
			case scenario == "Linux dropped" && leg.Runner == "ubuntu-24.04-arm":
				leg.InstallerContracts = &no
			case scenario == "implicit" && leg.Runner == "ubuntu-24.04":
				leg.InstallerContracts = nil
			case scenario == "Windows Unix contracts" && leg.Runner == "windows-2025":
				leg.InstallerContracts = &yes
			}
		}
		if scenario == "missing leg" {
			changed = changed[1:]
		}
		if len(validateNativeInstallerMatrix(changed)) == 0 {
			t.Errorf("accepted %s", scenario)
		}
	}
}
