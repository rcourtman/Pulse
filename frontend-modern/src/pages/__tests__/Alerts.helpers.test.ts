import { describe, expect, it } from 'vitest';

import {
  ALERT_TAB_SEGMENTS,
  filterIncidentEvents,
  pathForTab,
  summarizeIncidentEvents,
  tabFromPath,
  clampCooldownMinutes,
  fallbackCooldownMinutes,
} from '@/features/alerts/types';
import {
  clampMaxAlertsPerHour,
  createDefaultCooldown,
  createDefaultEscalation,
  createDefaultGrouping,
  createDefaultQuietHours,
  fallbackMaxAlertsPerHour,
  extractTriggerValues,
  getAlertResourceDisplayLabel,
  getTriggerValue,
  normalizeEmailConfigFromAPI,
  normalizeMetricDelayMap,
  unifiedTypeToAlertDisplayType,
} from '@/features/alerts/helpers';
import {
  buildProjectedOverrides,
  normalizeRawOverridesConfig,
} from '@/features/alerts/alertOverridesModel';
import { buildAlertHistoryItems } from '@/features/alerts/alertHistoryModel';
import {
  getAlertIncidentAcknowledgedBadgeClass,
  getAlertIncidentEventFilterActionButtonClass,
  getAlertIncidentEventFilterChipClass,
  getAlertIncidentEventFilterContainerClass,
  getAlertIncidentNoteSaveButtonClass,
  getAlertIncidentNoteTextareaClass,
  getAlertIncidentTimelineCommandClass,
  getAlertIncidentTimelineDetailClass,
  getAlertIncidentTimelineEventCardClass,
  getAlertIncidentTimelineHeadingClass,
  getAlertIncidentTimelineMetaRowClass,
  getAlertIncidentTimelineOutputClass,
  getAlertResourceIncidentActivityChipClass,
  getAlertResourceIncidentActivitySummaryClass,
  getAlertResourceIncidentCardClass,
  getAlertResourceIncidentSummaryRowClass,
  getAlertResourceIncidentToggleButtonClass,
  getAlertResourceIncidentTruncatedEventsLabel,
} from '@/utils/alertIncidentPresentation';
import {
  getAlertQuietSuppressCardClass,
  getAlertQuietSuppressCheckboxClass,
} from '@/utils/alertSchedulePresentation';
import type { RawOverrideConfig } from '@/types/alerts';
import type { Resource, ResourceType } from '@/types/resource';

describe('normalizeMetricDelayMap', () => {
  it('returns empty object when input is nullish', () => {
    expect(normalizeMetricDelayMap(undefined)).toEqual({});
    expect(normalizeMetricDelayMap(null)).toEqual({});
  });

  it('normalizes resource and metric keys while discarding invalid values', () => {
    const input = {
      Guest: {
        CPU: 10,
        ' ': 5,
        memory: -1,
        disk: Number.NaN,
      },
      node: {
        Temperature: 30,
        disk: 15.6,
      },
      ' ': {
        metric: 5,
      },
    };

    const result = normalizeMetricDelayMap(input);

    expect(result).toEqual({
      guest: {
        cpu: 10,
      },
      node: {
        temperature: 30,
        disk: 16,
      },
    });
  });

  it('drops metric groups that normalize to empty', () => {
    const result = normalizeMetricDelayMap({
      guest: {
        cpu: -1,
        mem: Number.NaN,
      },
    });

    expect(result).toEqual({});
  });
});

