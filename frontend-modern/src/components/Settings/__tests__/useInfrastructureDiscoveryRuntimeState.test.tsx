import { createRoot, createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SettingsAPI } from '@/api/settings';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';
import { useInfrastructureDiscoveryRuntimeState } from '../useInfrastructureDiscoveryRuntimeState';

const apiFetchMock = vi.hoisted(() => vi.fn());
const notificationStoreMock = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  info: vi.fn(),
}));

vi.mock('@/utils/apiClient', () => ({
  apiFetch: apiFetchMock,
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: notificationStoreMock,
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: vi.fn(),
    warn: vi.fn(),
    info: vi.fn(),
    debug: vi.fn(),
  },
}));

vi.mock('@/api/settings', () => ({
  SettingsAPI: {
    updateSystemSettings: vi.fn(),
  },
}));

const mountHook = (settingsLoaded = true) => {
  let dispose = () => {};
  let state!: ReturnType<typeof useInfrastructureDiscoveryRuntimeState>;
  const listeners = new Map<string, (data?: unknown) => void>();

  createRoot((d) => {
    dispose = d;
    const [nodes] = createSignal([] as any[]);
    const [discoveryEnabled, setDiscoveryEnabled] = createSignal(false);
    const [discoverySubnet] = createSignal('auto');
    const [discoveryMode, setDiscoveryMode] = createSignal<'auto' | 'custom'>('auto');
    const [discoverySubnetDraft, setDiscoverySubnetDraft] = createSignal('');
    const [lastCustomSubnet, setLastCustomSubnet] = createSignal('');
    const [_discoverySubnetError, setDiscoverySubnetError] = createSignal<string | undefined>(
      undefined,
    );
    const [savingDiscoverySettings, setSavingDiscoverySettings] = createSignal(false);
    const [envOverrides] = createSignal<Record<string, boolean>>({});

    state = useInfrastructureDiscoveryRuntimeState({
      eventBus: {
        on: (event, handler) => {
          listeners.set(event, handler as (data?: unknown) => void);
          return () => listeners.delete(event);
        },
      },
      nodes,
      canReadInfrastructure: () => true,
      discoveryEnabled,
      setDiscoveryEnabled,
      discoverySubnet,
      discoveryMode,
      setDiscoveryMode,
      discoverySubnetDraft,
      setDiscoverySubnetDraft,
      lastCustomSubnet,
      setLastCustomSubnet,
      setDiscoverySubnetError,
      savingDiscoverySettings,
      setSavingDiscoverySettings,
      envOverrides,
      normalizeSubnetList: (value) => value.trim(),
      isValidCIDR: () => true,
      applySavedDiscoverySubnet: () => {},
      hasLoadedSystemSettings: () => settingsLoaded,
    });
  });

  return { dispose, state, emit: (event: string, data?: unknown) => listeners.get(event)?.(data) };
};

