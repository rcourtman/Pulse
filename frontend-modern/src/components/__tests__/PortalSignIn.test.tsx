import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@solidjs/testing-library';
import { Login } from '@/components/Login';

const PORTAL = 'https://msp.example.com/portal';
const workspaceStatus = { hasAuthentication: true, requiresAuth: true, portalSignInURL: PORTAL };

const renderLogin = (status: object) =>
  render(() => <Login onLogin={vi.fn()} hasAuth securityStatus={status as never} />);

describe('signing in to a hosted workspace', () => {
  beforeEach(() => window.history.replaceState({}, '', '/'));
  afterEach(cleanup);

  it('sends people to the portal instead of asking for a password that does not exist', () => {
    renderLogin(workspaceStatus);
    expect(screen.getByRole('link', { name: 'Go to the portal' })).toHaveAttribute('href', PORTAL);
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument();
    expect(screen.queryByText('Can’t sign in?')).not.toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it.each([
    ['handoff_replayed', 'already been used'],
    ['handoff_invalid', 'has expired'],
    ['handoff_denied', 'doesn’t have access'],
  ])('explains a link that failed with %s', (code, text) => {
    window.history.replaceState({}, '', `/login?error=${code}`);
    renderLogin(workspaceStatus);
    expect(screen.getByRole('alert')).toHaveTextContent(text);
  });

  it('never shows text taken from the address', () => {
    window.history.replaceState({}, '', '/login?error=call+0800+123');
    renderLogin(workspaceStatus);
    expect(screen.queryByText(/0800/)).not.toBeInTheDocument();
  });

  it('keeps the password form where Pulse checks passwords', () => {
    renderLogin({ hasAuthentication: true, requiresAuth: true });
    expect(screen.getByLabelText('Password')).toBeInTheDocument();
    expect(screen.queryByText('Go to the portal')).not.toBeInTheDocument();
  });
});
