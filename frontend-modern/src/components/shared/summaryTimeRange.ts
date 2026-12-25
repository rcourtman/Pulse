export type SummaryTimeRange = '1h' | '12h' | '24h' | '7d';

export const SUMMARY_TIME_RANGE_LABEL: Record<SummaryTimeRange, string> = {
  '1h': '1h',
  '12h': '12h',
  '24h': '24h',
  '7d': '7d',
};

const HOUR_MS = 60 * 60 * 1000;

export const SUMMARY_TIME_RANGE_MS: Record<SummaryTimeRange, number> = {
  '1h': HOUR_MS,
  '12h': 12 * HOUR_MS,
  '24h': 24 * HOUR_MS,
  '7d': 7 * 24 * HOUR_MS,
};
