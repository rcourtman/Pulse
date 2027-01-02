package pulsecli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestGetPassphraseFromEnvAndConfigDeps(t *testing.T) {
	t.Setenv("PULSE_PASSPHRASE", "from-env")
	flagValue := "from-flag"
	config := &ConfigDeps{Passphrase: &flagValue}
	if got := GetPassphrase(config, "ignored", false); got != "from-env" {
		t.Fatalf("GetPassphrase() = %q, want from-env", got)
	}

	t.Setenv("PULSE_PASSPHRASE", "")
	if got := GetPassphrase(config, "ignored", false); got != "from-flag" {
		t.Fatalf("GetPassphrase() = %q, want from-flag", got)
	}
}

func TestReadBoundedRegularFileRejectsSymlink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "target.enc")
	if err := os.WriteFile(target, []byte("ok"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	link := filepath.Join(dir, "config.enc")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	if _, err := ReadBoundedRegularFile(link, 1024); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("ReadBoundedRegularFile() error = %v, want regular file rejection", err)
	}
}

func TestReadBoundedHTTPBodyRejectsOversizedStream(t *testing.T) {
	t.Parallel()
	_, err := ReadBoundedHTTPBody(bytes.NewReader([]byte("0123456789")), -1, 8, "configuration response")
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("ReadBoundedHTTPBody() error = %v, want exceeds error", err)
	}
}

func TestGetPassphraseInteractiveScenarios(t *testing.T) {
	t.Parallel()
	readCalls := 0
	deps := &ConfigDeps{
		ReadPassword: func(fd int) ([]byte, error) {
			readCalls++
			return []byte("interactive"), nil
		},
	}

	if got := GetPassphrase(deps, "ignored", false); got != "interactive" {
		t.Fatalf("GetPassphrase() = %q, want interactive", got)
	}

	readCalls = 0
	deps.ReadPassword = func(fd int) ([]byte, error) {
		readCalls++
		return []byte("match"), nil
	}
	if got := GetPassphrase(deps, "ignored", true); got != "match" {
		t.Fatalf("GetPassphrase(confirm) = %q, want match", got)
	}
	if readCalls != 2 {
		t.Fatalf("readCalls = %d, want 2", readCalls)
	}

	readCalls = 0
	deps.ReadPassword = func(fd int) ([]byte, error) {
		readCalls++
		if readCalls == 1 {
			return []byte("first"), nil
		}
		return []byte("second"), nil
	}
	if got := GetPassphrase(deps, "ignored", true); got != "" {
		t.Fatalf("GetPassphrase(mismatch) = %q, want empty", got)
	}

	deps.ReadPassword = func(fd int) ([]byte, error) {
		return nil, fmt.Errorf("read error")
	}
	if got := GetPassphrase(deps, "ignored", false); got != "" {
		t.Fatalf("GetPassphrase(error) = %q, want empty", got)
	}
}

func TestConfigExportPassphraseRules(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	createTestEncryptionKey(t, dir)
	for _, tc := range []struct {
		name, env, flag string
		answers         []string
		wantErr         string
	}{
		{name: "short environment", env: "elevenchars", wantErr: "at least 12 characters"},
		{name: "short flag", flag: "elevenchars", wantErr: "at least 12 characters"},
		{name: "short typed", answers: []string{"elevenchars", "elevenchars"}, wantErr: "at least 12 characters"},
		{name: "typed mismatch", answers: []string{"twelve-chars", "twelve-charz"}, wantErr: "passphrase is required"},
		{name: "typed twice", answers: []string{"twelve-chars", "twelve-chars"}},
		{name: "environment is not confirmed", env: "twelve-chars"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PULSE_PASSPHRASE", tc.env)
			cli := newTestCLI(t)
			reads := 0
			cli.readPassword = func(int) ([]byte, error) {
				reads++
				if reads > len(tc.answers) {
					return nil, fmt.Errorf("unexpected prompt")
				}
				return []byte(tc.answers[reads-1]), nil
			}
			args := []string{"config", "export"}
			if tc.flag != "" {
				args = append(args, "--passphrase", tc.flag)
			}
			_, err := cli.execute(args...)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("export: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("export error = %v, want %q", err, tc.wantErr)
			}
			if reads != len(tc.answers) {
				t.Fatalf("prompts = %d, want %d", reads, len(tc.answers))
			}
		})
	}
}

func TestConfigImportAcceptsOldShortPassphrase(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	t.Setenv("PULSE_PASSPHRASE", "short")
	createTestEncryptionKey(t, dir)
	exported, err := config.NewConfigPersistence(dir).ExportConfig("short")
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	path := filepath.Join(t.TempDir(), "old.enc")
	if err := os.WriteFile(path, []byte(exported), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newTestCLI(t).execute("config", "import", "-i", path, "--force"); err != nil {
		t.Fatalf("import: %v", err)
	}
}
