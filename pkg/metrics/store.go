// Package metrics provides persistent storage for time-series metrics data
// using SQLite for durability across restarts.
package metrics

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
	sqlite "modernc.org/sqlite"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/securityutil"
	pdb "github.com/rcourtman/pulse-go-rewrite/pkg/db"
)

const (
	privateDirPerm = 0o700
)

// SQLite result codes for transient lock conditions. The modernc driver
// surfaces these as *sqlite.Error, and its message text is e.g.
// "database is locked (5) (SQLITE_BUSY)", so callers must match the code
// rather than a bare "database is locked" string.
const (
	sqliteCodeBusy              = 5
	sqliteCodeLocked            = 6
	sqliteCodeBusyRecovery      = sqliteCodeBusy | (1 << 8)
	sqliteCodeBusySnapshot      = sqliteCodeBusy | (2 << 8)
	sqliteCodeBusyTimeout       = sqliteCodeBusy | (3 << 8)
	sqliteCodeLockedSharedCache = sqliteCodeLocked | (1 << 8)
	sqliteCodeLockedVTab        = sqliteCodeLocked | (2 << 8)
)

// isRetryableWriteError reports whether err is a transient SQLite lock or a
// closed pool connection that should be retried rather than dropped. The
// previous exact string comparison against "database is locked" never matched
// the modernc driver's actual message, so a busy writer dropped its batch
// immediately instead of backing off.
func isRetryableWriteError(err error) bool {
	if err == nil {
		return false
	}

	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() {
		case sqliteCodeBusy,
			sqliteCodeLocked,
			sqliteCodeBusyRecovery,
			sqliteCodeBusySnapshot,
			sqliteCodeBusyTimeout,
			sqliteCodeLockedSharedCache,
			sqliteCodeLockedVTab:
			return true
		}
	}

	message := strings.ToLower(err.Error())
	return strings.Contains(message, "database is locked") ||
		strings.Contains(message, "sqlite_busy") ||
		strings.Contains(message, "sqlite_locked") ||
		strings.Contains(message, "database table is locked") ||
		message == "sql: database is closed"
}

// Tier represents the granularity of stored metrics
type Tier string

const (
	TierRaw    Tier = "raw"    // Raw data, ~5s intervals
	TierMinute Tier = "minute" // 1-minute averages
	TierHourly Tier = "hourly" // 1-hour averages
	TierDaily  Tier = "daily"  // 1-day averages
)

// MetricPoint represents a single metric data point
type MetricPoint struct {
	Timestamp time.Time
	Value     float64
	Min       float64 // For aggregated data
	Max       float64 // For aggregated data
}

// StoreConfig holds configuration for the metrics store
type StoreConfig struct {
	DBPath          string
	WriteBufferSize int           // Number of records to buffer before batch write
	FlushInterval   time.Duration // Max time between flushes
	RollupInterval  time.Duration // How often to aggregate raw samples into coarser tiers
	RetentionRaw    time.Duration // How long to keep raw data
	RetentionMinute time.Duration // How long to keep minute data
	RetentionHourly time.Duration // How long to keep hourly data
	RetentionDaily  time.Duration // How long to keep daily data
	BusyTimeout     time.Duration // SQLite busy_timeout override (defaults to 30s)
}

// rawRollupMinAge is how old raw samples must be before they are rolled up
// into the minute tier. The rollup checkpoint moves past each processed minute
// and inserts with OR IGNORE, so a minute rolled up before all its buffered
// samples are written stays incomplete: the buffered flush interval must stay
// well inside this age.
const rawRollupMinAge = 5 * time.Minute

const (
	minRollupInterval     = 5 * time.Minute
	defaultRollupInterval = 15 * time.Minute
	maxRollupChunkWindow  = 5 * time.Minute
	maxRollupChunksPerRun = 128

	// writeBatchBeginAttempts bounds how many times a metrics write batch
	// retries a busy transaction before it is dropped. Five attempts is enough
	// for the steady-state WAL writer.
	writeBatchBeginAttempts = 5
	// startupMaintenanceBeginAttempts extends that budget while the one-time
	// startup maintenance holds the SQLite write lock. The deferred
	// identity-index rebuild and the auto-vacuum VACUUM can hold the lock for
	// minutes on a large legacy database; the steady-state budget would drop
	// every batch enqueued during an upgrade. Each attempt may itself wait
	// busy_timeout (30s), so this covers roughly half an hour, matching
	// migrateAutoVacuum's context deadline.
	startupMaintenanceBeginAttempts = 70
	// maxWriteRetryBackoff caps the sleep between write attempts so a fast
	// non-lock failure cannot spin.
	maxWriteRetryBackoff = 2 * time.Second

	// defaultWriteTxTimeout bounds any single write transaction executed by the
	// background ingestion worker. It exceeds busy_timeout (30s) so ordinary
	// SQLite lock contention still returns SQLITE_BUSY and retries cleanly,
	// while a stalled statement or commit is interrupted instead of holding the
	// WAL write lock indefinitely.
	defaultWriteTxTimeout  = 45 * time.Second
	shutdownWriteTxTimeout = 4 * time.Second
	defaultShutdownTimeout = 5 * time.Second

	// Maintenance operation budgets. All maintenance queries derive from the
	// store's maintCtx so Close cancels them immediately.
	maintenanceReadTimeout  = 30 * time.Second
	maintenanceWriteTimeout = 2 * time.Minute
	startupMaintenanceLimit = 30 * time.Minute
	// startupMaintenanceMaxSuppression caps how long startup maintenance can
	// suppress ingestion stall reporting so a hung startup migration cannot
	// hide an indefinite write stall.
	startupMaintenanceMaxSuppression = 35 * time.Minute

	statsCountQueryTimeout = 5 * time.Second

	// Independent stall watcher settings.
	defaultStallCheckInterval = 30 * time.Second
	maxStallStackBytes        = 32 * 1024
	maxRawGoroutineStackBytes = 2 * 1024 * 1024

	// DefaultIngestionStallAfter is how long an active ingestion write or an
	// unbroken streak of write failures may persist before the store reports
	// ingestion as stalled.
	DefaultIngestionStallAfter = 3 * time.Minute

	// maxQueryAllSeriesCapacity caps the per-series preallocation in QueryAll.
	// A caller can request a fine step over a long range (e.g. 5s over 90 days)
	// while the tier fallback actually yields far fewer rows; without a cap
	// every series reserves hundreds of thousands of MetricPoint slots.
	maxQueryAllSeriesCapacity = 4096
)

// DefaultConfig returns sensible defaults for metrics storage
func DefaultConfig(dataDir string) StoreConfig {
	dbPath := pdb.PathInOwnedDir(dataDir, "metrics.db")
	if resolvedDBPath, err := resolveStoreDBPath(dbPath); err == nil {
		dbPath = resolvedDBPath
	}

	return StoreConfig{
		DBPath: dbPath,
		// Keep the one-minute batching and read freshness barriers even with
		// time clustering. Frequent small commits would still rewrite active
		// pages. See awaitFreshRead for requests that need newer samples.
		// The buffer holds a full minute for about 1,000 monitored items
		// (about 2.5 MB) and forces an early flush on larger fleets. The
		// flush must stay well inside rawRollupMinAge so a minute is never
		// rolled up before its samples land; Close still drains the buffer, so
		// only a crash loses at most one interval.
		WriteBufferSize: 25000,
		FlushInterval:   60 * time.Second,
		RollupInterval:  defaultRollupInterval,
		RetentionRaw:    2 * time.Hour,
		RetentionMinute: 24 * time.Hour,
		RetentionHourly: 7 * 24 * time.Hour,
		RetentionDaily:  90 * 24 * time.Hour,
	}
}

func resolveStoreDBPath(dbPath string) (string, error) {
	trimmedPath := strings.TrimSpace(dbPath)
	if trimmedPath == "" {
		return "", fmt.Errorf("metrics database path is required")
	}

	cleanedPath := filepath.Clean(trimmedPath)
	dir, err := securityutil.NormalizeStorageDir(filepath.Dir(cleanedPath))
	if err != nil {
		return "", fmt.Errorf("resolve metrics database directory: %w", err)
	}

	resolvedPath, err := securityutil.JoinStorageLeaf(dir, filepath.Base(cleanedPath))
	if err != nil {
		return "", fmt.Errorf("resolve metrics database path: %w", err)
	}

	return resolvedPath, nil
}

func normalizeRollupInterval(interval, rawRetention time.Duration) time.Duration {
	if interval <= 0 {
		interval = defaultRollupInterval
	}
	if interval < minRollupInterval {
		interval = minRollupInterval
	}
	if rawRetention <= 0 {
		return interval
	}

	maxInterval := rawRetention / 2
	if maxInterval < minRollupInterval {
		maxInterval = minRollupInterval
	}
	if interval > maxInterval {
		return maxInterval
	}
	return interval
}

// bufferedMetric holds a metric waiting to be written
type bufferedMetric struct {
	resourceType string
	resourceID   string
	metricType   string
	value        float64
	timestamp    time.Time
	tier         Tier
	// arrivedNano is when Write buffered the sample; zero for synchronous
	// batches, which never wait in the buffer.
	arrivedNano int64
}

type writeRequest struct {
	metrics             []bufferedMetric
	availability        []AvailabilityObservation
	availabilityDeletes []string
	done                chan struct{}
}

type metricBatchKey struct {
	resourceType  string
	resourceID    string
	metricType    string
	timestampUnix int64
	tier          Tier
}

// WriteMetric represents a metric sample to be written synchronously.
type WriteMetric struct {
	ResourceType string
	ResourceID   string
	MetricType   string
	Value        float64
	Timestamp    time.Time
	Tier         Tier
}

// SeriesKey identifies one stored metric series in the normalized form the
// write path persists (lower-cased resource/metric types, trimmed id).
type SeriesKey struct {
	ResourceType string
	ResourceID   string
	MetricType   string
}

// NormalizedSeriesKey builds the SeriesKey the write path would store for the
// given identifiers, so callers can match MaxTimestampsForTier results.
func NormalizedSeriesKey(resourceType, resourceID, metricType string) SeriesKey {
	resourceType = normalizeMetricResourceType(resourceType)
	return SeriesKey{
		ResourceType: resourceType,
		ResourceID:   normalizeMetricIdentifier(resourceID),
		MetricType:   storedObservationMetric(resourceType, normalizeMetricType(metricType)),
	}
}

type maintenanceRequest struct {
	run  func()
	done chan struct{}
}

var (
	startupMaintenanceHook        func()
	metricsClusteredMigrationHook func(string)
)

const (
	writePhaseNone int32 = iota
	writePhaseMetricsBatch
	writePhaseAvailabilityBatch
	writePhaseAvailabilityDelete
)

func writePhaseName(phase int32) string {
	switch phase {
	case writePhaseMetricsBatch:
		return "metrics_batch"
	case writePhaseAvailabilityBatch:
		return "availability_batch"
	case writePhaseAvailabilityDelete:
		return "availability_delete"
	default:
		return ""
	}
}

// Store provides persistent metrics storage
type Store struct {
	db *pdb.InstrumentedDB
	// Operational statistics must remain readable when history requests occupy
	// every connection in the main pool. This separate pool has one read-only
	// connection and reads current committed data, without a result cache.
	statsDB *pdb.InstrumentedDB
	config  StoreConfig

	// Cache compiled read SQL only. Results always come from the current
	// database snapshot. Bound the number of parameter-count shapes retained.
	readMu         sync.Mutex
	readStatements map[string]*pdb.InstrumentedStmt

	// SQL templates contain only parameter positions, never query values.
	// Keep this lock separate from statement preparation, which may wait for
	// a database connection while another caller owns a read transaction.
	queryMu         sync.Mutex
	readQueryShapes map[retainedQueryShape]string

	// Write buffer. bufferedSince is when the oldest buffered sample arrived;
	// zero while the buffer is empty. readFlush is the completion channel of
	// a read-triggered flush still in flight, so concurrent readers wait for
	// it instead of reading between its detach and its commit.
	bufferMu      sync.Mutex
	buffer        []bufferedMetric
	bufferedSince time.Time
	readFlush     chan struct{}

	// Background workers
	writeCh chan writeRequest
	// queuedSamples counts metrics reserved for or sent to writeCh and not yet
	// processed; senders reserve before sending and release on failure.
	queuedSamples               atomic.Int64
	maintenanceCh               chan maintenanceRequest
	stopCh                      chan struct{}
	doneCh                      chan struct{}
	maintenanceDoneCh           chan struct{}
	stallWatcherDoneCh          chan struct{}
	writeCtx                    context.Context
	writeCancel                 context.CancelFunc
	maintCtx                    context.Context
	maintCancel                 context.CancelFunc
	shutdownCancelMu            sync.Mutex
	shutdownCancelTimer         *time.Timer
	stopOnce                    sync.Once
	stopping                    atomic.Bool
	shutdownTimeoutNano         atomic.Int64
	shutdownDeadlineNano        atomic.Int64
	syncWaitWarnNano            atomic.Int64
	layout                      atomic.Uint32
	startupMaintenanceActive    atomic.Bool
	startupMaintenanceStartNano atomic.Int64
	writeTxTimeout              atomic.Int64
	ingestionStallAfter         atomic.Int64
	stallCheckIntervalNano      atomic.Int64

	// Ingestion health tracking. Lock-free atomics keep the write path and
	// watchdog probes free of SQLite or buffer lock contention.
	activeWriteStartNano      atomic.Int64
	activeWritePhase          atomic.Int32
	lastWriteSuccessNano      atomic.Int64
	lastRollupNano            atomic.Int64
	lastRetentionNano         atomic.Int64
	totalWrites               atomic.Int64
	droppedBatches            atomic.Int64
	consecutiveWriteErrors    atomic.Int64
	firstConsecutiveErrorNano atomic.Int64
	writeErrorMu              sync.Mutex
	lastWriteError            string

	// Stall watcher episode latch so one stall produces one bounded stack
	// capture instead of repeating on every tick.
	stallEpisodeLogged atomic.Bool
	stallCheckResetCh  chan struct{}
	stallHookMu        sync.Mutex
	stallHook          func(stalled bool, health IngestionHealth, stacks string, truncated bool)
	beforeWriteOpHook  func(phase int32)

	// startupHook is captured once at construction so a store that outlives
	// the test that built it never invokes a later test's hook.
	startupHook func()
	// openedWithExpiredRaw records, before any new write, that the database held
	// raw readings which startup retention is about to delete.
	openedWithExpiredRaw bool
	// retentionCheckedAt is when the clock was last compared by retentionPass,
	// and retentionCheckedWall what it then said, without a monotonic reading.
	// Only the maintenance worker uses them.
	retentionCheckedAt   time.Time
	retentionCheckedWall time.Time
	// The same for dropSupersededSamples: when it last compared the clock, since
	// when the clock has run evenly, and the newest sample that lay ahead of it
	// then (negative before that is known). Only the maintenance worker uses them.
	clockSeenAt            time.Time
	clockSeenWall          time.Time
	clockSteadySince       time.Time
	samplesAheadUntil      int64
	clusteredMigrationHook func(string)
}

// On the same agent batches, time blocks write about 103 WAL frames
// per minute where the resource-first layout wrote 1,030. Scale the
// former 4,000-frame trigger by that ratio to preserve sync cadence.
// SQLite's passive checkpoint lets readers keep their current snapshots.
const metricsCheckpointFrames = 400

// NewStore creates a new metrics store with the given configuration
func NewStore(config StoreConfig) (*Store, error) {
	resolvedDBPath, err := resolveStoreDBPath(config.DBPath)
	if err != nil {
		return nil, err
	}
	config.DBPath = resolvedDBPath
	config.RollupInterval = normalizeRollupInterval(config.RollupInterval, config.RetentionRaw)

	dir := filepath.Dir(config.DBPath)
	if err := ensureOwnerOnlyDir(dir); err != nil {
		return nil, fmt.Errorf("failed to prepare metrics directory: %w", err)
	}

	if err := pdb.RejectUnsafeSQLitePath(config.DBPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	busyTimeoutMillis := int64((30 * time.Second) / time.Millisecond)
	if config.BusyTimeout > 0 {
		busyTimeoutMillis = config.BusyTimeout.Milliseconds()
		if busyTimeoutMillis < 1 {
			busyTimeoutMillis = 1
		}
	}
	busyTimeoutPragma := fmt.Sprintf("busy_timeout(%d)", busyTimeoutMillis)

	if info, statErr := os.Stat(config.DBPath); errors.Is(statErr, os.ErrNotExist) || (statErr == nil && info.Size() == 0) {
		if err := initializeNewMetricsDB(config.DBPath, busyTimeoutPragma); err != nil {
			return nil, fmt.Errorf("failed to initialize metrics database: %w", err)
		}
	}

	// Open database with pragmas in DSN so every pool connection is configured
	dsn := config.DBPath + "?" + url.Values{
		"_pragma": []string{
			busyTimeoutPragma,
			"journal_mode(WAL)",
			"synchronous(NORMAL)",
			// auto_vacuum is deliberately NOT set here. It is a persistent
			// database property that migrateAutoVacuum establishes once at
			// startup; as a per-connection pragma it replays as a header
			// write on every new pool connection, which blocks connection
			// creation behind the active writer (#1601).
			fmt.Sprintf("wal_autocheckpoint(%d)", metricsCheckpointFrames),
		},
	}.Encode()
	rawDB, err := pdb.OpenSQLite(dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open metrics database: %w", err)
	}

	// Configure connection pool. Writes are already funnelled: the flush,
	// rollup, retention, and maintenance paths run on the single background
	// worker goroutine, and the WriteBatchSync poller path serializes on the
	// WAL write lock via busy_timeout. What a pool of one actually did was
	// queue every UI history read behind those commits, which froze charts
	// whenever a commit picked up a WAL checkpoint (#1601). WAL mode reads
	// snapshot-isolated on their own connections, so give readers room.
	rawDB.SetMaxOpenConns(4)
	rawDB.SetMaxIdleConns(4)
	rawDB.SetConnMaxLifetime(0)

	db := pdb.Wrap(rawDB, "metrics")
	writeCtx, writeCancel := context.WithCancel(context.Background())
	maintCtx, maintCancel := context.WithCancel(context.Background())

	store := &Store{
		db:                     db,
		config:                 config,
		buffer:                 make([]bufferedMetric, 0, config.WriteBufferSize),
		writeCh:                make(chan writeRequest, 100), // Buffer for write batches
		maintenanceCh:          make(chan maintenanceRequest, 1),
		stopCh:                 make(chan struct{}),
		doneCh:                 make(chan struct{}),
		maintenanceDoneCh:      make(chan struct{}),
		stallWatcherDoneCh:     make(chan struct{}),
		stallCheckResetCh:      make(chan struct{}, 1),
		writeCtx:               writeCtx,
		writeCancel:            writeCancel,
		maintCtx:               maintCtx,
		maintCancel:            maintCancel,
		startupHook:            startupMaintenanceHook,
		clusteredMigrationHook: metricsClusteredMigrationHook,
	}

	// Initialize schema
	if err := store.initSchema(); err != nil {
		writeCancel()
		maintCancel()
		db.Close()
		return nil, fmt.Errorf("failed to initialize schema: %w", err)
	}
	store.migrateLegacyHostResourceType()

	if err := pdb.SecureSQLiteFiles(config.DBPath); err != nil {
		writeCancel()
		maintCancel()
		db.Close()
		return nil, fmt.Errorf("failed to secure metrics db files: %w", err)
	}

	statsPath := filepath.ToSlash(config.DBPath)
	if !strings.HasPrefix(statsPath, "/") {
		statsPath = "/" + statsPath // Windows drive paths in a file URI.
	}
	statsURI := url.URL{Scheme: "file", Path: statsPath, RawQuery: url.Values{
		"mode":    {"ro"},
		"_pragma": {busyTimeoutPragma},
	}.Encode()}
	statsDB, err := pdb.OpenSQLite(statsURI.String())
	if err != nil {
		writeCancel()
		maintCancel()
		db.Close()
		return nil, fmt.Errorf("failed to open metrics statistics reader: %w", err)
	}
	statsDB.SetMaxOpenConns(1)
	statsDB.SetMaxIdleConns(1)
	if err := statsDB.Ping(); err != nil {
		statsDB.Close()
		writeCancel()
		maintCancel()
		db.Close()
		return nil, fmt.Errorf("failed to initialize metrics statistics reader: %w", err)
	}
	store.statsDB = pdb.Wrap(statsDB, "metrics")
	store.openedWithExpiredRaw = store.hasExpiredRaw()

	// Keep metric ingestion independent from rollup, retention, and one-time
	// startup maintenance. SQLite remains the write-serialization boundary,
	// but long maintenance scheduling no longer prevents the write queue from
	// being drained (#1601).
	go store.backgroundWorker()
	go store.maintenanceWorker()
	go store.stallWatcher()
	store.enqueueMaintenance(store.runStartupMaintenance)

	log.Info().
		Str("path", config.DBPath).
		Int("bufferSize", config.WriteBufferSize).
		Dur("rollupInterval", config.RollupInterval).
		Msg("Metrics store initialized")

	return store, nil
}

// initializeNewMetricsDB creates a brand-new SQLite database file with
// incremental auto_vacuum persisted in its header before the WAL pool opens, so
// startup maintenance does not need to run a full VACUUM on first boot.
func initializeNewMetricsDB(dbPath, busyTimeoutPragma string) error {
	dsn := dbPath + "?" + url.Values{
		"_pragma": []string{
			busyTimeoutPragma,
			"auto_vacuum(INCREMENTAL)",
			"journal_mode(WAL)",
			"synchronous(NORMAL)",
		},
	}.Encode()
	db, err := pdb.OpenSQLite(dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS metrics_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);
	`)
	return err
}

// initSchema creates the database schema if it doesn't exist
func (s *Store) initSchema() error {
	schema := `
		-- Main metrics table
		CREATE TABLE IF NOT EXISTS metrics (` + timeBlockTableColumns + `) WITHOUT ROWID;

		-- Metadata table for tracking rollup state
		CREATE TABLE IF NOT EXISTS metrics_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);
	`

	_, err := s.db.Exec(schema)
	if err != nil {
		return fmt.Errorf("failed to create schema: %w", err)
	}

	layout, err := inspectMetricsLayout(context.Background(), s.db.DB)
	if err != nil {
		return fmt.Errorf("inspect metrics physical layout: %w", err)
	}
	s.setMetricsLayout(layout)
	if layout == metricsByTimeBlock {
		if _, err := s.db.Exec(timeBlockSchema); err != nil {
			return fmt.Errorf("initialize metrics time blocks: %w", err)
		}
	} else if _, err := s.db.Exec("CREATE INDEX IF NOT EXISTS idx_metrics_tier_time ON metrics(tier, timestamp)"); err != nil {
		return err
	}
	if layout == metricsRowID {
		// Existing rowid stores continue serving on their authoritative index
		// until deferred maintenance can atomically replace the table.
		if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_metrics_query_all
			ON metrics(resource_type, resource_id, tier, timestamp, metric_type)`); err != nil {
			return err
		}
		if err := s.ensureMetricsIdentityIndex(); err != nil {
			return err
		}
	}
	if err := s.initAvailabilityHistorySchema(); err != nil {
		return err
	}

	log.Debug().Msg("Metrics schema initialized")
	return nil
}

