package kubernetesagent

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Keep usage raw so an omitted field, null and an empty object cannot
// collapse into the same zero values while decoding a report.
type podWireReport struct {
	Cluster       agentsk8s.ClusterInfo
	PodsTruncated bool
	Pods          []struct {
		UID, Namespace, Phase string
		Restarts              int
		Usage                 json.RawMessage
	}
}

func writePodFixtureResponse(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := io.WriteString(w, body); err != nil {
		t.Errorf("write pod fixture response: %v", err)
	}
}

// Drive a complete collection and capture the compressed report on the wire.
// Unrelated Kubernetes endpoints return empty lists.
func podReportFixture(t *testing.T, mux *http.ServeMux) func(bool) podWireReport {
	t.Helper()
	reports := make(chan podWireReport, 1)
	mux.HandleFunc("POST /api/agents/kubernetes/report", func(w http.ResponseWriter, r *http.Request) {
		reader, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() {
			if err := reader.Close(); err != nil {
				t.Errorf("close gzip report reader: %v", err)
			}
		}()
		var report podWireReport
		if err := json.NewDecoder(reader).Decode(&report); err != nil {
			t.Error(err)
			return
		}
		select {
		case reports <- report:
		default:
			t.Error("unexpected extra report")
		}
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[]}`)
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL, QPS: -1})
	if err != nil {
		t.Fatal(err)
	}
	agent := &Agent{
		cfg:               Config{IncludeAllPods: true},
		logger:            zerolog.Nop(),
		clusterID:         "fixture",
		includeNamespaces: []string{"apps", "ops"},
		kubeClient:        client,
		pulseURL:          server.URL,
		httpClient:        server.Client(),
		reportBuffer:      utils.New[agentsk8s.Report](2),
	}
	return func(wantPost bool) podWireReport {
		t.Helper()
		agent.runOnce(t.Context())
		if agent.bufferedReportCount() != 0 {
			t.Fatal("unexpected buffered report")
		}
		select {
		case report := <-reports:
			if !wantPost {
				t.Fatalf("published incomplete inventory: %+v", report.Pods)
			}
			if report.Cluster.ID != "fixture" || report.PodsTruncated {
				t.Fatalf("unexpected cluster %q or truncation %t", report.Cluster.ID, report.PodsTruncated)
			}
			return report
		default:
			if wantPost {
				t.Fatal("no report posted")
			}
			return podWireReport{}
		}
	}
}

func TestPodReportForbiddenPageThenEmptySuccess(t *testing.T) {
	mux := http.NewServeMux()
	var empty, deny, forbidden atomic.Bool
	mux.HandleFunc("GET /api/v1/namespaces/apps/pods", func(w http.ResponseWriter, r *http.Request) {
		if empty.Load() {
			writePodFixtureResponse(t, w, `{"items":[]}`)
			return
		}
		writePodFixtureResponse(t, w, `{"items":[{"metadata":{"namespace":"apps","name":"api","uid":"a"}}]}`)
	})
	mux.HandleFunc("GET /api/v1/namespaces/ops/pods", func(w http.ResponseWriter, r *http.Request) {
		if empty.Load() {
			writePodFixtureResponse(t, w, `{"items":[]}`)
			return
		}
		switch r.URL.Query().Get("continue") {
		case "":
			writePodFixtureResponse(t, w, `{"metadata":{"continue":"page2"},"items":[{"metadata":{"namespace":"ops","name":"api","uid":"b"}}]}`)
		case "page2":
			if !deny.Load() {
				writePodFixtureResponse(t, w, `{"items":[{"metadata":{"namespace":"ops","name":"worker","uid":"c"}}]}`)
				return
			}
			forbidden.Store(true)
			w.WriteHeader(http.StatusForbidden)
			writePodFixtureResponse(t, w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403}`)
		default:
			t.Error("wrong continuation")
		}
	})
	run := podReportFixture(t, mux)
	if got := run(true).Pods; len(got) != 3 || got[0].UID != "a" || got[1].UID != "b" || got[2].UID != "c" {
		t.Fatalf("expected both namespaces and both pages, got %+v", got)
	}
	deny.Store(true)
	run(false)
	if !forbidden.Load() {
		t.Fatal("did not reach the forbidden second page")
	}
	empty.Store(true)
	if got := run(true).Pods; len(got) != 0 {
		t.Fatalf("expected empty snapshot, got %+v", got)
	}
}

