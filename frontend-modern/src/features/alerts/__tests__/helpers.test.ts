import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Alert, MetricAlertStatus } from '@/types/api';
import {
  clampMaxAlertsPerHour,
  fallbackMaxAlertsPerHour,
  getLocalTimezone,
  createDefaultQuietHours,
  createDefaultCooldown,
  createDefaultGrouping,
  createDefaultResolveNotifications,
  createDefaultAppriseConfig,
  createDefaultEmailConfig,
  alertTypeDisplayLabel,
  clampEscalationDelayMinutes,
} from '@/features/alerts/helpers';
import {
  METRIC_ALERT_STATUS_STALE_MS,
  getAlertAttentionCopy,
  getMetricAlertPresentation,
} from '@/features/alerts/metricAlertPresentation';

describe('alerts helpers', () => {
  describe('clampEscalationDelayMinutes', () => {
    it('keeps escalation schedules inside the supported interval', () => {
      expect(clampEscalationDelayMinutes(-1, 30)).toBe(5);
      expect(clampEscalationDelayMinutes(15, 30)).toBe(15);
      expect(clampEscalationDelayMinutes(181, 30)).toBe(180);
      expect(clampEscalationDelayMinutes(Number.NaN, 30)).toBe(30);
      expect(clampEscalationDelayMinutes(Number.NaN, Number.NaN)).toBe(5);
    });
  });

  describe('clampMaxAlertsPerHour', () => {
    it('returns default min for NaN', () => {
      expect(clampMaxAlertsPerHour(NaN)).toBe(1);
    });

    it('returns default min for undefined', () => {
      expect(clampMaxAlertsPerHour(undefined)).toBe(1);
    });

    it('returns default min for non-numeric', () => {
      expect(clampMaxAlertsPerHour('abc' as unknown as number)).toBe(1);
    });

    it('returns min for value below min', () => {
      expect(clampMaxAlertsPerHour(0)).toBe(1);
    });

    it('returns max for value above max', () => {
      expect(clampMaxAlertsPerHour(100)).toBe(10);
    });

    it('returns value when within range', () => {
      expect(clampMaxAlertsPerHour(5)).toBe(5);
    });

    it('handles negative values', () => {
      expect(clampMaxAlertsPerHour(-5)).toBe(1);
    });
  });

  describe('fallbackMaxAlertsPerHour', () => {
    it('returns default for NaN', () => {
      expect(fallbackMaxAlertsPerHour(NaN)).toBe(10);
    });

    it('returns default for undefined', () => {
      expect(fallbackMaxAlertsPerHour(undefined)).toBe(10);
    });

    it('returns default for 0', () => {
      expect(fallbackMaxAlertsPerHour(0)).toBe(10);
    });

    it('returns default for negative', () => {
      expect(fallbackMaxAlertsPerHour(-5)).toBe(10);
    });

    it('returns clamped value for positive', () => {
      expect(fallbackMaxAlertsPerHour(5)).toBe(5);
    });
  });

  describe('getLocalTimezone', () => {
    it('returns a timezone string', () => {
      const tz = getLocalTimezone();
      expect(typeof tz).toBe('string');
      expect(tz.length).toBeGreaterThan(0);
    });

    it('returns UTC as fallback', () => {
      const tz = getLocalTimezone();
      expect(tz).toMatch(/^[A-Za-z]+\/[A-Za-z_]+|UTC$/);
    });
  });

  describe('createDefaultQuietHours', () => {
    it('creates default quiet hours config', () => {
      const result = createDefaultQuietHours();

      expect(result.enabled).toBe(false);
      expect(result.start).toBe('22:00');
      expect(result.end).toBe('08:00');
      expect(result.timezone).toBe(getLocalTimezone());
    });

    it('has correct weekday defaults', () => {
      const result = createDefaultQuietHours();

      expect(result.days.monday).toBe(true);
      expect(result.days.tuesday).toBe(true);
      expect(result.days.wednesday).toBe(true);
      expect(result.days.thursday).toBe(true);
      expect(result.days.friday).toBe(true);
    });

    it('has correct weekend defaults', () => {
      const result = createDefaultQuietHours();

      expect(result.days.saturday).toBe(false);
      expect(result.days.sunday).toBe(false);
    });

    it('has correct suppress defaults', () => {
      const result = createDefaultQuietHours();

      expect(result.suppress.performance).toBe(false);
      expect(result.suppress.storage).toBe(false);
      expect(result.suppress.offline).toBe(false);
    });
  });

  describe('createDefaultCooldown', () => {
    it('creates default cooldown config', () => {
      const result = createDefaultCooldown();

      expect(result.enabled).toBe(true);
      expect(result.minutes).toBe(60);
      expect(result.maxAlerts).toBe(10);
    });
  });

  describe('createDefaultGrouping', () => {
    it('creates default grouping config', () => {
      const result = createDefaultGrouping();

      expect(result.enabled).toBe(true);
      expect(result.window).toBe(0.5);
      expect(result.byNode).toBe(true);
      expect(result.byGuest).toBe(false);
    });
  });

  describe('createDefaultResolveNotifications', () => {
    it('returns true by default', () => {
      expect(createDefaultResolveNotifications()).toBe(true);
    });
  });

  describe('createDefaultAppriseConfig', () => {
    it('creates default apprise config', () => {
      const result = createDefaultAppriseConfig();

      expect(result.enabled).toBe(false);
      expect(result.mode).toBe('cli');
      expect(result.targetsText).toBe('');
      expect(result.cliPath).toBe('apprise');
      expect(result.timeoutSeconds).toBe(15);
    });
  });

  describe('createDefaultEmailConfig', () => {
    it('creates default email config with STARTTLS matching SMTP port 587', () => {
      const result = createDefaultEmailConfig();

      expect(result.enabled).toBe(false);
      expect(result.port).toBe(587);
      expect(result.tls).toBe(false);
      expect(result.startTLS).toBe(true);
      expect(result.from).toBe('');
      expect(result.to).toEqual([]);
    });
  });

  describe('alertTypeDisplayLabel', () => {
    it('maps standard metric types to uppercase', () => {
      expect(alertTypeDisplayLabel('cpu')).toBe('CPU');
      expect(alertTypeDisplayLabel('memory')).toBe('Memory');
      expect(alertTypeDisplayLabel('disk')).toBe('Disk');
      expect(alertTypeDisplayLabel('io')).toBe('I/O');
      expect(alertTypeDisplayLabel('swap')).toBe('Swap');
    });

    it('maps camelCase metric types', () => {
      expect(alertTypeDisplayLabel('diskRead')).toBe('Disk Read');
      expect(alertTypeDisplayLabel('diskWrite')).toBe('Disk Write');
      expect(alertTypeDisplayLabel('networkIn')).toBe('Network In');
      expect(alertTypeDisplayLabel('networkOut')).toBe('Network Out');
    });

    it('maps compound docker alert types', () => {
      expect(alertTypeDisplayLabel('docker-container-oom-kill')).toBe('OOM Kill');
      expect(alertTypeDisplayLabel('docker-container-restart-loop')).toBe('Restart Loop');
      expect(alertTypeDisplayLabel('docker-container-health')).toBe('Container Health');
      expect(alertTypeDisplayLabel('docker-container-state')).toBe('Container State');
      expect(alertTypeDisplayLabel('docker-container-memory-limit')).toBe('Memory Limit');
      expect(alertTypeDisplayLabel('docker-service-health')).toBe('Service Health');
    });

    it('maps storage/backup alert types', () => {
      expect(alertTypeDisplayLabel('snapshot-age')).toBe('Snapshot Age');
      expect(alertTypeDisplayLabel('backup-age')).toBe('Backup Age');
      expect(alertTypeDisplayLabel('zfs-pool-state')).toBe('Pool State');
      expect(alertTypeDisplayLabel('zfs-pool-errors')).toBe('Pool Errors');
      expect(alertTypeDisplayLabel('disk-health')).toBe('Disk Health');
      expect(alertTypeDisplayLabel('disk-wearout')).toBe('Disk Wearout');
      expect(alertTypeDisplayLabel('requested-down')).toBe('Stopped');
      expect(alertTypeDisplayLabel('requested-disk-forecast')).toBe('Disk filling up');
      expect(alertTypeDisplayLabel('storage-topology')).toBe('Storage Topology');
      expect(alertTypeDisplayLabel('resource-incident')).toBe('Resource Health');
    });

    it('maps infrastructure and Pulse system alert types without leaking internal deadman or probe jargon', () => {
      expect(alertTypeDisplayLabel('host-offline')).toBe('Agent Not Reporting');
      expect(alertTypeDisplayLabel('offline')).toBe('Offline');
      expect(alertTypeDisplayLabel('powered-off')).toBe('Powered Off');
      expect(alertTypeDisplayLabel('connectivity')).toBe('Connectivity');
      expect(alertTypeDisplayLabel('connection-degraded')).toBe('Connection Degraded');
      expect(alertTypeDisplayLabel('external-probe-unavailable')).toBe('Availability Check');
      expect(alertTypeDisplayLabel('custom-sensor')).toBe('Custom Sensor');
      expect(alertTypeDisplayLabel('deadman-monitoring-stalled')).toBe('Monitoring stalled');
      expect(alertTypeDisplayLabel('deadman-delivery')).toBe('Watchdog Delivery');
      expect(alertTypeDisplayLabel('deadman-interruption')).toBe('Monitoring Interruption');
      expect(alertTypeDisplayLabel('deadman-state')).toBe('Watchdog State');
      expect(alertTypeDisplayLabel('notification-delivery')).toBe('Notification Delivery');
      expect(alertTypeDisplayLabel('backup-evaluation')).toBe('Backup Evaluation');
      expect(alertTypeDisplayLabel('metrics-persistence')).toBe('Metrics Persistence');
    });

    it('title-cases unknown kebab-case types', () => {
      expect(alertTypeDisplayLabel('some-new-type')).toBe('Some New Type');
    });

    it('title-cases unknown underscore types', () => {
      expect(alertTypeDisplayLabel('some_new_type')).toBe('Some New Type');
    });

    it('handles single-word unknown types', () => {
      expect(alertTypeDisplayLabel('unknown')).toBe('Unknown');
    });
  });
});

