import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { notificationStore } from '@/stores/notifications';
import type { ActionDetailResponse } from '@/types/actionAudit';
import { ActionReviewDialog } from '../ActionReviewDialog';

vi.mock('@/api/resourceActions', () => ({
  ResourceActionsAPI: {
    getAction: vi.fn(),
    refreshAction: vi.fn(),
    decideAction: vi.fn(),
    executeAction: vi.fn(),
    forceFailAction: vi.fn(),
  },
}));
vi.mock('@/api/resources', () => ({
  ResourceAPI: { getResource: vi.fn().mockRejectedValue(new Error('not found')) },
}));
vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}));

const api = vi.mocked(ResourceActionsAPI);

afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

type State = ActionDetailResponse['audit']['state'];
const action = (
  state: State = 'pending_approval',
  id = 'action-1',
  planHash = 'sha256:plan-1',
): ActionDetailResponse => {
  const scope = { orgId: 'org-1', resourceId: 'docker:container:edge', capabilityName: 'restart' };
  const approvalRequirement = {
    version: 1,
    floor: 'admin' as const,
    quorum: 1,
    disallowRequester: false,
  };
  return {
    audit: {
      id,
      createdAt: '2026-07-12T00:00:00Z',
      updatedAt: '2026-07-12T00:00:00Z',
      state,
      capabilityAutoAuthorization: 'low_risk',
      request: {
        requestId: `request-${id}`,
        resourceId: scope.resourceId,
        capabilityName: scope.capabilityName,
        reason: 'Recover edge',
        requestedBy: 'operator',
      },
      plan: {
        actionId: id,
        requestId: `request-${id}`,
        allowed: true,
        requiresApproval: true,
        approvalPolicy: 'admin',
        approvalRequirement,
        rollbackAvailable: false,
        expiresAt: '2099-01-01T00:00:00Z',
        planHash,
        policyDecision: {
          version: 1,
          status: 'resolved',
          decisionId: 'decision-1',
          actionId: id,
          scope,
          authorities: [],
          approvalRequirement,
          planningAllowed: true,
          requiresApproval: true,
        },
      },
      verificationOutcome: { status: 'unknown' },
    },
    events: [],
    readiness: {
      ready: true,
      code: 'ready',
      message: 'Ready.',
      refreshable: false,
      checkedAt: '2026-07-12T00:00:00Z',
    },
  };
};

const deferred = <T,>() => {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
};
const settle = async () => {
  await new Promise((resolve) => setTimeout(resolve, 0));
};
const button = (name: string) => screen.getByRole('button', { name });
const refused = (reason: string) =>
  Object.assign(new Error('Request refused'), { status: 409, details: { reason } });

