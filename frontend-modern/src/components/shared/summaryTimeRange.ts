export type SummaryTimeRange = '1h' | '12h' | '24h' | '7d';

export const SUMMARY_TIME_RANGE_LABEL: Record<SummaryTimeRange, string> = {
  '1h': '1h',
  '12h': '12h',
  '24h': '24h',
  '7d': '7d',
};