const NOW = Date.parse('2026-10-06T10:52:00Z');

// minipc on 2026-10-06: the alert opened at 80°C, the node then read 71-76°C,
// and the drawer kept saying "Node temperature at 80.0°C".
const minipcAlert = (status?: Partial<MetricAlertStatus>): Alert => ({
  id: 'homelab-minipc::metric-threshold:temperature',
  type: 'temperature',
  level: 'warning',
  resourceId: 'homelab-minipc',
  resourceName: 'minipc',
  node: 'minipc',
  instance: 'homelab',
  message: 'Node temperature at 80.0°C',
  value: 80,
  threshold: 80,
  startTime: '2026-10-06T07:57:44Z',
  lastSeen: '2026-10-06T10:48:52Z',
  acknowledged: false,
  metricStatus: status
    ? {
        phase: 'latched',
        value: 76,
        unit: '°C',
        observedAt: new Date(NOW - 10_000).toISOString(),
        trigger: 80,
        recovery: 75,
        recoveryDelaySeconds: 300,
        ...status,
      }
    : undefined,
});

describe('getMetricAlertPresentation', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(NOW);
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('says a GPU alert is about the GPU, not the machine', () => {
    const summary = (type: string, unit: string) =>
      getMetricAlertPresentation(
        {
          ...minipcAlert({ phase: 'breaching', value: 91, unit }),
          type,
          metadata: { resourceType: 'agent-gpu' },
        },
        NOW,
      )?.summary;
    expect(summary('temperature', '°C')).toBe('GPU temperature 91°C, above the 80°C alert level');
    expect(summary('gpu', '%')).toBe('GPU utilization 91%, above the 80% alert level');
    expect(summary('memory', '%')).toBe('GPU memory 91%, above the 80% alert level');
  });

  it('leads with the reading now and what clears an alert held under its trigger', () => {
    const presentation = getMetricAlertPresentation(
      minipcAlert({ phase: 'latched', value: 76 }),
      NOW,
    );
    expect(presentation).toMatchObject({
      phase: 'latched',
      stale: false,
      summary: 'Temperature 76°C now, back under the 80°C alert level',
      detail: 'Stays open until it reaches 75°C or lower and stays there for 5 minutes.',
      phaseLabel: 'Alert still open',
      alertLevel: '80°C',
      clearLevel: '75°C',
    });
    expect(presentation?.lastBreach).toMatch(/^Last reading at or above 80°C: 80°C, /);
  });

  it('says a reading at the clear level is recovering, with progress once it has some', () => {
    expect(
      getMetricAlertPresentation(
        minipcAlert({ phase: 'recovering', value: 72, recoveryElapsedSeconds: 0 }),
        NOW,
      ),
    ).toMatchObject({
      summary: 'Temperature 72°C now, recovering',
      detail: 'Clears after 5 minutes at 75°C or lower.',
      phaseLabel: 'Recovering',
    });
    expect(
      getMetricAlertPresentation(
        minipcAlert({ phase: 'recovering', value: 72, recoveryElapsedSeconds: 120 }),
        NOW,
      )?.detail,
    ).toBe('Clears after 5 minutes at 75°C or lower, 2 minutes so far.');
    // Progress rounds down: 4m50s into a 5 minute delay is not "5 minutes so far".
    expect(
      getMetricAlertPresentation(
        minipcAlert({ phase: 'recovering', value: 72, recoveryElapsedSeconds: 290 }),
        NOW,
      )?.detail,
    ).toBe('Clears after 5 minutes at 75°C or lower, 4 minutes so far.');
  });

  it('names the alert level while the reading is still over it', () => {
    const presentation = getMetricAlertPresentation(
      minipcAlert({ phase: 'breaching', value: 82 }),
      NOW,
    );
    expect(presentation).toMatchObject({
      summary: 'Temperature 82°C, above the 80°C alert level',
      detail: 'Clears once it drops to 75°C or lower and stays there for 5 minutes.',
      phaseLabel: 'Above 80°C',
    });
    expect(presentation?.lastBreach).toBeUndefined();
  });

  it('stops calling an old evaluation "now"', () => {
    const presentation = getMetricAlertPresentation(
      minipcAlert({
        phase: 'latched',
        value: 76,
        observedAt: new Date(NOW - METRIC_ALERT_STATUS_STALE_MS - 60_000).toISOString(),
      }),
      NOW,
    );
    expect(presentation?.stale).toBe(true);
    expect(presentation?.summary).toMatch(/^Last reading: Temperature 76°C, /);
    expect(presentation?.summary).not.toContain('now');
    expect(presentation?.phaseLabel).toBe('No recent reading');
  });

  it('shows the averaged value the rule follows beside the latest sample', () => {
    const alert: Alert = {
      ...minipcAlert(),
      type: 'cpu',
      metricStatus: {
        phase: 'latched',
        value: 84.2,
        rawValue: 61,
        evaluationWindowSeconds: 600,
        unit: '%',
        observedAt: new Date(NOW).toISOString(),
        trigger: 90,
        recovery: 80,
      },
    };
    expect(getMetricAlertPresentation(alert, NOW)).toMatchObject({
      summary: 'CPU averaged 84% over 10 minutes, latest 61% now, back under the 90% alert level',
      detail: 'Stays open until it reaches 80% or lower.',
    });
  });

  it('names the disk of a per-disk guest alert, as its message does', () => {
    // Every disk alert on a guest carries the guest's name; only the message
    // and metadata say which disk.
    const alert: Alert = {
      ...minipcAlert(),
      type: 'disk',
      resourceName: 'web-01',
      message: 'VM disk (/var) at 92.0%',
      metadata: { label: '/var', mountpoint: '/var' },
      metricStatus: {
        phase: 'latched',
        value: 87,
        unit: '%',
        observedAt: new Date(NOW).toISOString(),
        trigger: 90,
        recovery: 85,
      },
    };
    expect(getMetricAlertPresentation(alert, NOW)).toMatchObject({
      summary: 'Disk (/var) 87% now, back under the 90% alert level',
      alertLevel: '90%',
      clearLevel: '85%',
    });
  });

  it('returns null without a live status so callers keep the alert message', () => {
    expect(getMetricAlertPresentation(minipcAlert(), NOW)).toBeNull();
    expect(getAlertAttentionCopy(minipcAlert(), NOW)).toEqual({
      message: 'Node temperature at 80.0°C',
    });
  });
});

