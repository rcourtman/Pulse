import { cleanup, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PatrolObjective, PatrolWatchState } from '@/api/patrol';
import { PatrolWatchMark } from '../PatrolWatchMark';

const [watches, setWatches] = createSignal<PatrolObjective[]>([]);

vi.mock('@/stores/patrolWatches', () => ({
  patrolWatchStore: { forResource: () => watches() },
}));

vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: {
    forResource: (id: string) => (id === 'checked' ? { state: 'ok' } : undefined),
  },
}));

const watch = (state: PatrolWatchState): PatrolObjective => ({
  id: state,
  brief: state,
  status: 'active',
  scope: { resource_ids: ['vm-1'] },
  coverage: { state: 'covered', reason_code: '', summary: '' },
  watch: { kind: 'running', state, summary: '' },
  revision: 1,
  created_at: '',
  updated_at: '',
});

describe('PatrolWatchMark', () => {
  afterEach(() => {
    cleanup();
    setWatches([]);
  });

  it.each(['ok', 'checking', 'unknown'] as const)(
    'leaves the row empty when the watch state is %s',
    (state) => {
      setWatches([watch(state)]);
      const { container } = render(() => <PatrolWatchMark resourceId="vm-1" />);
      expect(container).toBeEmptyDOMElement();
    },
  );

  it('leaves the row empty after an everyday check without problems', () => {
    const { container } = render(() => <PatrolWatchMark resourceId="checked" />);
    expect(container).toBeEmptyDOMElement();
  });

  it('shows only the named warning dot at every screen size', () => {
    setWatches([watch('tripped')]);
    const { container } = render(() => <PatrolWatchMark resourceId="vm-1" />);
    const label = 'Patrol: 1 of 1 watch needs attention';
    const attention = screen.getByRole('img', { name: label });
    expect(attention).toHaveAttribute('title', label);
    expect(attention).toHaveAttribute('data-tone', 'attention');
    expect(attention).not.toHaveClass('max-sm:hidden');
    expect(container.querySelector('svg')).toBeNull();
    const dot = attention.querySelector('.bg-amber-500');
    expect(dot).toBeInTheDocument();
    expect(dot).toHaveClass('ring-1', 'ring-amber-700', 'dark:ring-surface');
    expect(dot).not.toHaveClass('ring-surface');
    expect(dot).not.toHaveClass('max-sm:hidden');
    expect(dot).not.toHaveClass('sm:absolute');
  });

  it('adds, updates and clears a warning as readings change in the same row', () => {
    const { container } = render(() => <PatrolWatchMark resourceId="vm-1" />);
    expect(container).toBeEmptyDOMElement();
    setWatches([watch('tripped')]);
    expect(screen.getByRole('img')).toHaveAccessibleName('Patrol: 1 of 1 watch needs attention');
    setWatches([watch('ok'), watch('tripped')]);
    const label = 'Patrol: 1 of 2 watches needs attention';
    expect(screen.getByRole('img', { name: label })).toHaveAttribute('title', label);
    setWatches([watch('ok')]);
    expect(container).toBeEmptyDOMElement();
  });
});
