#!/usr/bin/env python3
"""Keep storage help from turning write-pressure diagnosis into history loss.

These are documentation safety checks, not a database migration or proof of
installed persistence. The normal documentation/smoke harness discovers them.
"""

from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[2]
GUIDES = ("DOCKER.md", "CONFIGURATION.md", "METRICS_HISTORY.md")


def volatile_metrics_recipes(source):
    blocks = re.findall(r"```[^\n]*\n(.*?)```", source, re.S)
    return [block for block in blocks if re.search(
        r"PULSE_METRICS_DB_PATH\s*[:=]\s*[\"']?/(?:dev/shm|mnt/ramdisk|metrics-tmpfs)/",
        block,
    )]


class MetricsStorageDocsTest(unittest.TestCase):
    def test_all_three_shipped_guides_match_the_canonical_documents(self):
        for name in GUIDES:
            with self.subTest(guide=name):
                self.assertEqual((ROOT / "docs" / name).read_bytes(),
                                 (ROOT / "frontend-modern/public/docs" / name).read_bytes())

    def test_copyable_examples_do_not_move_history_to_volatile_storage(self):
        for name in GUIDES:
            with self.subTest(guide=name):
                self.assertEqual(volatile_metrics_recipes((ROOT / "docs" / name).read_text()), [])
        # Cover the shell assignment and Compose forms that previously shipped.
        for example in (
            "```bash\nPULSE_METRICS_DB_PATH=/dev/shm/pulse/metrics.db\n```",
            "```bash\nPULSE_METRICS_DB_PATH=/mnt/ramdisk/pulse/metrics.db\n```",
            "```yaml\nenvironment:\n  PULSE_METRICS_DB_PATH: /metrics-tmpfs/metrics.db\n```",
        ):
            with self.subTest(example=example):
                self.assertEqual(len(volatile_metrics_recipes(example)), 1)

    def test_storage_explanation_distinguishes_the_three_lifetimes(self):
        text = (ROOT / "docs/METRICS_HISTORY.md").read_text().split(
            "## Advanced: Disk Write Tuning\n", 1)[1].split("\n## ", 1)[0]
        rows = re.findall(r"^\| (.+?) \| (.+?) \|$", text, re.M)
        self.assertEqual(len(rows), 4)  # Header and the three storage types.
        persistent, writable, ram = [description for _, description in rows[1:]]
        self.assertIn("same storage remains attached", persistent)
        self.assertIn("persistence is not a backup", persistent)
        self.assertIn("process restart can retain it", writable)
        self.assertIn("container recreation discards it", writable)
        self.assertIn("when that mount is discarded", ram)
        self.assertIn("service restart alone is not guaranteed", ram)
        normal = " ".join(text.split())
        for boundary in ("supported storage-location override", "default organization",
                         "does not migrate the existing history or merge stores", "Keep the original store intact",
                         "Do not restart, recreate a container, switch paths again",
                         "copy an open database", "Do not post configuration",
                         "cannot recover observations lost"):
            with self.subTest(boundary=boundary):
                self.assertIn(boundary, normal)

    def test_entry_points_preserve_the_override_and_link_to_storage_checks(self):
        for name in ("DOCKER.md", "CONFIGURATION.md"):
            text = (ROOT / "docs" / name).read_text()
            with self.subTest(guide=name):
                self.assertIn("PULSE_METRICS_DB_PATH", text)
                self.assertIn("METRICS_HISTORY.md#advanced-disk-write-tuning", text)
                self.assertIn("persistent volume", text)
        history = (ROOT / "docs/METRICS_HISTORY.md").read_text()
        self.assertIn("## Advanced: Disk Write Tuning", history)
        self.assertIn("TROUBLESHOOTING.md#excessive-cpu-writes-or-database-growth", history)
        self.assertIn("TROUBLESHOOTING.md#-getting-help", history)

    def test_stale_reading_and_first_report_deferral_matches_drawer_model(self):
        history = (ROOT / "docs/METRICS_HISTORY.md").read_text(encoding="utf-8")
        section = " ".join(
            history.split("### Stale readings and first-report deferral\n", 1)[1]
            .split("\n### ", 1)[0]
            .split()
        )
        for phrase in (
            "**vCenter hosts and datastores**",
            "host CPU, memory, network I/O and disk I/O (or datastore capacity usage)",
            "**TrueNAS systems, pools, datasets and physical disks**",
            "live connected Pulse Agent and is not itself marked stale",
            "**Standalone machines and standalone agent VMs**",
            "plus temperature and GPU metrics on standalone machines",
            "Clock-only staleness alone does not withhold standalone machine metrics",
            "**Non-current physical-disk SMART temperatures**",
            "**Agents awaiting their first report**",
            "**Server-anchored staleness clocks**",
            "live Pulse server wall time",
            "same-origin non-cached HTTP `Date` headers and WebSocket `pong` timestamps",
            "2.5 s engage / 1.5 s release deadband",
            "Published releases through v6.10.0 do not yet include this server-clock anchoring",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        clock_ts = (
            ROOT / "frontend-modern/src/utils/relativeTimeClock.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "export const SERVER_CLOCK_OFFSET_ENGAGE_MS = 2_500;",
            "export const SERVER_CLOCK_OFFSET_RELEASE_MS = 1_500;",
            "export function getServerNow(): number {",
        ):
            with self.subTest(clock_marker=marker):
                self.assertIn(marker, clock_ts)

        for rel_path in (
            "frontend-modern/src/features/platformPage/resourceStaleness.ts",
            "frontend-modern/src/features/standalone/standaloneStaleness.ts",
            "frontend-modern/src/utils/truenasDatasetState.ts",
            "frontend-modern/src/utils/vmwareDisplay.ts",
        ):
            with self.subTest(staleness_helper=rel_path):
                self.assertIn("nowMs = getServerNow()", (ROOT / rel_path).read_text(encoding="utf-8"))

        model = (
            ROOT
            / "frontend-modern/src/components/Infrastructure/resourceDetailDrawerMetricsHistoryModel.ts"
        ).read_text(encoding="utf-8")
        for marker in (
            "getRetainedVcenterReading",
            "getRetainedTrueNASReading",
            "getResourceSourceHealth(resource, 'agent') === 'connected'",
            "!getResourceStaleness(resource)",
            "getRetainedStandaloneAgentReading",
            "includeClockStale: false",
            "!isResourceTemperatureCurrent(resource)",
            "if (getAgentFirstReportStatusIndicator(resource)) return {};",
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, model)

    def test_persistence_health_stall_detection_and_sqlite_fail_fast_match_source(self):
        history = " ".join(
            (ROOT / "docs/METRICS_HISTORY.md")
            .read_text(encoding="utf-8")
            .replace("**", "")
            .replace("`", "")
            .split()
        )
        router_go = (ROOT / "internal/api/router_metrics_history.go").read_text(encoding="utf-8")
        diagnostics_go = (ROOT / "internal/api/diagnostics.go").read_text(encoding="utf-8")
        store_go = (ROOT / "pkg/metrics/store.go").read_text(encoding="utf-8")
        system_alerts_go = (ROOT / "internal/monitoring/system_alerts.go").read_text(encoding="utf-8")
        alert_types_go = (ROOT / "internal/alerts/system_alert.go").read_text(encoding="utf-8")
        monitor_alerts_go = (ROOT / "internal/monitoring/monitor_alerts.go").read_text(encoding="utf-8")
        sqlite_fatal_go = (ROOT / "pkg/db/sqlite_fatal.go").read_text(encoding="utf-8")

        for field in (
            '"countsAvailable":',
            '"writeQueueDepth":',
            '"writeQueueCapacity":',
            '"droppedBatches":',
            '"writeStalled":',
            '"writeStallDurationSeconds":',
            '"activeWritePhase":',
            '"consecutiveWriteErrors":',
            '"lastWriteError":',
        ):
            with self.subTest(router_field=field):
                self.assertIn(field, router_go)

        for marker in (
            'status = "stalled"',
            'status = "degraded"',
            'status = "buffering"',
            'status = "empty"',
            "Metrics store is healthy now, with %d write batches dropped earlier since startup",
        ):
            with self.subTest(diagnostics_marker=marker):
                self.assertIn(marker, diagnostics_go)

        for marker in (
            "defaultWriteTxTimeout  = 45 * time.Second",
            "shutdownWriteTxTimeout = 4 * time.Second",
            "defaultShutdownTimeout = 5 * time.Second",
            "startupMaintenanceMaxSuppression = 35 * time.Minute",
            "statsCountQueryTimeout = 5 * time.Second",
            "defaultStallCheckInterval = 30 * time.Second",
            "maxStallStackBytes        = 32 * 1024",
            "DefaultIngestionStallAfter = 3 * time.Minute",
            'return "metrics_batch"',
            'return "availability_batch"',
            'return "availability_delete"',
            "func initializeNewMetricsDB(dbPath, busyTimeoutPragma string) error",
            '"auto_vacuum(INCREMENTAL)"',
            '"journal_mode(WAL)"',
            "const maxReclaimPages = 50000",
            "PRAGMA incremental_vacuum(%d)",
            "PRAGMA wal_checkpoint(TRUNCATE)",
            "PRAGMA freelist_count",
            "sortMetricBatchByKey(metrics, s.metricsLayout())",
            "func sortMetricBatchByKey(metrics []bufferedMetric, layout metricsLayout)",
        ):
            with self.subTest(store_marker=marker):
                self.assertIn(marker, store_go)

        self.assertIn('MetricsPersistenceAlertType = "metrics-persistence"', alert_types_go)
        for marker in (
            "const metricsPersistenceCheckInterval = 30 * time.Second",
            "alertManager.ClearSystemAlert(alerts.MetricsPersistenceAlertType)",
            "Metrics history is not being saved. Historical charts may have gaps until writes recover. Check server storage and the Pulse logs.",
        ):
            with self.subTest(system_alert_marker=marker):
                self.assertIn(marker, system_alerts_go)

        self.assertIn(
            "m.metricsStore.IngestionStall(now, m.metricsStore.IngestionStallAfter())",
            monitor_alerts_go,
        )
        self.assertIn("func OpenSQLite(dsn string) (*sql.DB, error)", sqlite_fatal_go)
        self.assertIn("fatalStoragePanicExitTimeout           = 2 * time.Second", sqlite_fatal_go)

        for phrase in (
            "countsAvailable",
            "5-second timeout",
            "writeQueueDepth",
            "writeQueueCapacity",
            "droppedBatches",
            "writeStalled",
            "writeStallDurationSeconds",
            "activeWritePhase",
            "metrics_batch",
            "availability_batch",
            "availability_delete",
            "consecutiveWriteErrors",
            "lastWriteError",
            "healthy, stalled, degraded, buffering, empty, or unavailable",
            "batches were dropped earlier since startup",
            "45-second per-transaction context deadline",
            "5-second shutdown timeout",
            "Primary-key ordered flush batches",
            "tier, time_block, resource_type, resource_id, timestamp, metric_type",
            "One-time reordering after an upgrade",
            "about three times the database's used size",
            "2000 KiB page cache",
            "auto_vacuum=INCREMENTAL",
            "journal_mode=WAL",
            "avoiding a full startup VACUUM on first boot",
            "bounded to 30 minutes",
            "50,000 freelist pages",
            "PRAGMA incremental_vacuum",
            "PRAGMA wal_checkpoint(TRUNCATE)",
            "freelist_count is 0",
            "3 minutes (DefaultIngestionStallAfter)",
            "at most 35 minutes",
            "metrics-persistence",
            "every 30 seconds",
            "Metrics history is not being saved. Historical charts may have gaps until writes recover. Check server storage and the Pulse logs.",
            "clears automatically once writeStalled is false and consecutiveWriteErrors returns to 0",
            "up to 32 KiB",
            "pkg/db.OpenSQLite",
            "2-second safety guard",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, history)

    def test_alert_checkpoint_and_fsync_skipping_matches_source(self):
        history = " ".join(
            (ROOT / "docs/METRICS_HISTORY.md")
            .read_text(encoding="utf-8")
            .replace("**", "")
            .replace("`", "")
            .split()
        )
        active_persistence_go = (
            ROOT / "internal/alerts/active_persistence.go"
        ).read_text(encoding="utf-8")
        active_state_go = (
            ROOT / "internal/alerts/eventlog/active_state.go"
        ).read_text(encoding="utf-8")
        history_go = (ROOT / "internal/alerts/history.go").read_text(encoding="utf-8")

        for marker in (
            "ticker := time.NewTicker(1 * time.Minute)",
            "m.syncActiveRecoveryDir(alertsDir, false)",
            "func (m *Manager) syncActiveRecoveryDir(alertsDir string, force bool) error",
        ):
            with self.subTest(active_persistence_marker=marker):
                self.assertIn(marker, active_persistence_go)

        for marker in (
            "func (s *Store) replaceActiveStateChecked(snapshots []ActiveStateSnapshot, checkRevision bool, expectedRevision int64) (bool, error)",
            "return s.replaceActiveStateChecked(snapshots, true, expectedRevision)",
        ):
            with self.subTest(active_state_marker=marker):
                self.assertIn(marker, active_state_go)

        for marker in (
            "saveInterval: 5 * time.Minute",
            "info.Mode().Perm() == alertsFilePerm",
            "os.IsNotExist(backupErr)",
            "bytes.Equal(existing, data)",
        ):
            with self.subTest(history_marker=marker):
                self.assertIn(marker, history_go)

        for phrase in (
            "No-op alert checkpoint and fsync skipping",
            "periodic 1-minute active-alert checkpoints roll back read-only with zero SQLite WAL writes or revision churn when active alerts have not changed",
            "skip repeated alerts-directory fsync calls on unchanged recovery-mirror checkpoints while still retrying any failed post-rename sync",
            "periodic 5-minute alert-history.json saves also skip full-file rewrites when the existing 0600 regular file already matches and no backup file remains",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, history)

    def test_troubleshooting_write_growth_section_routes_to_metrics_history_controls(self):
        canonical = (ROOT / "docs/TROUBLESHOOTING.md").read_text(encoding="utf-8")
        mirror = (ROOT / "frontend-modern/public/docs/TROUBLESHOOTING.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(canonical, mirror)
        section = " ".join(
            canonical.split("#### Excessive CPU, writes or database growth\n", 1)[1]
            .split("\n### ", 1)[0]
            .split()
        )
        for phrase in (
            "METRICS_HISTORY.md#advanced-disk-write-tuning",
            "PULSE_METRICS_ROLLUP_INTERVAL",
            "PULSE_METRICS_DB_PATH",
            "METRICS_HISTORY.md#persistence-health-and-stall-detection",
            "METRICS_HISTORY.md#store-health-stats-apimetrics-storestats",
            "GET /api/metrics-store/stats",
            "metrics-persistence",
            "primary-key ordered `metrics.db` flush batches",
            "Starting in `v6.12.0` builds (not in `v6.10.0` or `v6.11.0`)",
            "unchanged 1-minute SQLite active-alert checkpoints",
            "idle alerts-directory `fsync` calls",
            "unchanged 5-minute JSON-fallback `alert-history.json` rewrites",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)


if __name__ == "__main__":
    unittest.main()