describe('alert resource display labels', () => {
  it('returns the raw display name in operator-facing alert UI even when policy requires redaction', () => {
    // Alert threshold tables, override pickers, and incident panels are local UI for
    // the operator. Resource-policy redaction is a transmission-boundary policy
    // (docs/PRIVACY.md): it gates non-local model requests, not the operator's own
    // browser. The same row that reads "Secret Host" on /infrastructure must read
    // "Secret Host" here, not "redacted by policy".
    const resource = {
      id: 'resource-1',
      name: 'secret-host',
      displayName: 'Secret Host',
      type: 'agent',
      policy: {
        sensitivity: 'restricted',
        routing: {
          scope: 'local-only',
          redact: ['hostname'],
        },
      },
      aiSafeSummary: 'redacted by policy',
    } as unknown as Resource;

    expect(getAlertResourceDisplayLabel(resource)).toBe('Secret Host');
  });

  it('falls back to the provided alert-specific fallback when needed', () => {
    const resource = {
      id: 'docker:agent-1/container-abc123',
      name: '',
      type: 'app-container',
    } as unknown as Resource;

    expect(getAlertResourceDisplayLabel(resource, 'abc123')).toBe('abc123');
  });
});

describe('shared storage override migration', () => {
  it('keeps legacy Ceph override ids visible on the v6 thresholds surface', () => {
    const storage = {
      id: 'storage-4a40f1c6',
      name: 'ceph-pool',
      displayName: 'ceph-pool',
      type: 'storage',
      platformId: 'Main',
      platformType: 'proxmox-pve',
      sourceType: 'api',
      status: 'online',
      lastSeen: Date.now(),
      metricsTarget: {
        resourceType: 'storage',
        resourceId: 'Main-cluster-ceph-pool',
      },
      proxmox: {
        instance: 'Main',
        node: 'cluster',
      },
      storage: {
        shared: true,
        isCeph: true,
        nodes: ['pve1', 'pve2'],
        type: 'rbd',
      },
      platformData: {
        instance: 'Main',
        node: 'cluster',
      },
    } as Resource;

    const rawConfig = normalizeRawOverridesConfig(
      {
        'Main-pve1-ceph-pool': {
          usage: { trigger: 92, clear: 82 },
        } as RawOverrideConfig,
      },
      [storage],
    );

    expect(rawConfig).toEqual({
      'Main-cluster-ceph-pool': {
        usage: { trigger: 92, clear: 82 },
      },
    });

    expect(
      buildProjectedOverrides({
        rawConfig,
        nodeResources: [],
        vmResources: [],
        containerResources: [],
        storageResources: [storage],
        agentResourceList: [],
        containerRuntimeResources: [],
        getChildren: () => [],
        pbsInstanceById: new Map(),
      }),
    ).toEqual([
      expect.objectContaining({
        id: 'Main-cluster-ceph-pool',
        type: 'storage',
        thresholds: {
          usage: 92,
        },
      }),
    ]);
  });
});

describe('tab path helpers', () => {
  it('maps tab to path', () => {
    expect(pathForTab('overview')).toBe('/alerts/overview');
    expect(pathForTab('destinations')).toBe('/alerts/notifications');
    expect(pathForTab('schedule')).toBe('/alerts/schedule');
    expect(pathForTab('actions')).toBe('/actions');
  });

  it('resolves tab from path', () => {
    expect(tabFromPath('/alerts')).toBe('overview');
    expect(tabFromPath('/alerts/thresholds')).toBe('thresholds');
    expect(tabFromPath('/alerts/thresholds/infrastructure')).toBe('thresholds');
    expect(tabFromPath('/alerts/thresholds/systems')).toBe('thresholds');
    expect(tabFromPath('/alerts/thresholds/proxmox')).toBe('thresholds');
    expect(tabFromPath('/alerts/notifications')).toBe('destinations');
    expect(tabFromPath('/alerts/destinations')).toBe('destinations');
    expect(tabFromPath('/alerts/custom-rules')).toBe('thresholds');
    expect(tabFromPath('/actions')).toBe('actions');
    expect(tabFromPath('/actions/history')).toBe('actions');
    expect(tabFromPath('/foo/bar')).toBe('overview');
  });

  it('allows custom segments map', () => {
    const custom = { ...ALERT_TAB_SEGMENTS, overview: 'summary' as const };
    expect(pathForTab('overview', custom)).toBe('/alerts/summary');
    expect(tabFromPath('/alerts/summary', custom)).toBe('overview');
  });
});

