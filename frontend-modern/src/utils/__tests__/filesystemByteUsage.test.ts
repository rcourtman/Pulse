import { describe, expect, it } from 'vitest';
import { buildStackedDiskBarPresentation } from '@/components/Workloads/stackedDiskBarModel';
import { toAgentDisks } from '@/components/Infrastructure/resourceDetailMappers';
import { getFilesystemByteUsagePercent, getFullestDiskPercent } from '@/utils/filesystemByteUsage';
import { normalizeDiskArray } from '@/utils/format';

describe('getFilesystemByteUsagePercent', () => {
  // 100 blocks, 5 of them reserved: df and the disk alert say 90/95.
  const reserved = { device: '/dev/sda1', mountpoint: '/', total: 100, used: 90, free: 5 };
  const usage = (90 / 95) * 100;

  it('reads a filesystem with reserved space as its alert does', () => {
    expect(getFilesystemByteUsagePercent({ ...reserved, usage })).toBe(usage);
    const disks = normalizeDiskArray([{ ...reserved, usage }])!;
    expect(disks[0].usage).toBe(usage);
    const bar = buildStackedDiskBarPresentation({ disks, mode: 'aggregate' }, 200);
    expect(bar.displayPercentValue).toBe(usage);
    expect(bar.tooltipContent[0].percent).toBe('95%');
  });

  it('keeps the agent percentage in the host details', () => {
    const [disk] = toAgentDisks([{ ...reserved, usage }])!;
    expect(getFilesystemByteUsagePercent(disk)).toBe(usage);
  });

  it('shows a total that is one whole filesystem as that filesystem', () => {
    const disks = normalizeDiskArray([{ ...reserved, usage }])!;
    const aggregateDisk = { total: 100, used: 90, usage: 90 };
    const bar = buildStackedDiskBarPresentation({ disks, aggregateDisk, mode: 'aggregate' }, 200);
    expect(bar.displayPercentValue).toBe(usage);
    const larger = buildStackedDiskBarPresentation(
      { disks, aggregateDisk: { total: 200, used: 90, usage: 45 }, mode: 'aggregate' },
      200,
    );
    expect(larger.displayPercentValue).toBe(45);
  });

  it('finds the fullest measured disk', () => {
    const unknown = { ...reserved, usage: -1 };
    expect(getFullestDiskPercent([unknown, { total: 100, used: 20 }, reserved])).toBe(90);
    expect(getFullestDiskPercent([unknown])).toBeUndefined();
  });

  it.each([
    ['no reported percentage', undefined],
    ['an omitted zero', 0],
    ['a fraction instead of a percentage', 0.9],
    ['an impossible percentage', 140],
  ])('falls back to used over total with %s', (_name, reported) => {
    expect(getFilesystemByteUsagePercent({ ...reserved, usage: reported })).toBe(90);
  });

  it('keeps an unknown reading unknown', () => {
    expect(getFilesystemByteUsagePercent({ ...reserved, usage: -1 })).toBeNull();
  });
});
