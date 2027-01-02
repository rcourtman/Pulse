package notifications

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	"github.com/rcourtman/pulse-go-rewrite/internal/utils"
	pdb "github.com/rcourtman/pulse-go-rewrite/pkg/db"
	"github.com/rs/zerolog/log"
	_ "modernc.org/sqlite"
)

// ErrNotificationDeliverySkipped distinguishes a policy cancellation from a
// successful provider delivery. Queue processors must not report skips as nil.
var ErrNotificationDeliverySkipped = errors.New("notification delivery disabled")

// errNotificationDeliveryPaused means that delivery as a whole is off. The queue
// keeps the row for when it is on again; for every other caller it is a skip.
var errNotificationDeliveryPaused = fmt.Errorf("delivery is turned off: %w", ErrNotificationDeliverySkipped)

// defaultQueueMaxAttempts is the default number of delivery attempts
// before a notification is moved to the dead-letter queue. With the
// progressive retry schedule (1s, 2s, 4s, 30s, 2m, 5m, 10m, 15m; 60s
// floor from attempt 3 for rate-limited destinations) eight attempts
// recover momentary blips within seconds while spanning ~33 minutes for
// brief ISP, DNS, SMTP, or webhook outages without dead-lettering alerts.
const defaultQueueMaxAttempts = 8

const (
	notificationAuditAlertIdentifiersColumn       = "alert_identifiers"
	legacyNotificationAuditAlertIdentifiersColumn = "alert_ids"
	notificationOperationalLinksColumn            = "operational_links"
	notificationFailureClassColumn                = "failure_class"
	notificationConnectionIssueColumn             = "connection_issue"
	notificationEmailRefusalColumn                = "email_refusal"
	notificationAuditDestinationColumn            = "destination_id"
	notificationQueueDirName                      = "notifications"
	notificationQueueFileName                     = "notification_queue.db"
	autoReplayDLQWindow                           = 24 * time.Hour
	autoReplayDLQBatchLimit                       = 25
	autoReplayDLQCooldown                         = 5 * time.Minute
)

// NotificationQueueStatus represents the status of a queued notification
type NotificationQueueStatus string

const (
	QueueStatusPending   NotificationQueueStatus = "pending"
	QueueStatusSending   NotificationQueueStatus = "sending"
	QueueStatusSent      NotificationQueueStatus = "sent"
	QueueStatusFailed    NotificationQueueStatus = "failed"
	QueueStatusDLQ       NotificationQueueStatus = "dlq"
	QueueStatusCancelled NotificationQueueStatus = "cancelled"
)

// NotificationFailureClass is a closed, content-free delivery failure bucket.
// Only these coarse values may leave the installation in telemetry.
type NotificationFailureClass string

const (
	NotificationFailureAuthentication NotificationFailureClass = "authentication"
	NotificationFailureRateLimited    NotificationFailureClass = "rate_limited"
	NotificationFailureConnectivity   NotificationFailureClass = "connectivity"
	NotificationFailureTLS            NotificationFailureClass = "tls"
	NotificationFailureConfiguration  NotificationFailureClass = "configuration"
	NotificationFailureRejected       NotificationFailureClass = "rejected"
	NotificationFailureServerError    NotificationFailureClass = "server_error"
	NotificationFailureUnknown        NotificationFailureClass = "unknown"
)

// NotificationFailureClassCounts contains only bounded aggregate counters.
type NotificationFailureClassCounts struct {
	Authentication int
	RateLimited    int
	Connectivity   int
	TLS            int
	Configuration  int
	Rejected       int
	ServerError    int
	Unknown        int
}

func (counts NotificationFailureClassCounts) AsMap() map[string]int {
	return map[string]int{
		string(NotificationFailureAuthentication): counts.Authentication,
		string(NotificationFailureRateLimited):    counts.RateLimited,
		string(NotificationFailureConnectivity):   counts.Connectivity,
		string(NotificationFailureTLS):            counts.TLS,
		string(NotificationFailureConfiguration):  counts.Configuration,
		string(NotificationFailureRejected):       counts.Rejected,
		string(NotificationFailureServerError):    counts.ServerError,
		string(NotificationFailureUnknown):        counts.Unknown,
	}
}

// ClassifyNotificationFailure maps local error text to a fixed diagnostic
// bucket. It never returns any portion of the error string.
func ClassifyNotificationFailure(errorMessage string) NotificationFailureClass {
	message := strings.ToLower(strings.TrimSpace(errorMessage))
	containsAny := func(values ...string) bool {
		for _, value := range values {
			if strings.Contains(message, value) {
				return true
			}
		}
		return false
	}

	switch {
	case containsAny(
		"unauthorized", "forbidden", "authentication", "auth failed",
		"auth negotiation",
		"invalid token", "invalid api key", "invalid credentials",
		"status 401", "http 401", "status 403", "http 403", "smtp 535", " 535 ",
	):
		return NotificationFailureAuthentication
	case containsAny("rate limit", "too many requests", "status 429", "http 429"):
		return NotificationFailureRateLimited
	case containsAny(
		"internal server error", "bad gateway", "service unavailable",
		"gateway timeout", "status 5", "http 5",
	):
		return NotificationFailureServerError
	case containsAny(
		"x509", "certificate", "tls", "ssl", "starttls",
		"server gave http response to https client",
	):
		return NotificationFailureTLS
	case containsAny(
		"timeout", "timed out", "deadline exceeded", "connection refused",
		"connection reset", "network unreachable", "no such host", "dial tcp",
		"broken pipe", "unexpected eof",
		"http: server closed idle connection", "http2: client connection lost",
		"http2: server sent goaway", "use of closed network connection",
		"malformed http response",
	):
		return NotificationFailureConnectivity
	case containsAny(
		"not configured", "missing ", "invalid address", "invalid url",
		"invalid webhook", "invalid configuration",
		"must start with http", "validation failed", "executable file not found",
		"no supported", "requires payload template",
		"unsupported protocol scheme", "blocked private ip",
		"blocked unspecified ip", "resolves to blocked private ips",
		"private networks are not allowed",
	):
		return NotificationFailureConfiguration
	case containsAny(
		"bad request", "not found", "method not allowed", "gone",
		"payload too large", "unsupported media type", "unprocessable",
		"status 400", "http 400", "status 404", "http 404",
		"status 405", "http 405", "status 410", "http 410",
		"status 413", "http 413", "status 415", "http 415",
		"status 422", "http 422", "status 4", "http 4",
	):
		return NotificationFailureRejected
	default:
		return NotificationFailureUnknown
	}
}

// QueuedNotification represents a notification in the persistent queue
type QueuedNotification struct {
	ID                 string                              `json:"id"`
	Type               string                              `json:"type"` // email, webhook, apprise
	Method             string                              `json:"method,omitempty"`
	DestinationID      string                              `json:"destinationId,omitempty"`
	Status             NotificationQueueStatus             `json:"status"`
	Alerts             []*alerts.Alert                     `json:"alerts"`
	Links              []operationaltrust.NotificationLink `json:"links,omitempty"`
	Config             json.RawMessage                     `json:"config"` // EmailConfig, WebhookConfig, or AppriseConfig
	ProviderAcceptedAt *time.Time                          `json:"-"`
	ReceiptEpoch       *string                             `json:"-"` // Queue metadata, never part of the admitted provider configuration.
	Attempts           int                                 `json:"attempts"`
	MaxAttempts        int                                 `json:"maxAttempts"`
	LastAttempt        *time.Time                          `json:"lastAttempt,omitempty"`
	LastError          *string                             `json:"lastError,omitempty"`
	CreatedAt          time.Time                           `json:"createdAt"`
	NextRetryAt        *time.Time                          `json:"nextRetryAt,omitempty"`
	CompletedAt        *time.Time                          `json:"completedAt,omitempty"`
	PayloadBytes       *int                                `json:"payloadBytes,omitempty"`

	recoveryRecipients emailRecipientSet // Who is still owed this alert or recovery.
	acceptedRecipients emailRecipientSet // Offered recipients accepted by this SMTP transaction.
}

// NotificationQueue manages persistent notification delivery with retries and DLQ
type NotificationQueue struct {
	saveFailed              atomic.Bool  // a message could not be queued, see canSave
	pendingFiringSeq        atomic.Int64 // numbers copies of grouped alerts, see pending_firing_store.go
	mu                      sync.RWMutex
	recoveryAdmissionMu     sync.Mutex // Keeps receipt lookup and admission together across concurrent clears.
	rehearsalAdmissionMu    sync.Mutex // Serializes producer creation/finish without holding the queue policy lock.
	stopOnce                sync.Once
	stopProcessingOnce      sync.Once
	stopErr                 error
	db                      *sql.DB
	dbPath                  string
	destinationAliasKey     []byte // Private, initialized before queue workers start; never used to authorize delivery.
	stopChan                chan struct{}
	wg                      sync.WaitGroup
	processorTicker         *time.Ticker
	cleanupTicker           *time.Ticker
	notifyChan              chan struct{}                   // Signal when new notifications are added
	processor               func(*QueuedNotification) error // Notification processor function
	quietHoursPolicy        func() func(*alerts.Alert, time.Time) *time.Time
	quietHoursRevision      uint64 // Changes when a schedule edit wakes held notifications.
	alertHold               func(alert *alerts.Alert, resolved bool) alerts.NotificationHold
	holdWatches             map[string]holdWatch
	paused                  atomic.Bool      // Delivery is turned off: rows wait, nothing is claimed.
	now                     func() time.Time // Queue scheduling clock; nil uses wall time.
	occurrenceLifecycle     func(string, time.Time) alerts.NotificationOccurrenceLifecycle
	deliveryHealthChanged   func()                     // Reconcile the monitoring-owned delivery alert after health-changing transitions
	busyDestinations        map[string]bool            // Destinations with a worker; true when more work came meanwhile. Guarded by mu.
	destinationRateLimits   map[rateLimitID]time.Time  // Per-destination provider 429 cooldown deadlines; guarded by mu.
	processingNotifications map[string]*deliveryFlight // Owned attempts by row ID; guarded by mu.
	rehearsalErrors         map[string]struct{}        // Evidence failures fence this producer until restart; guarded by mu.
	rehearsalOwner          string                     // This queue incarnation owns new rehearsal admissions.
	lastAutoReplay          map[string]time.Time       // Per-destination recovery replay cooldown; guarded by mu.

	// Successful direct recoveries whose receipt removal needs another write.
	unsavedRecoveries map[notificationReceiptPin]int64
}

func queueSQLiteDSN(path string) string {
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + url.Values{
		"_pragma": []string{
			"busy_timeout(30000)",
			"journal_mode(WAL)",
			"synchronous(NORMAL)",
			"foreign_keys(ON)",
			pdb.PageCachePragma,
		},
	}.Encode()
}

func resolveNotificationQueuePath(dataDir string) (string, string, error) {
	normalizedDir := strings.TrimSpace(dataDir)
	if normalizedDir == "" {
		defaultDir, err := securityutil.JoinStorageLeaf(utils.GetDataDir(), notificationQueueDirName)
		if err != nil {
			return "", "", fmt.Errorf("resolve default notification queue dir: %w", err)
		}
		normalizedDir = defaultDir
	}

	normalizedDir, err := securityutil.NormalizeStorageDir(normalizedDir)
	if err != nil {
		return "", "", fmt.Errorf("normalize notification queue dir: %w", err)
	}

	dbPath, err := securityutil.JoinStorageLeaf(normalizedDir, notificationQueueFileName)
	if err != nil {
		return "", "", fmt.Errorf("resolve notification queue db path: %w", err)
	}

	return normalizedDir, dbPath, nil
}

func newNotificationQueueFromDSN(dbPath, dsn string) (*NotificationQueue, error) {
	db, err := pdb.OpenSQLite(dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open notification queue database: %w", err)
	}

	// SQLite works best with a single writer connection
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	nq := &NotificationQueue{
		destinationRateLimits: make(map[rateLimitID]time.Time),
		db:                    db,
		dbPath:                dbPath,
		stopChan:              make(chan struct{}),
		processorTicker:       time.NewTicker(5 * time.Second),
		cleanupTicker:         time.NewTicker(1 * time.Hour),
		notifyChan:            make(chan struct{}, 100),
	}

	err = checkQueueIntegrity(db)
	if err == nil {
		err = nq.initSchema()
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to initialize schema: %w", err)
	}
	if err := nq.initDestinationAliasKey(); err != nil {
		log.Warn().Msg("Notification diagnostic IDs will change after restart: durable alias key unavailable")
	}

	if err := nq.restoreDestinationRateLimits(); err != nil {
		log.Error().Err(err).Msg("Failed to restore notification rate limits")
	}

	if err := nq.recoverInterruptedSends(); err != nil {
		// History is best effort. Keep delivery available if the audit store fails.
		log.Warn().Err(err).Msg("Could not recover notification delivery history")
		if _, resetErr := nq.db.Exec(resetSendingNotifications); resetErr != nil {
			log.Error().Err(resetErr).
				Str("component", "notification_queue").
				Str("action", "recover_stuck_sending").
				Str("dbPath", dbPath).
				Msg("Failed to recover stuck sending notifications")
		}
	}

	// Start background processors
	nq.wg.Add(2)
	go nq.processQueue()
	go nq.cleanupOldEntries()

	log.Info().
		Str("dbPath", dbPath).
		Msg("notification queue initialized")

	return nq, nil
}

const resetSendingNotifications = `UPDATE notification_queue SET status = 'pending' WHERE status = 'sending'`

