package monitoring

import (
	"context"
	stderrors "errors"
	"net/http"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring/errors"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// pvePollReads collects the reads that failed during one Proxmox poll whose
// connection worked, so the connection can say why some readings are old.
type pvePollReads struct {
	mu  sync.Mutex
	err error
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
	reads.err = stderrors.Join(reads.err, errors.NewMonitorError(errors.ErrorTypeAPI, operation, instance, err).WithNode(node))
}

func (r *pvePollReads) failure() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// pveNodeDidNotAnswer tells a node that kept Pulse or the cluster waiting from
// one that answered with a refusal. 596 is what a cluster member reports when
// the node it forwarded the request to did not complete it.
func pveNodeDidNotAnswer(err error) bool {
	if status, known := proxmox.APIErrorStatus(err); known {
		return status == 596 || status == http.StatusGatewayTimeout
	}
	return isStorageQueryTimeoutError(err)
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
