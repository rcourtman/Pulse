package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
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

// restartWithDeployments starts a router over a store that the previous process
// left behind, and returns the router's store.
func restartWithDeployments(t *testing.T, seed func(store *deploy.Store)) *deploy.Store {
	t.Helper()
	dataPath := t.TempDir()
	previous, err := deploy.Open(filepath.Join(dataPath, "deploy.db"))
	if err != nil {
		t.Fatal(err)
	}
	seed(previous)
	if err := previous.Close(); err != nil {
		t.Fatal(err)
	}
	return newTestRouter(t, &config.Config{DataPath: dataPath}, nil, nil, nil, nil, "test").deployStore
}

func setDeployTargetStatus(t *testing.T, store *deploy.Store, id string, status deploy.TargetStatus) {
	t.Helper()
	if err := store.UpdateTargetStatus(t.Context(), id, status, ""); err != nil {
		t.Fatal(err)
	}
}

func TestInstallCutOffByARestartCanBeRetried(t *testing.T) {
	h := newTestDeployHandlers(t, nil, nil)
	t.Cleanup(h.execServer.TestRegisterAgent("agent-1", "agent-1"))
	h.store = restartWithDeployments(t, func(store *deploy.Store) {
		h.store = store
		seedDeployJob(t, h, "dep_a", deploy.JobRunning, "waiting", "installing", "installed")
		setDeployTargetStatus(t, store, "waiting", deploy.TargetPending)
		setDeployTargetStatus(t, store, "installing", deploy.TargetInstalling)
		setDeployTargetStatus(t, store, "installed", deploy.TargetEnrolling)
		seedDeployJob(t, h, "dep_done", deploy.JobSucceeded)
	})

	job, err := h.store.GetJob(t.Context(), "dep_a")
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != deploy.JobFailed || job.CompletedAt == nil {
		t.Fatalf("the install is %q (completed %v) after a restart, want failed", job.Status, job.CompletedAt)
	}
	if done, err := h.store.GetJob(t.Context(), "dep_done"); err != nil || done.Status != deploy.JobSucceeded {
		t.Fatalf("finished job = %+v, %v; want it left alone", done, err)
	}
	if active, err := h.activeDeployJobForCluster(t.Context(), "default", "lab"); err != nil || active != "" {
		t.Fatalf("install %q still blocks the cluster (%v)", active, err)
	}

	rec := httptest.NewRecorder()
	h.HandleRetryJob(rec, httptest.NewRequest(http.MethodPost, "/api/agent-deploy/jobs/dep_a/retry", nil))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"retryTargets":2`) {
		t.Fatalf("retry answered %d %s, want 202 for the two unfinished nodes", rec.Code, rec.Body)
	}
	if target, err := h.store.GetTarget(t.Context(), "installed"); err != nil || target.Status != deploy.TargetEnrolling {
		t.Fatalf("installed node = %+v, %v; want it left enrolling", target, err)
	}
}

// The source agent carries on with an install while Pulse restarts, so the new
// agent can still turn up. It gives up for good when it is refused.
func TestAgentInstalledDuringARestartCanStillEnroll(t *testing.T) {
	h, _ := newEnrollTestHandlers(t)
	var jobID, targetID string
	h.store = restartWithDeployments(t, func(store *deploy.Store) {
		jobID, targetID = seedEnrollJobAndTarget(t, store, deploy.TargetInstalling)
	})
	req := httptest.NewRequest(http.MethodPost, "/api/agents/agent/enroll", enrollJSON(t, "pve-node2"))
	attachAPITokenRecord(req, mintTestBootstrapToken(t, h.config, jobID, targetID, "pve-node2"))
	rec := httptest.NewRecorder()
	h.HandleEnroll(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("enrollment answered %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestInstallCutOffByADisconnectCanBeRetried(t *testing.T) {
	h := newTestDeployHandlers(t, nil, nil)
	t.Cleanup(h.execServer.TestRegisterAgent("agent-1", "agent-1"))
	seedDeployJob(t, h, "dep_a", deploy.JobRunning, "waiting", "installing", "installed")
	setDeployTargetStatus(t, h.store, "waiting", deploy.TargetPending)
	setDeployTargetStatus(t, h.store, "installing", deploy.TargetInstalling)
	setDeployTargetStatus(t, h.store, "installed", deploy.TargetEnrolling)

	disconnected := make(chan agentexec.DeployProgressPayload)
	close(disconnected)
	h.processInstallProgress("default", "dep_a", "agent-1", 3, disconnected)

	rec := httptest.NewRecorder()
	h.HandleRetryJob(rec, httptest.NewRequest(http.MethodPost, "/api/agent-deploy/jobs/dep_a/retry", nil))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"retryTargets":2`) {
		t.Fatalf("retry answered %d %s, want 202 for the two unfinished nodes", rec.Code, rec.Body)
	}
}

func TestRetryWaitsForTheClustersOtherInstall(t *testing.T) {
	h := newTestDeployHandlers(t, nil, nil)
	t.Cleanup(h.execServer.TestRegisterAgent("agent-1", "agent-1"))
	seedDeployJob(t, h, "dep_a", deploy.JobFailed, "one")
	seedDeployJob(t, h, "dep_b", deploy.JobRunning)
	rec := httptest.NewRecorder()
	h.HandleRetryJob(rec, httptest.NewRequest(http.MethodPost, "/api/agent-deploy/jobs/dep_a/retry", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "dep_b") {
		t.Fatalf("retry answered %d %s, want 409 naming the running install", rec.Code, rec.Body)
	}
}

func TestRetryOfAnOldInstallHoldsTheCluster(t *testing.T) {
	h := newTestDeployHandlers(t, nil, nil)
	t.Cleanup(h.execServer.TestRegisterAgent("agent-1", "agent-1"))
	old := time.Now().Add(-2 * deployActiveWindow)
	if err := h.store.CreateJob(t.Context(), &deploy.Job{
		ID: "dep_old", ClusterID: "lab", ClusterName: "lab", SourceAgentID: "agent-1", SourceNodeID: "node_a",
		OrgID: "default", Status: deploy.JobFailed, MaxParallel: 2, RetryMax: 3, CreatedAt: old, UpdatedAt: old,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.CreateTarget(t.Context(), &deploy.Target{
		ID: "one", JobID: "dep_old", NodeID: "node_one", NodeName: "one", NodeIP: "10.0.0.2", Arch: "amd64",
		Status: deploy.TargetFailedRetryable, Attempts: 1, CreatedAt: old, UpdatedAt: old,
	}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.HandleRetryJob(rec, httptest.NewRequest(http.MethodPost, "/api/agent-deploy/jobs/dep_old/retry", nil))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("retry answered %d %s, want 202", rec.Code, rec.Body)
	}
	if active, err := h.activeDeployJobForCluster(t.Context(), "default", "lab"); err != nil || active != "dep_old" {
		t.Fatalf("active install = %q, %v; want the retried dep_old", active, err)
	}
}
