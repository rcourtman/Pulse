import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  APP_BOOTSTRAP_HEALTH_RECHECK_MS,
  APP_BOOTSTRAP_HEALTH_TIMEOUT_MS,
  APP_BOOTSTRAP_SLOW_DELAY_MS,
  AppBootstrapStatus,
} from '@/components/AppBootstrapStatus';
import { readSSOReturnError } from '@/components/SSOReturnError';

const orgsApi = vi.hoisted(() => ({
  listMyInvitations: vi.fn(),
  acceptMyInvitation: vi.fn(),
  declineMyInvitation: vi.fn(),
}));
const client = vi.hoisted(() => ({ apiFetch: vi.fn(), clearAuth: vi.fn() }));

vi.mock('@/api/orgs', () => ({ OrgsAPI: orgsApi }));
vi.mock('@/utils/apiClient', () => client);

const jsonResponse = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });

const refuseEveryOrganization = () =>
  client.apiFetch.mockImplementation(async (url: string) => {
    if (url === '/api/state/summary') {
      return jsonResponse(403, {
        error: 'default_org_access_denied',
        message: 'User is not a member of the default organization',
      });
    }
    if (url === '/api/security/status') return jsonResponse(200, {});
    return jsonResponse(200, { success: true });
  });

describe('AppBootstrapStatus', () => {
  beforeEach(() => {
    client.apiFetch.mockResolvedValue(new Response('unavailable', { status: 503 }));
  });

  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    vi.clearAllMocks();
  });

  it('offers pending invitations to a signed-in user with no organization', async () => {
    refuseEveryOrganization();
    orgsApi.listMyInvitations.mockResolvedValue([
      {
        orgId: 'acme',
        orgDisplayName: 'Acme',
        userId: 'bob',
        role: 'viewer',
        invitedAt: '2026-11-03T00:00:00Z',
        invitedBy: 'alice',
      },
    ]);
    render(() => <AppBootstrapStatus failed />);

    expect(await screen.findByText('Acme')).toBeVisible();
    expect(screen.getByRole('main')).toHaveAccessibleName('No organization access yet');
    expect(screen.queryByRole('button', { name: 'Retry connection' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open troubleshooting guide' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Sign out' }));
    await waitFor(() =>
      expect(client.apiFetch).toHaveBeenCalledWith(
        '/api/logout',
        expect.objectContaining({ method: 'POST' }),
      ),
    );
  });

  it('lets its fallback probe recover stale default before claiming no organization access', async () => {
    client.apiFetch.mockImplementation(
      async (url: string, options?: { recoverDefaultOrg?: boolean }) => {
        if (url === '/api/state/summary' && options?.recoverDefaultOrg)
          return jsonResponse(200, {});
        return jsonResponse(403, { error: 'default_org_access_denied' });
      },
    );
    render(() => <AppBootstrapStatus failed />);
    await waitFor(() =>
      expect(client.apiFetch).toHaveBeenCalledWith(
        '/api/state/summary',
        expect.objectContaining({ recoverDefaultOrg: true }),
      ),
    );
    expect(screen.getByRole('main')).toHaveAccessibleName('Could not check your session');
    expect(screen.queryByText('No organization access yet')).toBeNull();
    expect(orgsApi.listMyInvitations).not.toHaveBeenCalled();
    expect(client.clearAuth).not.toHaveBeenCalled();
  });

  it('says that the organization is suspended instead of blaming the connection', async () => {
    client.apiFetch.mockImplementation(async (url: string) =>
      url === '/api/state/summary'
        ? jsonResponse(403, { error: 'org_suspended', message: 'Organization is suspended' })
        : jsonResponse(200, {}),
    );
    render(() => <AppBootstrapStatus failed />);

    expect(
      await screen.findByRole('heading', { name: 'Your organization is suspended' }),
    ).toBeVisible();
    expect(screen.getByRole('button', { name: 'Sign out' })).toBeVisible();
    expect(screen.queryByText('Could not check your session')).toBeNull();
  });

  it('tells a user without invitations who can grant access', async () => {
    refuseEveryOrganization();
    orgsApi.listMyInvitations.mockResolvedValue([]);
    render(() => <AppBootstrapStatus failed />);

    expect(
      await screen.findByText('Ask a Pulse administrator to add you to an organization.'),
    ).toBeVisible();
  });

  it('does not probe organization access while the bootstrap is still running', () => {
    render(() => <AppBootstrapStatus />);
    expect(client.apiFetch).not.toHaveBeenCalled();
  });

  it('names and announces the initial connection work', () => {
    render(() => <AppBootstrapStatus />);

    expect(screen.getByRole('main')).toHaveAccessibleName('Connecting to Pulse');
    expect(screen.getByRole('status')).toHaveTextContent(
      'Checking your session and preparing the workspace.',
    );
    expect(screen.queryByRole('button', { name: 'Retry connection' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open troubleshooting guide' })).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps the returned reason separate from a pending or failed session check', async () => {
    const [failed, setFailed] = createSignal(false);
    const onRetry = vi.fn();
    const message = readSSOReturnError(new URLSearchParams('saml=error&saml_error=invalid_state'));
    render(() => (
      <AppBootstrapStatus failed={failed()} onRetry={onRetry} ssoReturnError={message} />
    ));

    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('Last single sign-on attempt');
    expect(alert).toHaveTextContent('The sign-in attempt expired. Please try again.');
    expect(screen.getByRole('status')).toHaveTextContent('Checking your session');
    expect(client.apiFetch).not.toHaveBeenCalled();

    setFailed(true);
    expect(screen.getByRole('alert')).toBe(alert);
    expect(screen.getByRole('status')).toHaveTextContent(
      'Your saved sign-in details have not been cleared.',
    );
    const help = screen.getByRole('link', { name: 'Open troubleshooting guide' });
    expect(help).toHaveAttribute('href', '/docs/TROUBLESHOOTING');
    expect(help).toHaveAttribute('target', '_self');
    fireEvent.click(await screen.findByRole('button', { name: 'Retry connection' }));
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it('keeps waiting while making a slow bootstrap understandable and retryable', async () => {
    vi.useFakeTimers();
    client.apiFetch.mockImplementation(async () =>
      jsonResponse(200, { status: 'healthy', dependencies: { websocket: true } }),
    );
    const onRetry = vi.fn();
    render(() => <AppBootstrapStatus onRetry={onRetry} />);

    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_SLOW_DELAY_MS);

    expect(client.apiFetch).toHaveBeenCalledWith(
      '/api/health',
      expect.objectContaining({ cache: 'no-store' }),
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      'Pulse is taking longer than expected to respond.',
    );
    expect(screen.getByText('You can keep waiting, or retry the connection.')).toBeVisible();
    const help = screen.getByRole('link', { name: 'Open troubleshooting guide' });
    expect(help).toHaveAttribute('href', '/docs/TROUBLESHOOTING.md');
    expect(help).toHaveAttribute('target', '_self');

    const retry = screen.getByRole('button', { name: 'Retry connection' });
    fireEvent.click(retry);
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it('does not check server health before the bootstrap is slow', async () => {
    vi.useFakeTimers();
    render(() => <AppBootstrapStatus />);
    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_SLOW_DELAY_MS - 1);
    expect(client.apiFetch).not.toHaveBeenCalled();
  });

  it('says when the server answers but its dashboard state build has stalled', async () => {
    vi.useFakeTimers();
    client.apiFetch.mockImplementation(async () =>
      jsonResponse(200, { status: 'healthy', websocketStateStalled: true }),
    );
    render(() => <AppBootstrapStatus />);

    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_SLOW_DELAY_MS);

    expect(screen.getByRole('main')).toHaveAccessibleName('Connecting to Pulse');
    expect(screen.getByRole('status')).toHaveTextContent(
      'The Pulse server is responding, but preparing dashboard data has been stalled for at least 30 seconds.',
    );
    expect(screen.getByRole('button', { name: 'Retry connection' })).toBeVisible();
    expect(screen.getByRole('link', { name: 'Open troubleshooting guide' })).toHaveAttribute(
      'href',
      '/docs/TROUBLESHOOTING.md',
    );
  });

  it('says when the server does not answer its health check', async () => {
    vi.useFakeTimers();
    client.apiFetch.mockRejectedValue(new TypeError('Failed to fetch'));
    render(() => <AppBootstrapStatus />);

    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_SLOW_DELAY_MS);

    expect(screen.getByRole('status')).toHaveTextContent(
      'Pulse did not answer its health check. The server may be stopped, still starting or unreachable from this browser.',
    );
    expect(screen.getByRole('button', { name: 'Retry connection' })).toBeVisible();
  });

  it('treats an unhealthy or proxy error response as no answer', async () => {
    vi.useFakeTimers();
    client.apiFetch.mockImplementation(
      async () => new Response('<html>Bad gateway</html>', { status: 502 }),
    );
    render(() => <AppBootstrapStatus />);

    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_SLOW_DELAY_MS);

    expect(screen.getByRole('status')).toHaveTextContent('Pulse did not answer its health check.');
  });

  it('gives up on a hung health check and reports no answer', async () => {
    vi.useFakeTimers();
    client.apiFetch.mockImplementation(
      (_url: string, options?: { signal?: AbortSignal }) =>
        new Promise<Response>((_resolve, reject) => {
          options?.signal?.addEventListener('abort', () =>
            reject(new DOMException('Aborted', 'AbortError')),
          );
        }),
    );
    render(() => <AppBootstrapStatus />);

    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_SLOW_DELAY_MS);
    expect(screen.getByRole('status')).toHaveTextContent(
      'Pulse is taking longer than expected to respond.',
    );

    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_HEALTH_TIMEOUT_MS);
    expect(screen.getByRole('status')).toHaveTextContent('Pulse did not answer its health check.');
  });

  it('rechecks health while still waiting and clears a stall that has ended', async () => {
    vi.useFakeTimers();
    let stalled = true;
    client.apiFetch.mockImplementation(async () =>
      jsonResponse(
        200,
        stalled ? { status: 'healthy', websocketStateStalled: true } : { status: 'healthy' },
      ),
    );
    render(() => <AppBootstrapStatus />);

    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_SLOW_DELAY_MS);
    expect(screen.getByRole('status')).toHaveTextContent(
      'preparing dashboard data has been stalled',
    );

    stalled = false;
    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_HEALTH_RECHECK_MS - 1);
    expect(client.apiFetch).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(client.apiFetch).toHaveBeenCalledTimes(2);
    expect(screen.getByRole('status')).toHaveTextContent(
      'Pulse is taking longer than expected to respond.',
    );
  });

  it('stops checking health and aborts an in-flight check when the bootstrap ends', async () => {
    vi.useFakeTimers();
    let signal: AbortSignal | undefined;
    client.apiFetch.mockImplementation((_url: string, options?: { signal?: AbortSignal }) => {
      signal = options?.signal;
      return new Promise<Response>(() => {});
    });
    const view = render(() => <AppBootstrapStatus />);
    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_SLOW_DELAY_MS);
    expect(signal?.aborted).toBe(false);

    view.unmount();
    expect(signal?.aborted).toBe(true);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('announces a failed session check immediately without suggesting it is still running', () => {
    const onRetry = vi.fn();
    render(() => <AppBootstrapStatus failed onRetry={onRetry} />);

    expect(screen.getByRole('main')).toHaveAccessibleName('Could not check your session');
    expect(screen.getByRole('status')).toHaveTextContent(
      'Your saved sign-in details have not been cleared.',
    );
    expect(screen.queryByText(/You can keep waiting/)).toBeNull();
    expect(screen.queryByText(/Checking your session and preparing/)).toBeNull();
    const retry = screen.getByRole('button', { name: 'Retry connection' });
    expect(retry).toBeVisible();
    fireEvent.click(retry);
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it('cancels a completed bootstrap timer and gives a fresh attempt its full waiting period', async () => {
    vi.useFakeTimers();
    const first = render(() => <AppBootstrapStatus />);
    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_SLOW_DELAY_MS - 1);
    expect(screen.queryByRole('button', { name: 'Retry connection' })).toBeNull();

    first.unmount();
    expect(vi.getTimerCount()).toBe(0);

    render(() => <AppBootstrapStatus />);
    await vi.advanceTimersByTimeAsync(1);
    expect(screen.getByRole('status')).toHaveTextContent(
      'Checking your session and preparing the workspace.',
    );
    expect(screen.queryByRole('button', { name: 'Retry connection' })).toBeNull();

    await vi.advanceTimersByTimeAsync(APP_BOOTSTRAP_SLOW_DELAY_MS - 1);
    expect(screen.getByRole('button', { name: 'Retry connection' })).toBeVisible();
  });
});
