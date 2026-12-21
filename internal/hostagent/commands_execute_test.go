package hostagent

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
)

func testApprovedCommandPayload(t *testing.T, client *CommandClient, payload executeCommandPayload) executeCommandPayload {
	t.Helper()
	if client.apiToken == "" {
		client.apiToken = "runtime-token"
	}
	if client.agentID == "" {
		client.agentID = "agent-1"
	}
	if payload.RequestID == "" {
		payload.RequestID = "req-1"
	}
	if payload.ApprovalID == "" {
		payload.ApprovalID = "approval-1"
	}
	if payload.TargetType == "" {
		payload.TargetType = "agent"
	}
	grant, err := agentexec.NewCommandApprovalGrant(
		agentexec.DeriveApprovalGrantKey(client.apiToken),
		client.agentID,
		payload.toAgentExecPayload(),
		time.Now(),
		time.Minute,
	)
	if err != nil {
		t.Fatalf("NewCommandApprovalGrant() error = %v", err)
	}
	payload.ApprovalGrant = grant
	return payload
}

func TestWrapCommand_TargetWrapping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		payload executeCommandPayload
		want    string
	}{
		{
			name: "host command unchanged",
			payload: executeCommandPayload{
				Command:    "echo ok",
				TargetType: "host",
			},
			want: "echo ok",
		},
		{
			name: "container wraps with pct and sh -c",
			payload: executeCommandPayload{
				Command:    "echo ok",
				TargetType: "container",
				TargetID:   "101",
			},
			// Commands are wrapped in sh -c so shell metacharacters are processed inside the container
			want: "pct exec 101 -- sh -c 'echo ok'",
		},
		{
			name: "vm wraps with qm guest exec and sh -c",
			payload: executeCommandPayload{
				Command:    "echo ok",
				TargetType: "vm",
				TargetID:   "900",
			},
			// Commands are wrapped in sh -c so shell metacharacters are processed inside the VM
			want: "qm guest exec 900 -- sh -c 'echo ok'",
		},
		{
			name: "missing target id fails closed",
			payload: executeCommandPayload{
				Command:    "echo ok",
				TargetType: "container",
				TargetID:   "",
			},
			want: `sh -c 'echo "Error: missing target ID" >&2; exit 1'`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := wrapCommand(tt.payload); got != tt.want {
				t.Fatalf("wrapCommand() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCommandClient_executeCommand_Success(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("executeCommand uses different shell on windows")
	}

	c := &CommandClient{}
	payload := testApprovedCommandPayload(t, c, executeCommandPayload{
		RequestID: "r1",
		Command:   "echo hello",
		Timeout:   5,
	})
	result := c.executeCommand(context.Background(), payload)
	if !result.Success || result.ExitCode != 0 {
		t.Fatalf("expected success, got %#v", result)
	}
	if !strings.Contains(result.Stdout, "hello") {
		t.Fatalf("stdout = %q, expected to contain %q", result.Stdout, "hello")
	}
}

func TestCommandClient_executeCommand_NonZeroExitCode(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("executeCommand uses different shell on windows")
	}

	c := &CommandClient{}
	payload := testApprovedCommandPayload(t, c, executeCommandPayload{
		RequestID: "r1",
		Command:   "echo err 1>&2; exit 3",
		Timeout:   5,
	})
	result := c.executeCommand(context.Background(), payload)
	if result.Success {
		t.Fatalf("expected failure, got %#v", result)
	}
	if result.ExitCode != 3 {
		t.Fatalf("exit code = %d, want %d", result.ExitCode, 3)
	}
	if !strings.Contains(result.Stderr, "err") {
		t.Fatalf("stderr = %q, expected to contain %q", result.Stderr, "err")
	}
}

func TestCommandClient_executeCommand_TimeoutSetsError(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("executeCommand uses different shell on windows")
	}

	c := &CommandClient{}
	start := time.Now()
	payload := testApprovedCommandPayload(t, c, executeCommandPayload{
		RequestID: "r1",
		Command:   "sleep 2",
		Timeout:   1,
	})
	result := c.executeCommand(context.Background(), payload)
	if time.Since(start) > 3*time.Second {
		t.Fatalf("timeout path took too long: %v", time.Since(start))
	}
	if result.Success {
		t.Fatalf("expected failure, got %#v", result)
	}
	if result.ExitCode != -1 {
		t.Fatalf("exit code = %d, want %d", result.ExitCode, -1)
	}
	if result.Error != "command timed out" {
		t.Fatalf("error = %q, want %q", result.Error, "command timed out")
	}
}

