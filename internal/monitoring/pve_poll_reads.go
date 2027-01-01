package monitoring

import (
	"context"
	stderrors "errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// pvePollReads collects the reads that failed during one Proxmox poll whose
// connection worked, so the connection can say why some readings are old. It
// also remembers the nodes that did not answer, so that later reads of the same
// poll do not wait for them again while the other nodes' readings get old.
type pvePollReads struct {
	mu     sync.Mutex
	err    error
	silent map[string]struct{}
	// stuckGuests holds, by node, the guests whose status read got no answer.
	stuckGuests map[string]map[int]struct{}
}

type pvePollReadsContextKey struct{}

func withPVEPollReads(ctx context.Context) (context.Context, *pvePollReads) {
	reads := &pvePollReads{}
	return context.WithValue(ctx, pvePollReadsContextKey{}, reads), reads
}

// notePVEReadFailure records a failed read, unless the poll was withdrawn.
func notePVEReadFailure(ctx context.Context, operation, instance, node string, err error) {
	reads, _ := ctx.Value(pvePollReadsContextKey{}).(*pvePollReads)
	if reads == nil || err == nil || stderrors.Is(ctx.Err(), context.Canceled) {
		return
	}
	reads.mu.Lock()
	defer reads.mu.Unlock()
	failure := errors.NewMonitorError(errors.ErrorTypeAPI, operation, instance, err).WithNode(node)
	reads.err = stderrors.Join(reads.err, stderrors.New(withProxmoxReason(failure.Error(), err)))
}

// ProxmoxReasonMarker separates a shown poll error from the words Proxmox used
// for it. Those words may quote any status or credential problem, for example
// of a backup server, so they must not decide what the error is.
const ProxmoxReasonMarker = " - Proxmox said: "

// withProxmoxReason adds Proxmox's own reason to an error text for display.
func withProxmoxReason(message string, err error) string {
	reason := proxmox.APIErrorReason(err)
	if reason == "" {
		return message
	}
	return strings.TrimSuffix(strings.TrimSuffix(message, `{"data":null}`), ": ") + ProxmoxReasonMarker + reason
}

func (r *pvePollReads) failure() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// markPVENodeSilent records that a node left a read of this poll unanswered.
func markPVENodeSilent(ctx context.Context, node string) {
	reads, _ := ctx.Value(pvePollReadsContextKey{}).(*pvePollReads)
	if reads == nil {
		return
	}
	reads.mu.Lock()
	defer reads.mu.Unlock()
	if reads.silent == nil {
		reads.silent = make(map[string]struct{})
	}
	reads.silent[node] = struct{}{}
}

// notePVEGuestStatusFailure notices a node that got stuck after its own status
// was read. One guest can hang by itself; two on the same node point to the node.
func notePVEGuestStatusFailure(ctx context.Context, node string, vmid int, err error) {
	reads, _ := ctx.Value(pvePollReadsContextKey{}).(*pvePollReads)
	// Running out of this guest's own time says nothing about the node.
	if reads == nil || ctx.Err() != nil || !pveNodeDidNotAnswer(err) {
		return
	}
	reads.mu.Lock()
	if reads.stuckGuests == nil {
		reads.stuckGuests = make(map[string]map[int]struct{})
	}
	if reads.stuckGuests[node] == nil {
		reads.stuckGuests[node] = make(map[int]struct{})
	}
	reads.stuckGuests[node][vmid] = struct{}{}
	stuck := len(reads.stuckGuests[node]) >= 2
	reads.mu.Unlock()
	if stuck {
		markPVENodeSilent(ctx, node)
	}
}

func pveNodeSilent(ctx context.Context, node string) bool {
	reads, _ := ctx.Value(pvePollReadsContextKey{}).(*pvePollReads)
	if reads == nil {
		return false
	}
	reads.mu.Lock()
	defer reads.mu.Unlock()
	_, silent := reads.silent[node]
	return silent
}

var errPVENodeSilent = stderrors.New("the node already left another request of this poll unanswered")

// readPVENodeGuestList reads one node's own guest list. The VM lists of all
// nodes are read before the container lists, so a node that hangs may neither
// use up the poll nor be waited for twice.
func readPVENodeGuestList[T any](ctx context.Context, node string, read func(context.Context, string) ([]T, error)) ([]T, error) {
	if pveNodeSilent(ctx, node) {
		return nil, errPVENodeSilent
	}
	listCtx, cancel := context.WithTimeout(ctx, pveNodeDetailTimeout)
	defer cancel()
	rows, err := read(listCtx, node)
	if err != nil && pveNodeDidNotAnswer(err) {
		markPVENodeSilent(ctx, node)
	}
	return rows, err
}

// pveGuestDetailContext is the context for reading one guest's detail. For a
// guest on a silent node it has already expired, as it does for every guest
// once the detail budget is used up: the cluster's own row is still published
// and the detail read last is kept.
func pveGuestDetailContext(ctx context.Context, node string) (context.Context, context.CancelFunc) {
	if !pveNodeSilent(ctx, node) {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, time.Now())
}

// pveNodeDidNotAnswer tells a node that kept Pulse or the cluster waiting from
// one that answered with a refusal.
func pveNodeDidNotAnswer(err error) bool {
	if _, known := proxmox.APIErrorStatus(err); known {
		return pveForwardingTimedOut(err)
	}
	return isStorageQueryTimeoutError(err)
}

// pveForwardingTimedOut reports a timeout met on the way to the node. 596 is
// what a cluster member reports when the node it forwarded the request to did
// not complete it.
func pveForwardingTimedOut(err error) bool {
	status, known := proxmox.APIErrorStatus(err)
	return known && (status == 596 || status == http.StatusGatewayTimeout)
}

var errPVEGuestsHidden = stderrors.New("Proxmox leaves out every guest because this login does not hold the VM.Audit privilege")

// pveGuestsHidden explains an empty guest listing that Proxmox answered
// successfully after leaving out what this login may not see.
func pveGuestsHidden(ctx context.Context, client PVEClientInterface) error {
	checker, ok := client.(interface {
		CanListGuests(context.Context) (bool, error)
	})
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if allowed, err := checker.CanListGuests(ctx); err != nil || allowed {
		return nil // No evidence that anything was left out.
	}
	return errPVEGuestsHidden
}
