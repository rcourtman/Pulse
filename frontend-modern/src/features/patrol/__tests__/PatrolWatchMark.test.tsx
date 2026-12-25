import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PatrolObjective } from '@/api/patrol';
import { PatrolWatchMark } from '../PatrolWatchMark';

const mocks = vi.hoisted(() => ({ watches: [] as unknown[] }));

vi.mock('@/stores/patrolWatches', () => ({
  patrolWatchStore: { forResource: () => mocks.watches },
}));

const watch = (state: string, status = 'active') =>
  ({
    id: state,
    brief: state,
    status,
    scope: { resource_ids: ['vm-1'] },
    coverage: { state: 'covered', reason_code: '', summary: '' },
    watch: { kind: 'running', state, summary: '', checked_at: new Date().toISOString() },
  }) as unknown as PatrolObjective;

const mark = (watches: PatrolObjective[]) => {
  mocks.watches = watches;
  render(() => <PatrolWatchMark resourceId="vm-1" />);
  return screen.getByTestId('patrol-watch-mark');
};

describe('PatrolWatchMark', () => {
  afterEach(cleanup);

  it("stays in Patrol's colour and shows a problem beside it", () => {
    const attention = mark([watch('tripped')]);
    expect(attention.querySelector('svg')).toHaveClass('text-patrol');
    expect(attention.querySelector('.bg-amber-500')).toBeInTheDocument();
    cleanup();

    const fine = mark([watch('ok')]);
    expect(fine.querySelector('svg')).toHaveClass('text-patrol');
    expect(fine.querySelector('.bg-amber-500')).toBeNull();
  });

  it('shows only a problem on a phone, as its dot', () => {
    const attention = mark([watch('tripped')]);
    expect(attention).not.toHaveClass('max-sm:hidden');
    expect(attention.querySelector('svg')).toHaveClass('max-sm:hidden');
    // The logo carried the name, and a phone does not draw it.
    expect(attention).toHaveAccessibleName(/^Patrol/);
    expect(attention.querySelector('.bg-amber-500')).not.toHaveClass('max-sm:hidden');
    cleanup();
    expect(mark([watch('unknown')])).toHaveClass('max-sm:hidden');
  });
});
