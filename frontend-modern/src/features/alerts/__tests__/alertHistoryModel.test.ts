import { describe, expect, it, vi } from 'vitest';

import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';

import {
  applyAlertHistoryWindow,
  buildAlertAxisTicks,
  buildAlertHistoryItems,
  buildAlertHistoryParams,
  buildAlertTrends,
  buildSelectedBucketDetails,
  formatAlertHistoryDuration,
  getAlertBucketDurationLabel,
  getAlertHistoryRowCopy,
  getIncidentRowKey,
  nextAlertAxisBoundary,
  resolveAlertHistoryRowDuration,
  type HistoryItem,
} from '../alertHistoryModel';

describe('alertHistoryModel', () => {
  it('builds canonical history params for each range', () => {
    const now = Date.UTC(2026, 2, 22, 12, 0, 0);

    expect(buildAlertHistoryParams('24h', now)).toEqual({
      limit: 2000,
      startTime: new Date(now - 24 * 60 * 60 * 1000).toISOString(),
    });
    expect(buildAlertHistoryParams('7d', now)).toEqual({
      limit: 10000,
      startTime: new Date(now - 7 * 24 * 60 * 60 * 1000).toISOString(),
    });
    expect(buildAlertHistoryParams('30d', now)).toEqual({
      limit: 10000,
      startTime: new Date(now - 30 * 24 * 60 * 60 * 1000).toISOString(),
    });
    expect(buildAlertHistoryParams('all', now)).toEqual({ limit: 0 });
  });

  it('formats durations across minute, hour, and day boundaries', () => {
    const start = '2026-03-22T10:00:00.000Z';
    expect(formatAlertHistoryDuration(start, '2026-03-22T10:45:00.000Z')).toBe('45m');
    expect(formatAlertHistoryDuration(start, '2026-03-22T12:15:00.000Z')).toBe('2h 15m');
    expect(formatAlertHistoryDuration(start, '2026-03-24T12:00:00.000Z')).toBe('2d 2h');
  });

  it('resolves live durations only for active alerts with valid timestamps', () => {
    const now = vi.fn(() => Date.parse('2026-03-22T11:15:00.000Z'));
    expect(
      resolveAlertHistoryRowDuration(
        { status: 'active', startTime: '2026-03-22T10:00:00.000Z', duration: '30m' },
        now,
      ),
    ).toBe('1h 15m');
    expect(now).toHaveBeenCalledTimes(1);

    expect(
      resolveAlertHistoryRowDuration(
        { status: 'resolved', startTime: '2026-03-22T10:00:00.000Z', duration: '12m' },
        now,
      ),
    ).toBe('12m');
    expect(
      resolveAlertHistoryRowDuration(
        { status: 'active', startTime: '0001-01-01T00:00:00Z', duration: '0m' },
        now,
      ),
    ).toBe('0m');
    expect(
      resolveAlertHistoryRowDuration(
        { status: 'active', startTime: 'invalid-date', duration: '5m' },
        now,
      ),
    ).toBe('5m');
    expect(
      resolveAlertHistoryRowDuration(
        {
          status: 'acknowledged',
          startTime: '2026-03-22T10:00:00.000Z',
          endTime: '2026-03-22T10:25:00.000Z',
          duration: '25m',
        },
        now,
      ),
    ).toBe('25m');
    expect(
      resolveAlertHistoryRowDuration(
        { status: 'acknowledged', startTime: '2026-03-22T10:00:00.000Z', duration: null },
        now,
      ),
    ).toBeNull();
    expect(now).toHaveBeenCalledTimes(1);

    expect(
      resolveAlertHistoryRowDuration(
        { status: 'acknowledged', startTime: '2026-03-22T10:00:00.000Z', duration: '30m' },
        now,
      ),
    ).toBe('1h 15m');
    expect(now).toHaveBeenCalledTimes(2);
  });

  it('preserves acknowledged status and live reading for open acknowledged alerts', () => {
    const acknowledgedOpen: Alert = {
      id: 'ack-live-1',
      type: 'cpu',
      level: 'critical',
      resourceId: 'resource-1',
      resourceName: 'vm-101',
      node: 'px1',
      message: 'CPU high',
      startTime: '2026-03-22T09:00:00.000Z',
      lastSeen: '2026-03-22T09:15:00.000Z',
      value: 92,
      threshold: 80,
      acknowledged: true,
    } as Alert;

    const items = buildAlertHistoryItems({
      activeAlerts: { [acknowledgedOpen.id]: acknowledgedOpen },
      alertHistory: [acknowledgedOpen],
      getResource: () => undefined,
      allResources: [],
      now: Date.UTC(2026, 2, 22, 10, 0, 0),
    });

    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({
      id: 'ack-live-1',
      status: 'acknowledged',
      acknowledged: true,
      duration: '1h 0m',
    });
    expect(items[0].endTime).toBeUndefined();
    expect(items[0].liveAlert).toBe(acknowledgedOpen);
  });

  it('builds history items using canonical resource type resolution', () => {
    const resource = {
      id: 'resource-1',
      name: 'vm-101',
      displayName: 'vm-101',
      type: 'vm',
    } as unknown as Resource;
    const activeAlerts: Record<string, Alert> = {
      'alert-1': {
        id: 'alert-1',
        type: 'cpu',
        level: 'critical',
        resourceId: 'resource-1',
        resourceName: 'vm-101',
        node: 'px1',
        message: 'CPU high',
        startTime: '2026-03-22T09:00:00.000Z',
        lastSeen: '2026-03-22T09:15:00.000Z',
        value: 90,
        threshold: 80,
        acknowledged: false,
      } as Alert,
    };

    const items = buildAlertHistoryItems({
      activeAlerts,
      alertHistory: [],
      getResource: (resourceId) => (resourceId === 'resource-1' ? resource : undefined),
      allResources: [resource],
      now: Date.UTC(2026, 2, 22, 10, 0, 0),
    });

    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({
      id: 'alert-1',
      resourceType: 'VM',
      status: 'active',
      title: 'CPU',
    });
  });

  it('keeps earlier firings of an alert that is active again', () => {
    const firing = (startTime: string, lastSeen: string): Alert =>
      ({
        id: 'node-temperature',
        type: 'temperature',
        level: 'warning',
        resourceId: 'node-1',
        resourceName: 'pve1',
        node: 'pve1',
        message: 'Node temperature at 82.0°C',
        startTime,
        lastSeen,
        value: 82,
        threshold: 80,
        acknowledged: false,
      }) as Alert;
    const current = firing('2026-03-22T09:00:00.123456789Z', '2026-03-22T09:55:00Z');
    const earlier = firing('2026-03-21T09:00:00Z', '2026-03-21T09:20:00Z');

    const items = buildAlertHistoryItems({
      activeAlerts: { [current.id]: current },
      // History also records the firing in progress. The same instant can arrive
      // written with an offset, and must still not be listed twice.
      alertHistory: [{ ...current, startTime: '2026-03-22T10:00:00.123456789+01:00' }, earlier],
      getResource: () => undefined,
      allResources: [],
      now: Date.UTC(2026, 2, 22, 10, 0, 0),
    });

    expect(items.map(({ status, startTime }) => ({ status, startTime }))).toEqual([
      { status: 'active', startTime: current.startTime },
      { status: 'resolved', startTime: earlier.startTime },
    ]);
    expect(new Set(items.map(getIncidentRowKey)).size).toBe(2);

    const trends = buildAlertTrends(items, '7d', Date.UTC(2026, 2, 22, 10, 0, 0));
    expect(trends.buckets.reduce((total, count) => total + count, 0)).toBe(2);
  });

  it('keeps saved readings without inventing a recovery or an end time before the live list arrives', () => {
    const saved = {
      id: 'cpu',
      resourceId: 'vm-1',
      resourceName: 'vm-1',
      type: 'cpu',
      message: 'CPU high',
      level: 'critical',
      startTime: '2026-03-22T09:00:00Z',
      lastSeen: '2026-03-22T09:15:00Z',
      acknowledged: false,
    } as Alert;
    const items = buildAlertHistoryItems({
      activeAlerts: {},
      activeAlertsSettled: false,
      alertHistory: [
        saved,
        { ...saved, id: 'ack', acknowledged: true },
        { ...saved, id: 'moved', resolution: { reason: 'moved_to_agent' } },
      ],
      getResource: () => undefined,
      allResources: [],
    });
    expect(items[0]).toMatchObject({
      status: 'unknown',
      duration: null,
      description: 'CPU high',
    });
    expect(items[0].endTime).toBeUndefined();
    expect(items[1]).toMatchObject({ status: 'acknowledged', duration: null });
    expect(items[1].endTime).toBeUndefined();
    expect(items[2]).toMatchObject({
      status: 'moved',
      duration: '15m',
      endTime: saved.lastSeen,
    });
  });

  it('preserves distinct non-recovery statuses for muted, moved, and unknown resolutions', () => {
    const baseAlert: Alert = {
      id: 'base',
      type: 'docker-container-restart-loop',
      level: 'warning',
      resourceId: 'docker:edge-01:edge-proxy',
      resourceName: 'edge-proxy',
      node: 'edge-01',
      message: "Container 'edge-proxy' restarted 4 times",
      startTime: '2026-03-22T09:00:00.000Z',
      lastSeen: '2026-03-22T09:15:00.000Z',
      value: 4,
      threshold: 3,
      acknowledged: false,
    } as Alert;

    const items = buildAlertHistoryItems({
      activeAlerts: {},
      alertHistory: [
        // Exact /api/alerts/history payload for container_runtime_muted (no summary field).
        {
          ...baseAlert,
          id: 'muted-no-summary',
          resolution: { reason: 'container_runtime_muted' },
        },
        // State-snapshot payload for container_runtime_muted (with summary field).
        {
          ...baseAlert,
          id: 'muted-with-summary',
          resolution: {
            reason: 'container_runtime_muted',
            summary: 'Alert closed when container alerts were muted on this runtime.',
          },
        },
        {
          ...baseAlert,
          id: 'moved-to-agent',
          resolution: { reason: 'moved_to_agent', successorName: 'pve1 (Host Agent)' },
        },
        {
          ...baseAlert,
          id: 'future-non-recovery',
          resolution: { reason: 'replaced', summary: 'Alert replaced by a new check.' },
        },
        {
          ...baseAlert,
          id: 'ordinary-recovery',
        },
      ],
      getResource: () => undefined,
      allResources: [],
      now: Date.UTC(2026, 2, 22, 10, 0, 0),
    });

    const byId = new Map(items.map((item) => [item.id, item]));
    expect(byId.get('muted-no-summary')).toMatchObject({
      status: 'muted',
      closeDetail:
        'Closed when container alerts were muted on this runtime. This is not a recovery.',
    });
    expect(byId.get('muted-with-summary')).toMatchObject({
      status: 'muted',
      closeDetail:
        'Closed when container alerts were muted on this runtime. This is not a recovery.',
    });
    expect(byId.get('moved-to-agent')).toMatchObject({
      status: 'moved',
      closeDetail:
        'Moved to pve1 (Host Agent). This is not a recovery: check the agent for the current reading.',
    });
    expect(byId.get('future-non-recovery')).toMatchObject({
      status: 'closed',
      closeDetail: 'Alert replaced by a new check.',
    });
    expect(byId.get('ordinary-recovery')).toMatchObject({
      status: 'resolved',
    });
    expect(byId.get('ordinary-recovery')?.closeDetail).toBeUndefined();
  });

  it('builds trends and selected bucket details from filtered alerts', () => {
    const alerts = [
      { id: 'a', startTime: '2026-03-22T08:00:00.000Z' },
      { id: 'b', startTime: '2026-03-22T09:00:00.000Z' },
      { id: 'c', startTime: '2026-03-22T09:30:00.000Z' },
    ] as Array<{ id: string; startTime: string }>;
    const trends = buildAlertTrends(alerts as any, '24h', Date.UTC(2026, 2, 22, 10, 0, 0));

    expect(trends.bucketSize).toBe(1);
    expect(trends.buckets.reduce((sum, value) => sum + value, 0)).toBe(3);
    expect(getAlertBucketDurationLabel(trends.bucketSize)).toBe('1 hour');

    const details = buildSelectedBucketDetails(1, trends, 'en-GB');
    expect(details).not.toBeNull();
    expect(details?.rangeLabel).toContain('Mar');
  });

  it('counts each period by severity alongside its total', () => {
    const alerts = [
      { id: 'a', startTime: '2026-03-22T09:05:00.000Z', severity: 'critical' },
      { id: 'b', startTime: '2026-03-22T09:10:00.000Z', severity: 'warning' },
      { id: 'c', startTime: '2026-03-22T09:20:00.000Z', severity: 'Warning' },
      { id: 'd', startTime: '2026-03-22T09:40:00.000Z', severity: 'info' },
      { id: 'e', startTime: '2026-03-22T08:10:00.000Z' },
      { id: 'f', startTime: '2026-03-22T08:20:00.000Z', severity: 'error' },
    ];
    const trends = buildAlertTrends(alerts as any, '24h', Date.UTC(2026, 2, 22, 10, 0, 0));
    const nine = trends.buckets.length - 1;

    expect(trends.buckets[nine]).toBe(4);
    expect(trends.severityBuckets[nine]).toEqual({ critical: 1, warning: 2, info: 1 });
    // A missing severity fails safe to warning; legacy `error` is critical.
    expect(trends.severityBuckets[nine - 1]).toEqual({ critical: 1, warning: 1, info: 0 });
    trends.buckets.forEach((total, index) => {
      const counts = trends.severityBuckets[index];
      expect(counts.critical + counts.warning + counts.info).toBe(total);
    });
  });

  it('keeps a stable id order for alerts sharing a startTime (#1218)', () => {
    const sharedStart = '2026-03-22T09:00:00.000Z';
    const items = [
      { id: 'zeta', startTime: sharedStart },
      { id: 'alpha', startTime: sharedStart },
      { id: 'newest', startTime: '2026-03-22T09:30:00.000Z' },
      { id: 'mid', startTime: sharedStart },
    ] as HistoryItem[];
    const now = Date.UTC(2026, 2, 22, 10, 0, 0);
    const trends = buildAlertTrends(items, '24h', now);

    const sorted = applyAlertHistoryWindow({
      filteredItems: items,
      timeFilter: '24h',
      selectedBarIndex: null,
      trends,
      now,
    });

    expect(sorted.map((item) => item.id)).toEqual(['newest', 'alpha', 'mid', 'zeta']);
  });

  it('includes alerts at the exact upper window boundary when selecting the latest period bar', () => {
    const now = Date.UTC(2026, 2, 22, 10, 0, 0);
    const items = [
      { id: 'at-now', startTime: new Date(now).toISOString(), severity: 'critical' },
      {
        id: 'earlier',
        startTime: new Date(now - 2 * 60 * 60 * 1000).toISOString(),
        severity: 'warning',
      },
    ] as HistoryItem[];
    const trends = buildAlertTrends(items, '24h', now);
    const lastIndex = trends.buckets.length - 1;
    expect(trends.buckets[lastIndex]).toBe(1);

    const selected = applyAlertHistoryWindow({
      filteredItems: items,
      timeFilter: '24h',
      selectedBarIndex: lastIndex,
      trends,
      now,
    });
    expect(selected.map((item) => item.id)).toEqual(['at-now']);
  });
});

