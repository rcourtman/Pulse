import { describe, expect, it } from 'vitest';
import { buildInfrastructureMapModel } from '@/features/infrastructureMap/infrastructureMapModel';
import { plainWords } from '../plainWords';
import type { UnifiedFinding } from '@/stores/aiIntelligence';
import type { PatrolRoundResource, PatrolRounds } from '@/api/patrol';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import {
  buildSummaryModel,
  describeAlertDelivery,
  summaryHeadline,
  withoutSubject,
} from '../summaryModel';

const NOW = Date.parse('2026-12-23T00:00:00Z');

const resource = (partial: Partial<Resource> & Pick<Resource, 'id' | 'type' | 'name'>): Resource =>
  ({
    displayName: partial.name,
    platformId: partial.id,
    platformType: 'proxmox-pve',
    sourceType: 'api',
    status: 'online',
    lastSeen: NOW - 5_000,
    health: { verdict: 'ok', reasons: [] },
    ...partial,
  }) as Resource;

const alert = (partial: Partial<Alert> & Pick<Alert, 'id' | 'resourceId'>): Alert =>
  ({
    type: 'cpu',
    level: 'warning',
    resourceName: partial.resourceId,
    node: '',
    instance: '',
    message: `${partial.resourceId} is busy`,
    value: 0,
    threshold: 0,
    startTime: '2026-12-22T23:00:00Z',
    acknowledged: false,
    ...partial,
  }) as Alert;

const finding = (partial: Partial<UnifiedFinding> & Pick<UnifiedFinding, 'id'>): UnifiedFinding =>
  ({
    source: 'ai-patrol',
    resourceId: 'vm-1',
    resourceName: 'mail',
    resourceType: 'vm',
    category: 'backup',
    severity: 'warning',
    title: 'Backups have stopped',
    description: '',
    detectedAt: '2026-12-22T20:00:00Z',
    status: 'active',
    ...partial,
  }) as UnifiedFinding;

const estate = (): Resource[] => [
  resource({
    id: 'node-1',
    type: 'agent',
    name: 'pve-1',
    cpu: { current: 12 },
    memory: { current: 50 },
    disk: { current: 40 },
  }),
  resource({
    id: 'vm-1',
    type: 'vm',
    name: 'mail',
    parentId: 'node-1',
    cpu: { current: 3 },
    memory: { current: 60 },
    disk: { current: 20 },
  }),
  resource({
    id: 'vm-2',
    type: 'vm',
    name: 'spare',
    parentId: 'node-1',
    status: 'offline',
    health: { verdict: 'off', reasons: [] },
  }),
];

/** Where something is only gets said when there is more than one place to be. */
const twoHosts = (): Resource[] => [
  ...estate(),
  resource({ id: 'node-2', type: 'agent', name: 'pve-2' }),
];

const build = (
  resources: Resource[],
  extra: {
    alerts?: Alert[];
    findings?: UnifiedFinding[];
    rounds?: PatrolRounds;
    pendingActions?: number;
  } = {},
) => {
  const alerts = extra.alerts ?? [];
  return buildSummaryModel({
    resources,
    map: buildInfrastructureMapModel(resources, {
      nowMs: NOW,
      activeAlerts: Object.fromEntries(alerts.map((item) => [item.id, item])),
    }),
    alerts,
    findings: extra.findings ?? [],
    rounds: extra.rounds ?? null,
    pendingActions: extra.pendingActions ?? 0,
    nowMs: NOW,
  });
};

/** What Patrol's checks found: one thing per entry, with a check and what it says. */
const round = (
  found: Record<string, Array<[check: string, summary: string, accepted?: boolean]>>,
  extra: Record<string, Partial<PatrolRoundResource>> = {},
): PatrolRounds => ({
  enabled: true,
  completed_at: '2026-12-22T23:57:00Z',
  total: 42,
  attention: Object.keys(found).length,
  checks: [],
  resources: Object.entries(found).map(([id, issues]) => ({
    resource_id: id,
    name: { 'node-1': 'pve-1', 'vm-1': 'mail', 'vm-2': 'spare' }[id] ?? id,
    type: 'vm',
    state: 'attention',
    issues: issues.map(([check, summary, accepted]) => ({
      id: check,
      state: 'attention',
      summary,
      accepted,
    })),
    ...extra[id],
  })),
});

const OLD_SYSTEM = 'Debian 10 no longer gets free security fixes.';

