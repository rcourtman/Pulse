package unifiedresources

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// Independent original implementation. Lowercasing is intentionally not
// EqualFold: those operations differ for some Unicode identities.
func uniqueTrimmedMapReference(values ...string) []string {
	seen := make(map[string]struct{}, len(values))
	aliases := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		aliases = append(aliases, trimmed)
	}
	return aliases
}
func TestCanonicalAliasesBoundedScanMatchesOriginalMap(t *testing.T) {
	cases := [][]string{nil, {}, {"", "  ", "\t"}, {" Host ", "host", "HOST", "other"}, {"K", "K", "k", "İ", "i", "Σ", "σ", "ς", "ſ", "S", "s"}}
	for _, count := range []int{7, 8, 9, 16, 24, 25, 128, 1024} {
		var values []string
		for i := 0; i < count; i++ {
			value := fmt.Sprintf("Alias-%d", i)
			values = append(values, " ", value, strings.ToLower(value), " "+value+" ")
		}
		// Repeated fields separated by empty slots, before and after
		// switching from the stack buffer to the map.
		values = append(values, " Node-ß ", "", "NODE-ß", "node-SS", "K", "k", "K", "ſ", "S")
		cases = append(cases, values)
	}
	rng := rand.New(rand.NewSource(2199))
	alphabet := []string{"", " ", "Host", "host", "HOST", "agent:lab", " vm:100 ", "K", "K", "İ", "i", "Σ", "σ", "ς", "ſ", "S"}
	for i := 0; i < 200; i++ {
		values := make([]string, rng.Intn(80))
		for j := range values {
			values[j] = alphabet[rng.Intn(len(alphabet))]
		}
		cases = append(cases, values)
	}
	for i, values := range cases {
		got, want := uniqueTrimmed(values...), uniqueTrimmedMapReference(values...)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("case %d: got %q, want %q", i, got, want)
		}
		if len(values) > 0 && len(got) > 0 {
			original := values[0]
			got[0] = "caller-edit"
			if values[0] != original {
				t.Fatal("aliases share caller storage")
			}
		}
	}
}
func TestCanonicalAliasesSmallVocabularyAvoidsPlaceholderMap(t *testing.T) {
	values := []string{"lab", "", "", "LAB", "agent:lab", "", "", "agent:lab", "lab.example", "", "", "", "", "lab.example", "", ""}
	optimized := testing.AllocsPerRun(100, func() { _ = uniqueTrimmed(values...) })
	original := testing.AllocsPerRun(100, func() { _ = uniqueTrimmedMapReference(values...) })
	if optimized >= original {
		t.Fatalf("common alias list allocations %.0f, original %.0f", optimized, original)
	}
	t.Logf("same alias vocabulary: allocations %.0f -> %.0f", original, optimized)
}
func BenchmarkCanonicalAliasesVocabulary(b *testing.B) {
	for _, size := range []int{4, 8, 9, 128} {
		values := make([]string, 0, size*3)
		for i := 0; i < size; i++ {
			values = append(values, fmt.Sprintf("alias-%d", i), "", fmt.Sprintf("ALIAS-%d", i))
		}
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = uniqueTrimmed(values...)
			}
		})
	}
}

func mergedProxmoxNodeAgentForAliases(hostnames int) Resource {
	resource := Resource{
		ID:   "node-1",
		Type: ResourceTypeAgent,
		Name: "pve1",
		Identity: ResourceIdentity{
			MachineID: "machine-1",
			Hostnames: []string{"pve1", "pve1.lab.example", "PVE1"},
		},
		Agent: &AgentData{AgentID: "agent-1"},
		Proxmox: &ProxmoxData{
			SourceID:     "lab-pve1",
			Instance:     "lab",
			NodeName:     "pve1",
			NodeIdentity: "lab/pve1",
			NodeAliases:  []string{"pve1.mgmt.example", "10.0.0.11"},
		},
	}
	for i := 0; i < hostnames; i++ {
		resource.Identity.Hostnames = append(resource.Identity.Hostnames, fmt.Sprintf("extra-%d.lab.example", i))
	}
	return resource
}

func TestCanonicalAliasesKeepEveryIdentityOfMergedNode(t *testing.T) {
	for _, extra := range []int{0, 40} {
		resource := mergedProxmoxNodeAgentForAliases(extra)
		RefreshCanonicalIdentity(&resource)
		if resource.Canonical == nil {
			t.Fatal("merged node has no canonical identity")
		}
		aliases := resource.Canonical.Aliases
		want := []string{"node:lab-pve1", "agent-1", "agent:agent-1", "machine-1", "node-1", "pve1",
			"pve1.lab.example", "lab/pve1", "pve1.mgmt.example", "10.0.0.11"}
		for i := 0; i < extra; i++ {
			want = append(want, fmt.Sprintf("extra-%d.lab.example", i))
		}
		seen := make(map[string]bool, len(aliases))
		for _, alias := range aliases {
			key := strings.ToLower(alias)
			if seen[key] {
				t.Fatalf("%d extra hostnames: duplicate alias %q in %q", extra, alias, aliases)
			}
			seen[key] = true
		}
		for _, alias := range want {
			if !seen[strings.ToLower(alias)] {
				t.Fatalf("%d extra hostnames: alias %q missing from %q", extra, alias, aliases)
			}
		}
	}
}

func TestCanonicalAliasesAllocateOnlyTheResult(t *testing.T) {
	// A Proxmox node with a handful of lowercase aliases: uniqueTrimmed
	// dedupes them on the stack, so the returned slice is the only
	// allocation left. Gathering the candidates used to allocate and regrow
	// a temporary slice for every resource on every ingest (#2199).
	resource := Resource{
		ID:       "node-1",
		Type:     ResourceTypeAgent,
		Name:     "pve1",
		Identity: ResourceIdentity{MachineID: "machine-1", Hostnames: []string{"pve1", "pve1.lab.example"}},
		Proxmox:  &ProxmoxData{SourceID: "lab-pve1", NodeName: "pve1", NodeIdentity: "lab/pve1"},
	}
	primaryID, platformID, hostname := canonicalPrimaryID(&resource), canonicalPlatformID(&resource), canonicalHostname(&resource)
	aliases := canonicalAliases(&resource, primaryID, platformID, hostname)
	if want := []string{"node:lab-pve1", "pve1", "machine-1", "node-1", "pve1.lab.example", "lab/pve1"}; len(aliases) != len(want) {
		t.Fatalf("aliases %q, want the %d identities %q", aliases, len(want), want)
	}
	allocs := testing.AllocsPerRun(100, func() {
		_ = canonicalAliases(&resource, primaryID, platformID, hostname)
	})
	if allocs > 1 {
		t.Fatalf("canonical aliases for a Proxmox node allocated %.0f times, want at most 1", allocs)
	}
}
