package notifications

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rs/zerolog/log"
)

// pendingPerDestination is how many waiting rows a destination's worker takes
// at a time.
const pendingPerDestination = 20

// deliveryFlight is one send in progress. A receiver can hold a send for half a
// minute, so nothing that reports or resolves an alert waits for it. An alert
// that ends meanwhile is noted here and settled when the send returns, and its
// recovery waits only at the destination that is still being told about it.
type deliveryFlight struct {
	id          string // Row ID, or a private ID for a direct send.
	destination string
	epoch       string
	event       notificationEvent
	alerts      []*alerts.Alert
	done        chan struct{}
	ended       []endedDuringFlight
}

// endedDuringFlight repeats a cancellation that found its alert mid-send.
type endedDuringFlight struct {
	matches func(*alerts.Alert) bool
	settle  []func() error
}

func (f *deliveryFlight) carries(matches func(*alerts.Alert) bool) bool {
	for _, alert := range f.alerts {
		if alert != nil && matches(alert) {
			return true
		}
	}
	return false
}

// flightDestination identifies the receiver of queued work. It is the identity
// that delivery receipts use, so a recovery and the firing it follows agree.
// Work without a readable receiver is told apart by its saved configuration.
func flightDestination(queueType string, config []byte) string {
	if job, err := retainedDeliveryJob(queueType, config); err == nil {
		if key := notificationDeliveryDestinationKey(job); key != "" {
			return key
		}
	}
	base, _ := normalizeQueueType(queueType)
	return base + "\x00" + string(config)
}

// destinationWorkerKey names the worker that sends a row. Mail that waits for a
// replaced server must not hold up the new one.
func destinationWorkerKey(notif *QueuedNotification) string {
	key := flightDestination(notif.Type, notif.Config)
	if base, _ := normalizeQueueType(notif.Type); base == "email" {
		var config EmailConfig
		if json.Unmarshal(notif.Config, &config) == nil {
			key += "\x00" + strings.ToLower(strings.TrimSpace(config.SMTPHost)) + ":" + strconv.Itoa(config.SMTPPort)
		}
	}
	return key
}

// beginDelivery takes ownership of a row's attempt, or returns nil when another
// worker already has it.
func (nq *NotificationQueue) beginDelivery(notif *QueuedNotification) *deliveryFlight {
	_, event := normalizeQueueType(notif.Type)
	flight := &deliveryFlight{id: notif.ID, destination: flightDestination(notif.Type, notif.Config),
		epoch: queuedReceiptEpoch(notif), event: event, alerts: notif.Alerts, done: make(chan struct{})}
	nq.mu.Lock()
	defer nq.mu.Unlock()
	if _, owned := nq.processingNotifications[notif.ID]; owned {
		return nil
	}
	nq.registerFlightLocked(flight)
	return flight
}

// beginDirectDelivery registers a send that has no queue row.
func (nq *NotificationQueue) beginDirectDelivery(job notificationDeliveryJob) *deliveryFlight {
	flight := &deliveryFlight{id: "direct:" + uuid.NewString(), destination: notificationDeliveryDestinationKey(job),
		epoch: job.ReceiptEpoch, event: job.Event, alerts: job.Alerts, done: make(chan struct{})}
	nq.mu.Lock()
	nq.registerFlightLocked(flight)
	nq.mu.Unlock()
	return flight
}

func (nq *NotificationQueue) registerFlightLocked(flight *deliveryFlight) {
	if nq.processingNotifications == nil {
		nq.processingNotifications = make(map[string]*deliveryFlight)
	}
	nq.processingNotifications[flight.id] = flight
}

// noteEndedFlightsLocked leaves a cancellation with every send it cannot stop.
func (nq *NotificationQueue) noteEndedFlightsLocked(event notificationEvent, matches func(*alerts.Alert) bool, settle []func() error) {
	for _, flight := range nq.processingNotifications {
		if flight != nil && flight.event == event && flight.carries(matches) {
			flight.ended = append(flight.ended, endedDuringFlight{matches: matches, settle: settle})
		}
	}
}

