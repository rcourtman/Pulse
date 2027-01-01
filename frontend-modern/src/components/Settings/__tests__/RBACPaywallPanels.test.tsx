import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { Route, Router } from '@solidjs/router';
import { Dynamic } from 'solid-js/web';

import { RolesPanel } from '../RolesPanel';
import { UserAssignmentsPanel } from '../UserAssignmentsPanel';

const hasFeatureMock = vi.fn();
const runtimeBlocked = vi.fn();
const getRuntimeLimitMock = vi.fn();
const loadLicenseStatusMock = vi.fn();
const loadCommercialPostureMock = vi.fn();
const startProTrialMock = vi.fn();
const commercialPostureMock = vi.fn();
const entitlementsMock = vi.fn();
const presentationPolicyHidesUpgradePromptsMock = vi.fn();
const getRolesMock = vi.fn();
const getUsersMock = vi.fn();
const getUserPermissionsMock = vi.fn();
const updateUserRolesMock = vi.fn();
const deleteUserMock = vi.fn();
const deleteRoleMock = vi.fn();
const notificationSuccessMock = vi.fn();
const notificationErrorMock = vi.fn();
const loggerErrorMock = vi.fn();
let runtimeReady = () => true;

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

vi.mock('@/stores/license', () => ({
  isRuntimeCapabilityBlocked: (...args: unknown[]) => runtimeBlocked(...args),
  getRuntimeLimit: (...args: unknown[]) => getRuntimeLimitMock(...args),
  hasFeature: (...args: unknown[]) => hasFeatureMock(...args),
  loadRuntimeCapabilities: (...args: unknown[]) => loadLicenseStatusMock(...args),
  runtimeCapabilitiesLoaded: () => runtimeReady(),
}));

vi.mock('@/stores/licenseCommercial', () => ({
  canOfferCommercialTrial: () => commercialPostureMock()?.trial_eligible !== false,
  commercialPosture: (...args: unknown[]) => commercialPostureMock(...args),
  getUpgradeActionDestination: (feature: string) => ({
    href: `https://example.com/upgrade?feature=${feature}`,
    external: true,
  }),
  getUpgradeActionUrlOrFallback: (feature: string) => `/upgrade?feature=${feature}`,
  loadCommercialPosture: (...args: unknown[]) => loadCommercialPostureMock(...args),
  loadRuntimeCapabilities: (...args: unknown[]) => loadCommercialPostureMock(...args),
  startProTrial: (...args: unknown[]) => startProTrialMock(...args),
  entitlements: (...args: unknown[]) => entitlementsMock(...args),
}));

vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyHidesUpgradePrompts: () => presentationPolicyHidesUpgradePromptsMock(),
  presentationPolicyHidesCommercialSurfaces: () => presentationPolicyHidesUpgradePromptsMock(),
}));

vi.mock('@/api/rbac', () => ({
  RBACAPI: {
    getRoles: (...args: unknown[]) => getRolesMock(...args),
    getUsers: (...args: unknown[]) => getUsersMock(...args),
    getUserPermissions: (...args: unknown[]) => getUserPermissionsMock(...args),
    updateUserRoles: (...args: unknown[]) => updateUserRolesMock(...args),
    deleteUser: (...args: unknown[]) => deleteUserMock(...args),
    saveRole: vi.fn(),
    deleteRole: (...args: unknown[]) => deleteRoleMock(...args),
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: (...args: unknown[]) => notificationSuccessMock(...args),
    error: (...args: unknown[]) => notificationErrorMock(...args),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: (...args: unknown[]) => loggerErrorMock(...args),
    debug: vi.fn(),
    warn: vi.fn(),
  },
}));

