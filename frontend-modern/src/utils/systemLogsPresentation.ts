type SystemLogStreamPresentation = {
  indicatorClass: string;
  label: string;
  pauseButtonClass: string;
  toggleTitle: string;
};

export type SystemLogConnectionState = 'connecting' | 'streaming' | 'reconnecting' | 'disconnected';

type SystemLogLevelOption = {
  value: 'debug' | 'info' | 'warn' | 'error';
  label: string;
};

export const SYSTEM_LOGS_PANEL_COPY = {
  title: 'System Logs',
  description: 'Stream live system logs and download support bundles.',
  levelLabel: 'Server Log Level:',
  levelHelp: 'Debug can include private guest names and paths.',
  levelMore: 'Changes logging for the whole Pulse server. Keep the current level unless needed.',
  displayHelp: 'Pause and Clear affect this display only.',
  displayMore:
    'Monitoring and server logging continue. This is not a backup safety pause. Messages received while paused are not added to the display. It keeps the latest 1,000 lines, and clearing it does not delete server logs.',
  bundleHelp:
    'Support bundles include server logs, configuration and environment details. Keep the archive private.',
  bundleMore:
    'It holds everything, not just the lines shown here. Pausing or clearing this display does not remove them. Share only manually reviewed, redacted excerpts.',
  outputLabel: 'Log output',
  clearTitle: 'Clear Log Output',
  downloadLabel: 'Support Bundle',
  emptyState: 'Waiting for log output.',
  unavailableState: 'No current log output.',
  connectionError:
    'Log access could not be confirmed. Buffered lines were cleared. Reconnect to try again.',
  readerChanged:
    'The reader or workspace changed. Buffered lines were cleared. Reconnect to read current logs.',
  reconnecting:
    'The log connection was interrupted. Buffered lines were cleared while the stream reconnects.',
  levelError:
    'The log level change could not be confirmed. Buffered lines were cleared. Reconnect to check the current level.',
} as const;

export const SYSTEM_LOG_LEVEL_OPTIONS: readonly SystemLogLevelOption[] = [
  { value: 'debug', label: 'Debug' },
  { value: 'info', label: 'Info' },
  { value: 'warn', label: 'Warn' },
  { value: 'error', label: 'Error' },
] as const;

const ERROR_PATTERNS = ['"level":"error"', 'ERR', '[ERROR]'];
const WARNING_PATTERNS = ['"level":"warn"', 'WRN', '[WARN]'];
const DEBUG_PATTERNS = ['"level":"debug"', 'DBG', '[DEBUG]'];

const STREAM_PRESENTATION: Record<'live' | 'paused', SystemLogStreamPresentation> = {
  live: {
    indicatorClass: 'bg-emerald-400 animate-pulse',
    label: 'Streaming',
    pauseButtonClass: 'hover:bg-surface-hover text-muted',
    toggleTitle: 'Pause Stream',
  },
  paused: {
    indicatorClass: 'bg-amber-400',
    label: 'Paused',
    pauseButtonClass: 'bg-amber-100 text-amber-700 dark:bg-amber-900/25 dark:text-amber-400',
    toggleTitle: 'Resume Stream',
  },
};

function includesAny(value: string, patterns: string[]): boolean {
  return patterns.some((pattern) => value.includes(pattern));
}

export function getSystemLogLineClass(log: string): string {
  if (includesAny(log, ERROR_PATTERNS)) return 'text-red-400';
  if (includesAny(log, WARNING_PATTERNS)) return 'text-amber-400';
  if (includesAny(log, DEBUG_PATTERNS)) return 'text-blue-400';
  return 'text-slate-300';
}

export function getSystemLogStreamPresentation(
  paused: boolean,
  connection: SystemLogConnectionState = 'streaming',
): SystemLogStreamPresentation {
  const display = paused ? STREAM_PRESENTATION.paused : STREAM_PRESENTATION.live;
  if (connection === 'streaming') return display;
  const labels = {
    connecting: 'Connecting',
    reconnecting: 'Reconnecting',
    disconnected: 'Disconnected',
  };
  return {
    ...display,
    indicatorClass: connection === 'disconnected' ? 'bg-slate-400' : 'bg-amber-400',
    label: `${labels[connection]}${paused ? ' · paused' : ''}`,
  };
}

export function getSystemLogBufferSummary(logCount: number, maxLogs: number): string {
  return `Buffer: ${logCount} / ${maxLogs} lines`;
}
