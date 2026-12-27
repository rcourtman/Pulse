package tools

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// twoSiteExecutor is two standalone Proxmox connections that reuse the node
// name, VMIDs, guest names and storage names, and two Docker hosts that both
// run a container called web.
func twoSiteExecutor() (*PulseToolExecutor, *unifiedresources.ResourceRegistry) {
	now := time.Now().UTC()
	var snapshot models.StateSnapshot
	for _, site := range []string{"home", "office"} {
		snapshot.Nodes = append(snapshot.Nodes, models.Node{ID: site + "-pve1", Name: "pve1", Instance: site, Status: "online", LastSeen: now})
		snapshot.VMs = append(snapshot.VMs,
			models.VM{ID: site + ":pve1:101", VMID: 101, Name: "db", Node: "pve1", Instance: site, Status: "running", Type: "qemu", LastSeen: now},
			models.VM{ID: site + ":pve1:102", VMID: 102, Name: "only-" + site, Node: "pve1", Instance: site, Status: "running", Type: "qemu", Tags: []string{"tag-" + site}, LastSeen: now})
		snapshot.Storage = append(snapshot.Storage, models.Storage{ID: site + "-pve1-local", Name: "local", Node: "pve1", Instance: site, Type: "dir", Status: "available", Total: 100, Used: 10, Free: 90, Usage: 10, Active: true, Enabled: true})
		snapshot.DockerHosts = append(snapshot.DockerHosts, models.DockerHost{ID: "docker-" + site, AgentID: "agent-" + site, Hostname: "docker-" + site, DisplayName: "NAS", Status: "online", LastSeen: now, IntervalSeconds: 30,
			Containers: []models.DockerContainer{{ID: "c0ffee" + site, Name: "web", State: "running", Status: "Up"}}})
	}
	registry := unifiedresources.NewRegistry(nil)
	registry.IngestSnapshot(snapshot)
	return NewPulseToolExecutor(ExecutorConfig{ReadState: registry, UnifiedResourceProvider: &registryUnifiedQueryProvider{registry}}), registry
}

func TestGetRefusesAReferenceSeveralResourcesShare(t *testing.T) {
	executor, registry := twoSiteExecutor()
	get := func(resourceType, id string) CallToolResult {
		t.Helper()
		result, err := executor.ExecuteTool(context.Background(), "pulse_query", map[string]interface{}{"action": "get", "resource_type": resourceType, "resource_id": id})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, tc := range []struct {
		resourceType, ref string
		canonical         unifiedresources.ResourceType
	}{
		{"vm", "db", unifiedresources.ResourceTypeVM},
		{"vm", "101", unifiedresources.ResourceTypeVM},
		{"node", "pve1", unifiedresources.ResourceTypeAgent},
		{"storage", "local", unifiedresources.ResourceTypeStorage},
		{"app-container", "web", unifiedresources.ResourceTypeAppContainer},
		{"docker-host", "NAS", unifiedresources.ResourceTypeAgent},
	} {
		result := get(tc.resourceType, tc.ref)
		text := result.Content[0].Text
		if !result.IsError {
			t.Errorf("%s %q answered with one of two resources: %s", tc.resourceType, tc.ref, text)
			continue
		}
		listed := 0
		for _, resource := range registry.ListByType(tc.canonical) {
			if !strings.Contains(text, resource.ID) {
				continue
			}
			listed++
			if result := get(tc.resourceType, resource.ID); result.IsError {
				t.Errorf("%s %q offered ID %s, which get refuses: %s", tc.resourceType, tc.ref, resource.ID, result.Content[0].Text)
			}
		}
		if listed != 2 {
			t.Errorf("%s %q lists %d of the 2 IDs: %s", tc.resourceType, tc.ref, listed, text)
		}
	}
	if result := get("vm", "only-home"); result.IsError || !strings.Contains(result.Content[0].Text, `"name":"only-home"`) {
		t.Errorf("a unique name must still resolve: %s", result.Content[0].Text)
	}
}

func TestGetDoesNotAnswerForANodeOrTagWithAGuest(t *testing.T) {
	executor, _ := twoSiteExecutor()
	for _, ref := range []string{"pve1", "tag-home"} {
		result, err := executor.ExecuteTool(context.Background(), "pulse_query", map[string]interface{}{"action": "get", "resource_type": "vm", "resource_id": ref})
		if err != nil {
			t.Fatal(err)
		}
		if text := result.Content[0].Text; !strings.Contains(text, "not_found") {
			t.Errorf("get vm %q returned a guest that has another name: %s", ref, text)
		}
	}
}
