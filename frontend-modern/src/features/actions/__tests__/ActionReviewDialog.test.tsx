import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { SecurityAPI } from '@/api/security';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { SecurityStatus } from '@/types/config';
import type { ActionAuditRecord, ActionDetailResponse } from '@/types/actionAudit';
import type { Resource } from '@/types/resource';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';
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
vi.mock('@/api/security', () => ({ SecurityAPI: { getStatus: vi.fn() } }));
const getResource = vi.hoisted(() => vi.fn());
vi.mock('@/api/resources', () => ({ ResourceAPI: { getResource } }));
vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}));

beforeEach(() => {
  getResource.mockRejectedValue(new Error('Resource not found'));
  vi.mocked(SecurityAPI.getStatus).mockResolvedValue({
    hasAuthentication: true,
    requiresAuth: true,
    settingsCapabilities: { authenticationWrite: true },
  } as SecurityStatus);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllEnvs();
  syncSessionPresentationPolicy(null);
  vi.clearAllMocks();
});

const makeAudit = (
  status: 'resolved' | 'legacy_unknown',
  expiresAt: string,
): ActionAuditRecord => ({
  id: 'action-1',
  createdAt: '2026-07-12T00:00:00Z',
  updatedAt: '2026-07-12T00:00:00Z',
  state: 'pending_approval',
  decisionRevision: 0,
  request: {
    requestId: 'request-1',
    resourceId: 'docker:container:edge',
    capabilityName: 'restart',
    reason: 'Recover edge',
    requestedBy: 'operator',
  },
  plan: {
    actionId: 'action-1',
    requestId: 'request-1',
    allowed: true,
    requiresApproval: true,
    approvalPolicy: 'admin',
    approvalRequirement: { version: 1, floor: 'admin', quorum: 1, disallowRequester: false },
    rollbackAvailable: false,
    expiresAt,
    planHash: 'sha256:reviewed-plan',
    policyDecision:
      status === 'resolved'
        ? {
            version: 1,
            status,
            decisionId: 'decision-1',
            actionId: 'action-1',
            scope: {
              orgId: 'org-1',
              resourceId: 'docker:container:edge',
              capabilityName: 'restart',
            },
            authorities: [
              {
                kind: 'capability_registry',
                sourceId: 'capability-registry:restart',
                status: 'consulted',
                scope: {
                  orgId: 'org-1',
                  resourceId: 'docker:container:edge',
                  capabilityName: 'restart',
                },
                approvalFloor: 'admin',
                reasonCodes: ['capability_approval_admin'],
              },
            ],
            approvalRequirement: {
              version: 1,
              floor: 'admin',
              quorum: 1,
              disallowRequester: false,
            },
            planningAllowed: true,
            requiresApproval: true,
          }
        : {
            version: 0,
            status,
            scope: { orgId: '', resourceId: '', capabilityName: '' },
            authorities: [],
            approvalRequirement: {
              version: 0,
              floor: 'admin',
              quorum: 1,
              disallowRequester: false,
            },
            planningAllowed: false,
            requiresApproval: true,
          },
  },
  verificationOutcome: { status: 'unknown' },
});
const detail = (audit: ActionAuditRecord): ActionDetailResponse => ({
  audit,
  events: [],
  readiness: {
    ready: true,
    code: 'ready',
    message: 'Action is ready for approval and dispatch.',
    refreshable: false,
    checkedAt: '2026-07-12T00:00:00Z',
  },
});

const waitingDetail = (updatedAt = '2026-07-12T00:02:00Z'): ActionDetailResponse => {
  const current = detail(makeAudit('resolved', '2026-07-12T00:10:00Z'));
  current.audit.state = 'executing';
  current.attempt = {
    id: 'attempt-1',
    actionId: current.audit.id,
    state: 'receipt_pending',
    createdAt: '2026-07-12T00:01:00Z',
    updatedAt,
    dispatchCount: 1,
  };
  return current;
};