// finishDelivery gives up ownership and then settles what ended during the
// send: a failed attempt is not repeated for an alert that is over, and a
// delivered one has its receipt closed. An alert that is active again by now
// keeps its message. Other sends in progress hold their own note. A recovery
// settles only the rows of this send: the cancellation already took the others
// that waited then, and one queued since says that the alert ended again.
func (nq *NotificationQueue) finishDelivery(flight *deliveryFlight) {
	nq.mu.Lock()
	ended := flight.ended
	flight.ended = nil
	var only map[string]bool
	if flight.event == eventResolved {
		only = make(map[string]bool)
	}
	// Quiet hours can move the attempt to a child row, so go by the flight.
	for id, owned := range nq.processingNotifications {
		if owned == flight {
			delete(nq.processingNotifications, id)
			if only != nil {
				only[id] = true
			}
		}
	}
	lifecycle := nq.occurrenceLifecycle
	nq.mu.Unlock()
	defer close(flight.done)

	for _, end := range ended {
		type occurrence struct {
			id    string
			start int64
		}
		over := make(map[occurrence]struct{})
		var ids []string
		for _, alert := range flight.alerts {
			if alert == nil || !end.matches(alert) {
				continue
			}
			if flight.event == eventAlert && lifecycle != nil && !alert.StartTime.IsZero() &&
				lifecycle(alert.ID, alert.StartTime).State == alerts.NotificationOccurrenceActive {
				continue
			}
			over[occurrence{alert.ID, alert.StartTime.UnixNano()}] = struct{}{}
			ids = append(ids, alert.ID)
		}
		if len(ids) == 0 {
			continue
		}
		if _, err := nq.cancelNotifications(ids, func(alert *alerts.Alert) bool {
			_, found := over[occurrence{alert.ID, alert.StartTime.UnixNano()}]
			return found
		}, flight.event, only, false, nil, end.settle...); err != nil {
			log.Error().Err(err).Str("id", flight.id).Msg("Failed to settle an alert that ended while its notification was being sent")
		}
	}
}

// waitForFirings waits until no send in progress still tells this job's
// destination about its alerts. Only then do the receipts say whether the
// destination is owed a recovery.
func (nq *NotificationQueue) waitForFirings(job notificationDeliveryJob) {
	for _, done := range nq.firingsInFlight(job) {
		<-done
	}
}

func (nq *NotificationQueue) firingsInFlight(job notificationDeliveryJob) []<-chan struct{} {
	destination := notificationDeliveryDestinationKey(job)
	occurs := func(alert *alerts.Alert) bool {
		for _, other := range job.Alerts {
			if other != nil && other.ID == alert.ID && other.StartTime.Equal(alert.StartTime) {
				return true
			}
		}
		return false
	}
	nq.mu.RLock()
	defer nq.mu.RUnlock()
	var waiting []<-chan struct{}
	for _, flight := range nq.processingNotifications {
		if flight != nil && flight.event == eventAlert && flight.destination == destination && flight.carries(occurs) {
			waiting = append(waiting, flight.done)
		}
	}
	return waiting
}

// A receipt remains live until the destination accepts its recovery.
// A second clear cannot bypass a retry or a send awaiting a reply.
// Take this snapshot before reading receipts. If delivery finishes in
// between, the next read sees the settled receipt or this ownership.
func (nq *NotificationQueue) recoveriesInProgress(jobs []notificationDeliveryJob) (map[notificationReceiptPin]bool, error) {
	seen := make(map[string]bool)
	ids := make([]string, 0)
	for _, job := range jobs {
		for _, alert := range job.Alerts {
			if alert != nil && !seen[alert.ID] {
				ids = append(ids, alert.ID)
				seen[alert.ID] = true
			}
		}
	}
	nq.mu.RLock()
	defer nq.mu.RUnlock()
	// Only exact matches can suppress a send. A damaged queue row must
	// never block unrelated alerts to the same receiver.
	pins, _, err := nq.recoveryPinsLocked(ids)
	for _, f := range nq.processingNotifications {
		if f == nil || f.event != eventResolved {
			continue
		}
		for _, a := range f.alerts {
			if a != nil {
				pins.exact[notificationReceiptPin{a.ID, a.StartTime.UnixNano(), f.destination, f.epoch}] = true
			}
		}
	}
	return pins.exact, err
}