describe('default schedule helpers', () => {
  it('creates quiet hours defaults', () => {
    const quiet = createDefaultQuietHours();
    const expectedTz = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';

    expect(quiet).toMatchObject({
      enabled: false,
      start: '22:00',
      end: '08:00',
      suppress: {
        performance: false,
        storage: false,
        offline: false,
      },
    });
    expect(quiet.timezone).toBe(expectedTz);
    expect(quiet.days).toEqual({
      monday: true,
      tuesday: true,
      wednesday: true,
      thursday: true,
      friday: true,
      saturday: false,
      sunday: false,
    });
  });

  it('creates cooldown defaults', () => {
    expect(createDefaultCooldown()).toEqual({
      enabled: true,
      minutes: 60,
      maxAlerts: 10,
    });
  });

  it('creates grouping defaults', () => {
    expect(createDefaultGrouping()).toEqual({
      enabled: true,
      window: 0.5,
      byNode: true,
      byGuest: false,
    });
  });

  it('creates escalation defaults', () => {
    expect(createDefaultEscalation()).toEqual({
      enabled: false,
      levels: [],
      repeatCritical: false,
      repeatEvery: 30,
    });
  });
});

describe('quiet suppress presentation helpers', () => {
  it('returns the selected quiet suppress card presentation', () => {
    expect(getAlertQuietSuppressCardClass(true)).toBe(
      'flex cursor-pointer items-start gap-3 rounded-md border px-3 py-2 transition-colors focus-within:ring-2 focus-within:ring-blue-500 focus-within:ring-offset-1 dark:focus-within:ring-offset-surface border-blue-500 bg-blue-50 dark:border-blue-400 dark:bg-blue-900/25',
    );
  });

  it('returns the selected quiet suppress checkbox presentation', () => {
    expect(getAlertQuietSuppressCheckboxClass(true)).toBe(
      'mt-1 flex h-4 w-4 shrink-0 items-center justify-center rounded-sm border-2 border-blue-600 bg-blue-600',
    );
  });
});

describe('incident event filter presentation helpers', () => {
  it('returns the compact filter container presentation', () => {
    expect(getAlertIncidentEventFilterContainerClass('compact')).toBe(
      'flex flex-wrap items-center gap-2 text-[10px] text-muted',
    );
  });

  it('returns the shared action button presentation', () => {
    expect(getAlertIncidentEventFilterActionButtonClass()).toBe(
      'px-2 py-0.5 rounded-sm border border-border text-muted hover:bg-surface-hover',
    );
  });

  it('returns the selected compact chip presentation', () => {
    expect(getAlertIncidentEventFilterChipClass(true, 'compact')).toBe(
      'px-2 py-0.5 rounded-sm border text-[10px] transition-colors border-blue-300 bg-blue-100 text-blue-700 dark:border-blue-800 dark:bg-blue-900/25 dark:text-blue-300',
    );
  });
});

