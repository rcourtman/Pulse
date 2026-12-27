/**
 * Orders text the way people read it, so `vm2` comes before `vm10`.
 *
 * `a.localeCompare(b, undefined, { numeric: true })` gives the same order but sets
 * up its rules again on every call, which costs many times the comparison when a
 * page sorts thousands of rows. These set them up once.
 */
const natural = new Intl.Collator(undefined, { numeric: true });
const naturalIgnoringCase = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

export const compareNatural = (left: string, right: string): number => natural.compare(left, right);

/** Like `compareNatural`, but `Web` and `web` tie, as do `e` and `é`. */
export const compareNaturalIgnoringCase = (left: string, right: string): number =>
  naturalIgnoringCase.compare(left, right);