// startDeliveries hands due rows to one worker per destination and returns
// without waiting for them. A worker sends one row at a time, so a receiver that
// hangs or fails delays only its own messages. The returned group covers the
// workers this call started.
func (nq *NotificationQueue) startDeliveries() *sync.WaitGroup {
	started := &sync.WaitGroup{}
	nq.mu.RLock()
	processorConfigured := nq.processor != nil
	nq.mu.RUnlock()
	if !processorConfigured || nq.stopping() || nq.paused.Load() {
		return started
	}
	// A durable acknowledgement permits local replay after a failed status
	// transition, including when the first deferral write failed as well. The
	// sweep leaves rows that a worker still owns alone.
	if err := nq.recoverAcknowledgedSending(); err != nil {
		log.Error().Err(err).Msg("Failed to recover acknowledged local settlement")
	}

	pending, err := nq.GetPending(pendingPerDestination)
	if err != nil {
		log.Error().
			Err(err).
			Str("component", "notification_queue").
			Str("action", "get_pending_batch").
			Int("batchLimit", pendingPerDestination).
			Msg("Failed to get pending notifications")
		return started
	}

	byDestination := make(map[string][]*QueuedNotification)
	for _, notif := range pending {
		key := destinationWorkerKey(notif)
		byDestination[key] = append(byDestination[key], notif)
	}
	for key, rows := range byDestination {
		if !nq.claimDestination(key) {
			continue
		}
		started.Add(1)
		nq.wg.Add(1)
		go func() {
			defer nq.wg.Done()
			defer started.Done()
			defer nq.releaseDestination(key)
			began, settled := time.Now(), false
			for _, notif := range recoveriesFirst(rows) {
				// With a slow receiver this list is soon out of date. Start
				// over, so that a new alert goes ahead of the repeats in it.
				if nq.stopping() || nq.paused.Load() || (time.Since(began) > time.Second && nq.moreWaiting(key)) {
					return
				}
				// An earlier send can take long enough for this row to have
				// been cancelled, regrouped or postponed.
				current, err := nq.reloadPending(notif.ID)
				if err != nil {
					log.Error().Err(err).Str("id", notif.ID).Msg("Failed to reload a waiting notification")
					continue
				}
				if current != nil {
					nq.processNotification(current)
					if nq.destinationRateLimited(key) {
						return
					}
					left, err := nq.reloadPending(notif.ID)
					settled = settled || (err == nil && left == nil)
				}
			}
			if settled && len(rows) >= pendingPerDestination {
				nq.wake() // More rows may be waiting behind a full batch.
			}
		}()
	}
	return started
}

func (nq *NotificationQueue) claimDestination(key string) bool {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	// Check the wait and claim the worker under the same lock. Another
	// worker may have received a 429 after this batch loaded its rows.
	if nq.destinationRateLimitedNoLock(key) {
		return false
	}
	if _, busy := nq.busyDestinations[key]; busy {
		nq.busyDestinations[key] = true
		return false
	}
	if nq.busyDestinations == nil {
		nq.busyDestinations = make(map[string]bool)
	}
	nq.busyDestinations[key] = false
	return true
}

func (nq *NotificationQueue) moreWaiting(key string) bool {
	nq.mu.RLock()
	defer nq.mu.RUnlock()
	return nq.busyDestinations[key]
}

func (nq *NotificationQueue) releaseDestination(key string) {
	nq.mu.Lock()
	more := nq.busyDestinations[key]
	delete(nq.busyDestinations, key)
	nq.mu.Unlock()
	if more {
		nq.wake()
	}
}

// recoveriesFirst moves a recovery ahead of a firing of the same alert. The end
// of quiet hours can release both together, and the recovery must not arrive
// last. Everything else keeps its order.
func recoveriesFirst(rows []*QueuedNotification) []*QueuedNotification {
	ordered := make([]*QueuedNotification, 0, len(rows))
	placed := make(map[string]bool, len(rows))
	for i, notif := range rows {
		if placed[notif.ID] {
			continue
		}
		if _, event := normalizeQueueType(notif.Type); event == eventAlert {
			ids := make(map[string]bool)
			for _, id := range alertIdentifiersFromAlerts(notif.Alerts) {
				ids[id] = true
			}
			for _, later := range rows[i+1:] {
				if _, event := normalizeQueueType(later.Type); event != eventResolved || placed[later.ID] {
					continue
				}
				for _, id := range alertIdentifiersFromAlerts(later.Alerts) {
					if ids[id] {
						ordered = append(ordered, later)
						placed[later.ID] = true
						break
					}
				}
			}
		}
		ordered = append(ordered, notif)
		placed[notif.ID] = true
	}
	return ordered
}
