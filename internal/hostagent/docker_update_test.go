package hostagent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

func TestRunDockerContainerUpdateForwardsTheStepThatStoppedIt(t *testing.T) {
	t.Parallel()
	payload := boundUpdatePayload(t)
	client := newUpdateTestClient(stubDockerUpdater{outcome: agentexec.DockerContainerUpdateOutcome{
		ContainerName: "app", Error: "Failed to pull image nginx:latest: toomanyrequests",
		ReasonCode: agentexec.ActionRefusalImagePullFailed,
	}})

	result := client.runDockerContainerUpdate(context.Background(), payload, func(string) {})
	if err := agentexec.ValidateDockerContainerUpdateResultForRequest(payload, result); err != nil {
		t.Fatalf("coded failure failed the wire contract: %v (%+v)", err, result)
	}
	if result.MutationStarted || result.ReasonCode != agentexec.ActionRefusalImagePullFailed {
		t.Fatalf("result = %+v, want the pull failure code before any change", result)
	}
}

func TestRunDockerContainerUpdateDropsTheStepCodeOnceAChangeStarted(t *testing.T) {
	t.Parallel()
	payload := boundUpdatePayload(t)
	client := newUpdateTestClient(stubDockerUpdater{outcome: agentexec.DockerContainerUpdateOutcome{
		ContainerName: "app", Error: "Failed to rename container for backup: busy",
		RollbackAttempted: true, RolledBack: true, ReasonCode: agentexec.ActionRefusalContainerRenameFailed,
	}})

	result := client.runDockerContainerUpdate(context.Background(), payload, func(string) {})
	if err := agentexec.ValidateDockerContainerUpdateResultForRequest(payload, result); err != nil {
		t.Fatalf("rollback result failed the wire contract: %v (%+v)", err, result)
	}
	if !result.MutationStarted || result.ReasonCode != "" {
		t.Fatalf("result = %+v, want a started change with no refusal code", result)
	}
}

// The container may be stopped while a step is reported, so a connection that
// is busy or stalled must cost the update nothing but a skipped step.
func TestActionStepsNeverHoldUpTheUpdate(t *testing.T) {
	t.Parallel()
	received := make(chan wsMessage, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.Close()
		for {
			var msg wsMessage
			if conn.ReadJSON(&msg) != nil {
				return
			}
			received <- msg
		}
	}))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &CommandClient{logger: zerolog.Nop()}
	report := client.actionStepReporter(ctx, conn, "attempt-1")

	client.connMu.Lock()
	returned := make(chan struct{})
	go func() {
		for _, step := range []string{"Pulling image", "Stopping container", "Starting container"} {
			report(step)
		}
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("reporting a step waited for the connection")
	}
	client.connMu.Unlock()

	for {
		select {
		case msg := <-received:
			var progress agentexec.ActionProgressPayload
			if err := json.Unmarshal(msg.Payload, &progress); err != nil || msg.Type != msgTypeActionProgress || msg.ID != "attempt-1" {
				t.Fatalf("message = %+v, %v", msg, err)
			}
			if progress.Step == "Starting container" {
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the newest step never reached the server")
		}
	}
}
