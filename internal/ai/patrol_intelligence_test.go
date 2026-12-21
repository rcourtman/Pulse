package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	ur "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

// --- Mock GuestProber ---

type mockGuestProber struct {
	agents   map[string]string                // hostname -> agentID
	sessions []agentexec.ConnectedAgent       // sessions a hostname map cannot hold, such as same-named ones
	results  map[string]map[string]PingResult // agentID -> ip -> result
	err      error
}

func (m *mockGuestProber) GetConnectedAgents() []agentexec.ConnectedAgent {
	agents := make([]agentexec.ConnectedAgent, 0, len(m.agents)+len(m.sessions))
	for hostname, id := range m.agents {
		agents = append(agents, agentexec.ConnectedAgent{AgentID: id, Hostname: hostname})
	}
	return append(agents, m.sessions...)
}

func (m *mockGuestProber) PingGuests(ctx context.Context, agentID string, ips []string) (map[string]PingResult, error) {
	if m.err != nil {
		return nil, m.err
	}
	if results, ok := m.results[agentID]; ok {
		filtered := make(map[string]PingResult)
		for _, ip := range ips {
			if r, found := results[ip]; found {
				filtered[ip] = r
			}
		}
		return filtered, nil
	}
	return map[string]PingResult{}, nil
}

// --- Mock Discovery Store helpers ---

// --- Tests ---

func TestGatherGuestIntelligence_Reachability(t *testing.T) {
	t.Parallel()
	prober := &mockGuestProber{
		agents: map[string]string{"pve1": "agent-1"},
		results: map[string]map[string]PingResult{
			"agent-1": {
				"10.0.0.1": {Reachable: true},
				"10.0.0.2": {Reachable: false},
			},
		},
	}

	ps := NewPatrolService(nil, nil)
	ps.SetGuestProber(prober)

	ps.SetReadState(&mockReadState{
		vms: []*ur.VMView{
			newTestVMView("qemu/100", "vm-up", 100, "pve1", "", ur.StatusOnline, false, []string{"10.0.0.1"}),
			newTestVMView("qemu/101", "vm-down", 101, "pve1", "", ur.StatusOnline, false, []string{"10.0.0.2"}),
		},
	})

	intel := ps.gatherGuestIntelligence(context.Background())

	if gi := intel["qemu/100"]; gi == nil || gi.Reachable == nil || !*gi.Reachable {
		t.Error("expected qemu/100 to be reachable")
	}
	if gi := intel["qemu/101"]; gi == nil || gi.Reachable == nil || *gi.Reachable {
		t.Error("expected qemu/101 to be unreachable")
	}
}

func TestGatherGuestIntelligence_StoppedGuestsNotPinged(t *testing.T) {
	t.Parallel()
	prober := &mockGuestProber{
		agents:  map[string]string{"pve1": "agent-1"},
		results: map[string]map[string]PingResult{},
	}

	ps := NewPatrolService(nil, nil)
	ps.SetGuestProber(prober)

	ps.SetReadState(&mockReadState{
		vms: []*ur.VMView{
			newTestVMView("qemu/100", "stopped-vm", 100, "pve1", "", ur.StatusOffline, false, []string{"10.0.0.1"}),
		},
	})

	intel := ps.gatherGuestIntelligence(context.Background())
	if gi := intel["qemu/100"]; gi == nil {
		t.Fatal("expected intel entry for stopped VM")
	} else if gi.Reachable != nil {
		t.Error("stopped VM should not have reachability checked (Reachable should be nil)")
	}
}

func TestGatherGuestIntelligence_NoAgentOnNode(t *testing.T) {
	t.Parallel()
	prober := &mockGuestProber{
		agents: map[string]string{}, // no agents connected
	}

	ps := NewPatrolService(nil, nil)
	ps.SetGuestProber(prober)

	ps.SetReadState(&mockReadState{
		vms: []*ur.VMView{
			newTestVMView("qemu/100", "vm-1", 100, "pve1", "", ur.StatusOnline, false, []string{"10.0.0.1"}),
		},
	})

	intel := ps.gatherGuestIntelligence(context.Background())
	if gi := intel["qemu/100"]; gi == nil {
		t.Fatal("expected intel entry")
	} else if gi.Reachable != nil {
		t.Error("should show - (nil) when no agent available")
	}
}

