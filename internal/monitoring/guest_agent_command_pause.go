package monitoring

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

const (
	guestAgentCommandFSInfo  = "get-fsinfo"
	guestAgentCommandNetwork = "network-get-interfaces"
	guestAgentCommandOSInfo  = "get-osinfo"
	guestAgentCommandInfo    = "info"

	// The guard already holds a guest for a minute after one uncertain command.
	// A second in a row means the command itself does not finish on this guest.
	guestAgentCommandUncertainLimit = 2
	guestAgentCommandUncertainTTL   = 5 * time.Minute
)

// errGuestAgentCommandPaused says this one command was held back. It sent
// nothing, so it is neither a failed command nor a pause of the guest's others.
var errGuestAgentCommandPaused = fmt.Errorf("%w: this command keeps timing out on this guest", errGuestAgentCallNotStarted)

// guestAgentCommandUncertainty counts a command's uncertain completions in a
// row. Guarded by rrdCacheMu.
type guestAgentCommandUncertainty struct {
	count int
	last  time.Time
}

type guestAgentUncertainCommands map[string]guestAgentCommandUncertainty

// callGuestAgentCommand sends one guest agent command unless it keeps leaving
// its completion uncertain on this guest. Polls send commands in a fixed order
// and each uncertain one pauses the guest's whole agent for a minute, so without
// this a slow command would go first after every pause and the ones behind it
// would never run. It only ever sends less: every command still passes the
// shared guard, and the guard's pause is unchanged.
func (m *Monitor) callGuestAgentCommand(ctx context.Context, instanceName, node string, vmid int, command string, timeout time.Duration, fn func(context.Context) (interface{}, error)) (interface{}, error) {
	key := guestMemoryCacheKey(instanceName, node, vmid)
	m.rrdCacheMu.RLock()
	state := m.guestAgentUncertain[key][command]
	m.rrdCacheMu.RUnlock()
	if state.count >= guestAgentCommandUncertainLimit && time.Since(state.last) < guestAgentCommandUncertainTTL {
		return nil, errGuestAgentCommandPaused
	}

	result, err := m.retryGuestAgentCall(ctx, timeout, m.guestAgentRetries, fn)
	switch {
	case guestAgentReadLeftCompletionUncertain(err):
		// A poll that ran out of time says nothing about this command.
		if ctx.Err() == nil {
			m.noteGuestAgentUncertain(key, command, time.Now())
		}
	case errors.Is(err, proxmox.ErrGuestAgentDeferred), errors.Is(err, errGuestAgentCallNotStarted), ctx.Err() != nil:
		// Nothing was sent, or its outcome is unknown.
	default:
		m.rrdCacheMu.Lock()
		delete(m.guestAgentUncertain[key], command)
		m.rrdCacheMu.Unlock()
	}
	return result, err
}

func (m *Monitor) noteGuestAgentUncertain(key, command string, now time.Time) {
	m.rrdCacheMu.Lock()
	defer m.rrdCacheMu.Unlock()
	if m.guestAgentUncertain == nil {
		m.guestAgentUncertain = make(map[string]guestAgentUncertainCommands)
	}
	commands := m.guestAgentUncertain[key]
	if commands == nil {
		commands = make(guestAgentUncertainCommands)
		m.guestAgentUncertain[key] = commands
	}
	commands[command] = guestAgentCommandUncertainty{count: commands[command].count + 1, last: now}
}

// cleanupGuestAgentUncertainLocked forgets guests that are no longer polled.
// maxAge must exceed guestAgentCommandUncertainTTL so it never shortens a hold.
func (m *Monitor) cleanupGuestAgentUncertainLocked(now time.Time, maxAge time.Duration) {
	for key, commands := range m.guestAgentUncertain {
		for command, state := range commands {
			if now.Sub(state.last) > maxAge {
				delete(commands, command)
			}
		}
		if len(commands) == 0 {
			delete(m.guestAgentUncertain, key)
		}
	}
}
