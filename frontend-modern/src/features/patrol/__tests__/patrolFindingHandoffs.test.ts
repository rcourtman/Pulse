import { afterEach, describe, expect, it, vi } from 'vitest';
import type { UnifiedFinding } from '@/stores/aiIntelligence';
import { patrolFindingHandoffs } from '../patrolFindingHandoffs';
import type { PatrolIntelligenceState } from '../usePatrolIntelligenceState';

const access = vi.hoisted(() => ({ canManage: true }));
vi.mock('../patrolSessionAccess', () => ({
  sessionCanManagePatrolSettings: () => access.canManage,
}));

const finding = { severity: 'warning', status: 'active' } as UnifiedFinding;
const handleAutonomyChange = vi.fn();
const handoffs = (autoFixLocked: boolean) =>
  patrolFindingHandoffs({
    autoFixLocked: () => autoFixLocked,
    autonomyLevel: () => 'monitor',
    isUpdatingAutonomy: () => false,
    handleAutonomyChange,
  } as unknown as PatrolIntelligenceState);

describe('patrolFindingHandoffs', () => {
  afterEach(() => {
    access.canManage = true;
    vi.clearAllMocks();
  });

  it('offers Pro where fixing is not included, and Ask first where it is', () => {
    expect(handoffs(true).patrolProHandoff(finding)).toBeDefined();
    expect(handoffs(true).patrolModeNudge(finding)).toBeUndefined();
    expect(handoffs(false).patrolProHandoff(finding)).toBeUndefined();
    expect(handoffs(false).patrolModeNudge(finding)?.actionLabel).toBe('Switch to Ask first');
  });

  it('switches to Ask first', () => {
    handoffs(false).onPatrolModeNudgeAction();
    expect(handleAutonomyChange).toHaveBeenCalledWith('approval');
  });

  it('does not offer a mode to someone who cannot change it', () => {
    access.canManage = false;
    expect(handoffs(false).patrolModeNudge(finding)).toBeUndefined();
  });
});
