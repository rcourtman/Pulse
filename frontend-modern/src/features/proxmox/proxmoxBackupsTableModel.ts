export type CoverageFilterValue =
  'all' | 'attention' | 'protected' | 'unprotected' | 'unknown' | 'excluded';
export type RecoverableFilterValue =
  'all' | 'pbs' | 'archive' | 'snapshot' | 'verified' | 'unverified';

export function formatDurationFromSeconds(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '—';
  const rounded = Math.round(seconds);
  if (rounded < 60) return `${rounded}s`;
  if (rounded < 3600) return `${Math.floor(rounded / 60)}m ${rounded % 60}s`;
  const h = Math.floor(rounded / 3600);
  const m = Math.floor((rounded % 3600) / 60);
  return `${h}h ${m}m`;
}

// Case-insensitive string comparator. Undefined / empty values ALWAYS sort
// to the end regardless of direction — flipping a "—" row to the top of a
// desc sort is never what the user wants (e.g. a running task with no
// finished duration should not headline a "slowest tasks" view).
export function cmpString(
  a: string | undefined,
  b: string | undefined,
  direction: 'asc' | 'desc',
): number {
  const av = (a ?? '').toLowerCase();
  const bv = (b ?? '').toLowerCase();
  if (!av && !bv) return 0;
  if (!av) return 1;
  if (!bv) return -1;
  const cmp = av === bv ? 0 : av < bv ? -1 : 1;
  return direction === 'asc' ? cmp : -cmp;
}

export function cmpNumber(
  a: number | undefined,
  b: number | undefined,
  direction: 'asc' | 'desc',
): number {
  const av = typeof a === 'number' && Number.isFinite(a) ? a : undefined;
  const bv = typeof b === 'number' && Number.isFinite(b) ? b : undefined;
  if (av === undefined && bv === undefined) return 0;
  if (av === undefined) return 1;
  if (bv === undefined) return -1;
  const cmp = av - bv;
  return direction === 'asc' ? cmp : -cmp;
}

// Per-tab sort key types and their default directions. Numeric / timestamp
// columns default to `desc` (biggest / newest first) since that's the
// sysadmin-default question on a backup page. String columns default to
// `asc` (A→Z). Boolean columns default to `desc` so "true" sorts first.

export type CoverageSortKey = 'posture' | 'workload' | 'latest' | 'task';
export const COVERAGE_SORT_DEFAULT_DIRECTION: Record<CoverageSortKey, 'asc' | 'desc'> = {
  posture: 'asc',
  workload: 'asc',
  latest: 'desc',
  task: 'desc',
};

export type RecoverableSortKey = 'workload' | 'source' | 'location' | 'created' | 'size' | 'state';
export const RECOVERABLE_SORT_DEFAULT_DIRECTION: Record<RecoverableSortKey, 'asc' | 'desc'> = {
  workload: 'asc',
  source: 'asc',
  location: 'asc',
  created: 'desc',
  size: 'desc',
  state: 'asc',
};
