package monitoring

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

// A container that uses another container's network has no attachments and
// no ports of its own, so the mode is the only thing that says where its
// traffic goes. The report's value has to reach the model unchanged, and a
// report without one (an older agent) must leave the field empty.
func TestApplyDockerReportCarriesContainerNetworkMode(t *testing.T) {
	monitor := newTestMonitor(t)
	vpnID := strings.Repeat("ab", 32)
	report := supersedeTestReport("agent-netmode", "6.9.0", time.Now().UTC())
	report.Containers = []agentsdocker.Container{
		{ID: vpnID, Name: "gluetun", State: "running", Status: "Up 2 minutes", NetworkMode: "bridge"},
		{ID: "c-torrent", Name: "qbittorrent", State: "running", Status: "Up 2 minutes", NetworkMode: " container:" + vpnID + " "},
		{ID: "c-host", Name: "node-exporter", State: "running", Status: "Up 2 minutes", NetworkMode: "host"},
		{ID: "c-named", Name: "app", State: "running", Status: "Up 2 minutes", NetworkMode: "Media_Net"},
		{ID: "c-old", Name: "legacy", State: "running", Status: "Up 2 minutes"},
		{ID: "c-long", Name: "long", State: "running", Status: "Up 2 minutes", NetworkMode: strings.Repeat("n", maxDockerNetworkModeLength+1)},
		{ID: "c-ctl", Name: "control", State: "running", Status: "Up 2 minutes", NetworkMode: "bridge\nhost"},
	}

	host, err := monitor.ApplyDockerReport(report, &config.APITokenRecord{ID: "token-netmode", CreatedAt: time.Now().UTC().Add(-time.Hour)})
	if err != nil {
		t.Fatalf("apply report: %v", err)
	}

	want := map[string]string{
		"gluetun":       "bridge",
		"qbittorrent":   "container:" + vpnID,
		"node-exporter": "host",
		"app":           "Media_Net",
		"legacy":        "",
		"long":          "",
		"control":       "",
	}
	if len(host.Containers) != len(want) {
		t.Fatalf("got %d containers, want %d", len(host.Containers), len(want))
	}
	for _, container := range host.Containers {
		mode, ok := want[container.Name]
		if !ok {
			t.Fatalf("unexpected container %q", container.Name)
		}
		if container.NetworkMode != mode {
			t.Fatalf("container %q network mode = %q, want %q", container.Name, container.NetworkMode, mode)
		}
	}
}

func TestDockerNetworkModeFromReportKeepsTheLongestRealValue(t *testing.T) {
	t.Parallel()
	longest := "container:" + strings.Repeat("f", 64)
	if got := dockerNetworkModeFromReport(longest); got != longest {
		t.Fatalf("a full container reference was changed: %q", got)
	}
	atLimit := strings.Repeat("n", maxDockerNetworkModeLength)
	if got := dockerNetworkModeFromReport(atLimit); got != atLimit {
		t.Fatalf("a value at the limit was dropped")
	}
}

func TestVPNStartFromReport(t *testing.T) {
	for _, version := range []string{"dev", "v6.11.0-beta.1"} {
		m := newTestMonitor(t)
		report := supersedeTestReport("blocked", version, time.Now().UTC())
		mode := "container:" + strings.Repeat("a", 64)
		report.Containers = []agentsdocker.Container{
			{ID: "one", Name: "one", State: "exited", NetworkMode: mode, VPNStart: agentsdocker.VPNReady},
			{ID: "two", Name: "two", State: "running", NetworkMode: mode, VPNStart: agentsdocker.VPNReady},
			{ID: "three", Name: "three", State: "exited", NetworkMode: mode, VPNStart: "raw daemon error"},
		}
		host, err := m.ApplyDockerReport(report, &config.APITokenRecord{ID: "blocked", CreatedAt: time.Now().Add(-time.Hour)})
		if err != nil || len(host.Containers) != 3 {
			t.Fatalf("inventory: %v", err)
		}
		for _, r := range host.Containers {
			var want agentsdocker.VPNStart
			if r.ID == "one" && version == "dev" && featurerelease.DockerNetworkUpdate() {
				want = agentsdocker.VPNReady
			}
			if r.VPNStart != want {
				t.Fatalf("%s: unexpected start evidence %q", r.ID, r.VPNStart)
			}
		}
	}
}

func TestDockerNetworkUpdateReport(t *testing.T) {
	for _, version := range []string{"dev", "v6.11.0-beta.1"} {
		t.Run(version, func(t *testing.T) {
			m := newTestMonitor(t)
			report := supersedeTestReport("group", version, time.Now().UTC())
			id, client := strings.Repeat("a", 64), strings.Repeat("b", 64)
			hash := "sha256:" + id
			g := &agentsdocker.NetworkGroup{Members: []agentsdocker.NetworkMember{
				{ID: id, Name: "vpn", Running: true, Image: "qmcgaw/gluetun", ImageID: hash, Target: hash, ConfigHash: hash, RestartPolicy: "unless-stopped"},
				{ID: client, Name: "app", Image: "app:latest", ImageID: hash, ConfigHash: hash, RestartPolicy: "no"},
			}}
			g.Revision = g.Fingerprint()
			report.Containers = []agentsdocker.Container{
				{ID: id, Name: "vpn", NetworkUpdate: g, State: "running", NetworkMode: "bridge", ImageDigest: hash},
				{ID: "blocked", Name: "blocked", NetworkUpdateBlock: agentsdocker.CASelected, State: "running"},
				{ID: "unknown", Name: "unknown", NetworkUpdateBlock: "raw host error", State: "running"},
				{ID: client, Name: "app", State: "exited", NetworkMode: "container:" + id, ImageDigest: hash},
			}
			host, err := m.ApplyDockerReport(report, &config.APITokenRecord{ID: "group", CreatedAt: time.Now().Add(-time.Hour)})
			if err != nil {
				t.Fatal(err)
			}
			g.Members[1].Name = "changed"
			blocks := map[string]agentsdocker.NetworkUpdateBlock{}
			for _, row := range host.Containers {
				blocks[row.ID] = row.NetworkUpdateBlock
			}
			if featurerelease.DockerNetworkUpdate() && version == "dev" {
				if blocks["blocked"] != agentsdocker.CASelected || blocks["unknown"] != agentsdocker.CAUnknown {
					t.Fatal("lost or unbounded CA refusal")
				}
			} else if blocks["blocked"] != "" || blocks["unknown"] != "" {
				t.Fatal("CA refusal crossed the build gate")
			}
			for _, row := range host.Containers {
				if row.ID != id {
					continue
				}
				if (row.NetworkUpdate != nil) != (featurerelease.DockerNetworkUpdate() && version == "dev") {
					t.Fatal("incorrect build gate")
				}
				if row.NetworkUpdate != nil && row.NetworkUpdate.Members[1].Name != "app" {
					t.Fatal("retained mutable report")
				}
				return
			}
			t.Fatal("provider missing")
		})
	}
}