// Keep the original attempt visible when a process stops between the
// claim and the reply. A successful provider audit needs only local
// settlement. Neither that nor a known failure is a missing reply.
func (nq *NotificationQueue) recoverInterruptedSends() error {
	tx, err := nq.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			log.Warn().Err(err).Msg("Could not roll back interrupted delivery history")
		}
	}()

	rows, err := tx.Query(pendingNotificationColumns + `
		FROM notification_queue
		WHERE status = 'sending' AND attempts > 0 AND last_attempt IS NOT NULL
			AND NOT EXISTS (
				SELECT 1 FROM notification_audit a WHERE a.notification_id = notification_queue.id
					AND (a.success = 1 OR (a.status = 'sending' AND a.attempts = notification_queue.attempts))
			)`)
	if err != nil {
		return err
	}
	var interrupted []*QueuedNotification
	for rows.Next() {
		row, err := nq.scanNotification(rows)
		if err != nil {
			// A damaged row must not strand other in-flight deliveries.
			log.Warn().Err(err).Msg("Could not read interrupted notification for delivery history")
			continue
		}
		interrupted = append(interrupted, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	recorded := 0
	for _, row := range interrupted {
		row.Status = QueueStatusPending
		row.Links = transitionNotificationLinks(row.Links, operationaltrust.NotificationRetrying, time.Now())
		failure := notificationAuditFailure{
			class:   NotificationFailureUnknown,
			message: "Pulse restarted before it could confirm delivery.",
		}
		if err := nq.recordAuditAt(tx, row, false, failure, *row.LastAttempt); err != nil {
			log.Error().Err(err).Msg("Could not record interrupted notification")
			continue
		}
		recorded++
	}
	if _, err := tx.Exec(resetSendingNotifications); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for range recorded {
		operationaltrust.GetMetrics().ObserveNotificationDelivery(DeliveryOutcomeRetry)
	}
	return nil
}

// NewNotificationQueue creates a new persistent notification queue.
func NewNotificationQueue(dataDir string) (*NotificationQueue, error) {
	resolvedDataDir, dbPath, err := resolveNotificationQueuePath(dataDir)
	if err != nil {
		return nil, err
	}

	// Queue data includes alert payload/context and destination configuration;
	// keep it owner-only by default.
	if err := os.MkdirAll(resolvedDataDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create notification queue directory: %w", err)
	}

	secureQueueFiles(dbPath)

	queue, err := newNotificationQueueFromDSN(dbPath, queueSQLiteDSN(dbPath))
	if !isDamagedDatabase(err) {
		return queue, err
	}
	// Without this, no alert would ever be sent again, whatever the restarts.
	if moveErr := setAsideDamagedQueue(dbPath, err); moveErr != nil {
		return nil, errors.Join(err, moveErr)
	}
	secureQueueFiles(dbPath)
	return newNotificationQueueFromDSN(dbPath, queueSQLiteDSN(dbPath))
}

// NewInMemoryNotificationQueue creates a non-persistent in-memory queue with the
// same runtime behavior as the persistent queue. It exists as a fallback owner
// when on-disk queue bootstrap fails, so notification delivery still routes
// through the canonical queue processor.
func NewInMemoryNotificationQueue() (*NotificationQueue, error) {
	return newNotificationQueueFromDSN(":memory:", queueSQLiteDSN("file::memory:?mode=memory"))
}

func normalizeAlertIdentifiers(alertIdentifiers []string) []string {
	seen := make(map[string]struct{}, len(alertIdentifiers))
	normalized := make([]string, 0, len(alertIdentifiers))
	for _, identifier := range alertIdentifiers {
		identifier = strings.TrimSpace(identifier)
		if identifier == "" {
			continue
		}
		if _, exists := seen[identifier]; exists {
			continue
		}
		seen[identifier] = struct{}{}
		normalized = append(normalized, identifier)
	}
	sort.Strings(normalized)
	return normalized
}

func alertIdentifiersFromAlerts(alertList []*alerts.Alert) []string {
	identifiers := make([]string, 0, len(alertList))
	for _, alert := range alertList {
		if alert != nil {
			identifiers = append(identifiers, alert.ID)
		}
	}
	return normalizeAlertIdentifiers(identifiers)
}

// initSchema creates the database tables
func (nq *NotificationQueue) initSchema() error {
	schema := `
	CREATE TABLE IF NOT EXISTS notification_queue (
		id TEXT PRIMARY KEY,
		type TEXT NOT NULL,
		method TEXT,
			status TEXT NOT NULL,
			alerts TEXT NOT NULL,
			operational_links TEXT NOT NULL DEFAULT '[]',
			config TEXT NOT NULL,
		receipt_epoch TEXT,
		attempts INTEGER NOT NULL DEFAULT 0,
		max_attempts INTEGER NOT NULL DEFAULT 3,
		last_attempt INTEGER,
		last_error TEXT,
		created_at INTEGER NOT NULL,
		next_retry_at INTEGER,
		completed_at INTEGER,
		payload_bytes INTEGER
	);

	CREATE INDEX IF NOT EXISTS idx_status ON notification_queue(status);
	CREATE INDEX IF NOT EXISTS idx_next_retry ON notification_queue(next_retry_at) WHERE status = 'pending';
	CREATE INDEX IF NOT EXISTS idx_created_at ON notification_queue(created_at);
	CREATE INDEX IF NOT EXISTS idx_status_completed ON notification_queue(status, completed_at);

	CREATE TABLE IF NOT EXISTS notification_audit (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		notification_id TEXT NOT NULL,
		type TEXT NOT NULL,
		method TEXT,
			status TEXT NOT NULL,
			alert_identifiers TEXT,
			alert_count INTEGER,
			operational_links TEXT NOT NULL DEFAULT '[]',
			attempts INTEGER,
		success BOOLEAN,
		error_message TEXT,
		failure_class TEXT NOT NULL DEFAULT '',
		connection_issue TEXT NOT NULL DEFAULT '',
		email_refusal TEXT NOT NULL DEFAULT '',
		destination_id TEXT NOT NULL DEFAULT '',
		payload_size INTEGER,
		timestamp INTEGER NOT NULL,
		FOREIGN KEY (notification_id) REFERENCES notification_queue(id)
	);

	CREATE INDEX IF NOT EXISTS idx_audit_timestamp ON notification_audit(timestamp);
	CREATE INDEX IF NOT EXISTS idx_audit_notification_id ON notification_audit(notification_id);
	CREATE INDEX IF NOT EXISTS idx_audit_status ON notification_audit(status);

	CREATE TABLE IF NOT EXISTS notification_rate_limits (
		destination_hash BLOB PRIMARY KEY NOT NULL,
		retry_at INTEGER NOT NULL
	);

	CREATE TABLE IF NOT EXISTS notification_delivery_receipts (
		alert_id TEXT NOT NULL,
		alert_start_nanos INTEGER NOT NULL,
		destination_key TEXT NOT NULL,
		delivered_at INTEGER NOT NULL,
		delivery_epoch TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (alert_id, alert_start_nanos, destination_key, delivery_epoch)
	);

	CREATE INDEX IF NOT EXISTS idx_delivery_receipts_delivered_at
		ON notification_delivery_receipts(delivered_at);
	` + pendingFiringSchema

	if _, err := nq.db.Exec(schema); err != nil {
		return err
	}

	if err := nq.loadPendingFiringSeq(); err != nil {
		return err
	}
	if err := nq.migrateDeliveryReceipts(); err != nil {
		return err
	}
	if err := nq.migrateQueueReceiptEpoch(); err != nil {
		return err
	}
	if err := nq.migrateAlertIdentifierColumns(); err != nil {
		return err
	}
	if err := nq.ensureJSONColumn(
		"notification_queue",
		notificationOperationalLinksColumn,
	); err != nil {
		return err
	}
	if err := nq.ensureJSONColumn(
		"notification_audit",
		notificationOperationalLinksColumn,
	); err != nil {
		return err
	}
	if err := nq.ensureTextColumn(
		"notification_audit",
		notificationFailureClassColumn,
	); err != nil {
		return err
	}
	if err := nq.ensureTextColumn(
		"notification_audit",
		notificationConnectionIssueColumn,
	); err != nil {
		return err
	}
	if err := nq.ensureTextColumn("notification_audit", notificationEmailRefusalColumn); err != nil {
		return err
	}
	if err := nq.ensureTextColumn(
		"notification_audit",
		notificationAuditDestinationColumn,
	); err != nil {
		return err
	}
	if err := nq.migrateDeliveryFacts(); err != nil {
		return err
	}
	return nq.migrateRehearsals()
}

func (nq *NotificationQueue) saveDeliveryReceipt(alertID string, alertStart time.Time, destinationKey string,
	deliveredAt time.Time, severity int, epoch, queueID string, recipients emailRecipientSet,
) error {
	if nq == nil || strings.TrimSpace(alertID) == "" || strings.TrimSpace(destinationKey) == "" || alertStart.IsZero() {
		return fmt.Errorf("alert occurrence and destination are required for a delivery receipt")
	}
	now := time.Now()
	if deliveredAt.IsZero() || deliveredAt.After(now) {
		deliveredAt = now
	}
	nq.mu.Lock()
	defer nq.mu.Unlock()
	order, err := nq.receiptSuccessOrderLocked(queueID)
	if err != nil {
		return err
	}
	resolved, recovered, resolutionOrder, err := nq.queuedReceiptDispositionLocked(queueID, alertID, alertStart)
	if err != nil {
		return err
	}
	if recovered {
		return nil
	}
	resolvedAt := int64(0)
	if !resolved.IsZero() {
		resolvedAt = resolved.UnixNano()
	}
	retired := int64(0)
	{
		var current string
		err := nq.db.QueryRow(`SELECT epoch FROM notification_destination_state WHERE destination_key=?`, destinationKey).Scan(&current)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == sql.ErrNoRows || current != epoch {
			retired = time.Now().Unix()
		}
	}
	// Only partial acceptance needs the previous set. A full delivery
	// already covers every address. Serialize the union with other saves.
	if recipients != "" {
		var previous emailRecipientSet
		err := nq.db.QueryRow(`SELECT email_recipients FROM notification_delivery_receipts
			WHERE alert_id=? AND alert_start_nanos=? AND destination_key=? AND delivery_epoch=?`,
			alertID, alertStart.UnixNano(), destinationKey, epoch).Scan(&previous)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		recipients = recipients.including(previous, err == nil)
	}
	_, err = nq.db.Exec(`
		INSERT INTO notification_delivery_receipts
			(alert_id, alert_start_nanos, destination_key, delivery_epoch, delivered_at, delivered_nanos, severity, retired_at,resolved_at,success_order,resolution_order,email_recipients)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(alert_id, alert_start_nanos, destination_key, delivery_epoch) DO UPDATE SET
		 delivered_at = MAX(delivered_at, excluded.delivered_at),
		 delivered_nanos = MAX(delivered_nanos, delivered_at*1000000000, excluded.delivered_nanos),
		 severity = MAX(severity, excluded.severity),
		 email_recipients = excluded.email_recipients,
 resolved_at=CASE WHEN excluded.success_order>=success_order THEN excluded.resolved_at ELSE resolved_at END,
 resolution_order=CASE WHEN excluded.success_order>=success_order THEN excluded.resolution_order ELSE resolution_order END,
 success_order=MAX(success_order,excluded.success_order),
		 retired_at = MAX(retired_at, excluded.retired_at),
		 lifecycle_revision = lifecycle_revision + 1
	`, alertID, alertStart.UnixNano(), destinationKey, epoch, deliveredAt.Unix(), deliveredAt.UnixNano(), severity, retired, resolvedAt, order, resolutionOrder, recipients)
	if err != nil {
		return fmt.Errorf("record notification delivery receipt: %w", err)
	}
	return nil
}

func (nq *NotificationQueue) HasDeliveryReceipt(alertID string, alertStart time.Time, destinationKey string) (bool, error) {
	if nq == nil || strings.TrimSpace(alertID) == "" || strings.TrimSpace(destinationKey) == "" || alertStart.IsZero() {
		return false, nil
	}
	nq.mu.RLock()
	defer nq.mu.RUnlock()
	var marker int
	err := nq.db.QueryRow(`
		SELECT 1 FROM notification_delivery_receipts r JOIN notification_destination_state s ON s.destination_key=r.destination_key AND s.epoch=r.delivery_epoch
		WHERE r.alert_id = ? AND r.alert_start_nanos = ? AND r.destination_key = ? AND r.retired_at = 0
	`, alertID, alertStart.UnixNano(), destinationKey).Scan(&marker)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read notification delivery receipt: %w", err)
	}
	return true, nil
}

func (nq *NotificationQueue) migrateAlertIdentifierColumns() error {
	columns, err := nq.tableColumns("notification_audit")
	if err != nil {
		return err
	}
	if columns[notificationAuditAlertIdentifiersColumn] || !columns[legacyNotificationAuditAlertIdentifiersColumn] {
		return nil
	}

	if _, err := nq.db.Exec(
		`ALTER TABLE notification_audit RENAME COLUMN ` +
			legacyNotificationAuditAlertIdentifiersColumn +
			` TO ` +
			notificationAuditAlertIdentifiersColumn,
	); err != nil {
		return fmt.Errorf(
			"rename notification_audit.%s to %s: %w",
			legacyNotificationAuditAlertIdentifiersColumn,
			notificationAuditAlertIdentifiersColumn,
			err,
		)
	}

	return nil
}

func (nq *NotificationQueue) tableColumns(table string) (map[string]bool, error) {
	rows, err := nq.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return nil, fmt.Errorf("inspect columns for %s: %w", table, err)
	}
	defer rows.Close()

	columns := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name       string
			columnType string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultVal, &pk); err != nil {
			return nil, fmt.Errorf("scan column for %s: %w", table, err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate columns for %s: %w", table, err)
	}

	return columns, nil
}

func (nq *NotificationQueue) ensureJSONColumn(table, column string) error {
	columns, err := nq.tableColumns(table)
	if err != nil {
		return err
	}
	if columns[column] {
		return nil
	}
	if _, err := nq.db.Exec(
		`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` TEXT NOT NULL DEFAULT '[]'`,
	); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, column, err)
	}
	return nil
}

func (nq *NotificationQueue) ensureTextColumn(table, column string) error {
	columns, err := nq.tableColumns(table)
	if err != nil {
		return err
	}
	if columns[column] {
		return nil
	}
	if _, err := nq.db.Exec(
		`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` TEXT NOT NULL DEFAULT ''`,
	); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, column, err)
	}
	return nil
}

func notificationLinksForAlerts(
	alertsToLink []*alerts.Alert,
	destinationID string,
) []operationaltrust.NotificationLink {
	destinationID = strings.TrimSpace(destinationID)
	if destinationID == "" {
		return nil
	}
	links := make([]operationaltrust.NotificationLink, 0, len(alertsToLink))
	for _, alert := range alertsToLink {
		if alert == nil ||
			alert.OperationalRecord == nil ||
			alert.LatestTransition == nil {
			continue
		}
		links = append(links, operationaltrust.NotificationLink{
			OperationalRecordID: alert.OperationalRecord.ID,
			TransitionID:        alert.LatestTransition.ID,
			LifecycleState:      alert.LatestTransition.To,
			CauseKey:            alert.LatestTransition.CauseKey,
			DestinationID:       destinationID,
			DeliveryState:       operationaltrust.NotificationQueued,
		})
	}
	return links
}