// minipc on 2026-10-06: the node temperature alert opened at 95°C, the node
// then read 78°C under its 80°C trigger, and the History row for the open
// alert still said "Node temperature at 95.0°C".
describe('alert history rows for held threshold alerts', () => {
  const NOW = Date.parse('2026-10-06T19:00:00Z');
  const heldAlert = (status?: Partial<NonNullable<Alert['metricStatus']>>): Alert =>
    ({
      id: 'homelab-minipc::metric-threshold:temperature',
      type: 'temperature',
      level: 'warning',
      resourceId: 'homelab-minipc',
      resourceName: 'minipc',
      node: 'minipc',
      instance: 'homelab',
      message: 'Node temperature at 95.0°C',
      value: 95,
      threshold: 80,
      startTime: '2026-10-06T18:30:00Z',
      lastSeen: '2026-10-06T18:40:00Z',
      acknowledged: false,
      metricStatus: status
        ? {
            phase: 'latched',
            value: 78,
            unit: '°C',
            observedAt: new Date(NOW - 10_000).toISOString(),
            trigger: 80,
            recovery: 75,
            recoveryDelaySeconds: 300,
            ...status,
          }
        : undefined,
    }) as Alert;
  const build = (activeAlerts: Record<string, Alert>, alertHistory: Alert[] = []) =>
    buildAlertHistoryItems({
      activeAlerts,
      alertHistory,
      getResource: () => undefined,
      allResources: [],
      now: NOW,
    });

  it('leads the open row with the live reading and keeps the breach for hover', () => {
    const alert = heldAlert({ phase: 'latched', value: 78 });
    const [item] = build({ [alert.id]: alert });

    // The record itself is unchanged: search and the Assistant handoff read it.
    expect(item.description).toBe('Node temperature at 95.0°C');
    const copy = getAlertHistoryRowCopy(item, () => NOW);
    expect(copy.text).toBe('Temperature 78°C now, back under the 80°C alert level');
    expect(copy.detail).toBe(
      'Stays open until it reaches 75°C or lower and stays there for 5 minutes.',
    );
    expect(copy.lastBreach).toMatch(/^Last reading at or above 80°C: 95°C, /);
    expect(copy.title.split('\n')).toEqual([copy.text, copy.detail, copy.lastBreach]);
  });

  it('says a recovering open row is recovering, with its progress', () => {
    const alert = heldAlert({ phase: 'recovering', value: 72, recoveryElapsedSeconds: 130 });
    const copy = getAlertHistoryRowCopy(build({ [alert.id]: alert })[0], () => NOW);
    expect(copy.text).toBe('Temperature 72°C now, recovering');
    expect(copy.detail).toBe('Clears after 5 minutes at 75°C or lower, 2 minutes so far.');
  });

  it('stops calling a reading "now" once evaluations stop', () => {
    const alert = heldAlert({ phase: 'latched', value: 78 });
    const [item] = build({ [alert.id]: alert });
    const copy = getAlertHistoryRowCopy(item, () => NOW + 15 * 60 * 1000);
    expect(copy.text).toMatch(/^Last reading: Temperature 78°C, /);
    expect(copy.text).not.toContain('now');
  });

  it('keeps the recorded message on closed rows and open rows without a live status', () => {
    const open = heldAlert();
    const closed = {
      ...heldAlert({ phase: 'latched', value: 78 }),
      id: 'homelab-minipc::metric-threshold:cpu',
      message: 'Resolved: Node temperature at 74.0°C',
    };
    const clock = vi.fn(() => NOW);
    const items = build({ [open.id]: open }, [closed]);
    const openItem = items.find((item) => item.id === open.id)!;
    const closedItem = items.find((item) => item.id === closed.id)!;

    expect(closedItem.status).toBe('resolved');
    expect(closedItem.liveAlert).toBeUndefined();
    expect(getAlertHistoryRowCopy(closedItem, clock)).toEqual({
      text: 'Resolved: Node temperature at 74.0°C',
      title: 'Resolved: Node temperature at 74.0°C',
    });
    // Closed rows never read the clock, so they do not re-render on its tick.
    expect(clock).not.toHaveBeenCalled();
    expect(getAlertHistoryRowCopy(openItem, clock)).toEqual({
      text: 'Node temperature at 95.0°C',
      title: 'Node temperature at 95.0°C',
    });
  });

  // A table row already names the resource, so it leads with the alert's
  // summary and keeps the full sentence as the title; cards keep the sentence.
  it('leads a table row with the subject-free summary and keeps the message on hover', () => {
    const closed = {
      ...heldAlert(),
      id: 'docker-service-health-svc-web',
      type: 'docker-service-health',
      resourceName: 'web',
      message: "Docker service 'web' is running 2 of 4 desired tasks",
      summary: 'Running 2 of 4 desired tasks',
    } as Alert;
    const [item] = build({}, [closed]);
    expect(item.summary).toBe('Running 2 of 4 desired tasks');
    expect(getAlertHistoryRowCopy(item, () => NOW, { subjectFree: true })).toEqual({
      text: 'Running 2 of 4 desired tasks',
      title: "Docker service 'web' is running 2 of 4 desired tasks",
    });
    expect(getAlertHistoryRowCopy(item, () => NOW).text).toBe(
      "Docker service 'web' is running 2 of 4 desired tasks",
    );
    // History recorded before alerts carried a summary keeps its message.
    const [legacy] = build({}, [{ ...closed, summary: undefined } as Alert]);
    expect(getAlertHistoryRowCopy(legacy, () => NOW, { subjectFree: true }).text).toBe(
      "Docker service 'web' is running 2 of 4 desired tasks",
    );
  });

  it('gives Pulse system alerts no live reading', () => {
    const alert = {
      ...heldAlert({ phase: 'latched', value: 78 }),
      id: 'pulse-system::storage',
      metadata: { systemAlert: true },
    } as Alert;
    const [item] = build({ [alert.id]: alert });
    expect(item.systemAlert).toBe(true);
    expect(item.liveAlert).toBeUndefined();
    expect(getAlertHistoryRowCopy(item, () => NOW).text).toBe('Node temperature at 95.0°C');
  });
});

