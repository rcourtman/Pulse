import { describe, expect, it } from 'vitest';
import type { Resource } from '@/types/resource';
import type { HostPackageUpdateStatus } from '@/types/api';
import { getFeatureStage } from '@/utils/featureReleases';
import {
  bucketFor,
  groupUpdates,
  matchesCoverage,
  matchesUpdate,
  sectionFor,
  softwareUpdateRows,
  updateCoverage,
} from './model';

const checkedAt = '2026-12-15T08:00:00Z';
const now = Date.parse(checkedAt) + 60000;
function machine(fields: Partial<Resource> = {}): Resource {
  return {
    id: 'a',
    type: 'agent',
    name: 'host',
    displayName: 'Server',
    platformId: 'local',
    platformType: 'generic',
    sourceType: 'agent',
    status: 'online',
    lastSeen: now,
    ...fields,
  };
}
function apt(fields: Partial<HostPackageUpdateStatus> = {}): Resource['agent'] {
  return {
    packageUpdates: {
      supported: true,
      manager: 'apt',
      pendingCount: 0,
      checkedAt,
      aptRefreshMarkerAt: checkedAt,
      ...fields,
    },
  };
}
const row = (fields: Partial<Resource>) => softwareUpdateRows([machine(fields)], now)[0];

describe('Software update evidence', () => {
  it('separates absent reports from opt-outs and keeps hybrid machines in one group', () => {
    const disabled = { aptCheckState: 'disabled' } as const;
    const off = row({ agent: disabled });
    const partial = row({
      agent: disabled,
      proxmox: {
        pendingUpdatesStatus: 'checked',
        pendingUpdatesCheckedAt: checkedAt,
        pendingUpdates: 3,
      },
    });
    const missing = row({ type: 'vm', proxmox: { vmid: 213 }, parentName: 'Tower' });
    const image = row({ type: 'app-container', docker: { image: 'db:stable' } });
    const local = row({
      type: 'app-container',
      docker: {
        updateStatus: { error: 'local image', updateAvailable: false, lastChecked: checkedAt },
      },
    });
    const items = [off, partial, missing, image, local];
    expect(updateCoverage(items)).toEqual({
      machines: { pending: 1, reported: 0, unknown: 1, excluded: 1 },
      images: { pending: 0, reported: 0, unknown: 1, excluded: 1 },
      reboot: 0,
    });
    expect(items.filter((item) => matchesCoverage(item, { kind: 'images' }))).toEqual([
      image,
      local,
    ]);
    expect(
      items.filter((item) => matchesCoverage(item, { kind: 'machines', bucket: 'unknown' })),
    ).toEqual([missing]);
    expect(items.map(bucketFor)).toEqual(['excluded', 'pending', 'unknown', 'unknown', 'excluded']);
    expect(items.map(sectionFor)).toEqual([
      'disabled',
      'packages',
      'missingPackages',
      'missingImages',
      'local',
    ]);
    expect(Array.from(groupUpdates(items).values()).flat()).toEqual(items);
    expect(matchesUpdate(missing, 'vm 213')).toBeTruthy();
    expect(matchesUpdate(missing, 'tower')).toBeTruthy();
    expect(matchesUpdate(image, 'stable')).toBeTruthy();
  });

  it('stays in development', () => expect(getFeatureStage('softwareUpdates')).toBe('build'));
  it.each([
    ['lists-missing', 'No local package lists found'],
    ['refresh-unknown', 'Package lists found, refresh time unknown'],
    ['unverifiable', 'Unable to verify package lists'],
    ['incomplete', 'Package list check incomplete'],
  ] as const)(
    'keeps %s historical without overriding other evidence',
    (aptMetadataIssue, problem) => {
      const agent = apt({ aptRefreshMarkerAt: undefined, aptMetadataIssue, rebootRequired: true });
      expect(row({ agent })).toMatchObject({
        state: 'unknown',
        reboot: true,
        checks: [{ problem, count: 0, metadataDetail: expect.any(String) }],
      });
      expect(row({ agent: { ...agent, stale: true } }).checks[0].problem).toBe(
        'Agent stopped reporting',
      );
      expect(row({ agent: { ...agent, aptCheckState: 'disabled' } }).checks[0].problem).toMatch(
        /off/,
      );
      expect(row({ agent: apt({ aptMetadataIssue }) }).checks[0].problem).toBe(
        'APT list refresh unknown',
      );
      expect(
        row({
          agent,
          proxmox: {
            pendingUpdatesStatus: 'checked',
            pendingUpdates: 2,
            pendingUpdatesCheckedAt: checkedAt,
          },
        }),
      ).toMatchObject({ state: 'pending', conflict: false });
    },
  );
  it('distinguishes checked zero from a missing report', () => {
    expect(row({ agent: apt() }).state).toBe('reported');
    expect(row({}).state).toBe('unknown');
    expect(
      row({ proxmox: { pendingUpdatesStatus: 'checked', pendingUpdatesCheckedAt: checkedAt } })
        .state,
    ).toBe('reported');
  });
  it.each([
    { supported: false },
    { error: 'inspection failed' },
    { checkedAt: undefined },
    { checkedAt: '0001-01-01T00:00:00Z' },
    { checkedAt: '2026-12-13T08:00:00Z' },
    { checkedAt: '2026-12-20T08:00:00Z' },
    { pendingCount: -1 },
    { pendingCount: 0.5 },
    { pendingCount: 0, packages: [{ name: 'openssl' }] },
  ])('does not clear a machine from invalid evidence %j', (fields) => {
    expect(row({ agent: apt(fields) }).state).toBe('unknown');
  });
  it.each([
    undefined,
    '',
    'unknown',
    '0001-01-01T00:00:00Z',
    '2026-12-15T08:00:30Z',
    '2026-12-20T08:00:00Z',
  ])(
    'withholds an all-clear for missing or impossible APT refresh evidence %s',
    (aptRefreshMarkerAt) => {
      expect(row({ agent: apt({ aptRefreshMarkerAt }) })).toMatchObject({
        state: 'unknown',
        checks: [{ count: 0, problem: 'APT list refresh unknown', aptRefreshMarkerAt: undefined }],
      });
    },
  );
  it('ages the refresh independently of the check and keeps the old observation inspectable', () => {
    const marker = now - 24 * 60 * 60_000;
    const resource = machine({
      agent: apt({
        pendingCount: 1,
        rebootRequired: true,
        aptRefreshMarkerAt: new Date(marker).toISOString(),
        packages: [{ name: 'curl' }],
      }),
    });
    expect(softwareUpdateRows([resource], now)[0].state).toBe('pending');
    expect(softwareUpdateRows([resource], now + 1)[0]).toMatchObject({
      state: 'unknown',
      reboot: true,
      checks: [
        {
          count: 1,
          aptRefreshMarkerAt: marker,
          problem: 'APT list refresh over 24 hours ago',
          packages: [{ name: 'curl' }],
        },
      ],
    });
  });
  it('keeps independent Proxmox evidence when the agent is stale or the list age is unknown', () => {
    const proxmox = {
      pendingUpdatesStatus: 'checked',
      pendingUpdatesCheckedAt: checkedAt,
      pendingUpdates: 4,
    } as const;
    for (const agent of [{ ...apt(), stale: true }, apt({ aptRefreshMarkerAt: undefined })]) {
      expect(row({ agent }).state).toBe('unknown');
      expect(row({ agent, proxmox })).toMatchObject({ state: 'pending', conflict: false });
    }
  });
  it('does not let refresh evidence override opt-out, failure or an expired check', () => {
    expect(row({ agent: { ...apt(), aptCheckState: 'disabled' } }).checks[0]).toEqual({
      source: 'APT',
      coverage: 'disabled',
      problem: 'APT checks are off on this machine',
    });
    expect(row({ agent: apt({ error: 'failed' }) }).checks[0].problem).toBe('Package check failed');
    expect(row({ agent: apt({ checkedAt: '2026-12-01T08:00:00Z' }) }).checks[0].problem).toBe(
      'Last check was over a day ago',
    );
  });

  it('retains a bounded package list independently of the total', () => {
    const packages = [{ name: 'openssl', installedVersion: '1', availableVersion: '2' }];
    expect(
      row({ agent: apt({ pendingCount: 250, rebootRequired: true, packages }) }),
    ).toMatchObject({
      state: 'pending',
      reboot: true,
      checks: [{ count: 250, packages }],
    });
  });
  it('reports conflicting checks without summing or silently picking a source', () => {
    const proxmox = {
      pendingUpdatesStatus: 'checked',
      pendingUpdatesCheckedAt: checkedAt,
      pendingUpdates: 2,
    } as const;
    expect(row({ agent: apt(), proxmox })).toMatchObject({ state: 'unknown', conflict: true });
    expect(row({ agent: apt({ pendingCount: 2 }), proxmox }).state).toBe('pending');
    expect(row({ agent: apt({ error: 'failed' }), proxmox }).state).toBe('pending');
    expect(row({ proxmox: { ...proxmox, pendingUpdatesStatus: 'stale' } }).state).toBe('unknown');
  });
  it('does not attribute a reboot to an offline or ambiguous machine', () => {
    const agent = apt({ pendingCount: 1, rebootRequired: true });
    for (const fields of [
      { status: 'offline' as const, agent },
      { agent: { ...agent, identityConflict: { hostnames: ['x', 'y'] } } },
    ]) {
      expect(row(fields)).toMatchObject({ state: 'unknown', reboot: false });
    }
  });
  it('checks each workload once and ignores summaries and unrelated resources', () => {
    const rows = softwareUpdateRows(
      [
        machine({ type: 'docker-host', docker: { updatesAvailableCount: 1 } }),
        machine({
          type: 'app-container',
          id: 'web',
          docker: {
            image: 'web:1',
            updateStatus: { updateAvailable: true, lastChecked: checkedAt },
          },
        }),
        machine({ type: 'storage', id: 'store' }),
      ],
      now,
    );
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatchObject({ id: 'web', state: 'pending', checks: [{ image: 'web:1' }] });
  });
  it('requires the local digest before counting a negative image report as unchanged', () => {
    const result = (currentDigest?: string) =>
      row({
        type: 'app-container',
        docker: { updateStatus: { updateAvailable: false, lastChecked: checkedAt, currentDigest } },
      });
    for (const digest of [undefined, '', '   ']) {
      const legacy = result(digest);
      expect(legacy.checks[0].problem).toBe('Installed image digest unavailable');
      expect(legacy.checks[0].count).toBeUndefined();
      expect(sectionFor(legacy)).toBe('verify');
      expect(updateCoverage([legacy, result('sha256:current')]).images).toMatchObject({
        reported: 1,
        unknown: 1,
      });
    }
  });

  it.each(['digest-pinned image', 'local image', 'registry failed'])(
    'keeps %s separate from current',
    (error) => {
      expect(
        row({
          type: 'app-container',
          docker: { updateStatus: { error, updateAvailable: false, lastChecked: checkedAt } },
        }).state,
      ).toBe('unknown');
    },
  );
});