describe('ActionReviewDialog trust gates', () => {
  it('requires a complete group review before approving or running an update', async () => {
    const audit = makeAudit('resolved', new Date(Date.now() + 600000).toISOString());
    const member = {
      name: 'gluetun',
      running: true,
      image: 'gluetun',
      imageId: 'old',
      target: 'next',
    };
    const params = {
      networkRevision: 'review',
      networkMembers: [member, { ...member, name: 'app' }],
      upgradeClients: 'app',
    };
    audit.request = { ...audit.request, capabilityName: 'update', params };
    const [current, setCurrent] = createSignal(detail(audit));
    render(() => <ActionReviewDialog detail={current()} onClose={vi.fn()} />);
    await screen.findByText('Update together');
    expect(screen.getByRole('button', { name: 'Approve' })).toBeDefined();
    for (const state of ['pending_approval', 'approved'] as const) {
      setCurrent(
        detail({
          ...audit,
          state,
          request: { ...audit.request, params: { ...params, upgradeClients: 'unknown' } },
        }),
      );
      await screen.findByText(/cannot display all reviewed changes/);
      expect(screen.queryByRole('button', { name: /Approve|Run action/ })).toBeNull();
    }
  });

  it('re-reads a fresh receipt wait without dispatching again and shows a recorded completion', async () => {
    const current = waitingDetail(new Date(Date.now() - 5 * 60 * 1000).toISOString());
    const completed = {
      ...current,
      audit: { ...current.audit, state: 'completed' as const },
      attempt: { ...current.attempt!, state: 'receipt_recorded' as const },
    };
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValueOnce(completed);
    const [selected, setSelected] = createSignal(current);
    render(() => (
      <ActionReviewDialog detail={selected()} onClose={vi.fn()} onChanged={setSelected} />
    ));

    expect(screen.getByText('Receipt pending')).toBeVisible();
    expect(screen.getByTestId('action-receipt-waiting')).toHaveTextContent(
      'Do not start the action again from a new plan.',
    );
    const check = screen.getByRole('button', { name: 'Check for receipt' });
    await waitFor(() =>
      expect(screen.getByRole('dialog')).toContainElement(document.activeElement as HTMLElement),
    );
    check.focus();
    fireEvent.click(check);

    await waitFor(() => expect(screen.getByText('Completed', { exact: true })).toBeVisible());
    expect(screen.queryByTestId('action-receipt-waiting')).toBeNull();
    // The button went away with the wait, so focus moves to the title.
    await waitFor(() => expect(screen.getByRole('heading', { level: 2 })).toHaveFocus());
    expect(ResourceActionsAPI.getAction).toHaveBeenCalledWith('action-1');
    expect(ResourceActionsAPI.executeAction).not.toHaveBeenCalled();
    expect(ResourceActionsAPI.forceFailAction).not.toHaveBeenCalled();
  });

  it('keeps an unknown outcome visible when receipt re-read fails', async () => {
    const current = waitingDetail(new Date(Date.now() - 5 * 60 * 1000).toISOString());
    vi.mocked(ResourceActionsAPI.getAction).mockRejectedValueOnce(new Error('offline'));
    render(() => <ActionReviewDialog detail={current} onClose={vi.fn()} />);

    fireEvent.click(screen.getByRole('button', { name: 'Check for receipt' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Could not re-read this action. No new action was sent.',
    );
    expect(screen.getByText('Receipt pending')).toBeVisible();
    expect(ResourceActionsAPI.executeAction).not.toHaveBeenCalled();
  });

  it('lets an admin close an aged receipt wait only after a direct-check reason and acknowledgement', async () => {
    const current = waitingDetail();
    const terminalAudit: ActionAuditRecord = {
      ...current.audit,
      state: 'failed',
      result: {
        success: false,
        actionResultV2: {
          version: 2,
          execution: { status: 'inconclusive', reasonCode: 'operator_force_failed' },
          verification: { status: 'inconclusive', evidenceClass: 'none' },
          compensation: { support: 'unavailable', status: 'not_attempted' },
        },
      },
    };
    const terminal = { ...current, audit: terminalAudit };
    vi.mocked(ResourceActionsAPI.getAction)
      .mockResolvedValueOnce(current)
      .mockResolvedValueOnce(terminal);
    vi.mocked(ResourceActionsAPI.forceFailAction).mockResolvedValue({
      actionId: terminalAudit.id,
      state: 'failed',
      audit: terminalAudit,
      result: terminalAudit.result,
    });
    const [selected, setSelected] = createSignal(current);
    const onChanged = vi.fn((next: ActionDetailResponse) => {
      setSelected(next);
    });
    render(() => (
      <ActionReviewDialog detail={selected()} onClose={vi.fn()} onChanged={onChanged} />
    ));

    fireEvent.click(await screen.findByRole('button', { name: 'Close stuck audit record…' }));
    expect(screen.getByText(/does not cancel the agent operation/)).toBeVisible();
    const close = screen.getByRole('button', { name: 'Close audit as inconclusive' });
    expect(close).toBeDisabled();
    fireEvent.input(screen.getByLabelText('What did you verify directly?'), {
      target: { value: 'Checked running container edge; image is already updated.' },
    });
    expect(close).toBeDisabled();
    fireEvent.click(
      screen.getByRole('checkbox', {
        name: /I checked the actual resource and understand/,
      }),
    );
    expect(close).toBeEnabled();
    fireEvent.click(close);

    await waitFor(() => {
      expect(ResourceActionsAPI.getAction).toHaveBeenCalledTimes(2);
      expect(ResourceActionsAPI.forceFailAction).toHaveBeenCalledWith(
        'action-1',
        'Checked running container edge; image is already updated.',
      );
      expect(onChanged).toHaveBeenCalledWith(terminal);
    });
    expect(screen.getByText('Outcome unknown')).toBeVisible();
    expect(screen.getByTestId('action-execution-truth')).toHaveTextContent('Inconclusive');
    expect(screen.getByText(/audit was closed without an agent receipt/)).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Close audit as inconclusive' })).toBeNull();
  });

  it('does not expose override for fresh, settled, read-only, or non-admin receipt records', async () => {
    const fresh = waitingDetail(new Date(Date.now() - 5 * 60 * 1000).toISOString());
    const freshView = render(() => <ActionReviewDialog detail={fresh} onClose={vi.fn()} />);
    await waitFor(() => expect(SecurityAPI.getStatus).toHaveBeenCalled());
    expect(screen.getByTestId('action-receipt-waiting')).toBeVisible();
    expect(screen.queryByTestId('action-stuck-recovery')).toBeNull();
    freshView.unmount();

    const settled = waitingDetail();
    settled.audit.state = 'failed';
    const settledView = render(() => <ActionReviewDialog detail={settled} onClose={vi.fn()} />);
    expect(screen.queryByTestId('action-stuck-recovery')).toBeNull();
    settledView.unmount();

    const readOnly = { ...waitingDetail(), readOnly: true };
    const readOnlyView = render(() => <ActionReviewDialog detail={readOnly} onClose={vi.fn()} />);
    expect(screen.getByRole('button', { name: 'Check for receipt' })).toBeEnabled();
    expect(screen.queryByTestId('action-stuck-recovery')).toBeNull();
    readOnlyView.unmount();

    vi.mocked(SecurityAPI.getStatus).mockResolvedValue({
      hasAuthentication: true,
      requiresAuth: true,
      settingsCapabilities: { authenticationWrite: false },
    } as SecurityStatus);
    render(() => <ActionReviewDialog detail={waitingDetail()} onClose={vi.fn()} />);
    await waitFor(() => expect(SecurityAPI.getStatus).toHaveBeenCalled());
    expect(screen.queryByTestId('action-stuck-recovery')).toBeNull();
    expect(ResourceActionsAPI.forceFailAction).not.toHaveBeenCalled();
  });

  it('re-reads the receipt before mutation and refuses a stale override', async () => {
    const current = waitingDetail();
    const settled = { ...current, audit: { ...current.audit, state: 'completed' as const } };
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValueOnce(settled);
    const onChanged = vi.fn();
    render(() => <ActionReviewDialog detail={current} onClose={vi.fn()} onChanged={onChanged} />);
    fireEvent.click(await screen.findByRole('button', { name: 'Close stuck audit record…' }));
    fireEvent.input(screen.getByLabelText('What did you verify directly?'), {
      target: { value: 'I checked the running container and its current image.' },
    });
    fireEvent.click(
      screen.getByRole('checkbox', {
        name: /I checked the actual resource and understand/,
      }),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Close audit as inconclusive' }));
    await waitFor(() => expect(onChanged).toHaveBeenCalledWith(settled));
    expect(ResourceActionsAPI.forceFailAction).not.toHaveBeenCalled();
    expect(screen.getByRole('alert')).toHaveTextContent('No audit override was sent');
  });
  it('keeps a rejected action outcome visible without offering execution', () => {
    const audit = makeAudit('resolved', '2026-07-12T00:10:00Z');
    audit.state = 'rejected';
    render(() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />);
    expect(screen.getByText('Rejected', { exact: true })).toBeVisible();
    expect(
      screen.queryByRole('button', { name: /approve|run|refresh plan/i }),
    ).not.toBeInTheDocument();
  });

  it('links a trusted Patrol action back to its exact operational record', () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.origin = {
      surface: 'operational_trust_attention',
      operationalRecordId: 'record/one',
    };
    render(() => (
      <Router>
        <Route
          path="*"
          component={() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />}
        />
      </Router>
    ));
    expect(screen.getByRole('link', { name: 'Open Patrol record' })).toHaveAttribute(
      'href',
      '/patrol?attention=record%2Fone',
    );
  });

  it('returns older Patrol actions to Patrol without claiming an exact record link', () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.origin = { surface: 'operational_trust_attention' };
    render(() => (
      <Router>
        <Route
          path="*"
          component={() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />}
        />
      </Router>
    ));
    expect(screen.getByRole('link', { name: 'Open Patrol' })).toHaveAttribute('href', '/patrol');
    expect(screen.queryByRole('link', { name: 'Open Patrol record' })).not.toBeInTheDocument();
  });

  // The review tells the operator to check the resource before approving or
  // retrying; it linked only back to Patrol, never to the resource itself.
  it('links the action resource to the page that shows it', async () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.request.resourceId = 'agent-acdf';
    audit.resource = { id: 'agent-acdf', name: 'Apollo-114', type: 'agent' };
    getResource.mockResolvedValue({
      id: 'agent-acdf',
      name: 'Apollo-114',
      type: 'agent',
      status: 'online',
      platformScopes: ['agent'],
    });
    render(() => (
      <Router>
        <Route
          path="*"
          component={() => (
            <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} showResourceLink />
          )}
        />
      </Router>
    ));
    await waitFor(() =>
      expect(screen.getByRole('link', { name: 'Open resource' })).toHaveAttribute(
        'href',
        '/standalone/machines?q=Apollo-114',
      ),
    );
    expect(getResource).toHaveBeenCalledWith('agent-acdf', expect.anything());
  });

  it('links the action resource by its recorded type when the registry cannot resolve it', async () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.request.resourceId = 'pve:vm:101';
    audit.resource = { id: 'pve:vm:101', name: 'analytics-batch-01', type: 'vm' };
    render(() => (
      <Router>
        <Route
          path="*"
          component={() => (
            <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} showResourceLink />
          )}
        />
      </Router>
    ));
    await waitFor(() =>
      expect(screen.getByRole('link', { name: 'Open resource' })).toHaveAttribute(
        'href',
        '/proxmox/overview?resource=pve%3Avm%3A101',
      ),
    );
  });

  it('keeps review focus inside while a released standalone VM resolves its resource link', async () => {
    vi.stubEnv('DEV', false);
    const id = 'agent:lab:libvirt:web';
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.request.resourceId = id;
    audit.resource = { id, name: 'Web guest', type: 'vm' };
    let finish: (resource: Resource) => void = () => undefined;
    const lookup = new Promise<Resource>((resolve) => {
      finish = resolve;
    });
    getResource.mockReturnValueOnce(lookup);
    render(() => (
      <Router>
        <Route
          path="*"
          component={() => (
            <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} showResourceLink />
          )}
        />
      </Router>
    ));

    const close = await screen.findByRole('button', { name: 'Close action review' });
    await waitFor(() => expect(close).toHaveFocus());
    expect(screen.queryByRole('link', { name: 'Open resource' })).not.toBeInTheDocument();

    finish({
      id,
      type: 'vm',
      name: 'Web guest',
      platformType: 'agent',
      platformScopes: ['agent'],
    } as Resource);
    await lookup;
    await waitFor(() =>
      expect(screen.getByRole('link', { name: 'Open resource' })).toHaveAttribute(
        'href',
        '/standalone/vms?q=Web+guest',
      ),
    );
    expect(close).toHaveFocus();
  });

  // Patrol and the Docker container controls open the review over the
  // resource itself and keep it only in memory, so they get no resource link.
  it('offers no resource link unless the host asks for one', async () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.request.resourceId = 'pve:vm:101';
    audit.resource = { id: 'pve:vm:101', name: 'analytics-batch-01', type: 'vm' };
    render(() => (
      <Router>
        <Route
          path="*"
          component={() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />}
        />
      </Router>
    ));
    expect(await screen.findByRole('heading', { name: 'Restart' })).toBeVisible();
    expect(screen.queryByRole('link', { name: 'Open resource' })).not.toBeInTheDocument();
    expect(getResource).not.toHaveBeenCalled();
  });

  it('does not treat another origin surface as Patrol even when it carries a record id', () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.origin = {
      surface: 'pulse_assistant',
      operationalRecordId: 'record/one',
    };
    render(() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />);
    expect(screen.queryByRole('link', { name: 'Open Patrol record' })).not.toBeInTheDocument();
  });

  it('offers no approve or run control for legacy provenance', () => {
    render(() => (
      <ActionReviewDialog
        detail={detail(makeAudit('legacy_unknown', '2099-01-01T00:00:00Z'))}
        onClose={vi.fn()}
      />
    ));
    expect(screen.getByTestId('action-review-invalid')).toHaveTextContent(
      'no current server policy provenance',
    );
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Run action' })).toBeNull();
  });

  it('removes decision controls when expiry passes while the dialog remains open', async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-07-12T00:00:00Z'));
    render(() => (
      <ActionReviewDialog
        detail={detail(makeAudit('resolved', '2026-07-12T00:00:00.500Z'))}
        onClose={vi.fn()}
      />
    ));
    expect(screen.getByRole('button', { name: 'Approve' })).toBeInTheDocument();
    await vi.advanceTimersByTimeAsync(1000);
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
    expect(screen.getByTestId('action-review-invalid')).toHaveTextContent('review expired');
  });

  it.each([3_600_000, -3_600_000])(
    'judges review expiry by the server clock (browser %i ms out)',
    async (skewMs) => {
      vi.useFakeTimers();
      const serverNow = Date.parse('2026-07-12T00:00:00Z');
      vi.setSystemTime(serverNow + skewMs);
      resetServerClockOffset();
      observeServerClockSample(serverNow);
      try {
        render(() => (
          <ActionReviewDialog
            detail={detail(makeAudit('resolved', '2026-07-12T00:05:00Z'))}
            onClose={vi.fn()}
          />
        ));
        expect(screen.getByRole('button', { name: 'Approve' })).toBeInTheDocument();
        await vi.advanceTimersByTimeAsync(5 * 60_000 + 1_000);
        expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
      } finally {
        resetServerClockOffset();
      }
    },
  );

  it('offers no decision or run control when a typed APT action carries parameters', () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.request = {
      ...audit.request,
      capabilityName: 'install_os_updates',
      params: { package: 'curl' },
    };
    audit.plan.policyDecision!.scope.capabilityName = 'install_os_updates';
    render(() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />);
    expect(screen.getByTestId('action-review-invalid')).toHaveTextContent(
      'unexpected operator-selected parameters',
    );
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Run action' })).toBeNull();
  });

  it('blocks approval with the exact live-readiness unblock while keeping rejection available', () => {
    const current = detail(makeAudit('resolved', '2099-01-01T00:00:00Z'));
    current.readiness = {
      ready: false,
      code: 'command_agent_disconnected',
      message: 'Connect the command agent for web-42.',
      remediation: 'Reconnect the agent, then refresh this check.',
      refreshable: false,
      checkedAt: '2026-07-12T00:00:00Z',
    };
    render(() => <ActionReviewDialog detail={current} onClose={vi.fn()} />);
    expect(screen.getByTestId('action-review-invalid')).toHaveTextContent(
      'Connect the command agent for web-42. Reconnect the agent, then refresh this check.',
    );
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Reject' })).toBeInTheDocument();
  });

  it('refreshes a drifted plan and hands the replacement back for review', async () => {
    const current = detail(makeAudit('resolved', '2099-01-01T00:00:00Z'));
    current.readiness = {
      ready: false,
      code: 'action_plan_drift',
      message: 'The resource changed after this plan was created.',
      remediation: 'Refresh the plan and review the replacement.',
      refreshable: true,
      checkedAt: '2026-07-12T00:00:00Z',
    };
    const replacementAudit = { ...current.audit, id: 'action-2' };
    replacementAudit.plan = {
      ...current.audit.plan,
      actionId: 'action-2',
      planHash: 'sha256:replacement',
    };
    const replacement = detail(replacementAudit);
    vi.mocked(ResourceActionsAPI.refreshAction).mockResolvedValue(replacement);
    const onChanged = vi.fn();
    render(() => <ActionReviewDialog detail={current} onClose={vi.fn()} onChanged={onChanged} />);
    fireEvent.click(screen.getByRole('button', { name: 'Refresh plan' }));
    await waitFor(() => {
      expect(ResourceActionsAPI.refreshAction).toHaveBeenCalledWith(
        'action-1',
        'sha256:reviewed-plan',
      );
      expect(onChanged).toHaveBeenCalledWith(replacement);
    });
  });

  it('keeps mock and other read-only sessions inspectable without mutation controls', () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: true,
        readOnly: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    render(() => (
      <ActionReviewDialog
        detail={detail(makeAudit('resolved', '2099-01-01T00:00:00Z'))}
        onClose={vi.fn()}
      />
    ));
    expect(screen.getByTestId('action-review-invalid')).toHaveTextContent('session is read-only');
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Run action' })).toBeNull();
  });

  it('honors the action API read-only projection when the broader session remains writable', () => {
    const readOnlyDetail = {
      ...detail(makeAudit('resolved', '2099-01-01T00:00:00Z')),
      readOnly: true,
    };
    render(() => <ActionReviewDialog detail={readOnlyDetail} onClose={vi.fn()} />);
    expect(screen.getByTestId('action-review-invalid')).toHaveTextContent('session is read-only');
    expect(screen.queryByRole('button', { name: 'Reject' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
  });

  it('does not describe a settled historical action as an expired review', () => {
    const audit = makeAudit('resolved', '2026-07-12T00:10:00Z');
    audit.state = 'completed';
    render(() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />);
    expect(screen.queryByTestId('action-review-invalid')).toBeNull();
  });

  it('binds an approval to the plan shown in the dialog', async () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    vi.mocked(ResourceActionsAPI.decideAction).mockResolvedValue({
      actionId: audit.id,
      state: 'approved',
      approval: {
        actor: 'operator',
        method: 'api',
        timestamp: audit.updatedAt,
        outcome: 'approved',
      },
      audit: { ...audit, state: 'approved' },
    });
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValue(
      detail({ ...audit, state: 'approved' }),
    );
    render(() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />);
    fireEvent.click(screen.getByRole('button', { name: 'Approve' }));
    await waitFor(() =>
      expect(ResourceActionsAPI.decideAction).toHaveBeenCalledWith(
        'action-1',
        'approved',
        'sha256:reviewed-plan',
        'Operator approved from Actions review.',
      ),
    );
  });

  it('collapses low-risk capabilities to a single Approve and run confirmation', async () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.capabilityAutoAuthorization = 'low_risk';
    vi.mocked(ResourceActionsAPI.decideAction).mockResolvedValue({
      actionId: audit.id,
      state: 'approved',
      approval: {
        actor: 'operator',
        method: 'api',
        timestamp: audit.updatedAt,
        outcome: 'approved',
      },
      audit: { ...audit, state: 'approved' },
    });
    vi.mocked(ResourceActionsAPI.executeAction).mockResolvedValue({
      actionId: audit.id,
      state: 'executing',
      audit: { ...audit, state: 'executing' },
    });
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValue(
      detail({ ...audit, state: 'executing' }),
    );
    render(() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />);
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Reject' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Approve and run' }));
    await waitFor(() => {
      expect(ResourceActionsAPI.decideAction).toHaveBeenCalledWith(
        'action-1',
        'approved',
        'sha256:reviewed-plan',
        'Operator approved from Actions review.',
      );
      expect(ResourceActionsAPI.executeAction).toHaveBeenCalledWith(
        'action-1',
        'sha256:reviewed-plan',
        'Operator confirmed execution from Actions review.',
      );
    });
  });

  it('keeps the two-phase Approve for capabilities without the low-risk class', () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    render(() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />);
    expect(screen.getByRole('button', { name: 'Approve' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Approve and run' })).toBeNull();
  });

  it('offers no action controls when the reviewed plan identity is missing', () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    delete audit.plan.planHash;
    render(() => <ActionReviewDialog detail={detail(audit)} onClose={vi.fn()} />);
    expect(screen.getByTestId('action-review-invalid')).toHaveTextContent(
      'no reviewed plan identity',
    );
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Run action' })).toBeNull();
  });

  it('auto-polls pending receipts and updates to the settled outcome without manual clicks', async () => {
    vi.useFakeTimers();
    const pending = waitingDetail(new Date().toISOString());
    const settled: ActionDetailResponse = {
      ...pending,
      audit: {
        ...pending.audit,
        state: 'failed',
        result: {
          success: false,
          actionResultV2: {
            version: 2,
            execution: {
              status: 'failed',
              reasonCode: 'update_failed_rolled_back',
              summary: 'The update failed and the agent rolled back to the original container.',
            },
            verification: { status: 'inconclusive', evidenceClass: 'none' },
            compensation: {
              support: 'declared',
              status: 'succeeded',
              summary:
                'The update failed and Pulse confirmed the original container was restored and is running.',
            },
          },
        },
      },
      attempt: { ...pending.attempt!, state: 'receipt_recorded' },
      receipt: {
        attemptId: 'attempt-1',
        actionId: 'action-1',
        transportRequestId: 'attempt-1',
        receivedAt: new Date().toISOString(),
      },
    };
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValueOnce(settled);

    const [selected, setSelected] = createSignal(pending);
    render(() => (
      <ActionReviewDialog detail={selected()} onClose={vi.fn()} onChanged={setSelected} />
    ));

    expect(screen.getByTestId('action-receipt-waiting')).toBeVisible();
    expect(screen.getByText(/Checking automatically every few seconds/)).toBeVisible();

    await vi.advanceTimersByTimeAsync(4000);

    await waitFor(() => {
      expect(ResourceActionsAPI.getAction).toHaveBeenCalledWith('action-1');
      expect(screen.queryByTestId('action-receipt-waiting')).toBeNull();
    });
    expect(screen.getByTestId('action-outcome-headline')).toHaveTextContent(
      'Action failed, and Pulse confirmed the previous state was restored.',
    );
  });

  it('shows the step the agent is on while an update runs, and drops it when the update ends', async () => {
    vi.useFakeTimers();
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.state = 'approved';
    const running = {
      ...waitingDetail(),
      currentStep: {
        message: 'Pulling image nginx:latest: 3 of 8 layers done',
        reportedAt: new Date().toISOString(),
      },
    };
    const completed = detail({ ...audit, state: 'completed' });
    let finish = () => {};
    vi.mocked(ResourceActionsAPI.executeAction).mockReturnValueOnce(
      new Promise((resolve) => {
        finish = () => resolve({ actionId: audit.id, state: 'completed', audit: completed.audit });
      }),
    );
    vi.mocked(ResourceActionsAPI.getAction)
      .mockResolvedValueOnce(running)
      .mockResolvedValueOnce(completed);
    const onChanged = vi.fn((next: ActionDetailResponse) => {
      setSelected(next);
    });
    const [selected, setSelected] = createSignal(detail(audit));
    render(() => (
      <ActionReviewDialog detail={selected()} onClose={vi.fn()} onChanged={onChanged} />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Run action' }));
    expect(screen.queryByTestId('action-current-step')).toBeNull();
    await vi.advanceTimersByTimeAsync(2000);
    expect(screen.getByTestId('action-current-step')).toHaveTextContent(
      'Pulling image nginx:latest: 3 of 8 layers done Reported 2s ago',
    );
    // The running record stays inside the dialog: the page still holds the review.
    expect(onChanged).not.toHaveBeenCalled();
    expect(screen.queryByTestId('action-receipt-waiting')).toBeNull();

    finish();
    await vi.advanceTimersByTimeAsync(0);
    expect(onChanged).toHaveBeenCalledWith(completed);
    expect(screen.queryByTestId('action-current-step')).toBeNull();
  });

  it('shows the current step in a dialog opened while the update is already running', () => {
    render(() => (
      <ActionReviewDialog
        detail={{
          ...waitingDetail(),
          currentStep: {
            message: 'Waiting for container health check...',
            reportedAt: new Date(Date.now() - 3 * 60 * 1000).toISOString(),
          },
        }}
        onClose={vi.fn()}
      />
    ));
    expect(screen.getByTestId('action-current-step')).toHaveTextContent(
      'Waiting for container health check... Reported 3 mins ago',
    );
  });

  it('explains connection loss calmly inside the waiting banner when execute fails into receipt_pending', async () => {
    const audit = makeAudit('resolved', '2099-01-01T00:00:00Z');
    audit.state = 'approved';
    const pending = waitingDetail(new Date().toISOString());
    vi.mocked(ResourceActionsAPI.executeAction).mockRejectedValueOnce(
      new Error('504 Gateway Timeout'),
    );
    vi.mocked(ResourceActionsAPI.getAction).mockResolvedValueOnce(pending);

    const [selected, setSelected] = createSignal(detail(audit));
    render(() => (
      <ActionReviewDialog detail={selected()} onClose={vi.fn()} onChanged={setSelected} />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Run action' }));
    expect(screen.getByText('Waiting for result')).toBeVisible();
    expect(screen.queryByText('Ready to run')).toBeNull();

    await waitFor(() => {
      expect(screen.getByTestId('action-receipt-waiting')).toBeVisible();
    });
    expect(screen.queryByText('Waiting for result')).toBeNull();
    expect(screen.getByTestId('action-receipt-waiting-note')).toHaveTextContent(
      /Pulse already sent this action once\. Checking automatically/,
    );
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByText('504 Gateway Timeout')).toBeNull();
  });
});

describe('the backup someone could go back to', () => {
  const now = Date.parse('2026-07-12T00:00:00Z');
  const daysAgo = (days: number) => new Date(now - days * 24 * 60 * 60 * 1000).toISOString();
  const note = (guestBackup?: { lastAt?: string }) => {
    vi.useFakeTimers();
    vi.setSystemTime(now);
    const audit = makeAudit('resolved', '2026-07-12T00:10:00Z');
    audit.request.capabilityName = 'install_os_updates';
    audit.resource = { id: 'ct', name: 'files', type: 'system-container', guestBackup };
    render(() => <ActionReviewDialog detail={detail(audit)} onClose={() => undefined} />);
    return screen.queryByTestId('action-guest-backup')?.textContent;
  };

  it('asks the operator to check a recent backup rather than promising a restore', () => {
    expect(note({ lastAt: daysAgo(3) })).toBe(
      'Last backup: 3 days ago. Before updating, check that you can restore this backup in Proxmox.',
    );
    expect(screen.getByTestId('action-guest-backup').className).not.toContain('amber');
  });

  it('warns about an old one', () => {
    expect(note({ lastAt: daysAgo(40) })).toContain('Consider making a backup in Proxmox first.');
    expect(screen.getByTestId('action-guest-backup').className).toContain('amber');
  });

  it.each([{}, { lastAt: daysAgo(-1) }])('warns when Pulse has not seen one: %j', (backup) => {
    expect(note(backup)).toContain('Pulse hasn’t seen a backup of this guest.');
    // It informs, and leaves the decision to the person.
    expect(screen.getByRole('button', { name: 'Approve' })).toBeEnabled();
  });

  it('says nothing about a machine that is not a Proxmox guest', () => {
    expect(note()).toBeUndefined();
  });
});
