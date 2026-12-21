import { describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { observeServerDateHeader, resetServerClockOffset } from '@/utils/relativeTimeClock';
import {
  compareStaleSourceItems,
  describeStaleSourceItems,
  getSourceLastReadingMs,
  parseStaleReportedAgeMs,
  pickLongerReportedAge,
  resolveStaleSourceAge,
  summarizePartitionedStaleSourceItems,
  summarizeStaleSourceItems,
} from '../staleSourceSummary';

const NOW = Date.UTC(2026, 11, 4, 12, 0, 0);
const iso = (msAgo: number) => new Date(NOW - msAgo).toISOString();
const MINUTE = 60_000;
const HOUR = 3_600_000;
const DAY = 86_400_000;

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

  it('parses backend reported staleness ages and picks the longer age when merging rows', () => {
    expect(parseStaleReportedAgeMs('0m')).toBe(0);
    expect(parseStaleReportedAgeMs('11m')).toBe(11 * MINUTE);
    expect(parseStaleReportedAgeMs('2h')).toBe(2 * HOUR);
    expect(parseStaleReportedAgeMs('3d')).toBe(3 * DAY);
    expect(parseStaleReportedAgeMs('1h 30m')).toBe(90 * MINUTE);
    expect(parseStaleReportedAgeMs('45s')).toBe(45_000);
    expect(parseStaleReportedAgeMs('2w')).toBe(14 * DAY);
    for (const invalid of [null, undefined, '', '   ', 'unknown', '-5m', '11x']) {
      expect(parseStaleReportedAgeMs(invalid)).toBeNull();
    }

    expect(pickLongerReportedAge(null, '11m')).toBe('11m');
    expect(pickLongerReportedAge('11m', null)).toBe('11m');
    expect(pickLongerReportedAge('11m', '2h')).toBe('2h');
    expect(pickLongerReportedAge('2h', '11m')).toBe('2h');
    expect(pickLongerReportedAge('unknown', '15m')).toBe('15m');
  });

  it('ranks never-read sources first and interleaves reported ages with timestamps longest silence first', () => {
    const resources = [
      makeResource('fresh'),
      makeResource('pve-a', {
        sourceStatus: { truenas: { status: 'stale', lastSeen: iso(8 * MINUTE) } },
      }),
      makeResource('b-never', {
        sourceStatus: { truenas: { status: 'error', lastSeen: '0001-01-01T00:00:00Z' } },
      }),
      makeResource('pbs-archive', {
        sourceStatus: { truenas: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '11m' }] },
      }),
      makeResource('pve-z', {
        sourceStatus: { truenas: { status: 'stale', lastSeen: iso(18 * MINUTE) } },
      }),
      makeResource('pbs-offsite', {
        sourceStatus: { truenas: { status: 'stale', lastSeen: iso(42 * MINUTE) } },
      }),
      makeResource('a-never', { sourceStatus: { truenas: { status: 'error' } } }),
      makeResource('just-under-a-minute', {
        sourceStatus: { truenas: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' } },
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '0m' }] },
      }),
    ];
    const items = summarizeStaleSourceItems(resources, 'truenas', (r) => r.id !== 'fresh', NOW);
    expect(items.map((item) => item.id)).toEqual([
      'a-never',
      'b-never',
      'pbs-offsite',
      'pve-z',
      'pbs-archive',
      'pve-a',
      'just-under-a-minute',
    ]);
  });

  it('orders multiple reported-age-only items by longest silence rather than alphabetically', () => {
    const items = summarizeStaleSourceItems(
      [
        makeResource('alpha', {
          sourceStatus: { truenas: { status: 'stale' } },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '15m' }] },
        }),
        makeResource('zeta', {
          sourceStatus: { truenas: { status: 'stale' } },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '2h' }] },
        }),
        makeResource('mid', {
          sourceStatus: { truenas: { status: 'stale' } },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '45m' }] },
        }),
      ],
      'truenas',
      () => true,
      NOW,
    );
    expect(items.map((item) => item.id)).toEqual(['zeta', 'mid', 'alpha']);
  });

  it('names one, two or three items with never-read first and reported ages in duration order', () => {
    const items = summarizeStaleSourceItems(
      [
        makeResource('nas01', {
          sourceStatus: { truenas: { status: 'stale', lastSeen: iso(2 * HOUR) } },
        }),
        makeResource('nas02', {
          sourceStatus: { truenas: { status: 'stale', lastSeen: iso(10 * MINUTE) } },
        }),
        makeResource('nas03', {
          sourceStatus: { truenas: { status: 'error' } },
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '19m' }] },
        }),
        makeResource('nas04', { sourceStatus: { truenas: { status: 'error' } } }),
      ] as Resource[],
      'truenas',
      () => true,
      NOW,
    );
    expect(items.map((item) => item.id)).toEqual(['nas04', 'nas01', 'nas03', 'nas02']);
    expect(describeStaleSourceItems(items.slice(0, 1), NOW, options)).toBe(
      'Last TrueNAS reading: nas04 (no reading time reported).',
    );
    expect(describeStaleSourceItems(items.slice(0, 2), NOW, options)).toBe(
      'Last TrueNAS reading: nas04 (no reading time reported) and nas01 2 hours ago.',
    );
    expect(describeStaleSourceItems(items.slice(0, 3), NOW, options)).toBe(
      'Last TrueNAS reading: nas04 (no reading time reported), nas01 2 hours ago and nas03 (no report for 19m).',
    );
    expect(describeStaleSourceItems(items, NOW, options)).toBe(
      'Last TrueNAS reading: nas04 (no reading time reported), nas01 2 hours ago, nas03 (no report for 19m) and 1 more system.',
    );
  });

  it('re-orders unsorted or tick-drifted items consistently with displayed ages at render time', () => {
    const unsorted = [
      { id: 'pve-a', name: 'pve-a', lastReadingMs: NOW - 8 * MINUTE, reportedAge: null },
      { id: 'pbs-archive', name: 'pbs-archive', lastReadingMs: null, reportedAge: '11m' },
      { id: 'pve-z', name: 'pve-z', lastReadingMs: NOW - 18 * MINUTE, reportedAge: null },
      {
        id: 'pbs-offsite',
        name: 'pbs-offsite',
        lastReadingMs: NOW - 42 * MINUTE,
        reportedAge: null,
      },
    ];
    expect(
      describeStaleSourceItems(unsorted, NOW, {
        sourceLabel: 'backup source',
        moreNoun: ['more source', 'more sources'],
      }),
    ).toBe(
      'Last backup source reading: pbs-offsite 42 mins ago, pve-z 18 mins ago, pbs-archive (no report for 11m) and 1 more source.',
    );
    // Five minutes later, pve-a has ticked to 13 mins ago while pbs-archive still reports 11m.
    expect(
      describeStaleSourceItems(unsorted, NOW + 5 * MINUTE, {
        sourceLabel: 'backup source',
        moreNoun: ['more source', 'more sources'],
      }),
    ).toBe(
      'Last backup source reading: pbs-offsite 47 mins ago, pve-z 23 mins ago, pve-a 13 mins ago and 1 more source.',
    );
    expect(compareStaleSourceItems(unsorted[1], unsorted[0], NOW)).toBeLessThan(0);
    expect(compareStaleSourceItems(unsorted[1], unsorted[0], NOW + 5 * MINUTE)).toBeGreaterThan(0);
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

  it('resolves live compact silence ages while guarding Go zero-time and preserving longer reported ages', () => {
    expect(resolveStaleSourceAge(NOW - 25 * MINUTE, null, NOW)).toBe('25m');
    expect(resolveStaleSourceAge(NOW - 25 * MINUTE, null, NOW + MINUTE)).toBe('26m');
    expect(resolveStaleSourceAge(NOW - 12 * MINUTE, '12m', NOW)).toBe('12m');
    expect(resolveStaleSourceAge(NOW - 12 * MINUTE, '12m', NOW + MINUTE)).toBe('13m');
    // A shorter timestamp never under-reports a longer backend reportedAge until it catches up.
    expect(resolveStaleSourceAge(NOW - 5 * MINUTE, '12m', NOW)).toBe('12m');
    expect(resolveStaleSourceAge(NOW - 5 * MINUTE, '12m', NOW + 10 * MINUTE)).toBe('15m');
    // Sub-minute elapsed times never emit "just now"; Go zero-time / pre-2000 values fall back cleanly.
    expect(resolveStaleSourceAge(NOW - 20_000, null, NOW)).toBeNull();
    expect(resolveStaleSourceAge(NOW - 20_000, '12m', NOW)).toBe('12m');
    expect(resolveStaleSourceAge(Date.parse('0001-01-01T00:00:00Z'), null, NOW)).toBeNull();
    expect(resolveStaleSourceAge(Date.parse('0001-01-01T00:00:00Z'), '22m', NOW)).toBe('22m');
    expect(resolveStaleSourceAge(null, '  ', NOW)).toBeNull();
  });

  it('partitions collection errors from stale items and disambiguates cross-group namesakes', () => {
    const failed = {
      ...makeResource('ceph', {
        id: 'ceph-east',
        platformId: 'pve-east',
        sourceStatus: { proxmox: { status: 'error', lastSeen: iso(2 * HOUR) } },
      }),
    };
    const stale = {
      ...makeResource('ceph', {
        id: 'ceph-west',
        platformId: 'pve-west',
        sourceStatus: { proxmox: { status: 'stale', lastSeen: iso(30 * MINUTE) } },
      }),
    };
    const fresh = makeResource('ceph-ok', {
      sourceStatus: { proxmox: { status: 'online', lastSeen: iso(MINUTE) } },
    });

    const grouped = summarizePartitionedStaleSourceItems(
      [failed, stale, fresh],
      'proxmox',
      (resource) => {
        const status = resource.sourceStatus?.proxmox?.status;
        if (status === 'error') return 'collection-error';
        if (status === 'stale') return 'stale';
        return null;
      },
      (resource) => resource.platformId,
      NOW,
    );

    expect(grouped.collectionError.map((item) => item.name)).toEqual(['ceph (pve-east)']);
    expect(grouped.stale.map((item) => item.name)).toEqual(['ceph (pve-west)']);
  });

  it('does not borrow an unrelated impaired source telemetry_stale age into banner summaries', () => {
    const authFailedWithStaleAgent = makeResource('nas-auth-err', {
      sourceStatus: {
        truenas: {
          status: 'unauthorized',
          lastSeen: '0001-01-01T00:00:00Z',
          error: 'API key unauthorized',
        },
        agent: { status: 'stale', lastSeen: iso(43 * MINUTE) },
      },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '43m' }],
      },
    });

    const summarized = summarizeStaleSourceItems(
      [authFailedWithStaleAgent],
      'truenas',
      () => true,
      NOW,
    );
    expect(summarized).toEqual([
      {
        id: 'nas-auth-err',
        name: 'nas-auth-err',
        lastReadingMs: null,
        reportedAge: null,
      },
    ]);
    expect(describeStaleSourceItems(summarized, NOW, options)).toBe(
      'Last TrueNAS reading: nas-auth-err (no reading time reported).',
    );

    const partitioned = summarizePartitionedStaleSourceItems(
      [authFailedWithStaleAgent],
      'truenas',
      () => 'collection-error',
      undefined,
      NOW,
    );
    expect(partitioned.collectionError[0]?.reportedAge).toBeNull();
  });
});

