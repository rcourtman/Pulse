import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { DEFAULT_LOCALE, setActiveLocale } from '@/i18n';
import {
  getAlertHistoryFocusNotice,
  ALERT_HISTORY_ALL_TIME_FILTER_LABEL,
  ALERT_HISTORY_EMPTY_STATE,
  ALERT_HISTORY_LOADING_STATE,
  ALERT_HISTORY_LOAD_FAILURE,
  ALERT_HISTORY_SEARCH_PLACEHOLDER,
  ALERT_OVERVIEW_STARTED_AT_CLASS,
  getAlertOverviewAcknowledgedToggleLabel,
  getAlertOverviewBulkAcknowledgeFailureNotification,
  getAlertOverviewBulkAcknowledgeLabel,
  getAlertOverviewBulkAcknowledgedNotification,
  getAlertOverviewCardPresentation,
  formatAlertOverviewStartedAgo,
  getAlertOverviewGroupAcknowledgeLabel,
  getAlertOverviewGroupDisclosureLabel,
  getAlertOverviewHydrationState,
  getAlertOverviewPrimaryActionClass,
  getAlertOverviewPrimaryActionLabel,
  getAlertOverviewSnoozeFailureNotification,
  getAlertOverviewSnoozeOptionLabel,
  getAlertOverviewStatsLabels,
  getAlertOverviewTimelineActionLabel,
  getAlertBucketCountLabel,
  getAlertFilteredEmptyState,
  getAlertTimelineEventTypeLabel,
  getAlertTimelineSelectionLabel,
  getAlertTimelineFailureState,
  getAlertTimelineFilterLabel,
  getAlertTimelineQuickFilterLabel,
  getAlertTimelineSaveNoteLabel,
  getAlertListEmptyState,
  getAlertsPageHeaderMeta,
} from '@/utils/alertOverviewPresentation';

describe('alert overview grouping presentation', () => {
  afterEach(() => setActiveLocale(DEFAULT_LOCALE));

  it('distinguishes explicit linked signals from same-resource related alerts', () => {
    expect(
      getAlertOverviewGroupDisclosureLabel({ count: 1, correlated: true, expanded: false }),
    ).toBe('+1 linked signal');
    expect(
      getAlertOverviewGroupDisclosureLabel({ count: 2, correlated: true, expanded: false }),
    ).toBe('+2 linked signals');
    expect(
      getAlertOverviewGroupDisclosureLabel({ count: 1, correlated: false, expanded: false }),
    ).toBe('+1 related');
    expect(
      getAlertOverviewGroupDisclosureLabel({ count: 1, correlated: true, expanded: true }),
    ).toBe('Hide');
    expect(getAlertOverviewGroupAcknowledgeLabel(3)).toBe('Acknowledge group (3)');
  });
});

