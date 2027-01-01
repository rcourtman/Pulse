import {
  compactDetailRows,
  compactDetailSections,
  makeDetailRow,
  type DetailRow,
  type DetailSection,
  type DetailValueTone,
} from '@/components/shared/detailSectionModel';
import type {
  GuestDrawerHistoryDeferredMetric,
  GuestDrawerHistoryGroupConfig,
} from '@/components/Workloads/guestDrawerModel';
import type { StorageRecord } from '@/features/storageBackups/models';
import { PHYSICAL_DISK_POLL_FAILED } from '@/features/storageBackups/diskPresentation';
import {
  getStorageRecordContent,
  getStorageRecordHostLabel,
  getStorageRecordShared,
  getStorageRecordTopologyLabel,
  storageRecordCapacityIsLocalCache,
} from '@/features/storageBackups/recordPresentation';
import {
  getStoragePoolStaleDetail,
  getStoragePoolStateLabel,
  getStoragePoolStateTitle,
  getStoragePoolStateTone,
} from '@/features/storageBackups/rowPresentation';
import type {
  StoragePoolDetailConfigRow,
  StoragePoolDetailLinkedDisk,
  StoragePoolDetailTopologyRow,
  StoragePoolDetailZfsSummary,
} from '@/features/storageBackups/storagePoolDetailPresentation';
import { formatBytes } from '@/utils/format';
import { formatTemperature } from '@/utils/temperature';

/** A linked disk's current heat under its disk heat policy. */
type StoragePoolLinkedDiskHeat = 'critical' | 'warning' | null;

// A pool's stored history is its used capacity, the alert's own metric. The
// same catalog the resource drawer charts storage with.
export const STORAGE_POOL_DRAWER_HISTORY_GROUPS: GuestDrawerHistoryGroupConfig[] = [
  {
    id: 'capacity',
    label: 'Capacity',
    unit: '%',
    series: [{ metric: 'usage', label: 'Used', unit: '%', color: '#22c55e' }],
  },
];

export const STORAGE_POOL_DRAWER_CHARTED_METRICS = STORAGE_POOL_DRAWER_HISTORY_GROUPS.flatMap(
  (group) => group.series.map((series) => series.metric),
);

const observed = (value: number | null | undefined): number | null =>
  typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null;

const getUsagePercent = (record: StorageRecord): number | null => {
  const total = observed(record.capacity.totalBytes);
  const used = observed(record.capacity.usedBytes);
  const percent =
    observed(record.capacity.usagePercent) ??
    (total !== null && total > 0 && used !== null ? (used / total) * 100 : null);
  return percent === null ? null : Math.min(100, percent);
};

const STALE_POOL_MESSAGE = 'Retained last-known storage values, not a current reading.';
const BARE_STALE_POOL_DETAIL = 'Retained last-known storage values.';

/** The reading the capacity chart shows before any history is stored. */
export function getStoragePoolDrawerCurrentMetrics(
  record: StorageRecord,
): Record<string, number | undefined> {
  if (record.freshness === 'stale') return {};
  return { usage: getUsagePercent(record) ?? undefined };
}

/** A stale pool's retained usage is shown as last known, not as live. */
export function getStoragePoolDrawerDeferredMetrics(
  record: StorageRecord,
  nowMs?: number,
): Record<string, GuestDrawerHistoryDeferredMetric> | undefined {
  if (record.freshness !== 'stale') return undefined;
  const usage = getUsagePercent(record);
  const staleDetail = getStoragePoolStaleDetail(record, nowMs);
  const message =
    staleDetail && staleDetail !== BARE_STALE_POOL_DETAIL ? staleDetail : STALE_POOL_MESSAGE;
  return { usage: { lastKnownValue: usage ?? undefined, message } };
}

const titleize = (value: string): string =>
  value
    .split(/[\s_-]+/)
    .filter(Boolean)
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1).toLowerCase())
    .join(' ');