it('keeps the oldest provider readings and exposes longer reported staleness until catch-up', () => {
  const items = ['North', 'West', 'South', 'East'].map((name, i) => ({
    id: name,
    name,
    lastReadingMs: NOW - [2, 20, 15, 10][i] * MINUTE,
    reportedAge: i === 0 ? '45m' : null,
  }));
  const options = { sourceLabel: 'vCenter', moreNoun: ['more source', 'more sources'] } as const;
  expect(describeStaleSourceItems(items, NOW, options)).toBe(
    'Last vCenter reading: West 20 mins ago, South 15 mins ago, East 10 mins ago and North 2 mins ago (reported stale age: 45m).',
  );
  expect(describeStaleSourceItems(items.slice(0, 1), NOW + 43 * MINUTE, options)).toBe(
    'Last vCenter reading: North 45 mins ago.',
  );
});

it('anchors default stale source age resolution and sorting to synced server time under browser clock skew', () => {
  const serverMs = Date.parse('2026-12-14T18:49:12.000Z');
  const skewedFastMs = serverMs + HOUR;
  vi.useFakeTimers({ now: skewedFastMs });

  try {
    observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
      requestStartedAtMs: skewedFastMs - 20,
      responseReceivedAtMs: skewedFastMs,
    });
    expect(resolveStaleSourceAge(serverMs - 25 * MINUTE, null)).toBe('25m');
    const timestamped = {
      id: 'ts',
      name: 'Alpha',
      lastReadingMs: serverMs - 20 * MINUTE,
      reportedAge: null,
    };
    const reported = {
      id: 'rep',
      name: 'Beta',
      lastReadingMs: null,
      reportedAge: '30m',
    };
    // 30m reported silence must sort ahead of 20m timestamped silence even on a +1h skewed clock.
    expect(compareStaleSourceItems(reported, timestamped)).toBeLessThan(0);
  } finally {
    resetServerClockOffset();
    vi.useRealTimers();
  }
});
