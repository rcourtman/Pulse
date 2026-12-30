import { createRoot } from 'solid-js';
import { $RAW, unwrap } from 'solid-js/store';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';

// reconcilePlainRows and reconcilePlain trust their rows to hold no store proxy. One that slips
// through can stay inside the raw store, where later updates to it are lost.
const proxyPaths = (value: unknown, path = 'rows'): string[] => {
  if (value === null || typeof value !== 'object') return [];
  if ((value as Record<symbol, unknown>)[$RAW]) return [path];
  return Object.entries(value).flatMap(([key, child]) => proxyPaths(child, `${path}.${key}`));
};
// What each call of either one was wrongly given.
let calls: string[][] = [];
let plainWrites = 0;

const row = (id: string, cpu: number, extra: object = {}) => ({
  id,
  type: 'vm',
  name: id,
  status: 'online',
  lastSeen: '2026-02-06T12:00:00Z',
  sources: ['proxmox'],
  platformType: 'proxmox-pve',
  cpu: { current: cpu },
  metrics: { cpu: { percent: cpu } },
  ...extra,
});
// Enrichment the thinner snapshots omit, so each merge takes it from the row before.
const rich = { recentChanges: [{ id: 'c1' }], policy: { routing: { scope: 'local' } } };

let socket: Partial<Pick<WebSocket, 'readyState'>> & {
  onopen?: (e: unknown) => void;
  onmessage?: (e: unknown) => void;
};
let apiFetch: ReturnType<typeof vi.fn>;
let dispose = () => {};

beforeEach(() => {
  vi.useFakeTimers();
  vi.resetModules();
  calls = [];
  plainWrites = 0;
  vi.stubGlobal(
    'WebSocket',
    Object.assign(
      vi.fn(function (this: object) {
        socket = Object.assign(this, { readyState: 1, send: vi.fn(), close: vi.fn() });
      }),
      { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 },
    ),
  );
  apiFetch = vi.fn(async () => ({ ok: true, json: async () => ({ data: [] }) }));
});

afterEach(() => {
  dispose();
  vi.doUnmock('@/utils/reconcilePlainRows');
  vi.doUnmock('@/utils/apiClient');
  vi.doUnmock('@/stores/websocket-global');
  vi.unstubAllGlobals();
  vi.useRealTimers();
  vi.resetModules();
});

const mount = async () => {
  vi.doMock('@/utils/reconcilePlainRows', async (original) => {
    const actual = await original<typeof import('@/utils/reconcilePlainRows')>();
    return {
      reconcilePlainRows: (store: object[], rows: object[]) => {
        calls.push(proxyPaths(rows));
        return actual.reconcilePlainRows(store, rows);
      },
      reconcilePlain: (value: unknown) => {
        plainWrites += 1;
        calls.push(proxyPaths(value, 'value'));
        return actual.reconcilePlain(value);
      },
    };
  });
  vi.doMock('@/utils/apiClient', async (original) => ({
    ...(await original<typeof import('@/utils/apiClient')>()),
    apiFetch,
    apiFetchJSON: vi.fn(async () => []),
    getOrgID: () => 'default',
  }));
  const { createWebSocketStore } = await import('@/stores/websocket');
  const ws = createRoot((stop) => {
    dispose = stop;
    return createWebSocketStore('ws://localhost/ws');
  });
  vi.doMock('@/stores/websocket-global', () => ({ getGlobalWebSocketStore: () => ws }));
  const { useUnifiedResources } = await import('@/hooks/useUnifiedResources');
  let tick = 0;
  const snapshot = (resources: object[]) =>
    socket.onmessage?.({
      data: JSON.stringify({ type: 'initialState', data: { lastUpdate: ++tick, resources } }),
    });
  const delta = (resourceDelta: object) =>
    socket.onmessage?.({
      data: JSON.stringify({ type: 'rawData', data: { lastUpdate: ++tick, resourceDelta } }),
    });
  socket.onopen?.({});
  return { ws, snapshot, delta, useUnifiedResources };
};

it('gives reconcilePlainRows no store proxy from full websocket snapshots', async () => {
  const { ws, snapshot } = await mount();
  snapshot([row('a', 1, rich), row('b', 1)]);
  snapshot([row('b', 2), row('a', 2)]);
  expect(ws.state.resources.map((r) => r.cpu?.current)).toEqual([2, 2]);
  expect(ws.state.resources[1].recentChanges).toHaveLength(1);
  expect(calls.length).toBeGreaterThan(0);
  expect(calls.flat()).toEqual([]);
});

