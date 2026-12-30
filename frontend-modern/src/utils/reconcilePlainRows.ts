import { $RAW, reconcile } from 'solid-js/store';

// Solid takes what `$RAW` returns as already unwrapped.
const asUnwrapped = <T>(value: T): T => ({ [$RAW]: value }) as unknown as T;

/**
 * `reconcile` by id for rows that hold no store proxies, such as rows just
 * parsed from a response.
 *
 * Solid looks for proxies to unwrap in every field of the new rows, and then
 * again in every field of the store. On a large install those two walks took
 * half the time a page needed to open on a phone, to find nothing. Rows that
 * may have come out of a store still need plain `reconcile`.
 */
export const reconcilePlainRows = <T extends object>(store: readonly T[], rows: T[]) => {
  // The store itself is unwrapped too: Solid recognizes it as the value it
  // already has.
  const update = reconcile<T[], T[]>(asUnwrapped(rows), { key: 'id' });
  return (current: T[]): T[] => {
    update(current);
    return store as T[];
  };
};

/**
 * `reconcile` by id for one row, or one field of a row, that holds no store
 * proxies. For a path write, `setStore('rows', index, reconcilePlain(row))`,
 * which has nothing left to unwrap once the row in the store is updated.
 */
export const reconcilePlain = <T>(value: T) =>
  reconcile<T, T>(value !== null && typeof value === 'object' ? asUnwrapped(value) : value, {
    key: 'id',
  });
