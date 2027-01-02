package tools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Guards against a log read that never ends: journalctl -xef and friends
// follow the log just as -f does, so the Assistant would sit waiting on it.
func TestFollowFlagCombinedWithOtherOptionsIsRefused(t *testing.T) {
	t.Setenv("PULSE_STRICT_RESOLUTION", "false")
	send := func(command string) int {
		agents := gapNodes()
		_, err := gapExecutor(agents).ExecuteTool(context.Background(), "pulse_read", map[string]interface{}{
			"action": "exec", "command": command, "target_host": "pve1",
		})
		assert.NoError(t, err)
		return len(agents.sent)
	}
	for _, command := range []string{
		"journalctl -xef",
		"journalctl -ef -u nginx",
		"journalctl -kf",
		"journalctl -xfu nginx",
		"docker logs -tf web",
		"kubectl logs -pf web",
		"tail -qf /var/log/syslog",
		"tail -vF /var/log/syslog",
		"dmesg -Tw",
	} {
		assert.Zero(t, send(command), "%q follows forever and was sent", command)
	}
	// Reads that end by themselves still run, also when a value contains f.
	for _, command := range []string{
		"journalctl -xe",
		"journalctl -ufail2ban",
		"journalctl -xeu firewalld",
		"journalctl -xefn 50",
		"journalctl -xf --since '5 min ago'",
		"timeout 5s journalctl -xef",
		"docker logs --tail 50 -tf web",
		"docker logs -t web",
		"tail -n 50 -qf /var/log/syslog",
		"tail -qn50 /var/log/syslog",
		"dmesg -Tx",
	} {
		assert.Equal(t, 1, send(command), "%q ends by itself but was refused", command)
	}
}