const getZfsStateTone = (state: string): DetailValueTone => {
  const normalized = (state || '').trim().toUpperCase();
  if (!normalized || normalized === 'ONLINE') return 'default';
  if (normalized === 'DEGRADED') return 'warning';
  return 'danger';
};

const isLiftedTone = (tone: DetailValueTone | undefined): boolean =>
  tone === 'warning' || tone === 'danger';

const plural = (count: number, singular: string, pluralLabel = `${singular}s`): string =>
  `${count.toLocaleString()} ${count === 1 ? singular : pluralLabel}`;

export const formatStorageDiskErrorCount = (count: number): string => plural(count, 'error');

/** The pool's own ZFS state, scan and error counters. */
const buildZfsPoolSection = (zfs: StoragePoolDetailZfsSummary): DetailSection => ({
  label: 'ZFS pool',
  rows: compactDetailRows([
    // The pool's State in front already judges this word; here it is a fact.
    makeDetailRow('State', zfs.state),
    makeDetailRow('Scan', zfs.scan, {
      wrap: true,
      tone: zfs.scanErrors > 0 ? 'danger' : 'default',
    }),
    makeDetailRow('Errors', zfs.errorSummary, { tone: 'danger', wrap: true }),
  ]),
});

const getZfsDeviceValue = (device: StoragePoolDetailZfsSummary['devices'][number]): string =>
  [device.type, device.state, device.errorSummary, device.message].filter(Boolean).join(' · ');

const buildZfsDevicesSection = (zfs: StoragePoolDetailZfsSummary): DetailSection => ({
  label: `ZFS devices (${zfs.devices.length})`,
  rows: compactDetailRows(
    zfs.devices.map((device) =>
      // Device names are paths and by-id names operators copy: they wrap.
      makeDetailRow(device.name, getZfsDeviceValue(device) || 'Reported', {
        layout: 'stacked',
        wrap: true,
        tone: device.errorSummary ? 'danger' : getZfsStateTone(device.state),
      }),
    ),
  ),
});

/**
 * The pool's content cards: its ZFS state and its device tree. Rows that say
 * something is wrong are lifted into Worth checking instead of repeating here;
 * the device list stays whole so a failing member is read in its place.
 */
export function buildStoragePoolDrawerZfsSections(
  zfs: StoragePoolDetailZfsSummary | null,
): DetailSection[] {
  if (!zfs) return [];
  const pool = buildZfsPoolSection(zfs);
  return compactDetailSections([
    { ...pool, rows: pool.rows.filter((row) => !isLiftedTone(row.tone)) },
    zfs.devices.length > 0 ? buildZfsDevicesSection(zfs) : null,
  ]);
}

const POLL_FAILED_DETAIL_PREFIX = `${PHYSICAL_DISK_POLL_FAILED}.`;
const GENERIC_STALE_DISK_DETAIL = 'Retained last-known disk readings.';
const GENERIC_POLL_FAILED_DISK_DETAIL = `${PHYSICAL_DISK_POLL_FAILED}. ${GENERIC_STALE_DISK_DETAIL}`;

/** A linked disk's facts in one line, for its row's value and hover text. */
export function getStoragePoolLinkedDiskSummary(disk: StoragePoolDetailLinkedDisk): string {
  return [
    disk.model,
    disk.role,
    disk.sizeLabel,
    disk.state,
    disk.ioLabel,
    disk.spunDown ? 'spun down' : '',
    disk.errorCount > 0 ? formatStorageDiskErrorCount(disk.errorCount) : '',
    disk.temperature > 0 ? formatTemperature(disk.temperature) : '',
    disk.staleDetail
      ? disk.staleDetail.startsWith(POLL_FAILED_DETAIL_PREFIX)
        ? disk.staleDetail
        : `Stale data: ${disk.staleDetail}`
      : '',
  ]
    .filter(Boolean)
    .join(' · ');
}

interface StoragePoolDrawerExceptionInput {
  record: StorageRecord;
  zfsSummary: StoragePoolDetailZfsSummary | null;
  linkedDisks: StoragePoolDetailLinkedDisk[];
  getDiskHeat: (disk: StoragePoolDetailLinkedDisk) => StoragePoolLinkedDiskHeat;
  nowMs?: number;
}