describe("Patrol's upkeep", () => {
  it('keeps a failed backup out of routine maintenance without inventing an alert', () => {
    const model = build(estate(), {
      rounds: round({
        'vm-1': [['backup', 'Its last backup failed.']],
        'vm-2': [['backup', 'Its last backup is 35 days old.', true]],
      }),
    });
    expect(model.needs).toEqual([]);
    expect(model.upkeep).toEqual([]);
    expect(model.backupReview?.things.map((item) => item.id)).toEqual(['vm-1']);
    expect(summaryHeadline(model)).toBe('Backups need attention');
    expect(summaryHeadline(model, 'pending')).toBe('Reading your alerts...');
    expect(summaryHeadline(model, 'unavailable')).toBe('Pulse could not read your alerts');
  });

  it('distinguishes the last report from the start of an outage', () => {
    for (const lastSeen of [NOW - 60_000, 0, NOW + 60_000]) {
      const offline = resource({
        ...estate()[0],
        status: 'offline',
        lastSeen,
        health: { verdict: 'critical', reasons: [{ code: 'offline' }] },
      });
      const model = build([offline, ...twoHosts().slice(1)]);
      const expected = lastSeen === NOW - 60_000 ? lastSeen : undefined;
      expect(model.hosts.find((host) => host.id === offline.id)?.lastSeenMs).toBe(expected);
      expect(model.needs[0].lastSeenMs).toBe(expected);
      expect(model.needs[0].sinceMs).toBeUndefined();
    }
  });

  it('goes below what is broken, one line for each kind of job', () => {
    const model = build(twoHosts(), {
      alerts: [alert({ id: 'a', resourceId: 'node-1' })],
      rounds: round({
        'vm-1': [
          ['os_support', OLD_SYSTEM],
          ['restart', 'It needs a restart.'],
        ],
        'vm-2': [['os_support', OLD_SYSTEM]],
      }),
    });
    expect(model.needs.map((need) => need.id)).toEqual(['node-1']);
    expect(summaryHeadline(model)).toBe('1 warning');
    expect(model.upkeep.map((job) => [job.id, job.things.map((thing) => thing.name)])).toEqual([
      ['os_support', ['mail', 'spare']],
      ['restart', ['mail']],
    ]);
    expect(model.upkeep[0].text).toBe('2 systems no longer get free security fixes');
    expect(model.upkeep[0].things[0]).toMatchObject({
      where: 'pve-1',
      text: 'Debian 10 no longer gets free security fixes',
      href: expect.stringContaining('resource=vm-1'),
    });
    expect(model.patrol).toEqual({ checked: 42, atMs: Date.parse('2026-12-22T23:57:00Z') });
  });

  it('never raises the alarm, and never claims there is nothing either', () => {
    const model = build(estate(), { rounds: round({ 'vm-1': [['os_support', OLD_SYSTEM]] }) });
    expect(model.needs).toEqual([]);
    expect(summaryHeadline(model)).toBe('Nothing urgent needs you');
    const [host] = model.hosts;
    expect(host.guests.find((guest) => guest.id === 'vm-1')?.tone).toBe('ok');
  });

  it('leaves out what somebody called fine, and the agent inside a guest it already names', () => {
    const model = build(estate(), {
      rounds: round(
        {
          'vm-1': [['os_support', OLD_SYSTEM]],
          'vm-2': [['os_support', OLD_SYSTEM, true]],
          agent: [['os_support', OLD_SYSTEM]],
        },
        { agent: { name: 'mail', repeats: true } },
      ),
    });
    expect(model.upkeep.map((job) => job.things.map((thing) => thing.id))).toEqual([['vm-1']]);
  });

  it('says a problem once, whoever noticed it', () => {
    const rounds = round({
      'node-1': [['running', "Pulse can't reach it."]],
      'vm-1': [
        ['disk', '96% full.'],
        ['backup', 'The last backup is 40 days old.'],
      ],
      'vm-2': [['running', 'It keeps restarting.']],
    });
    const model = build(estate(), {
      alerts: [
        alert({ id: 'a-node', resourceId: 'node-1', type: 'offline', level: 'critical' }),
        alert({ id: 'a-disk', resourceId: 'vm-1', type: 'disk', acknowledged: true }),
      ],
      findings: [finding({ id: 'f', resourceId: 'vm-1', category: 'backup' })],
      rounds,
    });
    // The guest on the unreachable host is that same fault.
    expect(model.needs.map((need) => [need.id, need.others])).toEqual([
      ['node-1', []],
      ['vm-1', []],
    ]);
    expect(model.upkeep).toEqual([]);
  });

  it('lists something broken that nothing else mentions, among what is broken', () => {
    const model = build(estate(), {
      // Being busy does not say that the disk is nearly full, and a waiting
      // update does not say that the container is down.
      alerts: [
        alert({ id: 'a', resourceId: 'vm-1', type: 'cpu' }),
        alert({ id: 'b', resourceId: 'vm-2', type: 'docker-container-update', acknowledged: true }),
      ],
      rounds: round({
        'vm-1': [['disk', 'At this rate it is full in 4 days.']],
        'vm-2': [['running', 'It keeps restarting.']],
      }),
    });
    expect(model.upkeep).toEqual([]);
    expect(model.needs.map((need) => [need.id, need.tone, need.text, need.others])).toEqual([
      ['vm-2', 'warning', 'Keeps restarting', []],
      // What it costs to leave leads, whichever was noticed first.
      ['vm-1', 'warning', 'At this rate it is full in 4 days', ['Busy']],
    ]);
  });

  it('lists a backup that failed among what is broken, and an old one with the backups', () => {
    const text = 'Its last backup failed. The last good one is 3 days old.';
    const build2 = (failed: boolean) =>
      build(estate(), {
        rounds: round(
          { 'vm-1': [], 'vm-2': [['backup', 'Its last backup is 40 days old.']] },
          { 'vm-1': { issues: [{ id: 'backup', state: 'attention', summary: text, failed }] } },
        ),
      });
    const model = build2(true);
    expect(model.needs.map((need) => [need.id, need.tone, need.text])).toEqual([
      ['vm-1', 'warning', 'Its last backup failed. The last good one is 3 days old'],
    ]);
    expect(model.upkeep).toEqual([]);
    expect(model.backupReview?.things.map((thing) => thing.id)).toEqual(['vm-2']);
    // A server that doesn't say which failed keeps them together, as before.
    const older = build2(false);
    expect(older.needs).toEqual([]);
    expect(older.backupReview?.things.map((thing) => thing.id).sort()).toEqual(['vm-1', 'vm-2']);
  });

  it('takes an alert somebody asked for as word of the same problem', () => {
    const rounds = round({
      'node-1': [['running', "Pulse can't reach it."]],
      'vm-1': [['disk', '96% full.']],
    });
    const asked = (disk: string) =>
      build(estate(), {
        alerts: [
          alert({ id: 'a', resourceId: 'node-1', type: 'requested-down', level: 'critical' }),
          alert({ id: 'b', resourceId: 'vm-1', type: disk }),
        ],
        rounds,
      }).needs.map((need) => [need.id, need.others]);
    expect(asked('requested-disk')).toEqual([
      ['node-1', []],
      ['vm-1', []],
    ]);
    expect(asked('requested-disk-forecast')).toEqual(asked('requested-disk'));
    // Memory, or an app in it, says nothing about the disk.
    for (const [other, second] of [
      ['requested-memory', 'Busy'],
      ['requested-app', '96% full'],
    ]) {
      expect(asked(other)).toEqual([
        ['node-1', []],
        ['vm-1', [second]],
      ]);
    }
  });

  it('says when Patrol cannot keep something updated as asked', () => {
    const model = build(estate(), {
      rounds: round({
        'vm-1': [['automatic_updates', "Patrol can't keep it updated. Its agent is off."]],
      }),
    });
    expect(model.needs).toEqual([]);
    expect(model.upkeep).toEqual([
      expect.objectContaining({
        id: 'automatic_updates',
        things: [expect.objectContaining({ id: 'vm-1', name: 'mail' })],
      }),
    ]);
  });

  it('puts a waiting image update there too, though an alert announces it', () => {
    const update = (id: string, resourceId: string, extra: Partial<Alert> = {}) =>
      alert({
        id,
        resourceId,
        resourceName: { 'vm-1': 'mail', 'vm-2': 'spare' }[resourceId],
        type: 'docker-container-update',
        message: 'Image update available for 28 hours',
        ...extra,
      });
    const waiting = build(estate(), { alerts: [update('a', 'vm-2'), update('b', 'vm-1')] });
    expect(waiting.needs).toEqual([]);
    expect(summaryHeadline(waiting)).toBe('Nothing urgent needs you');
    expect(waiting.upkeep).toEqual([
      {
        id: 'image_update',
        text: '2 containers have a newer image waiting',
        things: [
          expect.objectContaining({ id: 'vm-1', name: 'mail' }),
          expect.objectContaining({ id: 'vm-2', name: 'spare' }),
        ],
      },
    ]);

    // Somebody who raised it to critical, or put it aside, is taken at their word.
    const raised = build(estate(), { alerts: [update('a', 'vm-1', { level: 'critical' })] });
    expect(raised.needs.map((need) => [need.id, need.tone])).toEqual([['vm-1', 'critical']]);
    expect(raised.upkeep).toEqual([]);
    const aside = build(estate(), { alerts: [update('a', 'vm-1', { acknowledged: true })] });
    expect([aside.needs, aside.upkeep]).toEqual([[], []]);
  });

  it('says nothing about checks that are off or have not run', () => {
    const rounds = { ...round({}), enabled: false, completed_at: undefined, total: 0 };
    expect(build(estate(), { rounds }).patrol).toBeUndefined();
    expect(summaryHeadline(build(estate(), { rounds }))).toBe('Nothing needs you');
  });
});