describe('incident timeline presentation helpers', () => {
  it('returns the acknowledged badge presentation', () => {
    expect(getAlertIncidentAcknowledgedBadgeClass()).toBe(
      'px-2 py-0.5 rounded-sm bg-emerald-100 text-emerald-700 dark:bg-emerald-900/25 dark:text-emerald-300',
    );
  });

  it('returns the surface event-card presentation', () => {
    expect(getAlertIncidentTimelineEventCardClass('surface')).toBe(
      'rounded-sm border border-border bg-surface p-2 whitespace-normal wrap-break-word',
    );
  });

  it('returns the note editor presentation', () => {
    expect(getAlertIncidentNoteTextareaClass()).toBe(
      'w-full rounded-sm border border-border bg-surface p-2 text-xs text-base-content',
    );
    expect(getAlertIncidentNoteSaveButtonClass()).toBe(
      'px-3 py-1.5 text-xs font-medium border rounded-md transition-all bg-surface text-base-content border-border hover:bg-surface-hover disabled:opacity-50 disabled:cursor-not-allowed',
    );
  });

  it('returns the shared event detail presentation', () => {
    expect(getAlertIncidentTimelineMetaRowClass()).toBe(
      'flex flex-wrap items-center gap-2 text-xs text-muted',
    );
    expect(getAlertIncidentTimelineHeadingClass()).toBe('font-medium text-base-content');
    expect(getAlertIncidentTimelineDetailClass()).toBe(
      'mt-1 text-xs text-base-content whitespace-pre-wrap',
    );
    expect(getAlertIncidentTimelineCommandClass()).toBe('mt-1 font-mono text-xs text-base-content');
    expect(getAlertIncidentTimelineOutputClass()).toBe('mt-1 text-xs text-muted');
  });

  it('returns the resource incident panel presentation', () => {
    expect(getAlertResourceIncidentCardClass()).toBe(
      'rounded-sm border border-border bg-surface p-3',
    );
    expect(getAlertResourceIncidentSummaryRowClass()).toBe(
      'mt-2 flex flex-wrap items-center justify-between gap-2 text-xs text-muted',
    );
    expect(getAlertResourceIncidentActivitySummaryClass()).toBe(
      'flex flex-wrap items-center gap-1.5',
    );
    expect(getAlertResourceIncidentActivityChipClass()).toBe(
      'rounded-sm bg-surface-alt px-2 py-0.5 text-[10px] font-medium text-base-content',
    );
    expect(getAlertResourceIncidentToggleButtonClass()).toBe(
      'px-2 py-1 text-[10px] border rounded-md border-border text-muted hover:bg-surface-hover',
    );
    expect(getAlertResourceIncidentTruncatedEventsLabel(6)).toBe('Showing last 6 events');
    expect(getAlertResourceIncidentTruncatedEventsLabel(6, 6)).toBe('Showing 6 events');
    expect(getAlertResourceIncidentTruncatedEventsLabel(6, 9)).toBe('Showing last 6 of 9 events');
  });
});

describe('incident event summaries', () => {
  it('treats a fully selected filter set as all events and an empty set as no events', () => {
    const events = [
      { id: '1', type: 'alert_fired', timestamp: '2026-03-20T10:00:00Z', summary: 'Fired' },
      { id: '2', type: 'note', timestamp: '2026-03-20T10:01:00Z', summary: 'Noted' },
    ];

    expect(
      filterIncidentEvents(
        events,
        new Set([
          'alert_fired',
          'alert_acknowledged',
          'alert_unacknowledged',
          'alert_resolved',
          'ai_analysis',
          'command',
          'runbook',
          'note',
        ]),
      ),
    ).toEqual(events);
    expect(filterIncidentEvents(events, new Set())).toEqual([]);
  });

  it('summarizes incident events in canonical order and retains unknown event types', () => {
    expect(
      summarizeIncidentEvents([
        { id: '1', type: 'note', timestamp: '2026-03-20T10:00:00Z', summary: 'Added note' },
        {
          id: '2',
          type: 'alert_fired',
          timestamp: '2026-03-20T10:01:00Z',
          summary: 'Alert fired',
        },
        { id: '3', type: 'note', timestamp: '2026-03-20T10:02:00Z', summary: 'Added note' },
        {
          id: '4',
          type: 'command',
          timestamp: '2026-03-20T10:03:00Z',
          summary: 'Command executed',
        },
        {
          id: '5',
          type: 'operator_followup',
          timestamp: '2026-03-20T10:04:00Z',
          summary: 'Operator follow-up',
        },
      ]),
    ).toEqual([
      { type: 'alert_fired', label: 'Fired', count: 1 },
      { type: 'command', label: 'Cmd', count: 1 },
      { type: 'note', label: 'Note', count: 2 },
      { type: 'operator_followup', label: 'operator_followup', count: 1 },
    ]);
  });
});

