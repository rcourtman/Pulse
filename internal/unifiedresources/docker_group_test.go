package unifiedresources

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestVPNStartCapability(t *testing.T) {
	now := time.Now().UTC()
	host := models.DockerHost{AgentID: "agent", Hostname: "lab", Runtime: "docker", LastSeen: now}
	for _, state := range []docker.VPNStart{"", docker.VPNWaiting, docker.VPNUnavailable, docker.VPNReady} {
		row := models.DockerContainer{ID: strings.Repeat("b", 64), Name: "byparr", State: "exited", VPNStart: state}
		r, _ := resourceFromDockerContainer(row, host)
		if (r.Docker.VPNStart != "") != (state != "" && featurerelease.DockerNetworkUpdate()) {
			t.Fatal("incorrect release gate")
		}
		caps := dockerContainerLifecycleCapabilities(row, host, "docker", now)
		if featurerelease.DockerNetworkUpdate() && state.Blocked() {
			if len(caps) != 0 {
				t.Fatal("blocked start offered")
			}
			continue
		}
		if len(caps) != 1 || caps[0].Name != "start" || caps[0].MinimumApprovalLevel != ApprovalAdmin || caps[0].AutoAuthorization != AutoAuthorizeNever {
			t.Fatal("changed start authority")
		}
	}
}

func TestDockerNetworkUpdateCapability(t *testing.T) {
	now := time.Now().UTC()
	id := strings.Repeat("a", 64)
	hash := "sha256:" + id
	g := &docker.NetworkGroup{Members: []docker.NetworkMember{
		{ID: id, Name: "vpn", Running: true, Image: "qmcgaw/gluetun", ImageID: hash, Target: hash, ConfigHash: hash, RestartPolicy: "unless-stopped"},
		{ID: strings.Repeat("b", 64), Name: "app", Image: "app:latest", ImageID: hash, ConfigHash: hash, RestartPolicy: "no"},
	}}
	g.Revision = g.Fingerprint()
	host := models.DockerHost{AgentID: "agent", Hostname: "tower", LastSeen: now}
	row := models.DockerContainer{ID: id, Name: "vpn", State: "running", NetworkUpdate: g, UpdateStatus: &models.DockerContainerUpdateStatus{UpdateAvailable: true, CurrentDigest: hash, LatestDigest: hash}}
	for _, c := range dockerContainerLifecycleCapabilities(row, host, "docker", now) {
		if c.Name != "update" {
			continue
		}
		if !featurerelease.DockerNetworkUpdate() {
			if len(c.Params) > 0 || strings.Contains(c.Description, "VPN") {
				t.Fatal("release advertised group")
			}
			return
		}
		if !c.SupportsRollback || c.AutoAuthorization != AutoAuthorizeNever || c.MinimumApprovalLevel != ApprovalAdmin || len(c.Params) != 3 || !strings.Contains(c.Description, "vpn, app") {
			t.Fatalf("incorrect authority: %+v", c)
		}
		if !c.Params[0].Required || c.Params[0].Type != "array" || !c.Params[1].Required || len(c.Params[1].Enum) != 1 || c.Params[1].Enum[0] != g.Revision {
			t.Fatal("review not bound")
		}
		return
	}
	t.Fatal("update unavailable")
}
