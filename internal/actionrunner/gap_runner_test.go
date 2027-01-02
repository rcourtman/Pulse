package actionrunner

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/operationreceipt"
)

// gapHandler counts how often the machine was really changed.
type gapHandler struct {
	runs int
	run  func(context.Context) (Result, error)
}

func (h *gapHandler) ValidatePayload(json.RawMessage) error { return nil }

func (h *gapHandler) Execute(ctx context.Context, _ Target, _ json.RawMessage) (Result, error) {
	h.runs++
	if h.run != nil {
		return h.run(ctx)
	}
	return Result{Status: ResultSucceeded}, nil
}

func openGapRunner(t *testing.T, path string, handler Handler) *Runner {
	t.Helper()
	runner, err := Open(Config{ReceiptPath: path, Handlers: map[string]map[int]Handler{"host.update": {1: handler}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runner.Close() })
	return runner
}

func gapTerminal(t *testing.T, record operationreceipt.Record) TerminalResult {
	t.Helper()
	var result TerminalResult
	if err := json.Unmarshal(record.Result, &result); err != nil {
		t.Fatalf("receipt result: %v", err)
	}
	return result
}

// The runner died halfway through an update. When the server asks again after
// the restart, the update must not start a second time, and the runner must
// say that it does not know how the first one ended.
func TestRunnerRestartedMidActionDoesNotRunItAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "receipts.db")
	request := testRequest(t)
	identity := ReceiptIdentity(request, testSession().TokenID)
	// What a killed runner leaves on disk: admitted and started, no result.
	store, err := operationreceipt.Open(path, operationreceipt.Config{Validators: map[string]map[int]operationreceipt.TerminalValidator{ReceiptKind: {ReceiptVersion: ValidateTerminal}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, admitted, err := store.Admit(identity); err != nil || !admitted {
		t.Fatalf("admitted=%v err=%v", admitted, err)
	}
	if _, err := store.MarkStarted(identity); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	handler := &gapHandler{}
	runner := openGapRunner(t, path, handler)
	if _, err := runner.Execute(context.Background(), testSession(), request); err == nil || handler.runs != 0 {
		t.Fatalf("interrupted action ran again: runs=%d err=%v", handler.runs, err)
	}
	query, err := runner.Query(testSession(), identity)
	if err != nil || query.Status != operationreceipt.QueryFoundInterrupted {
		t.Fatalf("query=%+v err=%v, want interrupted", query, err)
	}
}

// A finished action is remembered across a restart, whether it worked or not:
// asking again returns the first outcome and changes nothing.
func TestRunnerReturnsTheFirstOutcomeAfterARestart(t *testing.T) {
	for name, test := range map[string]struct {
		run        func(context.Context) (Result, error)
		wantStatus ResultStatus
		wantReason string
	}{
		"succeeded": {nil, ResultSucceeded, ""},
		"failed": {func(context.Context) (Result, error) {
			return Result{Status: ResultSucceeded}, errors.New("apt broke")
		}, ResultFailed, "execution_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "receipts.db")
			request := testRequest(t)
			first := openGapRunner(t, path, &gapHandler{run: test.run})
			_, err := first.Execute(context.Background(), testSession(), request)
			if (err != nil) != (test.wantStatus != ResultSucceeded) {
				t.Fatalf("first run err=%v", err)
			}
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}

			handler := &gapHandler{}
			record, err := openGapRunner(t, path, handler).Execute(context.Background(), testSession(), request)
			if err != nil || handler.runs != 0 {
				t.Fatalf("ran again: runs=%d err=%v", handler.runs, err)
			}
			if result := gapTerminal(t, record); result.Status != test.wantStatus || result.ReasonCode != test.wantReason {
				t.Fatalf("replayed outcome %q (%q), want %q (%q)", result.Status, result.ReasonCode, test.wantStatus, test.wantReason)
			}
		})
	}
}

// The server's message arrives twice while the update is still running.
func TestRunnerDoesNotStartARunningActionTwice(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	handler := &gapHandler{run: func(context.Context) (Result, error) {
		close(started)
		<-release
		return Result{Status: ResultSucceeded}, nil
	}}
	runner := openGapRunner(t, filepath.Join(t.TempDir(), "receipts.db"), handler)
	request := testRequest(t)
	first := make(chan error, 1)
	go func() {
		_, err := runner.Execute(context.Background(), testSession(), request)
		first <- err
	}()
	<-started
	_, err := runner.Execute(context.Background(), testSession(), request)
	close(release)
	if !errors.Is(err, ErrReplayInProgress) {
		t.Errorf("duplicate err=%v, want ErrReplayInProgress", err)
	}
	if err := <-first; err != nil || handler.runs != 1 {
		t.Fatalf("runs=%d err=%v", handler.runs, err)
	}
}

