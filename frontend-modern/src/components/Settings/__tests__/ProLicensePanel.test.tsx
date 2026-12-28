import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';

import type { LicenseEntitlements } from '@/api/license';
import type { AgentOperationsLoopStatus } from '@/api/agentCapabilities';
import { ProLicensePanel } from '../ProLicensePanel';
import { SelfHostedCommercialRecoverySection } from '../SelfHostedCommercialRecoverySection';
import { TERMS_DOC_URL } from '@/utils/docsLinks';
import { STORAGE_KEYS } from '@/utils/localStorage';
import {
  beginPlanCheckout,
  getSelfHostedBillingHref,
  rememberPlanTask,
  readPlanTask,
  getPublicPricingUrl,
  getSelfHostedPurchaseStartUrl,
  SELF_HOSTED_PRO_BILLING_PLAN_HREF,
  SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT,
  SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED,
  SELF_HOSTED_PRO_BILLING_PURCHASE_CANCELLED,
  SELF_HOSTED_PRO_BILLING_PURCHASE_EXPIRED,
  SELF_HOSTED_PRO_BILLING_PURCHASE_FAILED,
  SELF_HOSTED_PRO_BILLING_PURCHASE_UNAVAILABLE,
  SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
  SELF_HOSTED_PRO_BILLING_RECOVERY_SECTION_ID,
  SELF_HOSTED_PRO_BILLING_PLAN_SECTION_ID,
  SELF_HOSTED_PRO_BILLING_USAGE_HREF,
  SELF_HOSTED_PRO_BILLING_USAGE_SECTION_ID,
  SELF_HOSTED_PRO_BILLING_PLAN_ROUTE,
} from '@/utils/pricingHandoff';
import { PATROL_CONTROL_STARTER_URL } from '@/utils/licensePresentation';
import {
  PULSE_MSP_INFRASTRUCTURE_REFERRAL_URL,
  PULSE_MSP_REFERRAL_URL,
} from '../selfHostedBillingPresentation';
import { PATROL_CONTROL_PATH } from '@/routing/resourceLinks';

let mockEntitlements: LicenseEntitlements | null = null;

const PRO_RUNTIME_IDENTITY = {
  build: 'pro',
  label: 'Pulse Pro runtime',
  download_url: 'https://pulserelay.pro/download.html',
};

const loadRuntimeLicenseStatusMock = vi.fn();
const loadCommercialPostureMock = vi.fn();
const loadLicenseEntitlementsMock = vi.fn();
const licenseEntitlementsLoadErrorMock = vi.fn(() => null);
const startProTrialMock = vi.fn();
const activateLicenseMock = vi.fn();
const clearLicenseMock = vi.fn();
const notificationSuccessMock = vi.fn();
const notificationErrorMock = vi.fn();
const presentationPolicyHidesCommercialSurfacesMock = vi.fn(() => false);
const presentationPolicyHidesUpgradePromptsMock = vi.fn(() => true);
const isHostedModeEnabledMock = vi.fn(() => false);
const sessionPresentationPolicyResolvedMock = vi.fn(() => true);
const useLocationMock = vi.fn(() => ({
  search: '',
  pathname: '/settings/system/billing/plan',
  hash: '',
}));
const navigateMock = vi.fn();
const versionInfo = vi.hoisted(() => vi.fn());
vi.mock('@/stores/updates', () => ({ updateStore: { versionInfo } }));
const getUpgradeActionDestinationMock = vi.hoisted(() => vi.fn());
const getUpgradeActionUrlOrFallbackMock = vi.hoisted(() => vi.fn());
const fetchAgentOperationsLoopStatusMock = vi.hoisted(() => vi.fn());
const checkProRuntimeSwitchMock = vi.hoisted(() => vi.fn());
const applyProRuntimeSwitchMock = vi.hoisted(() => vi.fn());
const getUpdateStatusMock = vi.hoisted(() => vi.fn());
const getVersionMock = vi.hoisted(() => vi.fn());

const buildOperationsLoopStatus = (
  overrides: Partial<AgentOperationsLoopStatus> = {},
): AgentOperationsLoopStatus => ({
  nextAction: 'run_patrol',
  progressLabel: 'No Patrol work activity yet.',
  steps: [],
  patrolEvidenceCount: 0,
  patrolIssueEvidenceCount: 0,
  activeFindingCount: 0,
  pendingApprovalCount: 0,
  governedActionCount: 0,
  approvedDecisionCount: 0,
  rejectedDecisionCount: 0,
  verifiedOutcomeCount: 0,
  operationsLoopStarterCount: 0,
  assistantOperationsLoopStarterCount: 0,
  patrolOperationsLoopStarterCount: 0,
  patrolControlOperationsLoopStarterCount: 0,
  patrolControlCompletedOperationsLoopCount: 0,
  patrolControlResolvedOperationsLoopCount: 0,
  patrolControlValueState: 'not_started',
  patrolAutonomyOperationsLoopStarterCount: 0,
  patrolAutonomyCompletedOperationsLoopCount: 0,
  patrolAutonomyResolvedOperationsLoopCount: 0,
  patrolAutonomyValueState: 'not_started',
  proActivationOperationsLoopStarterCount: 0,
  proActivationCompletedOperationsLoopCount: 0,
  proActivationResolvedOperationsLoopCount: 0,
  proActivationValueProofState: 'not_started',
  mcpOperationsLoopStarterCount: 0,
  externalAgentReady: false,
  windowStart: '2026-06-21T00:00:00Z',
  generatedAt: '2026-06-21T00:00:00Z',
  ...overrides,
});

vi.mock('@solidjs/router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@solidjs/router')>();
  return {
    ...actual,
    useLocation: () => useLocationMock(),
    useNavigate: () => navigateMock,
  };
});

vi.mock('@/stores/license', () => ({
  isHostedModeEnabled: () => isHostedModeEnabledMock(),
  isMultiTenantEnabled: () => true,
  loadRuntimeCapabilities: (...args: unknown[]) => loadRuntimeLicenseStatusMock(...args),
}));

vi.mock('@/stores/licenseCommercial', () => ({
  getUpgradeActionDestination: (...args: unknown[]) => getUpgradeActionDestinationMock(...args),
  getUpgradeActionUrlOrFallback: (...args: unknown[]) => getUpgradeActionUrlOrFallbackMock(...args),
  loadCommercialPosture: (...args: unknown[]) => loadCommercialPostureMock(...args),
  startProTrial: (...args: unknown[]) => startProTrialMock(...args),
}));

vi.mock('@/stores/licenseEntitlements', () => ({
  licenseEntitlements: () => mockEntitlements,
  licenseEntitlementsLoadError: () => licenseEntitlementsLoadErrorMock(),
  loadLicenseEntitlements: (...args: unknown[]) => loadLicenseEntitlementsMock(...args),
}));

vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyHidesCommercialSurfaces: () => presentationPolicyHidesCommercialSurfacesMock(),
  presentationPolicyHidesUpgradePrompts: () => presentationPolicyHidesUpgradePromptsMock(),
  sessionPresentationPolicyResolved: () => sessionPresentationPolicyResolvedMock(),
}));

vi.mock('@/api/license', () => ({
  LicenseAPI: {
    activateLicense: (...args: unknown[]) => activateLicenseMock(...args),
    clearLicense: (...args: unknown[]) => clearLicenseMock(...args),
  },
}));

vi.mock('@/api/agentCapabilities', () => ({
  fetchAgentOperationsLoopStatus: (...args: unknown[]) =>
    fetchAgentOperationsLoopStatusMock(...args),
}));

vi.mock('@/api/updates', () => ({
  UpdatesAPI: {
    checkProRuntimeSwitch: (...args: unknown[]) => checkProRuntimeSwitchMock(...args),
    applyProRuntimeSwitch: (...args: unknown[]) => applyProRuntimeSwitchMock(...args),
    getUpdateStatus: (...args: unknown[]) => getUpdateStatusMock(...args),
    getVersion: (...args: unknown[]) => getVersionMock(...args),
  },
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: (...args: unknown[]) => notificationSuccessMock(...args),
    error: (...args: unknown[]) => notificationErrorMock(...args),
  },
}));

