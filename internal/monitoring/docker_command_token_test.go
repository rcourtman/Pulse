package monitoring

import (
	"errors"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// An agent that comes back with a replacement token while a command is queued
// receives commands for the record its new token reports to, and may finish
// them. Its earlier token no longer can.
func TestDockerCommandAckFollowsTokenReplacement(t *testing.T) {
	monitor := newTestMonitor(t)
	base := time.Now().UTC()
	oldToken := &config.APITokenRecord{ID: "token-old", CreatedAt: base.Add(-24 * time.Hour)}
	oldHost, err := monitor.ApplyDockerReport(supersedeTestReport("agent-1", "6.1.0", base), oldToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := monitor.QueueDockerCheckUpdatesCommand(oldHost.ID); err != nil {
		t.Fatal(err)
	}

	newToken := &config.APITokenRecord{ID: "token-new", CreatedAt: base.Add(time.Hour)}
	host, err := monitor.ApplyDockerReport(supersedeTestReport("agent-1", "6.1.0", base.Add(time.Hour)), newToken)
	if err != nil {
		t.Fatal(err)
	}
	if host.TokenID != newToken.ID || host.ID == oldHost.ID {
		t.Fatalf("host after replacement: id %q, token %q", host.ID, host.TokenID)
	}
	command, err := monitor.QueueDockerCheckUpdatesCommand(host.ID)
	if err != nil {
		t.Fatalf("the replaced token's command blocks the agent: %v", err)
	}
	if _, delivered := monitor.FetchDockerCommandForHost(host.ID); delivered == nil {
		t.Fatal("command was not delivered")
	}

	_, _, _, err = monitor.AcknowledgeDockerHostCommandWithToken(command.ID, host.ID, DockerCommandStatusCompleted, "", oldToken.ID)
	if !errors.Is(err, ErrDockerCommandTokenMismatch) {
		t.Fatalf("old token: %v", err)
	}
	// The agent keeps naming itself by its own ID, not by the record's new one.
	_, resolved, _, err := monitor.AcknowledgeDockerHostCommandWithToken(command.ID, "agent-1", DockerCommandStatusCompleted, "", newToken.ID)
	if err != nil || resolved != host.ID {
		t.Fatalf("new token: host %q, %v", resolved, err)
	}
}