describe('APT inspection failures', () => {
  it.each([
    ['tmp-read-only', 'APT temporary folder is read-only', 'PrivateTmp=true'],
    ['tmp-denied', 'APT can’t write to /tmp', 'service account'],
    ['tmp-full', 'No space for APT temporary files', 'free space'],
    ['timeout', 'Package check timed out', 'next scheduled check'],
    ['output-limit', 'APT output exceeded the check limit', 'incomplete result'],
  ] as const)('explains %s without using an incomplete inventory', (issue, problem, hint) => {
    const agent = {
      ...apt({
        error: 'package update inspection failed',
        aptInspectionIssue: issue,
        rebootRequired: true,
        packages: [{ name: 'partial', installedVersion: '1', availableVersion: '2' }],
      }),
      aptCheckState: 'enabled' as const,
    };
    const failed = row({ agent });
    expect(failed.state).toBe('unknown');
    expect(failed.checks[0].problem).toBe(problem);
    expect(failed.checks[0].inspectionDetail).toContain(hint);
    expect(failed.checks[0].count).toBeUndefined();
    expect(failed.checks[0].packages).toBeUndefined();
    expect(failed.reboot).toBe(false);
    const hybrid = row({
      agent,
      proxmox: {
        pendingUpdates: 2,
        pendingUpdatesStatus: 'checked',
        pendingUpdatesCheckedAt: checkedAt,
      },
    });
    expect(hybrid.state).toBe('pending');
    expect(hybrid.conflict).toBe(false);
    expect(row({ agent: { ...agent, aptCheckState: 'disabled' } }).checks[0].coverage).toBe(
      'disabled',
    );
    expect(row({ agent: { ...agent, aptCheckState: undefined } }).checks[0].problem).toBe(
      'Package check failed',
    );
  });
});