// The frequency axis labelled raw bucket edges, which follow the window start
// (now minus the range): the default week read "8 Oct, 11" in 24-hour locales
// and a 30-day bar dated "1 Oct" began at 1 Oct 11:50.
describe('alert frequency axis', () => {
  const at = (month: number, day: number, hour: number, minute = 0) =>
    new Date(2026, month - 1, day, hour, minute).getTime();

  it('finds the next round local time an axis label can name exactly', () => {
    expect(nextAlertAxisBoundary(at(10, 8, 11, 50), 6, 168)).toBe(at(10, 8, 12));
    expect(nextAlertAxisBoundary(at(10, 8, 12), 6, 168)).toBe(at(10, 8, 12));
    expect(nextAlertAxisBoundary(at(10, 8, 23, 50), 6, 168)).toBe(at(10, 9, 0));
    expect(nextAlertAxisBoundary(at(10, 14, 18, 50), 1, 24)).toBe(at(10, 14, 19));
    expect(nextAlertAxisBoundary(at(10, 1, 11, 50), 24, 720)).toBe(at(10, 2, 0));
  });

  it('labels inner ticks with round times at their true positions', () => {
    vi.useFakeTimers();
    const now = at(10, 15, 11, 50);
    vi.setSystemTime(now);
    try {
      for (const [range, expectTime] of [
        ['24h', true],
        ['7d', true],
        ['30d', false],
      ] as const) {
        const trends = buildAlertTrends([], range, now);
        const ticks = buildAlertAxisTicks(trends, 'en-GB');
        const start = trends.bucketTimes[0];
        const total = trends.buckets.length * trends.bucketSize * 60 * 60 * 1000;
        expect(ticks.at(-1)?.label).toBe('Now');
        const inner = ticks.slice(1, -1);
        expect(inner.length).toBeGreaterThan(0);
        for (const tick of inner) {
          const time = new Date(Math.round(start + tick.position * total));
          expect(time.getMinutes()).toBe(0);
          if (expectTime) {
            expect(tick.label).toMatch(/\d{2}:00$/);
          } else {
            expect(time.getHours()).toBe(0);
            expect(tick.label).not.toMatch(/:/);
          }
        }
      }
      // The first tick is the window start the range line names.
      const week = buildAlertAxisTicks(buildAlertTrends([], '7d', now), 'en-GB');
      expect(week[0]).toMatchObject({ position: 0, label: '8 Oct, 11:50' });
      expect(week[1].label).toBe('10 Oct, 06:00');
    } finally {
      vi.useRealTimers();
    }
  });

  // When clocks go back, 01:30 happens twice and both bucket edges snap to
  // 02:00; the axis must not draw two ticks on top of each other.
  it('keeps ticks apart across a repeated hour', () => {
    const previousTz = process.env.TZ;
    process.env.TZ = 'Europe/London';
    vi.useFakeTimers();
    const now = Date.parse('2026-10-25T04:30:00Z');
    vi.setSystemTime(now);
    try {
      const earliest: HistoryItem = {
        id: 'a-1',
        startTime: '2026-10-24T23:30:00Z',
      } as HistoryItem;
      const trends = buildAlertTrends([earliest], 'all', now);
      expect(trends.bucketSize).toBe(1);
      const ticks = buildAlertAxisTicks(trends, 'en-GB');
      const positions = ticks.map((tick) => tick.position);
      for (let index = 1; index < positions.length; index += 1) {
        expect(positions[index]).toBeGreaterThan(positions[index - 1]);
      }
      expect(new Set(ticks.map((tick) => tick.label)).size).toBe(ticks.length);
    } finally {
      vi.useRealTimers();
      if (previousTz === undefined) delete process.env.TZ;
      else process.env.TZ = previousTz;
    }
  });
});