describe('getAlertAttentionCopy', () => {
  it('replaces the stale breach message and keeps the breach in the hover text', () => {
    vi.useFakeTimers();
    vi.setSystemTime(NOW);
    const copy = getAlertAttentionCopy(minipcAlert({ phase: 'recovering', value: 72 }), NOW);
    vi.useRealTimers();
    expect(copy.message).toBe('Temperature 72°C now, recovering');
    expect(copy.detail).toBe('Clears after 5 minutes at 75°C or lower.');
    expect(copy.title).toContain('Last reading at or above 80°C: 80°C');
    expect(copy.message).not.toContain('80');
  });
});

const INVALID_BREACH_DATES = [
  undefined,
  '',
  'unknown',
  'not-a-date',
  '0001-01-01T00:00:00Z',
  ' 0001-01-01T00:00:00.000000000+00:00 ',
  '2026-02-30T10:00:00Z',
  '2026-10-06T10:00:00',
  '0',
  0,
] as const;

describe('held breach date consumers', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(NOW);
  });
  afterEach(() => {
    vi.useRealTimers();
  });
  it.each(['latched', 'recovering'] as const)(
    'prefers the status breach date in %s presentation and attention hover',
    (phase) => {
      const alert = minipcAlert({
        phase,
        lastBreachAt: '2026-10-06T11:31:59.123456789+01:00',
      });
      // Simulate a legacy field carrying a newer poll time; it must not win.
      alert.lastSeen = '2026-10-06T10:51:59Z';
      const expected = 'Last reading at or above 80°C: 80°C, 20 mins ago';
      expect(getMetricAlertPresentation(alert, NOW)?.lastBreach).toBe(expected);
      expect(getAlertAttentionCopy(alert, NOW).title).toContain(expected);
    },
  );

  it.each(['latched', 'recovering'] as const)(
    'dates a status-only %s breach without legacy lastSeen',
    (phase) => {
      const alert = {
        ...minipcAlert({ phase, lastBreachAt: '2026-10-06T10:32:00Z' }),
        lastSeen: undefined,
      };
      expect(getMetricAlertPresentation(alert, NOW)?.lastBreach).toBe(
        'Last reading at or above 80°C: 80°C, 20 mins ago',
      );
    },
  );

  it.each(INVALID_BREACH_DATES)(
    'uses valid legacy lastSeen when the status breach date is unusable: %s',
    (lastBreachAt) => {
      const alert = minipcAlert({ lastBreachAt: lastBreachAt as string | undefined });
      alert.lastSeen = '2026-10-06T10:32:00Z';
      expect(getMetricAlertPresentation(alert, NOW)?.lastBreach).toBe(
        'Last reading at or above 80°C: 80°C, 20 mins ago',
      );
    },
  );

  it.each(INVALID_BREACH_DATES)(
    'keeps an unknown breach date undated, never start or poll time: %s',
    (date) => {
      const alert = minipcAlert({ lastBreachAt: date as string | undefined });
      alert.lastSeen = date as string | undefined;
      const expected = 'Last reading at or above 80°C: 80°C';
      expect(getMetricAlertPresentation(alert, NOW)?.lastBreach).toBe(expected);
      expect(getAlertAttentionCopy(alert, NOW).title?.split('\n').at(-1)).toBe(expected);
    },
  );

  it('uses the supplied clock for both current-evaluation age and breach age', () => {
    // Deliberately independent of the wall clock.
    vi.setSystemTime(NOW + 60 * 60 * 1000);
    const alert = minipcAlert({
      observedAt: '2026-10-06T10:40:00Z',
      lastBreachAt: '2026-10-06T10:32:00Z',
    });
    expect(getMetricAlertPresentation(alert, NOW)?.summary).toBe(
      'Last reading: Temperature 76°C, 12 mins ago',
    );
    expect(getMetricAlertPresentation(alert, NOW)?.lastBreach).toContain('20 mins ago');
  });
});

