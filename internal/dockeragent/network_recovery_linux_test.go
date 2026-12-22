//go:build linux && !release

package dockeragent

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestGluetunRecoveryRecord(t *testing.T) {
	root := strings.Repeat("a", 64)
	app := strings.Repeat("b", 64)
	image := "sha256:" + app
	target := "sha256:" + root
	group := docker.NetworkGroup{Members: []docker.NetworkMember{
		{ID: root, Name: "gluetun", Image: "qmcgaw/gluetun:latest", ImageID: image, Target: target, Running: true, ConfigHash: image, RestartPolicy: "unless-stopped"},
		{ID: app, Name: "app", Image: "busybox:latest", ImageID: image, ConfigHash: image, StartupRuntime: docker.GluetunRuntime, RestartPolicy: "unless-stopped"},
	}}
	group.Revision = group.Fingerprint()
	req := agentexec.DockerContainerUpdatePayload{Runtime: "docker", ActionID: "review", RequestID: "request", ContainerID: root, ExpectedImageDigest: image, Network: &docker.NetworkChange{Group: group}}
	if err := agentexec.BindDockerContainerUpdatePayload(&req); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.Encode(req)
	if _, err := readRecovery(b.Bytes()); err == nil {
		t.Fatal("accepted missing manifest")
	}
	enc.Encode([]recoveryMember{{Config: image, Image: target}, {Config: target, Image: image}})
	enc.Encode([]string{"backup", app})
	enc.Encode([]string{"backup", root})
	enc.Encode([]string{"create", "gluetun"})
	if _, err := readRecovery(b.Bytes()); err != nil {
		t.Fatal(err)
	}
	for _, extra := range []string{"[", "[]\n", "[\"created\",\"" + app + "\"]\n", "[\"created\",\"bad\"]\n", "[\"create\",\"client\"]\n", "[\"recover\",\"" + app + "\"]\n"} {
		if _, err := readRecovery([]byte(b.String() + extra)); err == nil {
			t.Fatal("accepted corrupt journal", extra)
		}
	}
	replacement := strings.Repeat("c", 64)
	enc.Encode([]string{"created", replacement})
	enc.Encode([]string{"recover", root})
	p, err := readRecovery(b.Bytes())
	if err != nil || !p.restoring || p.created["gluetun"] != replacement {
		t.Fatal(err)
	}
	enc.Encode([]string{"create", "app"})
	if _, err := readRecovery(b.Bytes()); err == nil {
		t.Fatal("accepted new create during recovery")
	}
}

func TestGluetunRecoveryLock(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "record")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g, err := os.Open(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if lockNetworkJournal(f) != nil || lockNetworkJournal(g) == nil {
		t.Fatal("concurrent recovery")
	}
	if f.Close() != nil || lockNetworkJournal(g) != nil {
		t.Fatal("lock not released after exit")
	}
}
