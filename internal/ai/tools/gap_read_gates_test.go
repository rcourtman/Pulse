package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gapAgents records what was sent to which agent and answers with a fixed result.
type gapAgents struct {
	connected []agentexec.ConnectedAgent
	result    agentexec.CommandResultPayload
	sent      []gapDispatch
}

type gapDispatch struct {
	agentID string
	agentexec.ExecuteCommandPayload
}

func (g *gapAgents) GetConnectedAgents() []agentexec.ConnectedAgent { return g.connected }

func (g *gapAgents) ExecuteCommand(_ context.Context, agentID string, cmd agentexec.ExecuteCommandPayload) (*agentexec.CommandResultPayload, error) {
	g.sent = append(g.sent, gapDispatch{agentID, cmd})
	result := g.result
	return &result, nil
}

func gapNodes() *gapAgents {
	return &gapAgents{connected: []agentexec.ConnectedAgent{
		{AgentID: "agent-pve1", Hostname: "pve1", Platform: "linux"},
		{AgentID: "agent-pve2", Hostname: "pve2", Platform: "linux"},
	}, result: agentexec.CommandResultPayload{Stdout: "ok"}}
}

func gapExecutor(agents *gapAgents) *PulseToolExecutor {
	return NewPulseToolExecutor(ExecutorConfig{
		AgentServer: agents,
		StateProvider: &mockStateProvider{state: models.StateSnapshot{
			Nodes: []models.Node{
				{ID: "node/pve1", Name: "pve1", Instance: "pve1", Status: "online"},
				{ID: "node/pve2", Name: "pve2", Instance: "pve2", Status: "online"},
			},
			Containers: []models.Container{{ID: "ct-141", VMID: 141, Name: "homepage", Node: "pve1", Instance: "pve1", Status: "running"}},
			VMs:        []models.VM{{ID: "vm-200", VMID: 200, Name: "mail", Node: "pve2", Instance: "pve2", Status: "running"}},
		}},
	})
}

func gapRead(t *testing.T, e *PulseToolExecutor, args map[string]interface{}) CallToolResult {
	t.Helper()
	result, err := e.ExecuteTool(context.Background(), "pulse_read", args)
	require.NoError(t, err)
	require.NotEmpty(t, result.Content)
	return result
}

// Guards against reading the hypervisor when the person was talking about a
// guest on it: the answer would describe the wrong machine.
func TestReadOnANodeIsRefusedWhileItsGuestIsBeingDiscussed(t *testing.T) {
	t.Setenv("PULSE_STRICT_RESOLUTION", "false")
	for _, tt := range []struct {
		name, guest, kind, target string
		discussed                 time.Duration // since the guest was last mentioned
		agent                     string        // where the read runs, "" when refused
	}{
		{"container just mentioned", "homepage", "system-container", "pve1", 0, ""},
		{"vm just mentioned", "mail", "vm", "pve2", 0, ""},
		{"guest of another node", "homepage", "system-container", "pve2", 0, "agent-pve2"},
		{"guest mentioned long ago", "homepage", "system-container", "pve1", RecentAccessWindow + time.Hour, "agent-pve1"},
		{"the guest itself", "homepage", "system-container", "homepage", 0, "agent-pve1"},
	} {
		for action, args := range map[string]map[string]interface{}{
			"exec": {"action": "exec", "command": "uptime"},
			"file": {"action": "file", "path": "/etc/hostname"},
		} {
			t.Run(tt.name+"/"+action, func(t *testing.T) {
				agents := gapNodes()
				e := gapExecutor(agents)
				guest := &mockResource{resourceID: "guest-id", kind: tt.kind}
				e.SetResolvedContext(&mockResolvedContext{
					aliases:      map[string]ResolvedResourceInfo{tt.guest: guest},
					resources:    map[string]ResolvedResourceInfo{"guest-id": guest},
					lastAccessed: map[string]time.Time{"guest-id": time.Now().Add(-tt.discussed)},
				})
				args["target_host"] = tt.target
				result := gapRead(t, e, args)
				if tt.agent == "" {
					assert.Empty(t, agents.sent, "a command ran on the node")
					assert.Contains(t, result.Content[0].Text, ErrCodeRoutingMismatch)
					assert.Contains(t, result.Content[0].Text, tt.guest)
					return
				}
				require.Len(t, agents.sent, 1, result.Content[0].Text)
				assert.Equal(t, tt.agent, agents.sent[0].agentID)
			})
		}
	}
}