// The runner is the last check before a machine changes. A request that is not
// exactly the approved one, came too late, or came over somebody else's
// connection must do nothing.
func TestRunnerRefusesAnythingButTheApprovedRequest(t *testing.T) {
	handler := &gapHandler{}
	runner := openGapRunner(t, filepath.Join(t.TempDir(), "receipts.db"), handler)
	sign := func(request *Request) {
		digest, err := RequestDigest(*request)
		if err != nil {
			t.Fatal(err)
		}
		request.RequestDigest = digest
	}
	for name, change := range map[string]func(*Session, *Request){
		"payload changed after approval": func(_ *Session, r *Request) { r.Payload = json.RawMessage(`{"value":"other"}`) },
		"operation changed after approval": func(_ *Session, r *Request) {
			r.Operation = "host.storage_cleanup"
		},
		"action changed after approval": func(_ *Session, r *Request) { r.ActionID = "action-2" },
		"deadline passed":               func(_ *Session, r *Request) { r.Deadline = time.Now().Add(-time.Second) },
		"no deadline":                   func(_ *Session, r *Request) { r.Deadline = time.Time{} },
		"another organization's connection": func(s *Session, _ *Request) {
			s.OrganizationID = "org-2"
		},
		"connection that may not act": func(s *Session, _ *Request) { s.Capabilities = nil },
	} {
		t.Run(name, func(t *testing.T) {
			session, request := testSession(), testRequest(t)
			change(&session, &request)
			if _, err := runner.Execute(context.Background(), session, request); err == nil || handler.runs != 0 {
				t.Fatalf("runs=%d err=%v, want a refusal", handler.runs, err)
			}
		})
	}

	// The request itself is fine, and one attempt stands for one action: its
	// identity cannot be used again to run something else.
	request := testRequest(t)
	if _, err := runner.Execute(context.Background(), testSession(), request); err != nil || handler.runs != 1 {
		t.Fatalf("approved request: runs=%d err=%v", handler.runs, err)
	}
	reused := request
	reused.ActionID, reused.Payload = "action-2", json.RawMessage(`{"value":"other"}`)
	sign(&reused)
	if _, err := runner.Execute(context.Background(), testSession(), reused); !errors.Is(err, operationreceipt.ErrBindingConflict) || handler.runs != 1 {
		t.Fatalf("reused attempt: runs=%d err=%v", handler.runs, err)
	}
}

// Only the connection that asked for an action may read or cancel it.
func TestRunnerKeepsActionsPrivateToTheirConnection(t *testing.T) {
	started := make(chan struct{})
	handler := &gapHandler{run: func(ctx context.Context) (Result, error) {
		close(started)
		<-ctx.Done()
		return Result{}, ctx.Err()
	}}
	runner := openGapRunner(t, filepath.Join(t.TempDir(), "receipts.db"), handler)
	request := testRequest(t)
	identity := ReceiptIdentity(request, testSession().TokenID)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = runner.Execute(ctx, testSession(), request)
	}()
	defer func() { stop(); <-done }()
	<-started

	other, powerless := testSession(), testSession()
	other.TokenID = "runner-token-2"
	powerless.Capabilities = nil
	for name, session := range map[string]Session{"another token": other, "no action rights": powerless} {
		if err := runner.Cancel(session, identity); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: cancel err=%v", name, err)
		}
		if _, err := runner.Query(session, identity); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: query err=%v", name, err)
		}
	}
	if err := runner.Cancel(testSession(), identity); err != nil {
		t.Fatalf("own cancel: %v", err)
	}
}

// An update that outlives its deadline is cut off and recorded as such.
func TestRunnerStopsAnActionAtItsDeadline(t *testing.T) {
	handler := &gapHandler{run: func(ctx context.Context) (Result, error) {
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-time.After(5 * time.Second):
			return Result{Status: ResultSucceeded}, nil
		}
	}}
	runner := openGapRunner(t, filepath.Join(t.TempDir(), "receipts.db"), handler)
	request := testRequest(t)
	// Admitted in time by the runner's clock; the deadline passes at once.
	request.Deadline = time.Now().Add(-time.Second)
	runner.now = func() time.Time { return request.Deadline.Add(-time.Minute) }
	record, err := runner.Execute(context.Background(), testSession(), request)
	if !errors.Is(err, context.DeadlineExceeded) || handler.runs != 1 {
		t.Fatalf("runs=%d err=%v", handler.runs, err)
	}
	if result := gapTerminal(t, record); result.Status != ResultDeadline {
		t.Fatalf("recorded as %q, want %q", result.Status, ResultDeadline)
	}
}