describe('cooldown sanitizers', () => {
  it('clamps cooldown minutes into valid range', () => {
    expect(clampCooldownMinutes(2)).toBe(5);
    expect(clampCooldownMinutes(60)).toBe(60);
    expect(clampCooldownMinutes(999)).toBe(120);
    expect(clampCooldownMinutes(undefined)).toBe(5);
  });

  it('provides sensible fallback when enabling cooldown', () => {
    expect(fallbackCooldownMinutes(0)).toBe(60);
    expect(fallbackCooldownMinutes(undefined)).toBe(60);
    expect(fallbackCooldownMinutes(2)).toBe(5);
  });

  it('clamps max alerts per hour', () => {
    expect(clampMaxAlertsPerHour(0)).toBe(1);
    expect(clampMaxAlertsPerHour(7)).toBe(7);
    expect(clampMaxAlertsPerHour(40)).toBe(10);
    expect(clampMaxAlertsPerHour(undefined)).toBe(1);
  });

  it('falls back to defaults for invalid max alerts values', () => {
    expect(fallbackMaxAlertsPerHour(undefined)).toBe(10);
    expect(fallbackMaxAlertsPerHour(0)).toBe(10);
    expect(fallbackMaxAlertsPerHour(50)).toBe(10);
  });
});

describe('threshold helper utilities', () => {
  it('extracts trigger values and ignores non-threshold keys', () => {
    const result = extractTriggerValues({
      cpu: { trigger: 80, clear: 70 },
      memory: { trigger: 85, clear: 75 },
      disabled: true,
      poweredOffSeverity: 'warning',
      customFlag: true,
      customLegacy: 42,
      label: 'ignored',
    } as RawOverrideConfig);

    expect(result).toEqual({
      cpu: 80,
      memory: 85,
      customFlag: 0,
      customLegacy: 42,
    });
  });

  it('getTriggerValue handles multiple input shapes', () => {
    expect(getTriggerValue(75)).toBe(75);
    expect(getTriggerValue({ trigger: 90, clear: 80 })).toBe(90);
    expect(getTriggerValue(true)).toBe(0);
    expect(getTriggerValue(undefined)).toBe(0);
  });
});

describe('normalizeEmailConfigFromAPI', () => {
  it('preserves explicit zero values and false booleans', () => {
    const result = normalizeEmailConfigFromAPI({
      enabled: true,
      provider: 'custom',
      server: 'smtp.example.com',
      port: 0,
      username: 'user',
      password: 'pass',
      from: 'alerts@example.com',
      to: ['ops@example.com'],
      tls: false,
      startTLS: false,
      rateLimit: 0,
    });

    expect(result).toEqual({
      enabled: true,
      provider: 'custom',
      server: 'smtp.example.com',
      port: 0,
      username: 'user',
      password: 'pass',
      hasPassword: true,
      savedServer: 'smtp.example.com',
      savedPort: 0,
      savedTls: false,
      savedStartTLS: false,
      from: 'alerts@example.com',
      to: ['ops@example.com'],
      tls: false,
      startTLS: false,
      rateLimit: 0,
      tagFilter: [],
      tagFilterMode: 'all',
      minimumSeverity: 'all',
      subjectPrefix: '',
      brandName: '',
      footerNote: '',
    });
  });

  it('preserves explicit hasPassword when the API omits plaintext password', () => {
    const result = normalizeEmailConfigFromAPI({
      enabled: true,
      server: 'smtp.example.com',
      port: 587,
      password: '',
      hasPassword: true,
      tls: false,
      startTLS: true,
    });

    expect(result.password).toBe('');
    expect(result.hasPassword).toBe(true);
    expect(result.savedServer).toBe('smtp.example.com');
    expect(result.savedPort).toBe(587);
    expect(result.savedTls).toBe(false);
    expect(result.savedStartTLS).toBe(true);
  });

  it('falls back to defaults for malformed payload types', () => {
    const malformed = {
      enabled: 'yes',
      provider: 123,
      server: ['smtp'],
      port: '587',
      username: null,
      password: {},
      hasPassword: 'yes',
      from: true,
      to: ['ops@example.com', 42, null],
      tls: 'true',
      startTLS: {},
      rateLimit: '60',
    } as unknown as Partial<import('@/api/notifications').EmailConfig>;

    const result = normalizeEmailConfigFromAPI(malformed);

    expect(result).toEqual({
      enabled: false,
      provider: '',
      server: '',
      port: 587,
      username: '',
      password: '',
      hasPassword: false,
      savedServer: '',
      savedPort: 587,
      savedTls: false,
      savedStartTLS: true,
      from: '',
      to: ['ops@example.com'],
      tls: false,
      startTLS: true,
      rateLimit: 60,
      tagFilter: [],
      tagFilterMode: 'all',
      minimumSeverity: 'all',
      subjectPrefix: '',
      brandName: '',
      footerNote: '',
    });
  });
});

