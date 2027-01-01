package monitoring

import (
	"context"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/pbs"
)

// A collection budget belongs to a single runtime/client binding. Spending
// that budget may publish earlier accepted reads, but ending the binding may
// not. Cancellation retains the admission until the worker has really left.
type pbsBackupPoll struct {
	ctx    context.Context
	cancel context.CancelFunc
	client *pbs.Client
	done   chan struct{}
	work   uint64
	// Set by the worker when the datastores could not be listed, so that no
	// backup was read.
	unread bool
	// Set by the worker when it read backups, but not all it can get: a part of
	// the server did not answer, or groups found no room. A refused part does not count: asking again soon changes nothing.
	partial bool
}

type pbsBackupPollContextKey struct{}

// Compute the rejection reason under the same locks as the claim so callers
// can log the observed decision without holding either lock during log I/O.
func (m *Monitor) beginPBSBackupPoll(instance string, client *pbs.Client, last, next time.Time) (*pbsBackupPoll, string) {
	m.pbsBackupPublicationMu.RLock()
	defer m.pbsBackupPublicationMu.RUnlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case client == nil || m.pbsClients[instance] != client:
		return nil, "PBS client is no longer current"
	case m.pbsBackupPollers[instance] != nil:
		return nil, "a backup scan is already in progress"
	case !m.lastPBSBackupPoll[instance].Equal(last):
		return nil, "backup polling schedule changed"
	}
	parent := m.runtimeCtx
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		return nil, "monitoring runtime has stopped"
	}
	ctx, cancel := context.WithCancel(parent)
	owner := &pbsBackupPoll{ctx: ctx, cancel: cancel, client: client, done: make(chan struct{})}
	owner.work = m.pollWorkProgress().beginPBSBackupScan(time.Now())
	if m.pbsBackupPollers == nil {
		m.pbsBackupPollers = make(map[string]*pbsBackupPoll)
	}
	if m.lastPBSBackupPoll == nil {
		m.lastPBSBackupPoll = make(map[string]time.Time)
	}
	m.pbsBackupPollers[instance] = owner
	m.lastPBSBackupPoll[instance] = next
	return owner, ""
}

func (m *Monitor) finishPBSBackupPoll(instance string, owner *pbsBackupPoll) {
	// An outage while a scan was due must not postpone the next one by a whole
	// configured interval, which can be a day.
	var interval, retry time.Duration
	if owner.unread || owner.partial {
		if interval = m.backupPollingIntervalSetting(); interval > 0 {
			retry = m.backupPollCyclePeriod()
		}
	}
	m.mu.Lock()
	if owner.partial && m.pbsBackupPollers[instance] == owner {
		// The rest of the server is read again too, so a part that stays away
		// for long is tried less and less often.
		if m.pbsBackupPartialScans == nil {
			m.pbsBackupPartialScans = make(map[string]int)
		}
		for range m.pbsBackupPartialScans[instance] {
			if retry *= 2; retry >= interval {
				break
			}
		}
		m.pbsBackupPartialScans[instance]++
	} else if !owner.unread {
		delete(m.pbsBackupPartialScans, instance)
	}
	earlier := max(0, interval-retry)
	if m.pbsBackupPollers[instance] == owner {
		delete(m.pbsBackupPollers, instance)
		if owner.ctx.Err() == nil && m.pbsClients[instance] == owner.client {
			// A settings save can remove the cadence timestamp to request a
			// catch-up scan. The old claim must not postpone that scan.
			if _, scheduled := m.lastPBSBackupPoll[instance]; scheduled {
				m.lastPBSBackupPoll[instance] = time.Now().Add(-earlier)
			}
		} else {
			delete(m.lastPBSBackupPoll, instance)
		}
	}
	m.mu.Unlock()
	owner.cancel()
	// Replacement or cancellation fences publication but does not show that
	// the old worker has drained. Clear only this owner's marker here.
	m.pollWorkProgress().finishPBSBackupScan(owner.work)
	close(owner.done)
}

// Called with the publication writer and m.mu held. An old worker cannot
// publish into, or release, a later binding's claim even if its read returns late.
func (m *Monitor) cancelPBSBackupPollLocked(instance string) {
	if owner := m.pbsBackupPollers[instance]; owner != nil {
		owner.cancel()
		delete(m.pbsBackupPollers, instance)
	}
	delete(m.lastPBSBackupPoll, instance)
	delete(m.pbsBackupPartialScans, instance)
	delete(m.pbsBackupGroupLimits, instance)
}

func (m *Monitor) replacePBSClient(instance string, client *pbs.Client) {
	m.pbsBackupPublicationMu.Lock()
	defer m.pbsBackupPublicationMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cancelPBSBackupPollLocked(instance)
	// A same-name server must independently read its own snapshots, never
	// borrow the former client's still-fresh count/time cache.
	delete(m.pbsBackupCacheReads, instance)
	if m.pbsClients == nil {
		m.pbsClients = make(map[string]*pbs.Client)
	}
	if client == nil {
		delete(m.pbsClients, instance)
	} else {
		m.pbsClients[instance] = client
	}
}

// Hold only across local publication, never a provider read. WithoutCancel
// retains the owner value, so an expired child cannot erase the runtime fence.
func (m *Monitor) beginPBSBackupPublication(ctx context.Context, instance string) (func(), bool) {
	if ctx.Err() != nil {
		return nil, false
	}
	owner, _ := ctx.Value(pbsBackupPollContextKey{}).(*pbsBackupPoll)
	if owner == nil {
		return func() {}, true // focused collectors retain caller cancellation
	}
	m.pbsBackupPublicationMu.RLock()
	m.mu.RLock()
	current := ctx.Err() == nil && owner.ctx.Err() == nil && m.pbsBackupPollers[instance] == owner && m.pbsClients[instance] == owner.client
	m.mu.RUnlock()
	if !current {
		m.pbsBackupPublicationMu.RUnlock()
		return nil, false
	}
	return m.pbsBackupPublicationMu.RUnlock, true
}
