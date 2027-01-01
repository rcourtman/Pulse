package monitoring

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/truenas"
)

// A deadline without a monotonic reading is compared by wall clock, so a clock
// set back by a day stopped TrueNAS polling for a day.
func TestTrueNASNextPollIgnoresSystemClockChanges(t *testing.T) {
	now := time.Now()
	for name, err := range map[string]error{"success": nil, "failure": errors.New("offline")} {
		t.Run(name, func(t *testing.T) {
			instance := config.TrueNASInstance{ID: "nas", Host: "nas.invalid", Enabled: true}
			poller := NewTrueNASPoller(nil, 0, nil)
			poller.configsByOrg["default"] = map[string]config.TrueNASInstance{instance.ID: instance}
			poller.providersByOrg["default"] = map[string]*truenas.Provider{
				instance.ID: truenas.NewLiveProviderForConnection(trueNASPollMetricFetcher(
					func(context.Context) (*truenas.FixtureSnapshot, error) {
						return &truenas.FixtureSnapshot{CollectedAt: now}, err
					}), instance.ID),
			}
			poller.pollAll(context.Background())

			next := poller.statusByOrg["default"][instance.ID].nextPollAt
			if !next.After(now) {
				t.Fatalf("next poll = %v, want a later time than %v", next, now)
			}
			if next == next.Round(0) {
				t.Error("the next poll is scheduled by wall clock")
			}
			poll := poller.ConnectionSummaries("default", []config.TrueNASInstance{instance})[instance.ID].Poll
			if poll == nil || poll.LastAttemptAt == nil || poll.LastAttemptAt.Location() != time.UTC {
				t.Errorf("last attempt must still be reported in UTC: %+v", poll)
			}
		})
	}
}
