package mock

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	docker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestDockerNetworkDemoInventory(t *testing.T) {
	graph := FixtureGraph{State: models.StateSnapshot{DockerHosts: generateDockerHosts(DefaultConfig)}}
	for i := 0; i < 2; i++ {
		resources, _ := graph.UnifiedResourceSnapshot()
		ready, blocked, waiting := 0, 0, 0
		for _, r := range resources {
			if r.Docker == nil {
				continue
			}
			if g := r.Docker.NetworkUpdate; g != nil {
				if !g.Valid(g.Members[0].ID) {
					t.Fatal("invalid demo revision")
				}
				ready++
			}
			if r.Docker.NetworkUpdateBlock == docker.CASelected {
				blocked++
			}
			if r.Docker.VPNStart == docker.VPNWaiting {
				waiting++
			}
		}
		want := 0
		if featurerelease.DockerNetworkUpdate() {
			want = 1
		}
		if ready != want || blocked != want || waiting != want {
			t.Fatalf("tick %d ready %d blocked %d waiting %d", i, ready, blocked, waiting)
		}
		updateDockerHosts(&graph.State, DefaultConfig, time.Now())
	}
}

func TestDockerNetworkDemo(t *testing.T) {
	for _, tc := range []struct {
		index, size int
		podman      bool
	}{{1, 5, false}, {2, 7, false}, {1, 4, false}, {1, 6, true}, {3, 5, false}} {
		rows := make([]models.DockerContainer, tc.size)
		seedVPNGroup("host", tc.index, tc.podman, rows, time.Now())
		root := rows[0]
		if !featurerelease.DockerNetworkUpdate() || tc.podman || tc.size < 5 || tc.index == 3 {
			if root.ID != "" {
				t.Fatal("unexpected VPN example")
			}
			continue
		}
		if demoVPNMember(rows[tc.size-1]) || !root.UpdateStatus.UpdateAvailable {
			t.Fatal("missing update or exceeded row budget")
		}
		if tc.index == 2 {
			if root.NetworkUpdateBlock != docker.CASelected || root.NetworkUpdate != nil || rows[2].VPNStart != docker.VPNWaiting {
				t.Fatal("missing refusal")
			}
			continue
		}
		g := root.NetworkUpdate
		if !g.Valid(root.ID) || len(g.Members) != 4 || g.Members[2].Running || g.Members[3].Target == "" {
			t.Fatal("invalid group")
		}
		for i, m := range g.Members {
			c := rows[i]
			if !demoVPNMember(c) || c.ID != m.ID || c.RestartPolicy != "unless-stopped" || m.Running != (c.State == "running") || i > 0 && (c.NetworkMode != "container:"+root.ID || m.StartupRuntime != docker.GluetunRuntime) {
				t.Fatal(m.Name)
			}
		}
	}
}
