package agentexec

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
)

func imageRemovePayload(t *testing.T) DockerImageRemovePayload {
	t.Helper()
	payload := DockerImageRemovePayload{RequestID: "request-1", ActionID: "action-1", Runtime: "docker", ImageID: "sha256:" + strings.Repeat("a", 64), ExpectedTag: "app:1"}
	if err := BindDockerImageRemovePayload(&payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestDockerImageRemovePayloadIsBoundToOneImage(t *testing.T) {
	t.Parallel()
	valid := imageRemovePayload(t)
	raw, _ := json.Marshal(valid)
	if decoded, err := DecodeDockerImageRemovePayload(raw); err != nil || decoded.ImageID != valid.ImageID || decoded.Timeout == 0 {
		t.Fatalf("decoded=%+v err=%v", decoded, err)
	}
	for name, change := range map[string]func(*DockerImageRemovePayload){
		"short image ID":    func(p *DockerImageRemovePayload) { p.ImageID = strings.Repeat("a", 12) },
		"image name":        func(p *DockerImageRemovePayload) { p.ImageID = "app:1" },
		"podman":            func(p *DockerImageRemovePayload) { p.Runtime = "podman" },
		"another operation": func(p *DockerImageRemovePayload) { p.Operation = DockerContainerOperationStop },
	} {
		payload := valid
		change(&payload)
		payload.RequestDigest, _ = dockerImageRemoveRequestDigest(payload)
		if err := ValidateDockerImageRemovePayload(&payload); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// Changing what was reviewed breaks the digest.
	for _, change := range []func(*DockerImageRemovePayload){
		func(p *DockerImageRemovePayload) { p.ImageID = "sha256:" + strings.Repeat("b", 64) },
		func(p *DockerImageRemovePayload) { p.ExpectedTag = "app:2" },
		func(p *DockerImageRemovePayload) { p.ActionID = "action-2" },
	} {
		payload := valid
		change(&payload)
		if err := ValidateDockerImageRemovePayload(&payload); err == nil {
			t.Errorf("changed payload was accepted: %+v", payload)
		}
	}
	for _, field := range []string{`"force":true`, `"prune":true`, `"volumes":true`} {
		if _, err := DecodeDockerImageRemovePayload([]byte(strings.Replace(string(raw), "{", "{"+field+",", 1))); err == nil {
			t.Errorf("%s was accepted", field)
		}
	}
}

func TestDockerImageRemoveResultClaimsSuccessOnlyAfterAReadback(t *testing.T) {
	t.Parallel()
	req := imageRemovePayload(t)
	result := func(change func(*DockerImageRemoveResultPayload)) DockerImageRemoveResultPayload {
		r := DockerImageRemoveResultPayload{RequestID: req.RequestID, ActionID: req.ActionID, Operation: req.Operation, OperationVersion: req.OperationVersion, RequestDigest: req.RequestDigest, ImageID: req.ImageID}
		change(&r)
		return r
	}
	for name, test := range map[string]struct {
		change func(*DockerImageRemoveResultPayload)
		valid  bool
	}{
		"removed": {func(r *DockerImageRemoveResultPayload) {
			r.MutationStarted, r.ReadbackRan, r.Removed = true, true, true
		}, true},
		"refused":                    {func(r *DockerImageRemoveResultPayload) { r.ReasonCode = ActionRefusalDockerImageInUse }, true},
		"unknown":                    {func(r *DockerImageRemoveResultPayload) { r.MutationStarted, r.Error = true, "no answer" }, true},
		"removed without a readback": {func(r *DockerImageRemoveResultPayload) { r.MutationStarted, r.Removed = true, true }, false},
		"refused after the deletion": {func(r *DockerImageRemoveResultPayload) {
			r.MutationStarted, r.ReasonCode = true, ActionRefusalDockerImageInUse
		}, false},
		"kept without a reason": {func(r *DockerImageRemoveResultPayload) {}, false},
		"another image": {func(r *DockerImageRemoveResultPayload) {
			r.MutationStarted, r.ReadbackRan, r.Removed = true, true, true
			r.ImageID = "sha256:" + strings.Repeat("b", 64)
		}, false},
	} {
		if err := ValidateDockerImageRemoveResultForRequest(req, result(test.change)); (err == nil) != test.valid {
			t.Errorf("%s: err = %v, want valid=%v", name, err, test.valid)
		}
	}
}

func TestExecuteDockerImageRemoveRefusesAnAgentThatDoesNotOfferIt(t *testing.T) {
	t.Parallel()
	server := NewServer(allowAllTestTokens)
	server.mu.Lock()
	server.agents[agentSessionKey(defaultOrganizationID, "agent-old")] = &agentConn{agent: ConnectedAgent{AgentID: "agent-old", OperationReceiptVersion: operationreceipt.ProtocolVersion}, done: make(chan struct{})}
	server.mu.Unlock()
	if got := server.DockerImageRemovalVersionForOrganization("default", "agent-old"); got != 0 {
		t.Fatalf("version = %d", got)
	}
	_, err := server.ExecuteDockerImageRemove(context.Background(), "agent-old", imageRemovePayload(t))
	if err == nil || !strings.Contains(err.Error(), "does not support removing docker images") {
		t.Fatalf("err = %v", err)
	}
}

// A result counts only for the exact request the server sent.
func TestDockerImageRemoveResultReachesOnlyItsRequest(t *testing.T) {
	t.Parallel()
	server := NewServer(allowAllTestTokens)
	ts := newWSServer(t, server)
	defer ts.Close()
	conn, _, err := dialAgentExecWebSocket(t, ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	wsWriteMessage(t, conn, mustNewMessage(t, MsgTypeAgentRegister, "", AgentRegisterPayload{
		AgentID: "agent-1", Hostname: "agent-1", Version: "6", Platform: "linux", Token: "any",
		OperationReceiptVersion: operationreceipt.ProtocolVersion, DockerImageRemovalVersion: DockerImageRemovalProtocolVersion,
	}))
	_ = wsReadRegisteredPayload(t, conn)

	req := imageRemovePayload(t)
	results := make(chan *DockerImageRemoveResultPayload, 1)
	errs := make(chan error, 1)
	go func() {
		result, err := server.ExecuteDockerImageRemove(context.Background(), "agent-1", req)
		results <- result
		errs <- err
	}()
	if msg, err := wsReadRawMessageWithTimeout(conn, 5*time.Second); err != nil || msg.Type != MsgTypeDockerImageRemove {
		t.Fatalf("removal was not dispatched: %#v, %v", msg, err)
	}
	answer := DockerImageRemoveResultPayload{RequestID: req.RequestID, ActionID: req.ActionID, Operation: req.Operation, OperationVersion: req.OperationVersion, RequestDigest: req.RequestDigest, ImageID: req.ImageID, MutationStarted: true, ReadbackRan: true, Removed: true}
	forged := answer
	forged.ImageID = "sha256:" + strings.Repeat("b", 64)
	wsWriteMessage(t, conn, mustNewMessage(t, MsgTypeDockerImageRemoveResult, req.RequestID, forged))
	answer.Duration = 7
	wsWriteMessage(t, conn, mustNewMessage(t, MsgTypeDockerImageRemoveResult, req.RequestID, answer))
	if result, err := <-results, <-errs; err != nil || result.ImageID != req.ImageID || result.Duration != 7 {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}