func TestPodReportRestartsAndReplacement(t *testing.T) {
	const (
		pending = `{"metadata":{"namespace":"apps","name":"api","uid":"old"},
   "status":{"phase":"Pending","initContainerStatuses":[{"name":"setup","restartCount":3}]}}`
		running = `{"metadata":{"namespace":"apps","name":"api","uid":"old"},
   "spec":{"initContainers":[{"name":"setup"},{"name":"proxy","restartPolicy":"Always"}]},
   "status":{"phase":"Running",
    "initContainerStatuses":[{"name":"setup","restartCount":3,"state":{"terminated":{"exitCode":0}}},
     {"name":"proxy","restartCount":4,"state":{"running":{}}}],
    "containerStatuses":[{"name":"app","restartCount":2},{"name":"logs","restartCount":1}]}}`
		replacement = `{"metadata":{"namespace":"apps","name":"api","uid":"new"},"status":{"phase":"Running"}}`

		oldMetrics = `{"metadata":{"namespace":"apps","name":"api","uid":"old"},"containers":[{"usage":{"cpu":"50m","memory":"4Mi"}}]}`
		newMetrics = `{"metadata":{"namespace":"apps","name":"api","uid":"new"},"containers":[{"usage":{"cpu":"15m","memory":"1Mi"}}]}`
		oldSummary = `{"podRef":{"namespace":"apps","name":"api","uid":"old"},"network":{"rxBytes":99}}`
		newSummary = `{"podRef":{"namespace":"apps","name":"api","uid":"new"},"network":{"rxBytes":7}}`
	)
	type snapshot struct {
		pod, metrics, summary string
		uid                   string
		restarts              int
		usage                 *agentsk8s.PodUsage
	}
	var current atomic.Pointer[snapshot]
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/namespaces/apps/pods", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[`+current.Load().pod+`]}`)
	})
	mux.HandleFunc("GET /apis/metrics.k8s.io/v1beta1/pods", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[`+current.Load().metrics+`]}`)
	})
	mux.HandleFunc("GET /api/v1/nodes", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"items":[{"metadata":{"name":"worker"}}]}`)
	})
	mux.HandleFunc("GET /api/v1/nodes/worker/proxy/stats/summary", func(w http.ResponseWriter, _ *http.Request) {
		writePodFixtureResponse(t, w, `{"pods":[`+current.Load().summary+`]}`)
	})
	run := podReportFixture(t, mux)
	oldUsage := &agentsk8s.PodUsage{CPUMilliCores: 50, MemoryBytes: 4 << 20, NetworkRxBytes: 99}
	newUsage := &agentsk8s.PodUsage{CPUMilliCores: 15, MemoryBytes: 1 << 20, NetworkRxBytes: 7}
	for i, want := range []snapshot{
		{pending, oldMetrics, oldSummary, "old", 3, oldUsage},
		{running, oldMetrics, oldSummary, "old", 10, oldUsage},
		{replacement, oldMetrics, oldSummary, "new", 0, nil},
		{replacement, oldMetrics, newSummary, "new", 0, &agentsk8s.PodUsage{NetworkRxBytes: 7}},
		{replacement, newMetrics, oldSummary, "new", 0, &agentsk8s.PodUsage{CPUMilliCores: 15, MemoryBytes: 1 << 20}},
		{replacement, oldMetrics + "," + newMetrics, oldSummary + "," + newSummary, "new", 0, newUsage},
		{replacement, newMetrics + "," + oldMetrics, newSummary + "," + oldSummary, "new", 0, newUsage},
	} {
		current.Store(&want)
		pods := run(true).Pods
		if len(pods) != 1 || pods[0].UID != want.uid {
			t.Fatalf("expected only UID %s, got %+v", want.uid, pods)
		}
		pod := pods[0]
		if pod.Restarts != want.restarts {
			t.Errorf("%s %s restarts = %d, want %d", pod.UID, pod.Phase, pod.Restarts, want.restarts)
		}
		if want.usage == nil {
			if pod.Usage != nil {
				t.Errorf("replacement inherited stale usage: %s", pod.Usage)
			}
			continue
		}
		var got agentsk8s.PodUsage
		if err := json.Unmarshal(pod.Usage, &got); err != nil || got != *want.usage {
			t.Errorf("snapshot %d: usage = %s (%v), want %+v", i, pod.Usage, err, want.usage)
		}
	}
}

