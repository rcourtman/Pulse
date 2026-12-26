import { renderHook } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { describe, expect, it, onTestFinished, vi } from 'vitest';

import type { StorageRecord } from '@/features/storageBackups/models';
import type { StoragePoolsTableGroupModel } from '@/features/storageBackups/storagePoolsTablePresentation';
import {
  buildStoragePoolsTableItems,
  useStoragePoolsTableWindowing,
} from '@/components/Storage/useStoragePoolsTableWindowing';
import * as windowedPageScroll from '@/components/shared/windowedPageScroll';

const makeRecord = (index: number): StorageRecord =>
  ({
    id: `storage-${index}`,
    name: `pool-${index}`,
  }) as StorageRecord;

const makeGroup = (
  key: string,
  records: StorageRecord[],
  options: { expanded?: boolean; showHeader?: boolean } = {},
): StoragePoolsTableGroupModel => ({
  key,
  items: records,
  stats: {
    totalBytes: 0,
    usedBytes: 0,
    usagePercent: 0,
    byHealth: { healthy: 0, warning: 0, critical: 0, offline: 0, unknown: 0 },
  },
  expanded: options.expanded ?? true,
  showHeader: options.showHeader ?? true,
});

describe('useStoragePoolsTableWindowing', () => {
  it.each(['window', 'container'])(
    'follows native %s scrolling without intercepting touch and stops on disposal',
    (owner) => {
      const page = document.createElement('div');
      const table = document.createElement('table');
      const body = table.createTBody();
      page.append(table);
      document.body.append(page);
      onTestFinished(() => {
        page.remove();
        vi.restoreAllMocks();
      });

      const target = owner === 'container' ? page : window;
      if (target === page) {
        page.style.overflowY = 'scroll';
        Object.defineProperty(page, 'clientHeight', { value: 320 });
      }
      const row = body.insertRow();
      row.dataset.summarySeriesId = 'storage-0';
      const rowRect = vi
        .spyOn(row, 'getBoundingClientRect')
        .mockReturnValue(new DOMRect(0, 0, 1, 40));
      const bodyRect = vi.spyOn(body, 'getBoundingClientRect').mockReturnValue(new DOMRect());
      const listen = vi.spyOn(target, 'addEventListener');
      const bind = vi.spyOn(windowedPageScroll, 'bindWindowedPageScrollEvents');
      const records = Array.from({ length: 180 }, (_, index) => makeRecord(index));
      const { result, cleanup } = renderHook(() =>
        useStoragePoolsTableWindowing({
          groups: () => [makeGroup('estate', records, { showHeader: false })],
          expandedPoolId: () => null,
        }),
      );
      result.setBodyRef(body);

      expect(listen).toHaveBeenCalledWith('scroll', expect.any(Function), { passive: true });
      expect(listen).toHaveBeenCalledWith('wheel', expect.any(Function), { passive: true });
      expect(listen.mock.calls.some(([type]) => type.startsWith('touch'))).toBe(false);
      expect(result.visibleItems()[0]?.key).toBe('record:storage-0');

      // Touch alone must leave the window in place until the browser reports scrolling.
      bodyRect.mockReturnValue(new DOMRect(0, -160 * 40));
      const touch = new Event('touchmove', { bubbles: true, cancelable: true });
      body.dispatchEvent(touch);
      expect(touch.defaultPrevented).toBe(false);
      expect(result.visibleItems()[0]?.key).toBe('record:storage-0');

      target.dispatchEvent(new Event('scroll'));
      expect(result.visibleItems()).toHaveLength(72);
      expect(result.visibleItems().at(-1)?.key).toBe('record:storage-179');
      const offscreenRows = records.length - 72;
      expect(result.topSpacerHeight()).toBe(offscreenRows * 40 - 1); // Exclude the table divider.
      expect(result.bottomSpacerHeight()).toBe(0);

      // Wheel prewarms the opposite end before the body has moved.
      const wheel = new WheelEvent('wheel', { deltaY: -160 * 40, cancelable: true });
      target.dispatchEvent(wheel);
      expect(wheel.defaultPrevented).toBe(false);
      expect(result.visibleItems()[0]?.key).toBe('record:storage-0');

      bodyRect.mockReturnValue(new DOMRect());
      rowRect.mockReturnValue(new DOMRect(0, 0, 1, 32));
      window.dispatchEvent(new Event('resize'));
      expect(result.bottomSpacerHeight()).toBe(offscreenRows * 32);
      expect(bind).toHaveBeenCalledTimes(1);

      cleanup();
      bodyRect.mockClear();
      target.dispatchEvent(new Event('scroll'));
      target.dispatchEvent(new WheelEvent('wheel', { deltaY: 320 }));
      window.dispatchEvent(new Event('resize'));
      expect(bodyRect).not.toHaveBeenCalled();
    },
  );

  it('flattens only visible group headers and expanded pool rows', () => {
    const items = buildStoragePoolsTableItems([
      makeGroup('open', [makeRecord(1), makeRecord(2)]),
      makeGroup('closed', [makeRecord(3)], { expanded: false }),
      makeGroup('ungrouped', [makeRecord(4)], { showHeader: false }),
    ]);

    expect(items.map((item) => item.key)).toEqual([
      'group:open',
      'record:storage-1',
      'record:storage-2',
      'group:closed',
      'record:storage-4',
    ]);
    expect(items.filter((item) => item.kind === 'record').every((item) => !('group' in item))).toBe(
      true,
    );
  });

  it('keeps a large estate to a bounded 72-item DOM window and reveals expansion targets', () => {
    const [expandedPoolId, setExpandedPoolId] = createSignal<string | null>(null);
    const records = Array.from({ length: 180 }, (_, index) => makeRecord(index));
    const groups = () => [makeGroup('estate', records, { showHeader: false })];
    const { result } = renderHook(() => useStoragePoolsTableWindowing({ groups, expandedPoolId }));

    expect(result.isWindowed()).toBe(true);
    expect(result.totalCount()).toBe(180);
    expect(result.visibleItems()).toHaveLength(72);
    expect(result.visibleItems()[0]?.key).toBe('record:storage-0');

    setExpandedPoolId('storage-150');

    expect(result.visibleItems()).toHaveLength(72);
    expect(result.visibleItems().some((item) => item.key === 'record:storage-150')).toBe(true);
  });

  it('preserves row identity while live storage snapshots refresh', () => {
    const [groups, setGroups] = createSignal([
      makeGroup('estate', [makeRecord(1)], { showHeader: false }),
    ]);
    const { result } = renderHook(() =>
      useStoragePoolsTableWindowing({ groups, expandedPoolId: () => 'storage-1' }),
    );
    const firstItem = result.visibleItems()[0];
    const firstRecord = firstItem?.kind === 'record' ? firstItem.record : null;

    setGroups([
      makeGroup('estate', [{ ...makeRecord(1), name: 'pool-1 refreshed' }], { showHeader: false }),
    ]);

    const refreshedItem = result.visibleItems()[0];
    expect(refreshedItem).toBe(firstItem);
    expect(refreshedItem?.kind).toBe('record');
    if (refreshedItem?.kind !== 'record') throw new Error('expected storage record item');
    expect(refreshedItem.record).toBe(firstRecord);
    expect(refreshedItem.record.name).toBe('pool-1 refreshed');
  });

  it('preserves distinct row identity when the ordered snapshot reverses', () => {
    const [groups, setGroups] = createSignal([
      makeGroup('estate', [makeRecord(1), makeRecord(2)], { showHeader: false }),
    ]);
    const { result } = renderHook(() =>
      useStoragePoolsTableWindowing({ groups, expandedPoolId: () => null }),
    );
    const firstItems = [...result.visibleItems()];

    setGroups([makeGroup('estate', [makeRecord(2), makeRecord(1)], { showHeader: false })]);

    const reversedItems = result.visibleItems();
    expect(reversedItems.map((item) => item.key)).toEqual(['record:storage-2', 'record:storage-1']);
    expect(reversedItems[0]).toBe(firstItems[1]);
    expect(reversedItems[1]).toBe(firstItems[0]);
  });
});
