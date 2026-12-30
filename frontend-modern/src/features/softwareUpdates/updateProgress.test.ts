import { describe, expect, it } from 'vitest';
import type { PatrolUpdateSubject } from '@/api/patrol';
import type { ActionAuditRecord } from '@/types/actionAudit';
import {
  nextUpdateWindow,
  recentlyUpdated,
  updateProgressCounts,
  updateProgressRows,
  updateProgressWhen,
} from './updateProgress';

// Keep recent attempts on the same local day in every time zone.
const now = new Date(2026, 6, 15, 12).getTime();
const ago = (minutes: number) => new Date(now - minutes * 60_000).toISOString();
const daily = { days: [], start_minute: 180, end_minute: 300, timezone: 'UTC', backup_days: 0 };

const subject = (
  id: string,
  plan: Partial<NonNullable<PatrolUpdateSubject['plan']>> = {},
  status: Partial<PatrolUpdateSubject['status']> = {},
): PatrolUpdateSubject => ({
  resource_id: id,
  name: id,
  type: 'app-container',
  status: { waiting: 1, ...status },
  plan: { ...daily, revision: 1, ...plan },
});
const installed = (minutes: number, more = {}) => ({
  last_run: { at: ago(minutes), state: 'installed' as const, summary: 'Updated.', ...more },
});

const action = (
  id: string,
  state: ActionAuditRecord['state'],
  minutes: number,
  over: Record<string, unknown> = {},
): ActionAuditRecord =>
  ({
    id: `action-${id}`,
    state,
    updatedAt: ago(minutes),
    createdAt: ago(minutes),
    request: { resourceId: id, capabilityName: 'update' },
    resource: { name: id, type: 'app-container' },
    ...over,
  }) as unknown as ActionAuditRecord;
const result = (
  execution: string,
  verification = 'confirmed',
  evidenceClass = 'independent',
  summaries: { execution?: string; verification?: string; reasonCode?: string } = {},
) => ({
  result: {
    success: execution === 'succeeded',
    actionResultV2: {
      version: 2,
      execution: { status: execution, summary: summaries.execution ?? `It ${execution}.` },
      verification: {
        status: verification,
        evidenceClass,
        ...(summaries.reasonCode ? { reasonCode: summaries.reasonCode } : {}),
        summary: summaries.verification ?? 'It is down.',
      },
    },
  },
});

const rows = (
  subjects: PatrolUpdateSubject[],
  actions: ActionAuditRecord[] = [],
  stopped = false,
) => updateProgressRows({ subjects, actions, stopped, now });

describe('what an update on a schedule is doing', () => {
  const request = { request_id: 'r', started_at: ago(2) };
  it.each([
    ['now', 'Updating', subject('web', { progress: request }, { installing: true })],
    ['now', 'Getting ready', subject('web', { progress: request })],
    ['now', 'Looking for updates', subject('web', { progress: { ...request, looking: true } })],
    ['now', 'Updated, checking', subject('web', { ...installed(5), watch: { from: ago(5) } })],
    ['failed', 'Failed', subject('web', { ...installed(5), stopped: true })],
    ['waiting', 'Scheduled', subject('web')],
    ['waiting', 'Waiting its turn', subject('web', {}, { due: true })],
    [
      'waiting',
      'Waiting for another',
      subject('web', { progress: { waited: true } }, { due: true }),
    ],
    ['waiting', 'Held back', subject('web', { held: { since: ago(60), summary: 'No backup.' } })],
    ['waiting', 'Can’t update', subject('web', {}, { gap: 'Its agent is too old.' })],
    ['waiting', 'Can’t update', subject('web', {}, { needs_pro: true })],
    ['waiting', 'Can’t update', subject('web', {}, { changed: true, blocked: 'Another machine.' })],
    ['done', 'Updated', subject('web', installed(60), { waiting: 0 })],
  ])('%s: %s', (phase, label, view) => {
    expect(rows([view])).toMatchObject([{ phase, label }]);
  });

  it('lists nothing without a schedule, a waiting update or a recent one', () => {
    expect(
      rows([
        { ...subject('a'), plan: undefined },
        subject('b', {}, { waiting: 0 }),
        subject('c', installed(8 * 24 * 60), { waiting: 0 }),
        // An agent that restarts comes back by itself.
        subject('d', {}, { waiting: 0, gap: 'Waiting for its agent.', passing: true }),
      ]),
    ).toEqual([]);
  });

  it('does not call an update that never started under way', () => {
    const left = subject('web', { progress: { request_id: 'r', started_at: ago(30) } });
    expect(rows([left])).toMatchObject([{ label: 'Scheduled' }]);
  });

  it('gives the reason and when Patrol tries again', () => {
    const [row] = rows([
      subject(
        'web',
        {
          last_run: { at: ago(1), state: 'skipped', summary: 'Its agent was busy.' },
          progress: { next_try: ago(-9) },
        },
        { due: true, waiting: 2 },
      ),
    ]);
    expect(row.detail).toContain('2 updates waiting. Its agent was busy.');
    expect(updateProgressWhen(row, now)).toMatch(/^At \d{2}:\d{2}$/);
  });

  it('says that nothing goes on while all changes are stopped', () => {
    expect(rows([subject('web')], [], true)).toMatchObject([{ label: 'Changes stopped' }]);
  });
});

