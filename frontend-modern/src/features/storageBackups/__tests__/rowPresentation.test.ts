import { describe, expect, it } from 'vitest';
import type { StorageRecord } from '@/features/storageBackups/models';
import {
  getCompactStoragePoolImpactLabel,
  getCompactStoragePoolIssueLabel,
  getCompactStoragePoolIssueSummary,
  getCompactStoragePoolProtectionLabel,
  getCompactStoragePoolProtectionTitle,
  getStoragePoolIssueTextClass,
  getStoragePoolProtectionTextClass,
  getStoragePoolStaleAge,
  getStoragePoolStaleDetail,
  getStoragePoolStateIndicator,
  getStoragePoolStateLabel,
  getStoragePoolStateTextClass,
  shouldShowStoragePoolInlineStaleCue,
} from '@/features/storageBackups/rowPresentation';

const baseRecord = (): StorageRecord =>
  ({
    id: 'storage-1',
    name: 'tank',
    source: {
      platform: 'truenas',
      type: 'storage',
      label: 'TrueNAS',
    },
    category: 'pool',
    statusLabel: 'Healthy',
    health: 'healthy',
    capacity: { totalBytes: 0, usedBytes: 0, freeBytes: 0 },
    location: { label: 'tower', scope: 'node' },
    capabilities: ['capacity'],
    observedAt: Date.now(),
    refs: {},
  }) as unknown as StorageRecord;

