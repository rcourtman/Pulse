//go:build linux && !release

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestEnrollDaemonConfiguration(t *testing.T) {
	for _, existing := range [][]byte{nil, []byte(`{"ipv6":true,"default-runtime":"custom","runtimes":{"custom":{"path":"/usr/bin/other"}},"other":9007199254740993}`)} {
		result, err := daemonConfig(existing)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Runtimes map[string]map[string]string
			Default  string `json:"default-runtime"`
			IPv6     bool
			Other    int64
		}
		if err := json.Unmarshal(result, &got); err != nil {
			t.Fatal(err)
		}
		if got.Runtimes[docker.GluetunRuntime]["path"] != docker.GluetunRuntimePath {
			t.Fatal("registration missing")
		}
		if existing == nil {
			if len(got.Runtimes) != 1 || got.Default != "" {
				t.Fatal("changed clean defaults")
			}
		} else if !got.IPv6 || got.Default != "custom" || got.Runtimes["custom"]["path"] != "/usr/bin/other" || got.Other != 9007199254740993 {
			t.Fatal("changed Docker settings")
		}
		again, err := daemonConfig(result)
		if err != nil || !bytes.Equal(result, again) {
			t.Fatal("not idempotent", err)
		}
	}
	for _, raw := range []string{"", "{", "null", `{"runtimes":null}`, `{"default-runtime":"pulse-gluetun-v2"}`, `{"runtimes":{"pulse-gluetun-v2":{"path":"/other"}}}`, `{"runtimes":{"pulse-gluetun-v2":{"path":"/usr/local/sbin/pulse-gluetun-runtime-v2","runtimeArgs":["--debug"]}}}`} {
		if _, err := daemonConfig([]byte(raw)); err == nil {
			t.Fatal("accepted conflicting or invalid input", raw)
		}
	}
}

func TestEnrollRefusesUnsafeInputs(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "probe")
	if err := os.WriteFile(path, []byte("unexpected"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	if _, err := trustedFile(path+".link", 512); err == nil {
		t.Fatal("accepted symlink")
	}
	if _, err := trustedFile(path, 3); err == nil {
		t.Fatal("read past limit")
	}
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if _, err := trustedFile(path, 512); err == nil {
		t.Fatal("accepted untrusted input")
	}
	if err := os.MkdirAll(filepath.Join(root, "var/run"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "var/run/docker.pid"), []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	if offline(root) == nil {
		t.Fatal("accepted running daemon")
	}
}

// The isolated Linux proof provides the matching executable from this checkout.
func TestEnrollInstallation(t *testing.T) {
	runtime := os.Getenv("PULSE_TEST_GLUETUN_RUNTIME")
	if runtime == "" {
		t.Skip("requires a built Linux development runtime")
	}
	root := t.TempDir()
	peer := filepath.Join(root, "peer")
	if err := os.WriteFile(peer, []byte("192.0.2.2 example.org"), 0600); err != nil {
		t.Fatal(err)
	}
	rejected := errors.New("invalid configuration")
	if err := enroll(root, runtime, peer, func(string) error { return rejected }); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	for _, name := range []string{docker.GluetunRuntimePath, "etc/pulse-gluetun-probe", "etc/docker/daemon.json"} {
		if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("partial installation", name)
		}
	}
	valid := func(string) error { return nil }
	for range 2 {
		if err := enroll(root, runtime, peer, valid); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(peer, []byte("192.0.2.3 example.org"), 0600); err != nil {
		t.Fatal(err)
	}
	if enroll(root, runtime, peer, valid) == nil {
		t.Fatal("replaced a different peer")
	}
}
