import {
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@solidjs/testing-library';
import { createRoot, createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertsAPI } from '@/api/alerts';
import { NotificationsAPI } from '@/api/notifications';
import {
  getContainerUpdateBadgeTooltip,
  getContainerUpdateCheckedLine,
  getUpdateButtonTooltip,
} from '@/components/shared/containerUpdateBadgeModel';
import { useAlertsActivation } from '@/stores/alertsActivation';
import {
  getContainerUpdateState,
  markContainerUpdating,
  stopContainerUpdateCleanup,
} from '@/stores/containerUpdates';
import { eventBus } from '@/stores/events';
import type { AlertConfig } from '@/types/alerts';
import type { Alert, DockerContainerUpdateStatus } from '@/types/api';
import {
  getServerNow,
  observeServerClockSample,
  resetServerClockOffset,
} from '@/utils/relativeTimeClock';

import { AlertSnoozeAction, snoozePresetExpiry } from '../AlertSnoozeAction';
import {
  applyAlertHistoryWindow,
  buildAlertAxisTicks,
  buildAlertHistoryItems,
  buildAlertHistoryParams,
  buildAlertRangeSummary,
  buildAlertTrends,
  formatAlertHistoryDuration,
  getAlertHistoryRowCopy,
  groupAlertHistoryItems,
  resolveAlertHistoryRowDuration,
  type HistoryItem,
} from '../alertHistoryModel';
import { useAlertHistoryState } from '../useAlertHistoryState';
import type { AlertIncidentTimelineState } from '../useAlertIncidentTimelineState';
import type { AlertOverviewState } from '../useAlertOverviewState';
import { isAlertSnoozed, useAlertSnoozeState } from '../useAlertSnoozeState';
import { useNotificationDeliveryLog } from '../useNotificationDeliveryLog';

const [mockRouterSearch, setMockRouterSearch] = createSignal('?period=24h');

vi.mock('@solidjs/router', () => ({
  useLocation: () => ({
    pathname: '/alerts/history',
    get search() {
      return mockRouterSearch();
    },
  }),
  useNavigate: () => vi.fn(),
}));

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    getConfig: vi.fn(),
    getEvents: vi.fn(),
    getHistory: vi.fn(),
    snooze: vi.fn(),
    unsnooze: vi.fn(),
  },
}));

vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    getDeliveryLog: vi.fn(),
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: vi.fn(),
    error: vi.fn(),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: vi.fn(),
  },
}));

const SERVER_NOW = Date.parse('2026-12-15T18:49:12Z');
const ONE_HOUR_MS = 60 * 60 * 1000;

function syncSkewedBrowser(localNowMs: number) {
  vi.setSystemTime(localNowMs);
  observeServerClockSample(SERVER_NOW, {
    requestStartedAtMs: localNowMs - 40,
    responseReceivedAtMs: localNowMs,
  });
}

function makeAlert(overrides: Partial<Alert> = {}): Alert {
  return {
    id: 'cpu:vm/100',
    type: 'cpu',
    level: 'critical',
    resourceId: 'vm/100',
    resourceName: 'vm-100',
    message: 'CPU usage above 90%',
    startTime: new Date(SERVER_NOW - 15 * 60 * 1000).toISOString(),
    lastSeen: new Date(SERVER_NOW - 60 * 1000).toISOString(),
    value: 94,
    threshold: 90,
    acknowledged: false,
    ...overrides,
  } as Alert;
}

