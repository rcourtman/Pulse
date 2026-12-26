package monitoring

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
)

func TestPodMeasurementsFromReportJSON(t *testing.T) {
	for _, tc := range []struct {
		name, usage string
		cpu, memory float64 // -1 means no sample
	}{
		{"no denominator", `{"cpuMilliCores":500,"memoryBytes":512}`, -1, -1},
		{"absent", "null", -1, -1},
		{"legacy empty", "{}", -1, -1},
		{"network only", `{"networkRxBytes":99}`, -1, -1},
		{"legacy idle CPU", `{"memoryBytes":512}`, 0, 50},
		{"CPU only", `{"cpuMilliCores":500}`, 25, -1},
		{"missing CPU", `{"cpuMilliCoresPresent":false,"memoryBytes":512}`, -1, 50},
		{"numeric zeros", `{"cpuMilliCores":0,"memoryBytes":0}`, 0, 0},
		{"measured zeros", `{"cpuMilliCoresPresent":true,"memoryBytesPresent":true}`, 0, 0},
		{"memory only zero", `{"memoryBytesPresent":true}`, -1, 0},
		{"CPU zero with network", `{"networkRxBytes":99,"cpuMilliCoresPresent":true}`, 0, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newKubernetesTestMonitor()
			m.metricsHistory = NewMetricsHistory(16, time.Hour)
			m.metricsStore = newHistoryObservationStore(t)
			adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
			m.SetResourceStore(adapter)
			var report agentsk8s.Report
			raw := `{"agent":{"id":"a","intervalSeconds":30},"cluster":{"id":"c","name":"cluster"},
   "nodes":[{"uid":"n","name":"worker","allocatable":{"cpuCores":2,"memoryBytes":1024}}],
   "pods":[{"uid":"p","namespace":"apps","name":"api","nodeName":"worker","phase":"Running","usage":` + tc.usage + `}]}`
			if err := json.Unmarshal([]byte(raw), &report); err != nil {
				t.Fatal(err)
			}
			if tc.name == "no denominator" {
				report.Nodes[0].Allocatable = agentsk8s.NodeResources{}
			}
			cluster, err := m.ApplyKubernetesReport(report, nil)
			if err != nil || len(cluster.Pods) != 1 {
				t.Fatalf("apply: %v, got %d pods", err, len(cluster.Pods))
			}
			id := kubernetesPodMetricID(cluster, cluster.Pods[0])
			for metric, want := range map[string]float64{"cpu": tc.cpu, "memory": tc.memory} {
				got := m.metricsHistory.GetGuestMetrics(id, metric, time.Hour)
				if want < 0 && len(got) != 0 || want >= 0 && (len(got) != 1 || got[0].Value != want) {
					t.Errorf("%s history=%v, want %v", metric, got, want)
				}
				stored := guestHistoryStoredPoints(t, m, "k8s", id, metric)
				if want < 0 && len(stored) != 0 || want >= 0 && (len(stored) != 1 || stored[0].Value != want) {
					t.Errorf("%s stored=%v, want %v", metric, stored, want)
				}
			}
			for _, r := range adapter.GetAll() {
				if r.Type != unifiedresources.ResourceTypePod || r.Kubernetes == nil || r.Kubernetes.PodUID != "p" {
					continue
				}
				caps := r.Kubernetes.MetricCapabilities
				wantCap := tc.cpu >= 0 || tc.memory >= 0 || tc.name == "no denominator"
				if caps == nil || caps.PodCPUMemory != wantCap {
					t.Errorf("capabilities=%+v, want pod CPU/memory %t", caps, wantCap)
				}
				if r.Metrics == nil {
					if tc.cpu >= 0 || tc.memory >= 0 {
						t.Fatal("missing metrics")
					}
					return
				}
				for metric, v := range map[string]*unifiedresources.MetricValue{"cpu": r.Metrics.CPU, "memory": r.Metrics.Memory} {
					want := tc.cpu
					if metric == "memory" {
						want = tc.memory
					}
					if want < 0 && v != nil || want >= 0 && (v == nil || v.Percent != want) {
						t.Errorf("%s projection=%+v, want %v", metric, v, want)
					}
				}
				return
			}
			t.Fatal("pod missing from canonical inventory")
		})
	}
}

