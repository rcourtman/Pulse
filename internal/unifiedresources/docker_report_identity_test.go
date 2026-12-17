package unifiedresources

import (
	"sort"
	"testing"
	"time"
)

func dockerReportIdentitiesFromList(resources []Resource) []DockerReportIdentity {
	var out []DockerReportIdentity
	for i := range resources {
		if docker := resources[i].Docker; docker != nil {
			out = append(out, DockerReportIdentity{TokenID: docker.TokenID, HostSourceID: docker.HostSourceID, AgentID: docker.AgentID})
		}
	}
	return out
}

func sortDockerReportIdentities(ids []DockerReportIdentity) {
	sort.Slice(ids, func(i, j int) bool {
		a, b := ids[i], ids[j]
		if a.TokenID != b.TokenID {
			return a.TokenID < b.TokenID
		}
		if a.HostSourceID != b.HostSourceID {
			return a.HostSourceID < b.HostSourceID
		}
		return a.AgentID < b.AgentID
	})
}

func assertDockerReportIdentitiesMatchList(t *testing.T, rr *ResourceRegistry) {
	t.Helper()
	got := rr.DockerReportIdentities()
	want := dockerReportIdentitiesFromList(rr.List())
	sortDockerReportIdentities(got)
	sortDockerReportIdentities(want)
	if len(got) != len(want) {
		t.Fatalf("DockerReportIdentities() returned %d identities, List() has %d: got %+v want %+v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("identity %d = %+v, want %+v (got %+v want %+v)", i, got[i], want[i], got, want)
		}
	}
}

// Action admission refuses a token that reports several Docker hosts. The
// non-cloning projection must see the same canonical Docker identities as a
// full List, including rows a later report adds.
func TestDockerReportIdentitiesMatchCanonicalList(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rr := NewRegistry(nil)
	if got := rr.DockerReportIdentities(); len(got) != 0 {
		t.Fatalf("empty registry returned %+v", got)
	}
	rr.IngestResources([]Resource{
		{
			ID: "docker-host:a", Name: "host-a", Type: ResourceTypeAgent, LastSeen: now,
			Sources: []DataSource{SourceDocker},
			Docker:  &DockerData{TokenID: " shared ", AgentID: "agent-a", HostSourceID: "host-a"},
		},
		{
			ID: "docker-host:b", Name: "host-b", Type: ResourceTypeAgent, LastSeen: now,
			Sources: []DataSource{SourceDocker},
			Docker:  &DockerData{TokenID: "shared", AgentID: "agent-b", HostSourceID: "host-b"},
		},
		{
			ID: "agent-only", Name: "plain", Type: ResourceTypeAgent, LastSeen: now,
			Agent: &AgentData{AgentID: "agent-c", Hostname: "plain"},
		},
	})
	assertDockerReportIdentitiesMatchList(t, rr)
	if got := rr.DockerReportIdentities(); len(got) != 2 {
		t.Fatalf("expected two Docker identities, got %+v", got)
	}

	rr.IngestResources([]Resource{{
		ID: "docker-host:c", Name: "host-c", Type: ResourceTypeAgent, LastSeen: now,
		Sources: []DataSource{SourceDocker},
		Docker:  &DockerData{TokenID: "other", HostSourceID: "host-c"},
	}})
	assertDockerReportIdentitiesMatchList(t, rr)
}
