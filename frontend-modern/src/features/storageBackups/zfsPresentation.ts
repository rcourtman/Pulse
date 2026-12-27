export const getZfsPoolStateTextClass = (hasErrors: boolean): string =>
  hasErrors ? 'text-red-700 dark:text-red-400 font-bold' : 'text-emerald-700 dark:text-green-400';

export const getZfsPoolErrorOverlayClass = (hasErrors: boolean): string =>
  hasErrors ? 'absolute inset-0 rounded-sm border-2 border-red-500 animate-pulse' : '';
