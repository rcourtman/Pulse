import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PatrolObjective } from '@/api/patrol';
import { PatrolWatchStrip } from '../PatrolWatchStrip';

const mocks = vi.hoisted(() => ({ all: [] as unknown[], canManage: true }));

vi.mock('@/stores/patrolWatches', () => ({
  patrolWatchStore: { use: () => {}, loaded: () => true, all: () => mocks.all },
}));
vi.mock('../patrolSessionAccess', () => ({
  sessionCanManagePatrolObjectives: () => mocks.canManage,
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
    localStorage.clear();
    mocks.all = [];
    mocks.canManage = true;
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
    expect(screen.getByText('1 needs attention.')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Open Patrol' })).toHaveAttribute(
      'href',
      '/patrol/protection',
    );
  });

  it('does not claim to watch what it cannot read', () => {
    mocks.all = [watch('a', 'vm-1', 'unknown')];
    renderStrip();
    expect(screen.getByText('Patrol has no readings here yet.')).toBeInTheDocument();
  });

  it('says how to start until the tip is dismissed', () => {
    renderStrip();
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss Patrol tip' }));
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
    cleanup();
    renderStrip();
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
  });

  it('does not offer to start to someone who cannot', () => {
    mocks.canManage = false;
    renderStrip();
    expect(screen.queryByTestId('patrol-watch-strip')).toBeNull();
  });
});