describe('unifiedTypeToAlertDisplayType', () => {
  it('maps vm to VM', () => {
    expect(unifiedTypeToAlertDisplayType('vm')).toBe('VM');
  });

  it('maps system-container and oci-container to LXC', () => {
    expect(unifiedTypeToAlertDisplayType('system-container')).toBe('LXC');
    expect(unifiedTypeToAlertDisplayType('oci-container')).toBe('LXC');
  });

  it('maps app-container to Container', () => {
    expect(unifiedTypeToAlertDisplayType('app-container')).toBe('Container');
  });

  it('maps agent to Agent', () => {
    expect(unifiedTypeToAlertDisplayType('agent')).toBe('Agent');
  });

  it('maps docker-host to Container Runtime', () => {
    expect(unifiedTypeToAlertDisplayType('docker-host')).toBe('Container Runtime');
  });

  it('maps storage and datastore to canonical labels', () => {
    expect(unifiedTypeToAlertDisplayType('storage')).toBe('Storage');
    expect(unifiedTypeToAlertDisplayType('datastore')).toBe('Datastore');
  });

  it('maps pbs to PBS', () => {
    expect(unifiedTypeToAlertDisplayType('pbs')).toBe('PBS');
  });

  it('maps pmg to PMG', () => {
    expect(unifiedTypeToAlertDisplayType('pmg')).toBe('PMG');
  });

  it('maps k8s-cluster to K8s Cluster', () => {
    expect(unifiedTypeToAlertDisplayType('k8s-cluster')).toBe('K8s Cluster');
  });

  it('passes through unknown types', () => {
    expect(unifiedTypeToAlertDisplayType('other-type' as any)).toBe('other-type');
  });
});