func TestGatherGuestIntelligence_NoIPAddress(t *testing.T) {
	t.Parallel()
	prober := &mockGuestProber{
		agents: map[string]string{"pve1": "agent-1"},
	}

	ps := NewPatrolService(nil, nil)
	ps.SetGuestProber(prober)

	ps.SetReadState(&mockReadState{
		vms: []*ur.VMView{
			newTestVMView("qemu/100", "no-ip-vm", 100, "pve1", "", ur.StatusOnline, false, nil),
		},
	})

	intel := ps.gatherGuestIntelligence(context.Background())
	if gi := intel["qemu/100"]; gi == nil {
		t.Fatal("expected intel entry")
	} else if gi.Reachable != nil {
		t.Error("should show - (nil) when guest has no IP")
	}
}

func TestGatherGuestIntelligence_ProberError(t *testing.T) {
	t.Parallel()
	prober := &mockGuestProber{
		agents: map[string]string{"pve1": "agent-1"},
		err:    fmt.Errorf("connection refused"),
	}

	ps := NewPatrolService(nil, nil)
	ps.SetGuestProber(prober)

	ps.SetReadState(&mockReadState{
		vms: []*ur.VMView{
			newTestVMView("qemu/100", "vm-1", 100, "pve1", "", ur.StatusOnline, false, []string{"10.0.0.1"}),
		},
	})

	intel := ps.gatherGuestIntelligence(context.Background())
	// Should not crash, guest should still be in map but without reachability
	if gi := intel["qemu/100"]; gi == nil {
		t.Fatal("expected intel entry despite prober error")
	} else if gi.Reachable != nil {
		t.Error("should show nil reachability when prober fails")
	}
}

func TestGatherGuestIntelligence_NilProber(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	// No prober set

	ps.SetReadState(&mockReadState{
		vms: []*ur.VMView{
			newTestVMView("qemu/100", "vm-1", 100, "pve1", "", ur.StatusOnline, false, []string{"10.0.0.1"}),
		},
	})

	intel := ps.gatherGuestIntelligence(context.Background())
	if gi := intel["qemu/100"]; gi == nil {
		t.Fatal("expected intel entry")
	} else if gi.Reachable != nil {
		t.Error("should show nil reachability when no prober set")
	}
}

func TestGatherGuestIntelligence_TemplatesSkipped(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)

	ps.SetReadState(&mockReadState{
		vms: []*ur.VMView{
			newTestVMView("qemu/9000", "template-vm", 9000, "pve1", "", ur.StatusOffline, true, nil),
		},
		containers: []*ur.ContainerView{
			newTestContainerView("lxc/9001", "template-ct", 9001, "pve1", "", ur.StatusOffline, true, nil),
		},
	})

	intel := ps.gatherGuestIntelligence(context.Background())
	if _, ok := intel["qemu/9000"]; ok {
		t.Error("template VM should be skipped")
	}
	if _, ok := intel["lxc/9001"]; ok {
		t.Error("template container should be skipped")
	}
}

func TestGatherGuestIntelligence_NilReadState(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	// ReadState not wired — should return empty map without panic.

	intel := ps.gatherGuestIntelligence(context.Background())
	if len(intel) != 0 {
		t.Fatalf("expected empty intel when ReadState is nil, got %d entries", len(intel))
	}
}

// --- agent-exec ping probe helper tests ---

