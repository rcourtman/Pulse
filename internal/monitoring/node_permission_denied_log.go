package monitoring

import (
	"net/http"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
)

// A token scoped to some members of a cluster still sees every member in
// /nodes, and each member it cannot read answers the per-node status and disk
// reads with 403 on every cycle. Without a limit that is one warning per node
// per poll, which buries every other warning in the log (#2756). The first
// denial for a node and read still warns; repeats within the interval are
// logged at debug. A successful read re-arms the warning, so a permission
// removed later is reported straight away.
const nodePermissionDeniedWarnInterval = time.Hour

type nodePermissionDeniedKey struct {
	instance, node, read string
}

type nodePermissionDeniedLog struct {
	mu     sync.Mutex
	warned map[nodePermissionDeniedKey]time.Time
}

// nodeReadPermissionDenied reports whether err is Proxmox's own 403 for the
// request. A status quoted in a response body is not denial evidence.
func nodeReadPermissionDenied(err error) bool {
	status, known := proxmox.APIErrorStatus(err)
	return known && status == http.StatusForbidden
}

// warnDue reports whether a denial of read on node should be logged at warn
// level, and records it if so.
func (l *nodePermissionDeniedLog) warnDue(instance, node, read string, now time.Time) bool {
	key := nodePermissionDeniedKey{instance: instance, node: node, read: read}
	l.mu.Lock()
	defer l.mu.Unlock()
	if last, ok := l.warned[key]; ok && !last.After(now) && now.Sub(last) < nodePermissionDeniedWarnInterval {
		return false
	}
	if l.warned == nil {
		l.warned = make(map[nodePermissionDeniedKey]time.Time)
	}
	// Entries for removed nodes or instances expire here rather than
	// accumulate; warnings are rare, so the sweep is too.
	for other, last := range l.warned {
		if now.Sub(last) >= nodePermissionDeniedWarnInterval || last.After(now) {
			delete(l.warned, other)
		}
	}
	l.warned[key] = now
	return true
}

// readSucceeded re-arms the warning for a node's read.
func (l *nodePermissionDeniedLog) readSucceeded(instance, node, read string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.warned) == 0 {
		return
	}
	delete(l.warned, nodePermissionDeniedKey{instance: instance, node: node, read: read})
}
