import { cleanup, render, screen } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolObjective } from '@/api/patrol';
import { PatrolWatchStrip } from '../PatrolWatchStrip';

const mocks = vi.hoisted(() => ({
  all: [] as PatrolObjective[],
  rounds: {} as Record<string, { state: string; issues?: unknown[] }>,
}));

vi.mock('@/stores/patrolWatches', () => ({
  patrolWatchStore: {
    use: () => {},
    all: () => mocks.all,
    forResource: (id: string) =>
      mocks.all.filter((objective) => objective.scope.resource_ids.includes(id)),
  },
}));
vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: {
    use: () => {},
    rounds: () => ({ completed_at: new Date().toISOString() }),
    forResource: (id: string) => mocks.rounds[id],
  },
}));

const watch = (id: string, resourceId: string, state: string) =>
  ({
    id,
    brief: id,
    status: 'active',
    scope: { resource_ids: [resourceId] },
    coverage: { state: 'covered', reason_code: '', summary: '' },
    watch: { kind: 'running', state, summary: '', checked_at: new Date().toISOString() },
  }) as unknown as PatrolObjective;

const renderStrip = () =>
  render(() => (
    <Router>
      <Route path="*" component={() => <PatrolWatchStrip resourceIds={['vm-1', 'vm-2']} />} />
    </Router>
  ));

describe('PatrolWatchStrip', () => {
  beforeEach(() => {
    mocks.all = [];
    mocks.rounds = {};
  });
  afterEach(cleanup);

  it('counts only what Patrol watches on this page', () => {
    mocks.all = [
      watch('a', 'vm-1', 'ok'),
      watch('b', 'vm-2', 'tripped'),
      watch('c', 'elsewhere', 'tripped'),
    ];
    renderStrip();
    expect(screen.getByTestId('patrol-watch-strip')).toHaveTextContent(
      'Patrol is watching 2 things here.',
    );
    expect(screen.getByText('1 needs you.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open Patrol' })).toHaveAttribute('href', '/patrol');
  });

  it('does not claim to watch what it cannot read', () => {
    mocks.all = [watch('a', 'vm-1', 'unknown')];
    renderStrip();
    expect(screen.getByText('Patrol has no readings here yet.')).toBeInTheDocument();
  });

  it('says how much Patrol looks after without being asked', () => {
    mocks.rounds = {
      'vm-1': { state: 'ok' },
      'vm-2': {
        state: 'attention',
        issues: [{ check: 'disk', state: 'attention', summary: 'The disk is 95% full.' }],
      },
      elsewhere: { state: 'attention' },
    };
    renderStrip();
    expect(screen.getByTestId('patrol-watch-strip')).toHaveTextContent(
      'Patrol is looking after 2 things here.',
    );
    expect(screen.getByText('1 needs you.')).toBeInTheDocument();
    // A phone keeps the count and what needs the reader, on one line.
    expect(screen.getByText('1 needs you.')).not.toHaveClass('max-sm:hidden');
    expect(screen.getByText(/^Last look/)).toHaveClass('max-sm:hidden');
  });

  it('is not there when Patrol looks after nothing here', () => {
    mocks.rounds = { 'vm-1': { state: 'unknown' } };
    renderStrip();
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
  });
});