describe('alertOverviewPresentation', () => {
  beforeEach(() => {
    setActiveLocale(DEFAULT_LOCALE);
  });

  afterEach(() => {
    setActiveLocale(DEFAULT_LOCALE);
  });

  it('returns canonical alert overview empty-state copy', () => {
    expect(getAlertListEmptyState(true)).toBe('No active alerts');
    expect(getAlertListEmptyState(false)).toBe('No unacknowledged alerts');
    expect(getAlertOverviewHydrationState('pending')).toEqual({
      title: 'Checking active alerts',
      description: 'Pulse is confirming the current incident state before reporting an all-clear.',
      retryLabel: 'Retry',
    });
    expect(getAlertOverviewHydrationState('unavailable')).toEqual({
      title: 'Active alert status is temporarily unavailable',
      description:
        'Pulse could not confirm the current incident state. This page will not report an all-clear until alert data is available.',
      retryLabel: 'Retry',
    });
  });

  it('returns canonical alert overview stat labels', () => {
    expect(getAlertOverviewStatsLabels()).toEqual({
      last24Hours: 'Triggered (24h)',
      acknowledged: 'Acknowledged',
      workloadOverrides: 'Workload Overrides',
    });
  });

  it('presents snooze as a bounded delivery hold while monitoring continues', () => {
    expect(getAlertOverviewSnoozeOptionLabel('oneHour')).toBe('For 1 hour');
    expect(getAlertOverviewSnoozeOptionLabel('tomorrowMorning')).toBe('Until tomorrow at 9:00');
    expect(getAlertOverviewSnoozeFailureNotification(false)).toBe('Snooze failed. Try again.');
    expect(getAlertOverviewSnoozeFailureNotification(true)).toBe('Resume failed. Try again.');
  });

  it('returns canonical alert history search and empty-state copy', () => {
    expect(ALERT_HISTORY_SEARCH_PLACEHOLDER).toBe('Find alerts');
    expect(ALERT_HISTORY_ALL_TIME_FILTER_LABEL).toBe('All time');
    expect(ALERT_HISTORY_EMPTY_STATE).toEqual({
      title: 'No alerts found',
      description: 'Try adjusting your filters or check back later',
    });
    expect(getAlertFilteredEmptyState('TrueNAS alerts', 'severity')).toEqual({
      title: 'No TrueNAS alerts match current filters',
      description: 'Adjust the search or severity filter to see more TrueNAS alerts.',
    });
    expect(ALERT_HISTORY_LOADING_STATE).toBe('Loading alert history...');
  });

  it('returns canonical alerts page header metadata', () => {
    expect(getAlertsPageHeaderMeta()).toEqual({
      overview: {
        title: 'Alerts Overview',
        description: undefined,
      },
      thresholds: {
        title: 'Alert Thresholds',
        description:
          'Tune thresholds and scoped overrides for infrastructure, workloads, and integrations.',
      },
      destinations: {
        title: 'Notifications',
        description: undefined,
      },
      schedule: {
        title: 'Delivery Schedule',
        description:
          'Define quiet hours, grouping, cooldowns, recovery, and escalation behavior for alert delivery.',
      },
      history: {
        title: 'Alert History',
        description: undefined,
      },
      actions: {
        title: 'Actions',
        description: 'Review approvals, run ready work, and see what happened.',
      },
      default: {
        title: 'Alerts',
        description:
          'Review active incidents, inspect alert history, and manage thresholds, notifications, and schedules.',
      },
    });
  });

  it('formats canonical alert bucket count labels', () => {
    expect(getAlertBucketCountLabel(0)).toBe('No alerts');
    expect(getAlertBucketCountLabel(1)).toBe('1 alert');
    expect(getAlertBucketCountLabel(3)).toBe('3 alerts');
  });

  it('returns canonical incident timeline state copy', () => {
    expect(getAlertTimelineFailureState()).toEqual({
      text: 'Failed to load timeline.',
      actionLabel: 'Retry',
    });
    expect(getAlertTimelineSaveNoteLabel(false)).toBe('Save Note');
    expect(getAlertTimelineSaveNoteLabel(true)).toBe('Saving...');
    expect(getAlertTimelineFilterLabel('panel')).toBe('Filter events:');
    expect(getAlertTimelineFilterLabel('compact')).toBe('Filters');
    expect(getAlertTimelineQuickFilterLabel('all')).toBe('All');
    expect(getAlertTimelineQuickFilterLabel('none')).toBe('None');
    expect(getAlertTimelineEventTypeLabel('command')).toBe('Command');
    expect(getAlertTimelineEventTypeLabel('unknown_event')).toBe('unknown_event');
  });

  it('names a hidden event instead of one arbitrary selected event', () => {
    const types = ['alert_fired', 'alert_acknowledged', 'alert_resolved', 'note', 'command'];
    const summary = (...selected: string[]) =>
      getAlertTimelineSelectionLabel(types, new Set(selected));

    expect(summary()).toBe('None');
    expect(summary(...types)).toBe('All');
    expect(summary('alert_acknowledged')).toBe('Acknowledged');
    expect(summary('note', 'alert_fired')).toBe('Fired, Note');
    expect(summary(...types.slice(0, 3))).toBe('3 of 5');
    expect(summary(...types.slice(1))).toBe('All except Fired');
  });

  it('returns canonical active alert card presentation', () => {
    const closed = { acknowledged: false, expanded: false };
    const resourceClassName = 'text-sm font-semibold truncate text-base-content';
    expect(getAlertOverviewCardPresentation({ level: 'critical', ...closed })).toEqual({
      cardClassName: 'border-l-4 transition-all border-l-red-500 dark:border-l-red-500 bg-surface',
      iconClassName: 'mr-2 shrink-0 transition-all text-red-600 dark:text-red-400',
      resourceClassName,
    });
    expect(
      getAlertOverviewCardPresentation({
        level: 'warning',
        acknowledged: true,
        expanded: false,
      }),
    ).toEqual({
      cardClassName: 'border-l-4 transition-all border-l-border bg-surface-alt',
      iconClassName: 'mr-2 shrink-0 transition-all text-green-600 dark:text-green-400',
      resourceClassName,
    });
    expect(getAlertOverviewCardPresentation({ level: 'info', ...closed })).toEqual({
      cardClassName:
        'border-l-4 transition-all border-l-blue-500 dark:border-l-blue-400 bg-surface',
      iconClassName: 'mr-2 shrink-0 transition-all text-blue-600 dark:text-blue-400',
      resourceClassName,
    });
    expect(getAlertOverviewCardPresentation({ level: 'notice', ...closed })).toEqual({
      cardClassName:
        'border-l-4 transition-all border-l-yellow-500 dark:border-l-yellow-400 bg-surface',
      iconClassName: 'mr-2 shrink-0 transition-all text-yellow-600 dark:text-yellow-400',
      resourceClassName,
    });
    expect(ALERT_OVERVIEW_STARTED_AT_CLASS).toBe('text-xs text-muted');
    expect(getAlertOverviewPrimaryActionClass(true)).toBe(
      'min-h-11 px-3 py-1.5 text-xs font-medium border rounded-md transition-all focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 disabled:cursor-not-allowed sm:min-h-0 text-base-content border-border hover:bg-surface-hover',
    );
    expect(getAlertOverviewPrimaryActionClass(false)).toBe(
      'min-h-11 px-3 py-1.5 text-xs font-medium border rounded-md transition-all focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 disabled:opacity-50 disabled:cursor-not-allowed sm:min-h-0 text-yellow-700 dark:text-yellow-300 border-yellow-300 dark:border-yellow-700 hover:bg-yellow-50 dark:hover:bg-yellow-900/25',
    );
  });

  it('reveals the whole resource name when an alert opens', () => {
    const state = { level: 'critical', acknowledged: false };
    const closed = getAlertOverviewCardPresentation({ ...state, expanded: false });
    const open = getAlertOverviewCardPresentation({ ...state, expanded: true });
    expect(closed.resourceClassName).toContain('truncate');
    expect(open.resourceClassName).not.toContain('truncate');
    expect(open.resourceClassName).toContain('wrap-anywhere');
  });

  it('keeps the Started run on the footer baseline (#2119)', () => {
    // The alert-card footer is an items-center flex row that already carries the
    // top margin. A vertical margin on this child shifted the Started run below
    // the adjacent delivery-status span, which the reporter underlined.
    expect(ALERT_OVERVIEW_STARTED_AT_CLASS.split(/\s+/)).not.toContain('mt-1');
    expect(ALERT_OVERVIEW_STARTED_AT_CLASS).toContain('text-xs');
    expect(ALERT_OVERVIEW_STARTED_AT_CLASS).toContain('text-muted');
  });

  it('localizes alert overview helper copy through the active locale', () => {
    setActiveLocale('es');

    expect(getAlertsPageHeaderMeta().overview.title).toBe('Resumen de alertas');
    expect(getAlertOverviewStatsLabels()).toEqual({
      last24Hours: 'Activadas (24h)',
      acknowledged: 'Reconocidas',
      workloadOverrides: 'Excepciones de cargas',
    });
    expect(getAlertListEmptyState(false)).toBe('No hay alertas sin reconocer');
    expect(getAlertOverviewAcknowledgedToggleLabel(true)).toBe('Ocultar reconocidas');
    expect(getAlertOverviewBulkAcknowledgeLabel(2, false)).toBe('Reconocer todas (2)');
    expect(getAlertOverviewBulkAcknowledgeLabel(2, true)).toBe('Reconociendo...');
    expect(getAlertOverviewPrimaryActionLabel({ acknowledged: false, processing: false })).toBe(
      'Reconocer',
    );
    expect(getAlertOverviewPrimaryActionLabel({ acknowledged: true, processing: false })).toBe(
      'Quitar reconocimiento',
    );
    expect(getAlertOverviewPrimaryActionLabel({ acknowledged: false, processing: true })).toBe(
      'Procesando...',
    );
    expect(getAlertOverviewTimelineActionLabel(false)).toBe('Línea de tiempo');
    expect(getAlertOverviewBulkAcknowledgedNotification(2)).toBe('2 alertas reconocidas.');
    expect(getAlertOverviewBulkAcknowledgeFailureNotification(2, 3)).toBe(
      'Reconocidas (3), fallidas (2).',
    );
    expect(getAlertOverviewBulkAcknowledgeFailureNotification(1)).toBe(
      'No se pudo reconocer 1 alerta.',
    );
    expect(getAlertTimelineFailureState()).toEqual({
      text: 'No se pudo cargar la línea de tiempo.',
      actionLabel: 'Reintentar',
    });
    expect(getAlertTimelineFilterLabel('panel')).toBe('Filtrar eventos:');
    expect(getAlertTimelineQuickFilterLabel('none')).toBe('Ninguna');
    expect(getAlertTimelineEventTypeLabel('command')).toBe('Comando');

    setActiveLocale('de');

    expect(getAlertTimelineEventTypeLabel('alert_resolved')).toBe('Behoben');
  });

  it('describes a failed History read as incomplete evidence with a read-only retry', () => {
    expect(ALERT_HISTORY_LOAD_FAILURE).toEqual({
      title: 'Could not load alert history',
      description: 'Saved entries may be incomplete or out of date.',
      retryLabel: 'Retry history',
      retryingLabel: 'Retrying…',
    });
    expect(ALERT_HISTORY_LOAD_FAILURE.title).not.toBe(ALERT_HISTORY_EMPTY_STATE.title);
  });

  it('says how long ago an alert started in the active locale and moves with the clock', () => {
    const start = '2026-10-04T12:00:00Z';
    const at = (minutes: number) => Date.parse(start) + minutes * 60_000;
    expect(formatAlertOverviewStartedAgo(start, at(0))).toBe('this minute');
    expect(formatAlertOverviewStartedAgo(start, at(10))).toBe('10 min. ago');
    expect(formatAlertOverviewStartedAgo(start, at(11))).toBe('11 min. ago');
    expect(formatAlertOverviewStartedAgo(start, at(180))).toBe('3 hr. ago');
    expect(formatAlertOverviewStartedAgo(start, at(3 * 24 * 60))).toBe('3 days ago');
    expect(formatAlertOverviewStartedAgo('not-a-date', at(5))).toBe('');
    expect(formatAlertOverviewStartedAgo('0001-01-01T00:00:00Z', at(5))).toBe('');
    setActiveLocale('de');
    expect(formatAlertOverviewStartedAgo(start, at(10))).toBe('vor 10 Min.');
    setActiveLocale(DEFAULT_LOCALE);
  });
});

describe('getAlertHistoryFocusNotice', () => {
  it('names the linked alert and says plainly when history no longer holds it', () => {
    expect(getAlertHistoryFocusNotice({ missing: false }).text).toBe('Showing one alert.');
    expect(
      getAlertHistoryFocusNotice({ alertTitle: 'CPU usage', resourceName: 'db-01', missing: false })
        .text,
    ).toBe('Showing CPU usage on db-01.');
    expect(getAlertHistoryFocusNotice({ missing: false, liveAlertsUnavailable: true }).text).toBe(
      'Active alert status is temporarily unavailable',
    );
    expect(getAlertHistoryFocusNotice({ alertTitle: 'CPU usage', missing: true })).toEqual({
      text: "That alert is no longer in Pulse's alert history.",
      clearLabel: 'Show all alerts',
    });
    expect(getAlertHistoryFocusNotice({ missing: true, severalOrganizations: true }).text).toMatch(
      /select that organization/,
    );
  });
});