describe('buildSummaryModel', () => {
  it('says nothing needs you, and still lists every host with what runs on it', () => {
    const model = build(estate());
    expect(summaryHeadline(model)).toBe('Nothing needs you');
    const [host] = model.hosts;
    expect(host).toMatchObject({
      name: 'pve-1',
      platform: 'Proxmox',
      tone: 'ok',
      troubled: 0,
      cpu: 12,
      memory: 50,
      disk: 40,
    });
    expect(host.contents).toBe('2 guests, 1 off');
    expect(host.guests.map((guest) => [guest.name, guest.tone])).toEqual([
      ['mail', 'ok'],
      ['spare', 'off'],
    ]);
    // A stopped guest has no readings to show.
    expect(host.guests[1].cpu).toBeUndefined();
  });

  it('puts alerts, Patrol findings and waiting actions in one list, worst first', () => {
    const model = build(estate(), {
      alerts: [
        alert({ id: 'a-old', resourceId: 'node-1', startTime: '2026-12-20T00:00:00Z' }),
        alert({ id: 'a-crit', resourceId: 'vm-1', level: 'critical' }),
      ],
      findings: [finding({ id: 'f-1', resourceId: 'node-1' })],
      pendingActions: 1,
    });
    expect(model.needs.map((need) => need.id)).toEqual(['vm-1', 'node-1', 'actions']);
    expect(summaryHeadline(model)).toBe('1 critical issue and 2 warnings');
    // Two problems on one host are one thing, led by the newer.
    expect(model.needs[1]).toMatchObject({
      text: 'Backups have stopped',
      others: ['Busy'],
    });
    expect(model.needs[2].text).toBe('1 action is waiting for your decision');
  });

  it('puts what is still wrong before what is already recovering', () => {
    const reading = (phase: 'breaching' | 'recovering', value: number): Partial<Alert> => ({
      metricStatus: {
        value,
        trigger: 80,
        recovery: 75,
        unit: '%',
        phase,
        observedAt: new Date(NOW - 10_000).toISOString(),
      } as Alert['metricStatus'],
    });
    const model = build(twoHosts(), {
      alerts: [
        alert({
          id: 'a-recovering',
          resourceId: 'node-1',
          resourceName: 'pve-1',
          type: 'cpu',
          startTime: '2026-12-22T23:30:00Z',
          ...reading('recovering', 40),
        }),
        alert({
          id: 'a-high',
          resourceId: 'node-1',
          resourceName: 'pve-1',
          type: 'memory',
          startTime: '2026-12-22T02:00:00Z',
          ...reading('breaching', 86),
        }),
        alert({
          id: 'a-newest',
          resourceId: 'node-2',
          resourceName: 'pve-2',
          type: 'cpu',
          startTime: '2026-12-22T23:50:00Z',
          ...reading('recovering', 50),
        }),
      ],
    });
    expect(model.needs.map((need) => [need.subject, need.text, need.others])).toEqual([
      ['pve-1', 'Memory 86%, above the 80% alert level', ['CPU 40% now, recovering']],
      ['pve-2', 'CPU 50% now, recovering', []],
    ]);
  });

  it('never shows a thing as healthier in its own row than in the list', () => {
    // Patrol found it. The server's own verdict on both is still "ok".
    const model = build(estate(), {
      findings: [
        finding({ id: 'f-1', resourceId: 'vm-1', severity: 'critical', title: 'Disk is failing' }),
        finding({ id: 'f-2', resourceId: 'node-1' }),
      ],
    });
    expect(model.needs.map((need) => [need.id, need.tone])).toEqual([
      ['vm-1', 'critical'],
      ['node-1', 'warning'],
    ]);
    const [host] = model.hosts;
    expect(host).toMatchObject({ tone: 'warning', note: 'Backups have stopped' });
    expect(host.guests[0]).toMatchObject({ id: 'vm-1', tone: 'critical', note: 'Disk is failing' });
  });

  it('counts acknowledged alerts and minor findings instead of listing them', () => {
    const model = build(estate(), {
      alerts: [alert({ id: 'a-1', resourceId: 'vm-1', acknowledged: true })],
      findings: [
        finding({ id: 'f-1', severity: 'info' }),
        finding({ id: 'f-2', status: 'resolved' }),
      ],
    });
    expect(model.needs).toEqual([]);
    expect(model.acknowledgedAlerts).toBe(1);
    expect(model.minorFindings).toBe(1);
  });

  it('does not list a finding that only restates an alert', () => {
    const model = build(estate(), {
      alerts: [alert({ id: 'a-1', resourceId: 'vm-1' })],
      findings: [finding({ id: 'f-1', mirrorsAlertId: 'a-1' })],
    });
    expect(model.needs).toMatchObject([{ id: 'vm-1', others: [] }]);
  });

  it('lists a marked resource that nothing else explains, so the headline cannot contradict it', () => {
    const rows = twoHosts();
    rows[1] = resource({
      ...rows[1],
      health: { verdict: 'critical', reasons: [{ code: 'offline' }] },
    });
    const model = build(rows);
    expect(model.needs).toHaveLength(1);
    expect(model.needs[0]).toMatchObject({
      id: 'vm-1',
      tone: 'critical',
      subject: 'mail',
      where: 'pve-1',
      text: 'Offline',
    });
  });

  it("does not let one guest's alert hide another marked guest on the same host", () => {
    const marked = (code: string) => ({ verdict: 'attention' as const, reasons: [{ code }] });
    const rows = estate();
    rows[0] = resource({ ...rows[0], health: marked('degraded') });
    rows[1] = resource({ ...rows[1], health: marked('warning_alert') });
    rows[2] = resource({ ...rows[2], status: 'online', health: marked('degraded') });
    const model = build(rows, {
      alerts: [alert({ id: 'a', resourceId: 'vm-1', resourceName: 'mail', level: 'critical' })],
    });
    // The host is only marked because of what is on it, so it gets no line.
    expect(model.needs.map((need) => need.id)).toEqual(['vm-1', 'vm-2']);
  });

  it('says where a thing is only when its name does not already say it', () => {
    const at = (resourceName: string, node: string) =>
      build(twoHosts(), {
        alerts: [alert({ id: 'a', resourceId: 'elsewhere', resourceName, node })],
      }).needs[0].where;
    expect(at('Tower (sdf)', 'Tower')).toBeUndefined();
    expect(at('Tower - Unraid Array', 'Tower')).toBeUndefined();
    expect(at('Tower', 'Tower')).toBeUndefined();
    expect(at('pve10', 'pve1')).toBe('pve1');
    expect(at('tower-backups', 'tower')).toBe('tower');
    expect(at('mail', 'pve-1')).toBe('pve-1');
  });

  it('does not repeat a resource whose mark comes from an alert already listed', () => {
    const rows = estate();
    rows[1] = resource({
      ...rows[1],
      health: { verdict: 'critical', reasons: [{ code: 'critical_alert', detail: 'service' }] },
    });
    // The alert names the service its own way, so only the server's reason ties the two together.
    const model = build(rows, {
      alerts: [alert({ id: 'a-1', resourceId: 'docker:h/service/x', level: 'critical' })],
    });
    expect(model.needs.map((need) => need.id)).toEqual(['docker:h/service/x']);
  });

  it('gives one fault one line, however many of its parts are marked', () => {
    const attention = {
      verdict: 'attention',
      reasons: [{ code: 'degraded' }],
    } as Resource['health'];
    const rows = [
      ...estate(),
      resource({
        id: 'pool-1',
        type: 'storage',
        name: 'tank',
        parentId: 'node-1',
        health: attention,
      }),
      resource({
        id: 'disk-1',
        type: 'physical_disk',
        name: 'sdc',
        parentId: 'pool-1',
        health: attention,
      }),
      resource({ id: 'task-1', type: 'docker-task', name: 'web.1', health: attention }),
    ];
    rows[0] = resource({ ...rows[0], health: attention });
    const listed = (extra: Parameters<typeof build>[1]) =>
      build(rows, extra).needs.map((need) => need.id);
    // The pool's alert explains its disk and the host it is in.
    const faulted = [alert({ id: 'a-1', type: 'zfs-pool-state', resourceId: 'pool-1' })];
    expect(listed({ alerts: faulted })).toEqual(['pool-1']);
    // A host in a worse state than its part is its own problem.
    rows[0] = resource({
      ...rows[0],
      health: { verdict: 'critical', reasons: [{ code: 'offline' }] },
    });
    expect(listed({ alerts: faulted })).toEqual(['node-1', 'pool-1']);
  });

  it('puts a failing disk above storage that only fills up, though it has no date', () => {
    const model = build([...estate(), wornDisk('node-1')], {
      alerts: [
        alert({ id: 'full', type: 'usage', resourceId: 'vm-1', startTime: '2026-12-22T23:50:00Z' }),
        alert({ id: 'busy', resourceId: 'vm-2', startTime: '2026-12-22T23:55:00Z' }),
      ],
    });
    expect(model.needs.map((need) => need.id)).toEqual(['disk-9', 'vm-1', 'vm-2']);
    expect(model.needs.map((need) => Boolean(need.alerted))).toEqual([false, true, true]);
  });

  it('puts what is broken first, then what can lose data, then what is only busy', () => {
    const model = build(twoHosts(), {
      alerts: [
        alert({ id: 'busy', resourceId: 'node-2', startTime: '2026-12-22T23:50:00Z' }),
        alert({
          id: 'stopped',
          type: 'docker-container-state',
          resourceId: 'vm-2',
          metadata: { status: 'Exited (0) 3 hours ago' },
          startTime: '2026-12-22T21:00:00Z',
        }),
        alert({
          id: 'full',
          type: 'disk',
          resourceId: 'node-1',
          startTime: '2026-12-21T00:00:00Z',
        }),
        alert({
          id: 'down',
          type: 'docker-container-health',
          resourceId: 'vm-1',
          startTime: '2026-12-01T00:00:00Z',
        }),
      ],
    });
    expect(model.needs.map((need) => need.id)).toEqual(['vm-1', 'node-1', 'node-2', 'vm-2']);
  });

  const wornDisk = (parentId: string): Resource =>
    resource({
      id: 'disk-9',
      type: 'physical_disk',
      name: 'fast-ssd',
      parentId,
      health: { verdict: 'attention', reasons: [{ code: 'degraded' }] },
      physicalDisk: {
        devPath: '/dev/nvme0n1',
        health: 'PASSED',
        risk: {
          level: 'critical',
          reasons: [
            { code: 'nvme_used', severity: 'critical', summary: 'NVMe endurance used is 112%' },
            { code: 'wearout_low', severity: 'critical', summary: 'SSD life remaining is 0%' },
          ],
        },
      },
    } as unknown as Named);

  it('lists a worn disk beside an alert on the machine it is in', () => {
    const busy = build([...estate(), wornDisk('node-1')], {
      alerts: [alert({ id: 'hot', type: 'temperature', resourceId: 'node-1', level: 'critical' })],
    });
    expect(busy.needs.map((need) => [need.id, need.text])).toEqual([
      ['node-1', expect.any(String)],
      ['disk-9', 'SSD life remaining is 0%'],
    ]);
    expect(busy.disks).toEqual({ read: 1, healthy: 0, unread: 0 });
  });

  it('lists a failing disk once when an alert already names it by its device', () => {
    const mac = resource({
      id: 'agent-9',
      type: 'agent',
      name: 'studio',
      platformType: 'agent',
      agent: { agentId: 'studio-id' },
    } as unknown as Named);
    const model = build([mac, wornDisk('agent-9')], {
      alerts: [
        alert({
          id: 'a',
          type: 'disk-wearout',
          resourceId: 'agent:studio-id/disk:nvme0n1',
          resourceName: 'studio (nvme0n1)',
          message: 'SSD life remaining is 0%',
          metadata: { device: 'nvme0n1' },
        }),
      ],
    });
    expect(model.needs.map((need) => need.subject)).toEqual(['studio (nvme0n1)']);
  });

  it('opens the disk an alert names, not the page of the machine it is in', () => {
    const node = resource({
      id: 'node-9',
      type: 'agent',
      name: 'pve-9',
      agent: { agentId: 'pve-9-id' },
      proxmox: { instance: 'Lab', nodeName: 'pve-9' },
    } as unknown as Named);
    const open = (over: Partial<Alert>) =>
      build([node, wornDisk('node-9')], {
        alerts: [alert({ id: 'a', type: 'disk-wearout', resourceId: 'unknown', ...over })],
      });
    const agent = open({
      resourceId: 'agent:pve-9-id/disk:nvme0n1',
      metadata: { device: 'nvme0n1' },
    });
    const proxmox = open({
      resourceId: 'Lab:pve-9:disk:dev-nvme0n1',
      node: 'pve-9',
      metadata: { disk_path: '/dev/nvme0n1' },
    });
    for (const model of [agent, proxmox]) {
      expect(model.needs.map((need) => need.href)).toEqual([
        '/proxmox/storage?tab=disks&q=fast-ssd',
      ]);
    }
  });

  it('counts the disks that report their health, and says how many do not', () => {
    const disk = (id: string, health: string, verdict: 'ok' | 'stale'): Resource =>
      resource({
        id,
        type: 'physical_disk',
        name: id,
        parentId: 'node-1',
        health: { verdict, reasons: [] },
        physicalDisk: { health },
      } as unknown as Named);
    const model = build([
      ...estate(),
      disk('d-1', 'PASSED', 'ok'),
      disk('d-2', 'PASSED', 'stale'),
      disk('d-3', 'UNKNOWN', 'ok'),
    ]);
    expect(model.disks).toEqual({ read: 1, healthy: 1, unread: 2 });
    expect(build(estate()).disks).toEqual({ read: 0, healthy: 0, unread: 0 });
  });

  it('moves a container that was stopped and left down to upkeep', () => {
    const stopped = (status: string, extra: Partial<Alert> = {}) =>
      build(estate(), {
        alerts: [
          alert({
            id: 'a',
            type: 'docker-container-state',
            resourceId: 'vm-2',
            metadata: { status },
            ...extra,
          }),
        ],
      });
    const left = stopped('Exited (0) 4 weeks ago');
    expect(left.needs).toEqual([]);
    expect(left.upkeep.map((job) => [job.id, job.things.map((thing) => thing.id)])).toEqual([
      ['left_stopped', ['vm-2']],
    ]);
    expect(left.hosts[0].guests.find((guest) => guest.id === 'vm-2')?.tone).toBe('off');
    expect(left.resting).toEqual(['vm-2']);
    // It may have gone down with its host, it failed, or somebody called it critical.
    for (const wrong of [
      stopped('Exited (0) 3 hours ago'),
      stopped('Exited (1) 4 weeks ago'),
      stopped('Exited (0) 4 weeks ago', { level: 'critical' }),
    ]) {
      expect(wrong.needs.map((need) => need.id)).toEqual(['vm-2']);
      expect(wrong.upkeep).toEqual([]);
      expect(wrong.resting).toEqual([]);
    }
  });

  it('marks the reading an alert is about, and no other', () => {
    const marks = (extra: Partial<Alert>) =>
      build(estate(), {
        alerts: [alert({ id: 'a', type: 'temperature', resourceId: 'node-1', ...extra })],
      }).hosts[0].alarms;
    expect(marks({ level: 'critical' })).toEqual({ temperature: 'critical' });
    expect(marks({ type: 'memory' })).toEqual({ memory: 'warning' });
    expect(marks({ acknowledged: true })).toBeUndefined();
    expect(
      marks({
        metricStatus: {
          value: 60,
          trigger: 80,
          recovery: 75,
          unit: '°C',
          phase: 'recovering',
          observedAt: new Date(NOW - 10_000).toISOString(),
        } as Alert['metricStatus'],
      }),
    ).toBeUndefined();
  });

  it('says once that an Unraid array has no parity, though its server and disks are marked', () => {
    // Ids as a v6.11.0 server sends them.
    const degraded = { verdict: 'attention' as const, reasons: [{ code: 'degraded' }] };
    const model = build(
      [
        resource({
          id: 'tower',
          type: 'agent',
          name: 'Tower',
          status: 'warning',
          health: degraded,
        }),
        resource({
          id: 'array',
          type: 'storage',
          name: 'Tower Array',
          parentId: 'tower',
          status: 'warning',
          health: degraded,
          metricsTarget: { resourceType: 'storage', resourceId: 'machine-1/storage:unraid-array' },
        }),
        resource({
          id: 'disk',
          type: 'physical_disk',
          name: 'disk1',
          parentId: 'array',
          status: 'warning',
          health: degraded,
        }),
      ],
      {
        alerts: [
          alert({
            id: 'a',
            type: 'storage-topology',
            resourceId: 'agent:machine-1/storage:unraid-array',
            resourceName: 'Tower - Unraid Array',
            node: 'Tower',
            message: 'Unraid array is running without parity protection',
          }),
        ],
      },
    );
    expect(model.needs.map((need) => [need.id, need.text, need.others])).toEqual([
      ['array', 'Unraid array is running without parity protection', []],
    ]);
  });

  it('keeps an old backup out of the list', () => {
    const rows = estate();
    rows[1] = resource({
      ...rows[1],
      health: { verdict: 'ok', reasons: [{ code: 'backup_stale' }] },
    });
    expect(build(rows).needs).toEqual([]);
  });

  const backupServer = (partial: Partial<Resource>): Resource =>
    resource({
      id: 'pbs-1',
      type: 'pbs',
      name: 'backup',
      platformType: 'proxmox-pbs',
      ...partial,
    });

  it('treats a system Pulse cannot read as something that needs you', () => {
    const model = build([
      ...estate(),
      backupServer({
        sourceStatus: { pbs: { status: 'error', error: 'connection refused' } },
      } as Partial<Resource>),
    ]);
    const text = "Pulse can't read it: connection refused";
    expect(model.needs).toMatchObject([{ subject: 'backup', text }]);
    expect(model.unread).toMatchObject([{ name: 'backup', text }]);
  });

  it('does not claim all is well about a system that has gone quiet', () => {
    const model = build([
      ...estate(),
      backupServer({ health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale' }] } }),
    ]);
    expect(model.unread).toMatchObject([{ name: 'backup', text: 'No recent reading' }]);
    expect(summaryHeadline(model)).toBe('Nothing needs you in what Pulse can read');
  });

  it('says a quiet machine is quiet, even when one of its disks is failing', () => {
    const machine = (verdict: 'ok' | 'stale') =>
      resource({
        id: 'nas',
        type: 'agent',
        name: 'nas',
        platformType: 'agent',
        health: { verdict, reasons: [] },
      });
    const disk = resource({
      id: 'sda',
      type: 'physical_disk',
      name: 'sda',
      parentId: 'nas',
      health: { verdict: 'attention', reasons: [] },
      physicalDisk: { devPath: '/dev/sda', health: 'FAILED' },
    } as unknown as Named);
    const quiet = build([...estate(), machine('stale'), disk]);
    expect(quiet.unread).toMatchObject([{ name: 'nas', text: 'No recent reading' }]);
    expect(quiet.hosts.find((host) => host.id === 'nas')?.tone).toBe('quiet');
    // The disk is still listed as what needs you.
    expect(quiet.needs.map((need) => need.id)).toEqual(['sda']);

    const reporting = build([...estate(), machine('ok'), disk]);
    expect(reporting.unread).toEqual([]);
    expect(reporting.hosts.find((host) => host.id === 'nas')?.tone).toBe('warning');
  });

  it('counts the checks that answer, and lists one that does not as what needs you', () => {
    const check = (id: string, name: string, up: boolean): Resource =>
      resource({
        id,
        type: 'network-endpoint',
        name,
        platformType: 'availability',
        health: up
          ? { verdict: 'ok', reasons: [] }
          : { verdict: 'critical', reasons: [{ code: 'availability_failed' }] },
        availability: { available: up, latencyMillis: up ? 41 : undefined },
      } as unknown as Partial<Resource> & Pick<Resource, 'id' | 'type' | 'name'>);
    const rows = estate();
    rows[1] = resource({
      ...rows[1],
      health: { verdict: 'critical', reasons: [{ code: 'availability_failed' }] },
    });
    const model = build([...rows, check('c-1', 'alpha', true), check('c-2', 'beta', false)]);
    // The guest the check is on is marked for the same failure.
    expect(model.needs.map((need) => need.subject)).toEqual(['beta']);
    expect(model.hosts[0].guests.find((guest) => guest.id === 'vm-1')?.note).toBe(
      'Its check is failing',
    );
    expect(model.checks).toEqual({ total: 2, answering: 1 });
  });

  it('lists a Ceph pool once, though Ceph and Proxmox both report it', () => {
    const inCluster = { clusterId: 'homelab', proxmox: { isClusterMember: true } };
    const node = (id: string) =>
      resource({ id, type: 'agent', name: id, ...inCluster } as unknown as Named);
    const store = (id: string, name: string, type: string, extra: object = {}) =>
      resource({
        id,
        type: 'storage',
        name,
        clusterId: 'homelab',
        storage: { type, shared: true, isCeph: true },
        // Ceph's own entry carries the connection's name, not the cluster's.
        proxmox: type === 'ceph' ? { nodeName: 'cluster', instance: 'pve-a' } : { nodeName: 'n-1' },
        disk: { current: 91, total: 100, used: 91 },
        ...extra,
      } as unknown as Named);
    const rows = [
      node('n-1'),
      node('n-2'),
      store('ceph-vms', 'vms', 'ceph'),
      store('mount-vms', 'vms', 'rbd'),
      store('ceph-mgr', '.mgr', 'ceph', { disk: { current: 1, total: 100, used: 1 } }),
    ];
    const both = build(rows, {
      alerts: [
        alert({ id: 'a', type: 'usage', resourceId: 'ceph-vms', resourceName: 'vms' }),
        alert({ id: 'b', type: 'usage', resourceId: 'mount-vms', resourceName: 'vms' }),
      ],
      rounds: round({ 'ceph-vms': [['disk', '91% full.']] }),
    });
    expect(both.pools.map((pool) => pool.id)).toEqual(['mount-vms', 'ceph-mgr']);
    expect(both.needs.map((need) => [need.id, need.others])).toEqual([['mount-vms', []]]);
    // Only Ceph knows it is degraded: the one line left still says so.
    rows[2] = store('ceph-vms', 'vms', 'ceph', {
      health: { verdict: 'critical', reasons: [{ code: 'degraded', summary: 'Ceph is degraded' }] },
    });
    const model = build(rows);
    expect(model.needs.map((need) => [need.id, need.tone])).toEqual([['mount-vms', 'critical']]);
    expect(model.pools[0]).toMatchObject({ id: 'mount-vms', tone: 'critical' });
  });

  it('lists the fullest storage first, whatever is wrong with the rest', () => {
    const pool = (id: string, used: number): Resource =>
      resource({
        id,
        type: 'storage',
        name: id,
        parentId: 'node-1',
        disk: { current: used, total: 100, used },
      });
    const model = build([...estate(), pool('local', 30), pool('tank', 70), pool('fast', 60)], {
      alerts: [
        alert({
          id: 'a-1',
          type: 'usage',
          resourceId: 'fast',
          metadata: { forecastDaysToFull: 6 },
        }),
      ],
    });
    expect(model.pools.map((item) => [item.name, item.note])).toEqual([
      ['tank', undefined],
      ['fast', 'Full in ~6 days'],
      ['local', undefined],
    ]);
    expect(model.needs.map((need) => need.id)).toEqual(['fast']);
  });

  type Named = Partial<Resource> & Pick<Resource, 'id' | 'type' | 'name'>;

  it('lists a guest that runs Docker once, with its containers on the same host', () => {
    const rows = estate();
    rows[1] = resource({
      ...rows[1],
      type: 'system-container',
      proxmox: { sourceId: 'lab:pve-1:101' },
    } as unknown as Named);
    const docker = resource({
      id: 'docker-1',
      type: 'docker-host',
      name: 'mail',
      platformType: 'docker',
      docker: { hostSourceId: 'proxmox-lxc-docker:lab:pve-1:101' },
    } as unknown as Named);
    const container = resource({
      id: 'web-1',
      type: 'app-container',
      name: 'web',
      parentId: 'docker-1',
      platformType: 'docker',
    });
    const model = build([...rows, docker, container], {
      alerts: [alert({ id: 'a-1', resourceId: 'web-1' })],
    });
    expect(model.hosts.map((host) => host.name)).toEqual(['pve-1']);
    expect(model.hosts[0]).toMatchObject({
      contents: '2 guests and 1 container, 1 off',
      troubled: 1,
    });
    expect(model.hosts[0].guests.map((guest) => [guest.name, guest.where])).toEqual([
      ['mail', undefined],
      ['web', 'mail'],
      ['spare', undefined],
    ]);

    // Without the guest there is nowhere to put it, so it stays a host.
    const alone = build([docker, container]);
    expect(alone.hosts.map((host) => host.platform)).toEqual(['Docker']);
  });

  it('calls a host the same in the list and in its own row', () => {
    const rows = twoHosts();
    rows[0] = resource({ ...rows[0], displayName: 'Attic' });
    const model = build(rows, {
      alerts: [
        alert({ id: 'a-1', resourceId: 'vm-1', node: 'pve-1.lan' }),
        alert({ id: 'a-2', resourceId: 'node-1', resourceName: 'Attic', node: 'pve-1' }),
      ],
      findings: [finding({ id: 'f-1', resourceId: 'vm-2', node: 'pve-1' })],
    });
    expect(model.hosts[0].name).toBe('Attic');
    const places = Object.fromEntries(model.needs.map((need) => [need.id, need.where]));
    expect(places).toEqual({ 'vm-1': 'Attic', 'vm-2': 'Attic', 'node-1': undefined });
  });

  it('keeps the affected host with its link when its name is another host’s hostname', () => {
    const host = (id: string, name: string, displayName: string) =>
      resource({
        id,
        type: 'agent',
        platformType: 'agent',
        name,
        displayName,
        identity: { hostname: name },
      });
    const rows = [host('a', 'orion', 'Atlas'), host('b', 'atlas', 'Beacon')];
    const model = build(rows, {
      alerts: [
        alert({
          id: 'hot',
          resourceId: 'a',
          resourceName: 'Atlas',
          level: 'critical',
          message: 'Atlas is hot',
        }),
        alert({ id: 'busy', resourceId: 'b', resourceName: 'atlas', message: 'atlas is busy' }),
      ],
    });
    expect(model.needs).toMatchObject([
      { subject: 'Atlas', tone: 'critical', text: 'Hot', href: '/standalone/machines?q=orion' },
      { subject: 'Beacon', tone: 'warning', text: 'Busy', href: '/standalone/machines?q=atlas' },
    ]);
  });

  it('uses the current host name for an old agent alias and a Patrol finding after a rename', () => {
    const rows = [
      resource({
        id: 'a',
        type: 'agent',
        name: 'orion',
        displayName: 'West',
        canonicalIdentity: { aliases: ['agent:old'] },
      }),
      resource({
        id: 'b',
        type: 'agent',
        name: 'atlas',
        displayName: 'East',
        identity: { hostname: 'atlas' },
      }),
    ];
    const old = { resourceName: 'atlas', resourceId: 'agent:old' };
    expect(
      build(rows, { alerts: [alert({ id: 'hot', ...old, message: 'atlas is hot' })] }).needs,
    ).toMatchObject([{ id: 'a', subject: 'West', text: 'Hot' }]);
    expect(
      build(rows, { findings: [finding({ id: 'slow', ...old, title: 'atlas is slow' })] }).needs,
    ).toMatchObject([{ id: 'a', subject: 'West', text: 'Slow', href: '/patrol' }]);
  });

  it('calls a host by its name when an alert only knows its hostname', () => {
    const named = (id: string, displayName: string, hostname: string) =>
      resource({ id, type: 'agent', name: hostname, displayName, identity: { hostname } });
    const service = resource({ id: 'svc-1', type: 'docker-service', name: 'web' });
    const rows = [named('h-1', 'Attic', 'ops-01'), named('h-2', 'Cellar', 'ops-02'), service];
    const says = (hosts: Resource[], partial: Partial<Alert>) =>
      build(hosts, { alerts: [alert({ id: 'a', resourceId: 'x', ...partial })] }).needs.map(
        (need) => [need.subject, need.where, need.text],
      );
    // On it: a service has no parent to look up, only the hostname it reported.
    const web = {
      resourceId: 'svc-1',
      resourceName: 'web',
      node: 'OPS-01',
      message: 'web is slow',
    };
    expect(says(rows, web)).toEqual([['web', 'Attic', 'Slow']]);
    // The host itself, whose alert still words it by its hostname.
    const host = { resourceName: 'ops-01', node: 'ops-01', message: 'ops-01 is offline' };
    expect(says(rows, host)).toEqual([['Attic', undefined, 'Offline']]);
    // A guest keeps its own name, whatever a host's hostname is.
    const guest = resource({ id: 'vm-9', type: 'vm', name: 'ops-01', parentId: 'h-2' });
    expect(says([...rows, guest], { resourceId: 'vm-9', resourceName: 'ops-01' })[0][0]).toBe(
      'ops-01',
    );
    // Two hosts with one hostname: saying either could be wrong.
    const twin = named('h-3', 'Shed', 'ops-01');
    expect(says([...rows, twin], web)).toEqual([['web', 'OPS-01', 'Slow']]);
    expect(says([...rows, twin], host)).toEqual([['ops-01', undefined, 'Offline']]);
    expect(says([...rows, twin], { ...host, resourceId: 'h-3' })).toEqual([
      ['Shed', undefined, 'Offline'],
    ]);
  });

  it('does not repeat where things are when there is only one host', () => {
    const model = build(estate(), {
      alerts: [alert({ id: 'a-1', resourceId: 'vm-1', node: 'pve-1' })],
    });
    expect(model.hosts).toHaveLength(1);
    expect(model.needs.map((need) => need.where)).toEqual([undefined]);
    expect(model.pools.map((pool) => pool.where).filter(Boolean)).toEqual([]);
  });

  it("counts a machine's own disks as storage, and marks only the one that is too full", () => {
    const disks = [
      { mountpoint: '/', total: 1000, used: 970, free: 30 },
      { mountpoint: '/data', total: 4000, used: 1000, free: 3000 },
      { mountpoint: '/tank', total: 9000, used: 900, free: 8100 },
    ];
    const machine = resource({
      id: 'agent-9',
      type: 'agent',
      name: 'studio',
      platformType: 'agent',
      disk: { current: 97, total: 1000, used: 970 },
      agent: { agentId: 'studio-id', disks },
    } as unknown as Named);
    const tank = resource({
      id: 'tank',
      type: 'storage',
      name: 'tank',
      parentId: 'agent-9',
      disk: { current: 10, total: 9000, used: 900 },
    });
    const full = (mountpoint: string) =>
      build([machine, tank], {
        alerts: [
          alert({
            id: 'a',
            type: 'disk',
            resourceId: `agent:studio-id/disk:${mountpoint}`,
            metadata: { mountpoint },
          }),
        ],
      });
    const root = full('/');
    // The pool the machine also mounts is one row, not two.
    expect(root.pools.map((pool) => [pool.name, pool.usedPercent, pool.alarm])).toEqual([
      ['Root disk', 97, 'warning'],
      ['/data', 25, undefined],
      ['tank', 10, undefined],
    ]);
    expect(root.hosts[0].alarms).toEqual({ disk: 'warning' });
    // The row shows the root disk, so an alert on another one does not colour it.
    expect(full('/data').hosts[0].alarms).toBeUndefined();
  });

  it('marks Summary readings and own disks for container memory-limit and requested metric alerts', () => {
    const dockerHost = resource({
      id: 'docker:host-1',
      type: 'docker-host',
      name: 'docker-01',
      platformType: 'docker',
    });
    const redis = resource({
      id: 'docker:host-1/redis',
      type: 'app-container',
      name: 'redis',
      parentId: 'docker:host-1',
      platformType: 'docker',
      cpu: { current: 12 },
      memory: { current: 94 },
    });
    const worker = resource({
      id: 'docker:host-1/worker',
      type: 'app-container',
      name: 'worker',
      parentId: 'docker:host-1',
      platformType: 'docker',
      cpu: { current: 91 },
      memory: { current: 35 },
    });
    const machine = resource({
      id: 'agent:lab-1',
      type: 'agent',
      name: 'lab-1',
      platformType: 'agent',
      temperature: 76,
      disk: { current: 88, total: 1000, used: 880 },
      agent: {
        agentId: 'lab-1',
        disks: [{ mountpoint: '/', total: 1000, used: 880, usage: 88 }],
      },
    } as unknown as Named);
    const model = build([dockerHost, redis, worker, machine], {
      alerts: [
        alert({
          id: 'a-mem',
          type: 'docker-container-memory-limit',
          level: 'critical',
          resourceId: 'docker:host-1/redis',
        }),
        alert({
          id: 'a-cpu',
          type: 'requested-cpu',
          level: 'warning',
          resourceId: 'docker:host-1/worker',
        }),
        alert({
          id: 'a-temp',
          type: 'requested-temperature',
          level: 'critical',
          resourceId: 'agent:lab-1',
        }),
        alert({
          id: 'a-disk',
          type: 'requested-disk',
          level: 'warning',
          resourceId: 'agent:lab-1',
          metadata: { mountpoint: '/' },
        }),
      ],
    });
    const guests = model.hosts.flatMap((host) => host.guests);
    expect(guests.find((guest) => guest.name === 'redis')?.alarms).toEqual({ memory: 'critical' });
    expect(guests.find((guest) => guest.name === 'worker')?.alarms).toEqual({ cpu: 'warning' });
    const labHost = model.hosts.find((host) => host.name === 'lab-1');
    expect(labHost?.alarms).toEqual({ temperature: 'critical', disk: 'warning' });
    expect(model.pools.find((pool) => pool.name === 'Root disk')?.alarm).toBe('warning');
  });

  it('lists a disk that is the same size as a pool on its machine', () => {
    const machine = resource({
      id: 'agent-9',
      type: 'agent',
      name: 'studio',
      platformType: 'agent',
      agent: { disks: [{ mountpoint: '/mnt/media', total: 4000, used: 3880, free: 120 }] },
    } as unknown as Named);
    const tank = resource({
      id: 'tank',
      type: 'storage',
      name: 'tank',
      parentId: 'agent-9',
      disk: { current: 5, total: 4000, used: 200 },
    });
    expect(build([machine, tank]).pools.map((pool) => [pool.name, pool.usedPercent])).toEqual([
      ['/mnt/media', 97],
      ['tank', 5],
    ]);
  });

  it('shows a disk as full as its alert and the tables do', () => {
    // 5% of an ext4 disk is held back, so df and the agent call it fuller.
    const disks = [{ mountpoint: '/', total: 1000, used: 910, usage: 92.84 }];
    const machine = resource({
      id: 'agent-9',
      type: 'agent',
      name: 'studio',
      platformType: 'agent',
      agent: { disks },
    } as unknown as Named);
    expect(build([machine]).pools.map((pool) => pool.usedPercent)).toEqual([92.84]);
  });

  it('says what is degraded about a thing the server only calls degraded', () => {
    const degraded = {
      verdict: 'attention',
      reasons: [{ code: 'degraded' }],
    } as Resource['health'];
    const pod = (id: string, name: string, kubernetes: Resource['kubernetes']) =>
      resource({
        id,
        type: 'pod',
        name,
        parentId: 'cluster',
        platformType: 'kubernetes',
        status: 'degraded',
        health: degraded,
        kubernetes,
      });
    const resources = [
      ...estate(),
      resource({
        id: 'paused',
        type: 'vm',
        name: 'build',
        parentId: 'node-1',
        status: 'degraded',
        health: degraded,
        virtualMachine: { runtimeState: 'paused' },
      }),
      resource({
        id: 'check',
        type: 'network-endpoint',
        name: 'Shop',
        platformType: 'availability',
        status: 'degraded',
        health: degraded,
        availability: {
          targetId: 'check',
          aggregateState: 'degraded',
          available: true,
          locations: [
            { locationId: 'pulse', kind: 'pulse', available: true },
            { locationId: 'agent', kind: 'agent', available: false },
          ],
        },
      } as Partial<Resource> & Pick<Resource, 'id' | 'type' | 'name'>),
      resource({
        id: 'cluster',
        type: 'k8s-cluster',
        name: 'Staging',
        platformType: 'kubernetes',
        status: 'degraded',
        health: degraded,
      }),
      pod('pod-1', 'nightly', { podPhase: 'Pending', podReason: 'Unschedulable' }),
      pod('pod-2', 'worker', {
        podPhase: 'Running',
        podContainers: [{ name: 'worker', ready: false, state: 'running' }],
      }),
      resource({
        id: 'hpa',
        type: 'k8s-horizontal-pod-autoscaler',
        name: 'web',
        platformType: 'kubernetes',
        status: 'degraded',
        health: degraded,
        kubernetes: { reason: 'FailedGetResourceMetric' },
      }),
    ];
    const model = build(resources);
    const text = (id: string) => model.needs.find((need) => need.id === id)?.text;
    expect(text('paused')).toBe('Paused');
    expect(text('check')).toBe('Answers from 1 of 2 places');
    expect(text('hpa')).toBe('Not scaling');
    expect(text('cluster')).toBe('Needs attention: nightly (Unschedulable) and worker (Not ready)');
    // The cluster's line already names them. Their own rows say the same words.
    expect(text('pod-1')).toBeUndefined();
    const pods = model.hosts.find((host) => host.id === 'cluster')?.guests ?? [];
    expect(pods.map((guest) => guest.note).sort()).toEqual(['Not ready', 'Unschedulable']);
  });

  it('lists a Kubernetes node that is not ready as a warning, as its alert does', () => {
    const node = (id: string, unschedulable: boolean) =>
      resource({
        id,
        type: 'k8s-node',
        name: id,
        platformType: 'kubernetes',
        status: 'offline',
        lastSeen: 1,
        health: { verdict: 'critical', reasons: [{ code: 'offline' }] },
        kubernetes: { ready: false, unschedulable },
      });
    const model = build([node('worker-1', false), node('worker-2', true)]);
    expect(model.needs.map(({ id, tone, lastSeenMs }) => ({ id, tone, lastSeenMs }))).toEqual([
      { id: 'worker-1', tone: 'warning', lastSeenMs: undefined },
      { id: 'worker-2', tone: 'warning', lastSeenMs: undefined },
    ]);
  });

  it('still says a thing is degraded when nothing it reports says why', () => {
    const model = build([
      ...estate(),
      resource({
        id: 'cluster',
        type: 'k8s-cluster',
        name: 'Staging',
        platformType: 'kubernetes',
        status: 'degraded',
        health: { verdict: 'attention', reasons: [{ code: 'degraded' }] },
      }),
    ]);
    expect(model.needs.find((need) => need.id === 'cluster')?.text).toBe('Degraded status');
  });

  it('never lists a problem without a word on what it is', () => {
    const model = build(estate(), {
      alerts: [alert({ id: 'a-1', resourceId: 'vm-1', message: '' })],
    });
    expect(model.needs[0].text).not.toBe('');
  });

  it('marks a machine for an alert about a part of it that Pulse does not list', () => {
    const mac = resource({
      id: 'agent-9',
      type: 'agent',
      name: 'studio',
      platformType: 'agent',
      agent: { agentId: 'studio-id' },
    } as unknown as Named);
    const model = build([mac], {
      alerts: [
        alert({
          id: 'a-1',
          type: 'disk',
          resourceId: 'agent:studio-id/disk:root',
          resourceName: 'studio (/)',
          message: 'Disk 96%',
        }),
      ],
    });
    expect(model.needs).toHaveLength(1);
    expect(model.hosts[0]).toMatchObject({ name: 'studio', tone: 'warning' });
  });

  it('does not say every connection works beside a host that stopped reporting', () => {
    const rows = estate();
    rows[0] = resource({ ...rows[0], status: 'offline' });
    const model = build(rows, {
      alerts: [alert({ id: 'a-1', type: 'offline', level: 'critical', resourceId: 'node-1' })],
    });
    expect(model.unread).toMatchObject([{ name: 'pve-1', text: 'Not reporting', listed: true }]);
  });
});

describe('plainWords', () => {
  it.each([
    ['Running 1 of 3 desired tasks', 'Only 1 of 3 copies running'],
    ['Running 0 of 3 desired tasks', 'None of its 3 copies are running'],
    ['Running 0 of 1 desired tasks', 'Not running'],
    ['Health is unhealthy', 'Failing its health check'],
    [
      'Health is unhealthy (health check: connection refused)',
      'Failing its health check: connection refused',
    ],
    ['Disk health check failed: FAILED', 'Failed its health check'],
    ['Unreachable by HTTP probe: HTTP 503', 'Answers with an error (HTTP 503)'],
    ['Unreachable by ICMP probe: icmp probe timed out', 'Not answering ping'],
    [
      'Unreachable by TCP probe: connection refused',
      'Not accepting connections: connection refused',
    ],
    ['Probe unreachable (HTTP)', 'Not answering over HTTP'],
    ['Memory usage at 92%', 'Memory usage at 92%'],
  ])('says %j as %j', (reported, plain) => {
    expect(plainWords(reported)).toBe(plain);
  });
});

describe('describeAlertDelivery', () => {
  const health = (status: string, destinations?: { available: boolean; enabledCount: number }) =>
    ({ overallHealthy: true, queue: { status }, destinations }) as Parameters<
      typeof describeAlertDelivery
    >[0];

  it('says where alerts go, and stays silent when the server has not said', () => {
    const none = health('healthy', { available: true, enabledCount: 0 });
    const two = health('healthy', { available: true, enabledCount: 2 });
    expect(describeAlertDelivery(null, 'off')).toBeNull();
    expect(describeAlertDelivery(health('healthy'), 'off')).toBeNull();
    expect(describeAlertDelivery(two, 'unknown')).toEqual({
      text: 'Sent to 2 destinations',
      tone: 'ok',
    });
    expect(describeAlertDelivery(none, 'off')).toEqual({
      text: 'Not sent anywhere',
      tone: 'warning',
    });
    // Pulse can't see whether any phone is paired, so it doesn't promise one.
    expect(describeAlertDelivery(none, 'on')).toEqual({
      text: 'Sent to paired phones only',
      tone: 'quiet',
    });
    expect(describeAlertDelivery(none, 'unknown')).toBeNull();
    expect(describeAlertDelivery(health('degraded'), 'on')?.tone).toBe('warning');
  });

  it('never says alerts are sent while delivery is off', () => {
    const two = health('healthy', { available: true, enabledCount: 2 });
    for (const reason of ['not_activated', 'snoozed'] as const) {
      expect(describeAlertDelivery(two, 'on', reason)).toEqual({
        text: 'Notifications are paused',
        tone: 'warning',
      });
    }
    expect(describeAlertDelivery(null, 'unknown', 'detection_off')).toEqual({
      text: 'Alerts are switched off',
      tone: 'warning',
    });
  });
});

describe('withoutSubject', () => {
  it('drops the name a row already starts with, and only then', () => {
    expect(withoutSubject('Container "edge" is restarting repeatedly', 'edge')).toBe(
      'Restarting repeatedly',
    );
    expect(withoutSubject('Backup server "vault" connection is degraded', 'vault')).toBe(
      'Connection is degraded',
    );
    expect(withoutSubject('Door is unreachable by ICMP probe', 'Door')).toBe(
      'Unreachable by ICMP probe',
    );
    expect(withoutSubject('Memory 91%, above the 85% alert level', 'db')).toBe(
      'Memory 91%, above the 85% alert level',
    );
    expect(withoutSubject('Webhook failed', 'web')).toBe('Webhook failed');
    expect(withoutSubject('a.b is down', 'a+b')).toBe('a.b is down');
  });
});
