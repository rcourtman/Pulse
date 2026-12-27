import { Buffer } from 'node:buffer';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createComputed, createRoot } from 'solid-js';

// Mirrors MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES in the store under test.
const MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES = 32 * 1024 * 1024;

const apiFetchJSONMock = vi.fn();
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

let mockWsInstance: MockWebSocketInstance | null = null;

const MockWebSocket = vi.fn().mockImplementation(function (url: string): MockWebSocketInstance {
  const instance: MockWebSocketInstance = {
    url,
    readyState: 1,
    send: vi.fn(),
    close: vi.fn(),
    onopen: null,
    onmessage: null,
    onclose: null,
    onerror: null,
  };

  mockWsInstance = instance;

  setTimeout(() => {
    instance.onopen?.({} as Event);
  }, 0);

  return instance;
});

const installWebSocketMock = () => {
  vi.stubGlobal(
    'WebSocket',
    Object.assign(MockWebSocket, {
      CONNECTING: 0,
      OPEN: 1,
      CLOSING: 2,
      CLOSED: 3,
    }),
  );
};

const waitForOpenTick = async () => {
  vi.advanceTimersByTime(1);
  await Promise.resolve();
};

const emitMessage = (payload: unknown) => {
  if (!mockWsInstance?.onmessage) {
    throw new Error('WebSocket onmessage handler is not initialized');
  }
  mockWsInstance.onmessage({ data: JSON.stringify(payload) } as MessageEvent);
};

const emitRawMessage = (raw: string) => {
  if (!mockWsInstance?.onmessage) {
    throw new Error('WebSocket onmessage handler is not initialized');
  }
  mockWsInstance.onmessage({ data: raw } as MessageEvent);
};

// Builds a valid all-ASCII rawData frame of exactly `totalBytes`, so the inbound
// size guard can be exercised right at its boundary without allocating a
// realistic multi-thousand-resource estate.
const frameOfExactly = (totalBytes: number): string => {
  const prefix = '{"type":"rawData","data":{"lastUpdate":1,"pad":"';
  const suffix = '"}}';
  const fillerLength = totalBytes - prefix.length - suffix.length;
  if (fillerLength < 0) throw new Error(`totalBytes ${totalBytes} is too small`);
  return `${prefix}${'x'.repeat(fillerLength)}${suffix}`;
};

// Keep byte sizing independent of the browser's TextEncoder used by the
// production guard. The ASCII remainder makes the frame exact even when the
// byte budget is not divisible by the chosen character's encoded width.
const unicodeFrameOfExactly = (totalBytes: number, character: string): string => {
  const prefix = '{"type":"rawData","data":{"lastUpdate":1,"pad":"';
  const suffix = '"}}';
  const remaining = totalBytes - Buffer.byteLength(prefix + suffix, 'utf8');
  const width = Buffer.byteLength(character, 'utf8');
  return `${prefix}${character.repeat(Math.floor(remaining / width))}${'x'.repeat(remaining % width)}${suffix}`;
};

// The REST recovery path awaits a fetch, so the store settles over several
// microtask turns rather than synchronously.
const flushMicrotasks = async (turns = 6) => {
  for (let i = 0; i < turns; i += 1) {
    await Promise.resolve();
  }
};

const sentMessageTypes = () =>
  (mockWsInstance?.send.mock.calls ?? []).map((call) => JSON.parse(call[0] as string).type);

const createStoreHarness = async () => {
  const { createWebSocketStore } = await import('@/stores/websocket');
  let dispose = () => {};
  const store = createRoot((d) => {
    dispose = d;
    return createWebSocketStore('ws://localhost/ws');
  });
  return { store, dispose };
};

