import { createSessionActivityRecorder } from './sessionActivity';

const recorder = createSessionActivityRecorder<'open'>({
  endpoint: '/api/usage/summary',
  storageKeyPrefix: 'pulse:summary-activity:v1:',
});

/**
 * Records that Summary was opened, at most once per browser session. The
 * server keeps only a daily count. Nothing the page lists is sent.
 */
export const recordSummaryOpen = (): void => recorder.record('open');

export const resetSummaryActivityForTest = (): void => recorder.resetForTest();
