import { beforeEach, describe, expect, it } from 'vitest';

import { renderAccountUI, renderAddWorkspaceSection, renderAccessSection, renderWorkspaceManagement } from './account_view';
import type { PortalAccountState, PortalAccountSummary, PortalAccountUIEntry } from './types';

function createEntry(overrides: Partial<PortalAccountUIEntry> = {}): PortalAccountUIEntry {
  return {
    addWorkspaceOpen: false,
    createWorkspace: {
      pending: false,
      error: '',
    },
    selectedWorkspaceID: '',
    manageWorkspace: {
      pending: false,
      error: '',
    },
    accessVisible: false,
    activeAccessJob: '',
    accessQuery: {
      status: 'idle',
      error: '',
      data: [],
    },
    ...overrides,
  };
}

describe('account view', function() {
  beforeEach(function() {
    document.body.innerHTML = '';
  });

  function createAccount(overrides: Partial<PortalAccountSummary> = {}): PortalAccountSummary {
    var defaultWorkspaces = [
      {
        id: 'ws_1',
        display_name: 'Alpha Workspace',
        state: 'active',
        healthy: true,
        health_status: 'healthy' as const,
        created_at: '2026-03-26T10:00:00Z',
      },
    ];
    return {
      id: 'acct_1',
      name: 'Acme MSP',
      kind: 'msp',
      kind_label: 'MSP',
      role: 'owner',
      can_manage: true,
      has_billing: true,
      ...overrides,
      members: overrides.members || [],
      workspaces: overrides.workspaces || defaultWorkspaces,
    };
  }

  function createWorkspaceManagementDOM(accountID: string): string {
    return (
      '<div id="workspace-operations-shell-' +
      accountID +
      '" class="workspace-operations-shell workspace-operations-shell-idle">' +
        '<div id="workspace-operations-detail-' +
        accountID +
        '" class="workspace-operations-detail workspace-operations-detail-idle" hidden>' +
          '<div id="workspace-management-' +
          accountID +
          '" class="workspace-management-panel" hidden>' +
            '<button id="workspace-management-close-' + accountID + '"></button>' +
            '<div id="workspace-management-empty-' + accountID + '"></div>' +
            '<div id="workspace-management-content-' + accountID + '" hidden>' +
              '<div id="workspace-management-meta-' + accountID + '"></div>' +
              '<h4 id="workspace-management-title-' + accountID + '"></h4>' +
              '<p id="workspace-management-summary-' + accountID + '"></p>' +
              '<div id="workspace-management-health-' + accountID + '"></div>' +
              '<div id="workspace-management-active-alerts-fact-' + accountID + '" class="workspace-management-fact"><strong id="workspace-management-active-alerts-' + accountID + '"></strong></div>' +
              '<div id="workspace-management-setup-' + accountID + '"></div>' +
              '<div id="workspace-management-agents-' + accountID + '"></div>' +
              '<div id="workspace-management-alerts-' + accountID + '"></div>' +
              '<div id="workspace-management-reports-' + accountID + '"></div>' +
              '<div id="workspace-management-created-' + accountID + '"></div>' +
              '<div id="workspace-management-guidance-' + accountID + '"></div>' +
              '<div id="workspace-management-identity-' + accountID + '"></div>' +
              '<div id="workspace-management-guide-title-' + accountID + '"></div>' +
              '<div id="workspace-management-guide-description-' + accountID + '"></div>' +
              '<ul id="workspace-management-guide-diagnostics-' + accountID + '"></ul>' +
              '<form id="workspace-management-primary-form-' + accountID + '"><button id="workspace-management-primary-' + accountID + '"></button></form>' +
              '<span id="workspace-management-check-created-' + accountID + '"></span>' +
              '<span id="workspace-management-check-install-' + accountID + '"></span>' +
              '<span id="workspace-management-check-alerts-' + accountID + '"></span>' +
              '<span id="workspace-management-check-reports-' + accountID + '"></span>' +
              '<span id="workspace-management-check-access-' + accountID + '"></span>' +
              '<form id="workspace-management-open-form-' + accountID + '"><button id="workspace-management-open-' + accountID + '"></button></form>' +
              '<form id="workspace-management-install-form-' + accountID + '"><button id="workspace-management-install-' + accountID + '"></button></form>' +
              '<form id="workspace-management-alerts-form-' + accountID + '"><button id="workspace-management-alerts-btn-' + accountID + '"></button></form>' +
              '<form id="workspace-management-reporting-form-' + accountID + '"><button id="workspace-management-reporting-' + accountID + '"></button></form>' +
              '<button id="workspace-management-action-' + accountID + '"></button>' +
            '</div>' +
          '</div>' +
        '</div>' +
      '</div>'
    );
  }

  it('renders add-workspace visibility from account UI state', function() {
    document.body.innerHTML =
      '<form id="add-ws-form-acct_1" class="add-workspace-form"><input value="Acme Clinic"><button type="submit">Add client</button><button type="button">Cancel</button>' +
      '<div id="ws-spinner-acct_1" hidden></div></form>';

    renderAddWorkspaceSection('acct_1', createEntry({ addWorkspaceOpen: true }));
    expect(document.getElementById('add-ws-form-acct_1')?.classList.contains('visible')).toBe(true);
    expect((document.getElementById('ws-spinner-acct_1') as HTMLElement).hidden).toBe(true);

    renderAddWorkspaceSection('acct_1', createEntry({
      addWorkspaceOpen: true,
      createWorkspace: { pending: true, error: '' },
    }));
    expect((document.getElementById('ws-spinner-acct_1') as HTMLElement).hidden).toBe(false);
    expect(document.querySelector('#add-ws-form-acct_1')?.getAttribute('aria-busy')).toBe('true');
    expect((document.querySelector('#add-ws-form-acct_1 input') as HTMLInputElement).disabled).toBe(true);
    expect(Array.from(document.querySelectorAll<HTMLButtonElement>('#add-ws-form-acct_1 button')).every(function(button) { return button.disabled; })).toBe(true);

    renderAddWorkspaceSection('acct_1', createEntry({ addWorkspaceOpen: true, createWorkspace: { pending: false, error: 'Try again' } }));
    expect((document.querySelector('#add-ws-form-acct_1 input') as HTMLInputElement).disabled).toBe(false);
    expect((document.querySelector('#add-ws-form-acct_1 input') as HTMLInputElement).value).toBe('Acme Clinic');
    expect(Array.from(document.querySelectorAll<HTMLButtonElement>('#add-ws-form-acct_1 button')).every(function(button) { return !button.disabled; })).toBe(true);
    expect(document.querySelector('#add-ws-form-acct_1')?.getAttribute('aria-busy')).toBe('false');

    renderAddWorkspaceSection('acct_1', createEntry({ addWorkspaceOpen: false }));
    expect(document.getElementById('add-ws-form-acct_1')?.classList.contains('visible')).toBe(false);
  });

  it('renders access loading, error, and populated member states', function() {
    document.body.innerHTML =
      '<div id="access-section-acct_1" class="access-section" data-actor-role="owner" data-can-manage="true">' +
      '<div id="access-stats-acct_1"></div>' +
      '<table><tbody id="access-list-acct_1"></tbody></table>' +
      '</div>';

    renderAccessSection('acct_1', createEntry({
      accessVisible: true,
      accessQuery: { status: 'loading', error: '', data: [] },
    }));
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Loading roster');
    expect(document.getElementById('access-stats-acct_1')?.textContent).toContain('Access');
    expect(document.getElementById('access-stats-acct_1')?.textContent).toContain('Manage access');

    renderAccessSection('acct_1', createEntry({
      accessVisible: true,
      accessQuery: { status: 'error', error: 'Failed to load access roster.', data: [] },
    }));
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Failed to load roster');
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Failed to load access roster.');
    expect(document.getElementById('access-stats-acct_1')?.textContent).toContain('Load failed');
    expect(document.getElementById('access-stats-acct_1')?.textContent).toContain('Manage access');

    renderAccessSection(
      'acct_1',
      createEntry({
        accessVisible: true,
        accessQuery: {
          status: 'ready',
          error: '',
          data: [
            { email: 'owner@example.com', role: 'owner', user_id: 'u1' },
            { email: 'tech@example.com', role: 'tech', user_id: 'u2' },
          ],
        },
      })
    );
    expect(document.querySelector('[data-action="change-role"]')).toBeNull();
    expect(document.querySelector('[data-action="remove-member"]')).toBeNull();
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Operator');
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Role');
    expect(document.getElementById('access-list-acct_1')?.textContent).not.toContain('Review only');
    expect(document.getElementById('access-stats-acct_1')?.textContent).toContain('Members');
    expect(document.getElementById('access-stats-acct_1')?.textContent).toContain('2');
  });

  it('renders access controls only for the active access job', function() {
    document.body.innerHTML =
      '<div id="access-section-acct_1" class="access-section" data-actor-role="owner" data-can-manage="true">' +
      '<div id="access-shell-acct_1"></div>' +
      '<div id="access-detail-acct_1"></div>' +
      '<div id="access-task-panel-acct_1"></div>' +
      '<div id="access-task-title-acct_1"></div>' +
      '<div id="access-task-copy-acct_1"></div>' +
      '<button id="access-task-invite-acct_1"></button>' +
      '<button id="access-task-change_role-acct_1"></button>' +
      '<button id="access-task-remove-acct_1"></button>' +
      '<div id="access-task-body-invite-acct_1"></div>' +
      '<div id="access-task-body-change_role-acct_1"></div>' +
      '<div id="access-task-body-remove-acct_1"></div>' +
      '<div id="access-stats-acct_1"></div>' +
      '<div id="access-list-acct_1"></div>' +
      '</div>';

    renderAccessSection(
      'acct_1',
      createEntry({
        accessVisible: true,
        activeAccessJob: 'change_role',
        accessQuery: {
          status: 'ready',
          error: '',
          data: [
            { email: 'owner@example.com', role: 'owner', user_id: 'u1' },
          ],
        },
      })
    );

    expect(document.querySelector('[data-action="change-role"]')).not.toBeNull();
    expect(document.querySelector('[data-action="remove-member"]')).toBeNull();
    expect(document.getElementById('access-task-title-acct_1')?.textContent).toContain('Change roles');
    expect(document.getElementById('access-detail-acct_1')?.hidden).toBe(false);

    renderAccessSection(
      'acct_1',
      createEntry({
        accessVisible: true,
        activeAccessJob: 'remove',
        accessQuery: {
          status: 'ready',
          error: '',
          data: [
            { email: 'owner@example.com', role: 'owner', user_id: 'u1' },
          ],
        },
      })
    );

    expect(document.querySelector('[data-action="change-role"]')).toBeNull();
    expect(document.querySelector('[data-action="remove-member"]')).not.toBeNull();
    expect(document.getElementById('access-task-title-acct_1')?.textContent).toContain('Remove access');
  });

  it('names each access control for its member without changing its request identity', function() {
    document.body.innerHTML =
      '<div id="access-section-acct_1" data-actor-role="owner" data-can-manage="true">' +
      '<div id="access-list-acct_1"></div></div>';
    var members = [
      { email: 'owner@example.com', role: 'owner', subject_id: 'subject-owner', user_id: 'legacy-owner' },
      { email: 'tech@example.com', role: 'tech', user_id: 'legacy-tech' },
      { email: 'pending@example.com', role: 'read_only', subject_id: 'subject-pending', state: 'pending' as const },
      { email: '\"<review>&@example.com', role: 'admin', subject_id: 'subject-literal' },
    ];
    var entry = createEntry({
      accessVisible: true,
      activeAccessJob: 'change_role',
      accessQuery: { status: 'ready', error: '', data: members },
    });

    renderAccessSection('acct_1', entry);
    var selects = document.querySelectorAll<HTMLSelectElement>('[data-action="change-role"]');
    expect(selects).toHaveLength(members.length);
    for (var i = 0; i < members.length; i += 1) {
      expect(selects[i].getAttribute('aria-label')).toBe('Role for ' + members[i].email);
      expect(selects[i].getAttribute('data-account-id')).toBe('acct_1');
      expect(selects[i].getAttribute('data-user-id')).toBe(members[i].subject_id || members[i].user_id);
      expect(selects[i].value).toBe(members[i].role);
      expect(Array.from(selects[i].options).map(function(option) { return option.value; }))
        .toEqual(['owner', 'admin', 'tech', 'read_only']);
    }

    entry.activeAccessJob = 'remove';
    renderAccessSection('acct_1', entry);
    var buttons = document.querySelectorAll<HTMLButtonElement>('[data-action="remove-member"]');
    expect(buttons).toHaveLength(members.length);
    for (var j = 0; j < members.length; j += 1) {
      expect(buttons[j].getAttribute('aria-label')).toBe('Remove access for ' + members[j].email);
      expect(buttons[j].textContent).toBe('Remove access');
      expect(buttons[j].getAttribute('data-account-id')).toBe('acct_1');
      expect(buttons[j].getAttribute('data-user-id')).toBe(members[j].subject_id || members[j].user_id);
      expect(buttons[j].getAttribute('data-member-email')).toBe(members[j].email);
    }
    expect(document.querySelector('#access-list-acct_1 review')).toBeNull();

    var section = document.getElementById('access-section-acct_1')!;
    section.setAttribute('data-actor-role', 'admin');
    renderAccessSection('acct_1', entry);
    expect(document.querySelectorAll('[data-action="remove-member"]')).toHaveLength(members.length - 1);
    expect(document.querySelector('[data-user-id="subject-owner"]')).toBeNull();
    entry.activeAccessJob = 'change_role';
    renderAccessSection('acct_1', entry);
    expect(document.querySelector('[data-user-id="subject-owner"]')).toBeNull();
    expect(Array.from(document.querySelector('select')!.options).map(function(option) { return option.value; }))
      .toEqual(['admin', 'tech', 'read_only']);

    section.setAttribute('data-can-manage', 'false');
    renderAccessSection('acct_1', entry);
    expect(document.querySelector('[data-action="change-role"]')).toBeNull();
    entry.activeAccessJob = 'remove';
    renderAccessSection('acct_1', entry);
    expect(document.querySelector('[data-action="remove-member"]')).toBeNull();
  });

  it('normalizes legacy member roles into the current read-only operator model', function() {
    document.body.innerHTML =
      '<div id="access-section-acct_1" class="access-section" data-actor-role="owner" data-can-manage="true">' +
      '<div id="access-stats-acct_1"></div>' +
      '<div id="access-list-acct_1"></div>' +
      '</div>';

    renderAccessSection(
      'acct_1',
      createEntry({
        accessVisible: true,
        activeAccessJob: 'change_role',
        accessQuery: {
          status: 'ready',
          error: '',
          data: [
            { email: 'legacy@example.com', role: 'member', user_id: 'u_legacy' },
          ],
        },
      })
    );

    var roleSelect = document.querySelector('.access-role-select') as HTMLSelectElement;
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Read-only');
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Role');
    expect(roleSelect.value).toBe('read_only');
    expect(document.getElementById('access-stats-acct_1')?.textContent).toContain('Operators');
    expect(document.getElementById('access-stats-acct_1')?.textContent).toContain('1');
  });

  it('uses client language for MSP access role capability copy', function() {
    document.body.innerHTML =
      '<div id="access-section-acct_1" class="access-section" data-actor-role="owner" data-can-manage="true" data-client-language="true">' +
      '<div id="access-stats-acct_1"></div>' +
      '<div id="access-list-acct_1"></div>' +
      '</div>';

    renderAccessSection(
      'acct_1',
      createEntry({
        accessVisible: true,
        accessQuery: {
          status: 'ready',
          error: '',
          data: [
            { email: 'tech@example.com', role: 'tech', user_id: 'u2' },
            { email: 'viewer@example.com', role: 'read_only', user_id: 'u3' },
          ],
        },
      })
    );

    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Can manage clients without billing ownership.');
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Can review client status without making control-plane changes.');
    expect(document.getElementById('access-list-acct_1')?.textContent).not.toContain('Can manage workspaces');
  });

  it('omits billing capability copy when an MSP account has no billing surface', function() {
    document.body.innerHTML =
      '<div id="access-section-acct_1" class="access-section" data-actor-role="owner" data-can-manage="true" data-client-language="true">' +
      '<div id="access-stats-acct_1"></div>' +
      '<div id="access-list-acct_1"></div>' +
      '</div>';

    renderAccessSection(
      'acct_1',
      createEntry({
        accessVisible: true,
        accessQuery: {
          status: 'ready',
          error: '',
          data: [
            { email: 'owner@example.com', role: 'owner', user_id: 'u1' },
            { email: 'tech@example.com', role: 'tech', user_id: 'u2' },
          ],
        },
      }),
      false
    );

    var text = document.getElementById('access-list-acct_1')?.textContent || '';
    expect(text).toContain('Full account control, including access control and client control.');
    expect(text).toContain('Can manage clients without access ownership.');
    expect(text).not.toContain('billing');
  });

  it('renders access roster as view-only when the account is not manageable', function() {
    document.body.innerHTML =
      '<div id="access-section-acct_1" class="access-section" data-actor-role="tech" data-can-manage="false">' +
      '<div id="access-stats-acct_1"></div>' +
      '<div id="access-list-acct_1"></div>' +
      '</div>';

    renderAccessSection(
      'acct_1',
      createEntry({
        accessVisible: true,
        accessQuery: {
          status: 'ready',
          error: '',
          data: [
            { email: 'owner@example.com', role: 'owner', user_id: 'u1' },
            { email: 'tech@example.com', role: 'tech', user_id: 'u2' },
          ],
        },
      })
    );

    expect(document.querySelector('[data-action="change-role"]')).toBeNull();
    expect(document.querySelector('[data-action="remove-member"]')).toBeNull();
    expect(document.querySelector('.access-role-select')).toBeNull();
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Operator');
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('Role');
    expect(document.getElementById('access-list-acct_1')?.textContent).not.toContain('Action');
    expect(document.getElementById('access-list-acct_1')?.textContent).not.toContain('View only');
    expect(document.querySelector('.access-roster-head')?.classList.contains('access-roster-head-readonly')).toBe(true);
    expect(document.querySelector('.access-member-row')?.classList.contains('access-member-row-readonly')).toBe(true);
    expect(document.getElementById('access-stats-acct_1')?.textContent).toContain('Members');
  });

  it('hides workspace management when no workspace task is active', function() {
    document.body.innerHTML = createWorkspaceManagementDOM('acct_1');

    renderWorkspaceManagement(createAccount(), createEntry());
    expect(document.getElementById('workspace-management-acct_1')?.hidden).toBe(true);
    expect(document.getElementById('workspace-operations-detail-acct_1')?.hidden).toBe(true);
    expect(document.getElementById('workspace-operations-shell-acct_1')?.classList.contains('workspace-operations-shell-idle')).toBe(true);
  });

  it('renders workspace management selection from account UI state', function() {
    document.body.innerHTML = createWorkspaceManagementDOM('acct_1');

    renderWorkspaceManagement(createAccount(), createEntry({ selectedWorkspaceID: 'ws_1' }), '/api/accounts');
    expect(document.getElementById('workspace-management-acct_1')?.classList.contains('visible')).toBe(true);
    expect(document.getElementById('workspace-management-acct_1')?.hidden).toBe(false);
    expect(document.getElementById('workspace-operations-detail-acct_1')?.hidden).toBe(false);
    expect(document.getElementById('workspace-operations-shell-acct_1')?.classList.contains('workspace-operations-shell-selected')).toBe(true);
    expect(document.getElementById('workspace-operations-shell-acct_1')?.classList.contains('workspace-operations-shell-idle')).toBe(false);
    expect((document.getElementById('workspace-management-empty-acct_1') as HTMLElement).hidden).toBe(true);
    expect((document.getElementById('workspace-management-content-acct_1') as HTMLElement).hidden).toBe(false);
    expect(document.getElementById('workspace-management-title-acct_1')?.textContent).toContain('Alpha Workspace');
    expect(document.getElementById('workspace-management-health-acct_1')?.textContent).toContain('Healthy');
    expect(document.getElementById('workspace-management-setup-acct_1')?.textContent).toContain('Setup path');
    expect(document.getElementById('workspace-management-agents-acct_1')?.textContent).toContain('Unknown');
    expect(document.getElementById('workspace-management-alerts-acct_1')?.textContent).toContain('Unknown');
    expect(document.getElementById('workspace-management-reports-acct_1')?.textContent).toContain('Unknown');
    expect(document.getElementById('workspace-management-identity-acct_1')?.textContent).toContain('Hostnames can repeat across clients');
    expect(document.getElementById('workspace-management-guide-title-acct_1')?.textContent).toContain('Follow the setup path');
    expect(document.getElementById('workspace-management-guide-diagnostics-acct_1')?.textContent).toContain('Open the workspace or install agents');
    expect(document.getElementById('workspace-management-primary-acct_1')?.textContent).toContain('Open setup');
    expect(document.getElementById('workspace-management-check-install-acct_1')?.textContent).toContain('Next');
    expect(document.getElementById('workspace-management-check-alerts-acct_1')?.textContent).toContain('Pending');
    expect(document.getElementById('workspace-management-check-reports-acct_1')?.textContent).toContain('Pending');
    expect(document.getElementById('workspace-management-check-access-acct_1')?.textContent).toContain('Available');
    expect(document.getElementById('workspace-management-action-acct_1')?.textContent).toContain('Suspend client');
    expect((document.getElementById('workspace-management-open-form-acct_1') as HTMLFormElement).action).toContain('/api/accounts/acct_1/tenants/ws_1/handoff');
    expect((document.getElementById('workspace-management-install-form-acct_1') as HTMLFormElement).action).toContain('/api/accounts/acct_1/tenants/ws_1/handoff?target_path=%2Fsettings%2Finfrastructure%3Fadd%3Dlinux-host');
    expect((document.getElementById('workspace-management-reporting-form-acct_1') as HTMLFormElement).action).toContain('/api/accounts/acct_1/tenants/ws_1/handoff?target_path=%2Fsettings%2Fsupport%2Freporting');
    expect((document.getElementById('workspace-management-primary-form-acct_1') as HTMLFormElement).action).toContain('/api/accounts/acct_1/tenants/ws_1/handoff?target_path=%2Fsettings%2Finfrastructure%3Fadd%3Dlinux-host');
  });

  it('points the next-step button at the output the workspace is missing', function() {
    document.body.innerHTML = createWorkspaceManagementDOM('acct_1');
    var base = createAccount().workspaces[0];
    var primaryAction = function(alertRoutes: number, reportSchedules: number): string {
      renderWorkspaceManagement(
        createAccount({
          workspaces: [{
            ...base,
            id: 'ws_1',
            state: 'active',
            health_status: 'healthy',
            agent_count: 1,
            alert_route_count: alertRoutes,
            report_schedule_count: reportSchedules,
          }],
        }),
        createEntry({ selectedWorkspaceID: 'ws_1' }),
        '/api/accounts',
      );
      return (document.getElementById('workspace-management-primary-form-acct_1') as HTMLFormElement).action;
    };

    expect(primaryAction(0, 1)).toContain('target_path=' + encodeURIComponent('/alerts/notifications'));
    expect(primaryAction(0, 0)).toContain('target_path=' + encodeURIComponent('/alerts/notifications'));
    expect(primaryAction(1, 0)).toContain('target_path=' + encodeURIComponent('/settings/support/reporting'));
  });

  it('tells a provider inviting to the account that everyone there sees every client', function() {
    var invite = function(clientLanguage: string): string {
      document.body.innerHTML =
        '<div id="access-section-acct_1" class="access-section" data-actor-role="owner" data-can-manage="true" data-client-language="' +
        clientLanguage +
        '"><div id="access-stats-acct_1"></div><div id="access-list-acct_1"></div><div id="access-task-copy-acct_1"></div></div>';
      renderAccessSection('acct_1', createEntry({ activeAccessJob: 'invite' }));
      return document.getElementById('access-task-copy-acct_1')?.textContent || '';
    };

    expect(invite('true')).toContain('Everyone here can see every client.');
    expect(invite('false')).not.toContain('every client');
  });

  it('keeps workspace action labels for non-MSP hosted accounts', function() {
    document.body.innerHTML = createWorkspaceManagementDOM('acct_1');

    renderWorkspaceManagement(
      createAccount({ kind: 'cloud', kind_label: 'Cloud' }),
      createEntry({ selectedWorkspaceID: 'ws_1' }),
      '/api/accounts',
    );

    expect(document.getElementById('workspace-management-action-acct_1')?.textContent).toContain('Suspend workspace');
  });

  it('renders account UI for every tracked account entry', function() {
    document.body.innerHTML =
      '<div id="add-ws-form-acct_1" class="add-workspace-form"></div><div id="ws-spinner-acct_1"></div>' +
      createWorkspaceManagementDOM('acct_1') +
      '<div id="access-section-acct_1" class="access-section" data-actor-role="admin" data-can-manage="true"><div id="access-stats-acct_1"></div><table><tbody id="access-list-acct_1"></tbody></table></div>' +
      '<div id="add-ws-form-acct_2" class="add-workspace-form"></div><div id="ws-spinner-acct_2"></div>' +
      createWorkspaceManagementDOM('acct_2') +
      '<div id="access-section-acct_2" class="access-section" data-actor-role="owner" data-can-manage="true"><div id="access-stats-acct_2"></div><table><tbody id="access-list-acct_2"></tbody></table></div>';

    var state: PortalAccountState = {
      byAccountID: {
        acct_1: createEntry({ addWorkspaceOpen: true, accessVisible: true }),
        acct_2: createEntry({
          addWorkspaceOpen: false,
          selectedWorkspaceID: 'ws_2',
          accessVisible: true,
          accessQuery: {
            status: 'ready',
            error: '',
            data: [{ email: 'tech@example.com', role: 'tech', user_id: 'u2' }],
          },
        }),
      },
    };

    renderAccountUI(state, [
      createAccount(),
      createAccount({
        id: 'acct_2',
        name: 'Beta MSP',
        workspaces: [
          {
            id: 'ws_2',
            display_name: 'Beta Workspace',
            state: 'failed',
            healthy: false,
            health_status: 'unhealthy',
          },
        ],
      }),
    ]);

    expect(document.getElementById('add-ws-form-acct_1')?.classList.contains('visible')).toBe(true);
    expect(document.getElementById('workspace-management-acct_1')?.hidden).toBe(false);
    expect(document.getElementById('workspace-operations-shell-acct_1')?.classList.contains('workspace-operations-shell-idle')).toBe(false);
    expect(document.getElementById('workspace-operations-shell-acct_1')?.classList.contains('workspace-operations-shell-form-open')).toBe(true);
    expect(document.getElementById('workspace-management-acct_1')?.classList.contains('workspace-management-panel-idle')).toBe(true);
    expect(document.getElementById('access-list-acct_2')?.textContent).toContain('tech@example.com');
    expect(document.getElementById('workspace-management-acct_2')?.hidden).toBe(false);
    expect(document.getElementById('workspace-management-title-acct_2')?.textContent).toContain('Beta Workspace');
  });

  it('syncs aria-pressed on access task buttons with the active job', function() {
    document.body.innerHTML =
      '<div id="access-section-acct_1" class="access-section" data-actor-role="owner" data-can-manage="true">' +
      '<div id="access-stats-acct_1"></div>' +
      '<button id="access-task-invite-acct_1" aria-pressed="false"></button>' +
      '<button id="access-task-change_role-acct_1" aria-pressed="false"></button>' +
      '<button id="access-task-remove-acct_1" aria-pressed="false"></button>' +
      '<div id="access-list-acct_1"></div>' +
      '</div>';

    renderAccessSection('acct_1', createEntry({ accessVisible: true, activeAccessJob: 'invite' }));
    expect(document.getElementById('access-task-invite-acct_1')?.getAttribute('aria-pressed')).toBe('true');
    expect(document.getElementById('access-task-change_role-acct_1')?.getAttribute('aria-pressed')).toBe('false');
    expect(document.getElementById('access-task-remove-acct_1')?.getAttribute('aria-pressed')).toBe('false');

    renderAccessSection('acct_1', createEntry({ accessVisible: true, activeAccessJob: '' }));
    expect(document.getElementById('access-task-invite-acct_1')?.getAttribute('aria-pressed')).toBe('false');
  });

  it('displays stale health check age and last agent recency in the workspace onboarding panel', function() {
    document.body.innerHTML = createWorkspaceManagementDOM('acct_1');
    var now = Date.now();

    renderWorkspaceManagement(
      createAccount({
        workspaces: [
          {
            id: 'ws_stale',
            display_name: 'Meridian Dental',
            state: 'active',
            healthy: true,
            health_status: 'healthy',
            setup_status: 'ready',
            agent_count: 3,
            alert_route_count: 1,
            report_schedule_count: 1,
            last_health_check: new Date(now - 18 * 60_000).toISOString(),
            last_agent_seen_at: new Date(now - 22 * 60_000).toISOString(),
            created_at: '2026-09-04T09:00:00Z',
          },
        ],
      }),
      createEntry({ selectedWorkspaceID: 'ws_stale' }),
      '/api/accounts',
    );

    expect(document.getElementById('workspace-management-meta-acct_1')?.textContent).toContain('active · stale');
    expect(document.getElementById('workspace-management-health-acct_1')?.textContent).toBe('Stale · 18m ago');
    expect(document.getElementById('workspace-management-agents-acct_1')?.textContent).toBe('3 agents · 22m ago');
    expect(document.getElementById('workspace-management-setup-acct_1')?.textContent).toBe('Review');
    expect(document.getElementById('workspace-management-summary-acct_1')?.textContent).toContain('Last health check was healthy 18m ago. Health checks have stopped updating.');
  });

  it('shows active alerts with recency and routes the alerts shortcut in the onboarding panel', function() {
    document.body.innerHTML = createWorkspaceManagementDOM('acct_1');
    var now = Date.now();

    renderWorkspaceManagement(
      createAccount({
        workspaces: [
          {
            id: 'ws_crit',
            display_name: 'Hilltop Care',
            state: 'active',
            healthy: true,
            health_status: 'healthy',
            setup_status: 'ready',
            agent_count: 4,
            alert_route_count: 2,
            active_critical_alert_count: 1,
            active_warning_alert_count: 2,
            active_alerts_updated_at: new Date(now - 3 * 60_000).toISOString(),
            report_schedule_count: 1,
            last_health_check: new Date(now - 30_000).toISOString(),
          },
          {
            id: 'ws_setup',
            display_name: 'Northbridge Legal',
            state: 'active',
            healthy: true,
            health_status: 'healthy',
            setup_status: 'configure_outputs',
            agent_count: 2,
            alert_route_count: 0,
            active_critical_alert_count: 0,
            active_warning_alert_count: 0,
            active_alerts_updated_at: new Date(now - 10 * 60_000).toISOString(),
            report_schedule_count: 0,
            last_health_check: new Date(now - 30_000).toISOString(),
          },
          {
            id: 'ws_unknown',
            display_name: 'Harbor Logistics',
            state: 'suspended',
            healthy: true,
            health_status: 'healthy',
          },
        ],
      }),
      createEntry({ selectedWorkspaceID: 'ws_crit' }),
      '/api/accounts',
    );

    expect(document.getElementById('workspace-management-active-alerts-acct_1')?.textContent).toBe('1 critical, 2 warning · as of 3m ago');
    expect(document.getElementById('workspace-management-active-alerts-fact-acct_1')?.classList.contains('workspace-management-fact-alert-critical')).toBe(true);
    expect(document.getElementById('workspace-management-alerts-btn-acct_1')?.textContent).toBe('Open alerts');
    expect((document.getElementById('workspace-management-alerts-form-acct_1') as HTMLFormElement).action).toContain('/api/accounts/acct_1/tenants/ws_crit/handoff?target_path=%2Falerts');
    expect((document.getElementById('workspace-management-alerts-btn-acct_1') as HTMLButtonElement).disabled).toBe(false);

    renderWorkspaceManagement(
      createAccount({
        workspaces: [
          {
            id: 'ws_setup',
            display_name: 'Northbridge Legal',
            state: 'active',
            healthy: true,
            health_status: 'healthy',
            setup_status: 'configure_outputs',
            agent_count: 2,
            alert_route_count: 0,
            active_critical_alert_count: 0,
            active_warning_alert_count: 0,
            active_alerts_updated_at: new Date(now - 10 * 60_000).toISOString(),
            report_schedule_count: 0,
            last_health_check: new Date(now - 30_000).toISOString(),
          },
        ],
      }),
      createEntry({ selectedWorkspaceID: 'ws_setup' }),
      '/api/accounts',
    );

    expect(document.getElementById('workspace-management-active-alerts-acct_1')?.textContent).toBe('0 active alerts · as of 10m ago');
    expect(document.getElementById('workspace-management-active-alerts-fact-acct_1')?.classList.contains('workspace-management-fact-alert-quiet')).toBe(true);
    expect(document.getElementById('workspace-management-alerts-btn-acct_1')?.textContent).toBe('Set up alerts');
    expect((document.getElementById('workspace-management-alerts-form-acct_1') as HTMLFormElement).action).toContain('/api/accounts/acct_1/tenants/ws_setup/handoff?target_path=%2Falerts%2Fnotifications');

    renderWorkspaceManagement(
      createAccount({
        workspaces: [
          {
            id: 'ws_unknown',
            display_name: 'Harbor Logistics',
            state: 'suspended',
            healthy: true,
            health_status: 'healthy',
          },
        ],
      }),
      createEntry({ selectedWorkspaceID: 'ws_unknown' }),
      '/api/accounts',
    );

    expect(document.getElementById('workspace-management-active-alerts-acct_1')?.textContent).toBe('No alert data yet');
    expect(document.getElementById('workspace-management-active-alerts-fact-acct_1')?.classList.contains('workspace-management-fact-alert-unknown')).toBe(true);
    expect((document.getElementById('workspace-management-alerts-btn-acct_1') as HTMLButtonElement).disabled).toBe(true);
  });

  it('renders a visible pending badge class and responsive mobile labels on access roster cells', function() {
    document.body.innerHTML =
      '<div id="access-section-acct_1" class="access-section" data-actor-role="owner" data-can-manage="true">' +
      '<div id="access-stats-acct_1"></div>' +
      '<div id="access-list-acct_1"></div>' +
      '</div>';

    renderAccessSection(
      'acct_1',
      createEntry({
        accessVisible: true,
        activeAccessJob: 'remove',
        accessQuery: {
          status: 'ready',
          error: '',
          data: [
            { email: 'owner@example.com', role: 'owner', user_id: 'u1', state: 'active' },
            { email: 'invitee@example.com', role: 'read_only', user_id: 'u2', state: 'pending' },
          ],
        },
      }),
    );

    var pendingBadge = document.querySelector('.access-pending-badge');
    expect(pendingBadge?.textContent).toBe('Pending');
    expect(pendingBadge?.classList.contains('badge')).toBe(true);
    expect(pendingBadge?.classList.contains('access-inline-role-badge')).toBe(false);

    var roleCells = document.querySelectorAll('.access-control-cell-role');
    expect(roleCells).toHaveLength(2);
    expect(roleCells[0].getAttribute('data-label')).toBe('Role');
    expect(roleCells[1].getAttribute('data-label')).toBe('Role');

    var removeCells = document.querySelectorAll('.access-control-cell-access');
    expect(removeCells).toHaveLength(2);
    expect(removeCells[0].getAttribute('data-label')).toBe('Remove');
    expect(removeCells[1].getAttribute('data-label')).toBe('Remove');
  });
});
