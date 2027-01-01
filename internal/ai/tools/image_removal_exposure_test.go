package tools

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestImageRemovalIsNotAnAssistantAction(t *testing.T) {
	resource := unifiedresources.Resource{Capabilities: []unifiedresources.ResourceCapability{{Name: unifiedresources.DockerImageRemoveCapability}, {Name: "restart"}}}
	if names := advertisedCapabilityNames(resource); len(names) != 1 || names[0] != "restart" {
		t.Errorf("Assistant is told about %v", names)
	}
	if name, ok := advertisedActionName(resource, unifiedresources.DockerImageRemoveCapability); ok {
		t.Errorf("Assistant can ask for %q", name)
	}
}
