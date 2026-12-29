import { cleanup, renderHook, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertsAPI } from '@/api/alerts';
import { NotificationsAPI } from '@/api/notifications';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { useAlertsConfigurationState } from '../useAlertsConfigurationState';
import type { AlertTab } from '../types';

vi.mock('@/api/alerts', () => ({
  AlertsAPI: {
    getConfig: vi.fn(),
    updateConfig: vi.fn(),
    getDeadManConfig: vi.fn(),
    updateDeadManConfig: vi.fn(),
  },
}));
vi.mock('@/api/notifications', () => ({
  NotificationsAPI: {
    getEmailConfig: vi.fn(),
    updateEmailConfig: vi.fn(),
    getAppriseConfig: vi.fn(),
    updateAppriseConfig: vi.fn(),
    getWebhooks: vi.fn(),
  },
}));
vi.mock('@/stores/license', () => ({ hasFeature: () => false }));
vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn() },
}));
vi.mock('@/utils/logger', () => ({ logger: { error: vi.fn() } }));

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

async function editor() {
  const hook = renderHook(() => {
    const [activeTab, setActiveTab] = createSignal<AlertTab>('destinations');
    const [dirty, setDirty] = createSignal(false);
    const state = useAlertsConfigurationState({
      activeTab,
      allResources: () => [],
      byType: () => [],
      children: () => [],
      activeAlerts: {},
      removeAlerts: vi.fn(),
      setOverviewOverrides: vi.fn(),
      hasUnsavedChanges: dirty,
      setHasUnsavedChanges: setDirty,
    });
    return { ...state, dirty, setActiveTab };
  });
  await waitFor(() => {
    expect(AlertsAPI.getConfig).toHaveBeenCalledTimes(1);
    expect(hook.result.isReloadingConfig()).toBe(false);
  });
  vi.mocked(notificationStore.success).mockClear();
  return hook;
}

function editEmail(state: Awaited<ReturnType<typeof editor>>['result'], server: string) {
  state.setEmailConfig({ ...state.emailConfig(), server });
  state.guardedSetHasUnsavedChanges(true);
}

