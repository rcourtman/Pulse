import type { ZFSDevice } from '@/types/api';

export const getZfsDeviceBlockClass = (device: ZFSDevice): string => {
  const state = device.state?.toUpperCase();
  if (state === 'ONLINE') return 'bg-green-500 dark:bg-green-500 hover:bg-green-400';
  if (state === 'DEGRADED') return 'bg-yellow-500 dark:bg-yellow-500 hover:bg-yellow-400';
  if (state === 'FAULTED' || state === 'UNAVAIL' || state === 'OFFLINE') {
    return 'bg-red-500 dark:bg-red-500 hover:bg-red-400';
  }
  return 'bg-slate-400 hover:bg-slate-300';
};

export const getZfsDeviceStateTextClass = (device: ZFSDevice): string => {
  const state = device.state?.toUpperCase();
  if (state === 'ONLINE') return 'text-emerald-700 dark:text-green-400';
  if (state === 'DEGRADED') return 'text-amber-700 dark:text-yellow-400';
  return 'text-red-700 dark:text-red-400';
};

export const getZfsTooltipErrorTextClass = (hasErrors: boolean): string =>
  hasErrors ? 'text-red-700 dark:text-red-400' : 'text-emerald-700 dark:text-green-400';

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