describe('ProLicensePanel', () => {
  const renderPanel = () =>
    render(() => (
      <Router>
        <Route path="/" component={() => <ProLicensePanel />} />
      </Router>
    ));

  beforeEach(() => {
    versionInfo.mockReset();
    mockEntitlements = {
      capabilities: [],
      limits: [],
      subscription_state: 'expired',
      upgrade_reasons: [],
      tier: 'free',
      trial_eligible: false,
    };

    loadRuntimeLicenseStatusMock.mockReset();
    loadCommercialPostureMock.mockReset();
    loadLicenseEntitlementsMock.mockReset();
    licenseEntitlementsLoadErrorMock.mockReset();
    startProTrialMock.mockReset();
    activateLicenseMock.mockReset();
    clearLicenseMock.mockReset();
    notificationSuccessMock.mockReset();
    notificationErrorMock.mockReset();
    presentationPolicyHidesCommercialSurfacesMock.mockReset();
    presentationPolicyHidesUpgradePromptsMock.mockReset();
    isHostedModeEnabledMock.mockReset();
    isHostedModeEnabledMock.mockReturnValue(false);
    sessionPresentationPolicyResolvedMock.mockReset();
    useLocationMock.mockReset();
    navigateMock.mockReset();
    getUpgradeActionDestinationMock.mockReset();
    getUpgradeActionUrlOrFallbackMock.mockReset();
    fetchAgentOperationsLoopStatusMock.mockReset();
    checkProRuntimeSwitchMock.mockReset();
    applyProRuntimeSwitchMock.mockReset();
    getUpdateStatusMock.mockReset();
    getVersionMock.mockReset();
    loadRuntimeLicenseStatusMock.mockResolvedValue(undefined);
    loadCommercialPostureMock.mockResolvedValue(undefined);
    loadLicenseEntitlementsMock.mockResolvedValue(undefined);
    fetchAgentOperationsLoopStatusMock.mockResolvedValue(buildOperationsLoopStatus());
    checkProRuntimeSwitchMock.mockResolvedValue({
      available: false,
      reason: 'unavailable',
      currentVersion: '6.8.0',
      installInPlace: false,
    });
    applyProRuntimeSwitchMock.mockResolvedValue({
      status: 'started',
      message: 'Pulse Pro runtime switch started',
    });
    getUpdateStatusMock.mockResolvedValue({
      status: 'extracting',
      progress: 45,
      message: 'Extracting Pulse Pro update...',
      updatedAt: '2026-11-20T23:00:00Z',
    });
    getVersionMock.mockResolvedValue({
      version: '6.8.0',
      build: 'production',
      runtime: 'go',
      isDocker: false,
      isSourceBuild: false,
      isDevelopment: false,
    });
    licenseEntitlementsLoadErrorMock.mockReturnValue(null);
    startProTrialMock.mockResolvedValue(undefined);
    activateLicenseMock.mockResolvedValue({ success: true });
    clearLicenseMock.mockResolvedValue({ success: true });
    presentationPolicyHidesCommercialSurfacesMock.mockReturnValue(false);
    presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);
    sessionPresentationPolicyResolvedMock.mockReturnValue(true);
    getUpgradeActionDestinationMock.mockImplementation((feature?: string) => ({
      href: getPublicPricingUrl(feature),
      external: true,
    }));
    getUpgradeActionUrlOrFallbackMock.mockImplementation((feature?: string) =>
      getPublicPricingUrl(feature),
    );
    useLocationMock.mockReturnValue({
      search: '',
      pathname: '/settings/system/billing/plan',
      hash: '',
    });
  });

  afterEach(() => {
    rememberPlanTask(null);
    localStorage.removeItem(STORAGE_KEYS.PENDING_PLAN_CHECKOUT);
    cleanup();
  });

  const renderRecovery = () => {
    useLocationMock.mockReturnValue({
      search: `?details=${SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL}`,
      pathname: '/settings/system/billing/plan',
      hash: '',
    });
    renderPanel();
    return within(document.getElementById(SELF_HOSTED_PRO_BILLING_RECOVERY_SECTION_ID)!);
  };

  describe('Pulse MSP referral', () => {
    it('does not name a plan or sell one when the plan could not be read', async () => {
      licenseEntitlementsLoadErrorMock.mockReturnValue(new Error('boom') as never);
      renderPanel();

      expect(await screen.findByText('Pulse could not load your plan')).toBeInTheDocument();
      expect(document.body.textContent).not.toContain('Current plan: Community');
      expect(document.body.textContent).not.toContain('is active on this instance');
      expect(screen.queryByRole('region', { name: /plan$/ })).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument();
    });

    it('points free self-hosted installs at Pulse MSP with a tagged link', async () => {
      // Free installs hide upgrade prompts elsewhere; Plans & Billing is opened on purpose.
      presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);
      renderPanel();
      const referral = await screen.findByTestId('pulse-msp-referral');
      expect(referral).toHaveTextContent('Managing infrastructure for clients?');
      expect(referral).toHaveTextContent('separate self-hosted install');
      const link = within(referral).getByRole('link', { name: 'See Pulse MSP' });
      expect(link).toHaveAttribute(
        'href',
        'https://pulserelay.pro/msp?utm_source=pulse&utm_medium=app&utm_campaign=msp',
      );
      expect(link).toHaveAttribute('target', '_blank');
      expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    });

    it('stays out of hosted runtimes, which include MSP client workspaces', async () => {
      isHostedModeEnabledMock.mockReturnValue(true);
      renderPanel();
      await waitFor(() =>
        expect(document.getElementById(SELF_HOSTED_PRO_BILLING_PLAN_SECTION_ID)).not.toBeNull(),
      );
      expect(screen.queryByTestId('pulse-msp-referral')).toBeNull();
    });

    it('is hidden with the rest of the commercial surface in demo and white-label sessions', async () => {
      presentationPolicyHidesCommercialSurfacesMock.mockReturnValue(true);
      renderPanel();
      await screen.findByText('License and billing details are hidden');
      expect(screen.queryByTestId('pulse-msp-referral')).toBeNull();
    });

    it('keeps both in-app MSP links counted as app referrals and apart from each other', () => {
      // The website funnel counts utm_source=pulse with utm_campaign=msp as an
      // app referral; the medium is what tells Plans & Billing from Infrastructure.
      const billing = new URL(PULSE_MSP_REFERRAL_URL);
      const infrastructure = new URL(PULSE_MSP_INFRASTRUCTURE_REFERRAL_URL);
      for (const link of [billing, infrastructure]) {
        expect(link.origin + link.pathname).toBe('https://pulserelay.pro/msp');
        expect(link.searchParams.get('utm_source')).toBe('pulse');
        expect(link.searchParams.get('utm_campaign')).toBe('msp');
      }
      expect(billing.searchParams.get('utm_medium')).toBe('app');
      expect(infrastructure.searchParams.get('utm_medium')).toBe('app-infrastructure');
    });
  });

  it('replaces an outage with same-key success and genuine refusal beside the recovery controls', async () => {
    const outage =
      'The license server is temporarily unavailable. Please try again in a few minutes.';
    activateLicenseMock.mockResolvedValueOnce({ success: false, message: outage });
    const recovery = renderRecovery();
    const field = recovery.getByRole('textbox', { name: 'License key' });
    const apply = recovery.getByRole('button', { name: 'Apply key' });
    fireEvent.input(field, { target: { value: 'ppk_live_synthetic-original-key' } });
    fireEvent.click(apply);
    await waitFor(() => expect(recovery.getByRole('alert')).toHaveTextContent(outage));
    expect(recovery.getByRole('alert')).toHaveAttribute('aria-live', 'assertive');
    expect(field).toHaveValue('ppk_live_synthetic-original-key');
    expect(apply).toBeEnabled();
    expect(activateLicenseMock).toHaveBeenCalledTimes(1);

    let completeRetry!: (value: { success: boolean; message: string }) => void;
    activateLicenseMock.mockReturnValueOnce(
      new Promise((resolve) => {
        completeRetry = resolve;
      }),
    );
    fireEvent.click(apply);
    expect(recovery.queryByRole('alert')).not.toBeInTheDocument();
    expect(recovery.queryByRole('status')).not.toBeInTheDocument();
    expect(apply).toBeDisabled();
    expect(field).toBeDisabled();
    expect(recovery.getByRole('button', { name: 'Clear key' })).toBeDisabled();
    fireEvent.click(apply);
    fireEvent.click(recovery.getByRole('button', { name: 'Clear key' }));
    expect(activateLicenseMock).toHaveBeenCalledTimes(2);
    expect(clearLicenseMock).not.toHaveBeenCalled();

    completeRetry({ success: true, message: 'License activated successfully' });
    await waitFor(() =>
      expect(recovery.getByRole('status')).toHaveTextContent('License activated successfully'),
    );
    expect(recovery.getByRole('status')).toHaveAttribute('aria-live', 'polite');
    expect(field).toHaveValue('');
    await waitFor(() => expect(field).toBeEnabled());
    expect(recovery.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.queryByText(outage)).not.toBeInTheDocument();

    fireEvent.input(field, { target: { value: 'ppk_live_synthetic-original-key' } });
    activateLicenseMock.mockResolvedValueOnce({
      success: false,
      message: 'Activation key has been revoked',
    });
    fireEvent.click(apply);
    await waitFor(() =>
      expect(recovery.getByRole('alert')).toHaveTextContent('Activation key has been revoked'),
    );
    expect(recovery.queryByRole('status')).not.toBeInTheDocument();
    expect(screen.queryByText('License activated successfully')).not.toBeInTheDocument();
    expect(field).toHaveValue('ppk_live_synthetic-original-key');
    expect(activateLicenseMock.mock.calls).toEqual(
      Array.from({ length: 3 }, () => ['ppk_live_synthetic-original-key']),
    );
    expect(notificationSuccessMock).not.toHaveBeenCalled();
    expect(notificationErrorMock).not.toHaveBeenCalled();
  });

  it.each([new Error('Synthetic connection failure'), 'unknown failure'])(
    'keeps a failed activation retryable without a floating notification: %s',
    async (error) => {
      activateLicenseMock.mockRejectedValueOnce(error);
      const recovery = renderRecovery();
      const field = recovery.getByRole('textbox', { name: 'License key' });
      fireEvent.input(field, { target: { value: 'synthetic-legacy-key' } });
      fireEvent.click(recovery.getByRole('button', { name: 'Apply key' }));
      await waitFor(() =>
        expect(recovery.getByRole('alert')).toHaveTextContent(
          error instanceof Error ? error.message : 'Failed to activate license',
        ),
      );
      expect(field).toHaveValue('synthetic-legacy-key');
      expect(recovery.getByRole('button', { name: 'Apply key' })).toBeEnabled();
      expect(activateLicenseMock).toHaveBeenCalledTimes(1);
      expect(notificationErrorMock).not.toHaveBeenCalled();
    },
  );

  it('keeps clear-key cancellation, failure and success explicit in the same recovery surface', async () => {
    mockEntitlements = { ...mockEntitlements!, tier: 'pro', subscription_state: 'active' };
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    try {
      const recovery = renderRecovery();
      const clear = recovery.getByRole('button', { name: 'Clear key' });
      await waitFor(() => expect(clear).toBeEnabled());
      fireEvent.click(clear);
      expect(confirm).toHaveBeenCalledOnce();
      expect(clearLicenseMock).not.toHaveBeenCalled();
      expect(recovery.queryByRole('alert')).not.toBeInTheDocument();
      expect(recovery.queryByRole('status')).not.toBeInTheDocument();

      confirm.mockReturnValue(true);
      clearLicenseMock.mockRejectedValueOnce(new Error('Synthetic clear failure'));
      fireEvent.click(clear);
      await waitFor(() =>
        expect(recovery.getByRole('alert')).toHaveTextContent('Synthetic clear failure'),
      );
      clearLicenseMock.mockResolvedValueOnce({ success: true, message: 'License cleared' });
      fireEvent.click(clear);
      await waitFor(() =>
        expect(recovery.getByRole('status')).toHaveTextContent('License cleared'),
      );
      expect(recovery.queryByRole('alert')).not.toBeInTheDocument();
      expect(clearLicenseMock).toHaveBeenCalledTimes(2);
      expect(notificationSuccessMock).not.toHaveBeenCalled();
      expect(notificationErrorMock).not.toHaveBeenCalled();
    } finally {
      confirm.mockRestore();
    }
  });

  it('fails closed until the session presentation policy is resolved', () => {
    sessionPresentationPolicyResolvedMock.mockReturnValue(false);

    renderPanel();

    expect(loadLicenseEntitlementsMock).not.toHaveBeenCalled();
    expect(screen.getByText('Loading settings access')).toBeInTheDocument();
    expect(
      screen.getByText(/before showing license, billing, or usage details/i),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /start 14-day pro trial/i }),
    ).not.toBeInTheDocument();
  });

  it('hides commercial details in demo mode without loading license state', () => {
    presentationPolicyHidesCommercialSurfacesMock.mockReturnValue(true);

    renderPanel();

    expect(loadLicenseEntitlementsMock).not.toHaveBeenCalled();
    expect(loadRuntimeLicenseStatusMock).not.toHaveBeenCalled();
    expect(loadCommercialPostureMock).not.toHaveBeenCalled();
    expect(screen.getByText('License and billing details are hidden')).toBeInTheDocument();
    expect(screen.getByText(/instead of creating a demo license/i)).toBeInTheDocument();
    expect(screen.queryByText('Plans & Billing')).not.toBeInTheDocument();
    expect(screen.queryByText('Monitored Systems')).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /start 14-day pro trial/i }),
    ).not.toBeInTheDocument();
  });

  it('does not show a trial-start CTA on the Pro license settings page', async () => {
    renderPanel();

    await waitFor(() => {
      expect(loadLicenseEntitlementsMock).toHaveBeenCalled();
    });

    expect(screen.getByText('Plans & Billing')).toBeInTheDocument();
    expect(screen.getByText('Current plan: Community')).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /start 14-day pro trial/i }),
    ).not.toBeInTheDocument();
  });

  it('takes a buyer directly to the existing key field and supports reopening it', async () => {
    renderPanel();
    const shortcut = await screen.findByRole('button', { name: 'Enter a license key' });
    const disclosure = document
      .getElementById(SELF_HOSTED_PRO_BILLING_RECOVERY_SECTION_ID)!
      .querySelector('details')!;
    expect(disclosure.open).toBe(false);
    fireEvent.click(shortcut);
    const field = screen.getByRole('textbox', { name: 'License key' });
    expect(disclosure.open).toBe(true);
    expect(field).toHaveFocus();
    expect(screen.getByRole('button', { name: 'Apply key' })).toBeDisabled();
    fireEvent.input(field, { target: { value: 'unfinished' } });
    disclosure.open = false;
    fireEvent.click(shortcut);
    expect(field).toHaveFocus();
    expect(field).toHaveValue('unfinished');
    expect(screen.queryByText(/Normal checkout handles this automatically/)).toBeNull();
  });

  it('rechecks access on checkout completion even if the original Plans tab was reloaded', async () => {
    rememberPlanTask('roles');
    beginPlanCheckout();
    renderPanel();
    await screen.findByRole('link', { name: 'Upgrade to Pulse Pro' });
    loadLicenseEntitlementsMock.mockClear();
    const key = STORAGE_KEYS.PENDING_PLAN_CHECKOUT;
    window.dispatchEvent(new StorageEvent('storage', { key, newValue: 'pending' }));
    window.dispatchEvent(new StorageEvent('storage', { key: 'other', newValue: null }));
    expect(loadLicenseEntitlementsMock).not.toHaveBeenCalled();
    window.dispatchEvent(new StorageEvent('storage', { key, newValue: null }));
    await waitFor(() => expect(loadLicenseEntitlementsMock).toHaveBeenCalledWith(true));
    expect(loadRuntimeLicenseStatusMock).toHaveBeenCalledWith(true);
    expect(loadCommercialPostureMock).toHaveBeenCalledWith(true);
    expect(screen.queryByText('Pulse Pro license is active')).toBeNull();
    expect(screen.queryByRole('link', { name: 'Return to Roles' })).toBeNull();
  });

  it('opens key entry without inferring why confirmation stopped in another tab', async () => {
    renderPanel();
    await screen.findByRole('link', { name: 'Upgrade to Pulse Pro' });
    const key = STORAGE_KEYS.PENDING_PLAN_CHECKOUT;
    window.dispatchEvent(
      new StorageEvent('storage', {
        key,
        newValue: JSON.stringify({ task: 'roles', until: Date.now() + 60_000, showKeyEntry: true }),
      }),
    );
    expect(await screen.findByText('Plan needs attention')).toBeInTheDocument();
    expect(screen.queryByText('Upgrade return expired')).toBeNull();
    expect(navigateMock).toHaveBeenCalledWith(
      getSelfHostedBillingHref('plan', { detail: SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL }),
      { replace: true, scroll: false },
    );
    expect(document.querySelector('a[href*="license-purchase-start"]')).toBeNull();
    expect(screen.queryByText('Pulse Pro license is active')).toBeNull();
  });

  it('recovers the originating task when the buyer applies the key in a new tab', async () => {
    rememberPlanTask('users');
    beginPlanCheckout();
    rememberPlanTask(null);
    const recovery = renderRecovery();
    const field = await recovery.findByRole('textbox', { name: 'License key' });
    fireEvent.input(field, { target: { value: 'fixture-key' } });
    fireEvent.click(recovery.getByRole('button', { name: 'Apply key' }));
    await waitFor(() => expect(readPlanTask()).toBe('users'));
    expect(localStorage.getItem(STORAGE_KEYS.PENDING_PLAN_CHECKOUT)).toBeNull();
  });

  it('explains the Docker switch in the purchase header of both cards', async () => {
    versionInfo.mockReturnValue({ deploymentType: 'docker' });
    mockEntitlements = {
      ...mockEntitlements!,
      runtime: { build: 'community', label: 'Pulse Community runtime', download_url: '' },
    };
    renderPanel();
    const notes = await screen.findAllByTestId('plan-card-runtime-note');
    expect(notes).toHaveLength(2);
    for (const note of notes) {
      expect(note).toHaveTextContent(/private registry.*Pulse Pro image.*existing data volume/);
      expect(within(note.parentElement!.parentElement!).getByRole('link')).toHaveAttribute(
        'href',
        getSelfHostedPurchaseStartUrl(SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT),
      );
    }
  });

  it.each(['', '&purchase=cancelled', '&purchase=expired', '&purchase=unavailable'])(
    'does not invite a licensed Community user back to checkout on a stale plan URL %s',
    async (suffix) => {
      mockEntitlements = {
        ...mockEntitlements!,
        tier: 'pro',
        subscription_state: 'active',
        valid: true,
        runtime: { build: 'community', label: 'Pulse Community runtime', download_url: '' },
      };
      useLocationMock.mockReturnValue({
        pathname: SELF_HOSTED_PRO_BILLING_PLAN_HREF,
        search: '?intent=self_hosted_plan' + suffix,
        hash: '',
      });
      rememberPlanTask('roles');
      renderPanel();
      expect(await screen.findByTestId('pro-runtime-switch-card')).toBeInTheDocument();
      expect(document.querySelector('a[href*="license-purchase-start"]')).toBeNull();
      expect(screen.queryByText('Select a plan')).toBeNull();
      expect(screen.queryByRole('link', { name: 'Return to Roles' })).toBeNull();
    },
  );

  it.each([
    ['roles', 'rbac', 'Roles', '/settings/security-roles'],
    ['users', 'rbac', 'Users', '/settings/security-users'],
    ['audit', 'audit_logging', 'Audit Log', '/settings/security-audit'],
    ['webhooks', 'audit_logging', 'Audit Webhooks', '/settings/security-webhooks'],
    [
      'profiles',
      'agent_profiles',
      'Agent Profiles',
      '/settings/infrastructure?add=agent#agent-profiles',
    ],
  ] as const)(
    'resumes %s on a verified Pro runtime even after a reload',
    async (task, feature, label, href) => {
      rememberPlanTask(task);
      mockEntitlements = {
        ...mockEntitlements!,
        tier: 'pro',
        subscription_state: 'active',
        valid: true,
        runtime: PRO_RUNTIME_IDENTITY,
        capabilities: [feature],
      };
      renderPanel();
      const back = await screen.findByRole('link', { name: 'Return to ' + label });
      expect(back).toHaveAttribute('href', href);
      expect(back).not.toHaveAttribute('target');
      back.addEventListener('click', (event) => event.preventDefault());
      fireEvent.click(back);
      expect(readPlanTask()).toBeUndefined();
    },
  );

  it('does not return to a feature missing from the active capabilities', () => {
    rememberPlanTask('roles');
    mockEntitlements = {
      ...mockEntitlements!,
      tier: 'pro',
      subscription_state: 'active',
      valid: true,
      runtime: PRO_RUNTIME_IDENTITY,
      capabilities: ['audit_logging'],
    };
    renderPanel();
    expect(screen.queryByRole('link', { name: 'Return to Roles' })).toBeNull();
  });

  it('shows a free install what Pro adds and how to buy it without an upgrade prompt', async () => {
    renderPanel();

    await waitFor(() => {
      expect(loadLicenseEntitlementsMock).toHaveBeenCalled();
    });

    expect(screen.getByText('Current plan: Community')).toBeInTheDocument();
    expect(screen.queryByText(/^Expired$/)).not.toBeInTheDocument();
    // The plan-selection prompt still belongs to an explicit upgrade arrival.
    expect(screen.queryByText('Select a plan')).not.toBeInTheDocument();
    expect(screen.getByText('Available plans')).toBeInTheDocument();
    expect(screen.queryByText('Relay plan')).not.toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Pulse Pro plan' })).toBeInTheDocument();
    expect(screen.getAllByRole('link', { name: 'Upgrade to Pulse Pro' }).length).toBeGreaterThan(0);
  });

  it('opens compare-plan checkout from the explicit self-hosted billing handoff', async () => {
    useLocationMock.mockReturnValue({
      search: `?intent=${SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT}`,
      pathname: '/settings/system/billing/plan',
      hash: '',
    });

    renderPanel();

    await waitFor(() => {
      expect(loadLicenseEntitlementsMock).toHaveBeenCalled();
    });

    await fireEvent.click(screen.getAllByRole('link', { name: 'View plans' })[0]);
  });

  it('keeps explicit self-hosted plan comparison focused on optional paid extras', async () => {
    useLocationMock.mockReturnValue({
      search: `?intent=${SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT}`,
      pathname: '/settings/system/billing/plan',
      hash: '',
    });

    renderPanel();

    await waitFor(() => {
      expect(loadLicenseEntitlementsMock).toHaveBeenCalled();
    });

    expect(screen.getByText('Select a plan')).toBeInTheDocument();
    expect(screen.getByText('Available plans')).toBeInTheDocument();
    // Relay was retired on 2026-09-29: Community sees Pro and Business cards.
    expect(screen.queryByText('Relay plan')).not.toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Pulse Pro plan' })).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Pulse Business plan' })).toBeInTheDocument();
    expect(screen.queryByText(/remote web access/i)).not.toBeInTheDocument();
    // What Patrol does leads, then what a larger setup and a team add, in the
    // order of the public Pro card. History is free on every plan.
    const highlightTexts = [
      'Patrol acts on what it finds',
      'Investigates each finding and explains the root cause',
      'Fixes it your way: Ask first, Safe auto-fix, or Autopilot, then verifies the result',
      'Uses your own LLM key or a local model',
      'For larger setups',
      'One place to configure every agent',
      'Scheduled PDF and CSV reports',
      'Commercial support, typically within two business days',
      'For your team',
      '3 named team seats',
      'Roles and permissions (RBAC)',
      'Signed audit log, with SIEM forwarding',
    ];
    expect(screen.getByText('$79/year')).toBeInTheDocument();
    expect(screen.getByText('$399/year')).toBeInTheDocument();
    const proPlan = screen.getByRole('region', { name: 'Pulse Pro plan' });
    const rendered = highlightTexts.map((text) => within(proPlan).getByText(text));
    for (let i = 1; i < rendered.length; i += 1) {
      expect(
        rendered[i - 1].compareDocumentPosition(rendered[i]) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    }

    expect(within(proPlan).queryByText(/unlimited/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/trial/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/monitoring room/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/monitoring capacity/i)).not.toBeInTheDocument();
  });

  it('does not surface a trial-ended banner for retired self-hosted trial state', async () => {
    mockEntitlements = {
      capabilities: [],
      limits: [],
      subscription_state: 'expired',
      upgrade_reasons: [],
      tier: 'free',
      trial_eligible: false,
      trial_eligibility_reason: 'already_used',
    };

    renderPanel();

    expect(
      screen.queryByRole('button', { name: /start 14-day pro trial/i }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText('Your Pro trial has ended')).not.toBeInTheDocument();
  });

  it.each([
    ['Community', 'community'],
    ['Relay', 'relay'],
  ])('does not load Patrol operator status for %s plans', async (planName, tier) => {
    mockEntitlements = {
      capabilities: [],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier,
      trial_eligible: false,
    };

    renderPanel();

    await waitFor(() => {
      expect(loadLicenseEntitlementsMock).toHaveBeenCalled();
    });
    await waitFor(() => {
      expect(screen.getByText(`Current plan: ${planName}`)).toBeInTheDocument();
    });

    expect(fetchAgentOperationsLoopStatusMock).not.toHaveBeenCalled();
    expect(screen.queryByText('Patrol work')).not.toBeInTheDocument();
  });

  it('renders trial countdown from entitlements payload', async () => {
    mockEntitlements = {
      capabilities: ['ai_patrol', 'ai_autofix'],
      limits: [],
      subscription_state: 'trial',
      upgrade_reasons: [],
      tier: 'pro',
      trial_expires_at: 1_893_456_000,
      trial_days_remaining: 7,
      trial_eligible: false,
    };

    renderPanel();

    await waitFor(() => {
      expect(loadLicenseEntitlementsMock).toHaveBeenCalled();
    });
    await waitFor(() => {
      expect(screen.getByText('Days Remaining')).toBeInTheDocument();
    });

    expect(screen.getAllByText('Trial').length).toBeGreaterThan(0);
    expect(screen.getByText('7')).toBeInTheDocument();
    expect(
      screen.getByText('Patrol Applies Safe Fixes and Verifies the Result'),
    ).toBeInTheDocument();
  });

  it('says a failed payment is why the plan is in grace and where to fix it', async () => {
    mockEntitlements = {
      capabilities: ['relay'],
      limits: [],
      subscription_state: 'grace',
      upgrade_reasons: [],
      tier: 'pro',
      trial_eligible: false,
      valid: true,
      in_grace_period: true,
      grace_period_end: '2099-12-12T09:00:00Z',
      payment_failed: true,
    };

    renderPanel();

    await waitFor(() => {
      expect(
        screen.getByText(/Last payment failed\. Pro stays on until .*2099\./),
      ).toBeInTheDocument();
    });
    const link = screen.getByRole('link', { name: 'Update your payment method' });
    expect(link).toHaveAttribute('href', 'https://pulserelay.pro/manage');
    expect(link).toHaveAttribute('target', '_blank');
    expect(link).toHaveAttribute('rel', 'noopener noreferrer');
  });

  it.each([
    ['a Community install', { tier: 'free', subscription_state: 'expired' }],
    ['an active Pro install', { tier: 'pro', subscription_state: 'active', valid: true }],
    ['a failed payment', { tier: 'pro', subscription_state: 'grace', payment_failed: true }],
  ])('always links to managing or cancelling the subscription: %s', async (_name, plan) => {
    mockEntitlements = { ...mockEntitlements!, ...plan } as LicenseEntitlements;

    renderPanel();

    const link = await screen.findByRole('link', { name: 'Manage or cancel your subscription' });
    expect(link).toHaveAttribute('href', 'https://pulserelay.pro/manage');
    expect(link).toHaveAttribute('target', '_blank');
  });

  it('keeps the subscription link when the plan could not be loaded', async () => {
    mockEntitlements = null;

    renderPanel();

    expect(
      await screen.findByRole('link', { name: 'Manage or cancel your subscription' }),
    ).toBeInTheDocument();
  });

  it('leaves the subscription link out of hosted workspaces', async () => {
    isHostedModeEnabledMock.mockReturnValue(true);

    renderPanel();

    expect(await screen.findByText('Current plan')).toBeInTheDocument();
    expect(screen.queryByTestId('manage-subscription')).not.toBeInTheDocument();
  });

  it('keeps the plain grace line for a grace period that is not a failed payment', async () => {
    mockEntitlements = {
      capabilities: ['relay'],
      limits: [],
      subscription_state: 'grace',
      upgrade_reasons: [],
      tier: 'pro',
      trial_eligible: false,
      valid: true,
      in_grace_period: true,
      grace_period_end: '2099-12-12T09:00:00Z',
    };

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText(/Grace until/)).toBeInTheDocument();
    });
    expect(screen.queryByText(/payment failed/i)).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Update your payment method' })).toBeNull();
  });

  it('keeps the Patrol mode entry point visible for existing active Pro plans', async () => {
    mockEntitlements = {
      capabilities: ['relay', 'mobile_app', 'push_notifications', 'ai_autofix'],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Current plan: Pulse Pro')).toBeInTheDocument();
    });

    expect(screen.queryByText('Pulse Pro is now active')).not.toBeInTheDocument();
    const patrolControlLink = screen.getByRole('link', { name: 'Choose Patrol mode' });
    expect(patrolControlLink).toHaveAttribute('href', PATROL_CONTROL_STARTER_URL);
    expect(patrolControlLink).not.toHaveAttribute('target');
    patrolControlLink.addEventListener('click', (event) => event.preventDefault());
    fireEvent.click(patrolControlLink);
  });

  it('keeps external-agent proof behind Patrol mode presentation', async () => {
    mockEntitlements = {
      capabilities: [
        'relay',
        'mobile_app',
        'push_notifications',
        'ai_alerts',
        'ai_autofix',
        'rbac',
        'audit_logging',
        'advanced_reporting',
        'agent_profiles',
      ],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };
    fetchAgentOperationsLoopStatusMock.mockResolvedValue(
      buildOperationsLoopStatus({
        nextAction: 'open_mcp',
        progressLabel: 'Legacy status asked for MCP readiness after the outcome was verified.',
        patrolControlOperationsLoopStarterCount: 1,
        patrolControlResolvedOperationsLoopCount: 0,
        patrolControlValueState: 'verified_needs_mcp',
        externalAgentReady: false,
      }),
    );

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Current plan: Pulse Pro')).toBeInTheDocument();
    });

    await waitFor(() => {
      expect(fetchAgentOperationsLoopStatusMock).toHaveBeenCalled();
    });
    expect(screen.queryByText('Patrol work')).not.toBeInTheDocument();
    expect(screen.queryByText('Patrol autonomy loop')).not.toBeInTheDocument();
    expect(screen.queryByText('Verified')).not.toBeInTheDocument();
    expect(
      screen.queryByText(
        'Patrol handled an infrastructure issue, verified the outcome, and recorded what happened.',
      ),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByText('Legacy status asked for MCP readiness after the outcome was verified.'),
    ).not.toBeInTheDocument();
    expect(screen.queryByText(/Continue through Patrol investigation/i)).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Patrol history' })).not.toBeInTheDocument();
    const patrolControlLink = screen.getByRole('link', { name: 'Choose Patrol mode' });
    expect(patrolControlLink).toHaveAttribute('href', PATROL_CONTROL_STARTER_URL);
  });

  it('does not turn legacy Pro activation starter evidence into plan-page Patrol work', async () => {
    mockEntitlements = {
      capabilities: [
        'relay',
        'mobile_app',
        'push_notifications',
        'ai_alerts',
        'ai_autofix',
        'rbac',
        'audit_logging',
        'advanced_reporting',
        'agent_profiles',
      ],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };
    fetchAgentOperationsLoopStatusMock.mockResolvedValue(
      buildOperationsLoopStatus({
        nextAction: 'run_patrol',
        progressLabel: 'Legacy Pro activation entry recorded.',
        proActivationOperationsLoopStarterCount: 1,
        proActivationCompletedOperationsLoopCount: 0,
        proActivationResolvedOperationsLoopCount: 0,
        proActivationValueProofState: 'in_progress',
        externalAgentReady: false,
      }),
    );

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Current plan: Pulse Pro')).toBeInTheDocument();
    });

    await waitFor(() => {
      expect(fetchAgentOperationsLoopStatusMock).toHaveBeenCalled();
    });
    expect(screen.queryByText('Patrol work')).not.toBeInTheDocument();
    expect(screen.queryByText('Started')).not.toBeInTheDocument();
    expect(screen.queryByText('Legacy Pro activation entry recorded.')).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Continue Patrol work' })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Choose Patrol mode' })).toHaveAttribute(
      'href',
      PATROL_CONTROL_STARTER_URL,
    );
  });

  it('keeps terminal Patrol decisions out of plan capability details', async () => {
    mockEntitlements = {
      capabilities: [
        'relay',
        'mobile_app',
        'push_notifications',
        'ai_alerts',
        'ai_autofix',
        'rbac',
        'audit_logging',
        'advanced_reporting',
        'agent_profiles',
      ],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };
    fetchAgentOperationsLoopStatusMock.mockResolvedValue(
      buildOperationsLoopStatus({
        nextAction: 'complete',
        progressLabel:
          'Patrol recorded a rejected change decision. Nothing was changed; approve a safer fix before marking the issue resolved.',
        patrolControlOperationsLoopStarterCount: 1,
        patrolControlCompletedOperationsLoopCount: 1,
        patrolControlResolvedOperationsLoopCount: 0,
        patrolControlValueState: 'governed_decision_recorded',
        externalAgentReady: false,
      }),
    );

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Current plan: Pulse Pro')).toBeInTheDocument();
    });

    await waitFor(() => {
      expect(fetchAgentOperationsLoopStatusMock).toHaveBeenCalled();
    });
    expect(screen.queryByText('Patrol work')).not.toBeInTheDocument();
    expect(screen.queryByText('Patrol autonomy loop')).not.toBeInTheDocument();
    expect(screen.queryByText('Decision recorded')).not.toBeInTheDocument();
    expect(
      screen.getByText('Pulse Pro is active on this instance. Review the current Patrol decision.'),
    ).toBeInTheDocument();
    expect(screen.queryByText(/External-agent setup/i)).not.toBeInTheDocument();
    const patrolControlLink = screen.getByRole('link', { name: 'Review Patrol decision' });
    expect(patrolControlLink).toHaveAttribute('href', PATROL_CONTROL_PATH);
    patrolControlLink.addEventListener('click', (event) => event.preventDefault());
    fireEvent.click(patrolControlLink);
  });

  it('keeps verified Patrol history behind the Patrol mode action', async () => {
    mockEntitlements = {
      capabilities: [
        'relay',
        'mobile_app',
        'push_notifications',
        'ai_alerts',
        'ai_autofix',
        'rbac',
        'audit_logging',
        'advanced_reporting',
        'agent_profiles',
      ],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };
    fetchAgentOperationsLoopStatusMock.mockResolvedValue(
      buildOperationsLoopStatus({
        nextAction: 'complete',
        progressLabel:
          'Patrol verified the issue outcome and recorded the governed action history.',
        patrolControlOperationsLoopStarterCount: 1,
        patrolControlResolvedOperationsLoopCount: 1,
        patrolControlValueState: 'verified',
        externalAgentReady: true,
      }),
    );

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Current plan: Pulse Pro')).toBeInTheDocument();
    });

    await waitFor(() => {
      expect(fetchAgentOperationsLoopStatusMock).toHaveBeenCalled();
    });
    expect(screen.queryByText('Patrol work')).not.toBeInTheDocument();
    expect(screen.queryByText('Patrol autonomy loop')).not.toBeInTheDocument();
    expect(screen.queryByText('Verified')).not.toBeInTheDocument();
    expect(
      screen.queryByText(
        'Patrol handled an infrastructure issue, verified the outcome, and recorded what happened.',
      ),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Patrol history' })).not.toBeInTheDocument();
    const patrolControlLink = screen.getByRole('link', { name: 'Choose Patrol mode' });
    expect(patrolControlLink).toHaveAttribute('href', PATROL_CONTROL_STARTER_URL);
    patrolControlLink.addEventListener('click', (event) => event.preventDefault());
    fireEvent.click(patrolControlLink);
  });

  it('shows active recurring v5 plan terms as unmetered even if stale limit metadata is present', async () => {
    mockEntitlements = {
      capabilities: ['ai_patrol'],
      limits: [{ key: 'max_monitored_systems', limit: 12, current: 5, state: 'ok' }],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      plan_version: 'v5_pro_monthly_grandfathered',
      licensed_email: 'owner@example.com',
      is_lifetime: false,
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Plan Terms')).toBeInTheDocument();
    });

    expect(screen.getAllByText('Active').length).toBeGreaterThan(0);
    expect(screen.getByText('V5 Pro Monthly (Grandfathered)')).toBeInTheDocument();
    expect(screen.getByText('Core Monitoring')).toBeInTheDocument();
    expect(
      within(screen.getByText('Core Monitoring').parentElement as HTMLElement).getByText(
        'Included',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText('Included Monitored Systems')).not.toBeInTheDocument();
    expect(screen.queryByText('Legacy monitoring continuity')).not.toBeInTheDocument();
    expect(screen.queryByText('Plan Monitored System Limit')).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Plan' })).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
  });

  it('shows lifetime grandfathered plans as unmetered', async () => {
    mockEntitlements = {
      capabilities: ['ai_patrol'],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'lifetime',
      plan_version: 'v5_lifetime_grandfathered',
      licensed_email: 'owner@example.com',
      is_lifetime: true,
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Plan Terms')).toBeInTheDocument();
    });

    expect(screen.getByText('V5 Lifetime Grandfathered')).toBeInTheDocument();
    expect(screen.getByText('Current tier and enabled capabilities.')).toBeInTheDocument();
    expect(screen.queryByText('Included Monitored Systems')).not.toBeInTheDocument();
    expect(screen.queryByText('Guest Capacity')).not.toBeInTheDocument();
    expect(screen.getByText('Core Monitoring')).toBeInTheDocument();
    expect(screen.queryByText('Monitored Systems')).not.toBeInTheDocument();
    expect(screen.queryByText('Capacity Status')).not.toBeInTheDocument();
    expect(screen.queryByText('Monitored-system policy')).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
    expect(screen.getByText('Permanent')).toBeInTheDocument();
    expect(screen.queryByText('Unlimited')).not.toBeInTheDocument();
    expect(screen.getAllByText('Included').length).toBeGreaterThan(0);
    expect(screen.queryByText('5 / 12')).not.toBeInTheDocument();
  });

  it('shows recurring grandfathered v5 Pro plans as unmetered while they remain active', async () => {
    const tests = [
      {
        name: 'monthly',
        planVersion: 'v5_pro_monthly_grandfathered',
        expectedLabel: 'V5 Pro Monthly (Grandfathered)',
      },
      {
        name: 'annual',
        planVersion: 'v5_pro_annual_grandfathered',
        expectedLabel: 'V5 Pro Annual (Grandfathered)',
      },
    ] as const;

    for (const tc of tests) {
      mockEntitlements = {
        capabilities: ['ai_patrol'],
        limits: [],
        subscription_state: 'active',
        upgrade_reasons: [],
        tier: 'pro',
        plan_version: tc.planVersion,
        licensed_email: 'owner@example.com',
        is_lifetime: false,
        trial_eligible: false,
        runtime: PRO_RUNTIME_IDENTITY,
      };

      renderPanel();

      await waitFor(() => {
        expect(screen.getByText('Plan Terms')).toBeInTheDocument();
      });

      expect(screen.getByText(tc.expectedLabel)).toBeInTheDocument();
      expect(screen.getByText('Grandfathered v5 pricing')).toBeInTheDocument();
      expect(screen.getByText('Grandfathered price')).toBeInTheDocument();
      expect(
        screen.getAllByText(/keeps its existing recurring price until/i).length,
      ).toBeGreaterThan(0);
      expect(
        screen.queryByText(/keeps its existing recurring price and uncapped guest capacity/i),
      ).not.toBeInTheDocument();
      expect(
        screen.getAllByText(
          /self-hosted monitoring and child-resource volume are not metered in current v6 self-hosted packaging/i,
        ).length,
      ).toBeGreaterThan(0);
      expect(
        within(screen.getByText('Core Monitoring').parentElement as HTMLElement).getByText(
          'Included',
        ),
      ).toBeInTheDocument();
      expect(screen.queryByText('Capacity Status')).not.toBeInTheDocument();
      expect(screen.queryByText('Included Monitored Systems')).not.toBeInTheDocument();
      expect(screen.queryByText('Guest Capacity')).not.toBeInTheDocument();
      expect(screen.queryByText('Monitored-system policy')).not.toBeInTheDocument();
      expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
      expect(screen.getAllByText('Included').length).toBeGreaterThan(0);
      expect(screen.queryByText('Plan Monitored System Limit')).not.toBeInTheDocument();

      cleanup();
    }
  });

  it('uses shared current-plan metadata for unmetered retail self-hosted tiers', async () => {
    mockEntitlements = {
      capabilities: [
        'relay',
        'mobile_app',
        'push_notifications',
        'long_term_metrics',
        'ai_patrol',
        'ai_alerts',
        'ai_autofix',
        'advanced_sso',
        'rbac',
        'audit_logging',
        'advanced_reporting',
        'agent_profiles',
      ],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      plan_version: 'pro_monthly',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Core Monitoring')).toBeInTheDocument();
    });

    expect(screen.queryByText('Metric History')).not.toBeInTheDocument();
    expect(screen.getByText('Included Extras')).toBeInTheDocument();
    expect(screen.getByText('Current plan: Pulse Pro')).toBeInTheDocument();
    expect(
      screen.getByText(
        'Pulse Pro is active on this instance. It includes Patrol modes (Ask first, Safe auto-fix, Autopilot), RBAC, audit logging, reporting, agent profiles, and Pulse Mobile pairing until 31 March 2027.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('Primary capabilities')).toBeInTheDocument();
    expect(
      screen.getByText('Patrol Investigates Issues and Explains the Root Cause'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Patrol Applies Safe Fixes and Verifies the Result'),
    ).toBeInTheDocument();
    expect(screen.getByText('Included extras')).toBeInTheDocument();
    expect(screen.getByText('Capability details')).toBeInTheDocument();
    expect(screen.getByText('(4 items ready)')).toBeInTheDocument();
    const readinessDetails = screen
      .getByText('Capability details')
      .closest('details') as HTMLDetailsElement | null;
    expect(readinessDetails).not.toBeNull();
    expect(readinessDetails?.open).toBe(false);
    expect(
      screen.getByText(
        'Open this only when a Pro capability looks unavailable. Normal setup is choosing Patrol mode.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('Pulse Mobile pairing and push')).toBeInTheDocument();
    expect(
      screen.getByText(
        'Pulse Mobile pairing and push notifications are available on this instance until Pulse Mobile is retired on 31 March 2027.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('Patrol investigation and remediation')).toBeInTheDocument();
    expect(screen.getByText('Team controls')).toBeInTheDocument();
    expect(screen.getAllByText('Active').length).toBeGreaterThanOrEqual(4);
    expect(
      screen.queryByText(new RegExp(['optional', 'activation'].join(' '), 'i')),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByText(new RegExp(['recover', 'activation'].join(' '), 'i')),
    ).not.toBeInTheDocument();
    expect(screen.queryByText(/entitlement payload/i)).not.toBeInTheDocument();
    expect(screen.queryByText('Needs attention')).not.toBeInTheDocument();
    expect(screen.queryByText('Available plans')).not.toBeInTheDocument();
    expect(screen.getByText('Patrol modes and team controls')).toBeInTheDocument();
    expect(screen.queryByText('Guest Capacity')).not.toBeInTheDocument();
    expect(screen.queryByText('Included Monitored Systems')).not.toBeInTheDocument();
    expect(screen.queryByText('Monitored-system policy')).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
  });

  it('shows Relay entitlement summaries from the paid capabilities available on this instance', async () => {
    mockEntitlements = {
      capabilities: ['relay', 'mobile_app', 'push_notifications'],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'relay',
      plan_version: 'relay_monthly',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
    };

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Current plan: Relay')).toBeInTheDocument();
    });

    expect(
      screen.getByText(
        'Relay is active on this instance. It includes Pulse Mobile pairing and push notifications until 31 March 2027.',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText('Available plans')).not.toBeInTheDocument();
    expect(screen.queryByText('Relay plan')).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Pulse Pro plan' })).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'View plans' })).not.toBeInTheDocument();
    expect(screen.getByText('Relay status')).toBeInTheDocument();
    expect(screen.getAllByText('Pulse Mobile pairing and push').length).toBeGreaterThan(0);
    expect(screen.queryByText(/day metric history/)).not.toBeInTheDocument();
    expect(screen.getByText('Pulse Relay (Mobile Connection)')).toBeInTheDocument();
    expect(screen.getByText('Pulse Mobile Pairing')).toBeInTheDocument();
    expect(screen.getByText('Push Notifications')).toBeInTheDocument();
  });

  it('keeps pending fallback migration volume metadata audit-only on self-hosted Pro', async () => {
    mockEntitlements = {
      capabilities: ['relay'],
      limits: [
        {
          key: 'max_monitored_systems',
          limit: 10,
          current: 0,
          state: 'ok',
        },
      ],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      plan_version: 'legacy_migration_fallback',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Current plan: Pulse Pro')).toBeInTheDocument();
    });

    expect(screen.getByText('Legacy Migration Fallback')).toBeInTheDocument();
    expect(screen.getByText('Core Monitoring')).toBeInTheDocument();
    expect(
      within(screen.getByText('Core Monitoring').parentElement as HTMLElement).getByText(
        'Included',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText('Legacy continuity verification pending')).not.toBeInTheDocument();
    expect(screen.queryByText('Continuity pending')).not.toBeInTheDocument();
    expect(screen.queryByText('Plan Monitored System Limit')).not.toBeInTheDocument();
    expect(screen.queryByText('Effective Monitored System Limit')).not.toBeInTheDocument();
    expect(screen.queryByText('Continuity Capture')).not.toBeInTheDocument();
    expect(screen.queryByText('Monitored-system policy')).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
    expect(screen.queryByText('0 / 10')).not.toBeInTheDocument();
  });

  it('hides over-policy fallback migration volume warnings on recognized self-hosted plans', async () => {
    mockEntitlements = {
      capabilities: ['relay'],
      limits: [
        {
          key: 'max_monitored_systems',
          limit: 10,
          current: 23,
          state: 'enforced',
        },
      ],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      plan_version: 'legacy_migration_fallback',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Current plan: Pulse Pro')).toBeInTheDocument();
    });

    expect(screen.getByText('Core Monitoring')).toBeInTheDocument();
    expect(
      within(screen.getByText('Core Monitoring').parentElement as HTMLElement).getByText(
        'Included',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/identified 23 monitored systems/i)).not.toBeInTheDocument();
    expect(screen.queryByText('Legacy continuity verification pending')).not.toBeInTheDocument();
    expect(screen.queryByText('Monitored-system policy')).not.toBeInTheDocument();
    expect(screen.queryByText('Why is continuity still pending?')).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
    expect(
      screen.queryByText(
        'New top-level additions are paused until this legacy continuity state is reviewed.',
      ),
    ).not.toBeInTheDocument();
  });

  it('does not surface captured fallback migration floors as self-hosted plan limits', async () => {
    mockEntitlements = {
      capabilities: ['relay'],
      limits: [
        {
          key: 'max_monitored_systems',
          limit: 23,
          current: 23,
          state: 'enforced',
        },
      ],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      plan_version: 'legacy_migration_fallback',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Current plan: Pulse Pro')).toBeInTheDocument();
    });

    expect(screen.getByText('Core Monitoring')).toBeInTheDocument();
    expect(
      within(screen.getByText('Core Monitoring').parentElement as HTMLElement).getByText(
        'Included',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText('Legacy monitoring continuity')).not.toBeInTheDocument();
    expect(screen.queryByText(/observed legacy estate available/i)).not.toBeInTheDocument();
    expect(screen.queryByText('Legacy continuity')).not.toBeInTheDocument();
    expect(screen.queryByText('23 monitored systems')).not.toBeInTheDocument();
    expect(screen.queryByText('Monitored-system policy')).not.toBeInTheDocument();
    expect(
      screen.queryByText('Existing monitoring continues. Additional monitored systems are paused.'),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('link', { name: 'Review monitored systems' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByText('Plan Monitored System Limit')).not.toBeInTheDocument();
    expect(screen.queryByText('Effective Monitored System Limit')).not.toBeInTheDocument();
    expect(screen.queryByText('Grandfathered Floor')).not.toBeInTheDocument();
    expect(screen.queryByText('Included Monitored Systems')).not.toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
  });

  it('renders all capability strings as human-readable labels (no raw snake_case)', async () => {
    mockEntitlements = {
      capabilities: [
        'ai_patrol',
        'sso',
        'update_alerts',
        'rbac',
        'advanced_sso',
        'audit_logging',
        'advanced_reporting',
        'agent_profiles',
        'relay',
        'mobile_app',
        'push_notifications',
        'long_term_metrics',
        'ai_alerts',
        'ai_autofix',
        'kubernetes_ai',
        'multi_tenant',
      ],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'enterprise',
      runtime: PRO_RUNTIME_IDENTITY,
    };

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Core SSO (OIDC/SAML)')).toBeInTheDocument();
    });

    // Verify self-hosted displayable capabilities render with their expected labels.
    expect(screen.getByText('Pulse Patrol')).toBeInTheDocument();
    expect(
      screen.getByText('Patrol Investigates Issues and Explains the Root Cause'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Patrol Applies Safe Fixes and Verifies the Result'),
    ).toBeInTheDocument();
    expect(screen.getByText('Update Alerts')).toBeInTheDocument();
    expect(screen.getByText('Role-Based Access Control (RBAC)')).toBeInTheDocument();
    expect(screen.getByText('Audit Logging')).toBeInTheDocument();
    expect(screen.getByText('PDF/CSV Reporting')).toBeInTheDocument();
    expect(screen.getByText('Centralized Agent Profiles')).toBeInTheDocument();
    expect(screen.getByText('Pulse Relay (Mobile Connection)')).toBeInTheDocument();
    expect(screen.getByText('Pulse Mobile Pairing')).toBeInTheDocument();
    expect(screen.getByText('Push Notifications')).toBeInTheDocument();
    expect(screen.queryByText(/Metric History/)).not.toBeInTheDocument();
    expect(screen.queryByText('Multi-Tenant Mode')).not.toBeInTheDocument();
    expect(screen.queryByText('Kubernetes AI Analysis (Compatibility)')).not.toBeInTheDocument();
    expect(screen.queryByText('Multi-User Mode')).not.toBeInTheDocument();
    expect(screen.queryByText('White-Label Branding')).not.toBeInTheDocument();
    expect(screen.queryByText('Unlimited Instances')).not.toBeInTheDocument();
  });

  it('shows migration guidance when the pasted key looks like a legacy v5 license', async () => {
    renderPanel();

    fireEvent.click(screen.getByText('Paste or clear a license key'));

    fireEvent.input(screen.getByLabelText(/license key/i), {
      target: { value: 'header.payload.signature' },
    });

    expect(screen.getByText('Legacy v5 license detected')).toBeInTheDocument();
    expect(screen.getByText(/migrate this key automatically/i)).toBeInTheDocument();
  });

  it.each([
    {
      purchase: SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED,
      title: 'Pulse Pro is now active',
      actionLabel: 'Choose Patrol mode',
      actionHref: PATROL_CONTROL_STARTER_URL,
    },
    {
      purchase: SELF_HOSTED_PRO_BILLING_PURCHASE_CANCELLED,
      title: 'Checkout cancelled',
      actionLabel: 'View plans',
      actionHref: getSelfHostedPurchaseStartUrl(SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT),
      redirectedHref: getSelfHostedBillingHref('plan', {
        intent: SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT,
      }),
    },
    {
      purchase: SELF_HOSTED_PRO_BILLING_PURCHASE_EXPIRED,
      title: 'Upgrade return expired',
      redirectedHref: getSelfHostedBillingHref('plan', {
        detail: SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
      }),
      actionLabel: 'Enter a license key',
      actionHref: getSelfHostedBillingHref('plan', {
        detail: SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
      }),
    },
    {
      purchase: SELF_HOSTED_PRO_BILLING_PURCHASE_FAILED,
      title: 'Plan needs attention',
      actionLabel: 'Enter a license key',
      actionHref: getSelfHostedBillingHref('plan', {
        detail: SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
      }),
      redirectedHref: getSelfHostedBillingHref('plan', {
        detail: SELF_HOSTED_PRO_BILLING_RECOVERY_DETAIL,
      }),
    },
    {
      purchase: SELF_HOSTED_PRO_BILLING_PURCHASE_UNAVAILABLE,
      title: 'Pulse Account unavailable',
      actionLabel: 'Try again',
      actionHref: getSelfHostedPurchaseStartUrl(),
    },
  ])(
    'shows the purchase arrival notice for $purchase',
    async ({
      purchase,
      title,
      actionLabel,
      actionHref,
      redirectedHref = SELF_HOSTED_PRO_BILLING_PLAN_HREF,
    }) => {
      if (purchase === SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED) {
        mockEntitlements = {
          capabilities: ['relay', 'mobile_app', 'push_notifications', 'ai_autofix'],
          limits: [],
          subscription_state: 'active',
          upgrade_reasons: [],
          tier: 'pro',
          licensed_email: 'owner@example.com',
          trial_eligible: false,
          runtime: PRO_RUNTIME_IDENTITY,
        };
      }
      useLocationMock.mockReturnValue({
        search:
          purchase === SELF_HOSTED_PRO_BILLING_PURCHASE_CANCELLED
            ? `?purchase=${purchase}&intent=${SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT}`
            : `?purchase=${purchase}`,
        pathname: '/settings/system/billing/plan',
        hash: '',
      });

      renderPanel();

      expect(screen.getByText(title)).toBeInTheDocument();
      if (purchase === SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED) {
        expect(
          screen.getByText(/Checkout completed and Pulse Pro is active\. Choose Patrol mode\./i),
        ).toBeInTheDocument();
        expect(screen.getByText('Available now on this instance')).toBeInTheDocument();
        expect(
          screen.getAllByText('Patrol Applies Safe Fixes and Verifies the Result').length,
        ).toBeGreaterThan(0);
        expect(screen.getAllByRole('link', { name: 'Choose Patrol mode' })).toHaveLength(1);
        const patrolControlLink = screen.getByRole('link', { name: 'Choose Patrol mode' });
        expect(patrolControlLink).toHaveAttribute('href', PATROL_CONTROL_STARTER_URL);
        expect(patrolControlLink).not.toHaveAttribute('target');
        patrolControlLink.addEventListener('click', (event) => event.preventDefault());
        fireEvent.click(patrolControlLink);
      }
      if (
        purchase === SELF_HOSTED_PRO_BILLING_PURCHASE_EXPIRED ||
        purchase === SELF_HOSTED_PRO_BILLING_PURCHASE_FAILED
      ) {
        expect(document.querySelector('a[href*="license-purchase-start"]')).toBeNull();
      }
      if (actionLabel && actionHref) {
        const actionLinks = screen.getAllByRole('link', { name: actionLabel });
        expect(actionLinks.some((link) => link.getAttribute('href') === actionHref)).toBe(true);
      } else {
        expect(screen.queryByRole('link', { name: 'Review usage' })).not.toBeInTheDocument();
      }
      expect(navigateMock).toHaveBeenCalledWith(redirectedHref, {
        replace: true,
        scroll: false,
      });
    },
  );

  it('keeps purchase activation success on Patrol mode when history is already verified', async () => {
    mockEntitlements = {
      capabilities: ['relay', 'mobile_app', 'push_notifications', 'ai_autofix'],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };
    fetchAgentOperationsLoopStatusMock.mockResolvedValue(
      buildOperationsLoopStatus({
        nextAction: 'complete',
        progressLabel:
          'Patrol verified the issue outcome and recorded the governed action history.',
        patrolControlOperationsLoopStarterCount: 1,
        patrolControlCompletedOperationsLoopCount: 1,
        patrolControlResolvedOperationsLoopCount: 1,
        patrolControlValueState: 'verified',
        externalAgentReady: true,
      }),
    );
    useLocationMock.mockReturnValue({
      search: `?purchase=${SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED}`,
      pathname: '/settings/system/billing/plan',
      hash: '',
    });

    renderPanel();

    expect(screen.getByText('Pulse Pro is now active')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByRole('link', { name: 'Choose Patrol mode' })).toBeInTheDocument();
    });

    expect(screen.queryByRole('link', { name: 'Patrol history' })).not.toBeInTheDocument();
    const patrolControlLink = screen.getByRole('link', { name: 'Choose Patrol mode' });
    expect(patrolControlLink).toHaveAttribute('href', PATROL_CONTROL_STARTER_URL);
    patrolControlLink.addEventListener('click', (event) => event.preventDefault());
    fireEvent.click(patrolControlLink);
  });

  it('returns self-hosted plan purchases to the plan surface instead of the legacy usage tab', async () => {
    mockEntitlements = {
      capabilities: ['relay', 'mobile_app', 'push_notifications', 'ai_autofix'],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };
    useLocationMock.mockReturnValue({
      search: `?purchase=${SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED}&intent=${SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT}`,
      pathname: '/settings/system/billing/plan',
      hash: '',
    });

    renderPanel();

    expect(screen.getByText('Pulse Pro is now active')).toBeInTheDocument();
    expect(
      screen.getByText(/Checkout completed and Pulse Pro is active\. Choose Patrol mode\./i),
    ).toBeInTheDocument();
    expect(screen.queryByText('Select a plan')).not.toBeInTheDocument();
    expect(
      screen.getAllByText('Patrol Applies Safe Fixes and Verifies the Result').length,
    ).toBeGreaterThan(0);
    expect(screen.queryByText('Available plans')).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Review plan' })).not.toBeInTheDocument();
  });

  it('does not treat checkout return parameters as entitlement truth', async () => {
    useLocationMock.mockReturnValue({
      search: `?purchase=${SELF_HOSTED_PRO_BILLING_PURCHASE_ACTIVATED}&intent=${SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT}`,
      pathname: '/settings/system/billing/plan',
      hash: '',
    });

    renderPanel();

    await waitFor(() => {
      expect(loadLicenseEntitlementsMock).toHaveBeenCalled();
    });

    expect(screen.queryByText('Pulse Pro is now active')).not.toBeInTheDocument();
    expect(
      screen.queryByText(/Checkout completed and Pulse Pro is active\. Choose Patrol mode\./i),
    ).not.toBeInTheDocument();
    expect(screen.getByText('Current plan: Community')).toBeInTheDocument();
    expect(
      screen.queryByText('Patrol Applies Safe Fixes and Verifies the Result'),
    ).not.toBeInTheDocument();
    expect(screen.queryByText('Available now on this instance')).not.toBeInTheDocument();
    expect(navigateMock).toHaveBeenCalledWith(SELF_HOSTED_PRO_BILLING_PLAN_HREF, {
      replace: true,
      scroll: false,
    });
  });

  it('opens recovery by default when the billing route requests the recovery detail', async () => {
    useLocationMock.mockReturnValue({
      search: '?details=recovery',
      pathname: '/settings/system/billing/plan',
      hash: '',
    });

    renderPanel();

    const recoveryDisclosure = screen
      .getAllByText('Paste or clear a license key')[0]
      ?.closest('details');
    expect(recoveryDisclosure).toHaveAttribute('open');
  });

  it('redirects stale bounded billing usage routes back to the plan surface', async () => {
    mockEntitlements = {
      capabilities: ['relay'],
      limits: [{ key: 'max_monitored_systems', limit: 10, current: 5, state: 'ok' }],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      plan_version: 'legacy_migration_fallback',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };
    useLocationMock.mockReturnValue({
      search: '?details=counting-rules',
      pathname: '/settings/system/billing/usage',
      hash: '',
    });

    renderPanel();

    await waitFor(() => {
      expect(loadLicenseEntitlementsMock).toHaveBeenCalled();
    });

    expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
    expect(screen.queryByText('Monitored Systems')).not.toBeInTheDocument();
    expect(
      document.getElementById(SELF_HOSTED_PRO_BILLING_USAGE_SECTION_ID),
    ).not.toBeInTheDocument();
    expect(document.getElementById(SELF_HOSTED_PRO_BILLING_PLAN_SECTION_ID)).toBeInTheDocument();
    expect(navigateMock).toHaveBeenCalledWith(SELF_HOSTED_PRO_BILLING_PLAN_ROUTE, {
      replace: true,
      scroll: false,
    });
    expect(screen.queryByRole('button', { name: 'Hide counting rules' })).not.toBeInTheDocument();
  });

  it('redirects uncapped self-hosted billing usage routes back to the plan surface', async () => {
    useLocationMock.mockReturnValue({
      search: '?details=counting-rules',
      pathname: '/settings/system/billing/usage',
      hash: '',
    });

    renderPanel();

    await waitFor(() => {
      expect(loadLicenseEntitlementsMock).toHaveBeenCalled();
    });

    expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
    expect(
      document.getElementById(SELF_HOSTED_PRO_BILLING_USAGE_SECTION_ID),
    ).not.toBeInTheDocument();
    expect(document.getElementById(SELF_HOSTED_PRO_BILLING_PLAN_SECTION_ID)).toBeInTheDocument();
    expect(navigateMock).toHaveBeenCalledWith(SELF_HOSTED_PRO_BILLING_PLAN_ROUTE, {
      replace: true,
      scroll: false,
    });
  });

  it('renders the self-hosted plan-selection prompt on the plan compare route', async () => {
    useLocationMock.mockReturnValue({
      search: `?intent=${SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT}`,
      pathname: '/settings/system/billing/plan',
      hash: '',
    });

    renderPanel();

    expect(screen.getAllByText('Select a plan').length).toBeGreaterThan(0);
    expect(screen.getByText(/Community is active on this instance/i)).toBeInTheDocument();
    expect(screen.getAllByText('Watch-only Patrol').length).toBeGreaterThan(0);
    const compareLinks = screen.getAllByRole('link', { name: 'View plans' });
    expect(
      compareLinks.some(
        (link) =>
          link.getAttribute('href') ===
          getSelfHostedPurchaseStartUrl(SELF_HOSTED_PRO_BILLING_PLAN_SELECTION_INTENT),
      ),
    ).toBe(true);
    expect(screen.queryByRole('button', { name: 'Hide counting rules' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'View counting rules' })).not.toBeInTheDocument();
  });

  it('keeps monitored-system counting guidance out of the plan surface', async () => {
    renderPanel();

    expect(screen.queryByRole('button', { name: 'View counting rules' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Hide counting rules' })).not.toBeInTheDocument();
    expect(screen.queryByText('Monitored-system policy')).not.toBeInTheDocument();
  });

  it('does not expose billing usage subtabs for stale legacy capacity on recognized plans', async () => {
    mockEntitlements = {
      capabilities: ['relay'],
      limits: [{ key: 'max_monitored_systems', limit: 10, current: 5, state: 'ok' }],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      plan_version: 'legacy_migration_fallback',
      licensed_email: 'owner@example.com',
      trial_eligible: false,
      runtime: PRO_RUNTIME_IDENTITY,
    };
    useLocationMock.mockReturnValue({
      search: '',
      pathname: '/settings/system/billing/plan',
      hash: '',
    });

    renderPanel();

    await waitFor(() => {
      expect(screen.getByText('Current plan: Pulse Pro')).toBeInTheDocument();
    });

    expect(screen.queryByRole('tab', { name: 'Usage' })).not.toBeInTheDocument();
    expect(screen.queryByText('Monitored-system policy')).not.toBeInTheDocument();
    expect(navigateMock).not.toHaveBeenCalledWith(SELF_HOSTED_PRO_BILLING_USAGE_HREF, {
      replace: false,
      scroll: false,
    });
  });

  it('shows a migration-pending notice and hides the trial CTA', async () => {
    mockEntitlements = {
      capabilities: [],
      limits: [],
      subscription_state: 'expired',
      upgrade_reasons: [],
      tier: 'free',
      trial_eligible: false,
      commercial_migration: {
        source: 'v5_license',
        state: 'pending',
        reason: 'exchange_unavailable',
        recommended_action: 'retry_activation',
      },
    };

    renderPanel();

    expect(screen.getByText('v5 license migration pending')).toBeInTheDocument();
    expect(screen.getByText(/automatic v6 exchange did not complete yet/i)).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /start 14-day pro trial/i }),
    ).not.toBeInTheDocument();
  });

  it('shows reason-specific guidance when migration is rate limited', async () => {
    mockEntitlements = {
      capabilities: [],
      limits: [],
      subscription_state: 'expired',
      upgrade_reasons: [],
      tier: 'free',
      trial_eligible: false,
      commercial_migration: {
        source: 'v5_license',
        state: 'pending',
        reason: 'exchange_rate_limited',
        recommended_action: 'retry_activation',
      },
    };

    renderPanel();

    expect(screen.getByText('v5 license migration pending')).toBeInTheDocument();
    expect(screen.getByText(/rate-limited right now/i)).toBeInTheDocument();
    expect(screen.getByText(/retry from this instance/i)).toBeInTheDocument();
  });

  it('shows reason-specific guidance when the v5 key is unsupported', async () => {
    mockEntitlements = {
      capabilities: [],
      limits: [],
      subscription_state: 'expired',
      upgrade_reasons: [],
      tier: 'free',
      trial_eligible: false,
      commercial_migration: {
        source: 'v5_license',
        state: 'failed',
        reason: 'exchange_unsupported',
        recommended_action: 'enter_supported_v5_key',
      },
    };

    renderPanel();

    expect(screen.getByText('v5 license migration needs attention')).toBeInTheDocument();
    expect(
      screen.getByText(/not a supported v5 pro\/lifetime migration input/i),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/retry with the original v5 pro\/lifetime key from this instance/i),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /start 14-day pro trial/i }),
    ).not.toBeInTheDocument();
  });

  it('shows retrieve-license guidance when a v5 key has been superseded', async () => {
    mockEntitlements = {
      capabilities: [],
      limits: [],
      subscription_state: 'expired',
      upgrade_reasons: [],
      tier: 'free',
      trial_eligible: false,
      commercial_migration: {
        source: 'v5_license',
        state: 'failed',
        reason: 'exchange_stale_key',
        recommended_action: 'retrieve_current_key',
      },
    };

    renderPanel();

    const title = screen.getByText('v5 license migration needs attention');
    expect(title).toBeInTheDocument();
    expect(title.closest('.border-red-300')).not.toBeNull();
    expect(screen.getByText(/superseded by a renewal/i)).toBeInTheDocument();
    expect(screen.getByText(/pulserelay\.pro\/retrieve-license/i)).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /start 14-day pro trial/i }),
    ).not.toBeInTheDocument();
  });

  it('shows blocked-egress guidance after sustained exchange transport failure', async () => {
    mockEntitlements = {
      capabilities: [],
      limits: [],
      subscription_state: 'expired',
      upgrade_reasons: [],
      tier: 'free',
      trial_eligible: false,
      commercial_migration: {
        source: 'v5_license',
        state: 'pending',
        reason: 'exchange_connectivity_required',
        recommended_action: 'allow_license_egress',
        first_failed_at: 1_700_000_000,
      },
    };

    renderPanel();

    const title = screen.getByText('v5 license migration pending');
    expect(title).toBeInTheDocument();
    expect(title.closest('.border-amber-300')).not.toBeNull();
    expect(
      screen.getByText(/paid v6 features require periodic outbound HTTPS/i),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/allow outbound HTTPS to license\.pulserelay\.pro/i),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /start 14-day pro trial/i }),
    ).not.toBeInTheDocument();
  });

  it('routes the terms link through the shipped docs URL', () => {
    render(() => (
      <SelfHostedCommercialRecoverySection
        open
        licenseKey=""
        activating={false}
        clearing={false}
        loading={false}
        hasLicenseDetails={false}
        looksLikeLegacyLicenseKey={false}
        onLicenseKeyInput={vi.fn()}
        onActivate={vi.fn()}
        onClear={vi.fn()}
      />
    ));

    const termsLink = screen.getByRole('link', { name: /terms/i });
    expect(termsLink.getAttribute('href')).toBe(TERMS_DOC_URL);
    expect(termsLink.getAttribute('href')).not.toContain('TERMS.md');
    expect(screen.getByRole('heading', { name: 'Enter a license key' })).toBeInTheDocument();
    const lostKeyLink = screen.getByRole('link', { name: /lost your key\?/i });
    expect(lostKeyLink.getAttribute('href')).toBe('https://pulserelay.pro/retrieve-license');
  });

  it('offers one-click in-place Pro runtime switch and shows progress when a Pro license runs on community runtime', async () => {
    mockEntitlements = {
      capabilities: ['update_alerts', 'sso', 'ai_patrol'],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      plan_version: 'v6',
      licensed_email: 'ops@example.com',
      runtime: {
        build: 'community',
        label: 'Pulse Community runtime',
        download_url: 'https://pulserelay.pro/download.html',
      },
    };
    checkProRuntimeSwitchMock.mockResolvedValueOnce({
      available: true,
      currentVersion: '6.8.0',
      version: '6.8.0',
      installInPlace: true,
    });

    renderPanel();

    const switchButton = await screen.findByRole('button', { name: 'Switch to Pulse Pro' });
    expect(checkProRuntimeSwitchMock).toHaveBeenCalledTimes(1);

    fireEvent.click(switchButton);
    await waitFor(() => {
      expect(applyProRuntimeSwitchMock).toHaveBeenCalledTimes(1);
    });
    expect(await screen.findByText('Extracting Pulse Pro update...')).toBeInTheDocument();
    expect(screen.getByText('45%')).toBeInTheDocument();
  });

  it('surfaces inline error feedback and retry action when in-place Pro runtime switch fails to start', async () => {
    mockEntitlements = {
      capabilities: ['update_alerts', 'sso', 'ai_patrol'],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      plan_version: 'v6',
      licensed_email: 'ops@example.com',
      runtime: {
        build: 'community',
        label: 'Pulse Community runtime',
        download_url: 'https://pulserelay.pro/download.html',
      },
    };
    checkProRuntimeSwitchMock.mockResolvedValueOnce({
      available: true,
      currentVersion: '6.8.0',
      version: '6.8.0',
      installInPlace: true,
    });
    applyProRuntimeSwitchMock.mockRejectedValueOnce(
      new Error('Insufficient disk space on /opt/pulse for update backup'),
    );

    renderPanel();

    const switchButton = await screen.findByRole('button', { name: 'Switch to Pulse Pro' });
    fireEvent.click(switchButton);

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Insufficient disk space on /opt/pulse for update backup',
    );
    expect(screen.getByRole('button', { name: 'Retry switch to Pulse Pro' })).toBeInTheDocument();
  });

  it('points a Pro license on a community container at the switch and orders the Docker steps so the switch holds', async () => {
    mockEntitlements = {
      capabilities: ['update_alerts', 'sso', 'ai_patrol'],
      limits: [],
      subscription_state: 'active',
      upgrade_reasons: [],
      tier: 'pro',
      plan_version: 'v6',
      licensed_email: 'ops@example.com',
      runtime: {
        build: 'community',
        label: 'Pulse Community runtime',
        download_url: 'https://pulserelay.pro/download.html',
      },
    };
    const digest = 'sha256:' + '5e'.repeat(32);
    const pinnedRef = `license.pulserelay.pro/pulse-pro@${digest}`;
    checkProRuntimeSwitchMock.mockResolvedValueOnce({
      available: true,
      currentVersion: '6.10.0',
      version: 'v6.10.0',
      installInPlace: false,
      docker: {
        version: 'v6.10.0',
        image: 'license.pulserelay.pro/pulse-pro',
        imageDigest: digest,
        loginCommand: "docker login 'license.pulserelay.pro' --username 'pulse-pro'",
        composePullCommand: `PULSE_IMAGE='${pinnedRef}' docker compose pull`,
        composeUpCommand: `PULSE_IMAGE='${pinnedRef}' docker compose up -d`,
      },
    });

    renderPanel();

    const card = await screen.findByTestId('pro-runtime-switch-card');
    await waitFor(() => {
      expect(card).toHaveTextContent('Switch this container to Pulse Pro');
    });

    // The plan text sends the user to the card below, not to the download page.
    expect(
      screen.getByText(
        /this install is running the community runtime\. Switch it to Pulse Pro below/,
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Open Pulse Pro downloads with your activation key/)).toBeNull();

    // Sign-in comes before the pull, because a community container has never
    // signed in to the registry. The image is saved in .env before the pull,
    // because the broker's commands set PULSE_IMAGE for one command only.
    const text = card.textContent ?? '';
    const positions = [
      "docker login license.pulserelay.pro --username 'pulse-pro'",
      `PULSE_IMAGE=${pinnedRef}`,
      `PULSE_IMAGE='${pinnedRef}' docker compose pull`,
      `PULSE_IMAGE='${pinnedRef}' docker compose up -d`,
    ].map((command) => text.indexOf(command));
    expect(positions.every((position) => position >= 0)).toBe(true);
    expect([...positions].sort((a, b) => a - b)).toEqual(positions);
    expect(card).toHaveTextContent('puts this container back on the community image');
    expect(card).not.toHaveTextContent('If the pull is denied');
  });
});
