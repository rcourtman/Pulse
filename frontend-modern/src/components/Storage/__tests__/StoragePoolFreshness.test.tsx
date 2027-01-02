import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { EnhancedStorageBar } from '@/components/Storage/EnhancedStorageBar';
import { StoragePoolRow } from '@/components/Storage/StoragePoolRow';
import type { StorageRecord } from '@/features/storageBackups/models';
import type { ZFSPool } from '@/types/api';

const makeRecord = (overrides: Partial<StorageRecord> = {}): StorageRecord => ({
  id: 'pve:pve-lab:storage:pve1:local-zfs',
  name: 'local-zfs',
  category: 'pool',
  health: 'healthy',
  statusLabel: 'Online',
  location: { label: 'pve1', scope: 'host' },
  capacity: {
    totalBytes: 4 * 1024 ** 4,
    usedBytes: Math.round(1.84 * 1024 ** 4),
    freeBytes: Math.round(2.16 * 1024 ** 4),
    usagePercent: 46,
  },
  capabilities: ['capacity', 'health'],
  source: {
    platform: 'proxmox-pve',
    family: 'onprem',
    origin: 'resource',
    adapterId: 'resource-storage',
  },
  observedAt: Date.now(),
  ...overrides,
});

const baseAlertAttrs = {
  'data-row-id': 'storage-1',
  'data-alert-state': 'none',
  'data-alert-severity': 'none',
  'data-resource-highlighted': 'false',
};

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('Storage pool usage', () => {
  // PBS counts root-reserved space in the total, so used/total reads low.
  it('shows the percentage the platform reports', () => {
    render(() => (
      <table>
        <tbody>
          <StoragePoolRow
            record={makeRecord({
              capacity: { totalBytes: 1000, usedBytes: 900, freeBytes: 50, usagePercent: 94.7 },
            })}
            layoutMode="full"
            growthDelta={null}
            summarySeriesId="pool"
            expanded={false}
            onToggleExpand={() => {}}
            rowClass=""
            physicalDisks={[]}
            alertDataAttrs={baseAlertAttrs}
          />
        </tbody>
      </table>
    ));
    expect(screen.getByText('95% (900 B/1000 B)')).toBeInTheDocument();
  });
});

