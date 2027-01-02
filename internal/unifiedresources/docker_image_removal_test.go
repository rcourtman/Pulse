package unifiedresources

import (
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestDockerImageRemovalIsOfferedOnlyForAnUnusedImage(t *testing.T) {
	now := time.Now().UTC()
	imageID := "sha256:" + strings.Repeat("a", 64)
	offered := func(change func(*models.DockerImage, *models.DockerHost)) []ResourceCapability {
		image := models.DockerImage{ID: imageID, RepoTags: []string{"nginx:1.27"}, SizeBytes: 196_000_000}
		host := models.DockerHost{ID: "host-1", AgentID: "agent-1", TokenID: "token-1", Hostname: "docker-1", Runtime: "docker", LastSeen: now, IntervalSeconds: 30}
		change(&image, &host)
		resource, _ := resourceFromDockerImage(image, host)
		if resource.Docker.AgentID != host.AgentID || resource.Docker.TokenID != host.TokenID {
			t.Fatalf("the image cannot find its agent: %+v", resource.Docker)
		}
		return resource.Capabilities
	}

	got := offered(func(*models.DockerImage, *models.DockerHost) {})
	if len(got) != 1 || got[0].Name != DockerImageRemoveCapability || got[0].MinimumApprovalLevel != ApprovalAdmin ||
		got[0].AutoAuthorization != AutoAuthorizeNever || got[0].SupportsRollback || len(got[0].Params) != 1 ||
		!got[0].Params[0].Required || len(got[0].Params[0].Enum) != 1 || got[0].Params[0].Enum[0] != imageID {
		t.Fatalf("capability = %+v", got)
	}
	want := "Remove the image nginx:1.27 (aaaaaaaaaaaa) from docker-1. This frees up to 187 MB, because layers shared with other images stay. Pulse cannot undo this. To use the image again, pull or build it again."
	if got[0].Description != want {
		t.Fatalf("description = %q\nwant %q", got[0].Description, want)
	}
	untagged := offered(func(i *models.DockerImage, _ *models.DockerHost) { i.RepoTags = []string{"<none>:<none>"} })
	if len(untagged) != 1 || !strings.HasPrefix(untagged[0].Description, "Remove the untagged image aaaaaaaaaaaa from docker-1.") {
		t.Fatalf("untagged = %+v", untagged)
	}

	for name, change := range map[string]func(*models.DockerImage, *models.DockerHost){
		"reported container count": func(i *models.DockerImage, _ *models.DockerHost) { i.Containers = 1 },
		"stopped container by ID": func(_ *models.DockerImage, h *models.DockerHost) {
			h.Containers = []models.DockerContainer{{ID: "c", State: "exited", ImageDigest: imageID}}
		},
		"container by tag": func(_ *models.DockerImage, h *models.DockerHost) {
			h.Containers = []models.DockerContainer{{ID: "c", State: "running", Image: "nginx:1.27"}}
		},
		"two tags":        func(i *models.DockerImage, _ *models.DockerHost) { i.RepoTags = []string{"nginx:1.27", "nginx:latest"} },
		"short image ID":  func(i *models.DockerImage, _ *models.DockerHost) { i.ID = "aaaaaaaaaaaa" },
		"podman":          func(_ *models.DockerImage, h *models.DockerHost) { h.Runtime = "podman" },
		"unknown runtime": func(_ *models.DockerImage, h *models.DockerHost) { h.Runtime = "" },
		"no agent":        func(_ *models.DockerImage, h *models.DockerHost) { h.AgentID = "" },
		"stale report":    func(_ *models.DockerImage, h *models.DockerHost) { h.LastSeen = now.Add(-time.Hour) },
		"blocked by host policy": func(_ *models.DockerImage, h *models.DockerHost) {
			h.Security = &models.DockerHostSecurity{MutatingCommandsBlocked: true}
		},
	} {
		if got := offered(change); len(got) != 0 {
			t.Errorf("%s: offered %+v", name, got)
		}
	}
}

func TestAutomationCapabilitiesLeaveOutImageRemoval(t *testing.T) {
	all := []ResourceCapability{{Name: "start"}, {Name: DockerImageRemoveCapability}, {Name: "stop"}}
	got := AutomationCapabilities(all)
	if len(got) != 2 || got[0].Name != "start" || got[1].Name != "stop" || len(all) != 3 || all[1].Name != DockerImageRemoveCapability {
		t.Fatalf("got = %+v, all = %+v", got, all)
	}
	if got := AutomationCapabilities(all[:1]); len(got) != 1 {
		t.Fatalf("other capabilities changed: %+v", got)
	}
}
