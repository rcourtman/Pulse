import { renderHook, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertsAPI } from '@/api/alerts';
import { NotificationsAPI } from '@/api/notifications';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { AlertConfig } from '@/types/alerts';
import { useAlertsConfigurationState } from '../useAlertsConfigurationState';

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

const at = (trigger: number) => ({ trigger, clear: Math.max(0, trigger - 5) });

// Every value differs from the factory one, and values that could be mixed up
// differ from each other, so a setting that is dropped, reset or stored under
// another name on its way through the editor shows up.
const customisedConfig = () =>
  ({
    identitySchemaVersion: 3,
    guestDefaults: {
      cpu: at(41),
      memory: at(42),
      disk: at(43),
      diskRead: at(44),
      diskWrite: at(45),
      networkIn: at(46),
      networkOut: at(47),
      disableConnectivity: true,
      poweredOffSeverity: 'critical',
    },
    nodeDefaults: { cpu: at(51), memory: at(52), disk: at(53), temperature: at(54) },
    pbsDefaults: { cpu: at(55), memory: at(56) },
    kubernetesDefaults: {
      cpu: at(61),
      memory: at(62),
      disk: at(63),
      diskRead: at(64),
      diskWrite: at(65),
      networkIn: at(66),
      networkOut: at(67),
    },
    truenasDefaults: {
      cpu: at(71),
      memory: at(72),
      disk: at(73),
      usage: at(74),
      temperature: at(75),
      diskRead: at(76),
      diskWrite: at(77),
      networkIn: at(78),
      networkOut: at(79),
    },
    truenasDiskDefaults: { temperature: at(48) },
    vmwareDefaults: {
      cpu: at(81),
      memory: at(82),
      disk: at(83),
      usage: at(84),
      diskRead: at(86),
      diskWrite: at(87),
      networkIn: at(88),
      networkOut: at(89),
    },
    agentDefaults: {
      cpu: at(91),
      memory: at(92),
      disk: at(93),
      diskTemperature: at(49),
      smartHealthFailure: 0,
      smartReallocated: 2,
      smartPending: 3,
      smartUncorrectable: 4,
      smartMediaErrors: 5,
      smartCrcErrorDelta: 6,
      smartLifeWarning: 17,
      smartLifeCritical: 7,
      smartSpareWarning: 28,
      smartSpareCritical: 18,
    },
    diskTempByType: { nvme: at(74), sas: at(59), sata: at(47) },
    diskFillByType: { nvme: { trigger: 97, clear: 80 } },
    dockerDefaults: {
      cpu: at(31),
      memory: at(32),
      disk: at(33),
      restartCount: 7,
      restartWindow: 900,
      memoryWarnPct: 71,
      memoryCriticalPct: 79,
      serviceWarnGapPercent: 21,
      serviceCriticalGapPercent: 61,
      stateDisableConnectivity: true,
      statePoweredOffSeverity: 'critical',
      updateAlertDelayHours: 72,
    },
    dockerMutedContainerHosts: { 'docker-host-1': true },
    dockerIgnoredContainerPrefixes: ['ci-'],
    ignoredGuestPrefixes: ['tmp-'],
    vmMemoryAlertsIncludeCache: true,
    guestTagWhitelist: ['prod'],
    guestTagBlacklist: ['lab'],
    storageDefault: at(77),
    timeThresholds: { guest: 11, node: 12, storage: 13, pbs: 14, agent: 15, pod: 16 },
    metricTimeThresholds: { guest: { cpu: 120 } },
    metricEvaluationWindows: { all: { cpu: 600 }, node: { memory: 60 } },
    backupDefaults: {
      enabled: true,
      warningDays: 3,
      criticalDays: 5,
      freshHours: 30,
      staleHours: 90,
      alertOrphaned: false,
      ignoreVMIDs: ['9*'],
    },
    snapshotDefaults: {
      enabled: true,
      warningDays: 9,
      criticalDays: 12,
      warningSizeGiB: 20.5,
      criticalSizeGiB: 40.5,
    },
    pmgDefaults: {
      queueTotalWarning: 501,
      queueTotalCritical: 1002,
      oldestMessageWarnMins: 31,
      oldestMessageCritMins: 62,
      deferredQueueWarn: 203,
      deferredQueueCritical: 504,
      holdQueueWarn: 105,
      holdQueueCritical: 306,
      quarantineSpamWarn: 2007,
      quarantineSpamCritical: 5008,
      quarantineVirusWarn: 2009,
      quarantineVirusCritical: 5010,
      quarantineGrowthWarnPct: 26,
      quarantineGrowthWarnMin: 252,
      quarantineGrowthCritPct: 53,
      quarantineGrowthCritMin: 504,
    },
    overrides: {
      'guest:pve:101': {
        cpu: { trigger: 95, clear: 60 },
        note: 'batch jobs',
        poweredOffSeverity: 'critical',
        backup: { enabled: true, warningDays: 0, criticalDays: 0, excludeFromCoverage: true },
      },
      // Belongs to a machine that is not reporting at the moment.
      'agent-gone': { disabled: true },
    },
    schedule: {
      quietHours: {
        enabled: true,
        start: '21:15',
        end: '06:45',
        timezone: 'Pacific/Auckland',
        days: {
          monday: false,
          tuesday: true,
          wednesday: false,
          thursday: true,
          friday: false,
          saturday: true,
          sunday: true,
        },
        suppress: { performance: true, storage: false, offline: true },
      },
      cooldown: 35,
      initialNotify: 'apprise',
      notifyOnResolve: false,
      maxAlertsHour: 4,
      escalation: {
        enabled: true,
        repeatCritical: true,
        repeatEvery: 45,
        levels: [
          { after: 20, notify: 'email', destinationIds: ['email'] },
          { after: 50, notify: 'webhook', destinationIds: ['webhook:pager', 'webhook:chat'] },
        ],
      },
      grouping: { enabled: true, window: 90, byNode: false, byGuest: true },
    },
  }) as unknown as AlertConfig;

