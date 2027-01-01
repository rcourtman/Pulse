//go:build linux

package dockeragent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	systemtypes "github.com/moby/moby/api/types/system"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

// Compose stops the old container before it starts the new one. A connection
// lost in between, for example because the service carries it, must not leave
// the service down.
func TestComposeDeploymentOutlivesALostConnection(t *testing.T) {
	dir := t.TempDir()
	oldID, newID := strings.Repeat("a", 64), strings.Repeat("b", 64)
	oldImage, digest := "sha256:"+strings.Repeat("c", 64), "sha256:"+strings.Repeat("d", 64)
	source := composeSource{Project: "photos", Mode: "local", File: filepath.Join(dir, "compose.yaml")}
	if err := os.WriteFile(source.File, []byte("services:\n  web:\n    image: example/web:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	registry := filepath.Join(dir, "sources.json")
	wire, _ := json.Marshal(map[string]any{"projects": []composeSource{source}})
	if err := os.WriteFile(registry, wire, 0o600); err != nil {
		t.Fatal(err)
	}
	stopped, started := filepath.Join(dir, "stopped"), filepath.Join(dir, "started")
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
*" config --images "*) echo example/web:1@%s ;;
*" config --hash "*) echo web hash ;;
*" ps "*) if [ -e %s ]; then echo %s; else echo %s; fi ;;
*" up "*) : >%s; sleep 1; : >%s ;;
esac
`, digest, started, newID, oldID, stopped, started)
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	a := &Agent{runtime: RuntimeDocker, cfg: Config{ComposeSourcesFile: registry}, logger: zerolog.Nop(), docker: &fakeDockerClient{
		daemonHost: "unix:///fixture.sock",
		infoFunc:   func(context.Context) (systemtypes.Info, error) { return systemtypes.Info{}, nil },
		imagePullFn: func(context.Context, string, dockerImagePullOptions) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("{}")), nil
		},
		containerInspectFn: func(_ context.Context, id string) (containertypes.InspectResponse, error) {
			ct := baseInspect()
			ct.ID, ct.Image = id, oldImage
			ct.State.Running = true
			ct.Config.Image = "example/web:1"
			ct.Config.Labels = map[string]string{
				"com.docker.compose.project": "photos", "com.docker.compose.service": "web", "com.docker.compose.config-hash": "hash",
				"com.docker.compose.project.config_files": source.File, "com.docker.compose.project.working_dir": dir,
			}
			return ct, nil
		},
		imageInspectWithRawFn: func(context.Context, string) (image.InspectResponse, []byte, error) {
			return image.InspectResponse{ID: oldImage, RepoDigests: []string{"example/web@" + digest}}, nil, nil
		},
	}}
	snap, err := source.snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	change, _, err := source.review(snap, "web", "example/web:1", digest)
	if err != nil {
		t.Fatal(err)
	}
	req := agentexec.DockerContainerUpdatePayload{RequestID: "attempt", ActionID: "action", Runtime: "docker", ContainerID: oldID, ExpectedImageDigest: oldImage, Compose: change}
	if err := agentexec.BindDockerContainerUpdatePayload(&req); err != nil {
		t.Fatal(err)
	}

	ctx, disconnect := context.WithCancel(t.Context())
	defer disconnect()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(stopped); err == nil {
				disconnect()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	out, err := a.TypedComposeUpdate(ctx, req)
	if err != nil || !out.Success || out.NewContainerID != newID || ctx.Err() == nil {
		t.Fatalf("outcome %+v, %v, want the deployment to finish after the connection was lost", out, err)
	}
}
