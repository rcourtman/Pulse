import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ResourceActionsAPI } from '@/api/resourceActions';
import type { ActionDetailResponse } from '@/types/actionAudit';
import type { Resource } from '@/types/resource';
import { notificationStore } from '@/stores/notifications';
import { DockerContainerLifecycleControls } from '../DockerContainerLifecycleControls';

vi.mock('@/api/resourceActions', () => ({
  ResourceActionsAPI: { getAction: vi.fn(), planAction: vi.fn() },
}));
vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}));
vi.mock('@/features/actions/ActionReviewDialog', () => ({
  ActionReviewDialog: (props: { detail: ActionDetailResponse | null }) => (
    <div data-testid="review">{props.detail?.audit.id ?? 'none'}</div>
  ),
}));

const api = vi.mocked(ResourceActionsAPI);
type Plan = Awaited<ReturnType<typeof ResourceActionsAPI.planAction>>;

const container = {
  id: 'app-container:docker-host:web',
  name: 'web',
  displayName: 'web',
  platformId: 'docker-1',
  platformType: 'docker',
  sourceType: 'agent',
  sources: ['docker'],
  status: 'running',
  type: 'app-container',
  lastSeen: 1_700_000_000_000,
  docker: {
    runtime: 'docker',
    agentId: 'agent-1',
    containerId: 'abc123',
    containerState: 'running',
  },
  capabilities: [
    { name: 'stop', platform: 'docker' },
    { name: 'restart', platform: 'docker' },
  ],
} as Resource;

const reviewed = () => screen.queryByTestId('review')?.textContent ?? 'none';

afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

describe('container start, stop and restart', () => {
  it('prepares one review of the clicked action for a double click', async () => {
    let finish!: (plan: Plan) => void;
    api.planAction.mockReturnValue(
      new Promise<Plan>((resolve) => {
        finish = resolve;
      }),
    );
    api.getAction.mockResolvedValue({ audit: { id: 'act-1' } } as ActionDetailResponse);
    render(() => <DockerContainerLifecycleControls resource={container} />);

    const stop = screen.getByRole('button', { name: /^Review stop for web/ });
    const restart = screen.getByRole('button', { name: /^Review restart for web/ });
    stop.click();
    stop.click();
    restart.click();
    finish({ allowed: true, actionId: 'act-1' } as Plan);

    await waitFor(() => expect(reviewed()).toBe('act-1'));
    expect(api.planAction).toHaveBeenCalledTimes(1);
    expect(api.planAction.mock.calls[0][0]).toMatchObject({
      resourceId: container.id,
      capabilityName: 'stop',
    });
    expect(api.getAction).toHaveBeenCalledWith('act-1');
  });

  it('says why a refused action cannot be reviewed, and lets the user try again', async () => {
    api.planAction.mockResolvedValue({
      allowed: false,
      actionId: 'act-refused',
      message: 'This container is locked against changes.',
    } as Plan);
    render(() => <DockerContainerLifecycleControls resource={container} />);

    fireEvent.click(screen.getByRole('button', { name: /^Review stop for web/ }));

    await waitFor(() =>
      expect(notificationStore.error).toHaveBeenCalledWith(
        'This container is locked against changes.',
      ),
    );
    expect(api.getAction).not.toHaveBeenCalled();
    expect(reviewed()).toBe('none');

    fireEvent.click(screen.getByRole('button', { name: /Stop web/ }));
    await waitFor(() => expect(api.planAction).toHaveBeenCalledTimes(2));
  });
});
