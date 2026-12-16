import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';

const apiFetchJSONMock = vi.hoisted(() => vi.fn());
const isPulseHttpsMock = vi.hoisted(() => vi.fn(() => false));

vi.mock('@/utils/apiClient', () => ({
  apiFetchJSON: apiFetchJSONMock,
}));

vi.mock('@/utils/logger', () => ({
  logger: { debug: vi.fn(), info: vi.fn(), warn: vi.fn(), error: vi.fn() },
}));

vi.mock('@/utils/url', () => ({
  isPulseHttps: isPulseHttpsMock,
}));

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

describe('SecurityWarning', () => {
  beforeEach(() => {
    apiFetchJSONMock.mockReset();
    isPulseHttpsMock.mockReset();
    isPulseHttpsMock.mockReturnValue(false);
    localStorage.clear();
  });

  afterEach(() => {
    syncSessionPresentationPolicy(null);
    cleanup();
    vi.restoreAllMocks();
  });

  it('does not render for private authenticated setup debt', async () => {
    const pendingStatus = deferred<any>();
    apiFetchJSONMock.mockReturnValue(pendingStatus.promise);

    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    expect(screen.queryByText(/Security score:/i)).not.toBeInTheDocument();

    pendingStatus.resolve({
      apiTokenConfigured: false,
      credentialsEncrypted: true,
      exportProtected: true,
      hasAuditLogging: false,
      hasAuthentication: true,
      hasHTTPS: false,
      publicAccess: false,
    });

    await waitFor(() => {
      expect(apiFetchJSONMock).toHaveBeenCalled();
    });

    expect(screen.queryByText(/Security score:/i)).not.toBeInTheDocument();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('renders for active exposure states', async () => {
    const pendingStatus = deferred<any>();
    apiFetchJSONMock.mockReturnValue(pendingStatus.promise);

    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    pendingStatus.resolve({
      apiTokenConfigured: false,
      credentialsEncrypted: true,
      exportProtected: true,
      hasAuditLogging: false,
      hasAuthentication: false,
      hasHTTPS: false,
      publicAccess: true,
    });

    await waitFor(() => {
      expect(screen.getByText(/Security score:/i)).toBeInTheDocument();
    });

    expect(screen.getByText(/authentication is off/i)).toHaveClass('font-semibold');
    expect(screen.getByText(/could read stored credentials/i)).toBeInTheDocument();
    const banner = screen.getByRole('status');
    expect(banner).not.toHaveClass('fixed');
    expect(screen.getByRole('link', { name: 'Learn More' })).toHaveAttribute(
      'href',
      '/docs/SECURITY',
    );
  });

  it('Issue1650 renders nothing for a status payload truncated below privileged', async () => {
    const pendingStatus = deferred<any>();
    apiFetchJSONMock.mockReturnValue(pendingStatus.promise);

    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    // What a kiosk token (monitoring:read only) actually receives: identity
    // fields, and none of the posture fields the score is computed from.
    pendingStatus.resolve({
      detailLevel: 'authenticated',
      hasAuthentication: true,
      requiresAuth: true,
      tokenScopes: ['monitoring:read'],
    });

    await waitFor(() => {
      expect(apiFetchJSONMock).toHaveBeenCalled();
    });

    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    expect(screen.queryByText(/Security score:/i)).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Enable Security/i })).not.toBeInTheDocument();
  });

  it('Issue1650 still warns a privileged payload that genuinely lacks export protection', async () => {
    const pendingStatus = deferred<any>();
    apiFetchJSONMock.mockReturnValue(pendingStatus.promise);

    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    pendingStatus.resolve({
      detailLevel: 'privileged',
      apiTokenConfigured: false,
      credentialsEncrypted: true,
      exportProtected: false,
      hasAuditLogging: false,
      hasAuthentication: true,
      hasHTTPS: true,
      publicAccess: false,
    });

    await waitFor(() => {
      expect(screen.getByText(/Security score:/i)).toBeInTheDocument();
    });

    expect(screen.getByRole('link', { name: /Enable Security/i })).toBeInTheDocument();
  });

  it('does not fabricate a score or omitted posture rows on truncated public payloads', async () => {
    apiFetchJSONMock.mockResolvedValue({
      detailLevel: 'public',
      hasAuthentication: false,
      requiresAuth: false,
    });

    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    expect(await screen.findByText('Authentication is disabled')).toBeInTheDocument();
    expect(screen.queryByText(/Security score:/i)).not.toBeInTheDocument();

    const detailsToggle = screen.getByRole('button', { name: /Show Details/i });
    expect(detailsToggle).toHaveAttribute('aria-expanded', 'false');
    const controlsId = detailsToggle.getAttribute('aria-controls');
    expect(controlsId).toBeTruthy();

    fireEvent.click(detailsToggle);
    expect(detailsToggle).toHaveAttribute('aria-expanded', 'true');
    const detailsPanel = document.getElementById(controlsId!);
    expect(detailsPanel).toBeInTheDocument();
    expect(within(detailsPanel!).getByText('Authentication enabled')).toBeInTheDocument();
    expect(within(detailsPanel!).getByText('HTTPS connection')).toBeInTheDocument();
    expect(within(detailsPanel!).queryByText('Export requires authentication')).toBeNull();
    expect(within(detailsPanel!).queryByText('API token configured')).toBeNull();
    expect(
      within(detailsPanel!).getByText(
        /Full posture checks require authentication and administrator access/i,
      ),
    ).toBeInTheDocument();
  });

  it('honors backend proxy hasHTTPS consistently across warning visibility, message, score, and details', async () => {
    isPulseHttpsMock.mockReturnValue(false);
    apiFetchJSONMock.mockResolvedValue({
      detailLevel: 'privileged',
      apiTokenConfigured: true,
      credentialsEncrypted: true,
      exportProtected: false,
      hasAuditLogging: false,
      hasAuthentication: true,
      hasHTTPS: true,
      publicAccess: true,
    });

    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    expect(await screen.findByText('4/5')).toBeInTheDocument();
    expect(
      screen.getByText(
        'This request was not classified as private. Pulse is still missing protected exports.',
      ),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Show Details/i }));
    const list = screen.getByRole('list');
    const items = within(list).getAllByRole('listitem');
    expect(items.map((item) => item.textContent?.replace(/\s+/g, ' ').trim())).toEqual([
      'YesCredentials encrypted at rest',
      'NoExport requires authentication',
      'YesAPI token configured',
      'YesAuthentication enabled',
      'YesHTTPS connection',
      'NoAudit logging enabled (not scored)',
    ]);
  });

  it('suppresses false public-HTTP warning when backend reports proxy HTTPS and other controls pass', async () => {
    isPulseHttpsMock.mockReturnValue(false);
    apiFetchJSONMock.mockResolvedValue({
      detailLevel: 'privileged',
      apiTokenConfigured: true,
      credentialsEncrypted: true,
      exportProtected: true,
      hasAuditLogging: false,
      hasAuthentication: true,
      hasHTTPS: true,
      publicAccess: true,
    });

    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    await waitFor(() => {
      expect(apiFetchJSONMock).toHaveBeenCalled();
    });
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('reflects credentialsEncrypted: false in both score and details', async () => {
    apiFetchJSONMock.mockResolvedValue({
      detailLevel: 'privileged',
      apiTokenConfigured: true,
      credentialsEncrypted: false,
      exportProtected: false,
      hasAuditLogging: true,
      hasAuthentication: true,
      hasHTTPS: true,
      publicAccess: false,
    });

    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    expect(await screen.findByText('3/5')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /Show Details/i }));
    const firstItem = within(screen.getByRole('list')).getAllByRole('listitem')[0];
    expect(firstItem.textContent).toContain('No');
    expect(firstItem.textContent).toContain('Credentials encrypted at rest');
  });

  it('opens an accessible click and keyboard dismiss menu without dismissing immediately on trigger click', async () => {
    apiFetchJSONMock.mockResolvedValue({
      detailLevel: 'privileged',
      apiTokenConfigured: false,
      credentialsEncrypted: true,
      exportProtected: false,
      hasAuditLogging: false,
      hasAuthentication: true,
      hasHTTPS: true,
      publicAccess: false,
    });

    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    const dismissButton = await screen.findByRole('button', { name: /^Dismiss$/i });
    expect(dismissButton).toHaveAttribute('aria-haspopup', 'menu');
    expect(dismissButton).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();

    // Clicking the trigger opens the menu instead of immediately dismissing.
    fireEvent.click(dismissButton);
    expect(dismissButton).toHaveAttribute('aria-expanded', 'true');
    const menu = screen.getByRole('menu', { name: 'Dismiss security warning' });
    expect(within(menu).getByRole('menuitem', { name: 'For 1 day' })).toBeInTheDocument();
    expect(within(menu).getByRole('menuitem', { name: 'For 1 week' })).toBeInTheDocument();
    expect(within(menu).getByRole('menuitem', { name: 'Forever' })).toBeInTheDocument();

    // Escape closes the menu and returns focus to the trigger.
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    expect(dismissButton).toHaveAttribute('aria-expanded', 'false');
    expect(document.activeElement).toBe(dismissButton);

    // ArrowDown opens and focuses the first item; ArrowDown moves to "For 1 week".
    fireEvent.keyDown(dismissButton, { key: 'ArrowDown' });
    const reopenedMenu = screen.getByRole('menu');
    await waitFor(() => {
      expect(document.activeElement).toBe(
        within(reopenedMenu).getByRole('menuitem', { name: 'For 1 day' }),
      );
    });
    fireEvent.keyDown(reopenedMenu, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(
      within(reopenedMenu).getByRole('menuitem', { name: 'For 1 week' }),
    );

    // Clicking "For 1 week" persists ~7 days and hides the banner.
    const beforeClick = Date.now();
    fireEvent.click(within(reopenedMenu).getByRole('menuitem', { name: 'For 1 week' }));
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
    const stored = localStorage.getItem('securityWarningDismissed');
    expect(stored).toBeTruthy();
    const deltaDays = (Date.parse(stored!) - beforeClick) / 86_400_000;
    expect(deltaDays).toBeGreaterThan(6.9);
    expect(deltaDays).toBeLessThan(7.1);
  });

  it('closes the dismiss menu on outside pointerdown and tolerates restricted storage', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage blocked');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('storage blocked');
    });

    apiFetchJSONMock.mockResolvedValue({
      detailLevel: 'privileged',
      apiTokenConfigured: false,
      credentialsEncrypted: true,
      exportProtected: false,
      hasAuditLogging: false,
      hasAuthentication: true,
      hasHTTPS: true,
      publicAccess: false,
    });

    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    const dismissButton = await screen.findByRole('button', { name: /^Dismiss$/i });
    fireEvent.click(dismissButton);
    expect(screen.getByRole('menu')).toBeInTheDocument();

    fireEvent.pointerDown(document.body);
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();

    fireEvent.click(dismissButton);
    fireEvent.click(screen.getByRole('menuitem', { name: 'For 1 day' }));
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('ignores late security status responses after unmount', async () => {
    const pendingStatus = deferred<any>();
    apiFetchJSONMock.mockReturnValue(pendingStatus.promise);

    const { SecurityWarning } = await import('../SecurityWarning');
    const { unmount } = render(() => <SecurityWarning />);
    unmount();

    pendingStatus.resolve({
      detailLevel: 'privileged',
      apiTokenConfigured: false,
      credentialsEncrypted: true,
      exportProtected: false,
      hasAuditLogging: false,
      hasAuthentication: false,
      hasHTTPS: false,
      publicAccess: true,
    });
    await Promise.resolve();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });

  it('hides the Enable Security settings link in read-only and non-settings-read sessions while keeping Learn More and Dismiss', async () => {
    apiFetchJSONMock.mockResolvedValue({
      detailLevel: 'privileged',
      apiTokenConfigured: true,
      credentialsEncrypted: true,
      exportProtected: false,
      hasAuditLogging: false,
      hasAuthentication: true,
      hasHTTPS: true,
      publicAccess: false,
    });

    // 1. Read-only presentation session
    syncSessionPresentationPolicy({
      presentationPolicy: {
        demoMode: false,
        readOnly: true,
        hideCommercial: false,
        hideUpgrade: true,
      },
    });
    const { SecurityWarning } = await import('../SecurityWarning');
    render(() => <SecurityWarning />);

    expect(await screen.findByText(/Security score:/i)).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Enable Security/i })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Learn More' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Dismiss$/i })).toBeInTheDocument();

    // 2. Scoped API token lacking settings:read
    cleanup();
    syncSessionPresentationPolicy({
      tokenScopes: ['monitoring:read'],
      presentationPolicy: {
        demoMode: false,
        readOnly: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
    });
    render(() => <SecurityWarning />);

    expect(await screen.findByText(/Security score:/i)).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /Enable Security/i })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Learn More' })).toBeInTheDocument();
  });
});
