import { cleanup, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { getPatrolAutonomySettings } from '@/api/patrol';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { SecurityAPI } from '@/api/security';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import type { ActionAuditRecord } from '@/types/actionAudit';
import Actions from '../../../pages/Actions';

vi.mock('@/api/resourceActions', () => ({
  ResourceActionsAPI: { listActions: vi.fn(), getAction: vi.fn() },
}));
vi.mock('@/api/security', () => ({ SecurityAPI: { getStatus: vi.fn() } }));
vi.mock('@/api/patrol', () => ({
  getPatrolAutonomySettings: vi.fn().mockResolvedValue({ effective_autonomy_level: 'approval' }),
}));
vi.mock('@/api/resources', () => ({
  ResourceAPI: { getResource: vi.fn().mockRejectedValue(new Error('not found')) },
}));

const sampleAudit: ActionAuditRecord = {
  id: 'act-1',
  createdAt: '2026-12-16T03:00:00Z',
  updatedAt: '2026-12-16T03:05:00Z',
  state: 'pending_approval',
  decisionRevision: 1,
  request: {
    requestId: 'req-1',
    resourceId: 'docker:host-1:web',
    capabilityName: 'update',
    reason: 'Update web container',
    requestedBy: 'patrol',
  },
  plan: {
    actionId: 'act-1',
    requestId: 'req-1',
    allowed: true,
    requiresApproval: true,
    approvalPolicy: 'none',
    rollbackAvailable: false,
    expiresAt: '2026-12-16T06:00:00Z',
    planHash: 'sha256:plan-1',
  },
  verificationOutcome: { status: 'unknown' },
};

const renderActions = () =>
  render(() => (
    <Router>
      <Route path="*" component={Actions} />
    </Router>
  ));

beforeEach(() => {
  window.history.replaceState(null, '', '/actions');
  vi.mocked(ResourceActionsAPI.listActions).mockResolvedValue({
    actions: [sampleAudit],
    count: 1,
    view: 'pending',
    readOnly: false,
  });
  vi.mocked(SecurityAPI.getStatus).mockResolvedValue({
    hasAuthentication: true,
    requiresAuth: true,
    settingsCapabilities: { authenticationWrite: false },
  } as Awaited<ReturnType<typeof SecurityAPI.getStatus>>);
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  syncSessionSettingsCapabilities({ requiresAuth: false });
  window.history.replaceState(null, '', '/');
});

describe('Actions access gating', () => {
  it('withholds action and patrol-autonomy reads when action approval access is absent', async () => {
    window.history.replaceState(null, '', '/actions?action=act-1');
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: {
        actionApprove: false,
        discoveryRead: false,
      } as never,
    });

    renderActions();

    expect(await screen.findByTestId('actions-access-restricted')).toBeVisible();
    expect(screen.getByText('Action review requires approval access')).toBeVisible();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Refresh actions' })).not.toBeInTheDocument();
    expect(screen.queryByRole('tablist', { name: 'Action views' })).not.toBeInTheDocument();
    expect(ResourceActionsAPI.listActions).not.toHaveBeenCalled();
    expect(ResourceActionsAPI.getAction).not.toHaveBeenCalled();
    expect(getPatrolAutonomySettings).not.toHaveBeenCalled();
  });

  it('loads actions while skipping patrol-autonomy reads for approve-only sessions without admin settings access', async () => {
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: {
        actionApprove: true,
        discoveryRead: false,
      } as never,
    });

    renderActions();

    expect(await screen.findByTestId('actions-queue')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Refresh actions' })).toBeVisible();
    expect(ResourceActionsAPI.listActions).toHaveBeenCalledWith('pending');
    expect(getPatrolAutonomySettings).not.toHaveBeenCalled();
  });

  it('loads actions and patrol autonomy when both approval and admin settings capabilities are granted', async () => {
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: {
        actionApprove: true,
        discoveryRead: true,
      } as never,
    });

    renderActions();

    expect(await screen.findByTestId('actions-queue')).toBeVisible();
    await waitFor(() => expect(getPatrolAutonomySettings).toHaveBeenCalledTimes(1));
    expect(ResourceActionsAPI.listActions).toHaveBeenCalledWith('pending');
  });
});
