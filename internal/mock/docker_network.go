package mock

import (
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

const vpnExample = "pulse.demo.vpn"

func demoVPNMember(c models.DockerContainer) bool { return c.Labels[vpnExample] == "true" }

// Reserve existing rows on two Docker hosts. Leave room for the generator's
// degraded service, and never project this review onto a small or Podman host.
func seedVPNGroup(host string, index int, podman bool, rows []models.DockerContainer, now time.Time) {
	if !featurerelease.DockerNetworkUpdate() || podman || (index != 1 && index != 2) || len(rows) < 5 {
		return
	}
	group := &docker.NetworkGroup{}
	for i, app := range []struct{ name, image string }{
		{"gluetun", "qmcgaw/gluetun:latest"},
		{"byparr", "ghcr.io/thephaseless/byparr:latest"},
		{"prowlarr", "lscr.io/linuxserver/prowlarr:latest"},
		{"qbittorrent", "lscr.io/linuxserver/qbittorrent:latest"},
	} {
		hash := func(kind string) string { return "sha256:" + mockStableHexString(64, host, app.name, kind) }
		m := docker.NetworkMember{ID: mockStableHexString(64, host, app.name), Name: app.name, Image: app.image, ImageID: hash("current"), ConfigHash: hash("config"), Running: i != 2, RestartPolicy: "unless-stopped"}
		mode := "bridge"
		if i > 0 {
			mode = "container:" + rows[0].ID
			m.StartupRuntime = docker.GluetunRuntime
		}
		if i == 0 || i == 3 {
			m.Target = hash("target")
		}
		started := now.Add(-24 * time.Hour)
		c := models.DockerContainer{ID: m.ID, Name: m.Name, Image: m.Image, ImageDigest: m.ImageID, RestartPolicy: m.RestartPolicy, NetworkMode: mode, CreatedAt: started, StartedAt: &started, Labels: map[string]string{vpnExample: "true"}, State: "running", Status: "Up 1 day", UptimeSeconds: 86400}
		if !m.Running {
			c.State = "exited"
			c.Status = "Exited (0)"
			c.UptimeSeconds = 0
			finished := now.Add(-time.Hour)
			c.FinishedAt = &finished
		}
		if i < 2 {
			c.Health = "healthy"
		}
		if m.Target != "" {
			c.UpdateStatus = &models.DockerContainerUpdateStatus{CurrentDigest: m.ImageID, LatestDigest: m.Target, UpdateAvailable: true, LastChecked: now}
		}
		rows[i] = c
		group.Members = append(group.Members, m)
	}
	group.Revision = group.Fingerprint()
	if index == 2 {
		rows[0].NetworkUpdateBlock = docker.CASelected
		rows[2].VPNStart = docker.VPNWaiting
		return
	}
	rows[0].NetworkUpdate = group
}
