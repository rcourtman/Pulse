import { renderHook, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { TrueNASAPI } from '@/api/truenas';
import { notificationStore } from '@/stores/notifications';
import {
  usesUnencryptedTrueNASConnection,
  useTrueNASSettingsPanelState,
} from '../useTrueNASSettingsPanelState';

vi.mock('@/api/truenas', () => ({
  TrueNASAPI: {
    listConnections: vi.fn(),
    createConnection: vi.fn(),
    updateConnection: vi.fn(),
    deleteConnection: vi.fn(),
    previewConnection: vi.fn(),
    previewSavedConnection: vi.fn(),
    testConnection: vi.fn(),
    testSavedConnection: vi.fn(),
  },
  isRedactedTrueNASSecret: (value: string | null | undefined) =>
    (value || '').trim() === '********',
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

const safeTrueNASPreview = () => ({
  current_count: 1,
  projected_count: 1,
  additional_count: 0,
  effect: 'attaches_existing',
  current_systems: [],
  projected_systems: [
    {
      name: 'tower',
      type: 'truenas-system',
      status: 'online',
      source: 'truenas',
      status_explanation: { summary: '', reasons: [] },
      latest_included_signal: { name: '', type: '', at: '' },
      explanation: { summary: '', reasons: [], surfaces: [] },
    },
  ],
  current_system: null,
  projected_system: null,
});

describe('useTrueNASSettingsPanelState', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  // /api/truenas/connections is RequireAdmin, and Settings constructs this hook
  // for every settings tab, so a non-admin session used to 403 on any settings
  // page it opened.
  it('skips the connection load for a session without the infrastructure capability', async () => {
    const { result } = renderHook(() => useTrueNASSettingsPanelState({ canLoad: () => false }));

    await waitFor(() => expect(result.loading()).toBe(false));
    expect(TrueNASAPI.listConnections).not.toHaveBeenCalled();
    expect(result.connections()).toEqual([]);
  });

  // The capability resolves asynchronously, so sampling it once at mount would
  // withhold the load from admins too.
  it('loads once the infrastructure capability resolves', async () => {
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValue([]);
    const [canLoad, setCanLoad] = createSignal(false);

    renderHook(() => useTrueNASSettingsPanelState({ canLoad }));
    expect(TrueNASAPI.listConnections).not.toHaveBeenCalled();

    setCanLoad(true);
    await waitFor(() => expect(TrueNASAPI.listConnections).toHaveBeenCalledTimes(1));
  });

  it('treats a 404 list response as a feature-disabled integration state', async () => {
    vi.mocked(TrueNASAPI.listConnections).mockRejectedValueOnce({
      status: 404,
      message: 'TrueNAS integration has been explicitly disabled',
    });

    const { result } = renderHook(() => useTrueNASSettingsPanelState());

    await waitFor(() => expect(result.featureDisabled()).toBe(true));
    expect(result.featureDisabledMessage()).toBe(
      'TrueNAS integration has been explicitly disabled',
    );
    expect(result.connections()).toEqual([]);
  });

  it('preserves masked API keys when editing an existing connection without replacing the secret', async () => {
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValueOnce([
      {
        id: 'conn-1',
        name: 'tower',
        host: 'truenas.local',
        apiKey: '********',
        username: 'pulse-readonly',
        pollIntervalSeconds: 90,
        useHttps: true,
        insecureSkipVerify: false,
        fingerprint: 'SHA256:stored-fingerprint',
        enabled: true,
      },
    ] as never);
    vi.mocked(TrueNASAPI.updateConnection).mockResolvedValueOnce({
      id: 'conn-1',
      name: 'tower',
      host: 'truenas.local',
      apiKey: '********',
      username: 'pulse-readonly',
      pollIntervalSeconds: 90,
      useHttps: true,
      insecureSkipVerify: false,
      enabled: true,
    } as never);
    vi.mocked(TrueNASAPI.previewSavedConnection).mockResolvedValueOnce(
      safeTrueNASPreview() as never,
    );
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValueOnce([
      {
        id: 'conn-1',
        name: 'tower',
        host: 'truenas.local',
        apiKey: '********',
        username: 'pulse-readonly',
        pollIntervalSeconds: 90,
        useHttps: true,
        insecureSkipVerify: false,
        enabled: true,
      },
    ] as never);

    const { result } = renderHook(() => useTrueNASSettingsPanelState());

    await waitFor(() => expect(result.connections()).toHaveLength(1));

    result.openEditDialog(result.connections()[0]);
    expect(result.dialogOpen()).toBe(true);
    expect(result.form().pollIntervalSeconds).toBe('90');
    result.updateForm({ fingerprint: '' });
    await result.previewCurrentForm();
    await result.saveCurrentForm();

    expect(TrueNASAPI.previewSavedConnection).toHaveBeenCalledWith(
      'conn-1',
      expect.objectContaining({
        host: 'truenas.local',
        apiKey: '********',
        pollIntervalSeconds: 90,
        username: 'pulse-readonly',
      }),
      expect.objectContaining({
        expectedOrgID: 'default',
        retry: false,
        signal: expect.any(AbortSignal),
      }),
    );
    expect(TrueNASAPI.updateConnection).toHaveBeenCalledWith(
      'conn-1',
      expect.objectContaining({
        host: 'truenas.local',
        apiKey: '********',
        pollIntervalSeconds: 90,
        username: 'pulse-readonly',
        password: '',
        fingerprint: '',
      }),
      expect.objectContaining({
        expectedOrgID: 'default',
        retry: false,
        signal: expect.any(AbortSignal),
      }),
    );
    expect(result.dialogOpen()).toBe(false);
    expect(notificationStore.success).toHaveBeenCalledWith('TrueNAS connection updated');
  });

  it('tests saved connections through the canonical saved-connection API path', async () => {
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValueOnce([
      {
        id: 'conn-1',
        name: 'tower',
        host: 'truenas.local',
        apiKey: '********',
        username: 'pulse-readonly',
        pollIntervalSeconds: 60,
        useHttps: true,
        insecureSkipVerify: false,
        enabled: true,
      },
    ] as never);
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValueOnce([
      {
        id: 'conn-1',
        name: 'tower',
        host: 'truenas.local',
        apiKey: '********',
        username: 'pulse-readonly',
        pollIntervalSeconds: 60,
        useHttps: true,
        insecureSkipVerify: false,
        enabled: true,
        poll: {
          intervalSeconds: 60,
          lastSuccessAt: '2026-03-30T10:00:00Z',
        },
      },
    ] as never);
    vi.mocked(TrueNASAPI.testSavedConnection).mockResolvedValueOnce({ success: true } as never);

    const { result } = renderHook(() => useTrueNASSettingsPanelState());

    await waitFor(() => expect(result.connections()).toHaveLength(1));

    await result.testSavedConnection(result.connections()[0]);

    expect(TrueNASAPI.testSavedConnection).toHaveBeenCalledWith(
      'conn-1',
      undefined,
      expect.objectContaining({
        expectedOrgID: 'default',
        retry: false,
        signal: expect.any(AbortSignal),
      }),
    );
    expect(TrueNASAPI.testConnection).not.toHaveBeenCalled();
    expect(notificationStore.success).toHaveBeenCalledWith(
      'TrueNAS connection successful for tower',
    );
    expect(TrueNASAPI.listConnections).toHaveBeenCalledTimes(2);
    expect(result.connections()[0].poll?.lastSuccessAt).toBe('2026-03-30T10:00:00Z');
  });

  it('tests edited saved connections through the canonical saved-connection API path', async () => {
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValueOnce([
      {
        id: 'conn-1',
        name: 'tower',
        host: 'truenas.local',
        apiKey: '********',
        username: 'pulse-readonly',
        pollIntervalSeconds: 60,
        useHttps: true,
        insecureSkipVerify: false,
        enabled: true,
      },
    ] as never);
    vi.mocked(TrueNASAPI.testSavedConnection).mockResolvedValueOnce({ success: true } as never);

    const { result } = renderHook(() => useTrueNASSettingsPanelState());

    await waitFor(() => expect(result.connections()).toHaveLength(1));

    result.openEditDialog(result.connections()[0]);
    result.updateForm({ host: 'tower-edited.local', pollIntervalSeconds: '120' });
    await result.testCurrentForm();

    expect(TrueNASAPI.testSavedConnection).toHaveBeenCalledWith(
      'conn-1',
      expect.objectContaining({
        host: 'tower-edited.local',
        apiKey: '********',
        pollIntervalSeconds: 120,
      }),
      expect.objectContaining({
        expectedOrgID: 'default',
        retry: false,
        signal: expect.any(AbortSignal),
      }),
    );
    expect(TrueNASAPI.testConnection).not.toHaveBeenCalled();
    expect(result.connectionFeedback()).toEqual({ kind: 'passed' });
    expect(notificationStore.success).not.toHaveBeenCalled();
  });

  it('does not treat an unconfirmed reply as a successful test and clears it on close', async () => {
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValueOnce([]);
    vi.mocked(TrueNASAPI.testConnection).mockResolvedValueOnce({ success: false });
    const { result } = renderHook(() => useTrueNASSettingsPanelState());
    await waitFor(() => expect(result.loading()).toBe(false));
    result.openCreateDialog();
    result.updateForm({ host: 'tower.local', apiKey: 'secret', username: 'monitor' });

    expect(await result.testCurrentForm()).toBe(false);
    expect(result.connectionFeedback()).toEqual({ kind: 'unconfirmed' });
    expect(notificationStore.success).not.toHaveBeenCalled();
    result.closeDialog();
    result.openCreateDialog();
    expect(result.connectionFeedback()).toBeNull();
  });

  it('saves a connection without requiring a monitored-system preview', async () => {
    vi.mocked(TrueNASAPI.listConnections)
      .mockResolvedValueOnce([] as never)
      .mockResolvedValueOnce([] as never);
    vi.mocked(TrueNASAPI.createConnection).mockResolvedValueOnce({} as never);

    const { result } = renderHook(() => useTrueNASSettingsPanelState());
    await waitFor(() => expect(result.loading()).toBe(false));

    result.openCreateDialog();
    result.updateForm({
      host: 'tower.local',
      apiKey: 'secret',
      username: 'pulse-readonly',
    });

    await result.saveCurrentForm();

    expect(TrueNASAPI.createConnection).toHaveBeenCalledWith(
      expect.objectContaining({
        host: 'tower.local',
        apiKey: 'secret',
      }),
      expect.objectContaining({
        expectedOrgID: 'default',
        retry: false,
        signal: expect.any(AbortSignal),
      }),
    );
    expect(notificationStore.success).toHaveBeenCalledWith('TrueNAS connection added');
  });

  it('rejects API-key configuration without its owner username before an API call', async () => {
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValueOnce([] as never);

    const { result } = renderHook(() => useTrueNASSettingsPanelState());
    await waitFor(() => expect(result.loading()).toBe(false));

    result.openCreateDialog();
    result.updateForm({ host: 'tower.local', apiKey: 'secret' });

    expect(await result.testCurrentForm()).toBe(false);
    expect(TrueNASAPI.testConnection).not.toHaveBeenCalled();
    expect(result.connectionFeedback()).toEqual({
      kind: 'failed',
      detail: 'Enter the TrueNAS user that owns this API key.',
    });
  });

  it('previews monitored-system impact through the canonical TrueNAS preview path', async () => {
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValueOnce([] as never);
    vi.mocked(TrueNASAPI.previewConnection).mockResolvedValueOnce({
      current_count: 4,
      projected_count: 4,
      additional_count: 0,
      effect: 'attaches_existing',
      current_systems: [
        {
          name: 'tower',
          type: 'truenas-system',
          status: 'online',
          source: 'agent',
          status_explanation: { summary: '', reasons: [] },
          latest_included_signal: { name: '', type: '', at: '' },
          explanation: { summary: '', reasons: [], surfaces: [] },
        },
      ],
      projected_systems: [
        {
          name: 'tower',
          type: 'truenas-system',
          status: 'online',
          source: 'multiple',
          status_explanation: { summary: '', reasons: [] },
          latest_included_signal: { name: '', type: '', at: '' },
          explanation: { summary: '', reasons: [], surfaces: [] },
        },
      ],
      current_system: null,
      projected_system: null,
    } as never);

    const { result } = renderHook(() => useTrueNASSettingsPanelState());
    await waitFor(() => expect(result.loading()).toBe(false));

    result.openCreateDialog();
    result.updateForm({
      host: 'tower.local',
      apiKey: 'secret',
      username: 'pulse-readonly',
    });
    const preview = await result.previewCurrentForm();

    expect(TrueNASAPI.previewConnection).toHaveBeenCalledWith(
      expect.objectContaining({
        host: 'tower.local',
        apiKey: 'secret',
      }),
      expect.objectContaining({
        expectedOrgID: 'default',
        retry: false,
        signal: expect.any(AbortSignal),
      }),
    );
    expect(preview?.additional_count).toBe(0);
    expect(result.monitoredSystemPreview()?.effect).toBe('attaches_existing');
  });

  it('allows save when monitored-system impact preview is temporarily unavailable', async () => {
    vi.mocked(TrueNASAPI.listConnections)
      .mockResolvedValueOnce([] as never)
      .mockResolvedValueOnce([] as never);
    vi.mocked(TrueNASAPI.createConnection).mockResolvedValueOnce({} as never);
    vi.mocked(TrueNASAPI.previewConnection).mockRejectedValueOnce(
      Object.assign(new Error('Unable to verify monitored-system grouping right now'), {
        status: 503,
        code: 'monitored_system_usage_unavailable',
        details: {
          reason: 'supplemental_inventory_unsettled',
        },
      }),
    );

    const { result } = renderHook(() => useTrueNASSettingsPanelState());
    await waitFor(() => expect(result.loading()).toBe(false));

    result.openCreateDialog();
    result.updateForm({
      host: 'tower.local',
      apiKey: 'secret',
      username: 'pulse-readonly',
    });

    const preview = await result.previewCurrentForm();

    expect(preview).toBeNull();
    expect(result.monitoredSystemPreview()).toBeNull();
    expect(result.monitoredSystemPreviewErrorTitle()).toBe(
      'Monitored-system verification is temporarily unavailable',
    );
    expect(result.monitoredSystemPreviewError()).toBe(
      'Pulse cannot verify the current connection inventory yet. Retry the preview after inventory refreshes. If it stays unavailable, check whether your saved connections load.',
    );

    await result.saveCurrentForm();

    expect(TrueNASAPI.createConnection).toHaveBeenCalled();
    expect(notificationStore.success).toHaveBeenCalledWith('TrueNAS connection added');
  });

  it('surfaces backend save errors without reopening retired cap-preview handling', async () => {
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValueOnce([] as never);
    vi.mocked(TrueNASAPI.previewConnection).mockResolvedValueOnce(safeTrueNASPreview() as never);
    vi.mocked(TrueNASAPI.createConnection).mockRejectedValueOnce(
      Object.assign(new Error('TrueNAS connection save failed'), {
        status: 500,
      }),
    );

    const { result } = renderHook(() => useTrueNASSettingsPanelState());
    await waitFor(() => expect(result.loading()).toBe(false));

    result.openCreateDialog();
    result.updateForm({
      host: 'tower.local',
      apiKey: 'secret',
      username: 'pulse-readonly',
    });
    await result.previewCurrentForm();
    await result.saveCurrentForm();

    expect(notificationStore.error).toHaveBeenCalledWith('TrueNAS connection save failed');
    expect(result.monitoredSystemPreview()).toMatchObject({
      projected_count: 1,
      effect: 'attaches_existing',
    });
    expect(result.dialogOpen()).toBe(true);
  });

  it('treats save-time monitored-system usage unavailability as an ordinary save error', async () => {
    vi.mocked(TrueNASAPI.listConnections).mockResolvedValueOnce([] as never);
    vi.mocked(TrueNASAPI.previewConnection).mockResolvedValueOnce(safeTrueNASPreview() as never);
    vi.mocked(TrueNASAPI.createConnection).mockRejectedValueOnce(
      Object.assign(new Error('Unable to verify monitored-system grouping right now'), {
        status: 503,
        code: 'monitored_system_usage_unavailable',
        details: {
          reason: 'supplemental_inventory_rebuild_pending',
        },
      }),
    );

    const { result } = renderHook(() => useTrueNASSettingsPanelState());
    await waitFor(() => expect(result.loading()).toBe(false));

    result.openCreateDialog();
    result.updateForm({
      host: 'tower.local',
      apiKey: 'secret',
      username: 'pulse-readonly',
    });
    await result.previewCurrentForm();
    await result.saveCurrentForm();

    expect(result.monitoredSystemPreview()).toMatchObject({
      projected_count: 1,
      effect: 'attaches_existing',
    });
    expect(result.monitoredSystemPreviewError()).toBeNull();
    expect(notificationStore.error).toHaveBeenCalledWith(
      'Unable to verify monitored-system grouping right now',
    );
  });
});

describe('usesUnencryptedTrueNASConnection', () => {
  it.each([
    ['nas.local', '80', false, true],
    ['nas.local', '443', true, false],
    ['http://nas.local', '80', true, true],
    ['HTTP://nas.local', '80', true, true],
    ['https://nas.local', '443', false, false],
    // Without a port Pulse connects over HTTPS whatever the checkbox says.
    ['nas.local', '', false, false],
    ['http://nas.local', ' ', false, false],
  ])('%s port "%s" with HTTPS %s is unencrypted: %s', (host, port, useHttps, expected) => {
    expect(usesUnencryptedTrueNASConnection({ host, port, useHttps })).toBe(expected);
  });
});
