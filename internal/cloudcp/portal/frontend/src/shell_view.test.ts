import { describe, expect, it } from 'vitest';

import type { PortalBillingState, PortalBootstrapData, PortalLoginState } from './types';
import { createPortalBillingState } from './state';
import {
  renderAuthenticatedPortalHTML,
  renderHeaderHTML,
  renderSignedOutPortalHTML,
  renderWorkspaceSummarySection,
  type ShellViewContext,
} from './shell_view';

function createBootstrap(overrides: Partial<PortalBootstrapData> = {}): PortalBootstrapData {
  return {
    authenticated: true,
    email: 'owner@example.com',
    has_self_hosted_commercial: false,
    email_sign_in_available: true,
    provider_hosted_mode: false,
    public_site_url: 'https://pulserelay.pro',
    support_email: 'support@pulserelay.pro',
    commercial_api_base_url: '/api/portal/commercial',
    portal_path: '/portal',
    bootstrap_path: '/api/portal/bootstrap',
    magic_link_request_path: '/auth/magic-link',
    signup_path: '/signup',
    logout_path: '/auth/logout',
    account_api_base_path: '/api/accounts',
    portal_api_base_path: '/api/portal',
    accounts: [],
    ...overrides,
  };
}

function createLoginState(overrides: Partial<PortalLoginState> = {}): PortalLoginState {
  return {
    emailValue: '',
    request: {
      pending: false,
      error: '',
    },
    success: false,
    successMessage: '',
    ...overrides,
  };
}

function createBillingState(overrides: Partial<PortalBillingState> = {}): PortalBillingState {
  return {
    ...createPortalBillingState(),
    ...overrides,
  };
}

function createContext(overrides: Partial<ShellViewContext> = {}): ShellViewContext {
  return {
    bootstrap: createBootstrap(),
    billingState: createBillingState(),
    loginState: createLoginState(),
    signupPath: '/signup',
    accountAPIBasePath: '/api/accounts',
    ...overrides,
  };
}

