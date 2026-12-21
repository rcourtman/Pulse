package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/require"
)

func TestPollProviderFallbackRoster(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"nil monitor", "empty registry", "partial registry", "complete registry"} {
		t.Run(scenario, func(t *testing.T) {
			var m *Monitor
			var override *testPollProvider
			if scenario != "nil monitor" {
				m = &Monitor{pollProviders: make(map[InstanceType]PollProvider)}
			}
			if scenario == "partial registry" || scenario == "complete registry" {
				override = &testPollProvider{providerType: InstanceTypePBS, interval: 37 * time.Second}
				m.pollProviders[InstanceTypePBS] = override
				m.pollProviders["fixture"] = &testPollProvider{providerType: "fixture", interval: 19 * time.Second}
				m.pollProviders["nil"] = nil
				if scenario == "complete registry" {
					m.pollProviders[InstanceTypePVE] = newPVEPollProvider()
					m.pollProviders[InstanceTypePMG] = newPMGPollProvider()
					m.pollProviders[InstanceTypeAvailability] = newAvailabilityPollProvider()
				}
			}
			providers := m.pollProviderSnapshotWithBuiltins()
			types := make([]InstanceType, 0, len(providers))
			for _, provider := range providers {
				require.NotNil(t, provider)
				types = append(types, provider.Type())
				if provider.Type() == InstanceTypePBS && override != nil {
					require.Same(t, override, provider, "registered provider must win over fallback")
					require.Equal(t, 37*time.Second, provider.BaseInterval(m))
				}
			}
			expected := []InstanceType{InstanceTypeAvailability, InstanceTypePBS, InstanceTypePMG, InstanceTypePVE}
			if override != nil {
				expected = []InstanceType{InstanceTypeAvailability, "fixture", InstanceTypePBS, InstanceTypePMG, InstanceTypePVE}
			}
			require.Equal(t, expected, types)
			// A consumer owns its returned slice; it must not damage later snapshots.
			providers[0] = nil
			require.NotNil(t, m.pollProviderSnapshotWithBuiltins()[0])
		})
	}
}

func TestPollProviderFallbackReadsCurrentMonitor(t *testing.T) {
	t.Parallel()
	first := &Monitor{config: &config.Config{PBSPollingInterval: 20 * time.Second}}
	second := &Monitor{config: &config.Config{PBSPollingInterval: 45 * time.Second}}
	pbs := func(m *Monitor) PollProvider {
		for _, provider := range m.pollProviderSnapshotWithBuiltins() {
			if provider.Type() == InstanceTypePBS {
				return provider
			}
		}
		t.Fatal("missing PBS fallback")
		return nil
	}
	provider := pbs(first)
	require.Equal(t, 20*time.Second, provider.BaseInterval(first))
	require.Equal(t, 45*time.Second, provider.BaseInterval(second))
	first.config.PBSPollingInterval = 30 * time.Second
	require.Equal(t, 30*time.Second, provider.BaseInterval(first))
	require.Equal(t, 45*time.Second, pbs(second).BaseInterval(second))
}

func BenchmarkPollProviderFallbackRoster(b *testing.B) {
	for _, registered := range []bool{false, true} {
		name := "fallbacks"
		m := &Monitor{}
		if registered {
			name = "registered"
			m.pollProviders = map[InstanceType]PollProvider{
				InstanceTypePVE: newPVEPollProvider(), InstanceTypePBS: newPBSPollProvider(),
				InstanceTypePMG: newPMGPollProvider(), InstanceTypeAvailability: newAvailabilityPollProvider(),
			}
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				providers := m.pollProviderSnapshotWithBuiltins()
				if len(providers) != 4 {
					b.Fatalf("unexpected provider count: %d", len(providers))
				}
			}
		})
	}
}