// metricsIdentityIndex is the legacy B-tree that enforces sample identity and
// serves every range read. Its columns are time-major within a resource, so
// the samples one poll writes for a resource share leaf pages. The retired
// metric-major order gave every series its own insertion point, and each
// commit then rewrote one page per series through the WAL and checkpoint.
// Upsert conflict targets match it by column set, not order.
const metricsIdentityIndex = "idx_metrics_query_all"

var metricsIdentityColumns = []string{"resource_type", "resource_id", "tier", "timestamp", "metric_type"}

// retiredMetricsIdentityIndexes are the metric-major trees earlier schemas
// kept over the same five columns: idx_metrics_unique up to v6.1.1 and the
// unique idx_metrics_lookup that replaced it. Either is authoritative for
// identity until the replacement commits.
var retiredMetricsIdentityIndexes = []string{"idx_metrics_lookup", "idx_metrics_unique"}

// ensureMetricsIdentityIndex keeps one B-tree for both metric identity and
// range queries. Every additional tree over the same columns is dirtied by
// every insert, which materially amplifies WAL and checkpoint writes.
func (s *Store) ensureMetricsIdentityIndex() error {
	current, err := s.metricsIndexMatches(metricsIdentityIndex, true, metricsIdentityColumns)
	if err != nil {
		return fmt.Errorf("inspect metrics identity index: %w", err)
	}
	retired, retiredUnique, err := s.existingRetiredMetricsIdentityIndexes()
	if err != nil {
		return fmt.Errorf("inspect retired metrics identity indexes: %w", err)
	}
	if current && len(retired) == 0 {
		return nil
	}
	if current || retiredUnique {
		// Identity is already enforced by a unique index. Keep serving with
		// that crash-safe schema and defer the O(rows) table replacement to the
		// startup-maintenance worker so NewStore latency stays bounded.
		// Rebuilding its index first would immediately discard that work.
		log.Info().Strs("retired_indexes", retired).Msg("Scheduled clustered metrics table migration")
		return nil
	}

	return s.migrateMetricsIdentityIndex()
}

// existingRetiredMetricsIdentityIndexes reports which retired trees remain
// and whether any of them still enforces identity.
func (s *Store) existingRetiredMetricsIdentityIndexes() (existing []string, anyUnique bool, err error) {
	rows, err := s.db.Query(`PRAGMA index_list(metrics)`)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			sequence int
			index    string
			unique   int
			origin   string
			partial  int
		)
		if err := rows.Scan(&sequence, &index, &unique, &origin, &partial); err != nil {
			return nil, false, err
		}
		if !slices.Contains(retiredMetricsIdentityIndexes, index) {
			continue
		}
		existing = append(existing, index)
		if unique == 1 && partial == 0 {
			anyUnique = true
		}
	}
	return existing, anyUnique, rows.Err()
}

func (s *Store) migrateMetricsIdentityIndex() error {
	// Another handle may have completed the physical upgrade while this
	// store's deferred maintenance was queued. Do not rebuild a redundant tree.
	layout, err := inspectMetricsLayout(context.Background(), s.db.DB)
	if err != nil {
		return fmt.Errorf("inspect metrics layout before identity migration: %w", err)
	}
	if layout != metricsRowID {
		s.setMetricsLayout(layout)
		return nil
	}
	if err := s.replaceMetricsIdentityIndex(); err == nil {
		log.Info().Msg("Consolidated metrics identity index")
		return nil
	} else if !isUniqueConstraintError(err) {
		return fmt.Errorf("consolidate metrics identity index: %w", err)
	}

	log.Warn().Msg("Duplicate metrics detected; deduplicating before consolidating identity index")
	if err := s.deduplicateMetrics(); err != nil {
		return err
	}
	if err := s.replaceMetricsIdentityIndex(); err != nil {
		return fmt.Errorf("consolidate metrics identity index after dedupe: %w", err)
	}

	log.Info().Msg("Metrics deduplicated and identity index consolidated")
	return nil
}

// replaceMetricsIdentityIndex rebuilds the identity index as unique when it is
// not already, then drops the retired trees, all in one transaction so a crash
// leaves the previous authoritative index in place.
func (s *Store) replaceMetricsIdentityIndex() error {
	current, err := s.metricsIndexMatches(metricsIdentityIndex, true, metricsIdentityColumns)
	if err != nil {
		return fmt.Errorf("inspect metrics identity index: %w", err)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin identity index migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if !current {
		if _, err := tx.Exec(`DROP INDEX IF EXISTS ` + metricsIdentityIndex); err != nil {
			return fmt.Errorf("drop non-unique identity index: %w", err)
		}
		if _, err := tx.Exec(`
			CREATE UNIQUE INDEX ` + metricsIdentityIndex + `
			ON metrics(` + strings.Join(metricsIdentityColumns, ", ") + `)
		`); err != nil {
			return fmt.Errorf("create unique identity index: %w", err)
		}
	}
	for _, name := range retiredMetricsIdentityIndexes {
		if _, err := tx.Exec(`DROP INDEX IF EXISTS ` + name); err != nil {
			return fmt.Errorf("drop retired identity index %s: %w", name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit identity index migration: %w", err)
	}
	return nil
}

func (s *Store) deduplicateMetrics() error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin metrics dedupe transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`
		DELETE FROM metrics
		WHERE rowid NOT IN (
			SELECT MIN(rowid)
			FROM metrics
			GROUP BY resource_type, resource_id, metric_type, tier, timestamp
		)
	`); err != nil {
		return fmt.Errorf("dedupe metrics: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit metrics dedupe: %w", err)
	}
	return nil
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "unique") ||
		strings.Contains(lower, "constraint") ||
		strings.Contains(lower, "duplicate")
}

func (s *Store) metricsIndexMatches(name string, wantUnique bool, wantColumns []string) (bool, error) {
	rows, err := s.db.Query(`PRAGMA index_list(metrics)`)
	if err != nil {
		return false, err
	}

	found := false
	for rows.Next() {
		var (
			sequence int
			index    string
			unique   int
			origin   string
			partial  int
		)
		if err := rows.Scan(&sequence, &index, &unique, &origin, &partial); err != nil {
			_ = rows.Close()
			return false, err
		}
		if index == name {
			found = (unique == 1) == wantUnique && partial == 0
			break
		}
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}

	columnRows, err := s.db.Query(`
		SELECT name
		FROM pragma_index_info(?)
		ORDER BY seqno
	`, name)
	if err != nil {
		return false, err
	}
	defer columnRows.Close()

	columns := make([]string, 0, len(wantColumns))
	for columnRows.Next() {
		var columnName string
		if err := columnRows.Scan(&columnName); err != nil {
			return false, err
		}
		columns = append(columns, columnName)
	}
	if err := columnRows.Err(); err != nil {
		return false, err
	}
	if len(columns) != len(wantColumns) {
		return false, nil
	}
	for i := range columns {
		if columns[i] != wantColumns[i] {
			return false, nil
		}
	}
	return true, nil
}

// migrateAutoVacuum ensures the database uses incremental auto-vacuum.
// SQLite cannot switch from NONE to INCREMENTAL without a full VACUUM to
// restructure the file, so we detect and convert on first run after upgrade.
func (s *Store) migrateAutoVacuum(ctx context.Context) {
	// auto_vacuum is only a per-connection setting until a VACUUM on that same
	// connection rewrites the file header. Running the pragma and the VACUUM on
	// separate pool connections could leave the file at NONE, so pin both to one
	// connection and verify the mode actually persisted.
	conn, err := s.db.DB.Conn(ctx)
	if err != nil {
		log.Debug().Err(err).Msg("Failed to acquire connection for auto_vacuum check")
		return
	}
	defer conn.Close()

	var mode int
	if err := conn.QueryRowContext(ctx, "PRAGMA auto_vacuum").Scan(&mode); err != nil {
		log.Debug().Err(err).Msg("Failed to check auto_vacuum mode")
		return
	}
	if mode == 2 { // already INCREMENTAL
		return
	}

	log.Info().Int("current_mode", mode).Msg("Converting metrics database to incremental auto-vacuum (one-time migration)")
	start := time.Now()

	// Set the desired mode then VACUUM to restructure the file.
	if _, err := conn.ExecContext(ctx, "PRAGMA auto_vacuum = INCREMENTAL"); err != nil {
		log.Warn().Err(err).Msg("Failed to set auto_vacuum mode")
		return
	}
	if _, err := conn.ExecContext(ctx, "VACUUM"); err != nil {
		log.Warn().Err(err).Msg("Auto-vacuum migration VACUUM failed (will retry next restart)")
		return
	}

	if err := conn.QueryRowContext(ctx, "PRAGMA auto_vacuum").Scan(&mode); err != nil || mode != 2 {
		log.Warn().Err(err).Int("mode", mode).Msg("Auto-vacuum migration did not persist incremental mode")
		return
	}

	log.Info().Dur("duration", time.Since(start)).Msg("Metrics database auto-vacuum migration complete")
}

// migrateLegacyHostResourceType rewrites legacy v5 `resource_type=host` rows to
// canonical v6 `resource_type=agent`. This keeps reads/writes agent-only while
// preserving historical data.
func (s *Store) migrateLegacyHostResourceType() {
	// Probe with the resource_type prefix of idx_metrics_query_all before
	// opening a write transaction. The migration is a no-op on every store
	// that has already run it, and an unconditional write transaction dirties
	// the WAL on every boot for nothing.
	var legacyHostExists bool
	if err := s.db.QueryRow(
		`SELECT EXISTS(SELECT 1 FROM metrics WHERE resource_type = 'host' LIMIT 1)`,
	).Scan(&legacyHostExists); err != nil {
		log.Warn().Err(err).Msg("Failed to probe legacy host metrics rows")
		return
	}
	if !legacyHostExists {
		return
	}

	tx, err := s.db.Begin()
	if err != nil {
		log.Warn().Err(err).Msg("Failed to start legacy host->agent metrics migration")
		return
	}
	defer func() { _ = tx.Rollback() }()

	// Reinsert legacy rows with canonical type, keeping any existing canonical
	// records when duplicates collide with the unique index.
	if _, err := tx.Exec(`
		INSERT OR IGNORE INTO metrics (
			resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier
		)
		SELECT
			'agent', resource_id, metric_type, value, min_value, max_value, timestamp, tier
		FROM metrics
		WHERE resource_type = 'host'
	`); err != nil {
		log.Warn().Err(err).Msg("Failed to copy legacy host metrics rows")
		return
	}

	deleteResult, err := tx.Exec(`DELETE FROM metrics WHERE resource_type = 'host'`)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to delete legacy host metrics rows")
		return
	}

	if err := tx.Commit(); err != nil {
		log.Warn().Err(err).Msg("Failed to commit legacy host->agent metrics migration")
		return
	}

	rowsDeleted, err := deleteResult.RowsAffected()
	if err != nil {
		log.Debug().Err(err).Msg("Failed to read affected rows for legacy host->agent migration")
		return
	}
	if rowsDeleted > 0 {
		log.Info().Int64("rows", rowsDeleted).Msg("Migrated legacy host metrics rows to agent")
	}
}

func normalizeMetricResourceType(resourceType string) string {
	return strings.ToLower(strings.TrimSpace(resourceType))
}

func normalizeMetricType(metricType string) string {
	return strings.ToLower(strings.TrimSpace(metricType))
}

func normalizeMetricIdentifier(value string) string {
	return strings.TrimSpace(value)
}

func isLegacyMetricResourceType(resourceType string) bool {
	return strings.EqualFold(strings.TrimSpace(resourceType), "host")
}

func isSupportedMetricTier(tier Tier) bool {
	switch tier {
	case TierRaw, TierMinute, TierHourly, TierDaily:
		return true
	default:
		return false
	}
}

func validateMetricWrite(resourceType, resourceID, metricType string, tier Tier) (string, string, string, bool, string) {
	normalizedType := normalizeMetricResourceType(resourceType)
	if normalizedType == "" {
		return "", "", "", false, "empty resource type"
	}
	if isLegacyMetricResourceType(normalizedType) {
		return "", "", "", false, `unsupported legacy resource type "host"`
	}

	normalizedID := normalizeMetricIdentifier(resourceID)
	if normalizedID == "" {
		return "", "", "", false, "empty resource id"
	}

	normalizedMetric := normalizeMetricType(metricType)
	if normalizedMetric == "" {
		return "", "", "", false, "empty metric type"
	}

	if !isSupportedMetricTier(tier) {
		return "", "", "", false, fmt.Sprintf("unsupported metric tier %q", tier)
	}

	return normalizedType, normalizedID, storedObservationMetric(normalizedType, normalizedMetric), true, ""
}

// Write adds a metric to the write buffer with the 'raw' tier by default
func (s *Store) Write(resourceType, resourceID, metricType string, value float64, timestamp time.Time) {
	s.WriteWithTier(resourceType, resourceID, metricType, value, timestamp, TierRaw)
}

// maxStoredMetricMagnitude rejects implausible near-MaxFloat64 observations
// whose downstream aggregation (sum/average) would overflow to Inf and break
// JSON encoding.
const maxStoredMetricMagnitude = 1e30

// WriteWithTier adds a metric to the write buffer with a specific tier
func (s *Store) WriteWithTier(resourceType, resourceID, metricType string, value float64, timestamp time.Time, tier Tier) {
	if s.stopping.Load() {
		return
	}
	if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > maxStoredMetricMagnitude {
		return
	}

	normalizedType, normalizedID, normalizedMetric, ok, reason := validateMetricWrite(resourceType, resourceID, metricType, tier)
	if !ok {
		log.Warn().
			Str("resource_type", resourceType).
			Str("resource_id", resourceID).
			Str("metric_type", metricType).
			Str("tier", string(tier)).
			Str("reason", reason).
			Msg("Dropping invalid metrics write")
		return
	}

	s.bufferMu.Lock()

	if s.stopping.Load() {
		s.bufferMu.Unlock()
		return
	}

	arrived := time.Now()
	if len(s.buffer) == 0 {
		s.bufferedSince = arrived
	}
	s.buffer = append(s.buffer, bufferedMetric{
		resourceType: normalizedType,
		resourceID:   normalizedID,
		metricType:   normalizedMetric,
		value:        value,
		timestamp:    timestamp,
		tier:         tier,
		arrivedNano:  arrived.UnixNano(),
	})

	// Flush if buffer is full
	var toWrite []bufferedMetric
	if len(s.buffer) >= s.config.WriteBufferSize {
		toWrite = s.detachBufferLocked()
	}
	s.bufferMu.Unlock()

	s.enqueueWrite(writeRequest{metrics: toWrite})
}

// prepareWriteBatch validates and normalizes a caller batch, logging and
// dropping invalid entries. Shared by the synchronous and bounded batch paths.
func (s *Store) prepareWriteBatch(metrics []WriteMetric) []bufferedMetric {
	if len(metrics) == 0 {
		return nil
	}

	batch := make([]bufferedMetric, 0, len(metrics))
	droppedInvalid := 0
	for _, metric := range metrics {
		normalizedType, normalizedID, normalizedMetric, ok, reason := validateMetricWrite(
			metric.ResourceType,
			metric.ResourceID,
			metric.MetricType,
			metric.Tier,
		)
		if !ok {
			droppedInvalid++
			log.Warn().
				Str("resource_type", metric.ResourceType).
				Str("resource_id", metric.ResourceID).
				Str("metric_type", metric.MetricType).
				Str("tier", string(metric.Tier)).
				Str("reason", reason).
				Msg("Dropping invalid metrics write from batch")
			continue
		}
		batch = append(batch, bufferedMetric{
			resourceType: normalizedType,
			resourceID:   normalizedID,
			metricType:   normalizedMetric,
			value:        metric.Value,
			timestamp:    metric.Timestamp,
			tier:         metric.Tier,
		})
	}
	if droppedInvalid > 0 {
		log.Warn().
			Int("dropped", droppedInvalid).
			Msg("Dropped invalid metrics writes from batch")
	}
	return batch
}

// WriteBatchSync bypasses the in-memory sample buffer but still serializes the
// batch through the ingestion worker, waiting for the commit however long it
// takes. Callers rely on read-your-writes: mock seeding reads store coverage
// straight back, and the write-path invariant tests count committed rows. The
// live monitoring pipeline must NOT use this — it calls WriteBatchBounded so a
// slow metrics disk can never stall polling (#1437).
func (s *Store) WriteBatchSync(metrics []WriteMetric) {
	batch := s.prepareWriteBatch(metrics)
	if len(batch) == 0 {
		return
	}
	s.enqueueAndWait(writeRequest{metrics: batch})
}

// WriteBatchBounded is the monitoring-pipeline variant of WriteBatchSync: it
// hands the batch to the ingestion worker but never blocks the caller past
// syncWriteWaitTimeout. Within the budget it behaves like WriteBatchSync; past
// it the batch stays queued (or, if the queue cannot even accept it, is
// dropped with a warning) and the caller moves on.
func (s *Store) WriteBatchBounded(metrics []WriteMetric) {
	batch := s.prepareWriteBatch(metrics)
	if len(batch) == 0 {
		return
	}
	s.boundedEnqueueAndWait(writeRequest{metrics: batch})
}