describe('alert and container-update server wall-clock anchoring', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    resetServerClockOffset();
    stopContainerUpdateCleanup({ clearStates: true });
    vi.clearAllMocks();
    setMockRouterSearch('?period=24h');
    eventBus.emit('org_switched', 'server-clock-test');
  });

  afterEach(() => {
    cleanup();
    stopContainerUpdateCleanup({ clearStates: true });
    resetServerClockOffset();
    vi.useRealTimers();
  });

  it('keeps Alert History queries, durations, frequency chart, windowing, axis Now, and groups anchored under -1h slow and +1h fast browser clocks', () => {
    const recentStart = new Date(SERVER_NOW - 15 * 60 * 1000).toISOString();
    const boundaryStart = new Date(SERVER_NOW - 23.5 * ONE_HOUR_MS).toISOString();

    for (const localNowMs of [SERVER_NOW - ONE_HOUR_MS, SERVER_NOW + ONE_HOUR_MS]) {
      resetServerClockOffset();
      syncSkewedBrowser(localNowMs);

      expect(buildAlertHistoryParams('24h')).toEqual({
        limit: 2000,
        startTime: new Date(getServerNow() - 24 * ONE_HOUR_MS).toISOString(),
      });
      expect(formatAlertHistoryDuration(recentStart)).toBe('15m');
      expect(
        resolveAlertHistoryRowDuration({
          status: 'active',
          startTime: recentStart,
          duration: '0m',
        }),
      ).toBe('15m');

      const activeAlert = makeAlert({
        startTime: recentStart,
        metricStatus: {
          phase: 'breaching',
          value: 94,
          trigger: 90,
          recovery: 85,
          unit: '%',
          observedAt: new Date(SERVER_NOW - 60 * 1000).toISOString(),
        },
      });
      const boundaryAlert = makeAlert({
        id: 'mem:vm/200',
        resourceId: 'vm/200',
        resourceName: 'vm-200',
        level: 'warning',
        startTime: boundaryStart,
        lastSeen: new Date(SERVER_NOW - 23 * ONE_HOUR_MS).toISOString(),
      });

      const items = buildAlertHistoryItems({
        activeAlerts: { [activeAlert.id]: activeAlert },
        alertHistory: [boundaryAlert],
        getResource: () => undefined,
        allResources: [],
      });
      const activeItem = items.find((item) => item.id === activeAlert.id)!;
      expect(activeItem.duration).toBe('15m');
      expect(getAlertHistoryRowCopy(activeItem).text).toContain('94%');
      expect(getAlertHistoryRowCopy(activeItem).text).not.toContain('Last reading');

      const trends = buildAlertTrends(items, '24h');
      expect(trends.buckets.reduce((sum, count) => sum + count, 0)).toBe(2);
      expect(trends.buckets[trends.buckets.length - 1]).toBe(1);
      expect(trends.buckets[0]).toBe(1);

      const windowed = applyAlertHistoryWindow({
        filteredItems: items,
        timeFilter: '24h',
        selectedBarIndex: null,
        trends,
      });
      expect(windowed.map((item) => item.id)).toEqual([activeAlert.id, boundaryAlert.id]);

      const summary = buildAlertRangeSummary(trends, 'en-GB');
      expect(summary?.endLabel).toBe('Now');
      const ticks = buildAlertAxisTicks(trends, 'en-GB');
      expect(ticks[ticks.length - 1]?.label).toBe('Now');
    }

    // Near midnight server time (23:30Z) with a +1h fast browser clock (00:30Z next day),
    // groupAlertHistoryItems still labels the server's current day as "Today".
    resetServerClockOffset();
    const serverLateNight = Date.parse('2026-12-15T23:30:00Z');
    const localNextDay = serverLateNight + ONE_HOUR_MS;
    vi.setSystemTime(localNextDay);
    observeServerClockSample(serverLateNight, {
      requestStartedAtMs: localNextDay - 20,
      responseReceivedAtMs: localNextDay,
    });
    const groups = groupAlertHistoryItems([
      {
        id: 'night-1',
        source: 'alert',
        status: 'resolved',
        startTime: new Date(serverLateNight - 5 * 60 * 1000).toISOString(),
        duration: '5m',
        resourceName: 'vm-100',
        resourceType: 'VM',
        severity: 'warning',
        title: 'CPU',
      } as HistoryItem,
    ]);
    expect(groups[0]?.label).toMatch(/^Today \(/);
  });

  it('re-evaluates useAlertHistoryState memos and refetches bounded ranges once server clock offset updates', async () => {
    const localFast = SERVER_NOW + ONE_HOUR_MS;
    vi.setSystemTime(localFast);

    const recentAlert = makeAlert({
      id: 'recent-alert',
      startTime: new Date(SERVER_NOW - 15 * 60 * 1000).toISOString(),
    });
    const boundaryAlert = makeAlert({
      id: 'boundary-alert',
      startTime: new Date(SERVER_NOW - 23.5 * ONE_HOUR_MS).toISOString(),
      lastSeen: new Date(SERVER_NOW - 23 * ONE_HOUR_MS).toISOString(),
    });

    vi.mocked(AlertsAPI.getHistory).mockResolvedValue([boundaryAlert]);

    const { result } = renderHook(() =>
      useAlertHistoryState({
        activeAlerts: () => ({ [recentAlert.id]: recentAlert }),
        getResource: () => undefined,
        allResources: () => [],
      }),
    );

    await waitFor(() => expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(1));
    // Before server clock sync, the +1h fast browser dropped the 23.5h-old alert.
    expect(result.alertData().map((item) => item.id)).toEqual(['recent-alert']);

    // Once HTTP Date / WS pong supplies server wall time, memos and bounded fetch self-correct.
    observeServerClockSample(SERVER_NOW, {
      requestStartedAtMs: localFast - 20,
      responseReceivedAtMs: localFast,
    });

    await waitFor(() => expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(2));
    expect(result.alertData().map((item) => item.id)).toEqual(['recent-alert', 'boundary-alert']);
    expect(result.alertTrends().buckets[result.alertTrends().buckets.length - 1]).toBe(1);
    expect(result.rangeSummary()?.endLabel).toBe('Now');
  });

  it('anchors isAlertSnoozed, optimistic snooze timestamps, and AlertSnoozeAction preset expiry to server wall time', async () => {
    const localSlow = SERVER_NOW - ONE_HOUR_MS;
    syncSkewedBrowser(localSlow);

    const oneHourExpiry = snoozePresetExpiry('oneHour');
    expect(oneHourExpiry.getTime()).toBe(getServerNow() + ONE_HOUR_MS);

    // An alert snoozed until 30m after server time is active under server time,
    // while one that expired 30m before server time is NOT snoozed even though
    // the -1h slow browser clock is still before its expiresAt.
    const activeSnoozed = makeAlert({
      operationalRecord: {
        id: 'alert:cpu:vm/100',
        canonicalSpecId: 'cpu',
        subjectResourceId: 'vm/100',
        state: 'suppressed',
        severity: 'critical',
        firstObservedAt: new Date(SERVER_NOW - ONE_HOUR_MS).toISOString(),
        lastObservedAt: new Date(SERVER_NOW - 60_000).toISOString(),
        stateChangedAt: new Date(SERVER_NOW - 60_000).toISOString(),
        evidenceIds: [],
        causeKey: 'cpu:vm/100',
        relatedResourceIds: [],
        suppression: {
          at: new Date(SERVER_NOW - 60_000).toISOString(),
          by: 'admin',
          reason: 'user_snooze',
          expiresAt: new Date(SERVER_NOW + 30 * 60 * 1000).toISOString(),
        },
      },
    });
    const expiredSnooze = {
      ...activeSnoozed,
      operationalRecord: {
        ...activeSnoozed.operationalRecord!,
        suppression: {
          ...activeSnoozed.operationalRecord!.suppression!,
          expiresAt: new Date(SERVER_NOW - 30 * 60 * 1000).toISOString(),
        },
      },
    };
    expect(isAlertSnoozed(activeSnoozed)).toBe(true);
    expect(isAlertSnoozed(expiredSnooze)).toBe(false);

    // Optimistic snooze stamps stateChangedAt and suppression.at with server wall time.
    const [alerts] = createSignal([makeAlert()]);
    const updateAlert = vi.fn();
    vi.mocked(AlertsAPI.snooze).mockResolvedValue({
      success: true,
      snoozedUntil: oneHourExpiry.toISOString(),
    });
    const { result } = renderHook(() => useAlertSnoozeState({ alerts, updateAlert }));
    await result.handleSnooze(alerts()[0], oneHourExpiry);
    expect(result.effectiveAlerts()[0].operationalRecord?.stateChangedAt).toBe(
      new Date(getServerNow()).toISOString(),
    );

    // Clicking "For 1 hour" submits serverNow + 1h rather than localSlow + 1h (= serverNow).
    const handleSnooze = renderSnooze();
    fireEvent.click(screen.getByRole('button', { name: 'Snooze' }));
    const dialog = screen.getByRole('dialog', { name: 'Snooze this alert' });
    fireEvent.click(within(dialog).getByRole('button', { name: /^For 1 hour\b/ }));

    await waitFor(() => expect(handleSnooze).toHaveBeenCalledOnce());
    const submittedUntil = handleSnooze.mock.calls[0][1] as Date;
    expect(submittedUntil.getTime()).toBe(getServerNow() + ONE_HOUR_MS);
  });

  function renderSnooze() {
    const handleSnooze = vi.fn().mockResolvedValue(undefined);
    const overviewState = {
      snoozeProcessingAlerts: () => new Set<string>(),
      processingAlerts: () => new Set<string>(),
      handleSnooze,
      handleUnsnooze: vi.fn(),
    } as unknown as AlertOverviewState;
    const timelineState = {
      expandedIncidents: () => new Set<string>(),
      loadIncidentTimeline: vi.fn(),
    } as unknown as AlertIncidentTimelineState;

    render(() => (
      <AlertSnoozeAction alert={makeAlert()} state={overviewState} timelineState={timelineState} />
    ));

    return handleSnooze;
  }

  it('keeps the displayed morning when midnight passes before the next clock tick', async () => {
    vi.setSystemTime(new Date(2026, 11, 27, 23, 59, 58));
    const handleSnooze = renderSnooze();
    fireEvent.click(screen.getByRole('button', { name: 'Snooze' }));
    const morning = screen.getByRole('button', { name: /^Until tomorrow/ });

    vi.setSystemTime(new Date(2026, 11, 28, 0, 0, 2));
    fireEvent.click(morning);
    await waitFor(() =>
      expect(handleSnooze).toHaveBeenCalledWith(expect.anything(), new Date(2026, 11, 28, 9)),
    );
  });

  it('anchors held notification events window and observation window expiry to server wall time', async () => {
    const localFast = SERVER_NOW + ONE_HOUR_MS;
    syncSkewedBrowser(localFast);

    vi.mocked(NotificationsAPI.getDeliveryLog).mockResolvedValue({
      entries: [],
      windowDays: 30,
      completedRetentionDays: 7,
      deadLetterRetentionDays: 30,
    });
    vi.mocked(AlertsAPI.getEvents).mockResolvedValue([]);

    await createRoot(async (dispose) => {
      const logState = useNotificationDeliveryLog();
      await logState.loadDeliveryLog();
      expect(AlertsAPI.getEvents).toHaveBeenCalledWith(
        expect.objectContaining({
          since: new Date(getServerNow() - 7 * 24 * ONE_HOUR_MS).toISOString(),
        }),
        undefined,
      );
      dispose();
    });

    // Observation window ends 30m after server time (already past on the +1h fast local clock).
    vi.mocked(AlertsAPI.getConfig).mockResolvedValue({
      enabled: true,
      activationState: 'pending_review',
      activationTime: new Date(SERVER_NOW - 30 * 60 * 1000).toISOString(),
      observationWindowHours: 1,
    } as AlertConfig);

    const store = useAlertsActivation();
    await store.refreshConfig();
    expect(store.isPastObservationWindow()).toBe(false);
  });

  it('anchors container update check ages and in-flight update elapsed timers to server wall time', () => {
    const localFast = SERVER_NOW + ONE_HOUR_MS;
    syncSkewedBrowser(localFast);

    const updateStatus: DockerContainerUpdateStatus = {
      updateAvailable: true,
      currentDigest: 'sha256:0123456789abcdef',
      latestDigest: 'sha256:fedcba9876543210',
      lastChecked: SERVER_NOW - 5 * 60 * 1000,
    };

    expect(getContainerUpdateCheckedLine(updateStatus)).toBe('Checked 5 mins ago');
    expect(getContainerUpdateBadgeTooltip(updateStatus)).toContain('Checked 5 mins ago');
    expect(getUpdateButtonTooltip({ state: 'idle', updateStatus })).toContain('Checked 5 mins ago');

    // In-flight update startedAt uses getServerNow() so elapsed matches server clock without ±3600s skew.
    markContainerUpdating('agent-1', 'ctr-1', 'cmd-1');
    const entry = getContainerUpdateState('agent-1', 'ctr-1');
    expect(entry?.startedAt).toBe(getServerNow());
    vi.advanceTimersByTime(12_000);
    expect(
      getUpdateButtonTooltip({
        state: 'updating',
        storeState: { startedAt: entry!.startedAt, message: 'Pulling image...' },
      }),
    ).toBe('Pulling image... (12s)');
  });
});
