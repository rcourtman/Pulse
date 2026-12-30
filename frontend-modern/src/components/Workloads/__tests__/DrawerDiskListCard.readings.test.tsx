import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Disk } from '@/types/api';
import { DisksCard } from '@/components/shared/cards/DisksCard';
import { normalizeDiskArray } from '@/utils/format';
import { getMetricTextColorClass } from '@/utils/metricThresholds';
import { buildDrawerDiskListItems, DrawerDiskListCard } from '../DrawerDiskListCard';

const GB = 1024 ** 3;
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('host drawer filesystem measurement admission', () => {
  it.each([
    { total: 100 * GB, usage: -1 },
    { total: 100 * GB, used: 70 * GB, usage: -1 },
    { total: 100 * GB, used: -1 },
    { total: 100 * GB, used: NaN },
    { total: 100 * GB, used: Infinity },
    { used: 30 * GB },
    { total: 0, used: 0 },
    { total: -1, used: 0 },
    { total: Infinity, used: 0 },
    { total: NaN, used: 0 },
    { mountpoint: '/capacity-unavailable', usage: 0.5 },
  ] satisfies Disk[])('does not turn unknown/invalid bytes into healthy usage: %j', (disk) => {
    // These are the same defaulting/filtering helpers used by both callers.
    const [item] = buildDrawerDiskListItems(normalizeDiskArray([disk])!);
    expect(item.percent).toBeNull();
    expect(item.usageText).toMatch(/^Usage unavailable/);
    expect(item.usageText).not.toMatch(/%|0 B/);
    expect(item.color).toBe('');
    expect(item.textClass).toBe('text-muted');
  });

  it('retains valid capacity without using it as evidence of usage', () => {
    const [item] = buildDrawerDiskListItems([
      { total: 100 * GB, usage: -1, device: '/dev/fixture' },
    ]);
    expect(item.usageText).toBe('Usage unavailable · 100 GB total');
    expect(item.device).toBe('/dev/fixture');
  });

  it.each([{ used: 0 }, {}])(
    'preserves true empty filesystems including DiskInfo omitted zero: %j',
    (bytes) => {
      const [item] = buildDrawerDiskListItems(
        normalizeDiskArray([{ total: 100 * GB, free: 100 * GB, ...bytes }])!,
      );
      expect(item.percent).toBe(0);
      expect(item.usageText).toBe('0% · 0 B / 100 GB');
      expect(item.textClass).toBe(getMetricTextColorClass(0, 'disk'));
    },
  );

  it.each([0.5, 70, 95, 110])(
    'uses the byte ratio, not a guessed fraction, at %s percent',
    (percent) => {
      const disk = { total: 100 * GB, used: percent * GB, usage: percent };
      const [item] = buildDrawerDiskListItems([disk]);
      expect(item.percent).toBeCloseTo(percent);
      expect(item.usageText).toMatch(new RegExp(`^${Math.round(percent)}%`));
    },
  );

  it('does not draw a utilization bar for an unavailable filesystem', () => {
    const { container } = render(() => (
      <DrawerDiskListCard
        disks={buildDrawerDiskListItems([
          { mountpoint: '/unknown', total: 100 * GB, usage: -1 },
          { mountpoint: '/empty', total: 100 * GB, used: 0 },
        ])}
      />
    ));
    expect(screen.getByText('Usage unavailable · 100 GB total')).toHaveClass('text-muted');
    expect(container.querySelectorAll('[style]')).toHaveLength(1);
    expect(container.querySelector('[style]')).toHaveStyle({ width: '0%' });
  });

  it('reads a filesystem with reserved space the same in the drawer and the Disks card', () => {
    vi.stubGlobal(
      'ResizeObserver',
      class {
        observe() {}
        disconnect() {}
      },
    );
    const disk = { device: '/dev/sda1', mountpoint: '/', total: 100 * GB, used: 90 * GB };
    const disks = normalizeDiskArray([{ ...disk, free: 5 * GB, usage: (90 / 95) * 100 }])!;
    expect(buildDrawerDiskListItems(disks)[0].usageText).toMatch(/^95% /);
    render(() => <DisksCard disks={disks} />);
    expect(screen.getByTestId('disks-card-mounts')).toHaveTextContent('95%');
  });

  it('colours drawer filesystem rows against supplied disk alert thresholds', () => {
    const disks: Disk[] = [
      { device: '/dev/nvme0n1', mountpoint: '/mnt/nvme', total: 100 * GB, used: 74 * GB },
      { device: '/dev/sdb1', mountpoint: '/srv/archive', total: 100 * GB, used: 88 * GB },
    ];

    const tightened = buildDrawerDiskListItems(disks, { warning: 65, critical: 70 });
    expect(tightened[0].textClass).toContain('text-red-600');
    expect(tightened[1].textClass).toContain('text-red-600');

    const relaxed = buildDrawerDiskListItems(disks, { warning: 90, critical: 95 });
    expect(relaxed[0].textClass).toBe('text-muted');
    expect(relaxed[1].textClass).toBe('text-muted');

    // Per-disk resolver colours each filesystem independently (including disabled mounts)
    const perDisk = buildDrawerDiskListItems(
      [
        { device: '/dev/sda1', mountpoint: '/boot', total: 100 * GB, used: 74 * GB },
        { device: '/dev/nvme0n1', mountpoint: '/mnt/nvme', total: 100 * GB, used: 90 * GB },
        { device: '/dev/sdb1', mountpoint: '/srv/archive', total: 100 * GB, used: 96 * GB },
      ],
      (disk) => {
        if (disk.mountpoint === '/boot') return { warning: 65, critical: 70 };
        if (disk.mountpoint === '/mnt/nvme') return { warning: 87, critical: 92 };
        return { warning: Number.POSITIVE_INFINITY, critical: Number.POSITIVE_INFINITY };
      },
    );
    expect(perDisk[0].textClass).toContain('text-red-600');
    expect(perDisk[1].textClass).toContain('text-yellow-600');
    expect(perDisk[2].textClass).toBe('text-muted');
  });
});
