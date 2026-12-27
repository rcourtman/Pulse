package updates

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagerApplyUpdateFilesMissingBinary(t *testing.T) {
	if _, err := locateExtractedPulseBinary(t.TempDir()); err == nil {
		t.Fatal("expected error for missing pulse binary")
	}
}

// The archive can live on a noexec volume. The self-test must run the
// candidate beside the installed server, with the release directory as its
// working directory. Publish that file even if the extracted copy changes.
func TestServerInstallsTheFileItTested(t *testing.T) {
	for _, path := range []string{"pulse", "bin/pulse"} {
		t.Run(path, func(t *testing.T) {
			installRoot, extractDir := t.TempDir(), t.TempDir()
			t.Setenv("PULSE_INSTALL_DIR", installRoot)
			writeTestFile(t, filepath.Join(extractDir, "scripts", "install.sh"), "new script")
			writeTestFile(t, filepath.Join(extractDir, "bin", "pulse-agent-linux-amd64"), "new agent")
			installed := filepath.Join(installRoot, "bin", "pulse")
			writeTestFile(t, installed, "running")
			m := &Manager{serverBinaryPathFn: func() (string, error) { return installed, nil }}
			script := "#!/bin/sh\nset -eu\ntest \"$1\" = --version\necho \"$0\" > checked\necho \"Pulse v$(cat VERSION)\"\n"
			writeTestFile(t, filepath.Join(extractDir, path), script)
			writeTestFile(t, filepath.Join(extractDir, "VERSION"), "6.12.0")
			candidate, err := locateExtractedPulseBinary(extractDir)
			if err != nil {
				t.Fatal(err)
			}

			server, err := m.stageServerUpdate(context.Background(), candidate, extractDir, "v6.12.0", false)
			if err != nil {
				t.Fatal(err)
			}
			defer server.discard()
			if got := strings.TrimSpace(readTestFile(t, filepath.Join(extractDir, "checked"))); got != installed+updateStagedFileSuffix {
				t.Fatalf("executed %q instead of the copy beside the installed server", got)
			}
			if got := readTestFile(t, installed); got != "running" {
				t.Fatal("server replaced during validation")
			}
			if info, err := os.Stat(candidate); err != nil || info.Mode()&0111 != 0 {
				t.Fatalf("input was made executable or removed: %v", err)
			}
			writeTestFile(t, candidate, "later replacement")
			if err := applyUpdateFiles(extractDir, server); err != nil {
				t.Fatal(err)
			}
			for leaf, want := range map[string]string{
				"scripts/install.sh":          "new script",
				"bin/pulse-agent-linux-amd64": "new agent",
				"VERSION":                     "6.12.0",
				"bin/VERSION":                 "6.12.0",
			} {
				if got := readTestFile(t, filepath.Join(installRoot, leaf)); got != want {
					t.Errorf("%s = %q, want %q", leaf, got, want)
				}
			}
			if got := readTestFile(t, installed); got != script {
				t.Fatal("installed different bytes from the server that passed validation")
			}
			if _, err := os.Stat(installed + updateStagedFileSuffix); !os.IsNotExist(err) {
				t.Fatalf("unexpected staging file after install: %v", err)
			}
		})
	}
}

func TestRejectedServerLeavesNoStagedExecutable(t *testing.T) {
	for _, test := range []struct {
		name    string
		want    string
		proOnly bool
	}{
		{"other version", "v6.12.0", false},
		{"other edition", "v6.11.0", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			installed := filepath.Join(t.TempDir(), "pulse")
			writeTestFile(t, installed, "running")
			m := &Manager{serverBinaryPathFn: func() (string, error) { return installed, nil }}
			extractDir := t.TempDir()
			candidate := filepath.Join(extractDir, "pulse")
			writeTestFile(t, candidate, "#!/bin/sh\necho Pulse v6.11.0\n")
			if _, err := m.stageServerUpdate(context.Background(), candidate, extractDir, test.want, test.proOnly); err == nil {
				t.Fatal("an incompatible update passed the self-test")
			}
			if got := readTestFile(t, installed); got != "running" {
				t.Fatal("failed self-test replaced the installed server")
			}
			if _, err := os.Stat(installed + updateStagedFileSuffix); !os.IsNotExist(err) {
				t.Fatalf("unexpected staging file after rejection: %v", err)
			}
		})
	}
}

func TestLegacyCheckOnlyUsesNodeFilesAtTheActiveRoot(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PULSE_INSTALL_DIR", root)
	writeTestFile(t, filepath.Join(root, ".env"), "regular config")
	if isPreV4Installation() {
		t.Fatal("a configuration file alone blocked the upgrade")
	}
	writeTestFile(t, filepath.Join(root, "server.js"), "legacy")
	if !isPreV4Installation() {
		t.Fatal("ignored a pre-v4 server at the selected installation")
	}
	t.Setenv("PULSE_INSTALL_DIR", t.TempDir())
	if isPreV4Installation() {
		t.Fatal("the legacy check read a different service")
	}
}
