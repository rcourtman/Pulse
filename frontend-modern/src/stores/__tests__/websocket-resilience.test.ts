import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createEffect, createRoot } from 'solid-js';
import type { Alert } from '@/types/api';
import { resetServerClockOffset } from '@/utils/relativeTimeClock';

// Mirrors MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES in the store under test.
const MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES = 32 * 1024 * 1024;

const notificationMocks = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  info: vi.fn(),
  warning: vi.fn(),
}));
const apiFetchJSONMock = vi.hoisted(() => vi.fn());

vi.mock('@/stores/notifications', () => ({
  notificationStore: notificationMocks,
}));
vi.mock('@/utils/apiClient', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/utils/apiClient')>();
  return {
    ...actual,
    apiFetchJSON: (...args: unknown[]) => apiFetchJSONMock(...args),
  };
});

interface MockWebSocketInstance {
  url: string;
  readyState: number;
  send: ReturnType<typeof vi.fn>;
  close: ReturnType<typeof vi.fn>;
  onopen: ((event: Event) => void) | null;
  onmessage: ((event: MessageEvent) => void) | null;
  onclose: ((event: CloseEvent) => void) | null;
  onerror: ((event: Event) => void) | null;
}

let currentInstance: MockWebSocketInstance | null = null;
const instances: MockWebSocketInstance[] = [];
let autoOpenSockets = true;

class MockWebSocketClass implements MockWebSocketInstance {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSING = 2;
  static CLOSED = 3;

  url: string;
  readyState: number;
  send = vi.fn();
  close = vi.fn();
  onopen: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent) => void) | null = null;
  onclose: ((event: CloseEvent) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;

  constructor(url: string) {
    this.url = url;
    this.readyState = autoOpenSockets ? MockWebSocketClass.OPEN : MockWebSocketClass.CONNECTING;

    instances.push(this);
    currentInstance = this; // eslint-disable-line @typescript-eslint/no-this-alias -- test mock needs instance capture

    if (autoOpenSockets) {
      setTimeout(() => {
        this.readyState = MockWebSocketClass.OPEN;
        this.onopen?.({} as Event);
      }, 0);
    }
  }
}

const installWebSocketMock = () => {
  vi.stubGlobal('WebSocket', MockWebSocketClass);
};

const flushMicrotasks = async (turns = 6) => {
  for (let i = 0; i < turns; i += 1) {
    await Promise.resolve();
  }
};

const createStoreHarness = async () => {
  const { createWebSocketStore } = await import('@/stores/websocket');
  let dispose = () => {};
  const store = createRoot((d) => {
    dispose = d;
    return createWebSocketStore('ws://localhost/ws');
  });
  return { store, dispose };
};

const withdrawalAlert: Alert = {
  id: 'agent:retained-host-cpu',
  type: 'cpu',
  level: 'critical',
  resourceId: 'agent:retained-host',
  resourceName: 'retained-host',
  node: 'retained-host',
  instance: 'retained-host',
  message: 'Last-known CPU above threshold',
  value: 96,
  threshold: 90,
  startTime: '2026-05-14T07:59:00Z',
  acknowledged: false,
};

