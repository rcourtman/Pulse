import { createSignal } from 'solid-js';
import { renderHook, waitFor } from '@solidjs/testing-library';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { RawOverrideConfig } from '@/types/alerts';

const mockGetConfig = vi.fn();
const mockUpdateConfig = vi.fn();
const mockPreviewBackupAlerts = vi.fn();
const mockLoadDestinations = vi.fn();
const mockSaveDestinations = vi.fn();
const mockReplaceRawOverridesConfig = vi.fn();
const mockRawOverridesConfig = vi.fn();
const containerRuntimeResources = () =>
  [
    {
      id: 'truenas-main',
      type: 'agent',
      platformType: 'truenas',
    },
  ] as any[];

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    getConfig: (...args: unknown[]) => mockGetConfig(...args),
    updateConfig: (...args: unknown[]) => mockUpdateConfig(...args),
    previewBackupAlerts: (...args: unknown[]) => mockPreviewBackupAlerts(...args),
  },
}));

vi.mock('../useAlertDestinationsState', () => ({
  useAlertDestinationsState: () => ({
    isLoadingDestinations: () => false,
    destConfigLoadError: () => '',
    emailConfig: () => null,
    setEmailConfig: vi.fn(),
    appriseConfig: () => null,
    setAppriseConfig: vi.fn(),
    resetDestinations: vi.fn(),
    captureDestinations: () => ({}),
    loadDestinations: (...args: unknown[]) => mockLoadDestinations(...args),
    saveDestinations: (...args: unknown[]) => mockSaveDestinations(...args),
  }),
}));

vi.mock('../useAlertOverridesState', () => ({
  useAlertOverridesState: () => ({
    overrides: () => [],
    setOverrides: vi.fn(),
    rawOverridesConfig: (...args: unknown[]) => mockRawOverridesConfig(...args),
    setRawOverridesConfig: vi.fn(),
    replaceRawOverridesConfig: (...args: unknown[]) => mockReplaceRawOverridesConfig(...args),
    allGuests: () => [],
    agentResources: () => [],
    containerRuntimeResources,
    pbsInstances: () => [],
    pmgInstances: () => [],
  }),
}));

import { useAlertsActivation } from '@/stores/alertsActivation';
import { notificationStore } from '@/stores/notifications';
import {
  getDestinationSaveValidationIssue,
  useAlertsConfigurationState,
} from '../useAlertsConfigurationState';
import type { UIAppriseConfig, UIEmailConfig } from '../types';

const emailConfig = (overrides: Partial<UIEmailConfig> = {}): UIEmailConfig => ({
  enabled: true,
  provider: '',
  server: 'smtp.example.com',
  port: 587,
  from: 'noreply@example.com',
  username: '',
  password: '',
  to: ['ops@example.com'],
  tls: false,
  startTLS: true,
  rateLimit: 60,
  ...overrides,
});

const appriseConfig = (overrides: Partial<UIAppriseConfig> = {}): UIAppriseConfig => ({
  enabled: true,
  mode: 'http',
  targetsText: '',
  cliPath: 'apprise',
  timeoutSeconds: 15,
  serverUrl: 'https://apprise.internal:8000',
  configKey: '',
  apiKey: '',
  apiKeyHeader: 'X-API-KEY',
  skipTlsVerify: false,
  hasApiKey: false,
  savedServerUrl: 'https://apprise.internal:8000',
  savedSkipTlsVerify: false,
  ...overrides,
});

