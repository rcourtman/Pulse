package alerts

import (
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// ZFS keeps its error counts until somebody clears them, so a damaged pool
// usually reports the same count at every poll. The hourly cleanup used to take
// that for an alert nothing checked any more: once a day it closed the alert
// and the next poll sent it again as a new one.
func TestZFSPoolWithAnUnchangedErrorCountStaysOneAlert(t *testing.T) {
	for name, later := range map[string]int64{"same count": 3, "lower count": 2} {
		t.Run(name, func(t *testing.T) {
			inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
				report := func(errors int64) {
					m.CheckStorage(models.Storage{
						ID: "lab-pve1-tank", Name: "tank", Node: "pve1", Instance: "lab", Type: "zfspool", Status: "available",
						ZFSPool: &models.ZFSPool{Name: "tank", State: "ONLINE", DetailsRead: true, ChecksumErrors: errors},
					})
				}
				report(3)
				resourceGapDayPasses(m)
				report(later)
				m.cleanupStaleMaps()
				report(later)
				const alert = "zfs-pool-errors warning lab-pve1-tank/zfs-pool:tank"
				fired, resolved := inbox.take()
				expectResourceGap(t, "sent in a day", fired, alert)
				expectResourceGap(t, "resolved while the errors are still there", resolved)

				report(0)
				_, resolved = inbox.take()
				expectResourceGap(t, "resolved once cleared", resolved, alert)
			})
		})
	}
}

// Damaged files were found, and later replies name the pool without its error
// log. That is no recovery, so the alert may not end as unchecked either.
func TestZFSDamageAlertOutlastsADayOfPartialReplies(t *testing.T) {
	inResourceGapBubble(t, func(t *testing.T, m *Manager, inbox *resourceGapInbox) {
		report := func(damaged int64, read bool) {
			m.CheckStorage(models.Storage{
				ID: "lab-pve1-tank", Name: "tank", Node: "pve1", Instance: "lab", Type: "zfspool", Status: "available",
				ZFSPool: &models.ZFSPool{Name: "tank", State: "ONLINE", DetailsRead: true, DataErrors: damaged, DataErrorsRead: read},
			})
		}
		report(2, true)
		resourceGapDayPasses(m)
		report(0, false)
		m.cleanupStaleMaps()
		fired, resolved := inbox.take()
		if len(fired) != 1 || len(resolved) != 0 {
			t.Fatalf("fired = %v, resolved = %v, want one alert that stays open", fired, resolved)
		}
		report(0, true)
		if _, resolved = inbox.take(); len(resolved) != 1 {
			t.Fatalf("resolved = %v, want one once the log reads clean", resolved)
		}
	})
}
