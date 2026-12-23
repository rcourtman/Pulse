import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

const store = vi.hoisted(() => ({
  rounds: vi.fn(),
  use: vi.fn(),
  change: vi.fn().mockResolvedValue(undefined),
}));
vi.mock('@/stores/patrolRounds', () => ({ patrolRoundsStore: store }));
vi.mock('../patrolSessionAccess', () => ({ sessionCanManagePatrolObjectives: () => true }));

import { PatrolRoundsSetting } from '../PatrolRoundsSetting';

describe('PatrolRoundsSetting', () => {
  afterEach(cleanup);

  it('turns the everyday checks off', () => {
    store.rounds.mockReturnValue({ enabled: true, interval_seconds: 300, resources: [] });
    render(() => <PatrolRoundsSetting />);
    expect(screen.getByText(/Every 5 minutes, Patrol looks at everything/)).toBeInTheDocument();
    const toggle = screen.getByRole('button', { name: 'Everyday checks' });
    expect(toggle).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(toggle);
    expect(store.change).toHaveBeenCalledWith({ enabled: false });
  });

  it('stays away from a server that makes no rounds', () => {
    store.rounds.mockReturnValue(null);
    const { container } = render(() => <PatrolRoundsSetting />);
    expect(container).toBeEmptyDOMElement();
  });
});
