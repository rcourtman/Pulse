import { describe, expect, it } from 'vitest';
import { updatesFact } from '@/features/summary/updatesFact';
import type { Resource } from '@/types/resource';
import type { HostPackageUpdateStatus } from '@/types/api';
import {
  bucketFor,
  groupUpdates,
  matchesCoverage,
  matchesUpdate,
  nextStep,
  sectionFor,
  softwareUpdateRows,
  updateAction,
  updateCoverage,
  updatesHeadline,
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
      linked: { pending: 0, reported: 0, unknown: 0, excluded: 0 },
      machines: { pending: 1, reported: 0, unknown: 0, excluded: 2 },
      images: { pending: 0, reported: 0, unknown: 1, excluded: 1 },
      reboot: 0,
      security: 0,
    });
    expect(updatesHeadline(items)).toBe('1 machine has package updates. 1 couldn’t be checked.');
    expect(updatesHeadline([off, missing, local])).toBe('Pulse has no current update results.');
    const failed = row({
      type: 'app-container',
      docker: {
        updateStatus: { error: 'timeout', updateAvailable: false, lastChecked: checkedAt },
      },
    });
    expect(updatesHeadline([failed, image])).toBe(
      'Pulse has no current update results. 2 couldn’t be checked.',
    );
    expect(updatesHeadline([row({ agent: apt() }), local])).toBe(
      'No updates found in what Pulse could check.',
    );
    expect(items.filter((item) => matchesCoverage(item, { kind: 'images' }))).toEqual([
      image,
      local,
    ]);
    expect(
      items.filter((item) => matchesCoverage(item, { kind: 'machines', bucket: 'excluded' })),
    ).toEqual([off, missing]);
    expect(items.map(bucketFor)).toEqual([
      'excluded',
      'pending',
      'excluded',
      'unknown',
      'excluded',
    ]);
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
      ).toMatchObject({ state: 'pending' });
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
  it('withholds a zero from stale lists even with a recent refresh stamp', () => {
    const result = row({ agent: apt({ staleLists: true, rebootRequired: true }) });
    expect(result).toMatchObject({
      state: 'unknown',
      reboot: true,
      checks: [
        {
          count: 0,
          problem: 'Package lists are missing or over a month old',
          aptRefreshMarkerAt: undefined,
          metadataDetail: expect.stringContaining('refresh'),
        },
      ],
    });
    expect(nextStep(result)).toContain('apt-get update');
    expect(updateCoverage([result]).machines).toMatchObject({ reported: 0, unknown: 1 });
  });
  it('keeps a positive count and warns about stale lists despite a recent stamp', () => {
    const agent = apt({
      staleLists: true,
      pendingCount: 1,
      packages: [{ name: 'openssl', security: true }],
    });
    expect(row({ agent })).toMatchObject({
      state: 'pending',
      security: 1,
      checks: [
        {
          count: 1,
          problem: undefined,
          caveat: 'Package lists are missing or over a month old',
          aptRefreshMarkerAt: undefined,
        },
      ],
    });
  });
  it('counts machines and containers, even when several containers use the same image', () => {
    const container = (id: string) =>
      machine({
        id,
        type: 'app-container',
        docker: {
          image: 'web:stable',
          updateStatus: { updateAvailable: true, lastChecked: checkedAt },
        },
      });
    const containers = [container('blue'), container('green')];
    expect(updatesHeadline(softwareUpdateRows(containers, now))).toBe(
      '2 containers have image updates.',
    );
    const rows = softwareUpdateRows(
      [
        ...containers,
        machine({ id: 'app', agent: apt({ pendingCount: 7 }) }),
        machine({
          id: 'db',
          agent: apt({ pendingCount: 2, packages: [{ name: 'curl', security: true }] }),
        }),
        machine({ id: 'old', agent: apt({ pendingCount: 3, checkedAt: '2026-12-01T08:00:00Z' }) }),
      ],
      now,
    );
    expect(updatesHeadline(rows)).toBe(
      '2 machines have package updates, 1 with security fixes. 2 containers have image updates. 1 couldn’t be checked.',
    );
  });

  it('keeps a specific list problem ahead of the stale flag', () => {
    const agent = apt({
      staleLists: true,
      aptRefreshMarkerAt: undefined,
      aptMetadataIssue: 'lists-missing',
    });
    expect(row({ agent }).checks[0].problem).toBe('No local package lists found');
  });
  it('allows five minutes of clock skew but rejects a later check', () => {
    const report = (ahead: number) => {
      const time = new Date(now + ahead).toISOString();
      return row({ agent: apt({ checkedAt: time, aptRefreshMarkerAt: time }) });
    };
    expect(report(5 * 60_000).state).toBe('reported');
    expect(report(5 * 60_000 + 1).checks[0].problem).toBe('Check time is in the future');
  });
  it('drops an old all-clear, but keeps updates that old lists still show', () => {
    const marker = now - 2 * 24 * 60 * 60_000;
    const report = (pendingCount: number) =>
      machine({
        agent: apt({
          pendingCount,
          rebootRequired: true,
          aptRefreshMarkerAt: new Date(marker).toISOString(),
          packages: pendingCount ? [{ name: 'curl' }] : [],
        }),
      });
    const problem = 'APT list refresh over 2 days ago';
    expect(softwareUpdateRows([report(0)], now)[0].state).toBe('reported');
    expect(softwareUpdateRows([report(0)], now + 1)[0]).toMatchObject({
      state: 'unknown',
      reboot: true,
      checks: [{ count: 0, aptRefreshMarkerAt: marker, problem }],
    });
    expect(softwareUpdateRows([report(1)], now)[0].checks[0].caveat).toBeUndefined();
    expect(softwareUpdateRows([report(1)], now + 1)[0]).toMatchObject({
      state: 'pending',
      checks: [{ count: 1, caveat: problem, problem: undefined, packages: [{ name: 'curl' }] }],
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
      expect(row({ agent, proxmox })).toMatchObject({ state: 'pending' });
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
  it('counts a machine as waiting when either source found updates', () => {
    const proxmox = {
      pendingUpdatesStatus: 'checked',
      pendingUpdatesCheckedAt: checkedAt,
      pendingUpdates: 2,
    } as const;
    expect(row({ agent: apt(), proxmox })).toMatchObject({
      state: 'pending',
      checks: [{ count: 0 }, { count: 2 }],
    });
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

describe('Machines on the page', () => {
  const host = (fields: Partial<Resource['agent']>, rest: Partial<Resource> = {}) =>
    row({ agent: { agentId: 'one', ...fields }, ...rest });

  it('shows a guest and the agent inside it once', () => {
    const resources = [
      machine({
        id: 'vm',
        type: 'vm',
        name: 'web',
        parentName: 'pve1',
        proxmox: { sourceId: 'lab:pve1:101', vmid: 101 },
      }),
      machine({ id: 'agent', agent: { ...apt({ pendingCount: 2 }), linkedVmId: 'lab:pve1:101' } }),
    ];
    expect(softwareUpdateRows(resources, now)).toMatchObject([
      { id: 'agent', state: 'pending', guest: 'VM 101', parent: 'pve1' },
    ]);
    expect(softwareUpdateRows(resources.slice(0, 1), now)).toMatchObject([{ id: 'vm' }]);
  });

  it('keeps a newer LXC security report with its node, not the linked agent’s actions', () => {
    const linkedContainerId = 'lab-node-601';
    const guest = machine({
      type: 'system-container',
      id: 'ct',
      proxmox: {
        sourceId: linkedContainerId,
        vmid: 601,
        packageUpdates: apt({ pendingCount: 1, packages: [{ name: 'openssl', security: true }] })
          ?.packageUpdates,
      },
    });
    const agent = machine({
      id: 'agent',
      agent: {
        ...apt({
          checkedAt: new Date(now - 600000).toISOString(),
          aptRefreshMarkerAt: new Date(now - 700000).toISOString(),
        }),
        linkedContainerId,
      },
      capabilities: [{ name: 'install_os_updates' }] as Resource['capabilities'],
    });
    for (const other of [
      agent,
      { ...agent, status: 'offline' as const },
      { ...agent, agent: { linkedContainerId } },
      { ...agent, agent: { linkedContainerId, ...apt({ error: 'failed' }) } },
      { ...agent, agent: { linkedContainerId, ...apt() } },
      {
        ...agent,
        agent: {
          linkedContainerId,
          ...apt({ checkedAt: new Date(now).toISOString(), staleLists: true }),
        },
      },
    ]) {
      for (const pair of [
        [guest, other],
        [other, guest],
      ]) {
        const rows = softwareUpdateRows(pair, now);
        expect(rows).toMatchObject([
          { id: 'agent', state: 'pending', security: 1, checks: [{}, { fromNode: true }] },
        ]);
        const linked = rows[0].sources![0];
        expect(linked.resource).toBe(other);
        expect(nextStep(linked)).toBe(nextStep(softwareUpdateRows([other], now)[0]));
        expect(updateCoverage(rows).machines).toEqual({
          pending: 1,
          unknown: 0,
          reported: 0,
          excluded: 0,
        });
        if (linked.state === 'unknown') {
          const bucket = bucketFor(linked);
          expect(updatesHeadline(rows)).toBe(
            '1 machine has security updates.' +
              (bucket === 'unknown' ? ' 1 couldn’t be checked.' : ''),
          );
          expect(matchesCoverage(rows[0], { kind: 'machines', bucket })).toBe(true);
          expect(updateCoverage(rows).linked[bucket]).toBe(1);
          if (bucket === 'unknown')
            expect(updatesFact(rows)?.exceptions).toContainEqual({
              text: 'Couldn’t check: 1',
              tone: 'quiet',
            });
        }
        expect(groupUpdates(rows).get('packages')).toEqual(rows);
        expect(updateAction(rows[0])).toEqual(updateAction(softwareUpdateRows([other], now)[0]));
        expect(updateAction(rows[0])?.name).not.toBe('install_os_updates');
      }
    }
    const newer = {
      ...agent,
      agent: { linkedContainerId, ...apt({ checkedAt: new Date(now).toISOString() }) },
    };
    expect(softwareUpdateRows([guest, newer], now)).toMatchObject([
      { id: 'agent', state: 'pending', security: 1 },
    ]);
    for (const aptCheckState of ['disabled', 'disabled-after-upgrade', 'unsupported'] as const) {
      const off = { ...agent, agent: { linkedContainerId, aptCheckState } };
      const [paired] = softwareUpdateRows([guest, off], now);
      expect(paired.security).toBe(1);
      expect(paired.sources![0].checks[0].coverage).toBe(
        aptCheckState === 'unsupported' ? 'unsupported' : 'disabled',
      );
      expect(updateAction(paired)).toBeUndefined();
    }
    expect(softwareUpdateRows([guest, agent, { ...agent, id: 'peer' }], now)).toHaveLength(3);
    expect(softwareUpdateRows([guest, agent, { ...guest, id: 'peer' }], now)).toHaveLength(3);
  });

  it('preserves both package lists when only the older check reports security fixes', () => {
    const linkedContainerId = 'lab-node-601';
    for (const older of ['agent', 'node']) {
      const report = (name: string) =>
        apt({
          checkedAt: new Date(now - (name === older ? 120000 : 60000)).toISOString(),
          aptRefreshMarkerAt: new Date(now - 180000).toISOString(),
          pendingCount: name === older ? 1 : 2,
          packages: [{ name: name + 'pkg', security: name === older }],
        });
      const local = machine({
        id: 'agent',
        agent: { linkedContainerId, ...report('agent') },
        capabilities: [{ name: 'install_os_updates' }] as Resource['capabilities'],
      });
      const guest = machine({
        id: 'guest',
        type: 'system-container',
        proxmox: {
          sourceId: linkedContainerId,
          vmid: 601,
          packageUpdates: report('node')?.packageUpdates,
        },
      });
      for (const pair of [
        [local, guest],
        [guest, local],
      ]) {
        const rows = softwareUpdateRows(pair, now);
        expect(rows).toHaveLength(1);
        expect(updatesFact(rows)).toMatchObject({ tone: 'warning', text: '1 waiting' });
        expect(matchesCoverage(rows[0], 'security')).toBe(true);
        for (const pkg of ['agentpkg', 'nodepkg']) expect(matchesUpdate(rows[0], pkg)).toBe(true);
        expect(rows[0].sources!.map((source) => updateAction(source)?.name)).toEqual([
          'install_os_updates',
          undefined,
        ]);
      }
    }
  });

  it('reads an LXC container through the agent on its node', () => {
    const inside = (packageUpdates: Partial<HostPackageUpdateStatus>) =>
      row({
        type: 'system-container',
        proxmox: {
          vmid: 200,
          packageUpdates: {
            supported: true,
            manager: 'apt',
            pendingCount: 0,
            checkedAt,
            ...packageUpdates,
          },
        },
      });
    expect(
      inside({ pendingCount: 2, packages: [{ name: 'vim' }, { name: 'openssl', security: true }] }),
    ).toMatchObject({
      state: 'pending',
      security: 1,
      checks: [{ fromNode: true, packages: [{ name: 'openssl' }, { name: 'vim' }] }],
    });
    expect(inside({}).state).toBe('reported');
    expect(inside({ staleLists: true })).toMatchObject({
      state: 'unknown',
      checks: [{ problem: 'Package lists are missing or over a month old' }],
    });
    expect(inside({ error: 'failed' }).state).toBe('unknown');
    const skipped = inside({
      error: 'package update inspection needs the pulse-agent system service',
    });
    expect(sectionFor(skipped)).toBe('verify');
    expect(nextStep(skipped)).toContain('pulse-agent.service');
    expect(skipped.checks[0].problem).toBe('The node’s agent can’t check its containers');
    expect(skipped.checks[0].inspectionDetail).toContain('pulse-agent.service');
  });

  it('never calls a machine with unfinished packages up to date, or offers an install', () => {
    const broken = (pendingCount: number, extra: Partial<Resource> = {}) =>
      row({
        ...extra,
        agent: {
          commandsEnabled: true,
          aptCheckState: 'enabled',
          packageUpdates: {
            supported: true,
            manager: 'apt',
            pendingCount,
            checkedAt,
            aptRefreshMarkerAt: checkedAt,
            needsRepair: true,
          },
        },
        capabilities: [{ name: 'install_os_updates' }] as Resource['capabilities'],
      });
    const none = broken(0);
    expect(sectionFor(none)).toBe('verify');
    expect(none.checks[0]).toMatchObject({
      problem: 'Package manager needs repair',
      count: undefined,
    });
    expect(updateAction(none)).toBeUndefined();
    const some = broken(3);
    expect(some.state).toBe('unknown');
    expect(updateAction(some)).toBeUndefined();
    const proxmox = {
      pendingUpdatesStatus: 'checked',
      pendingUpdatesCheckedAt: checkedAt,
      pendingUpdates: 0,
    } as Resource['proxmox'];
    expect(broken(0, { proxmox }).state).toBe('unknown');
  });

  it('leaves systems without APT out of the machines to check', () => {
    for (const osName of ['VMware ESXi', 'TrueNAS SCALE', 'Fedora Linux', 'Arch Linux', 'macOS']) {
      expect(sectionFor(host({ osName }))).toBe('unsupported');
    }
    expect(sectionFor(row({ platformType: 'vmware-vsphere' }))).toBe('unsupported');
    for (const osName of ['Debian GNU/Linux', 'Ubuntu', 'Linux Mint', 'Raspbian GNU/Linux']) {
      expect(sectionFor(host({ osName, architecture: 'aarch64' }))).toBe('missingPackages');
    }
    expect(bucketFor(host({ aptCheckState: 'enabled' }))).toBe('unknown');
  });

  it('respects a machine that is off, whatever access Proxmox gave', () => {
    const proxmox = {
      pendingUpdatesStatus: 'unavailable',
      pendingUpdatesReason: 'permission_denied',
    } as const;
    expect(sectionFor(host({ aptCheckState: 'disabled' }, { proxmox }))).toBe('disabled');
  });

  it('keeps a known new image when its container stops', () => {
    const image = (fields: Partial<Resource>) =>
      row({
        type: 'app-container',
        docker: { updateStatus: { updateAvailable: true, lastChecked: checkedAt } },
        ...fields,
      });
    expect(image({ status: 'offline' }).state).toBe('pending');
  });
});

describe('Installing by hand', () => {
  const waiting = { ...apt({ pendingCount: 2 }), commandsEnabled: true };
  const offer = (name: string) => [{ name }] as Resource['capabilities'];

  it('offers what the server offers', () => {
    expect(
      updateAction(row({ agent: waiting, capabilities: offer('install_os_updates') })),
    ).toEqual({ name: 'install_os_updates' });
    expect(
      updateAction(
        row({ agent: { ...waiting, ...apt() }, capabilities: offer('check_os_updates') }),
      ),
    ).toEqual({ name: 'check_os_updates' });
    expect(updateAction(row({ agent: waiting }))).toBeUndefined();
  });

  it('gives the server’s reason, or says how to allow it', () => {
    const reason = 'The Pulse agent on this machine is not connected.';
    expect(
      updateAction(
        row({
          agent: waiting,
          capabilities: offer('install_os_updates'),
          actionReadiness: [
            { name: 'install_os_updates', available: false, reason },
          ] as Resource['actionReadiness'],
        }),
      ),
    ).toEqual({ unavailable: reason });
    expect(updateAction(row({ agent: { ...waiting, commandsEnabled: false } }))).toMatchObject({
      needsCommands: true,
    });
  });

  it('never offers an install where it doesn’t belong', () => {
    const capabilities = offer('install_os_updates');
    expect(updateAction(row({ agent: waiting, capabilities, proxmox: {} }))).toEqual({
      unavailable: expect.stringContaining('in Proxmox'),
    });
    const guest = { ...waiting, linkedVmId: 'lab:pve1:101' };
    expect(updateAction(row({ agent: guest, capabilities, proxmox: {} }))).toEqual({
      name: 'install_os_updates',
    });
    expect(updateAction(row({ agent: guest, capabilities, proxmox: {}, pbs: {} }))).toEqual({
      unavailable: expect.stringContaining('in Proxmox'),
    });
    expect(updateAction(row({ agent: waiting, capabilities, status: 'offline' }))).toBeUndefined();
    expect(
      updateAction(row({ agent: { ...waiting, aptCheckState: 'disabled' }, capabilities })),
    ).toBeUndefined();
  });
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
    expect(row({ agent: { ...agent, aptCheckState: 'disabled' } }).checks[0].coverage).toBe(
      'disabled',
    );
    expect(row({ agent: { ...agent, aptCheckState: undefined } }).checks[0].problem).toBe(
      'Package check failed',
    );
  });
});
