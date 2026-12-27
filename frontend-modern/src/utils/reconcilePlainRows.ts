import { $RAW, reconcile } from 'solid-js/store';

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
  // Solid takes what `$RAW` returns as already unwrapped. The same holds for the
  // store itself, which it recognizes as the value it already has.
  const update = reconcile<T[], T[]>({ [$RAW]: rows } as unknown as T[], { key: 'id' });
  return (current: T[]): T[] => {
    update(current);
    return store as T[];
  };
};
