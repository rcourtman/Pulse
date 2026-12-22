package monitoring

import (
	"context"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestTrueNASPollerRecordsCarryConnectionPollCadenceAndLiveUpdates(t *testing.T) {
	t.Parallel()
	collectedAt := time.Now().UTC().Add(-150 * time.Second)

	makeSnapshot := func(hostname string) truenas.FixtureSnapshot {
		return truenas.FixtureSnapshot{
			CollectedAt: collectedAt,
			System: truenas.SystemInfo{
				Hostname:      hostname,
				Version:       "TrueNAS-SCALE-25.04",
				UptimeSeconds: 3600,
				CollectedAt:   collectedAt,
			},
			Pools: []truenas.Pool{{
				ID:         "pool-1",
				Name:       "tank",
				Status:     "ONLINE",
				TotalBytes: 1 << 40,
				UsedBytes:  1 << 38,
				FreeBytes:  3 << 38,
			}},
		}
	}

	slowProvider := truenas.NewLiveProviderForConnection(&truenas.FixtureFetcher{Snapshot: makeSnapshot("nas-slow")}, "tn-slow")
	fastProvider := truenas.NewLiveProviderForConnection(&truenas.FixtureFetcher{Snapshot: makeSnapshot("nas-fast")}, "tn-fast")
	if err := slowProvider.Refresh(context.Background()); err != nil {
		t.Fatalf("slowProvider.Refresh: %v", err)
	}
	if err := fastProvider.Refresh(context.Background()); err != nil {
		t.Fatalf("fastProvider.Refresh: %v", err)
	}

	mtp, persistence := newTestTenantPersistence(t)
	slowCfg := config.TrueNASInstance{
		ID:               "tn-slow",
		Name:             "NAS Slow",
		Host:             "10.0.0.10",
		Port:             443,
		Username:         "admin",
		APIKey:           "1-secret",
		UseHTTPS:         true,
		Enabled:          true,
		PollIntervalSecs: 180,
		MonitorDatasets:  true,
		MonitorPools:     true,
	}
	fastCfg := slowCfg
	fastCfg.ID = "tn-fast"
	fastCfg.Name = "NAS Fast"
	fastCfg.Host = "10.0.0.11"
	fastCfg.PollIntervalSecs = 30

	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{slowCfg, fastCfg}); err != nil {
		t.Fatalf("SaveTrueNASConfig: %v", err)
	}

	poller := NewTrueNASPoller(mtp, 0, nil)
	poller.mu.Lock()
	poller.providersByOrg["default"] = map[string]*truenas.Provider{
		"tn-slow": slowProvider,
		"tn-fast": fastProvider,
	}
	poller.configsByOrg["default"] = map[string]config.TrueNASInstance{
		"tn-slow": slowCfg,
		"tn-fast": fastCfg,
	}
	poller.cachedRecordsByOrg["default"] = make(map[string][]unifiedresources.IngestRecord)
	poller.mu.Unlock()

	poller.rebuildCachedRecordsForOrg("default")
	recordsBefore := poller.GetCurrentRecordsForOrg("default")
	if len(recordsBefore) == 0 {
		t.Fatal("expected cached TrueNAS records")
	}

	rr := unifiedresources.NewRegistry(nil)
	rr.IngestRecords(unifiedresources.SourceTrueNAS, recordsBefore)
	// At +150s, tn-slow (180s -> 360s threshold) stays fresh while tn-fast (30s -> 120s floor) is stale.
	rr.MarkStale(collectedAt.Add(150*time.Second), nil)

	slowChecked, fastChecked := 0, 0
	for _, r := range rr.List() {
		st := r.SourceStatus[unifiedresources.SourceTrueNAS]
		switch {
		case r.Name == "nas-slow" || (r.TrueNAS != nil && r.TrueNAS.Hostname == "nas-slow") || st.ExpectedUpdateIntervalSeconds == 180:
			slowChecked++
			if st.ExpectedUpdateIntervalSeconds != 180 || st.Status != "online" {
				t.Fatalf("slow TrueNAS resource %s (%s) status = %+v, want expected=180 online", r.Type, r.Name, st)
			}
		default:
			fastChecked++
			if st.ExpectedUpdateIntervalSeconds != 30 || st.Status != "stale" {
				t.Fatalf("fast TrueNAS resource %s (%s) status = %+v, want expected=30 stale", r.Type, r.Name, st)
			}
		}
	}
	if slowChecked < 2 || fastChecked < 2 {
		t.Fatalf("expected system and pool records for both connections, got slow=%d fast=%d", slowChecked, fastChecked)
	}

	// Past 2*180s = 360s, tn-slow resources become stale.
	rr.MarkStale(collectedAt.Add(361*time.Second), nil)
	for _, r := range rr.List() {
		if st := r.SourceStatus[unifiedresources.SourceTrueNAS]; st.ExpectedUpdateIntervalSeconds == 180 && st.Status != "stale" {
			t.Fatalf("slow TrueNAS resource %s (%s) did not go stale past 360s: %+v", r.Type, r.Name, st)
		}
	}

	// Live syncConnections update changing only PollIntervalSecs from 180 -> 45
	// updates cached records immediately without mutating previously read slices.
	updatedSlow := slowCfg
	updatedSlow.PollIntervalSecs = 45
	if err := persistence.SaveTrueNASConfig([]config.TrueNASInstance{updatedSlow, fastCfg}); err != nil {
		t.Fatalf("SaveTrueNASConfig update: %v", err)
	}
	poller.syncConnections()

	// Previously returned slice still carries 180 (no in-place map mutation).
	for _, rec := range recordsBefore {
		if rec.Resource.Name == "nas-slow" {
			if got := rec.Resource.SourceStatus[unifiedresources.SourceTrueNAS].ExpectedUpdateIntervalSeconds; got != 180 {
				t.Fatalf("previously read record was mutated in place: expected=%d, want 180", got)
			}
		}
	}

	recordsAfter := poller.GetCurrentRecordsForOrg("default")
	rrAfter := unifiedresources.NewRegistry(nil)
	rrAfter.IngestRecords(unifiedresources.SourceTrueNAS, recordsAfter)
	rrAfter.MarkStale(collectedAt.Add(150*time.Second), nil)
	for _, r := range rrAfter.List() {
		if r.Name == "nas-slow" {
			st := r.SourceStatus[unifiedresources.SourceTrueNAS]
			if st.ExpectedUpdateIntervalSeconds != 45 || st.Status != "stale" {
				t.Fatalf("shortened TrueNAS cadence did not expire 150s observation: %+v", st)
			}
		}
	}
}