describe('getDestinationSaveValidationIssue', () => {
  it('blocks saving an enabled email destination with a blank SMTP server', () => {
    expect(
      getDestinationSaveValidationIssue({ emailConfig: emailConfig({ server: '  ' }) }),
    ).toEqual({
      message:
        'Enter an SMTP server, or choose an email provider to fill it in. Without one, no alert email can be sent.',
      locationLabel: 'Notifications → Email',
      path: '/alerts/notifications#email-notifications',
    });
  });

  it('lets a disabled email destination keep a blank SMTP server', () => {
    expect(
      getDestinationSaveValidationIssue({
        emailConfig: emailConfig({ enabled: false, server: '' }),
      }),
    ).toBeNull();
    expect(getDestinationSaveValidationIssue({ emailConfig: emailConfig() })).toBeNull();
  });

  it('blocks saving enabled email destinations with blank/malformed From, malformed recipients, or stale saved SMTP password', () => {
    expect(
      getDestinationSaveValidationIssue({
        emailConfig: emailConfig({ from: '   ' }),
      }),
    ).toEqual({
      message: 'Enter a From address. Without one, no alert email can be sent.',
      locationLabel: 'Notifications → Email',
      path: '/alerts/notifications#email-notifications',
    });

    expect(
      getDestinationSaveValidationIssue({
        emailConfig: emailConfig({ from: 'alerts@' }),
      }),
    ).toEqual({
      message:
        'Enter a valid email address (for example, alerts@example.com or Pulse <alerts@example.com>).',
      locationLabel: 'Notifications → Email',
      path: '/alerts/notifications#email-notifications',
    });

    expect(
      getDestinationSaveValidationIssue({
        emailConfig: emailConfig({
          server: 'smtp.other.example',
          hasPassword: true,
          password: '',
          savedServer: 'smtp.example.com',
          savedPort: 587,
          savedTls: false,
          savedStartTLS: true,
        }),
      }),
    ).toEqual({
      message:
        'Changing the SMTP server, port, or turning off encryption requires entering the password again.',
      locationLabel: 'Notifications → Email',
      path: '/alerts/notifications#email-notifications',
    });

    expect(
      getDestinationSaveValidationIssue({
        emailConfig: emailConfig({ to: ['ops@example.com', 'not-valid'] }),
      }),
    ).toEqual({
      message:
        'Recipient line 2 ("not-valid") is not a valid email address. Use address@example.com or Name <address@example.com>.',
      locationLabel: 'Notifications → Email',
      path: '/alerts/notifications#email-notifications',
    });

    expect(
      getDestinationSaveValidationIssue({
        emailConfig: emailConfig({ enabled: false, from: '' }),
      }),
    ).toBeNull();
  });

  it('blocks saving enabled Apprise destinations with blank required fields, malformed URLs, or stale saved API keys', () => {
    expect(
      getDestinationSaveValidationIssue({
        appriseConfig: appriseConfig({ mode: 'cli', targetsText: '   ' }),
      }),
    ).toEqual({
      message: 'Add at least one delivery target URL to send Apprise notifications.',
      locationLabel: 'Notifications → Apprise',
      path: '/alerts/notifications#apprise-notifications',
    });

    expect(
      getDestinationSaveValidationIssue({
        appriseConfig: appriseConfig({ mode: 'http', serverUrl: '   ' }),
      }),
    ).toEqual({
      message: 'Enter an Apprise server URL to send HTTP notifications.',
      locationLabel: 'Notifications → Apprise',
      path: '/alerts/notifications#apprise-notifications',
    });

    expect(
      getDestinationSaveValidationIssue({
        appriseConfig: appriseConfig({
          mode: 'http',
          serverUrl: 'https://apprise.internal:8000?foo=bar',
        }),
      }),
    ).toEqual({
      message: 'Apprise server URL cannot include a query string.',
      locationLabel: 'Notifications → Apprise',
      path: '/alerts/notifications#apprise-notifications',
    });

    expect(
      getDestinationSaveValidationIssue({
        appriseConfig: appriseConfig({
          mode: 'http',
          serverUrl: 'https://apprise-other.internal:8000',
          hasApiKey: true,
          apiKey: '',
          savedServerUrl: 'https://apprise.internal:8000',
          savedSkipTlsVerify: false,
        }),
      }),
    ).toEqual({
      message:
        'Changing the Apprise server URL or allowing self-signed certificates requires entering the API key again.',
      locationLabel: 'Notifications → Apprise',
      path: '/alerts/notifications#apprise-notifications',
    });

    expect(
      getDestinationSaveValidationIssue({
        appriseConfig: appriseConfig({ enabled: false, mode: 'http', serverUrl: '' }),
      }),
    ).toBeNull();
    expect(getDestinationSaveValidationIssue({ appriseConfig: appriseConfig() })).toBeNull();
  });
});

