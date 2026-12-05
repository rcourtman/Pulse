import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import {
  describeStaleSourceItems,
  getSourceLastReadingMs,
  summarizeStaleSourceItems,
} from '../staleSourceSummary';

const NOW = Date.UTC(2026, 11, 4, 12, 0, 0);
const iso = (msAgo: number) => new Date(NOW - msAgo).toISOString();
const HOUR = 3_600_000;

const makeResource = (id: string, extra: Partial<Resource> = {}): Resource =>
  ({ id, name: id, type: 'agent', status: 'online', lastSeen: NOW, ...extra }) as Resource;

const options = {
  sourceLabel: 'TrueNAS',
  moreNoun: ['more system', 'more systems'] as const,
  affectedNoun: ['alert', 'alerts'] as const,
};

describe('staleSourceSummary', () => {
  it('reads the provider source time, not the agent-refreshed resource time', () => {
    const resource = makeResource('nas', {
      sourceStatus: {
        agent: { status: 'online', lastSeen: iso(0) },
        truenas: { status: 'stale', lastSeen: iso(2 * HOUR) },
      },
    });
    expect(getSourceLastReadingMs(resource, 'truenas')).toBe(NOW - 2 * HOUR);
  });

  it('treats a missing, unparseable or Go zero time as unset', () => {
    for (const lastSeen of [undefined, '', 'not a time', '0001-01-01T00:00:00Z']) {
      const resource = makeResource('nas', {
        sourceStatus: { truenas: { status: 'stale', lastSeen } },
      });
      expect(getSourceLastReadingMs(resource, 'truenas')).toBeNull();
    }
  });

  it('orders by longest silence and puts unknown times last', () => {
    const resources = [
      makeResource('fresh'),
      makeResource('b-unknown', { sourceStatus: { truenas: { status: 'stale' } } }),
      makeResource('recent', {
        sourceStatus: { truenas: { status: 'stale', lastSeen: iso(HOUR) } },
      }),
      makeResource('oldest', {
        sourceStatus: { truenas: { status: 'stale', lastSeen: iso(10 * HOUR) } },
      }),
      makeResource('a-unknown', { sourceStatus: { truenas: { status: 'stale' } } }),
    ];
    const items = summarizeStaleSourceItems(resources, 'truenas', (r) => r.id !== 'fresh');
    expect(items.map((item) => item.id)).toEqual(['oldest', 'recent', 'a-unknown', 'b-unknown']);
  });

  it('names one, two or three items with their ages', () => {
    const items = summarizeStaleSourceItems(
      [
        makeResource('nas01', {
          sourceStatus: { truenas: { status: 'stale', lastSeen: iso(2 * HOUR) } },
        }),
        makeResource('nas02', {
          sourceStatus: { truenas: { status: 'stale', lastSeen: iso(HOUR) } },
        }),
        makeResource('nas03', {
          sourceStatus: { truenas: { status: 'error' } },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '19m' }] },
        }),
        makeResource('nas04', { sourceStatus: { truenas: { status: 'error' } } }),
      ] as Resource[],
      'truenas',
      () => true,
    );
    expect(describeStaleSourceItems(items.slice(0, 1), NOW, options)).toBe(
      'Last TrueNAS reading: nas01 2 hours ago.',
    );
    expect(describeStaleSourceItems(items.slice(0, 2), NOW, options)).toBe(
      'Last TrueNAS reading: nas01 2 hours ago and nas02 1 hour ago.',
    );
    expect(describeStaleSourceItems(items.slice(0, 3), NOW, options)).toBe(
      'Last TrueNAS reading: nas01 2 hours ago, nas02 1 hour ago and nas03 (no report for 19m).',
    );
    expect(describeStaleSourceItems(items, NOW, options)).toBe(
      'Last TrueNAS reading: nas01 2 hours ago, nas02 1 hour ago, nas03 (no report for 19m) and 1 more system.',
    );
    expect(describeStaleSourceItems(items.slice(3), NOW, options)).toBe(
      'Last TrueNAS reading: nas04 (no reading time reported).',
    );
  });

  it('counts other stale rows when no named item is stale, and is silent otherwise', () => {
    expect(describeStaleSourceItems([], NOW, { ...options, affectedCount: 2 })).toBe(
      'Affected: 2 alerts.',
    );
    expect(describeStaleSourceItems([], NOW, { ...options, affectedCount: 1 })).toBe(
      'Affected: 1 alert.',
    );
    expect(describeStaleSourceItems([], NOW, options)).toBeNull();
  });
});
