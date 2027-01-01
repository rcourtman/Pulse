package monitoring

import (
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/require"
)

// withWallClockMoved returns a time read at the same moment as at, by a wall
// clock that differs by whole seconds. Nothing in package time can make one,
// so this edits the seconds field next to the monotonic reading.
func withWallClockMoved(t *testing.T, at time.Time, by time.Duration) time.Time {
	t.Helper()
	moved := at
	*(*uint64)(unsafe.Pointer(&moved)) += uint64(by/time.Second) << 30
	if moved.Sub(at) != 0 || moved.Round(0).Sub(at.Round(0)) != by {
		t.Fatalf("the layout of time.Time changed: %v moved by %v is %v", at, by, moved)
	}
	return moved
}

// A board without a clock battery starts where its clock stopped, and jumps
// ahead once the time is set over the network.
func TestMonitorPushAvailabilityWaitsAfterAStartWithASlowClock(t *testing.T) {
	now := time.Now()
	install, target := newPushTestInstall(t), dailyPushTarget(1)
	m := install.start(now.Add(-50 * time.Hour))
	install.save(m, target)
	m.RecordAvailabilityPushPing(target, AvailabilityPushEventSuccess, "", nil, now.Add(-49*time.Hour))

	started := withWallClockMoved(t, now, -48*time.Hour)
	m = install.start(started)
	m.evaluatePushAvailabilityTarget(target, now.Add(time.Minute))
	require.False(t, pushIncidentOpen(m, target, now.Add(time.Minute)), "jobs get five minutes to report after a start")
	m.evaluatePushAvailabilityTarget(target, now.Add(6*time.Minute))
	require.True(t, pushIncidentOpen(m, target, now.Add(6*time.Minute)))
}

// A ping that came just before the clock was set back lies in the future.
func TestMonitorPushAvailabilityIsLateAfterTheClockIsSetBack(t *testing.T) {
	now := time.Now()
	install, target := newPushTestInstall(t), dailyPushTarget(1)
	m := install.start(now.Add(-time.Hour))
	install.save(m, target)
	m.RecordAvailabilityPushPing(target, AvailabilityPushEventSuccess, "", nil, now.Add(10*24*time.Hour))

	m.evaluatePushAvailabilityTarget(target, now)
	require.False(t, pushIncidentOpen(m, target, now))
	late := now.Add(50 * time.Hour)
	m.evaluatePushAvailabilityTarget(target, late)
	require.True(t, pushIncidentOpen(m, target, late))

	// After a start it is the clock that may be behind, and the ping right.
	m.RecordAvailabilityPushPing(target, AvailabilityPushEventSuccess, "", nil, now.Add(6*time.Hour))
	m = install.start(now)
	m.evaluatePushAvailabilityTarget(target, now.Add(time.Minute))
	require.True(t, m.availabilityPushStates[target.ID].LastPingAt.Equal(now.Add(6*time.Hour)))
}