describe('useAlertsConfigurationState', () => {
  beforeEach(() => {
    mockGetConfig.mockReset();
    mockUpdateConfig.mockReset();
    mockPreviewBackupAlerts.mockReset();
    mockLoadDestinations.mockReset();
    mockSaveDestinations.mockReset();
    mockReplaceRawOverridesConfig.mockReset();
    mockRawOverridesConfig.mockReset();
    mockGetConfig.mockResolvedValue({ overrides: {} });
    mockUpdateConfig.mockResolvedValue({ success: true });
    mockLoadDestinations.mockResolvedValue(undefined);
    mockSaveDestinations.mockResolvedValue(undefined);
    mockRawOverridesConfig.mockReturnValue({});
  });

  it('surfaces canonical container runtime resources from the overrides owner', async () => {
    const { result } = renderHook(() =>
      useAlertsConfigurationState({
        activeTab: () => 'thresholds',
        allResources: () => [],
        byType: () => [],
        children: () => [],
        activeAlerts: {},
        removeAlerts: vi.fn(),
        setOverviewOverrides: vi.fn(),
        hasUnsavedChanges: () => false,
        setHasUnsavedChanges: vi.fn(),
      }),
    );

    await waitFor(() => {
      expect(mockGetConfig).toHaveBeenCalledTimes(1);
      expect(result.isReloadingConfig()).toBe(false);
    });
    expect(result.containerRuntimeResources).toBe(containerRuntimeResources);
    expect(result.containerRuntimeResources()).toEqual([
      expect.objectContaining({
        id: 'truenas-main',
        type: 'agent',
        platformType: 'truenas',
      }),
    ]);
  });

  it('sends the canonical TrueNAS override through the global configuration save', async () => {
    const setHasUnsavedChanges = vi.fn();
    mockRawOverridesConfig.mockReturnValue({
      'agent-b9ed6d0e20e94eaf': {
        memory: {
          trigger: 95,
          clear: 90,
        },
      },
    });

    const { result } = renderHook(() =>
      useAlertsConfigurationState({
        activeTab: () => 'thresholds',
        allResources: () => [],
        byType: () => [],
        children: () => [],
        activeAlerts: {},
        removeAlerts: vi.fn(),
        setOverviewOverrides: vi.fn(),
        hasUnsavedChanges: () => true,
        setHasUnsavedChanges,
      }),
    );

    await waitFor(() => {
      expect(mockGetConfig).toHaveBeenCalledTimes(1);
      expect(result.isReloadingConfig()).toBe(false);
    });
    await result.saveAlertConfiguration();

    expect(mockUpdateConfig).toHaveBeenCalledTimes(1);
    expect(mockUpdateConfig.mock.calls[0]?.[0]).toEqual(
      expect.objectContaining({
        overrides: {
          'agent-b9ed6d0e20e94eaf': {
            memory: {
              trigger: 95,
              clear: 90,
            },
          },
        },
      }),
    );
    expect(mockSaveDestinations).toHaveBeenCalledTimes(1);
    expect(setHasUnsavedChanges).toHaveBeenLastCalledWith(false);
  });
  // A user who raised Fresh Hours for a three-day backup cycle (#2858) went
  // back to their guests and still saw amber until a reload: the shields read
  // the shared activation config, which the save did not refresh.
  it('refreshes the shared activation config once a save lands', async () => {
    mockGetConfig.mockResolvedValueOnce({ overrides: {} });
    const { result } = renderHook(() =>
      useAlertsConfigurationState({
        activeTab: () => 'thresholds',
        allResources: () => [],
        byType: () => [],
        children: () => [],
        activeAlerts: {},
        removeAlerts: vi.fn(),
        setOverviewOverrides: vi.fn(),
        hasUnsavedChanges: () => true,
        setHasUnsavedChanges: vi.fn(),
      }),
    );
    await waitFor(() => expect(result.isReloadingConfig()).toBe(false));

    mockGetConfig.mockResolvedValue({
      overrides: {},
      backupDefaults: { freshHours: 72, staleHours: 96 },
    });
    await result.saveAlertConfiguration();

    await waitFor(() =>
      expect(useAlertsActivation().getBackupThresholds()).toEqual({
        freshHours: 72,
        staleHours: 96,
        freshHoursFromOverride: false,
        staleHoursFromOverride: false,
      }),
    );
  });

  it('counts the alerts that turning backup alerts on would raise', async () => {
    mockGetConfig.mockResolvedValue({ overrides: {}, backupDefaults: { enabled: false } });
    mockPreviewBackupAlerts.mockResolvedValue(24);
    const { result } = renderHook(() =>
      useAlertsConfigurationState({
        activeTab: () => 'thresholds',
        allResources: () => [],
        byType: () => [],
        children: () => [],
        activeAlerts: {},
        removeAlerts: vi.fn(),
        setOverviewOverrides: vi.fn(),
        hasUnsavedChanges: () => true,
        setHasUnsavedChanges: vi.fn(),
      }),
    );
    await waitFor(() => expect(result.isReloadingConfig()).toBe(false));
    expect(result.newBackupAlerts()).toBe(0);

    result.setBackupDefaults((prev) => ({ ...prev, enabled: true }));
    await waitFor(() => expect(result.newBackupAlerts()).toBe(24));
    expect(mockPreviewBackupAlerts).toHaveBeenCalledTimes(1);
    expect(mockPreviewBackupAlerts.mock.calls[0][0]).toMatchObject({
      backupDefaults: { enabled: true },
      snapshotDefaults: { enabled: false },
      overrides: {},
      ignoredGuestPrefixes: [],
      guestTagWhitelist: [],
      guestTagBlacklist: [],
    });

    result.setBackupDefaults((prev) => ({ ...prev, enabled: false }));
    await waitFor(() => expect(result.newBackupAlerts()).toBe(0));
  });

  it('previews per-guest backup/snapshot overrides while global defaults stay off', async () => {
    const [rawOverrides, setRawOverrides] = createSignal<Record<string, RawOverrideConfig>>({});
    mockRawOverridesConfig.mockImplementation(() => rawOverrides());
    mockReplaceRawOverridesConfig.mockImplementation((next: Record<string, RawOverrideConfig>) =>
      setRawOverrides(next),
    );
    mockGetConfig.mockResolvedValue({
      overrides: {},
      backupDefaults: { enabled: false, warningDays: 7, criticalDays: 14 },
      snapshotDefaults: { enabled: false, warningDays: 30, criticalDays: 45 },
    });
    mockPreviewBackupAlerts.mockResolvedValueOnce(1).mockResolvedValueOnce(2);

    const { result } = renderHook(() =>
      useAlertsConfigurationState({
        activeTab: () => 'thresholds',
        allResources: () => [],
        byType: () => [],
        children: () => [],
        activeAlerts: {},
        removeAlerts: vi.fn(),
        setOverviewOverrides: vi.fn(),
        hasUnsavedChanges: () => true,
        setHasUnsavedChanges: vi.fn(),
      }),
    );
    await waitFor(() => expect(result.isReloadingConfig()).toBe(false));
    expect(mockPreviewBackupAlerts).not.toHaveBeenCalled();

    setRawOverrides({
      'pve-1:node1:100': {
        cpu: { trigger: 95, clear: 90 },
        backup: { enabled: true, warningDays: 7, criticalDays: 14 },
      },
    });
    await waitFor(() => expect(result.newBackupAlerts()).toBe(1));
    expect(mockPreviewBackupAlerts).toHaveBeenCalledTimes(1);
    expect(mockPreviewBackupAlerts.mock.calls[0][0]).toMatchObject({
      backupDefaults: { enabled: false },
      snapshotDefaults: { enabled: false },
      overrides: {
        'pve-1:node1:100': {
          backup: { enabled: true, warningDays: 7, criticalDays: 14 },
        },
      },
      ignoredGuestPrefixes: [],
      guestTagWhitelist: [],
      guestTagBlacklist: [],
    });

    // Adding a per-guest snapshot override re-runs preview while defaults remain off.
    setRawOverrides({
      'pve-1:node1:100': {
        backup: { enabled: true, warningDays: 7, criticalDays: 14 },
        snapshot: { enabled: true, warningDays: 30, criticalDays: 45 },
      },
    });
    await waitFor(() => expect(result.newBackupAlerts()).toBe(2));
    expect(mockPreviewBackupAlerts).toHaveBeenCalledTimes(2);
    expect(mockPreviewBackupAlerts.mock.calls[1][0].overrides).toEqual({
      'pve-1:node1:100': {
        backup: { enabled: true, warningDays: 7, criticalDays: 14 },
        snapshot: { enabled: true, warningDays: 30, criticalDays: 45 },
      },
    });
  });

  it('re-runs backup preview when draft guest exclusions or overrides change without touching defaults, and ignores unrelated threshold edits', async () => {
    const [rawOverrides, setRawOverrides] = createSignal<Record<string, RawOverrideConfig>>({
      'pve-1:node1:100': { disabled: true },
    });
    mockRawOverridesConfig.mockImplementation(() => rawOverrides());
    mockReplaceRawOverridesConfig.mockImplementation((next: Record<string, RawOverrideConfig>) =>
      setRawOverrides(next),
    );
    mockGetConfig.mockResolvedValue({
      overrides: { 'pve-1:node1:100': { disabled: true } },
      backupDefaults: { enabled: true, warningDays: 7, criticalDays: 14 },
      snapshotDefaults: { enabled: false, warningDays: 30, criticalDays: 45 },
      ignoredGuestPrefixes: ['saved-'],
      guestTagWhitelist: [],
      guestTagBlacklist: [],
    });
    mockPreviewBackupAlerts
      .mockResolvedValueOnce(2)
      .mockResolvedValueOnce(1)
      .mockResolvedValueOnce(3);

    const { result } = renderHook(() =>
      useAlertsConfigurationState({
        activeTab: () => 'thresholds',
        allResources: () => [],
        byType: () => [],
        children: () => [],
        activeAlerts: {},
        removeAlerts: vi.fn(),
        setOverviewOverrides: vi.fn(),
        hasUnsavedChanges: () => true,
        setHasUnsavedChanges: vi.fn(),
      }),
    );
    await waitFor(() => expect(result.isReloadingConfig()).toBe(false));
    // Initial loaded state matches savedBackupDraft even when defaults are enabled.
    expect(mockPreviewBackupAlerts).not.toHaveBeenCalled();

    // Unrelated CPU threshold / note override edit must not trigger a preview request.
    setRawOverrides({
      'pve-1:node1:100': { disabled: true, cpu: { trigger: 95, clear: 90 }, note: 'noisy' },
    });
    await new Promise((resolve) => setTimeout(resolve, 400));
    expect(mockPreviewBackupAlerts).not.toHaveBeenCalled();

    // Editing draft ignoredGuestPrefixes re-runs preview with normalized draft exclusions.
    result.setIgnoredGuestPrefixes([' dev- ', '']);
    await waitFor(() => expect(result.newBackupAlerts()).toBe(2));
    expect(mockPreviewBackupAlerts).toHaveBeenCalledTimes(1);
    expect(mockPreviewBackupAlerts.mock.calls[0][0]).toMatchObject({
      overrides: { 'pve-1:node1:100': { disabled: true } },
      ignoredGuestPrefixes: ['dev-'],
      guestTagWhitelist: [],
      guestTagBlacklist: [],
    });

    // Editing draft guestTagWhitelist / guestTagBlacklist re-runs preview.
    result.setGuestTagWhitelist(['prod']);
    result.setGuestTagBlacklist(['ephemeral']);
    await waitFor(() => expect(result.newBackupAlerts()).toBe(1));
    expect(mockPreviewBackupAlerts).toHaveBeenCalledTimes(2);
    expect(mockPreviewBackupAlerts.mock.calls[1][0]).toMatchObject({
      ignoredGuestPrefixes: ['dev-'],
      guestTagWhitelist: ['prod'],
      guestTagBlacklist: ['ephemeral'],
    });

    // Clearing saved overrides and exclusions sends explicit empty {} and [] so the server clears saved filters.
    setRawOverrides({});
    result.setIgnoredGuestPrefixes([]);
    result.setGuestTagWhitelist([]);
    result.setGuestTagBlacklist([]);
    await waitFor(() => expect(result.newBackupAlerts()).toBe(3));
    expect(mockPreviewBackupAlerts).toHaveBeenCalledTimes(3);
    expect(mockPreviewBackupAlerts.mock.calls[2][0]).toMatchObject({
      overrides: {},
      ignoredGuestPrefixes: [],
      guestTagWhitelist: [],
      guestTagBlacklist: [],
    });
  });

  it('blocks saving and shows an error toast when paired thresholds are inverted', async () => {
    const errorSpy = vi.spyOn(notificationStore, 'error').mockImplementation(() => '');
    try {
      const { result } = renderHook(() =>
        useAlertsConfigurationState({
          activeTab: () => 'thresholds',
          allResources: () => [],
          byType: () => [],
          children: () => [],
          activeAlerts: {},
          removeAlerts: vi.fn(),
          setOverviewOverrides: vi.fn(),
          hasUnsavedChanges: () => true,
          setHasUnsavedChanges: vi.fn(),
        }),
      );
      await waitFor(() => expect(result.isReloadingConfig()).toBe(false));

      result.setAgentDefaults((prev) => ({
        ...prev,
        smartLifeWarning: 10,
        smartLifeCritical: 20,
      }));
      await result.saveAlertConfiguration();

      expect(mockUpdateConfig).not.toHaveBeenCalled();
      expect(errorSpy).toHaveBeenCalledWith(
        expect.stringContaining('Life remaining: warning (10%)'),
      );
    } finally {
      errorSpy.mockRestore();
    }
  });

  it.each(['destinations', 'schedule'] as const)(
    'surfaces actionable Thresholds location and clears once fixed when saving from %s with a pre-existing invalid persisted pair',
    async (tab) => {
      const errorSpy = vi.spyOn(notificationStore, 'error').mockImplementation(() => '');
      mockGetConfig.mockResolvedValue({
        overrides: {},
        pmgDefaults: {
          queueTotalWarning: 1500,
          queueTotalCritical: 1000,
        },
      });
      try {
        const { result } = renderHook(() =>
          useAlertsConfigurationState({
            activeTab: () => tab,
            allResources: () => [],
            byType: () => [],
            children: () => [],
            activeAlerts: {},
            removeAlerts: vi.fn(),
            setOverviewOverrides: vi.fn(),
            hasUnsavedChanges: () => true,
            setHasUnsavedChanges: vi.fn(),
          }),
        );
        await waitFor(() => expect(result.isReloadingConfig()).toBe(false));

        expect(result.blockedThresholdValidationIssue()).toBeNull();
        await result.saveAlertConfiguration();

        expect(mockUpdateConfig).not.toHaveBeenCalled();
        expect(errorSpy).toHaveBeenCalledWith(
          expect.stringContaining('Open Thresholds → Proxmox (Mail Gateways) to fix it.'),
        );
        expect(result.blockedThresholdValidationIssue()).toEqual({
          message: expect.stringContaining('Queue Crit (1000)'),
          locationLabel: 'Thresholds → Proxmox (Mail Gateways)',
          path: '/alerts/thresholds/proxmox#pmg',
        });

        result.setPMGThresholds((prev) => ({
          ...prev,
          queueTotalCritical: 1500,
        }));
        await waitFor(() => expect(result.blockedThresholdValidationIssue()).toBeNull());

        await result.saveAlertConfiguration();
        expect(mockUpdateConfig).toHaveBeenCalledTimes(1);
      } finally {
        errorSpy.mockRestore();
      }
    },
  );

  it('skips destination reads, validation, and writes when canManageDestinations is false so RBAC operators can save thresholds', async () => {
    const setHasUnsavedChanges = vi.fn();
    const { result } = renderHook(() =>
      useAlertsConfigurationState({
        activeTab: () => 'thresholds',
        canManageDestinations: () => false,
        allResources: () => [],
        byType: () => [],
        children: () => [],
        activeAlerts: {},
        removeAlerts: vi.fn(),
        setOverviewOverrides: vi.fn(),
        hasUnsavedChanges: () => true,
        setHasUnsavedChanges,
      }),
    );

    await waitFor(() => {
      expect(mockGetConfig).toHaveBeenCalledTimes(1);
      expect(result.isConfigLoaded()).toBe(true);
      expect(result.isReloadingConfig()).toBe(false);
    });
    expect(mockLoadDestinations).not.toHaveBeenCalled();

    await result.saveAlertConfiguration();

    expect(mockUpdateConfig).toHaveBeenCalledTimes(1);
    expect(mockSaveDestinations).not.toHaveBeenCalled();
    expect(setHasUnsavedChanges).toHaveBeenLastCalledWith(false);
  });
});