describe('storage row presentation', () => {
  it('returns rebuild protection tone when storage is rebuilding', () => {
    const record = { ...baseRecord(), rebuildInProgress: true };
    expect(getStoragePoolProtectionTextClass(record)).toBe('text-blue-700 dark:text-blue-300');
  });

  it('returns recoverability tone when protection is reduced', () => {
    const record = { ...baseRecord(), protectionReduced: true };
    expect(getStoragePoolProtectionTextClass(record)).toBe('text-red-700 dark:text-red-300');
  });

  it('keeps no-parity protection factual instead of rendering it as reduced-health state', () => {
    const record: StorageRecord = {
      ...baseRecord(),
      health: 'healthy',
      protectionLabel: 'No parity',
      protectionReduced: true,
      details: { arrayState: 'STARTED' },
    };
    expect(getStoragePoolProtectionTextClass(record)).toBe('text-base-content');
    expect(getStoragePoolStateLabel(record)).toBe('Started');
    expect(getStoragePoolStateTextClass(record)).toBe('text-base-content');
  });

  it('returns warning issue tone for warning storage rows', () => {
    const record = { ...baseRecord(), incidentSeverity: 'warning' };
    expect(getStoragePoolIssueTextClass(record)).toBe('text-amber-700 dark:text-amber-300');
  });

  it('suppresses healthy/default protection and impact labels', () => {
    const record = {
      ...baseRecord(),
      protectionLabel: 'Healthy',
      impactSummary: 'No dependent resources',
    };
    expect(getCompactStoragePoolProtectionLabel(record)).toBe('—');
    expect(getCompactStoragePoolImpactLabel(record)).toBe('—');
  });

  it('keeps actionable issue labels and summaries canonical', () => {
    const record = {
      ...baseRecord(),
      issueLabel: 'Protection Reduced',
      issueSummary: 'Parity lost on array',
      protectionLabel: 'No parity',
      protectionSummary: 'Parity lost on array',
      protectionReduced: true,
      incidentSeverity: 'critical',
    };
    expect(getCompactStoragePoolIssueLabel(record)).toBe('Protection Reduced');
    expect(getCompactStoragePoolIssueSummary(record)).toBe('Parity lost on array');
    expect(getCompactStoragePoolProtectionTitle(record)).toBe('Parity lost on array');
  });

  it('keeps protection title aligned with cell label and never reuses a mismatched issue summary', () => {
    const record = {
      ...baseRecord(),
      issueLabel: 'No parity protection',
      issueSummary: 'Unraid array is running without parity protection',
      protectionLabel: 'Parity check',
      protectionSummary: 'Unraid array is running check',
      protectionReduced: true,
      rebuildInProgress: true,
      incidentSeverity: 'warning',
    };
    expect(getCompactStoragePoolProtectionLabel(record)).toBe('Parity check');
    expect(getCompactStoragePoolProtectionTitle(record)).toBe('Unraid array is running check');
    expect(getCompactStoragePoolProtectionTitle(record)).not.toContain('without parity');
  });

  it('shows a zfs rebuild as its activity word and keeps the sentence as the title', () => {
    const resilvering = {
      ...baseRecord(),
      rebuildInProgress: true,
      protectionLabel: 'ZFS pool tank is resilvering',
      details: {
        zfsPool: { state: 'DEGRADED', scan: 'resilver in progress', devices: [] },
      },
    } as unknown as StorageRecord;
    expect(getCompactStoragePoolProtectionLabel(resilvering)).toBe('Resilvering');
    expect(getCompactStoragePoolProtectionTitle(resilvering)).toBe('ZFS pool tank is resilvering');

    const scrubbing = {
      ...baseRecord(),
      rebuildInProgress: true,
      protectionLabel: 'ZFS pool tank scrub is running (45.2%)',
      protectionSummary: 'ZFS pool tank scrub is running (45.2%)',
      details: {
        zfsPool: {
          state: 'ONLINE',
          scan: '',
          scanDetails: { function: 'SCRUB', state: 'SCANNING', percentage: 45.2 },
          devices: [],
        },
      },
    } as unknown as StorageRecord;
    expect(getCompactStoragePoolProtectionLabel(scrubbing)).toBe('Scrubbing 45%');
    expect(getCompactStoragePoolProtectionTitle(scrubbing)).toBe(
      'ZFS pool tank scrub is running (45.2%)',
    );

    // A rebuild without zfs scan data keeps the label its platform supplied.
    const parity = {
      ...baseRecord(),
      rebuildInProgress: true,
      protectionLabel: 'Parity sync 12%',
    } as unknown as StorageRecord;
    expect(getCompactStoragePoolProtectionLabel(parity)).toBe('Parity sync 12%');
    expect(getCompactStoragePoolProtectionTitle(parity)).toBe('Parity sync 12%');
  });

  it('derives zfs issue fallback from pool state and errors', () => {
    const record = {
      ...baseRecord(),
      details: {
        zfsPool: {
          state: 'DEGRADED',
          devices: [],
          readErrors: 2,
          checksumErrors: 1,
        },
      },
    } as unknown as StorageRecord;
    expect(getCompactStoragePoolIssueLabel(record)).toBe('DEGRADED');
    expect(getCompactStoragePoolIssueSummary(record)).toBe('2 read, 1 checksum errors');
  });
});

