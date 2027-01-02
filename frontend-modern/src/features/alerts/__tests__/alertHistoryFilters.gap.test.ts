import { describe, expect, it } from 'vitest';

import type { Alert } from '@/types/api';
import {
  applyAlertHistoryWindow,
  buildAlertHistoryItems,
  buildAlertTrends,
  filterAlertHistoryItems,
} from '../alertHistoryModel';

const NOW = Date.parse('2026-03-22T12:00:00Z');
const HOUR = 60 * 60 * 1000;

const historyOf = (alerts: Partial<Alert>[]) =>
  buildAlertHistoryItems({
    activeAlerts: {},
    alertHistory: alerts.map((alert, index) => ({
      id: `alert-${index}`,
      type: 'cpu',
      level: 'warning',
      resourceId: `resource-${index}`,
      resourceName: `vm-${index}`,
      node: 'pve1',
      message: 'High reading',
      startTime: new Date(NOW - HOUR).toISOString(),
      lastSeen: new Date(NOW).toISOString(),
      acknowledged: false,
      ...alert,
    })) as Alert[],
    getResource: () => undefined,
    allResources: [],
    now: NOW,
  });

describe('alert history filters', () => {
  const items = historyOf([
    { id: 'by-name', resourceName: 'Billing-DB' },
    { id: 'by-type', type: 'memory', level: 'critical' },
    { id: 'by-message', message: 'Backup failed: tape jammed', level: 'critical' },
    { id: 'by-node', node: 'Attic', level: 'info' },
  ]);
  const found = (...args: [Parameters<typeof filterAlertHistoryItems>[1], string]) =>
    filterAlertHistoryItems(items, ...args).map((item) => item.id);

  // Guards against a search that hides an outage because the user typed the
  // node, the metric or part of the message rather than the resource name.
  it('finds an alert by resource, metric, message or node, ignoring case and spaces', () => {
    expect(found('all', ' billing-db ')).toEqual(['by-name']);
    expect(found('all', 'memory')).toEqual(['by-type']);
    expect(found('all', 'TAPE')).toEqual(['by-message']);
    expect(found('all', 'attic')).toEqual(['by-node']);
    expect(found('all', '   ')).toHaveLength(4);
    expect(found('all', 'nothing like it')).toEqual([]);
  });

  it('applies severity and search together', () => {
    expect(found('critical', 'tape')).toEqual(['by-message']);
    expect(found('warning', 'tape')).toEqual([]);
  });

  // Each bar's count and the rows it opens come from separate code. Guards
  // against an alert on a bar's edge being counted in one bar and listed in
  // another, or in none.
  it.each(['24h', '7d', '30d', 'all'] as const)(
    'lists under each bar exactly the alerts it counts over %s',
    (range) => {
      const starts = [0.5, 1, 1.5, 6, 6.5, 12, 23.5, 24].map((hours) => NOW - hours * HOUR);
      const history = historyOf(
        starts.map((start, index) => ({
          id: `edge-${index}`,
          startTime: new Date(start).toISOString(),
        })),
      );
      const trends = buildAlertTrends(history, range, NOW);
      const listed = trends.buckets.map(
        (_, selectedBarIndex) =>
          applyAlertHistoryWindow({
            filteredItems: history,
            timeFilter: range,
            selectedBarIndex,
            trends,
            now: NOW,
          }).length,
      );
      expect(listed).toEqual(trends.buckets);
      expect(listed.reduce((sum, count) => sum + count, 0)).toBe(starts.length);
    },
  );
});
