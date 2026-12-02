import {
  $PROXY,
  createEffect,
  createMemo,
  createSignal,
  For,
  Show,
  type Accessor,
  type JSX,
} from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';

import { createVisibleTableColumnSpan } from '@/components/shared/tableVisibleColumnSpan';
import { usePlatformWindowedItems } from './usePlatformWindowedItems';

export interface PlatformWindowedRowsProps<Row> {
  items: Accessor<readonly Row[]>;
  children: (item: Row, index: Accessor<number>) => JSX.Element;
  /**
   * Stable logical identity for rows rebuilt from live resource snapshots.
   * When omitted, rows with unique string/number `id` fields are stabilized
   * automatically; non-resource rows retain reference-keyed rendering.
   */
  keyExtractor?: (item: Row) => string | number;
  /** Fixed span for the spacer rows; by default they span the visible header cells. */
  colSpan?: number;
  estimatedRowHeight?: number;
  enableThreshold?: number;
  windowSize?: number;
  /** Keep the table's outer native extent stable during tall-row retirement. */
  reserveScrollExtent?: boolean;
}

type StablePlatformRow<Row> = {
  __platformWindowStableRow: true;
  __platformWindowKey: string | number;
  value: Accessor<Row>;
  update: (value: Row) => void;
};

const defaultRowKey = <Row,>(item: Row): string | number | undefined => {
  if (typeof item !== 'object' || item === null || !('id' in item)) return undefined;
  const id = (item as { id?: unknown }).id;
  return typeof id === 'string' || typeof id === 'number' ? id : undefined;
};

const stableRowKeys = <Row,>(
  items: readonly Row[],
  keyExtractor?: (item: Row) => string | number,
): (string | number)[] | undefined => {
  const keys = items.map((item) => keyExtractor?.(item) ?? defaultRowKey(item));
  if (keys.some((key) => key === undefined) || new Set(keys).size !== keys.length) return undefined;
  return keys as (string | number)[];
};

const isStoreProxy = (value: object): boolean =>
  (value as Record<PropertyKey, unknown>)[$PROXY] === value;

const isPlainObject = (value: unknown): value is Record<string, unknown> => {
  if (typeof value !== 'object' || value === null || isStoreProxy(value)) return false;
  const proto = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
};

// Solid's createStore/reconcile runs unwrap() in place on non-proxy objects,
// which overwrites nested store proxies (such as row.resource on wrapper rows)
// with their raw targets and drops fine-grained tracking for sibling memos
// outside PlatformWindowedRows. Detaching plain wrappers isolates unwrap() to
// the row store's own copy while returning live store proxies untouched.
const detachPlainWrappersForStore = <T,>(value: T, seen = new WeakSet<object>()): T => {
  if (typeof value !== 'object' || value === null || isStoreProxy(value)) return value;
  if (seen.has(value)) return value;
  if (Array.isArray(value)) {
    seen.add(value);
    return value.map((entry) => detachPlainWrappersForStore(entry, seen)) as unknown as T;
  }
  if (!isPlainObject(value)) return value;
  seen.add(value);
  const copy: Record<string, unknown> = {};
  for (const key of Object.keys(value)) {
    copy[key] = detachPlainWrappersForStore(value[key], seen);
  }
  return copy as T;
};

const createStableRow = <Row,>(key: string | number, initialValue: Row): StablePlatformRow<Row> => {
  if (typeof initialValue === 'object' && initialValue !== null) {
    const [value, setValue] = createStore(detachPlainWrappersForStore(initialValue));
    return {
      __platformWindowStableRow: true,
      __platformWindowKey: key,
      value: () => value,
      update: (nextValue) => {
        if (typeof nextValue === 'object' && nextValue !== null) {
          setValue(reconcile(detachPlainWrappersForStore(nextValue)));
        }
      },
    };
  }

  const [value, setValue] = createSignal(initialValue);
  return {
    __platformWindowStableRow: true,
    __platformWindowKey: key,
    value,
    update: (nextValue) => setValue(() => nextValue),
  };
};

const isStableRow = <Row,>(item: Row | StablePlatformRow<Row>): item is StablePlatformRow<Row> =>
  typeof item === 'object' && item !== null && '__platformWindowStableRow' in item;