describe('RBAC paywall settings panels', () => {
  beforeEach(() => {
    runtimeReady = () => true;
    hasFeatureMock.mockReset();
    runtimeBlocked.mockReset().mockReturnValue(false);
    getRuntimeLimitMock.mockReset();
    loadLicenseStatusMock.mockReset();
    loadCommercialPostureMock.mockReset();
    startProTrialMock.mockReset();
    commercialPostureMock.mockReset();
    entitlementsMock.mockReset();
    presentationPolicyHidesUpgradePromptsMock.mockReset();
    getRolesMock.mockReset();
    getUsersMock.mockReset();
    getUserPermissionsMock.mockReset();
    updateUserRolesMock.mockReset();
    deleteUserMock.mockReset();
    deleteRoleMock.mockReset();
    notificationSuccessMock.mockReset();
    notificationErrorMock.mockReset();
    loggerErrorMock.mockReset();

    hasFeatureMock.mockReturnValue(true);
    getRuntimeLimitMock.mockReturnValue(undefined);
    loadLicenseStatusMock.mockResolvedValue(undefined);
    loadCommercialPostureMock.mockResolvedValue(undefined);
    startProTrialMock.mockResolvedValue({ outcome: 'started' });
    commercialPostureMock.mockReturnValue({ trial_eligible: false });
    entitlementsMock.mockReturnValue({ trial_eligible: false });
    presentationPolicyHidesUpgradePromptsMock.mockReturnValue(false);
    getRolesMock.mockResolvedValue([
      {
        id: 'admin',
        name: 'Admin',
        description: 'Full access',
        permissions: [{ action: 'read', resource: 'alerts' }],
        isBuiltIn: true,
      },
    ]);
    getUsersMock.mockResolvedValue([
      {
        username: 'alice',
        roleIds: ['admin'],
      },
    ]);
    getUserPermissionsMock.mockResolvedValue([]);
    updateUserRolesMock.mockResolvedValue(undefined);
    deleteUserMock.mockResolvedValue(undefined);
    deleteRoleMock.mockResolvedValue(undefined);
  });

  afterEach(() => {
    cleanup();
  });

  it.each([
    ['Roles', RolesPanel, 'Your license includes custom roles.'],
    ['Users', UserAssignmentsPanel, 'Your license includes user access controls.'],
  ] as const)(
    'sends a licensed %s user to the runtime switch without another purchase',
    async (_, Panel, message) => {
      hasFeatureMock.mockReturnValue(false);
      runtimeBlocked.mockImplementation(
        (feature, reason) => feature === 'rbac' && reason === 'paid_runtime_required',
      );

      render(() => (
        <Router>
          <Route path="/" component={() => <Panel />} />
        </Router>
      ));
      const action = await screen.findByRole('link', { name: 'Switch to Pulse Pro' });
      expect(action).toHaveAttribute('href', '/settings/pulse-intelligence/billing/plan');
      expect(action).not.toHaveAttribute('target');
      expect(screen.getByText(message, { exact: false })).toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'View plans' })).toBeNull();
      expect(getRolesMock).not.toHaveBeenCalled();
      expect(getUsersMock).not.toHaveBeenCalled();
      expect(loadCommercialPostureMock).not.toHaveBeenCalled();
    },
  );

  it('keeps runtime instructions out of hidden commercial sessions', async () => {
    hasFeatureMock.mockReturnValue(false);
    runtimeBlocked.mockReturnValue(true);
    presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);
    render(() => <RolesPanel />);
    expect(await screen.findByText('Custom Roles')).toBeInTheDocument();
    expect(screen.queryByText(/Pulse Pro runtime required/)).toBeNull();
    expect(screen.queryByRole('link', { name: 'Switch to Pulse Pro' })).toBeNull();
  });

  it('shows the roles paywall for free entitlements and does not load RBAC roles', async () => {
    hasFeatureMock.mockImplementation((feature: string) => feature !== 'rbac');

    render(() => <RolesPanel />);

    await waitFor(() => {
      expect(screen.getByText('Custom Roles')).toBeInTheDocument();
    });

    expect(screen.getByRole('link', { name: 'View plans' })).toHaveAttribute(
      'href',
      'https://example.com/upgrade?feature=rbac',
    );
    expect(screen.getByRole('button', { name: 'New Role' })).toBeDisabled();
    expect(getRolesMock).not.toHaveBeenCalled();
  });

  it('keeps RBAC upgrade actions quiet when self-hosted upgrade prompts are hidden', async () => {
    hasFeatureMock.mockImplementation((feature: string) => feature !== 'rbac');
    presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);

    render(() => <RolesPanel />);

    await waitFor(() => {
      expect(screen.getByText('Custom Roles')).toBeInTheDocument();
    });

    expect(screen.queryByText('Custom Roles (Pro)')).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'View plans' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Start trial' })).not.toBeInTheDocument();
    expect(getRolesMock).not.toHaveBeenCalled();
  });

  it('loads roles when the RBAC entitlement is granted', async () => {
    render(() => <RolesPanel />);

    await waitFor(() => {
      expect(screen.getByText('Admin')).toBeInTheDocument();
    });

    expect(screen.queryByText('Custom Roles (Pro)')).not.toBeInTheDocument();
    expect(getRolesMock).toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'New Role' })).not.toBeDisabled();
  });

  it('offers the role restart only after entitlement admits an active read', async () => {
    const [ready, setReady] = createSignal(false);
    runtimeReady = ready;
    const pending = deferred<[]>();
    getRolesMock.mockReturnValueOnce(pending.promise);
    render(() => <RolesPanel canManage />);

    expect(screen.getByText('Loading roles…')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Restart role check' })).toBeNull();
    expect(getRolesMock).not.toHaveBeenCalled();
    setReady(true);
    expect(await screen.findByRole('button', { name: 'Restart role check' })).toBeEnabled();
    const original = getRolesMock.mock.calls[0][0].signal;

    setReady(false);
    expect(original.aborted).toBe(true);
    expect(screen.queryByRole('button', { name: 'Restart role check' })).toBeNull();
    pending.resolve([]);
    await pending.promise;
    expect(screen.queryByText('No roles available.')).toBeNull();
    expect(screen.getByRole('button', { name: 'New Role' })).toBeDisabled();
    expect(getRolesMock).toHaveBeenCalledTimes(1);
  });

  it('does not carry a rejected role ID or draft to a different reader', async () => {
    const [reader, setReader] = createSignal('first-reader');
    render(() => <RolesPanel currentUser={reader()} canManage />);
    await screen.findByText('Admin');
    fireEvent.click(screen.getByRole('button', { name: 'New Role' }));
    const dialog = within(screen.getByRole('dialog', { name: 'New role' }));
    fireEvent.input(dialog.getByLabelText('Role ID'), { target: { value: ' Admin ' } });
    const name = dialog.getByLabelText('Role Name') as HTMLInputElement;
    fireEvent.input(name, { target: { value: 'Draft for first reader' } });
    fireEvent.submit(name.form!);
    expect(dialog.getByRole('alert')).toHaveTextContent('Role ID already exists: admin');

    getRolesMock.mockResolvedValueOnce([
      {
        id: 'peer',
        name: 'Peer role',
        description: '',
        permissions: [{ action: 'read', resource: 'nodes' }],
      },
    ]);
    setReader('second-reader');
    await screen.findByText('Peer role');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByText(/Role ID already exists/)).not.toBeInTheDocument();
    expect(screen.queryByText('Admin')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'New Role' }));
    const fresh = within(screen.getByRole('dialog', { name: 'New role' }));
    expect(fresh.getByLabelText('Role ID')).toHaveValue('');
    expect(fresh.getByLabelText('Role Name')).toHaveValue('');
    expect(fresh.queryByRole('alert')).not.toBeInTheDocument();
    expect(getRolesMock).toHaveBeenCalledTimes(2);
  });

  it('keeps complete saved grants in each role-list projection, including read-only roles', async () => {
    const permissions = [
      { action: '*', resource: '*' },
      { action: 'read', resource: 'nodes' },
      { action: 'read', resource: 'resource_beyond_the_editor_shortcuts' },
    ];
    getRolesMock.mockResolvedValueOnce([
      {
        id: 'auditor',
        name: 'Saved auditor',
        description: 'Review only',
        permissions,
        isBuiltIn: true,
      },
      {
        id: 'draft',
        name: 'Draft role',
        description: 'Not configured',
        permissions: [],
        isBuiltIn: false,
      },
    ]);

    render(() => <RolesPanel />);

    const auditorName = await screen.findByText('Saved auditor');
    const auditor = within(auditorName.closest('tr')!);
    // CSS chooses the phone identity cell or desktop column; every projection
    // must retain every grant rather than a count or an editable-only summary.
    const lists = auditor.getAllByRole('list', {
      name: 'Permissions for Saved auditor (Role ID: auditor)',
    });
    for (const list of lists) {
      expect(within(list).getAllByRole('listitem')).toHaveLength(permissions.length);
      for (const permission of permissions) {
        expect(
          within(list).getByText(`${permission.action}:${permission.resource}`),
        ).toBeInTheDocument();
      }
    }
    expect(auditor.getByText('Read-only')).toBeInTheDocument();
    expect(auditor.queryByRole('button')).not.toBeInTheDocument();
    const draft = within(screen.getByText('Draft role').closest('tr')!);
    expect(draft.getAllByText('No permissions').length).toBeGreaterThan(0);
    expect(draft.queryByRole('list')).not.toBeInTheDocument();
    expect(
      draft.getByRole('button', { name: 'Edit role Draft role (Role ID: draft)' }),
    ).toBeEnabled();
    expect(
      draft.getByRole('button', { name: 'Delete role Draft role (Role ID: draft)' }),
    ).toBeEnabled();
    expect(getRolesMock).toHaveBeenCalledTimes(1);
  });

  it('keeps editable role actions touch-sized on mobile', async () => {
    getRolesMock.mockResolvedValueOnce([
      {
        id: 'operator',
        name: 'Operator',
        description: 'Operational access',
        permissions: [{ action: 'read', resource: 'alerts' }],
        isBuiltIn: false,
      },
    ]);

    render(() => <RolesPanel />);

    const edit = await screen.findByRole('button', {
      name: 'Edit role Operator (Role ID: operator)',
    });
    // The negative margin keeps the 44px phone target inside the row's
    // existing height, so custom roles line up with built-in ones.
    expect(edit).toHaveClass(
      '-my-2',
      'min-h-11',
      'min-w-11',
      'sm:my-0',
      'sm:min-h-0',
      'sm:min-w-0',
    );
    expect(
      screen.getByRole('button', { name: 'Delete role Operator (Role ID: operator)' }),
    ).toHaveClass('-my-2', 'sm:my-0', 'min-h-11', 'min-w-11', 'sm:min-h-0', 'sm:min-w-0');
  });

  it('shows the saved ID beside same-name role choices without changing saved-permission or kept-ID meaning', async () => {
    hasFeatureMock.mockReturnValue(true);
    const common = {
      name: 'Fleet auditor',
      description: 'Saved policy',
      permissions: [{ action: 'read', resource: 'nodes' }],
    };
    getRolesMock.mockResolvedValue([
      { ...common, id: 'fleet/north' },
      { ...common, id: 'fleet/south' },
    ]);
    getUsersMock.mockResolvedValue([
      { username: 'operator', roleIds: ['fleet/north', 'fleet/south', 'saved/unlisted'] },
    ]);
    getUserPermissionsMock.mockResolvedValue([{ action: 'read', resource: 'nodes' }]);
    render(() => <UserAssignmentsPanel currentUser="maintainer" canManage />);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for operator' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Manage access: operator' }));
    for (const id of ['fleet/north', 'fleet/south']) {
      const choices = dialog.getAllByRole('checkbox', {
        name: `Fleet auditor (Role ID: ${id}) Saved policy`,
      });
      expect(choices).toHaveLength(1);
      expect(choices[0]).toBeChecked();
      expect(dialog.getByText(id)).toBeInTheDocument();
    }
    expect(await dialog.findByText('nodes')).toBeInTheDocument();
    expect(
      dialog.getByText(
        'This summary can omit duplicate and inherited rules. Review individual rules in Roles. Unsaved role selections are not included. This is not an access check for a specific resource.',
      ),
    ).toBeInTheDocument();
    expect(
      within(dialog.getByRole('list', { name: 'Kept saved role IDs' })).getByText('saved/unlisted'),
    ).toBeInTheDocument();
    expect(dialog.getAllByRole('checkbox')).toHaveLength(2);
    expect(updateUserRolesMock).not.toHaveBeenCalled();
  });

  it('fails closed with a persistent retry notice when roles cannot be read', async () => {
    getRolesMock.mockRejectedValueOnce(
      Object.assign(new Error('RBAC data could not be loaded'), {
        status: 503,
        code: 'rbac_store_unavailable',
      }),
    );

    render(() => <RolesPanel />);

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('Failed to load roles');
    });
    expect(screen.getByRole('button', { name: 'New Role' })).toBeDisabled();
    expect(notificationErrorMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(screen.getByText('Admin')).toBeInTheDocument();
    });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('replaces uncertain confirmations with focused, read-only recovery in the consuming panel', async () => {
    const north = {
      id: 'fleet-auditor',
      name: 'Fleet auditor',
      description: 'Synthetic role',
      permissions: [{ action: 'read', resource: 'nodes' }],
      createdAt: '2026-11-01',
    };
    getRolesMock.mockResolvedValue([north]);
    deleteRoleMock.mockRejectedValueOnce(new Error('PRIVATE DETAIL'));
    render(() => <RolesPanel currentUser="reader-a" canManage={true} />);
    fireEvent.click(
      await screen.findByRole('button', {
        name: `Delete role ${north.name} (Role ID: ${north.id})`,
      }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: `Delete role: ${north.name} (Role ID: ${north.id})`,
    });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Delete Role' }));
    const notice = await screen.findByRole('alert');
    expect(notice).toHaveTextContent('could not be confirmed');
    expect(notice).not.toHaveTextContent('PRIVATE');
    await waitFor(() => expect(notice).toHaveFocus());
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByText('No roles available.')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'New Role' })).toBeDisabled();
    expect(getRolesMock).toHaveBeenCalledTimes(1);
    getRolesMock.mockRejectedValueOnce(new Error('PRIVATE READ DETAIL'));
    fireEvent.click(screen.getByRole('button', { name: 'Check saved roles' }));
    expect(await screen.findByText('Failed to load roles')).toBeInTheDocument();
    expect(notice).toHaveTextContent('could not be confirmed');
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
    getRolesMock.mockResolvedValueOnce([]);
    fireEvent.click(screen.getByRole('button', { name: 'Check saved roles' }));
    expect(await screen.findByText('No roles available.')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'New Role' })).not.toBeDisabled();
    expect(deleteRoleMock).toHaveBeenCalledTimes(1);
  });

  it('keeps the rendered pending User Access dialog across unchanged status and shows its uncertain outcome', async () => {
    const [status, setStatus] = createSignal({ user: 'operator-a', allowed: true });
    const pending = deferred<void>();
    updateUserRolesMock.mockReturnValueOnce(pending.promise);
    getUserPermissionsMock.mockRejectedValueOnce(new Error('Synthetic unread permissions'));
    const panelProps = () => ({ currentUser: status().user, canManage: status().allowed });
    render(() => <Dynamic component={UserAssignmentsPanel} {...panelProps()} />);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
    const dialog = await screen.findByRole('dialog', { name: 'Manage access: alice' });
    await within(dialog).findByRole('button', { name: 'Retry saved permissions' });
    fireEvent.click(within(dialog).getByRole('checkbox', { name: /Admin/ }));
    fireEvent.click(within(dialog).getByRole('button', { name: 'Save Changes' }));
    expect(within(dialog).getByRole('button', { name: 'Applying...' })).toBeDisabled();
    const signal = updateUserRolesMock.mock.calls[0][2].signal;
    setStatus({ user: 'operator-a', allowed: true });
    await waitFor(() =>
      expect(within(dialog).getByRole('button', { name: 'Applying...' })).toBeDisabled(),
    );
    const editor = within(dialog);
    const choice = editor.getByRole('checkbox', { name: /Admin/ });
    for (const control of [
      choice,
      editor.getByRole('button', { name: 'Cancel' }),
      editor.getByRole('button', { name: 'Close user assignments' }),
      editor.getByRole('button', { name: 'Retry saved permissions' }),
    ]) {
      expect(control).toBeDisabled();
      control.click();
    }
    expect(choice).not.toBeChecked();
    expect(getUserPermissionsMock).toHaveBeenCalledTimes(1);
    expect(updateUserRolesMock).toHaveBeenCalledTimes(1);
    expect(dialog).toBeInTheDocument();
    expect(signal.aborted).toBe(false);
    expect(getUsersMock).toHaveBeenCalledTimes(1);
    pending.reject(Object.assign(new Error('Synthetic lost reply'), { status: 503 }));
    await waitFor(() =>
      expect(screen.getByRole('alert')).toHaveTextContent('could not be confirmed'),
    );
    const warning = await screen.findByRole('alert');
    expect(warning).toHaveTextContent('could not be confirmed');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    setStatus({ user: 'operator-a', allowed: true });
    await waitFor(() => expect(warning).toHaveFocus());
    expect(screen.getByRole('button', { name: 'Check saved access' })).toBeInTheDocument();
    expect(getUsersMock).toHaveBeenCalledTimes(1);
    getUsersMock.mockResolvedValueOnce([]);
    fireEvent.click(screen.getByRole('button', { name: 'Check saved access' }));
    expect(await screen.findByText('No users yet')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(updateUserRolesMock).toHaveBeenCalledTimes(1);
  });

  it('shows the user assignments paywall for free entitlements and does not load users', async () => {
    hasFeatureMock.mockImplementation((feature: string) => feature !== 'rbac');

    render(() => <UserAssignmentsPanel />);

    await waitFor(() => {
      expect(screen.getByText('Centralized Access Control')).toBeInTheDocument();
    });

    expect(screen.getByRole('link', { name: 'View plans' })).toHaveAttribute(
      'href',
      'https://example.com/upgrade?feature=rbac',
    );
    expect(screen.getByPlaceholderText('Search users...')).toBeDisabled();
    expect(getUsersMock).not.toHaveBeenCalled();
    expect(getRolesMock).not.toHaveBeenCalled();
  });

  it('keeps Save Changes disabled until role membership differs from the admitted account', async () => {
    render(() => <UserAssignmentsPanel />);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Manage access: alice' }));
    const save = dialog.getByRole('button', { name: 'Save Changes' });
    const admin = dialog.getByRole('checkbox', { name: /Admin/ });
    expect(save).toBeDisabled();
    fireEvent.click(save);
    expect(updateUserRolesMock).not.toHaveBeenCalled();
    fireEvent.click(admin);
    expect(save).toBeEnabled();
    fireEvent.click(admin);
    expect(save).toBeDisabled();
    fireEvent.click(save);
    expect(updateUserRolesMock).not.toHaveBeenCalled();
    expect(getUsersMock).toHaveBeenCalledTimes(1);
    expect(dialog.getByRole('button', { name: 'Cancel' })).toBeEnabled();
    expect(dialog.getByRole('button', { name: 'Close user assignments' })).toBeEnabled();
  });

  it('identifies pending additions and removals by exact role and clears them when reverted', async () => {
    const north = {
      id: 'north/monitor',
      name: 'Fleet role',
      description: 'Read alerts in the North region only.',
      permissions: [],
    };
    const south = {
      id: 'south/operate',
      name: north.name,
      description: 'Operate workloads in the South region only.',
      permissions: [],
    };
    getRolesMock.mockResolvedValue([north, south]);
    getUsersMock.mockResolvedValue([{ username: 'alice', roleIds: [north.id, 'unlisted-role'] }]);
    getUserPermissionsMock.mockResolvedValue([{ action: 'read', resource: 'alerts' }]);
    render(() => <UserAssignmentsPanel />);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Manage access: alice' }));
    const remove = dialog.getByRole('checkbox', { name: /north\/monitor/ });
    const add = dialog.getByRole('checkbox', { name: /south\/operate/ });
    const save = dialog.getByRole('button', { name: 'Save Changes' });
    expect(remove).toBeChecked();
    expect(add).not.toBeChecked();
    expect(remove).not.toHaveAccessibleDescription();
    expect(add).not.toHaveAccessibleDescription();

    fireEvent.click(remove);
    fireEvent.click(add);
    expect(remove).not.toBeChecked();
    expect(add).toBeChecked();
    expect(remove).toHaveAccessibleDescription('Remove on save');
    expect(add).toHaveAccessibleDescription('Add on save');
    const saved = within(dialog.getByRole('region', { name: 'Saved permissions' }));
    const rules = await saved.findByRole('list', { name: 'Returned rules' });
    expect(rules).toHaveTextContent('read:alerts');
    expect(saved.getByText('unlisted-role')).toBeVisible();
    expect(save).toBeEnabled();
    expect(updateUserRolesMock).not.toHaveBeenCalled();

    fireEvent.click(remove);
    fireEvent.click(add);
    expect(remove).not.toHaveAccessibleDescription();
    expect(add).not.toHaveAccessibleDescription();
    expect(save).toBeDisabled();
    expect(updateUserRolesMock).not.toHaveBeenCalled();
  });

  it('conservatively treats changed duplicate counts as a changed draft without sorting the payload', async () => {
    getUsersMock.mockResolvedValue([{ username: 'alice', roleIds: ['admin', 'admin'] }]);
    render(() => <UserAssignmentsPanel />);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Manage access: alice' }));
    const save = dialog.getByRole('button', { name: 'Save Changes' });
    const admin = dialog.getByRole('checkbox', { name: /Admin/ });
    expect(save).toBeDisabled();
    fireEvent.click(admin);
    expect(admin).toHaveAccessibleDescription('Remove on save');
    fireEvent.click(admin);
    expect(admin).toBeChecked();
    expect(admin).toHaveAccessibleDescription('Change role entries from 2 to 1 on save');
    expect(save).toBeEnabled();
    fireEvent.click(save);
    await waitFor(() =>
      expect(updateUserRolesMock).toHaveBeenCalledExactlyOnceWith(
        'alice',
        ['admin'],
        expect.objectContaining({ expectedOrgID: 'default', retry: false }),
      ),
    );
  });

  it('loads user assignments when the RBAC entitlement is granted', async () => {
    render(() => <UserAssignmentsPanel />);

    await waitFor(() => {
      expect(screen.getByText('alice')).toBeInTheDocument();
    });

    expect(screen.queryByText('Centralized Access Control (Pro)')).not.toBeInTheDocument();
    expect(getUsersMock).toHaveBeenCalled();
    expect(getRolesMock).toHaveBeenCalled();
    expect(screen.getByPlaceholderText('Search users...')).not.toBeDisabled();
    expect(screen.getByRole('button', { name: 'Manage access for alice' })).toHaveClass(
      'min-h-11',
      'sm:min-h-9',
    );
  });

  const searchUsers = [
    {
      username: 'sso:oidc:fixture:alice-001',
      displayName: 'Alice Example',
      email: 'alice@example.invalid',
      providerType: 'oidc',
      providerId: 'Engineering',
      roleIds: ['admin'],
    },
    { username: 'bob', displayName: 'Bob Operator', roleIds: [] },
  ];

  it('distinguishes a filtered directory from no users and clears the filter without a request', async () => {
    getUsersMock.mockResolvedValue(searchUsers);
    render(() => <UserAssignmentsPanel />);
    await screen.findByRole('button', {
      name: 'Manage access for Alice Example (sso:oidc:fixture:alice-001)',
    });
    const search = screen.getByRole('textbox', { name: 'Search users...' });
    fireEvent.input(search, { target: { value: 'absent-user' } });

    expect(screen.getByRole('heading', { name: 'No matching users' })).toBeInTheDocument();
    expect(screen.getByRole('status', { name: 'User search results' })).toHaveTextContent(
      'Showing 0 of 2 users',
    );
    expect(screen.queryByText('No users yet')).not.toBeInTheDocument();
    expect(screen.queryByText('Configure SSO in Security settings')).not.toBeInTheDocument();
    expect(screen.queryByText('Users sync on first login')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Manage access for/ })).not.toBeInTheDocument();
    const showAll = screen.getByRole('button', { name: 'Show all users' });
    showAll.focus();
    fireEvent.click(showAll);

    expect(search).toHaveValue('');
    expect(search).toHaveFocus();
    expect(screen.getAllByRole('button', { name: /Manage access for/ })).toHaveLength(2);
    expect(screen.getByRole('status', { name: 'User search results' })).toHaveTextContent(
      /^2 users$/,
    );
    expect(getUsersMock).toHaveBeenCalledTimes(1);
    expect(getRolesMock).toHaveBeenCalledTimes(1);
    expect(getUserPermissionsMock).not.toHaveBeenCalled();
    expect(updateUserRolesMock).not.toHaveBeenCalled();
    expect(deleteUserMock).not.toHaveBeenCalled();
  });

  it.each([
    '  ALICE EXAMPLE  ',
    ' ALICE@EXAMPLE.INVALID ',
    '  alice-001 ',
    ' OIDC ',
    ' Engineering ',
  ])('searches identity metadata with a trimmed, case-insensitive query: %s', async (query) => {
    getUsersMock.mockResolvedValue(searchUsers);
    render(() => <UserAssignmentsPanel />);
    await screen.findByRole('button', {
      name: 'Manage access for Alice Example (sso:oidc:fixture:alice-001)',
    });
    fireEvent.input(screen.getByRole('textbox', { name: 'Search users...' }), {
      target: { value: query },
    });
    expect(screen.getAllByRole('button', { name: /Manage access for/ })).toHaveLength(1);
    expect(
      screen.getByRole('button', {
        name: 'Manage access for Alice Example (sso:oidc:fixture:alice-001)',
      }),
    ).toBeEnabled();
    expect(screen.getByRole('status', { name: 'User search results' })).toHaveTextContent(
      'Showing 1 of 2 users',
    );
    expect(getUsersMock).toHaveBeenCalledTimes(1);
    expect(getRolesMock).toHaveBeenCalledTimes(1);
  });

  it('keeps a whitespace-only search unfiltered and reports a singular user correctly', async () => {
    render(() => <UserAssignmentsPanel />);
    await screen.findByRole('button', { name: 'Manage access for alice' });
    fireEvent.input(screen.getByRole('textbox', { name: 'Search users...' }), {
      target: { value: '   ' },
    });
    expect(screen.getByRole('button', { name: 'Manage access for alice' })).toBeInTheDocument();
    expect(screen.getByRole('status', { name: 'User search results' })).toHaveTextContent(
      /^1 user$/,
    );
  });

  it('keeps first-login guidance for an accepted empty directory, even with a query', async () => {
    getUsersMock.mockResolvedValue([]);
    render(() => <UserAssignmentsPanel />);
    await screen.findByRole('heading', { name: 'No users yet' });
    fireEvent.input(screen.getByRole('textbox', { name: 'Search users...' }), {
      target: { value: 'alice' },
    });
    expect(screen.getByText('Configure SSO in Security settings')).toBeInTheDocument();
    expect(screen.getByText('Users sync on first login')).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'No matching users' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Show all users' })).not.toBeInTheDocument();
    expect(screen.queryByRole('status', { name: 'User search results' })).not.toBeInTheDocument();
  });

  it('never presents a pending or failed directory read as a search result or empty account list', async () => {
    const pending = deferred<typeof searchUsers>();
    getUsersMock.mockReturnValueOnce(pending.promise);
    render(() => <UserAssignmentsPanel />);
    fireEvent.input(screen.getByRole('textbox', { name: 'Search users...' }), {
      target: { value: 'alice' },
    });
    expect(screen.queryByRole('status', { name: 'User search results' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: /No (matching )?users/ })).not.toBeInTheDocument();
    pending.reject(new Error('synthetic unavailable'));
    await screen.findByText('Failed to load user assignments');
    expect(screen.queryByRole('status', { name: 'User search results' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: /No (matching )?users/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Show all users' })).not.toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Search users...' })).toBeDisabled();
  });

  it('withdraws search counts and recovery actions with the current reader', async () => {
    getUsersMock.mockResolvedValue(searchUsers);
    const [canManage, setCanManage] = createSignal(true);
    render(() => <UserAssignmentsPanel canManage={canManage()} />);
    await screen.findByRole('button', {
      name: 'Manage access for Alice Example (sso:oidc:fixture:alice-001)',
    });
    fireEvent.input(screen.getByRole('textbox', { name: 'Search users...' }), {
      target: { value: 'absent-user' },
    });
    expect(screen.getByRole('status', { name: 'User search results' })).toHaveTextContent(
      'Showing 0 of 2 users',
    );
    setCanManage(false);
    await screen.findByText('User access is unavailable for this session.');
    expect(screen.queryByRole('status', { name: 'User search results' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Show all users' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: /No (matching )?users/ })).not.toBeInTheDocument();
  });

  it('withdraws a pending User Access restart on loss of management capability', async () => {
    const pending = deferred<unknown[]>();
    getRolesMock.mockReturnValueOnce(pending.promise);
    const [canManage, setCanManage] = createSignal(true);
    render(() => <UserAssignmentsPanel canManage={canManage()} />);
    const restart = await screen.findByRole('button', { name: 'Restart loading' });
    const { signal } = getRolesMock.mock.calls[0][0];

    setCanManage(false);
    await screen.findByText('User access is unavailable for this session.');
    expect(restart).not.toBeInTheDocument();
    expect(signal.aborted).toBe(true);
    fireEvent.click(restart);
    pending.resolve([]);
    await pending.promise;
    expect(screen.queryByRole('button', { name: /Manage access for/ })).not.toBeInTheDocument();
    expect(getUsersMock).toHaveBeenCalledTimes(1);
    expect(getRolesMock).toHaveBeenCalledTimes(1);
    expect(updateUserRolesMock).not.toHaveBeenCalled();
    expect(deleteUserMock).not.toHaveBeenCalled();
  });

  it('clears the previous user permissions during a new read and reports failure as unknown', async () => {
    const pending = deferred<{ action: string; resource: string }[]>();
    getUsersMock.mockResolvedValue([
      { username: 'alice', roleIds: ['admin'] },
      { username: 'bob', roleIds: [] },
    ]);
    getUserPermissionsMock
      .mockResolvedValueOnce([{ action: 'write', resource: 'private-alice-resource' }])
      .mockReturnValueOnce(pending.promise);
    render(() => <UserAssignmentsPanel />);

    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
    const aliceDialog = await screen.findByRole('dialog', { name: 'Manage access: alice' });
    expect(await within(aliceDialog).findByText('private-alice-resource')).toBeInTheDocument();
    fireEvent.click(within(aliceDialog).getByRole('button', { name: 'Cancel' }));
    fireEvent.click(screen.getByRole('button', { name: 'Manage access for bob' }));
    const bobDialog = await screen.findByRole('dialog', { name: 'Manage access: bob' });

    expect(
      within(bobDialog).getByRole('status', { name: 'Loading saved permissions' }),
    ).toBeInTheDocument();
    expect(within(bobDialog).queryByText('private-alice-resource')).not.toBeInTheDocument();
    pending.reject(new Error('private-provider-detail'));
    expect(await within(bobDialog).findByRole('alert')).toHaveTextContent('Access is unknown');
    expect(bobDialog).not.toHaveTextContent('private-provider-detail');
    expect(bobDialog).not.toHaveTextContent('No effective permissions');
    expect(bobDialog).not.toHaveTextContent('private-alice-resource');
    expect(updateUserRolesMock).not.toHaveBeenCalled();
    expect(deleteUserMock).not.toHaveBeenCalled();
  });

  it('retries or restarts only saved permissions without changing unsaved roles', async () => {
    const pending = deferred<{ action: string; resource: string }[]>();
    const replacement = deferred<{ action: string; resource: string }[]>();
    getRolesMock.mockResolvedValue([
      { id: 'admin', name: 'Admin', description: 'Full access', permissions: [] },
      { id: 'viewer', name: 'Viewer', description: 'Read only', permissions: [] },
    ]);
    getUserPermissionsMock
      .mockRejectedValueOnce(new Error('feature not included in license: private detail'))
      .mockReturnValueOnce(pending.promise)
      .mockReturnValueOnce(replacement.promise);
    render(() => <UserAssignmentsPanel />);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
    const dialog = await screen.findByRole('dialog', { name: 'Manage access: alice' });
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Access is unknown');
    expect(dialog).not.toHaveTextContent('private detail');
    fireEvent.click(within(dialog).getByRole('checkbox', { name: /Admin/ }));
    fireEvent.click(within(dialog).getByRole('checkbox', { name: /Viewer/ }));
    fireEvent.click(within(dialog).getByRole('button', { name: 'Retry saved permissions' }));
    expect(
      within(dialog).getByRole('status', { name: 'Loading saved permissions' }),
    ).toBeInTheDocument();
    expect(
      within(dialog).queryByRole('button', { name: 'Retry saved permissions' }),
    ).not.toBeInTheDocument();
    expect(getUserPermissionsMock).toHaveBeenCalledTimes(2);
    const retiredSignal = getUserPermissionsMock.mock.calls[1][1].signal;
    fireEvent.click(within(dialog).getByRole('button', { name: 'Restart saved permissions' }));
    expect(getUserPermissionsMock).toHaveBeenCalledTimes(3);
    expect(retiredSignal.aborted).toBe(true);
    expect(getRolesMock).toHaveBeenCalledTimes(1);
    expect(getUsersMock).toHaveBeenCalledTimes(1);
    expect(getUserPermissionsMock).toHaveBeenLastCalledWith(
      'alice',
      expect.objectContaining({
        expectedOrgID: 'default',
        retry: false,
        signal: expect.any(AbortSignal),
      }),
    );
    replacement.resolve([{ action: 'read', resource: 'alerts' }]);
    expect(await within(dialog).findByText('alerts')).toBeInTheDocument();
    pending.reject(new Error('late superseded result'));
    await pending.promise.catch(() => undefined);
    expect(within(dialog).getByText('alerts')).toBeInTheDocument();
    expect(within(dialog).queryByRole('alert')).not.toBeInTheDocument();
    expect(within(dialog).getByRole('checkbox', { name: /Admin/ })).not.toBeChecked();
    expect(within(dialog).getByRole('checkbox', { name: /Viewer/ })).toBeChecked();
    expect(updateUserRolesMock).not.toHaveBeenCalled();
    expect(deleteUserMock).not.toHaveBeenCalled();

    fireEvent.click(within(dialog).getByRole('button', { name: 'Save Changes' }));
    await waitFor(() =>
      expect(updateUserRolesMock).toHaveBeenCalledWith(
        'alice',
        ['viewer'],
        expect.objectContaining({
          expectedOrgID: 'default',
          retry: false,
          signal: expect.any(AbortSignal),
        }),
      ),
    );
    expect(updateUserRolesMock).toHaveBeenCalledTimes(1);
  });

  it('describes accepted empty permissions as saved state, not the result of unsaved changes', async () => {
    render(() => <UserAssignmentsPanel />);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
    const dialog = await screen.findByRole('dialog', { name: 'Manage access: alice' });
    expect(
      await within(dialog).findByText("No permissions were returned for this user's saved roles."),
    ).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole('checkbox', { name: /Admin/ }));
    expect(dialog).toHaveTextContent('Unsaved role selections are not included.');
    expect(dialog).not.toHaveTextContent('This user will have no access.');
    expect(dialog).not.toHaveTextContent('Effective Permissions Preview');
  });

  it.each(['success', 'failure'])(
    'ignores an obsolete %s while another user permissions read is pending',
    async (outcome) => {
      const oldRead = deferred<{ action: string; resource: string }[]>();
      const currentRead = deferred<{ action: string; resource: string }[]>();
      getUsersMock.mockResolvedValue([
        { username: 'alice', roleIds: ['admin'] },
        { username: 'bob', roleIds: [] },
      ]);
      getUserPermissionsMock
        .mockReturnValueOnce(oldRead.promise)
        .mockReturnValueOnce(currentRead.promise);
      render(() => <UserAssignmentsPanel />);
      fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
      fireEvent.click(
        within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }),
      );
      fireEvent.click(screen.getByRole('button', { name: 'Manage access for bob' }));
      const dialog = await screen.findByRole('dialog', { name: 'Manage access: bob' });
      if (outcome === 'success')
        oldRead.resolve([{ action: 'write', resource: 'private-alice-resource' }]);
      else oldRead.reject(new Error('private old read failure'));
      await oldRead.promise.catch(() => undefined);

      expect(
        within(dialog).getByRole('status', { name: 'Loading saved permissions' }),
      ).toBeInTheDocument();
      expect(dialog).not.toHaveTextContent('private-alice-resource');
      expect(dialog).not.toHaveTextContent('No effective permissions');
      expect(within(dialog).queryByRole('alert')).not.toBeInTheDocument();
      currentRead.resolve([{ action: 'read', resource: 'bob-resource' }]);
      expect(await within(dialog).findByText('bob-resource')).toBeInTheDocument();
      expect(dialog).not.toHaveTextContent('private-alice-resource');
      expect(loggerErrorMock).not.toHaveBeenCalled();
    },
  );

  it('does not let an earlier dialog read overwrite a reopened dialog for the same principal', async () => {
    const oldRead = deferred<{ action: string; resource: string }[]>();
    getUserPermissionsMock
      .mockReturnValueOnce(oldRead.promise)
      .mockRejectedValueOnce(new Error('current read failed'));
    render(() => <UserAssignmentsPanel />);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
    fireEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Manage access for alice' }));
    const dialog = await screen.findByRole('dialog', { name: 'Manage access: alice' });
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Access is unknown');
    oldRead.resolve([{ action: 'write', resource: 'obsolete-resource' }]);
    await oldRead.promise;
    expect(within(dialog).getByRole('alert')).toHaveTextContent('Access is unknown');
    expect(dialog).not.toHaveTextContent('obsolete-resource');
    expect(getUserPermissionsMock).toHaveBeenCalledTimes(2);
  });

  it('discards pending permission reads when the RBAC capability is lost', async () => {
    const [enabled, setEnabled] = createSignal(true);
    const pending = deferred<{ action: string; resource: string }[]>();
    hasFeatureMock.mockImplementation(() => enabled());
    getUserPermissionsMock.mockReturnValueOnce(pending.promise);
    render(() => <UserAssignmentsPanel />);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
    expect(await screen.findByRole('dialog', { name: 'Manage access: alice' })).toBeInTheDocument();

    setEnabled(false);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByText('Centralized Access Control')).toBeInTheDocument();
    pending.resolve([{ action: 'write', resource: 'obsolete-resource' }]);
    await pending.promise;
    expect(screen.queryByText('obsolete-resource')).not.toBeInTheDocument();
    expect(updateUserRolesMock).not.toHaveBeenCalled();
  });

  it('ignores a permission read failure after the panel is disposed', async () => {
    const pending = deferred<{ action: string; resource: string }[]>();
    getUserPermissionsMock.mockReturnValueOnce(pending.promise);
    const view = render(() => <UserAssignmentsPanel />);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage access for alice' }));
    view.unmount();
    pending.reject(new Error('obsolete private failure'));
    await pending.promise.catch(() => undefined);
    expect(loggerErrorMock).not.toHaveBeenCalled();
    expect(notificationErrorMock).not.toHaveBeenCalled();
  });

  it('shows readable SSO identity details and confirms deprovisioning', async () => {
    const user = {
      username: 'sso:oidc:okta:opaque_subject',
      displayName: 'Alice Example',
      email: 'alice@example.com',
      providerType: 'oidc',
      providerId: 'okta',
      roleIds: ['admin'],
    };
    const signedIn = { username: 'alice', roleIds: ['admin'] };
    getUsersMock.mockResolvedValueOnce([signedIn, user]).mockResolvedValueOnce([signedIn]);

    render(() => <UserAssignmentsPanel currentUser="alice" signedInUsername="alice" canManage />);

    expect(await screen.findByText('Alice Example')).toBeInTheDocument();
    expect(screen.getByText('alice@example.com')).toBeInTheDocument();
    expect(screen.getByText('OIDC · okta')).toBeInTheDocument();
    expect(screen.getByTitle('sso:oidc:okta:opaque_subject')).toBeInTheDocument();
    expect(screen.getByText('You cannot remove your own user access.')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Remove alice' })).not.toBeInTheDocument();

    fireEvent.click(
      screen.getByRole('button', {
        name: 'Remove Alice Example (sso:oidc:okta:opaque_subject)',
      }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Remove user access: Alice Example (sso:oidc:okta:opaque_subject)',
    });
    expect(dialog).toHaveTextContent('does not disable the account at the identity provider');

    fireEvent.click(screen.getByRole('button', { name: 'Remove User Access' }));
    await waitFor(() => {
      expect(deleteUserMock).toHaveBeenCalledWith(
        'sso:oidc:okta:opaque_subject',
        expect.objectContaining({
          expectedOrgID: 'default',
          retry: false,
          signal: expect.any(AbortSignal),
        }),
      );
    });
    expect(
      await screen.findByText(
        'User access removed for Alice Example (sso:oidc:okta:opaque_subject)',
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Manage access for alice' })).toBeEnabled();
    expect(screen.getByText('You cannot remove your own user access.')).toBeVisible();
    expect(notificationSuccessMock).not.toHaveBeenCalled();
    await waitFor(() => {
      expect(screen.queryByText('Alice Example')).not.toBeInTheDocument();
    });
    expect(screen.getByPlaceholderText('Search users...')).toHaveFocus();
  });

  const namesakeUsers = ['subject-01', 'subject-02'].map((subject) => ({
    username: `sso:oidc:workforce:${subject}`,
    displayName: 'Alex Morgan',
    email: 'alex@example.invalid',
    providerType: 'oidc',
    providerId: 'workforce',
    roleIds: [],
  }));

  it('keeps the selected saved principal readable from namesake rows through editing and removal', async () => {
    getUsersMock.mockResolvedValueOnce(namesakeUsers).mockResolvedValueOnce([namesakeUsers[0]]);
    render(() => <UserAssignmentsPanel />);
    await screen.findByRole('button', {
      name: `Manage access for Alex Morgan (${namesakeUsers[1].username})`,
    });
    for (const user of namesakeUsers) {
      const row = within(screen.getByText(user.username).closest('tr')!);
      expect(row.getByText('alex@example.invalid')).toBeInTheDocument();
      expect(row.getByText('OIDC · workforce')).toBeInTheDocument();
      expect(row.getByText('No roles assigned')).toBeInTheDocument();
      expect(
        row.getByRole('button', { name: `Remove Alex Morgan (${user.username})` }),
      ).toBeEnabled();
      fireEvent.click(
        row.getByRole('button', { name: `Manage access for Alex Morgan (${user.username})` }),
      );
      const editor = within(
        await screen.findByRole('dialog', {
          name: `Manage access: Alex Morgan (${user.username})`,
        }),
      );
      expect(editor.getByText(user.username)).toBeInTheDocument();
      expect(
        editor.queryByText(namesakeUsers.find((other) => other !== user)!.username),
      ).not.toBeInTheDocument();
      await waitFor(() => {
        expect(getUserPermissionsMock).toHaveBeenLastCalledWith(
          user.username,
          expect.objectContaining({ expectedOrgID: 'default', retry: false }),
        );
      });
      fireEvent.click(editor.getByRole('button', { name: 'Cancel' }));
    }

    fireEvent.click(
      screen.getByRole('button', { name: `Remove Alex Morgan (${namesakeUsers[1].username})` }),
    );
    const confirmation = within(
      await screen.findByRole('dialog', {
        name: `Remove user access: Alex Morgan (${namesakeUsers[1].username})`,
      }),
    );
    expect(confirmation.getByText(namesakeUsers[1].username)).toBeInTheDocument();
    expect(confirmation.queryByText(namesakeUsers[0].username)).not.toBeInTheDocument();
    expect(confirmation.getByText('alex@example.invalid')).toBeInTheDocument();
    expect(confirmation.getByText('OIDC · workforce')).toBeInTheDocument();
    expect(confirmation.getByText(/revokes active Pulse sessions/)).toBeInTheDocument();
    expect(confirmation.getByText(/does not disable the account/)).toBeInTheDocument();
    fireEvent.click(confirmation.getByRole('button', { name: 'Remove User Access' }));
    await screen.findByText(`User access removed for Alex Morgan (${namesakeUsers[1].username})`);
    expect(deleteUserMock).toHaveBeenCalledExactlyOnceWith(
      namesakeUsers[1].username,
      expect.objectContaining({
        expectedOrgID: 'default',
        retry: false,
        signal: expect.any(AbortSignal),
      }),
    );
    expect(screen.getByText(namesakeUsers[0].username)).toBeInTheDocument();
  });

  it('names the attempted principal when a namesake role update cannot be confirmed', async () => {
    getUsersMock.mockResolvedValue(namesakeUsers);
    updateUserRolesMock.mockRejectedValue(Object.assign(new Error('unavailable'), { status: 500 }));
    render(() => <UserAssignmentsPanel />);
    fireEvent.click(
      await screen.findByRole('button', {
        name: `Manage access for Alex Morgan (${namesakeUsers[1].username})`,
      }),
    );
    fireEvent.click(screen.getByRole('checkbox', { name: /Admin/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      `The role update for Alex Morgan (${namesakeUsers[1].username}) could not be confirmed.`,
    );
    expect(screen.getByRole('button', { name: 'Check saved access' })).toBeEnabled();
    expect(updateUserRolesMock).toHaveBeenCalledExactlyOnceWith(
      namesakeUsers[1].username,
      ['admin'],
      expect.objectContaining({ expectedOrgID: 'default', retry: false }),
    );
    expect(deleteUserMock).not.toHaveBeenCalled();
  });

  it('does not render stale user data when assignment storage is unavailable', async () => {
    getUsersMock.mockRejectedValueOnce(
      Object.assign(new Error('RBAC data could not be loaded'), {
        status: 503,
        code: 'rbac_store_unavailable',
      }),
    );

    render(() => <UserAssignmentsPanel />);

    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('Failed to load user assignments');
    });
    expect(screen.queryByText('alice')).not.toBeInTheDocument();
    expect(screen.getByPlaceholderText('Search users...')).toBeDisabled();
    expect(notificationErrorMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(screen.getByText('alice')).toBeInTheDocument();
    });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('keeps user assignment upgrade actions quiet when self-hosted upgrade prompts are hidden', async () => {
    hasFeatureMock.mockImplementation((feature: string) => feature !== 'rbac');
    presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);

    render(() => <UserAssignmentsPanel />);

    await waitFor(() => {
      expect(screen.getByText('Centralized Access Control')).toBeInTheDocument();
    });

    expect(screen.queryByText('Centralized Access Control (Pro)')).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'View plans' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Start trial' })).not.toBeInTheDocument();
    expect(getUsersMock).not.toHaveBeenCalled();
    expect(getRolesMock).not.toHaveBeenCalled();
  });

  it('shows the canonical update error when self role modification is denied', async () => {
    updateUserRolesMock.mockRejectedValueOnce(
      Object.assign(new Error('Cannot modify your own role assignments'), {
        status: 403,
        code: 'self_modification_denied',
      }),
    );

    render(() => <UserAssignmentsPanel />);

    await waitFor(() => {
      expect(screen.getByText('alice')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: 'Manage access for alice' }));

    await waitFor(() => {
      expect(screen.getByRole('dialog', { name: 'Manage access: alice' })).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('checkbox', { name: /Admin/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));

    await waitFor(() => {
      expect(updateUserRolesMock).toHaveBeenCalledWith(
        'alice',
        [],
        expect.objectContaining({
          expectedOrgID: 'default',
          retry: false,
          signal: expect.any(AbortSignal),
        }),
      );
    });
    expect(
      await within(screen.getByRole('dialog', { name: 'Manage access: alice' })).findByRole(
        'alert',
      ),
    ).toHaveTextContent('Failed to update user roles');
    expect(notificationErrorMock).not.toHaveBeenCalled();
    expect(notificationSuccessMock).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog', { name: 'Manage access: alice' })).toBeInTheDocument();
  });

  it.each(['save', 'delete'])(
    'reconciles an unconfirmed user %s with reads, never a repeated mutation',
    async (kind) => {
      const mutation = kind === 'save' ? updateUserRolesMock : deleteUserMock;
      mutation.mockRejectedValueOnce(new Error('private response must not be rendered'));
      render(() => <UserAssignmentsPanel />);
      await screen.findByRole('button', { name: 'Manage access for alice' });
      if (kind === 'save') {
        fireEvent.click(screen.getByRole('button', { name: 'Manage access for alice' }));
        fireEvent.click(await screen.findByRole('checkbox', { name: /Admin/ }));
        fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));
      } else {
        fireEvent.click(screen.getByRole('button', { name: 'Remove alice' }));
        fireEvent.click(
          within(screen.getByRole('dialog')).getByRole('button', { name: 'Remove User Access' }),
        );
      }
      const check = await screen.findByRole('button', { name: 'Check saved access' });
      const warning = screen.getByRole('alert');
      expect(warning).toHaveTextContent('may already have been applied');
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      expect(
        screen.queryByRole('button', { name: 'Manage access for alice' }),
      ).not.toBeInTheDocument();
      expect(screen.queryByText('No users yet')).not.toBeInTheDocument();
      expect(screen.queryByText('private response must not be rendered')).not.toBeInTheDocument();
      await waitFor(() => expect(warning).toHaveFocus());
      expect(getUsersMock).toHaveBeenCalledTimes(1);
      getUsersMock.mockRejectedValueOnce(new Error('private read failure'));
      fireEvent.click(check);
      await screen.findByText('Failed to load user assignments');
      expect(screen.getByRole('button', { name: 'Check saved access' })).toBeInTheDocument();
      expect(screen.queryByText('No users yet')).not.toBeInTheDocument();
      getUsersMock.mockResolvedValueOnce([]);
      fireEvent.click(screen.getByRole('button', { name: 'Check saved access' }));
      await screen.findByText('No users yet');
      expect(screen.queryByText(/may already have been applied/)).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Check saved access' })).not.toBeInTheDocument();
      expect(getUsersMock).toHaveBeenCalledTimes(3);
      expect(mutation).toHaveBeenCalledTimes(1);
      expect(updateUserRolesMock.mock.calls.length + deleteUserMock.mock.calls.length).toBe(1);
      expect(notificationErrorMock).not.toHaveBeenCalled();
      expect(notificationSuccessMock).not.toHaveBeenCalled();
      expect(loggerErrorMock).not.toHaveBeenCalled();
    },
  );

  it('keeps trial start out of RBAC feature gates', async () => {
    hasFeatureMock.mockImplementation((feature: string) => feature !== 'rbac');
    commercialPostureMock.mockReturnValue({ trial_eligible: true });
    entitlementsMock.mockReturnValue({ trial_eligible: true });

    render(() => <RolesPanel />);

    await waitFor(() => {
      expect(screen.getByText('Custom Roles')).toBeInTheDocument();
    });

    expect(screen.getByRole('link', { name: 'View plans' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Start trial' })).not.toBeInTheDocument();
    expect(startProTrialMock).not.toHaveBeenCalled();
  });

  it('shows the seat meter and Business upgrade links at cap, and hides commercial links when suppressed', async () => {
    getRuntimeLimitMock.mockImplementation((key: string) =>
      key === 'max_users'
        ? { key: 'max_users', limit: 3, current: 3, state: 'enforced' }
        : undefined,
    );
    getUsersMock.mockResolvedValue([
      { username: 'alice', roleIds: ['admin'] },
      { username: 'bob', roleIds: ['admin'] },
      { username: 'carol', roleIds: ['admin'] },
      { username: 'dave', roleIds: [] },
    ]);
    updateUserRolesMock.mockRejectedValueOnce(
      Object.assign(new Error('User limit reached (3/3).'), {
        status: 402,
        feature: 'max_users',
      }),
    );

    render(() => <UserAssignmentsPanel />);

    expect(await screen.findByText('3 of 3 seats used')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Upgrade for unlimited seats' })).toHaveAttribute(
      'href',
      'https://example.com/upgrade?feature=rbac',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Manage access for dave' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('checkbox'));
    fireEvent.click(within(dialog).getByRole('button', { name: /Save/i }));

    expect(await within(dialog).findByRole('link', { name: 'View Business plan' })).toHaveAttribute(
      'href',
      'https://example.com/upgrade?feature=rbac',
    );

    cleanup();
    presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);
    render(() => <UserAssignmentsPanel />);

    expect(await screen.findByText('3 of 3 seats used')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Upgrade for unlimited seats' })).toBeNull();
  });
});