/**
 * Linked disks whose source stopped refreshing while the pool itself is still
 * current. One row names them all, so a host agent that stopped reporting for
 * a twelve-disk pool reads as one fact rather than twelve.
 */
const buildStaleLinkedDiskRow = (
  record: StorageRecord,
  linkedDisks: StoragePoolDetailLinkedDisk[],
): DetailRow | null => {
  // A stale pool already says so in its State row; every disk under it is too.
  if (record.freshness === 'stale') return null;
  const stale = linkedDisks.filter((disk) => Boolean(disk.staleDetail));
  if (stale.length === 0) return null;
  const details = new Set(stale.map((disk) => disk.staleDetail?.trim() || ''));
  const allPollFailed = stale.every((disk) =>
    (disk.staleDetail?.trim() || '').startsWith(POLL_FAILED_DETAIL_PREFIX),
  );
  const fallbackDetail = allPollFailed
    ? GENERIC_POLL_FAILED_DISK_DETAIL
    : GENERIC_STALE_DISK_DETAIL;
  const detail = details.size === 1 ? [...details][0] || fallbackDetail : fallbackDetail;
  const who =
    stale.length === 1
      ? stale[0].devPath
      : `${stale.length} of ${plural(linkedDisks.length, 'disk')} (${stale
          .map((disk) => disk.devPath)
          .join(', ')})`;
  return makeDetailRow('Disk data', `${who}: ${detail}`, { tone: 'warning', wrap: true });
};

/**
 * "Worth checking" for a pool: a state that is not healthy, reduced
 * protection, ZFS pool and scrub errors, devices that are not online, linked
 * disks with errors or running hot under the disk heat policy, and linked
 * disks whose readings are no longer current while the pool's are.
 */
export function buildStoragePoolDrawerExceptionRows(
  input: StoragePoolDrawerExceptionInput,
): DetailRow[] {
  const { record, zfsSummary } = input;
  const rows: Array<DetailRow | null> = [];

  const stateTone = getStoragePoolStateTone(record);
  if (stateTone === 'danger' || stateTone === 'warning') {
    // The State cell's word, then the reason its hover title gives.
    const label = getStoragePoolStateLabel(record);
    const reason = getStoragePoolStateTitle(record, input.nowMs);
    // For a failed poll without a separate health verdict, the reason already
    // starts with the failure label the operator sees in the drawer heading.
    const value =
      label === 'Stale' && record.freshnessWarning === 'collection'
        ? reason
        : reason && reason !== label
          ? `${label}: ${reason}`
          : label;
    rows.push(
      makeDetailRow('State', value, {
        tone: stateTone,
        wrap: true,
      }),
    );
  }

  if (record.protectionReduced) {
    rows.push(
      makeDetailRow(
        'Protection',
        record.protectionSummary?.trim() || record.protectionLabel?.trim() || 'Reduced',
        { tone: 'danger', wrap: true },
      ),
    );
  }

  if (zfsSummary) {
    rows.push(...buildZfsPoolSection(zfsSummary).rows.filter((row) => isLiftedTone(row.tone)));
    for (const device of zfsSummary.devices) {
      const tone = device.errorSummary ? 'danger' : getZfsStateTone(device.state);
      if (tone === 'default') continue;
      const problem = [
        device.state ? titleize(device.state) : '',
        device.errorSummary,
        device.message,
      ]
        .filter(Boolean)
        .join(', ');
      rows.push(makeDetailRow('Device', `${device.name}: ${problem}`, { tone, wrap: true }));
    }
  }

  for (const disk of input.linkedDisks) {
    if (disk.smartFailed) {
      rows.push(
        makeDetailRow('Disk', `${disk.devPath}: failed its SMART health check`, {
          tone: 'danger',
          wrap: true,
        }),
      );
    }
    if (disk.errorCount > 0) {
      rows.push(
        makeDetailRow('Disk', `${disk.devPath}: ${plural(disk.errorCount, 'error')}`, {
          tone: 'warning',
          wrap: true,
        }),
      );
    } else if (disk.hasIssue && !disk.smartFailed) {
      rows.push(
        makeDetailRow('Disk', `${disk.devPath}: reallocated sectors`, {
          tone: 'warning',
          wrap: true,
        }),
      );
    }
    // A disk runs hot from its alert trigger (the disk heat policy); the
    // band below it is a colour, not heat. A retained reading is not hot now.
    if (
      disk.temperature > 0 &&
      !disk.temperatureLastKnownTitle &&
      input.getDiskHeat(disk) === 'critical'
    ) {
      rows.push(
        makeDetailRow(
          'Disk temperature',
          `${disk.devPath}: ${formatTemperature(disk.temperature)}`,
          {
            tone: 'danger',
            wrap: true,
          },
        ),
      );
    }
  }

  rows.push(buildStaleLinkedDiskRow(record, input.linkedDisks));

  return compactDetailRows(rows);
}

