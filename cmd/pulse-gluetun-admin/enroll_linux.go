//go:build linux && !release

package main

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/gluetunprobe"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
	"golang.org/x/sys/unix"
)

func validateDaemon(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if exec.CommandContext(ctx, "dockerd", "--validate", "--config-file="+path).Run() != nil {
		return errors.New("dockerd refused the configuration. Check with dockerd --validate before enrolling")
	}
	return nil
}

func trustedFile(path string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&022 != 0 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, fmt.Errorf("unsafe file %s", path)
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, fmt.Errorf("cannot read bounded file %s", path)
	}
	return b, nil
}

func daemonConfig(raw []byte) ([]byte, error) {
	cfg := map[string]json.RawMessage{}
	runtimes := map[string]json.RawMessage{}
	if raw != nil && (json.Unmarshal(raw, &cfg) != nil || cfg == nil) {
		return nil, errors.New("invalid Docker configuration")
	}
	if r, ok := cfg["runtimes"]; ok && (json.Unmarshal(r, &runtimes) != nil || runtimes == nil) {
		return nil, errors.New("invalid Docker runtimes")
	}
	if d, ok := cfg["default-runtime"]; ok {
		var name string
		if json.Unmarshal(d, &name) != nil || name == docker.GluetunRuntime {
			return nil, errors.New("the VPN runtime cannot be the default")
		}
	}
	entry, _ := json.Marshal(map[string]string{"path": docker.GluetunRuntimePath})
	if old, ok := runtimes[docker.GluetunRuntime]; ok {
		var buf bytes.Buffer
		if json.Compact(&buf, old) != nil || !bytes.Equal(buf.Bytes(), entry) {
			return nil, errors.New("conflicting VPN runtime registration")
		}
		return raw, nil
	}
	runtimes[docker.GluetunRuntime] = entry
	cfg["runtimes"], _ = json.Marshal(runtimes)
	return json.MarshalIndent(cfg, "", "  ")
}

func runtimeBinary(b []byte) bool {
	info, err := buildinfo.Read(bytes.NewReader(b))
	if err != nil || info.Path != "github.com/rcourtman/pulse-go-rewrite/cmd/pulse-gluetun-runtime" {
		return false
	}
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	return settings["GOOS"] == "linux" && settings["GOARCH"] == runtime.GOARCH
}

func offline(root string) error {
	for _, p := range []string{"var/run/docker.sock", "var/run/docker.pid"} {
		if _, err := os.Lstat(filepath.Join(root, p)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("stop Docker and its socket before enrollment")
		}
	}
	return nil
}

// Publish dependencies first, daemon registration last. A crash leaves either
// the previous configuration or a complete installation. An identical retry
// safely reuses dependencies and never overwrites a different binary or peer.
func enroll(root, binary, peer string, validate func(string) error) error {
	if err := offline(root); err != nil {
		return err
	}
	bin, err := trustedFile(binary, 64<<20)
	if err != nil || !runtimeBinary(bin) {
		return errors.New("expected a trusted Linux pulse-gluetun-runtime for this host")
	}
	target, err := trustedFile(peer, 512)
	if err != nil || !gluetunprobe.ValidTarget(target) {
		return errors.New("invalid or unsafe probe file")
	}
	config := filepath.Join(root, "etc/docker/daemon.json")
	old, err := trustedFile(config, 1<<20)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if old != nil {
		if err := validate(config); err != nil {
			return err
		}
	}
	cfg, err := daemonConfig(old)
	if err != nil {
		return err
	}
	type file struct {
		path string
		data []byte
		mode os.FileMode
		temp string
	}
	files := []file{
		{filepath.Join(root, docker.GluetunRuntimePath), bin, 0755, ""},
		{filepath.Join(root, "etc/pulse-gluetun-probe"), target, 0600, ""},
		{config, cfg, 0600, ""},
	}
	for i := range files {
		item := &files[i]
		dir := filepath.Dir(item.path)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || real != dir {
			return fmt.Errorf("unexpected installation directory %s", dir)
		}
		existing, err := trustedFile(item.path, int64(len(item.data))+1<<20)
		if err == nil && bytes.Equal(existing, item.data) {
			if i == 0 && unix.Access(item.path, unix.X_OK) != nil {
				return errors.New("installed runtime cannot execute")
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) && (err != nil || item.path != config || !bytes.Equal(existing, old)) {
			return fmt.Errorf("refusing to replace %s", item.path)
		}
		f, err := os.CreateTemp(dir, ".pulse-enroll-*")
		if err != nil {
			return err
		}
		item.temp = f.Name()
		defer os.Remove(item.temp)
		_, err = f.Write(item.data)
		if err == nil {
			err = f.Chmod(item.mode)
		}
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			return fmt.Errorf("cannot stage %s", item.path)
		}
		if item.path == config {
			if err := validate(item.temp); err != nil {
				return err
			}
		}
	}
	for _, item := range files {
		if item.temp == "" {
			continue
		}
		if err := offline(root); err != nil {
			return err
		}
		if item.path == config && old != nil {
			now, err := trustedFile(config, 1<<20)
			if err != nil || !bytes.Equal(now, old) {
				return errors.New("Docker configuration changed during enrollment")
			}
			if err := os.Rename(item.temp, config); err != nil {
				return err
			}
		} else if err := unix.Renameat2(unix.AT_FDCWD, item.temp, unix.AT_FDCWD, item.path, unix.RENAME_NOREPLACE); err != nil {
			return err
		}
		d, err := os.Open(filepath.Dir(item.path))
		if err != nil {
			return err
		}
		err = d.Sync()
		d.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
