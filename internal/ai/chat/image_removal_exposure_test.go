package chat

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestImageRemovalIsNotInTheAssistantHandoff(t *testing.T) {
	resource := unifiedresources.Resource{Capabilities: []unifiedresources.ResourceCapability{{Name: unifiedresources.DockerImageRemoveCapability, Description: "Remove the image"}}}
	if got := formatHandoffResourceCapabilities(resource, nil, 5); got != "" {
		t.Errorf("handoff = %q", got)
	}
}
