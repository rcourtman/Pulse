import { cleanup, render, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { listActions, access } = vi.hoisted(() => ({
  listActions: vi.fn(),
  access: { approve: true },
}));
vi.mock('@/api/resourceActions', () => ({ ResourceActionsAPI: { listActions } }));
vi.mock('@/stores/sessionSettingsCapabilities', () => ({
  sessionCanApproveActions: () => access.approve,
}));

import { updateActionsStore } from '../updateActions';

const action = (id: string, state: string, capabilityName = 'update', surface = 'ui') => ({
  id,
  state,
  request: { capabilityName },
  origin: { surface },
});
let open: unknown[] = [];
let settled: unknown[] = [];
const asked = (view: string) => listActions.mock.calls.filter(([name]) => name === view).length;
const ids = () => updateActionsStore.all().map(({ id }) => id);

const Page = () => {
  updateActionsStore.use();
  return null;
};

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  listActions.mockImplementation(async (view: string) => ({
    actions: view === 'pending' ? open : settled,
  }));
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  listActions.mockReset();
  access.approve = true;
  open = settled = [];
});

describe('updates somebody started', () => {
  it('keeps installs only, without those on a Patrol schedule', async () => {
    open = [action('run', 'executing'), action('asking', 'pending_approval')];
    settled = [
      action('done', 'completed', 'install_os_updates'),
      action('restart', 'completed', 'restart'),
      action('planned', 'completed', 'update', 'patrol_schedule'),
    ];
    render(() => <Page />);
    await waitFor(() => expect(ids()).toEqual(['run', 'done']));
  });

  it('looks often while one runs, and reads the history when it has ended', async () => {
    open = [action('run', 'executing')];
    render(() => <Page />);
    await waitFor(() => expect(ids()).toEqual(['run']));
    await vi.advanceTimersByTimeAsync(5_000);
    expect(asked('pending')).toBe(2);
    expect(asked('settled')).toBe(1);

    open = [];
    settled = [action('run', 'completed')];
    await vi.advanceTimersByTimeAsync(5_000);
    expect(asked('settled')).toBe(2);
    expect(updateActionsStore.all()).toMatchObject([{ id: 'run', state: 'completed' }]);

    await vi.advanceTimersByTimeAsync(30_000);
    expect(asked('pending')).toBe(3);
  });

  it('forgets everything and stops asking when the page closes', async () => {
    open = [action('run', 'executing')];
    const page = render(() => <Page />);
    await waitFor(() => expect(ids()).toEqual(['run']));
    page.unmount();
    expect(ids()).toEqual([]);
    const before = listActions.mock.calls.length;
    await vi.advanceTimersByTimeAsync(120_000);
    await updateActionsStore.refresh();
    expect(listActions.mock.calls.length).toBe(before);
  });

  it('asks for nothing without permission, and stays quiet when refused', async () => {
    access.approve = false;
    render(() => <Page />).unmount();
    expect(listActions).not.toHaveBeenCalled();
    access.approve = true;
    listActions.mockRejectedValue(new Error('403'));
    render(() => <Page />);
    await waitFor(() => expect(listActions).toHaveBeenCalled());
    expect(ids()).toEqual([]);
  });
});
