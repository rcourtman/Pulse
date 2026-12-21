//go:build !release

package hostagent

import (
	"os"
	"path/filepath"
	"testing"

	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestDockerNetworkUpdateLock(t *testing.T) {
	c := CommandClient{stateDir: t.TempDir()}
	other := CommandClient{stateDir: c.stateDir}
	release := c.reserveDockerMutation(true)
	if release == nil {
		t.Fatal("group lock refused")
	}
	if other.reserveDockerMutation(false) != nil || other.reserveDockerMutation(true) != nil {
		release()
		t.Fatal("concurrent mutation admitted")
	}
	release()
	release = other.reserveDockerMutation(false)
	if release == nil {
		t.Fatal("ordinary mutation refused")
	}
	if c.reserveDockerMutation(true) != nil {
		release()
		t.Fatal("concurrent group admitted")
	}
	release()
	if err := os.WriteFile(filepath.Join(c.stateDir, docker.NetworkJournal), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if c.reserveDockerMutation(true) != nil || c.reserveDockerMutation(false) != nil {
		t.Fatal("interrupted update ignored")
	}
}