describe('websocket store unified resource contract', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.resetModules();
    mockWsInstance = null;
    MockWebSocket.mockClear();
    apiFetchJSONMock.mockReset();
    installWebSocketMock();
  });

  afterEach(() => {
    vi.clearAllTimers();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('tracks resource admission separately from status frames and retains it through reconnect only', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({ type: 'rawData', data: { lastUpdate: 1, activeAlerts: {} } });
      expect(store.initialDataReceived()).toBe(true);
      expect(store.resourceSnapshotReceived()).toBe(false);
      emitMessage({ type: 'rawData', data: { resources: [] } });
      expect(store.resourceSnapshotReceived()).toBe(true);
      mockWsInstance?.onclose?.({ code: 1013, reason: 'interruption' } as CloseEvent);
      expect(store.initialDataReceived()).toBe(false);
      expect(store.resourceSnapshotReceived()).toBe(true);
      store.switchUrl('ws://localhost/ws?org=another');
      expect(store.resourceSnapshotReceived()).toBe(false);
    } finally {
      dispose();
    }
  });

  // Alert History waits for "ready" before deciding a linked alert is not
  // firing, so readiness must never be observable before the snapshot's alerts.
  it('publishes alert readiness together with the socket snapshot alerts', async () => {
    const { store, dispose } = await createStoreHarness();
    const seen: number[] = [];
    const disposeObserver = createRoot((disposeRoot) => {
      createComputed(() => {
        if (store.activeAlertsHydrationStatus() === 'ready') {
          seen.push(Object.keys(store.activeAlerts).length);
        }
      });
      return disposeRoot;
    });
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 1,
          activeAlerts: [
            {
              id: 'agent:host-4-cpu',
              type: 'cpu',
              level: 'warning',
              resourceId: 'agent:host-4',
              resourceName: 'host-4',
              node: 'host-4',
              instance: 'host-4',
              message: 'CPU above threshold',
              value: 91,
              threshold: 90,
              startTime: '2026-05-14T07:57:00Z',
              acknowledged: false,
            },
          ],
        },
      });
      expect(seen).toEqual([1]);
    } finally {
      disposeObserver();
      dispose();
    }
  });

  it('ignores retired AI Discovery progress frames without touching resources', async () => {
    const { store, dispose } = await createStoreHarness();
    const { eventBus } = await import('@/stores/events');
    const emitSpy = vi.spyOn(eventBus, 'emit');
    try {
      await waitForOpenTick();
      emitMessage({ type: 'rawData', data: { resources: [] } });
      emitMessage({
        type: 'ai_discovery_progress',
        data: { resource_id: 'vm:101', status: 'running' },
      });
      expect(store.state.resources).toEqual([]);
      expect(emitSpy.mock.calls.map(([type]) => String(type))).not.toContain(
        'ai_discovery_progress',
      );
    } finally {
      emitSpy.mockRestore();
      dispose();
    }
  });

  it('initializes with empty resources array only', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      expect(store.state.resources).toEqual([]);
      expect((store.state as unknown as Record<string, unknown>).nodes).toBeUndefined();
    } finally {
      dispose();
    }
  });

  it('processes unified-only payload (resources populated, no legacy arrays)', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [
            { id: 'node-1', type: 'agent', name: 'pve1', status: 'online' },
            { id: 'vm-101', type: 'vm', name: 'web-server', status: 'running' },
          ],
          lastUpdate: 1739059200000,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      expect(store.resourceChange().changedIds).toBeNull();

      expect(store.state.resources).toHaveLength(2);
      expect((store.state as unknown as Record<string, unknown>).nodes).toBeUndefined();
    } finally {
      dispose();
    }
  });

  it('forgets tag colours and styles that Proxmox no longer sends', async () => {
    const { createWebSocketStore } = await import('@/stores/websocket');

    await createRoot(async (dispose) => {
      const store = createWebSocketStore('ws://localhost/ws');
      await waitForOpenTick();

      emitMessage({
        type: 'rawData',
        data: {
          resources: [],
          connectionHealth: { pve1: true, old: true },
          pveTagColors: { prod: 'ff0000', test: '00ff00' },
          pveTagStyles: { prod: { shape: 'full' } },
        },
      });
      emitMessage({
        type: 'rawData',
        data: {
          connectionHealth: { pve1: true },
          pveTagColors: { test: '00ff00' },
          pveTagStyles: {},
        },
      });

      expect(store.state.pveTagColors).toEqual({ test: '00ff00' });
      expect(store.state.pveTagStyles).toEqual({});
      expect(store.state.connectionHealth).toEqual({ pve1: true });
      dispose();
    });
  });

  it('processes mixed payload (resources + legacy arrays) with resources as canonical state', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [{ id: 'node-1', type: 'agent', name: 'pve1', status: 'online' }],
          nodes: [{ id: 'node-1', name: 'pve1' }],
          lastUpdate: 1739059200000,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      expect(store.state.resources).toHaveLength(1);
      expect((store.state as unknown as Record<string, unknown>).nodes).toBeUndefined();
    } finally {
      dispose();
    }
  });

  it('keeps an operator-split host pair as two rows through a snapshot and deltas', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      const agentFacet = { agentId: 'agent-pve1', hostname: 'pve1', machineId: 'machine-pve1' };
      // The monitor's node record keeps its link to the agent after a split.
      const proxmoxFacet = {
        nodeName: 'pve1',
        instance: 'pve1',
        clusterName: 'homelab',
        linkedAgentId: 'agent-pve1',
      };
      // Broadcast platformData for a Proxmox host: flattened facts, no sources.
      const proxmoxPlatformData = {
        instance: 'pve1',
        pveVersion: '9.1.9',
        isClusterMember: true,
        clusterName: 'homelab',
        connectionHealth: 'online',
      };
      const agentPlatformData = { platform: 'linux', osName: 'Debian GNU/Linux' };
      const splitAgent = {
        id: 'agent-machine-pve1',
        type: 'agent',
        name: 'pve1',
        displayName: 'pve1',
        platformId: 'pve1',
        platformType: 'agent',
        sourceType: 'agent',
        sources: ['agent'],
        status: 'online',
        lastSeen: 100,
        identity: { hostnames: ['pve1'], machineId: 'machine-pve1' },
        canonicalIdentity: { primaryId: 'agent:machine-pve1', aliases: ['agent:machine-pve1'] },
        agent: agentFacet,
        platformData: agentPlatformData,
      };
      const splitNode = {
        id: 'agent-node-pve1',
        type: 'agent',
        name: 'pve1',
        displayName: 'pve1',
        platformId: 'pve1',
        platformType: 'proxmox-pve',
        sourceType: 'api',
        sources: ['proxmox'],
        status: 'online',
        lastSeen: 100,
        clusterId: 'cluster:homelab',
        identity: { hostnames: ['pve1'], clusterName: 'homelab' },
        canonicalIdentity: { primaryId: 'node:pve1:pve1', aliases: ['node:pve1:pve1'] },
        proxmox: proxmoxFacet,
        platformData: proxmoxPlatformData,
      };
      const expectSplitRows = () => {
        expect(store.state.resources.map((resource) => resource.id)).toEqual([
          'agent-machine-pve1',
          'agent-node-pve1',
        ]);
        const [agent, node] = store.state.resources;
        expect(agent?.sources).toEqual(['agent']);
        expect(agent?.platformType).toBe('agent');
        expect(agent?.proxmox).toBeUndefined();
        expect((agent?.platformData as Record<string, unknown>).clusterName).toBeUndefined();
        expect(agent?.platformScopes ?? []).not.toContain('proxmox-pve');
        expect(agent?.clusterId).toBeUndefined();
        expect(agent?.canonicalIdentity?.aliases).toEqual(['agent:machine-pve1']);
        expect(node?.sources).toEqual(['proxmox']);
        expect(node?.agent).toBeUndefined();
      };

      // Joined: the server presents one hybrid row.
      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [
            {
              ...splitAgent,
              platformType: 'proxmox-pve',
              sourceType: 'hybrid',
              sources: ['agent', 'proxmox'],
              clusterId: 'cluster:homelab',
              identity: { hostnames: ['pve1'], machineId: 'machine-pve1', clusterName: 'homelab' },
              canonicalIdentity: {
                primaryId: 'agent:machine-pve1',
                aliases: ['agent:machine-pve1', 'node:pve1:pve1'],
              },
              proxmox: proxmoxFacet,
              platformData: proxmoxPlatformData,
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });
      expect(store.state.resources).toHaveLength(1);
      expect(store.state.resources[0]?.sourceType).toBe('hybrid');

      // The operator splits the pair: the server's delta strips the node's
      // facet from the agent row and adds the node row.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: {
            upserts: [
              {
                id: 'agent-machine-pve1',
                platformType: 'agent',
                sourceType: 'agent',
                sources: ['agent'],
                clusterId: null,
                identity: { clusterName: null },
                canonicalIdentity: { aliases: ['agent:machine-pve1'] },
                proxmox: null,
                platformData: {
                  instance: null,
                  pveVersion: null,
                  isClusterMember: null,
                  clusterName: null,
                  connectionHealth: null,
                  ...agentPlatformData,
                },
              },
              splitNode,
            ],
            order: ['agent-machine-pve1', 'agent-node-pve1'],
          },
        },
      });
      expectSplitRows();

      // A later metrics tick on one side leaves the pair apart.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          resourceDelta: { upserts: [{ id: 'agent-machine-pve1', lastSeen: 300 }] },
        },
      });
      expectSplitRows();
      expect(store.state.resources[0]?.lastSeen).toBe(300);

      // So does the next full snapshot.
      emitMessage({
        type: 'rawData',
        data: {
          resources: [splitAgent, splitNode],
          lastUpdate: 400,
        },
      });
      expectSplitRows();
    } finally {
      dispose();
    }
  });

  it('incremental update adds to resources without creating legacy fields', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [{ id: 'node-1', type: 'agent', name: 'pve1', status: 'online' }],
          lastUpdate: 1739059200000,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      emitMessage({
        type: 'rawData',
        data: {
          connectedInfrastructure: [],
          resources: [
            { id: 'node-1', type: 'agent', name: 'pve1', status: 'online' },
            { id: 'vm-101', type: 'vm', name: 'web-server', status: 'running' },
          ],
          lastUpdate: 1739059260000,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      expect(store.state.resources).toHaveLength(2);
      expect((store.state as unknown as Record<string, unknown>).nodes).toBeUndefined();
    } finally {
      dispose();
    }
  });

  it('applies resource merge patches without replacing unchanged resource data', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [
            {
              id: 'agent-1',
              type: 'agent',
              name: 'agent-1',
              status: 'online',
              lastSeen: 100,
              cpu: { current: 10 },
              platformData: {
                agent: { osName: 'Debian', agentVersion: '6.2.0' },
                disks: [{ name: 'sda', usage: 10 }],
              },
            },
            { id: 'vm-1', type: 'vm', name: 'vm-1', status: 'running' },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: {
            upserts: [
              {
                id: 'agent-1',
                lastSeen: 200,
                cpu: { current: 42 },
                status: null,
                platformData: { disks: [{ name: 'sda', usage: 20 }] },
              },
              { id: 'vm-2', type: 'vm', name: 'vm-2', status: 'running' },
            ],
            removed: ['vm-1'],
            order: ['vm-2', 'agent-1'],
          },
        },
      });

      expect(store.state.resources.map((resource) => resource.id)).toEqual(['vm-2', 'agent-1']);
      const agent = store.state.resources[1];
      expect(agent?.cpu?.current).toBe(42);
      expect(agent?.lastSeen).toBe(200);
      expect(agent?.platformData).toMatchObject({
        agent: { osName: 'Debian', agentVersion: '6.2.0' },
        disks: [{ name: 'sda', usage: 20 }],
      });
      // Deltas must land exactly where a full snapshot would: the canonical
      // merge keeps the previous status when the server payload omits it, so
      // the delta path has to agree with the full-snapshot path here.
      expect(agent?.status).toBe('online');
      expect(store.state.lastUpdate).toBe(200);
      expect(store.resourceChange().changedIds).toEqual(new Set(['agent-1', 'vm-2', 'vm-1']));
    } finally {
      dispose();
    }
  });

  it('commits metrics-only deltas with per-key change shapes and a catch-up meta history', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [
            {
              id: 'vm-1',
              type: 'vm',
              name: 'vm-1',
              status: 'running',
              lastSeen: 100,
              cpu: { current: 10 },
              memory: { current: 20, total: 1024, used: 256 },
              tags: ['prod'],
              platformData: {
                sources: ['proxmox-pve'],
                vmid: 100,
                diskRead: 5,
                networkIn: 100,
              },
            },
            { id: 'vm-2', type: 'vm', name: 'vm-2', status: 'running', lastSeen: 100 },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });
      // A row's first delta after a snapshot merges whole: the snapshot row
      // was only canonicalized, and the merge can still have work to do on it
      // that no patch names. Its change shape is published as unknown.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 150,
          resourceDelta: { upserts: [{ id: 'vm-1', lastSeen: 150, cpu: { current: 12 } }] },
        },
      });
      expect(store.state.resources[0]?.cpu?.current).toBe(12);
      expect(store.resourceChange().changedIds).toEqual(new Set(['vm-1']));
      expect(store.resourceChange().changedKeys?.get('vm-1')).toBeNull();
      const baseVersion = store.resourceChange().version;

      // Metrics-only tick: aligned commit, per-key change shape recorded with
      // platformData expanded into its leaves.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: {
            upserts: [
              {
                id: 'vm-1',
                lastSeen: 200,
                cpu: { current: 55 },
                platformData: { diskRead: 9, networkIn: 300 },
              },
            ],
          },
        },
      });

      const row = store.state.resources[0];
      expect(row?.cpu?.current).toBe(55);
      expect(row?.lastSeen).toBe(200);
      expect(row?.tags).toEqual(['prod']);
      expect(row?.platformData).toMatchObject({ vmid: 100, diskRead: 9, networkIn: 300 });
      expect(store.resourceChange().changedKeys?.get('vm-1')).toEqual([
        'lastSeen',
        'cpu',
        'platformData.diskRead',
        'platformData.networkIn',
      ]);

      // Second tick with a structural key; the catch-up meta must union both
      // ticks per id. The row merged whole has no per-key shape.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          resourceDelta: {
            upserts: [
              { id: 'vm-1', cpu: { current: 60 } },
              { id: 'vm-2', tags: ['edge'] },
            ],
          },
        },
      });

      const meta = store.changedResourceMetaSince(baseVersion);
      expect(meta).not.toBeNull();
      expect(meta?.changedIds).toEqual(new Set(['vm-1', 'vm-2']));
      expect(meta?.changedKeys.get('vm-1')).toEqual([
        'lastSeen',
        'cpu',
        'platformData.diskRead',
        'platformData.networkIn',
      ]);
      expect(meta?.changedKeys.get('vm-2')).toBeNull();
      expect(store.state.resources[1]?.tags).toEqual(['edge']);

      // A removal marks the row's change shape unknown.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 400,
          resourceDelta: { removed: ['vm-2'] },
        },
      });
      expect(store.changedResourceMetaSince(baseVersion)?.changedKeys.get('vm-2')).toBeNull();
      expect(store.state.resources.map((resource) => resource.id)).toEqual(['vm-1']);
    } finally {
      dispose();
    }
  });

  it('commits a polled tick key by key, with source status and the facet mirror', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [
            {
              id: 'vm-1',
              type: 'vm',
              name: 'vm-1',
              status: 'running',
              lastSeen: 100,
              sources: ['proxmox'],
              sourceStatus: { proxmox: { status: 'online', lastSeen: 't100' } },
              cpu: { current: 10 },
              tags: ['prod'],
              proxmox: { vmid: 100, nodeName: 'pve1', uptime: 1000 },
              platformData: { instance: 'pve1', node: 'pve1', vmid: 100 },
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });
      const tick = (at: number) =>
        emitMessage({
          type: 'rawData',
          data: {
            lastUpdate: at,
            resourceDelta: {
              upserts: [
                {
                  id: 'vm-1',
                  lastSeen: at,
                  cpu: { current: at / 10 },
                  proxmox: { uptime: 1000 + at },
                  sourceStatus: { proxmox: { lastSeen: `t${at}` } },
                },
              ],
            },
          },
        });

      // Every polled row's delta carries its sources' last-seen times. The
      // first one after a snapshot merges whole; from then on the row is
      // patched key by key and says so.
      tick(200);
      expect(store.resourceChange().changedKeys?.get('vm-1')).toBeNull();
      const tagsBefore = store.state.resources[0]?.tags;
      tick(300);
      expect(store.resourceChange().changedKeys?.get('vm-1')).toEqual([
        'lastSeen',
        'cpu',
        'proxmox',
        'sourceStatus',
      ]);

      const row = store.state.resources[0];
      expect(row?.cpu?.current).toBe(30);
      expect(row?.sourceStatus).toEqual({ proxmox: { status: 'online', lastSeen: 't300' } });
      expect(row?.proxmox).toMatchObject({ vmid: 100, nodeName: 'pve1', uptime: 1300 });
      expect((row?.platformData as { proxmox?: unknown } | undefined)?.proxmox).toEqual(
        row?.proxmox,
      );
      expect(row?.tags).toBe(tagsBefore);
    } finally {
      dispose();
    }
  });

  it('expands capabilitiesRef through the catalog and synthesizes omitted default policies', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          capabilityCatalog: {
            cap1: [{ name: 'restart', type: 'common', description: 'Restart the guest' }],
          },
          resources: [
            {
              id: 'vm-1',
              type: 'vm',
              name: 'vm-1',
              status: 'running',
              capabilitiesRef: 'cap1',
            },
            {
              id: 'storage-1',
              type: 'storage',
              name: 'tank',
              status: 'online',
              policy: { sensitivity: 'sensitive', routing: { scope: 'local-first', redact: [] } },
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      const vm = store.state.resources.find((resource) => resource.id === 'vm-1');
      expect(vm?.capabilities?.map((capability) => capability.name)).toEqual(['restart']);
      // Omitted policy means default posture; ingestion synthesizes it so every
      // policy consumer keeps seeing an inline policy.
      expect(vm?.policy).toEqual({
        sensitivity: 'internal',
        routing: { scope: 'cloud-summary', redact: [] },
      });
      const storage = store.state.resources.find((resource) => resource.id === 'storage-1');
      expect(storage?.policy?.sensitivity).toBe('sensitive');

      // A later delta can move a resource's ref; the catalog change rides the
      // same frame and the patched row re-expands.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          capabilityCatalog: {
            cap1: [{ name: 'restart', type: 'common', description: 'Restart the guest' }],
            cap2: [{ name: 'stop', type: 'common', description: 'Stop the guest' }],
          },
          resourceDelta: {
            upserts: [{ id: 'vm-1', capabilitiesRef: 'cap2' }],
            removed: [],
            order: ['vm-1', 'storage-1'],
          },
        },
      });
      const vmAfter = store.state.resources.find((resource) => resource.id === 'vm-1');
      expect(vmAfter?.capabilities?.map((capability) => capability.name)).toEqual(['stop']);

      // A posture transition back to default nulls the policy in the patch;
      // ingestion re-synthesizes the default instead of keeping the stale one.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          resourceDelta: {
            upserts: [{ id: 'storage-1', policy: null }],
            removed: [],
            order: ['vm-1', 'storage-1'],
          },
        },
      });
      const storageAfter = store.state.resources.find((resource) => resource.id === 'storage-1');
      expect(storageAfter?.policy).toEqual({
        sensitivity: 'internal',
        routing: { scope: 'cloud-summary', redact: [] },
      });
    } finally {
      dispose();
    }
  });

  it('expands action refusals from their catalog and drops them when the server stops refusing', async () => {
    const { store, dispose } = await createStoreHarness();
    const refusal = (reasonCode: string) => [
      { name: 'stop', available: false, reasonCode, reason: `Refused: ${reasonCode}` },
    ];
    const container = () => store.state.resources.find((resource) => resource.id === 'container-1');
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          actionReadinessCatalog: { disconnected: refusal('command_agent_disconnected') },
          resources: [
            { id: 'container-1', type: 'app-container', name: 'web', status: 'running' },
            {
              id: 'container-2',
              type: 'app-container',
              name: 'db',
              status: 'running',
              actionReadinessRef: 'disconnected',
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });
      expect(container()?.actionReadiness).toBeUndefined();
      expect(
        store.state.resources.find((resource) => resource.id === 'container-2')?.actionReadiness,
      ).toEqual(refusal('command_agent_disconnected'));

      // The refusal arrives in a delta; the catalog entry rides the same frame.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          actionReadinessCatalog: {
            disconnected: refusal('command_agent_disconnected'),
            noAgent: refusal('no_command_agent'),
          },
          resourceDelta: {
            upserts: [{ id: 'container-1', actionReadinessRef: 'noAgent' }],
            removed: [],
            order: ['container-1', 'container-2'],
          },
        },
      });
      expect(container()?.actionReadiness).toEqual(refusal('no_command_agent'));

      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          resourceDelta: {
            upserts: [{ id: 'container-1', actionReadinessRef: 'disconnected' }],
            removed: [],
            order: ['container-1', 'container-2'],
          },
        },
      });
      expect(container()?.actionReadiness).toEqual(refusal('command_agent_disconnected'));

      // The agent came back: the patch nulls the ref and the list goes with it.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 400,
          resourceDelta: {
            upserts: [{ id: 'container-1', actionReadinessRef: null }],
            removed: [],
            order: ['container-1', 'container-2'],
          },
        },
      });
      expect(container()?.actionReadiness).toBeUndefined();
      expect(container()?.actionReadinessRef).toBeUndefined();
    } finally {
      dispose();
    }
  });

  it('serves unions from the bounded changed-id history so late consumers catch up incrementally', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [
            { id: 'agent-1', type: 'agent', name: 'agent-1', status: 'online' },
            { id: 'vm-1', type: 'vm', name: 'vm-1', status: 'running' },
            { id: 'vm-2', type: 'vm', name: 'vm-2', status: 'running' },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });
      // version 1: full snapshot — not coverable by the history.
      expect(store.changedResourceIdsSince(0)).toBeNull();

      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: {
            upserts: [{ id: 'vm-1', lastSeen: 200 }],
            removed: [],
            order: ['agent-1', 'vm-1', 'vm-2'],
          },
        },
      });
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          resourceDelta: {
            upserts: [{ id: 'vm-2', lastSeen: 300 }],
            removed: [],
            order: ['agent-1', 'vm-1', 'vm-2'],
          },
        },
      });

      // versions 2 and 3 are delta commits: a consumer still on version 1 gets
      // the union, one on version 2 gets just the last delta, and a current
      // consumer gets null (nothing to catch up).
      expect(store.changedResourceIdsSince(1)).toEqual(new Set(['vm-1', 'vm-2']));
      expect(store.changedResourceIdsSince(2)).toEqual(new Set(['vm-2']));
      expect(store.changedResourceIdsSince(3)).toBeNull();
      // version 1 was a full snapshot, so a span reaching before it is not
      // coverable and must force the caller onto the full-merge path.
      expect(store.changedResourceIdsSince(0)).toBeNull();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [{ id: 'agent-1', type: 'agent', name: 'agent-1', status: 'online' }],
          lastUpdate: 400,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });
      // A later full snapshot invalidates the accumulated history.
      expect(store.changedResourceIdsSince(3)).toBeNull();
      expect(store.changedResourceIdsSince(2)).toBeNull();
    } finally {
      dispose();
    }
  });

  it('applies deltas for same-host rows to the raw server baseline (#1601)', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      // Two server rows sharing a hostname: an agent host and a docker host.
      // Each server row is one display row, so a delta for either ID patches
      // that row and never surfaces a typeless stub.
      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [
            {
              id: 'agent-host-1',
              type: 'agent',
              name: 'docker-01',
              status: 'online',
              lastSeen: 100,
              sources: ['agent'],
            },
            {
              id: 'docker-host-1',
              type: 'agent',
              name: 'docker-01',
              status: 'online',
              lastSeen: 100,
              sources: ['docker'],
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      expect(store.state.resources.map((resource) => resource.id)).toEqual([
        'agent-host-1',
        'docker-host-1',
      ]);

      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: {
            upserts: [{ id: 'docker-host-1', lastSeen: 200 }],
          },
        },
      });

      expect(store.state.resources).toHaveLength(2);
      expect(store.state.resources[1]?.id).toBe('docker-host-1');
      expect(store.state.resources[1]?.lastSeen).toBe(200);
      expect(store.state.resources.every((resource) => Boolean(resource.type))).toBe(true);

      // Removing the agent side server-side must leave the surviving docker
      // host visible.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          resourceDelta: {
            removed: ['agent-host-1'],
            order: ['docker-host-1'],
          },
        },
      });

      expect(store.state.resources).toHaveLength(1);
      expect(store.state.resources[0]?.id).toBe('docker-host-1');
      expect(store.state.resources[0]?.type).toBe('agent');
      expect(store.state.resources[0]?.lastSeen).toBe(200);
    } finally {
      dispose();
    }
  });

  it('coalesces hidden-tab resource deltas into one visible-state reconciliation', async () => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get');
    visibility.mockReturnValue('visible');
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          resources: [
            {
              id: 'vm-1',
              type: 'vm',
              name: 'vm-1',
              status: 'running',
              cpu: { current: 10 },
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      visibility.mockReturnValue('hidden');
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: { upserts: [{ id: 'vm-1', cpu: { current: 20 } }] },
        },
      });
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          resourceDelta: { upserts: [{ id: 'vm-1', cpu: { current: 30 } }] },
        },
      });

      expect(store.state.resources[0]?.cpu?.current).toBe(10);
      expect(store.state.lastUpdate).toBe(300);

      visibility.mockReturnValue('visible');
      document.dispatchEvent(new Event('visibilitychange'));

      expect(store.state.resources[0]?.cpu?.current).toBe(30);
    } finally {
      dispose();
      visibility.mockRestore();
    }
  });

  it('defers resource deltas while the operator scrolls and flushes at scroll idle', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          resources: [
            {
              id: 'vm-1',
              type: 'vm',
              name: 'vm-1',
              status: 'running',
              cpu: { current: 10 },
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      // A tick arriving mid-gesture must not reconcile the estate.
      window.dispatchEvent(new Event('scroll'));
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: { upserts: [{ id: 'vm-1', cpu: { current: 20 } }] },
        },
      });
      expect(store.state.resources[0]?.cpu?.current).toBe(10);

      // Scrolling continues: the idle recheck re-arms instead of flushing.
      vi.advanceTimersByTime(200);
      window.dispatchEvent(new Event('scroll'));
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          resourceDelta: { upserts: [{ id: 'vm-1', cpu: { current: 30 } }] },
        },
      });
      vi.advanceTimersByTime(200);
      expect(store.state.resources[0]?.cpu?.current).toBe(10);
      // The realtime tick token defers too, so downstream consumers keyed on
      // it stay quiescent through the gesture.
      expect(store.state.lastUpdate).toBe(100);

      // Gesture idle: both deferred ticks land as one coalesced reconciliation.
      vi.advanceTimersByTime(600);
      expect(store.state.resources[0]?.cpu?.current).toBe(30);
      expect(store.state.lastUpdate).toBe(300);
    } finally {
      dispose();
    }
  });

  describe('a large tick', () => {
    const ids = Array.from({ length: 500 }, (_, index) => `vm-${index}`);
    const largeTick = (cpu: number, lastUpdate: number) => ({
      type: 'rawData',
      data: {
        lastUpdate,
        resourceDelta: { upserts: ids.map((id) => ({ id, cpu: { current: cpu } })) },
      },
    });
    const startLargeStore = async () => {
      const harness = await createStoreHarness();
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          lastUpdate: 1,
          resources: ids.map((id) => ({ id, type: 'vm', name: id, cpu: { current: 1 } })),
        },
      });
      return harness;
    };

    it('takes in its rows at once and redraws the pages in a task of its own', async () => {
      const { store, dispose } = await startLargeStore();
      const before = store.resourceChange().version;
      expect(store.state.lastUpdate).toBe(1);

      emitMessage(largeTick(50, 2));
      expect(store.state.resources[499].cpu?.current).toBe(50);
      expect(store.resourceChange().version).toBe(before);
      expect(store.state.lastUpdate).toBe(1);
      // A page that reads the rows in between can already catch up on them.
      expect(store.changedResourceIdsSince(before)?.size).toBe(500);

      vi.advanceTimersByTime(0);
      expect(store.resourceChange().version).toBe(before + 1);
      expect(store.resourceChange().changedIds?.size).toBe(500);
      expect(store.state.lastUpdate).toBe(2);
      dispose();
    });

    it('goes out with a small tick that lands before its redraw', async () => {
      const { store, dispose } = await startLargeStore();
      const before = store.resourceChange().version;
      emitMessage(largeTick(50, 2));
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 3,
          resourceDelta: { upserts: [{ id: 'vm-7', cpu: { current: 70 } }] },
        },
      });
      expect(store.resourceChange().version).toBe(before + 2);
      expect(store.state.lastUpdate).toBe(3);
      expect(store.changedResourceIdsSince(before)?.size).toBe(500);

      const published = store.resourceChange();
      vi.advanceTimersByTime(1000);
      expect(store.resourceChange()).toBe(published);
      expect(store.state.lastUpdate).toBe(3);
      dispose();
    });

    it('waits with the redraw while the operator types', async () => {
      const { store, dispose } = await startLargeStore();
      const before = store.resourceChange().version;
      emitMessage(largeTick(50, 2));
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a' }));
      vi.advanceTimersByTime(100);
      expect(store.resourceChange().version).toBe(before);

      vi.advanceTimersByTime(700);
      expect(store.resourceChange().version).toBe(before + 1);
      expect(store.state.lastUpdate).toBe(2);
      dispose();
    });

    it('is dropped with the organization it belongs to', async () => {
      const { store, dispose } = await startLargeStore();
      emitMessage(largeTick(50, 2));
      store.switchUrl('ws://localhost/ws', { organizationChanged: true });
      const cleared = store.resourceChange();
      expect(cleared.changedIds).toBeNull();
      vi.advanceTimersByTime(1000);
      expect(store.resourceChange()).toBe(cleared);
      expect(store.state.lastUpdate).not.toBe(2);
      dispose();
    });
  });

  it('defers resource deltas while the operator types and flushes at input idle', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          resources: [
            {
              id: 'vm-1',
              type: 'vm',
              name: 'vm-1',
              status: 'running',
              cpu: { current: 10 },
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      // A tick landing mid-keystroke must not delay the input's response.
      window.dispatchEvent(new Event('keydown'));
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: { upserts: [{ id: 'vm-1', cpu: { current: 20 } }] },
        },
      });
      expect(store.state.resources[0]?.cpu?.current).toBe(10);

      // A pointer press extends the same input-active window.
      vi.advanceTimersByTime(200);
      window.dispatchEvent(new Event('pointerdown'));
      vi.advanceTimersByTime(200);
      expect(store.state.resources[0]?.cpu?.current).toBe(10);

      vi.advanceTimersByTime(600);
      expect(store.state.resources[0]?.cpu?.current).toBe(20);
      expect(store.state.lastUpdate).toBe(200);
    } finally {
      dispose();
    }
  });

  it('holds hidden-tab deferrals through an active scroll and lands them at idle', async () => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get');
    visibility.mockReturnValue('visible');
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          resources: [
            {
              id: 'vm-1',
              type: 'vm',
              name: 'vm-1',
              status: 'running',
              cpu: { current: 10 },
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      visibility.mockReturnValue('hidden');
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: { upserts: [{ id: 'vm-1', cpu: { current: 20 } }] },
        },
      });

      // The tab returns while the operator is already scrolling: the deferred
      // tick must wait for scroll idle rather than landing mid-gesture.
      window.dispatchEvent(new Event('scroll'));
      visibility.mockReturnValue('visible');
      document.dispatchEvent(new Event('visibilitychange'));
      expect(store.state.resources[0]?.cpu?.current).toBe(10);

      vi.advanceTimersByTime(600);
      expect(store.state.resources[0]?.cpu?.current).toBe(20);
    } finally {
      dispose();
      visibility.mockRestore();
    }
  });

  it('drains scroll-queued deltas in arrival order before a hidden-tab tick applies', async () => {
    const visibility = vi.spyOn(document, 'visibilityState', 'get');
    visibility.mockReturnValue('visible');
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          resources: [
            {
              id: 'vm-1',
              type: 'vm',
              name: 'vm-1',
              status: 'running',
              cpu: { current: 10 },
              memory: { used: 1 },
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      // Tick A queues mid-scroll with a memory change tick B does not carry.
      window.dispatchEvent(new Event('scroll'));
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: { upserts: [{ id: 'vm-1', cpu: { current: 20 }, memory: { used: 5 } }] },
        },
      });

      // Tick B arrives hidden and applies in place — A must drain first so the
      // baseline never sees B's older sibling fields overwrite A's.
      visibility.mockReturnValue('hidden');
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          resourceDelta: { upserts: [{ id: 'vm-1', cpu: { current: 30 } }] },
        },
      });
      expect(store.state.resources[0]?.cpu?.current).toBe(10);

      vi.advanceTimersByTime(600);
      visibility.mockReturnValue('visible');
      document.dispatchEvent(new Event('visibilitychange'));

      expect(store.state.resources[0]?.cpu?.current).toBe(30);
      expect(store.state.resources[0]?.memory?.used).toBe(5);
    } finally {
      dispose();
      visibility.mockRestore();
    }
  });

  it('defers the reporting projection during scroll and applies only the latest payload', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [{ id: 'infra-1', name: 'old' }],
          resources: [],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });
      expect(store.state.connectedInfrastructure[0]?.name).toBe('old');

      window.dispatchEvent(new Event('scroll'));
      emitMessage({
        type: 'rawData',
        data: { lastUpdate: 200, connectedInfrastructure: [{ id: 'infra-1', name: 'mid' }] },
      });
      vi.advanceTimersByTime(200);
      window.dispatchEvent(new Event('scroll'));
      emitMessage({
        type: 'rawData',
        data: { lastUpdate: 300, connectedInfrastructure: [{ id: 'infra-1', name: 'new' }] },
      });
      expect(store.state.connectedInfrastructure[0]?.name).toBe('old');

      vi.advanceTimersByTime(800);
      expect(store.state.connectedInfrastructure[0]?.name).toBe('new');
    } finally {
      dispose();
    }
  });

  it('expands policyRef and aiSafeSummaryRef from the state catalogs at ingestion', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          policyCatalog: {
            pol1: {
              sensitivity: 'sensitive',
              routing: { scope: 'local-first', redact: ['hostname'] },
            },
          },
          aiSafeSummaryCatalog: {
            sum1: 'storage resource; status online; redacted for cloud summary',
          },
          resources: [
            {
              id: 'storage-1',
              type: 'storage',
              name: 'tank',
              status: 'online',
              policyRef: 'pol1',
              aiSafeSummaryRef: 'sum1',
            },
            { id: 'vm-1', type: 'vm', name: 'vm-1', status: 'running' },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      const storage = store.state.resources.find((resource) => resource.id === 'storage-1');
      expect(storage?.policy?.sensitivity).toBe('sensitive');
      expect(storage?.policy?.routing?.redact).toEqual(['hostname']);
      expect(storage?.aiSafeSummary).toBe(
        'storage resource; status online; redacted for cloud summary',
      );
      // A row without refs still synthesizes the default posture.
      const vm = store.state.resources.find((resource) => resource.id === 'vm-1');
      expect(vm?.policy?.sensitivity).toBe('internal');

      // A posture change moves the ref; the catalog change rides the same
      // frame and the patched row re-expands from the new entry.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          policyCatalog: {
            pol1: {
              sensitivity: 'sensitive',
              routing: { scope: 'local-first', redact: ['hostname'] },
            },
            pol2: { sensitivity: 'public', routing: { scope: 'cloud-summary' } },
          },
          resourceDelta: { upserts: [{ id: 'storage-1', policyRef: 'pol2' }] },
        },
      });
      const storageAfter = store.state.resources.find((resource) => resource.id === 'storage-1');
      expect(storageAfter?.policy?.sensitivity).toBe('public');
    } finally {
      dispose();
    }
  });

  it('applies infrastructure merge-patch deltas touching only changed items', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [
            { id: 'infra-1', name: 'host-1', status: 'online', lastSeen: 100 },
            { id: 'infra-2', name: 'host-2', status: 'online', lastSeen: 100 },
          ],
          resources: [],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });
      const { unwrap } = await import('solid-js/store');
      const untouchedBefore = unwrap(store.state.connectedInfrastructure)[1];

      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          connectedInfrastructureDelta: { upserts: [{ id: 'infra-1', lastSeen: 200 }] },
        },
      });

      expect(store.state.connectedInfrastructure[0]?.lastSeen).toBe(200);
      expect(store.state.connectedInfrastructure[0]?.name).toBe('host-1');
      // The untouched item keeps its store identity: the sync hands reconcile
      // reference-equal objects so it never deep-walks the rest.
      expect(unwrap(store.state.connectedInfrastructure)[1]).toBe(untouchedBefore);

      // Removal and reorder ride the same keyed payload.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          connectedInfrastructureDelta: {
            upserts: [{ id: 'infra-3', name: 'host-3', status: 'online', lastSeen: 300 }],
            removed: ['infra-1'],
            order: ['infra-3', 'infra-2'],
          },
        },
      });
      expect(store.state.connectedInfrastructure.map((item) => item.id)).toEqual([
        'infra-3',
        'infra-2',
      ]);
    } finally {
      dispose();
    }
  });

  it('requests recovery for infrastructure deltas without a projection baseline', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      // No full payload has delivered connectedInfrastructure on this socket.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          connectedInfrastructureDelta: { upserts: [{ id: 'infra-1', lastSeen: 200 }] },
        },
      });
      expect(store.state.connectedInfrastructure).toEqual([]);
      expect(sentMessageTypes()).toContain('requestData');
    } finally {
      dispose();
    }
  });

  it('defers infrastructure deltas during operator input and coalesces them at idle', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [
            { id: 'infra-1', name: 'host-1', status: 'online', lastSeen: 100 },
          ],
          resources: [],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      window.dispatchEvent(new Event('scroll'));
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          connectedInfrastructureDelta: { upserts: [{ id: 'infra-1', lastSeen: 200 }] },
        },
      });
      vi.advanceTimersByTime(200);
      window.dispatchEvent(new Event('scroll'));
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          connectedInfrastructureDelta: { upserts: [{ id: 'infra-1', lastSeen: 300 }] },
        },
      });
      expect(store.state.connectedInfrastructure[0]?.lastSeen).toBe(100);

      vi.advanceTimersByTime(800);
      expect(store.state.connectedInfrastructure[0]?.lastSeen).toBe(300);
    } finally {
      dispose();
    }
  });

  it('applies alert deltas immediately even while operator input is active', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          resources: [],
          lastUpdate: 100,
          activeAlerts: [
            { id: 'alert-1', type: 'cpu', level: 'warning', resourceId: 'vm-1', value: 85 },
          ],
          recentlyResolved: [],
        },
      });
      expect(store.state.activeAlerts).toHaveLength(1);
      expect(store.state.activeAlerts[0]?.level).toBe('warning');

      // Alert lifecycle truth does not wait for input idle: a delta arriving
      // mid-gesture escalates and adds alerts immediately.
      window.dispatchEvent(new Event('scroll'));
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          activeAlertsDelta: {
            upserts: [
              { id: 'alert-1', level: 'critical', value: 97 },
              { id: 'alert-2', type: 'memory', level: 'warning', resourceId: 'vm-2', value: 91 },
            ],
          },
        },
      });
      const byId = new Map(store.state.activeAlerts.map((alert) => [alert.id, alert]));
      expect(byId.get('alert-1')?.level).toBe('critical');
      expect(byId.get('alert-1')?.value).toBe(97);
      expect(byId.get('alert-1')?.resourceId).toBe('vm-1');
      expect(byId.get('alert-2')?.level).toBe('warning');

      // Resolution rides the same payload and is equally immediate.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 300,
          activeAlertsDelta: { removed: ['alert-1'] },
        },
      });
      expect(store.state.activeAlerts.map((alert) => alert.id)).toEqual(['alert-2']);
    } finally {
      dispose();
    }
  });

  it('requests recovery for alert deltas without an alert baseline', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          activeAlertsDelta: { upserts: [{ id: 'alert-1', level: 'warning' }] },
        },
      });
      expect(store.state.activeAlerts).toEqual([]);
      expect(sentMessageTypes()).toContain('requestData');
    } finally {
      dispose();
    }
  });

  describe('active alert payloads replace the stored alert', () => {
    // A threshold alert held below its trigger, as the socket sends it: the
    // breach stays in value/message and the reading evaluated now rides in
    // metricStatus.
    const heldTemperatureAlert = (): Record<string, unknown> => ({
      id: 'pve2-temperature',
      type: 'temperature',
      level: 'warning',
      resourceId: 'node:pve2',
      resourceName: 'pve2',
      node: 'pve2',
      nodeDisplayName: 'PVE Two',
      instance: 'pve2',
      message: 'Node temperature at 95°C',
      value: 95,
      threshold: 80,
      startTime: '2026-10-06T10:00:00Z',
      acknowledged: false,
      metadata: { resourceType: 'Node', unit: '°C', probe: 'cpu.package' },
      metricStatus: {
        phase: 'latched',
        value: 78,
        observedAt: '2026-10-06T10:05:00Z',
        trigger: 80,
        recovery: 75,
        unit: '°C',
      },
    });

    // The same alert as the backend restores it after a restart: no live
    // status until the next evaluation.
    const restoredTemperatureAlert = (): Record<string, unknown> => {
      const alert = heldTemperatureAlert();
      delete alert.metricStatus;
      return alert;
    };

    const emitActiveAlerts = (lastUpdate: number, activeAlerts: unknown[]) =>
      emitMessage({ type: 'rawData', data: { lastUpdate, activeAlerts } });

    const emitInitialAlerts = (activeAlerts: unknown[]) =>
      emitMessage({
        type: 'initialState',
        data: { resources: [], lastUpdate: 100, activeAlerts, recentlyResolved: [] },
      });

    it('drops a live status, display name and metadata that a snapshot omits', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        emitInitialAlerts([heldTemperatureAlert()]);
        expect(store.activeAlerts['pve2-temperature']?.metricStatus?.value).toBe(78);

        emitActiveAlerts(200, [restoredTemperatureAlert()]);
        const restored = store.activeAlerts['pve2-temperature'];
        expect(restored).not.toHaveProperty('metricStatus');
        expect(restored?.value).toBe(95);
        expect(store.state.activeAlerts[0]).not.toHaveProperty('metricStatus');

        const renamed = restoredTemperatureAlert();
        delete renamed.nodeDisplayName;
        renamed.metadata = { resourceType: 'Node', unit: '°C' };
        emitActiveAlerts(300, [renamed]);
        expect(store.activeAlerts['pve2-temperature']).not.toHaveProperty('nodeDisplayName');
        expect(store.activeAlerts['pve2-temperature']?.metadata).toEqual({
          resourceType: 'Node',
          unit: '°C',
        });

        delete renamed.metadata;
        emitActiveAlerts(400, [renamed]);
        expect(store.activeAlerts['pve2-temperature']).not.toHaveProperty('metadata');
      } finally {
        dispose();
      }
    });

    it('drops a live status that a keyed delta deletes', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        emitInitialAlerts([heldTemperatureAlert()]);

        emitMessage({
          type: 'rawData',
          data: {
            lastUpdate: 200,
            activeAlertsDelta: {
              upserts: [{ id: 'pve2-temperature', metricStatus: null, nodeDisplayName: null }],
            },
          },
        });
        const stored = store.activeAlerts['pve2-temperature'];
        expect(stored).not.toHaveProperty('metricStatus');
        expect(stored).not.toHaveProperty('nodeDisplayName');
        expect(stored?.message).toBe('Node temperature at 95°C');
      } finally {
        dispose();
      }
    });

    it('drops a live status that REST recovery omits', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        emitInitialAlerts([heldTemperatureAlert()]);

        apiFetchJSONMock.mockResolvedValueOnce([restoredTemperatureAlert()]);
        await expect(store.refreshActiveAlerts()).resolves.toBe(true);
        expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/alerts/active');
        expect(store.activeAlerts['pve2-temperature']).not.toHaveProperty('metricStatus');
      } finally {
        dispose();
      }
    });

    it('clears acknowledgement fields when the server reports an unacknowledge', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        emitInitialAlerts([
          {
            ...restoredTemperatureAlert(),
            acknowledged: true,
            ackTime: '2026-10-06T10:06:00Z',
            ackUser: 'admin',
          },
        ]);
        expect(store.activeAlerts['pve2-temperature']?.ackUser).toBe('admin');

        // Unacknowledged from another session: the payload omits both fields.
        emitActiveAlerts(200, [restoredTemperatureAlert()]);
        const stored = store.activeAlerts['pve2-temperature'];
        expect(stored?.acknowledged).toBe(false);
        expect(stored).not.toHaveProperty('ackTime');
        expect(stored).not.toHaveProperty('ackUser');
      } finally {
        dispose();
      }
    });

    it('holds a local acknowledge and unacknowledge until the server confirms each', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        const id = 'pve2-temperature';
        const acknowledged = {
          ...restoredTemperatureAlert(),
          acknowledged: true,
          ackTime: '2026-10-06T10:06:01Z',
          ackUser: 'admin',
        };
        emitInitialAlerts([restoredTemperatureAlert()]);

        store.updateAlert(id, {
          acknowledged: true,
          ackTime: '2026-10-06T10:06:00Z',
          ackUser: undefined,
        });
        emitActiveAlerts(200, [restoredTemperatureAlert()]);
        expect(store.activeAlerts[id]?.acknowledged).toBe(true);

        emitActiveAlerts(300, [acknowledged]);
        expect(store.activeAlerts[id]).toMatchObject({
          acknowledged: true,
          ackTime: '2026-10-06T10:06:01Z',
          ackUser: 'admin',
        });

        store.updateAlert(id, { acknowledged: false, ackTime: undefined, ackUser: undefined });
        emitActiveAlerts(400, [acknowledged]);
        expect(store.activeAlerts[id]?.acknowledged).toBe(false);
        expect(store.activeAlerts[id]).not.toHaveProperty('ackUser');

        emitActiveAlerts(500, [restoredTemperatureAlert()]);
        expect(store.activeAlerts[id]?.acknowledged).toBe(false);
        expect(store.activeAlerts[id]).not.toHaveProperty('ackTime');
        expect(store.activeAlerts[id]).not.toHaveProperty('ackUser');
      } finally {
        dispose();
      }
    });

    it('lets a remote unacknowledge through when the acknowledge broadcast beat its response', async () => {
      const { store, dispose } = await createStoreHarness();
      const { notificationStore } = await import('@/stores/notifications');
      const notifyError = vi.spyOn(notificationStore, 'error');
      try {
        await waitForOpenTick();
        const id = 'pve2-temperature';
        emitInitialAlerts([restoredTemperatureAlert()]);

        // The acknowledge request's own broadcast lands before its response.
        emitActiveAlerts(200, [
          {
            ...restoredTemperatureAlert(),
            acknowledged: true,
            ackTime: '2026-10-06T10:06:01Z',
            ackUser: 'admin',
          },
        ]);
        store.updateAlert(id, {
          acknowledged: true,
          ackTime: '2026-10-06T10:06:02Z',
          ackUser: undefined,
        });
        expect(store.activeAlerts[id]).toMatchObject({
          acknowledged: true,
          ackTime: '2026-10-06T10:06:01Z',
          ackUser: 'admin',
        });

        // Unacknowledged from another session before any further payload.
        emitActiveAlerts(300, [restoredTemperatureAlert()]);
        expect(store.activeAlerts[id]?.acknowledged).toBe(false);

        vi.advanceTimersByTime(15_000);
        expect(notifyError).not.toHaveBeenCalled();
        expect(apiFetchJSONMock).not.toHaveBeenCalled();
      } finally {
        notifyError.mockRestore();
        dispose();
      }
    });

    it('fetches the current alerts when the server never confirms a local acknowledge', async () => {
      const { store, dispose } = await createStoreHarness();
      const { notificationStore } = await import('@/stores/notifications');
      const notifyError = vi.spyOn(notificationStore, 'error');
      try {
        await waitForOpenTick();
        const id = 'pve2-temperature';
        emitInitialAlerts([restoredTemperatureAlert()]);

        store.updateAlert(id, {
          acknowledged: true,
          ackTime: '2026-10-06T10:06:00Z',
          ackUser: undefined,
        });
        // Unacknowledged elsewhere before this acknowledge was ever confirmed:
        // indistinguishable from a stale payload, so the guard holds it back.
        emitActiveAlerts(200, [restoredTemperatureAlert()]);
        expect(store.activeAlerts[id]?.acknowledged).toBe(true);

        apiFetchJSONMock.mockResolvedValueOnce([restoredTemperatureAlert()]);
        vi.advanceTimersByTime(15_000);
        await flushMicrotasks();
        expect(notifyError).toHaveBeenCalledOnce();
        expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/alerts/active');
        expect(store.activeAlerts[id]?.acknowledged).toBe(false);
        expect(store.activeAlerts[id]).not.toHaveProperty('ackTime');
      } finally {
        notifyError.mockRestore();
        dispose();
      }
    });

    const cpuAlert = (): Record<string, unknown> => ({
      ...restoredTemperatureAlert(),
      id: 'pve2-cpu',
      type: 'cpu',
      message: 'Node CPU at 95%',
    });

    const deferRecovery = () => {
      let resolve: (alerts: unknown[]) => void = () => {};
      apiFetchJSONMock.mockReturnValueOnce(
        new Promise((done) => {
          resolve = done;
        }),
      );
      return (alerts: unknown[]) => resolve(alerts);
    };

    it('replaces a REST recovery in flight during a local acknowledge with a fresh one', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        const id = 'pve2-temperature';
        // Acknowledged by another session, then restored there: REST captures
        // the restore before this tab's acknowledge reaches the server.
        emitInitialAlerts([
          {
            ...restoredTemperatureAlert(),
            acknowledged: true,
            ackTime: '2026-10-06T10:06:01Z',
            ackUser: 'operator',
          },
          cpuAlert(),
        ]);
        const resolveStale = deferRecovery();
        const stale = store.refreshActiveAlerts();
        store.updateAlert(id, {
          acknowledged: true,
          ackTime: '2026-10-06T10:06:02Z',
          ackUser: undefined,
        });

        const resolveFresh = deferRecovery();
        resolveStale([restoredTemperatureAlert(), cpuAlert()]);
        await expect(stale).resolves.toBe(false);
        await flushMicrotasks();
        expect(store.activeAlerts[id]?.acknowledged).toBe(true);
        expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);

        // The fresh request reports what happened after the acknowledge,
        // here the alert resolving and the CPU alert being acknowledged.
        resolveFresh([{ ...cpuAlert(), acknowledged: true, ackUser: 'operator' }]);
        await flushMicrotasks();
        expect(store.activeAlerts[id]).toBeUndefined();
        expect(store.activeAlerts['pve2-cpu']).toMatchObject({
          acknowledged: true,
          ackUser: 'operator',
        });
      } finally {
        dispose();
      }
    });

    it('lets the give-up re-sync land when another alert is acknowledged meanwhile', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        const id = 'pve2-temperature';
        const acknowledgedCpu = { ...cpuAlert(), acknowledged: true, ackUser: 'admin' };
        emitInitialAlerts([restoredTemperatureAlert(), cpuAlert()]);

        store.updateAlert(id, {
          acknowledged: true,
          ackTime: '2026-10-06T10:06:00Z',
          ackUser: undefined,
        });
        // The CPU alert's acknowledge broadcast arrives before its response.
        emitActiveAlerts(200, [restoredTemperatureAlert(), acknowledgedCpu]);
        expect(store.activeAlerts[id]?.acknowledged).toBe(true);

        const resolveResync = deferRecovery();
        vi.advanceTimersByTime(15_000);
        expect(apiFetchJSONMock).toHaveBeenCalledOnce();
        store.updateAlert('pve2-cpu', {
          acknowledged: true,
          ackTime: '2026-10-06T10:20:00Z',
          ackUser: undefined,
        });
        apiFetchJSONMock.mockResolvedValueOnce([restoredTemperatureAlert(), acknowledgedCpu]);
        resolveResync([restoredTemperatureAlert(), acknowledgedCpu]);
        await flushMicrotasks(12);
        expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);
        expect(store.activeAlerts[id]?.acknowledged).toBe(false);
        expect(store.activeAlerts['pve2-cpu']).toMatchObject({
          acknowledged: true,
          ackUser: 'admin',
        });
      } finally {
        dispose();
      }
    });

    it('fetches again when the recovery in flight at the give-up is fenced out', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        const id = 'pve2-temperature';
        emitInitialAlerts([restoredTemperatureAlert()]);
        store.updateAlert(id, {
          acknowledged: true,
          ackTime: '2026-10-06T10:06:00Z',
          ackUser: undefined,
        });

        // A recovery starts after the acknowledge, then an unacknowledge from
        // another session lands over the socket and fences it out.
        const resolveFenced = deferRecovery();
        void store.refreshActiveAlerts();
        emitActiveAlerts(200, [restoredTemperatureAlert()]);
        expect(store.activeAlerts[id]?.acknowledged).toBe(true);

        apiFetchJSONMock.mockResolvedValueOnce([restoredTemperatureAlert()]);
        vi.advanceTimersByTime(15_000);
        resolveFenced([{ ...restoredTemperatureAlert(), acknowledged: true, ackUser: 'admin' }]);
        await flushMicrotasks(12);
        expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);
        expect(store.activeAlerts[id]?.acknowledged).toBe(false);
      } finally {
        dispose();
      }
    });

    it('drops a recovery that predates a held acknowledge when the hold gives up', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        const id = 'pve2-temperature';
        emitInitialAlerts([restoredTemperatureAlert()]);
        const resolveStale = deferRecovery();
        void store.refreshActiveAlerts();

        store.updateAlert(id, {
          acknowledged: true,
          ackTime: '2026-10-06T10:06:00Z',
          ackUser: undefined,
        });
        // No confirming payload arrives before the hold gives up.
        apiFetchJSONMock.mockResolvedValueOnce([
          {
            ...restoredTemperatureAlert(),
            acknowledged: true,
            ackTime: '2026-10-06T10:06:01Z',
            ackUser: 'admin',
          },
        ]);
        vi.advanceTimersByTime(15_000);
        resolveStale([restoredTemperatureAlert()]);
        await flushMicrotasks(12);
        expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);
        expect(store.activeAlerts[id]).toMatchObject({ acknowledged: true, ackUser: 'admin' });
      } finally {
        dispose();
      }
    });

    it('keeps the record a local update replaced intact for rollback', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        const id = 'pve2-temperature';
        const record = {
          id: 'alert:pve2-temperature',
          canonicalSpecId: 'temperature',
          subjectResourceId: 'node:pve2',
          state: 'open',
          severity: 'warning',
          firstObservedAt: '2026-10-06T10:00:00Z',
          lastObservedAt: '2026-10-06T10:05:00Z',
          stateChangedAt: '2026-10-06T10:00:00Z',
          acknowledgement: { at: '2026-10-06T10:01:00Z', by: 'admin' },
          evidenceIds: ['evidence-1'],
          causeKey: 'pve2-temperature',
          relatedResourceIds: [],
        };
        emitInitialAlerts([{ ...restoredTemperatureAlert(), operationalRecord: record }]);

        // As a snooze does: the optimistic record reuses nested values of the
        // record it keeps for rollback.
        const previous = store.activeAlerts[id]?.operationalRecord;
        if (!previous) throw new Error('expected an operational record');
        store.updateAlert(id, {
          operationalRecord: {
            ...previous,
            state: 'suppressed',
            suppression: {
              at: '2026-10-06T10:06:00Z',
              by: 'current-user',
              reason: 'user_snooze',
              expiresAt: '2026-10-06T11:06:00Z',
            },
          },
        });

        emitActiveAlerts(200, [
          {
            ...restoredTemperatureAlert(),
            operationalRecord: {
              ...record,
              acknowledgement: { at: '2026-10-06T10:07:00Z', by: 'operator' },
              evidenceIds: ['evidence-1', 'evidence-2'],
            },
          },
        ]);
        expect(store.activeAlerts[id]?.operationalRecord?.acknowledgement?.by).toBe('operator');
        expect(previous.acknowledgement).toEqual({ at: '2026-10-06T10:01:00Z', by: 'admin' });
        expect([...previous.evidenceIds]).toEqual(['evidence-1']);
      } finally {
        dispose();
      }
    });

    it('leaves unchanged alerts and unchanged nested fields quiet', async () => {
      const { store, dispose } = await createStoreHarness();
      let disposeTracking = () => {};
      try {
        await waitForOpenTick();
        const cpuAlert = (): Record<string, unknown> => ({
          ...heldTemperatureAlert(),
          id: 'pve1-cpu',
          type: 'cpu',
          resourceId: 'node:pve1',
          metricStatus: {
            phase: 'breaching',
            value: 93,
            observedAt: '2026-10-06T10:05:00Z',
            trigger: 90,
            recovery: 85,
          },
        });
        emitInitialAlerts([heldTemperatureAlert(), cpuAlert()]);

        let temperatureRuns = 0;
        let cpuRuns = 0;
        createRoot((d) => {
          disposeTracking = d;
          createComputed(() => {
            void store.activeAlerts['pve2-temperature']?.metricStatus?.value;
            temperatureRuns += 1;
          });
          createComputed(() => {
            void store.activeAlerts['pve1-cpu']?.metricStatus?.value;
            cpuRuns += 1;
          });
        });
        const cpuBefore = store.activeAlerts['pve1-cpu'];
        const cpuStatusBefore = cpuBefore?.metricStatus;

        const cooler = heldTemperatureAlert();
        cooler.metricStatus = { ...(cooler.metricStatus as object), value: 77 };
        emitActiveAlerts(200, [cooler, cpuAlert()]);

        expect(store.activeAlerts['pve2-temperature']?.metricStatus?.value).toBe(77);
        expect(temperatureRuns).toBe(2);
        expect(cpuRuns).toBe(1);
        expect(store.activeAlerts['pve1-cpu']).toBe(cpuBefore);
        expect(store.activeAlerts['pve1-cpu']?.metricStatus).toBe(cpuStatusBefore);
      } finally {
        disposeTracking();
        dispose();
      }
    });

    it('drops fields a recently resolved alert payload omits', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();
        const resolved = {
          ...restoredTemperatureAlert(),
          resolvedTime: '2026-10-06T10:10:00Z',
        };
        emitMessage({
          type: 'initialState',
          data: {
            resources: [],
            lastUpdate: 100,
            activeAlerts: [],
            recentlyResolved: [{ ...resolved, nodeDisplayName: 'PVE Two' }],
          },
        });
        expect(store.recentlyResolved['pve2-temperature']?.nodeDisplayName).toBe('PVE Two');

        const renamed: Record<string, unknown> = { ...resolved };
        delete renamed.nodeDisplayName;
        emitMessage({ type: 'rawData', data: { lastUpdate: 200, recentlyResolved: [renamed] } });
        expect(store.recentlyResolved['pve2-temperature']).not.toHaveProperty('nodeDisplayName');
      } finally {
        dispose();
      }
    });
  });

  it('drops scroll-queued deltas when a full snapshot supersedes their baseline', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      emitMessage({
        type: 'initialState',
        data: {
          resources: [
            {
              id: 'vm-1',
              type: 'vm',
              name: 'vm-1',
              status: 'running',
              cpu: { current: 10 },
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      window.dispatchEvent(new Event('scroll'));
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: { upserts: [{ id: 'vm-1', cpu: { current: 20 } }] },
        },
      });
      expect(store.state.resources[0]?.cpu?.current).toBe(10);

      // A full snapshot replaces the baseline the queued delta referenced.
      emitMessage({
        type: 'rawData',
        data: {
          resources: [
            {
              id: 'vm-1',
              type: 'vm',
              name: 'vm-1',
              status: 'running',
              cpu: { current: 40 },
            },
          ],
          lastUpdate: 300,
        },
      });
      expect(store.state.resources[0]?.cpu?.current).toBe(40);

      // The idle flush must not resurrect the stale queued delta.
      vi.advanceTimersByTime(600);
      expect(store.state.resources[0]?.cpu?.current).toBe(40);
    } finally {
      dispose();
    }
  });

  // Regression: on estates large enough that the full snapshot exceeds the
  // inbound guard (~3100 resources at the ~2.7 KB/resource measured against a
  // real /api/state payload; ~12.8 MB at 5000), the client dropped initialState
  // and asked the server for another one over the same socket. That response is
  // the same oversized frame, so it was dropped too and the UI never hydrated.
  describe('oversized snapshot recovery', () => {
    it('processes a frame sitting exactly on the inbound byte limit', async () => {
      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();

        emitRawMessage(frameOfExactly(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES));
        await flushMicrotasks();

        // Accepted and parsed: no recovery of any kind was triggered.
        expect(apiFetchJSONMock).not.toHaveBeenCalled();
        expect(sentMessageTypes()).not.toContain('requestData');
        expect(store.state.lastUpdate).toBe(1);
      } finally {
        dispose();
      }
    });

    it('hydrates over REST when the snapshot exceeds the inbound byte limit by one byte', async () => {
      apiFetchJSONMock.mockResolvedValue({
        lastUpdate: 500,
        resources: [
          { id: 'agent-host-1', type: 'agent', name: 'host-1', lastSeen: 100 },
          { id: 'agent-host-2', type: 'agent', name: 'host-2', lastSeen: 100 },
        ],
      });

      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();

        emitRawMessage(frameOfExactly(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES + 1));
        await flushMicrotasks();

        expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/state');
        expect(store.state.resources).toHaveLength(2);
        expect(store.state.resources.map((resource) => resource.id)).toEqual([
          'agent-host-1',
          'agent-host-2',
        ]);
        expect(store.initialDataReceived()).toBe(true);
      } finally {
        dispose();
      }
    });

    describe.each([
      ['two-byte', 'é'],
      ['three-byte', '界'],
      ['surrogate-pair', '🌍'],
    ])('%s UTF-8 snapshot boundaries', (_label, character) => {
      it('accepts an exact-limit Unicode frame instead of inventing a lower character ceiling', async () => {
        const frame = unicodeFrameOfExactly(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES, character);
        expect(Buffer.byteLength(frame, 'utf8')).toBe(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES);
        // Exercise the exact-byte path, not either cheap character-count bound.
        expect(frame.length).toBeGreaterThan(Math.floor(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES / 3));
        expect(frame.length).toBeLessThan(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES);

        const { store, dispose } = await createStoreHarness();
        try {
          await waitForOpenTick();
          emitRawMessage(frame);
          await flushMicrotasks();

          expect(store.state.lastUpdate).toBe(1);
          expect(apiFetchJSONMock).not.toHaveBeenCalled();
          expect(sentMessageTypes()).not.toContain('requestData');
        } finally {
          dispose();
        }
      });

      it('rejects one excess byte even though the character count fits, and recovers fresh state', async () => {
        const frame = unicodeFrameOfExactly(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES + 1, character);
        expect(Buffer.byteLength(frame, 'utf8')).toBe(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES + 1);
        expect(frame.length).toBeGreaterThan(Math.floor(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES / 3));
        expect(frame.length).toBeLessThan(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES);
        apiFetchJSONMock.mockResolvedValue({
          lastUpdate: 500,
          resources: [{ id: 'unicode-host', type: 'agent', name: 'hôte-界-🌍', lastSeen: 500 }],
          activeAlerts: [],
          recentlyResolved: [],
        });

        const { store, dispose } = await createStoreHarness();
        try {
          await waitForOpenTick();
          emitRawMessage(frame);
          // The oversized body's timestamp must not be applied before recovery.
          expect(store.state.lastUpdate).not.toBe(1);
          await flushMicrotasks();

          expect(apiFetchJSONMock).toHaveBeenCalledExactlyOnceWith('/api/state');
          expect(store.state.lastUpdate).toBe(500);
          expect(store.state.resources.map(({ id, name }) => ({ id, name }))).toEqual([
            { id: 'unicode-host', name: 'hôte-界-🌍' },
          ]);
          expect(store.initialDataReceived()).toBe(true);
          expect(store.resourceSnapshotReceived()).toBe(true);
          expect(sentMessageTypes()).not.toContain('requestData');
        } finally {
          dispose();
        }
      });
    });

    it('does not treat an independently built REST snapshot as a delta baseline', async () => {
      apiFetchJSONMock.mockResolvedValue({
        lastUpdate: 500,
        resources: [{ id: 'agent-host-1', type: 'agent', name: 'host-1', lastSeen: 100 }],
        connectedInfrastructure: [
          { id: 'infra-1', name: 'host-1', status: 'online', lastSeen: 100 },
        ],
        activeAlerts: [
          { id: 'alert-1', type: 'cpu', level: 'warning', resourceId: 'agent-host-1', value: 85 },
        ],
      });

      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();

        emitRawMessage(frameOfExactly(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES + 1));
        await flushMicrotasks();
        expect(store.state.resources).toHaveLength(1);
        expect(store.state.connectedInfrastructure[0]?.lastSeen).toBe(100);
        expect(store.state.activeAlerts[0]?.level).toBe('warning');

        // The server's withheld snapshot and this later REST response are not
        // guaranteed to be identical, so none of the socket deltas may patch
        // their corresponding REST copies.
        emitMessage({
          type: 'rawData',
          data: {
            lastUpdate: 600,
            resourceDelta: {
              upserts: [{ id: 'agent-host-1', lastSeen: 200 }],
            },
            connectedInfrastructureDelta: {
              upserts: [{ id: 'infra-1', lastSeen: 200 }],
            },
            activeAlertsDelta: {
              upserts: [{ id: 'alert-1', level: 'critical', value: 99 }],
            },
          },
        });
        await flushMicrotasks();

        expect(store.state.resources).toHaveLength(1);
        expect(store.state.resources[0]?.lastSeen).toBe(100);
        expect(store.state.resources[0]?.name).toBe('host-1');
        expect(store.state.connectedInfrastructure[0]?.lastSeen).toBe(100);
        expect(store.state.activeAlerts[0]?.level).toBe('warning');
        expect(store.state.activeAlerts[0]?.value).toBe(85);
        expect(sentMessageTypes()).not.toContain('requestData');
      } finally {
        dispose();
      }
    });

    it('recovers immediately after a reconnect instead of inheriting the throttle', async () => {
      apiFetchJSONMock.mockImplementation((path: string) =>
        path === '/api/alerts/active'
          ? Promise.resolve([])
          : Promise.resolve({
              lastUpdate: 500,
              resources: [{ id: 'agent-host-1', type: 'agent', name: 'host-1', lastSeen: 100 }],
            }),
      );

      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();

        emitRawMessage(frameOfExactly(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES + 1));
        await flushMicrotasks();
        expect(apiFetchJSONMock).toHaveBeenCalledTimes(1);
        expect(store.state.resources).toHaveLength(1);

        // Drop the connection and let the reconnect timer fire.
        mockWsInstance?.onclose?.({ code: 1011, reason: 'network blip' } as CloseEvent);
        vi.advanceTimersByTime(5000);
        await flushMicrotasks();
        await waitForOpenTick();

        // The fresh connection re-sends the same oversized snapshot. Recovery
        // must not be suppressed by the previous connection's throttle window.
        emitRawMessage(frameOfExactly(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES + 1));
        await flushMicrotasks();

        expect(apiFetchJSONMock.mock.calls.filter(([path]) => path === '/api/state')).toHaveLength(
          2,
        );
        expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/alerts/active');
        expect(sentMessageTypes()).not.toContain('requestData');
        expect(store.state.resources).toHaveLength(1);
      } finally {
        dispose();
      }
    });

    it('never re-requests the snapshot over the socket once one was dropped', async () => {
      apiFetchJSONMock.mockRejectedValue(new Error('state endpoint unavailable'));

      const { store, dispose } = await createStoreHarness();
      try {
        await waitForOpenTick();

        emitRawMessage(frameOfExactly(MAX_INBOUND_WEBSOCKET_MESSAGE_BYTES + 1));
        await flushMicrotasks();
        expect(apiFetchJSONMock).toHaveBeenCalledTimes(1);

        // A baseline-less delta arrives while the estate is still unhydrated.
        // The old behaviour asked the socket for another full snapshot, which
        // the guard drops again — an endless 30s retry loop on an empty UI.
        emitMessage({
          type: 'rawData',
          data: {
            lastUpdate: 600,
            resourceDelta: { upserts: [{ id: 'agent-host-1', lastSeen: 200 }] },
          },
        });
        await flushMicrotasks();

        expect(sentMessageTypes()).not.toContain('requestData');
        expect(store.state.resources).toHaveLength(0);

        // Recovery stays throttled rather than hammering the endpoint.
        expect(apiFetchJSONMock).toHaveBeenCalledTimes(1);

        vi.advanceTimersByTime(30001);
        emitMessage({
          type: 'rawData',
          data: {
            lastUpdate: 700,
            resourceDelta: { upserts: [{ id: 'agent-host-1', lastSeen: 300 }] },
          },
        });
        await flushMicrotasks();

        expect(sentMessageTypes()).not.toContain('requestData');
        expect(apiFetchJSONMock.mock.calls.filter(([path]) => path === '/api/state')).toHaveLength(
          2,
        );
        expect(apiFetchJSONMock).toHaveBeenCalledWith('/api/alerts/active');
      } finally {
        dispose();
      }
    });
  });

  it('requests a full snapshot instead of applying a delta without a baseline', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 100,
          resourceDelta: {
            upserts: [{ id: 'agent-1', cpu: { current: 42 } }],
          },
        },
      });

      expect(store.state.resources).toHaveLength(0);
      const sentTypes = (mockWsInstance?.send.mock.calls ?? []).map(
        (call) => JSON.parse(call[0] as string).type,
      );
      expect(sentTypes).toContain('requestData');
    } finally {
      dispose();
    }
  });

  it('preserves connected infrastructure when raw updates omit that projection', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [
            {
              id: 'primary:agent:pve1',
              name: 'pve1',
              displayName: 'pve1',
              status: 'active',
              healthStatus: 'online',
              surfaces: [{ id: 'pve:pve1', kind: 'proxmox', label: 'PVE data' }],
            },
          ],
          resources: [{ id: 'node-1', type: 'agent', name: 'pve1', status: 'online' }],
          lastUpdate: 1739059200000,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      emitMessage({
        type: 'rawData',
        data: {
          resources: [
            { id: 'node-1', type: 'agent', name: 'pve1', status: 'online' },
            { id: 'vm-101', type: 'vm', name: 'web-server', status: 'running' },
          ],
          lastUpdate: 1739059260000,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      expect(store.state.connectedInfrastructure).toHaveLength(1);
      expect(store.state.connectedInfrastructure[0]?.id).toBe('primary:agent:pve1');
      expect(store.state.resources).toHaveLength(2);
    } finally {
      dispose();
    }
  });

  it('preserves canonical resource details when realtime payloads are thinner', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [
            {
              id: 'node-1',
              type: 'agent',
              name: 'West Production A',
              displayName: 'West Production A',
              platformId: 'west-production-a',
              platformType: 'proxmox-pve',
              sourceType: 'hybrid',
              status: 'online',
              lastSeen: Date.now(),
              cpu: { current: 10 },
              diskIO: { readRate: 1250000, writeRate: 640000 },
              platformData: {
                proxmox: {
                  clusterName: 'Core Fabric',
                },
              },
            },
            {
              id: 'pbs-1',
              type: 'pbs',
              name: 'backup-vault',
              displayName: 'backup-vault',
              platformId: 'pbs-main',
              platformType: 'proxmox-pbs',
              sourceType: 'api',
              status: 'online',
              lastSeen: Date.now(),
              platformData: {
                pbs: {
                  hostname: '198.51.100.10',
                  version: '3.2.1',
                  connectionHealth: 'healthy',
                  datastoreCount: 2,
                },
              },
            },
          ],
          lastUpdate: 1739059200000,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      emitMessage({
        type: 'rawData',
        data: {
          connectedInfrastructure: [],
          resources: [
            {
              id: 'node-1',
              type: 'agent',
              name: 'West Production A',
              displayName: 'West Production A',
              platformId: 'west-production-a',
              platformType: 'proxmox-pve',
              sourceType: 'hybrid',
              status: 'online',
              lastSeen: Date.now(),
              cpu: { current: 42 },
              platformData: {},
            },
            {
              id: 'pbs-1',
              type: 'pbs',
              name: 'backup-vault',
              displayName: 'backup-vault',
              platformId: 'pbs-main',
              platformType: 'proxmox-pbs',
              sourceType: 'api',
              status: 'online',
              lastSeen: Date.now(),
              platformData: {
                host: '198.51.100.10',
                version: '3.2.1',
                connectionHealth: 'healthy',
                numDatastores: 2,
              },
            },
          ],
          lastUpdate: 1739059260000,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      const agent = store.state.resources.find((resource) => resource.id === 'node-1');
      const pbs = store.state.resources.find((resource) => resource.id === 'pbs-1');
      expect(agent?.cpu?.current).toBe(42);
      expect(agent?.diskIO).toEqual({ readRate: 1250000, writeRate: 640000 });
      expect(agent?.clusterId).toBe('Core Fabric');
      expect((pbs?.platformData as Record<string, unknown>)?.pbs).toMatchObject({
        hostname: '198.51.100.10',
        version: '3.2.1',
        connectionHealth: 'healthy',
        datastoreCount: 2,
      });
    } finally {
      dispose();
    }
  });

  it('clears availability summary fields a resource delta deletes', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [
            {
              id: 'network-endpoint-shop',
              type: 'network-endpoint',
              name: 'Shop HTTPS',
              platformType: 'availability',
              sourceType: 'api',
              sources: ['availability'],
              status: 'offline',
              lastSeen: 100,
              availability: {
                targetId: 'shop-https',
                address: 'shop.example.test',
                protocol: 'https',
                path: '/health',
                applicationOutcome: 'failed',
                applicationStatusCode: 503,
                applicationFailureCode: 'http_status',
                enabled: true,
                available: false,
                consecutiveFailures: 3,
                lastError: 'HTTP 503 Service Unavailable',
                failureThreshold: 3,
              },
            },
          ],
          lastUpdate: 100,
          activeAlerts: [],
          recentlyResolved: [],
        },
      });

      // The server's JSON merge patch for a recovered check: omitempty fields
      // the new snapshot no longer carries arrive as explicit null deletions.
      emitMessage({
        type: 'rawData',
        data: {
          lastUpdate: 200,
          resourceDelta: {
            upserts: [
              {
                id: 'network-endpoint-shop',
                status: 'online',
                lastSeen: 200,
                availability: {
                  applicationOutcome: 'passed',
                  applicationStatusCode: 200,
                  applicationFailureCode: null,
                  available: true,
                  consecutiveFailures: null,
                  lastError: null,
                  latencyMillis: 41,
                },
              },
            ],
          },
        },
      });

      const endpoint = store.state.resources.find(
        (resource) => resource.id === 'network-endpoint-shop',
      );
      expect(endpoint?.availability).toEqual({
        targetId: 'shop-https',
        address: 'shop.example.test',
        protocol: 'https',
        path: '/health',
        applicationOutcome: 'passed',
        applicationStatusCode: 200,
        enabled: true,
        available: true,
        latencyMillis: 41,
        failureThreshold: 3,
      });
    } finally {
      dispose();
    }
  });

  it('accepts canonical alertResolved websocket payloads', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'alertResolved',
        data: {
          alertIdentifier: 'instance:node:100::metric/cpu',
        },
      });

      expect(store.state.resources).toEqual([]);
    } finally {
      dispose();
    }
  });

  it('keeps state.recentlyResolved aligned with the resolved-alert index', async () => {
    const { store, dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();

      emitMessage({
        type: 'initialState',
        data: {
          connectedInfrastructure: [],
          resources: [],
          lastUpdate: 1739059200000,
          activeAlerts: [],
          recentlyResolved: [
            {
              id: 'resolved-1',
              type: 'cpu',
              level: 'warning',
              resourceId: 'node-1',
              resourceName: 'pve1',
              node: 'pve1',
              instance: 'default',
              message: 'CPU normalized',
              value: 25,
              threshold: 80,
              startTime: '2026-03-15T08:00:00.000Z',
              ackTime: '2026-03-15T08:01:00.000Z',
              ackUser: 'system',
              acknowledged: true,
              resolvedAt: '2026-03-15T08:02:00.000Z',
            },
          ],
        },
      });

      expect(store.state.recentlyResolved).toHaveLength(1);
      expect(store.state.recentlyResolved[0]?.id).toBe('resolved-1');
      expect(store.recentlyResolved['resolved-1']?.id).toBe('resolved-1');
    } finally {
      dispose();
    }
  });

  it('does not create a delayed reconnect socket after store disposal', async () => {
    const { dispose } = await createStoreHarness();
    try {
      await waitForOpenTick();
      expect(MockWebSocket).toHaveBeenCalledTimes(1);

      mockWsInstance?.onclose?.({ code: 1011, reason: 'test disconnect' } as CloseEvent);

      // Dispose before the reconnect timer fires — should cancel reconnection
      dispose();

      vi.advanceTimersByTime(60000);
      await Promise.resolve();

      expect(MockWebSocket).toHaveBeenCalledTimes(1);
    } finally {
      // dispose is idempotent and keeps the test resilient if assertions fail.
      dispose();
    }
  });
});
