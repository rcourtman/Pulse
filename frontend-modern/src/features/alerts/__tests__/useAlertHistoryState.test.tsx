import { cleanup, renderHook, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertsAPI } from '@/api/alerts';
import { eventBus } from '@/stores/events';
import { setOrgID } from '@/utils/apiClient';

import { useAlertHistoryState } from '../useAlertHistoryState';

const mockRouterPathname = '/alerts/history';
const [mockRouterSearch, setMockRouterSearch] = createSignal('');

const setMockLocation = (search: string) => {
  setMockRouterSearch(search);
  if (typeof window !== 'undefined') {
    Object.defineProperty(window, 'location', {
      configurable: true,
      writable: true,
      value: {
        ...window.location,
        pathname: mockRouterPathname,
        search,
      },
    });
  }
};

const navigateSpy = vi.fn((path: string) => {
  const queryIndex = path.indexOf('?');
  setMockLocation(queryIndex >= 0 ? path.slice(queryIndex) : '');
});

vi.mock('@solidjs/router', () => ({
  useLocation: () => ({
    get pathname() {
      return mockRouterPathname;
    },
    get search() {
      return mockRouterSearch();
    },
  }),
  useNavigate: () => navigateSpy,
}));

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    addIncidentNote: vi.fn(),
    clearHistory: vi.fn(),
    getHistory: vi.fn(),
    getIncidentTimeline: vi.fn(),
    getIncidentsForResource: vi.fn(),
  },
}));

vi.mock('@/stores/events', () => ({
  eventBus: {
    on: vi.fn(() => vi.fn()),
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    error: vi.fn(),
    success: vi.fn(),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: vi.fn(),
  },
}));

afterEach(() => {
  setOrgID(null);
  cleanup();
});

