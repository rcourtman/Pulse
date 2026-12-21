import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { installPortalApp } from './app';
import { createPortalRuntime } from './runtime';
import { resetPortalServerClockOffset } from './server_clock';
import { createPortalStore } from './store';
import type { PortalBootstrapData } from './types';

function jsonResponse(payload: unknown, ok = true, status = ok ? 200 : 500) {
  return {
    ok,
    status,
    headers: new Headers({ 'content-type': 'application/json' }),
    json: vi.fn().mockResolvedValue(payload),
    text: vi.fn().mockResolvedValue(typeof payload === 'string' ? payload : JSON.stringify(payload)),
  };
}

async function flushAsync() {
  await Promise.resolve();
  await Promise.resolve();
  await Promise.resolve();
  await new Promise(function(resolve) {
    setTimeout(resolve, 0);
  });
}

const bootstrapDefaults: Omit<PortalBootstrapData, 'authenticated' | 'email' | 'accounts'> = {
  has_self_hosted_commercial: false,
  email_sign_in_available: true,
  provider_hosted_mode: false,
  public_site_url: 'https://pulserelay.pro',
  support_email: 'support@pulserelay.pro',
  commercial_api_base_url: '/api/portal/commercial',
  portal_path: '/portal',
  bootstrap_path: '/api/portal/bootstrap',
  magic_link_request_path: '/api/public/magic-link/request',
  signup_path: '/signup',
  logout_path: '/auth/logout',
  account_api_base_path: '/api/accounts',
  portal_api_base_path: '/api/portal',
};