describe('Storage pool freshness dimming and last-known presentation', () => {
  it('dims stale EnhancedStorageBar, suppresses live scrub pulse, and shows stale detail on hover', () => {
    const scrubbingPool: ZFSPool = {
      name: 'tank-archive',
      state: 'ONLINE',
      status: 'Healthy',
      scan: 'scrub in progress (42%)',
      readErrors: 0,
      writeErrors: 0,
      checksumErrors: 0,
      devices: [],
      datasets: [],
    };

    const { container: freshContainer } = render(() => (
      <EnhancedStorageBar used={400} total={1000} free={600} zfsPool={scrubbingPool} />
    ));
    const freshBar = freshContainer.querySelector('[data-usage-reading="current"]');
    expect(freshBar).not.toBeNull();
    expect(freshBar).not.toHaveClass('opacity-50');
    expect(freshContainer.querySelector('.animate-pulse')).not.toBeNull();
    cleanup();

    const detail =
      'Poll failed. Retained last-known storage values. Last successful refresh 15 mins ago. PVE API timeout';
    const { container: staleContainer } = render(() => (
      <EnhancedStorageBar
        used={840}
        total={1000}
        free={160}
        zfsPool={scrubbingPool}
        reading="last-known"
        staleDetail={detail}
      />
    ));
    const staleBar = staleContainer.querySelector('[data-usage-reading="last-known"]');
    expect(staleBar).not.toBeNull();
    expect(staleBar).toHaveClass('opacity-50');
    expect(staleContainer.querySelector('.animate-pulse')).toBeNull();
    expect(staleBar).toHaveTextContent(', last known');

    const progressEl = staleBar?.firstElementChild as HTMLElement;
    fireEvent.mouseEnter(progressEl, { clientX: 120, clientY: 80 });
    expect(screen.getByTestId('storage-bar-stale-note')).toHaveTextContent(detail);
  });

  it('dims Usage and Growth on stale and poll-failed StoragePoolRow while keeping State cues crisp', () => {
    const now = new Date('2026-12-22T20:00:00Z');
    vi.useFakeTimers();
    vi.setSystemTime(now);

    const growth = {
      deltaBytes: 30 * 1024 ** 3,
      label: '+30.0 GB',
      title: 'Used capacity grew by 30.0 GB over 24h.',
      toneClass: 'text-amber-700 dark:text-amber-300',
    };

    const { container } = render(() => (
      <table>
        <tbody>
          <StoragePoolRow
            layoutMode="full"
            record={makeRecord({ id: 'fresh-1', name: 'local-zfs', freshness: 'fresh' })}
            growthDelta={growth}
            summarySeriesId="fresh-1"
            expanded={false}
            onToggleExpand={() => {}}
            rowClass=""
            physicalDisks={[]}
            alertDataAttrs={baseAlertAttrs}
          />
          <StoragePoolRow
            layoutMode="full"
            record={makeRecord({
              id: 'stale-1',
              name: 'nvme-vmdata',
              statusLabel: 'Degraded',
              health: 'warning',
              freshness: 'stale',
              freshnessWarning: 'collection',
              observedAt: now.getTime() - 15 * 60_000,
              freshnessError: 'PVE API timeout',
            })}
            growthDelta={growth}
            summarySeriesId="stale-1"
            expanded={false}
            onToggleExpand={() => {}}
            rowClass=""
            physicalDisks={[]}
            alertDataAttrs={{ ...baseAlertAttrs, 'data-row-id': 'stale-1' }}
          />
        </tbody>
      </table>
    ));

    const rows = container.querySelectorAll('tbody tr');
    const freshRow = rows[0];
    const staleRow = rows[1];

    const freshUsage = freshRow.querySelector('[data-usage-reading="current"]');
    expect(freshUsage).not.toBeNull();
    expect(freshUsage).not.toHaveClass('opacity-50');
    const freshGrowth = freshRow.querySelector('[data-growth-reading="current"]');
    expect(freshGrowth).not.toBeNull();
    expect(freshGrowth).not.toHaveClass('opacity-50');

    const staleUsage = staleRow.querySelector('[data-usage-reading="last-known"]');
    expect(staleUsage).not.toBeNull();
    expect(staleUsage).toHaveClass('opacity-50');
    const staleGrowth = staleRow.querySelector('[data-growth-reading="last-known"]');
    expect(staleGrowth).not.toBeNull();
    expect(staleGrowth).toHaveClass('opacity-50');
    expect(staleGrowth).toHaveAttribute(
      'title',
      expect.stringContaining('Poll failed. Retained last-known storage values.'),
    );
    expect(staleGrowth).toHaveTextContent(', last known');

    const staleCue = staleRow.querySelector('[data-storage-pool-stale="true"]');
    expect(staleCue).not.toBeNull();
    expect(staleCue?.closest('.opacity-50')).toBeNull();
    const stateCell = staleRow.querySelector('[data-storage-column="state"]');
    expect(stateCell?.closest('.opacity-50')).toBeNull();
  });

  it('keeps a long state to two lines in the phone layout', () => {
    const { container } = render(() => (
      <table>
        <tbody>
          <StoragePoolRow
            layoutMode="narrow"
            record={makeRecord({ statusLabel: 'Degraded', health: 'warning' })}
            growthDelta={null}
            summarySeriesId="pool"
            expanded={false}
            onToggleExpand={() => {}}
            rowClass=""
            physicalDisks={[]}
            alertDataAttrs={baseAlertAttrs}
          />
        </tbody>
      </table>
    ));
    const state = container.querySelector('[data-storage-column="state"]');
    expect(state?.querySelector('.line-clamp-2')).toHaveTextContent('Degraded');
  });
});