it('gives reconcilePlainRows no store proxy from REST reads and realtime merges', async () => {
  const { snapshot, useUnifiedResources } = await mount();
  apiFetch.mockImplementation(async () => ({
    ok: true,
    json: async () => ({ data: [row('a', 1, rich), row('b', 1, rich)] }),
  }));
  let stop = () => {};
  const readers = createRoot((disposeReaders) => {
    stop = disposeReaders;
    return [
      useUnifiedResources({ query: '', cacheKey: 'all-resources' }),
      useUnifiedResources({ query: '', cacheKey: 'all-resources' }),
      useUnifiedResources({ query: 'type=vm', cacheKey: 'vms' }),
    ];
  });
  const expectRows = (cpu: number, count: number) => {
    for (const reader of readers) {
      expect(reader.resources().map((r) => r.cpu?.current)).toEqual(Array(count).fill(cpu));
    }
    expect(calls.length).toBeGreaterThan(0);
    expect(calls.flat()).toEqual([]);
    calls = [];
  };
  try {
    await vi.advanceTimersByTimeAsync(10);
    expectRows(1, 2);
    snapshot([row('b', 2), row('a', 2)]);
    expectRows(2, 2);
    expect(readers[0].resources()[1].recentChanges).toHaveLength(1);
    readers[0].mutate((rows) => rows);
    snapshot([row('a', 3), row('c', 3), row('b', 3)]);
    expectRows(3, 3);
    await Promise.all(readers.map((reader) => reader.refetch()));
    expectRows(1, 2);
  } finally {
    stop();
  }
});

// A delta patches some rows key by key onto rows the stores already hold, and
// a tick that also adds, removes or reorders rows then writes the whole list.
it('gives reconcilePlainRows no store proxy from deltas that also change the list', async () => {
  const { ws, snapshot, delta, useUnifiedResources } = await mount();
  const guest = (id: string, cpu: number) =>
    row(id, cpu, { proxmox: { vmid: 100, uptime: cpu }, platformData: { networkIn: cpu } });
  apiFetch.mockImplementation(async () => ({
    ok: true,
    json: async () => ({ data: [guest('a', 1), guest('b', 1)] }),
  }));
  const patch = (id: string, cpu: number) => ({
    id,
    cpu: { current: cpu },
    proxmox: { uptime: cpu },
    platformData: { networkIn: cpu },
  });
  let stop = () => {};
  const readers = createRoot((disposeReaders) => {
    stop = disposeReaders;
    return [
      useUnifiedResources({ query: '', cacheKey: 'all-resources' }),
      useUnifiedResources({ query: '', cacheKey: 'all-resources' }),
      useUnifiedResources({ query: 'type=vm', cacheKey: 'vms' }),
    ];
  });
  const expectRows = (expected: Record<string, number>) => {
    const lists = [ws.state.resources, ...readers.map((reader) => reader.resources())];
    for (const rows of lists) {
      expect(Object.fromEntries(rows.map((r) => [r.id, r.cpu?.current]))).toEqual(expected);
      expect(rows.map((r) => r.proxmox?.uptime)).toEqual(Object.values(expected));
      expect(rows.map((r) => r.platformData?.networkIn)).toEqual(Object.values(expected));
      expect(proxyPaths(unwrap(rows))).toEqual([]);
    }
    expect(calls.flat()).toEqual([]);
  };
  try {
    await vi.advanceTimersByTimeAsync(10);
    snapshot([guest('a', 2), guest('b', 2)]);
    delta({ upserts: [patch('a', 3), patch('b', 3)] });
    delta({ upserts: [patch('a', 4)] });
    expect(plainWrites).toBeGreaterThan(0);
    expectRows({ a: 4, b: 3 });
    const before = calls.length;
    delta({ upserts: [patch('a', 5), guest('c', 5)] });
    expect(calls.length).toBeGreaterThan(before);
    expectRows({ a: 5, b: 3, c: 5 });
    delta({ upserts: [patch('b', 6)], order: ['c', 'b', 'a'] });
    expectRows({ c: 5, b: 6, a: 5 });
    delta({ upserts: [patch('c', 7)], removed: ['b'] });
    expectRows({ c: 7, a: 5 });
    readers[0].mutate((rows) => [...rows].reverse());
    delta({ upserts: [patch('a', 8), guest('d', 8)] });
    expectRows({ c: 7, a: 8, d: 8 });
  } finally {
    stop();
  }
});