/**
 * Canonical bounded renderer for ordinary platform table rows.
 *
 * The full filtered/sorted result remains in memory, while only a directional
 * runway is mounted. Spacer rows preserve native page scrolling; wheel input
 * prewarms the runway while touch input remains compositor-native.
 */
export function PlatformWindowedRows<Row>(props: PlatformWindowedRowsProps<Row>) {
  const rowsByKey = new Map<string | number, StablePlatformRow<Row>>();
  const initialItems = props.items();
  const initialKeys = stableRowKeys(initialItems, props.keyExtractor);
  const initialRows = initialKeys?.map((key, index) => {
    const row = createStableRow<Row>(key, initialItems[index] as Row);
    rowsByKey.set(key, row);
    return row;
  });
  const [stableRows, setStableRows] = createStore<StablePlatformRow<Row>[]>(initialRows ?? []);
  const [usesStableRows, setUsesStableRows] = createSignal(initialRows !== undefined);

  createEffect(() => {
    const items = props.items();
    const keys = stableRowKeys(items, props.keyExtractor);
    if (!keys) {
      rowsByKey.clear();
      setUsesStableRows(false);
      return;
    }

    const activeKeys = new Set(keys);
    const nextRows = items.map((item, index) => {
      const key = keys[index]!;
      const existing = rowsByKey.get(key);
      if (existing) {
        existing.update(item);
        return existing;
      }
      const created = createStableRow<Row>(key, item);
      rowsByKey.set(key, created);
      return created;
    });
    for (const key of rowsByKey.keys()) {
      if (!activeKeys.has(key)) rowsByKey.delete(key);
    }
    setStableRows(reconcile(nextRows, { key: '__platformWindowKey' }));
    setUsesStableRows(true);
  });

  const renderItems = createMemo<readonly (Row | StablePlatformRow<Row>)[]>(() =>
    usesStableRows() ? stableRows : props.items(),
  );
  const windowing = usePlatformWindowedItems({
    items: renderItems,
    measureTableRows: true,
    reserveScrollExtent: props.reserveScrollExtent,
    estimatedItemHeight: props.estimatedRowHeight,
    enableThreshold: props.enableThreshold,
    windowSize: props.windowSize,
  });

  // Spacer rows span exactly the visible columns: a larger span creates
  // phantom columns that take the width a phone's visible column
  // percentages leave over, so rows and drawers stop short of the edge.
  const [spacerRow, setSpacerRow] = createSignal<HTMLTableRowElement | null>(null);
  const visibleColumnSpan = createVisibleTableColumnSpan(spacerRow);
  const spacerSpan = () => props.colSpan ?? visibleColumnSpan();

  // Keep the For owner mounted when its window changes. Recreating it would
  // discard editors and expanded detail state in rows retained by both windows.
  const renderRows = (
    items: Accessor<readonly (Row | StablePlatformRow<Row>)[]>,
    globalOffset: Accessor<number>,
  ) => (
    <For each={items()}>
      {(item, index) =>
        props.children(isStableRow(item) ? item.value() : item, () => globalOffset() + index())
      }
    </For>
  );

  return (
    <Show when={windowing.isWindowed()} fallback={renderRows(renderItems, () => 0)}>
      <tr
        ref={(row) => {
          windowing.setAnchorRef(row);
          setSpacerRow(row);
        }}
        aria-hidden="true"
        data-platform-window-spacer="top"
        style={{ height: `${windowing.topSpacerHeight()}px` }}
      >
        <td
          colspan={spacerSpan()}
          class="p-0!"
          style={{ height: `${windowing.topSpacerHeight()}px` }}
        />
      </tr>
      {renderRows(windowing.visibleItems, windowing.startIndex)}
      <tr
        aria-hidden="true"
        data-platform-window-spacer="bottom"
        style={{ height: `${windowing.bottomSpacerHeight()}px` }}
      >
        <td
          colspan={spacerSpan()}
          class="p-0!"
          style={{ height: `${windowing.bottomSpacerHeight()}px` }}
        />
      </tr>
    </Show>
  );
}
