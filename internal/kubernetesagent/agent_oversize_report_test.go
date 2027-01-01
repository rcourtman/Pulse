package kubernetesagent

import (
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
	"github.com/rs/zerolog"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// A report refused as too large is refused every time. Kept in the queue it
// would hold back the reports behind it.
func TestReportRefusedAsTooLargeDoesNotBlockTheQueue(t *testing.T) {
	var delivered []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var report agentsk8s.Report
		_ = json.NewDecoder(body).Decode(&report)
		if len(report.Pods) > 0 {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		delivered = append(delivered, report.Cluster.Version)
	}))
	defer server.Close()
	target := &reportTarget{config: TargetConfig{URL: server.URL, Authoritative: true}, client: server.Client(), buffer: utils.New[agentsk8s.Report](10)}
	a := &Agent{
		logger: zerolog.Nop(), targets: []*reportTarget{target}, reportBuffer: target.buffer,
		kubeClient: fake.NewSimpleClientset(&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"},
			Status:     corev1.PodStatus{Phase: corev1.PodPending},
		}),
	}
	target.buffer.Push(agentsk8s.Report{Pods: []agentsk8s.Pod{{Name: "too-large"}}})
	target.buffer.Push(agentsk8s.Report{Cluster: agentsk8s.ClusterInfo{Version: "queued"}})

	a.runOnce(t.Context())

	if len(delivered) != 1 || delivered[0] != "queued" {
		t.Errorf("delivered = %q, want the report queued behind the refused one", delivered)
	}
	if n := target.buffer.Len(); n != 0 {
		t.Errorf("queue holds %d reports, want none that Pulse refuses", n)
	}
}
