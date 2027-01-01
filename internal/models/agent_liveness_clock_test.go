package models

import (
	"testing"
	"time"
)

func TestBoundAgentReportTimes(t *testing.T) {
	now := time.Now()
	ahead, recent := now.Add(6*time.Hour), now.Add(-20*time.Second)
	state := NewState()
	state.Hosts = []Host{{ID: "ahead", LastSeen: ahead}, {ID: "recent", LastSeen: recent}, {ID: "never"}}
	state.DockerHosts = []DockerHost{{ID: "ahead", LastSeen: ahead}, {ID: "recent", LastSeen: recent}}
	state.KubernetesClusters = []KubernetesCluster{{ID: "ahead", LastSeen: ahead}, {ID: "recent", LastSeen: recent}}

	state.BoundAgentReportTimes(now)

	for name, at := range map[string][2]time.Time{
		"host": {state.Hosts[0].LastSeen, state.Hosts[1].LastSeen}, "Docker host": {state.DockerHosts[0].LastSeen, state.DockerHosts[1].LastSeen},
		"cluster": {state.KubernetesClusters[0].LastSeen, state.KubernetesClusters[1].LastSeen},
	} {
		if !at[0].Equal(now) || !at[1].Equal(recent) {
			t.Errorf("%s: %v and %v, want %v and %v", name, at[0], at[1], now, recent)
		}
	}
	if !state.Hosts[2].LastSeen.IsZero() {
		t.Error("a host that never reported got a report time")
	}
}
