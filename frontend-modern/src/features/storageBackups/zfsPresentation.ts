// A pool can be degraded or unusable while every error counter reads 0.
export const getZfsPoolStateTextClass = (hasErrors: boolean, state = 'ONLINE'): string => {
  const normalized = state.trim().toUpperCase();
  if (hasErrors || !['', 'ONLINE', 'DEGRADED'].includes(normalized)) {
    return 'text-red-700 dark:text-red-400 font-bold';
  }
  if (normalized === 'DEGRADED') return 'text-amber-700 dark:text-yellow-400 font-bold';
  return normalized ? 'text-emerald-700 dark:text-green-400' : 'text-muted';
};

export const getZfsPoolErrorOverlayClass = (hasErrors: boolean): string =>
  hasErrors ? 'absolute inset-0 rounded-sm border-2 border-red-500 animate-pulse' : '';