describe('getStoragePoolStateIndicator', () => {
  it("gives the pool drawer's dot the State cell's word and judgement", () => {
    const withState = (state: string, freshness?: StorageRecord['freshness']) =>
      ({
        ...baseRecord(),
        freshness,
        details: {
          zfsPool: {
            name: 'tank',
            state,
            readErrors: 0,
            writeErrors: 0,
            checksumErrors: 0,
            devices: [],
          },
        },
      }) as StorageRecord;
    expect(getStoragePoolStateIndicator(withState('ONLINE'))).toEqual({
      variant: 'success',
      label: 'Online',
    });
    expect(getStoragePoolStateIndicator(withState('DEGRADED'))).toEqual({
      variant: 'warning',
      label: 'Degraded',
    });
    expect(getStoragePoolStateIndicator(withState('FAULTED'))).toEqual({
      variant: 'danger',
      label: 'Faulted',
    });
    expect(getStoragePoolStateIndicator(withState('ONLINE', 'stale'))).toEqual({
      variant: 'warning',
      label: 'Stale',
    });
    expect(getStoragePoolStateIndicator(withState('FAULTED', 'stale'))).toEqual({
      variant: 'danger',
      label: 'Faulted',
    });
    expect(getStoragePoolStateIndicator(withState('DEGRADED', 'stale'))).toEqual({
      variant: 'warning',
      label: 'Degraded',
    });
    expect(shouldShowStoragePoolInlineStaleCue(withState('ONLINE', 'stale'), false)).toBe(false);
    expect(shouldShowStoragePoolInlineStaleCue(withState('ONLINE', 'stale'), true)).toBe(true);
    expect(shouldShowStoragePoolInlineStaleCue(withState('FAULTED', 'stale'), false)).toBe(true);
    expect(shouldShowStoragePoolInlineStaleCue(withState('DEGRADED', 'stale'), false)).toBe(true);
    expect(shouldShowStoragePoolInlineStaleCue(withState('ONLINE', 'fresh'), true)).toBe(false);
    // The cell colour and the dot read one judgement.
    expect(getStoragePoolStateTextClass(withState('FAULTED'))).toContain('text-red-700');
    expect(getStoragePoolStateTextClass(withState('FAULTED', 'stale'))).toContain('text-red-700');
    expect(getStoragePoolStateTextClass(withState('DEGRADED'))).toContain('text-amber-700');
  });

  it('resolves live storage pool stale ages and falls back to reportedAge when observedAt is null', () => {
    const baseNow = Date.parse('2026-12-06T12:00:00Z');
    const timedPool = {
      ...baseRecord(),
      freshness: 'stale',
      freshnessObservedAt: baseNow - 25 * 60_000,
      freshnessError: 'PVE poll stalled',
    } as StorageRecord;

    expect(getStoragePoolStaleAge(timedPool, baseNow)).toBe('25m');
    expect(getStoragePoolStaleAge(timedPool, baseNow + 60_000)).toBe('26m');
    expect(getStoragePoolStaleDetail(timedPool, baseNow)).toBe(
      'Retained last-known storage values. Last successful refresh 25 mins ago. PVE poll stalled',
    );
    expect(getStoragePoolStaleDetail(timedPool, baseNow + 60_000)).toBe(
      'Retained last-known storage values. Last successful refresh 26 mins ago. PVE poll stalled',
    );

    const reportedOnlyPool = {
      ...baseRecord(),
      freshness: 'stale',
      freshnessObservedAt: null,
      freshnessReportedAge: '18m',
    } as StorageRecord;
    expect(getStoragePoolStaleAge(reportedOnlyPool, baseNow)).toBe('18m');
    expect(getStoragePoolStaleDetail(reportedOnlyPool, baseNow)).toBe(
      'Retained last-known storage values. Last successful refresh 18m ago.',
    );

    const noTimestampPool = {
      ...baseRecord(),
      freshness: 'stale',
      freshnessObservedAt: null,
    } as StorageRecord;
    expect(getStoragePoolStaleAge(noTimestampPool, baseNow)).toBeNull();
    expect(getStoragePoolStaleDetail(noTimestampPool, baseNow)).toBe(
      'Retained last-known storage values.',
    );
  });

  // Proxmox passes the zpool health word through as it is (pve-storage,
  // PVE/API2/Disks/ZFS.pm), and zpool writes these three for a pool that
  // cannot be used.
  it.each(['UNAVAIL', 'SUSPENDED', 'REMOVED'])('does not show a %s zfs pool as fine', (state) => {
    const record = {
      ...baseRecord(),
      details: {
        status: 'offline',
        zfsPool: {
          name: 'tank',
          state,
          status: '',
          scan: '',
          readErrors: 0,
          writeErrors: 0,
          checksumErrors: 0,
          devices: [],
        },
      },
    } as unknown as StorageRecord;
    expect(getStoragePoolStateIndicator(record).variant).toBe('danger');
    expect(getStoragePoolStateTextClass(record)).toBe('text-red-700 dark:text-red-300');
  });
});
