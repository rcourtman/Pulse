package monitoring

import (
	"testing"
	"time"

	agentshost "github.com/rcourtman/pulse-go-rewrite/pkg/agents/host"
	"github.com/rs/zerolog"
)

func TestCephReporterWarningDoesNotDelayIndependentReport(t *testing.T) {
	const primaryFSID = "11111111-2222-3333-4444-555555555555"
	const peerFSID = "99999999-2222-3333-4444-555555555555"
	m := newTestMonitor(t)
	apply := func(host, fsid, health string) error {
		_, err := m.ApplyHostReport(agentshost.Report{
			Agent:     agentshost.AgentInfo{ID: host, Version: "6.0.0", Type: "unified", IntervalSeconds: 30},
			Host:      agentshost.HostInfo{ID: host, Hostname: host, Platform: "linux"},
			Ceph:      &agentshost.CephCluster{FSID: fsid, Health: agentshost.CephHealth{Status: health}},
			Timestamp: time.Now().UTC(),
		}, nil)
		return err
	}
	if err := apply("primary", primaryFSID, "HEALTH_ERR"); err != nil {
		t.Fatal(err)
	}

	sink := blockedCacheExpiryLog{
		message: "Ignored Ceph cluster from host agent: another agent is reporting this cluster",
		entered: make(chan struct{}),
		resume:  make(chan struct{}),
	}
	setPackageTestLogOutput(t, sink, zerolog.WarnLevel)
	duplicateDone := make(chan error, 1)
	peerDone := make(chan error, 1)
	peerPending := false
	go func() { duplicateDone <- apply("duplicate", primaryFSID, "HEALTH_OK") }()
	defer func() {
		close(sink.resume)
		if err := <-duplicateDone; err != nil {
			t.Errorf("duplicate host report: %v", err)
		}
		if peerPending {
			<-peerDone
		}
	}()
	select {
	case <-sink.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("duplicate reporter warning did not reach the writer")
	}

	peerPending = true
	go func() { peerDone <- apply("peer", peerFSID, "HEALTH_WARN") }()
	select {
	case err := <-peerDone:
		peerPending = false
		if err != nil {
			t.Fatalf("independent host report: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("independent Ceph report could not finish while the warning was blocked")
	}

	clusters := make(map[string]string)
	for _, cluster := range m.state.GetSnapshot().CephClusters {
		clusters[cluster.FSID] = cluster.Health
	}
	if len(clusters) != 2 || clusters[primaryFSID] != "ERR" || clusters[peerFSID] != "WARN" {
		t.Fatalf("cluster health while duplicate warning was blocked: %v", clusters)
	}
}