func TestAvailabilityResourceCadenceMatchesLocalRemoteProbeAndPushWindows(t *testing.T) {
	t.Parallel()
	lastSeen := time.Now().UTC().Add(-200 * time.Second)

	cases := []struct {
		name         string
		target       config.AvailabilityTarget
		status       AvailabilityProbeStatus
		wantExpected int64
		freshAt      time.Duration
		staleAt      time.Duration
	}{
		{
			name: "local-slow-300s",
			target: config.AvailabilityTarget{
				ID:               "avail-local-slow",
				Name:             "Slow HTTP",
				Address:          "https://slow.example.test",
				Protocol:         config.AvailabilityProbeHTTP,
				Enabled:          true,
				PollIntervalSecs: 300,
			},
			status: AvailabilityProbeStatus{
				TargetID:    "avail-local-slow",
				Available:   true,
				Outcome:     string(AvailabilityProbeReachable),
				LastChecked: lastSeen,
				LastSuccess: lastSeen,
			},
			wantExpected: 300,
			freshAt:      599 * time.Second,
			staleAt:      601 * time.Second,
		},
		{
			name: "local-fast-floor-30s",
			target: config.AvailabilityTarget{
				ID:               "avail-local-fast",
				Name:             "Fast HTTP",
				Address:          "https://fast.example.test",
				Protocol:         config.AvailabilityProbeHTTP,
				Enabled:          true,
				PollIntervalSecs: 30,
			},
			status: AvailabilityProbeStatus{
				TargetID:    "avail-local-fast",
				Available:   true,
				Outcome:     string(AvailabilityProbeReachable),
				LastChecked: lastSeen,
				LastSuccess: lastSeen,
			},
			wantExpected: 30,
			freshAt:      120 * time.Second,
			staleAt:      121 * time.Second,
		},
		{
			name: "remote-probe-default-60s-5m-floor",
			target: config.AvailabilityTarget{
				ID:               "avail-remote-60",
				Name:             "Remote Probe",
				Address:          "https://remote.example.test",
				Protocol:         config.AvailabilityProbeHTTP,
				Enabled:          true,
				PollIntervalSecs: 60,
				ProbeAgentID:     "probe-agent-1",
			},
			status: AvailabilityProbeStatus{
				TargetID:              "avail-remote-60",
				ProbeAgentID:          "probe-agent-1",
				Available:             true,
				Outcome:               string(AvailabilityProbeReachable),
				LastChecked:           lastSeen,
				LastSuccess:           lastSeen,
				ProbeReportReceivedAt: lastSeen,
			},
			wantExpected: 150,
			freshAt:      299 * time.Second,
			staleAt:      301 * time.Second,
		},
		{
			name: "remote-probe-slow-120s-6m-window",
			target: config.AvailabilityTarget{
				ID:               "avail-remote-120",
				Name:             "Remote Probe Slow",
				Address:          "https://remote-slow.example.test",
				Protocol:         config.AvailabilityProbeHTTP,
				Enabled:          true,
				PollIntervalSecs: 120,
				ProbeAgentID:     "probe-agent-1",
			},
			status: AvailabilityProbeStatus{
				TargetID:              "avail-remote-120",
				ProbeAgentID:          "probe-agent-1",
				Available:             true,
				Outcome:               string(AvailabilityProbeReachable),
				LastChecked:           lastSeen,
				LastSuccess:           lastSeen,
				ProbeReportReceivedAt: lastSeen,
			},
			wantExpected: 180,
			freshAt:      359 * time.Second,
			staleAt:      361 * time.Second,
		},
		{
			name: "push-hourly-with-grace",
			target: config.AvailabilityTarget{
				ID:       "avail-push-hourly",
				Name:     "Hourly Backup Heartbeat",
				Protocol: config.AvailabilityProbePush,
				Enabled:  true,
				Push: &config.AvailabilityPushConfig{
					ScheduleType:    config.AvailabilityPushScheduleInterval,
					IntervalSeconds: 3600,
					GraceSeconds:    300,
				},
			},
			status: AvailabilityProbeStatus{
				TargetID:    "avail-push-hourly",
				Available:   true,
				Outcome:     string(AvailabilityProbeReachable),
				LastChecked: lastSeen,
				LastSuccess: lastSeen,
			},
			wantExpected: 1950,
			freshAt:      3899 * time.Second,
			staleAt:      3901 * time.Second,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resource, identity := availabilityResourceFromTarget(tc.target, tc.status, "default", lastSeen)
			if got := resource.SourceStatus[unifiedresources.SourceAvailability].ExpectedUpdateIntervalSeconds; got != tc.wantExpected {
				t.Fatalf("expectedUpdateIntervalSeconds = %d, want %d", got, tc.wantExpected)
			}

			rr := unifiedresources.NewRegistry(nil)
			rr.IngestRecords(unifiedresources.SourceAvailability, []unifiedresources.IngestRecord{{
				SourceID: tc.target.ID,
				Resource: resource,
				Identity: identity,
			}})

			rr.MarkStale(lastSeen.Add(tc.freshAt), nil)
			list := rr.List()
			if len(list) != 1 {
				t.Fatalf("expected 1 resource, got %d", len(list))
			}
			if list[0].SourceStatus[unifiedresources.SourceAvailability].Status != "online" || list[0].Status != unifiedresources.StatusOnline {
				t.Fatalf("check falsely degraded at +%s: status=%s sourceStatus=%+v", tc.freshAt, list[0].Status, list[0].SourceStatus[unifiedresources.SourceAvailability])
			}

			rr.MarkStale(lastSeen.Add(tc.staleAt), nil)
			list = rr.List()
			if list[0].SourceStatus[unifiedresources.SourceAvailability].Status != "stale" {
				t.Fatalf("check failed to mark stale at +%s: %+v", tc.staleAt, list[0].SourceStatus[unifiedresources.SourceAvailability])
			}
		})
	}

	// Correlated slow check projects its cadence onto the linked host.
	rr := unifiedresources.NewRegistry(nil)
	rr.IngestSnapshot(models.StateSnapshot{
		Hosts: []models.Host{{
			ID:              "host-linked",
			Hostname:        "svc-host",
			Status:          "online",
			LastSeen:        lastSeen.Add(200 * time.Second),
			IntervalSeconds: 30,
		}},
	})
	var hostID string
	for _, r := range rr.List() {
		if r.Name == "svc-host" {
			hostID = r.ID
		}
	}
	linkedTarget := config.AvailabilityTarget{
		ID:               "avail-linked-slow",
		Name:             "Linked Slow Check",
		Address:          "https://svc.example.test",
		Protocol:         config.AvailabilityProbeHTTP,
		Enabled:          true,
		PollIntervalSecs: 300,
		LinkedResourceID: hostID,
	}
	linkedStatus := AvailabilityProbeStatus{
		TargetID:    linkedTarget.ID,
		Available:   true,
		Outcome:     string(AvailabilityProbeReachable),
		LastChecked: lastSeen,
		LastSuccess: lastSeen,
	}
	res, id := availabilityResourceFromTarget(linkedTarget, linkedStatus, "default", lastSeen)
	rr.IngestRecords(unifiedresources.SourceAvailability, []unifiedresources.IngestRecord{{
		SourceID: linkedTarget.ID,
		Resource: res,
		Identity: id,
	}})
	rr.MarkStale(lastSeen.Add(200*time.Second), nil)
	host, ok := rr.Get(hostID)
	if !ok {
		t.Fatal("linked host missing")
	}
	if st := host.SourceStatus[unifiedresources.SourceAvailability]; st.ExpectedUpdateIntervalSeconds != 300 || st.Status != "online" {
		t.Fatalf("linked host projected availability status = %+v, want expected=300 online", st)
	}
}