describe('websocket store resilience', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.resetModules();
    autoOpenSockets = true;
    currentInstance = null;
    instances.length = 0;
    vi.setSystemTime(new Date('2026-05-14T08:00:00.000Z'));
    notificationMocks.success.mockClear();
    notificationMocks.warning.mockClear();
    apiFetchJSONMock.mockReset();
    installWebSocketMock();
  });

  afterEach(() => {
    vi.clearAllTimers();
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('keeps saved authority and stops recovery after organisation withdrawal4403', async () => {
    sessionStorage.setItem(
      'pulse_auth',
      JSON.stringify({ type: 'token', value: 'synthetic-saved-authority' }),
    );
    sessionStorage.setItem('pulse_auth_user', 'synthetic-saved-user');
    sessionStorage.setItem('pulse_org_id', 'acme');
    localStorage.removeItem('just_logged_out');
    const before = { ...sessionStorage };
    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(0);
      currentInstance!.onmessage?.({
        data: JSON.stringify({
          type: 'initialState',
          data: {
            activeAlerts: [],
            resources: [],
            lastUpdate: Date.now(),
          },
        }),
      } as MessageEvent);
      const reads = apiFetchJSONMock.mock.calls.length;
      currentInstance!.onclose?.({ code: 4403, reason: 'Organization access ended' } as CloseEvent);
      vi.advanceTimersByTime(60000);
      await flushMicrotasks();
      expect(store.connected()).toBe(false);
      expect(store.reconnecting()).toBe(false);
      expect(instances).toHaveLength(1);
      expect(apiFetchJSONMock).toHaveBeenCalledTimes(reads);
      expect(await store.refreshActiveAlerts()).toBe(false);
      expect({ ...sessionStorage }).toEqual(before);
      expect(localStorage.getItem('just_logged_out')).toBeNull();
      expect(notificationMocks.warning).toHaveBeenCalledWith(
        'Access to this organization ended. Select another organization or reload after access is restored.',
        10000,
      );
      store.reconnect();
      expect(instances).toHaveLength(2);
    } finally {
      dispose();
      sessionStorage.clear();
    }
  });

  it.each(['empty', 'nonempty'] as const)(
    'withdrawal recovery: keeps a cold read unavailable after a late %s response',
    async (response) => {
      let resolveRecovery!: (alerts: Alert[]) => void;
      apiFetchJSONMock.mockReturnValueOnce(
        new Promise<Alert[]>((resolve) => {
          resolveRecovery = resolve;
        }),
      );
      const { store, dispose } = await createStoreHarness();
      try {
        vi.advanceTimersByTime(1);
        const recovery = store.refreshActiveAlerts();
        expect(apiFetchJSONMock).toHaveBeenCalledExactlyOnceWith('/api/alerts/active');
        expect(store.activeAlertsHydrationStatus()).toBe('pending');

        currentInstance!.readyState = MockWebSocketClass.CLOSED;
        currentInstance!.onclose?.({
          code: 4403,
          reason: 'Organization access ended',
        } as CloseEvent);
        expect(store.activeAlertsHydrationStatus()).toBe('unavailable');

        resolveRecovery(response === 'empty' ? [] : [withdrawalAlert]);
        await expect(recovery).resolves.toBe(false);
        expect(store.activeAlertsHydrationStatus()).toBe('unavailable');
        expect(Object.keys(store.activeAlerts)).toEqual([]);
        expect(store.state.activeAlerts).toEqual([]);
        expect(store.resourceSnapshotReceived()).toBe(false);
        vi.advanceTimersByTime(60_000);
        await flushMicrotasks();
        await expect(store.refreshActiveAlerts()).resolves.toBe(false);
        expect(apiFetchJSONMock).toHaveBeenCalledTimes(1);
        expect(instances).toHaveLength(1);
        expect(store.connected()).toBe(false);
        expect(store.reconnecting()).toBe(false);
      } finally {
        dispose();
      }
    },
  );

  it('withdrawal recovery: preserves nonempty last-known alerts instead of accepting a late empty list', async () => {
    let resolveRecovery!: (alerts: Alert[]) => void;
    apiFetchJSONMock.mockReturnValueOnce(
      new Promise<Alert[]>((resolve) => {
        resolveRecovery = resolve;
      }),
    );
    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const snapshotTime = Date.now();
      currentInstance!.onmessage?.({
        data: JSON.stringify({
          type: 'initialState',
          data: {
            resources: [{ id: 'agent:retained-host', type: 'agent', name: 'retained-host' }],
            activeAlerts: [withdrawalAlert],
            recentlyResolved: [],
            lastUpdate: snapshotTime,
          },
        }),
      } as MessageEvent);
      expect(store.activeAlerts[withdrawalAlert.id]).toMatchObject(withdrawalAlert);
      const recovery = store.refreshActiveAlerts();
      expect(apiFetchJSONMock).toHaveBeenCalledExactlyOnceWith('/api/alerts/active');

      currentInstance!.readyState = MockWebSocketClass.CLOSED;
      currentInstance!.onclose?.({ code: 4403, reason: 'Organization access ended' } as CloseEvent);
      resolveRecovery([]);
      await expect(recovery).resolves.toBe(false);

      expect(store.connected()).toBe(false);
      expect(store.reconnecting()).toBe(false);
      expect(store.initialDataReceived()).toBe(false);
      expect(store.resourceSnapshotReceived()).toBe(true);
      expect(store.activeAlertsHydrationStatus()).toBe('ready');
      expect(Object.keys(store.activeAlerts)).toEqual([withdrawalAlert.id]);
      expect(store.activeAlerts[withdrawalAlert.id]).toMatchObject(withdrawalAlert);
      expect(store.state.activeAlerts).toEqual([withdrawalAlert]);
      expect(store.state.resources.map((resource) => resource.id)).toEqual(['agent:retained-host']);
      expect(store.state.lastUpdate).toBe(snapshotTime);
      await expect(store.refreshActiveAlerts()).resolves.toBe(false);
      expect(apiFetchJSONMock).toHaveBeenCalledTimes(1);
    } finally {
      dispose();
    }
  });

  it('withdrawal recovery: lets deliberate reconnect recover independently of the withdrawn pending read', async () => {
    let resolveObsolete!: (alerts: Alert[]) => void;
    let resolveCurrent!: (alerts: Alert[]) => void;
    apiFetchJSONMock
      .mockReturnValueOnce(
        new Promise<Alert[]>((resolve) => {
          resolveObsolete = resolve;
        }),
      )
      .mockReturnValueOnce(
        new Promise<Alert[]>((resolve) => {
          resolveCurrent = resolve;
        }),
      );
    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const withdrawnSocket = currentInstance!;
      const obsolete = store.refreshActiveAlerts();
      expect(apiFetchJSONMock).toHaveBeenCalledTimes(1);
      withdrawnSocket.readyState = MockWebSocketClass.CLOSED;
      withdrawnSocket.onclose?.({ code: 4403, reason: 'Organization access ended' } as CloseEvent);
      expect(store.activeAlertsHydrationStatus()).toBe('unavailable');

      store.reconnect();
      vi.advanceTimersByTime(1);
      expect(instances).toHaveLength(2);
      const current = store.refreshActiveAlerts();
      expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);
      expect(current).not.toBe(obsolete);
      expect(store.activeAlertsHydrationStatus()).toBe('pending');

      const currentAlert = {
        ...withdrawalAlert,
        value: 98,
        message: 'Current recovery after reconnect',
      };
      resolveCurrent([currentAlert]);
      await expect(current).resolves.toBe(true);
      expect(store.activeAlertsHydrationStatus()).toBe('ready');
      expect(store.state.activeAlerts).toEqual([currentAlert]);
      // The older promise must not overwrite even the same alert ID, and an
      // obsolete socket callback must not withdraw the replacement connection.
      resolveObsolete([withdrawalAlert]);
      await expect(obsolete).resolves.toBe(false);
      withdrawnSocket.onclose?.({ code: 4403, reason: 'Late old close' } as CloseEvent);
      expect(store.connected()).toBe(true);
      expect(store.reconnecting()).toBe(false);
      expect(store.activeAlerts[withdrawalAlert.id]).toMatchObject(currentAlert);
      expect(store.state.activeAlerts).toEqual([currentAlert]);
      expect(notificationMocks.warning).toHaveBeenCalledTimes(1);
      expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);
    } finally {
      dispose();
      resolveObsolete([]);
      resolveCurrent([]);
      await flushMicrotasks();
    }
  });

  it('still forces Login after actual authentication withdrawal1008', async () => {
    localStorage.removeItem('just_logged_out');
    const { dispose } = await createStoreHarness();
    try {
      currentInstance!.onclose?.({ code: 1008, reason: 'Monitoring access ended' } as CloseEvent);
      expect(localStorage.getItem('just_logged_out')).toBe('true');
      vi.advanceTimersByTime(60000);
      expect(instances).toHaveLength(1);
    } finally {
      dispose();
      localStorage.removeItem('just_logged_out');
    }
  });

  it('uses exponential reconnect backoff with deterministic jitter', async () => {
    autoOpenSockets = false;
    vi.spyOn(Math, 'random').mockReturnValue(0.5);

    const { dispose } = await createStoreHarness();
    try {
      const first = currentInstance;
      expect(first).not.toBeNull();
      first!.onclose?.({ code: 1006, reason: '' } as CloseEvent);

      vi.advanceTimersByTime(999);
      expect(instances).toHaveLength(1);
      vi.advanceTimersByTime(1);
      expect(instances).toHaveLength(2);

      const second = currentInstance;
      expect(second).not.toBeNull();
      second!.onclose?.({ code: 1006, reason: '' } as CloseEvent);

      vi.advanceTimersByTime(1999);
      expect(instances).toHaveLength(2);
      vi.advanceTimersByTime(1);
      expect(instances).toHaveLength(3);
    } finally {
      dispose();
    }
  });

  it('does not reconnect after cleanup', async () => {
    const { dispose } = await createStoreHarness();
    expect(currentInstance).not.toBeNull();

    dispose();
    currentInstance!.onclose?.({ code: 1006, reason: '' } as CloseEvent);
    vi.advanceTimersByTime(60000);

    expect(instances).toHaveLength(1);
  });

  it('forces reconnect on heartbeat timeout when server is silent', async () => {
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1); // run onopen tick
      expect(currentInstance).not.toBeNull();

      vi.advanceTimersByTime(90000);
      expect(currentInstance!.close).toHaveBeenCalledWith(4000, 'Heartbeat timeout');
    } finally {
      dispose();
    }
  });

  it('recovers after a heartbeat close without letting retired callbacks disconnect the new socket', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0.5);
    apiFetchJSONMock.mockResolvedValue([]);
    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const silentSocket = currentInstance!;
      expect(store.connected()).toBe(true);

      vi.advanceTimersByTime(90_000);
      expect(silentSocket.close).toHaveBeenCalledWith(4000, 'Heartbeat timeout');
      // Model the browser completing the close handshake; the mock does not
      // emit close events automatically.
      silentSocket.readyState = MockWebSocketClass.CLOSED;
      silentSocket.onclose?.({ code: 4000, reason: 'Heartbeat timeout' } as CloseEvent);
      expect(store.connected()).toBe(false);
      expect(store.reconnecting()).toBe(true);

      vi.advanceTimersByTime(1_001);
      expect(instances).toHaveLength(2);
      expect(store.connected()).toBe(true);
      expect(store.reconnecting()).toBe(false);

      silentSocket.onclose?.({ code: 1006, reason: '' } as CloseEvent);
      expect(store.connected()).toBe(true);
      expect(store.reconnecting()).toBe(false);
      vi.advanceTimersByTime(2_000);
      expect(instances).toHaveLength(2);
    } finally {
      dispose();
    }
  });

  it('replaces a socket that does not answer after the page wakes', async () => {
    apiFetchJSONMock.mockResolvedValue([]);
    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const deadSocket = currentInstance!;
      deadSocket.onmessage?.({
        data: JSON.stringify({ type: 'initialState', data: { resources: [], activeAlerts: [] } }),
      } as MessageEvent);
      vi.advanceTimersByTime(20_000);
      document.dispatchEvent(new Event('visibilitychange'));
      window.dispatchEvent(new Event('online'));
      expect(deadSocket.send).toHaveBeenCalledTimes(1);

      vi.advanceTimersByTime(3_999);
      expect(instances).toHaveLength(1);
      vi.advanceTimersByTime(1);
      expect(instances).toHaveLength(2);
      expect(store.connected()).toBe(false);
      expect(store.reconnecting()).toBe(true);
      vi.advanceTimersByTime(1);
      expect(store.connected()).toBe(true);
    } finally {
      dispose();
    }
  });

  it('keeps a socket that answers after the page wakes, and does not ask a busy one', async () => {
    apiFetchJSONMock.mockResolvedValue([]);
    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const socket = currentInstance!;
      socket.onmessage?.({
        data: JSON.stringify({ type: 'initialState', data: { resources: [], activeAlerts: [] } }),
      } as MessageEvent);
      vi.advanceTimersByTime(5_000);
      window.dispatchEvent(new Event('pageshow'));
      expect(socket.send).not.toHaveBeenCalled();

      vi.advanceTimersByTime(10_000);
      window.dispatchEvent(new Event('pageshow'));
      expect(socket.send).toHaveBeenCalledTimes(1);
      socket.onmessage?.({
        data: JSON.stringify({ type: 'pong', data: { timestamp: Date.now() } }),
      } as MessageEvent);
      vi.advanceTimersByTime(5_000);
      expect(instances).toHaveLength(1);
      expect(store.connected()).toBe(true);
    } finally {
      dispose();
    }
  });

  it('leaves a first snapshot that is still downloading alone when the page wakes', async () => {
    apiFetchJSONMock.mockResolvedValue([]);
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      currentInstance!.onmessage?.({ data: JSON.stringify({ type: 'welcome' }) } as MessageEvent);
      vi.advanceTimersByTime(20_000);
      window.dispatchEvent(new Event('online'));
      vi.advanceTimersByTime(5_000);
      expect(instances).toHaveLength(1);
    } finally {
      dispose();
    }
  });

  it.each([
    { code: 4403, later: 1 },
    { code: 1006, later: 2 },
  ])('lets a close during the wake check decide what happens next ($code)', async (row) => {
    vi.spyOn(Math, 'random').mockReturnValue(0.5);
    apiFetchJSONMock.mockResolvedValue([]);
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const socket = currentInstance!;
      socket.onmessage?.({
        data: JSON.stringify({ type: 'initialState', data: { resources: [], activeAlerts: [] } }),
      } as MessageEvent);
      vi.advanceTimersByTime(20_000);
      window.dispatchEvent(new Event('online'));
      vi.advanceTimersByTime(3_500);
      socket.readyState = MockWebSocketClass.CLOSED;
      socket.onclose?.({ code: row.code, reason: '' } as CloseEvent);
      vi.advanceTimersByTime(20_000);
      expect(instances).toHaveLength(row.later);
    } finally {
      dispose();
    }
  });

  it('replaces a socket stuck closing when the page wakes', async () => {
    apiFetchJSONMock.mockResolvedValue([]);
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      currentInstance!.readyState = MockWebSocketClass.CLOSING;
      window.dispatchEvent(new Event('online'));
      expect(instances).toHaveLength(2);
    } finally {
      dispose();
    }
  });

  it('skips the reconnect wait when the network returns, but not after cleanup', async () => {
    apiFetchJSONMock.mockResolvedValue([]);
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      currentInstance!.onclose?.({ code: 1006, reason: '' } as CloseEvent);
      expect(instances).toHaveLength(1);
      window.dispatchEvent(new Event('online'));
      expect(instances).toHaveLength(2);
      vi.advanceTimersByTime(10_000);
      expect(instances).toHaveLength(2);
    } finally {
      dispose();
    }
    window.dispatchEvent(new Event('online'));
    expect(instances).toHaveLength(2);
  });

  it('does not let malformed messages postpone detection of a silent server', async () => {
    apiFetchJSONMock.mockResolvedValue([]);
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const socket = currentInstance!;
      vi.advanceTimersByTime(89_000);
      socket.onmessage?.({ data: '{invalid JSON' } as MessageEvent);
      socket.onmessage?.({ data: new Blob(['pong']) } as MessageEvent);
      vi.advanceTimersByTime(1_000);
      expect(socket.close).toHaveBeenCalledWith(4000, 'Heartbeat timeout');
    } finally {
      dispose();
    }
  });

  it('keeps the websocket open when server activity arrives before heartbeat timeout', async () => {
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1); // run onopen tick
      expect(currentInstance).not.toBeNull();

      vi.advanceTimersByTime(89_000);
      currentInstance!.onmessage?.({
        data: JSON.stringify({ type: 'pong', data: { timestamp: Date.now() } }),
      } as MessageEvent);
      vi.advanceTimersByTime(2_000);

      expect(currentInstance!.close).not.toHaveBeenCalledWith(4000, 'Heartbeat timeout');
      expect(currentInstance!.close).not.toHaveBeenCalled();
    } finally {
      dispose();
    }
  });

  it('syncs the shared server clock offset from live websocket pong timestamps', async () => {
    const serverNowMs = Date.parse('2026-12-14T18:49:12.000Z');
    vi.setSystemTime(serverNowMs + 3_600_000);
    const { getServerClockOffsetMs, getServerNow, resetServerClockOffset } =
      await import('@/utils/relativeTimeClock');
    resetServerClockOffset();
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1); // run onopen tick
      expect(currentInstance).not.toBeNull();

      // Advance one heartbeat so the store sends a ping, then reply with a live Unix-seconds pong.
      vi.advanceTimersByTime(30_000);
      const currentServerSec = Math.floor((serverNowMs + 30_001) / 1000);
      vi.advanceTimersByTime(40);
      currentInstance!.onmessage?.({
        data: JSON.stringify({ type: 'pong', data: { timestamp: currentServerSec } }),
      } as MessageEvent);

      expect(getServerClockOffsetMs()).toBeLessThan(-3_590_000);
      expect(Math.abs(getServerNow() - (serverNowMs + 30_041))).toBeLessThanOrEqual(600);
    } finally {
      resetServerClockOffset();
      dispose();
    }
  });

  it('bounds cold alert uncertainty when an open socket never sends its snapshot', async () => {
    apiFetchJSONMock.mockResolvedValueOnce([]);
    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      expect(store.activeAlertsHydrationStatus()).toBe('pending');

      vi.advanceTimersByTime(1_498);
      expect(apiFetchJSONMock).not.toHaveBeenCalled();
      vi.advanceTimersByTime(2);
      await flushMicrotasks();

      expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/alerts/active');
      expect(store.activeAlertsHydrationStatus()).toBe('ready');
      expect(store.state.activeAlerts).toEqual([]);
    } finally {
      dispose();
    }
  });

  it('recovers canonical active alert truth over REST when the socket closes before hydration', async () => {
    autoOpenSockets = false;
    const recoveredAlert = {
      id: 'agent:host-1-cpu',
      type: 'cpu',
      level: 'critical',
      resourceId: 'agent:host-1',
      resourceName: 'host-1',
      node: 'host-1',
      instance: 'host-1',
      message: 'CPU above threshold',
      value: 96,
      threshold: 90,
      startTime: '2026-05-14T07:59:00Z',
      acknowledged: false,
    };
    apiFetchJSONMock.mockResolvedValueOnce([recoveredAlert]);

    const { store, dispose } = await createStoreHarness();
    try {
      expect(store.activeAlertsHydrationStatus()).toBe('pending');
      currentInstance!.onclose?.({ code: 1006, reason: '' } as CloseEvent);
      await flushMicrotasks();

      expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/alerts/active');
      expect(store.activeAlertsHydrationStatus()).toBe('ready');
      expect(store.activeAlerts[recoveredAlert.id]).toMatchObject(recoveredAlert);
      expect(store.state.activeAlerts).toHaveLength(1);
    } finally {
      dispose();
    }
  });

  // History waits for "ready" before deciding a linked alert is not firing;
  // the status must never be observable before the alerts it vouches for.
  it('publishes ready together with the recovered alerts', async () => {
    autoOpenSockets = false;
    const recoveredAlert = {
      id: 'agent:host-3-disk',
      type: 'disk',
      level: 'warning',
      resourceId: 'agent:host-3',
      resourceName: 'host-3',
      node: 'host-3',
      instance: 'host-3',
      message: 'Disk above threshold',
      value: 91,
      threshold: 90,
      startTime: '2026-05-14T07:57:00Z',
      acknowledged: false,
    };
    apiFetchJSONMock.mockResolvedValueOnce([recoveredAlert]);
    const { store, dispose } = await createStoreHarness();
    const seen: number[] = [];
    const disposeObserver = createRoot((disposeRoot) => {
      createEffect(() => {
        if (store.activeAlertsHydrationStatus() === 'ready') {
          seen.push(Object.keys(store.activeAlerts).length);
        }
      });
      return disposeRoot;
    });
    try {
      currentInstance!.onclose?.({ code: 1006, reason: '' } as CloseEvent);
      await flushMicrotasks();
      expect(seen).toEqual([1]);
    } finally {
      disposeObserver();
      dispose();
    }
  });

  it('exposes an honest unavailable state and supports an operator retry', async () => {
    autoOpenSockets = false;
    const recoveredAlert = {
      id: 'agent:host-2-memory',
      type: 'memory',
      level: 'warning',
      resourceId: 'agent:host-2',
      resourceName: 'host-2',
      node: 'host-2',
      instance: 'host-2',
      message: 'Memory above threshold',
      value: 88,
      threshold: 85,
      startTime: '2026-05-14T07:58:00Z',
      acknowledged: false,
    };
    apiFetchJSONMock
      .mockRejectedValueOnce(new Error('backend unavailable'))
      .mockResolvedValueOnce([recoveredAlert]);

    const { store, dispose } = await createStoreHarness();
    try {
      currentInstance!.onclose?.({ code: 1006, reason: '' } as CloseEvent);
      await flushMicrotasks();
      expect(store.activeAlertsHydrationStatus()).toBe('unavailable');
      expect(Object.keys(store.activeAlerts)).toHaveLength(0);

      await expect(store.refreshActiveAlerts()).resolves.toBe(true);
      expect(store.activeAlertsHydrationStatus()).toBe('ready');
      expect(store.activeAlerts[recoveredAlert.id]).toMatchObject(recoveredAlert);
      expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);
    } finally {
      dispose();
    }
  });

  it('discards a late REST recovery after newer socket alert truth arrives', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0.5);
    let resolveRecovery!: (alerts: unknown[]) => void;
    apiFetchJSONMock.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveRecovery = resolve;
        }),
    );

    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const firstConnection = currentInstance;
      firstConnection!.onclose?.({ code: 1006, reason: '' } as CloseEvent);

      vi.advanceTimersByTime(1_000);
      vi.advanceTimersByTime(1);
      const secondConnection = currentInstance;
      const socketAlert = {
        id: 'agent:host-3-disk',
        type: 'disk',
        level: 'critical',
        resourceId: 'agent:host-3',
        resourceName: 'host-3',
        node: 'host-3',
        instance: 'host-3',
        message: 'Disk above threshold',
        value: 97,
        threshold: 90,
        startTime: '2026-05-14T07:57:00Z',
        acknowledged: false,
      };
      secondConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'initialState',
          data: {
            resources: [],
            activeAlerts: [socketAlert],
            recentlyResolved: [],
            lastUpdate: Date.now(),
          },
        }),
      } as MessageEvent);

      resolveRecovery([
        {
          ...socketAlert,
          id: 'stale-rest-alert',
          message: 'Older recovery response',
        },
      ]);
      await flushMicrotasks();

      expect(store.activeAlertsHydrationStatus()).toBe('ready');
      expect(store.activeAlerts[socketAlert.id]).toMatchObject(socketAlert);
      expect(store.activeAlerts['stale-rest-alert']).toBeUndefined();
    } finally {
      dispose();
    }
  });

  it('preserves active alert state when a resource-only delta arrives', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const alert = {
        id: 'agent:host-1-cpu',
        type: 'cpu',
        level: 'warning',
        resourceId: 'agent:host-1',
        resourceName: 'host-1',
        node: 'host-1',
        instance: 'host-1',
        message: 'CPU above threshold',
        value: 90,
        threshold: 80,
        startTime: '2026-05-14T07:59:00Z',
        acknowledged: false,
      };
      currentInstance!.onmessage?.({
        data: JSON.stringify({
          type: 'initialState',
          data: {
            connectedInfrastructure: [],
            resources: [{ id: 'agent:host-1', type: 'agent', name: 'host-1' }],
            activeAlerts: [alert],
            recentlyResolved: [],
            lastUpdate: Date.now(),
          },
        }),
      } as MessageEvent);

      currentInstance!.onmessage?.({
        data: JSON.stringify({
          type: 'rawData',
          data: {
            resourceDelta: {
              upserts: [{ id: 'agent:host-1', cpu: { current: 91 } }],
            },
            lastUpdate: Date.now() + 1_000,
          },
        }),
      } as MessageEvent);

      expect(store.activeAlerts[alert.id]).toMatchObject(alert);
      expect(store.state.activeAlerts).toHaveLength(1);
      expect(store.state.resources[0]?.cpu?.current).toBe(91);
    } finally {
      dispose();
    }
  });

  it('waits for the reconnect snapshot before applying resource deltas', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0.5);
    let resolveRestSnapshot!: (snapshot: unknown) => void;
    apiFetchJSONMock.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveRestSnapshot = resolve;
        }),
    );
    apiFetchJSONMock.mockResolvedValueOnce({
      resources: [{ id: 'new-host', type: 'agent', name: 'new-host', lastSeen: 400 }],
      activeAlerts: [],
      recentlyResolved: [],
      lastUpdate: 400,
    });

    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const firstConnection = currentInstance;
      expect(firstConnection).not.toBeNull();

      firstConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'initialState',
          data: {
            resources: [{ id: 'old-host', type: 'agent', name: 'old-host', lastSeen: 100 }],
            activeAlerts: [],
            recentlyResolved: [],
            lastUpdate: 100,
          },
        }),
      } as MessageEvent);
      expect(store.state.resources[0]?.lastSeen).toBe(100);

      firstConnection!.onclose?.({ code: 1011, reason: 'network blip' } as CloseEvent);
      expect(store.initialDataReceived()).toBe(false);
      vi.advanceTimersByTime(1_000);
      vi.advanceTimersByTime(1);
      await flushMicrotasks();

      const secondConnection = currentInstance;
      expect(secondConnection).not.toBe(firstConnection);
      secondConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'stateTooLarge',
          data: {
            supersedes: 'initialState',
            bytes: MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES + 1,
            maxBytes: MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES,
            resourceCount: 1,
            hydrateFrom: '/api/state',
          },
        }),
      } as MessageEvent);
      expect(apiFetchJSONMock).toHaveBeenCalledTimes(1);

      // The new connection's delta is based on its own dropped snapshot. It
      // must not patch the previous connection's raw resource array while the
      // replacement snapshot is still pending over REST.
      secondConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'rawData',
          data: {
            resourceDelta: { upserts: [{ id: 'old-host', lastSeen: 999 }] },
            lastUpdate: 200,
          },
        }),
      } as MessageEvent);
      expect(store.state.resources[0]?.lastSeen).toBe(100);
      expect(store.initialDataReceived()).toBe(false);

      resolveRestSnapshot({
        resources: [{ id: 'new-host', type: 'agent', name: 'new-host', lastSeen: 300 }],
        activeAlerts: [],
        recentlyResolved: [],
        lastUpdate: 300,
      });
      await flushMicrotasks();

      expect(store.state.resources.map((resource) => resource.id)).toEqual(['new-host']);
      expect(store.initialDataReceived()).toBe(true);

      // REST is a valid display snapshot, but it is not the exact state the
      // server withheld earlier. Deltas remain disabled for this connection.
      secondConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'rawData',
          data: {
            resourceDelta: { upserts: [{ id: 'new-host', lastSeen: 400 }] },
            lastUpdate: 400,
          },
        }),
      } as MessageEvent);
      expect(store.state.resources[0]?.lastSeen).toBe(300);

      // The delta that arrived during/after hydration is coalesced into one
      // trailing REST refresh once the shared throttle expires. It cannot be
      // lost merely because the first request was still in flight.
      vi.advanceTimersByTime(30_000);
      await flushMicrotasks();
      expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);
      expect(store.state.resources[0]?.lastSeen).toBe(400);

      // If the estate later fits, a delivered socket snapshot establishes the
      // connection's delta baseline and normal incremental updates resume.
      secondConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'rawData',
          data: {
            resources: [{ id: 'new-host', type: 'agent', name: 'new-host', lastSeen: 500 }],
            lastUpdate: 500,
          },
        }),
      } as MessageEvent);
      secondConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'rawData',
          data: {
            resourceDelta: { upserts: [{ id: 'new-host', lastSeen: 600 }] },
            lastUpdate: 600,
          },
        }),
      } as MessageEvent);
      expect(store.state.resources[0]?.lastSeen).toBe(600);
    } finally {
      dispose();
    }
  });

  describe('full-state REST recovery ownership', () => {
    const snapshot = (lastUpdate: number) => ({
      resources: [
        { id: 'recovery-host', type: 'agent', name: 'recovery-host', lastSeen: lastUpdate },
      ],
      connectedInfrastructure: [
        { id: 'recovery-infra', name: 'recovery-host', status: 'online', lastSeen: lastUpdate },
      ],
      activeAlerts: [{ ...withdrawalAlert, value: lastUpdate }],
      recentlyResolved: [],
      lastUpdate,
    });
    const deliver = (type: string, data: unknown) => {
      currentInstance!.onmessage?.({ data: JSON.stringify({ type, data }) } as MessageEvent);
    };
    const withholdSnapshot = () =>
      deliver('stateTooLarge', {
        supersedes: 'rawData',
        bytes: MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES + 1,
        maxBytes: MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES,
        resourceCount: 1,
        hydrateFrom: '/api/state',
      });
    const pendingRead = () => {
      let resolve!: (value: unknown) => void;
      let reject!: (error: Error) => void;
      const promise = new Promise((done, fail) => {
        resolve = done;
        reject = fail;
      });
      return { promise, resolve, reject };
    };

    it('keeps newer socket resources, infrastructure, alerts and delta lineage over a late REST body', async () => {
      const oldRead = pendingRead();
      apiFetchJSONMock.mockReturnValueOnce(oldRead.promise);
      const { store, dispose } = await createStoreHarness();
      try {
        vi.advanceTimersByTime(1);
        deliver('initialState', snapshot(100));
        withholdSnapshot();
        expect(apiFetchJSONMock).toHaveBeenCalledExactlyOnceWith('/api/state');

        deliver('rawData', snapshot(300));
        oldRead.resolve(snapshot(200));
        await flushMicrotasks();
        expect(store.state.lastUpdate).toBe(300);
        expect(store.state.resources[0]?.lastSeen).toBe(300);
        expect(store.state.connectedInfrastructure[0]?.lastSeen).toBe(300);
        expect(store.activeAlerts[withdrawalAlert.id]?.value).toBe(300);

        deliver('rawData', {
          resourceDelta: { upserts: [{ id: 'recovery-host', lastSeen: 400 }] },
          connectedInfrastructureDelta: { upserts: [{ id: 'recovery-infra', lastSeen: 400 }] },
          activeAlertsDelta: { upserts: [{ id: withdrawalAlert.id, value: 400 }] },
          lastUpdate: 400,
        });
        expect(store.state.resources[0]?.lastSeen).toBe(400);
        expect(store.state.connectedInfrastructure[0]?.lastSeen).toBe(400);
        expect(store.activeAlerts[withdrawalAlert.id]?.value).toBe(400);
        expect(apiFetchJSONMock).toHaveBeenCalledTimes(1);
      } finally {
        dispose();
      }
    });

    it.each(['resolve', 'reject'] as const)(
      'does not let a retired connection %s or release the replacement recovery owner',
      async (settlement) => {
        const oldRead = pendingRead();
        const newRead = pendingRead();
        apiFetchJSONMock.mockReturnValueOnce(oldRead.promise).mockReturnValueOnce(newRead.promise);
        const { store, dispose } = await createStoreHarness();
        try {
          vi.advanceTimersByTime(1);
          deliver('initialState', snapshot(100));
          withholdSnapshot();
          store.reconnect();
          vi.advanceTimersByTime(1);
          withholdSnapshot();
          expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);

          if (settlement === 'resolve') oldRead.resolve(snapshot(200));
          else oldRead.reject(new Error('retired recovery failed'));
          await flushMicrotasks();
          expect(store.state.lastUpdate).toBe(100);
          expect(store.state.resources[0]?.lastSeen).toBe(100);
          expect(store.initialDataReceived()).toBe(false);

          // Even after the throttle window, a still-pending replacement owns
          // the read. The old finally block must not admit a concurrent one.
          vi.advanceTimersByTime(30_001);
          withholdSnapshot();
          expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);
          newRead.resolve(snapshot(300));
          await flushMicrotasks();
          expect(store.state.resources[0]?.lastSeen).toBe(300);
          expect(store.state.connectedInfrastructure[0]?.lastSeen).toBe(300);
          expect(store.activeAlerts[withdrawalAlert.id]?.value).toBe(300);
          expect(store.initialDataReceived()).toBe(true);
        } finally {
          dispose();
        }
      },
    );

    it.each(['resolve', 'reject'] as const)(
      'does not apply or schedule trailing work when a disposed recovery %ss',
      async (settlement) => {
        const oldRead = pendingRead();
        apiFetchJSONMock.mockReturnValueOnce(oldRead.promise);
        const { store, dispose } = await createStoreHarness();
        try {
          vi.advanceTimersByTime(1);
          deliver('initialState', snapshot(100));
          withholdSnapshot();
          withholdSnapshot(); // Coalesce a trailing refresh while pending.
          dispose();
          const scheduleTimeout = vi.spyOn(window, 'setTimeout');
          const scheduleInterval = vi.spyOn(window, 'setInterval');
          if (settlement === 'resolve') oldRead.resolve(snapshot(200));
          else oldRead.reject(new Error('disposed recovery failed'));
          await flushMicrotasks();
          vi.advanceTimersByTime(60_000);
          await flushMicrotasks();
          expect(store.state.lastUpdate).toBe(100);
          expect(store.state.resources[0]?.lastSeen).toBe(100);
          expect(store.state.connectedInfrastructure[0]?.lastSeen).toBe(100);
          expect(store.activeAlerts[withdrawalAlert.id]?.value).toBe(100);
          expect(apiFetchJSONMock).toHaveBeenCalledExactlyOnceWith('/api/state');
          expect(scheduleTimeout).not.toHaveBeenCalled();
          expect(scheduleInterval).not.toHaveBeenCalled();
        } finally {
          dispose();
        }
      },
    );
  });

  it('keeps URL-switched sockets isolated until their own snapshot arrives', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      const firstConnection = currentInstance;
      firstConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'initialState',
          data: {
            resources: [{ id: 'first-host', type: 'agent', name: 'first-host' }],
            activeAlerts: [],
            recentlyResolved: [],
          },
        }),
      } as MessageEvent);

      store.switchUrl('ws://other-backend/ws');
      const secondConnection = currentInstance;
      expect(secondConnection).not.toBe(firstConnection);
      const switchedUrl = new URL(secondConnection!.url);
      expect(`${switchedUrl.protocol}//${switchedUrl.host}${switchedUrl.pathname}`).toBe(
        'ws://other-backend/ws',
      );
      expect(switchedUrl.searchParams.get('max_message_bytes')).toBe(
        String(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES),
      );
      expect(store.state.resources).toEqual([]);
      expect(store.initialDataReceived()).toBe(false);

      // A late callback from the retired backend must not repopulate the reset
      // store after URL switching.
      firstConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'rawData',
          data: {
            resources: [{ id: 'late-first-host', type: 'agent', name: 'late-first-host' }],
          },
        }),
      } as MessageEvent);
      expect(store.state.resources).toEqual([]);

      secondConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'rawData',
          data: {
            resourceDelta: { upserts: [{ id: 'second-host', lastSeen: 200 }] },
          },
        }),
      } as MessageEvent);
      expect(store.state.resources).toEqual([]);
      expect(store.initialDataReceived()).toBe(false);
      expect(secondConnection!.send).toHaveBeenCalledWith(JSON.stringify({ type: 'requestData' }));

      secondConnection!.onmessage?.({
        data: JSON.stringify({
          type: 'initialState',
          data: {
            resources: [{ id: 'second-host', type: 'agent', name: 'second-host' }],
            activeAlerts: [],
            recentlyResolved: [],
          },
        }),
      } as MessageEvent);
      expect(store.state.resources.map((resource) => resource.id)).toEqual(['second-host']);
      expect(store.initialDataReceived()).toBe(true);
    } finally {
      dispose();
    }
  });

  it('manual reconnect avoids duplicate reconnect scheduling', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1); // run onopen tick
      const previous = currentInstance;
      expect(previous).not.toBeNull();

      store.reconnect();
      expect(previous!.close).toHaveBeenCalledWith(1000, 'Reconnecting');
      expect(instances).toHaveLength(2);
      expect(store.connected()).toBe(false);
      expect(store.reconnecting()).toBe(true);

      previous!.onclose?.({ code: 1000, reason: 'Reconnecting' } as CloseEvent);
      vi.advanceTimersByTime(60000);
      expect(instances).toHaveLength(2);
    } finally {
      dispose();
    }
  });

  it('shows auto-registration success once for a fresh event and suppresses replayed copies', async () => {
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      expect(currentInstance).not.toBeNull();

      const event = {
        type: 'node_auto_registered',
        timestamp: '2026-05-14T08:00:00.000Z',
        data: {
          type: 'pve',
          source: 'script',
          host: 'https://minipc:8006',
          name: 'minipc',
          nodeId: 'minipc',
          tokenId: 'pulse-monitor@pve!pulse-minipc',
          hasToken: true,
        },
      };

      currentInstance!.onmessage?.({ data: JSON.stringify(event) } as MessageEvent);
      currentInstance!.onmessage?.({ data: JSON.stringify(event) } as MessageEvent);

      expect(notificationMocks.success).toHaveBeenCalledTimes(1);
      expect(notificationMocks.success).toHaveBeenCalledWith(
        'Proxmox VE node "minipc" was successfully auto-registered and is now being monitored!',
        8000,
      );
    } finally {
      dispose();
    }
  });

  it('suppresses stale auto-registration success notifications', async () => {
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      expect(currentInstance).not.toBeNull();

      currentInstance!.onmessage?.({
        data: JSON.stringify({
          type: 'node_auto_registered',
          timestamp: '2026-05-14T07:50:00.000Z',
          data: {
            type: 'pve',
            host: 'https://minipc:8006',
            name: 'minipc',
            nodeId: 'minipc',
            tokenId: 'pulse-monitor@pve!pulse-minipc',
            hasToken: true,
          },
        }),
      } as MessageEvent);

      expect(notificationMocks.success).not.toHaveBeenCalled();
    } finally {
      dispose();
    }
  });

  it('suppresses auto-registration notifications that predate the websocket session', async () => {
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      expect(currentInstance).not.toBeNull();

      currentInstance!.onmessage?.({
        data: JSON.stringify({
          type: 'node_auto_registered',
          timestamp: '2026-05-14T07:59:30.000Z',
          data: {
            type: 'pve',
            source: 'script',
            host: 'https://minipc:8006',
            name: 'minipc',
            nodeId: 'minipc',
            tokenId: 'pulse-monitor@pve!pulse-minipc',
            hasToken: true,
          },
        }),
      } as MessageEvent);

      expect(notificationMocks.success).not.toHaveBeenCalled();
    } finally {
      dispose();
    }
  });

  it('suppresses background agent auto-registration success notifications', async () => {
    const { dispose } = await createStoreHarness();
    try {
      vi.advanceTimersByTime(1);
      expect(currentInstance).not.toBeNull();

      currentInstance!.onmessage?.({
        data: JSON.stringify({
          type: 'node_auto_registered',
          timestamp: '2026-05-14T08:00:00.000Z',
          data: {
            type: 'pve',
            source: 'agent',
            host: 'https://minipc:8006',
            name: 'minipc',
            nodeId: 'minipc',
            tokenId: 'pulse-monitor@pve!pulse-minipc',
            hasToken: true,
          },
        }),
      } as MessageEvent);

      expect(notificationMocks.success).not.toHaveBeenCalled();
    } finally {
      dispose();
    }
  });

  it.each([
    {
      label: '+1h fast browser clock',
      serverNowIso: '2026-05-14T07:00:00.000Z',
      preSessionIso: '2026-05-14T06:59:30.000Z',
      nodeId: 'pve-fast-skew',
    },
    {
      label: '-1h slow browser clock',
      serverNowIso: '2026-05-14T09:00:00.000Z',
      preSessionIso: '2026-05-14T08:59:30.000Z',
      nodeId: 'pve-slow-skew',
    },
  ])(
    'preserves live auto-registration notifications and suppresses pre-session ones under $label',
    async ({ serverNowIso, preSessionIso, nodeId }) => {
      const { dispose } = await createStoreHarness();
      try {
        vi.advanceTimersByTime(1);
        expect(currentInstance).not.toBeNull();

        // Calibrate server clock through a live WebSocket pong sample.
        currentInstance!.onmessage?.({
          data: JSON.stringify({
            type: 'pong',
            data: { timestamp: Date.parse(serverNowIso) },
          }),
        } as MessageEvent);

        // Pre-session server event (30s before WS opened on server wall time) stays suppressed.
        currentInstance!.onmessage?.({
          data: JSON.stringify({
            type: 'node_auto_registered',
            timestamp: preSessionIso,
            data: {
              type: 'pve',
              source: 'script',
              host: `https://${nodeId}:8006`,
              name: nodeId,
              nodeId,
            },
          }),
        } as MessageEvent);
        expect(notificationMocks.success).not.toHaveBeenCalled();

        // Live server event at server wall time displays immediately despite +/-1h browser skew.
        currentInstance!.onmessage?.({
          data: JSON.stringify({
            type: 'node_auto_registered',
            timestamp: serverNowIso,
            data: {
              type: 'pve',
              source: 'script',
              host: `https://${nodeId}:8006`,
              name: nodeId,
              nodeId,
            },
          }),
        } as MessageEvent);
        expect(notificationMocks.success).toHaveBeenCalledTimes(1);
        expect(notificationMocks.success).toHaveBeenCalledWith(
          `Proxmox VE node "${nodeId}" was successfully auto-registered and is now being monitored!`,
          8000,
        );
      } finally {
        resetServerClockOffset();
        dispose();
      }
    },
  );

  describe('with another organization selected in another tab', () => {
    const welcome = (orgId: string) =>
      currentInstance!.onmessage?.({
        data: JSON.stringify({ type: 'welcome', data: { orgId } }),
      } as MessageEvent);
    const orgCookie = () => document.cookie.match(/pulse_org_id=([^;]*)/)?.[1];
    afterEach(async () => {
      const { setOrgID } = await import('@/utils/apiClient');
      setOrgID(null);
    });

    it('reconnects to its own selection, not the one the shared cookie names', async () => {
      const { setOrgID } = await import('@/utils/apiClient');
      setOrgID('acme');
      const { dispose } = await createStoreHarness();
      vi.advanceTimersByTime(0);
      welcome('acme');
      document.cookie = 'pulse_org_id=castle; Path=/';
      currentInstance!.onclose?.({ code: 1006, reason: '' } as CloseEvent);
      vi.advanceTimersByTime(60_000);
      expect(instances.length).toBeGreaterThan(1);
      expect(orgCookie()).toBe('acme');
      dispose();
    });

    it('shows nothing from a connection that opened another organization', async () => {
      const { setOrgID } = await import('@/utils/apiClient');
      setOrgID('acme');
      const { store, dispose } = await createStoreHarness();
      vi.advanceTimersByTime(0);
      const wrong = currentInstance!;
      const receive = wrong.onmessage!;
      welcome('castle');
      expect(wrong.close).toHaveBeenCalled();
      expect(store.connected()).toBe(false);
      receive({
        data: JSON.stringify({
          type: 'initialState',
          data: { resources: [{ id: 'castle-host', type: 'agent', name: 'castle' }] },
        }),
      } as MessageEvent);
      expect(store.state.resources).toEqual([]);
      vi.advanceTimersByTime(60_000);
      expect(instances).toHaveLength(2);
      welcome('acme');
      expect(store.connected()).toBe(true);
      dispose();
    });
  });
});
