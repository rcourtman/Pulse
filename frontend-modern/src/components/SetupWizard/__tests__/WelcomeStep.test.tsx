import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { WelcomeStep } from '../steps/WelcomeStep';

const apiFetchMock = vi.fn();
const apiFetchJSONMock = vi.fn();
const copyToClipboardMock = vi.fn();
const showErrorMock = vi.fn();
const showSuccessMock = vi.fn();
const simpleStartMock = vi.fn(() => false);

vi.mock('@/utils/featureReleases', () => ({ isFeatureAvailable: () => simpleStartMock() }));

vi.mock('@/utils/apiClient', () => ({
  apiFetch: (...args: unknown[]) => apiFetchMock(...args),
  apiFetchJSON: (...args: unknown[]) => apiFetchJSONMock(...args),
}));

vi.mock('@/utils/clipboard', () => ({
  copyToClipboard: (...args: unknown[]) => copyToClipboardMock(...args),
}));

vi.mock('@/utils/toast', () => ({
  showError: (...args: unknown[]) => showErrorMock(...args),
  showSuccess: (...args: unknown[]) => showSuccessMock(...args),
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: vi.fn(),
    warn: vi.fn(),
    info: vi.fn(),
    debug: vi.fn(),
  },
}));

describe('WelcomeStep', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    simpleStartMock.mockReturnValue(false);
    copyToClipboardMock.mockResolvedValue(true);
    apiFetchJSONMock.mockResolvedValue({
      bootstrapTokenPath: '/etc/pulse/.bootstrap_token',
      isDocker: false,
      inContainer: false,
      lxcCtid: '',
      dockerContainerName: '',
    });
  });

  afterEach(() => {
    vi.useRealTimers();
    cleanup();
  });

  it('readies the token field without scrolling past the instructions', () => {
    const focus = vi.spyOn(HTMLElement.prototype, 'focus');
    render(() => (
      <WelcomeStep
        onNext={vi.fn()}
        bootstrapToken=""
        setBootstrapToken={vi.fn()}
        isUnlocked={false}
        setIsUnlocked={vi.fn()}
      />
    ));

    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
    expect(focus.mock.contexts[0]).toBe(screen.getByRole('textbox'));
    focus.mockRestore();
  });

  it('frames first-run setup as a clear three-step journey', async () => {
    render(() => (
      <WelcomeStep
        onNext={vi.fn()}
        bootstrapToken=""
        setBootstrapToken={vi.fn()}
        isUnlocked={false}
        setIsUnlocked={vi.fn()}
      />
    ));

    expect(apiFetchJSONMock).not.toHaveBeenCalled();

    expect(screen.getByText('Unlock this Pulse server')).toBeInTheDocument();
    expect(screen.getByText('Create the admin account')).toBeInTheDocument();
    expect(screen.getByText('Choose the first source')).toBeInTheDocument();
    expect(
      screen.getByText(
        'Connect a platform API, install Pulse Agent, or use both for full coverage.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('Usage statistics')).toBeInTheDocument();
    expect(
      screen.getByText(/You choose on the next step and can change it at any time in Settings/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/PULSE_TELEMETRY=false/)).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Full details' })).toHaveAttribute(
      'href',
      '/docs/PRIVACY',
    );
    expect(screen.getByText('What this token does')).toBeInTheDocument();
    expect(
      screen.getByText(
        'This one-time bootstrap token only unlocks first-run setup on this Pulse server. Run the matching command above and paste the token string it prints. It is not your admin password or long-lived API token.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Verify bootstrap token →' })).toBeInTheDocument();
  });

  it('offers generic commands without requesting deployment details from the server', () => {
    apiFetchJSONMock.mockResolvedValue({
      bootstrapTokenPath: '/srv/pulse/bootstrap.token',
      isDocker: true,
      inContainer: false,
      lxcCtid: '',
      dockerContainerName: 'pulse-main',
    });

    render(() => (
      <WelcomeStep
        onNext={vi.fn()}
        bootstrapToken=""
        setBootstrapToken={vi.fn()}
        isUnlocked={false}
        setIsUnlocked={vi.fn()}
      />
    ));

    expect(
      screen.getByText(
        'Run the command that matches how Pulse is installed. The server does not reveal deployment details before setup is unlocked.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('sudo pulse bootstrap-token')).toBeInTheDocument();
    expect(screen.getByText('docker exec pulse /app/pulse bootstrap-token')).toBeInTheDocument();
    expect(
      screen.getByText('Container console (Unraid, Portainer, TrueNAS apps)'),
    ).toBeInTheDocument();
    expect(screen.getByText('/app/pulse bootstrap-token')).toBeInTheDocument();
    // Absolute path, because pct exec runs with
    // PATH=/sbin:/bin:/usr/sbin:/usr/bin and cannot resolve /usr/local/bin.
    expect(
      screen.getByText('pct exec <ctid> -- /usr/local/bin/pulse bootstrap-token'),
    ).toBeInTheDocument();
    expect(screen.queryByText('pct exec <ctid> -- pulse bootstrap-token')).not.toBeInTheDocument();
    expect(screen.queryByText(/pulse-main/)).not.toBeInTheDocument();
    expect(apiFetchJSONMock).not.toHaveBeenCalled();
  });

  it('validates raw bootstrap tokens with an unauthenticated JSON request', async () => {
    const rawToken = '0123456789abcdef0123456789abcdef0123456789abcdef';
    const onNext = vi.fn();
    const setIsUnlocked = vi.fn();

    apiFetchMock.mockResolvedValue({ ok: true });

    render(() => (
      <WelcomeStep
        onNext={onNext}
        bootstrapToken={`  ${rawToken}  `}
        setBootstrapToken={vi.fn()}
        isUnlocked={false}
        setIsUnlocked={setIsUnlocked}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Verify bootstrap token →' }));

    await waitFor(() => {
      expect(apiFetchMock).toHaveBeenCalledWith('/api/security/validate-bootstrap-token', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
        },
        skipAuth: true,
        skipOrgContext: true,
        body: JSON.stringify({ token: rawToken }),
      });
    });
    expect(setIsUnlocked).toHaveBeenCalledWith(true);
    expect(onNext).toHaveBeenCalledTimes(1);
    expect(showErrorMock).not.toHaveBeenCalled();
  });

  it('waits for an explicit verification action after a token is pasted', async () => {
    vi.useFakeTimers();
    const rawToken = '0123456789abcdef0123456789abcdef0123456789abcdef';
    const onNext = vi.fn();

    const Harness = () => {
      const [bootstrapToken, setBootstrapToken] = createSignal('');
      return (
        <WelcomeStep
          onNext={onNext}
          bootstrapToken={bootstrapToken()}
          setBootstrapToken={setBootstrapToken}
          isUnlocked={false}
          setIsUnlocked={vi.fn()}
        />
      );
    };

    render(() => <Harness />);
    fireEvent.input(screen.getByPlaceholderText('Paste your bootstrap token'), {
      target: { value: rawToken },
    });

    await vi.advanceTimersByTimeAsync(500);

    expect(apiFetchMock).not.toHaveBeenCalled();
    expect(onNext).not.toHaveBeenCalled();
    vi.useRealTimers();
  });

  it('keeps bootstrap validation single-flight across repeated submit actions', async () => {
    const rawToken = '0123456789abcdef0123456789abcdef0123456789abcdef';
    const onNext = vi.fn();
    const setIsUnlocked = vi.fn();
    let resolveValidation: ((value: { ok: boolean }) => void) | undefined;
    apiFetchMock.mockReturnValue(
      new Promise<{ ok: boolean }>((resolve) => {
        resolveValidation = resolve;
      }),
    );

    render(() => (
      <WelcomeStep
        onNext={onNext}
        bootstrapToken={rawToken}
        setBootstrapToken={vi.fn()}
        isUnlocked={false}
        setIsUnlocked={setIsUnlocked}
      />
    ));

    const verifyButton = screen.getByRole('button', { name: 'Verify bootstrap token →' });
    const tokenInput = screen.getByDisplayValue(rawToken);
    fireEvent.click(verifyButton);
    fireEvent.keyDown(tokenInput, { key: 'Enter' });

    expect(apiFetchMock).toHaveBeenCalledTimes(1);

    resolveValidation?.({ ok: true });
    await waitFor(() => expect(onNext).toHaveBeenCalledTimes(1));
    expect(setIsUnlocked).toHaveBeenCalledTimes(1);
  });

  it('blocks encrypted bootstrap snapshot pastes with a specific error', async () => {
    const onNext = vi.fn();

    render(() => (
      <WelcomeStep
        onNext={onNext}
        bootstrapToken='{"version":2,"token_ciphertext":"cipher","token_hash":"hash"}'
        setBootstrapToken={vi.fn()}
        isUnlocked={false}
        setIsUnlocked={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Verify bootstrap token →' }));

    expect(screen.getByRole('alert')).toHaveTextContent(
      'That looks like the encrypted .bootstrap_token file contents, not the raw setup token. Run the matching command above and paste the token string it prints.',
    );
    expect(apiFetchMock).not.toHaveBeenCalled();
    expect(onNext).not.toHaveBeenCalled();
  });

  it.each([
    [{ ok: false, status: 401 }, 'Invalid bootstrap token. Please check and try again.'],
    [{ ok: false, status: 429 }, 'Too many attempts. Wait 5 minutes, then try again.'],
    [{ ok: false, status: 409 }, /Pulse could not check the token/],
    [new Error('network'), /Pulse could not check the token/],
  ])('says next to the field why the token was not accepted (%#)', async (outcome, message) => {
    if (outcome instanceof Error) apiFetchMock.mockRejectedValue(outcome);
    else apiFetchMock.mockResolvedValue(outcome);

    const [token, setToken] = createSignal('abc123');
    render(() => (
      <WelcomeStep
        onNext={vi.fn()}
        bootstrapToken={token()}
        setBootstrapToken={setToken}
        isUnlocked={false}
        setIsUnlocked={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Verify bootstrap token →' }));
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent(message));
    expect(showErrorMock).not.toHaveBeenCalled();

    fireEvent.input(screen.getByRole('textbox'), { target: { value: 'abc1234' } });
    expect(screen.getByRole('alert').textContent).toBe('');
  });

  it('shows a simple start only the command for how Pulse was installed', () => {
    simpleStartMock.mockReturnValue(true);
    render(() => (
      <WelcomeStep
        onNext={vi.fn()}
        bootstrapToken=""
        setBootstrapToken={vi.fn()}
        isUnlocked={false}
        setIsUnlocked={vi.fn()}
      />
    ));

    const direct = 'sudo pulse bootstrap-token';
    for (const [choice, command] of [
      ['Docker', 'docker exec pulse /app/pulse bootstrap-token'],
      ['Container app', '/app/pulse bootstrap-token'],
      ['Proxmox LXC', 'pct exec <ctid> -- /usr/local/bin/pulse bootstrap-token'],
      ['On the server', direct],
    ]) {
      fireEvent.click(screen.getByRole('button', { name: choice }));
      expect(screen.getByText(command)).toBeInTheDocument();
      expect(screen.queryAllByText(/bootstrap-token$/)).toHaveLength(1);
    }
    expect(screen.queryByText('What this token does')).not.toBeInTheDocument();
    expect(screen.getByRole('textbox')).toBeInTheDocument();
  });

  it('asks a simple start for a setup code, and says what to do when it is wrong', async () => {
    simpleStartMock.mockReturnValue(true);
    apiFetchMock.mockResolvedValue({ ok: false, status: 401 });
    render(() => (
      <WelcomeStep
        onNext={vi.fn()}
        bootstrapToken="not-the-code"
        setBootstrapToken={vi.fn()}
        isUnlocked={false}
        setIsUnlocked={vi.fn()}
      />
    ));

    expect(screen.getByRole('textbox', { name: 'Setup code' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Continue →' }));
    expect(await screen.findByText(/^That code did not work\./)).toBeInTheDocument();
    expect(screen.queryByText(/bootstrap token/i)).not.toBeInTheDocument();
  });

  it('still says before setup that usage statistics are on', () => {
    simpleStartMock.mockReturnValue(true);
    render(() => (
      <WelcomeStep
        onNext={vi.fn()}
        bootstrapToken=""
        setBootstrapToken={vi.fn()}
        isUnlocked={false}
        setIsUnlocked={vi.fn()}
      />
    ));

    expect(
      screen.getByText(
        'Pulse sends a small usage summary once a day. You can turn it off in Settings.',
      ),
    ).toBeVisible();
    expect(screen.getByText(/It is on by default/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Full details' })).toBeInTheDocument();
  });
});