describe('when the next window opens', () => {
  const wednesdayNoonUTC = Date.UTC(2026, 6, 15, 12);
  it.each([
    ['Tomorrow 03:00', {}],
    ['Today 13:00', { start_minute: 780 }],
    ['Sun 03:00', { days: ['sun'] }],
    // The same day a week later, when today's window has passed.
    ['Wed 03:00', { days: ['wed'] }],
    // Already Thursday there.
    ['Today 03:00', { timezone: 'Pacific/Kiritimati', days: ['thu'] }],
    ['03:00', { timezone: 'Not/AZone' }],
  ])('%s', (text, plan) => {
    expect(nextUpdateWindow({ ...daily, ...plan }, wednesdayNoonUTC)).toBe(text);
  });
});

describe('updates somebody started', () => {
  it.each([
    ['now', 'Updating', action('web', 'executing', 1)],
    ['done', 'Updated', action('web', 'completed', 1, result('succeeded'))],
    [
      'done',
      'Updated',
      action('web', 'completed', 1, result('succeeded', 'confirmed', 'agent_attested')),
    ],
    ['failed', 'Failed', action('web', 'completed', 1, result('succeeded', 'contradicted'))],
    ['failed', 'Failed', action('web', 'failed', 1, result('failed'))],
    ['done', 'Not installed', action('web', 'failed', 1, result('not_run'))],
    ['done', 'Not confirmed', action('web', 'completed', 1, result('inconclusive'))],
    [
      'done',
      'Not confirmed',
      action(
        'web',
        'completed',
        1,
        result('succeeded', 'inconclusive', 'none', {
          reasonCode: 'compose_rollout_observation_pending',
          execution:
            'Published Git branch pulse/service-update/review at 2222 for the deployment owner to review.',
          verification:
            'Open the Compose application to compare the running service image and HTTP checks against this change.',
        }),
      ),
    ],
    [
      'done',
      'Not confirmed',
      action('web', 'completed', 1, result('succeeded', 'not_attempted', 'none')),
    ],
    [
      'done',
      'Not confirmed',
      action('web', 'completed', 1, result('succeeded', 'confirmed', 'none')),
    ],
    ['done', 'Not confirmed', action('web', 'completed', 1, { result: { success: true } })],
    ['done', 'Not confirmed', action('web', 'completed', 1)],
  ])('%s: %s', (phase, label, record) => {
    expect(rows([], [record])).toMatchObject([{ phase, label, name: 'web' }]);
  });

  it('keeps unapplied Compose Git proposals and unconfirmed updates out of Summary', () => {
    const proposal = action(
      'document-ingest-api',
      'completed',
      15,
      result('succeeded', 'inconclusive', 'none', {
        reasonCode: 'compose_rollout_observation_pending',
        execution:
          'Published Git branch pulse/service-update/review at 2222 for the deployment owner to review.',
        verification:
          'Open the Compose application to compare the running service image and HTTP checks against this change.',
      }),
    );
    const sameSummaryApt = action(
      'db-host',
      'completed',
      20,
      result('succeeded', 'inconclusive', 'none', {
        reasonCode: 'agent_readback_inconclusive',
        execution: 'Installed 3 packages.',
        verification: 'Installed 3 packages.',
      }),
    );
    const confirmed = action('nginx', 'completed', 25, result('succeeded', 'confirmed'));

    const proposalOnly = rows([], [proposal]);
    expect(proposalOnly).toMatchObject([
      {
        id: 'document-ingest-api',
        phase: 'done',
        label: 'Not confirmed',
        tone: 'warning',
        detail:
          'Published Git branch pulse/service-update/review at 2222 for the deployment owner to review. Open the Compose application to compare the running service image and HTTP checks against this change.',
      },
    ]);
    expect(proposalOnly[0].settled).toBeUndefined();
    expect(recentlyUpdated(proposalOnly, now)).toBeUndefined();

    const mixed = rows([], [proposal, sameSummaryApt, confirmed]);
    expect(mixed.find((row) => row.id === 'db-host')).toMatchObject({
      label: 'Not confirmed',
      tone: 'warning',
      detail: 'Installed 3 packages.',
    });
    expect(mixed.find((row) => row.id === 'db-host')?.settled).toBeUndefined();
    expect(recentlyUpdated(mixed, now)).toEqual({
      text: 'Pulse updated nginx today',
      failed: 0,
    });
  });

  it('leaves out what nobody ran', () => {
    expect(rows([], [action('a', 'expired', 1), action('b', 'rejected', 1)])).toEqual([]);
  });

  it('keeps the latest attempt', () => {
    const failed = action('web', 'failed', 50, result('failed'));
    const worked = action('web', 'completed', 5, result('succeeded'));
    expect(rows([], [failed, worked])).toMatchObject([{ label: 'Updated' }]);
  });

  it('joins what Patrol knows into one row', () => {
    const failed = action('web', 'failed', 50, result('failed'));
    expect(rows([subject('web')], [failed])).toMatchObject([{ label: 'Failed' }]);
    expect(rows([subject('web', installed(5), { waiting: 0 })], [failed])).toMatchObject([
      { label: 'Updated' },
    ]);
    const worked = action('web', 'completed', 5, result('succeeded'));
    expect(rows([subject('web')], [worked])).toMatchObject([{ label: 'Scheduled' }]);
  });
});

