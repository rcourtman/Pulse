package monitoring

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConnectionPollEvidenceMatchesSchedulerStatus(t *testing.T) {
	t.Parallel()
	m := &Monitor{pollStatusMap: make(map[string]*pollStatus), circuitBreakers: make(map[string]*circuitBreaker)}
	pve := schedulerKey(InstanceTypePVE, "shared")
	pbs := schedulerKey(InstanceTypePBS, "shared")
	pmg := schedulerKey(InstanceTypePMG, "shared")
	never := schedulerKey(InstanceTypePBS, "new")
	m.recordTaskResult(InstanceTypePVE, "shared", nil)
	m.recordTaskOutcome(InstanceTypePBS, "shared", nil, errors.New("downstream read failed"))
	for range 5 {
		m.recordTaskResult(InstanceTypePMG, "shared", errors.New("connection refused"))
	}
	m.recordTaskResult(InstanceTypeAvailability, "shared", nil)

	compare := func() map[string]InstanceHealth {
		t.Helper()
		want := make(map[string]InstanceHealth)
		for _, row := range m.SchedulerHealth().Instances {
			want[row.Key] = row
		}
		got := m.ConnectionPollEvidence([]string{pve, pbs, pmg, never})
		require.Len(t, got, 3)
		require.NotContains(t, got, never)
		for _, key := range []string{pve, pbs, pmg} {
			require.Contains(t, got, key)
			require.Equal(t, want[key].PollStatus, got[key].PollStatus, key)
			require.Equal(t, want[key].Breaker.State, got[key].Breaker.State, key)
		}
		return got
	}

	before := compare()
	require.NotNil(t, before[pve].PollStatus.LastSuccess)
	require.Nil(t, before[pve].PollStatus.LastError)
	require.Equal(t, PollErrorCategoryPartial, before[pbs].PollStatus.LastError.Category)
	require.Equal(t, "open", before[pmg].Breaker.State)

	m.recordTaskResult(InstanceTypePMG, "shared", nil)
	after := compare()
	require.Nil(t, after[pmg].PollStatus.LastError)
	require.Equal(t, "closed", after[pmg].Breaker.State)
	require.NotNil(t, before[pmg].PollStatus.LastError, "later writes must not mutate the returned evidence")
}
