import { createMemo } from 'solid-js';
import { useTableWindowing } from '@/components/Infrastructure/useTableWindowing';
import type { WorkloadGuest } from '@/types/workloads';

export interface UseGroupedTableWindowingOptions {
  /** Total number of guest rows across all groups */
  totalRowCount: () => number;
  /** Maximum rows to mount */
  windowSize?: number;
  /** When supplied, size the initial window to the viewport plus scroll buffer. */
  estimatedRowHeight?: number;
  /** Row count above which the bounded window activates */
  enableThreshold?: number;
  /** Whether windowing is enabled */
  enabled?: () => boolean;
  /** Index to ensure is visible (selection/deep-link reveal) */
  revealIndex?: () => number | null;
  /** Resolve a row index from a virtual offset when grouped decorations add height. */
  rowIndexAtOffset?: (offset: number, rowHeight: number) => number;
}

export interface UseGroupedTableWindowingResult {
  /** Whether windowing is active */
  isWindowed: () => boolean;
  /** Start index of the visible window (inclusive) */
  startIndex: () => number;
  /** End index of the visible window (exclusive) */
  endIndex: () => number;
  /** Get the visible slice of guests for a given group */
  getVisibleSlice: (
    groupKey: string,
    guests: WorkloadGuest[],
    groupStartIndex: number,
  ) => WorkloadGuest[];
  /** Total count of currently mounted guest rows */
  mountedCount: () => number;
  /** Scroll handler to move the window */
  onScroll: (scrollTop: number, containerHeight: number, rowHeight: number) => void;
  /** Jump window to include a specific global row index */
  revealIndex: (index: number) => void;
}

export const useGroupedTableWindowing = (
  options: UseGroupedTableWindowingOptions,
): UseGroupedTableWindowingResult => {
  const { isWindowed, startIndex, endIndex, onScroll, revealIndex } = useTableWindowing({
    totalCount: options.totalRowCount,
    windowSize: options.windowSize,
    estimatedRowHeight: options.estimatedRowHeight,
    enableThreshold: options.enableThreshold,
    enabled: options.enabled,
    revealIndex: options.revealIndex,
    rowIndexAtOffset: options.rowIndexAtOffset,
  });

  const getVisibleSlice = (
    _groupKey: string,
    guests: WorkloadGuest[],
    groupStartIndex: number,
  ): WorkloadGuest[] => {
    if (!isWindowed()) return guests;

    const groupEndIndex = groupStartIndex + guests.length;
    if (groupEndIndex <= startIndex() || groupStartIndex >= endIndex()) return [];

    const sliceStart = Math.max(0, startIndex() - groupStartIndex);
    const sliceEnd = Math.min(guests.length, endIndex() - groupStartIndex);
    return guests.slice(sliceStart, sliceEnd);
  };

  const mountedCount = createMemo(() => {
    if (!isWindowed()) return options.totalRowCount();
    return Math.max(0, endIndex() - startIndex());
  });

  return {
    isWindowed,
    startIndex,
    endIndex,
    getVisibleSlice,
    mountedCount,
    onScroll,
    revealIndex,
  };
};