describe('portal app', function() {
  beforeEach(function() {
    resetPortalServerClockOffset();
    document.body.innerHTML = `
      <div id="portal-user-info"></div>
      <div id="portal-app-root"></div>
      <div id="toast"></div>
    `;
    vi.restoreAllMocks();
  });

  afterEach(function() {
    resetPortalServerClockOffset();
    vi.useRealTimers();
  });

  it('refreshes authenticated startup bootstrap through the owned app entrypoint', async function() {
    var store = createPortalStore(bootstrapDefaults, {
      authenticated: true,
      email: 'owner@example.com',
      accounts: [],
    });

    var fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      json: async function() {
        return {
          authenticated: true,
          email: 'updated@example.com',
          accounts: [],
        };
      },
    });
    vi.stubGlobal('fetch', fetchMock);

    var app = installPortalApp({
      bootstrapDefaults: bootstrapDefaults,
      store: store,
    });

    await app.startupRefresh;

    expect(fetchMock).toHaveBeenCalledWith('/api/portal/bootstrap', {
      headers: { Accept: 'application/json' },
    });
    expect(store.getBootstrap().email).toBe('updated@example.com');
  });

  it('falls back to anonymous bootstrap when startup refresh is unauthorized', async function() {
    var store = createPortalStore(bootstrapDefaults, {
      authenticated: true,
      email: 'owner@example.com',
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
          workspaces: [],
        },
      ],
    });

    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: false,
      status: 401,
    }));

    var app = installPortalApp({
      bootstrapDefaults: bootstrapDefaults,
      store: store,
    });

    await app.startupRefresh;

    expect(store.getBootstrap().authenticated).toBe(false);
    expect(store.getBootstrap().email).toBe('');
    expect(store.getBootstrap().accounts).toEqual([]);
  });

  it('starts from the owned runtime factory instead of import-time globals', function() {
    document.body.innerHTML = `
      <script id="pulse-account-bootstrap" type="application/json">
        {"authenticated":true,"email":"owner@example.com","public_site_url":"https://cloud.pulserelay.pro","accounts":[]}
      </script>
      <div id="portal-user-info"></div>
      <div id="portal-app-root"></div>
      <div id="toast"></div>
    `;

    var runtime = createPortalRuntime({
      authenticated: true,
      email: 'owner@example.com',
      public_site_url: 'https://cloud.pulserelay.pro',
      accounts: [],
    });

    expect(runtime.bootstrapDefaults.public_site_url).toBe('https://cloud.pulserelay.pro');
    expect(runtime.store.getBootstrap().authenticated).toBe(true);
    expect(runtime.store.getBootstrap().email).toBe('owner@example.com');
  });

  it('preserves utility handoff intent across the signed-out to authenticated portal transition', function() {
    var runtime = createPortalRuntime(
      {
        authenticated: false,
        email: '',
        public_site_url: 'https://cloud.pulserelay.pro',
        accounts: [],
      },
      {
        email: 'buyer@example.com',
        openBillingPanelID: 'retrieve-billing-panel',
        upgradePortalHandoffID: '',
        upgradeFeatureKey: '',
        upgradeTrialRequested: false,
      }
    );

    var app = installPortalApp({
      bootstrapDefaults: runtime.bootstrapDefaults,
      store: runtime.store,
    });

    expect((document.getElementById('portal-login-email') as HTMLInputElement | null)?.value).toBe('buyer@example.com');

    app.applyBootstrap({
      authenticated: true,
      email: 'buyer@example.com',
      has_self_hosted_commercial: true,
      email_sign_in_available: true,
      provider_hosted_mode: false,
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
          workspaces: [],
        },
      ],
    });

    expect(document.getElementById('retrieve-billing-panel')?.classList.contains('visible')).toBe(true);
    expect((document.getElementById('retrieve-inline-email') as HTMLInputElement | null)?.value).toBe('buyer@example.com');
    expect(runtime.store.getBillingState().openBillingPanelID).toBe('retrieve-billing-panel');
  });

  it('completes the signed-out magic-link flow through the real shell and auth runtime', async function() {
    var store = createPortalStore(bootstrapDefaults, {
      authenticated: false,
      email: '',
      accounts: [],
    });
    var fetchMock = vi.fn().mockResolvedValue(jsonResponse({}));
    vi.stubGlobal('fetch', fetchMock);

    installPortalApp({
      bootstrapDefaults: bootstrapDefaults,
      store: store,
    });

    var emailInput = document.getElementById('portal-login-email') as HTMLInputElement | null;
    expect(emailInput).not.toBeNull();
    emailInput!.value = 'buyer@example.com';
    emailInput!.dispatchEvent(new Event('input', { bubbles: true }));

    (document.getElementById('portal-login-send') as HTMLButtonElement).click();
    await flushAsync();

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/public/magic-link/request',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ email: 'buyer@example.com', target: 'portal' }),
      })
    );
    expect(document.getElementById('portal-app-root')?.textContent).toContain('If that email is registered, a sign-in link is on the way.');
  });

  it('completes the retrieve-license flow through the real authenticated app shell', async function() {
    var accounts = [
      {
        id: 'acct_1',
        name: 'Acme MSP',
        kind: 'msp',
        kind_label: 'MSP',
        role: 'owner',
        can_manage: true,
        has_billing: true,
        members: [],
        workspaces: [],
      },
    ];
    var store = createPortalStore(bootstrapDefaults, {
      authenticated: true,
      email: 'owner@example.com',
      has_self_hosted_commercial: true,
      email_sign_in_available: true,
      provider_hosted_mode: false,
      accounts: accounts,
    });
    var fetchMock = vi.fn(async function(input: RequestInfo | URL) {
      var url = String(input);
      if (url === '/api/portal/bootstrap') {
        return jsonResponse({
          authenticated: true,
          email: 'owner@example.com',
          has_self_hosted_commercial: true,
          email_sign_in_available: true,
          provider_hosted_mode: false,
          accounts: accounts,
        });
      }
      if (url === '/api/portal/commercial/v1/retrieve-license/request') {
        return jsonResponse({});
      }
      if (url === '/api/portal/commercial/v1/retrieve-license') {
        return jsonResponse({
          license: {
            token: 'pulse_token_123',
            tier: 'Pro',
            issued_at: '2026-03-01T10:00:00Z',
            expires_at: null,
            email: 'owner@example.com',
          },
        });
      }
      throw new Error('Unexpected fetch: ' + url);
    });
    vi.stubGlobal('fetch', fetchMock);

    var app = installPortalApp({
      bootstrapDefaults: bootstrapDefaults,
      store: store,
    });
    await app.startupRefresh;

    document.getElementById('open-retrieve-billing')?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    var retrievePanel = document.getElementById('retrieve-billing-panel');
    expect(retrievePanel?.classList.contains('visible')).toBe(true);

    var emailInput = document.getElementById('retrieve-inline-email') as HTMLInputElement | null;
    expect(emailInput?.value).toBe('owner@example.com');

    document.getElementById('retrieve-inline-request')?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    await flushAsync();

    var codeInput = document.getElementById('retrieve-inline-code') as HTMLInputElement | null;
    expect(codeInput).not.toBeNull();
    codeInput!.value = '123456';
    codeInput!.dispatchEvent(new Event('input', { bubbles: true }));
    document.getElementById('retrieve-inline-confirm')?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    await flushAsync();

    expect(fetchMock.mock.calls).toContainEqual([
      '/api/portal/commercial/v1/retrieve-license/request',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ email: 'owner@example.com' }),
      }),
    ]);
    expect(fetchMock.mock.calls).toContainEqual([
      '/api/portal/commercial/v1/retrieve-license',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ email: 'owner@example.com', code: '123456' }),
      }),
    ]);
    expect((store.getBillingState().flows.retrieve.result as { token?: string } | null)?.token).toBe('pulse_token_123');
    expect((document.getElementById('retrieve-inline-result') as HTMLElement | null)?.hidden).toBe(false);
    expect((document.getElementById('retrieve-inline-copy') as HTMLButtonElement | null)?.hidden).toBe(false);
    expect(document.getElementById('retrieve-inline-status')?.textContent).toContain('License retrieved successfully.');
  });

  it('renders the hosted access roster from bootstrap through the real authenticated account shell', async function() {
    var accounts = [
      {
        id: 'acct_1',
        name: 'Acme MSP',
        kind: 'msp',
        kind_label: 'MSP',
        role: 'owner',
        can_manage: true,
        has_billing: true,
        members: [
          { email: 'owner@example.com', role: 'owner', user_id: 'u_1' },
        ],
        workspaces: [],
      },
    ];
    var store = createPortalStore(bootstrapDefaults, {
      authenticated: true,
      email: 'owner@example.com',
      accounts: accounts,
    });
    var fetchMock = vi.fn()
      .mockResolvedValueOnce(jsonResponse({
        authenticated: true,
        email: 'owner@example.com',
        accounts: accounts,
      }));
    vi.stubGlobal('fetch', fetchMock);

    var app = installPortalApp({
      bootstrapDefaults: bootstrapDefaults,
      store: store,
    });
    await app.startupRefresh;

    document.querySelector('[data-shell-action="activate-section"][data-shell-section="access"]')?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    await flushAsync();

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(document.getElementById('access-section-acct_1')?.classList.contains('visible')).toBe(true);
    expect(document.getElementById('access-list-acct_1')?.textContent).toContain('owner@example.com');
  });

  it('announces status and error toasts with matching live-region semantics', function() {
    var store = createPortalStore(bootstrapDefaults, {
      authenticated: false,
      email: '',
      accounts: [],
    });
    var app = installPortalApp({
      bootstrapDefaults: bootstrapDefaults,
      store: store,
    });

    app.showToast('Client added');
    var toast = document.getElementById('toast');
    expect(toast?.getAttribute('role')).toBe('status');
    expect(toast?.getAttribute('aria-live')).toBe('polite');
    expect(toast?.getAttribute('aria-atomic')).toBe('true');

    app.showToast('Could not save', true);
    expect(toast?.getAttribute('role')).toBe('alert');
    expect(toast?.getAttribute('aria-live')).toBe('assertive');
  });

  it('calibrates Clients staleness and recency from bootstrap HTTP Date under skewed browser clocks', async function() {
    vi.useFakeTimers();
    var serverMs = Date.parse('2026-12-15T18:49:00Z');
    var accounts = [
      {
        id: 'acct_skew',
        name: 'Northwind MSP',
        kind: 'msp',
        kind_label: 'MSP',
        role: 'owner',
        can_manage: true,
        has_billing: true,
        members: [],
        workspaces: [
          {
            id: 'ws_fresh',
            display_name: 'Alpine Clinics',
            state: 'active',
            healthy: true,
            health_status: 'healthy' as const,
            setup_status: 'ready' as const,
            agent_count: 4,
            alert_route_count: 1,
            report_schedule_count: 1,
            last_health_check: '2026-12-15T18:48:30Z',
            last_agent_seen_at: '2026-12-15T18:47:00Z',
            created_at: '2026-11-18T10:00:00Z',
          },
          {
            id: 'ws_stale',
            display_name: 'Meridian Dental',
            state: 'active',
            healthy: true,
            health_status: 'healthy' as const,
            setup_status: 'ready' as const,
            agent_count: 3,
            alert_route_count: 1,
            report_schedule_count: 1,
            last_health_check: '2026-12-15T18:31:00Z',
            last_agent_seen_at: '2026-12-15T18:27:00Z',
            created_at: '2026-11-22T14:30:00Z',
          },
        ],
      },
    ];

    // +1h fast browser clock: Alpine Clinics must remain Healthy/Ready after bootstrap HTTP Date arrives.
    vi.setSystemTime(serverMs + 3_600_000);
    var storeFast = createPortalStore(bootstrapDefaults, {
      authenticated: true,
      email: 'owner@example.com',
      accounts: accounts,
    });
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      headers: new Headers({
        'content-type': 'application/json',
        date: new Date(serverMs).toUTCString(),
      }),
      json: async function() {
        return { authenticated: true, email: 'owner@example.com', accounts: accounts };
      },
    }));

    var appFast = installPortalApp({
      bootstrapDefaults: bootstrapDefaults,
      store: storeFast,
    });
    await appFast.startupRefresh;

    var freshRow = document.querySelector('[data-workspace-row="ws_fresh"]');
    var staleRow = document.querySelector('[data-workspace-row="ws_stale"]');
    expect(freshRow?.textContent).toContain('Healthy');
    expect(freshRow?.textContent).toContain('Ready');
    expect(freshRow?.textContent).toContain('Last agent 2m ago');
    expect(staleRow?.textContent).toContain('Stale · 18m');
    expect(staleRow?.textContent).toContain('Review');
    expect(staleRow?.textContent).toContain('Last agent 22m ago');

    // -1h slow browser clock: Meridian Dental must still surface Stale · 18m / Review.
    resetPortalServerClockOffset();
    vi.setSystemTime(serverMs - 3_600_000);
    var storeSlow = createPortalStore(bootstrapDefaults, {
      authenticated: true,
      email: 'owner@example.com',
      accounts: accounts,
    });
    var appSlow = installPortalApp({
      bootstrapDefaults: bootstrapDefaults,
      store: storeSlow,
    });
    await appSlow.startupRefresh;

    var slowStaleRow = document.querySelector('[data-workspace-row="ws_stale"]');
    expect(slowStaleRow?.textContent).toContain('Stale · 18m');
    expect(slowStaleRow?.textContent).toContain('Review');
    expect(slowStaleRow?.textContent).toContain('Last agent 22m ago');
  });
});