// A pod name may be reused before the old UID's history expires. Exercise
// successive reports through the same monitor, registry and SQLite store.
func TestPodMeasurementsFollowUIDAcrossNameReuse(t *testing.T) {
	m := newKubernetesTestMonitor()
	m.metricsHistory = NewMetricsHistory(16, time.Hour)
	m.metricsStore = newHistoryObservationStore(t)
	m.rateTracker = NewRateTracker()
	adapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
	m.SetResourceStore(adapter)

	apply := func(uid string, restarts int, usage string) *unifiedresources.ResourceMetrics {
		t.Helper()
		raw := fmt.Sprintf(`{"agent":{"id":"a","intervalSeconds":30},"cluster":{"id":"c"},
			"nodes":[{"uid":"n","name":"worker","capacity":{"cpuCores":2,"memoryBytes":1024}}],
			"pods":[{"uid":%q,"namespace":"apps","name":"api","nodeName":"worker",
				"phase":"Running","restarts":%d,"usage":%s}]}`, uid, restarts, usage)
		var report agentsk8s.Report
		if err := json.Unmarshal([]byte(raw), &report); err != nil {
			t.Fatal(err)
		}
		cluster, err := m.ApplyKubernetesReport(report, nil)
		if err != nil || len(cluster.Pods) != 1 || cluster.Pods[0].UID != uid || cluster.Pods[0].Restarts != restarts {
			t.Fatalf("apply %s: %v, pods=%+v", uid, err, cluster.Pods)
		}
		resources, targets := adapter.GetAllWithMetricsTargets()
		var pod *unifiedresources.Resource
		for i := range resources {
			if resources[i].Type == unifiedresources.ResourceTypePod {
				if pod != nil {
					t.Fatal("more than one current pod for apps/api")
				}
				pod = &resources[i]
			}
		}
		if pod == nil || pod.Kubernetes == nil || pod.Kubernetes.PodUID != uid || pod.Kubernetes.Restarts != restarts {
			t.Fatalf("expected current pod %s with %d restarts, got %+v", uid, restarts, pod)
		}
		if got := targets[pod.ID].ResourceID; got != "k8s:c:pod:"+uid {
			t.Fatalf("metrics target for %s = %q", uid, got)
		}
		return pod.Metrics
	}

	apply("old", 10, `{"cpuMilliCores":500,"memoryBytes":512,"networkRxBytes":100}`)
	if got := apply("new", 0, `{"networkRxBytes":900}`); got != nil && (got.CPU != nil || got.Memory != nil || got.NetIn != nil) {
		t.Fatalf("replacement inherited readings: %+v", got)
	}
	got := apply("new", 0, `{"cpuMilliCoresPresent":true,"memoryBytesPresent":true}`)
	if got == nil || got.CPU == nil || got.CPU.Percent != 0 || got.Memory == nil ||
		got.Memory.Used == nil || *got.Memory.Used != 0 || got.Memory.Total == nil || *got.Memory.Total != 1024 {
		t.Fatalf("expected measured zeros with node capacity, got %+v", got)
	}
	if got := apply("new", 0, "null"); got != nil && (got.CPU != nil || got.Memory != nil) {
		t.Fatalf("missing sample retained earlier readings: %+v", got)
	}
	for _, tc := range []struct {
		uid, metric string
		want        float64
	}{
		{"old", "cpu", 25}, {"old", "memory", 50},
		{"new", "cpu", 0}, {"new", "memory", 0},
	} {
		id := "k8s:c:pod:" + tc.uid
		history := m.metricsHistory.GetGuestMetrics(id, tc.metric, time.Hour)
		stored := guestHistoryStoredPoints(t, m, "k8s", id, tc.metric)
		if len(history) != 1 || history[0].Value != tc.want || len(stored) != 1 || stored[0].Value != tc.want {
			t.Errorf("%s %s history=%v stored=%v, want one %v", id, tc.metric, history, stored, tc.want)
		}
	}
	if rates := guestHistoryStoredPoints(t, m, "k8s", "k8s:c:pod:new", "netin"); len(rates) != 0 {
		t.Errorf("replacement derived a rate from the old UID: %v", rates)
	}
}
