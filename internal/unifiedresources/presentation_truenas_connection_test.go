package unifiedresources

import (
	"testing"
	"time"
)

func TestPresentationKeepsTrueNASConnectionHostsDistinct(t *testing.T) {
	t.Parallel()
	native := func(id, connection string) Resource {
		return Resource{ID: id, Type: ResourceTypeAgent, Name: "truenas", Sources: []DataSource{SourceTrueNAS},
			Identity:      ResourceIdentity{Hostnames: []string{"truenas"}},
			TrueNAS:       &TrueNASData{Hostname: "truenas"},
			Agent:         &AgentData{AgentID: connection, Hostname: "truenas", Platform: "truenas", MachineID: "shared-vendor-serial"},
			MetricsTarget: &MetricsTarget{ResourceType: "agent", ResourceID: connection},
			LastSeen:      time.Now(), Status: StatusOnline}
	}
	for _, reverse := range []bool{false, true} {
		a, b := native("native-a", "connection-a"), native("native-b", "connection-b")
		rows := []Resource{a, b}
		if reverse {
			rows = []Resource{b, a}
		}
		parentA, parentB := a.ID, b.ID
		rows = append(rows, Resource{ID: "pool-a", Type: ResourceTypeStorage, ParentID: &parentA}, Resource{ID: "pool-b", Type: ResourceTypeStorage, ParentID: &parentB})
		got := CoalescePresentationHostResources(rows)
		if len(got) != 4 {
			t.Fatalf("distinct native connections collapsed (reverse=%t): got %d rows, want 4", reverse, len(got))
		}
		for _, r := range got {
			if r.ID == "pool-a" && (r.ParentID == nil || *r.ParentID != parentA) || r.ID == "pool-b" && (r.ParentID == nil || *r.ParentID != parentB) {
				t.Fatalf("pool borrowed another connection: %+v", r)
			}
			if r.Type == ResourceTypeAgent && (r.MetricsTarget == nil || r.MetricsTarget.ResourceID != r.Agent.AgentID) {
				t.Fatalf("host borrowed history: %+v", r)
			}
		}
	}
	caseA, caseB := native("case-a", "connection-a"), native("case-b", "Connection-A")
	if got := CoalescePresentationHostResources([]Resource{caseA, caseB}); len(got) != 2 {
		t.Fatal("case-sensitive connection IDs were treated as one")
	}
	// The guard is specific to two native TrueNAS connection identities. Keep
	// an ordinary agent enrichment and duplicate views of one connection working.
	nativeRow := native("native-a", "connection-a")
	same := native("native-duplicate", "connection-a")
	if got := CoalescePresentationHostResources([]Resource{nativeRow, same}); len(got) != 1 {
		t.Fatal("one connection's views no longer coalesce")
	}
	agent := Resource{ID: "agent-a", Type: ResourceTypeAgent, Name: "truenas", Sources: []DataSource{SourceAgent}, Identity: ResourceIdentity{Hostnames: []string{"truenas"}}, Agent: &AgentData{AgentID: "real-agent", Hostname: "truenas", MachineID: "shared-vendor-serial"}, Status: StatusOnline, LastSeen: time.Now()}
	for _, rows := range [][]Resource{{nativeRow, agent}, {agent, nativeRow}} {
		if got := CoalescePresentationHostResources(rows); len(got) != 1 {
			t.Fatal("ordinary single-connection agent enrichment stopped coalescing")
		}
	}
}