describe('clock subscription for attention copy', () => {
  it('does not read the clock for a non-metric alert', () => {
    const now = vi.fn(() => 0);
    expect(getAlertAttentionCopy({ type: 'offline', message: 'Offline', value: 0 }, now)).toEqual({
      message: 'Offline',
    });
    expect(now).not.toHaveBeenCalled();
  });
  it('reads the supplied clock for a held live status instead of the wall clock', () => {
    const observedAt = '2026-10-10T12:00:00Z';
    const now = vi.fn(() => Date.parse(observedAt) + 11 * 60_000);
    const copy = getAlertAttentionCopy(
      {
        type: 'temperature',
        message: 'Old breach',
        value: 80,
        metricStatus: {
          phase: 'latched',
          value: 76,
          unit: '°C',
          observedAt,
          trigger: 80,
          recovery: 75,
        },
      },
      now,
    );
    expect(copy.message).toBe('Last reading: Temperature 76°C, 11 mins ago');
    expect(now).toHaveBeenCalledOnce();
  });

  it('names the mountpoint on requested-disk and disk-usage alerts', () => {
    const observedAt = '2026-10-10T12:00:00Z';
    const now = Date.parse(observedAt) + 30_000;
    const requestedDisk = getMetricAlertPresentation(
      {
        type: 'requested-disk',
        value: 88,
        metadata: { label: '/var' },
        metricStatus: {
          phase: 'breaching',
          value: 88,
          unit: '%',
          observedAt,
          trigger: 85,
          recovery: 80,
        },
      },
      now,
    );
    expect(requestedDisk?.summary).toContain('(/var) 88%');
  });
});
