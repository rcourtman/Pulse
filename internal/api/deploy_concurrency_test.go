package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/deploy"
)

// orgLookupContext runs during once, when a handler looks up the organization
// of its request. The deploy handlers do so right after they loaded the job.
type orgLookupContext struct {
	context.Context
	during func()
}

func (c *orgLookupContext) Value(key any) any {
	if key == OrgIDContextKey && c.during != nil {
		during := c.during
		c.during = nil
		during()
	}
	return c.Context.Value(key)
}

func seedDeployJob(t *testing.T, h *DeployHandlers, id string, status deploy.JobStatus, failedTargets ...string) {
	t.Helper()
	now := time.Now().UTC()
	if err := h.store.CreateJob(t.Context(), &deploy.Job{
		ID: id, ClusterID: "lab", ClusterName: "lab", SourceAgentID: "agent-1", SourceNodeID: "node_a",
		OrgID: "default", Status: status, MaxParallel: 2, RetryMax: 3, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	for _, target := range failedTargets {
		if err := h.store.CreateTarget(t.Context(), &deploy.Target{
			ID: target, JobID: id, NodeID: "node_" + target, NodeName: target, NodeIP: "10.0.0.2", Arch: "amd64",
			Status: deploy.TargetFailedRetryable, Attempts: 1, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// A job left in "canceling" after it finished never ends: it cannot be retried
// and keeps other installs off its cluster.
func TestCancelLeavesAJobThatJustFinished(t *testing.T) {
	h := newTestDeployHandlers(t, nil, nil)
	seedDeployJob(t, h, "dep_a", deploy.JobRunning)
	ctx := &orgLookupContext{Context: t.Context(), during: func() {
		if err := h.store.UpdateJobStatus(context.Background(), "dep_a", deploy.JobSucceeded); err != nil {
			t.Error(err)
		}
	}}
	rec := httptest.NewRecorder()
	h.HandleCancelJob(rec, httptest.NewRequest(http.MethodPost, "/api/agent-deploy/jobs/dep_a/cancel", nil).WithContext(ctx))
	job, err := h.store.GetJob(t.Context(), "dep_a")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusConflict || job.Status != deploy.JobSucceeded {
		t.Fatalf("cancel answered %d and left the finished job %q, want 409 and succeeded", rec.Code, job.Status)
	}
}

func TestOnlyOneRetryOfAJobRunsAtATime(t *testing.T) {
	h := newTestDeployHandlers(t, nil, nil)
	t.Cleanup(h.execServer.TestRegisterAgent("agent-1", "agent-1"))
	seedDeployJob(t, h, "dep_a", deploy.JobFailed, "one", "two")
	retry := func(ctx context.Context, target string) int {
		rec := httptest.NewRecorder()
		h.HandleRetryJob(rec, httptest.NewRequest(http.MethodPost, "/api/agent-deploy/jobs/dep_a/retry",
			strings.NewReader(`{"targetIds":["`+target+`"]}`)).WithContext(ctx))
		return rec.Code
	}
	second := make(chan int, 1)
	first := retry(&orgLookupContext{Context: t.Context(), during: func() {
		if h.jobAdmissionMu.TryLock() {
			h.jobAdmissionMu.Unlock()
			second <- retry(t.Context(), "two")
			return
		}
		go func() { second <- retry(t.Context(), "two") }()
	}}, "one")
	if got := <-second; first != http.StatusAccepted || got != http.StatusConflict {
		t.Fatalf("retries answered %d and %d, want 202 and 409", first, got)
	}
}

// finishOnHeader runs finish when the response headers are set, which the event
// stream does between loading the job and registering its client.
type finishOnHeader struct {
	*httptest.ResponseRecorder
	finish func()
}

func (w *finishOnHeader) Header() http.Header {
	if w.finish != nil {
		finish := w.finish
		w.finish = nil
		finish()
	}
	return w.ResponseRecorder.Header()
}

func TestDeployEventsEndWhenTheJobFinishesBeforeTheyStart(t *testing.T) {
	h := newTestDeployHandlers(t, nil, nil)
	seedDeployJob(t, h, "dep_a", deploy.JobRunning)
	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	defer cancel()
	w := &finishOnHeader{ResponseRecorder: httptest.NewRecorder(), finish: func() {
		if err := h.store.UpdateJobStatus(context.Background(), "dep_a", deploy.JobSucceeded); err != nil {
			t.Error(err)
		}
		h.closeSSESub("dep_a")
	}}
	h.HandleJobEvents(w, httptest.NewRequest(http.MethodGet, "/api/agent-deploy/jobs/dep_a/events", nil).WithContext(ctx))
	if !strings.Contains(w.Body.String(), "job_complete") {
		t.Fatalf("the stream of a finished job stayed open: %q", w.Body)
	}
	if len(h.sseSubs) != 0 {
		t.Fatalf("%d finished jobs are still kept for their closed streams", len(h.sseSubs))
	}
}
