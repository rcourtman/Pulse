import { renderHook, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { NotificationsAPI } from '@/api/notifications';
import { AlertsAPI } from '@/api/alerts';
import { RelayAPI } from '@/api/relay';
import { hasFeature } from '@/stores/license';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import { setOrgID } from '@/utils/apiClient';

import { useAlertDestinationsState } from '../useAlertDestinationsState';

vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    getAppriseConfig: vi.fn(),
    getEmailConfig: vi.fn(),
    getWebhooks: vi.fn(),
    updateAppriseConfig: vi.fn(),
    updateEmailConfig: vi.fn(),
  },
}));

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    getDeadManConfig: vi.fn(),
    updateDeadManConfig: vi.fn(),
  },
}));

vi.mock('@/api/relay', () => ({
  RelayAPI: {
    getConfig: vi.fn(),
    updateConfig: vi.fn(),
  },
}));

vi.mock('@/stores/license', () => ({
  hasFeature: vi.fn(),
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: vi.fn(),
  },
}));

describe('useAlertDestinationsState', () => {
  beforeEach(() => {
    setOrgID('default');
    vi.mocked(NotificationsAPI.getEmailConfig).mockReset();
    vi.mocked(NotificationsAPI.getAppriseConfig).mockReset();
    vi.mocked(NotificationsAPI.getWebhooks).mockReset();
    vi.mocked(NotificationsAPI.updateEmailConfig).mockReset();
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockReset();
    vi.mocked(AlertsAPI.getDeadManConfig).mockReset();
    vi.mocked(AlertsAPI.updateDeadManConfig).mockReset();
    vi.mocked(RelayAPI.getConfig).mockReset();
    vi.mocked(RelayAPI.updateConfig).mockReset();
    vi.mocked(hasFeature).mockReset();
    vi.mocked(hasFeature).mockReturnValue(true);
    vi.mocked(NotificationsAPI.getEmailConfig).mockResolvedValue({ enabled: false } as never);
    vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValue({ enabled: false } as never);
    vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValue([]);
    vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValue({ pingUrl: '', configured: false });
  });

  it('loads and saves destinations for an organization owner who cannot read the relay', async () => {
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: { relayRead: false } as never,
    });
    try {
      vi.mocked(RelayAPI.getConfig).mockRejectedValue(new Error('Admin privileges required'));
      vi.mocked(NotificationsAPI.updateEmailConfig).mockResolvedValue(undefined as never);
      vi.mocked(NotificationsAPI.updateAppriseConfig).mockResolvedValue({
        enabled: false,
      } as never);
      vi.mocked(AlertsAPI.updateDeadManConfig).mockResolvedValue({
        success: true,
        configured: false,
      });

      const { result } = renderHook(() =>
        useAlertDestinationsState({ activeTab: () => 'destinations' as never }),
      );
      await result.loadDestinations();

      expect(RelayAPI.getConfig).not.toHaveBeenCalled();
      expect(result.destConfigLoadError()).toBeNull();

      await result.saveDestinations();

      expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledTimes(1);
      expect(RelayAPI.updateConfig).not.toHaveBeenCalled();
    } finally {
      syncSessionSettingsCapabilities({ requiresAuth: false });
    }
  });

  it('owns alert destinations reload and save behavior separately from alert policy config', async () => {
    const [activeTab, setActiveTab] = createSignal<'overview' | 'destinations'>('overview');

    vi.mocked(NotificationsAPI.getEmailConfig).mockResolvedValue({
      enabled: true,
      provider: 'smtp',
      server: 'smtp.example.com',
      port: 587,
      username: 'ops@example.com',
      password: '',
      from: 'pulse@example.com',
      to: ['alerts@example.com'],
      tls: true,
      startTLS: true,
      rateLimit: 17,
      minimumSeverity: 'critical',
    } as any);
    vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValue({
      enabled: true,
      mode: 'cli',
      targets: ['mailto://ops@example.com'],
      cliPath: '/usr/local/bin/apprise',
      timeoutSeconds: 20,
      minimumSeverity: 'critical',
    } as any);
    vi.mocked(NotificationsAPI.updateEmailConfig).mockResolvedValue(undefined as any);
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockResolvedValue({
      enabled: true,
      mode: 'http',
      targets: ['https://notify.example.test'],
      serverUrl: 'https://apprise.example.test',
      configKey: 'prod',
      apiKey: 'masked',
      apiKeyHeader: 'X-API-KEY',
      timeoutSeconds: 30,
      skipTlsVerify: false,
    } as any);
    vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValue([
      {
        id: 'pager',
        name: 'Pager',
        url: 'https://pager.example.test',
        method: 'POST',
        headers: {},
        enabled: true,
      },
    ]);
    vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValue({
      pingUrl: '***REDACTED***',
      configured: true,
    });
    vi.mocked(AlertsAPI.updateDeadManConfig).mockResolvedValue({
      success: true,
      configured: true,
    });
    vi.mocked(RelayAPI.getConfig).mockResolvedValue({
      enabled: true,
      server_url: 'wss://relay.example.test',
      alert_minimum_severity: 'critical',
    });
    vi.mocked(RelayAPI.updateConfig).mockResolvedValue(undefined);

    const { result } = renderHook(() => useAlertDestinationsState({ activeTab }));

    await result.loadDestinations();
    expect(NotificationsAPI.getEmailConfig).toHaveBeenCalledTimes(1);
    expect(NotificationsAPI.getAppriseConfig).toHaveBeenCalledTimes(1);
    expect(NotificationsAPI.getWebhooks).toHaveBeenCalledTimes(1);
    expect(AlertsAPI.getDeadManConfig).toHaveBeenCalledTimes(1);
    expect(RelayAPI.getConfig).toHaveBeenCalledTimes(1);
    expect(result.emailConfig().server).toBe('smtp.example.com');
    expect(result.emailConfig().minimumSeverity).toBe('critical');
    expect(result.emailConfig().rateLimit).toBe(17);
    expect(result.appriseConfig().targetsText).toContain('mailto://ops@example.com');
    expect(result.appriseConfig().minimumSeverity).toBe('critical');
    expect(result.deadManPingUrl()).toBe('***REDACTED***');
    expect(result.pushMinimumSeverity()).toBe('critical');
    expect(result.webhooks()).toEqual([
      expect.objectContaining({ id: 'pager', service: 'generic' }),
    ]);

    setActiveTab('destinations');
    await Promise.resolve();
    await Promise.resolve();
    expect(NotificationsAPI.getEmailConfig).toHaveBeenCalledTimes(2);
    expect(NotificationsAPI.getAppriseConfig).toHaveBeenCalledTimes(2);
    expect(NotificationsAPI.getWebhooks).toHaveBeenCalledTimes(2);
    expect(AlertsAPI.getDeadManConfig).toHaveBeenCalledTimes(2);
    expect(RelayAPI.getConfig).toHaveBeenCalledTimes(2);

    setActiveTab('overview');
    await Promise.resolve();

    result.setEmailConfig({
      ...result.emailConfig(),
      server: 'smtp.internal',
    });
    result.setAppriseConfig({
      ...result.appriseConfig(),
      mode: 'http',
      serverUrl: 'https://apprise.internal',
      targetsText: 'https://notify.internal',
    });
    result.setDeadManPingUrl('https://watchdog.example.test/ping/replacement-token');
    result.setPushMinimumSeverity('all');

    await result.saveDestinations();

    expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledWith(
      expect.objectContaining({ server: 'smtp.internal', rateLimit: 17 }),
      { expectedOrgID: 'default', retry: false },
    );
    expect(NotificationsAPI.updateAppriseConfig).toHaveBeenCalledWith(
      expect.objectContaining({
        mode: 'http',
        serverUrl: 'https://apprise.internal',
        targets: ['https://notify.internal'],
      }),
      { expectedOrgID: 'default', retry: false },
    );
    expect(AlertsAPI.updateDeadManConfig).toHaveBeenCalledWith(
      'https://watchdog.example.test/ping/replacement-token',
      { expectedOrgID: 'default', retry: false },
    );
    expect(RelayAPI.updateConfig).toHaveBeenCalledWith(
      { alert_minimum_severity: 'all' },
      { expectedOrgID: 'default', retry: false },
    );
    expect(result.appriseConfig().mode).toBe('http');
    expect(result.appriseConfig().serverUrl).toBe('https://apprise.example.test');
    expect(result.deadManPingUrl()).toBe('***REDACTED***');
    expect(result.deadManSavedConfigured()).toBe(true);
    expect(result.deadManStatusRefreshVersion()).toBe(1);

    result.resetDestinations();
    expect(result.destConfigLoadError()).toBeNull();
    expect(result.emailConfig().enabled).toBe(false);
    expect(result.appriseConfig().enabled).toBe(false);
    expect(result.deadManPingUrl()).toBe('');
    expect(result.deadManSavedConfigured()).toBe(false);
    expect(result.pushMinimumSeverity()).toBe('all');
  });

  it('leaves Pulse Mobile push settings alone on instances without it', async () => {
    // Pulse Mobile is being retired on 31 March 2027 and is no longer sold, so
    // Community installs never load or write relay push settings.
    const [activeTab] = createSignal<'overview' | 'destinations'>('destinations');
    vi.mocked(hasFeature).mockReturnValue(false);
    vi.mocked(NotificationsAPI.getEmailConfig).mockResolvedValue({ enabled: false } as any);
    vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValue({ enabled: false } as any);
    vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValue([]);
    vi.mocked(NotificationsAPI.updateEmailConfig).mockResolvedValue(undefined as any);
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockResolvedValue({ enabled: false } as any);
    vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValue({ pingUrl: '', configured: false });
    vi.mocked(AlertsAPI.updateDeadManConfig).mockResolvedValue({
      success: true,
      configured: false,
    });

    const { result } = renderHook(() => useAlertDestinationsState({ activeTab }));

    await result.loadDestinations();
    await result.saveDestinations();

    expect(RelayAPI.getConfig).not.toHaveBeenCalled();
    expect(RelayAPI.updateConfig).not.toHaveBeenCalled();
  });

  it('captures downstream writes before awaiting email and retains a newer Apprise draft', async () => {
    vi.mocked(hasFeature).mockReturnValue(false);
    let acknowledgeEmail!: (value: { success: boolean }) => void;
    vi.mocked(NotificationsAPI.updateEmailConfig).mockReturnValue(
      new Promise((resolve) => {
        acknowledgeEmail = resolve;
      }),
    );
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockImplementation(async (config) => ({
      ...config,
      apiKey: '',
      hasApiKey: true,
    }));
    vi.mocked(AlertsAPI.updateDeadManConfig).mockResolvedValue({ success: true, configured: true });
    const { result } = renderHook(() => useAlertDestinationsState({ activeTab: () => 'overview' }));
    await result.loadDestinations();
    result.setAppriseConfig({
      ...result.appriseConfig(),
      serverUrl: 'https://first.example.test',
      apiKey: 'synthetic-first',
    });
    result.setDeadManPingUrl('https://watchdog.example.test/first');
    const save = result.saveDestinations();
    result.setAppriseConfig({
      ...result.appriseConfig(),
      serverUrl: 'https://newer.example.test',
      apiKey: 'synthetic-newer',
    });
    result.setDeadManPingUrl('https://watchdog.example.test/newer');
    acknowledgeEmail({ success: true });
    await save;

    expect(NotificationsAPI.updateAppriseConfig).toHaveBeenCalledWith(
      expect.objectContaining({
        serverUrl: 'https://first.example.test',
        apiKey: 'synthetic-first',
      }),
      { expectedOrgID: 'default', retry: false },
    );
    expect(AlertsAPI.updateDeadManConfig).toHaveBeenCalledWith(
      'https://watchdog.example.test/first',
      { expectedOrgID: 'default', retry: false },
    );
    expect(result.appriseConfig().serverUrl).toBe('https://newer.example.test');
    expect(result.appriseConfig().apiKey).toBe('synthetic-newer');
    expect(RelayAPI.updateConfig).not.toHaveBeenCalled();
  });

  it('withdraws a superseded reload indicator and ignores its late response', async () => {
    vi.mocked(hasFeature).mockReturnValue(false);
    let acknowledgeOldRead!: (
      config: Awaited<ReturnType<typeof NotificationsAPI.getEmailConfig>>,
    ) => void;
    vi.mocked(NotificationsAPI.getEmailConfig)
      .mockReturnValueOnce(
        new Promise((resolve) => {
          acknowledgeOldRead = resolve;
        }),
      )
      .mockResolvedValue({ enabled: true, server: 'smtp.current.example.test' } as never);
    vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValue({ enabled: false } as never);
    vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValue([]);
    vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValue({ pingUrl: '', configured: false });
    const { result } = renderHook(() => useAlertDestinationsState({ activeTab: () => 'overview' }));
    const oldRead = result.loadDestinations({ indicateLoading: true });
    expect(result.isLoadingDestinations()).toBe(true);
    const obsoleteSignal = vi.mocked(NotificationsAPI.getEmailConfig).mock.calls.at(-1)![0]!
      .signal!;
    expect(obsoleteSignal.aborted).toBe(false);
    result.resetDestinations();
    expect(obsoleteSignal.aborted).toBe(true);
    expect(result.isLoadingDestinations()).toBe(false);
    await result.loadDestinations();
    acknowledgeOldRead({ enabled: true, server: 'smtp.old.example.test' } as never);
    await oldRead;

    expect(result.isLoadingDestinations()).toBe(false);
    expect(result.emailConfig().server).toBe('smtp.current.example.test');
  });

  it.each(['email', 'apprise', 'watchdog', 'webhooks', 'push'] as const)(
    'withdraws the whole saved snapshot when the %s read fails, without writing defaults',
    async (failed) => {
      vi.mocked(NotificationsAPI.getEmailConfig).mockResolvedValue({
        enabled: true,
        server: 'smtp.private.example.test',
      } as never);
      vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValue({
        enabled: true,
        serverUrl: 'https://apprise.private.example.test',
        apiKey: 'synthetic-private',
      } as never);
      vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValue({
        pingUrl: 'https://watchdog.private.example.test',
        configured: true,
      });
      vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValue([
        { id: 'private-id', name: 'Private destination', url: 'https://private.example.test' },
      ] as never);
      vi.mocked(RelayAPI.getConfig).mockResolvedValue({
        enabled: true,
        server_url: 'wss://push.example.test',
        alert_minimum_severity: 'critical',
      });
      const { result } = renderHook(() =>
        useAlertDestinationsState({ activeTab: () => 'destinations' }),
      );
      await result.loadDestinations();
      expect(result.emailConfig().server).toBe('smtp.private.example.test');
      result.setAppriseConfig({ ...result.appriseConfig(), apiKey: 'synthetic-draft' });
      const endpoints = {
        email: NotificationsAPI.getEmailConfig,
        apprise: NotificationsAPI.getAppriseConfig,
        watchdog: AlertsAPI.getDeadManConfig,
        webhooks: NotificationsAPI.getWebhooks,
        push: RelayAPI.getConfig,
      };
      vi.mocked(endpoints[failed]).mockRejectedValueOnce(new Error('private-provider-response'));
      const reload = result.loadDestinations();
      expect(result.isLoadingDestinations()).toBe(true);
      expect(result.emailConfig().server).toBe('');
      expect(result.appriseConfig().apiKey).toBe('');
      expect(result.webhooks()).toEqual([]);
      expect(result.deadManPingUrl()).toBe('');
      await reload;
      expect(result.destConfigLoadError()).toContain('Unable to load notification settings');
      expect(result.emailConfig().server).toBe('');
      expect(result.appriseConfig().serverUrl).toBe('');
      expect(result.webhooks()).toEqual([]);
      expect(result.deadManPingUrl()).toBe('');
      await result.saveDestinations();
      expect(NotificationsAPI.updateEmailConfig).not.toHaveBeenCalled();
      expect(NotificationsAPI.updateAppriseConfig).not.toHaveBeenCalled();
      expect(AlertsAPI.updateDeadManConfig).not.toHaveBeenCalled();
      await result.loadDestinations();
      expect(result.destConfigLoadError()).toBeNull();
      expect(result.emailConfig().server).toBe('smtp.private.example.test');
      expect(NotificationsAPI.getEmailConfig).toHaveBeenLastCalledWith({
        expectedOrgID: 'default',
        retry: false,
        signal: expect.any(AbortSignal),
        cache: 'no-store',
      });
    },
  );

  it('does not publish a late read or send downstream saves after a silent workspace change', async () => {
    vi.mocked(hasFeature).mockReturnValue(false);
    const { result } = renderHook(() => useAlertDestinationsState({ activeTab: () => 'overview' }));
    await result.loadDestinations();
    let accept!: (value: { success: boolean }) => void;
    vi.mocked(NotificationsAPI.updateEmailConfig).mockReturnValueOnce(
      new Promise((resolve) => {
        accept = resolve;
      }),
    );
    const save = result.saveDestinations();
    setOrgID('tenant-b');
    accept({ success: true });
    await save;
    expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledWith(expect.anything(), {
      expectedOrgID: 'default',
      retry: false,
    });
    expect(NotificationsAPI.updateAppriseConfig).not.toHaveBeenCalled();
    expect(AlertsAPI.updateDeadManConfig).not.toHaveBeenCalled();
    await result.loadDestinations();
    expect(NotificationsAPI.getEmailConfig).toHaveBeenCalledTimes(1);
    setOrgID('default');
  });

  it('does not refresh destinations before the policy owner admits a loaded context', async () => {
    vi.mocked(hasFeature).mockReturnValue(false);
    vi.mocked(NotificationsAPI.getEmailConfig).mockResolvedValue({
      enabled: true,
      server: 'smtp.loaded.example.test',
    } as never);
    vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValue({ enabled: false } as never);
    vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValue([]);
    vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValue({ pingUrl: '', configured: false });
    const [activeTab, setActiveTab] = createSignal<'overview' | 'destinations'>('overview');
    const [canReload, setCanReload] = createSignal(false);
    const { result } = renderHook(() => useAlertDestinationsState({ activeTab, canReload }));

    setActiveTab('destinations');
    await Promise.resolve();
    expect(NotificationsAPI.getEmailConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.getAppriseConfig).not.toHaveBeenCalled();
    expect(AlertsAPI.getDeadManConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.getWebhooks).not.toHaveBeenCalled();
    setCanReload(true);
    await Promise.resolve();
    expect(NotificationsAPI.getEmailConfig).not.toHaveBeenCalled();

    setActiveTab('overview');
    setActiveTab('destinations');
    await waitFor(() => expect(result.emailConfig().server).toBe('smtp.loaded.example.test'));
    expect(NotificationsAPI.getEmailConfig).toHaveBeenCalledTimes(1);
    expect(RelayAPI.getConfig).not.toHaveBeenCalled();
  });

  it('clears entered SMTP password and advances saved destination metadata after a clean save', async () => {
    vi.mocked(NotificationsAPI.getEmailConfig).mockResolvedValueOnce({
      enabled: true,
      provider: '',
      server: 'smtp.old.example.test',
      port: 587,
      username: 'ops',
      password: '',
      hasPassword: true,
      from: 'alerts@example.test',
      to: ['ops@example.test'],
      tls: false,
      startTLS: true,
      rateLimit: 60,
    });
    vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValueOnce({ enabled: false });
    vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValueOnce([]);
    vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValueOnce({ pingUrl: '', configured: false });
    vi.mocked(NotificationsAPI.updateEmailConfig).mockResolvedValueOnce({ success: true });
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockResolvedValueOnce({ enabled: false });
    vi.mocked(AlertsAPI.updateDeadManConfig).mockResolvedValueOnce({
      success: true,
      configured: false,
    });

    const { result } = renderHook(() =>
      useAlertDestinationsState({ activeTab: () => 'destinations' }),
    );
    await result.loadDestinations();
    expect(result.emailConfig().hasPassword).toBe(true);
    expect(result.emailConfig().savedServer).toBe('smtp.old.example.test');

    result.setEmailConfig({
      ...result.emailConfig(),
      server: 'smtp.new.example.test',
      port: 465,
      tls: true,
      startTLS: false,
      password: 'fresh-secret-password',
    });
    await result.saveDestinations();

    expect(result.emailConfig().password).toBe('');
    expect(result.emailConfig().hasPassword).toBe(true);
    expect(result.emailConfig().savedServer).toBe('smtp.new.example.test');
    expect(result.emailConfig().savedPort).toBe(465);
    expect(result.emailConfig().savedTls).toBe(true);
    expect(result.emailConfig().savedStartTLS).toBe(false);
  });

  it('acknowledges saved Email credentials even when a later Apprise write fails', async () => {
    vi.mocked(hasFeature).mockReturnValue(false);
    vi.mocked(NotificationsAPI.getEmailConfig).mockResolvedValueOnce({
      enabled: true,
      provider: '',
      server: 'smtp.old.example.test',
      port: 587,
      username: 'ops',
      password: '',
      hasPassword: false,
      from: 'alerts@example.test',
      to: ['ops@example.test'],
      tls: false,
      startTLS: true,
      rateLimit: 60,
    });
    vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValueOnce({ enabled: false });
    vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValueOnce([]);
    vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValueOnce({ pingUrl: '', configured: false });
    vi.mocked(NotificationsAPI.updateEmailConfig).mockResolvedValueOnce({ success: true });
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockRejectedValueOnce(
      new Error('Apprise storage unavailable'),
    );

    const { result } = renderHook(() =>
      useAlertDestinationsState({ activeTab: () => 'destinations' }),
    );
    await result.loadDestinations();

    result.setEmailConfig({
      ...result.emailConfig(),
      server: 'smtp.new.example.test',
      port: 465,
      tls: true,
      startTLS: false,
      password: 'fresh-secret-password',
    });

    await expect(result.saveDestinations()).rejects.toThrow('Apprise storage unavailable');

    expect(result.emailConfig().password).toBe('');
    expect(result.emailConfig().hasPassword).toBe(true);
    expect(result.emailConfig().savedServer).toBe('smtp.new.example.test');
    expect(result.emailConfig().savedPort).toBe(465);
    expect(result.emailConfig().savedTls).toBe(true);
    expect(result.emailConfig().savedStartTLS).toBe(false);
  });

  it('acknowledges saved Apprise credentials even when External watchdog save fails', async () => {
    vi.mocked(hasFeature).mockReturnValue(false);
    vi.mocked(NotificationsAPI.getEmailConfig).mockResolvedValueOnce({ enabled: false } as never);
    vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValueOnce({
      enabled: true,
      mode: 'http',
      serverUrl: 'https://apprise.old.example.test',
      apiKey: '',
      hasApiKey: false,
      targets: [],
    } as never);
    vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValueOnce([]);
    vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValueOnce({ pingUrl: '', configured: false });
    vi.mocked(NotificationsAPI.updateEmailConfig).mockResolvedValueOnce({ success: true });
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockResolvedValueOnce({
      enabled: true,
      mode: 'http',
      serverUrl: 'https://apprise.new.example.test',
      apiKey: '',
      hasApiKey: true,
      targets: [],
    } as never);
    vi.mocked(AlertsAPI.updateDeadManConfig).mockRejectedValueOnce(
      new Error('Watchdog store unavailable'),
    );

    const { result } = renderHook(() =>
      useAlertDestinationsState({ activeTab: () => 'destinations' }),
    );
    await result.loadDestinations();

    result.setAppriseConfig({
      ...result.appriseConfig(),
      serverUrl: 'https://apprise.new.example.test',
      apiKey: 'fresh-apprise-secret',
    });

    await expect(result.saveDestinations()).rejects.toThrow('Watchdog store unavailable');

    expect(result.appriseConfig().apiKey).toBe('');
    expect(result.appriseConfig().hasApiKey).toBe(true);
    expect(result.appriseConfig().serverUrl).toBe('https://apprise.new.example.test');
  });
});
