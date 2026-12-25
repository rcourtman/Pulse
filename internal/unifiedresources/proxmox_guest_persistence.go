package unifiedresources

import (
	"database/sql"
	"errors"
	"log"
	"strings"
	"sync"

	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// Both keys are scoped by the resource type and provider instance. The slot
// records its first occupant, even after deletion. The UID records the ID
// originally assigned to that guest, even if its VMID changes later.
// Store only derived IDs, never names, network addresses or agent reports.
const proxmoxGuestHistorySchema = `
CREATE TABLE IF NOT EXISTS proxmox_guest_identity (
    binding TEXT PRIMARY KEY,
    owner TEXT NOT NULL
) WITHOUT ROWID;
`

// A store has one append-only history shared by its registry generations.
// A storeless adapter shares its own history across rebuilds. No live
// resources or operator decisions are retained here.
type proxmoxGuestHistory struct {
	mu   sync.Mutex
	db   *sql.DB
	pins map[string]string
}

func guestHistoryFor(store ResourceStore) *proxmoxGuestHistory {
	if !featurerelease.ProxmoxGuestHistory() {
		return nil
	}
	switch s := store.(type) {
	case *SQLiteResourceStore:
		s.guestHistory.mu.Lock()
		s.guestHistory.db = s.db
		s.guestHistory.mu.Unlock()
		return &s.guestHistory
	case *MemoryStore:
		return &s.guestHistory
	default:
		return &proxmoxGuestHistory{}
	}
}

func (h *proxmoxGuestHistory) load() error {
	if h.pins != nil {
		return nil
	}
	pins := make(map[string]string)
	if h.db != nil {
		rows, err := h.db.Query("SELECT binding, owner FROM proxmox_guest_identity")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				return err
			}
			pins[k] = v
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	h.pins = pins
	return nil
}

// Commit only first sightings, in a single transaction for the entire poll.
// Never publish tentative bindings to a later generation after a failed write.
type guestBindings struct {
	history *proxmoxGuestHistory
	tx      *sql.Tx
}

func (b *guestBindings) claim(key, owner string) (string, error) {
	h := b.history
	if v := h.pins[key]; v != "" {
		return v, nil
	}
	if h.db != nil {
		if b.tx == nil {
			tx, err := h.db.Begin()
			if err != nil {
				return "", err
			}
			b.tx = tx
		}
		res, err := b.tx.Exec("INSERT INTO proxmox_guest_identity(binding, owner) VALUES (?, ?) ON CONFLICT(binding) DO NOTHING", key, owner)
		if err != nil {
			return "", err
		}
		if n, err := res.RowsAffected(); err != nil {
			return "", err
		} else if n == 0 {
			// Another handle may have won the first observation since load.
			if err := b.tx.QueryRow("SELECT owner FROM proxmox_guest_identity WHERE binding = ?", key).Scan(&owner); err != nil {
				return "", err
			}
		}
	}
	h.pins[key] = owner
	return owner, nil
}

func (b *guestBindings) bind(rr *ResourceRegistry, slot, uid string) error {
	if slot == "" {
		return nil
	}
	// A rehydrated listing can predate the table. Only the next live
	// observation may persist its evidence, never the read projection.
	if b.history.pins["slot:"+slot] == "" {
		if prior := rr.resources[slot]; prior != nil && prior.Proxmox != nil {
			old := ProxmoxGuestUIDCanonicalID(prior.Type, prior.Proxmox.Instance, proxmoxGuestUID(prior))
			if old != "" {
				if err := b.assign(slot, old); err != nil {
					return err
				}
			}
		}
	}
	return b.assign(slot, uid)
}

func (b *guestBindings) assign(slot, uid string) error {
	if uid == "" {
		return nil
	}
	first, err := b.claim("slot:"+slot, uid)
	if err != nil {
		return err
	}
	id := slot
	if first != uid {
		id = uid
	}
	_, err = b.claim("uid:"+uid, id)
	return err
}

func (h *proxmoxGuestHistory) update(fn func(*guestBindings) error) error {
	if err := h.load(); err != nil {
		return err
	}
	batch := guestBindings{history: h}
	err := fn(&batch)
	if batch.tx != nil {
		if err == nil {
			err = batch.tx.Commit()
		} else {
			_ = batch.tx.Rollback()
		}
		if err != nil {
			h.pins = nil
		}
	}
	return err
}

func (rr *ResourceRegistry) prepareGuestIdentities(snapshot models.StateSnapshot) {
	h := rr.guestHistory
	if h == nil {
		return
	}
	rr.mu.RLock()
	defer rr.mu.RUnlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.update(func(b *guestBindings) error {
		bind := func(kind ResourceType, instance string, vmid int, uid string) error {
			if uid == "" {
				return nil
			}
			return b.bind(rr, ProxmoxGuestCanonicalID(kind, instance, vmid), ProxmoxGuestUIDCanonicalID(kind, instance, uid))
		}
		for i := range snapshot.VMs {
			g := &snapshot.VMs[i]
			if err := bind(ResourceTypeVM, g.Instance, g.VMID, g.GuestUID); err != nil {
				return err
			}
		}
		for i := range snapshot.Containers {
			g := &snapshot.Containers[i]
			if err := bind(ResourceTypeSystemContainer, g.Instance, g.VMID, g.GuestUID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("unifiedresources: cannot persist Proxmox guest identities: %v", err)
	}
}

// An observation without a UID in a previously identified slot represents
// neither a confirmed occupant nor a new one. Keep it out of the durable
// identity namespace, including when a link arrives after the next poll.
const unverifiedGuestPrefix = "proxmox-unverified-"

// ErrUnverifiedGuest is returned before a manual link can replace an exclusion.
var ErrUnverifiedGuest = errors.New("unverified Proxmox guest identity")

func unverifiedGuestLink(link ResourceLink) bool {
	return featurerelease.ProxmoxGuestHistory() && (strings.HasPrefix(CanonicalResourceID(link.ResourceA), unverifiedGuestPrefix) ||
		strings.HasPrefix(CanonicalResourceID(link.ResourceB), unverifiedGuestPrefix))
}

func (rr *ResourceRegistry) pinnedGuestIDLocked(r *Resource, slot string) string {
	h := rr.guestHistory
	p := r.Proxmox
	if h == nil || p == nil {
		return ""
	}
	if slot == "" {
		slot = ProxmoxGuestCanonicalID(r.Type, p.Instance, p.VMID)
	}
	if slot == "" {
		return ""
	}
	uid := ProxmoxGuestUIDCanonicalID(r.Type, p.Instance, proxmoxGuestUID(r))
	h.mu.Lock()
	defer h.mu.Unlock()
	if id := h.pins["uid:"+uid]; id != "" && h.pins["slot:"+slot] != "" {
		return id
	}
	if uid == "" && h.pins != nil && rr.resources[slot] == nil && h.pins["slot:"+slot] == "" {
		return ""
	}
	// Source records can also arrive outside the snapshot batch.
	if err := h.update(func(b *guestBindings) error {
		return b.bind(rr, slot, uid)
	}); err != nil {
		log.Printf("unifiedresources: cannot bind Proxmox guest: %v", err)
		if uid != "" {
			return uid
		}
	} else if uid != "" {
		return h.pins["uid:"+uid]
	} else if h.pins["slot:"+slot] == "" {
		return ""
	}
	// Earlier development builds used the bare hash as a linkable ID.
	// Never reuse it: it may still carry a retired agent's link.
	return unverifiedGuestPrefix + buildHashID(r.Type, "proxmox-unverified:"+slot)
}

func (rr *ResourceRegistry) seedGuestIdentityLocked(r *Resource) {
	if rr.guestHistory == nil {
		return
	}
	if r.Proxmox == nil || (r.Type != ResourceTypeVM && r.Type != ResourceTypeSystemContainer) {
		return
	}
	rr.recordProxmoxGuestUIDLocked(r)
}

func (rr *ResourceRegistry) recordGuestOccupantLocked(r *Resource) {
	if rr.guestHistory == nil {
		return
	}
	slot := proxmoxGuestSlot{r.Type, strings.TrimSpace(r.Proxmox.Instance), r.Proxmox.VMID}
	if slot.instance == "" || slot.vmid <= 0 {
		return
	}
	if rr.guestOccupants == nil {
		rr.guestOccupants = make(map[proxmoxGuestSlot]string)
	}
	rr.guestOccupants[slot] = r.ID
}

func (rr *ResourceRegistry) guestAtSlotLocked(kind ResourceType, instance string, vmid int) string {
	if rr.guestHistory == nil {
		return ProxmoxGuestCanonicalID(kind, instance, vmid)
	}
	id := rr.guestOccupants[proxmoxGuestSlot{kind, strings.TrimSpace(instance), vmid}]
	if r := rr.resources[id]; r != nil && r.Proxmox != nil && r.Proxmox.VMID == vmid {
		return id
	}
	return ""
}
