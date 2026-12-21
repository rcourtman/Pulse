package api

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/api/apicontext"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unified "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestDockerReportHostIndexKeepsTokenAndAgentScopes(t *testing.T) {
	t.Parallel()
	rows := []unified.DockerReportIdentity{
		{TokenID: " shared ", AgentID: " agent-a ", HostSourceID: " host-a "},
		{TokenID: "shared", AgentID: "agent-a", HostSourceID: "host-a"}, // Another row on the same host.
		{TokenID: "shared", AgentID: "agent-a", HostSourceID: " "},
		{TokenID: "shared", AgentID: "agent-b", HostSourceID: "host-b"},
		{TokenID: " shared ", AgentID: "agent-b", HostSourceID: "host-c"},
		{TokenID: "different", AgentID: "agent-a", HostSourceID: "host-d"},
		{TokenID: "shared", HostSourceID: "host-e"},
		{TokenID: "no-agent", HostSourceID: "host-a"},
		{TokenID: "no-agent", HostSourceID: "host-b"},
		{},
	}
	batch := indexDockerReportHosts(rows, "")
	for _, tt := range []struct {
		token, agent        string
		singleSession, want bool
	}{
		{"shared", "agent-a", false, false},
		{"shared", "agent-a", true, true},
		{"shared", "agent-b", false, true},
		{"different", "agent-a", true, false},
		{"no-agent", "", false, false},
		{"no-agent", "", true, true},
		{"absent", "agent-a", true, false},
	} {
		if got := batch.ambiguous(tt.token, tt.agent, tt.singleSession); got != tt.want {
			t.Errorf("batch(%q, %q, %t) = %t, want %t", tt.token, tt.agent, tt.singleSession, got, tt.want)
		}
		direct := indexDockerReportHosts(rows, tt.token)
		if got := direct.ambiguous(tt.token, tt.agent, tt.singleSession); got != tt.want {
			t.Errorf("direct(%q, %q, %t) = %t, want %t", tt.token, tt.agent, tt.singleSession, got, tt.want)
		}
	}
}

type countingDockerReadinessSeeds struct {
	seeds map[string]resourceUnifiedSeedProvider
	reads map[string]int
}

func (p *countingDockerReadinessSeeds) ReadSnapshot() models.StateSnapshot {
	return p.seeds["default"].snapshot
}

func (p *countingDockerReadinessSeeds) UnifiedResourceSnapshot() ([]unified.Resource, time.Time) {
	return p.UnifiedResourceSnapshotForTenant("default")
}

func (p *countingDockerReadinessSeeds) UnifiedReadStateForTenant(orgID string) unified.ReadState {
	return SnapshotReadState(p.seeds[orgID].snapshot)
}

func (p *countingDockerReadinessSeeds) UnifiedResourceSnapshotForTenant(orgID string) ([]unified.Resource, time.Time) {
	p.reads[orgID]++
	return p.seeds[orgID].UnifiedResourceSnapshot()
}