describe('alert settings save acknowledgement', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    syncSessionPresentationPolicy(null);
    vi.mocked(AlertsAPI.getConfig).mockResolvedValue({ overrides: {} } as never);
    vi.mocked(AlertsAPI.updateConfig).mockResolvedValue({ success: true });
    vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValue({ pingUrl: '', configured: false });
    vi.mocked(AlertsAPI.updateDeadManConfig).mockResolvedValue({ success: true, configured: true });
    vi.mocked(NotificationsAPI.getEmailConfig).mockResolvedValue({
      enabled: true,
      server: 'smtp.saved.example.test',
      from: 'alerts@example.test',
      to: ['ops@example.test'],
    } as never);
    vi.mocked(NotificationsAPI.updateEmailConfig).mockResolvedValue({ success: true });
    vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValue({
      enabled: true,
      mode: 'http',
      serverUrl: 'https://apprise.saved.example.test',
      apiKey: '',
      hasApiKey: true,
    } as never);
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockImplementation(async (config) => ({
      ...config,
      apiKey: '',
      hasApiKey: true,
    }));
    vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValue([]);
  });

  it('saves one coherent click-time snapshot, not later destination edits', async () => {
    const { result } = await editor();
    const pending = deferred<{ success: boolean }>();
    vi.mocked(AlertsAPI.updateConfig).mockReturnValueOnce(pending.promise);
    editEmail(result, 'smtp.first.example.test');
    result.setAppriseConfig({
      ...result.appriseConfig(),
      serverUrl: 'https://apprise.first.example.test',
      apiKey: 'synthetic-first-key',
    });
    result.setDeadManPingUrl('https://watchdog.example.test/first');
    const save = result.saveAlertConfiguration();

    editEmail(result, 'smtp.newer.example.test');
    result.setAppriseConfig({
      ...result.appriseConfig(),
      serverUrl: 'https://apprise.newer.example.test',
    });
    result.setDeadManPingUrl('https://watchdog.example.test/newer');
    pending.resolve({ success: true });
    await save;

    expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledWith(
      expect.objectContaining({ server: 'smtp.first.example.test' }),
      { expectedOrgID: 'default', retry: false },
    );
    expect(NotificationsAPI.updateAppriseConfig).toHaveBeenCalledWith(
      expect.objectContaining({ serverUrl: 'https://apprise.first.example.test' }),
      { expectedOrgID: 'default', retry: false },
    );
    expect(AlertsAPI.updateDeadManConfig).toHaveBeenCalledWith(
      'https://watchdog.example.test/first',
      { expectedOrgID: 'default', retry: false },
    );
    expect(result.emailConfig().server).toBe('smtp.newer.example.test');
    expect(result.appriseConfig().serverUrl).toBe('https://apprise.newer.example.test');
    expect(result.deadManPingUrl()).toBe('https://watchdog.example.test/newer');
    expect(result.dirty()).toBe(true);
  });

  it('refuses default writes after a failed policy read until saved settings are loaded', async () => {
    vi.mocked(AlertsAPI.getConfig).mockRejectedValueOnce(
      new Error('Synthetic policy read failure'),
    );
    const { result } = await editor();
    expect(result.isConfigLoaded()).toBe(false);
    expect(result.configLoadError()).toContain('Saved alert settings could not be loaded');
    editEmail(result, 'smtp.not-loaded.example.test');
    await result.saveAlertConfiguration();
    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateEmailConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateAppriseConfig).not.toHaveBeenCalled();
    expect(AlertsAPI.updateDeadManConfig).not.toHaveBeenCalled();
    expect(notificationStore.success).not.toHaveBeenCalled();

    await result.loadAlertConfiguration();
    expect(result.isConfigLoaded()).toBe(true);
    expect(result.configLoadError()).toBeNull();
    editEmail(result, 'smtp.loaded.example.test');
    await result.saveAlertConfiguration();
    expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledWith(
      expect.objectContaining({ server: 'smtp.loaded.example.test' }),
      { expectedOrgID: 'default', retry: false },
    );
    expect(result.dirty()).toBe(false);
  });

  it('withdraws save admission while replacing a previously loaded context', async () => {
    const { result } = await editor();
    const pending = deferred<Awaited<ReturnType<typeof AlertsAPI.getConfig>>>();
    vi.mocked(AlertsAPI.getConfig).mockReturnValueOnce(pending.promise);
    const reload = result.loadAlertConfiguration();
    expect(result.isConfigLoaded()).toBe(false);
    await result.saveAlertConfiguration();
    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    pending.resolve({ overrides: {} } as never);
    await reload;
    expect(result.isConfigLoaded()).toBe(true);
  });

  it("does not reuse the old context's write admission when its replacement read fails", async () => {
    const { result } = await editor();
    vi.mocked(AlertsAPI.getConfig).mockRejectedValueOnce(
      new Error('Synthetic replacement failure'),
    );
    eventBus.emit('org_switched', 'synthetic-unavailable-org');
    await waitFor(() => {
      expect(AlertsAPI.getConfig).toHaveBeenCalledTimes(2);
      expect(result.isReloadingConfig()).toBe(false);
    });
    expect(result.isConfigLoaded()).toBe(false);
    editEmail(result, 'smtp.stale-context.example.test');
    await result.saveAlertConfiguration();
    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateEmailConfig).not.toHaveBeenCalled();
  });

  it('does not let an older failed read withdraw a newer loaded context', async () => {
    const { result } = await editor();
    const pending = deferred<Awaited<ReturnType<typeof AlertsAPI.getConfig>>>();
    vi.mocked(AlertsAPI.getConfig).mockReturnValueOnce(pending.promise);
    const superseded = result.loadAlertConfiguration();
    await result.loadAlertConfiguration();
    expect(result.isConfigLoaded()).toBe(true);
    pending.reject(new Error('Synthetic superseded read failure'));
    await superseded;
    expect(result.isConfigLoaded()).toBe(true);
    expect(result.configLoadError()).toBeNull();
  });

  it('keeps edits made during a destination write dirty after acknowledgement', async () => {
    const { result } = await editor();
    const pending = deferred<{ success: boolean }>();
    vi.mocked(NotificationsAPI.updateEmailConfig).mockReturnValueOnce(pending.promise);
    editEmail(result, 'smtp.first.example.test');
    const save = result.saveAlertConfiguration();
    await waitFor(() => expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledTimes(1));
    editEmail(result, 'smtp.newer.example.test');
    pending.resolve({ success: true });
    await save;

    expect(result.dirty()).toBe(true);
    expect(result.emailConfig().server).toBe('smtp.newer.example.test');
    expect(notificationStore.success).toHaveBeenLastCalledWith(
      expect.stringContaining('still unsaved'),
    );
    await result.saveAlertConfiguration();
    expect(NotificationsAPI.updateEmailConfig).toHaveBeenLastCalledWith(
      expect.objectContaining({ server: 'smtp.newer.example.test' }),
      { expectedOrgID: 'default', retry: false },
    );
    expect(result.dirty()).toBe(false);
  });

  it('does not replace a newer Apprise draft with the older saved response', async () => {
    const { result } = await editor();
    const pending = deferred<Awaited<ReturnType<typeof NotificationsAPI.updateAppriseConfig>>>();
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockReturnValueOnce(pending.promise);
    result.setAppriseConfig({ ...result.appriseConfig(), configKey: 'first' });
    result.guardedSetHasUnsavedChanges(true);
    const save = result.saveAlertConfiguration();
    await waitFor(() => expect(NotificationsAPI.updateAppriseConfig).toHaveBeenCalledTimes(1));
    result.setAppriseConfig({
      ...result.appriseConfig(),
      configKey: 'newer',
      apiKey: 'synthetic-new-draft',
    });
    result.guardedSetHasUnsavedChanges(true);
    pending.resolve({
      enabled: true,
      mode: 'http',
      configKey: 'first',
      apiKey: '',
      hasApiKey: true,
    } as never);
    await save;

    expect(result.appriseConfig().configKey).toBe('newer');
    expect(result.appriseConfig().apiKey).toBe('synthetic-new-draft');
    expect(result.dirty()).toBe(true);
  });

  it('admits only one save until the preceding writes complete', async () => {
    const { result } = await editor();
    const pending = deferred<{ success: boolean }>();
    vi.mocked(AlertsAPI.updateConfig).mockReturnValue(pending.promise);
    editEmail(result, 'smtp.first.example.test');
    const first = result.saveAlertConfiguration();
    const duplicate = result.saveAlertConfiguration();
    pending.resolve({ success: true });
    await Promise.all([first, duplicate]);

    expect(AlertsAPI.updateConfig).toHaveBeenCalledTimes(1);
    expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledTimes(1);
    expect(NotificationsAPI.updateAppriseConfig).toHaveBeenCalledTimes(1);
    expect(AlertsAPI.updateDeadManConfig).toHaveBeenCalledTimes(1);
  });

  it('retains unsaved destination drafts when switching settings tabs', async () => {
    const { result } = await editor();
    editEmail(result, 'smtp.draft.example.test');
    result.setActiveTab('schedule');
    result.setActiveTab('destinations');
    await Promise.resolve();
    await Promise.resolve();

    expect(NotificationsAPI.getEmailConfig).toHaveBeenCalledTimes(1);
    expect(result.emailConfig().server).toBe('smtp.draft.example.test');
    expect(result.dirty()).toBe(true);
  });

  it('retains drafts on a failed write and admits a deliberate retry', async () => {
    const { result } = await editor();
    editEmail(result, 'smtp.retry.example.test');
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockRejectedValueOnce(
      new Error('Synthetic save failure'),
    );
    await expect(result.saveAlertConfiguration()).rejects.toThrow('Synthetic save failure');
    expect(result.dirty()).toBe(true);
    expect(result.emailConfig().server).toBe('smtp.retry.example.test');
    expect(notificationStore.success).not.toHaveBeenCalled();
    expect(AlertsAPI.updateDeadManConfig).not.toHaveBeenCalled();

    await result.saveAlertConfiguration();
    expect(result.dirty()).toBe(false);
    expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledTimes(2);
  });

  it('only reports a completed save when every requested write succeeded', async () => {
    const { result } = await editor();
    editEmail(result, 'smtp.accepted.example.test');
    result.setAppriseConfig({ ...result.appriseConfig(), apiKey: 'synthetic-replacement' });
    result.guardedSetHasUnsavedChanges(true);
    await result.saveAlertConfiguration();

    expect(result.dirty()).toBe(false);
    expect(result.appriseConfig().apiKey).toBe('');
    expect(result.appriseConfig().hasApiKey).toBe(true);
    expect(notificationStore.success).toHaveBeenCalledTimes(1);
  });

  it('stops unsent destination writes after the organisation changes', async () => {
    const { result } = await editor();
    const pending = deferred<{ success: boolean }>();
    vi.mocked(AlertsAPI.updateConfig).mockReturnValueOnce(pending.promise);
    editEmail(result, 'smtp.previous-org.example.test');
    const save = result.saveAlertConfiguration();
    eventBus.emit('org_switched', 'synthetic-other-org');
    await waitFor(() => expect(AlertsAPI.getConfig).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(result.isReloadingConfig()).toBe(false));
    pending.resolve({ success: true });
    await save;

    expect(NotificationsAPI.updateEmailConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateAppriseConfig).not.toHaveBeenCalled();
    expect(AlertsAPI.updateDeadManConfig).not.toHaveBeenCalled();
    expect(notificationStore.success).not.toHaveBeenCalled();
    expect(result.emailConfig().server).toBe('smtp.saved.example.test');
  });

  it('stops later writes when the organisation changes during the email request', async () => {
    const { result } = await editor();
    const pending = deferred<{ success: boolean }>();
    vi.mocked(NotificationsAPI.updateEmailConfig).mockReturnValueOnce(pending.promise);
    editEmail(result, 'smtp.previous-org.example.test');
    const save = result.saveAlertConfiguration();
    await waitFor(() => expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledTimes(1));
    eventBus.emit('org_switched', 'synthetic-other-org');
    await waitFor(() => expect(AlertsAPI.getConfig).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(result.isReloadingConfig()).toBe(false));
    pending.resolve({ success: true });
    await save;

    expect(NotificationsAPI.updateAppriseConfig).not.toHaveBeenCalled();
    expect(AlertsAPI.updateDeadManConfig).not.toHaveBeenCalled();
    expect(notificationStore.success).not.toHaveBeenCalled();
    expect(result.emailConfig().server).toBe('smtp.saved.example.test');
  });

  it('blocks partial alert saves when the external watchdog URL is invalid', async () => {
    const { result } = await editor();
    editEmail(result, 'smtp.should-not-save.example.test');
    result.setDeadManPingUrl('https://hc-ping.com/check-1/fail');
    result.guardedSetHasUnsavedChanges(true);

    await result.saveAlertConfiguration();

    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateEmailConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateAppriseConfig).not.toHaveBeenCalled();
    expect(AlertsAPI.updateDeadManConfig).not.toHaveBeenCalled();
    expect(notificationStore.error).toHaveBeenCalledWith(
      expect.stringContaining('Use the base success ping URL without /fail.'),
    );
    expect(result.dirty()).toBe(true);
  });

  it('masks a newly saved external watchdog URL and bumps status refresh once acknowledged', async () => {
    const { result } = await editor();
    expect(result.deadManSavedConfigured()).toBe(false);
    expect(result.deadManStatusRefreshVersion()).toBe(0);

    result.setDeadManPingUrl('  https://watchdog.example.test/ping/secret-token  ');
    result.guardedSetHasUnsavedChanges(true);
    await result.saveAlertConfiguration();

    expect(AlertsAPI.updateDeadManConfig).toHaveBeenCalledWith(
      'https://watchdog.example.test/ping/secret-token',
      { expectedOrgID: 'default', retry: false },
    );
    expect(result.deadManPingUrl()).toBe('***REDACTED***');
    expect(result.deadManSavedConfigured()).toBe(true);
    expect(result.deadManStatusRefreshVersion()).toBe(1);
    expect(result.dirty()).toBe(false);

    vi.mocked(AlertsAPI.updateDeadManConfig).mockResolvedValueOnce({
      success: true,
      configured: false,
    });
    result.setDeadManPingUrl('');
    result.guardedSetHasUnsavedChanges(true);
    await result.saveAlertConfiguration();

    expect(result.deadManPingUrl()).toBe('');
    expect(result.deadManSavedConfigured()).toBe(false);
    expect(result.deadManStatusRefreshVersion()).toBe(2);
  });

  it('does not advance an unfinished save after the editor unmounts', async () => {
    const { result } = await editor();
    const pending = deferred<{ success: boolean }>();
    vi.mocked(AlertsAPI.updateConfig).mockReturnValueOnce(pending.promise);
    editEmail(result, 'smtp.unmounted.example.test');
    const save = result.saveAlertConfiguration();
    cleanup();
    pending.resolve({ success: true });
    await save;

    expect(NotificationsAPI.updateEmailConfig).not.toHaveBeenCalled();
    expect(notificationStore.success).not.toHaveBeenCalled();
  });

  it('blocks saving malformed enabled Email settings before writing alert config and clears once fixed', async () => {
    const { result } = await editor();
    result.setActiveTab('schedule');
    editEmail(result, 'smtp://smtp.gmail.com:587');

    await result.saveAlertConfiguration();

    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateEmailConfig).not.toHaveBeenCalled();
    expect(result.blockedThresholdValidationIssue()).toEqual({
      message: expect.stringContaining('Enter only the SMTP'),
      locationLabel: 'Notifications → Email',
      path: '/alerts/notifications#email-notifications',
    });
    expect(notificationStore.error).toHaveBeenCalledWith(
      expect.stringContaining('Open Notifications → Email to fix it.'),
    );

    editEmail(result, 'smtp.gmail.com');
    await waitFor(() => expect(result.blockedThresholdValidationIssue()).toBeNull());

    await result.saveAlertConfiguration();
    expect(AlertsAPI.updateConfig).toHaveBeenCalledTimes(1);
    expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledTimes(1);
  });

  it('does not block saving when malformed Email or Apprise settings are disabled', async () => {
    const { result } = await editor();
    result.setEmailConfig({
      ...result.emailConfig(),
      enabled: false,
      server: 'smtp://invalid:587',
    });
    result.setAppriseConfig({
      ...result.appriseConfig(),
      enabled: false,
      mode: 'http',
      serverUrl: 'ftp://invalid.local',
    });
    result.guardedSetHasUnsavedChanges(true);

    await result.saveAlertConfiguration();

    expect(AlertsAPI.updateConfig).toHaveBeenCalledTimes(1);
    expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledTimes(1);
    expect(result.blockedThresholdValidationIssue()).toBeNull();
  });

  it('blocks saving malformed enabled Apprise settings and surfaces Notifications → Apprise location', async () => {
    const { result } = await editor();
    result.setActiveTab('thresholds');
    result.setAppriseConfig({
      ...result.appriseConfig(),
      enabled: true,
      mode: 'http',
      serverUrl: 'ftp://apprise.internal:8000',
    });
    result.guardedSetHasUnsavedChanges(true);

    await result.saveAlertConfiguration();

    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(result.blockedThresholdValidationIssue()).toEqual({
      message: 'Apprise server URL must start with http:// or https://.',
      locationLabel: 'Notifications → Apprise',
      path: '/alerts/notifications#apprise-notifications',
    });
    expect(notificationStore.error).toHaveBeenCalledWith(
      expect.stringContaining('Open Notifications → Apprise to fix it.'),
    );

    result.setAppriseConfig({
      ...result.appriseConfig(),
      mode: 'http',
      serverUrl: 'https://apprise.other.example.test',
      apiKey: '',
    });
    await result.saveAlertConfiguration();
    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(result.blockedThresholdValidationIssue()).toEqual({
      message:
        'Changing the Apprise server URL or allowing self-signed certificates requires entering the API key again.',
      locationLabel: 'Notifications → Apprise',
      path: '/alerts/notifications#apprise-notifications',
    });

    result.setAppriseConfig({
      ...result.appriseConfig(),
      mode: 'http',
      serverUrl: 'https://apprise.saved.example.test',
      configKey: '/notify/ops',
      apiKey: '',
    });
    await result.saveAlertConfiguration();
    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(result.blockedThresholdValidationIssue()).toEqual({
      message: 'Enter only the config key without /notify/.',
      locationLabel: 'Notifications → Apprise',
      path: '/alerts/notifications#apprise-notifications',
    });

    result.setAppriseConfig({
      ...result.appriseConfig(),
      mode: 'http',
      serverUrl: 'https://apprise.saved.example.test',
      configKey: 'ops',
      apiKeyHeader: 'X-API-KEY: secret',
    });
    await result.saveAlertConfiguration();
    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(result.blockedThresholdValidationIssue()).toEqual({
      message: 'Enter only the header name, without a colon or value.',
      locationLabel: 'Notifications → Apprise',
      path: '/alerts/notifications#apprise-notifications',
    });

    result.setAppriseConfig({
      ...result.appriseConfig(),
      mode: 'cli',
      targetsText: '--verbose',
    });
    await result.saveAlertConfiguration();
    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(result.blockedThresholdValidationIssue()?.locationLabel).toBe('Notifications → Apprise');

    result.setAppriseConfig({
      ...result.appriseConfig(),
      targetsText: 'discord://token',
    });
    await waitFor(() => expect(result.blockedThresholdValidationIssue()).toBeNull());
  });

  it('surfaces Schedule → Quiet hours and Notifications → External watchdog jump targets on cross-tab save blocks', async () => {
    const { result } = await editor();
    result.setActiveTab('thresholds');
    result.setScheduleQuietHours({
      ...result.scheduleQuietHours(),
      enabled: true,
      days: {
        sunday: false,
        monday: false,
        tuesday: false,
        wednesday: false,
        thursday: false,
        friday: false,
        saturday: false,
      },
    });
    result.guardedSetHasUnsavedChanges(true);

    await result.saveAlertConfiguration();
    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(result.blockedThresholdValidationIssue()).toEqual({
      message: 'Select at least one quiet day, or disable quiet hours.',
      locationLabel: 'Schedule → Quiet hours',
      path: '/alerts/schedule#quiet-hours',
    });
    expect(notificationStore.error).toHaveBeenCalledWith(
      expect.stringContaining('Open Schedule → Quiet hours to fix it.'),
    );

    result.setScheduleQuietHours({
      ...result.scheduleQuietHours(),
      enabled: false,
    });
    result.setDeadManPingUrl('ftp://watchdog.example.test/ping');
    await result.saveAlertConfiguration();
    expect(result.blockedThresholdValidationIssue()).toEqual({
      message: expect.stringContaining('http:// or https://'),
      locationLabel: 'Notifications → External watchdog',
      path: '/alerts/notifications#external-watchdog',
    });
    expect(notificationStore.error).toHaveBeenCalledWith(
      expect.stringContaining('Open Notifications → External watchdog to fix it.'),
    );
  });

  it('records a distinct partial-save error when alert config saves but destination writes fail', async () => {
    const { result } = await editor();
    editEmail(result, 'smtp.partial-failure.example.test');
    vi.mocked(NotificationsAPI.updateEmailConfig).mockRejectedValueOnce(
      new Error('SMTP settings could not be written to disk'),
    );

    await expect(result.saveAlertConfiguration()).rejects.toThrow(
      'SMTP settings could not be written to disk',
    );
    expect(result.saveError()).toBe(
      'Thresholds and schedule were saved, but notification destinations failed to save: SMTP settings could not be written to disk',
    );

    result.clearSaveError();
    expect(result.saveError()).toBeNull();

    vi.mocked(AlertsAPI.updateConfig).mockRejectedValueOnce(new Error('Alert store read-only'));
    await expect(result.saveAlertConfiguration()).rejects.toThrow('Alert store read-only');
    expect(result.saveError()).toBe('Alert store read-only');

    await result.saveAlertConfiguration();
    expect(result.saveError()).toBeNull();
  });

  afterEach(() => {
    syncSessionPresentationPolicy(null);
    cleanup();
  });

  it('saves only alert policy and watchdog when a token has monitoring:write + settings:read without settings:write', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'monitoring:write', 'settings:read'],
      settingsCapabilities: { infrastructureRead: true, alertPolicyWrite: true } as never,
    });
    const { result } = await editor();
    result.setDeadManPingUrl('https://watchdog.example.test/scoped');
    result.guardedSetHasUnsavedChanges(true);

    await result.saveAlertConfiguration();

    expect(AlertsAPI.updateConfig).toHaveBeenCalledTimes(1);
    expect(AlertsAPI.updateDeadManConfig).toHaveBeenCalledWith(
      'https://watchdog.example.test/scoped',
      expect.any(Object),
    );
    expect(NotificationsAPI.updateEmailConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateAppriseConfig).not.toHaveBeenCalled();
    expect(result.dirty()).toBe(false);
  });

  it('saves only notification destinations when a token has monitoring:read + settings:read + settings:write without monitoring:write', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read', 'settings:write'],
      settingsCapabilities: { infrastructureRead: true, alertPolicyWrite: false } as never,
    });
    const { result } = await editor();
    editEmail(result, 'smtp.scoped-writer.example.test');

    await result.saveAlertConfiguration();

    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(AlertsAPI.updateDeadManConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateEmailConfig).toHaveBeenCalledTimes(1);
    expect(NotificationsAPI.updateAppriseConfig).toHaveBeenCalledTimes(1);
    expect(result.dirty()).toBe(false);
  });

  it('ignores dirty marks and skips every write request when a token has only monitoring:read + settings:read', async () => {
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'settings:read'],
      settingsCapabilities: { infrastructureRead: true, alertPolicyWrite: false } as never,
    });
    const { result } = await editor();
    result.guardedSetHasUnsavedChanges(true);
    expect(result.dirty()).toBe(false);

    await result.saveAlertConfiguration();

    expect(AlertsAPI.updateConfig).not.toHaveBeenCalled();
    expect(AlertsAPI.updateDeadManConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateEmailConfig).not.toHaveBeenCalled();
    expect(NotificationsAPI.updateAppriseConfig).not.toHaveBeenCalled();
  });
});
