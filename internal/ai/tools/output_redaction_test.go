package tools

import (
	"context"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// redactionAgent answers every command on pve1 with a fixed result.
type redactionAgent agentexec.CommandResultPayload

func (redactionAgent) GetConnectedAgents() []agentexec.ConnectedAgent {
	return []agentexec.ConnectedAgent{{AgentID: "agent-pve1", Hostname: "pve1", Platform: "linux"}}
}

func (a redactionAgent) ExecuteCommand(context.Context, string, agentexec.ExecuteCommandPayload) (*agentexec.CommandResultPayload, error) {
	result := agentexec.CommandResultPayload(a)
	return &result, nil
}

type redactionAppLogs string

func (g redactionAppLogs) ReadLogs(context.Context, AppContainerReadRequest) (*AppContainerReadResult, error) {
	return &AppContainerReadResult{Name: "nextcloud", Output: string(g)}, nil
}

// Every log and file tool masks its output.
func TestSecretsInLogsAndFailedReadsAreRedacted(t *testing.T) {
	t.Setenv("PULSE_STRICT_RESOLUTION", "false")
	const text = "starting up\nDB_PASSWORD=hunter2\nready"
	check := func(t *testing.T, result CallToolResult, err error) {
		t.Helper()
		require.NoError(t, err)
		require.NotEmpty(t, result.Content)
		assert.NotContains(t, result.Content[0].Text, "hunter2")
		assert.Contains(t, result.Content[0].Text, "starting up", "the rest of the text must stay readable")
	}
	for name, output := range map[string]agentexec.CommandResultPayload{
		"succeeded":        {Stdout: text},
		"failed on stdout": {Stdout: text, ExitCode: 1},
		"failed on stderr": {Stderr: text, ExitCode: 1},
	} {
		t.Run("pod logs "+name, func(t *testing.T) {
			e := newConfiguredKubernetesExecutor(models.StateSnapshot{
				KubernetesClusters: []models.KubernetesCluster{{ID: "c1", Name: "cluster-1", AgentID: "agent-pve1"}},
			}, func(cfg *ExecutorConfig) { cfg.AgentServer = redactionAgent(output) })
			result, err := e.ExecuteTool(context.Background(), "pulse_kubernetes", map[string]interface{}{
				"type": "logs", "cluster": "cluster-1", "pod": "web",
			})
			check(t, result, err)
		})
		for _, action := range []string{"exec", "file"} {
			t.Run(action+" "+name, func(t *testing.T) {
				e := NewPulseToolExecutor(ExecutorConfig{
					AgentServer: redactionAgent(output),
					StateProvider: &mockStateProvider{state: models.StateSnapshot{
						Nodes: []models.Node{{ID: "node/pve1", Name: "pve1", Instance: "pve1", Status: "online"}},
					}},
				})
				result, err := e.ExecuteTool(context.Background(), "pulse_read", map[string]interface{}{
					"action": action, "command": "cat /srv/app.log", "path": "/srv/app.log", "target_host": "pve1",
				})
				check(t, result, err)
			})
		}
	}

	t.Run("truenas app logs", func(t *testing.T) {
		app := &mockResource{resourceID: "app-1", kind: "app-container", adapter: "truenas", providerUID: "nextcloud", targetHost: "nas"}
		e := NewPulseToolExecutor(ExecutorConfig{
			AppContainerReadProvider: redactionAppLogs(text),
		})
		e.SetResolvedContext(&mockResolvedContext{aliases: map[string]ResolvedResourceInfo{"nextcloud": app}})
		result, err := e.ExecuteTool(context.Background(), "pulse_read", map[string]interface{}{
			"action": "logs", "resource_id": "nextcloud",
		})
		check(t, result, err)
	})
}
