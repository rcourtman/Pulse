import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import { SecurityAuthPanel } from '../SecurityAuthPanel';
import { QuickSecuritySetup } from '../QuickSecuritySetup';
import { RelaySettingsPanel } from '../RelaySettingsPanel';
import { AuditWebhookPanel } from '../AuditWebhookPanel';

const loadLicenseStatusMock = vi.fn();
const hasFeatureMock = vi.fn();
const getRelayConfigMock = vi.fn();
const getRelayStatusMock = vi.fn();
const apiFetchJSONMock = vi.fn();
const apiFetchMock = vi.fn();
const showSuccessMock = vi.fn();
const showErrorMock = vi.fn();
const showWarningMock = vi.fn();
const loggerErrorMock = vi.fn();
const presentationPolicyHidesUpgradePromptsMock = vi.fn();

vi.mock('@/stores/license', () => ({
  hasFeature: (...args: unknown[]) => hasFeatureMock(...args),
  runtimeCapabilitiesLoaded: () => true,
  loadRuntimeCapabilities: (...args: unknown[]) => loadLicenseStatusMock(...args),
  getRuntimeCapabilityBlock: () => undefined,
  isRuntimeCapabilityBlocked: () => false,
}));

vi.mock('@/stores/licenseCommercial', () => ({
  getUpgradeActionDestination: () => ({ href: 'https://example.com/upgrade', external: true }),
}));

vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyHidesUpgradePrompts: () => presentationPolicyHidesUpgradePromptsMock(),
  presentationPolicyHidesCommercialSurfaces: () => presentationPolicyHidesUpgradePromptsMock(),
}));

vi.mock('@/api/relay', () => ({
  RelayAPI: {
    getConfig: (...args: unknown[]) => getRelayConfigMock(...args),
    getStatus: (...args: unknown[]) => getRelayStatusMock(...args),
    updateConfig: vi.fn(),
  },
}));

vi.mock('@/api/onboarding', () => ({
  OnboardingAPI: {
    getQRPayload: vi.fn(),
  },
}));

vi.mock('@/utils/apiClient', () => ({
  getOrgID: () => null,
  getApiToken: () => null,
  clearApiToken: vi.fn(),
  apiFetch: (...args: unknown[]) => apiFetchMock(...args),
  apiFetchJSON: (...args: unknown[]) => apiFetchJSONMock(...args),
}));

vi.mock('@/utils/toast', () => ({
  showSuccess: (...args: unknown[]) => showSuccessMock(...args),
  showError: (...args: unknown[]) => showErrorMock(...args),
  showWarning: (...args: unknown[]) => showWarningMock(...args),
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    error: (...args: unknown[]) => loggerErrorMock(...args),
    debug: vi.fn(),
    warn: vi.fn(),
  },
}));

