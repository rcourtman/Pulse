import { describe, expect, it } from 'vitest';
import {
  STORAGE_BAR_LABEL_TEXT_CLASS,
  STORAGE_BAR_LABEL_WRAP_CLASS,
  STORAGE_BAR_PROGRESS_CLASS,
  STORAGE_BAR_PULSE_OVERLAY_CLASS,
  STORAGE_BAR_ROOT_CLASS,
  STORAGE_BAR_TOOLTIP_LABEL_CLASS,
  STORAGE_BAR_TOOLTIP_TITLE_CLASS,
  STORAGE_BAR_TOOLTIP_VALUE_CLASS,
  STORAGE_BAR_TOOLTIP_WRAP_CLASS,
  STORAGE_BAR_ZFS_HEADING_CLASS,
  STORAGE_BAR_ZFS_SECTION_CLASS,
  STORAGE_BAR_ZFS_STATE_LABEL_CLASS,
  STORAGE_BAR_ZFS_STATE_ROW_CLASS,
  getStorageBarCompactLabel,
  getStorageBarLabel,
  getStorageBarTooltipRowClass,
  getStorageBarTooltipRows,
  getStorageBarTooltipTitle,
  getStorageBarUsagePercent,
  getStorageBarZfsHeadingLabel,
  getStorageBarZfsSummary,
} from '@/features/storageBackups/storageBarPresentation';

describe('storageBarPresentation', () => {
  it('centralizes usage math and tooltip row formatting', () => {
    expect(STORAGE_BAR_ROOT_CLASS).toContain('metric-text');
    expect(STORAGE_BAR_PROGRESS_CLASS).toBe('h-full');
    expect(STORAGE_BAR_PULSE_OVERLAY_CLASS).toContain('animate-pulse');
    expect(STORAGE_BAR_LABEL_WRAP_CLASS).toContain('absolute inset-0');
    expect(STORAGE_BAR_LABEL_TEXT_CLASS).toContain('text-ellipsis');
    expect(STORAGE_BAR_TOOLTIP_WRAP_CLASS).toBe('min-w-[160px]');
    expect(STORAGE_BAR_TOOLTIP_TITLE_CLASS).toContain('text-base-content');
    expect(STORAGE_BAR_TOOLTIP_TITLE_CLASS).toContain('border-b');
    expect(STORAGE_BAR_TOOLTIP_LABEL_CLASS).toBe('text-muted');
    expect(STORAGE_BAR_TOOLTIP_VALUE_CLASS).toBe('text-base-content');
    expect(STORAGE_BAR_ZFS_SECTION_CLASS).toContain('border-t');
    expect(STORAGE_BAR_ZFS_SECTION_CLASS).toContain('border-border');
    expect(STORAGE_BAR_ZFS_HEADING_CLASS).toContain('text-blue-700');
    expect(STORAGE_BAR_ZFS_HEADING_CLASS).toContain('dark:text-blue-300');
    expect(STORAGE_BAR_ZFS_STATE_ROW_CLASS).toContain('justify-between');
    expect(STORAGE_BAR_ZFS_STATE_LABEL_CLASS).toBe('text-muted');
    expect(getStorageBarUsagePercent(40, 100)).toBe(40);
    expect(getStorageBarLabel(40, 100)).toBe('40% (40 B/100 B)');
    expect(getStorageBarCompactLabel(40, 100)).toBe('40%');
    expect(getStorageBarCompactLabel(996, 1000)).toBe('99.6%');
    expect(getStorageBarCompactLabel(99999, 100000)).toBe('99.9%');
    expect(getStorageBarCompactLabel(1000, 1000)).toBe('100%');
    expect(getStorageBarTooltipTitle()).toBe('Storage Details');
    expect(getStorageBarTooltipRowClass()).toBe('flex justify-between gap-3 py-0.5 ');
    expect(getStorageBarTooltipRowClass(true)).toBe(
      'flex justify-between gap-3 py-0.5 border-t border-border mt-0.5 pt-0.5',
    );
    expect(getStorageBarZfsHeadingLabel()).toBe('ZFS Status');
    expect(getStorageBarTooltipRows(40, 60, 100)).toEqual([
      { label: 'Used', value: '40 B' },
      { label: 'Free', value: '60 B' },
      { label: 'Total', value: '100 B', bordered: true },
    ]);
  });

  it('derives zfs summary state canonically', () => {
    expect(
      getStorageBarZfsSummary({
        state: 'DEGRADED',
        scan: 'resilver in progress',
        readErrors: 1,
        writeErrors: 2,
        checksumErrors: 3,
      } as any),
    ).toEqual({
      hasErrors: true,
      isScrubbing: false,
      isResilvering: true,
      state: 'DEGRADED',
      scan: 'resilver in progress',
      errorSummary: 'Errors: R:1 W:2 C:3',
    });
  });

  it('surfaces ZFS data errors even when pool state is ONLINE and R/W/C counters are zero', () => {
    expect(
      getStorageBarZfsSummary({
        state: 'ONLINE',
        scan: '',
        readErrors: 0,
        writeErrors: 0,
        checksumErrors: 0,
        dataErrors: 3,
      } as any),
    ).toEqual({
      hasErrors: true,
      isScrubbing: false,
      isResilvering: false,
      state: 'ONLINE',
      scan: '',
      errorSummary: '3 data errors (files may be damaged)',
    });

    expect(
      getStorageBarZfsSummary({
        state: 'ONLINE',
        scan: '',
        readErrors: 1,
        writeErrors: 0,
        checksumErrors: 2,
        dataErrors: 1,
      } as any),
    ).toMatchObject({
      hasErrors: true,
      errorSummary: 'Errors: R:1 W:0 C:2 · 1 data error (files may be damaged)',
    });
  });

  it.each([
    ['scrub repaired 0B in 00:10:05 with 0 errors on Sun Dec 13 00:34:06 2026', false, false],
    ['resilvered 1.20G in 00:03:11 with 0 errors on Sun Dec 13 00:34:06 2026', false, false],
    ['scrub canceled on Sun Dec 13 00:34:06 2026', false, false],
    ['scrub in progress since Sun Dec 13 00:24:01 2026 374G / 6.0T scanned', true, false],
    ['scrub running (25.0%)', true, false],
    ['resilver in progress since Sun Dec 13 00:24:01 2026 1.0T / 6.0T scanned', false, true],
  ])('only shows a scan as running while it runs: %s', (scan, isScrubbing, isResilvering) => {
    const pool = { state: 'ONLINE', scan, readErrors: 0, writeErrors: 0, checksumErrors: 0 };
    expect(getStorageBarZfsSummary(pool as any)).toMatchObject({
      isScrubbing,
      isResilvering,
      scan,
    });
  });
});
