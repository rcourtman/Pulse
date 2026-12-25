import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolObjective, PatrolRounds } from '@/api/patrol';

const api = vi.hoisted(() => ({
  getPatrolRounds: vi.fn(),
  changePatrolRounds: vi.fn(),
  getPatrolObjectives: vi.fn(),
}));
const found = vi.hoisted(() => ({ patrolFindings: [] as Record<string, string>[] }));
const build = vi.hoisted(() => ({
  showPatrolWithoutAI: (_shown: boolean): void => undefined,
  summary: false,
}));

vi.mock('@/api/patrol', () => api);
vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: found,
}));
vi.mock('@/utils/featureReleases', async () => {
  // A signal, as the real answer changes once the server has said its version.
  const { createSignal } = await import('solid-js');
  const [shown, setShown] = createSignal(false);
  build.showPatrolWithoutAI = (value) => void setShown(value);
  return {
    isFeatureAvailable: (feature: string) =>
      feature === 'summary' ? build.summary : feature === 'patrolWithoutAI' && shown(),
  };
});

import {
  countPatrolNeedsYou,
  patrolPresenceFor,
  showsPatrolFor,
  showsPatrolTab,
} from '@/features/patrol/patrolPresence';
import { aiAvailabilityStore } from '../aiAvailability';
import { patrolRoundsStore } from '../patrolRounds';
import { patrolWatchStore } from '../patrolWatches';

const round = (completedAt: string, extra: Partial<PatrolRounds> = {}): PatrolRounds => ({
  enabled: true,
  completed_at: completedAt,
  total: 1,
  attention: 1,
  checks: [],
  resources: [
    {
      resource_id: 'plex',
      name: 'Plex',
      type: 'vm',
      state: 'attention',
      issues: [{ id: 'backup', state: 'attention', summary: 'The last backup is 40 days old.' }],
    },
  ],
  ...extra,
});

const load = async (rounds: PatrolRounds) => {
  api.getPatrolRounds.mockResolvedValue(rounds);
  await patrolRoundsStore.refresh();
};

const expectShown = (shown: boolean) => {
  expect(patrolRoundsStore.on()).toBe(shown);
  expect(showsPatrolTab()).toBe(shown);
  expect(patrolRoundsStore.rounds() !== null).toBe(shown);
  expect(countPatrolNeedsYou()).toBe(shown ? 1 : 0);
  expect(patrolPresenceFor('plex') !== null).toBe(shown);
  expect(showsPatrolFor('plex')).toBe(shown);
};

describe('where Patrol shows', () => {
  beforeEach(async () => {
    patrolRoundsStore.clear();
    aiAvailabilityStore.setEnabled(false);
    build.showPatrolWithoutAI(false);
    build.summary = false;
    found.patrolFindings = [];
    api.getPatrolObjectives.mockResolvedValue([]);
    await patrolWatchStore.refresh();
  });

  it('says nothing without AI in a build that holds that back', async () => {
    await load(round('2026-12-23T10:00:00Z'));
    expectShown(false);
    expect(showsPatrolFor('anything')).toBe(false);

    // The Map lights up when a round finishes. Here nobody may see that one did.
    const before = patrolRoundsStore.finished();
    await load(round('2026-12-23T10:05:00Z'));
    expect(patrolRoundsStore.finished()).toBe(before);
  });

  it('shows with AI on, and in a build that shows it without AI', async () => {
    await load(round('2026-12-23T10:00:00Z'));

    aiAvailabilityStore.setEnabled(true);
    expectShown(true);
    expect(showsPatrolFor('anything')).toBe(true);

    aiAvailabilityStore.setEnabled(false);
    expectShown(false);

    build.showPatrolWithoutAI(true);
    expectShown(true);
  });

  it('stays in sight after AI is turned off while an update schedule runs', async () => {
    await load(round('2026-12-23T10:00:00Z', { update_schedules: 1 }));
    expectShown(true);
    // Nobody is asked to hand Patrol anything new.
    expect(showsPatrolFor('anything')).toBe(false);
  });

  it('keeps the tab while an update schedule runs, though the checks are off too', async () => {
    const off = { enabled: false, completed_at: undefined, total: 0, attention: 0, resources: [] };
    await load(round('', { ...off, update_schedules: 1 }));
    expect(patrolRoundsStore.on()).toBe(false);
    expect(showsPatrolTab()).toBe(true);
    expect(patrolRoundsStore.rounds()?.enabled).toBe(false);

    await load(round('', off));
    expect(showsPatrolTab()).toBe(false);
  });

  it('needs something to do for a tab where Summary lists what Patrol finds', async () => {
    build.summary = true;
    build.showPatrolWithoutAI(true);
    await load(round('2026-12-23T10:00:00Z'));
    // Its checks are still on Summary and on each thing.
    expect(patrolRoundsStore.on()).toBe(true);
    expect(showsPatrolFor('plex')).toBe(true);
    expect(showsPatrolTab()).toBe(false);

    await load(round('2026-12-23T10:05:00Z', { instructions: 1 }));
    expect(showsPatrolTab()).toBe(true);

    await load(round('2026-12-23T10:10:00Z', { update_schedules: 1 }));
    expect(showsPatrolTab()).toBe(true);

    await load(round('2026-12-23T10:15:00Z'));
    aiAvailabilityStore.setEnabled(true);
    expect(showsPatrolTab()).toBe(true);
  });

  it('counts what the page lists, not every machine with the same problem', async () => {
    aiAvailabilityStore.setEnabled(true);
    const issue = (id: string, accepted = false) => ({
      id,
      state: 'attention' as const,
      summary: 'It needs you.',
      accepted,
    });
    const vm = (name: string, issues: ReturnType<typeof issue>[]) => ({
      resource_id: name,
      name,
      type: 'vm',
      state: 'attention' as const,
      issues,
    });
    await load(
      round('2026-12-23T10:00:00Z', {
        total: 4,
        resources: [
          vm('plex', [issue('backup'), issue('disk')]),
          vm('nas', [issue('backup')]),
          vm('dns', [issue('backup')]),
          vm('old', [issue('running', true)]),
        ],
      }),
    );
    expect(countPatrolNeedsYou()).toBe(2);

    // A finding takes the place of the check that noticed the same thing.
    const finding = { id: 'f', resourceId: 'plex', severity: 'warning', status: 'active' };
    found.patrolFindings = [
      { ...finding, category: 'capacity' },
      { ...finding, id: 'g', category: 'capacity', status: 'resolved' },
    ];
    expect(countPatrolNeedsYou()).toBe(2);
    found.patrolFindings = [{ ...finding, category: 'performance' }];
    expect(countPatrolNeedsYou()).toBe(3);

    // Where Summary lists the checks, only what the AI model found is left here.
    build.summary = true;
    expect(countPatrolNeedsYou()).toBe(1);
  });

  it('keeps the drawer tab of something Patrol was asked to watch', async () => {
    api.getPatrolObjectives.mockResolvedValue([
      { id: 'watch', scope: { resource_ids: ['nas'] } } as unknown as PatrolObjective,
    ]);
    await patrolWatchStore.refresh();
    expect(showsPatrolFor('nas')).toBe(true);
    expect(showsPatrolFor('plex')).toBe(false);
  });
});
