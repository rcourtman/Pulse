import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { STORAGE_KEYS } from '@/utils/localStorage';
import { SecurityStep } from '../steps/SecurityStep';
import type { WizardState } from '../SetupWizard';

const apiFetchJSONMock = vi.fn();
const setApiTokenMock = vi.fn();
const showErrorMock = vi.fn();

vi.mock('@/utils/apiClient', () => ({
  apiFetchJSON: (...args: unknown[]) => apiFetchJSONMock(...args),
  setApiToken: (...args: unknown[]) => setApiTokenMock(...args),
}));

vi.mock('@/utils/toast', () => ({
  showError: (...args: unknown[]) => showErrorMock(...args),
}));

const baseState: WizardState = {
  username: 'admin',
  password: '',
  apiToken: '',
};

const stubCryptoRandom = () => {
  const getRandomValuesMock = vi.fn((array: Uint8Array) => {
    for (let index = 0; index < array.length; index += 1) {
      array[index] = index + 1;
    }
    return array;
  });

  vi.stubGlobal('crypto', {
    getRandomValues: getRandomValuesMock,
  });

  return getRandomValuesMock;
};

describe('SecurityStep', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    sessionStorage.clear();
    // Drop queued one-off responses so a test cannot hand its leftovers on.
    apiFetchJSONMock.mockReset();
    apiFetchJSONMock.mockResolvedValue({ success: true });
    stubCryptoRandom();
  });

  afterEach(() => {
    cleanup();
    sessionStorage.clear();
    vi.unstubAllGlobals();
  });

  it('hands off username and token but never persists the plaintext password', async () => {
    const updateState = vi.fn();
    const onComplete = vi.fn();

    render(() => (
      <SecurityStep
        state={baseState}
        updateState={updateState}
        bootstrapToken="bootstrap-token"
        onComplete={onComplete}
        onBack={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /Create Account & Continue/i }));

    await waitFor(() => {
      expect(apiFetchJSONMock).toHaveBeenCalledWith(
        '/api/security/quick-setup',
        expect.objectContaining({ method: 'POST' }),
      );
    });

    const [, requestInit] = apiFetchJSONMock.mock.calls[0] as [string, RequestInit];
    const body = JSON.parse(String(requestInit.body)) as {
      username: string;
      password: string;
      apiToken: string;
      setupToken: string;
    };

    expect(body.username).toBe('admin');
    expect(body.password).toHaveLength(20);
    expect(body.apiToken).toHaveLength(48);
    expect(body.setupToken).toBe('bootstrap-token');
    expect(setApiTokenMock).toHaveBeenCalledWith(body.apiToken);
    // The password is kept in in-memory wizard state so the completion screen
    // can show it once for the user to save.
    expect(updateState).toHaveBeenCalledWith({
      username: 'admin',
      password: body.password,
      passwordGenerated: true,
      apiToken: body.apiToken,
    });

    const storedHandoff = JSON.parse(
      sessionStorage.getItem(STORAGE_KEYS.SETUP_HANDOFF) || '{}',
    ) as {
      username?: string;
      password?: string;
      apiToken?: string;
      createdAt?: string;
    };
    expect(storedHandoff).toMatchObject({
      username: 'admin',
      apiToken: body.apiToken,
    });
    // The plaintext admin password must never be written to browser storage
    // (code-scanning finding). It lives only in in-memory wizard state and is
    // shown once on the completion screen.
    expect(storedHandoff.password).toBeUndefined();
    expect(storedHandoff.createdAt).toEqual(expect.any(String));
    expect(onComplete).toHaveBeenCalledOnce();
    expect(showErrorMock).not.toHaveBeenCalled();
    // Usage statistics stay on by default, so setup makes no settings write.
    expect(apiFetchJSONMock).toHaveBeenCalledTimes(1);
  });

  it('offers the usage statistics choice and applies an opt-out after the account exists', async () => {
    const onComplete = vi.fn();

    render(() => (
      <SecurityStep
        state={baseState}
        updateState={vi.fn()}
        bootstrapToken="bootstrap-token"
        onComplete={onComplete}
        onBack={vi.fn()}
      />
    ));

    const toggle = screen.getByRole('button', { name: 'Usage statistics' });
    expect(toggle).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByText(/never hostnames, credentials, or IP addresses/)).toBeInTheDocument();

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-pressed', 'false');

    fireEvent.click(screen.getByRole('button', { name: /Create Account & Continue/i }));

    await waitFor(() => expect(onComplete).toHaveBeenCalledOnce());

    expect(apiFetchJSONMock).toHaveBeenCalledTimes(2);
    expect(apiFetchJSONMock.mock.calls[0][0]).toBe('/api/security/quick-setup');
    const [settingsUrl, settingsInit] = apiFetchJSONMock.mock.calls[1] as [string, RequestInit];
    expect(settingsUrl).toBe('/api/system/settings/update');
    expect(settingsInit.method).toBe('POST');
    expect(JSON.parse(String(settingsInit.body))).toEqual({ telemetryEnabled: false });
    expect(showErrorMock).not.toHaveBeenCalled();
  });

  // A server started with PULSE_TELEMETRY refuses the write (409 env_locked).
  // When it already keeps statistics off, reporting a failure told the
  // operator Pulse was still sending data.
  it('reports nothing when the server already keeps usage statistics off', async () => {
    const onComplete = vi.fn();
    apiFetchJSONMock
      .mockResolvedValueOnce({ success: true })
      .mockRejectedValueOnce(
        new Error('telemetryEnabled is locked by the PULSE_TELEMETRY environment variable'),
      )
      .mockResolvedValueOnce({ telemetryEnabled: false, envOverrides: { PULSE_TELEMETRY: true } });

    render(() => (
      <SecurityStep
        state={baseState}
        updateState={vi.fn()}
        bootstrapToken="bootstrap-token"
        onComplete={onComplete}
        onBack={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Usage statistics' }));
    fireEvent.click(screen.getByRole('button', { name: /Create Account & Continue/i }));

    await waitFor(() => expect(onComplete).toHaveBeenCalledOnce());
    expect(apiFetchJSONMock.mock.calls[2][0]).toBe('/api/system/settings');
    expect(showErrorMock).not.toHaveBeenCalled();
  });

  it('names the server setting when it keeps usage statistics on', async () => {
    const onComplete = vi.fn();
    apiFetchJSONMock
      .mockResolvedValueOnce({ success: true })
      .mockRejectedValueOnce(
        new Error('telemetryEnabled is locked by the PULSE_TELEMETRY environment variable'),
      )
      .mockResolvedValueOnce({ telemetryEnabled: true, envOverrides: { PULSE_TELEMETRY: true } });

    render(() => (
      <SecurityStep
        state={baseState}
        updateState={vi.fn()}
        bootstrapToken="bootstrap-token"
        onComplete={onComplete}
        onBack={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Usage statistics' }));
    fireEvent.click(screen.getByRole('button', { name: /Create Account & Continue/i }));

    await waitFor(() => expect(onComplete).toHaveBeenCalledOnce());
    expect(showErrorMock).toHaveBeenCalledWith(
      'Your admin account was created. Usage statistics stay on because this server sets PULSE_TELEMETRY=true. Set PULSE_TELEMETRY=false and restart Pulse to turn them off.',
    );
  });

  it('keeps the account when the opt-out write fails and says so', async () => {
    const onComplete = vi.fn();
    apiFetchJSONMock
      .mockResolvedValueOnce({ success: true })
      .mockRejectedValueOnce(new Error('settings unavailable'));

    render(() => (
      <SecurityStep
        state={baseState}
        updateState={vi.fn()}
        bootstrapToken="bootstrap-token"
        onComplete={onComplete}
        onBack={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Usage statistics' }));
    fireEvent.click(screen.getByRole('button', { name: /Create Account & Continue/i }));

    await waitFor(() => expect(onComplete).toHaveBeenCalledOnce());
    expect(showErrorMock).toHaveBeenCalledWith(
      'Your admin account was created, but usage statistics could not be turned off. You can turn them off in Settings → System → General.',
    );
  });

  it('reports failure when the opt-out write fails and GET only reflects unlocked fail-closed suppression', async () => {
    const onComplete = vi.fn();
    apiFetchJSONMock
      .mockResolvedValueOnce({ success: true })
      .mockRejectedValueOnce(new Error('Failed to load existing settings'))
      .mockResolvedValueOnce({ telemetryEnabled: false, envOverrides: {} });

    render(() => (
      <SecurityStep
        state={baseState}
        updateState={vi.fn()}
        bootstrapToken="bootstrap-token"
        onComplete={onComplete}
        onBack={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Usage statistics' }));
    fireEvent.click(screen.getByRole('button', { name: /Create Account & Continue/i }));

    await waitFor(() => expect(onComplete).toHaveBeenCalledOnce());
    expect(apiFetchJSONMock.mock.calls[2][0]).toBe('/api/system/settings');
    expect(showErrorMock).toHaveBeenCalledWith(
      'Your admin account was created, but usage statistics could not be turned off. You can turn them off in Settings → System → General.',
    );
  });

  it('shows each mistake next to its field and does not submit', async () => {
    render(() => (
      <SecurityStep
        state={baseState}
        updateState={vi.fn()}
        bootstrapToken="bootstrap-token"
        onComplete={vi.fn()}
        onBack={vi.fn()}
      />
    ));
    const submit = () =>
      fireEvent.click(screen.getByRole('button', { name: /Create Account & Continue/i }));

    fireEvent.input(screen.getByLabelText('Username'), { target: { value: '' } });
    submit();
    expect(screen.getByText('Enter a username')).toBeInTheDocument();
    fireEvent.input(screen.getByLabelText('Username'), { target: { value: 'admin' } });
    expect(screen.queryByText('Enter a username')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Custom password' }));
    fireEvent.input(screen.getByLabelText('Password'), { target: { value: 'password1234' } });
    fireEvent.input(screen.getByLabelText('Confirm password'), {
      target: { value: 'password1235' },
    });
    submit();
    expect(screen.getByText('Passwords do not match')).toBeInTheDocument();
    expect(showErrorMock).not.toHaveBeenCalled();
    expect(apiFetchJSONMock).not.toHaveBeenCalled();
  });

  it('keeps the server reason on the page when the account cannot be created', async () => {
    apiFetchJSONMock.mockRejectedValue(new Error('username may contain only letters'));
    render(() => (
      <SecurityStep
        state={baseState}
        updateState={vi.fn()}
        bootstrapToken="bootstrap-token"
        onComplete={vi.fn()}
        onBack={vi.fn()}
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: /Create Account & Continue/i }));
    expect(
      await screen.findByText('Setup failed: username may contain only letters'),
    ).toBeInTheDocument();
  });
});
