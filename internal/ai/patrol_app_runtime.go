package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const (
	patrolAppSampleInterval = time.Minute
	// patrolAppSilence is how long an app that was connected may stay
	// unreachable before that is the problem to report.
	patrolAppSilence = 5 * time.Minute
	// patrolAppRejectedPause spaces out sign-ins that failed. qBittorrent bans an
	// address that keeps trying.
	patrolAppRejectedPause = time.Hour
	patrolAppCheckTimeout  = 25 * time.Second
	// patrolAppParallelReads bounds the memory that answers can take together.
	patrolAppParallelReads = 8
)

// patrolAppRuntime reads connected apps in the background, so that a slow app
// never holds up the other watches.
type patrolAppRuntime struct {
	mu     sync.Mutex
	states map[string]*patrolAppState
	// reading holds one entry for each read under way.
	reading chan struct{}
	// synchronous makes a read finish before sample returns, for tests.
	synchronous bool
}

type patrolAppState struct {
	connection PatrolAppConnection
	client     *patrolAppClient
	busy       bool
	nextRead   time.Time
	readAt     time.Time
	report     patrolAppReport
	err        *PatrolAppError
	silentFrom time.Time
	movedAt    time.Time
}

func newPatrolAppRuntime() *patrolAppRuntime {
	return &patrolAppRuntime{states: make(map[string]*patrolAppState), reading: make(chan struct{}, patrolAppParallelReads)}
}

