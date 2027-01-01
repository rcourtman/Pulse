package tools

import (
	"context"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// policyAgentServer refuses commands the way agentexec.Server does: a command
// the default policy does not auto-approve never reaches the agent.
type policyAgentServer struct {
	results map[string]agentexec.CommandResultPayload
	sent    []string
}

func (s *policyAgentServer) GetConnectedAgents() []agentexec.ConnectedAgent {
	return []agentexec.ConnectedAgent{{AgentID: "agent1", Hostname: "node1", Platform: "linux"}}
}

func (s *policyAgentServer) ExecuteCommand(_ context.Context, _ string, cmd agentexec.ExecuteCommandPayload) (*agentexec.CommandResultPayload, error) {
	if agentexec.DefaultPolicy().EvaluateForTarget(cmd.Command, cmd.TargetType) != agentexec.PolicyAllow {
		return nil, agentexec.ErrCommandRequiresApproval
	}
	s.sent = append(s.sent, cmd.Command)
	result := s.results[cmd.Command]
	return &result, nil
}

func TestPulseReadBuildsCommandsTheAgentPolicyApproves(t *testing.T) {
	t.Setenv("PULSE_STRICT_RESOLUTION", "false")
	for _, tc := range []struct {
		name    string
		args    map[string]interface{}
		command string
		result  agentexec.CommandResultPayload
		want    []string
		absent  []string
	}{
		{
			name:    "find",
			args:    map[string]interface{}{"action": "find", "pattern": "/var/log/*.log"},
			command: "find /var/log -maxdepth 3 -name '*.log' -type f",
			result:  agentexec.CommandResultPayload{ExitCode: 1, Stdout: "/var/log/dpkg.log\n", Stderr: "find: '/var/log/private': Permission denied\n"},
			want:    []string{"/var/log/dpkg.log", "could not read 1 path"},
			absent:  []string{"exited with code"},
		},
		{
			name:    "find with a directory and a name",
			args:    map[string]interface{}{"action": "find", "path": "/srv/my files", "pattern": "*.yml"},
			command: "find /'srv/my files' -maxdepth 3 -name '*.yml' -type f",
			result:  agentexec.CommandResultPayload{Stdout: "/srv/my files/a.yml\n"},
			want:    []string{"/srv/my files/a.yml"},
		},
		{
			name:    "journal with grep",
			args:    map[string]interface{}{"action": "logs", "source": "journal", "unit": "nginx", "grep": "error"},
			command: "journalctl -u 'nginx' -n 100 --no-pager",
			result:  agentexec.CommandResultPayload{Stdout: "started\nAn ERROR here\n"},
			want:    []string{"An ERROR here"},
			absent:  []string{"started"},
		},
		{
			name:    "docker logs with grep",
			args:    map[string]interface{}{"action": "logs", "container": "web", "grep": "error|warn"},
			command: "docker logs --tail 100 'web'",
			result:  agentexec.CommandResultPayload{Stdout: "ready\nwarning: slow\n", Stderr: "error: lost\n"},
			want:    []string{"warning: slow", "error: lost"},
			absent:  []string{"ready"},
		},
		{
			name:    "grep that matches nothing",
			args:    map[string]interface{}{"action": "logs", "container": "web", "grep": "panic("},
			command: "docker logs --tail 100 'web'",
			result:  agentexec.CommandResultPayload{Stdout: "ready\nserving\n"},
			want:    []string{"No lines matched", "2 lines"},
		},
		{
			name:    "docker container list",
			args:    map[string]interface{}{"action": "logs", "source": "docker", "grep": "web"},
			command: "docker ps --format '{{.Names}}\t{{.Status}}'",
			result:  agentexec.CommandResultPayload{Stdout: "web\tUp 5h\ndb\tUp 5h\n"},
			want:    []string{"web\tUp 5h"},
			absent:  []string{"db"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := &policyAgentServer{results: map[string]agentexec.CommandResultPayload{tc.command: tc.result}}
			exec := NewPulseToolExecutor(ExecutorConfig{AgentServer: server})
			tc.args["target_host"] = "node1"
			result, err := exec.ExecuteTool(context.Background(), "pulse_read", tc.args)
			require.NoError(t, err)
			require.NotEmpty(t, result.Content)
			text := result.Content[0].Text
			assert.False(t, result.IsError, text)
			assert.Equal(t, []string{tc.command}, server.sent, text)
			for _, want := range tc.want {
				assert.Contains(t, text, want)
			}
			for _, absent := range tc.absent {
				assert.NotContains(t, text, absent)
			}
		})
	}
}