func (s *Store) enqueueMaintenance(run func()) {
	if run == nil {
		return
	}

	select {
	case s.maintenanceCh <- maintenanceRequest{run: run}:
	default:
		log.Debug().Msg("Metrics maintenance queue full, skipping duplicate request")
	}
}

// WaitForMaintenance blocks until all queued maintenance work has completed.
// Tests and benchmarks use this to measure steady-state hot paths without
// asynchronous startup maintenance distorting the results.
func (s *Store) WaitForMaintenance(timeout time.Duration) error {
	if s == nil {
		return nil
	}
	if s.stopping.Load() {
		return fmt.Errorf("metrics store is stopping")
	}

	done := make(chan struct{})
	barrier := maintenanceRequest{done: done}

	if timeout <= 0 {
		s.maintenanceCh <- barrier
		<-done
		return nil
	}

	queueTimer := time.NewTimer(timeout)
	defer queueTimer.Stop()

	select {
	case s.maintenanceCh <- barrier:
	case <-queueTimer.C:
		return fmt.Errorf("timed out queueing metrics maintenance barrier after %v", timeout)
	}

	waitTimer := time.NewTimer(timeout)
	defer waitTimer.Stop()

	select {
	case <-done:
		return nil
	case <-waitTimer.C:
		return fmt.Errorf("timed out waiting for metrics maintenance after %v", timeout)
	}
}

// hasExpiredRaw reports whether raw readings are already past their retention.
func (s *Store) hasExpiredRaw() bool {
	ctx, cancel := s.newMaintContext(maintenanceReadTimeout)
	defer cancel()
	cutoff := time.Now().Add(-s.config.RetentionRaw).Unix()
	query := "SELECT 1 FROM metrics WHERE tier = ? AND timestamp < ?"
	params := []any{string(TierRaw), cutoff}
	if s.metricsLayout() == metricsByTimeBlock {
		query += " AND time_block <= ?"
		params = append(params, metricBlock(TierRaw, cutoff))
	}
	var found int
	err := s.db.QueryRowContext(ctx, query+" LIMIT 1", params...).Scan(&found)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Warn().Err(err).Msg("Failed to look for expired raw metrics")
	}
	return err == nil
}

func (s *Store) runStartupMaintenance() {
	start := time.Now()

	// Signal the ingestion worker that the write lock may be held for a long
	// time by the deferred table migration and the auto-vacuum VACUUM.
	// Without this a large legacy database drops every metric batch enqueued
	// during the one-time upgrade (#2079 finding 5).
	s.startupMaintenanceStartNano.Store(start.UnixNano())
	s.startupMaintenanceActive.Store(true)
	defer func() {
		s.startupMaintenanceActive.Store(false)
		s.startupMaintenanceStartNano.Store(0)
	}()

	if s.startupHook != nil {
		s.startupHook()
	}

	// Share the existing half-hour rewrite budget between physical layout
	// and auto-vacuum, derived from maintCtx so Close cancels immediately.
	ctx, cancel := s.newMaintContext(startupMaintenanceLimit)
	defer cancel()

	if err := s.migrateClusteredMetrics(ctx); err != nil {
		log.Warn().Err(err).Msg("Clustered metrics migration deferred until next startup")
	}

	// After a few hours' downtime the last run's readings are past raw retention
	// and would be deleted uncounted, so summarise them first.
	if s.openedWithExpiredRaw {
		s.runRollup()
	}

	// Run retention before the deferred auto-vacuum conversion so restart
	// cleanup trims stale rows and redundant-index pages before SQLite
	// potentially rewrites the file.
	s.retentionCheckedAt = start
	s.retentionCheckedWall = s.newestSampleTime(start)
	s.retentionPass()
	s.migrateAutoVacuum(ctx)

	log.Info().Dur("duration", time.Since(start)).Msg("Deferred metrics startup maintenance completed")
}

// detachBufferLocked returns the current in-memory buffer and resets it.
// Caller must hold bufferMu.
func (s *Store) detachBufferLocked() []bufferedMetric {
	if len(s.buffer) == 0 {
		return nil
	}

	// Copy buffer for writing
	toWrite := make([]bufferedMetric, len(s.buffer))
	copy(toWrite, s.buffer)
	s.buffer = s.buffer[:0]
	s.bufferedSince = time.Time{}

	return toWrite
}

// maxQueuedSamples bounds the metric samples waiting in writeCh. A minute's
// buffer makes each queued batch up to 50 times larger than the old 500-row
// flush, so a long SQLite stall could otherwise queue about a million samples.
// Two full buffers can wait with room left for bounded writers' batches.
const maxQueuedSamples = 75_000

func (s *Store) enqueueWrite(req writeRequest) {
	if len(req.metrics) == 0 && len(req.availability) == 0 && len(req.availabilityDeletes) == 0 && req.done == nil {
		return
	}
	n := int64(len(req.metrics))
	if n > 0 && s.queuedSamples.Add(n) > maxQueuedSamples {
		s.queuedSamples.Add(-n)
		s.droppedBatches.Add(1)
		log.Warn().
			Str("component", "metrics_store").
			Str("action", "drop_write_batch").
			Int("batch_size", len(req.metrics)).
			Int64("queued_samples", s.queuedSamples.Load()).
			Msg("Metrics write queue over its sample budget, dropping batch")
		if req.done != nil {
			close(req.done)
		}
		return
	}

	select {
	case s.writeCh <- req:
	default:
		s.queuedSamples.Add(-n)
		s.droppedBatches.Add(1)
		log.Warn().
			Str("component", "metrics_store").
			Str("action", "drop_write_batch").
			Int("batch_size", len(req.metrics)+len(req.availability)+len(req.availabilityDeletes)).
			Int("write_queue_depth", len(s.writeCh)).
			Int("write_queue_capacity", cap(s.writeCh)).
			Msg("Metrics write channel full, dropping batch")
		if req.done != nil {
			close(req.done)
		}
	}
}

// syncWriteWaitTimeout bounds how long a WriteBatchBounded call blocks on the
// ingestion worker. The monitoring pipeline writes inline (state broadcast,
// agent ingest, poll publish), so an unbounded wait lets a slow metrics disk
// starve polling entirely: on #1437's instance SQLite commits ran for seconds
// to minutes and the monitor froze after its first cycle while history writes
// queued behind retention maintenance. Within the budget the call keeps
// read-your-writes; past it the caller moves on and history lands whenever
// the worker catches up.
const syncWriteWaitTimeout = 2 * time.Second

// enqueueAndWait hands the batch to the ingestion worker and waits for its
// commit with no deadline. WriteBatchSync callers depend on read-your-writes
// regardless of disk speed. Only store shutdown releases the wait early.
func (s *Store) enqueueAndWait(req writeRequest) {
	if req.done == nil {
		req.done = make(chan struct{})
	}

	n := int64(len(req.metrics))
	s.queuedSamples.Add(n)
	select {
	case s.writeCh <- req:
	case <-s.stopCh:
		s.queuedSamples.Add(-n)
		return
	}

	select {
	case <-req.done:
	case <-s.stopCh:
	}
}

// boundedEnqueueAndWait hands the batch to the ingestion worker and waits for
// its commit, but never longer than syncWriteWaitTimeout in total. If the
// queue cannot even accept the batch within the budget the batch is dropped,
// matching enqueueWrite's saturation behavior. If only the commit is
// outstanding the batch stays queued and is not lost.
func (s *Store) boundedEnqueueAndWait(req writeRequest) {
	if req.done == nil {
		req.done = make(chan struct{})
	}

	timer := time.NewTimer(syncWriteWaitTimeout)
	defer timer.Stop()

	n := int64(len(req.metrics))
	s.queuedSamples.Add(n)
	select {
	case s.writeCh <- req:
	case <-s.stopCh:
		s.queuedSamples.Add(-n)
		return
	case <-timer.C:
		s.queuedSamples.Add(-n)
		s.droppedBatches.Add(1)
		log.Warn().
			Str("component", "metrics_store").
			Str("action", "drop_sync_write_batch").
			Int("batch_size", len(req.metrics)+len(req.availability)+len(req.availabilityDeletes)).
			Int("write_queue_depth", len(s.writeCh)).
			Int("write_queue_capacity", cap(s.writeCh)).
			Msg("Metrics write queue saturated, dropping bounded batch to keep monitoring live")
		return
	}

	select {
	case <-req.done:
	case <-s.stopCh:
	case <-timer.C:
		s.warnSyncWriteBacklog(len(req.metrics) + len(req.availability) + len(req.availabilityDeletes))
	}
}

// warnSyncWriteBacklog reports a lagging ingestion worker at most once per
// 30-second window. Unlike a dropped batch this is not data loss, so the
// per-call signal is redundant while the condition persists.
func (s *Store) warnSyncWriteBacklog(batchSize int) {
	now := time.Now().UnixNano()
	last := s.syncWaitWarnNano.Load()
	if now-last < int64(30*time.Second) || !s.syncWaitWarnNano.CompareAndSwap(last, now) {
		return
	}
	log.Warn().
		Str("component", "metrics_store").
		Str("action", "sync_write_backlogged").
		Int("batch_size", batchSize).
		Int("write_queue_depth", len(s.writeCh)).
		Msg("Metrics write worker lagging, batch left queued and monitoring continues")
}

func (s *Store) drainBuffer() []bufferedMetric {
	s.bufferMu.Lock()
	defer s.bufferMu.Unlock()
	return s.detachBufferLocked()
}

func (s *Store) flushBufferedAsync() {
	s.enqueueWrite(writeRequest{metrics: s.drainBuffer()})
}

// SetWriteTxTimeout overrides the per-transaction write deadline for background
// ingestion writes. Non-positive values restore the default (45s).
func (s *Store) SetWriteTxTimeout(d time.Duration) {
	if s == nil {
		return
	}
	s.writeTxTimeout.Store(int64(d))
}

// SetShutdownTimeout overrides how long Close waits for ingestion and
// maintenance workers before timing out. Non-positive values restore 5s.
func (s *Store) SetShutdownTimeout(d time.Duration) {
	if s == nil {
		return
	}
	s.shutdownTimeoutNano.Store(int64(d))
}

func (s *Store) shutdownTimeout() time.Duration {
	if s != nil {
		if d := time.Duration(s.shutdownTimeoutNano.Load()); d > 0 {
			return d
		}
	}
	return defaultShutdownTimeout
}

// SetStallCheckInterval overrides how often the independent stall watcher
// inspects ingestion health. Non-positive values restore 30s.
func (s *Store) SetStallCheckInterval(d time.Duration) {
	if s == nil {
		return
	}
	s.stallCheckIntervalNano.Store(int64(d))
	if s.stallCheckResetCh != nil {
		select {
		case s.stallCheckResetCh <- struct{}{}:
		default:
		}
	}
}

func (s *Store) stallCheckInterval() time.Duration {
	if s != nil {
		if d := time.Duration(s.stallCheckIntervalNano.Load()); d > 0 {
			return d
		}
	}
	return defaultStallCheckInterval
}

// SetIngestionStallAfter overrides how long an active write or unbroken write
// error streak must persist before the store reports ingestion as stalled.
// Non-positive values restore DefaultIngestionStallAfter.
func (s *Store) SetIngestionStallAfter(d time.Duration) {
	if s == nil {
		return
	}
	s.ingestionStallAfter.Store(int64(d))
}

// IngestionStallAfter returns the active ingestion stall threshold for this store.
func (s *Store) IngestionStallAfter() time.Duration {
	if s != nil {
		if d := time.Duration(s.ingestionStallAfter.Load()); d > 0 {
			return d
		}
	}
	return DefaultIngestionStallAfter
}

func (s *Store) baseWriteContext() context.Context {
	if s != nil && s.writeCtx != nil {
		return s.writeCtx
	}
	return context.Background()
}

func (s *Store) baseMaintContext() context.Context {
	if s != nil && s.maintCtx != nil {
		return s.maintCtx
	}
	return context.Background()
}

func (s *Store) newMaintContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(s.baseMaintContext(), timeout)
}

func (s *Store) newWriteTxContext() (context.Context, context.CancelFunc) {
	parent := s.baseWriteContext()
	timeout := time.Duration(s.writeTxTimeout.Load())
	if timeout <= 0 {
		timeout = defaultWriteTxTimeout
	}
	if s.stopping.Load() {
		if deadlineNS := s.shutdownDeadlineNano.Load(); deadlineNS > 0 {
			remaining := time.Until(time.Unix(0, deadlineNS))
			if remaining <= 0 {
				ctx, cancel := context.WithCancel(parent)
				cancel()
				return ctx, cancel
			}
			if timeout > remaining {
				timeout = remaining
			}
		} else if timeout > shutdownWriteTxTimeout {
			timeout = shutdownWriteTxTimeout
		}
	}
	return context.WithTimeout(parent, timeout)
}

func (s *Store) sleepWriteBackoff(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-s.stopCh:
		return false
	case <-s.baseWriteContext().Done():
		return false
	}
}

func (s *Store) beginActiveWrite(phase int32) {
	s.activeWritePhase.Store(phase)
	s.activeWriteStartNano.Store(time.Now().UnixNano())
	s.stallHookMu.Lock()
	hook := s.beforeWriteOpHook
	s.stallHookMu.Unlock()
	if hook != nil {
		hook(phase)
	}
}

func (s *Store) endActiveWrite() {
	s.activeWriteStartNano.Store(0)
	s.activeWritePhase.Store(writePhaseNone)
}

func (s *Store) writeRetryAttempts() int {
	if s.startupMaintenanceActive.Load() {
		return startupMaintenanceBeginAttempts
	}
	return writeBatchBeginAttempts
}

func (s *Store) recordWriteSuccess(count int64) {
	s.lastWriteSuccessNano.Store(time.Now().UnixNano())
	if count > 0 {
		s.totalWrites.Add(count)
	}
	s.consecutiveWriteErrors.Store(0)
	s.firstConsecutiveErrorNano.Store(0)
	s.writeErrorMu.Lock()
	s.lastWriteError = ""
	s.writeErrorMu.Unlock()
}

func (s *Store) recordWriteFailure(err error, dropped bool) {
	if dropped {
		s.droppedBatches.Add(1)
	}
	s.consecutiveWriteErrors.Add(1)
	s.firstConsecutiveErrorNano.CompareAndSwap(0, time.Now().UnixNano())
	if err != nil {
		s.writeErrorMu.Lock()
		s.lastWriteError = err.Error()
		s.writeErrorMu.Unlock()
	}
}

func (s *Store) lastWriteErrorText() string {
	s.writeErrorMu.Lock()
	defer s.writeErrorMu.Unlock()
	return s.lastWriteError
}