// Guards against a command that changes something reaching a machine through
// the read tool, in any place the model can put one, even in autonomous mode.
func TestReadToolNeverSendsAWriteCommand(t *testing.T) {
	t.Setenv("PULSE_STRICT_RESOLUTION", "false")
	for _, command := range []string{
		"rm -rf /srv/data",
		"uptime; systemctl restart nginx",
		"uptime && reboot",
		"uptime\nreboot",
		"uptime & reboot",
		"cat /etc/hosts | xargs rm",
		"timeout 5 systemctl stop nginx",
		"cat $(reboot)",
		"uptime > /etc/motd",
		"sudo cat /etc/hosts",
		"docker exec web cat /etc/hosts",
	} {
		for _, container := range []string{"", "web"} {
			agents := gapNodes()
			e := gapExecutor(agents)
			e.SetControlLevel(ControlLevelAutonomous)
			result := gapRead(t, e, map[string]interface{}{
				"action": "exec", "command": command, "target_host": "pve1", "container": container,
			})
			assert.Empty(t, agents.sent, "%q was sent (container %q)", command, container)
			assert.True(t, result.IsError, command)
		}
	}
}

// gapRunShell runs a dispatched command the way an agent does, with docker and
// cat replaced by functions that print their arguments one per line.
func gapRunShell(t *testing.T, dir, command string) []string {
	t.Helper()
	const stubs = `show() { for a in "$@"; do printf '<%s>\n' "$a"; done; }
docker() { show docker "$@"; }
cat() { show cat "$@"; }
`
	cmd := exec.Command("sh", "-c", stubs+command)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

// Guards against a file name or container name breaking out of its quotes and
// running as a command on the host.
func TestFileReadKeepsPathsAndContainersInsideTheirQuotes(t *testing.T) {
	t.Setenv("PULSE_STRICT_RESOLUTION", "false")
	const path = `/srv/it's here; touch marker; $(touch marker) "x"`
	for container, want := range map[string][]string{
		"":                     {"<cat>", "<" + path + ">"},
		`web'; touch marker;'`: {"<docker>", "<exec>", `<web'; touch marker;'>`, "<cat>", "<" + path + ">"},
	} {
		agents := gapNodes()
		gapRead(t, gapExecutor(agents), map[string]interface{}{
			"action": "file", "path": path, "target_host": "pve1", "container": container,
		})
		dir := t.TempDir()
		for _, sent := range agents.sent {
			assert.Equal(t, want, gapRunShell(t, dir, sent.Command))
		}
		if container == "" {
			require.Len(t, agents.sent, 1)
		}
		_, err := os.Stat(filepath.Join(dir, "marker"))
		assert.True(t, os.IsNotExist(err), "text in a file or container name ran as a command")
	}
}

// Guards against a read meant for a Docker container running on its host: the
// whole command, pipes included, must run inside, as one argument.
func TestContainerReadRunsWhollyInsideTheContainer(t *testing.T) {
	t.Setenv("PULSE_STRICT_RESOLUTION", "false")
	const command = `cat /var/log/app.log | grep 'it is; fine'`
	agents := gapNodes()
	gapRead(t, gapExecutor(agents), map[string]interface{}{
		"action": "exec", "command": command, "target_host": "homepage", "container": "web",
	})
	require.Len(t, agents.sent, 1)
	sent := agents.sent[0]
	assert.Equal(t, "agent-pve1", sent.agentID)
	assert.Equal(t, "container", sent.TargetType)
	assert.Equal(t, "141", sent.TargetID, "the container's Docker host is guest 141, not the node")
	assert.Equal(t, []string{"<docker>", "<exec>", "<web>", "<sh>", "<-c>", "<" + command + ">"},
		gapRunShell(t, t.TempDir(), sent.Command))

	agents = gapNodes()
	result := gapRead(t, gapExecutor(agents), map[string]interface{}{
		"action": "exec", "command": "uptime", "target_host": "homepage", "container": "web; reboot",
	})
	assert.Empty(t, agents.sent)
	assert.True(t, result.IsError)
}
