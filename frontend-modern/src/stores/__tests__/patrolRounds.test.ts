import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolObjective, PatrolRounds } from '@/api/patrol';

const api = vi.hoisted(() => ({
  getPatrolRounds: vi.fn(),
  changePatrolRounds: vi.fn(),
  getPatrolObjectives: vi.fn(),
}));
const build = vi.hoisted(() => ({ showPatrolWithoutAI: (_shown: boolean): void => undefined }));

vi.mock('@/api/patrol', () => api);
vi.mock('@/stores/aiIntelligence', () => ({
  aiIntelligenceStore: { patrolFindings: [], patrolOpenWorkSubjects: [] },
}));
vi.mock('@/utils/featureReleases', async () => {
  // A signal, as the real answer changes once the server has said its version.
  const { createSignal } = await import('solid-js');
  const [shown, setShown] = createSignal(false);
  build.showPatrolWithoutAI = (value) => void setShown(value);
  return {
    isFeatureAvailable: (feature: string) => feature === 'patrolWithoutAI' && shown(),
  };
});

import {
  countPatrolNeedsYou,
  patrolPresenceFor,
  showsPatrolFor,
} from '@/features/patrol/patrolPresence';
import { aiAvailabilityStore } from '../aiAvailability';
import { patrolRoundsStore } from '../patrolRounds';
import { patrolWatchStore } from '../patrolWatches';

const round = (completedAt: string, checks: PatrolRounds['checks'] = []): PatrolRounds => ({
  enabled: true,
  completed_at: completedAt,
  total: 1,
  attention: 1,
  checks,
  resources: [
    {
      resource_id: 'plex',
      name: 'Plex',
      type: 'vm',
      state: 'attention',
      issues: [{ id: 'backup', state: 'attention', summary: 'The last backup is 40 days old.' }],
    },
  ],
});

const load = async (rounds: PatrolRounds) => {
  api.getPatrolRounds.mockResolvedValue(rounds);
  await patrolRoundsStore.refresh();
};

const expectShown = (shown: boolean) => {
  expect(patrolRoundsStore.on()).toBe(shown);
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
    await load(
      round('2026-12-23T10:00:00Z', [
        { id: 'automatic_updates', ok: 1, notes: 0, attention: 0, unknown: 0 },
      ]),
    );
    expectShown(true);
    // Nobody is asked to hand Patrol anything new.
    expect(showsPatrolFor('anything')).toBe(false);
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