it('puts what happens now first and counts each kind', () => {
  const list = rows([
    subject('done', installed(60), { waiting: 0 }),
    subject('later'),
    subject('broken', { ...installed(60), stopped: true }),
    subject('busy', { progress: { started_at: ago(1) } }, { installing: true }),
  ]);
  expect(list.map((row) => row.id)).toEqual(['busy', 'broken', 'later', 'done']);
  expect(updateProgressCounts(list)).toBe('1 running · 1 failed · 1 waiting · 1 done');
});

describe('the line on Summary', () => {
  const line = (...subjects: PatrolUpdateSubject[]) => recentlyUpdated(rows(subjects), now);
  const done = (id: string, minutes = 5) => subject(id, installed(minutes), { waiting: 0 });

  it('names one or two, and counts more', () => {
    expect(line(done('web'), done('db'))?.text).toBe('Pulse updated db and web today');
    const nas = { ...done('nas'), type: 'agent' };
    expect(line(done('a'), done('b'), nas)?.text).toBe(
      'Pulse updated 2 containers and 1 machine today',
    );
    expect(line(done('a', 24 * 60))?.text).toBe('Pulse updated a since yesterday');
  });

  it('omits unfinished, undated and older attempts', () => {
    expect(line(subject('web', { ...installed(5), watch: { from: ago(5) } }))).toBeUndefined();
    expect(line(subject('web', installed(5), { installing: true }))).toBeUndefined();
    expect(line(subject('web', { stopped: true }))).toBeUndefined();
    expect(line(done('web', 3 * 24 * 60))).toBeUndefined();
  });

  it('counts failed updates without claiming a successful install', () => {
    const failed = subject('db', { ...installed(5), stopped: true });
    expect(line(failed)).toEqual({ text: '1 update failed today', failed: 1 });
    expect(line(done('web'), failed)).toEqual({
      text: '1 update failed today. Pulse updated web today',
      failed: 1,
    });
  });

  it('dates failures and completed updates separately from local midnight yesterday', () => {
    const yesterday = new Date(now);
    yesterday.setHours(0, 0, 0, 0);
    yesterday.setDate(yesterday.getDate() - 1);
    const failed = (id: string, at: number) =>
      subject(id, {
        stopped: true,
        last_run: { at: new Date(at).toISOString(), state: 'failed', summary: 'Install failed.' },
      });
    const older = failed('older', yesterday.getTime() - 1);
    expect(line(older)).toBeUndefined();
    expect(line(older, failed('db', yesterday.getTime()), failed('api', now), done('web'))).toEqual(
      {
        text: '2 updates failed since yesterday. Pulse updated web today',
        failed: 2,
      },
    );
  });

  it('counts one outcome per resource and ignores active, refused and unconfirmed actions', () => {
    const attempts = rows(
      [done('web', 30)],
      [
        action('web', 'failed', 4, result('failed')),
        action('web', 'completed', 10, result('succeeded')),
        action('db', 'completed', 4, result('succeeded', 'contradicted')),
        action('api', 'executing', 1),
        action('api', 'completed', 5, result('succeeded')),
        action('mail', 'failed', 3, result('not_run')),
        action('cache', 'completed', 3, result('succeeded', 'inconclusive', 'none')),
        action('library', 'completed', 3),
      ],
    );
    expect(recentlyUpdated(attempts, now)).toEqual({ text: '2 updates failed today', failed: 2 });
  });
});
