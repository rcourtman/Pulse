package monitoring

import (
	"testing"

	agentsdocker "github.com/rcourtman/pulse-go-rewrite/pkg/agents/docker"
)

func TestDockerOOMMarkIsDroppedWhenTheContainerEndedForAnotherReason(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		exit        int
		want        bool
	}{
		{"killed for memory", "exited", 137, true},
		{"failed after a worker was killed", "exited", 1, true},
		{"finished cleanly", "exited", 0, false},
		{"stopped by someone", "exited", 143, false},
		{"restarting after a clean exit", "restarting", 0, false},
		{"still running after a worker was killed", "running", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			killed := true
			got := dockerOOMKilledFromReport(agentsdocker.Container{State: tc.state, ExitCode: tc.exit, OOMKilled: &killed})
			if got == nil || *got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
	if got := dockerOOMKilledFromReport(agentsdocker.Container{State: "exited"}); got != nil {
		t.Fatalf("an unread mark became %v", *got)
	}
}