func notificationTransitionIDs(
	links []operationaltrust.NotificationLink,
) []string {
	ids := make([]string, 0, len(links))
	for _, link := range links {
		if id := strings.TrimSpace(link.TransitionID); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func normalizeNotificationLinks(
	notificationID string,
	destinationID string,
	links []operationaltrust.NotificationLink,
	state operationaltrust.NotificationDeliveryState,
	attemptedAt *time.Time,
	completedAt *time.Time,
) ([]operationaltrust.NotificationLink, error) {
	if len(links) == 0 {
		return nil, nil
	}
	normalized := make([]operationaltrust.NotificationLink, 0, len(links))
	seen := make(map[string]struct{}, len(links))
	for _, link := range links {
		link = link.Clone()
		link.NotificationID = notificationID
		if strings.TrimSpace(link.DestinationID) == "" {
			link.DestinationID = strings.TrimSpace(destinationID)
		}
		link.DeliveryState = state
		link.AttemptedAt = attemptedAt
		link.CompletedAt = completedAt
		if err := link.Validate(); err != nil {
			return nil, err
		}
		key := link.OperationalRecordID + "\x00" +
			link.TransitionID + "\x00" +
			link.DestinationID
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		normalized = append(normalized, link)
	}
	return normalized, nil
}

// Enqueue adds a notification to the queue
func (nq *NotificationQueue) Enqueue(notif *QueuedNotification) error {
	nq.mu.Lock()
	logEnqueued, err := nq.enqueueLocked(notif)
	nq.mu.Unlock()
	if logEnqueued != nil {
		logEnqueued()
	}
	return err
}

func (nq *NotificationQueue) enqueueLocked(notif *QueuedNotification) (func(), error) {
	if notif == nil {
		return nil, fmt.Errorf("notification cannot be nil")
	}
	for _, alert := range notif.Alerts {
		if _, failed := nq.rehearsalErrors[rehearsalID(alert)]; failed {
			return nil, fmt.Errorf("rehearsal evidence is unavailable")
		}
	}

	notif.Type = strings.TrimSpace(notif.Type)
	if notif.Type == "" {
		return nil, fmt.Errorf("notification type cannot be empty")
	}

	notif.Method = strings.TrimSpace(notif.Method)

	if len(notif.Config) == 0 {
		return nil, fmt.Errorf("notification config cannot be empty")
	}

	if notif.CreatedAt.IsZero() {
		notif.CreatedAt = time.Now()
	}
	if len(notif.Links) == 0 {
		notif.Links = notificationLinksForAlerts(
			notif.Alerts,
			notif.DestinationID,
		)
	}
	if strings.TrimSpace(notif.DestinationID) == "" && len(notif.Links) > 0 {
		notif.DestinationID = strings.TrimSpace(notif.Links[0].DestinationID)
	}
	if notif.ID == "" {
		transitionIDs := notificationTransitionIDs(notif.Links)
		if len(transitionIDs) > 0 && strings.TrimSpace(notif.DestinationID) != "" {
			id, err := operationaltrust.NewNotificationID(
				nq.diagnosticDestinationID(notif.DestinationID),
				notif.Type,
				notif.CreatedAt,
				transitionIDs,
			)
			if err != nil {
				return nil, fmt.Errorf("build notification id: %w", err)
			}
			notif.ID = id
		} else {
			notif.ID = fmt.Sprintf("%s-%d", notif.Type, notif.CreatedAt.UnixNano())
		}
	}
	if notif.Status == "" {
		notif.Status = QueueStatusPending
	}
	if notif.MaxAttempts <= 0 {
		notif.MaxAttempts = defaultQueueMaxAttempts
	}
	if notif.Attempts < 0 {
		notif.Attempts = 0
	}
	var err error
	notif.Links, err = normalizeNotificationLinks(
		notif.ID,
		notif.DestinationID,
		notif.Links,
		notificationDeliveryStateForQueueStatus(notif.Status),
		nil,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("normalize notification links: %w", err)
	}

	alertsJSON, err := json.Marshal(notif.Alerts)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal alerts: %w", err)
	}
	linksJSON, err := json.Marshal(notif.Links)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal operational links: %w", err)
	}

	if err := nq.bindQueuedRecoveryEpochLocked(notif); err != nil {
		return nil, err
	}
	query := `
		INSERT INTO notification_queue
		(id, type, method, status, alerts, operational_links, config, attempts, max_attempts, created_at, next_retry_at, receipt_epoch, email_recipients)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	var nextRetryAt *int64
	if notif.NextRetryAt != nil {
		ts := notif.NextRetryAt.Unix()
		nextRetryAt = &ts
	}

	_, err = nq.db.Exec(query,
		notif.ID,
		notif.Type,
		notif.Method,
		notif.Status,
		string(alertsJSON),
		string(linksJSON),
		string(notif.Config),
		notif.Attempts,
		notif.MaxAttempts,
		notif.CreatedAt.Unix(),
		nextRetryAt,
		notif.ReceiptEpoch,
		notif.recoveryRecipients,
	)

	if err != nil {
		return nil, fmt.Errorf("failed to enqueue notification: %w", err)
	}

	metrics := operationaltrust.GetMetrics()
	metrics.ObserveNotificationDelivery("queued")
	for _, alert := range notif.Alerts {
		if alert == nil ||
			alert.LatestTransition == nil ||
			alert.LatestTransition.To != operationaltrust.OperationalOpen {
			continue
		}
		metrics.ObserveOpenToNotification(
			alert.LatestTransition.At,
			notif.CreatedAt,
		)
	}

	// Signal processor that new work is available
	nq.wake()

	notifID := notif.ID
	notifType := notif.Type
	alertCount := len(notif.Alerts)
	return func() {
		log.Debug().
			Str("id", notifID).
			Str("type", notifType).
			Int("alertCount", alertCount).
			Msg("notification enqueued")
	}, nil
}

// UpdateStatus updates the status of a queued notification without incrementing attempts
func (nq *NotificationQueue) UpdateStatus(id string, status NotificationQueueStatus, errorMsg string) error {
	return nq.updateStatus(id, status, errorMsg, true)
}

// Delivery workers defer reconciliation until their audit is recorded and
// they have given up the row. Explicit operator transitions still
// reconcile immediately after committing the status.
func (nq *NotificationQueue) updateStatus(id string, status NotificationQueueStatus, errorMsg string, notifyHealth bool) error {
	nq.mu.Lock()
	var err error
	if notifyHealth && status == QueueStatusCancelled {
		var currentStatus string
		if scanErr := nq.db.QueryRow(`SELECT status FROM notification_queue WHERE id = ?`, id).Scan(&currentStatus); scanErr != nil {
			if scanErr == sql.ErrNoRows {
				err = fmt.Errorf("notification not found: %s", id)
			} else {
				err = fmt.Errorf("read notification status: %w", scanErr)
			}
		} else if ack, ackErr := nq.providerAcknowledgedAtLocked(id); ackErr != nil {
			err = ackErr
		} else if ack != nil || currentStatus == string(QueueStatusSent) {
			err = fmt.Errorf("notification %s was already delivered", id)
		} else if _, owned := nq.processingNotifications[id]; owned && currentStatus == string(QueueStatusSending) {
			err = fmt.Errorf("notification %s is currently being delivered", id)
		}
	}
	if err == nil {
		err = nq.updateNotificationStatusNoLock(id, status, errorMsg, time.Now())
	}
	nq.mu.Unlock()

	if err == nil && notifyHealth && notificationStatusChangesDeliveryHealth(status) {
		nq.notifyDeliveryHealthChanged()
	}
	return err
}

func notificationStatusChangesDeliveryHealth(status NotificationQueueStatus) bool {
	switch status {
	case QueueStatusFailed, QueueStatusDLQ, QueueStatusCancelled:
		return true
	default:
		return false
	}
}

func (nq *NotificationQueue) updateNotificationStatusNoLock(
	id string,
	status NotificationQueueStatus,
	errorMsg string,
	now time.Time,
) error {
	links, acknowledged, err := nq.acceptedLinksLocked(id)
	if err == nil && !acknowledged {
		links, err = nq.readNotificationLinksNoLock(id)
	}
	if err != nil {
		return err
	}
	if !acknowledged || status != QueueStatusSent {
		links = transitionNotificationLinks(links, notificationDeliveryStateForQueueStatus(status), now)
	}
	linksJSON, err := json.Marshal(links)
	if err != nil {
		return fmt.Errorf("marshal notification links for status update: %w", err)
	}
	nowUnix := now.Unix()
	var completedAt *int64
	if status == QueueStatusSent ||
		status == QueueStatusFailed ||
		status == QueueStatusDLQ ||
		status == QueueStatusCancelled {
		completedAt = &nowUnix
	}
	query := `
		UPDATE notification_queue
		SET status = ?, last_attempt = CASE WHEN ? THEN last_attempt ELSE ? END, last_error = ?, completed_at = ?,
		    operational_links = ?,
		    next_retry_at = CASE WHEN ? THEN NULL ELSE next_retry_at END
		WHERE id = ?
	`

	result, err := nq.db.Exec(
		query,
		status,
		acknowledged,
		nowUnix,
		errorMsg,
		completedAt,
		string(linksJSON),
		completedAt != nil,
		id,
	)
	if err != nil {
		return fmt.Errorf("failed to update notification status: %w", err)
	}

	rows, _ := result.RowsAffected()
	if rows == 0 {
		return fmt.Errorf("notification not found: %s", id)
	}

	return nil
}

func (nq *NotificationQueue) readNotificationLinksNoLock(
	id string,
) ([]operationaltrust.NotificationLink, error) {
	var raw string
	if err := nq.db.QueryRow(
		`SELECT operational_links FROM notification_queue WHERE id = ?`,
		id,
	).Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("notification not found: %s", id)
		}
		return nil, fmt.Errorf("read notification links: %w", err)
	}
	var links []operationaltrust.NotificationLink
	if err := json.Unmarshal([]byte(raw), &links); err != nil {
		return nil, fmt.Errorf("unmarshal notification links: %w", err)
	}
	return links, nil
}

func (nq *NotificationQueue) getNotificationLinks(
	id string,
) ([]operationaltrust.NotificationLink, error) {
	nq.mu.RLock()
	defer nq.mu.RUnlock()
	return nq.readNotificationLinksNoLock(id)
}

func notificationDeliveryStateForQueueStatus(
	status NotificationQueueStatus,
) operationaltrust.NotificationDeliveryState {
	switch status {
	case QueueStatusSending:
		return operationaltrust.NotificationDelivering
	case QueueStatusSent:
		return operationaltrust.NotificationDelivered
	case QueueStatusFailed:
		return operationaltrust.NotificationFailed
	case QueueStatusDLQ:
		return operationaltrust.NotificationDeadLetter
	case QueueStatusCancelled:
		return operationaltrust.NotificationCancelled
	default:
		return operationaltrust.NotificationQueued
	}
}

func transitionNotificationLinks(
	links []operationaltrust.NotificationLink,
	state operationaltrust.NotificationDeliveryState,
	at time.Time,
) []operationaltrust.NotificationLink {
	transitioned := make([]operationaltrust.NotificationLink, len(links))
	for index := range links {
		transitioned[index] = links[index].Clone()
		transitioned[index].DeliveryState = state
		switch state {
		case operationaltrust.NotificationQueued:
			transitioned[index].AttemptedAt = nil
			transitioned[index].CompletedAt = nil
		case operationaltrust.NotificationDelivering:
			attemptedAt := at
			transitioned[index].AttemptedAt = &attemptedAt
			transitioned[index].CompletedAt = nil
		case operationaltrust.NotificationRetrying:
			transitioned[index].CompletedAt = nil
		case operationaltrust.NotificationDelivered,
			operationaltrust.NotificationFailed,
			operationaltrust.NotificationDeadLetter,
			operationaltrust.NotificationCancelled:
			if transitioned[index].AttemptedAt != nil {
				completedAt := at
				transitioned[index].CompletedAt = &completedAt
			}
		}
	}
	return transitioned
}

// IncrementAttempt increments the attempt counter for a notification
func (nq *NotificationQueue) IncrementAttempt(id string) error {
	nq.mu.Lock()
	defer nq.mu.Unlock()

	query := `UPDATE notification_queue SET attempts = attempts + 1 WHERE id = ?`
	_, err := nq.db.Exec(query, id)
	if err != nil {
		return fmt.Errorf("failed to increment attempt counter: %w", err)
	}
	return nil
}

// IncrementAttemptAndSetStatus updates a queue row and its operational links
// atomically. Delivery workers use claimPendingForDelivery so a concurrent
// resolution can cancel a pending row before it is claimed; this method
// remains available for explicit lifecycle transitions and compatibility.
func (nq *NotificationQueue) IncrementAttemptAndSetStatus(id string, status NotificationQueueStatus) error {
	nq.mu.Lock()
	defer nq.mu.Unlock()

	now := time.Now()
	links, err := nq.readNotificationLinksNoLock(id)
	if err != nil {
		return err
	}
	links = transitionNotificationLinks(
		links,
		notificationDeliveryStateForQueueStatus(status),
		now,
	)
	linksJSON, err := json.Marshal(links)
	if err != nil {
		return fmt.Errorf("marshal notification links for attempt: %w", err)
	}
	query := `
		UPDATE notification_queue
		SET attempts = attempts + 1,
		    status = ?,
		    last_attempt = ?,
		    operational_links = ?
		WHERE id = ?
	`
	if _, err := nq.db.Exec(query, status, now.Unix(), string(linksJSON), id); err != nil {
		return fmt.Errorf("failed to increment attempt and set status: %w", err)
	}
	return nil
}

// A process can stop after the request but before the response. Keep the
// earliest legal retry on this row in the same write that starts the attempt.
// New messages to the same destination must still be able to go out.
func interruptedRetryDeadline(row *QueuedNotification, now time.Time) *int64 {
	kind, _ := normalizeQueueType(row.Type)
	if kind != "webhook" || row.ProviderAcceptedAt != nil {
		return nil
	}
	var hook struct {
		Service string `json:"service"`
	}
	if json.Unmarshal(row.Config, &hook) != nil {
		return nil
	}
	if wait := webhookRetryMinimum(hook.Service); wait > 0 {
		at := queueDeadline(now.Add(wait)).Unix()
		return &at
	}
	return nil
}

// claimPendingForDelivery atomically claims a pending queue row and refreshes
// its alert list. The refresh is required because resolution cancellation may
// have rewritten a grouped row after GetPending returned its snapshot.
func (nq *NotificationQueue) claimPendingForDelivery(notif *QueuedNotification) (bool, error) {
	nq.mu.Lock()
	defer nq.mu.Unlock()

	now := time.Now()
	ack, err := nq.providerAcknowledgedAtLocked(notif.ID)
	if err != nil {
		return false, err
	}
	notif.ProviderAcceptedAt = ack
	if ack == nil {
		ready, err := nq.prepareTelegramBatchLocked(notif, now)
		if err != nil || !ready {
			return false, err
		}
	}
	var links []operationaltrust.NotificationLink
	if ack != nil {
		links, _, err = nq.acceptedLinksLocked(notif.ID)
	} else {
		links, err = nq.readNotificationLinksNoLock(notif.ID)
	}
	if err != nil {
		return false, err
	}
	if ack == nil {
		links = transitionNotificationLinks(links, notificationDeliveryStateForQueueStatus(QueueStatusSending), now)
	}
	linksJSON, err := json.Marshal(links)
	if err != nil {
		return false, fmt.Errorf("marshal notification links for attempt: %w", err)
	}
	// Claiming consumes the old schedule. Only a hold for this attempt
	// belongs on the sending row or in the next failure calculation.
	retryDeadline := interruptedRetryDeadline(notif, now)
	query := `
		UPDATE notification_queue
		SET attempts = attempts + CASE WHEN ? THEN 0 ELSE 1 END,
		    status = ?,
		    last_attempt = CASE WHEN ? THEN last_attempt ELSE ? END,
		    next_retry_at = ?,
		    operational_links = ?
		WHERE id = ? AND status = 'pending'
	`
	result, err := nq.db.Exec(
		query,
		ack != nil,
		QueueStatusSending,
		ack != nil,
		now.Unix(),
		retryDeadline,
		string(linksJSON),
		notif.ID,
	)
	if err != nil {
		return false, fmt.Errorf("failed to claim pending notification: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read claimed notification row count: %w", err)
	}
	if rows == 0 {
		return false, nil
	}

	var refreshedAlerts []*alerts.Alert
	if ack == nil {
		var alertsJSON []byte
		if err := nq.db.QueryRow(`SELECT alerts FROM notification_queue WHERE id = ?`, notif.ID).Scan(&alertsJSON); err != nil {
			return false, fmt.Errorf("reload claimed notification alerts: %w", err)
		}
		if err := json.Unmarshal(alertsJSON, &refreshedAlerts); err != nil {
			return false, fmt.Errorf("decode claimed notification alerts: %w", err)
		}
	}
	notif.Alerts = refreshedAlerts
	if ack == nil {
		notif.Attempts++
		if flight := nq.processingNotifications[notif.ID]; flight != nil {
			flight.alerts = refreshedAlerts
		}
	}
	notif.Status = QueueStatusSending
	notif.NextRetryAt = nil
	if retryDeadline != nil {
		at := time.Unix(*retryDeadline, 0)
		notif.NextRetryAt = &at
	}
	if ack == nil {
		notif.LastAttempt = &now
	}
	notif.Links = links
	return true, nil
}

const pendingNotificationColumns = `
		SELECT id, type, method, status,
		       CASE WHEN EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1) THEN '[]' ELSE alerts END,
		       config, attempts, max_attempts,
		       last_attempt, last_error, created_at, next_retry_at, completed_at, payload_bytes,
		       CASE WHEN NOT json_valid(operational_links) AND EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1) THEN '[]' ELSE operational_links END, receipt_epoch, email_recipients`

// GetPending returns notifications ready for processing: new ones first and then
// retries, each oldest first, so a new alert does not wait behind repeats.
// Messages that quiet hours held come after new ones for the same reason. The
// limit applies to each destination, so a backlog for one cannot hide another.
func (nq *NotificationQueue) GetPending(limit int) ([]*QueuedNotification, error) {
	var scanErrs []error
	var dbPath string
	nq.mu.RLock()
	defer func() {
		nq.mu.RUnlock()
		for _, err := range scanErrs {
			log.Error().
				Err(err).
				Str("component", "notification_queue").
				Str("action", "scan_pending_row").
				Str("queueStatus", string(QueueStatusPending)).
				Int("batchLimit", limit).
				Str("dbPath", dbPath).
				Msg("Failed to scan notification row")
		}
	}()
	dbPath = nq.dbPath

	query := pendingNotificationColumns + `
		FROM notification_queue
		WHERE rowid IN (
			SELECT waiting FROM (
				SELECT rowid AS waiting, ROW_NUMBER() OVER (PARTITION BY replace(type, '_resolved', ''), config ORDER BY attempts > 0, COALESCE(method, '') = 'quiet-hours-replay', created_at, rowid) AS place
				FROM notification_queue
				WHERE status = 'pending' AND (next_retry_at IS NULL OR next_retry_at <= ?)
			) WHERE place <= ?
		)
		ORDER BY attempts > 0, COALESCE(method, '') = 'quiet-hours-replay', created_at, rowid
	`

	rows, err := nq.db.Query(query, time.Now().Unix(), limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query pending notifications: %w", err)
	}
	defer rows.Close()

	var notifications []*QueuedNotification
	for rows.Next() {
		notif, err := nq.scanNotification(rows)
		if err != nil {
			scanErrs = append(scanErrs, err)
			continue
		}
		notifications = append(notifications, notif)
	}

	return notifications, rows.Err()
}

// reloadPending returns a row as it is now, or nil when it is no longer due.
func (nq *NotificationQueue) reloadPending(id string) (*QueuedNotification, error) {
	nq.mu.RLock()
	defer nq.mu.RUnlock()
	notif, err := nq.scanNotification(nq.db.QueryRow(pendingNotificationColumns+`
		FROM notification_queue
		WHERE id = ? AND status = 'pending' AND (next_retry_at IS NULL OR next_retry_at <= ?)`, id, time.Now().Unix()))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return notif, err
}

// scanNotification scans a database row into a QueuedNotification
func (nq *NotificationQueue) scanNotification(rows interface{ Scan(...any) error }) (*QueuedNotification, error) {
	var notif QueuedNotification
	var alertsJSON, configJSON, linksJSON string
	var lastAttempt, nextRetryAt, completedAt *int64
	var createdAtUnix int64

	err := rows.Scan(
		&notif.ID,
		&notif.Type,
		&notif.Method,
		&notif.Status,
		&alertsJSON,
		&configJSON,
		&notif.Attempts,
		&notif.MaxAttempts,
		&lastAttempt,
		&notif.LastError,
		&createdAtUnix,
		&nextRetryAt,
		&completedAt,
		&notif.PayloadBytes,
		&linksJSON,
		&notif.ReceiptEpoch,
		&notif.recoveryRecipients,
	)
	if err != nil {
		return nil, err
	}

	notif.CreatedAt = time.Unix(createdAtUnix, 0)

	if lastAttempt != nil {
		t := time.Unix(*lastAttempt, 0)
		notif.LastAttempt = &t
	}
	if nextRetryAt != nil {
		t := time.Unix(*nextRetryAt, 0)
		notif.NextRetryAt = &t
	}
	if completedAt != nil {
		t := time.Unix(*completedAt, 0)
		notif.CompletedAt = &t
	}

	if err := json.Unmarshal([]byte(alertsJSON), &notif.Alerts); err != nil {
		return nil, fmt.Errorf("failed to unmarshal alerts: %w", err)
	}

	notif.Config = json.RawMessage(configJSON)
	if err := json.Unmarshal([]byte(linksJSON), &notif.Links); err != nil {
		return nil, fmt.Errorf("failed to unmarshal operational links: %w", err)
	}
	if len(notif.Links) > 0 {
		notif.DestinationID = notif.Links[0].DestinationID
	}
	if strings.TrimSpace(notif.DestinationID) == "" {
		notif.DestinationID = retainedDestinationID(notif.Type, notif.Config)
	}

	return &notif, nil
}

// Queue deadlines are stored as Unix seconds. Round up so an unrelated
// enqueue cannot wake the worker before a grouping window or retry delay
// has elapsed. An exact second already represents the intended deadline.
func queueDeadline(at time.Time) time.Time {
	second := at.Truncate(time.Second)
	if second.Before(at) {
		return second.Add(time.Second)
	}
	return second
}

// ScheduleRetry schedules a notification for retry with exponential backoff.
// Cancelled and delivered rows are final, even for stale operator requests.
func (nq *NotificationQueue) ScheduleRetry(id string, attempt int) error {
	nextRetry := queueDeadline(time.Now().Add(calculateBackoff(attempt)))
	return nq.scheduleRetryAt(id, attempt, nextRetry, "", true)
}

// scheduleRetryAt keeps the error of the failed attempt on the row, which
// is how delivery health tells a destination that keeps failing from new work.
// An operator retry of a terminal row (attempt == 0 on failed/dlq) resets its
// attempt budget, clears any destination rate-limit cooldown, and wakes the
// worker immediately. Already-acknowledged and active in-flight rows are kept
// intact.
func (nq *NotificationQueue) scheduleRetryAt(id string, attempt int, nextRetry time.Time, errorMsg string, notifyHealth bool) error {
	return nq.scheduleRetryForRecipients(id, attempt, nextRetry, errorMsg, notifyHealth, "")
}

// Persist the outstanding recipients and deadline in one write. A restart
// between attempts must not put the refused address back in front of the others.
func (nq *NotificationQueue) scheduleRetryForRecipients(id string, attempt int, nextRetry time.Time, errorMsg string, notifyHealth bool, remaining emailRecipientSet) error {
	nq.mu.Lock()

	var (
		currentStatus string
		rowType       string
		rawConfig     []byte
		rawLinks      string
	)
	if err := nq.db.QueryRow(
		`SELECT status, type, config, operational_links FROM notification_queue WHERE id = ?`,
		id,
	).Scan(&currentStatus, &rowType, &rawConfig, &rawLinks); err != nil {
		nq.mu.Unlock()
		if err == sql.ErrNoRows {
			return fmt.Errorf("notification not found: %s", id)
		}
		return fmt.Errorf("read notification for retry: %w", err)
	}
	ack, err := nq.providerAcknowledgedAtLocked(id)
	if err != nil {
		nq.mu.Unlock()
		return err
	}
	if ack != nil ||
		currentStatus == string(QueueStatusCancelled) ||
		currentStatus == string(QueueStatusSent) ||
		(attempt == 0 && currentStatus == string(QueueStatusSending) && nq.processingNotifications[id] != nil) {
		nq.mu.Unlock()
		return fmt.Errorf("notification %s is no longer eligible for retry", id)
	}
	var links []operationaltrust.NotificationLink
	if err := json.Unmarshal([]byte(rawLinks), &links); err != nil {
		nq.mu.Unlock()
		return fmt.Errorf("unmarshal notification links: %w", err)
	}
	now := time.Now()
	links = transitionNotificationLinks(links, operationaltrust.NotificationRetrying, now)
	linksJSON, err := json.Marshal(links)
	if err != nil {
		nq.mu.Unlock()
		return fmt.Errorf("marshal notification links for retry: %w", err)
	}

	terminalReset := attempt == 0 && (currentStatus == string(QueueStatusFailed) || currentStatus == string(QueueStatusDLQ))
	var affected int64
	if terminalReset {
		nextRetry = now
		rateKey := rateLimitFor(destinationWorkerKey(&QueuedNotification{Type: rowType, Config: rawConfig}))
		tx, txErr := nq.db.Begin()
		if txErr != nil {
			nq.mu.Unlock()
			return fmt.Errorf("begin manual retry: %w", txErr)
		}
		result, execErr := tx.Exec(`
			UPDATE notification_queue
			SET status = 'pending', attempts = 0, last_attempt = NULL,
			    last_error = NULL, next_retry_at = ?, completed_at = NULL,
			    operational_links = ?
			WHERE id = ? AND status IN ('failed', 'dlq')
			  AND NOT EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id = notification_queue.id AND a.success = 1)
		`, now.Unix(), string(linksJSON), id)
		if execErr == nil {
			affected, execErr = result.RowsAffected()
		}
		if execErr == nil && affected > 0 {
			_, execErr = tx.Exec(`DELETE FROM notification_rate_limits WHERE destination_hash = ?`, rateKey[:])
		}
		if execErr != nil {
			_ = tx.Rollback()
			nq.mu.Unlock()
			return fmt.Errorf("failed to schedule retry: %w", execErr)
		}
		if commitErr := tx.Commit(); commitErr != nil {
			nq.mu.Unlock()
			return fmt.Errorf("commit manual retry: %w", commitErr)
		}
		if affected > 0 {
			delete(nq.destinationRateLimits, rateKey)
		}
	} else {
		// The retry now owns this deadline. A later schedule edit may
		// release a quiet hold, but cannot shorten a provider's wait.
		result, execErr := nq.db.Exec(`
			UPDATE notification_queue
			SET status = 'pending', next_retry_at = ?, last_attempt = ?,
			    method = CASE WHEN method = ? THEN '' ELSE method END,
			    operational_links = ?, completed_at = NULL, last_error = NULLIF(?, ''),
			    email_recipients = COALESCE(NULLIF(?, ''), email_recipients)
			WHERE id = ? AND status IN ('pending', 'sending', 'failed', 'dlq')
			  AND NOT EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id = notification_queue.id AND a.success = 1)
		`, nextRetry.Unix(), now.Unix(), quietHoursReplayMethod, string(linksJSON), errorMsg, remaining, id)
		if execErr != nil {
			nq.mu.Unlock()
			return fmt.Errorf("failed to schedule retry: %w", execErr)
		}
		affected, err = result.RowsAffected()
		if err != nil {
			nq.mu.Unlock()
			return fmt.Errorf("read scheduled retry result: %w", err)
		}
	}
	nq.mu.Unlock()
	if affected == 0 {
		return fmt.Errorf("notification %s is no longer eligible for retry", id)
	}
	if terminalReset {
		nq.wake()
	}

	log.Debug().
		Str("id", id).
		Int("attempt", attempt).
		Time("nextRetry", nextRetry).
		Msg("notification retry scheduled")

	if notifyHealth {
		nq.notifyDeliveryHealthChanged()
	}
	return nil
}

// MoveToDLQ moves a notification to the dead letter queue
func (nq *NotificationQueue) MoveToDLQ(id string, reason string) error {
	return nq.UpdateStatus(id, QueueStatusDLQ, reason)
}

// GetDLQ returns dead-letter records for operator inspection. Delivery uses
// the stored records, not these diagnostic destination aliases.
func (nq *NotificationQueue) GetDLQ(limit int) ([]*QueuedNotification, error) {
	var scanErrs []error
	var dbPath string
	nq.mu.RLock()
	defer func() {
		nq.mu.RUnlock()
		for _, err := range scanErrs {
			log.Error().
				Err(err).
				Str("component", "notification_queue").
				Str("action", "scan_dlq_row").
				Str("queueStatus", string(QueueStatusDLQ)).
				Int("batchLimit", limit).
				Str("dbPath", dbPath).
				Msg("Failed to scan DLQ notification")
		}
	}()
	dbPath = nq.dbPath

	query := `
		SELECT id, type, method, status, alerts, config, attempts, max_attempts,
		       last_attempt, last_error, created_at, next_retry_at, completed_at, payload_bytes,
		       operational_links, receipt_epoch, email_recipients
		FROM notification_queue
		WHERE status = 'dlq'
		ORDER BY completed_at DESC
		LIMIT ?
	`

	rows, err := nq.db.Query(query, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query DLQ: %w", err)
	}
	defer rows.Close()

	var notifications []*QueuedNotification
	for rows.Next() {
		notif, err := nq.scanNotification(rows)
		if err != nil {
			scanErrs = append(scanErrs, err)
			continue
		}
		notif.DestinationID = nq.diagnosticDestinationID(notif.DestinationID)
		for i := range notif.Links {
			notif.Links[i].DestinationID = nq.diagnosticDestinationID(notif.Links[i].DestinationID)
		}
		notifications = append(notifications, notif)
	}

	return notifications, rows.Err()
}

// RetryTerminalFailures returns every retained failed or dead-lettered
// delivery to the pending queue with a fresh retry budget. The per-attempt
// audit rows remain intact, so this operator recovery never rewrites delivery
// history or makes an earlier failure look successful.
func (nq *NotificationQueue) RetryTerminalFailures() (int, error) {
	return nq.resolveTerminalFailures(true)
}

// DismissTerminalFailures marks every retained failed or dead-lettered
// delivery as cancelled. This clears the active queue-health warning while
// retaining the immutable delivery audit instead of asking operators to
// delete the queue database.
func (nq *NotificationQueue) DismissTerminalFailures() (int, error) {
	return nq.resolveTerminalFailures(false)
}

// replayRecoverableDeadLettersForDestination re-queues a bounded batch of
// recent, retryable dead-letter deliveries for the exact same destination and
// config snapshot after a live delivery to that destination succeeds.
//
// Invariants:
//   - Scoped to the exact same base notification channel (alert + resolved)
//     and identical snapshotted config JSON, so edited/sibling destinations
//     never cross-replay.
//   - Only replays rows whose latest audit failure class is
//     NotificationFailureClass.Retryable() (connectivity, server_error,
//     rate_limited, unknown); deterministic failures (authentication,
//     configuration, rejected, tls) remain in DLQ until the operator fixes
//     the destination and uses RetryTerminalFailures.
//   - Bounded to autoReplayDLQWindow (24h), autoReplayDLQBatchLimit (25), and
//     autoReplayDLQCooldown (5m per destination once a batch replays) to
//     prevent ancient alert storms and cascading batch drain.
//   - At most one automatic recovery replay per row (enforced via immutable
//     audit count <= max_attempts) with a single delivery attempt on replay,
//     preventing infinite loops on flapping destinations while leaving manual
//     RetryTerminalFailures unconstrained.
//   - Failed firings that a delivered or replayed message already covers are
//     dropped, so the receiver gets one message per alert, not one per reminder.
//   - A stopped warning about the queue itself expires on recovery even
//     when it was refused. It cannot keep its own incident open.
//
// It returns how many retained rows changed.
func (nq *NotificationQueue) replayRecoverableDeadLettersForDestination(notif *QueuedNotification) (int, error) {
	if nq == nil || nq.db == nil || notif == nil {
		return 0, nil
	}
	for _, alert := range notif.Alerts {
		if rehearsalID(alert) != "" {
			// Rehearsals exercise the saved queue route without releasing
			// someone else's retained notifications.
			return 0, nil
		}
	}
	baseType, _ := normalizeQueueType(notif.Type)
	rawConfig := string(notif.Config)
	trimmedConfig := strings.TrimSpace(rawConfig)
	if baseType == "" || trimmedConfig == "" || trimmedConfig == "{}" || trimmedConfig == "null" {
		return 0, nil
	}

	nq.mu.Lock()
	announced := make(map[firingOccurrence]announcedFiring)
	if _, event := normalizeQueueType(notif.Type); event == eventAlert {
		announce(announced, notif.ID, notif.Alerts)
	}
	dropped, err := nq.retireObsoleteFiringsNoLock(baseType, rawConfig, announced)
	var replayed, retired int
	if err == nil {
		replayed, retired, err = nq.replayRecoverableDeadLettersForDestinationNoLock(notif.ID, baseType, rawConfig)
	}
	nq.mu.Unlock()
	if err != nil {
		return dropped + retired, err
	}
	if replayed > 0 {
		nq.wake()
		log.Info().
			Str("component", "notification_queue").
			Str("action", "auto_replay_dlq_on_recovery").
			Str("triggerId", notif.ID).
			Str("type", baseType).
			Int("replayed", replayed).
			Msg("Auto-replayed recoverable dead-letter notifications after destination recovery")
	}
	return replayed + dropped + retired, nil
}

func (nq *NotificationQueue) currentTime() time.Time {
	if nq != nil && nq.now != nil {
		return nq.now()
	}
	return time.Now()
}

func (nq *NotificationQueue) replayRecoverableDeadLettersForDestinationNoLock(triggerID, baseType, rawConfig string) (replayed, retired int, err error) {
	now := nq.currentTime()
	destinationKey := baseType + "\x00" + rawConfig
	if nq.lastAutoReplay != nil {
		if lastAt, ok := nq.lastAutoReplay[destinationKey]; ok && now.Sub(lastAt) < autoReplayDLQCooldown {
			return 0, 0, nil
		}
	}

	cutoff := now.Add(-autoReplayDLQWindow).Unix()
	resolvedType := baseType + "_resolved"

	rows, err := nq.db.Query(`
		SELECT
			q.id,
			q.max_attempts,
			q.operational_links,
			q.type,
			q.alerts,
			COALESCE((
				SELECT a.failure_class
				FROM notification_audit a
				WHERE a.notification_id = q.id
				ORDER BY a.timestamp DESC, a.id DESC
				LIMIT 1
			), '') AS latest_failure_class,
			COALESCE((
				SELECT a.error_message
				FROM notification_audit a
				WHERE a.notification_id = q.id
				ORDER BY a.timestamp DESC, a.id DESC
				LIMIT 1
			), '') AS latest_error
		FROM notification_queue q
		WHERE q.status IN ('failed', 'dlq')
		  AND q.id != ?
		  AND q.type IN (?, ?)
		  AND q.config = ?
		  AND COALESCE(q.completed_at, q.created_at) >= ?
		  AND NOT EXISTS (
			SELECT 1 FROM notification_audit a
			WHERE a.notification_id = q.id AND a.success = 1
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM notification_rehearsal_jobs j WHERE j.notification_id = q.id
		  )
		  AND (SELECT COUNT(*) FROM notification_audit a WHERE a.notification_id = q.id)
		      BETWEEN 1 AND CASE WHEN q.max_attempts > 0 THEN q.max_attempts ELSE 1 END
		ORDER BY COALESCE(q.completed_at, q.created_at), q.id
	`, triggerID, baseType, resolvedType, rawConfig, cutoff)
	if err != nil {
		return 0, 0, fmt.Errorf("query recoverable dead-letter notifications: %w", err)
	}

	type candidate struct {
		id          string
		maxAttempts int
		links       []operationaltrust.NotificationLink
		alerts      []*alerts.Alert // Firings only.
	}
	// Cap admitted rows, not the matching prefix: an old configuration
	// failure (including a legacy audit with no stored class) must not
	// consume a retry slot on every later success.
	var candidates []candidate
	for rows.Next() {
		var (
			id                 string
			maxAttempts        int
			rawLinks           string
			rowType            string
			rawAlerts          []byte
			latestFailureClass string
			latestError        string
		)
		if err := rows.Scan(&id, &maxAttempts, &rawLinks, &rowType, &rawAlerts, &latestFailureClass, &latestError); err != nil {
			_ = rows.Close()
			return 0, 0, fmt.Errorf("scan recoverable dead-letter notification: %w", err)
		}
		fc := NotificationFailureClass(strings.TrimSpace(latestFailureClass))
		if fc == "" {
			fc = ClassifyNotificationFailure(latestError)
		}
		if !fc.Retryable() {
			continue
		}
		var links []operationaltrust.NotificationLink
		if err := json.Unmarshal([]byte(rawLinks), &links); err != nil {
			_ = rows.Close()
			return 0, 0, fmt.Errorf("decode recoverable dead-letter notification links: %w", err)
		}
		item := candidate{id: id, maxAttempts: maxAttempts, links: links}
		if rowType == baseType && json.Unmarshal(rawAlerts, &item.alerts) != nil {
			item.alerts = nil // Leave damaged rows intact for the send to report.
		}
		candidates = append(candidates, item)
	}
	if err := rows.Close(); err != nil {
		return 0, 0, fmt.Errorf("close recoverable dead-letter notification rows: %w", err)
	}
	if err := rows.Err(); err != nil {
		return 0, 0, fmt.Errorf("iterate recoverable dead-letter notifications: %w", err)
	}
	newest := make(map[firingOccurrence]announcedFiring)
	for _, item := range candidates {
		announce(newest, item.id, item.alerts)
	}
	candidates = slices.DeleteFunc(candidates, func(item candidate) bool {
		for _, alert := range item.alerts {
			key, ok := occurrenceOf(alert)
			if !ok || !newest[key].covers(item.id, alert) {
				return false
			}
		}
		return len(item.alerts) > 0
	})
	candidates = candidates[:min(len(candidates), autoReplayDLQBatchLimit)]
	if len(candidates) == 0 {
		return 0, retired, nil
	}

	tx, err := nq.db.Begin()
	if err != nil {
		return 0, retired, fmt.Errorf("begin auto-replay dead-letter recovery: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, item := range candidates {
		linksJSON, err := json.Marshal(transitionNotificationLinks(item.links, operationaltrust.NotificationRetrying, now))
		if err != nil {
			return 0, retired, fmt.Errorf("encode auto-replay notification links: %w", err)
		}
		replayAttempts := item.maxAttempts - 1
		if replayAttempts < 0 {
			replayAttempts = 0
		}
		result, err := tx.Exec(`
			UPDATE notification_queue
			SET status = 'pending', attempts = ?, last_attempt = NULL,
			    last_error = NULL, next_retry_at = NULL, completed_at = NULL,
			    operational_links = ?
			WHERE id = ? AND status IN ('failed', 'dlq')
		`, replayAttempts, string(linksJSON), item.id)
		if err != nil {
			return 0, retired, fmt.Errorf("requeue recoverable dead-letter notification %s: %w", item.id, err)
		}
		if count, err := result.RowsAffected(); err == nil {
			replayed += int(count)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, retired, fmt.Errorf("commit auto-replay dead-letter recovery: %w", err)
	}
	if replayed > 0 {
		if nq.lastAutoReplay == nil {
			nq.lastAutoReplay = make(map[string]time.Time)
		}
		if len(nq.lastAutoReplay) >= 256 {
			for k, ts := range nq.lastAutoReplay {
				if now.Sub(ts) >= autoReplayDLQCooldown {
					delete(nq.lastAutoReplay, k)
				}
			}
		}
		nq.lastAutoReplay[destinationKey] = now
	}
	sending := make(map[firingOccurrence]announcedFiring)
	for _, item := range candidates {
		announce(sending, item.id, item.alerts)
	}
	if len(sending) > 0 {
		retired, err = nq.retireObsoleteFiringsNoLock(baseType, rawConfig, sending)
	}
	return replayed, retired, err
}

func (nq *NotificationQueue) resolveTerminalFailures(retry bool) (int, error) {
	if nq == nil || nq.db == nil {
		return 0, fmt.Errorf("notification queue not initialized")
	}

	nq.mu.Lock()
	affected, err := nq.resolveTerminalFailuresNoLock(retry)
	nq.mu.Unlock()
	if err != nil {
		return 0, err
	}

	// Reconcile even when no rows were affected. A prior process may already
	// have repaired the queue while leaving a persisted system alert active.
	nq.notifyDeliveryHealthChanged()
	return affected, nil
}

func (nq *NotificationQueue) resolveTerminalFailuresNoLock(retry bool) (int, error) {
	rows, err := nq.db.Query(`
		SELECT id, operational_links, type, config
		FROM notification_queue
		WHERE status IN ('failed', 'dlq') AND NOT EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1)
		ORDER BY completed_at, id
	`)
	if err != nil {
		return 0, fmt.Errorf("read retained terminal notifications: %w", err)
	}
	type terminalNotification struct {
		id    string
		links []operationaltrust.NotificationLink
	}
	terminal := make([]terminalNotification, 0)
	release := make(map[rateLimitID]struct{})
	for rows.Next() {
		var id, rawLinks, queueType string
		var config []byte
		if err := rows.Scan(&id, &rawLinks, &queueType, &config); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan retained terminal notification: %w", err)
		}
		var links []operationaltrust.NotificationLink
		if err := json.Unmarshal([]byte(rawLinks), &links); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("decode retained terminal notification links: %w", err)
		}
		if retry && len(nq.destinationRateLimits) > 0 {
			key := rateLimitFor(destinationWorkerKey(&QueuedNotification{Type: queueType, Config: config}))
			if _, waiting := nq.destinationRateLimits[key]; waiting {
				release[key] = struct{}{}
			}
		}
		terminal = append(terminal, terminalNotification{id: id, links: links})
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("close retained terminal notification rows: %w", err)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate retained terminal notifications: %w", err)
	}
	if len(terminal) == 0 {
		return 0, nil
	}

	tx, err := nq.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin terminal notification recovery: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now()
	affected := 0
	for _, notification := range terminal {
		state := operationaltrust.NotificationCancelled
		if retry {
			state = operationaltrust.NotificationRetrying
		}
		linksJSON, err := json.Marshal(transitionNotificationLinks(notification.links, state, now))
		if err != nil {
			return 0, fmt.Errorf("encode terminal notification links: %w", err)
		}

		var result sql.Result
		if retry {
			result, err = tx.Exec(`
				UPDATE notification_queue
				SET status = 'pending', attempts = 0, last_attempt = NULL,
				    last_error = NULL, next_retry_at = ?, completed_at = NULL,
				    operational_links = ?
				WHERE id = ? AND status IN ('failed', 'dlq')
			`, now.Unix(), string(linksJSON), notification.id)
		} else {
			result, err = tx.Exec(`
				UPDATE notification_queue
				SET status = 'cancelled', last_attempt = ?,
				    last_error = 'Dismissed by operator', next_retry_at = NULL,
				    completed_at = ?, operational_links = ?
				WHERE id = ? AND status IN ('failed', 'dlq')
			`, now.Unix(), now.Unix(), string(linksJSON), notification.id)
		}
		if err != nil {
			return 0, fmt.Errorf("resolve terminal notification %s: %w", notification.id, err)
		}
		if count, countErr := result.RowsAffected(); countErr == nil {
			affected += int(count)
		}
	}
	// Retry is an override for these destinations only. Commit it with the
	// rows so a failed operator action cannot lift an unrelated wait.
	for key := range release {
		if _, err := tx.Exec("DELETE FROM notification_rate_limits WHERE destination_hash = ?", key[:]); err != nil {
			return 0, fmt.Errorf("clear retried notification rate limit: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit terminal notification recovery: %w", err)
	}
	for key := range release {
		delete(nq.destinationRateLimits, key)
	}
	if retry && affected > 0 {
		nq.wake()
	}
	return affected, nil
}

// SetDeliveryHealthChangedCallback installs the monitoring-owned reconciliation
// hook. Notification delivery owns queue truth; monitoring owns its system
// alert projection, so the queue only announces that the verdict may have
// changed after committing and releasing its database lock.
func (nq *NotificationQueue) SetDeliveryHealthChangedCallback(callback func()) {
	if nq == nil {
		return
	}
	nq.mu.Lock()
	nq.deliveryHealthChanged = callback
	nq.mu.Unlock()
}

func (nq *NotificationQueue) notifyDeliveryHealthChanged() {
	if nq == nil {
		return
	}
	nq.mu.RLock()
	callback := nq.deliveryHealthChanged
	nq.mu.RUnlock()
	if callback != nil {
		callback()
	}
}

type notificationAuditFailure struct {
	message         string
	class           NotificationFailureClass
	connectionIssue string
	emailRefusal    string
}

// RecordAudit records a notification delivery attempt in the audit log,
// deriving the failure class from the error text. Prefer RecordAuditError,
// which keeps the class the sender declared.
func (nq *NotificationQueue) RecordAudit(notif *QueuedNotification, success bool, errorMsg string) error {
	failure := notificationAuditFailure{message: errorMsg}
	if !success {
		failure.class = ClassifyNotificationFailure(errorMsg)
	}
	return nq.recordAudit(notif, success, failure)
}

// RecordAuditError records a delivery attempt from the send error itself, so a
// class the sender declared reaches the audit row instead of being re-derived
// from the message. This is what keeps a destination's response body out of the
// classification decision.
func (nq *NotificationQueue) RecordAuditError(notif *QueuedNotification, success bool, sendErr error) error {
	var failure notificationAuditFailure
	if !success {
		if sendErr != nil {
			failure.message = sendErr.Error()
		}
		failure.class = ClassifyNotificationFailureError(sendErr)
		failure.connectionIssue = failure.class.ConnectionIssue(sendErr)
		var interrupted *interruptedEmailEnvelope
		if errors.As(sendErr, &interrupted) {
			// No body went out. Keep the refused step alongside the retryable
			// connection issue, without the wrapper's per-session attempt count.
			failure.emailRefusal = "recipient"
			failure.message = interrupted.Error()
		} else if step, diagnostic := failure.class.EmailRefusal(sendErr); step != "" {
			// Keep the command and reply. The queue already records the
			// delivery ID and the actual number of attempts.
			failure.emailRefusal = step
			failure.message = diagnostic
		}
	}
	return nq.recordAudit(notif, success, failure)
}

func (nq *NotificationQueue) recordAudit(notif *QueuedNotification, success bool, failure notificationAuditFailure) error {
	nq.mu.Lock()
	defer nq.mu.Unlock()
	tx, err := nq.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = nq.recordAuditWithExecutor(tx, notif, success, failure)
	if err == nil {
		err = tx.Commit()
	}
	if err == nil {
		operationaltrust.GetMetrics().ObserveNotificationDelivery(deliveryOutcome(notif.Status, success, notif.Attempts))
	}
	return err
}

type notificationAuditExecutor interface {
	Exec(string, ...any) (sql.Result, error)
}

func (nq *NotificationQueue) recordAuditWithExecutor(executor notificationAuditExecutor, notif *QueuedNotification, success bool, failure notificationAuditFailure) error {
	return nq.recordAuditAt(executor, notif, success, failure, time.Now())
}

func (nq *NotificationQueue) recordAuditAt(executor notificationAuditExecutor, notif *QueuedNotification, success bool, failure notificationAuditFailure, at time.Time) error {
	alertIdentifiers := make([]string, len(notif.Alerts))
	for i, alert := range notif.Alerts {
		if alert != nil {
			alertIdentifiers[i] = alert.ID
		}
	}
	alertIdentifiersJSON, _ := json.Marshal(alertIdentifiers)
	linksJSON, err := json.Marshal(notif.Links)
	if err != nil {
		return fmt.Errorf("failed to marshal notification links for audit: %w", err)
	}

	if success && notif.acceptedRecipients != "" {
		// Preserve the successful receipt without retaining recipient addresses
		// or the mail server's response in the shared delivery log.
		failure = notificationAuditFailure{
			class:   NotificationFailureRejected,
			message: "The mail server permanently refused some addresses. Retrying would send another copy to the others.",
		}
	}

	query := `
		INSERT INTO notification_audit
		(notification_id, type, method, status, alert_identifiers, alert_count, operational_links, attempts, success, error_message, failure_class, connection_issue, email_refusal, destination_id, payload_size, timestamp)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	result, err := executor.Exec(query,
		notif.ID,
		notif.Type,
		notif.Method,
		notif.Status,
		string(alertIdentifiersJSON),
		len(notif.Alerts),
		string(linksJSON),
		notif.Attempts,
		success,
		failure.message,
		string(failure.class),
		failure.connectionIssue,
		failure.emailRefusal,
		strings.TrimSpace(notif.DestinationID),
		notif.PayloadBytes,
		at.Unix(),
	)
	if err == nil && success {
		var auditID int64
		auditID, err = result.LastInsertId()
		if err == nil {
			err = recordAcceptedDeliveryFacts(executor, auditID, notif, at)
		}
	}
	return err
}