func TestCanonicalPingIP(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"ipv4", " 10.0.0.1 ", "10.0.0.1"},
		{"ipv6", "2001:db8::1", "2001:db8::1"},
		{"ipv4 mapped ipv6", "::ffff:10.0.0.2", "10.0.0.2"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := canonicalPingIP(tc.raw)
			if err != nil {
				t.Fatalf("canonicalPingIP(%q) returned error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("canonicalPingIP(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestCanonicalPingIPRejectsInvalidTargets(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"", "example.com", "10.0.0.1; rm -rf /"} {
		t.Run(raw, func(t *testing.T) {
			if _, err := canonicalPingIP(raw); err == nil {
				t.Fatalf("expected canonicalPingIP(%q) to reject target", raw)
			}
		})
	}
}

func TestPingCommandForIP(t *testing.T) {
	t.Parallel()
	if got := pingCommandForIP("10.0.0.1"); got != "ping -c 1 -W 1 10.0.0.1" {
		t.Fatalf("pingCommandForIP() = %q", got)
	}
}

// --- formatReachable / formatService / reachableFromIntel tests ---

func TestFormatReachable(t *testing.T) {
	t.Parallel()
	trueVal := true
	falseVal := false

	if got := formatReachable(nil); got != "-" {
		t.Errorf("formatReachable(nil) = %q, want %q", got, "-")
	}
	if got := formatReachable(&trueVal); got != "yes" {
		t.Errorf("formatReachable(true) = %q, want %q", got, "yes")
	}
	if got := formatReachable(&falseVal); got != "NO" {
		t.Errorf("formatReachable(false) = %q, want %q", got, "NO")
	}
}

func TestReachableFromIntel(t *testing.T) {
	t.Parallel()
	if got := reachableFromIntel(nil); got != nil {
		t.Error("reachableFromIntel(nil) should be nil")
	}
	trueVal := true
	gi := &GuestIntelligence{Reachable: &trueVal}
	if got := reachableFromIntel(gi); got == nil || !*got {
		t.Error("reachableFromIntel should return pointer to true")
	}
}

// --- buildServiceHealthIssues tests ---

func TestBuildServiceHealthIssues_Empty(t *testing.T) {
	t.Parallel()
	if got := buildServiceHealthIssues(nil); got != "" {
		t.Errorf("expected empty string for nil issues, got %q", got)
	}
	if got := buildServiceHealthIssues([]serviceHealthIssue{}); got != "" {
		t.Errorf("expected empty string for empty issues, got %q", got)
	}
}

func TestBuildServiceHealthIssues_WithIssues(t *testing.T) {
	t.Parallel()
	issues := []serviceHealthIssue{
		{name: "mail-relay", service: "Postfix", node: "pve1"},
		{name: "unknown-vm", service: "VM", node: "pve2"},
	}
	got := buildServiceHealthIssues(issues)

	if !strings.Contains(got, "# Service Health Issues") {
		t.Error("expected section header")
	}
	if !strings.Contains(got, "mail-relay (Postfix on pve1): Running but UNREACHABLE") {
		t.Errorf("expected mail-relay issue, got:\n%s", got)
	}
	if !strings.Contains(got, "unknown-vm (VM on pve2): Running but UNREACHABLE") {
		t.Errorf("expected unknown-vm issue, got:\n%s", got)
	}
}

// --- DetectReachabilitySignals tests ---

func TestDetectReachabilitySignals_UnreachableGuest(t *testing.T) {
	t.Parallel()
	falseVal := false
	trueVal := true
	intel := map[string]*GuestIntelligence{
		"qemu/100": {Name: "db-server", GuestType: "vm", Reachable: &falseVal},
		"lxc/101":  {Name: "web-proxy", GuestType: "lxc", Reachable: &trueVal},
		"qemu/102": {Name: "no-check", GuestType: "vm", Reachable: nil},
	}

	signals := DetectReachabilitySignals(intel)
	if len(signals) != 1 {
		t.Fatalf("expected 1 signal, got %d", len(signals))
	}

	s := signals[0]
	if s.SignalType != SignalGuestUnreachable {
		t.Errorf("SignalType = %q, want %q", s.SignalType, SignalGuestUnreachable)
	}
	if s.ResourceID != "qemu/100" {
		t.Errorf("ResourceID = %q, want %q", s.ResourceID, "qemu/100")
	}
	if s.ResourceName != "db-server" {
		t.Errorf("ResourceName = %q, want %q", s.ResourceName, "db-server")
	}
	if s.ResourceType != "vm" {
		t.Errorf("ResourceType = %q, want %q", s.ResourceType, "vm")
	}
	if s.SuggestedSeverity != "warning" {
		t.Errorf("SuggestedSeverity = %q, want %q", s.SuggestedSeverity, "warning")
	}
	if s.Category != "connectivity" {
		t.Errorf("Category = %q, want %q", s.Category, "connectivity")
	}
}

func TestDetectReachabilitySignals_AllReachable(t *testing.T) {
	t.Parallel()
	trueVal := true
	intel := map[string]*GuestIntelligence{
		"qemu/100": {Reachable: &trueVal},
		"lxc/101":  {Reachable: &trueVal},
	}

	signals := DetectReachabilitySignals(intel)
	if len(signals) != 0 {
		t.Fatalf("expected 0 signals when all reachable, got %d", len(signals))
	}
}

func TestDetectReachabilitySignals_NilIntel(t *testing.T) {
	t.Parallel()
	signals := DetectReachabilitySignals(nil)
	if len(signals) != 0 {
		t.Fatalf("expected 0 signals for nil intel, got %d", len(signals))
	}
}

func TestDetectReachabilitySignals_NoReachabilityData(t *testing.T) {
	t.Parallel()
	intel := map[string]*GuestIntelligence{
		"qemu/100": {Reachable: nil},
	}

	signals := DetectReachabilitySignals(intel)
	if len(signals) != 0 {
		t.Fatalf("expected 0 signals when reachability unchecked, got %d", len(signals))
	}
}

// --- Enriched seed context tests ---

func TestSeedResourceInventory_WithIntelligence(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	cfg := DefaultPatrolConfig()
	cfg.AnalyzeGuests = true

	trueVal := true
	falseVal := false
	intel := map[string]*GuestIntelligence{
		"qemu/100": {Name: "db-server", Reachable: &trueVal},
		"lxc/101":  {Name: "mail-relay", Reachable: &falseVal},
		"qemu/102": {Name: "dev-box", Reachable: nil},
	}

	state := models.StateSnapshot{
		VMs: []models.VM{
			{ID: "qemu/100", VMID: 100, Name: "db-server", Node: "pve1", Status: "running", CPU: 0.12, Memory: models.Memory{Usage: 65}, Disk: models.Disk{Usage: 45}},
			{ID: "qemu/102", VMID: 102, Name: "dev-box", Node: "pve2", Status: "running", CPU: 0.30, Memory: models.Memory{Usage: 70}, Disk: models.Disk{Usage: 60}},
		},
		Containers: []models.Container{
			{ID: "lxc/101", VMID: 101, Name: "mail-relay", Node: "pve1", Status: "running", CPU: 0.0, Memory: models.Memory{Usage: 10}, Disk: models.Disk{Usage: 8}},
		},
	}

	out := ps.seedResourceInventoryState(patrolRuntimeStateForTest(ps, state), nil, cfg, time.Now(), false, intel)

	// Check table headers
	if !strings.Contains(out, "| Reachable |") {
		t.Errorf("expected Reachable column header, got:\n%s", out)
	}

	// Check reachability values
	if !strings.Contains(out, "| yes |") {
		t.Errorf("expected 'yes' reachability, got:\n%s", out)
	}
	if !strings.Contains(out, "| NO |") {
		t.Errorf("expected 'NO' reachability, got:\n%s", out)
	}

	// Check health issues section
	if !strings.Contains(out, "# Service Health Issues") {
		t.Errorf("expected Service Health Issues section, got:\n%s", out)
	}
	if !strings.Contains(out, "mail-relay (Container on pve1): Running but UNREACHABLE") {
		t.Errorf("expected mail-relay unreachable issue, got:\n%s", out)
	}
}

func TestSeedResourceInventory_NilIntelligence(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	cfg := DefaultPatrolConfig()
	cfg.AnalyzeGuests = true

	state := models.StateSnapshot{
		VMs: []models.VM{
			{ID: "qemu/100", VMID: 100, Name: "vm-1", Node: "pve1", Status: "running", CPU: 0.10, Memory: models.Memory{Usage: 50}, Disk: models.Disk{Usage: 30}},
		},
	}

	// nil intel should produce "-" for reachability
	out := ps.seedResourceInventoryState(patrolRuntimeStateForTest(ps, state), nil, cfg, time.Now(), false, nil)
	if !strings.Contains(out, "| - |") {
		t.Errorf("expected '-' for unknown service/reachability, got:\n%s", out)
	}
}

func TestSeedResourceInventory_QuietMode_AllReachable(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	cfg := DefaultPatrolConfig()
	cfg.AnalyzeGuests = true

	trueVal := true
	intel := map[string]*GuestIntelligence{
		"qemu/100": {Reachable: &trueVal},
		"qemu/101": {Reachable: &trueVal},
	}

	state := models.StateSnapshot{
		VMs: []models.VM{
			{ID: "qemu/100", VMID: 100, Name: "vm-1", Node: "pve1", Status: "running"},
			{ID: "qemu/101", VMID: 101, Name: "vm-2", Node: "pve1", Status: "stopped"},
		},
	}

	out := ps.seedResourceInventoryState(patrolRuntimeStateForTest(ps, state), nil, cfg, time.Now(), true, intel)
	if !strings.Contains(out, "All reachable.") {
		t.Errorf("expected 'All reachable.' in quiet summary, got:\n%s", out)
	}
}

func TestSeedResourceInventory_QuietMode_Unreachable(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	cfg := DefaultPatrolConfig()
	cfg.AnalyzeGuests = true

	falseVal := false
	trueVal := true
	intel := map[string]*GuestIntelligence{
		"qemu/100": {Reachable: &trueVal},
		"qemu/101": {Reachable: &falseVal},
	}

	state := models.StateSnapshot{
		VMs: []models.VM{
			{ID: "qemu/100", VMID: 100, Name: "vm-ok", Node: "pve1", Status: "running"},
			{ID: "qemu/101", VMID: 101, Name: "vm-bad", Node: "pve1", Status: "running"},
		},
	}

	out := ps.seedResourceInventoryState(patrolRuntimeStateForTest(ps, state), nil, cfg, time.Now(), true, intel)
	if !strings.Contains(out, "1 UNREACHABLE: vm-bad") {
		t.Errorf("expected unreachable guest name in quiet summary, got:\n%s", out)
	}
}

func TestSeedResourceInventory_QuietMode_NoReachabilityData(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	cfg := DefaultPatrolConfig()
	cfg.AnalyzeGuests = true

	state := models.StateSnapshot{
		VMs: []models.VM{
			{ID: "qemu/100", VMID: 100, Name: "vm-1", Node: "pve1", Status: "running"},
		},
	}

	out := ps.seedResourceInventoryState(patrolRuntimeStateForTest(ps, state), nil, cfg, time.Now(), true, nil)
	if strings.Contains(out, "reachable") {
		t.Errorf("should not mention reachability when no data available, got:\n%s", out)
	}
	if !strings.Contains(out, "no issues detected") {
		t.Errorf("expected standard quiet summary, got:\n%s", out)
	}
}

func TestSeedResourceInventory_HealthIssuesFallbackType(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	cfg := DefaultPatrolConfig()
	cfg.AnalyzeGuests = true

	falseVal := false
	intel := map[string]*GuestIntelligence{
		"qemu/100": {Name: "unknown-vm", GuestType: "vm", Reachable: &falseVal},
	}

	state := models.StateSnapshot{
		VMs: []models.VM{
			{ID: "qemu/100", VMID: 100, Name: "unknown-vm", Node: "pve1", Status: "running", CPU: 0.10, Memory: models.Memory{Usage: 50}, Disk: models.Disk{Usage: 30}},
		},
	}

	out := ps.seedResourceInventoryState(patrolRuntimeStateForTest(ps, state), nil, cfg, time.Now(), false, intel)
	// When no discovery, should use "VM" not "-" in health issues
	if !strings.Contains(out, "unknown-vm (VM on pve1): Running but UNREACHABLE") {
		t.Errorf("expected VM type fallback in health issue, got:\n%s", out)
	}
}

// sameNamedPatrolFixture is two installations that each have a pmx1 hosting guest 100.
func sameNamedPatrolFixture() *ur.ResourceRegistry {
	registry := ur.NewRegistry(nil)
	records := []ur.Resource{}
	for _, site := range []struct{ instance, ip string }{{"home", "10.10.10.5"}, {"hetzner", "10.20.20.5"}} {
		nodeID := "node-" + site.instance
		records = append(records,
			ur.Resource{
				ID: nodeID, Type: ur.ResourceTypeAgent, Name: "pmx1",
				Sources: []ur.DataSource{ur.SourceProxmox, ur.SourceAgent},
				Proxmox: &ur.ProxmoxData{Instance: site.instance, NodeName: "pmx1", SourceID: site.instance + ":pmx1"},
				Agent:   &ur.AgentData{AgentID: "agent-" + site.instance, Hostname: "pmx1"},
			},
			ur.Resource{
				ID: ur.ProxmoxGuestCanonicalID(ur.ResourceTypeVM, site.instance, 100), Type: ur.ResourceTypeVM, Name: "docker1-" + site.instance,
				Status: ur.StatusOnline, Sources: []ur.DataSource{ur.SourceProxmox}, ParentID: &nodeID,
				Proxmox:  &ur.ProxmoxData{Instance: site.instance, NodeName: "pmx1", VMID: 100, SourceID: site.instance + ":pmx1:100"},
				Identity: ur.ResourceIdentity{IPAddresses: []string{site.ip}},
			},
		)
	}
	registry.IngestResources(records)
	return registry
}

func patrolGuestByName(t *testing.T, intel map[string]*GuestIntelligence, name string) *GuestIntelligence {
	t.Helper()
	for _, guest := range intel {
		if guest.Name == name {
			return guest
		}
	}
	t.Fatalf("no guest named %s in %d", name, len(intel))
	return nil
}

// A guest's address means nothing from another machine's network, so a probe from a
// same-named machine would report a healthy guest unreachable (#2681).
func TestGatherGuestIntelligence_SameNamedNodesProbeThroughTheirOwnAgents(t *testing.T) {
	t.Parallel()
	both := []agentexec.ConnectedAgent{{AgentID: "agent-home", Hostname: "pmx1"}, {AgentID: "agent-hetzner", Hostname: "pmx1"}}

	t.Run("both up", func(t *testing.T) {
		ps := NewPatrolService(nil, nil)
		ps.SetGuestProber(&mockGuestProber{sessions: both, results: map[string]map[string]PingResult{
			"agent-home":    {"10.10.10.5": {Reachable: true}},
			"agent-hetzner": {"10.20.20.5": {Reachable: true}},
		}})
		ps.SetReadState(sameNamedPatrolFixture())
		intel := ps.gatherGuestIntelligence(context.Background())
		for _, name := range []string{"docker1-home", "docker1-hetzner"} {
			if guest := patrolGuestByName(t, intel, name); guest.Reachable == nil || !*guest.Reachable {
				t.Fatalf("%s reachable = %v, want its own agent's answer", name, guest.Reachable)
			}
		}
	})

	t.Run("a namesake never probes for an offline machine", func(t *testing.T) {
		ps := NewPatrolService(nil, nil)
		ps.SetGuestProber(&mockGuestProber{sessions: both[:1], results: map[string]map[string]PingResult{
			"agent-home": {"10.10.10.5": {Reachable: true}, "10.20.20.5": {Reachable: false}},
		}})
		ps.SetReadState(sameNamedPatrolFixture())
		intel := ps.gatherGuestIntelligence(context.Background())
		if guest := patrolGuestByName(t, intel, "docker1-home"); guest.Reachable == nil || !*guest.Reachable {
			t.Fatalf("home's guest lost its agent's answer: %v", guest.Reachable)
		}
		if guest := patrolGuestByName(t, intel, "docker1-hetzner"); guest.Reachable != nil {
			t.Fatalf("hetzner's guest took home's answer: %v", *guest.Reachable)
		}
	})
}

func TestVerifyGuestReachabilityState_SameNamedNodeUsesItsOwnAgent(t *testing.T) {
	t.Parallel()
	both := []agentexec.ConnectedAgent{{AgentID: "agent-home", Hostname: "pmx1"}, {AgentID: "agent-hetzner", Hostname: "pmx1"}}
	guestID := ur.ProxmoxGuestCanonicalID(ur.ResourceTypeVM, "hetzner", 100)
	state := newPatrolRuntimeState(models.StateSnapshot{})
	state.readState = sameNamedPatrolFixture()

	ps := NewPatrolService(nil, nil)
	ps.SetGuestProber(&mockGuestProber{sessions: both, results: map[string]map[string]PingResult{
		"agent-home":    {"10.20.20.5": {Reachable: false}},
		"agent-hetzner": {"10.20.20.5": {Reachable: true}},
	}})
	reachable, err := ps.verifyGuestReachabilityState(context.Background(), state, guestID)
	if err != nil || !reachable {
		t.Fatalf("verification = %v, %v, want its own agent's reachable", reachable, err)
	}

	ps.SetGuestProber(&mockGuestProber{sessions: both[:1], results: map[string]map[string]PingResult{
		"agent-home": {"10.20.20.5": {Reachable: false}},
	}})
	if _, err := ps.verifyGuestReachabilityState(context.Background(), state, guestID); !errors.Is(err, aicontracts.ErrVerificationUnknown) {
		t.Fatalf("offline machine's guest verified through its namesake: %v", err)
	}
}
