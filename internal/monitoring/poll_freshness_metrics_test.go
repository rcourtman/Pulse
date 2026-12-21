package monitoring

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
)

func TestPollFreshnessScrapeKeepsOneSnapshotWhilePollsComplete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pm := newPollMetrics(prometheus.NewRegistry())
		collector := newPollFreshnessCollector(pm)
		at := time.Now()
		pm.storeLastSuccess("pve", "fixture", at.Add(-time.Minute))
		pm.RecordNodeResult(NodePollResult{
			InstanceType: "pve", InstanceName: "fixture", NodeName: "peer",
			Success: false, StartTime: at, EndTime: at,
		})
		samples := make(chan prometheus.Metric)
		go func() {
			collector.Collect(samples)
			close(samples)
		}()
		// The collector has copied both sets and is blocked sending the
		// first sample. Poll completions can still update both live maps.
		synctest.Wait()
		pm.storeLastSuccess("pve", "fixture", at)
		pm.storeNodeLastSuccess("pve", "fixture", "peer", at)

		want := map[*prometheus.Desc]float64{
			collector.connectionAge:  60,
			collector.connectionTime: float64(at.Add(-time.Minute).Unix()),
			collector.nodeAge:        -1, // No node success in this scrape's snapshot.
		}
		for sample := range samples {
			desc := sample.Desc()
			expected, ok := want[desc]
			if !ok {
				t.Errorf("unexpected or duplicate sample: %s", desc)
				continue
			}
			delete(want, desc)
			metric := &dto.Metric{}
			if err := sample.Write(metric); err != nil {
				t.Errorf("write sample: %v", err)
				continue
			}
			if got := metric.GetGauge().GetValue(); got != expected {
				t.Errorf("%s = %v, want %v", desc, got, expected)
			}
			labels := map[string]string{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			if labels["instance_type"] != "pve" || labels["instance"] != "fixture" ||
				(desc == collector.nodeAge && (len(labels) != 3 || labels["node"] != "peer")) ||
				(desc != collector.nodeAge && len(labels) != 2) {
				t.Errorf("%s: unexpected labels: %v", desc, labels)
			}
		}
		if len(want) != 0 {
			t.Errorf("missing samples: %v", want)
		}
	})
}

func TestPollFreshnessScrapeKeepsLatestCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := prometheus.NewRegistry()
		pm := newPollMetrics(reg)
		record := func(end time.Time) {
			pm.RecordResult(PollResult{
				InstanceType: "pve", InstanceName: "fixture", Success: true,
				StartTime: end.Add(-time.Second), EndTime: end,
			})
			pm.RecordNodeResult(NodePollResult{
				InstanceType: "pve", InstanceName: "fixture", NodeName: "peer", Success: true,
				StartTime: end.Add(-time.Second), EndTime: end,
			})
		}
		scrape := func(phase string, end time.Time, age, count float64) {
			t.Helper()
			want := map[string]float64{
				"pulse_monitor_poll_last_success_timestamp":      float64(end.Unix()),
				"pulse_monitor_poll_staleness_seconds":           age,
				"pulse_monitor_node_poll_last_success_timestamp": float64(end.Unix()),
				"pulse_monitor_node_poll_staleness_seconds":      age,
				"pulse_monitor_poll_total":                       count,
				"pulse_monitor_node_poll_total":                  count,
			}
			families, err := reg.Gather()
			if err != nil {
				t.Fatal(err)
			}
			for _, family := range families {
				name := family.GetName()
				expected, ok := want[name]
				if !ok {
					continue
				}
				delete(want, name)
				if len(family.Metric) != 1 {
					t.Errorf("%s: %s has %d samples, want one", phase, name, len(family.Metric))
					continue
				}
				sample := family.Metric[0]
				got := sample.GetGauge().GetValue()
				if sample.Counter != nil {
					got = sample.GetCounter().GetValue()
				}
				if got != expected {
					t.Errorf("%s: %s = %v, want %v", phase, name, got, expected)
				}
			}
			if len(want) != 0 {
				t.Errorf("%s: missing metric families: %v", phase, want)
			}
		}

		first := time.Now()
		record(first)
		time.Sleep(20 * time.Second)
		latest := time.Now()
		record(latest)
		time.Sleep(5 * time.Second)
		scrape("latest completion", latest, 5, 2)

		// A recorder that was delayed after taking its end timestamp records
		// after the newer result. The observation still counts as an attempt.
		record(first.Add(time.Second))
		scrape("delayed older completion", latest, 5, 3)
		time.Sleep(25 * time.Second)
		scrape("no result during scrape interval", latest, 30, 3)

		recovered := time.Now()
		record(recovered)
		scrape("fresh completion after the quiet interval", recovered, 0, 4)
	})
}