// latest returns what is known about an app and starts a new read when due.
func (r *patrolAppRuntime) latest(connection PatrolAppConnection, now time.Time) patrolAppState {
	key := canonicalPatrolScopeToken(connection.ResourceID)
	r.mu.Lock()
	state := r.states[key]
	if state == nil || state.connection != connection {
		if state != nil && !state.busy {
			go state.client.close()
		}
		state = &patrolAppState{connection: connection, client: newPatrolAppClient(connection)}
		r.states[key] = state
	}
	due := !state.busy && !patrolStillWaits(now, state.nextRead, patrolAppRejectedPause)
	if due {
		state.busy = true
		state.nextRead = now.Add(patrolAppSampleInterval - 5*time.Second)
	}
	r.mu.Unlock()
	if due {
		if r.synchronous {
			r.read(state, now)
		} else {
			go r.read(state, now)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return *state
}

// start continues with the client and reading that proved a new connection, so
// that its watches have an answer at once.
func (r *patrolAppRuntime) start(connection PatrolAppConnection, client *patrolAppClient, report patrolAppReport, now time.Time) {
	r.forget(connection.ResourceID)
	state := &patrolAppState{connection: connection, client: client, nextRead: now.Add(patrolAppSampleInterval - 5*time.Second)}
	state.record(report, nil, now)
	r.mu.Lock()
	r.states[canonicalPatrolScopeToken(connection.ResourceID)] = state
	r.mu.Unlock()
}

func (r *patrolAppRuntime) read(state *patrolAppState, now time.Time) {
	r.reading <- struct{}{}
	defer func() { <-r.reading }()
	ctx, cancel := context.WithTimeout(context.Background(), patrolAppCheckTimeout)
	defer cancel()
	report, err := state.client.read(ctx)

	r.mu.Lock()
	replaced := r.states[canonicalPatrolScopeToken(state.connection.ResourceID)] != state
	state.record(report, err, now)
	r.mu.Unlock()
	if replaced {
		state.client.close()
	}
}

func (s *patrolAppState) record(report patrolAppReport, err error, now time.Time) {
	s.busy = false
	previous := s.report
	first := s.readAt.IsZero() || s.movedAt.IsZero()
	s.readAt = now
	s.err = nil
	if err != nil {
		var known *PatrolAppError
		if !errors.As(err, &known) {
			known = &PatrolAppError{Code: PatrolAppUnexpected, Message: "Patrol could not read the app."}
		}
		s.err = known
		switch known.Code {
		case PatrolAppUnreachable:
			if s.silentFrom.IsZero() {
				s.silentFrom = now
			}
		case PatrolAppRejected:
			s.nextRead = now.Add(patrolAppRejectedPause)
		}
		return
	}
	if !s.silentFrom.IsZero() {
		// Nothing could move while the app was off.
		s.movedAt = s.movedAt.Add(now.Sub(s.silentFrom))
	}
	s.silentFrom = time.Time{}
	s.report = report
	if first || len(report.waiting) == 0 || patrolDownloadsMoved(previous.waiting, report.waiting) {
		s.movedAt = now
	}
}

// patrolDownloadsMoved is true when anything that was waiting has got further,
// finished or changed state. Something new joining the queue is not progress.
func patrolDownloadsMoved(before, after map[string]float64) bool {
	if len(before) == 0 {
		return true
	}
	for key, left := range before {
		if now, waiting := after[key]; !waiting || now < left {
			return true
		}
	}
	return false
}

func (r *patrolAppRuntime) forget(resourceID string) {
	key := canonicalPatrolScopeToken(resourceID)
	r.mu.Lock()
	state := r.states[key]
	delete(r.states, key)
	idle := state != nil && !state.busy
	r.mu.Unlock()
	// A read that is under way closes its own client when it ends.
	if idle {
		go state.client.close()
	}
}

func (r *patrolAppRuntime) closeAll() {
	r.mu.Lock()
	idle := make([]*patrolAppState, 0, len(r.states))
	for _, state := range r.states {
		if !state.busy {
			idle = append(idle, state)
		}
	}
	r.states = make(map[string]*patrolAppState)
	r.mu.Unlock()
	for _, state := range idle {
		go state.client.close()
	}
}

func (s PatrolWatchSpec) readsApp() bool {
	return s.Kind == PatrolWatchDownloads || s.Kind == PatrolWatchSeeding || s.Kind == PatrolWatchBlocking
}

// patrolAppNamesFor lists the apps that can answer a watch, for a sentence.
func patrolAppNamesFor(kind PatrolWatchKind) string {
	names := make([]string, 0, 2)
	for _, app := range patrolAppKinds {
		if app.watch == kind {
			names = append(names, app.Name)
		}
	}
	return strings.Join(names, " or ")
}

// appConnectionFor returns the connection a watch reads, or what is missing.
func (p *PatrolService) appConnectionFor(resourceID string, spec PatrolWatchSpec) (PatrolAppConnection, string) {
	connection, found := p.GetAppStore().Get(resourceID)
	if kind, _ := patrolAppKindOf(connection.App); !found || kind.watch != spec.Kind {
		return PatrolAppConnection{}, "Connect " + patrolAppNamesFor(spec.Kind) + " here first, so Patrol can ask it."
	}
	return connection, ""
}

func (p *PatrolService) sampleApp(resource unifiedresources.Resource, spec PatrolWatchSpec, now time.Time) patrolWatchSample {
	connection, gap := p.appConnectionFor(resource.ID, spec)
	if gap != "" {
		return patrolWatchSample{state: PatrolWatchUnknown, summary: gap}
	}
	kind, _ := patrolAppKindOf(connection.App)
	tripped := func(title, summary string) patrolWatchSample {
		return patrolWatchSample{
			state: PatrolWatchTripped, summary: summary,
			title: title, description: summary,
		}
	}
	state := p.appRuntime.latest(connection, now)
	switch {
	case state.readAt.IsZero():
		return patrolWatchSample{state: PatrolWatchChecking, summary: "First check is running."}
	case state.err != nil && state.err.Code == PatrolAppUnreachable:
		if now.Sub(state.silentFrom) < patrolAppSilence {
			return patrolWatchSample{state: PatrolWatchChecking, summary: state.err.Message + " Trying again before telling you."}
		}
		return tripped(kind.Name+" is not answering", state.err.Message)
	case state.err != nil:
		return patrolWatchSample{state: PatrolWatchUnknown, summary: state.err.Message}
	case now.Sub(state.readAt) > patrolWatchMaxReadingAge:
		return patrolWatchSample{state: PatrolWatchUnknown, summary: "Patrol has had no answer from " + kind.Name + " for " + formatPatrolWatchAge(now.Sub(state.readAt)) + "."}
	case state.report.trouble != "":
		return tripped(strings.TrimSuffix(state.report.trouble, "."), state.report.trouble)
	}
	if spec.Kind == PatrolWatchDownloads && len(state.report.waiting) > 0 {
		if still := now.Sub(state.movedAt); still >= time.Duration(spec.Hours)*time.Hour {
			count := len(state.report.waiting)
			waiting := fmt.Sprintf("%d downloads are", count)
			if count == 1 {
				waiting = "1 download is"
			}
			return tripped(kind.Name+" downloads have stopped",
				fmt.Sprintf("%s waiting and nothing has moved for %s.", waiting, formatPatrolWatchHours(spec.Hours)))
		}
	}
	return patrolWatchSample{state: PatrolWatchOK, summary: state.report.summary}
}

// PatrolAppView is what a resource's app connection looks like to a person. It
// never includes the secret.
type PatrolAppView struct {
	Apps       []PatrolAppKind       `json:"apps"`
	Connection *PatrolAppPublicState `json:"connection,omitempty"`
	// SuggestedApp and SuggestedURL are guesses from the resource's name, image
	// and address, for the person to check.
	SuggestedApp PatrolApp `json:"suggested_app,omitempty"`
	SuggestedURL string    `json:"suggested_url,omitempty"`
}

type PatrolAppPublicState struct {
	App         PatrolApp `json:"app"`
	URL         string    `json:"url"`
	Username    string    `json:"username,omitempty"`
	HasSecret   bool      `json:"has_secret"`
	Fingerprint string    `json:"fingerprint,omitempty"`
}

func (p *PatrolService) AppView(resourceID string) (PatrolAppView, bool) {
	resources := p.watchResources()
	resource, found := resources[canonicalPatrolScopeToken(resourceID)]
	if !found {
		return PatrolAppView{}, false
	}
	var host unifiedresources.Resource
	if resource.ParentID != nil {
		host = resources[canonicalPatrolScopeToken(*resource.ParentID)]
	}
	view := PatrolAppView{Apps: PatrolAppKinds()}
	view.SuggestedApp, view.SuggestedURL = suggestPatrolApp(resource, host)
	if connection, connected := p.GetAppStore().Get(resource.ID); connected {
		view.Connection = &PatrolAppPublicState{
			App: connection.App, URL: connection.URL, Username: connection.Username,
			HasSecret: connection.Secret != "", Fingerprint: connection.Fingerprint,
		}
	}
	return view, true
}

// PatrolAppInput is a connection to try. A nil Secret keeps the stored one, but
// only for the same app at the same address and user.
type PatrolAppInput struct {
	ResourceID  string
	App         PatrolApp
	URL         string
	Username    string
	Secret      *string
	Fingerprint string
}

// ConnectApp reads the app once with the given details and saves them only when
// that worked.
func (p *PatrolService) ConnectApp(ctx context.Context, input PatrolAppInput, now time.Time) error {
	invalid := func(message string) error { return &PatrolAppError{Code: PatrolAppInvalid, Message: message} }
	kind, known := patrolAppKindOf(input.App)
	if !known {
		return invalid("Choose an app.")
	}
	store := p.GetAppStore()
	if store == nil {
		return errors.New("patrol app storage is unavailable")
	}
	resource, found := p.watchResources()[canonicalPatrolScopeToken(input.ResourceID)]
	if !found {
		return invalid("Pulse can't see that resource.")
	}
	address, err := normalizePatrolAppURL(input.URL)
	if err != nil {
		return err
	}
	if input.App == PatrolAppPihole {
		address = piholeAddress(address)
	}
	connection := PatrolAppConnection{
		ResourceID: resource.ID, App: input.App, URL: address,
		Fingerprint: strings.ToLower(strings.TrimSpace(input.Fingerprint)), UpdatedAt: now.UTC(),
		OutboundPolicy: securityutil.ConnectionOutboundPolicyForContext(ctx),
	}
	if kind.NeedsUsername {
		connection.Username = strings.TrimSpace(input.Username)
	}
	if input.Secret != nil {
		connection.Secret = strings.TrimSpace(*input.Secret)
	} else if stored, exists := store.Get(resource.ID); exists && stored.App == connection.App && stored.URL == connection.URL && stored.Username == connection.Username {
		connection.Secret = stored.Secret
	} else if exists && stored.Secret != "" {
		// Otherwise a changed address would be sent a secret meant for another.
		return invalid("Enter the " + strings.ToLower(kind.SecretLabel) + " again, because the details changed.")
	}
	if len(connection.Secret) > 1024 || len(connection.Username) > 256 || strings.ContainsAny(connection.Secret, "\r\n") {
		return invalid("That " + strings.ToLower(kind.SecretLabel) + " is not valid.")
	}

	ctx, cancel := context.WithTimeout(ctx, patrolAppCheckTimeout)
	defer cancel()
	client := newPatrolAppClient(connection)
	report, err := client.read(ctx)
	if err != nil {
		client.close()
		return err
	}
	if connection.App == PatrolAppPihole && client.answersDNS(ctx) {
		connection.AnswersDNS = true
		client.connection.AnswersDNS = true
		if checked, err := client.read(ctx); err == nil {
			report = checked
		}
	}
	if err := store.Save(connection); err != nil {
		client.close()
		return err
	}
	p.rememberContainers(resource.ID)
	saved, _ := store.Get(resource.ID)
	p.appRuntime.start(saved, client, report, now)
	return nil
}

func (p *PatrolService) DisconnectApp(resourceID string) error {
	if err := p.GetAppStore().Delete(resourceID); err != nil {
		return err
	}
	p.appRuntime.forget(resourceID)
	return nil
}

// SetAppStore attaches the encrypted store of app connections.
func (p *PatrolService) SetAppStore(store *PatrolAppStore) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.appStore = store
}

func (p *PatrolService) GetAppStore() *PatrolAppStore {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.appStore
}
