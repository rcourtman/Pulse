package monitoring

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func linkedContainerResource(id, host, name string) unifiedresources.Resource {
	return unifiedresources.Resource{ID: id, Type: unifiedresources.ResourceTypeAppContainer, Name: name, Docker: &unifiedresources.DockerData{HostSourceID: host}}
}

// An image update recreates the container. A check somebody linked to it by
// hand has to stay with it, or it goes silent on the page of the container.
func TestAvailabilityLinkFollowsARecreatedContainer(t *testing.T) {
	t.Parallel()
	targets := []config.AvailabilityTarget{{ID: "check", LinkedResourceID: "app-container-old"}}

	remembered, changed := migrateAvailabilityLinkedResources(targets, []unifiedresources.Resource{linkedContainerResource("app-container-old", "host-1", "/web")})
	want := config.AvailabilityLinkedContainer{ResourceID: "app-container-old", HostID: "host-1", Name: "web"}
	if !changed || remembered[0].LinkedContainer == nil || *remembered[0].LinkedContainer != want {
		t.Fatalf("remembered = %+v (changed %v), want %+v", remembered[0].LinkedContainer, changed, want)
	}
	if targets[0].LinkedContainer != nil {
		t.Fatal("the caller's targets were rewritten")
	}

	recreated := linkedContainerResource("app-container-new", "host-1", "web")
	elsewhere := linkedContainerResource("app-container-other", "host-2", "web")
	moved, changed := migrateAvailabilityLinkedResources(remembered, []unifiedresources.Resource{elsewhere, recreated})
	if !changed || moved[0].LinkedResourceID != "app-container-new" || moved[0].LinkedContainer.ResourceID != "app-container-new" {
		t.Fatalf("moved = %+v (changed %v), want the recreated container", moved[0], changed)
	}
	if _, again := migrateAvailabilityLinkedResources(moved, []unifiedresources.Resource{elsewhere, recreated}); again {
		t.Fatal("a settled link was rewritten")
	}
}

func TestAvailabilityLinkStaysWhenTheContainerIsNotCertain(t *testing.T) {
	t.Parallel()
	known := &config.AvailabilityLinkedContainer{ResourceID: "app-container-old", HostID: "host-1", Name: "web"}
	for name, test := range map[string]struct {
		target    config.AvailabilityTarget
		resources []unifiedresources.Resource
	}{
		"another host": {
			config.AvailabilityTarget{LinkedResourceID: "app-container-old", LinkedContainer: known},
			[]unifiedresources.Resource{linkedContainerResource("app-container-new", "host-2", "web")},
		},
		"two namesakes": {
			config.AvailabilityTarget{LinkedResourceID: "app-container-old", LinkedContainer: known},
			[]unifiedresources.Resource{linkedContainerResource("app-container-a", "host-1", "web"), linkedContainerResource("app-container-b", "host-1", "web")},
		},
		"linked to something else since": {
			config.AvailabilityTarget{LinkedResourceID: "app-container-gone", LinkedContainer: known},
			[]unifiedresources.Resource{linkedContainerResource("app-container-new", "host-1", "web")},
		},
	} {
		if got, changed := migrateAvailabilityLinkedResources([]config.AvailabilityTarget{test.target}, test.resources); changed {
			t.Errorf("%s: link moved to %q", name, got[0].LinkedResourceID)
		}
	}
}