func TestPollFreshnessScrapeSurvivesBusyResultStore(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewPedanticRegistry()
	pm := newPollMetrics(reg)
	handler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{})
	start := time.Now()
	record := func(name string, at time.Time, success bool) {
		pm.RecordResult(PollResult{
			InstanceType: "pve", InstanceName: name, Success: success, StartTime: at, EndTime: at,
		})
		pm.RecordNodeResult(NodePollResult{
			InstanceType: "pve", InstanceName: name, NodeName: "node", Success: success, StartTime: at, EndTime: at,
		})
	}
	old := start.Add(-310 * time.Second)
	record("overdue", old, true)
	record("healthy", start.Add(-time.Minute), true)
	record("first-failure", start, false)

	checkScrape := func(phase string, lastOverdue, lastFirstFailure time.Time) {
		t.Helper()
		scrapeStart := time.Now()
		reply := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			reply <- rec
		}()
		var rec *httptest.ResponseRecorder
		select {
		case rec = <-reply:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: scrape did not finish while result bookkeeping was held", phase)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d: %s", phase, rec.Code, rec.Body.String())
		}
		scrapeEnd := time.Now()
		body := rec.Body.String()
		var connectionAges []float64
		for _, family := range []struct {
			prefix, nodeLabel string
		}{
			{"pulse_monitor_poll", ""},
			{"pulse_monitor_node_poll", `,node="node"`},
		} {
			for _, source := range []struct {
				name string
				last time.Time
			}{
				{"overdue", lastOverdue},
				{"healthy", start.Add(-time.Minute)},
				{"first-failure", lastFirstFailure},
				{"no-result", time.Time{}},
			} {
				labels := fmt.Sprintf(`{instance="%s",instance_type="pve"%s}`, source.name, family.nodeLabel)
				sample := func(suffix string) (float64, bool) {
					t.Helper()
					series := "\n" + family.prefix + suffix + labels + " "
					_, tail, ok := strings.Cut(body, series)
					if !ok {
						return 0, false
					}
					value, _, _ := strings.Cut(tail, "\n")
					number, err := strconv.ParseFloat(value, 64)
					if err != nil {
						t.Fatalf("%s: parse %s: %v", phase, series, err)
					}
					return number, true
				}
				age, present := sample("_staleness_seconds")
				switch {
				case source.name == "no-result":
					if present {
						t.Errorf("%s: no-result exposed age %g", phase, age)
					}
				case source.last.IsZero():
					if !present || age != -1 {
						t.Errorf("%s: first failure has age %g, present=%v", phase, age, present)
					}
				default:
					if !present || age < scrapeStart.Sub(source.last).Seconds() || age > scrapeEnd.Sub(source.last).Seconds() {
						t.Errorf("%s: %s %s age %g does not match recorded success at %v", phase, family.prefix, source.name, age, source.last)
					}
				}
				stamp, present := sample("_last_success_timestamp")
				wantTimestamp := !source.last.IsZero()
				if present != wantTimestamp || (present && stamp != float64(source.last.Unix())) {
					t.Errorf("%s: %s %s timestamp %g, present=%v; last success %v", phase, family.prefix, source.name, stamp, present, source.last)
				}
				if family.nodeLabel == "" && source.name != "no-result" {
					connectionAges = append(connectionAges, age)
				}
			}
		}
		for _, sample := range []string{
			`pulse_monitor_poll_total{instance="healthy",instance_type="pve",result="success"} 1`,
			`pulse_monitor_node_poll_total{instance="first-failure",instance_type="pve",node="node",result="error"} 1`,
			"pulse_scheduler_due_poll_dispatch_idle_seconds 0",
		} {
			if !strings.Contains(body, "\n"+sample+"\n") {
				t.Errorf("%s: lost independent sample %q", phase, sample)
			}
		}
		t.Logf("%s: HTTP 200; connection ages (overdue, healthy, first-failure): %v; no-result absent", phase, connectionAges)
	}

	checkScrape("uncontended", old, time.Time{})
	func() {
		pm.mu.Lock()
		defer pm.mu.Unlock()
		checkScrape("brief writer overlap", old, time.Time{})
	}()
	func() {
		pm.mu.Lock()
		defer pm.mu.Unlock()
		checkScrape("sustained writer contention, first scrape", old, time.Time{})
		checkScrape("sustained writer contention, second scrape", old, time.Time{})
	}()
	checkScrape("writer released without new result", old, time.Time{})
	recovered := time.Now()
	record("overdue", recovered, true)
	record("first-failure", recovered, true)
	checkScrape("actual recovery and first success", recovered, recovered)
}