describe('useInfrastructureDiscoveryRuntimeState', () => {
  it('does not replace a saved subnet that never loaded', async () => {
    vi.mocked(SettingsAPI.updateSystemSettings).mockClear();
    const { dispose, state } = mountHook(false);

    expect(await state.handleDiscoveryEnabledChange(true)).toBe(false);
    expect(await state.commitDiscoverySubnet('10.0.0.0/24')).toBe(false);
    await state.handleDiscoveryModeChange('custom');

    expect(SettingsAPI.updateSystemSettings).not.toHaveBeenCalled();
    expect(notificationStoreMock.error).toHaveBeenCalledTimes(3);
    dispose();
  });

  afterEach(() => {
    apiFetchMock.mockReset();
    notificationStoreMock.success.mockReset();
    notificationStoreMock.error.mockReset();
    notificationStoreMock.info.mockReset();
  });

  it('asks for the scan result when a live update says it changed', async () => {
    apiFetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        servers: [{ ip: '10.0.0.56', port: 8007, type: 'pbs', version: '3.2' }],
        errors: [],
        updated: 1_700_000_000,
      }),
    });
    const { dispose, state, emit } = mountHook();
    emit('discovery_updated', { timestamp: 1_700_000_000 });

    await vi.waitFor(() => expect(state.discoveredNodes()).toHaveLength(1));
    expect(apiFetchMock).toHaveBeenCalledWith('/api/discover');
    expect(state.discoveredNodes()[0].ip).toBe('10.0.0.56');
    expect(state.discoveryScanStatus().lastResultAt).toBe(1_700_000_000_000);
    dispose();
  });

  it('applies manual discovery results immediately from the explicit scan response', async () => {
    apiFetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        servers: [
          {
            ip: '10.0.0.55',
            port: 8006,
            type: 'pve',
            version: '8.2.2',
            hostname: 'discovered-pve.lab',
          },
        ],
        errors: [],
        timestamp: 1_700_000_000_000,
      }),
    });

    const { dispose, state } = mountHook();

    await state.triggerDiscoveryScan();

    expect(state.discoveredNodes()).toEqual([
      {
        ip: '10.0.0.55',
        port: 8006,
        type: 'pve',
        version: '8.2.2',
        hostname: 'discovered-pve.lab',
        release: undefined,
      },
    ]);
    expect(state.discoveryScanStatus().scanning).toBe(false);
    expect(state.discoveryScanStatus().lastResultAt).toBe(1_700_000_000_000);
    expect(notificationStoreMock.success).toHaveBeenCalledWith('Discovery scan complete', 2000);

    dispose();
  });

  it('stamps a manual scan with server time, which its age is measured from', async () => {
    const serverNow = Date.parse('2026-12-20T10:00:00Z');
    const now = vi.spyOn(Date, 'now').mockReturnValue(serverNow - 3_600_000);
    resetServerClockOffset();
    observeServerClockSample(serverNow);
    apiFetchMock.mockResolvedValue({ ok: true, json: async () => ({ servers: [], errors: [] }) });
    const { dispose, state } = mountHook();
    try {
      await state.triggerDiscoveryScan();
      expect(state.discoveryScanStatus().lastScanStartedAt).toBe(serverNow);
      expect(state.discoveryScanStatus().lastResultAt).toBe(serverNow);
    } finally {
      dispose();
      now.mockRestore();
      resetServerClockOffset();
    }
  });

  it('normalizes cached discovery updated timestamps into millisecond result times', async () => {
    apiFetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        servers: [
          {
            ip: '10.0.0.88',
            port: 8007,
            type: 'pbs',
            version: '3.2.1',
          },
        ],
        errors: [],
        updated: 1_700_000_010,
      }),
    });

    const { dispose, state } = mountHook();

    await state.loadDiscoveredNodes();

    expect(state.discoveryScanStatus().lastResultAt).toBe(1_700_000_010_000);
    expect(state.discoveredNodes()).toEqual([
      {
        ip: '10.0.0.88',
        port: 8007,
        type: 'pbs',
        version: '3.2.1',
        hostname: undefined,
        release: undefined,
      },
    ]);

    dispose();
  });

  it('does not date a never-scanned stored result as a scan that just ran', async () => {
    // A fresh install answers GET /api/discover with `updated: 0`.
    apiFetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({ servers: [], errors: [], updated: 0, cached: false }),
    });

    const { dispose, state } = mountHook();

    await state.loadDiscoveredNodes();

    expect(state.discoveredNodes()).toEqual([]);
    expect(state.discoveryScanStatus().scanning).toBe(false);
    expect(state.discoveryScanStatus().lastResultAt).toBeUndefined();

    dispose();
  });

  it('keeps the last real scan time when a later load carries none', async () => {
    apiFetchMock.mockResolvedValueOnce({
      ok: true,
      json: async () => ({ servers: [], errors: [], timestamp: 1_700_000_000_000 }),
    });
    apiFetchMock.mockResolvedValueOnce({
      ok: true,
      json: async () => ({ servers: [], errors: [], updated: 0 }),
    });

    const { dispose, state } = mountHook();

    await state.triggerDiscoveryScan({ quiet: true });
    expect(state.discoveryScanStatus().lastResultAt).toBe(1_700_000_000_000);

    await state.loadDiscoveredNodes();
    expect(state.discoveryScanStatus().lastResultAt).toBe(1_700_000_000_000);

    dispose();
  });

  it('says a scan is starting before the scan, not after it has finished', async () => {
    vi.mocked(SettingsAPI.updateSystemSettings).mockResolvedValue(undefined as never);
    let finishScan!: (value: unknown) => void;
    apiFetchMock.mockImplementationOnce(
      () => new Promise((resolve) => (finishScan = resolve)) as never,
    );
    apiFetchMock.mockResolvedValue({ ok: false });
    const { dispose, state } = mountHook();

    const saving = state.handleDiscoveryEnabledChange(true);
    await vi.waitFor(() => expect(apiFetchMock).toHaveBeenCalled());
    expect(notificationStoreMock.success).toHaveBeenCalledWith(
      'Discovery enabled. Scanning now.',
      2000,
    );
    finishScan({ ok: true, json: async () => ({ servers: [], errors: [] }) });
    expect(await saving).toBe(true);
    expect(notificationStoreMock.success).toHaveBeenCalledTimes(1);
    dispose();
  });
});