const DISABLE_SWITCHES = [
  'disableAllNodes',
  'disableAllGuests',
  'disableAllAgents',
  'disableAllStorage',
  'disableAllPBS',
  'disableAllPMG',
  'disableAllDockerHosts',
  'disableAllDockerServices',
  'disableAllDockerContainers',
  'disableAllKubernetes',
  'disableAllTrueNAS',
  'disableAllVMware',
  'disableAllNodesOffline',
  'disableAllGuestsOffline',
  'disableAllAgentsOffline',
  'disableAllPBSOffline',
  'disableAllPMGOffline',
  'disableAllDockerHostsOffline',
] as const;

const savedEmail = {
  enabled: true,
  provider: 'Custom',
  server: 'smtp.saved.example.test',
  port: 2525,
  username: 'mailer',
  password: '',
  hasPassword: true,
  from: 'alerts@example.test',
  to: ['ops@example.test', 'night@example.test'],
  tls: false,
  startTLS: true,
  rateLimit: 12,
  tagFilter: ['prod'],
  tagFilterMode: 'any',
  minimumSeverity: 'critical',
  subjectPrefix: '[lab]',
  brandName: 'Homelab',
  footerNote: 'Call Sam',
};
const savedApprise = {
  enabled: true,
  mode: 'http',
  targets: ['discord://one', 'mailto://two'],
  cliPath: 'apprise',
  timeoutSeconds: 40,
  serverUrl: 'https://apprise.saved.example.test',
  configKey: 'house',
  apiKey: '',
  hasApiKey: true,
  apiKeyHeader: 'X-House-Key',
  skipTlsVerify: true,
  minimumSeverity: 'warning',
};

async function openAlertSettings() {
  const hook = renderHook(() => {
    const [dirty, setDirty] = createSignal(false);
    const state = useAlertsConfigurationState({
      activeTab: () => 'thresholds',
      allResources: () => [],
      byType: () => [],
      children: () => [],
      activeAlerts: {},
      removeAlerts: vi.fn(),
      setOverviewOverrides: vi.fn(),
      hasUnsavedChanges: dirty,
      setHasUnsavedChanges: setDirty,
    });
    return { ...state, dirty };
  });
  await waitFor(() => expect(hook.result.isConfigLoaded()).toBe(true));
  await waitFor(() => expect(hook.result.isReloadingConfig()).toBe(false));
  return hook.result;
}

const lastSavedPolicy = () => vi.mocked(AlertsAPI.updateConfig).mock.lastCall?.[0];