func TestPodReportUsageAvailability(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/namespaces/{ns}/pods", func(w http.ResponseWriter, r *http.Request) {
		ns := r.PathValue("ns")
		writePodFixtureResponse(t, w, `{"items":[{"metadata":{"namespace":"`+ns+`","name":"api","uid":"`+ns+`"}}]}`)
	})
	var payload atomic.Value
	mux.HandleFunc("GET /apis/metrics.k8s.io/v1beta1/pods", func(w http.ResponseWriter, _ *http.Request) {
		body := payload.Load().(string)
		if body == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		writePodFixtureResponse(t, w, body)
	})
	run := podReportFixture(t, mux)
	for _, tc := range []struct {
		name, body string
		apps, ops  string
	}{
		{"metrics forbidden", "", "", ""},
		{"zero and positive in separate namespaces", `{"items":[
   {"metadata":{"namespace":"apps","name":"api"},"containers":[{"usage":{"cpu":"0m","memory":"0"}}]},
   {"metadata":{"namespace":"ops","name":"api"},"containers":[{"usage":{"cpu":"25m","memory":"2Mi"}},{"usage":{"cpu":"5m","memory":"1Mi"}}]}
  ]}`, `{"cpuMilliCoresPresent":true,"memoryBytesPresent":true}`, `{"cpuMilliCores":30,"memoryBytes":3145728}`},
		{"malformed quantities", `{"items":[
   {"metadata":{"namespace":"apps","name":"api"},"containers":[{"usage":{"cpu":"invalid","memory":"0"}}]},
   {"metadata":{"namespace":"ops","name":"api"},"containers":[{"usage":{"cpu":"0","memory":"invalid"}}]}
  ]}`, `{"memoryBytesPresent":true}`, `{"cpuMilliCoresPresent":true}`},
		{"missing quantities", `{"items":[
   {"metadata":{"namespace":"apps","name":"api"},"containers":[{"usage":{"memory":"0"}}]},
   {"metadata":{"namespace":"ops","name":"api"},"containers":[{"usage":{"cpu":"0"}}]}
  ]}`, `{"memoryBytesPresent":true}`, `{"cpuMilliCoresPresent":true}`},
		{"empty or incomplete", `{"items":[
   {"metadata":{"namespace":"apps","name":"api"},"containers":[]},
   {"metadata":{"namespace":"ops","name":"api"},"containers":[{"usage":{"cpu":"0","memory":"0"}},{"usage":{}}]}
  ]}`, "", ""},
		{"independent totals", `{"items":[
   {"metadata":{"namespace":"apps","name":"api"},"containers":[{"usage":{"memory":"2Mi","cpu":"bad"}}]},
   {"metadata":{"namespace":"ops","name":"api"},"containers":[{"usage":{"cpu":"10m","memory":"1Mi"}},{"usage":{"cpu":"5m"}}]}
  ]}`, `{"memoryBytes":2097152,"cpuMilliCoresPresent":false}`, `{"cpuMilliCores":15}`},
	} {
		payload.Store(tc.body)
		pods := run(true).Pods
		if len(pods) != 2 || pods[0].Namespace != "apps" || pods[1].Namespace != "ops" {
			t.Fatalf("%s: unexpected pods: %+v", tc.name, pods)
		}
		for i, want := range []string{tc.apps, tc.ops} {
			if string(pods[i].Usage) != want {
				t.Errorf("%s %s: usage=%s, want %s", tc.name, pods[i].Namespace, pods[i].Usage, want)
			}
		}
	}
}
