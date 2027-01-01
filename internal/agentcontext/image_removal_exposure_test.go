package agentcontext

import (
	"strings"
	"testing"
	"time"

	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestImageRemovalIsNotInTheAgentContext(t *testing.T) {
	resource := unified.Resource{Capabilities: []unified.ResourceCapability{{Name: unified.DockerImageRemoveCapability, Description: "Remove the image"}}}
	for _, fact := range buildAgentSafetyContextSection(resource, BuildOptions{}, time.Now()).Facts {
		if strings.Contains(fact.Value, unified.DockerImageRemoveCapability) || fact.Label == "Governed capabilities" {
			t.Errorf("fact = %+v", fact)
		}
	}
}
