package configapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestImportStorageFailureNamesTheRealCause(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"full disk", fmt.Errorf("failed to import nodes config: %w", &fs.PathError{Op: "write", Path: "nodes.enc", Err: syscall.ENOSPC}), "ran out of disk space"},
		{"quota reached", errors.Join(errors.New("stage"), syscall.EDQUOT), "ran out of disk space"},
		{"read-only folder", &fs.PathError{Op: "mkdir", Path: "x", Err: syscall.EROFS}, "could not write to its data folder"},
		{"no permission", &fs.PathError{Op: "mkdir", Path: "x", Err: syscall.EACCES}, "could not write to its data folder"},
	} {
		if got := importStorageFailure(tc.err); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q does not say %q", tc.name, got, tc.want)
		}
	}
	if got := importStorageFailure(errors.New("failed to decrypt import data")); got != "" {
		t.Errorf("a wrong passphrase was blamed on storage: %q", got)
	}
}

// The import itself must keep the cause intact on its way to the response.
func TestImportOntoUnwritableFolderDoesNotBlameThePassphrase(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	const passphrase = "synthetic-passphrase"
	data, err := config.NewConfigPersistence(t.TempDir()).ExportConfig(passphrase)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{DataPath: dir, ConfigPath: dir}
	h := &ConfigHandlers{defaultConfig: cfg, defaultPersistence: config.NewConfigPersistence(dir), reloadFunc: func() error { return nil }}
	h.SetRuntimeDependencies(RuntimeDependencies{AuditEvent: func(_, _, _, _, _ string, _ bool, _ string) {}})
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	body, err := json.Marshal(ImportConfigRequest{Data: data, Passphrase: passphrase})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.HandleImportConfig(rec, httptest.NewRequest(http.MethodPost, "/api/config/import", bytes.NewReader(body)))
	if rec.Code != http.StatusInsufficientStorage || strings.Contains(rec.Body.String(), "passphrase") {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
}
