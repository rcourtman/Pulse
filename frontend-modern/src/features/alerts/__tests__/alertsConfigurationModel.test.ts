import { describe, expect, it } from 'vitest';

import { ALERT_RESOURCE_METRIC_OFF_VALUE } from '@/components/Alerts/alertResourceTableModel';
import type { AlertConfig } from '@/types/alerts';

import {
  ALERT_DOCKER_GAP_VALIDATION_ERROR,
  buildAlertsConfigurationPayload,
  createDefaultAlertsConfigurationSnapshot,
  FACTORY_DOCKER_DEFAULTS,
  FACTORY_GUEST_DEFAULTS,
  FACTORY_STORAGE_DEFAULT,
  readAlertsConfigurationSnapshot,
} from '../alertsConfigurationModel';

describe('alertsConfigurationModel', () => {
  it('creates the canonical default snapshot', () => {
    const snapshot = createDefaultAlertsConfigurationSnapshot();

    expect(snapshot.identitySchemaVersion).toBe(0);
    expect(snapshot.guestDefaults.cpu).toBe(FACTORY_GUEST_DEFAULTS.cpu);
    expect(snapshot.dockerDefaults.serviceWarnGapPercent).toBe(
      FACTORY_DOCKER_DEFAULTS.serviceWarnGapPercent,
    );
    expect(snapshot.storageDefault).toBe(FACTORY_STORAGE_DEFAULT);
    expect(snapshot.timeThresholds.guest).toBe(5);
    expect(snapshot.timeThresholds['vmware-host']).toBe(5);
    expect(snapshot.vmwareDefaults.usage).toBe(85);
    expect(snapshot.scheduleCooldown.enabled).toBe(true);
    expect(snapshot.initialNotify).toBe('all');
    expect(snapshot.backupDefaults.ignoreVMIDs).toEqual([]);
  });

  it('normalizes alert config into the runtime snapshot', () => {
    const config = {
      identitySchemaVersion: 1,
      enabled: true,
      guestDefaults: {
        cpu: { trigger: 91, clear: 86 },
        disableConnectivity: true,
        poweredOffSeverity: 'critical',
      },
      nodeDefaults: {},
      agentDefaults: {},
      storageDefault: { trigger: 88, clear: 83 },
      overrides: {},
      dockerDefaults: {
        serviceWarnGapPercent: 40,
        serviceCriticalGapPercent: 10,
        statePoweredOffSeverity: 'critical',
      },
      backupDefaults: {
        enabled: true,
        warningDays: 30,
        criticalDays: 10,
        ignoreVMIDs: [' 101 ', '101', ''],
      },
      vmwareDefaults: {
        cpu: { trigger: 83, clear: 78 },
        usage: { trigger: 91, clear: 86 },
      },
      snapshotDefaults: {
        enabled: true,
        warningDays: 25,
        criticalDays: 5,
      },
      schedule: {
        quietHours: {
          enabled: true,
          start: '21:00',
          end: '06:00',
          days: [1, 3, 5],
        },
        cooldown: 45,
        maxAlertsHour: 7,
        initialNotify: 'apprise',
        escalation: {
          enabled: true,
          levels: [{ after: 30, notify: 'APPRISE' }],
        },
      },
    } as AlertConfig;

    const snapshot = readAlertsConfigurationSnapshot(config);

    expect(snapshot.identitySchemaVersion).toBe(1);
    expect(snapshot.guestDefaults.cpu).toBe(91);
    expect(snapshot.guestDisableConnectivity).toBe(true);
    expect(snapshot.guestPoweredOffSeverity).toBe('critical');
    expect(snapshot.dockerDefaults.serviceWarnGapPercent).toBe(40);
    expect(snapshot.dockerDefaults.serviceCriticalGapPercent).toBe(40);
    expect(snapshot.backupDefaults.warningDays).toBe(10);
    expect(snapshot.vmwareDefaults.cpu).toBe(83);
    expect(snapshot.vmwareDefaults.usage).toBe(91);
    expect(snapshot.backupDefaults.criticalDays).toBe(10);
    expect(snapshot.backupDefaults.ignoreVMIDs).toEqual(['101']);
    expect(snapshot.snapshotDefaults.warningDays).toBe(5);
    expect(snapshot.snapshotDefaults.criticalDays).toBe(5);
    expect(snapshot.scheduleQuietHours.days).toEqual({
      sunday: false,
      monday: true,
      tuesday: false,
      wednesday: true,
      thursday: false,
      friday: true,
      saturday: false,
    });
    expect(snapshot.scheduleCooldown.maxAlerts).toBe(7);
    expect(snapshot.initialNotify).toBe('apprise');
    expect(snapshot.scheduleEscalation.levels).toEqual([{ after: 30, notify: 'apprise' }]);
  });

  it('builds the canonical save payload from the runtime snapshot', () => {
    const snapshot = createDefaultAlertsConfigurationSnapshot();
    snapshot.identitySchemaVersion = 1;
    snapshot.guestDefaults.cpu = 92;
    snapshot.dockerIgnoredPrefixes = [' web ', ''];
    snapshot.guestTagWhitelist = [' prod ', ''];
    snapshot.metricTimeThresholds = {
      Guest: { CPU: 17 },
    } as Record<string, Record<string, number>>;
    snapshot.metricEvaluationWindows = {
      ALL: { CPU: 300 },
      VM: { CPU: 0 },
    } as Record<string, Record<string, number>>;
    snapshot.scheduleCooldown = {
      enabled: true,
      minutes: 47,
      maxAlerts: 99,
    };
    snapshot.scheduleGrouping = {
      enabled: true,
      window: 2,
      byNode: true,
      byGuest: false,
    };
    snapshot.initialNotify = 'email';
    snapshot.scheduleEscalation = {
      enabled: true,
      repeatCritical: true,
      repeatEvery: 15,
      levels: [
        {
          after: 30,
          notify: 'webhook',
          destinationIds: ['webhook:pager'],
        },
      ],
    };
    snapshot.backupDefaults = {
      enabled: true,
      warningDays: 10,
      criticalDays: 30,
      freshHours: 12,
      staleHours: 48,
      alertOrphaned: true,
      ignoreVMIDs: [' 101 ', ''],
    };

    const result = buildAlertsConfigurationPayload({
      snapshot,
      rawOverridesConfig: { 'guest-1': { disabled: true } },
    });

    expect(result.dockerValidationError).toBeUndefined();
    expect(result.alertConfig).toBeDefined();
    expect(result.alertConfig?.identitySchemaVersion).toBe(1);
    expect(result.alertConfig?.guestDefaults.cpu).toEqual({ trigger: 92, clear: 87 });
    expect(result.alertConfig?.vmwareDefaults?.cpu).toEqual({ trigger: 80, clear: 75 });
    expect(result.alertConfig?.vmwareDefaults?.usage).toEqual({ trigger: 85, clear: 80 });
    expect(result.alertConfig?.dockerIgnoredContainerPrefixes).toEqual(['web']);
    expect(result.alertConfig?.guestTagWhitelist).toEqual(['prod']);
    expect(result.alertConfig?.metricTimeThresholds).toEqual({ guest: { cpu: 17 } });
    expect(result.alertConfig?.metricEvaluationWindows).toEqual({
      all: { cpu: 300 },
      vm: { cpu: 0 },
    });
    expect(result.alertConfig?.schedule?.cooldown).toBe(47);
    expect(result.alertConfig?.schedule?.initialNotify).toBe('email');
    expect(result.alertConfig?.schedule?.maxAlertsHour).toBe(10);
    expect(result.alertConfig?.schedule?.grouping).toEqual({
      enabled: true,
      window: 120,
      byNode: true,
      byGuest: false,
    });
    expect(result.alertConfig?.schedule?.escalation).toEqual({
      enabled: true,
      repeatCritical: true,
      repeatEvery: 15,
      levels: [
        {
          after: 30,
          notify: 'webhook',
          destinationIds: ['webhook:pager'],
        },
      ],
    });
    expect(result.alertConfig?.backupDefaults).toMatchObject({
      warningDays: 10,
      criticalDays: 30,
      ignoreVMIDs: ['101'],
    });
    expect(result.alertConfig?.overrides).toEqual({ 'guest-1': { disabled: true } });
  });

  it('keeps security update warnings off until someone turns them on, and saves the choice', () => {
    const snapshot = createDefaultAlertsConfigurationSnapshot();
    expect(snapshot.securityUpdateAlerts).toBe(false);
    expect(readAlertsConfigurationSnapshot({} as AlertConfig).securityUpdateAlerts).toBe(false);

    snapshot.securityUpdateAlerts = true;
    const { alertConfig } = buildAlertsConfigurationPayload({
      snapshot,
      rawOverridesConfig: {},
    });
    expect(alertConfig).toMatchObject({ securityUpdateAlerts: true, packageUpdateMinimum: 0 });
    expect(readAlertsConfigurationSnapshot(alertConfig as AlertConfig).securityUpdateAlerts).toBe(
      true,
    );
  });

  it('leaves settings without a control on this page out of the save', () => {
    const { alertConfig } = buildAlertsConfigurationPayload({
      snapshot: createDefaultAlertsConfigurationSnapshot(),
      rawOverridesConfig: {},
    });
    expect(alertConfig).toBeDefined();
    for (const key of ['minimumDelta', 'suppressionWindow', 'hysteresisMargin']) {
      expect(alertConfig).not.toHaveProperty(key);
    }
  });

  it('returns the canonical docker-gap validation error before save', () => {
    const snapshot = createDefaultAlertsConfigurationSnapshot();
    snapshot.dockerDefaults.serviceWarnGapPercent = 60;
    snapshot.dockerDefaults.serviceCriticalGapPercent = 40;

    const result = buildAlertsConfigurationPayload({
      snapshot,
      rawOverridesConfig: {},
    });

    expect(result.alertConfig).toBeUndefined();
    expect(result.dockerValidationError).toBe(ALERT_DOCKER_GAP_VALIDATION_ERROR);
  });

  it('blocks saving inverted paired thresholds instead of silently normalizing them', () => {
    const cases: Array<{
      name: string;
      mutate: (snapshot: ReturnType<typeof createDefaultAlertsConfigurationSnapshot>) => void;
      expectedSubstring: string;
    }> = [
      {
        name: 'Docker container memory limits',
        mutate: (s) => {
          s.dockerDefaults.memoryWarnPct = 98;
          s.dockerDefaults.memoryCriticalPct = 95;
        },
        expectedSubstring: 'Memory Critical % (95%)',
      },
      {
        name: 'Backup fresh/stale hours',
        mutate: (s) => {
          s.backupDefaults.freshHours = 48;
          s.backupDefaults.staleHours = 24;
        },
        expectedSubstring: 'Stale Hours (24h)',
      },
      {
        name: 'Backup warning/critical days',
        mutate: (s) => {
          s.backupDefaults.warningDays = 30;
          s.backupDefaults.criticalDays = 10;
        },
        expectedSubstring: 'Critical Days (10d)',
      },
      {
        name: 'Snapshot warning/critical days',
        mutate: (s) => {
          s.snapshotDefaults.warningDays = 50;
          s.snapshotDefaults.criticalDays = 45;
        },
        expectedSubstring: 'Critical Days (45d)',
      },
      {
        name: 'Snapshot warning/critical sizes',
        mutate: (s) => {
          s.snapshotDefaults.warningSizeGiB = 40;
          s.snapshotDefaults.criticalSizeGiB = 20;
        },
        expectedSubstring: 'Critical Size (GiB) (20 GiB)',
      },
      {
        name: 'PMG queue thresholds',
        mutate: (s) => {
          s.pmgThresholds.queueTotalWarning = 1200;
          s.pmgThresholds.queueTotalCritical = 1000;
        },
        expectedSubstring: 'Queue Crit (1000)',
      },
      {
        name: 'SMART life remaining',
        mutate: (s) => {
          s.agentDefaults.smartLifeWarning = 10;
          s.agentDefaults.smartLifeCritical = 20;
        },
        expectedSubstring: 'Life remaining: warning (10%)',
      },
      {
        name: 'SMART NVMe spare',
        mutate: (s) => {
          s.agentDefaults.smartSpareWarning = 15;
          s.agentDefaults.smartSpareCritical = 25;
        },
        expectedSubstring: 'NVMe spare: warning (15%)',
      },
    ];

    for (const testCase of cases) {
      const snapshot = createDefaultAlertsConfigurationSnapshot();
      testCase.mutate(snapshot);

      const result = buildAlertsConfigurationPayload({
        snapshot,
        rawOverridesConfig: {},
      });

      expect(result.alertConfig, testCase.name).toBeUndefined();
      expect(result.thresholdValidationError, testCase.name).toContain(testCase.expectedSubstring);
    }
  });

  // The backend reads a negative default trigger as unset and restores the
  // factory threshold, so every Global Defaults Off must reach it as 0.
  it('writes an Off global default as trigger 0 in every section and reads it back Off', () => {
    const thresholdMetrics = {
      guestDefaults: ['cpu', 'memory', 'disk', 'diskRead', 'diskWrite', 'networkIn', 'networkOut'],
      nodeDefaults: ['cpu', 'memory', 'disk', 'temperature'],
      agentDefaults: ['cpu', 'memory', 'disk', 'diskTemperature'],
      pbsDefaults: ['cpu', 'memory'],
      kubernetesDefaults: [
        'cpu',
        'memory',
        'disk',
        'diskRead',
        'diskWrite',
        'networkIn',
        'networkOut',
      ],
      trueNASDefaults: [
        'cpu',
        'memory',
        'disk',
        'usage',
        'temperature',
        'diskRead',
        'diskWrite',
        'networkIn',
        'networkOut',
      ],
      trueNASDiskDefaults: ['temperature'],
      vmwareDefaults: [
        'cpu',
        'memory',
        'disk',
        'usage',
        'diskRead',
        'diskWrite',
        'networkIn',
        'networkOut',
      ],
      dockerDefaults: ['cpu', 'memory', 'disk'],
    } as const;
    const payloadSection = {
      guestDefaults: 'guestDefaults',
      nodeDefaults: 'nodeDefaults',
      agentDefaults: 'agentDefaults',
      pbsDefaults: 'pbsDefaults',
      kubernetesDefaults: 'kubernetesDefaults',
      trueNASDefaults: 'truenasDefaults',
      trueNASDiskDefaults: 'truenasDiskDefaults',
      vmwareDefaults: 'vmwareDefaults',
      dockerDefaults: 'dockerDefaults',
    } as const;

    type Section = keyof typeof thresholdMetrics;

    const snapshot = createDefaultAlertsConfigurationSnapshot();
    for (const [section, metrics] of Object.entries(thresholdMetrics)) {
      const defaults: Record<string, unknown> = snapshot[section as Section];
      for (const metric of metrics) {
        defaults[metric] = ALERT_RESOURCE_METRIC_OFF_VALUE;
      }
    }
    snapshot.storageDefault = ALERT_RESOURCE_METRIC_OFF_VALUE;

    const { alertConfig } = buildAlertsConfigurationPayload({
      snapshot,
      rawOverridesConfig: {},
    });
    expect(alertConfig).toBeTruthy();
    const payload = alertConfig as unknown as Record<string, Record<string, unknown>>;
    for (const [section, metrics] of Object.entries(thresholdMetrics)) {
      const written = payload[payloadSection[section as Section]];
      for (const metric of metrics) {
        expect(written[metric], `${section}.${metric}`).toEqual({ trigger: 0, clear: 0 });
      }
    }
    expect(alertConfig?.storageDefault).toEqual({ trigger: 0, clear: 0 });

    const reloaded = readAlertsConfigurationSnapshot(alertConfig as AlertConfig);
    for (const [section, metrics] of Object.entries(thresholdMetrics)) {
      const defaults: Record<string, unknown> = reloaded[section as Section];
      for (const metric of metrics) {
        expect(defaults[metric], `${section}.${metric}`).toBe(0);
      }
    }
    expect(reloaded.storageDefault).toBe(0);
  });

  // The backend reads a critical age of 0 as Off. The editor's Off toggle
  // stages -1, which used to be raised to the warning age, so backups and
  // snapshots went critical at the warning age instead of never.
  it('saves an Off backup or snapshot critical age as 0 and reads it back Off', () => {
    const snapshot = createDefaultAlertsConfigurationSnapshot();
    snapshot.backupDefaults = {
      ...snapshot.backupDefaults,
      warningDays: 7,
      criticalDays: ALERT_RESOURCE_METRIC_OFF_VALUE,
    };
    snapshot.snapshotDefaults = {
      ...snapshot.snapshotDefaults,
      warningDays: 30,
      criticalDays: ALERT_RESOURCE_METRIC_OFF_VALUE,
    };

    const { alertConfig } = buildAlertsConfigurationPayload({
      snapshot,
      rawOverridesConfig: {},
    });

    expect(alertConfig?.backupDefaults?.warningDays).toBe(7);
    expect(alertConfig?.backupDefaults?.criticalDays).toBe(0);
    expect(alertConfig?.snapshotDefaults?.warningDays).toBe(30);
    expect(alertConfig?.snapshotDefaults?.criticalDays).toBe(0);

    const reloaded = readAlertsConfigurationSnapshot(alertConfig as AlertConfig);
    expect(reloaded.backupDefaults.criticalDays).toBe(0);
    expect(reloaded.snapshotDefaults.criticalDays).toBe(0);
  });

  it('syncs Snapshot Critical Size Off to Warning Size when Warning Size > 0 while allowing both Off', () => {
    const withWarn = createDefaultAlertsConfigurationSnapshot();
    withWarn.snapshotDefaults = {
      ...withWarn.snapshotDefaults,
      warningSizeGiB: 10,
      criticalSizeGiB: 0,
    };
    const withWarnResult = buildAlertsConfigurationPayload({
      snapshot: withWarn,
      rawOverridesConfig: {},
    });
    expect(withWarnResult.alertConfig?.snapshotDefaults?.warningSizeGiB).toBe(10);
    expect(withWarnResult.alertConfig?.snapshotDefaults?.criticalSizeGiB).toBe(10);

    const bothOff = createDefaultAlertsConfigurationSnapshot();
    bothOff.snapshotDefaults = {
      ...bothOff.snapshotDefaults,
      warningSizeGiB: 0,
      criticalSizeGiB: 0,
    };
    const bothOffResult = buildAlertsConfigurationPayload({
      snapshot: bothOff,
      rawOverridesConfig: {},
    });
    expect(bothOffResult.alertConfig?.snapshotDefaults?.warningSizeGiB).toBe(0);
    expect(bothOffResult.alertConfig?.snapshotDefaults?.criticalSizeGiB).toBe(0);
  });

  it('returns the exact Thresholds deep-link location for each invalid threshold pair', () => {
    const pmgInvalid = createDefaultAlertsConfigurationSnapshot();
    pmgInvalid.pmgThresholds = {
      ...pmgInvalid.pmgThresholds,
      queueTotalWarning: 1500,
      queueTotalCritical: 1000,
    };
    const pmgResult = buildAlertsConfigurationPayload({
      snapshot: pmgInvalid,
      rawOverridesConfig: {},
    });
    expect(pmgResult.alertConfig).toBeUndefined();
    expect(pmgResult.thresholdValidationIssue).toEqual({
      message: expect.stringContaining('Queue Crit (1000)'),
      locationLabel: 'Thresholds → Proxmox (Mail Gateways)',
      path: '/alerts/thresholds/proxmox#pmg',
    });

    const dockerInvalid = createDefaultAlertsConfigurationSnapshot();
    dockerInvalid.dockerDefaults = {
      ...dockerInvalid.dockerDefaults,
      memoryWarnPct: 95,
      memoryCriticalPct: 80,
    };
    const dockerResult = buildAlertsConfigurationPayload({
      snapshot: dockerInvalid,
      rawOverridesConfig: {},
    });
    expect(dockerResult.alertConfig).toBeUndefined();
    expect(dockerResult.thresholdValidationIssue).toEqual({
      message: expect.stringContaining('Memory Critical % (80%)'),
      locationLabel: 'Thresholds → Docker (Containers)',
      path: '/alerts/thresholds/docker#dockerContainers',
    });
  });

  it('blocks saving enabled quiet hours with missing times or zero selected days', () => {
    const missingStart = createDefaultAlertsConfigurationSnapshot();
    missingStart.scheduleQuietHours = {
      ...missingStart.scheduleQuietHours,
      enabled: true,
      start: '',
      end: '07:00',
    };
    const missingStartResult = buildAlertsConfigurationPayload({
      snapshot: missingStart,
      rawOverridesConfig: {},
    });
    expect(missingStartResult.alertConfig).toBeUndefined();
    expect(missingStartResult.quietHoursValidationError).toBe(
      'Start and end times are required for quiet hours.',
    );

    const noDays = createDefaultAlertsConfigurationSnapshot();
    noDays.scheduleQuietHours = {
      ...noDays.scheduleQuietHours,
      enabled: true,
      start: '22:00',
      end: '07:00',
      days: {
        monday: false,
        tuesday: false,
        wednesday: false,
        thursday: false,
        friday: false,
        saturday: false,
        sunday: false,
      },
    };
    const noDaysResult = buildAlertsConfigurationPayload({
      snapshot: noDays,
      rawOverridesConfig: {},
    });
    expect(noDaysResult.alertConfig).toBeUndefined();
    expect(noDaysResult.quietHoursValidationError).toBe(
      'Select at least one quiet day, or disable quiet hours.',
    );
  });

  it('rejects a per-guest backup freshness override whose Fresh Hours exceeds Stale Hours', () => {
    const snapshot = createDefaultAlertsConfigurationSnapshot();
    const result = buildAlertsConfigurationPayload({
      snapshot,
      rawOverridesConfig: {
        'guest:pve1:105': {
          backup: {
            enabled: true,
            warningDays: 0,
            criticalDays: 0,
            freshHours: 192,
            staleHours: 120,
          },
        },
      },
    });
    expect(result.alertConfig).toBeUndefined();
    expect(result.thresholdValidationError).toContain('Stale Hours (120h)');
    expect(result.thresholdValidationIssue).toMatchObject({
      locationLabel: 'Thresholds → Proxmox (Recovery)',
      path: '/alerts/thresholds/proxmox#backups',
    });
  });
});