func TestCommandClient_executeCommand_TruncatesLargeOutput(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("executeCommand uses different shell on windows")
	}

	c := &CommandClient{}
	payload := testApprovedCommandPayload(t, c, executeCommandPayload{
		RequestID: "r1",
		Command:   "head -c 1048580 /dev/zero | tr '\\0' 'a'",
		Timeout:   5,
	})
	result := c.executeCommand(context.Background(), payload)
	if !result.Success {
		t.Fatalf("expected success, got %#v", result)
	}
	if !strings.Contains(result.Stdout, "(output truncated)") {
		t.Fatalf("expected truncation marker, got stdout len=%d", len(result.Stdout))
	}
	if len(result.Stdout) > 1024*1024+64 {
		t.Fatalf("stdout len=%d, expected <= %d", len(result.Stdout), 1024*1024+64)
	}
}

func TestCommandClient_executeCommand_TruncatesLargeStderr(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("executeCommand uses different shell on windows")
	}

	c := &CommandClient{}
	payload := testApprovedCommandPayload(t, c, executeCommandPayload{
		RequestID: "r1",
		Command:   "head -c 1048580 /dev/zero | tr '\\0' 'b' 1>&2",
		Timeout:   5,
	})
	result := c.executeCommand(context.Background(), payload)
	if !result.Success {
		t.Fatalf("expected success, got %#v", result)
	}
	if !strings.Contains(result.Stderr, "(output truncated)") {
		t.Fatalf("expected truncation marker, got stderr len=%d", len(result.Stderr))
	}
	if len(result.Stderr) > 1024*1024+64 {
		t.Fatalf("stderr len=%d, expected <= %d", len(result.Stderr), 1024*1024+64)
	}
}

func TestCommandClient_executeCommand_RequiresApprovalForUnknownCommand(t *testing.T) {
	t.Parallel()
	c := &CommandClient{}
	result := c.executeCommand(context.Background(), executeCommandPayload{
		RequestID: "r1",
		Command:   "echo hello",
		Timeout:   5,
	})
	if result.Success {
		t.Fatalf("expected approval-gated failure, got %#v", result)
	}
	if result.Error != "command requires approval" {
		t.Fatalf("error = %q, want %q", result.Error, "command requires approval")
	}
}

func TestCommandClient_executeCommand_RecordsApprovalGrantRejectionMetric(t *testing.T) {
	t.Parallel()
	reason := agentexec.ApprovalGrantRejectionMissing
	before := testutil.ToFloat64(commandApprovalGrantRejectionsTotal.WithLabelValues(reason))

	c := &CommandClient{
		apiToken: "runtime-token",
		agentID:  "agent-1",
	}
	result := c.executeCommand(context.Background(), executeCommandPayload{
		RequestID:  "r1",
		Command:    "echo hello",
		ApprovalID: "approval-1",
		TargetType: "agent",
		Timeout:    5,
	})
	if result.Success {
		t.Fatalf("expected approval-grant failure, got %#v", result)
	}
	if !strings.Contains(result.Error, "approval grant is required") {
		t.Fatalf("error = %q, want missing approval grant", result.Error)
	}

	after := testutil.ToFloat64(commandApprovalGrantRejectionsTotal.WithLabelValues(reason))
	if after != before+1 {
		t.Fatalf("approval grant rejection metric = %v, want %v", after, before+1)
	}
}

func TestCommandClient_executeCommand_BlocksPolicyDeniedCommand(t *testing.T) {
	t.Parallel()
	c := &CommandClient{}
	result := c.executeCommand(context.Background(), executeCommandPayload{
		RequestID: "r1",
		Command:   "rm -rf /",
		Timeout:   5,
	})
	if result.Success {
		t.Fatalf("expected blocked-command failure, got %#v", result)
	}
	if result.Error != "command blocked by policy" {
		t.Fatalf("error = %q, want %q", result.Error, "command blocked by policy")
	}
}