// IngestionStall reports whether the background write worker has stopped making
// progress. Either a single write operation running for at least after, or an
// unbroken streak of write failures lasting at least after, counts as stalled
// once startup maintenance has finished (or exceeded its finite suppression
// window). The returned time is the latest evidence that writes were making
// progress.
func (s *Store) IngestionStall(now time.Time, after time.Duration) (time.Time, bool) {
	if s == nil || after <= 0 || s.stopping.Load() {
		return time.Time{}, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	if s.startupMaintenanceActive.Load() {
		startNS := s.startupMaintenanceStartNano.Load()
		if startNS == 0 || now.Sub(time.Unix(0, startNS).UTC()) < startupMaintenanceMaxSuppression {
			return time.Time{}, false
		}
	}

	var lastSuccess time.Time
	if ns := s.lastWriteSuccessNano.Load(); ns > 0 {
		lastSuccess = time.Unix(0, ns).UTC()
	}

	if activeNS := s.activeWriteStartNano.Load(); activeNS > 0 {
		activeSince := time.Unix(0, activeNS).UTC()
		if now.Sub(activeSince) >= after {
			if !lastSuccess.IsZero() && lastSuccess.Before(activeSince) {
				return lastSuccess, true
			}
			return activeSince, true
		}
	}

	if s.consecutiveWriteErrors.Load() > 0 {
		if errSinceNS := s.firstConsecutiveErrorNano.Load(); errSinceNS > 0 {
			errSince := time.Unix(0, errSinceNS).UTC()
			if now.Sub(errSince) >= after {
				if !lastSuccess.IsZero() && lastSuccess.Before(errSince) {
					return lastSuccess, true
				}
				return errSince, true
			}
		}
	}

	return time.Time{}, false
}

func (s *Store) shutdownDrainExpired() bool {
	if !s.stopping.Load() {
		return false
	}
	if s.baseWriteContext().Err() != nil {
		return true
	}
	if deadlineNS := s.shutdownDeadlineNano.Load(); deadlineNS > 0 {
		return time.Now().UnixNano() >= deadlineNS
	}
	return false
}

func (s *Store) processWriteRequests(requests []writeRequest) {
	if len(requests) == 0 {
		return
	}

	combined := make([]bufferedMetric, 0)
	doneChans := make([]chan struct{}, 0)
	for _, req := range requests {
		if len(req.metrics) > 0 {
			combined = append(combined, req.metrics...)
			s.queuedSamples.Add(-int64(len(req.metrics)))
		}
		if req.done != nil {
			doneChans = append(doneChans, req.done)
		}
	}
	defer func() {
		for _, done := range doneChans {
			close(done)
		}
	}()

	if len(combined) > 0 {
		if s.shutdownDrainExpired() {
			s.recordWriteFailure(context.DeadlineExceeded, true)
		} else {
			s.writeBatch(combined)
		}
	}
	for _, req := range requests {
		if len(req.availability) > 0 {
			if s.shutdownDrainExpired() {
				s.recordWriteFailure(context.DeadlineExceeded, true)
			} else {
				s.writeAvailabilityBatch(req.availability)
			}
		}
		if len(req.availabilityDeletes) > 0 {
			if s.shutdownDrainExpired() {
				s.recordWriteFailure(context.DeadlineExceeded, false)
			} else {
				s.deleteAvailabilityTargets(req.availabilityDeletes)
			}
		}
	}
}

// writeBatch writes a batch of metrics to the database
func (s *Store) writeBatch(metrics []bufferedMetric) {
	if len(metrics) == 0 {
		return
	}

	inputCount := len(metrics)
	metrics = coalesceMetricBatch(metrics)
	if len(metrics) == 0 {
		return
	}
	sortMetricBatchByKey(metrics, s.metricsLayout())
	if len(metrics) < inputCount {
		log.Debug().
			Int("input_count", inputCount).
			Int("count", len(metrics)).
			Msg("Coalesced duplicate metrics before write")
	}

	s.beginActiveWrite(writePhaseMetricsBatch)
	defer s.endActiveWrite()

	// Retry the whole transaction on SQLITE_BUSY with exponential backoff.
	// BEGIN is deferred, so the write lock is actually contended at the first
	// INSERT or at COMMIT. Retrying only Begin() would skip rows and commit an
	// empty transaction. While the one-time startup maintenance holds the
	// write lock, extend the budget rather than dropping durable history
	// during an upgrade (#2079 finding 5). The stopping check keeps shutdown
	// from waiting out the extended budget.
	maxAttempts := s.writeRetryAttempts()
	for attempt := 0; attempt < maxAttempts; attempt++ {
		retryable, written, rowErrors, firstRowErr, err := s.writeBatchOnce(metrics)
		// A different Store can finish the swap after this worker has
		// selected the old conflict target. The failed transaction rolled
		// back in full. Retry once against the verified primary key.
		if err != nil && isMetricsConflictTargetError(err) && s.refreshClusteredMetrics(err) {
			retryable, written, rowErrors, firstRowErr, err = s.writeBatchOnce(metrics)
		}
		if err == nil {
			if rowErrors > 0 {
				if written > 0 {
					s.lastWriteSuccessNano.Store(time.Now().UnixNano())
					s.totalWrites.Add(int64(written))
				}
				partialErr := fmt.Errorf("%d of %d metric inserts failed: %w", rowErrors, len(metrics), firstRowErr)
				s.recordWriteFailure(partialErr, false)
				log.Error().Err(partialErr).
					Str("component", "metrics_store").
					Str("action", "write_batch_partial").
					Int("written", written).
					Int("failed", rowErrors).
					Int64("consecutive_write_errors", s.consecutiveWriteErrors.Load()).
					Msg("Metrics batch committed with row insert errors")
				return
			}
			s.recordWriteSuccess(int64(written))
			log.Debug().Int("input_count", inputCount).Int("count", written).Msg("Wrote metrics batch")
			return
		}
		if !retryable || attempt == maxAttempts-1 || s.stopping.Load() || s.baseWriteContext().Err() != nil {
			s.recordWriteFailure(err, true)
			log.Error().Err(err).
				Str("component", "metrics_store").
				Str("action", "write_batch").
				Int("batch_size", len(metrics)).
				Int64("consecutive_write_errors", s.consecutiveWriteErrors.Load()).
				Msg("Failed to write metrics batch")
			return
		}
		backoff := time.Duration(100*(attempt+1)) * time.Millisecond
		if backoff > maxWriteRetryBackoff {
			backoff = maxWriteRetryBackoff
		}
		if !s.sleepWriteBackoff(backoff) {
			s.recordWriteFailure(context.Canceled, true)
			return
		}
	}
}

// writeBatchOnce commits one metrics transaction. It reports retryable=true
// when the failure was a transient lock so the caller can retry the whole
// batch instead of dropping it. Non-retryable per-row insert errors are counted
// and surfaced so a partially failed or all-failed batch is never reported as
// unqualified healthy persistence.
func (s *Store) writeBatchOnce(metrics []bufferedMetric) (retryable bool, written int, rowErrors int, firstRowErr error, err error) {
	ctx, cancel := s.newWriteTxContext()
	defer cancel()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return false, 0, 0, nil, fmt.Errorf("begin metrics transaction timed out: %w", err)
		}
		return isRetryableWriteError(err), 0, 0, nil, fmt.Errorf("begin metrics transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	insert := `
        INSERT INTO metrics (resource_type, resource_id, metric_type, value, timestamp, tier)
        VALUES (?, ?, ?, ?, ?, ?)
        ON CONFLICT(resource_type, resource_id, metric_type, tier, timestamp)`
	blocked := s.metricsLayout() == metricsByTimeBlock
	if blocked {
		insert = `
            INSERT INTO metrics (resource_type, resource_id, metric_type, value, timestamp, tier, time_block)
            VALUES (?, ?, ?, ?, ?, ?, ?)
            ON CONFLICT(tier, time_block, resource_type, resource_id, timestamp, metric_type)`
	}
	stmt, err := tx.PrepareContext(ctx, insert+`
        DO UPDATE SET
            value = excluded.value,
            min_value = COALESCE(excluded.min_value, min_value),
            max_value = COALESCE(excluded.max_value, max_value)
    `)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return false, 0, 0, nil, fmt.Errorf("prepare metrics insert timed out: %w", err)
		}
		return isRetryableWriteError(err), 0, 0, nil, fmt.Errorf("prepare metrics insert: %w", err)
	}
	defer stmt.Close()

	for _, m := range metrics {
		ts := m.timestamp.Unix()
		if blocked {
			_, err = stmt.ExecContext(ctx, m.resourceType, m.resourceID, m.metricType, m.value, ts, string(m.tier), metricBlock(m.tier, ts))
		} else {
			_, err = stmt.ExecContext(ctx, m.resourceType, m.resourceID, m.metricType, m.value, ts, string(m.tier))
		}
		if err == nil {
			written++
			continue
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return false, 0, 0, nil, fmt.Errorf("insert metric timed out: %w", err)
		}
		if isMetricsConflictTargetError(err) {
			return false, 0, 0, nil, err
		}
		if isRetryableWriteError(err) {
			return true, 0, 0, nil, fmt.Errorf("insert metric: %w", err)
		}
		rowErrors++
		if firstRowErr == nil {
			firstRowErr = err
		}
		log.Warn().Err(err).
			Str("component", "metrics_store").
			Str("action", "insert_metric").
			Str("resource_type", m.resourceType).
			Str("resource_id", m.resourceID).
			Str("metric_type", m.metricType).
			Str("tier", string(m.tier)).
			Msg("Failed to insert metric")
	}

	if written == 0 && rowErrors > 0 {
		return false, 0, rowErrors, firstRowErr, fmt.Errorf("all %d metric inserts failed: %w", rowErrors, firstRowErr)
	}

	if err := tx.Commit(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return false, 0, 0, nil, fmt.Errorf("commit metrics batch timed out: %w", err)
		}
		return isRetryableWriteError(err), 0, 0, nil, fmt.Errorf("commit metrics batch: %w", err)
	}
	return false, written, rowErrors, firstRowErr, nil
}

func coalesceMetricBatch(metrics []bufferedMetric) []bufferedMetric {
	if len(metrics) < 2 {
		return metrics
	}

	indexes := make(map[metricBatchKey]int, len(metrics))
	coalesced := make([]bufferedMetric, 0, len(metrics))
	for _, metric := range metrics {
		key := metricBatchKey{
			resourceType:  metric.resourceType,
			resourceID:    metric.resourceID,
			metricType:    metric.metricType,
			timestampUnix: metric.timestamp.Unix(),
			tier:          metric.tier,
		}
		if index, ok := indexes[key]; ok {
			coalesced[index] = metric
			continue
		}

		indexes[key] = len(coalesced)
		coalesced = append(coalesced, metric)
	}

	return coalesced
}

// sortMetricBatchByKey follows the physical key of the active layout.
//
// Samples arrive interleaved by report, so a minute's batch touches every
// series' newest page many times over. One flush on a busy estate dirties more
// pages than the 2000 KiB page cache that pdb.PageCachePragma allows, and
// SQLite then spills dirty pages to the WAL mid-transaction and writes them
// again each time a later row lands on them. Inserting in key order finishes
// each page before moving on, so a page is written about once per commit.
// For 30 agents and 240 containers this cut WAL bytes per minute flush by
// about 39%, the same as raising the cache to 16 MiB, without the resident
// memory a larger cache costs (#1803, #1966).
func sortMetricBatchByKey(metrics []bufferedMetric, layout metricsLayout) {
	slices.SortFunc(metrics, func(a, b bufferedMetric) int {
		if layout == metricsByTimeBlock {
			if c := cmp.Compare(a.tier, b.tier); c != 0 {
				return c
			}
			if c := cmp.Compare(metricBlock(a.tier, a.timestamp.Unix()), metricBlock(b.tier, b.timestamp.Unix())); c != 0 {
				return c
			}
		}
		if c := strings.Compare(a.resourceType, b.resourceType); c != 0 {
			return c
		}
		if c := strings.Compare(a.resourceID, b.resourceID); c != 0 {
			return c
		}
		if c := strings.Compare(string(a.tier), string(b.tier)); c != 0 {
			return c
		}
		if c := cmp.Compare(a.timestamp.Unix(), b.timestamp.Unix()); c != 0 {
			return c
		}
		return strings.Compare(a.metricType, b.metricType)
	})
}

// coalesceQueuedRequests drains any already-queued write requests so the worker
// can commit pending metrics in a single SQLite transaction while preserving
// Flush completion barriers.
func (s *Store) coalesceQueuedRequests(initial writeRequest) []writeRequest {
	if len(initial.metrics) == 0 && len(initial.availability) == 0 && len(initial.availabilityDeletes) == 0 && initial.done == nil {
		return nil
	}

	combined := []writeRequest{initial}
	for {
		select {
		case next, ok := <-s.writeCh:
			if !ok {
				return combined
			}
			if len(next.metrics) == 0 && len(next.availability) == 0 && len(next.availabilityDeletes) == 0 && next.done == nil {
				continue
			}
			combined = append(combined, next)
		default:
			return combined
		}
	}
}

// Query retrieves one metric using the same tier reconciliation as fleet reads.
func (s *Store) Query(resourceType, resourceID, metricType string, start, end time.Time, stepSecs int64) ([]MetricPoint, error) {
	s.awaitFreshRead(resourceType, []string{resourceID}, []string{metricType})
	return s.QueryCommitted(resourceType, resourceID, metricType, start, end, stepSecs)
}

// QueryExact retrieves one metric strictly bounded by [start, end], admitting
// raw observations inside the window and retention rollups whose full source
// bucket fits inside [start, end].
func (s *Store) QueryExact(resourceType, resourceID, metricType string, start, end time.Time, stepSecs int64) ([]MetricPoint, error) {
	s.awaitFreshRead(resourceType, []string{resourceID}, []string{metricType})
	result, err := queryBatch(s, resourceType, []string{resourceID}, []string{metricType}, start, end, stepSecs, true, retainedMetricPoints)
	if err != nil {
		return nil, err
	}
	return result[normalizeMetricIdentifier(resourceID)][normalizeMetricType(metricType)], nil
}

// QueryCommitted is Query without the read-freshness flush: it returns only
// committed samples and never flushes the write buffer. It is for callers
// that merge their own fresher in-memory tail, such as alert metric windows,
// or that read spans where the newest minute cannot matter. Calling Query
// from those hot paths would flush the buffer on every evaluation and undo
// the write batching.
func (s *Store) QueryCommitted(resourceType, resourceID, metricType string, start, end time.Time, stepSecs int64) ([]MetricPoint, error) {
	result, err := s.queryBatch(resourceType, []string{resourceID}, []string{metricType}, start, end, stepSecs)
	if err != nil {
		return nil, err
	}
	return result[normalizeMetricIdentifier(resourceID)][normalizeMetricType(metricType)], nil
}

// QueryAll retrieves all metric types, filling observation times missing from
// the preferred tier before applying optional downsampling.
func (s *Store) QueryAll(resourceType, resourceID string, start, end time.Time, stepSecs int64) (map[string][]MetricPoint, error) {
	s.awaitFreshRead(resourceType, []string{resourceID}, nil)
	result, err := s.queryBatch(resourceType, []string{resourceID}, nil, start, end, stepSecs)
	if err != nil {
		return nil, err
	}
	metrics := result[normalizeMetricIdentifier(resourceID)]
	if metrics == nil {
		metrics = make(map[string][]MetricPoint)
	}
	return metrics, nil
}

// QueryAllExact retrieves all metric types strictly bounded by [start, end],
// admitting raw observations inside the window and retention rollups whose full
// source bucket fits inside [start, end].
func (s *Store) QueryAllExact(resourceType, resourceID string, start, end time.Time, stepSecs int64) (map[string][]MetricPoint, error) {
	s.awaitFreshRead(resourceType, []string{resourceID}, nil)
	result, err := queryBatch(s, resourceType, []string{resourceID}, nil, start, end, stepSecs, true, retainedMetricPoints)
	if err != nil {
		return nil, err
	}
	metrics := result[normalizeMetricIdentifier(resourceID)]
	if metrics == nil {
		metrics = make(map[string][]MetricPoint)
	}
	return metrics, nil
}

// queryAllBatchChunkSize limits the number of resource IDs per SQL IN clause
// to stay well within SQLite's host-parameter ceiling and keep individual
// queries fast.
const queryAllBatchChunkSize = 500

// Bound the empty slice headers for direct ordinal assembly. Unusually wide,
// sparse metric filters keep the existing map assembler instead.
const maxRetainedNumberedSeries = 4096

// QueryAllBatch retrieves all metric types for multiple resources of the same
// type. Returns map[resourceID]map[metricType][]MetricPoint. Resource IDs are
// deduplicated and chunked to stay within SQLite limits. Each chunk reads
// a consistent snapshot across its resources and tiers.
func (s *Store) QueryAllBatch(resourceType string, resourceIDs []string, start, end time.Time, stepSecs int64) (map[string]map[string][]MetricPoint, error) {
	s.awaitFreshRead(resourceType, resourceIDs, nil)
	return s.queryBatch(resourceType, resourceIDs, nil, start, end, stepSecs)
}

// QueryMetricTypesBatch retrieves only the requested metric types for multiple
// resources of the same type. Passing no metricTypes falls back to
// QueryAllBatch semantics.
func (s *Store) QueryMetricTypesBatch(
	resourceType string,
	resourceIDs []string,
	metricTypes []string,
	start, end time.Time,
	stepSecs int64,
) (map[string]map[string][]MetricPoint, error) {
	s.awaitFreshRead(resourceType, resourceIDs, metricTypes)
	return s.queryBatch(resourceType, resourceIDs, metricTypes, start, end, stepSecs)
}

// QueryMetricValues retrieves detached timestamp/value observations for one
// resource. It uses the same tier reconciliation and display buckets as QueryAll.
func (s *Store) QueryMetricValues(resourceType, resourceID string, start, end time.Time, stepSecs int64) (map[string][]models.MetricPoint, error) {
	s.awaitFreshRead(resourceType, []string{resourceID}, nil)
	result, err := queryBatch(s, resourceType, []string{resourceID}, nil, start, end, stepSecs, false, retainedMetricValues)
	if err != nil {
		return nil, err
	}
	series := result[normalizeMetricIdentifier(resourceID)]
	if series == nil {
		series = make(map[string][]models.MetricPoint)
	}
	return series, nil
}

// QueryMetricValuesBatch retrieves only timestamp/value observations, using
// canonical shared points and the same scope, filters, tiers and chunk limits as
// QueryMetricTypesBatch. Callers that need retained extrema use the full reader.
func (s *Store) QueryMetricValuesBatch(resourceType string, resourceIDs, metricTypes []string, start, end time.Time, stepSecs int64) (map[string]map[string][]models.MetricPoint, error) {
	s.awaitFreshRead(resourceType, resourceIDs, metricTypes)
	return queryBatch(s, resourceType, resourceIDs, metricTypes, start, end, stepSecs, false, retainedMetricValues)
}

// The projection couples the SQL column shape with the returned point type.
// Both readers share reconciliation, snapshot, ordering and chunking code.
type retainedProjection[T any] struct {
	valuesOnly bool
	point      func(MetricPoint) T
	compare    func(T, T) int
}

var retainedMetricPoints = retainedProjection[MetricPoint]{
	point:   func(p MetricPoint) MetricPoint { return p },
	compare: func(a, b MetricPoint) int { return a.Timestamp.Compare(b.Timestamp) },
}
var retainedMetricValues = retainedProjection[models.MetricPoint]{
	valuesOnly: true,
	point: func(p MetricPoint) models.MetricPoint {
		return models.MetricPoint{Value: p.Value, Timestamp: p.Timestamp}
	},
	compare: func(a, b models.MetricPoint) int { return a.Timestamp.Compare(b.Timestamp) },
}

// storeReadFreshness bounds how stale a metrics read may be. The write buffer
// holds raw samples for up to FlushInterval so each resource's newest page is
// rewritten less often. A public read (every Query* method except
// QueryCommitted) whose own series has a buffered sample that arrived longer
// ago than this flushes the buffer first, exactly as Flush does, and a read
// that arrives while such a flush is in flight waits for it. Readers therefore
// see what a 5-second flush gave them, a read never causes more than one
// commit, and reads of other series leave the batching alone.
var storeReadFreshness = 5 * time.Second

// awaitFreshRead makes the read's stale buffered samples visible before it
// queries, waiting no longer than the monitoring pipeline's bounded write so a
// slow disk cannot stall readers. An empty metricTypes means every metric.
func (s *Store) awaitFreshRead(resourceType string, resourceIDs, metricTypes []string) {
	resourceType = normalizeMetricResourceType(resourceType)
	ids := make(map[string]struct{}, len(resourceIDs))
	for _, id := range resourceIDs {
		ids[normalizeMetricIdentifier(id)] = struct{}{}
	}
	var metricSet map[string]struct{}
	if len(metricTypes) > 0 {
		metricSet = make(map[string]struct{}, len(metricTypes))
		for _, metric := range metricTypes {
			metricSet[storedObservationMetric(resourceType, normalizeMetricType(metric))] = struct{}{}
		}
	}
	cutoff := time.Now().Add(-storeReadFreshness)

	s.bufferMu.Lock()
	// Over the queue budget the disk is already behind: read what is
	// committed rather than queue another buffer-sized batch.
	if !s.stopping.Load() && s.queuedSamples.Load()+int64(len(s.buffer)) <= maxQueuedSamples &&
		!s.bufferedSince.IsZero() && !s.bufferedSince.After(cutoff) &&
		bufferHoldsStaleSeries(s.buffer, cutoff.UnixNano(), resourceType, ids, metricSet) {
		batch := s.detachBufferLocked()
		done := make(chan struct{})
		s.readFlush = done
		s.bufferMu.Unlock()
		s.boundedEnqueueAndWait(writeRequest{metrics: batch, done: done})
		s.bufferMu.Lock()
		if s.readFlush == done {
			s.readFlush = nil
		}
		s.bufferMu.Unlock()
		return
	}
	inflight := s.readFlush
	s.bufferMu.Unlock()
	if inflight == nil {
		return
	}
	timer := time.NewTimer(syncWriteWaitTimeout)
	defer timer.Stop()
	select {
	case <-inflight:
	case <-s.stopCh:
	case <-timer.C:
	}
}

// bufferHoldsStaleSeries reports whether the buffer holds a sample of the
// read's series that arrived at or before cutoffNano.
func bufferHoldsStaleSeries(buffer []bufferedMetric, cutoffNano int64, resourceType string, ids, metrics map[string]struct{}) bool {
	for _, m := range buffer {
		if m.arrivedNano == 0 || m.arrivedNano > cutoffNano || m.resourceType != resourceType {
			continue
		}
		if _, ok := ids[m.resourceID]; !ok {
			continue
		}
		if metrics == nil {
			return true
		}
		if _, ok := metrics[m.metricType]; ok {
			return true
		}
	}
	return false
}

func (s *Store) queryBatch(
	resourceType string,
	resourceIDs []string,
	metricTypes []string,
	start, end time.Time,
	stepSecs int64,
) (map[string]map[string][]MetricPoint, error) {
	return queryBatch(s, resourceType, resourceIDs, metricTypes, start, end, stepSecs, false, retainedMetricPoints)
}

func exactWindowSecondBounds(start, end time.Time) (int64, int64, bool) {
	if end.Before(start) {
		return 0, 0, false
	}
	startSec := start.Unix()
	if start.Nanosecond() > 0 {
		startSec++
	}
	endSec := end.Unix()
	if endSec < startSec {
		return 0, 0, false
	}
	return startSec, endSec, true
}

func exactWindowTierEndSec(tier Tier, startSec, endSec int64) (int64, bool) {
	bucket := tierBucketSeconds(tier)
	if bucket <= 1 {
		return endSec, endSec >= startSec
	}
	tierEnd := endSec - bucket
	return tierEnd, tierEnd >= startSec
}

func (s *Store) exactTierFallbacks(duration time.Duration, startSec, endSec int64) []Tier {
	var order []Tier
	switch s.selectTier(duration) {
	case TierRaw:
		order = []Tier{TierRaw, TierMinute, TierHourly, TierDaily}
	case TierMinute:
		order = []Tier{TierMinute, TierRaw, TierHourly, TierDaily}
	case TierHourly:
		order = []Tier{TierHourly, TierMinute, TierRaw, TierDaily}
	case TierDaily:
		order = []Tier{TierDaily, TierHourly, TierMinute, TierRaw}
	default:
		order = []Tier{TierRaw}
	}
	eligible := make([]Tier, 0, len(order))
	for _, tier := range order {
		if _, ok := exactWindowTierEndSec(tier, startSec, endSec); ok {
			eligible = append(eligible, tier)
		}
	}
	return eligible
}

func queryBatch[T any](
	s *Store,
	resourceType string,
	resourceIDs []string,
	metricTypes []string,
	start, end time.Time,
	stepSecs int64,
	exactWindow bool,
	projection retainedProjection[T],
) (map[string]map[string][]T, error) {
	resourceType = normalizeMetricResourceType(resourceType)
	// Deduplicate resource IDs.
	seen := make(map[string]struct{}, len(resourceIDs))
	unique := make([]string, 0, len(resourceIDs))
	for _, id := range resourceIDs {
		normalizedID := normalizeMetricIdentifier(id)
		if normalizedID == "" {
			continue
		}
		if _, dup := seen[normalizedID]; !dup {
			seen[normalizedID] = struct{}{}
			unique = append(unique, normalizedID)
		}
	}
	if len(unique) == 0 {
		return map[string]map[string][]T{}, nil
	}
	normalizedMetricTypes := normalizeMetricTypes(metricTypes)
	if hasDockerObservationContract(resourceType) {
		for i, metric := range normalizedMetricTypes {
			normalizedMetricTypes[i] = storedObservationMetric(resourceType, metric)
		}
	}

	var tiers []Tier
	if exactWindow {
		startSec, endSec, ok := exactWindowSecondBounds(start, end)
		if !ok {
			return map[string]map[string][]T{}, nil
		}
		tiers = s.exactTierFallbacks(end.Sub(start), startSec, endSec)
	} else {
		tiers = s.tierFallbacks(end.Sub(start))
	}
	if len(tiers) == 0 {
		return map[string]map[string][]T{}, nil
	}
	if len(unique) <= queryAllBatchChunkSize {
		return queryRetainedChunk(s, resourceType, unique, normalizedMetricTypes, start, end, stepSecs, exactWindow, tiers, projection)
	}

	result := make(map[string]map[string][]T, len(unique))
	// Reconcile every series in one snapshot per chunk. A resource with one
	// aggregate must not hide another metric or a newer tail in a different tier.
	for lo := 0; lo < len(unique); lo += queryAllBatchChunkSize {
		hi := min(lo+queryAllBatchChunkSize, len(unique))
		chunkResult, err := queryRetainedChunk(s, resourceType, unique[lo:hi], normalizedMetricTypes, start, end, stepSecs, exactWindow, tiers, projection)
		if err != nil {
			return nil, err
		}
		for id, metrics := range chunkResult {
			result[id] = metrics
		}
	}

	return result, nil
}

func normalizeMetricTypes(metricTypes []string) []string {
	if len(metricTypes) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(metricTypes))
	normalized := make([]string, 0, len(metricTypes))
	for _, metricType := range metricTypes {
		canonical := normalizeMetricType(metricType)
		if canonical == "" {
			continue
		}
		if _, exists := seen[canonical]; exists {
			continue
		}
		seen[canonical] = struct{}{}
		normalized = append(normalized, canonical)
	}
	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

type retainedQueryShape struct {
	resources, metrics     int
	tiers                  [4]Tier
	aggregate, groupSeries bool
	valuesOnly             bool
	layout                 metricsLayout
	blocks                 readBlockCounts
	packedSeries           bool
	packedKnownMetrics     bool
	exactWindow            bool
}

var retainedKnownMetrics = [...]string{
	"cpu", "memory", "disk", "netin", "netout",
}

func retainedQuerySecondBounds(start, end time.Time, exactWindow bool) (int64, int64) {
	if exactWindow {
		if startSec, endSec, ok := exactWindowSecondBounds(start, end); ok {
			return startSec, endSec
		}
	}
	return start.Unix(), end.Unix()
}

func retainedQueryParameters(resourceType string, resourceIDs, metricTypes []string, start, end time.Time, stepSecs int64, tiers []Tier, exactWindow bool, blocks readBlockCounts) []interface{} {
	params := make([]interface{}, 0, len(resourceIDs)+len(metricTypes)+2*len(tiers)+4)
	params = append(params, resourceType)
	for _, id := range resourceIDs {
		params = append(params, id)
	}
	for _, metric := range metricTypes {
		params = append(params, metric)
	}
	startSec, endSec := retainedQuerySecondBounds(start, end, exactWindow)
	params = append(params, startSec, endSec)
	for _, tier := range tiers {
		params = append(params, string(tier))
	}
	if stepSecs > 1 {
		params = append(params, stepSecs)
	}
	// Alphabetic names avoid the SQLite driver's repeated ordinal-to-string
	// conversions while matching numbered parameters in large scopes.
	for i, value := range params {
		params[i] = sql.Named("p"+strconv.Itoa(i+1), value)
	}
	return blocks.bind(params, tiers, startSec, endSec, exactWindow)
}

func (s *Store) retainedQuerySQL(resourceType string, resourceIDs, metricTypes []string, start, end time.Time, stepSecs int64, tiers []Tier, groupSeries, valuesOnly bool) (string, []interface{}) {
	return s.retainedQuerySQLForLayout(s.metricsLayout(), resourceType, resourceIDs, metricTypes, start, end, stepSecs, tiers, groupSeries, valuesOnly, false)
}

func (s *Store) retainedQuerySQLForLayout(layout metricsLayout, resourceType string, resourceIDs, metricTypes []string, start, end time.Time, stepSecs int64, tiers []Tier, groupSeries, valuesOnly, exactWindow bool) (string, []interface{}) {
	shape := retainedQueryShape{resources: len(resourceIDs), metrics: len(metricTypes), aggregate: stepSecs > 1, groupSeries: groupSeries, valuesOnly: valuesOnly, layout: layout, exactWindow: exactWindow}
	shape.blocks = metricReadBlocks(layout, len(resourceIDs), tiers, start, end, exactWindow)
	shape.packedSeries = retainedQueryUsesPackedSeries(len(resourceIDs), len(metricTypes), start, end, stepSecs, groupSeries, valuesOnly)
	shape.packedKnownMetrics = retainedQueryUsesPackedKnownMetrics(len(resourceIDs), len(metricTypes), start, end, stepSecs, groupSeries, valuesOnly)
	cacheable := len(tiers) <= len(shape.tiers)
	copy(shape.tiers[:], tiers)
	if cacheable {
		s.queryMu.Lock()
		query := s.readQueryShapes[shape]
		s.queryMu.Unlock()
		if query != "" {
			return query, retainedQueryParameters(resourceType, resourceIDs, metricTypes, start, end, stepSecs, tiers, exactWindow, shape.blocks)
		}
	}
	query, params := retainedQuerySQLWithLayout(layout, resourceType, resourceIDs, metricTypes, start, end, stepSecs, tiers, groupSeries, valuesOnly, exactWindow)
	if cacheable {
		s.queryMu.Lock()
		if len(s.readQueryShapes) < maxRetainedReadStatements {
			if s.readQueryShapes == nil {
				s.readQueryShapes = make(map[retainedQueryShape]string)
			}
			s.readQueryShapes[shape] = query
		}
		s.queryMu.Unlock()
	}
	return query, params
}

// Raw fleet reads return a statement-local resource number instead of decoding
// the same resource ID for every observation. Their detached output already
// holds every point, so order each completed series in Go rather than merging
// tier branches by repeated identity strings in SQLite. Streamed display
// buckets keep their ordered SQL path and bounded output allocation.
func retainedQueryUsesResourceOrdinals(resources int, stepSecs int64, groupSeries bool) bool {
	return resources > 1 && stepSecs <= 1 && !groupSeries
}

// A raw value read needs two integers identifying each observation: its
// statement-local series and timestamp. Carry them in one integer while the
// requested bounds prove multiplication and addition cannot overflow SQLite's
// signed integer. This is only row transport, never storage or API encoding.
// Extreme windows use the ordinary separate columns in the same reader.
func retainedQueryUsesPackedSeries(resources, metrics int, start, end time.Time, stepSecs int64, groupSeries, valuesOnly bool) bool {
	if !valuesOnly || metrics < 2 || !retainedQueryUsesResourceOrdinals(resources, stepSecs, groupSeries) {
		return false
	}
	if int64(metrics) > math.MaxInt64/int64(resources) {
		return false
	}
	series := int64(resources) * int64(metrics)
	return end.Unix() >= start.Unix() && start.Unix() >= math.MinInt64/series &&
		end.Unix() <= (math.MaxInt64-series+1)/series
}

func retainedQueryUsesPackedKnownMetrics(resources, metrics int, start, end time.Time, stepSecs int64, groupSeries, valuesOnly bool) bool {
	if !valuesOnly || metrics != 0 || !retainedQueryUsesResourceOrdinals(resources, stepSecs, groupSeries) {
		return false
	}
	slotCount := int64(len(retainedKnownMetrics))
	if slotCount > math.MaxInt64/int64(resources) {
		return false
	}
	series := int64(resources) * slotCount
	return end.Unix() >= start.Unix() && start.Unix() >= math.MinInt64/series &&
		end.Unix() <= (math.MaxInt64-series+1)/series
}

// retainedQuerySQLWithLayout reconciles overlapping storage buckets before any
// display aggregation. The preferred tier owns its bucket, lower tiers fill
// uncovered buckets, and a coarser fallback is omitted if a preferred point
// overlaps it. Presence never establishes continuous collection or per-series
// coverage. Every probe is restricted to the requested identities and timestamp
// window.
func retainedQuerySQLWithLayout(layout metricsLayout, resourceType string, resourceIDs, metricTypes []string, start, end time.Time, stepSecs int64, tiers []Tier, groupSeries, valuesOnly, exactWindow bool) (string, []interface{}) {
	index := layout.index()
	blocks := metricReadBlocks(layout, len(resourceIDs), tiers, start, end, exactWindow)
	params := retainedQueryParameters(resourceType, resourceIDs, metricTypes, start, end, stepSecs, tiers, exactWindow, blocks)
	resourceOrdinals := retainedQueryUsesResourceOrdinals(len(resourceIDs), stepSecs, groupSeries)
	// Which tiers read their blocks from a list outside the metrics table.
	listsBlocks := func(tierIndex int) bool {
		return layout == metricsByTimeBlock && !blocks.named(tierIndex)
	}
	seriesOrdinals := resourceOrdinals && len(metricTypes) > 1
	packedSeries := retainedQueryUsesPackedSeries(len(resourceIDs), len(metricTypes), start, end, stepSecs, groupSeries, valuesOnly)
	packedKnownMetrics := retainedQueryUsesPackedKnownMetrics(len(resourceIDs), len(metricTypes), start, end, stepSecs, groupSeries, valuesOnly)
	var seriesExpression string
	identityColumns := ""
	if len(resourceIDs) != 1 {
		if seriesOrdinals {
			// A filtered fleet already binds every metric name. Return one
			// statement-local series number instead of decoding its resource
			// number and the same metric string for every observation.
			metricCases := make([]string, len(metricTypes))
			for i := range metricTypes {
				metricCases[i] = fmt.Sprintf("WHEN :p%d THEN %d", 2+len(resourceIDs)+i, i)
			}
			seriesExpression = fmt.Sprintf("(r.resource_number * %d + CASE m.metric_type %s END)", len(metricTypes), strings.Join(metricCases, " "))
			identityColumns = seriesExpression + " AS series_number, "
		} else if !packedKnownMetrics {
			if resourceOrdinals {
				identityColumns += "r.resource_number, "
			} else {
				identityColumns += "resource_id, "
			}
		}
	}
	if len(metricTypes) != 1 && !seriesOrdinals && !packedKnownMetrics {
		identityColumns += "metric_type, "
	}
	// Reuse SQLite's named bindings across every branch and overlap probe.
	// Each identity, timestamp and display step is bound only once per read.
	slots := func(first, count int) string {
		values := make([]string, count)
		for i := range values {
			values[i] = fmt.Sprintf(":p%d", first+i)
		}
		return strings.Join(values, ",")
	}
	idSlots := slots(2, len(resourceIDs))
	metricSlots := slots(2+len(resourceIDs), len(metricTypes))
	startParam := 2 + len(resourceIDs) + len(metricTypes)
	endParam := startParam + 1
	tierParam := endParam + 1
	stepParam := tierParam + len(tiers)
	tierUpperExpr := func(tier Tier) string {
		if exactWindow {
			if bucket := tierBucketSeconds(tier); bucket > 1 {
				return fmt.Sprintf("(:p%d - %d)", endParam, bucket)
			}
		}
		return fmt.Sprintf(":p%d", endParam)
	}
	tierLowerExpr := func(tier Tier) string {
		if back := tierStartReach(tier, exactWindow); back > 0 {
			return fmt.Sprintf("(:p%d - %d)", startParam, back)
		}
		return fmt.Sprintf(":p%d", startParam)
	}
	// A daily average is stored under the midnight its day began. Show it at
	// the middle of that day, held inside the requested window.
	timestampExpr := func(tier Tier, column string) string {
		if tier != TierDaily {
			return column
		}
		return fmt.Sprintf("MIN(MAX(%s + %d, :p%d), :p%d)", column, tierBucketSeconds(tier)/2, startParam, endParam)
	}
	scope := func(alias string, tierIndex int) string {
		clause := alias + ".resource_type = :p1 AND " + alias + ".resource_id IN (" + idSlots + ")"
		if resourceOrdinals && alias == "m" {
			clause = alias + ".resource_type = :p1 AND " + alias + ".resource_id = r.resource_id"
		}
		if blocks.named(tierIndex) {
			clause += blocks.scope(alias, tierIndex)
		} else if listsBlocks(tierIndex) {
			clause += " AND " + alias + ".time_block = " + tierBlocks(tierIndex) + ".b"
		}
		if len(metricTypes) > 0 {
			clause += " AND " + alias + ".metric_type IN (" + metricSlots + ")"
		}
		return clause + fmt.Sprintf(" AND %s.tier = :p%d AND %s.timestamp >= %s AND %s.timestamp <= %s", alias, tierParam+tierIndex, alias, tierLowerExpr(tiers[tierIndex]), alias, tierUpperExpr(tiers[tierIndex]))
	}
	directAggregate := stepSecs > 1 && len(tiers) == 1
	bucketExpression := func(column string) string {
		expression := fmt.Sprintf("(%s / :p%d) * :p%d + (:p%d / 2)", column, stepParam, stepParam, stepParam)
		if exactWindow {
			expression = fmt.Sprintf("MIN(MAX(%s, :p%d), :p%d)", expression, startParam, endParam)
		}
		return expression
	}
	projectionFor := func(tier Tier) string {
		timestamp := timestampExpr(tier, "m.timestamp")
		if directAggregate {
			projection := identityColumns + bucketExpression(timestamp) + ` AS bucket_ts, AVG(m.value)`
			if !valuesOnly {
				projection += `, MIN(COALESCE(m.min_value, m.value)), MAX(COALESCE(m.max_value, m.value))`
			}
			return projection
		}
		// Preserve nullable extrema across the row boundary. Materializing the
		// value again for each missing bound makes SQLite and its driver decode
		// three floats for an observation that stores only one.
		projection := identityColumns + timestamp + ` AS timestamp, m.value`
		if packedSeries {
			projection = fmt.Sprintf("(%s * %d + %s) AS series_sample, m.value", timestamp, len(resourceIDs)*len(metricTypes), seriesExpression)
		} else if packedKnownMetrics {
			slotCount := len(retainedKnownMetrics)
			knownWidth := len(resourceIDs) * slotCount
			var caseBuilder strings.Builder
			caseBuilder.WriteString("CASE m.metric_type")
			for i, name := range retainedKnownMetrics {
				fmt.Fprintf(&caseBuilder, " WHEN '%s' THEN %s * %d + r.resource_number * %d + %d", name, timestamp, knownWidth, slotCount, i)
			}
			fmt.Fprintf(&caseBuilder, " ELSE (%s * %d + r.resource_number) || ':' || m.metric_type END AS series_sample, m.value", timestamp, len(resourceIDs))
			projection = caseBuilder.String()
		}
		if !valuesOnly {
			projection += `, m.min_value, m.max_value`
		}
		return projection
	}
	branches := make([]string, 0, len(tiers))
	for i, tier := range tiers {
		from := "metrics AS m INDEXED BY " + index
		if resourceOrdinals {
			// Keep each requested resource outside its indexed value range. The
			// request table is bounded by the existing 500-resource chunk size.
			from = "requested_resources AS r CROSS JOIN " + from
		}
		if listsBlocks(i) {
			from = tierBlocks(i) + " CROSS JOIN " + from
		}
		branch := "SELECT " + projectionFor(tier) + " FROM " + from + " WHERE " + scope("m", i)
		for j, preferred := range tiers[:i] {
			// SQLite evaluates the uncorrelated existence check once. An empty
			// preferred tier must not incur a correlated index probe for every
			// fallback observation. Both checks use this statement's snapshot.
			coverage := "metrics AS coverage INDEXED BY " + index
			if listsBlocks(j) {
				coverage = tierBlocks(j) + " CROSS JOIN " + coverage
			}
			branch += " AND (NOT EXISTS (SELECT 1 FROM " + coverage + " WHERE " + scope("coverage", j) + ") OR NOT EXISTS ("
			bucket := max(tierBucketSeconds(tier), tierBucketSeconds(preferred))
			// Name the identity index here too: with a time-major identity
			// tree the planner otherwise seeks this correlated probe on
			// (tier, timestamp) alone and walks every resource in the bucket.
			branch += `
    SELECT 1 FROM metrics AS h INDEXED BY ` + index + `
    WHERE h.resource_type = m.resource_type AND h.resource_id = m.resource_id`
			if blocks.named(j) && metricBlockSeconds(preferred) < bucket {
				// A small request can probe its whole range more cheaply
				// than enumerating sparse blocks in each coarser bucket.
				branch += blocks.scope("h", j)
			} else if layout == metricsByTimeBlock {
				branch += metricOverlapBlockScope(fmt.Sprintf(":p%d", tierParam+j), preferred, bucket)
			}
			branch += fmt.Sprintf(`
    AND h.metric_type = m.metric_type AND h.tier = :p%d
    AND h.timestamp >= MAX(%s, (m.timestamp / %d) * %d)
    AND h.timestamp <= %s AND h.timestamp < (m.timestamp / %d) * %d + %d
   ))`, tierParam+j, tierLowerExpr(preferred), bucket, bucket, tierUpperExpr(preferred), bucket, bucket, bucket)
		}
		branches = append(branches, branch)
	}
	query := strings.Join(branches, " UNION ALL ")
	if directAggregate {
		query += " GROUP BY " + identityColumns + "bucket_ts ORDER BY " + identityColumns + "bucket_ts ASC"
	} else if stepSecs > 1 {
		aggregate := "SELECT " + identityColumns + bucketExpression("timestamp") + ` AS bucket_ts, AVG(value)`
		if !valuesOnly {
			aggregate += `, MIN(COALESCE(min_value, value)), MAX(COALESCE(max_value, value))`
		}
		query = aggregate + " FROM (" + query + ") GROUP BY " + identityColumns + "bucket_ts ORDER BY " + identityColumns + "bucket_ts ASC"
	} else if !resourceOrdinals && (groupSeries || (layout != metricsByTimeBlock && !slices.Contains(tiers, TierDaily))) {
		orderColumns := identityColumns
		if !groupSeries {
			// The identity index is time-major within each resource. Metric
			// filters do not require metric-major output: the result assembler
			// handles interleaved series while preserving each series' time order.
			// Only streamed display buckets need consecutive metric groups.
			orderColumns = ""
			if len(resourceIDs) != 1 {
				orderColumns = "resource_id, "
			}
		}
		query += " ORDER BY " + orderColumns + "timestamp ASC"
	}
	var lists []string
	if resourceOrdinals {
		resources := make([]string, len(resourceIDs))
		for i := range resources {
			resources[i] = fmt.Sprintf("(%d,:p%d)", i, i+2)
		}
		lists = append(lists, "requested_resources(resource_number, resource_id) AS MATERIALIZED (VALUES "+strings.Join(resources, ",")+")")
	}
	for i, tier := range tiers {
		if !listsBlocks(i) {
			continue
		}
		if i < len(blocks) && blocks[i] == countedReadBlocks {
			lists = append(lists, fmt.Sprintf("%s(b) AS NOT MATERIALIZED (%s)", tierBlocks(i), countedBlocksSQL(fmt.Sprintf(":b%d", i), fmt.Sprintf(":e%d", i))))
		} else {
			lists = append(lists, fmt.Sprintf("%s(b) AS MATERIALIZED (%s)", tierBlocks(i), populatedBlocksSQL(fmt.Sprintf(":p%d", tierParam+i), tierLowerExpr(tier), tierUpperExpr(tier), tier)))
		}
	}
	if len(lists) > 0 {
		query = "WITH " + strings.Join(lists, ", ") + " " + query
	}
	return query, params
}

// tierStartReach is how far before the window a tier is read. The daily average
// for the day a window starts in is stored under the midnight before it, so
// reading only from the start would leave up to a day blank. Exact windows
// admit only whole buckets and never reach back.
func tierStartReach(tier Tier, exactWindow bool) int64 {
	if exactWindow || tier != TierDaily {
		return 0
	}
	return tierBucketSeconds(tier) - 1
}

func tierBucketSeconds(tier Tier) int64 {
	switch tier {
	case TierMinute:
		return 60
	case TierHourly:
		return 3600
	case TierDaily:
		return 86400
	default:
		return 1
	}
}

// The database owns statement closure. Once the bounded set is full, uncommon
// parameter-count shapes run uncached. No result, tier presence or time window
// is cached, and no eviction can close a statement another reader is binding.
const maxRetainedReadStatements = 32

func (s *Store) retainedReadStatement(query string) (*pdb.InstrumentedStmt, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	if stmt := s.readStatements[query]; stmt != nil {
		return stmt, nil
	}
	if len(s.readStatements) >= maxRetainedReadStatements {
		return nil, nil
	}
	stmt, err := s.db.Prepare(query)
	if err != nil {
		return nil, err
	}
	if s.readStatements == nil {
		s.readStatements = make(map[string]*pdb.InstrumentedStmt)
	}
	s.readStatements[query] = stmt
	return stmt, nil
}

func queryRetainedChunk[T any](s *Store, resourceType string, resourceIDs []string, metricTypes []string, start, end time.Time, stepSecs int64, exactWindow bool, tiers []Tier, projection retainedProjection[T]) (map[string]map[string][]T, error) {
	result, err := queryRetainedChunkAttempt(s, resourceType, resourceIDs, metricTypes, start, end, stepSecs, exactWindow, tiers, projection)
	if err != nil && s.refreshClusteredMetrics(err) {
		return queryRetainedChunkAttempt(s, resourceType, resourceIDs, metricTypes, start, end, stepSecs, exactWindow, tiers, projection)
	}
	return result, err
}

func queryRetainedChunkAttempt[T any](s *Store, resourceType string, resourceIDs []string, metricTypes []string, start, end time.Time, stepSecs int64, exactWindow bool, tiers []Tier, projection retainedProjection[T]) (map[string]map[string][]T, error) {
	// Keep the index selection fixed for this read snapshot across cutover.
	layout := s.metricsLayout()
	index := layout.index()
	startSec, endSec := retainedQuerySecondBounds(start, end, exactWindow)
	var tx *pdb.InstrumentedTx
	if stepSecs > 1 {
		// Determine which tiers exist in the same read snapshot used below. An
		// all-raw series should cost a direct range read, not a UNION and an empty
		// overlap probe for every observation. Presence does not imply coverage:
		// every tier with any matching observations still participates.
		// EXISTS needs only indexed identity and time columns. Do not build or
		// order the value projection for each presence probe.
		blocks := metricReadBlocks(layout, len(resourceIDs), tiers, start, end, exactWindow)
		checks := make([]string, len(tiers))
		checkParams := make([]interface{}, 0, len(tiers)*(len(resourceIDs)+len(metricTypes)+6))
		bind := func(value any) string {
			checkParams = append(checkParams, value)
			return "?" + strconv.Itoa(len(checkParams))
		}
		bindAll := func(values []string) string {
			slots := make([]string, len(values))
			for i, value := range values {
				slots[i] = bind(value)
			}
			return strings.Join(slots, ",")
		}
		present := make([]bool, len(tiers))
		checkDestinations := make([]interface{}, len(tiers))
		for i, tier := range tiers {
			checkDestinations[i] = &present[i]
			tierStart, tierEnd := startSec-tierStartReach(tier, exactWindow), endSec
			if exactWindow {
				if upper, ok := exactWindowTierEndSec(tier, startSec, endSec); ok {
					tierEnd = upper
				}
			}
			scope := "resource_type = " + bind(resourceType) + " AND resource_id IN (" + bindAll(resourceIDs) + ")"
			if len(metricTypes) > 0 {
				scope += " AND metric_type IN (" + bindAll(metricTypes) + ")"
			}
			tierSlot, startSlot, endSlot := bind(string(tier)), bind(tierStart), bind(tierEnd)
			scope += " AND tier = " + tierSlot + " AND timestamp >= " + startSlot + " AND timestamp <= " + endSlot
			from := "metrics INDEXED BY " + index
			if blocks.named(i) {
				scope += namedBlockScope("", bind(metricBlock(tier, tierStart)), int(blocks[i]))
			} else if layout == metricsByTimeBlock {
				list := populatedBlocksSQL(tierSlot, startSlot, endSlot, tier)
				if i < len(blocks) && blocks[i] == countedReadBlocks {
					list = countedBlocksSQL(bind(metricBlock(tier, tierStart)), bind(metricBlock(tier, endSec)))
				}
				from = "(" + list + ") AS listed CROSS JOIN " + from
				scope += " AND time_block = listed.b"
			}
			checks[i] = "EXISTS (SELECT 1 FROM " + from + " WHERE " + scope + ")"
		}
		presenceQuery := "SELECT " + strings.Join(checks, ", ")
		statement, err := s.retainedReadStatement(presenceQuery)
		if err != nil {
			return nil, fmt.Errorf("prepare retained metrics presence: %w", err)
		}
		// Prepare before acquiring the transaction so a one-connection pool never
		// waits for itself while preparing a database-level statement.
		tx, err = s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return nil, fmt.Errorf("begin retained metrics snapshot: %w", err)
		}
		defer tx.Rollback()
		var presenceRow *sql.Row
		if statement != nil {
			bound := tx.Stmt(statement)
			defer bound.Close()
			presenceRow = bound.QueryRow(checkParams...)
		} else {
			presenceRow = tx.QueryRow(presenceQuery, checkParams...)
		}
		if err := presenceRow.Scan(checkDestinations...); err != nil {
			return nil, fmt.Errorf("inspect retained metrics tiers: %w", err)
		}
		available := make([]Tier, 0, len(tiers))
		for i, tier := range tiers {
			if present[i] {
				available = append(available, tier)
			}
		}
		if len(available) == 0 {
			return make(map[string]map[string][]T), nil
		}
		tiers = available
	}
	// Stream ordered fleet results into display buckets in Go. Single-resource
	// charts aggregate in SQLite to bound rows crossing into Go.
	streamBuckets := stepSecs > 1 && len(resourceIDs) > 1
	queryStep := stepSecs
	if streamBuckets {
		queryStep = 0
	}
	// A block-first key cannot supply the series order of a streamed read, and
	// a fleet-wide sort can spill the entire history to disk. Read it like a
	// plain fleet and collect each series' display buckets in Go instead.
	mergeBuckets := streamBuckets && layout == metricsByTimeBlock
	streamBuckets = streamBuckets && !mergeBuckets
	sqlQuery, params := s.retainedQuerySQLForLayout(layout, resourceType, resourceIDs, metricTypes, start, end, queryStep, tiers, streamBuckets, projection.valuesOnly, exactWindow)
	queryRows := func() (*sql.Rows, error) { return tx.Query(sqlQuery, params...) }
	if tx == nil {
		// One SQLite statement already owns a consistent read snapshot. Plain
		// retained reads need neither a separate presence probe nor a transaction
		// wrapper. Compile the canonical reconciliation query once per shape.
		statement, prepareErr := s.retainedReadStatement(sqlQuery)
		if prepareErr != nil {
			return nil, fmt.Errorf("prepare retained metrics query: %w", prepareErr)
		}
		if statement != nil {
			queryRows = func() (*sql.Rows, error) { return statement.Query(params...) }
		} else {
			queryRows = func() (*sql.Rows, error) { return s.db.Query(sqlQuery, params...) }
		}
	}

	result := make(map[string]map[string][]T, len(resourceIDs))
	if err := scanRetainedScope(queryRows, result, layout, resourceIDs, metricTypes, start, end, stepSecs, streamBuckets, mergeBuckets, exactWindow, tiers, projection); err != nil {
		return nil, err
	}
	if hasDockerObservationContract(resourceType) {
		projectDockerObservations(result)
	}
	return result, nil
}

func scanRetainedScope[T any](
	queryRows func() (*sql.Rows, error),
	result map[string]map[string][]T,
	layout metricsLayout,
	resourceIDs, metricTypes []string,
	start, end time.Time,
	stepSecs int64,
	streamBuckets, mergeBuckets, exactWindow bool,
	tiers []Tier,
	projection retainedProjection[T],
) error {
	startSec, endSec := retainedQuerySecondBounds(start, end, exactWindow)
	displaySecs := stepSecs
	if mergeBuckets {
		stepSecs = 0
	}
	resourceOrdinals := retainedQueryUsesResourceOrdinals(len(resourceIDs), stepSecs, streamBuckets)
	seriesOrdinals := resourceOrdinals && len(metricTypes) > 1
	packedSeries := retainedQueryUsesPackedSeries(len(resourceIDs), len(metricTypes), start, end, stepSecs, streamBuckets, projection.valuesOnly)
	packedKnownMetrics := retainedQueryUsesPackedKnownMetrics(len(resourceIDs), len(metricTypes), start, end, stepSecs, streamBuckets, projection.valuesOnly)
	seriesWidth := int64(len(resourceIDs)) * int64(len(metricTypes))
	knownSlotCount := len(retainedKnownMetrics)
	knownSeriesWidth := int64(len(resourceIDs)) * int64(knownSlotCount)

	// Retry on SQLITE_BUSY
	var rows *sql.Rows
	var err error
	for i := 0; i < 5; i++ {
		rows, err = queryRows()
		if err == nil {
			break
		}
		if i < 4 && isRetryableWriteError(err) {
			time.Sleep(time.Duration(100*(i+1)) * time.Millisecond)
			continue
		}
		return fmt.Errorf("failed to batch query metrics: %w", err)
	}
	defer rows.Close()

	seriesCapacity := estimateRetainedSeriesCapacity(start, end, displaySecs, tiers)
	var merged [][]displayBuckets
	if mergeBuckets {
		merged = make([][]displayBuckets, len(resourceIDs))
	}
	mergePoint := func(resource int, metric string, p MetricPoint, ts int64) {
		series := merged[resource]
		at := slices.IndexFunc(series, func(d displayBuckets) bool { return d.metric == metric })
		if at < 0 {
			at = len(series)
			series = append(series, displayBuckets{metric: metric, buckets: make([]displayBucket, 0, seriesCapacity)})
			merged[resource] = series
		}
		series[at].add((ts/displaySecs)*displaySecs, p)
	}
	// Filtered raw fleets already return a statement-local series number.
	// Accumulate by that number directly: time-major rows interleave metrics,
	// so resolving strings and flushing nested maps on every row defeats the
	// compact transport. Bind names once per nonempty series after the read.
	var numberedSeries [][]T
	if !mergeBuckets && seriesOrdinals && len(resourceIDs)*len(metricTypes) <= maxRetainedNumberedSeries {
		numberedSeries = make([][]T, len(resourceIDs)*len(metricTypes))
	}
	var knownNumberedSeries [][]T
	if !mergeBuckets && packedKnownMetrics && len(resourceIDs)*len(retainedKnownMetrics) <= maxRetainedNumberedSeries {
		knownNumberedSeries = make([][]T, len(resourceIDs)*len(retainedKnownMetrics))
	}

	// Consecutive points in one series append directly to its slice. Flush on
	// a series change so interleaved metrics can resume their existing slices
	// without performing repeated nested-map lookups for every observation.
	var outputResource, outputMetric string
	var outputMetrics map[string][]T
	var outputPoints []T
	flushSeries := func() {
		if outputMetrics != nil {
			outputMetrics[outputMetric] = outputPoints
		}
	}
	appendPoint := func(resourceID, metricType string, point MetricPoint) {
		if outputMetrics == nil || outputResource != resourceID || outputMetric != metricType {
			flushSeries()
			if outputMetrics == nil || outputResource != resourceID {
				outputResource = resourceID
				outputMetrics = result[resourceID]
				if outputMetrics == nil {
					outputMetrics = make(map[string][]T, 8)
					result[resourceID] = outputMetrics
				}
			}
			outputMetric = metricType
			outputPoints = outputMetrics[metricType]
			if outputPoints == nil {
				outputPoints = make([]T, 0, seriesCapacity)
			}
		}
		outputPoints = append(outputPoints, projection.point(point))
	}
	bucketTime := func(start int64) time.Time {
		ts := start + displaySecs/2
		if exactWindow {
			ts = min(max(ts, startSec), endSec)
		}
		return time.Unix(ts, 0)
	}
	var bucketResource, bucketMetric string
	var bucketStart int64
	var bucketPoint MetricPoint
	var bucketCount int
	flushBucket := func() {
		if bucketCount == 0 {
			return
		}
		bucketPoint.Value /= float64(bucketCount)
		bucketPoint.Timestamp = bucketTime(bucketStart)
		appendPoint(bucketResource, bucketMetric, bucketPoint)
		bucketCount = 0
	}
	var resourceID, metricType string
	var resourceNumber retainedInt64
	var resourceIndex int
	var packedSample retainedPackedSample
	var ts retainedInt64
	var value retainedFloat64
	var p MetricPoint
	var low, high sql.NullFloat64
	destinations := make([]interface{}, 0, 6)
	if len(resourceIDs) == 1 {
		resourceID = resourceIDs[0]
	} else if packedKnownMetrics {
		destinations = append(destinations, &packedSample)
	} else if resourceOrdinals {
		destinations = append(destinations, &resourceNumber)
	} else {
		destinations = append(destinations, &resourceID)
	}
	if len(metricTypes) == 1 {
		metricType = metricTypes[0]
	} else if !seriesOrdinals && !packedKnownMetrics {
		destinations = append(destinations, &metricType)
	}
	if !packedSeries && !packedKnownMetrics {
		destinations = append(destinations, &ts)
	}
	destinations = append(destinations, &value)
	if !projection.valuesOnly {
		destinations = append(destinations, &low, &high)
	}
	for rows.Next() {
		if err := rows.Scan(destinations...); err != nil {
			log.Warn().Err(err).Msg("Failed to scan batch metric row")
			continue
		}
		if packedKnownMetrics {
			if !packedSample.isCustom {
				encoded := packedSample.packed
				ts = retainedInt64(encoded / knownSeriesWidth)
				slot := encoded % knownSeriesWidth
				if slot < 0 {
					slot += knownSeriesWidth
					ts--
				}
				resIdx := int(slot / int64(knownSlotCount))
				metricIdx := int(slot % int64(knownSlotCount))
				if resIdx < 0 || resIdx >= len(resourceIDs) || metricIdx < 0 || metricIdx >= knownSlotCount {
					return fmt.Errorf("invalid retained packed known series slot %d", slot)
				}
				p.Value = float64(value)
				if mergeBuckets {
					mergePoint(resIdx, retainedKnownMetrics[metricIdx], p, int64(ts))
					continue
				}
				p.Timestamp = time.Unix(int64(ts), 0)
				if knownNumberedSeries != nil {
					flatIdx := resIdx*knownSlotCount + metricIdx
					points := knownNumberedSeries[flatIdx]
					if points == nil && seriesCapacity > 0 {
						points = make([]T, 0, seriesCapacity)
					}
					knownNumberedSeries[flatIdx] = append(points, projection.point(p))
				} else {
					appendPoint(resourceIDs[resIdx], retainedKnownMetrics[metricIdx], p)
				}
				continue
			}
			numStr, name, ok := strings.Cut(packedSample.custom, ":")
			if !ok {
				return fmt.Errorf("invalid retained custom sample key %q", packedSample.custom)
			}
			encoded, err := strconv.ParseInt(numStr, 10, 64)
			if err != nil {
				return fmt.Errorf("invalid retained custom sample ordinal %q: %w", numStr, err)
			}
			resWidth := int64(len(resourceIDs))
			ts = retainedInt64(encoded / resWidth)
			resIdx := encoded % resWidth
			if resIdx < 0 {
				resIdx += resWidth
				ts--
			}
			if resIdx < 0 || resIdx >= resWidth {
				return fmt.Errorf("invalid retained custom resource index %d", resIdx)
			}
			resourceIndex = int(resIdx)
			resourceID = resourceIDs[resIdx]
			metricType = name
		} else if packedSeries {
			encoded := int64(resourceNumber)
			ts = retainedInt64(encoded / seriesWidth)
			resourceNumber = retainedInt64(encoded % seriesWidth)
			// Go division truncates toward zero. Restore floor division for
			// observations before the Unix epoch so the ordinal stays positive.
			if resourceNumber < 0 {
				resourceNumber += retainedInt64(seriesWidth)
				ts--
			}
		}
		if resourceOrdinals && !packedKnownMetrics {
			if seriesOrdinals {
				if resourceNumber < 0 || resourceNumber >= retainedInt64(len(resourceIDs)*len(metricTypes)) {
					return fmt.Errorf("invalid retained series number %d", resourceNumber)
				}
				if numberedSeries == nil {
					resourceIndex = int(resourceNumber) / len(metricTypes)
					resourceID = resourceIDs[resourceIndex]
					metricType = metricTypes[resourceNumber%retainedInt64(len(metricTypes))]
				}
			} else if resourceNumber < 0 || resourceNumber >= retainedInt64(len(resourceIDs)) {
				return fmt.Errorf("invalid retained resource number %d for %d resources", resourceNumber, len(resourceIDs))
			} else {
				resourceIndex = int(resourceNumber)
				resourceID = resourceIDs[resourceIndex]
			}
		}
		p.Value = float64(value)
		if !projection.valuesOnly {
			p.Min, p.Max = p.Value, p.Value
			if low.Valid {
				p.Min = low.Float64
			}
			if high.Valid {
				p.Max = high.Float64
			}
		}
		if mergeBuckets {
			mergePoint(resourceIndex, metricType, p, int64(ts))
			continue
		}
		if !streamBuckets {
			p.Timestamp = time.Unix(int64(ts), 0)
			if numberedSeries != nil {
				points := numberedSeries[resourceNumber]
				if points == nil && seriesCapacity > 0 {
					points = make([]T, 0, seriesCapacity)
				}
				numberedSeries[resourceNumber] = append(points, projection.point(p))
			} else {
				appendPoint(resourceID, metricType, p)
			}
			continue
		}
		start := (int64(ts) / stepSecs) * stepSecs
		if bucketCount > 0 && (bucketResource != resourceID || bucketMetric != metricType || bucketStart != start) {
			flushBucket()
		}
		if bucketCount == 0 {
			bucketResource, bucketMetric, bucketStart = resourceID, metricType, start
			bucketPoint = p
		} else {
			bucketPoint.Value += p.Value
			bucketPoint.Min = min(bucketPoint.Min, p.Min)
			bucketPoint.Max = max(bucketPoint.Max, p.Max)
		}
		bucketCount++
	}

	if err := rows.Err(); err != nil {
		return err
	}

	flushBucket()
	flushSeries()
	for i, series := range merged {
		if len(series) == 0 {
			continue
		}
		metrics := make(map[string][]T, len(series))
		for _, d := range series {
			points := make([]T, len(d.buckets))
			for j, bucket := range d.buckets {
				bucket.point.Value /= float64(bucket.count)
				bucket.point.Timestamp = bucketTime(bucket.start)
				points[j] = projection.point(bucket.point)
			}
			metrics[d.metric] = points
		}
		result[resourceIDs[i]] = metrics
	}
	for number, points := range numberedSeries {
		if len(points) == 0 {
			continue
		}
		id := resourceIDs[number/len(metricTypes)]
		metrics := result[id]
		if metrics == nil {
			metrics = make(map[string][]T, 8)
			result[id] = metrics
		}
		metrics[metricTypes[number%len(metricTypes)]] = points
	}
	for number, points := range knownNumberedSeries {
		if len(points) == 0 {
			continue
		}
		id := resourceIDs[number/len(retainedKnownMetrics)]
		metrics := result[id]
		if metrics == nil {
			metrics = make(map[string][]T, 8)
			result[id] = metrics
		}
		metrics[retainedKnownMetrics[number%len(retainedKnownMetrics)]] = points
	}
	// Raw time blocks can interleave tiers. Moving daily averages off
	// midnight also changes their order. Sort only the detached series.
	if !mergeBuckets && (resourceOrdinals || (stepSecs <= 1 && (layout == metricsByTimeBlock || slices.Contains(tiers, TierDaily)))) {
		for _, metrics := range result {
			for _, points := range metrics {
				if !slices.IsSortedFunc(points, projection.compare) {
					slices.SortStableFunc(points, projection.compare)
				}
			}
		}
	}
	return nil
}

func estimateRetainedSeriesCapacity(start, end time.Time, stepSecs int64, tiers []Tier) int {
	if stepSecs > 1 {
		return estimateQueryAllBatchSeriesCapacity(start, end, stepSecs)
	}
	if !end.After(start) || len(tiers) == 0 {
		return 0
	}
	var cadence time.Duration
	maxCap := 1024
	switch tiers[0] {
	case TierMinute:
		cadence = time.Minute
	case TierHourly:
		cadence = time.Hour
	case TierDaily:
		cadence = 24 * time.Hour
	default:
		cadence = 30 * time.Second
		maxCap = 256
	}
	buckets := int(end.Sub(start)/cadence) + 2
	if buckets < 1 {
		return 1
	}
	if buckets > maxCap {
		return maxCap
	}
	return buckets
}

func estimateQueryAllBatchSeriesCapacity(start, end time.Time, stepSecs int64) int {
	if stepSecs <= 1 {
		return 0
	}
	if !end.After(start) {
		return 1
	}

	stepDuration := time.Duration(stepSecs) * time.Second
	buckets := int(end.Sub(start)/stepDuration) + 2
	if buckets < 1 {
		return 1
	}
	// The selected tier's actual resolution is usually far coarser than the
	// requested step, so the row count is much smaller than the bucket count.
	// Cap the preallocation; append still grows the slice for genuinely dense
	// series.
	if buckets > maxQueryAllSeriesCapacity {
		return maxQueryAllSeriesCapacity
	}
	return buckets
}

// selectTier chooses the appropriate data tier based on time range
// Tier selection defines preferred resolution, not a guarantee of coverage:
// - Raw: up to 2 hours (high-resolution real-time data)
// - Minute: up to 24 hours (recent detailed data)
// - Hourly: up to 7 days (medium-term history)
// - Daily: beyond 7 days (long-term historical data)
func (s *Store) selectTier(duration time.Duration) Tier {
	const (
		rawThreshold    = 2 * time.Hour
		minuteThreshold = 24 * time.Hour
		hourlyThreshold = 7 * 24 * time.Hour
	)

	switch {
	case duration <= rawThreshold:
		return TierRaw
	case duration <= minuteThreshold:
		return TierMinute
	case duration <= hourlyThreshold:
		return TierHourly
	default:
		return TierDaily
	}
}

func (s *Store) tierFallbacks(duration time.Duration) []Tier {
	switch s.selectTier(duration) {
	case TierRaw:
		// Coarser buckets fill times with no preferred raw observations.
		return []Tier{TierRaw, TierMinute, TierHourly}
	case TierMinute:
		// Raw observations fill missing minute buckets before hourly fallback.
		return []Tier{TierMinute, TierRaw, TierHourly}
	case TierHourly:
		return []Tier{TierHourly, TierMinute, TierRaw}
	case TierDaily:
		return []Tier{TierDaily, TierHourly, TierMinute, TierRaw}
	default:
		return []Tier{TierRaw}
	}
}

// backgroundWorker owns buffered metric ingestion. Maintenance work runs on a
// separate scheduler so a long startup migration, rollup, or retention pass
// cannot leave write requests unconsumed until the bounded channel overflows.
func (s *Store) backgroundWorker() {
	defer close(s.doneCh)

	flushTicker := time.NewTicker(s.config.FlushInterval)
	defer flushTicker.Stop()

	for {
		select {
		case <-s.stopCh:
			var remaining []writeRequest
			if batch := s.drainBuffer(); len(batch) > 0 {
				// Counted like a queued request so processing balances it.
				s.queuedSamples.Add(int64(len(batch)))
				remaining = append(remaining, writeRequest{metrics: batch})
			}
			// Do NOT close writeCh. Concurrent writers (WriteWithTier after
			// its stopping check, and WriteBatchSync/WriteBatchBounded which
			// never check stopping) may still be sending; closing the channel
			// races those sends and panics the process on shutdown. Drain what
			// is already queued instead, and let any late write land in the
			// buffered channel to be discarded with the store.
			for {
				select {
				case req := <-s.writeCh:
					remaining = append(remaining, req)
				default:
					s.processWriteRequests(remaining)
					return
				}
			}

		case req, ok := <-s.writeCh:
			if !ok {
				return
			}
			s.processWriteRequests(s.coalesceQueuedRequests(req))

		case <-flushTicker.C:
			s.flushBufferedAsync()
		}
	}
}

// maintenanceWorker owns startup maintenance and periodic rollup/retention
// scheduling. Its database writes may still wait behind live metric writes,
// but its CPU or read work cannot stop the ingestion worker from draining the
// write channel.
func (s *Store) maintenanceWorker() {
	defer close(s.maintenanceDoneCh)

	rollupTicker := time.NewTicker(s.config.RollupInterval)
	retentionTicker := time.NewTicker(1 * time.Hour)
	defer rollupTicker.Stop()
	defer retentionTicker.Stop()

	for {
		select {
		case <-s.stopCh:
			return

		case maintenance := <-s.maintenanceCh:
			if maintenance.run != nil {
				maintenance.run()
			}
			if maintenance.done != nil {
				close(maintenance.done)
			}

		case <-rollupTicker.C:
			s.runRollup()

		case <-retentionTicker.C:
			s.retentionPass()
		}
	}
}

// Flush writes any buffered metrics to the database and waits for all queued
// writes ahead of the flush barrier to become visible.
func (s *Store) Flush() {
	if s == nil || s.stopping.Load() {
		return
	}
	s.enqueueAndWait(writeRequest{metrics: s.drainBuffer()})
}

// runRollup aggregates raw data into higher tiers
func (s *Store) runRollup() {
	start := time.Now()
	s.dropSupersededSamples(start)

	// Rollup raw -> minute (for data older than 5 minutes)
	okRaw := s.rollupTier(TierRaw, TierMinute, time.Minute, rawRollupMinAge)

	// Rollup minute -> hourly (for data older than 1 hour)
	okMinute := s.rollupTier(TierMinute, TierHourly, time.Hour, time.Hour)

	// Rollup hourly -> daily (for data older than 24 hours)
	okHourly := s.rollupTier(TierHourly, TierDaily, 24*time.Hour, 24*time.Hour)

	if okRaw && okMinute && okHourly {
		s.lastRollupNano.Store(time.Now().UnixNano())
	}

	log.Debug().Dur("duration", time.Since(start)).Msg("Metrics rollup completed")
}

const (
	// clockSteadyFor is how long the clock has to run evenly before samples
	// ahead of it are taken for leftovers. A clock that is behind after a start
	// is normally put right well within it.
	clockSteadyFor = time.Hour
	// clockStepTolerance is the change of the clock that restarts that wait.
	clockStepTolerance = time.Minute
)

// dropSupersededSamples removes samples stored while the clock ran ahead, just
// before the time they claim really comes. They would be averaged with the
// real samples of those minutes, and their summaries would keep the real ones
// out. Only the time until after the next run is cleared, so that a clock that
// is wrong now costs no more history than it overwrites anyway.
func (s *Store) dropSupersededSamples(now time.Time) {
	step := now.Round(0).Sub(s.clockSeenWall) - now.Sub(s.clockSeenAt)
	s.clockSeenAt, s.clockSeenWall = now, now.Round(0)
	if s.clockSteadySince.IsZero() || step.Abs() > clockStepTolerance {
		s.clockSteadySince, s.samplesAheadUntil = now, -1
	}
	if now.Sub(s.clockSteadySince) < clockSteadyFor {
		return
	}
	tiers := []Tier{TierRaw, TierMinute, TierHourly, TierDaily}
	if s.samplesAheadUntil < 0 {
		s.samplesAheadUntil = 0
		for _, tier := range tiers {
			if at, ok := s.getMaxTimestampForTier(tier); ok {
				s.samplesAheadUntil = max(s.samplesAheadUntil, at)
			}
		}
	}
	from, until := now.Add(time.Minute).Unix(), now.Add(2*s.config.RollupInterval).Unix()
	if s.samplesAheadUntil < from {
		return
	}
	var deleted int64
	for _, tier := range tiers {
		query := "DELETE FROM metrics WHERE tier = ? AND timestamp BETWEEN ? AND ?"
		params := []any{string(tier), from, until}
		if s.metricsLayout() == metricsByTimeBlock {
			query += " AND time_block BETWEEN ? AND ?"
			params = append(params, metricBlock(tier, from), metricBlock(tier, until))
		}
		ctx, cancel := s.newMaintContext(maintenanceWriteTimeout)
		result, err := s.db.ExecContext(ctx, query, params...)
		cancel()
		if err != nil {
			log.Warn().Err(err).Str("tier", string(tier)).Msg("Failed to remove metrics dated ahead of the clock")
			return
		}
		count, _ := result.RowsAffected()
		deleted += count
	}
	if deleted > 0 {
		log.Info().Int64("deleted", deleted).Msg("Removed metrics that were stored while the clock ran ahead")
	}
}

// rollupTier aggregates data from one tier to another.
// Uses a single INSERT...SELECT...GROUP BY to batch-rollup all resource/metric
// combinations at once, replacing the previous N+1 pattern (candidate discovery
// query + per-candidate INSERT transaction).
func (s *Store) rollupTier(fromTier, toTier Tier, bucketSize, minAge time.Duration) bool {
	now := time.Now()
	cutoff := now.Add(-minAge).Unix()
	bucketSecs := int64(bucketSize.Seconds())
	if bucketSecs <= 0 {
		return true
	}
	cutoffBucket := (cutoff / bucketSecs) * bucketSecs
	if cutoffBucket <= 0 {
		return true
	}

	metaKey := fmt.Sprintf("rollup:%s:%s", fromTier, toTier)
	lastBucket, ok := s.getMetaInt(metaKey)
	if !ok {
		if maxTs, ok := s.getMaxTimestampForTier(toTier); ok {
			lastBucket = (maxTs / bucketSecs) * bucketSecs
			_ = s.setMetaInt(metaKey, lastBucket)
		}
	}
	if lastBucket > now.Unix() {
		// The clock was ahead when this was saved, and has been corrected.
		// Waiting for it to catch up would let retention delete every sample
		// in between before it is summarised, so go on from the newest summary
		// that lies in the past. The saved checkpoint stays until a window is
		// processed: a clock that is wrong now, and behind, is put right soon.
		maxTs, _ := s.maxTimestampBefore(toTier, cutoffBucket)
		lastBucket = (maxTs / bucketSecs) * bucketSecs
	}

	if cutoffBucket <= lastBucket {
		return true
	}

	chunkWindow := rollupChunkWindow(bucketSize)
	chunkSecs := int64(chunkWindow.Seconds())
	if chunkSecs <= 0 {
		chunkSecs = bucketSecs
	}

	windowStart := lastBucket
	processedChunks := 0
	processedAny := false

	for windowStart < cutoffBucket {
		nextBucket, hasSource := s.nextSourceRollupBucket(fromTier, windowStart, cutoffBucket, bucketSecs)
		if !hasSource {
			// No source remains at or after the checkpoint. Leave the checkpoint
			// where it is so a late backfill into the trailing gap is still rolled
			// up on a later run. Do not leap it to the cutoff.
			return true
		}

		if nextBucket > windowStart {
			if processedAny && time.Duration(nextBucket-windowStart)*time.Second > s.config.RollupInterval {
				// A gap sits between already-processed source and the next source.
				// Stop and leave the checkpoint at the gap start so the gap can
				// still be rolled up if the lower tier backfills it later. The next
				// run skips the gap once it is known to be empty.
				return true
			}
			// Skip the empty prefix before the first source in this run, and any
			// gap no longer than the time between runs. The latter is how a
			// slow poller samples: stopping at each one would advance by less
			// than a run's worth of time, so the rollup would fall behind until
			// retention deleted raw samples it had not read yet.
			windowStart = nextBucket
		}
		windowEnd := windowStart + chunkSecs
		if windowEnd > cutoffBucket {
			windowEnd = cutoffBucket
		}
		if windowEnd <= windowStart {
			return true
		}

		if !s.rollupTierWindow(fromTier, toTier, bucketSecs, windowStart, windowEnd) {
			return false
		}

		windowStart = windowEnd
		processedChunks++
		processedAny = true

		if err := s.setMetaInt(metaKey, windowStart); err != nil {
			log.Warn().Err(err).Str("tier", string(fromTier)).Msg("Failed to persist rollup checkpoint")
			return false
		}
		if processedChunks >= maxRollupChunksPerRun && windowStart < cutoffBucket {
			log.Debug().
				Str("from", string(fromTier)).
				Str("to", string(toTier)).
				Int("chunks", processedChunks).
				Msg("Metrics rollup paused after bounded chunk budget")
			return true
		}
	}
	return true
}

func rollupChunkWindow(bucketSize time.Duration) time.Duration {
	if bucketSize <= 0 {
		return maxRollupChunkWindow
	}
	if bucketSize >= maxRollupChunkWindow {
		return bucketSize
	}
	buckets := int64(maxRollupChunkWindow / bucketSize)
	if buckets < 1 {
		buckets = 1
	}
	return time.Duration(buckets) * bucketSize
}

func (s *Store) nextSourceRollupBucket(tier Tier, startBucket, cutoffBucket, bucketSecs int64) (int64, bool) {
	if s.baseMaintContext().Err() != nil {
		return 0, false
	}
	ctx, cancel := s.newMaintContext(maintenanceReadTimeout)
	defer cancel()

	var next sql.NullInt64
	query := "SELECT MIN(timestamp) FROM metrics WHERE tier = ? AND timestamp >= ? AND timestamp < ?"
	params := []any{string(tier), startBucket, cutoffBucket}
	if s.metricsLayout() == metricsByTimeBlock {
		// A partial first block can contain only points before startBucket.
		// Seek the first *eligible* block, then aggregate only that block.
		query = `SELECT MIN(timestamp) FROM metrics WHERE tier = ?1 AND timestamp >= ?2 AND timestamp < ?3
            AND time_block = (SELECT time_block FROM metrics WHERE tier = ?1 AND time_block BETWEEN ?4 AND ?5
                AND timestamp >= ?2 AND timestamp < ?3 ORDER BY time_block LIMIT 1)`
		params = append(params, metricBlock(tier, startBucket), metricBlock(tier, cutoffBucket))
	}
	if err := s.db.QueryRowContext(ctx, query, params...).Scan(&next); err != nil {
		log.Warn().Err(err).Str("tier", string(tier)).Msg("Failed to locate next rollup source window")
		return 0, false
	}
	if !next.Valid {
		return 0, false
	}
	nextBucket := (next.Int64 / bucketSecs) * bucketSecs
	if nextBucket < startBucket {
		nextBucket = startBucket
	}
	return nextBucket, true
}

func (s *Store) rollupTierWindow(fromTier, toTier Tier, bucketSecs, startTs, endTs int64) bool {
	if s.baseMaintContext().Err() != nil {
		return false
	}
	ctx, cancel := s.newMaintContext(maintenanceWriteTimeout)
	defer cancel()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		log.Error().Err(err).Str("tier", string(fromTier)).Msg("Failed to begin rollup transaction")
		return false
	}
	defer func() { _ = tx.Rollback() }()

	query := `
		INSERT OR IGNORE INTO metrics (resource_type, resource_id, metric_type, value, min_value, max_value, timestamp, tier)
		SELECT
			resource_type,
			resource_id,
			metric_type,
			AVG(value) as value,
			MIN(COALESCE(min_value, value)) as min_value,
			MAX(COALESCE(max_value, value)) as max_value,
			(timestamp / ?) * ? as bucket_ts,
			?
		FROM metrics
		WHERE tier = ? AND timestamp >= ? AND timestamp < ?
		GROUP BY resource_type, resource_id, metric_type, bucket_ts
	`
	params := []interface{}{bucketSecs, bucketSecs, string(toTier), string(fromTier), startTs, endTs}
	switch s.metricsLayout() {
	case metricsByTimeBlock:
		query = timeBlockRollupSQL
		params = append(params, metricBlockSeconds(fromTier), metricBlockSeconds(toTier))
	case metricsByResource:
		query = clusteredMetricsRollupSQL
	}
	_, err = tx.ExecContext(ctx, query, params...)
	if err != nil {
		log.Warn().Err(err).
			Str("from", string(fromTier)).
			Str("to", string(toTier)).
			Msg("Failed to batch rollup metrics")
		return false
	}

	if err := tx.Commit(); err != nil {
		log.Warn().Err(err).
			Str("from", string(fromTier)).
			Str("to", string(toTier)).
			Msg("Failed to commit rollup transaction")
		return false
	}
	return true
}

func (s *Store) getMetaInt(key string) (int64, bool) {
	if s.baseMaintContext().Err() != nil {
		return 0, false
	}
	ctx, cancel := s.newMaintContext(maintenanceReadTimeout)
	defer cancel()

	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM metrics_meta WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return 0, false
	}
	if err != nil {
		log.Warn().Err(err).Str("key", key).Msg("Failed to read metrics metadata")
		return 0, false
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		log.Warn().Err(err).Str("key", key).Msg("Invalid metrics metadata value")
		return 0, false
	}
	return parsed, true
}

func (s *Store) setMetaInt(key string, value int64) error {
	if err := s.baseMaintContext().Err(); err != nil {
		return err
	}
	ctx, cancel := s.newMaintContext(maintenanceReadTimeout)
	defer cancel()

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO metrics_meta (key, value)
		VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, key, strconv.FormatInt(value, 10))
	return err
}

func (s *Store) getMaxTimestampForTier(tier Tier) (int64, bool) {
	return s.maxTimestampBefore(tier, math.MaxInt64)
}

func (s *Store) maxTimestampBefore(tier Tier, before int64) (int64, bool) {
	if s.baseMaintContext().Err() != nil {
		return 0, false
	}
	ctx, cancel := s.newMaintContext(maintenanceReadTimeout)
	defer cancel()

	var maxTs sql.NullInt64
	query := "SELECT MAX(timestamp) FROM metrics WHERE tier = ?1 AND timestamp < ?2"
	params := []any{string(tier), before}
	if s.metricsLayout() == metricsByTimeBlock {
		query += ` AND time_block = (SELECT time_block FROM metrics WHERE tier = ?1 AND time_block <= ?3
			AND timestamp < ?2 ORDER BY time_block DESC LIMIT 1)`
		params = append(params, metricBlock(tier, before))
	}
	if err := s.db.QueryRowContext(ctx, query, params...).Scan(&maxTs); err != nil {
		log.Warn().Err(err).Str("tier", string(tier)).Msg("Failed to read metrics max timestamp")
		return 0, false
	}
	if !maxTs.Valid || maxTs.Int64 <= 0 {
		return 0, false
	}
	return maxTs.Int64, true
}

// MaxTimestampsForTier returns the newest stored timestamp for every series
// present in the given tier. Backfill seeders use it to write only the gap
// between existing coverage and now instead of re-writing whole windows.
func (s *Store) MaxTimestampsForTier(tier Tier) (map[SeriesKey]time.Time, error) {
	rows, err := s.db.Query(`
		SELECT resource_type, resource_id, metric_type, MAX(timestamp)
		FROM metrics
		WHERE tier = ?
		GROUP BY resource_type, resource_id, metric_type
	`, string(tier))
	if err != nil {
		return nil, fmt.Errorf("failed to query metrics coverage for tier %q: %w", tier, err)
	}
	defer rows.Close()

	coverage := make(map[SeriesKey]time.Time)
	for rows.Next() {
		var key SeriesKey
		var ts int64
		if err := rows.Scan(&key.ResourceType, &key.ResourceID, &key.MetricType, &ts); err != nil {
			return nil, fmt.Errorf("failed to scan metrics coverage row: %w", err)
		}
		coverage[key] = time.Unix(ts, 0).UTC()
	}
	return coverage, rows.Err()
}

// retentionClockTolerance is how far the clock may move beyond the time that
// really passed before retentionPass waits for its next turn.
const retentionClockTolerance = 6 * time.Hour

// retentionPass deletes expired data, unless the clock has just leapt forward.
// A board without a clock battery can start years ahead, and history that is
// deleted in the minute before the time is corrected is gone for good. If the
// clock still says the same an hour later, or Pulse was simply off for long,
// the next pass deletes as usual.
func (s *Store) retentionPass() {
	now := time.Now()
	leap := now.Round(0).Sub(s.retentionCheckedWall) - now.Sub(s.retentionCheckedAt)
	s.retentionCheckedAt, s.retentionCheckedWall = now, now.Round(0)
	if leap > retentionClockTolerance {
		log.Info().Dur("ahead", leap).Msg("The clock is far ahead of the last metrics; keeping old metrics until the next cleanup")
		return
	}
	s.runRetention()
	s.runAvailabilityRetention()
}

// newestSampleTime returns the time of the newest sample before now, or now if
// there is none.
func (s *Store) newestSampleTime(now time.Time) time.Time {
	newest := int64(0)
	for _, tier := range []Tier{TierRaw, TierMinute, TierHourly, TierDaily} {
		if at, ok := s.maxTimestampBefore(tier, now.Unix()); ok {
			newest = max(newest, at)
		}
	}
	if newest == 0 {
		return now.Round(0)
	}
	return time.Unix(newest, 0)
}

// runRetention deletes data older than retention period
func (s *Store) runRetention() {
	start := time.Now()
	now := time.Now()

	// Delete old data for each tier
	tiers := []struct {
		tier      Tier
		retention time.Duration
	}{
		{TierRaw, s.config.RetentionRaw},
		{TierMinute, s.config.RetentionMinute},
		{TierHourly, s.config.RetentionHourly},
		{TierDaily, s.config.RetentionDaily},
	}

	var totalDeleted int64
	pruneFailed := false
	for _, t := range tiers {
		if s.baseMaintContext().Err() != nil {
			return
		}
		cutoff := now.Add(-t.retention).Unix()
		ctx, cancel := s.newMaintContext(maintenanceWriteTimeout)
		query := "DELETE FROM metrics WHERE tier = ? AND timestamp < ?"
		params := []any{string(t.tier), cutoff}
		if s.metricsLayout() == metricsByTimeBlock {
			query += " AND time_block <= ?"
			params = append(params, metricBlock(t.tier, cutoff))
		}
		result, err := s.db.ExecContext(ctx, query, params...)
		cancel()
		if err != nil {
			pruneFailed = true
			log.Warn().Err(err).Str("tier", string(t.tier)).Msg("Failed to prune metrics")
			continue
		}
		if affected, _ := result.RowsAffected(); affected > 0 {
			totalDeleted += affected
		}
	}

	if !pruneFailed {
		s.lastRetentionNano.Store(time.Now().UnixNano())
	}

	if totalDeleted > 0 {
		log.Info().
			Int64("deleted", totalDeleted).
			Dur("duration", time.Since(start)).
			Msg("Metrics retention cleanup completed")
	}

	// Reclaim freed pages every cycle, even in an hour where nothing was
	// deleted, so a pre-existing freelist backlog still drains over time.
	s.reclaimFreePages()
}

// maxReclaimPages bounds how many freed SQLite pages reclaimFreePages returns
// to the OS per retention cycle (~50k pages * 4KiB ≈ 200MiB). A large backlog
// is drained over several hourly cycles instead of holding the write lock for
// minutes at once, while steady-state freelists (well under the cap) drain
// fully every cycle.
const maxReclaimPages = 50000

// reclaimFreePages returns freed pages to the OS. auto_vacuum is INCREMENTAL,
// so deleted-row pages sit on the freelist until reclaimed here. A previous
// fixed 5000-page batch could not keep up on busy instances: when an hourly
// retention pass frees more pages than the batch reclaims, the freelist grows
// net-positive every cycle and the database file bloats unboundedly (5GB+ of
// free pages over ~60MB of live data) even though row retention is working.
// Draining proportionally to the freelist, capped, fixes that.
func (s *Store) reclaimFreePages() {
	if s.baseMaintContext().Err() != nil {
		return
	}
	readCtx, readCancel := s.newMaintContext(maintenanceReadTimeout)
	var freelist int64
	err := s.db.QueryRowContext(readCtx, `PRAGMA freelist_count`).Scan(&freelist)
	readCancel()
	if err != nil {
		log.Debug().Err(err).Msg("Failed to read freelist_count")
		return
	}
	if freelist == 0 {
		// Nothing to reclaim: skip the checkpoint too so steady-state WAL
		// cadence is no more aggressive than before this drained every cycle.
		return
	}
	pages := freelist
	if pages > maxReclaimPages {
		pages = maxReclaimPages
	}
	vacCtx, vacCancel := s.newMaintContext(maintenanceWriteTimeout)
	if _, err := s.db.ExecContext(vacCtx, fmt.Sprintf(`PRAGMA incremental_vacuum(%d)`, pages)); err != nil {
		log.Debug().Err(err).Msg("Incremental vacuum failed")
	}
	vacCancel()
	if s.baseMaintContext().Err() != nil {
		return
	}
	chkCtx, chkCancel := s.newMaintContext(maintenanceWriteTimeout)
	if _, err := s.db.ExecContext(chkCtx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		log.Debug().Err(err).Msg("WAL checkpoint failed")
	}
	chkCancel()
}

// SetMaxOpenConns sets the maximum number of open connections to the database.
func (s *Store) SetMaxOpenConns(n int) {
	s.db.SetMaxOpenConns(n)
	s.db.SetMaxIdleConns(n)
}

// Close shuts down the store gracefully within one shared shutdown deadline.
// Maintenance operations are cancelled immediately, and any active or draining
// write transaction is cancelled before the shutdown timer expires so Close
// cannot leave a stuck writer unnoticed.
func (s *Store) Close() error {
	budget := s.shutdownTimeout()
	writeDrainBudget := shutdownWriteTxTimeout
	if budget <= writeDrainBudget {
		writeDrainBudget = (budget * 4) / 5
		if writeDrainBudget < 20*time.Millisecond {
			writeDrainBudget = budget
		}
	}

	s.stopOnce.Do(func() {
		s.stopping.Store(true)
		s.shutdownDeadlineNano.Store(time.Now().Add(writeDrainBudget).UnixNano())
		if s.maintCancel != nil {
			s.maintCancel()
		}
		close(s.stopCh)
		if s.writeCancel != nil {
			timer := time.AfterFunc(writeDrainBudget, s.writeCancel)
			s.shutdownCancelMu.Lock()
			s.shutdownCancelTimer = timer
			s.shutdownCancelMu.Unlock()
		}
	})

	defer func() {
		s.shutdownCancelMu.Lock()
		if s.shutdownCancelTimer != nil {
			s.shutdownCancelTimer.Stop()
			s.shutdownCancelTimer = nil
		}
		s.shutdownCancelMu.Unlock()
		if s.writeCancel != nil {
			s.writeCancel()
		}
		if s.maintCancel != nil {
			s.maintCancel()
		}
	}()

	// Wait for ingestion, maintenance, and stall-watcher workers within one
	// shared shutdown budget before closing the shared database pool.
	shutdownTimer := time.NewTimer(budget)
	defer shutdownTimer.Stop()

	var shutdownErr error

	select {
	case <-s.doneCh:
	case <-shutdownTimer.C:
		if s.writeCancel != nil {
			s.writeCancel()
		}
		log.Warn().Msg("Metrics store ingestion shutdown timed out")
		return errors.Join(fmt.Errorf("metrics store ingestion shutdown timed out"), s.closeDatabases())
	}

	select {
	case <-s.maintenanceDoneCh:
	case <-shutdownTimer.C:
		log.Warn().Msg("Metrics store maintenance shutdown timed out")
		shutdownErr = fmt.Errorf("metrics store maintenance shutdown timed out")
	}

	if s.stallWatcherDoneCh != nil {
		select {
		case <-s.stallWatcherDoneCh:
		case <-shutdownTimer.C:
		}
	}

	return errors.Join(shutdownErr, s.closeDatabases())
}

func (s *Store) closeDatabases() error {
	var statsErr error
	if s.statsDB != nil {
		statsErr = s.statsDB.Close()
	}
	return errors.Join(statsErr, s.db.Close())
}

func ensureOwnerOnlyDir(dir string) error {
	cleanedDir := filepath.Clean(dir)
	if filepath.IsAbs(cleanedDir) && filepath.Dir(cleanedDir) == cleanedDir {
		return fmt.Errorf("metrics database must use a dedicated subdirectory, not filesystem root %q", cleanedDir)
	}

	info, err := os.Lstat(cleanedDir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(cleanedDir, privateDirPerm); err != nil {
			return err
		}
		info, err = os.Lstat(cleanedDir)
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unsafe metrics directory %q: symlink is not allowed", cleanedDir)
	}
	if !info.IsDir() {
		return fmt.Errorf("unsafe metrics directory %q: not a directory", cleanedDir)
	}
	if info.Mode()&os.ModeSticky != 0 && info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("metrics directory %q is shared; choose a dedicated Pulse-owned subdirectory", cleanedDir)
	}
	// Do not try to harden shared parents such as /tmp or /dev/shm. Apart from
	// usually failing for the unprivileged service user, a root-run container
	// could otherwise make the shared directory inaccessible to the host. A
	// dedicated child remains safe and lets Pulse enforce owner-only access.
	if !directoryOwnedByCurrentUser(info) {
		return fmt.Errorf("metrics directory %q is not owned by the current user; choose a dedicated Pulse-owned subdirectory", cleanedDir)
	}
	if err := os.Chmod(cleanedDir, privateDirPerm); err != nil {
		return fmt.Errorf("secure metrics directory %q to %04o (ensure it is writable in the service sandbox): %w", cleanedDir, privateDirPerm, err)
	}
	return nil
}

// Clear removes all stored metrics data.
func (s *Store) Clear() error {
	s.Flush()
	if _, err := s.db.Exec("DELETE FROM metrics"); err != nil {
		return err
	}
	_, _ = s.db.Exec("DELETE FROM metrics_meta")
	return nil
}

// IngestionHealth holds the zero-SQL health snapshot for the metrics ingestion
// pipeline. Reading it never executes a SQLite query, so alerts and watchdogs
// remain responsive even when SQLite connections are slow or blocked.
type IngestionHealth struct {
	TotalWrites               int64     `json:"totalWrites"`
	BufferSize                int       `json:"bufferSize"`
	WriteQueueDepth           int       `json:"writeQueueDepth"`
	WriteQueueCapacity        int       `json:"writeQueueCapacity"`
	DroppedBatches            int64     `json:"droppedBatches"`
	WriteStalled              bool      `json:"writeStalled"`
	WriteStallDurationSeconds float64   `json:"writeStallDurationSeconds,omitempty"`
	ActiveWritePhase          string    `json:"activeWritePhase,omitempty"`
	ConsecutiveWriteErrors    int64     `json:"consecutiveWriteErrors"`
	LastWriteError            string    `json:"lastWriteError,omitempty"`
	LastFlush                 time.Time `json:"lastFlush"`
	LastRollup                time.Time `json:"lastRollup"`
	LastRetention             time.Time `json:"lastRetention"`
}

// IngestionHealth returns the current ingestion health without querying SQLite.
func (s *Store) IngestionHealth() IngestionHealth {
	if s == nil {
		return IngestionHealth{}
	}
	health := IngestionHealth{
		TotalWrites:            s.totalWrites.Load(),
		WriteQueueDepth:        len(s.writeCh),
		WriteQueueCapacity:     cap(s.writeCh),
		DroppedBatches:         s.droppedBatches.Load(),
		ActiveWritePhase:       writePhaseName(s.activeWritePhase.Load()),
		ConsecutiveWriteErrors: s.consecutiveWriteErrors.Load(),
		LastWriteError:         s.lastWriteErrorText(),
	}

	if ns := s.lastWriteSuccessNano.Load(); ns > 0 {
		health.LastFlush = time.Unix(0, ns).UTC()
	}
	if ns := s.lastRollupNano.Load(); ns > 0 {
		health.LastRollup = time.Unix(0, ns).UTC()
	}
	if ns := s.lastRetentionNano.Load(); ns > 0 {
		health.LastRetention = time.Unix(0, ns).UTC()
	}

	now := time.Now()
	if stalledAt, stalled := s.IngestionStall(now, s.IngestionStallAfter()); stalled {
		health.WriteStalled = true
		if d := now.Sub(stalledAt); d > 0 {
			health.WriteStallDurationSeconds = d.Seconds()
		}
	}

	s.bufferMu.Lock()
	health.BufferSize = len(s.buffer)
	s.bufferMu.Unlock()

	return health
}

func (s *Store) stallWatcher() {
	defer close(s.stallWatcherDoneCh)

	for {
		interval := s.stallCheckInterval()
		timer := time.NewTimer(interval)
		select {
		case <-s.stopCh:
			timer.Stop()
			return
		case <-s.stallCheckResetCh:
			timer.Stop()
		case <-timer.C:
			s.evaluateStallWatcher()
		}
	}
}

func (s *Store) evaluateStallWatcher() {
	if s == nil || s.stopping.Load() {
		return
	}
	health := s.IngestionHealth()
	if health.WriteStalled {
		if !s.stallEpisodeLogged.CompareAndSwap(false, true) {
			return
		}
		stacks, truncated := captureMetricsStallStacks(maxStallStackBytes)
		event := log.Error().
			Str("component", "metrics_store").
			Str("action", "ingestion_stalled").
			Str("active_write_phase", health.ActiveWritePhase).
			Float64("stall_duration_seconds", health.WriteStallDurationSeconds).
			Time("last_write_success", health.LastFlush).
			Int("write_queue_depth", health.WriteQueueDepth).
			Int("write_queue_capacity", health.WriteQueueCapacity).
			Int64("dropped_batches", health.DroppedBatches).
			Int64("consecutive_write_errors", health.ConsecutiveWriteErrors).
			Str("last_write_error", health.LastWriteError).
			Bool("stacks_truncated", truncated).
			Str("goroutine_stacks", stacks)
		if s.db != nil && s.db.DB != nil {
			pool := s.db.DB.Stats()
			event = event.
				Int("db_open_conns", pool.OpenConnections).
				Int("db_in_use", pool.InUse).
				Int("db_idle", pool.Idle).
				Int64("db_wait_count", pool.WaitCount).
				Dur("db_wait_duration", pool.WaitDuration)
		}
		event.Msg("Metrics store ingestion stalled")

		s.stallHookMu.Lock()
		hook := s.stallHook
		s.stallHookMu.Unlock()
		if hook != nil {
			hook(true, health, stacks, truncated)
		}
		return
	}

	if s.stallEpisodeLogged.CompareAndSwap(true, false) {
		log.Info().
			Str("component", "metrics_store").
			Str("action", "ingestion_recovered").
			Time("last_write_success", health.LastFlush).
			Int64("total_writes", health.TotalWrites).
			Int64("dropped_batches", health.DroppedBatches).
			Msg("Metrics store ingestion recovered from stall")

		s.stallHookMu.Lock()
		hook := s.stallHook
		s.stallHookMu.Unlock()
		if hook != nil {
			hook(false, health, "", false)
		}
	}
}

// captureMetricsStallStacks snapshots running goroutines and retains complete
// goroutine blocks referencing the metrics store, database/sql, or the SQLite
// driver (including their runtime, libc, and syscall frames). Both raw capture
// and filtered output are strictly bounded.
func captureMetricsStallStacks(maxBytes int) (string, bool) {
	if maxBytes <= 0 {
		maxBytes = maxStallStackBytes
	}

	rawTruncated := false
	size := 64 * 1024
	var raw []byte
	for {
		buf := make([]byte, size)
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			raw = buf[:n]
			break
		}
		if size >= maxRawGoroutineStackBytes {
			raw = buf[:n]
			rawTruncated = true
			break
		}
		size *= 2
		if size > maxRawGoroutineStackBytes {
			size = maxRawGoroutineStackBytes
		}
	}

	filtered, outputTruncated := filterMetricsStallStacks(string(raw), maxBytes)
	return filtered, rawTruncated || outputTruncated
}

func filterMetricsStallStacks(raw string, maxBytes int) (string, bool) {
	if maxBytes <= 0 {
		maxBytes = maxStallStackBytes
	}
	blocks := strings.Split(raw, "\n\n")
	var kept []string
	for _, block := range blocks {
		if strings.Contains(block, "pkg/metrics") ||
			strings.Contains(block, "database/sql") ||
			strings.Contains(block, "modernc.org/sqlite") {
			kept = append(kept, block)
		}
	}
	joined := strings.Join(kept, "\n\n")
	if len(joined) <= maxBytes {
		return joined, false
	}
	return joined[:maxBytes], true
}

// Stats holds metrics store statistics
type Stats struct {
	DBSize                    int64     `json:"dbSize"`
	CountsAvailable           bool      `json:"countsAvailable"`
	RawCount                  int64     `json:"rawCount"`
	MinuteCount               int64     `json:"minuteCount"`
	HourlyCount               int64     `json:"hourlyCount"`
	DailyCount                int64     `json:"dailyCount"`
	TotalWrites               int64     `json:"totalWrites"`
	BufferSize                int       `json:"bufferSize"`
	WriteQueueDepth           int       `json:"writeQueueDepth"`
	WriteQueueCapacity        int       `json:"writeQueueCapacity"`
	DroppedBatches            int64     `json:"droppedBatches"`
	WriteStalled              bool      `json:"writeStalled"`
	WriteStallDurationSeconds float64   `json:"writeStallDurationSeconds,omitempty"`
	ActiveWritePhase          string    `json:"activeWritePhase,omitempty"`
	ConsecutiveWriteErrors    int64     `json:"consecutiveWriteErrors"`
	LastWriteError            string    `json:"lastWriteError,omitempty"`
	LastFlush                 time.Time `json:"lastFlush"`
	LastRollup                time.Time `json:"lastRollup"`
	LastRetention             time.Time `json:"lastRetention"`
}

// GetStats returns storage statistics. Ingestion health fields come from the
// zero-SQL snapshot and tier counts are queried with a short bounded timeout so
// callers never hang on a slow statistics connection.
func (s *Store) GetStats() Stats {
	health := s.IngestionHealth()
	stats := Stats{
		TotalWrites:               health.TotalWrites,
		BufferSize:                health.BufferSize,
		WriteQueueDepth:           health.WriteQueueDepth,
		WriteQueueCapacity:        health.WriteQueueCapacity,
		DroppedBatches:            health.DroppedBatches,
		WriteStalled:              health.WriteStalled,
		WriteStallDurationSeconds: health.WriteStallDurationSeconds,
		ActiveWritePhase:          health.ActiveWritePhase,
		ConsecutiveWriteErrors:    health.ConsecutiveWriteErrors,
		LastWriteError:            health.LastWriteError,
		LastFlush:                 health.LastFlush,
		LastRollup:                health.LastRollup,
		LastRetention:             health.LastRetention,
	}

	// Count by tier with a short bounded context so GetStats never blocks
	// indefinitely on SQLite.
	if s.statsDB != nil {
		ctx, cancel := context.WithTimeout(s.baseMaintContext(), statsCountQueryTimeout)
		rows, err := s.statsDB.QueryContext(ctx, `SELECT tier, COUNT(*) FROM metrics GROUP BY tier`)
		if err == nil {
			scanFailed := false
			for rows.Next() {
				var tier string
				var count int64
				if scanErr := rows.Scan(&tier, &count); scanErr != nil {
					scanFailed = true
					break
				}
				switch tier {
				case "raw":
					stats.RawCount = count
				case "minute":
					stats.MinuteCount = count
				case "hourly":
					stats.HourlyCount = count
				case "daily":
					stats.DailyCount = count
				}
			}
			rowsErr := rows.Err()
			_ = rows.Close()
			if !scanFailed && rowsErr == nil {
				stats.CountsAvailable = true
			}
		}
		cancel()
	}

	// Get database size
	if fi, err := os.Stat(s.config.DBPath); err == nil {
		stats.DBSize = fi.Size()
	}

	return stats
}
