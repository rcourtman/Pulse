package monitoring

import (
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// After a reboot TrueNAS lists a pool that is not imported yet, but not its datasets.
func TestDatasetAlertStaysOpenWhileItsPoolIsNotImported(t *testing.T) {
	nas := newSimulatedNAS(t, "nas1", "S1", "11111111-2222-3333-4444-555555555555")
	r := newSimulatedNASMonitor(t, map[string]*simulatedNAS{"a": nas})
	nas.replace("/pool/dataset", `"used":{"parsed":200},"available":{"parsed":500}`, `"used":{"parsed":9900},"available":{"parsed":10}`)
	full := nas.bodies["/pool/dataset"]
	pool := nas.bodies["/pool"]
	r.poll(3)
	r.m.assertAlertNames(t, "full", "tank/media")
	nas.set("/pool/dataset", `[]`)
	nas.set("/pool", `[{"id":1,"guid":"111","name":"tank","status":"OFFLINE","healthy":false,"size":null,"allocated":null,"free":null,"topology":null}]`)
	r.poll(3)
	r.m.assertAlertNames(t, "pool offline", "tank/media", "tank")
	nas.set("/pool/dataset", full)
	nas.set("/pool", pool)
	r.poll(2)
	r.m.assertAlertNames(t, "back", "tank/media")
}

type countingNative struct {
	stubGuestMetricHistoryProvider
	reads int
}

func (c *countingNative) GuestMetricHistory(*Monitor, string, string, time.Duration) map[string]map[string][]MetricPoint {
	c.reads++
	return nil
}

// A store that covers the whole range for every metric needs no TrueNAS read.
func TestBatchChartDoesNotReadTrueNASWhenTheStoreCoversIt(t *testing.T) {
	m := newChartFallbackTestMonitor(t)
	now := time.Now().UTC().Truncate(time.Second)
	kinds := []string{"cpu", "memory", "diskread", "diskwrite", "netin", "netout"}
	for _, kind := range kinds {
		var points []MetricPoint
		for at := now.Add(-4 * time.Hour); !at.After(now); at = at.Add(time.Minute) {
			points = append(points, MetricPoint{Timestamp: at, Value: 1})
		}
		writeRawMetricBatch(t, m.metricsStore, "agent", "nas", kind, points)
	}
	p := &countingNative{}
	m.supplementalProviders = map[unifiedresources.DataSource]MonitorSupplementalRecordsProvider{unifiedresources.SourceTrueNAS: p}
	for range 3 {
		got := m.GetGuestMetricsForChartBatch("agent", []GuestChartRequest{{InMemoryKey: "agent:nas", SQLResourceID: "nas"}}, 4*time.Hour, kinds...)
		if len(got["nas"]["diskread"]) < 100 {
			t.Fatal("store not used")
		}
	}
	if p.reads != 0 {
		t.Errorf("%d TrueNAS reads for 3 refreshes the store could answer alone", p.reads)
	}
}
