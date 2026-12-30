import { describe, it, expect } from 'vitest';
import { buildWorkloadsDiskPresentation, getWorkloadsDiskUsagePercent } from '../diskListModel';
import type { Disk } from '@/types/api';
import { DISABLED_METRIC_THRESHOLDS } from '@/utils/metricThresholds';
import { getWorkloadGuestDiskStatusMessage } from '@/utils/workloadGuestPresentation';
import { guestDiskDeferrals } from '../__fixtures__/guestDiskDeferrals';

function makeDisk(overrides: Partial<Disk> = {}): Disk {
  const disk = {
    total: 107374182400, // 100 GB
    used: 53687091200, // 50 GB
    free: 53687091200,
    mountpoint: '/',
    type: 'ext4',
    device: '/dev/sda1',
    ...overrides,
  };
  return { usage: (disk.used / disk.total) * 100, ...disk };
}

describe('filesystem presentation read admission', () => {
  it.each(['last-known', 'unavailable'] as const)(
    'keeps %s readings out of threshold-coloured utilization',
    (state) => {
      const disk = makeDisk();
      const reading = buildWorkloadsDiskPresentation(disk, 0, undefined, state);
      expect(reading.progressValue).toBeNull();
      expect(reading.progressWidth).toBe('0%');
      expect(reading.progressClass).toBe('bg-surface-hover');
      expect(reading.label).toBe('/');
      expect(reading.typeLabel).toBe('EXT4');
      expect(reading.usagePercentLabel).toBe(
        state === 'last-known' ? 'Last known 50%' : 'Usage unavailable',
      );
      expect(reading.usageText).toBe(state === 'last-known' ? '50.0 GB/100 GB' : '?/100 GB');
      expect(disk.used).toBe(53687091200);
    },
  );

  it('does not infer a retained value from capacity or free bytes', () => {
    const reading = buildWorkloadsDiskPresentation(
      makeDisk({ used: undefined }),
      0,
      undefined,
      'last-known',
    );
    expect(reading.usagePercentLabel).toBe('Usage unavailable');
    expect(reading.usageText).toBe('?/100 GB');
    expect(reading.progressValue).toBeNull();
  });
});

describe('diskListModel', () => {
  describe('guest disk status messages', () => {
    it.each(guestDiskDeferrals)('explains %s deferral reason', (reason, message) => {
      expect(getWorkloadGuestDiskStatusMessage(reason)).toBe(message);
      expect(getWorkloadGuestDiskStatusMessage(`prev-${reason}`)).toBe(
        `Using last known disk stats. ${message}`,
      );
    });

    it('falls back to default unavailable guidance for unknown or empty reason', () => {
      const expected =
        'Guest filesystem usage is unavailable. The cause is unknown. Use guest-local filesystem tools. Defer setup and live probes during backups or a guest incident.';
      expect(getWorkloadGuestDiskStatusMessage(undefined)).toBe(expected);
      expect(getWorkloadGuestDiskStatusMessage('some-unknown-reason')).toBe(expected);
    });
  });

  describe('labels, capacity, and usage', () => {
    it('formats label, title, usage text, and uppercased type', () => {
      const presentation = buildWorkloadsDiskPresentation(
        makeDisk({ mountpoint: '/data', type: 'xfs' }),
        0,
      );
      expect(presentation.label).toBe('/data');
      expect(presentation.labelTitle).toBe('/data');
      expect(presentation.usageText).toBe('50.0 GB/100 GB');
      expect(presentation.usagePercentLabel).toBe('50%');
      expect(presentation.typeLabel).toBe('XFS');
    });

    it('falls back to device, then Unknown without title', () => {
      expect(
        buildWorkloadsDiskPresentation(makeDisk({ mountpoint: undefined, device: '/dev/vda1' }), 0)
          .label,
      ).toBe('/dev/vda1');
      const unknown = buildWorkloadsDiskPresentation(
        makeDisk({ mountpoint: undefined, device: undefined, type: undefined }),
        0,
      );
      expect(unknown.label).toBe('Unknown');
      expect(unknown.labelTitle).toBeUndefined();
      expect(unknown.typeLabel).toBe('');
    });

    it('derives usage percent from bytes and preserves reserved-space percentage', () => {
      expect(getWorkloadsDiskUsagePercent(makeDisk({ used: 26843545600 }))).toBe(25);
      expect(getWorkloadsDiskUsagePercent(makeDisk({ usage: 53 }))).toBe(53);
      expect(getWorkloadsDiskUsagePercent(makeDisk({ used: 0, usage: undefined }))).toBe(0);
    });

    it('handles zero/negative capacity and unknown -1 sentinel without fabricating 0%', () => {
      for (const disk of [makeDisk({ used: 500, total: 0 }), makeDisk({ used: 500, total: -1 })]) {
        const res = buildWorkloadsDiskPresentation(disk, 0);
        expect(res.usagePercentLabel).toBe('—');
        expect(res.usageText).toBe('Usage unavailable');
        expect(res.progressWidth).toBe('0%');
      }

      const configOnly = buildWorkloadsDiskPresentation(
        makeDisk({ mountpoint: '/data', used: 0, free: 0, usage: -1 }),
        0,
      );
      expect(configOnly.usageText).toBe('?/100 GB');
      expect(configOnly.usagePercentLabel).toBe('—');
      expect(configOnly.progressWidth).toBe('0%');
      expect(configOnly.progressClass).toBe('bg-surface-hover');
    });

    it('caps progress width at 100% when usage exceeds 100%', () => {
      const res = buildWorkloadsDiskPresentation(makeDisk({ used: 214748364800 }), 0);
      expect(res.progressWidth).toBe('100%');
    });
  });

  describe('threshold coloring', () => {
    it.each([
      [50, 'bg-metric-normal-bg'],
      [79, 'bg-metric-normal-bg'],
      [80, 'bg-metric-warning-bg'],
      [89, 'bg-metric-warning-bg'],
      [90, 'bg-metric-critical-bg'],
      [95, 'bg-metric-critical-bg'],
    ] as const)('applies default severity class at %i%%', (percent, expectedClass) => {
      const disk = makeDisk({ used: Math.round(107374182400 * (percent / 100)) });
      expect(buildWorkloadsDiskPresentation(disk, 0).progressClass).toContain(expectedClass);
    });

    it('evaluates per-filesystem threshold resolvers including disabled mounts', () => {
      const boot = makeDisk({ mountpoint: '/boot', used: Math.round(107374182400 * 0.74) });
      const archive = makeDisk({
        mountpoint: '/mnt/archive',
        used: Math.round(107374182400 * 0.96),
      });
      const resolver = (disk: Disk) =>
        disk.mountpoint === '/boot' ? { warning: 65, critical: 70 } : DISABLED_METRIC_THRESHOLDS;

      expect(buildWorkloadsDiskPresentation(boot, 0, resolver).progressClass).toContain(
        'bg-metric-critical-bg',
      );
      expect(buildWorkloadsDiskPresentation(archive, 1, resolver).progressClass).toContain(
        'bg-metric-normal-bg',
      );
    });
  });
});