describe('shell view', function() {
  it.each([false, true])('renders a native, busy-aware email form in provider mode %s', function(providerMode) {
    var context = createContext({
      bootstrap: createBootstrap({ authenticated: false, provider_hosted_mode: providerMode }),
      loginState: createLoginState({ emailValue: 'buyer@example.com', request: { pending: true, error: '' } }),
    });
    var root = document.createElement('div');
    root.innerHTML = renderSignedOutPortalHTML(context);
    var form = root.querySelector<HTMLFormElement>('#portal-login-form')!;
    expect(form).toBeInstanceOf(HTMLFormElement);
    expect(form.getAttribute('data-portal-form')).toBe('sign-in');
    expect(form.getAttribute('aria-busy')).toBe('true');
    var input = form.querySelector<HTMLInputElement>('input')!;
    expect(input.type).toBe('email');
    expect(input.required).toBe(true);
    expect(input.disabled).toBe(true);
    expect(input.value).toBe('buyer@example.com');
    expect(form.querySelector<HTMLButtonElement>('button')?.type).toBe('submit');
    expect(form.querySelector<HTMLButtonElement>('button')?.disabled).toBe(true);

    context.loginState.request.pending = false;
    root.innerHTML = renderSignedOutPortalHTML(context);
    expect(root.querySelector('form')?.getAttribute('aria-busy')).toBe('false');
    expect(root.querySelector<HTMLInputElement>('input')?.disabled).toBe(false);
    expect(root.querySelector<HTMLButtonElement>('button')?.disabled).toBe(false);

    context.bootstrap.email_sign_in_available = false;
    root.innerHTML = renderSignedOutPortalHTML(context);
    expect(root.querySelector('form')).toBeNull();
    expect(root.textContent).toContain('Sign-in links come from your control plane host');
  });

  it('renders native client creation forms without intercepting workspace handoffs', function() {
    var account = {
      id: 'acct_1', name: 'Example MSP', kind: 'msp', kind_label: 'MSP',
      role: 'owner', can_manage: true, has_billing: false, members: [], workspaces: [],
    };
    var root = document.createElement('div');
    root.innerHTML = renderAuthenticatedPortalHTML(createContext({ bootstrap: createBootstrap({ accounts: [account] }) }));
    var form = root.querySelector('#add-ws-form-acct_1') as HTMLFormElement;
    expect(form).toBeInstanceOf(HTMLFormElement);
    expect(form.getAttribute('data-account-form')).toBe('create-workspace');
    expect(form.getAttribute('data-account-id')).toBe('acct_1');
    expect(form.querySelector('input')?.required).toBe(true);
    expect(form.querySelector('button.btn-primary')?.getAttribute('type')).toBe('submit');
    expect(form.querySelector('button.btn-secondary')?.getAttribute('type')).toBe('button');
    expect(form.querySelector('[data-action="create-workspace"]')).toBeNull();
    expect(form.querySelector('form')).toBeNull();

    root.innerHTML = renderAuthenticatedPortalHTML(createContext({ bootstrap: createBootstrap({ accounts: [{ ...account, role: 'read_only', can_manage: false }] }) }));
    expect(root.querySelector('[data-account-form="create-workspace"]')).toBeNull();
  });

  it('renders authenticated header with account email and sign-out button', function() {
    var html = renderHeaderHTML(createContext());

    expect(html).toContain('owner@example.com');
    expect(html).toContain('id="logout-btn"');
    expect(html).toContain('Sign out');
    var root = document.createElement('div');
    root.innerHTML = html;
    expect(root.querySelector('#logout-btn')?.getAttribute('aria-describedby')).toBe('portal-logout-error');
    var error = root.querySelector('#portal-logout-error') as HTMLElement;
    expect(error.hidden).toBe(true);
    expect(error.getAttribute('role')).toBe('alert');
    expect(error.textContent).toBe('');
  });

  it('renders signed-out header with create-account link', function() {
    var html = renderHeaderHTML(
      createContext({
        bootstrap: createBootstrap({ authenticated: false, email: '' }),
      })
    );

    expect(html).toContain('href="/signup"');
    expect(html).toContain('Create account');
    expect(html).not.toContain('logout-btn" id="logout-btn"');
    expect(html).not.toContain('portal-logout-error');
  });

  it('hides create-account actions when signup is unavailable', function() {
    var context = createContext({
      bootstrap: createBootstrap({ authenticated: false, email: '', signup_path: '' }),
      signupPath: '',
    });

    expect(renderHeaderHTML(context)).toBe('');
    expect(renderSignedOutPortalHTML(context)).not.toContain('Create an account');
    expect(renderSignedOutPortalHTML(context)).not.toContain('Create account');
  });

  it('renders workspace summary inside the canonical workspaces shell', function() {
    var html = renderWorkspaceSummarySection(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_summary',
              name: 'Summary Account',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              setup_templates: [{
                id: 'standard-client-onboarding',
                title: 'Standard client onboarding',
                agent_naming: 'Workspace boundary keeps repeated hostnames separate.',
                alert_routing: 'Enable one route per client.',
                reporting: 'Schedule one report per client.',
                access: 'Invite staff from Access.',
              }],
              workspaces: [
                {
                  id: 'ws_summary',
                  display_name: 'Summary Workspace',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('workspace-summary-shell');
    expect(html).toContain('workspace-summary-facts');
    expect(html).toContain('Next:</strong> Set up Summary Workspace');
    expect(html).toContain('Clients in setup');
    expect(html).toContain('Unknown agents');
    expect(html).toContain('Standard client onboarding');
    expect(html).toContain('Workspace boundary keeps repeated hostnames separate.');
    expect(html).toContain('1 client in setup');
    expect(html).toContain('Summary Workspace');
    expect(html).not.toContain('overview-task-grid');
  });

  it('renders authenticated portal accounts, workspaces, and hosted-only billing entrypoints', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_1',
              name: 'Acme MSP',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              setup_templates: [{
                id: 'standard-client-onboarding',
                title: 'Standard client onboarding',
                agent_naming: 'Client workspace is the identity boundary.',
                alert_routing: 'Enabled route required.',
                reporting: 'Enabled report schedule required.',
                access: 'Provider staff use Access.',
              }],
              workspaces: [
                {
                  id: 'ws_active',
                  display_name: 'Alpha Workspace',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                  last_health_check: new Date(Date.now() - 60_000).toISOString(),
                  created_at: '2026-03-26T10:00:00Z',
                },
                {
                  id: 'ws_failed',
                  display_name: 'Beta Workspace',
                  state: 'failed',
                  healthy: false,
                  health_status: 'unhealthy',
                },
                {
                  id: 'ws_pending',
                  display_name: 'Gamma Workspace',
                  state: 'provisioning',
                  healthy: false,
                  health_status: 'checking',
                },
              ],
            },
          ],
        }),
      })
    );

    // Report the missing contract fragments, not a diff of the entire page.
    // All prior positive/negative checks remain, with one matcher invocation.
    var required = [
      'portal-tab-bar',
      'Access',
      'Billing',
      'Support',
      'Clients',
      'id="billing-section"',
      'portal-identity-bar',
      'Owner',
      'MSP account',
      'Acme MSP',
      'workspace-summary-facts',
      '1 account',
      '3 clients',
      '0 ready clients',
      '1 client in setup',
      '2 clients to review',
      'Next:</strong> Review Beta Workspace',
      'Clients in setup',
      'Provider setup template',
      'Client workspace is the identity boundary.',
      'Add client',
      'Alpha Workspace',
      'Beta Workspace',
      'Gamma Workspace',
      'Unhealthy</span>',
      'Checking</span>',
      'This client is in a failed state.',
      '/api/accounts/acct_1/tenants/ws_active/handoff',
      '/api/accounts/acct_1/tenants/ws_active/handoff?target_path=%2Fsettings%2Finfrastructure%3Fadd%3Dlinux-host',
      'Open client',
      'Install agents',
      'Configure alert routes',
      'Schedule reports',
      'Open the workspace-bound install commands.',
      'Alerts and performance reports stay inside the client workspace.',
      'Invite your own staff from Access.',
      'data-action="select-workspace"',
      'Add a client',
      'Access changes stay in Access. Billing changes stay in Billing.',
      'Close panel',
      'id="workspace-management-acct_1" hidden',
      'id="workspace-operations-detail-acct_1" hidden',
      'data-action="clear-workspace-selection"',
      'Invite people',
      'Change roles',
      'Remove access',
      'data-action="set-access-job"',
      'id="access-detail-acct_1" hidden',
      'Choose the smallest role',
      'Full account, billing, and access control.',
      'Client control, billing, and roster management.',
      'Client control without billing or roster ownership.',
      'Review client status without control-plane changes.',
      'data-can-manage="true"',
      'Remove stale access',
      'data-action="workspace-action"',
      'Hosted billing',
      'Try first',
      'Scope',
      'Include',
      'Billing',
    ];
    var forbidden = [
      'Create workspace',
      'Manage billing',
      'Manage team',
      'client users',
      'Workspace control, billing, and roster management.',
      'Hosted only',
      'Self-hosted tools',
      'Use self-hosted billing only for self-hosted purchases.',
      'id="open-retrieve-billing"',
      'id="billing-detail-shell" hidden',
      'data-account-billing-action="clear-billing-panel"',
      'id="data-billing-panel"',
      '>Licenses<',
      '>Refunds<',
      '>Privacy<',
      'section-context-strip',
      'View roster',
      'Owner or admin required',
      'portal-content-panel-overview',
      'data-shell-section="overview"',
    ];
    expect({
      missing: required.filter(function(fragment) { return !html.includes(fragment); }),
      unexpected: forbidden.filter(function(fragment) { return html.includes(fragment); }),
    }).toEqual({ missing: [], unexpected: [] });
  });

  it('gives a provider-hosted platform a Plan section instead of hosted or self-hosted billing', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          provider_hosted_mode: true,
          accounts: [
            {
              id: 'acct_provider',
              name: 'Provider MSP',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: false,
              members: [],
              workspaces: [],
            },
          ],
        }),
      })
    );

    expect(html).toContain('data-shell-section="billing">Plan</button>');
    expect(html).toContain('id="provider-plan-root"');
    expect(html).not.toContain('Self-hosted billing');
    expect(html).not.toContain('hosted billing');
    var tabs = ['workspaces', 'access', 'billing', 'support'].map(function(section) {
      return html.indexOf('data-shell-action="activate-section" data-shell-section="' + section + '"');
    });
    expect(tabs.every(function(index, i) { return index > 0 && (i === 0 || index > tabs[i - 1]); })).toBe(true);
  });

  it('omits hosted billing surfaces for provider-hosted MSP accounts without billing records', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_provider',
              name: 'Provider MSP',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: false,
              members: [],
              workspaces: [],
            },
          ],
        }),
      })
    );

    expect(html).toContain('data-shell-section="workspaces">Clients</button>');
    expect(html).toContain('data-shell-section="access">Access</button>');
    expect(html).toContain('data-shell-section="support">Support</button>');
    expect(html).not.toContain('data-shell-section="billing"');
    expect(html).not.toContain('id="billing-section"');
    expect(html).not.toContain('hosted billing');
    expect(html).not.toContain('Full account, billing, and access control.');
    expect(html).not.toContain('without billing');
    expect(html).not.toContain('Billing changes stay in Billing.');
    expect(html).toContain('Access changes stay in Access. Client runtime changes stay inside the client workspace.');
    expect(html).toContain('Retry the same Clients or Access step before you escalate.');
    expect(html).toContain('Clients or Access.');
  });

  it('defaults the authenticated hosted shell to workspaces', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_default',
              name: 'Default Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [],
            },
          ],
        }),
      })
    );

    expect(html).toContain('data-shell-section="workspaces"');
  });

  it('renders mixed billing tools only when self-hosted commercial history is relevant', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          has_self_hosted_commercial: true,
          email_sign_in_available: true,
          provider_hosted_mode: false,
          accounts: [
            {
              id: 'acct_mixed',
              name: 'Mixed Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_mixed',
                  display_name: 'Mixed Workspace',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('Self-hosted billing');
    expect(html).toContain('Use self-hosted billing only for self-hosted purchases.');
    expect(html).toContain('id="open-upgrade-billing"');
    expect(html).toContain('id="open-retrieve-billing"');
    expect(html).toContain('Invoices and payment methods');
    expect(html).toContain('Open Stripe for invoices and payment methods. Plan changes stay in Pulse Account.');
    expect(html).not.toContain('Open Stripe for self-hosted plan, invoice, and payment changes.');
    expect(html).toContain('id="billing-detail-shell" hidden');
    expect(html).toContain('data-account-billing-action="clear-billing-panel"');
    expect(html).toContain('id="upgrade-billing-panel"');
    expect(html).toContain('id="data-billing-panel"');
    expect(html).toContain('licenses, refunds, or privacy');
    expect(html).toContain('Escalate with the same hosted billing action or self-hosted path and the exact failed step.');
  });

  it('defaults the authenticated self-hosted shell to billing', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          has_self_hosted_commercial: true,
          email_sign_in_available: true,
          provider_hosted_mode: false,
          accounts: [],
        }),
      })
    );

    expect(html).toContain('data-shell-section="billing"');
  });

  it('keeps top-level task navigation in the simplified section order', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_nav',
              name: 'Navigation Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_nav',
                  display_name: 'Navigation Workspace',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                },
              ],
            },
          ],
        }),
      })
    );

    var workspacesIndex = html.indexOf('data-shell-action="activate-section" data-shell-section="workspaces"');
    var accessIndex = html.indexOf('data-shell-action="activate-section" data-shell-section="access"');
    var billingIndex = html.indexOf('data-shell-action="activate-section" data-shell-section="billing"');
    var supportIndex = html.indexOf('data-shell-action="activate-section" data-shell-section="support"');

    expect(workspacesIndex).toBeGreaterThan(-1);
    expect(accessIndex).toBeGreaterThan(workspacesIndex);
    expect(billingIndex).toBeGreaterThan(accessIndex);
    expect(supportIndex).toBeGreaterThan(billingIndex);
    expect(html).not.toContain('Services');
  });

  it('labels mixed account surfaces and keeps MSP client copy scoped', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_msp_mixed',
              name: 'Provider Account',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_client',
                  display_name: 'Acme Dental',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                },
              ],
            },
            {
              id: 'acct_cloud_mixed',
              name: 'Hosted Ops',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'admin',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_ops',
                  display_name: 'Operations Workspace',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                  agent_count: 1,
                  alert_route_count: 1,
                  report_schedule_count: 1,
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('data-shell-section="workspaces">Workspaces</button>');
    expect(html).toContain('<h3>Provider Account</h3>');
    expect(html).toContain('MSP account · Owner');
    expect(html).toContain('<h3>Hosted Ops</h3>');
    expect(html).toContain('Cloud account · Admin');
    expect(html).toContain('data-client-language="true"');
    expect(html).toContain('data-client-language="false"');
    expect(html).toContain('Add client');
    expect(html).toContain('Open client');
    expect(html).toContain('Open workspace');
    expect(html).toContain('Client control, billing, and roster management.');
    expect(html).toContain('Workspace control, billing, and roster management.');
  });

  it('renders one simple account context strip without summary facts', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_context',
              name: 'Context Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'admin',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_context',
                  display_name: 'Context Workspace',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                },
              ],
            },
          ],
        }),
      })
    );

    expect((html.match(/portal-identity-bar\"/g) || []).length).toBe(1);
    expect((html.match(/portal-account-context-stat/g) || []).length).toBe(0);
    expect((html.match(/account-context-chip\"/g) || []).length).toBe(0);
    expect(html).toContain('Admin');
    expect(html).toContain('Cloud account');
    expect(html).not.toContain('Manage workspaces, access, and billing for this account.');
    expect(html).not.toContain('portal-account-context-summary');
  });

  it('renders a view-only access surface when the account cannot manage access', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_ro',
              name: 'Observer Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'tech',
              can_manage: false,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_ro',
                  display_name: 'Observed Workspace',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('Tech');
    expect(html).toContain('Review hosted workspace health here and open ready workspaces. An owner or admin must handle setup and workspace changes.');
    expect(html).toContain('Review who has access. An owner or admin must make changes.');
    expect(html).toContain('An owner or admin on this account needs to open hosted billing.');
    expect(html).toContain('Try first');
    expect(html).toContain('Scope');
    expect(html).toContain('Include');
    expect(html).toContain('data-can-manage="false"');
    expect(html).toContain('Open workspace');
    expect(html).not.toContain('/settings/infrastructure?add=linux-host');
    expect(html).not.toContain('>Install agents</button>');
    expect(html).not.toContain('Invite people, change roles, and remove account access.');
    expect(html).not.toContain('data-action="invite-member"');
    expect(html).not.toContain('data-action="set-access-job"');
    expect(html).not.toContain('Self-hosted billing, licenses, refunds, and privacy stay in Billing.');
    expect(html).not.toContain('Use support only when the Workspaces, Access, or hosted Billing path has already stopped you.');
    expect(html).not.toContain('Workspace or access path failed');
    expect(html).not.toContain('use Lifecycle only when an account-level change is required');
  });

  it('renders read-only account roles without leaking internal identifiers', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_view',
              name: 'Viewer Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'read_only',
              can_manage: false,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_view',
                  display_name: 'Viewer Workspace',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('Read-only');
    expect(html).not.toContain('Read_only role');
    expect(html).not.toContain('READ_ONLY');
  });

  it('keeps hosted view-only empty accounts on plain review surfaces', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_view_empty',
              name: 'Empty Hosted Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'read_only',
              can_manage: false,
              has_billing: true,
              members: [],
              workspaces: [],
            },
          ],
        }),
      })
    );

    expect(html).toContain('No hosted workspaces are attached yet. An owner or admin must create the first one.');
    expect(html).toContain('data-can-manage="false"');
  });

  it('keeps workspaces empty state honest for hosted view-only accounts with no workspace yet', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_view_empty',
              name: 'Empty Hosted Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'read_only',
              can_manage: false,
              has_billing: true,
              members: [],
              workspaces: [],
            },
          ],
        }),
      })
    );

    expect(html).toContain('No hosted workspaces are attached yet. An owner or admin must create the first one.');
    expect(html).toContain('data-can-manage="false"');
  });

  it('keeps workspaces empty state honest for managed hosted accounts with no workspace yet', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_manage_empty',
              name: 'Managed Empty Account',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [],
            },
          ],
        }),
      })
    );

    expect(html).toContain('No clients yet. Add one to get started.');
    expect(html).toContain('Add client');
    expect(html).not.toContain('No hosted workspaces yet. Create one to get started.');
  });

  it('keeps suspended hosted view-only accounts on review surfaces', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_view_suspended',
              name: 'Suspended Hosted Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'read_only',
              can_manage: false,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_view_suspended',
                  display_name: 'Paused Workspace',
                  state: 'suspended',
                  healthy: true,
                  health_status: 'healthy',
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('Paused Workspace');
    expect(html).toContain('Suspended');
    expect(html).toContain('data-can-manage="false"');
  });

  it('keeps workspace facts honest when only suspended workspaces remain', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_view_suspended',
              name: 'Suspended Hosted Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'read_only',
              can_manage: false,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_view_suspended',
                  display_name: 'Paused Workspace',
                  state: 'suspended',
                  healthy: true,
                  health_status: 'healthy',
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('Suspended');
    expect(html).toContain('Paused Workspace');
    expect(html).not.toContain('Active workspaces look clear for routine use.');
  });

  it('renders a billing-first self-hosted shell when no hosted accounts are attached', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [],
        }),
      })
    );

    expect(html).toContain('Support');
    expect(html).not.toContain('data-shell-section="workspaces"');
    expect(html).not.toContain('data-shell-section="access"');
    expect(html).toContain('Self-hosted billing');
    expect(html).toContain('Use self-hosted billing only for self-hosted purchases.');
    expect(html).toContain('Upgrade self-hosted plan');
    expect(html).toContain('Escalate with the same self-hosted billing path and the exact failed step.');
    expect(html).toContain('Billing');
    expect(html).not.toContain('Escalate with the same hosted billing action or self-hosted path and the exact failed step.');
    expect(html).not.toContain('Workspace or access path failed');
    expect(html).not.toContain('Hosted workspace or access');
    expect(html).not.toContain('Self-hosted commercial services');
  });

  it('renders a portal-owned self-hosted upgrade path when the app hands off an upgrade intent', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          has_self_hosted_commercial: false,
          email_sign_in_available: true,
          provider_hosted_mode: false,
          accounts: [
            {
              id: 'acct_hosted',
              name: 'Hosted Account',
              kind: 'cloud',
              kind_label: 'Cloud',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [],
            },
          ],
        }),
        billingState: createBillingState({
          openBillingPanelID: 'upgrade-billing-panel',
          upgradeFeatureKey: 'self_hosted_plan',
        }),
        activeSection: 'billing',
      })
    );

    expect(html).toContain('Pulse Account owns the commercial handoff for self-hosted upgrades from the app.');
    expect(html).toContain('Compare self-hosted plans');
    expect(html).toContain(
      'Compare self-hosted Community and Pro plans instead of by monitored-system volume.',
    );
    expect(html).toContain('Plan comparison');
    expect(html).toContain('id="upgrade-billing-root"');
    expect(html).toContain(
      'Choose the self-hosted tier that fits how you run Pulse: Community monitors your infrastructure for free, and Pro adds Patrol, alert investigation, and extended history. Pulse Account will send completed checkout directly back to the Plans page in Pulse.',
    );
    expect(html).not.toContain('Relay');
    expect(html).toContain('Pulse Account owns self-hosted plan selection and checkout for self-hosted upgrades.');
    expect(html).not.toContain('id="open-manage-billing"');
    expect(html).not.toContain('id="open-retrieve-billing"');
  });

  it('renders signed-out portal with error and success login states', function() {
    var errorHTML = renderSignedOutPortalHTML(
      createContext({
        bootstrap: createBootstrap({ authenticated: false, email: '' }),
        loginState: createLoginState({
          emailValue: 'buyer@example.com',
          request: {
            pending: false,
            error: 'Invalid email',
          },
        }),
      })
    );
    var successHTML = renderSignedOutPortalHTML(
      createContext({
        bootstrap: createBootstrap({ authenticated: false, email: '' }),
        loginState: createLoginState({
          emailValue: 'buyer@example.com',
          success: true,
          request: {
            pending: false,
            error: '',
          },
        }),
      })
    );

    expect(errorHTML).toContain('value="buyer@example.com"');
    expect(errorHTML).toContain('Invalid email');
    expect(errorHTML).toContain('portal-auth-shell');
    expect(errorHTML).toContain('Email sign-in link');
    expect(errorHTML).toContain('Commercial email');
    expect(errorHTML).toContain('Send sign-in link');
    expect(successHTML).toContain('If that email is registered, a sign-in link is on the way.');
    expect(successHTML).toContain('data-portal-action="resend-magic-link"');
  });

  it('treats suspended workspaces as parked rather than ready', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_suspend',
              name: 'Suspended MSP',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_suspended',
                  display_name: 'Paused Workspace',
                  state: 'suspended',
                  healthy: true,
                  health_status: 'healthy',
                  last_health_check: '2026-03-26T10:10:00Z',
                  created_at: '2026-03-26T10:00:00Z',
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('Suspended');
    expect(html).toContain('This client is suspended.');
    expect(html).not.toContain('This workspace is suspended.');
    expect(html).toContain('Add client');
    expect(html).toContain('Paused Workspace');
  });

  it('preserves the simplified top-tab shell hooks in the rendered shell', function() {
    var html = renderAuthenticatedPortalHTML(createContext());
    expect(html).toContain('portal-shell-main');
    expect(html).toContain('portal-tab-bar');
    expect(html).not.toContain('portal-shell-layout');
  });

  it('renders hosted MSP plan, trial end date, and client quota in Clients and Billing', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_solo',
              name: 'Northwind MSP',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              hosted_plan: {
                plan_version: 'msp_solo',
                plan_name: 'Solo',
                workspace_limit: 3,
                subscription_state: 'trial',
                trial_ends_at: '2026-12-22T00:00:00Z',
              },
              members: [],
              workspaces: [
                {
                  id: 'ws_1',
                  display_name: 'Acme Client',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                  created_at: '2026-12-08T10:00:00Z',
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('Solo trial');
    expect(html).toContain('1 of 3 clients');
    expect(html).toContain('Solo plan · 1 of 3 clients · Trial ends Dec 22, 2026');
    expect(html).toContain('data-action="toggle-add-workspace"');
    expect(html).not.toContain('Upgrade plan');
  });

  it('shows Upgrade plan and disables Add client when an MSP hits its hosted client limit', function() {
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_full',
              name: 'Full Solo MSP',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              hosted_plan: {
                plan_version: 'msp_solo',
                plan_name: 'Solo',
                workspace_limit: 2,
                subscription_state: 'active',
                current_period_end: '2027-01-08T00:00:00Z',
              },
              members: [],
              workspaces: [
                { id: 'ws_1', display_name: 'Client One', state: 'active', healthy: true, health_status: 'healthy' },
                { id: 'ws_2', display_name: 'Client Two', state: 'active', healthy: true, health_status: 'healthy' },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('2 of 2 clients');
    expect(html).toContain('Upgrade plan');
    expect(html).toContain('Renews Jan 8, 2027');
    expect(html).not.toContain('data-action="toggle-add-workspace"');
  });

  it('avoids inline styles in empty MSP workspace state and sets aria state on tabs, unknown alert badges, and access tasks', function() {
    var emptyHtml = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_empty',
              name: 'Empty MSP',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [],
            },
          ],
        }),
        activeSection: 'workspaces',
      })
    );

    expect(emptyHtml).not.toContain('style="');
    expect(emptyHtml).toContain('class="empty-state-actions"');
    expect(emptyHtml).toContain('data-shell-section="workspaces" aria-current="page"');
    expect(emptyHtml).not.toContain('data-shell-section="access" aria-current="page"');
    expect(emptyHtml).toContain('data-access-job="invite" aria-pressed="false"');

    var unknownAlertsHtml = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_alerts',
              name: 'Alert MSP',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [
                { id: 'ws_1', display_name: 'Client One', state: 'active', healthy: true, health_status: 'healthy' },
              ],
            },
          ],
        }),
      })
    );

    expect(unknownAlertsHtml).toContain('class="badge badge-alert-unknown" title="No alert data yet" aria-label="No alert data yet"');
  });

  it('surfaces stale health checks, last agent recency, readable alert ages, and mobile status labels', function() {
    var now = Date.now();
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_stale',
              name: 'Ridgeline Managed IT',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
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
                  active_critical_alert_count: 0,
                  active_warning_alert_count: 0,
                  active_alerts_updated_at: new Date(now - 18 * 60 * 60_000).toISOString(),
                  last_agent_seen_at: new Date(now - 22 * 60_000).toISOString(),
                  last_health_check: new Date(now - 18 * 60_000).toISOString(),
                  created_at: '2026-09-04T09:00:00Z',
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('0 ready clients');
    expect(html).toContain('1 client to review');
    expect(html).toContain('class="badge badge-stale" title="Last health check was healthy 18m ago (stale)">Stale · 18m</span>');
    expect(html).toContain('Last agent 22m ago');
    expect(html).toContain('class="badge badge-alert-unverified" title="Last recorded: 0 active alerts · as of 18h ago (health check stale)">Last: 0 alerts</span>');
    expect(html).toContain('id="workspace-management-active-alerts-acct_stale"');
    expect(html).toContain('data-label="Setup"');
    expect(html).toContain('data-label="Alerts"');
    expect(html).toContain('data-label="Health"');
    expect(html).not.toContain('1080 min ago');
  });

  it('keeps green quiet alerts on healthy active clients while qualifying unhealthy and suspended snapshots', function() {
    var now = Date.now();
    var html = renderAuthenticatedPortalHTML(
      createContext({
        bootstrap: createBootstrap({
          accounts: [
            {
              id: 'acct_alert_truth',
              name: 'Northstar Managed IT',
              kind: 'msp',
              kind_label: 'MSP',
              role: 'owner',
              can_manage: true,
              has_billing: true,
              members: [],
              workspaces: [
                {
                  id: 'ws_healthy',
                  display_name: 'Cedar Ridge Clinic',
                  state: 'active',
                  healthy: true,
                  health_status: 'healthy',
                  setup_status: 'ready',
                  agent_count: 4,
                  alert_route_count: 1,
                  report_schedule_count: 1,
                  active_critical_alert_count: 0,
                  active_warning_alert_count: 0,
                  active_alerts_updated_at: new Date(now - 4 * 60_000).toISOString(),
                  last_health_check: new Date(now - 60_000).toISOString(),
                },
                {
                  id: 'ws_unhealthy',
                  display_name: 'Bayside Freight',
                  state: 'active',
                  healthy: false,
                  health_status: 'unhealthy',
                  setup_status: 'ready',
                  agent_count: 4,
                  alert_route_count: 1,
                  report_schedule_count: 1,
                  active_critical_alert_count: 0,
                  active_warning_alert_count: 0,
                  active_alerts_updated_at: new Date(now - 4 * 60 * 60_000).toISOString(),
                  last_health_check: new Date(now - 60_000).toISOString(),
                },
                {
                  id: 'ws_suspended',
                  display_name: 'Summit Legal',
                  state: 'suspended',
                  healthy: false,
                  health_status: 'unhealthy',
                  setup_status: 'ready',
                  agent_count: 2,
                  alert_route_count: 1,
                  report_schedule_count: 1,
                  active_critical_alert_count: 0,
                  active_warning_alert_count: 0,
                  active_alerts_updated_at: new Date(now - 12 * 24 * 60 * 60_000).toISOString(),
                  last_health_check: new Date(now - 12 * 24 * 60 * 60_000).toISOString(),
                },
              ],
            },
          ],
        }),
      })
    );

    expect(html).toContain('class="badge badge-alert-quiet" title="0 active alerts · as of 4m ago">0 active alerts</span>');
    expect(html).toContain('class="badge badge-alert-unverified" title="Last recorded: 0 active alerts · as of 4h ago (health check unhealthy)">Last: 0 alerts</span>');
    expect(html).toContain('class="badge badge-alert-paused" title="Last recorded: 0 active alerts · as of 12d ago (workspace suspended)">Last: 0 alerts</span>');
  });
});