interface StoragePoolDrawerDetailInput {
  configRows: StoragePoolDetailConfigRow[];
  topologyRows: StoragePoolDetailTopologyRow[];
  zfsSummary: StoragePoolDetailZfsSummary | null;
}

const getDatasetValue = (dataset: StoragePoolDetailZfsSummary['datasets'][number]): string =>
  [
    `Used ${dataset.usedLabel}`,
    `Available ${dataset.availableLabel}`,
    `Referenced ${dataset.referencedLabel}`,
    dataset.mountpoint || (dataset.type === 'volume' ? 'zvol' : ''),
  ]
    .filter(Boolean)
    .join(' · ');

/** The long tail kept in the closed Details disclosure. */
export function buildStoragePoolDrawerDetailSections(
  input: StoragePoolDrawerDetailInput,
): DetailSection[] {
  const datasets = input.zfsSummary?.datasets ?? [];
  return compactDetailSections([
    {
      label: 'Configuration',
      rows: compactDetailRows(
        input.configRows.map((row) => makeDetailRow(row.label, row.value, { wrap: true })),
      ),
    },
    {
      label: 'Topology',
      rows: compactDetailRows(
        input.topologyRows.map((row) => makeDetailRow(row.label, row.value, { wrap: true })),
      ),
    },
    {
      label: `Datasets (${datasets.length})`,
      testId: 'storage-pool-datasets',
      rows: compactDetailRows(
        datasets.map((dataset) =>
          // Dataset names and mountpoints are copied, so they wrap.
          makeDetailRow(dataset.name, getDatasetValue(dataset), {
            layout: 'stacked',
            wrap: true,
          }),
        ),
      ),
    },
  ]);
}

const isPlaceholder = (value: string): boolean => {
  const trimmed = value.trim();
  return !trimmed || trimmed === '—' || trimmed === '-' || trimmed === 'unassigned';
};

/** The short facts strip under the charts. */
export function getStoragePoolDrawerFacts(record: StorageRecord): string[] {
  const total = observed(record.capacity.totalBytes);
  const used = observed(record.capacity.usedBytes);
  // A stale pool states its size only, not a used amount that reads as live.
  const cache = storageRecordCapacityIsLocalCache(record) ? ' local cache' : '';
  const capacity =
    total !== null && total > 0
      ? used !== null && record.freshness !== 'stale'
        ? `${formatBytes(used)} of ${formatBytes(total)}${cache} used`
        : `${formatBytes(total)}${cache} total`
      : '';
  const host = getStorageRecordHostLabel(record);
  const content = getStorageRecordContent(record);
  return [
    getStorageRecordTopologyLabel(record),
    capacity,
    isPlaceholder(host) ? '' : `On ${host}`,
    content
      ? `Holds ${content
          .split(',')
          .map((part) => part.trim())
          .join(', ')}`
      : '',
    getStorageRecordShared(record) === true ? 'Shared' : '',
  ].filter((fact) => !isPlaceholder(fact));
}
