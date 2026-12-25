import { describe, expect, it } from 'vitest';
import type { PatrolRounds } from '@/api/patrol';
import { describePatrolRound, PATROL_PAGE_TITLE } from '@/utils/patrolPagePresentation';

const round = (overrides: Partial<PatrolRounds> = {}): PatrolRounds => ({
  enabled: true,
  completed_at: '2026-12-23T10:00:00Z',
  total: 12,
  attention: 0,
  checks: [],
  resources: [],
  ...overrides,
});

describe('patrolPagePresentation', () => {
  it('says how things are in one plain sentence', () => {
    expect(PATROL_PAGE_TITLE).toBe('Patrol');
    expect(describePatrolRound(round(), 0)).toBe('Patrol checked 12 things. Nothing needs you.');
    expect(describePatrolRound(round(), 1)).toBe('Patrol checked 12 things. 1 thing needs you.');
    expect(describePatrolRound(round({ total: 1 }), 1)).toBe(
      'Patrol checked 1 thing. 1 thing needs you.',
    );
  });

  it('never calls things fine before Patrol has looked', () => {
    expect(describePatrolRound(round({ completed_at: undefined }), 0)).toBe(
      'Patrol is making its first round.',
    );
    expect(describePatrolRound(round({ total: 0 }), 0)).toBe(
      'Patrol has nothing to look after yet.',
    );
    expect(describePatrolRound(round({ enabled: false }), 0)).toBe(
      "Patrol's checks are turned off.",
    );
  });
});
