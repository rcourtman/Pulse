package hostagent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rs/zerolog"
)

// collectorTypedActions is the typed containment a collector with commands
// enabled owns. It exists so that collector can start a stopped Proxmox guest
// and install this host's package updates the same way the action runner does:
// fixed commands in a transient systemd unit, with a durable receipt. The unit
// is bound to the collector's own service and reports through the collector's
// own state directory. validateCollectorTypedActionInvocation is the
// collector's catalog.
//
// Nothing runs until prepare has passed once in this process. prepare stops
// this collector's stale units, so it must never run while one of them could
// be in flight, and the ready flag is what guarantees that. The agent replaces
// its command client when commands are switched or its identity changes, so
// every client of one state directory shares one of these
// (sharedCollectorTypedActions): a new client must not prepare again while an
// old client's start is still finishing.
type collectorTypedActions struct {
	stateDir string
	logger   zerolog.Logger
	prepare  func(context.Context, typedActionSupervisor) (string, error)
	run      func(context.Context, typedActionSupervisor, []string, typedActionCatalog, string, ...string) typedActionCommandResult
	// wait is how long a registration waits for a preparation. Containment
	// waits for systemd without a limit of its own, and the command session
	// must not wait with it: everything else the session carries still works.
	wait time.Duration
	// hasGuests says whether this host is a Proxmox node. Elsewhere the agent
	// says nothing about starting guests.
	hasGuests func() bool
	// timeout bounds one preparation.
	timeout time.Duration
	// retry is how long after a preparation that ran out of time the next one
	// starts. Zero leaves it to the next registration.
	retry time.Duration

	mu          sync.Mutex
	ready       bool
	unavailable string
	preparing   chan struct{}
	loggedCause string
}

const (
	collectorTypedActionPrepareTimeout = 30 * time.Second
	collectorTypedActionPrepareWait    = 5 * time.Second
	collectorTypedActionPrepareRetry   = 2 * time.Minute
)

var (
	collectorTypedActionsMu     sync.Mutex
	collectorTypedActionsShared = map[string]*collectorTypedActions{}
)

// sharedCollectorTypedActions is this process's one containment for a state
// directory. Readiness outlives any single command client.
func sharedCollectorTypedActions(stateDir string, logger zerolog.Logger) *collectorTypedActions {
	stateDir = strings.TrimSpace(stateDir)
	collectorTypedActionsMu.Lock()
	defer collectorTypedActionsMu.Unlock()
	if shared := collectorTypedActionsShared[stateDir]; shared != nil {
		return shared
	}
	shared := newCollectorTypedActions(stateDir, logger)
	collectorTypedActionsShared[stateDir] = shared
	return shared
}

// errCollectorTypedActionsNotApplicable is the answer on a host that is not a
// Proxmox node and has no APT. There is nothing to run there, so the agent
// reports nothing and logs nothing.
var errCollectorTypedActionsNotApplicable = errors.New("this host is not a Proxmox node and does not use APT")

func newCollectorTypedActions(stateDir string, logger zerolog.Logger) *collectorTypedActions {
	return &collectorTypedActions{
		stateDir:  strings.TrimSpace(stateDir),
		logger:    logger,
		prepare:   prepareCollectorTypedActions,
		run:       runTypedActionCommandUnder,
		wait:      collectorTypedActionPrepareWait,
		timeout:   collectorTypedActionPrepareTimeout,
		retry:     collectorTypedActionPrepareRetry,
		hasGuests: func() bool { return collectorTypedActionHasProxmox() },
	}
}

func (c *collectorTypedActions) supervisor() typedActionSupervisor {
	stateDir := c.stateDir
	return typedActionSupervisor{
		serviceUnit: typedActionCollectorServiceUnit,
		unitPrefix:  typedActionCollectorUnitPrefix,
		stateDir:    func() (string, error) { return stateDir, nil },
		allow:       validateCollectorTypedActionInvocation,
	}
}