// GetQueueStats returns counts for the rows currently retained by the queue.
// Sent, failed, and cancelled rows are retained for seven days; dead-letter
// rows are retained for 30 days; pending and sending rows remain until they
// reach a terminal state. Callers must not present these mixed retention
// windows as a rate or as lifetime delivery history. "retrying" counts the
// pending and sending rows that already failed retryingAttentionAttempts times,
// except a given-up delivery queued again, whose earlier error is erased, or
// the failed ones at a destination that is stuck as a whole.
func (nq *NotificationQueue) GetQueueStats() (map[string]int, error) {
	nq.mu.RLock()
	defer nq.mu.RUnlock()

	query := `
		SELECT status, COUNT(*) as count,
		SUM(CASE WHEN (status IN ('pending','sending') AND last_error=?) OR (status='pending' AND EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1)) THEN 1 ELSE 0 END),
		SUM(CASE WHEN status IN ('failed','dlq') AND EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1) THEN 1 ELSE 0 END),
 SUM(CASE WHEN status='pending' AND last_error=? THEN 1 ELSE 0 END),
		SUM(CASE WHEN ((status='pending' AND attempts>=?) OR (status='sending' AND attempts>?)) AND COALESCE(last_error,'') NOT IN ('',?,?) AND NOT EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1) THEN 1 ELSE 0 END)
		FROM notification_queue
		GROUP BY status
	`

	rows, err := nq.db.Query(query, notificationSettlementPendingMessage, notificationOccurrencePendingMessage,
		retryingAttentionAttempts, retryingAttentionAttempts, notificationSettlementPendingMessage, notificationOccurrencePendingMessage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	stats := make(map[string]int)
	for rows.Next() {
		var status string
		var count int
		var unsettled, acceptedTerminal, occurrencePending, retrying int
		if err := rows.Scan(&status, &count, &unsettled, &acceptedTerminal, &occurrencePending, &retrying); err != nil {
			return nil, fmt.Errorf("scan notification queue statistics: %w", err)
		}
		stats[status] = count - acceptedTerminal
		if occurrencePending > 0 {
			stats["occurrence_pending"] += occurrencePending
		}
		if retrying > 0 {
			stats["retrying"] += retrying
		}
		unsettled += acceptedTerminal
		if unsettled > 0 {
			stats["settlement_pending"] += unsettled
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate notification queue statistics: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	stuck, err := nq.stuckDeliveriesLocked()
	if err != nil {
		return nil, err
	}
	if stuck > stats["retrying"] {
		stats["retrying"] = stuck
	}
	acceptedSending, err := nq.db.Query(`SELECT id FROM notification_queue WHERE status='sending' AND (last_error IS NULL OR last_error<>?) AND EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1)`, notificationSettlementPendingMessage)
	if err != nil {
		return nil, err
	}
	defer acceptedSending.Close()
	for acceptedSending.Next() {
		var id string
		if err := acceptedSending.Scan(&id); err != nil {
			return nil, err
		}
		if _, owned := nq.processingNotifications[id]; !owned {
			stats["settlement_pending"]++
		}
	}
	if err := acceptedSending.Err(); err != nil {
		return nil, err
	}
	return stats, nil
}

// TelemetryStats is a content-free delivery outcome aggregate. It deliberately
// excludes notification, destination, tenant, alert, and resource identities.
type TelemetryStats struct {
	Attempts   int
	Deliveries int
	// Failures counts terminal delivery failures only. Recoverable failed
	// attempts that returned to pending for retry are included in Attempts but
	// not in Failures.
	Failures       int
	FailureClasses NotificationFailureClassCounts
}

// GetTelemetryStats returns aggregate delivery activity from locally retained
// per-attempt audit rows recorded on or after since. Attempts includes retries;
// Deliveries counts successful terminal sends; Failures counts only failed or
// dead-letter terminal outcomes. Callers must not interpret a window longer
// than the queue's completed-row retention as complete.
func (nq *NotificationQueue) GetTelemetryStats(since time.Time) (TelemetryStats, error) {
	if nq == nil {
		return TelemetryStats{}, nil
	}
	if since.IsZero() {
		since = time.Now().Add(-7 * 24 * time.Hour)
	}

	nq.mu.RLock()
	defer nq.mu.RUnlock()

	var stats TelemetryStats
	err := nq.db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN success = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE
				WHEN success = 0 AND status IN ('failed', 'dlq') THEN 1
				ELSE 0
			END), 0),
			COALESCE(SUM(CASE WHEN success = 0 AND status IN ('failed', 'dlq') AND failure_class = 'authentication' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN success = 0 AND status IN ('failed', 'dlq') AND failure_class = 'rate_limited' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN success = 0 AND status IN ('failed', 'dlq') AND failure_class = 'connectivity' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN success = 0 AND status IN ('failed', 'dlq') AND failure_class = 'tls' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN success = 0 AND status IN ('failed', 'dlq') AND failure_class = 'configuration' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN success = 0 AND status IN ('failed', 'dlq') AND failure_class = 'rejected' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN success = 0 AND status IN ('failed', 'dlq') AND failure_class = 'server_error' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE
				WHEN success = 0
					AND status IN ('failed', 'dlq')
					AND COALESCE(failure_class, '') NOT IN ('authentication', 'rate_limited', 'connectivity', 'tls', 'configuration', 'rejected', 'server_error')
				THEN 1 ELSE 0
			END), 0)
		FROM notification_audit
		WHERE timestamp >= ?
	`, since.UTC().Unix()).Scan(
		&stats.Attempts,
		&stats.Deliveries,
		&stats.Failures,
		&stats.FailureClasses.Authentication,
		&stats.FailureClasses.RateLimited,
		&stats.FailureClasses.Connectivity,
		&stats.FailureClasses.TLS,
		&stats.FailureClasses.Configuration,
		&stats.FailureClasses.Rejected,
		&stats.FailureClasses.ServerError,
		&stats.FailureClasses.Unknown,
	)
	if err != nil {
		return TelemetryStats{}, fmt.Errorf("read notification telemetry aggregates: %w", err)
	}
	return stats, nil
}

// processQueue runs in background to process pending notifications
func (nq *NotificationQueue) processQueue() {
	defer nq.wg.Done()

	for {
		select {
		case <-nq.stopChan:
			return
		case <-nq.processorTicker.C:
			nq.recheckChangedHolds(time.Now())
			nq.startDeliveries()
		case <-nq.notifyChan:
			// Process immediately when notified
			nq.startDeliveries()
		}
	}
}

// SetProcessor sets the notification processor function
func (nq *NotificationQueue) SetProcessor(processor func(*QueuedNotification) error) {
	nq.mu.Lock()
	nq.processor = processor
	nq.mu.Unlock()

	if processor != nil {
		nq.wake()
	}
}

// installProcessor records the notification processor without waking the worker.
// Manager construction uses this instead of SetProcessor because construction
// runs before the owner applies saved destination configuration (webhooks,
// email, Apprise). Waking here would let an already-due persisted job be
// processed while the destination list is still empty and be terminally
// cancelled as "delivery disabled". The worker's ticker and any later enqueue
// begin delivery once configuration is present.
func (nq *NotificationQueue) installProcessor(processor func(*QueuedNotification) error) {
	nq.mu.Lock()
	nq.processor = processor
	nq.mu.Unlock()
}

// revalidatePendingOccurrences removes all ineligible members together.
// Returning after the first cancellation would make live alerts wait one
// queue tick for every cleared member. Only a durable rewrite can release
// the rest of the group for the current delivery pass.
func (nq *NotificationQueue) revalidatePendingOccurrences(notif *QueuedNotification, lifecycleProvider func(string, time.Time) alerts.NotificationOccurrenceLifecycle) (bool, error) {
	_, event := normalizeQueueType(notif.Type)
	var skip map[pendingFiringOccurrence]bool
	var ids []string
	for _, snapshot := range notif.Alerts {
		key, known := pendingFiringKey(snapshot)
		if !known {
			continue
		}
		var policyErr error
		if !snapshot.AllowsPackageNotification(event == eventResolved, lifecycleProvider) ||
			(event == eventAlert && firingAlreadyResolved(snapshot, lifecycleProvider)) {
			policyErr = ErrNotificationDeliverySkipped
		} else if event == eventAlert {
			policyErr = nq.reopenReceiptOccurrence(snapshot.ID, snapshot.StartTime, notif.ID)
		} else if lifecycleProvider != nil {
			state := lifecycleProvider(snapshot.ID, snapshot.StartTime)
			resolved, dispositionErr := receiptDisposition(snapshot)
			// An admitted legacy recovery can have unreadable optional disposition
			// metadata. That is not a storage outage or evidence of reactivation.
			// Positive current Active authority still cancels it; otherwise retain
			// its admitted resolution rather than deferring it forever.
			if state.State == alerts.NotificationOccurrenceActive || (dispositionErr == nil && activationAfterRetainedResolution(state.LatestActivationAt, resolved)) {
				_, policyErr = nq.reopenReceiptOccurrenceWithToken(snapshot.ID, snapshot.StartTime, true, notif.ID)
				// Existing recovery keeps its admitted resolution if newer lifecycle
				// authority is unavailable or already inactive. Only guarded positive
				// reactivation may cancel it.
				if errors.Is(policyErr, ErrNotificationDeliverySkipped) || errors.Is(policyErr, errNotificationOccurrenceUnavailable) {
					policyErr = nil
				}
			}
		}
		if errors.Is(policyErr, ErrNotificationDeliverySkipped) {
			if skip == nil {
				skip = make(map[pendingFiringOccurrence]bool)
			}
			skip[key] = true
			ids = append(ids, snapshot.ID)
		} else if policyErr != nil {
			return false, policyErr
		}
	}
	if len(skip) == 0 {
		return true, nil
	}
	_, err := nq.cancelOccurrenceNotifications(ids, func(candidate *alerts.Alert) bool {
		key, known := pendingFiringKey(candidate)
		return known && skip[key]
	}, event)
	if err != nil {
		return false, err
	}
	current, err := nq.reloadPending(notif.ID)
	if err != nil || current == nil {
		return false, err
	}
	*notif = *current
	return true, nil
}

// processNotification processes a single notification
func (nq *NotificationQueue) processNotification(notif *QueuedNotification) {
	if nq.paused.Load() {
		return
	}
	// Skip cancelled notifications
	if notif.Status == QueueStatusCancelled {
		log.Debug().
			Str("component", "notification_queue").
			Str("action", "skip_cancelled").
			Str("id", notif.ID).
			Str("type", notif.Type).
			Str("status", string(notif.Status)).
			Msg("Skipping cancelled notification")
		return
	}
	flight := nq.beginDelivery(notif)
	if flight == nil {
		return
	}
	healthChanged := false
	defer func() {
		nq.finishDelivery(flight)
		if healthChanged {
			nq.notifyDeliveryHealthChanged()
		}
	}()
	ack, ackErr := nq.providerAcknowledgedAt(notif.ID)
	if ackErr != nil {
		if err := nq.deferSettlement(notif, false); err != nil {
			log.Error().Err(err).Msg("Failed to defer unreadable provider acknowledgement")
		}
		healthChanged = true
		return
	}
	notif.ProviderAcceptedAt = ack
	// Obtain policy before the claim: the policy owner may have
	// lifecycle callbacks that cancel queued work. The returned evaluator is
	// immutable and must not acquire any owner locks.
	nq.mu.RLock()
	lifecycleProvider := nq.occurrenceLifecycle
	nq.mu.RUnlock()
	schedule := nq.quietHoursSnapshot()
	nq.withAlertHold(notif, &schedule)
	if notif.ProviderAcceptedAt == nil {
		ready, policyErr := nq.revalidatePendingOccurrences(notif, lifecycleProvider)
		if policyErr != nil {
			reason := notificationSettlementPendingMessage
			if errors.Is(policyErr, errNotificationOccurrenceUnavailable) || errors.Is(policyErr, errNotificationDispositionChanged) {
				reason = notificationOccurrencePendingMessage
			}
			if err := nq.deferWithReason(notif, false, reason); err != nil {
				log.Error().Err(err).Msg("Failed to defer notification lifecycle settlement")
			}
			healthChanged = true
		}
		if !ready {
			return
		}
	}
	if notif.ProviderAcceptedAt != nil {
		occurrences, err := nq.acknowledgedOccurrences(notif.ID)
		if err != nil {
			if deferErr := nq.deferSettlement(notif, false); deferErr != nil {
				log.Error().Err(deferErr).Msg("Failed to retain unreadable accepted occurrence facts")
			}
			healthChanged = true
			return
		}
		nq.mu.Lock()
		flight.alerts = occurrences
		nq.mu.Unlock()
	}
	// A worker that observes the stop begins no hold, partition or claim, so
	// its row stays pending for the next start. A worker already past this
	// check finishes normally; stopProcessing waits for it.
	if nq.stopping() || nq.paused.Load() {
		return
	}
	if _, event := normalizeQueueType(notif.Type); event == eventResolved && notif.ProviderAcceptedAt == nil {
		ready, err := nq.dropSupersededRecoveries(notif)
		if err != nil {
			log.Error().Err(err).Str("id", notif.ID).Msg("Failed to check a recovery against newer alerts")
		}
		if err != nil || !ready {
			healthChanged = err == nil
			return
		}
	}
	if (schedule.policy != nil || len(schedule.holds) > 0) && notif.ProviderAcceptedAt == nil {
		ready, err := nq.prepareQuietHoursDelivery(notif, schedule)
		if err != nil {
			log.Error().Err(err).Str("id", notif.ID).Msg("Failed to revalidate queued quiet-hours delivery")
		}
		if err != nil || !ready {
			return
		}
	}

	// A cancellation can leave a smaller group ready before a processor
	// is installed. Do not spend an attempt or strand it in sending.
	nq.mu.RLock()
	processor := nq.processor
	nq.mu.RUnlock()
	if processor == nil {
		return
	}

	// Atomically claim the pending row. A concurrent resolution may have
	// cancelled it since it was read.
	previousAttempt := notif.LastAttempt
	claimed, err := nq.claimPendingForDelivery(notif)
	if err != nil {
		log.Error().
			Err(err).
			Str("component", "notification_queue").
			Str("action", "increment_attempt_set_status").
			Str("id", notif.ID).
			Str("type", notif.Type).
			Int("attempt", notif.Attempts+1).
			Int("maxAttempts", notif.MaxAttempts).
			Msg("Failed to claim pending notification")
		return
	}
	if !claimed {
		log.Debug().
			Str("component", "notification_queue").
			Str("action", "skip_unclaimed").
			Str("id", notif.ID).
			Str("type", notif.Type).
			Msg("Skipping notification because it is no longer pending")
		return
	}
	// The claim refreshed the durable acknowledgement. The real processor
	// can add one during a new send, or return nil after local settlement
	// of one that already existed. Only the new send can prove recovery.
	alreadyAccepted := notif.ProviderAcceptedAt != nil
	err = processor(notif)
	var rateWait *webhookRateHold
	if errors.As(err, &rateWait) {
		// No HTTP attempt was made. Keep the row and its remaining attempt
		// budget until the local sender can admit another request.
		if deferErr := nq.deferWebhookRateHold(notif, rateWait.retryAt, previousAttempt); deferErr != nil {
			log.Error().Err(deferErr).Str("id", notif.ID).Msg("Failed to retain webhook rate hold")
		}
		healthChanged = true
		return
	}
	if errors.Is(err, errNotificationSettlementPending) {
		if settleErr := nq.deferSettlement(notif, true, previousAttempt); settleErr != nil {
			log.Error().Err(settleErr).Str("id", notif.ID).Msg("Failed to retain pending notification settlement")
		}
		healthChanged = true
		return
	}

	if errors.Is(err, errNotificationDeliveryPaused) {
		// Delivery was turned off after the claim. The row waits like the rest.
		reason := ""
		if notif.LastError != nil {
			reason = *notif.LastError
		}
		if deferErr := nq.deferWithReasonUntil(notif, true, reason, time.Now(), previousAttempt); deferErr != nil {
			log.Error().Err(deferErr).Str("id", notif.ID).Msg("Failed to keep a notification while delivery is off")
		}
		healthChanged = true
		return
	}
	if errors.Is(err, ErrNotificationDeliverySkipped) {
		// No provider attempt occurred. Preserve the cancellation and its reason,
		// but do not manufacture a successful (or failed) delivery audit entry.
		// Reconcile health only after the delivery has finished.
		nq.mu.Lock()
		cancelErr := nq.updateNotificationStatusNoLock(notif.ID, QueueStatusCancelled, err.Error(), time.Now())
		nq.mu.Unlock()
		if cancelErr != nil {
			log.Error().Err(cancelErr).Str("id", notif.ID).Msg("Failed to cancel skipped notification")
		} else {
			healthChanged = true
		}
		return
	}

	success := err == nil
	errorMsg := ""
	failureClass := NotificationFailureClass("")
	if err != nil {
		errorMsg = err.Error()
		failureClass = ClassifyNotificationFailureError(err)
	}

	if success {
		if !alreadyAccepted {
			if clearErr := nq.clearDestinationRateLimit(destinationWorkerKey(notif)); clearErr != nil {
				log.Error().Err(clearErr).Msg("Failed to clear notification rate limit after delivery")
			}
		}
		// Mark as sent
		if err := nq.UpdateStatus(notif.ID, QueueStatusSent, ""); err != nil {
			log.Error().
				Err(err).
				Str("component", "notification_queue").
				Str("action", "mark_sent").
				Str("id", notif.ID).
				Str("type", notif.Type).
				Int("attempt", notif.Attempts).
				Msg("Failed to update notification status to sent")
			if notif.ProviderAcceptedAt != nil {
				if settleErr := nq.deferSettlement(notif, false); settleErr != nil {
					log.Error().Err(settleErr).Str("id", notif.ID).Msg("Failed to retain acknowledged queue completion")
				}
				healthChanged = true
				return
			}
		} else {
			healthChanged = notif.ProviderAcceptedAt != nil || notif.Attempts > 1 || (notif.LastError != nil && *notif.LastError != "")
			completedAt := time.Now()
			notif.Status = QueueStatusSent
			notif.CompletedAt = &completedAt
			notif.Links = transitionNotificationLinks(
				notif.Links,
				operationaltrust.NotificationDelivered,
				completedAt,
			)
		}
		log.Info().
			Str("component", "notification_queue").
			Str("action", "send_success").
			Str("id", notif.ID).
			Str("type", notif.Type).
			Int("attempt", notif.Attempts).
			Int("maxAttempts", notif.MaxAttempts).
			Msg("Notification sent successfully")
	} else {
		retryAfter, _ := RetryAfterFromError(err)
		backoff := calculateBackoffForRetry(notif.Attempts, failureClass, retryAfter)
		nextRetry := queueDeadline(time.Now().Add(backoff))
		if notif.ProviderAcceptedAt == nil && failureClass == NotificationFailureRateLimited {
			if saveErr := nq.noteDestinationRateLimit(destinationWorkerKey(notif), nextRetry); saveErr != nil {
				log.Error().Err(saveErr).Msg("Failed to save notification rate limit for restart")
			}
		}
		// A per-message retry minimum does not extend a destination-wide hold.
		if notif.NextRetryAt != nil && notif.NextRetryAt.After(nextRetry) {
			nextRetry = *notif.NextRetryAt
		}
		// Check if we should retry or move to DLQ. A deterministic failure
		// class is dead-lettered on the spot: retrying an authentication,
		// configuration, or rejection verdict cannot change the answer, and
		// only delays the dead letter the operator needs to act on.
		retryable := failureClass.Retryable()
		if notif.Attempts >= attemptBudget(err, notif.MaxAttempts) || !retryable {
			isolated := false
			if notif.ProviderAcceptedAt == nil && isGroupedPayloadRejection(notif.Type, err) {
				var isoErr error
				isolated, isoErr = nq.isolateRejectedGroup(notif, errorMsg)
				if isoErr != nil {
					log.Error().
						Err(isoErr).
						Str("component", "notification_queue").
						Str("action", "isolate_rejected_group").
						Str("id", notif.ID).
						Str("type", notif.Type).
						Int("alertCount", len(notif.Alerts)).
						Msg("Failed to isolate rejected notification, moving batch to DLQ")
				}
			}
			if isolated {
				log.Warn().
					Str("component", "notification_queue").
					Str("action", "isolate_rejected_group").
					Str("id", notif.ID).
					Str("type", notif.Type).
					Int("alertCount", len(notif.Alerts)).
					Str("failureClass", string(failureClass)).
					Str("error", errorMsg).
					Msg("grouped payload rejected, split batch to isolate the refused alert")
			} else if dlqErr := nq.updateStatus(notif.ID, QueueStatusDLQ, errorMsg, false); dlqErr != nil {
				log.Error().
					Err(dlqErr).
					Str("component", "notification_queue").
					Str("action", "move_to_dlq").
					Str("id", notif.ID).
					Str("type", notif.Type).
					Int("attempt", notif.Attempts).
					Int("maxAttempts", notif.MaxAttempts).
					Msg("Failed to move notification to DLQ")
			} else {
				healthChanged = true
				completedAt := time.Now()
				notif.Status = QueueStatusDLQ
				notif.CompletedAt = &completedAt
				notif.Links = transitionNotificationLinks(
					notif.Links,
					operationaltrust.NotificationDeadLetter,
					completedAt,
				)
				deadLetterReason := "max_retries_exhausted"
				if !retryable {
					deadLetterReason = "failure_class_not_retryable"
				}
				log.Warn().
					Str("component", "notification_queue").
					Str("action", "move_to_dlq").
					Str("id", notif.ID).
					Str("type", notif.Type).
					Int("attempts", notif.Attempts).
					Int("maxAttempts", notif.MaxAttempts).
					Str("failureClass", string(failureClass)).
					Str("deadLetterReason", deadLetterReason).
					Str("error", errorMsg).
					Msg("notification moved to DLQ")
			}
		} else {
			if retryErr := nq.scheduleRetryForRecipients(notif.ID, notif.Attempts, nextRetry, errorMsg, false, remainingEmailRecipients(err)); retryErr != nil {
				log.Error().
					Err(retryErr).
					Str("component", "notification_queue").
					Str("action", "schedule_retry").
					Str("id", notif.ID).
					Str("type", notif.Type).
					Int("attempt", notif.Attempts).
					Int("maxAttempts", notif.MaxAttempts).
					Msg("Failed to schedule retry")
			} else {
				healthChanged = true
				notif.Status = QueueStatusPending
				notif.Links = transitionNotificationLinks(
					notif.Links,
					operationaltrust.NotificationRetrying,
					time.Now(),
				)
				log.Warn().
					Str("component", "notification_queue").
					Str("action", "schedule_retry").
					Str("id", notif.ID).
					Str("type", notif.Type).
					Int("attempt", notif.Attempts).
					Int("maxAttempts", notif.MaxAttempts).
					Str("error", errorMsg).
					Msg("notification failed, scheduled for retry")
			}
		}
	}

	if persistedLinks, linksErr := nq.getNotificationLinks(notif.ID); linksErr != nil {
		log.Error().
			Err(linksErr).
			Str("component", "notification_queue").
			Str("action", "read_links_for_audit").
			Str("id", notif.ID).
			Msg("Failed to read persisted notification links for audit")
	} else {
		notif.Links = persistedLinks
	}
	if success && !alreadyAccepted && notif.Status == QueueStatusSent && !nq.stopping() {
		replayed, replayErr := nq.replayRecoverableDeadLettersForDestination(notif)
		if replayErr != nil {
			log.Error().
				Err(replayErr).
				Str("component", "notification_queue").
				Str("action", "auto_replay_dlq_on_recovery").
				Str("id", notif.ID).
				Str("type", notif.Type).
				Msg("Failed to auto-replay recoverable dead-letter notifications")
		}
		healthChanged = healthChanged || replayed > 0
	}
	if notif.ProviderAcceptedAt != nil {
		return
	}
	var acknowledgementError *notificationAcknowledgementError
	auditSuccess, auditCause := success, err
	auditNotification := notif
	if errors.As(err, &acknowledgementError) {
		auditSuccess, auditCause = true, nil
		accepted := *notif
		accepted.Status = QueueStatusSent
		accepted.Links = transitionNotificationLinks(notif.Links, operationaltrust.NotificationDelivered, time.Now())
		auditNotification = &accepted
	}
	if auditErr := nq.RecordAuditError(auditNotification, auditSuccess, auditCause); auditErr != nil {
		log.Error().
			Err(auditErr).
			Str("component", "notification_queue").
			Str("action", "record_audit").
			Str("id", notif.ID).
			Str("type", notif.Type).
			Int("attempt", notif.Attempts).
			Int("maxAttempts", notif.MaxAttempts).
			Msg("Failed to record audit")
		if acknowledgementError != nil {
			nq.mu.Lock()
			_, markErr := nq.db.Exec(`UPDATE notification_queue SET last_error=? WHERE id=? AND status='pending'`, notificationSettlementPendingMessage, notif.ID)
			nq.mu.Unlock()
			if markErr != nil {
				log.Error().Err(markErr).Msg("Failed to report unavailable notification acknowledgement storage")
			}
		}
	} else if acknowledgementError != nil {
		at := time.Now()
		notif.ProviderAcceptedAt = &at
		if err := nq.deferSettlement(notif, false); err != nil {
			log.Error().Err(err).Msg("Failed to retain acknowledged notification settlement")
		}
	}
}

// cleanupOldEntries removes old completed notifications
func (nq *NotificationQueue) cleanupOldEntries() {
	defer nq.wg.Done()

	for {
		select {
		case <-nq.stopChan:
			return
		case <-nq.cleanupTicker.C:
			nq.performCleanup()
		}
	}
}

// performCleanup removes notifications older than retention period
func (nq *NotificationQueue) performCleanup() {
	if err := nq.expireRehearsals(); err != nil {
		log.Error().Msg("Failed to expire notification rehearsal evidence")
	}
	nq.cleanupDeliveryReceipts()
	if err := nq.cleanupDestinationRateLimits(); err != nil {
		log.Error().Err(err).Msg("Failed to remove expired notification rate limits")
	}
	var diagnostics []func()
	healthChanged := false
	nq.mu.Lock()

	// Keep completed/failed for 7 days, DLQ for 30 days
	completedCutoff := time.Now().Add(-7 * 24 * time.Hour).Unix()
	dlqCutoff := time.Now().Add(-30 * 24 * time.Hour).Unix()

	// Delete audit records for notifications about to be cleaned up (FK constraint)
	auditCleanup := `DELETE FROM notification_audit WHERE notification_id IN (
		SELECT id FROM notification_queue WHERE status IN ('sent', 'failed', 'cancelled') AND completed_at < ? AND (status<>'failed' OR NOT EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1))
	)`
	if _, err := nq.db.Exec(auditCleanup, completedCutoff); err != nil {
		cleanupErr := err
		diagnostics = append(diagnostics, func() {
			log.Error().
				Err(cleanupErr).
				Str("component", "notification_queue").
				Str("action", "cleanup_audit_for_completed").
				Msg("Failed to cleanup audit records for completed notifications")
		})
	}

	// Clean completed/sent/failed/cancelled
	query := `DELETE FROM notification_queue WHERE status IN ('sent', 'failed', 'cancelled') AND completed_at < ? AND (status<>'failed' OR NOT EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1))`
	result, err := nq.db.Exec(query, completedCutoff)
	if err != nil {
		cleanupErr := err
		diagnostics = append(diagnostics, func() {
			log.Error().
				Err(cleanupErr).
				Str("component", "notification_queue").
				Str("action", "cleanup_completed_notifications").
				Int64("completedCutoff", completedCutoff).
				Msg("Failed to cleanup old notifications")
		})
	} else {
		if rows, _ := result.RowsAffected(); rows > 0 {
			healthChanged = true
			deletedRows := rows
			diagnostics = append(diagnostics, func() {
				log.Info().
					Str("component", "notification_queue").
					Str("action", "cleanup_completed_notifications").
					Int64("count", deletedRows).
					Int64("completedCutoff", completedCutoff).
					Msg("Cleaned up old completed notifications")
			})
		}
	}

	// Delete audit records for DLQ notifications about to be cleaned up (FK constraint)
	auditCleanup = `DELETE FROM notification_audit WHERE notification_id IN (
		SELECT id FROM notification_queue WHERE status = 'dlq' AND completed_at < ? AND NOT EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1)
	)`
	if _, err = nq.db.Exec(auditCleanup, dlqCutoff); err != nil {
		cleanupErr := err
		diagnostics = append(diagnostics, func() {
			log.Error().
				Err(cleanupErr).
				Str("component", "notification_queue").
				Str("action", "cleanup_audit_for_dlq").
				Msg("Failed to cleanup audit records for DLQ notifications")
		})
	}

	// Clean old DLQ entries
	query = `DELETE FROM notification_queue WHERE status = 'dlq' AND completed_at < ? AND NOT EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1)`
	result, err = nq.db.Exec(query, dlqCutoff)
	if err != nil {
		cleanupErr := err
		diagnostics = append(diagnostics, func() {
			log.Error().
				Err(cleanupErr).
				Str("component", "notification_queue").
				Str("action", "cleanup_dlq_entries").
				Int64("dlqCutoff", dlqCutoff).
				Msg("Failed to cleanup old DLQ entries")
		})
	} else {
		if rows, _ := result.RowsAffected(); rows > 0 {
			healthChanged = true
			deletedRows := rows
			diagnostics = append(diagnostics, func() {
				log.Info().
					Str("component", "notification_queue").
					Str("action", "cleanup_dlq_entries").
					Int64("count", deletedRows).
					Int64("dlqCutoff", dlqCutoff).
					Msg("Cleaned up old DLQ entries")
			})
		}
	}

	// Clean old audit logs (keep 30 days)
	auditCutoff := time.Now().Add(-30 * 24 * time.Hour).Unix()
	query = `DELETE FROM notification_audit WHERE timestamp < ? AND NOT EXISTS (SELECT 1 FROM notification_queue q WHERE q.id=notification_audit.notification_id AND q.status IN ('pending','sending','failed','dlq'))`
	result, err = nq.db.Exec(query, auditCutoff)
	if err != nil {
		cleanupErr := err
		diagnostics = append(diagnostics, func() {
			log.Error().
				Err(cleanupErr).
				Str("component", "notification_queue").
				Str("action", "cleanup_audit_logs").
				Int64("auditCutoff", auditCutoff).
				Msg("Failed to cleanup old audit logs")
		})
	} else {
		if rows, _ := result.RowsAffected(); rows > 0 {
			deletedRows := rows
			diagnostics = append(diagnostics, func() {
				log.Debug().
					Str("component", "notification_queue").
					Str("action", "cleanup_audit_logs").
					Int64("count", deletedRows).
					Int64("auditCutoff", auditCutoff).
					Msg("Cleaned up old audit logs")
			})
		}
	}
	nq.mu.Unlock()

	if healthChanged {
		nq.notifyDeliveryHealthChanged()
	}
	for _, logDiagnostic := range diagnostics {
		logDiagnostic()
	}
}

// stopping reports whether processing has begun to stop. Queues built
// without a stop channel are never stopping.
func (nq *NotificationQueue) stopping() bool {
	select {
	case <-nq.stopChan:
		return true
	default:
		return false
	}
}

// stopProcessing ends delivery work but keeps storage open. Workers that
// observe the stop leave their rows pending for the next start; a worker
// already past that check finishes its hold, partition or attempt and records
// the outcome before this returns. Stop calls it, and an owner that must
// withdraw delivery permission calls it first so no worker sees that change.
func (nq *NotificationQueue) stopProcessing() {
	nq.stopProcessingOnce.Do(func() {
		close(nq.stopChan)
		log.Info().Str("component", "notification_queue").Msg("Stopping notification queue processing")
		nq.wg.Wait()

		nq.processorTicker.Stop()
		nq.cleanupTicker.Stop()
	})
}

// Stop gracefully stops the queue processor
func (nq *NotificationQueue) Stop() error {
	nq.stopOnce.Do(func() {
		nq.stopProcessing()

		if err := nq.db.Close(); err != nil {
			nq.stopErr = fmt.Errorf("failed to close database: %w", err)
			return
		}

		log.Info().Msg("Notification queue stopped")
	})

	return nq.stopErr
}

// calculateBackoff calculates the progressive retry delay for an attempt.
// Early retries stay fast (1s, 2s, 4s) for transient blips and rehearsals,
// while later retries stretch across ~33 minutes so brief outages recover
// without flooding or dead-lettering alerts.
func calculateBackoff(attempt int) time.Duration {
	schedule := [...]time.Duration{
		1 * time.Second,
		2 * time.Second,
		4 * time.Second,
		30 * time.Second,
		2 * time.Minute,
		5 * time.Minute,
		10 * time.Minute,
		15 * time.Minute,
	}
	if attempt <= 0 {
		return schedule[0]
	}
	if attempt >= len(schedule) {
		return schedule[len(schedule)-1]
	}
	return schedule[attempt]
}

// calculateBackoffForClass enforces at least a 60-second breather from attempt
// 3 onward for rate-limited destinations so persistent 429s cool down cleanly.
func calculateBackoffForClass(attempt int, failureClass NotificationFailureClass) time.Duration {
	backoff := calculateBackoff(attempt)
	if failureClass == NotificationFailureRateLimited && attempt >= 3 && backoff < 60*time.Second {
		return 60 * time.Second
	}
	return backoff
}

// calculateBackoffForRetry respects a bounded server-provided Retry-After hint
// when it exceeds the queue's own attempt/class backoff.
func calculateBackoffForRetry(attempt int, failureClass NotificationFailureClass, retryAfter time.Duration) time.Duration {
	backoff := calculateBackoffForClass(attempt, failureClass)
	if retryAfter <= 0 {
		return backoff
	}
	if retryAfter > maxNotificationRetryAfter {
		retryAfter = maxNotificationRetryAfter
	}
	if retryAfter > backoff {
		return retryAfter
	}
	return backoff
}

// CancelByAlertIdentifiers suppresses queued firing notifications for resolved
// alerts while preserving unrelated alerts in the same grouped queue row. It
// returns the number of matched firing-alert entries removed from rows that
// were still waiting for delivery ('pending'). Entries in rows already
// mid-send ('sending') are cancelled best-effort but not counted, because
// their delivery may still complete. Failed/dead-lettered firing entries are
// also suppressed so operator retry cannot resurrect a resolved incident;
// these do not contribute to the pending-only return count.
func (nq *NotificationQueue) CancelByAlertIdentifiers(alertIdentifiers []string) (int, error) {
	alertIdentifiers = normalizeAlertIdentifiers(alertIdentifiers)
	identifiers := make(map[string]struct{}, len(alertIdentifiers))
	for _, id := range alertIdentifiers {
		identifiers[id] = struct{}{}
	}
	return nq.cancelAlertNotifications(alertIdentifiers, func(alert *alerts.Alert) bool {
		_, matched := identifiers[alert.ID]
		return matched
	})
}

// CancelByAlertOccurrence retires only the resolved occurrence's firing work.
// Missing occurrence identity must never widen into ID-wide cancellation.
// The same in-flight, terminal-row handling and audit retention apply.
func (nq *NotificationQueue) CancelByAlertOccurrence(alertID string, start time.Time) (int, error) {
	alertID = strings.TrimSpace(alertID)
	if alertID == "" || start.IsZero() {
		return 0, nil
	}
	return nq.cancelAlertNotifications([]string{alertID}, func(alert *alerts.Alert) bool {
		return alert.ID == alertID && alert.StartTime.Equal(start)
	}, func() error { return nq.markReceiptOccurrenceResolvedLocked(alertID, start, time.Now()) })
}

func (nq *NotificationQueue) cancelAlertNotifications(alertIdentifiers []string, matches func(*alerts.Alert) bool, settle ...func() error) (int, error) {
	return nq.cancelOccurrenceNotifications(alertIdentifiers, matches, eventAlert, settle...)
}

func (nq *NotificationQueue) cancelOccurrenceNotifications(alertIdentifiers []string, matches func(*alerts.Alert) bool, event notificationEvent, settle ...func() error) (int, error) {
	return nq.cancelOccurrenceNotificationsGuarded(alertIdentifiers, matches, event, nil, settle...)
}

func (nq *NotificationQueue) cancelOccurrenceNotificationsGuarded(alertIdentifiers []string, matches func(*alerts.Alert) bool, event notificationEvent, guard func() (bool, error), settle ...func() error) (int, error) {
	return nq.cancelNotifications(alertIdentifiers, matches, event, nil, true, guard, settle...)
}

// cancelNotifications never waits for a send. With noteInFlight, a row that is
// being sent keeps its state and the send repeats the cancellation for it when
// it returns (see finishDelivery). A set of rows limits it to those row IDs.
func (nq *NotificationQueue) cancelNotifications(alertIdentifiers []string, matches func(*alerts.Alert) bool, event notificationEvent, only map[string]bool, noteInFlight bool, guard func() (bool, error), settle ...func() error) (count int, err error) {
	if len(alertIdentifiers) == 0 {
		return 0, nil
	}
	healthChanged := false
	var diagnostics []func()
	nq.mu.Lock()
	defer func() {
		for _, complete := range settle {
			err = errors.Join(err, complete())
		}
		nq.mu.Unlock()
		if healthChanged {
			nq.notifyDeliveryHealthChanged()
		}
		for _, logDiagnostic := range diagnostics {
			logDiagnostic()
		}
	}()

	if guard != nil {
		allowed, guardErr := guard()
		if guardErr != nil {
			settle = nil
			return 0, guardErr
		}
		if !allowed {
			settle = nil
			return 0, nil
		}
	}
	if noteInFlight {
		nq.noteEndedFlightsLocked(event, matches, settle)
	}
	query := `
		SELECT id, type, status, alerts, operational_links
		FROM notification_queue
		WHERE status IN ('pending', 'sending', 'failed', 'dlq') AND NOT EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1)
	`

	rows, err := nq.db.Query(query)
	if err != nil {
		return 0, fmt.Errorf("failed to query notifications for cancellation: %w", err)
	}

	type queuedAlertCancellation struct {
		notificationID string
		remaining      []*alerts.Alert
		remainingLinks []operationaltrust.NotificationLink
	}

	var toCancelIDs []string
	var toRewrite []queuedAlertCancellation
	suppressedAlertCount := 0
	suppressedPendingAlertCount := 0

	for rows.Next() {
		var notifID string
		var notifType string
		var notifStatus string
		var alertsJSON []byte
		var linksJSON []byte
		if err := rows.Scan(
			&notifID,
			&notifType,
			&notifStatus,
			&alertsJSON,
			&linksJSON,
		); err != nil {
			scanErr := err
			diagnostics = append(diagnostics, func() {
				log.Error().
					Err(scanErr).
					Str("component", "notification_queue").
					Str("action", "cancel_scan_notification").
					Msg("Failed to scan notification for cancellation")
			})
			continue
		}
		if only != nil && !only[notifID] {
			continue
		}
		_, rowEvent := normalizeQueueType(notifType)
		if rowEvent != event || (event == eventAlert && !queueTypeCancelableOnAlertResolution(notifType)) {
			continue
		}

		var queuedAlerts []*alerts.Alert
		if err := json.Unmarshal(alertsJSON, &queuedAlerts); err != nil {
			unmarshalErr := err
			id := notifID
			diagnostics = append(diagnostics, func() {
				log.Error().
					Err(unmarshalErr).
					Str("component", "notification_queue").
					Str("action", "cancel_unmarshal_alerts").
					Str("notifID", id).
					Msg("Failed to unmarshal alerts for cancellation check")
			})
			continue
		}
		var links []operationaltrust.NotificationLink
		if err := json.Unmarshal(linksJSON, &links); err != nil {
			unmarshalErr := err
			id := notifID
			diagnostics = append(diagnostics, func() {
				log.Error().
					Err(unmarshalErr).
					Str("component", "notification_queue").
					Str("action", "cancel_unmarshal_links").
					Str("notifID", id).
					Msg("Failed to unmarshal operational links for cancellation check")
			})
			continue
		}

		remainingAlerts := make([]*alerts.Alert, 0, len(queuedAlerts))
		removedLinkKeys := make(map[string]struct{})
		matchedAlertCount := 0
		for _, alert := range queuedAlerts {
			if alert == nil {
				remainingAlerts = append(remainingAlerts, alert)
				continue
			}
			if matches(alert) {
				matchedAlertCount++
				if alert.OperationalRecord != nil && alert.LatestTransition != nil {
					removedLinkKeys[alert.OperationalRecord.ID+"\x00"+alert.LatestTransition.ID] = struct{}{}
				}
				continue
			}
			remainingAlerts = append(remainingAlerts, alert)
		}
		if matchedAlertCount == 0 {
			continue
		}
		if _, owned := nq.processingNotifications[notifID]; owned && notifStatus == string(QueueStatusSending) {
			continue
		}

		suppressedAlertCount += matchedAlertCount
		if notifStatus == string(QueueStatusPending) {
			suppressedPendingAlertCount += matchedAlertCount
		}
		if len(remainingAlerts) == 0 {
			toCancelIDs = append(toCancelIDs, notifID)
			continue
		}
		remainingLinks := make([]operationaltrust.NotificationLink, 0, len(links))
		for _, link := range links {
			key := link.OperationalRecordID + "\x00" + link.TransitionID
			if _, removed := removedLinkKeys[key]; removed {
				continue
			}
			remainingLinks = append(remainingLinks, link)
		}
		toRewrite = append(toRewrite, queuedAlertCancellation{
			notificationID: notifID,
			remaining:      remainingAlerts,
			remainingLinks: remainingLinks,
		})
	}

	rowsErr := rows.Err()
	rows.Close() // Release connection before executing updates
	if rowsErr != nil {
		return 0, fmt.Errorf("error iterating notifications for cancellation: %w", rowsErr)
	}

	if len(toRewrite) > 0 {
		updateAlertsQuery := `
			UPDATE notification_queue
			SET alerts = ?, operational_links = ?
			WHERE id = ?
		`
		for _, rewrite := range toRewrite {
			alertsJSON, err := json.Marshal(rewrite.remaining)
			if err != nil {
				return 0, fmt.Errorf("failed to marshal remaining alerts for %s: %w", rewrite.notificationID, err)
			}
			linksJSON, err := json.Marshal(rewrite.remainingLinks)
			if err != nil {
				return 0, fmt.Errorf("failed to marshal remaining links for %s: %w", rewrite.notificationID, err)
			}
			if _, err := nq.db.Exec(
				updateAlertsQuery,
				string(alertsJSON),
				string(linksJSON),
				rewrite.notificationID,
			); err != nil {
				return 0, fmt.Errorf("failed to rewrite queued notification %s after alert resolution: %w", rewrite.notificationID, err)
			}
		}
	}

	if len(toCancelIDs) > 0 {
		reason := "Alert resolved"
		if event == eventResolved {
			reason = "Alert reopened"
		}
		for _, notifID := range toCancelIDs {
			if err := nq.updateNotificationStatusNoLock(
				notifID,
				QueueStatusCancelled,
				reason,
				time.Now(),
			); err != nil {
				cancelErr := err
				id := notifID
				diagnostics = append(diagnostics, func() {
					log.Error().
						Err(cancelErr).
						Str("component", "notification_queue").
						Str("action", "cancel_mark_notification").
						Str("notifID", id).
						Msg("Failed to mark notification as cancelled")
				})
				return 0, fmt.Errorf("cancel resolved notification %s: %w", notifID, err)
			}
			healthChanged = true
		}
	}

	if suppressedAlertCount > 0 {
		suppressedTotal := suppressedAlertCount
		suppressedPending := suppressedPendingAlertCount
		cancelledRows := len(toCancelIDs)
		rewrittenRows := len(toRewrite)
		identifiers := append([]string(nil), alertIdentifiers...)
		diagnostics = append(diagnostics, func() {
			log.Info().
				Str("component", "notification_queue").
				Str("action", "cancel_alert_identifiers").
				Int("suppressedAlertCount", suppressedTotal).
				Int("suppressedPendingAlertCount", suppressedPending).
				Int("cancelledRows", cancelledRows).
				Int("rewrittenRows", rewrittenRows).
				Strs("alertIdentifiers", identifiers).
				Msg("suppressed resolved alerts in queued notifications")
		})
	}

	return suppressedPendingAlertCount, nil
}

func queueTypeCancelableOnAlertResolution(notifType string) bool {
	_, event := normalizeQueueType(notifType)
	return event != eventResolved
}

// CancelByTypes marks queued notifications of the given types as cancelled.
func (nq *NotificationQueue) CancelByTypes(types []string, reason string) error {
	if len(types) == 0 {
		return nil
	}
	if strings.TrimSpace(reason) == "" {
		reason = "Notification destination disabled"
	}

	var cancelledCount int
	nq.mu.Lock()
	defer func() {
		nq.mu.Unlock()
		if cancelledCount > 0 {
			nq.notifyDeliveryHealthChanged()
			log.Info().
				Str("component", "notification_queue").
				Str("action", "cancel_types").
				Int("count", cancelledCount).
				Strs("types", types).
				Str("reason", reason).
				Msg("cancelled queued notifications by type")
		}
	}()

	placeholders := make([]string, len(types))
	args := make([]any, 0, len(types))
	for i, notifType := range types {
		placeholders[i] = "?"
		args = append(args, notifType)
	}

	query := fmt.Sprintf(`
		SELECT id, status
		FROM notification_queue
		WHERE status IN ('pending', 'sending') AND NOT EXISTS(SELECT 1 FROM notification_audit a WHERE a.notification_id=notification_queue.id AND a.success=1)
		  AND type IN (%s)
	`, strings.Join(placeholders, ","))

	rows, err := nq.db.Query(query, args...)
	if err != nil {
		return fmt.Errorf("failed to query notifications by type: %w", err)
	}
	var notificationIDs []string
	for rows.Next() {
		var id, status string
		if err := rows.Scan(&id, &status); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan notification by type: %w", err)
		}
		if _, owned := nq.processingNotifications[id]; owned && status == string(QueueStatusSending) {
			continue
		}
		notificationIDs = append(notificationIDs, id)
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return fmt.Errorf("iterate notifications by type: %w", rowsErr)
	}

	for _, id := range notificationIDs {
		if err := nq.updateNotificationStatusNoLock(
			id,
			QueueStatusCancelled,
			reason,
			time.Now(),
		); err != nil {
			return fmt.Errorf("cancel notification %s by type: %w", id, err)
		}
	}

	cancelledCount = len(notificationIDs)
	return nil
}
