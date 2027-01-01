package kubernetesagent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	agentsk8s "github.com/rcourtman/pulse-go-rewrite/pkg/agents/kubernetes"
	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes/fake"
)

// An observer that does not answer costs its timeout on every request. The
// primary must not wait for that, and one report must meet it only once.
func TestSilentObserverDoesNotDelayThePrimary(t *testing.T) {
	const timeout = 400 * time.Millisecond
	release := make(chan struct{})
	var observerRequests atomic.Int32
	observer := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		observerRequests.Add(1)
		<-release
	}))
	defer observer.Close()
	defer close(release)
	start := time.Now()
	var primaryAfter atomic.Int64
	primary := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { primaryAfter.Store(int64(time.Since(start))) }))
	defer primary.Close()

	observerTarget := &reportTarget{config: TargetConfig{Name: "observer", URL: observer.URL, Token: "o"}, client: &http.Client{Timeout: timeout}, buffer: utils.New[agentsk8s.Report](10)}
	observerTarget.buffer.Push(agentsk8s.Report{})
	primaryTarget := &reportTarget{config: TargetConfig{Name: "primary", URL: primary.URL, Token: "p", Authoritative: true}, client: primary.Client(), buffer: utils.New[agentsk8s.Report](10)}
	a := &Agent{
		logger: zerolog.Nop(), clusterID: "cluster", kubeClient: fake.NewSimpleClientset(),
		targets: []*reportTarget{observerTarget, primaryTarget}, reportBuffer: primaryTarget.buffer,
	}
	a.runOnce(context.Background())

	if after := time.Duration(primaryAfter.Load()); after == 0 || after >= timeout {
		t.Errorf("primary got its report after %s, want less than %s", after, timeout)
	}
	if got := observerRequests.Load(); got != 1 {
		t.Errorf("observer was tried %d times, want once", got)
	}
	if got := observerTarget.buffer.Len(); got != 2 {
		t.Errorf("observer buffer = %d, want both reports", got)
	}
}