// ensure reports whether typed containment is ready, preparing it if this
// process has not yet done so. One preparation runs at a time. A failed one is
// tried again on the next call, which is the next registration, and one that ran
// out of time also by itself a little later. A preparation
// that outlasts the wait keeps going in the background and the caller
// registers without guest start. A later registration does not wait for it
// again: it reads what the preparation has found so far. The command client
// notices when the answer changes after it registered and restates it on the
// live session, so Pulse is not left with a stale answer and nothing running
// on the session is interrupted.
func (c *collectorTypedActions) ensure(ctx context.Context) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	if c.ready {
		c.mu.Unlock()
		return true
	}
	if c.prepare == nil {
		c.unavailable = agentexec.ProxmoxGuestStartUnavailableContainment
		c.mu.Unlock()
		return false
	}
	done := c.preparing
	started := done == nil
	if started {
		done = make(chan struct{})
		c.preparing = done
		go c.runPrepare(done)
	}
	c.mu.Unlock()

	if started {
		wait := c.wait
		if wait <= 0 {
			wait = collectorTypedActionPrepareWait
		}
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-done:
		case <-ctx.Done():
		case <-timer.C:
			c.logger.Warn().Dur("waited", wait).
				Msg("Typed action containment is still being prepared. This session registers without the actions that need it")
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ready && c.preparing != nil && c.unavailable == "" {
		c.unavailable = agentexec.ProxmoxGuestStartUnavailableContainment
	}
	return c.ready
}

func (c *collectorTypedActions) runPrepare(done chan struct{}) {
	prepareCtx, cancel := context.WithTimeout(context.Background(), c.timeout)
	reason, err := c.prepare(prepareCtx, c.supervisor())
	timedOut := err != nil && prepareCtx.Err() != nil
	cancel()

	c.mu.Lock()
	switch {
	case err == nil:
		c.ready, c.unavailable = true, ""
	case errors.Is(err, errCollectorTypedActionsNotApplicable):
		c.unavailable = ""
	default:
		if reason = agentexec.NormalizeProxmoxGuestStartUnavailable(reason); reason == "" {
			reason = agentexec.ProxmoxGuestStartUnavailableContainment
		}
		c.unavailable = reason
	}
	ready, unavailable := c.ready, c.unavailable
	// The same cause is logged once, not at every reconnect.
	cause := ""
	if err != nil && unavailable != "" {
		cause = unavailable + ": " + err.Error()
	}
	logCause := cause != "" && cause != c.loggedCause
	c.loggedCause = cause
	c.preparing = nil
	c.mu.Unlock()
	close(done)
	if timedOut && c.retry > 0 {
		// A busy machine is not one that can't. Waiting for the next
		// registration could take as long as the connection holds.
		time.AfterFunc(c.retry, c.prepareAgain)
	}

	switch {
	case ready:
		c.logger.Info().Msg("Typed action containment is ready: this Pulse agent can run the reviewed actions that need it")
	case logCause:
		c.logger.Warn().Err(err).Str("reason", unavailable).
			Msg("This Pulse agent cannot start Proxmox guests or install package updates: typed action containment is not available")
	}
}

// prepareAgain starts another preparation, unless one runs or has succeeded.
func (c *collectorTypedActions) prepareAgain() {
	c.mu.Lock()
	if c.ready || c.preparing != nil {
		c.mu.Unlock()
		return
	}
	done := make(chan struct{})
	c.preparing = done
	c.mu.Unlock()
	c.runPrepare(done)
}

func (c *collectorTypedActions) isReady() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ready
}

// registration is what the collector tells Pulse when it registers: the
// protocol version when it can start guests, or the closed reason it cannot.
func (c *collectorTypedActions) registration() (version int, unavailable string) {
	if c == nil || !c.hasGuests() {
		return 0, ""
	}
	ready, unavailable := c.state()
	if ready {
		return agentexec.ProxmoxGuestStartProtocolVersion, ""
	}
	return 0, unavailable
}

func (c *collectorTypedActions) state() (ready bool, unavailable string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ready, c.unavailable
}

// runPackageCommand is the package manager's runner on a collector.
func (c *collectorTypedActions) runPackageCommand(ctx context.Context, env []string, name string, args ...string) packageUpdateCommandResult {
	return packageCommandResult(c.runCommand(ctx, env, typedActionCatalogPackage, name, args...))
}

func (c *collectorTypedActions) runCommand(ctx context.Context, env []string, catalog typedActionCatalog, name string, args ...string) typedActionCommandResult {
	if !c.isReady() || c.run == nil {
		return typedActionCommandResult{exitCode: -1, err: errTypedActionContainmentUnavailable}
	}
	return c.run(ctx, c.supervisor(), env, catalog, name, args...)
}