describe('approving and running an action', () => {
  it('never runs an action whose approval was refused', async () => {
    api.decideAction.mockRejectedValue(refused('Another administrator must approve this.'));
    api.getAction.mockResolvedValue(action());
    render(() => <ActionReviewDialog detail={action()} onClose={vi.fn()} />);

    fireEvent.click(button('Approve and run'));

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Another administrator must approve this.',
    );
    expect(api.executeAction).not.toHaveBeenCalled();
    expect(notificationStore.success).not.toHaveBeenCalled();
  });

  it('shows the recorded run when its details cannot be read afterwards', async () => {
    api.decideAction.mockResolvedValue(undefined as never);
    api.executeAction.mockResolvedValue({
      actionId: 'action-1',
      state: 'completed',
      audit: action('completed').audit,
    });
    api.getAction.mockRejectedValue(new Error('Pulse did not answer.'));
    const [shown, setShown] = createSignal(action());
    render(() => (
      <ActionReviewDialog
        detail={shown()}
        onClose={vi.fn()}
        onChanged={(next) => void setShown(next)}
      />
    ));

    fireEvent.click(button('Approve and run'));

    expect(await screen.findByRole('alert')).toHaveTextContent('The action ran');
    expect(screen.queryByRole('button', { name: 'Approve and run' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Reject' })).toBeNull();
    expect(api.executeAction).toHaveBeenCalledTimes(1);
  });

  it('sends one run for a double click', async () => {
    const running = deferred<never>();
    api.executeAction.mockReturnValue(running.promise);
    api.getAction.mockResolvedValue(action('completed'));
    render(() => <ActionReviewDialog detail={action('approved')} onClose={vi.fn()} />);

    // The same element twice: a second click can land before the page redraws.
    const run = button('Run action');
    run.click();
    run.click();
    await settle();
    expect(api.executeAction).toHaveBeenCalledTimes(1);

    running.resolve(undefined as never);
    await waitFor(() => expect(notificationStore.success).toHaveBeenCalledTimes(1));
    expect(api.executeAction).toHaveBeenCalledTimes(1);
  });

  it('shows a run the server refused as a failure', async () => {
    api.executeAction.mockRejectedValue(refused('The container changed since this was reviewed.'));
    api.getAction.mockResolvedValue(action('approved'));
    render(() => <ActionReviewDialog detail={action('approved')} onClose={vi.fn()} />);

    fireEvent.click(button('Run action'));

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'The container changed since this was reviewed.',
    );
    expect(notificationStore.success).not.toHaveBeenCalled();
  });

  // Back, or a link, can put another action in the dialog while a request is out.
  it('runs the action that was approved, not the one shown by the time approval returns', async () => {
    const approval = deferred<never>();
    api.decideAction.mockReturnValue(approval.promise);
    api.executeAction.mockResolvedValue(undefined as never);
    api.getAction.mockImplementation(async (id) => action('executing', id));
    const [shown, setShown] = createSignal(action());
    render(() => <ActionReviewDialog detail={shown()} onClose={vi.fn()} />);

    fireEvent.click(button('Approve and run'));
    setShown(action('pending_approval', 'action-2', 'sha256:plan-2'));
    approval.resolve(undefined as never);

    await waitFor(() => expect(api.executeAction).toHaveBeenCalledTimes(1));
    expect(api.executeAction.mock.calls[0].slice(0, 2)).toEqual(['action-1', 'sha256:plan-1']);
  });

  it('approves the replacement plan after a refresh, not the one it replaced', async () => {
    const drifted = action();
    drifted.readiness = { ...drifted.readiness, ready: false, refreshable: true };
    api.refreshAction.mockResolvedValue(
      action('pending_approval', 'action-new', 'sha256:plan-new'),
    );
    api.decideAction.mockResolvedValue(undefined as never);
    api.executeAction.mockResolvedValue(undefined as never);
    api.getAction.mockResolvedValue(action('completed', 'action-new', 'sha256:plan-new'));
    const [shown, setShown] = createSignal(drifted);
    render(() => (
      <ActionReviewDialog
        detail={shown()}
        onClose={vi.fn()}
        onChanged={(next) => void setShown(next)}
      />
    ));

    expect(screen.queryByRole('button', { name: 'Approve and run' })).toBeNull();
    fireEvent.click(button('Refresh plan'));
    await screen.findByRole('button', { name: 'Approve and run' });
    expect(api.decideAction).not.toHaveBeenCalled();
    await waitFor(() => expect(button('Approve and run')).toBeEnabled());
    fireEvent.click(button('Approve and run'));

    await waitFor(() => expect(api.executeAction).toHaveBeenCalledTimes(1));
    expect(api.decideAction.mock.calls[0].slice(0, 3)).toEqual([
      'action-new',
      'approved',
      'sha256:plan-new',
    ]);
    expect(api.executeAction.mock.calls[0].slice(0, 2)).toEqual(['action-new', 'sha256:plan-new']);
  });

  it('records a rejection as a rejection and never runs the action', async () => {
    const onClose = vi.fn();
    api.decideAction.mockResolvedValue(undefined as never);
    api.getAction.mockResolvedValue(action('rejected'));
    render(() => <ActionReviewDialog detail={action()} onClose={onClose} />);

    fireEvent.click(button('Reject'));

    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(api.decideAction).toHaveBeenCalledTimes(1);
    expect(api.decideAction.mock.calls[0].slice(0, 3)).toEqual([
      'action-1',
      'rejected',
      'sha256:plan-1',
    ]);
    expect(api.executeAction).not.toHaveBeenCalled();
  });

  // Closing here would leave the operator believing the action was stopped.
  it('stays open with the reason when a rejection was not recorded', async () => {
    const onClose = vi.fn();
    api.decideAction.mockRejectedValue(refused('This action was already approved.'));
    render(() => <ActionReviewDialog detail={action()} onClose={onClose} />);

    fireEvent.click(button('Reject'));

    expect(await screen.findByRole('alert')).toHaveTextContent('This action was already approved.');
    expect(onClose).not.toHaveBeenCalled();
    expect(notificationStore.success).not.toHaveBeenCalled();
  });
});