describe('saving alert settings keeps what the user did not change', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    syncSessionPresentationPolicy(null);
    vi.mocked(AlertsAPI.getConfig).mockImplementation(async () => customisedConfig());
    vi.mocked(AlertsAPI.updateConfig).mockResolvedValue({ success: true });
    vi.mocked(AlertsAPI.getDeadManConfig).mockResolvedValue({ pingUrl: '', configured: true });
    vi.mocked(AlertsAPI.updateDeadManConfig).mockResolvedValue({ success: true, configured: true });
    vi.mocked(NotificationsAPI.getEmailConfig).mockResolvedValue({ ...savedEmail } as never);
    vi.mocked(NotificationsAPI.updateEmailConfig).mockResolvedValue({ success: true });
    vi.mocked(NotificationsAPI.getAppriseConfig).mockResolvedValue({ ...savedApprise } as never);
    vi.mocked(NotificationsAPI.updateAppriseConfig).mockResolvedValue({ ...savedApprise } as never);
    vi.mocked(NotificationsAPI.getWebhooks).mockResolvedValue([]);
  });

  // Guards against changing one limit and silently losing another section's
  // thresholds, schedule, muted hosts or per-resource overrides.
  it('changes only the edited threshold across a full save', async () => {
    const settings = await openAlertSettings();

    settings.setNodeDefaults((current) => ({ ...current, cpu: 66 }));
    settings.guardedSetHasUnsavedChanges(true);
    await settings.saveAlertConfiguration();

    const expected = customisedConfig();
    expected.nodeDefaults = { ...expected.nodeDefaults, cpu: at(66) };
    expect(lastSavedPolicy()).toMatchObject(expected);
    // toMatchObject ignores extra keys, which here would be invented overrides.
    expect(lastSavedPolicy()?.overrides).toEqual(expected.overrides);
    expect(settings.dirty()).toBe(false);
  });

  // Guards against a switch wired to its neighbour: turning alerts off for one
  // kind of resource must not silence another kind after a save.
  it('keeps each "turn off all alerts" switch on its own resource kind', async () => {
    const settings = await openAlertSettings();

    for (const enabledSwitch of DISABLE_SWITCHES) {
      const flags = Object.fromEntries(
        DISABLE_SWITCHES.map((name) => [name, name === enabledSwitch]),
      );
      vi.mocked(AlertsAPI.getConfig).mockImplementation(async () => ({
        ...customisedConfig(),
        ...flags,
      }));
      await settings.loadAlertConfiguration();
      await settings.saveAlertConfiguration();
      expect(lastSavedPolicy(), enabledSwitch).toMatchObject(flags);
    }
  });

  // Guards against Discard leaving a rejected edit behind, which the next save
  // would then write.
  it('returns every edited section to its saved value on Discard', async () => {
    const settings = await openAlertSettings();

    settings.setGuestDefaults((current) => ({ ...current, cpu: 99 }));
    settings.setDisableAllStorage(true);
    settings.setDockerIgnoredPrefixes(['web-']);
    settings.setScheduleQuietHours((current) => ({
      ...current,
      enabled: false,
      days: { ...current.days, monday: true },
    }));
    settings.setScheduleEscalation((current) => ({ ...current, levels: [] }));
    settings.setRawOverridesConfig({});
    settings.setEmailConfig({ ...settings.emailConfig(), to: [] });
    settings.guardedSetHasUnsavedChanges(true);
    expect(settings.dirty()).toBe(true);

    await settings.loadAlertConfiguration({ notify: true });
    expect(settings.dirty()).toBe(false);

    await settings.saveAlertConfiguration();
    expect(lastSavedPolicy()).toMatchObject({ ...customisedConfig(), disableAllStorage: false });
    expect(vi.mocked(NotificationsAPI.updateEmailConfig).mock.lastCall?.[0].to).toEqual(
      savedEmail.to,
    );
  });

  // The settings page writes the destinations on every save, so a threshold
  // change must send them back as they were. The server reads a blank secret,
  // or the mask, as "keep the saved one"; a blank watchdog address removes it.
  it('sends saved destinations back intact, without inventing or removing secrets', async () => {
    const settings = await openAlertSettings();

    settings.setNodeDefaults((current) => ({ ...current, cpu: 66 }));
    settings.guardedSetHasUnsavedChanges(true);
    await settings.saveAlertConfiguration();

    const { hasPassword: _password, ...email } = savedEmail;
    const { hasApiKey: _key, ...apprise } = savedApprise;
    expect(vi.mocked(NotificationsAPI.updateEmailConfig).mock.lastCall?.[0]).toMatchObject(email);
    expect(vi.mocked(NotificationsAPI.updateAppriseConfig).mock.lastCall?.[0]).toMatchObject(
      apprise,
    );
    expect(vi.mocked(AlertsAPI.updateDeadManConfig).mock.lastCall?.[0]).toBe('***REDACTED***');
    // Still known as saved, so the next save does not ask for them again.
    expect(settings.emailConfig().hasPassword).toBe(true);
    expect(settings.appriseConfig().hasApiKey).toBe(true);
    expect(settings.deadManSavedConfigured()).toBe(true);
  });

  // Turning cooldown off is stored as 0 minutes. Guards against an Off cooldown
  // coming back On, and against switching it on again with a zero wait.
  it('saves a cooldown that is off as zero and reads it back off', async () => {
    const settings = await openAlertSettings();

    settings.setScheduleCooldown((current) => ({ ...current, enabled: false }));
    await settings.saveAlertConfiguration();
    const saved = lastSavedPolicy();
    expect(saved?.schedule?.cooldown).toBe(0);
    expect(saved?.schedule?.maxAlertsHour).toBe(4);

    vi.mocked(AlertsAPI.getConfig).mockResolvedValue(saved as AlertConfig);
    await settings.loadAlertConfiguration();
    expect(settings.scheduleCooldown().enabled).toBe(false);
  });
});