describe('settings read-only panel states', () => {
  beforeEach(() => {
    hasFeatureMock.mockReset();
    loadLicenseStatusMock.mockReset();
    getRelayConfigMock.mockReset();
    getRelayStatusMock.mockReset();
    apiFetchJSONMock.mockReset();
    apiFetchMock.mockReset();
    showSuccessMock.mockReset();
    showErrorMock.mockReset();
    showWarningMock.mockReset();
    loggerErrorMock.mockReset();
    presentationPolicyHidesUpgradePromptsMock.mockReset();

    hasFeatureMock.mockReturnValue(true);
    presentationPolicyHidesUpgradePromptsMock.mockReturnValue(false);
    loadLicenseStatusMock.mockResolvedValue(undefined);
    getRelayConfigMock.mockResolvedValue({
      enabled: true,
      server_url: 'wss://relay.example.test/ws/instance',
      identity_fingerprint: 'relay-fingerprint',
    });
    getRelayStatusMock.mockResolvedValue({
      connected: true,
      instance_id: 'relay-instance',
      active_channels: 1,
      last_error: '',
    });
    apiFetchJSONMock.mockResolvedValue({
      urls: ['https://audit.example.test/webhook'],
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('keeps the actual credential draft disabled while its reader is being checked', () => {
    const [checking, setChecking] = createSignal(false);
    render(() => (
      <QuickSecuritySetup
        owner="synthetic-reader"
        disabled={checking()}
        onPendingChange={() => {}}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: 'Custom' }));
    fireEvent.input(screen.getByLabelText('Password (min 12 characters)', { exact: true }), {
      target: { value: 'Synthetic-only-pass1!' },
    });
    setChecking(true);
    expect(screen.getByLabelText('Password (min 12 characters)', { exact: true })).toHaveValue(
      'Synthetic-only-pass1!',
    );
    expect(screen.getByLabelText('Password (min 12 characters)', { exact: true })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Enable Security Now' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Enable Security Now' }));
    expect(apiFetchMock).not.toHaveBeenCalled();
    setChecking(false);
    expect(screen.getByLabelText('Password (min 12 characters)', { exact: true })).toBeEnabled();
  });

  it('labels attempted credentials unconfirmed rather than active after a partial-save server error', async () => {
    apiFetchMock.mockResolvedValue(new Response('Password may have been saved', { status: 500 }));
    render(() => (
      <QuickSecuritySetup owner="synthetic-reader" disabled={false} onPendingChange={() => {}} />
    ));
    fireEvent.input(screen.getByLabelText('Bootstrap setup token', { exact: true }), {
      target: { value: 'synthetic-bootstrap-token' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Enable Security Now' }));
    await screen.findByRole('button', { name: 'Download credentials' });
    expect(screen.getByText('Credential change unconfirmed')).toBeVisible();
    expect(screen.getByText('The password or token may have changed.')).toBeVisible();
    expect(screen.queryByText('Credentials are active now')).toBeNull();
    expect(apiFetchMock).toHaveBeenCalledOnce();
    expect(apiFetchMock).toHaveBeenCalledWith(
      '/api/security/quick-setup',
      expect.objectContaining({ retry: false, expectedOrgID: 'default' }),
    );
  });

  it.each([
    ['no other sign-in', {}, false, true],
    ['SSO enabled', { ssoEnabled: true }, false, false],
    ['proxy sign-in', { hasProxyAuth: true }, false, false],
    ['already hidden', {}, true, false],
  ])('blocks hiding the only way to sign in: %s', (_name, status, hidden, blocked) => {
    render(() => (
      <SecurityAuthPanel
        securityStatus={() => ({ hasAuthentication: true, ...status })}
        securityStatusLoading={() => false}
        versionInfo={() => null}
        showQuickSecuritySetup={() => false}
        setShowQuickSecuritySetup={vi.fn()}
        showQuickSecurityWizard={() => false}
        setShowQuickSecurityWizard={vi.fn()}
        showPasswordModal={() => false}
        setShowPasswordModal={vi.fn()}
        hideLocalLogin={() => hidden}
        hideLocalLoginLocked={() => false}
        savingHideLocalLogin={() => false}
        handleHideLocalLoginChange={vi.fn().mockResolvedValue(undefined)}
        loadSecurityStatus={vi.fn().mockResolvedValue(undefined)}
        canManage
      />
    ));
    const toggle = screen.getByRole('button', { name: /hide local login form/i });
    expect((toggle as HTMLButtonElement).disabled).toBe(blocked);
    expect(Boolean(screen.queryByText(/Turn on an SSO provider first/))).toBe(blocked);
  });

  it('keeps authentication controls disabled in read-only mode', async () => {
    const [showQuickSecuritySetup, setShowQuickSecuritySetup] = createSignal(false);
    const [showQuickSecurityWizard, setShowQuickSecurityWizard] = createSignal(true);
    const [showPasswordModal, setShowPasswordModal] = createSignal(false);
    const [hideLocalLogin] = createSignal(false);

    render(() => (
      <SecurityAuthPanel
        securityStatus={() => ({ hasAuthentication: true, apiTokenConfigured: true })}
        securityStatusLoading={() => false}
        versionInfo={() => null}
        showQuickSecuritySetup={showQuickSecuritySetup}
        setShowQuickSecuritySetup={setShowQuickSecuritySetup}
        showQuickSecurityWizard={showQuickSecurityWizard}
        setShowQuickSecurityWizard={setShowQuickSecurityWizard}
        showPasswordModal={showPasswordModal}
        setShowPasswordModal={setShowPasswordModal}
        hideLocalLogin={hideLocalLogin}
        hideLocalLoginLocked={() => false}
        savingHideLocalLogin={() => false}
        handleHideLocalLoginChange={vi.fn().mockResolvedValue(undefined)}
        loadSecurityStatus={vi.fn().mockResolvedValue(undefined)}
        canManage={false}
      />
    ));

    expect(screen.getByText(/Authentication settings are read-only/i)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /change password/i })).toBeDisabled();
    expect(screen.getByRole('button', { name: /rotate credentials/i })).toBeDisabled();
    expect(
      screen.queryByRole('heading', { name: 'Generate new admin credentials' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Quick security setup' })).not.toBeInTheDocument();
  });

  it('renders relay settings as read-only when writes are not allowed', async () => {
    render(() => <RelaySettingsPanel canManage={false} />);

    await waitFor(() => {
      expect(screen.getByText(/Pulse Mobile settings are read-only/i)).toBeInTheDocument();
    });

    const serverUrlInput = screen.getByDisplayValue('wss://relay.example.test/ws/instance');
    expect(serverUrlInput).toBeDisabled();
    expect(screen.getByRole('button', { name: /pair new device/i })).toBeDisabled();
  });

  it('renders audit webhooks as read-only when writes are not allowed', async () => {
    render(() => <AuditWebhookPanel canManage={false} />);

    await waitFor(() => {
      expect(screen.getByText(/Audit webhook configuration is read-only/i)).toBeInTheDocument();
    });

    expect(screen.getByDisplayValue('')).toBeDisabled();
    expect(screen.getByRole('button', { name: /add endpoint/i })).toBeDisabled();
  });

  it('returns focus to the endpoint field after removing a webhook row', async () => {
    render(() => <AuditWebhookPanel />);

    const removeButton = await screen.findByRole('button', { name: /^Remove webhook endpoint / });
    fireEvent.click(removeButton);
    expect(screen.getByRole('dialog', { name: 'Remove audit webhook' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Remove webhook' }));
    await waitFor(() => {
      expect(
        screen.queryByRole('button', { name: /^Remove webhook endpoint / }),
      ).not.toBeInTheDocument();
    });
    expect(screen.getByPlaceholderText('https://your-api.com/webhook')).toHaveFocus();
  });

  it('keeps audit webhook locked copy neutral when upgrade prompts are hidden', async () => {
    hasFeatureMock.mockImplementation((feature: string) => feature !== 'audit_logging');
    presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);

    render(() => <AuditWebhookPanel />);

    await waitFor(() => {
      expect(screen.getAllByText('Audit Webhooks').length).toBeGreaterThan(0);
    });

    expect(screen.queryByText('Audit Webhooks (Pro)')).not.toBeInTheDocument();
    expect(screen.queryByText(/require Pro/i)).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'View plans' })).not.toBeInTheDocument();
    expect(apiFetchJSONMock).not.toHaveBeenCalled();
  });
});