func TestPresentationTrueNASNamesakes(t *testing.T) {
	t.Parallel()
	now := time.Now()
	native := Resource{
		ID: "system", Type: ResourceTypeAgent, Name: "nas", Sources: []DataSource{SourceTrueNAS},
		TrueNAS:  &TrueNASData{Hostname: "nas"},
		Agent:    &AgentData{AgentID: "appliance", Hostname: "nas", Platform: "truenas", CPUCount: 28},
		LastSeen: now,
	}
	host := Resource{
		ID: "pc", Type: ResourceTypeAgent, Name: "nas", Sources: []DataSource{SourceAgent},
		Agent: &AgentData{AgentID: "separate", Hostname: "nas", Platform: "windows", CPUCount: 4},
	}
	for _, ids := range [][2]string{{"serial", ""}, {"", "machine"}, {"", ""}} {
		native.Agent.MachineID, host.Agent.MachineID = ids[0], ids[1]
		for _, offset := range []time.Duration{-time.Second, 0, time.Second} {
			host.LastSeen = now.Add(offset)
			for _, rows := range [][]Resource{{native, host}, {host, native}} {
				got := CoalescePresentationHostResources(rows)
				if len(got) != 2 || got[0].ID != rows[0].ID || got[1].ID != rows[1].ID ||
					got[0].Agent.CPUCount != rows[0].Agent.CPUCount || got[1].Agent.CPUCount != rows[1].Agent.CPUCount {
					t.Fatalf("namesakes borrowed identity or CPU count: IDs=%v offset=%v rows=%v", ids, offset, resourceIDs(got))
				}
			}
		}
	}
	host.Agent.Platform = "linux"
	native.Identity.DMIUUID, host.Identity.DMIUUID = "hardware", "hardware"
	if got := CoalescePresentationHostResources([]Resource{host, native}); len(got) != 1 {
		t.Fatal("shared DMI UUID did not enrich the host")
	}
	native.Identity.DMIUUID, host.Identity.DMIUUID = "", ""

	// The serial matches one connection, then both. Do not assign the
	// agent (or redirect a pool) according to which match happens first.
	native.Agent.MachineID = "serial"
	host.Agent.MachineID = "serial"
	other := native
	other.ID = "other"
	other.Agent = &AgentData{AgentID: "second", Hostname: "nas", Platform: "truenas", MachineID: "different"}
	for _, rows := range [][]Resource{{native, other, host}, {other, host, native}, {host, native, other}, {host, other, native}, {native, host, other}, {other, native, host}} {
		other.Agent.MachineID = "different"
		if got := CoalescePresentationHostResources(rows); len(got) != 2 {
			t.Fatalf("unique hardware match not enriched: %v", resourceIDs(got))
		}
		other.Agent.MachineID = "serial"
		if got := CoalescePresentationHostResources(rows); len(got) != 3 {
			t.Fatalf("shared serial picked a connection: %v", resourceIDs(got))
		}
	}
	if got := CoalescePresentationHostResourcesWithExclusions([]Resource{native, host}, func(Resource, Resource) bool { return true }); len(got) != 2 {
		t.Fatal("explicit split was ignored")
	}
}

// Most virtual appliances report no hardware serial, so their own agent can
// only be recognised by name. It must not appear as a second host.
func TestPresentationKeepsSerialLessTrueNASWithItsAgent(t *testing.T) {
	t.Parallel()
	native := Resource{
		ID: "system", Type: ResourceTypeAgent, Name: "nas", Sources: []DataSource{SourceTrueNAS},
		TrueNAS: &TrueNASData{Hostname: "nas"},
		Agent:   &AgentData{AgentID: "appliance", Hostname: "nas", Platform: "truenas"},
	}
	host := func(platform, osName string) Resource {
		return Resource{
			ID: "agent", Type: ResourceTypeAgent, Name: "nas", Sources: []DataSource{SourceAgent},
			Identity: ResourceIdentity{MachineID: "machine"},
			Agent:    &AgentData{AgentID: "host", Hostname: "nas", Platform: platform, OSName: osName, MachineID: "machine"},
		}
	}
	for _, tt := range []struct {
		platform, osName string
		want             int
	}{
		{"linux", "TrueNAS SCALE", 1},
		{"linux", "debian", 1},
		{"freebsd", "freebsd", 1},
		{"", "", 1},
		{"windows", "Microsoft Windows 11 Pro", 2},
		{"darwin", "macOS", 2},
		{"linux", "ubuntu", 2},
		{"linux", "Unraid", 2},
		{"linux", "Proxmox VE", 2},
	} {
		agent := host(tt.platform, tt.osName)
		for _, rows := range [][]Resource{{native, agent}, {agent, native}} {
			if got := CoalescePresentationHostResources(rows); len(got) != tt.want {
				t.Errorf("%s/%s: got %d hosts %v, want %d", tt.platform, tt.osName, len(got), resourceIDs(got), tt.want)
			}
		}
	}

	// Two appliances could each own the agent, so neither may claim it.
	other := native
	other.ID = "other"
	other.Agent = &AgentData{AgentID: "second", Hostname: "nas", Platform: "truenas"}
	agent := host("linux", "TrueNAS SCALE")
	for _, rows := range [][]Resource{{native, other, agent}, {agent, native, other}, {native, agent, other}} {
		if got := CoalescePresentationHostResources(rows); len(got) != 3 {
			t.Errorf("ambiguous agent was joined to an appliance: %v", resourceIDs(got))
		}
	}
}