func TestDockerReadinessUsesOneTenantInventoryPerPassAndFreshDispatch(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rows := []unified.Resource{
		dockerContainerActionResource("app-container:web", "docker", "running", now),
		dockerContainerActionResource("app-container:worker", "docker", "running", now),
	}
	for i := range rows {
		rows[i].Docker.TokenID = "shared"
		rows[i].Docker.HostSourceID = "primary-host"
		rows[i].Docker.Hostname = "primary"
	}
	otherHost := unified.Resource{
		ID: "docker-host:other", Name: "Other host", Type: unified.ResourceTypeAgent,
		LastSeen: now, Sources: []unified.DataSource{unified.SourceDocker},
		Docker: &unified.DockerData{TokenID: "shared", AgentID: "agent-2", HostSourceID: "other-host"},
	}
	twoHosts := append(append([]unified.Resource(nil), rows...), otherHost)
	seeds := &countingDockerReadinessSeeds{
		seeds: map[string]resourceUnifiedSeedProvider{
			"default": {snapshot: models.StateSnapshot{LastUpdate: now}, resources: rows},
			"other":   {snapshot: models.StateSnapshot{LastUpdate: now}, resources: twoHosts},
		},
		reads: make(map[string]int),
	}
	h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
	t.Cleanup(func() { _ = h.CloseStores() })
	h.SetStateProvider(seeds)
	h.SetTenantStateProvider(seeds)
	agents := &scopedFakeDockerActionAgentCommander{
		fakeDockerActionAgentCommander: &fakeDockerActionAgentCommander{connected: map[string]bool{"agent-1": true}},
		tokenAgents:                    map[string]string{"shared": "agent-1"},
	}
	executor := newDockerContainerActionExecutor(h, agents).(dockerContainerActionExecutor)
	h.SetActionExecutor(newRoutedActionExecutor(h, executor))

	checkPass := func(orgID string, wantRefusal bool) {
		t.Helper()
		work := append([]unified.Resource(nil), rows...)
		readsBefore := seeds.reads[orgID]
		h.AttachBroadcastActionRefusals(orgID, work)
		for _, row := range work {
			readiness, refused := dockerActionReadinessByName(row.ActionReadiness, "restart")
			if refused != wantRefusal || (refused && (readiness.Available || readiness.ReasonCode != "command_agent_disconnected")) {
				t.Fatalf("%s: readiness for %s = %#v, want refusal %t", orgID, row.ID, row.ActionReadiness, wantRefusal)
			}
			if len(row.Capabilities) != 1 || row.Capabilities[0].Name != "restart" {
				t.Fatalf("broadcast changed advertised capability: %#v", row.Capabilities)
			}
		}
		if got := seeds.reads[orgID] - readsBefore; got != 1 {
			t.Fatalf("%s: registry source read %d times in one pass, want 1", orgID, got)
		}
	}
	checkPass("default", false)
	checkPass("other", true) // The second host is not in the projected rows.
	checkPass("default", false)

	record := dockerContainerActionRecord("fixture-action", rows[0].ID, "restart")
	dockerActionDispatchContext(t, executor, record) // Binding works before the inventory changes.
	seeds.seeds["default"] = resourceUnifiedSeedProvider{
		snapshot: models.StateSnapshot{LastUpdate: now.Add(time.Second)}, resources: twoHosts,
	}
	// Do not perform a new display pass before dispatch: an earlier ready row
	// must not let a pending action reuse the old registry or agent answer.
	attempt, err := unified.NewActionDispatchAttempt(record.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, err = executor.BindActionDispatch(context.Background(), record, attempt)
	if err == nil || !strings.Contains(err.Error(), "is reporting multiple Docker hosts") {
		t.Fatalf("dispatch binding after inventory changed = %v, want ambiguity refusal", err)
	}
	checkPass("default", true)
	seeds.seeds["default"] = resourceUnifiedSeedProvider{
		snapshot: models.StateSnapshot{LastUpdate: now.Add(2 * time.Second)}, resources: rows,
	}
	checkPass("default", false)
}

// A pass answers each Docker identity's command session once, and every
// readiness it projects equals the one a live, unbatched check returns. Two
// identities stay apart, and the next pass reads sessions afresh.
func TestDockerReadinessPassAnswersEachIdentityOnceAndMatchesLiveChecks(t *testing.T) {
	now := time.Now().UTC()
	rows := []unified.Resource{
		dockerContainerActionResource("app-container:web", "docker", "running", now),
		dockerContainerActionResource("app-container:worker", "docker", "running", now),
		dockerContainerActionResource("app-container:cache", "docker", "running", now),
	}
	for i := range rows[:2] {
		rows[i].Docker.TokenID = "shared"
		rows[i].Docker.HostSourceID = "primary-host"
		rows[i].Docker.Hostname = "primary"
	}
	rows[2].Docker.AgentID = "agent-3"
	rows[2].Docker.TokenID = "lonely"
	rows[2].Docker.HostSourceID = "other-host"
	rows[2].Docker.Hostname = "other"
	seeds := &countingDockerReadinessSeeds{
		seeds: map[string]resourceUnifiedSeedProvider{
			"default": {snapshot: models.StateSnapshot{LastUpdate: now}, resources: rows},
		},
		reads: make(map[string]int),
	}
	h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
	t.Cleanup(func() { _ = h.CloseStores() })
	h.SetStateProvider(seeds)
	h.SetTenantStateProvider(seeds)
	agents := &scopedFakeDockerActionAgentCommander{
		fakeDockerActionAgentCommander: &fakeDockerActionAgentCommander{connected: map[string]bool{"agent-1": true}},
		tokenAgents:                    map[string]string{"shared": "agent-1"},
	}
	executor := newDockerContainerActionExecutor(h, agents).(dockerContainerActionExecutor)
	orgCtx := context.WithValue(context.Background(), apicontext.OrgIDContextKey, "default")
	request := func(row unified.Resource) unified.ActionRequest {
		return unified.ActionRequest{ResourceID: row.ID, CapabilityName: "restart"}
	}

	pass := func() (context.Context, []unified.ResourceActionReadiness) {
		ctx := withAgentLookupMemo(orgCtx)
		out := make([]unified.ResourceActionReadiness, len(rows))
		for i, row := range rows {
			out[i] = executor.CheckActionAvailable(ctx, request(row), row)
		}
		return ctx, out
	}
	ctx, batched := pass()
	for i, row := range rows {
		if live := executor.CheckActionAvailable(orgCtx, request(row), row); !reflect.DeepEqual(batched[i], live) {
			t.Fatalf("%s: pass readiness %#v differs from live readiness %#v", row.ID, batched[i], live)
		}
	}
	if !batched[0].Available || !batched[1].Available {
		t.Fatalf("connected host's containers were refused: %#v", batched[:2])
	}
	if batched[2].Available || batched[2].ReasonCode != "command_agent_disconnected" || !strings.Contains(batched[2].Detail, "lonely") {
		t.Fatalf("other identity borrowed the connected host's session: %#v", batched[2])
	}
	if got := len(agentLookupMemoForContext(ctx).dockerSessions); got != 2 {
		t.Fatalf("pass resolved %d Docker identities, want 2", got)
	}

	agents.connected["agent-1"] = false
	delete(agents.tokenAgents, "shared")
	_, next := pass()
	for i, row := range rows[:2] {
		if next[i].Available || next[i].ReasonCode != "command_agent_disconnected" {
			t.Fatalf("%s: next pass kept the earlier session: %#v", row.ID, next[i])
		}
		if live := executor.CheckActionAvailable(orgCtx, request(row), row); !reflect.DeepEqual(next[i], live) {
			t.Fatalf("%s: next pass readiness %#v differs from live readiness %#v", row.ID, next[i], live)
		}
	}
}

func TestHostCommandsDisabledRefusalIsFormattedOncePerPass(t *testing.T) {
	ctx := withAgentLookupMemo(context.Background())
	first := passHostCommandsDisabledRefusal(ctx, "nas")
	if want := actionlifecycle.HostCommandsDisabledRefusal("nas"); first != want {
		t.Fatalf("pass refusal = %q, want %q", first, want)
	}
	if other := passHostCommandsDisabledRefusal(ctx, "edge"); other != actionlifecycle.HostCommandsDisabledRefusal("edge") {
		t.Fatalf("pass refusal for another host = %q", other)
	}
	if got := len(agentLookupMemoForContext(ctx).dockerRefusals); got != 2 {
		t.Fatalf("pass cached %d refusals, want 2", got)
	}
	if live := passHostCommandsDisabledRefusal(context.Background(), "nas"); live != first {
		t.Fatalf("live refusal = %q, want %q", live, first)
	}
}

func TestDockerReadinessSharedNetworkUpdate(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	vpn := dockerContainerUpdateActionResource("app-container:vpn", "docker", now)
	vpn.Name, vpn.Docker.HostSourceID = "vpn", "tower"
	client := dockerContainerUpdateActionResource("app-container:client", "docker", now)
	client.Name, client.Docker.HostSourceID = "client", "tower"
	client.Docker.ContainerID = strings.Repeat("b", 64)
	client.Docker.NetworkMode = "container:" + vpn.Docker.ContainerID
	other := dockerContainerActionResource("app-container:other", "docker", "exited", now)
	other.Name, other.Docker.HostSourceID = "other", "another-host"
	other.Docker.ContainerID = strings.Repeat("c", 64)
	other.Docker.NetworkMode = "container:vpn"

	h := newActionTestResourceHandlers(t, &config.Config{DataPath: t.TempDir()})
	t.Cleanup(func() { _ = h.CloseStores() })
	agents := &fakeDockerActionAgentCommander{connected: map[string]bool{"agent-1": true}}
	executor := newDockerContainerActionExecutor(h, agents).(dockerContainerActionExecutor)
	h.SetActionExecutor(newRoutedActionExecutor(h, executor))
	setInventory := func(rows ...unified.Resource) {
		h.SetStateProvider(resourceUnifiedSeedProvider{
			snapshot: models.StateSnapshot{LastUpdate: now}, resources: rows,
		})
	}
	setInventory(vpn, client, other)
	// The client need not be visible in the projection.
	work := []unified.Resource{vpn}
	h.AttachBroadcastActionRefusals("default", work)
	refusal, ok := dockerActionReadinessByName(work[0].ActionReadiness, "update")
	if !ok || refusal.Available || refusal.ReasonCode != "docker_network_shared" ||
		!strings.Contains(refusal.Reason, "client") || strings.Contains(refusal.Reason, "other") {
		t.Fatalf("network refusal = %#v", work[0].ActionReadiness)
	}
	if _, blocked := dockerActionReadinessByName(work[0].ActionReadiness, "restart"); blocked {
		t.Fatal("network refusal leaked into restart")
	}
	check := func(row unified.Resource, available bool) {
		t.Helper()
		got := executor.CheckActionAvailable(context.Background(), unified.ActionRequest{CapabilityName: "update"}, row)
		if got.Name != "update" || got.Available != available {
			t.Fatalf("update readiness for %s = %#v, want available %t", row.Name, got, available)
		}
	}
	check(vpn, false)
	check(client, true)
	vpn.Docker.ComposeSourceRegistered = true
	check(vpn, true)
	vpn.Docker.ComposeSourceRegistered = false
	setInventory(vpn, other)
	check(vpn, true)
}