describe('Unified selector parity', () => {
  it('maps all unified resource types to display types', () => {
    const cases: Array<[ResourceType, string]> = [
      ['agent', 'Agent'],
      ['docker-host', 'Container Runtime'],
      ['k8s-cluster', 'K8s Cluster'],
      ['k8s-node', 'K8s Node'],
      ['vm', 'VM'],
      ['system-container', 'LXC'],
      ['oci-container', 'LXC'],
      ['app-container', 'Container'],
      ['pod', 'Pod'],
      ['jail', 'Jail'],
      ['docker-service', 'Docker Service'],
      ['k8s-deployment', 'K8s Deployment'],
      ['k8s-service', 'K8s Service'],
      ['storage', 'Storage'],
      ['datastore', 'Datastore'],
      ['pool', 'Pool'],
      ['dataset', 'Dataset'],
      ['pbs', 'PBS'],
      ['pmg', 'PMG'],
    ];

    for (const [input, expected] of cases) {
      expect(unifiedTypeToAlertDisplayType(input)).toBe(expected);
    }
  });

  it('maps the legacy truenas alias to Agent', () => {
    expect(unifiedTypeToAlertDisplayType('truenas' as any)).toBe('Agent');
  });

  it('keeps guest override extraction shape aligned with current display mapping', () => {
    const thresholds: RawOverrideConfig = {
      cpu: { trigger: 88, clear: 78 },
      memory: { trigger: 82, clear: 72 },
      disabled: true,
      disableConnectivity: true,
      poweredOffSeverity: 'critical',
    };

    const buildExpectedGuestOverride = (
      guestType: 'qemu' | 'lxc',
      id: string,
      name: string,
      vmid: number,
      node: string,
      instance: string,
    ) => ({
      id,
      name,
      type: 'guest' as const,
      resourceType: guestType === 'qemu' ? 'VM' : 'LXC',
      vmid,
      node,
      instance,
      disabled: thresholds.disabled || false,
      disableConnectivity: thresholds.disableConnectivity || false,
      poweredOffSeverity:
        thresholds.poweredOffSeverity === 'critical'
          ? 'critical'
          : thresholds.poweredOffSeverity === 'warning'
            ? 'warning'
            : undefined,
      thresholds: extractTriggerValues(thresholds),
      backup: thresholds.backup,
      snapshot: thresholds.snapshot,
    });

    const buildUnifiedGuestOverride = (
      resourceType: 'vm' | 'system-container' | 'oci-container',
      id: string,
      name: string,
      vmid: number,
      node: string,
      instance: string,
    ) => ({
      id,
      name,
      type: 'guest' as const,
      resourceType: unifiedTypeToAlertDisplayType(resourceType),
      vmid,
      node,
      instance,
      disabled: thresholds.disabled || false,
      disableConnectivity: thresholds.disableConnectivity || false,
      poweredOffSeverity:
        thresholds.poweredOffSeverity === 'critical'
          ? 'critical'
          : thresholds.poweredOffSeverity === 'warning'
            ? 'warning'
            : undefined,
      thresholds: extractTriggerValues(thresholds),
      backup: thresholds.backup,
      snapshot: thresholds.snapshot,
    });

    expect(
      buildUnifiedGuestOverride('vm', 'vm-pve1-100', 'app-100', 100, 'pve1', 'pve1/qemu/100'),
    ).toEqual(
      buildExpectedGuestOverride('qemu', 'vm-pve1-100', 'app-100', 100, 'pve1', 'pve1/qemu/100'),
    );

    expect(
      buildUnifiedGuestOverride(
        'system-container',
        'ct-pve1-200',
        'ct-200',
        200,
        'pve1',
        'pve1/lxc/200',
      ),
    ).toEqual(
      buildExpectedGuestOverride('lxc', 'ct-pve1-200', 'ct-200', 200, 'pve1', 'pve1/lxc/200'),
    );
  });
});

describe('alert history close outcome', () => {
  it('lists a node alert handed to its Pulse agent as moved, not resolved', () => {
    const base = {
      type: 'memory',
      level: 'warning' as const,
      resourceName: 'pve1',
      node: 'pve1',
      instance: 'pve1',
      value: 95,
      threshold: 85,
      startTime: '2026-10-06T09:00:00Z',
      lastSeen: '2026-10-06T11:00:00Z',
      acknowledged: true,
    };
    const items = buildAlertHistoryItems({
      activeAlerts: {},
      alertHistory: [
        {
          ...base,
          id: 'pve1-memory',
          resourceId: 'pve1',
          message: 'Memory usage at 95%',
          resolution: {
            reason: 'moved_to_agent',
            successorResourceId: 'agent-pve1',
            successorName: 'pve1 (Host Agent)',
          },
        },
        {
          ...base,
          id: 'pve1-cpu',
          resourceId: 'pve1',
          message: 'CPU usage at 90%',
          acknowledged: false,
        },
      ],
      getResource: () => undefined,
      allResources: [],
      now: Date.parse('2026-10-06T12:00:00Z'),
    });

    const moved = items.find((item) => item.id === 'pve1-memory');
    // Acknowledgement does not hide the outcome: the condition went to the agent.
    expect(moved?.status).toBe('moved');
    expect(moved?.description).toBe('Memory usage at 95%');
    expect(moved?.closeDetail).toBe(
      'Moved to pve1 (Host Agent). This is not a recovery: check the agent for the current reading.',
    );
    const recovered = items.find((item) => item.id === 'pve1-cpu');
    expect(recovered?.status).toBe('resolved');
    expect(recovered).not.toHaveProperty('closeDetail');
  });
});