describe('useAlertHistoryState', () => {
  beforeEach(() => {
    vi.mocked(AlertsAPI.getHistory).mockReset();
    vi.mocked(AlertsAPI.getIncidentsForResource).mockReset();
    vi.mocked(AlertsAPI.clearHistory).mockReset();
    vi.mocked(eventBus.on).mockClear();
    navigateSpy.mockClear();
    setMockLocation('');
    vi.stubGlobal(
      'confirm',
      vi.fn(() => true),
    );
    localStorage.clear();
  });

  type History = Awaited<ReturnType<typeof AlertsAPI.getHistory>>;
  const row = (id: string): History[number] =>
    ({
      id,
      type: 'cpu',
      level: 'warning',
      startTime: new Date(Date.now() - 60000).toISOString(),
      lastSeen: new Date().toISOString(),
      resourceId: `host-${id}`,
      resourceName: id,
      message: `Reading for ${id}`,
      acknowledged: false,
    }) as History[number];
  const deferred = <T,>() => {
    let resolve!: (value: T) => void;
    let reject!: (reason: Error) => void;
    const promise = new Promise<T>((yes, no) => {
      resolve = yes;
      reject = no;
    });
    return { promise, resolve, reject };
  };
  const mount = () =>
    renderHook(() =>
      useAlertHistoryState({
        activeAlerts: () => ({}),
        getResource: () => undefined,
        allResources: () => [],
      }),
    );
  const switchOrg = () => {
    const onSwitch = vi
      .mocked(eventBus.on)
      .mock.calls.find(([event]) => event === 'org_switched')![1];
    onSwitch('replacement');
  };

  // Notifications link to /alerts/history?alert=<id>: History narrows to that
  // alert's occurrences and opens the latest one's timeline.
  it('narrows History to a linked alert and opens its latest occurrence', async () => {
    setMockLocation('?alert=disk-1');
    const older = { ...row('disk-1'), startTime: new Date(Date.now() - 3_600_000).toISOString() };
    const newer = row('disk-1');
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([older, row('other'), newer]);
    const { result } = mount();
    await waitFor(() => expect(result.loading()).toBe(false));
    expect(result.focusedAlertId()).toBe('disk-1');
    expect(result.alertData().map(({ id }) => id)).toEqual(['disk-1', 'disk-1']);
    await waitFor(() => expect(result.focusRequest()?.alert.startTime).toBe(newer.startTime));
    expect(result.expandedIncidents().has(`disk-1::${newer.startTime}`)).toBe(true);
    expect(result.focusedAlertMissing()).toBe(false);

    result.clearFocusedAlert();
    expect(mockRouterSearch()).not.toContain('alert=');
    expect(result.alertData()).toHaveLength(3);
  });

  it('widens to all history once when the linked alert is older than the range', async () => {
    setMockLocation('?alert=old-1');
    vi.mocked(AlertsAPI.getHistory)
      .mockResolvedValueOnce([row('recent')])
      .mockResolvedValueOnce([row('recent'), row('old-1')]);
    const { result } = mount();
    await waitFor(() => expect(result.timeFilter()).toBe('all'));
    await waitFor(() => expect(result.alertData().map(({ id }) => id)).toEqual(['old-1']));
    expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(2);
    expect(mockRouterSearch()).toContain('alert=old-1');
    expect(result.focusedAlertMissing()).toBe(false);
  });

  it('waits to infer recovery when a notification links to an alert that is firing again', async () => {
    setMockLocation('?alert=live-1');
    const firing = row('live-1');
    const older = { ...firing, startTime: new Date(Date.now() - 3_600_000).toISOString() };
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([older, firing]);
    const [settled, setSettled] = createSignal(false);
    const { result } = renderHook(() =>
      useAlertHistoryState({
        activeAlerts: () => (settled() ? { [firing.id]: firing } : {}),
        activeAlertsSettled: settled,
        getResource: () => undefined,
        allResources: () => [],
      }),
    );
    await waitFor(() => expect(result.loading()).toBe(false));
    expect(result.alertData().map((item) => item.status)).toEqual(['unknown', 'unknown']);
    expect(result.countForSeverity('all')).toBeUndefined();
    expect(result.focusRequest()).toBeNull();
    expect(result.focusedAlertMissing()).toBe(false);

    setSettled(true);
    await waitFor(() => expect(result.focusRequest()?.alert.status).toBe('active'));
    expect(result.focusRequest()?.alert.startTime).toBe(firing.startTime);
    expect(result.countForSeverity('all')).toBe(2);
    expect(result.alertData()).toHaveLength(2);
    expect(result.alertData()).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ startTime: firing.startTime, status: 'active' }),
        expect.objectContaining({ startTime: older.startTime, status: 'resolved' }),
      ]),
    );
    expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(1);
  });

  // An alert in the live list may also be absent from the saved read.
  it('waits for the live alerts before widening or reporting a linked alert missing', async () => {
    setMockLocation('?alert=live-1');
    vi.mocked(AlertsAPI.getHistory).mockResolvedValue([row('recent')]);
    const [settled, setSettled] = createSignal(false);
    const [active, setActive] = createSignal<Record<string, History[number]>>({});
    const { result } = renderHook(() =>
      useAlertHistoryState({
        activeAlerts: active,
        getResource: () => undefined,
        allResources: () => [],
        activeAlertsSettled: settled,
      }),
    );
    await waitFor(() => expect(result.loading()).toBe(false));
    expect(result.timeFilter()).toBe('7d');
    expect(result.focusedAlertMissing()).toBe(false);

    setActive({ 'live-1': row('live-1') });
    setSettled(true);
    await waitFor(() => expect(result.focusRequest()?.alert.id).toBe('live-1'));
    expect(result.timeFilter()).toBe('7d');
    expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(1);
    expect(result.alertData().map(({ id }) => id)).toEqual(['live-1']);
  });

  it('shows a linked alert still firing even when it started before the range', async () => {
    setMockLocation('?alert=long-1');
    vi.mocked(AlertsAPI.getHistory).mockResolvedValue([row('recent')]);
    const longRunning = {
      ...row('long-1'),
      startTime: new Date(Date.now() - 10 * 24 * 3_600_000).toISOString(),
    };
    const { result } = renderHook(() =>
      useAlertHistoryState({
        activeAlerts: () => ({ 'long-1': longRunning }),
        getResource: () => undefined,
        allResources: () => [],
      }),
    );
    await waitFor(() => expect(result.focusRequest()?.alert.id).toBe('long-1'));
    expect(result.timeFilter()).toBe('7d');
    expect(result.alertData().map(({ id }) => id)).toEqual(['long-1']);
  });

  it('prefers an open acknowledged alert over older closed occurrences when linked', async () => {
    setMockLocation('?alert=ack-1');
    const openAck = {
      ...row('ack-1'),
      acknowledged: true,
      startTime: new Date(Date.now() - 20 * 60 * 1000).toISOString(),
    };
    const closedLater = {
      ...row('ack-1'),
      acknowledged: false,
      startTime: new Date(Date.now() - 10 * 60 * 1000).toISOString(),
    };
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([closedLater, openAck]);
    const { result } = renderHook(() =>
      useAlertHistoryState({
        activeAlerts: () => ({ [openAck.id]: openAck }),
        getResource: () => undefined,
        allResources: () => [],
      }),
    );
    await waitFor(() => expect(result.focusRequest()?.alert.startTime).toBe(openAck.startTime));
    expect(result.focusRequest()?.alert.status).toBe('acknowledged');
  });

  it('leaves a later range choice to the operator', async () => {
    setMockLocation('?alert=two-days');
    const twoDays = {
      ...row('two-days'),
      startTime: new Date(Date.now() - 2 * 24 * 3_600_000).toISOString(),
    };
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([twoDays]).mockResolvedValue([]);
    const { result } = mount();
    await waitFor(() => expect(result.focusRequest()?.alert.id).toBe('two-days'));
    result.setTimeFilter('24h');
    await waitFor(() => expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(result.loading()).toBe(false));
    expect(result.timeFilter()).toBe('24h');
  });

  it('hands the cards one drawer request and keeps the alert named for the notice', async () => {
    setMockLocation('?alert=disk-1');
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([row('disk-1')]);
    const { result } = mount();
    await waitFor(() => expect(result.focusRequest()?.alert.id).toBe('disk-1'));
    expect(result.takeFocusRequest()?.alert.id).toBe('disk-1');
    expect(result.focusRequest()).toBeNull();
    expect(result.takeFocusRequest()).toBeNull();
    expect(result.focusedAlert()?.id).toBe('disk-1');
    result.clearFocusedAlert();
    await waitFor(() => expect(result.focusedAlert()).toBeNull());
  });

  it('says when history no longer holds the linked alert', async () => {
    setMockLocation('?alert=gone');
    vi.mocked(AlertsAPI.getHistory).mockResolvedValue([row('recent')]);
    const { result } = mount();
    await waitFor(() => expect(result.focusedAlertMissing()).toBe(true));
    expect(result.timeFilter()).toBe('all');
    expect(result.alertData()).toEqual([]);
    expect(result.focusRequest()).toBeNull();
  });

  it('exposes initial failure and admits only one explicit current-range retry', async () => {
    vi.mocked(AlertsAPI.getHistory).mockRejectedValueOnce(new Error('Private provider body'));
    const retry = deferred<History>();
    vi.mocked(AlertsAPI.getHistory).mockReturnValueOnce(retry.promise);
    const { result } = mount();
    await waitFor(() => expect(result.historyLoadError()).toBe(true));
    expect(result.loading()).toBe(false);
    const pending = result.retryHistory();
    result.retryHistory();
    expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(2);
    expect(result.loading()).toBe(true);
    expect(result.historyLoadError()).toBe(true);
    retry.resolve([]);
    await pending;
    expect(result.historyLoadError()).toBe(false);
    expect(result.loading()).toBe(false);
    expect(result.alertData()).toEqual([]);
    expect(AlertsAPI.clearHistory).not.toHaveBeenCalled();
  });

  it('keeps same-range entries after a failed read without losing URL filters', async () => {
    setMockLocation('?period=30d&severity=warning&q=retained');
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([row('retained')]);
    const { result } = mount();
    await waitFor(() => expect(result.loading()).toBe(false));
    vi.mocked(AlertsAPI.getHistory).mockRejectedValueOnce(new Error('Unavailable'));
    await result.retryHistory();
    expect(result.historyLoadError()).toBe(true);
    expect(result.alertData().map(({ id }) => id)).toEqual(['retained']);
    expect(result.searchTerm()).toBe('retained');
    expect(result.severityFilter()).toBe('warning');
    expect(result.timeFilter()).toBe('30d');
    expect(navigateSpy).not.toHaveBeenCalled();
  });

  it('does not reuse saved rows after a different-range read fails; live alerts remain', async () => {
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([row('old-range')]);
    const live = row('live');
    const { result } = renderHook(() =>
      useAlertHistoryState({
        activeAlerts: () => ({ live }),
        getResource: () => undefined,
        allResources: () => [],
      }),
    );
    await waitFor(() => expect(result.loading()).toBe(false));
    vi.mocked(AlertsAPI.getHistory).mockRejectedValueOnce(new Error('Unavailable'));
    result.setTimeFilter('30d');
    await waitFor(() => expect(result.historyLoadError()).toBe(true));
    expect(result.alertHistory().map(({ id }) => id)).toEqual(['old-range']);
    expect(result.alertData().map(({ id }) => id)).toEqual(['live']);
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([row('new-range')]);
    await result.retryHistory();
    expect(result.alertData().map(({ id }) => id)).toEqual(
      expect.arrayContaining(['live', 'new-range']),
    );
    expect(result.historyLoadError()).toBe(false);
  });

  it.each(['obsolete-success', 'obsolete-failure'] as const)(
    'ignores %s after a newer range result',
    async (kind) => {
      const old = deferred<History>();
      vi.mocked(AlertsAPI.getHistory)
        .mockReturnValueOnce(old.promise)
        .mockResolvedValueOnce([row('latest')]);
      const { result } = mount();
      result.setTimeFilter('30d');
      await waitFor(() => expect(result.alertHistory()[0]?.id).toBe('latest'));
      if (kind === 'obsolete-success') old.resolve([row('obsolete')]);
      else old.reject(new Error('Obsolete failure'));
      await old.promise.catch(() => {});
      expect(result.alertHistory()[0]?.id).toBe('latest');
      expect(result.historyLoadError()).toBe(false);
      expect(result.loading()).toBe(false);
    },
  );

  it('invalidates old-context entries and errors when the organisation changes', async () => {
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([row('previous-org')]);
    const { result } = mount();
    await waitFor(() => expect(result.loading()).toBe(false));
    const oldRetry = deferred<History>();
    vi.mocked(AlertsAPI.getHistory)
      .mockReturnValueOnce(oldRetry.promise)
      .mockResolvedValueOnce([row('replacement-org')]);
    const pending = result.retryHistory();
    switchOrg();
    expect(result.alertHistory()).toEqual([]);
    await waitFor(() => expect(result.alertHistory()[0]?.id).toBe('replacement-org'));
    oldRetry.reject(new Error('Old org unavailable'));
    await pending;
    expect(result.historyLoadError()).toBe(false);
    expect(result.alertHistory()[0]?.id).toBe('replacement-org');
  });

  it.each([true, false])(
    'does not settle a retired-context clear (success=%s) into new history',
    async (success) => {
      vi.mocked(AlertsAPI.getHistory)
        .mockResolvedValueOnce([row('previous-org')])
        .mockResolvedValueOnce([row('replacement-org')]);
      const clear = deferred<Awaited<ReturnType<typeof AlertsAPI.clearHistory>>>();
      vi.mocked(AlertsAPI.clearHistory).mockReturnValueOnce(clear.promise);
      const { result } = mount();
      await waitFor(() => expect(result.loading()).toBe(false));
      const pending = result.clearAlertHistory();
      switchOrg();
      await waitFor(() => expect(result.alertHistory()[0]?.id).toBe('replacement-org'));
      if (success) clear.resolve(undefined as never);
      else clear.reject(new Error('Previous org unavailable'));
      await pending;
      expect(result.alertHistory()[0]?.id).toBe('replacement-org');
      expect(result.historyLoadError()).toBe(false);
    },
  );

  it('does not apply a late failure or dispatch another retry after disposal', async () => {
    const old = deferred<History>();
    vi.mocked(AlertsAPI.getHistory).mockReturnValueOnce(old.promise);
    const { result, cleanup: dispose } = mount();
    dispose();
    old.reject(new Error('Disposed read'));
    await old.promise.catch(() => {});
    result.retryHistory();
    expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(1);
    expect(result.historyLoadError()).toBe(false);
  });

  it('owns alert history fetch, filters, resource incidents, and clear behavior outside the render tab', async () => {
    const [activeAlerts] = createSignal({});
    const now = Date.now();
    const startTime = new Date(now - 30 * 60 * 1000).toISOString();
    const lastSeen = new Date(now - 10 * 60 * 1000).toISOString();

    vi.mocked(AlertsAPI.getHistory).mockResolvedValue([
      {
        id: 'alert-1',
        type: 'cpu',
        level: 'warning',
        startTime,
        lastSeen,
        resourceId: 'resource-1',
        resourceName: 'db-01',
        message: 'CPU high',
        acknowledged: false,
      },
    ] as any);
    vi.mocked(AlertsAPI.getIncidentsForResource).mockResolvedValue([
      {
        id: 'incident-1',
        alertType: 'CPU',
        level: 'warning',
        status: 'resolved',
        openedAt: startTime,
        closedAt: lastSeen,
        events: [],
      },
    ] as any);
    vi.mocked(AlertsAPI.clearHistory).mockResolvedValue(undefined as any);

    const { result } = renderHook(() =>
      useAlertHistoryState({
        activeAlerts,
        getResource: () => undefined,
        allResources: () => [],
      }),
    );

    await waitFor(() => expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(1));
    expect(result.alertData()).toHaveLength(1);
    expect(eventBus.on).toHaveBeenCalledWith('org_switched', expect.any(Function));

    await result.openResourceIncidentPanel('resource-1', 'db-01', 'row-1');

    expect(AlertsAPI.getIncidentsForResource).toHaveBeenCalledWith('resource-1', 10, {
      expectedOrgID: 'default',
    });
    expect(result.resourceIncidentPanel()).toEqual({
      resourceId: 'resource-1',
      resourceName: 'db-01',
      rowKey: 'row-1',
    });
    expect(result.resourceIncidents()['resource-1']).toHaveLength(1);

    // Re-opening from the same row closes the panel, the way the neighbouring
    // Timeline button toggles. A different row re-targets it instead.
    await result.openResourceIncidentPanel('resource-1', 'db-01', 'row-1');
    expect(result.resourceIncidentPanel()).toBeNull();

    await result.openResourceIncidentPanel('resource-1', 'db-01', 'row-2');
    expect(result.resourceIncidentPanel()?.rowKey).toBe('row-2');

    result.setTimeFilter('24h');
    await waitFor(() => expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(2));

    await result.clearAlertHistory();
    expect(AlertsAPI.clearHistory).toHaveBeenCalledTimes(1);
    expect(result.alertHistory()).toEqual([]);
  });

  it.each([true, false])(
    'handles a pending fetch when clearing history succeeds=%s',
    async (succeeds) => {
      type History = Awaited<ReturnType<typeof AlertsAPI.getHistory>>;
      let resolveHistory!: (value: History) => void;
      const pendingHistory = new Promise<History>((resolve) => {
        resolveHistory = resolve;
      });
      vi.mocked(AlertsAPI.getHistory).mockReturnValueOnce(pendingHistory);
      if (succeeds) {
        vi.mocked(AlertsAPI.clearHistory).mockResolvedValue(undefined as any);
      } else {
        vi.mocked(AlertsAPI.clearHistory).mockRejectedValue(new Error('Unavailable'));
      }
      const staleHistory = [
        {
          id: 'old-alert',
          type: 'cpu',
          level: 'warning',
          startTime: new Date().toISOString(),
          lastSeen: new Date().toISOString(),
          resourceId: 'resource-1',
          resourceName: 'db-01',
          message: 'CPU high',
          acknowledged: false,
        },
      ] as History;
      const { result } = renderHook(() =>
        useAlertHistoryState({
          activeAlerts: () => ({}),
          getResource: () => undefined,
          allResources: () => [],
        }),
      );
      await waitFor(() => expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(1));
      expect(result.loading()).toBe(true);

      await result.clearAlertHistory();
      resolveHistory(staleHistory);
      await pendingHistory;
      await waitFor(() => expect(result.loading()).toBe(false));
      expect(result.alertHistory()).toEqual(succeeds ? [] : staleHistory);

      // Successful clearing must not suppress subsequent range refreshes.
      vi.mocked(AlertsAPI.getHistory).mockResolvedValue(staleHistory);
      result.setTimeFilter('24h');
      await waitFor(() => expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(2));
      await waitFor(() => expect(result.alertHistory()).toEqual(staleHistory));
    },
  );

  it('tracks clearingHistory and ignores duplicate clearAlertHistory requests while in flight', async () => {
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([row('retained')]);
    const clear = deferred<Awaited<ReturnType<typeof AlertsAPI.clearHistory>>>();
    vi.mocked(AlertsAPI.clearHistory).mockReturnValueOnce(clear.promise);

    const { result } = mount();
    await waitFor(() => expect(result.loading()).toBe(false));
    expect(result.clearingHistory()).toBe(false);

    const first = result.clearAlertHistory();
    const second = result.clearAlertHistory();
    expect(result.clearingHistory()).toBe(true);
    expect(AlertsAPI.clearHistory).toHaveBeenCalledTimes(1);

    clear.resolve({ success: true });
    await Promise.all([first, second]);
    expect(result.clearingHistory()).toBe(false);
    expect(result.alertHistory()).toEqual([]);
  });

  it('counts each severity chip from the same predicate the list filters with', async () => {
    const [activeAlerts] = createSignal({});
    const now = Date.now();
    const startTime = new Date(now - 30 * 60 * 1000).toISOString();
    const makeEntry = (id: string, level: string, resourceName: string) => ({
      id,
      type: 'cpu',
      level,
      startTime,
      lastSeen: startTime,
      resourceId: `resource-${id}`,
      resourceName,
      message: 'CPU high',
      acknowledged: false,
    });
    vi.mocked(AlertsAPI.getHistory).mockResolvedValue([
      makeEntry('alert-1', 'critical', 'db-01'),
      makeEntry('alert-2', 'warning', 'db-01'),
      makeEntry('alert-3', 'warning', 'web-01'),
      makeEntry('alert-4', 'info', 'control-01'),
    ] as any);

    const { result } = renderHook(() =>
      useAlertHistoryState({
        activeAlerts,
        getResource: () => undefined,
        allResources: () => [],
      }),
    );

    await waitFor(() => expect(result.countForSeverity('all')).toBe(4));
    expect(result.countForSeverity('critical')).toBe(1);
    expect(result.countForSeverity('warning')).toBe(2);
    expect(result.countForSeverity('info')).toBe(1);

    // Counts ignore the selected severity (each chip shows what its own
    // selection would render) but follow the search term.
    result.setSeverityFilter('critical');
    expect(result.countForSeverity('warning')).toBe(2);
    result.setSearchTerm('db-01');
    expect(result.countForSeverity('warning')).toBe(1);
    expect(result.countForSeverity('all')).toBe(2);
    expect(result.loading()).toBe(false);
    expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(1);

    result.setTimeFilter('24h');
    expect(result.countForSeverity('all')).toBeUndefined();
    await waitFor(() => expect(result.countForSeverity('all')).toBe(2));
    expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(2);
  });

  it('restores the informational severity filter from the canonical URL', async () => {
    const [activeAlerts] = createSignal({});
    vi.mocked(AlertsAPI.getHistory).mockResolvedValue([] as any);
    setMockLocation('?severity=info');

    const { result } = renderHook(() =>
      useAlertHistoryState({
        activeAlerts,
        getResource: () => undefined,
        allResources: () => [],
      }),
    );

    await waitFor(() => expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(1));
    expect(result.severityFilter()).toBe('info');
  });

  it('clears search, period, and severity in one route write', async () => {
    const [activeAlerts] = createSignal({});
    vi.mocked(AlertsAPI.getHistory).mockResolvedValue([] as any);
    setMockLocation('?q=backup+failed&period=30d&severity=critical');

    const { result } = renderHook(() =>
      useAlertHistoryState({
        activeAlerts,
        getResource: () => undefined,
        allResources: () => [],
      }),
    );

    await waitFor(() => expect(AlertsAPI.getHistory).toHaveBeenCalledTimes(1));
    expect(result.activeFilterCount()).toBe(3);
    expect(result.searchTerm()).toBe('backup failed');
    expect(result.timeFilter()).toBe('30d');
    expect(result.severityFilter()).toBe('critical');

    navigateSpy.mockClear();
    result.clearFilters();

    expect(navigateSpy).toHaveBeenCalledTimes(1);
    expect(navigateSpy).toHaveBeenCalledWith('/alerts/history', { replace: true });
    expect(result.activeFilterCount()).toBe(0);
    expect(result.searchTerm()).toBe('');
    expect(result.timeFilter()).toBe('7d');
    expect(result.severityFilter()).toBe('all');
  });

  it('drops a picked chart bar when a search redraws the chart with other periods', async () => {
    setMockLocation('?period=all');
    const daysAgo = (days: number) => new Date(Date.now() - days * 86_400_000).toISOString();
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([
      { ...row('old'), startTime: daysAgo(80) },
      { ...row('recent'), startTime: daysAgo(2) },
    ]);
    const { result } = mount();
    await waitFor(() => expect(result.loading()).toBe(false));
    result.setSelectedBarIndex(0);
    expect(result.alertData().map(({ id }) => id)).toEqual(['old']);

    result.setSearchTerm('recent');
    expect(result.selectedBarIndex()).toBeNull();
    expect(result.alertData().map(({ id }) => id)).toEqual(['recent']);
  });

  it('keeps a picked chart bar when a search leaves the periods unchanged', async () => {
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([row('one'), row('two')]);
    const { result } = mount();
    await waitFor(() => expect(result.loading()).toBe(false));
    result.setSelectedBarIndex(result.alertTrends().buckets.length - 1);
    result.setSearchTerm('two');
    expect(result.selectedBarIndex()).toBe(result.alertTrends().buckets.length - 1);
    expect(result.alertData().map(({ id }) => id)).toEqual(['two']);
  });

  it('clears linked-alert focus state on org switch and re-evaluates in the replacement org', async () => {
    setMockLocation('?alert=disk-1');
    const orgAAlert = { ...row('disk-1'), resourceName: 'org-a-disk' };
    const orgBAlert = { ...row('disk-1'), resourceName: 'org-b-disk' };
    vi.mocked(AlertsAPI.getHistory)
      .mockResolvedValueOnce([orgAAlert])
      .mockResolvedValueOnce([orgBAlert]);

    const { result } = mount();
    await waitFor(() => expect(result.focusedAlert()?.resourceName).toBe('org-a-disk'));
    expect(result.takeFocusRequest()?.alert.resourceName).toBe('org-a-disk');

    switchOrg();
    expect(result.focusedAlert()).toBeNull();
    expect(result.focusRequest()).toBeNull();

    await waitFor(() => expect(result.focusedAlert()?.resourceName).toBe('org-b-disk'));
    expect(result.focusRequest()?.alert.resourceName).toBe('org-b-disk');
  });

  it('binds history reads and clearHistory to the active organization and clears stale bucket and timeline state', async () => {
    setOrgID('org-alpha');
    const historyRow = row('cleared-1');
    vi.mocked(AlertsAPI.getHistory).mockResolvedValueOnce([historyRow]);
    vi.mocked(AlertsAPI.getIncidentTimeline).mockResolvedValueOnce({
      id: 'inc-1',
      alertIdentifier: historyRow.id,
      alertType: 'cpu',
      level: 'warning',
      resourceId: historyRow.resourceId,
      resourceName: historyRow.resourceName,
      status: 'resolved',
      openedAt: historyRow.startTime,
      acknowledged: false,
      events: [],
    } as any);
    vi.mocked(AlertsAPI.clearHistory).mockResolvedValueOnce({ success: true });

    const { result } = mount();
    await waitFor(() => expect(result.loading()).toBe(false));
    expect(AlertsAPI.getHistory).toHaveBeenCalledWith(expect.any(Object), {
      expectedOrgID: 'org-alpha',
    });

    const rowKey = result.getIncidentRowKey(result.alertData()[0]);
    result.setSelectedBarIndex(result.alertTrends().buckets.length - 1);
    await result.toggleIncidentTimeline(rowKey, historyRow.id, historyRow.startTime);
    expect(result.selectedBarIndex()).not.toBeNull();
    expect(result.expandedIncidents().has(rowKey)).toBe(true);

    await result.clearAlertHistory();
    expect(AlertsAPI.clearHistory).toHaveBeenCalledWith({
      expectedOrgID: 'org-alpha',
      retry: false,
    });
    expect(result.alertHistory()).toEqual([]);
    expect(result.selectedBarIndex()).toBeNull();
    expect(result.expandedIncidents().size).toBe(0);
    expect(result.focusedAlert()).toBeNull();
  });
});
