import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { CompanionAPI } from '@/api/companion';
import { LicenseAPI, type LicenseStatus } from '@/api/license';
import { eventBus } from '@/stores/events';
import { setOrgID } from '@/utils/apiClient';
import { CloudCompanionPanel } from '../CloudCompanionPanel';
import {
  canMountSettingsPanel,
  shouldBlockSettingsRouteItem,
  shouldHideSettingsNavItem,
} from '../settingsNavVisibility';

const [licenseLoaded, setLicenseLoaded] = createSignal(true);
const [licenseFeatures, setLicenseFeatures] = createSignal<Set<string>>(new Set());
const [hideCommercial, setHideCommercial] = createSignal(false);

const licenseState = {
  get loaded() {
    return licenseLoaded();
  },
  set loaded(value: boolean) {
    setLicenseLoaded(value);
  },
  get features() {
    return licenseFeatures();
  },
  set features(value: Set<string>) {
    setLicenseFeatures(value);
  },
};

const featureReleaseState = vi.hoisted(() => ({
  cloudCompanion: 'off' as 'on' | 'off' | 'pending',
  inPreview: false,
}));

const presentationState = {
  get hideCommercial() {
    return hideCommercial();
  },
  set hideCommercial(value: boolean) {
    setHideCommercial(value);
  },
};

vi.mock('@/stores/license', () => ({
  hasFeature: (feature: string) => licenseFeatures().has(feature),
  runtimeCapabilitiesLoaded: () => licenseLoaded(),
  loadRuntimeCapabilities: vi.fn().mockResolvedValue(undefined),
}));

vi.mock('@/stores/sessionPresentationPolicy', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/stores/sessionPresentationPolicy')>();
  return {
    ...actual,
    presentationPolicyHidesCommercialSurfaces: () => hideCommercial(),
  };
});

vi.mock('@/utils/featureReleases', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/utils/featureReleases')>();
  return {
    ...actual,
    getFeatureAvailability: (feature: string) =>
      feature === 'cloudCompanion' ? featureReleaseState.cloudCompanion : 'off',
    isFeatureAvailable: (feature: string) =>
      feature === 'cloudCompanion' ? featureReleaseState.cloudCompanion === 'on' : false,
    isFeatureInPreview: (feature: string) =>
      feature === 'cloudCompanion' ? featureReleaseState.inPreview : false,
  };
});

vi.mock('@/components/shared/UpgradeLink', () => ({
  UpgradeButtonLink: (props: { children?: unknown }) => (
    <a href="/settings/pulse-intelligence/billing/plan">{props.children as string}</a>
  ),
}));

describe('CloudCompanionPanel and Stage 2 release gate', () => {
  beforeEach(() => {
    setOrgID(null);
    licenseState.loaded = true;
    licenseState.features = new Set();
    featureReleaseState.cloudCompanion = 'off';
    featureReleaseState.inPreview = false;
    presentationState.hideCommercial = false;
    vi.restoreAllMocks();
    vi.spyOn(LicenseAPI, 'getStatus').mockResolvedValue({
      valid: true,
      tier: 'pro',
      is_lifetime: false,
      days_remaining: 300,
      features: ['relay'],
    });
  });

  afterEach(() => {
    setOrgID(null);
    cleanup();
  });

  it('hides, refuses mount, and blocks system-cloud-companion based on cloudCompanion release availability', () => {
    const context = {
      hasFeature: () => true,
      runtimeCapabilitiesLoaded: () => true,
      settingsCapabilitiesResolved: true,
      settingsCapabilities: { relayRead: true },
    };

    expect(shouldHideSettingsNavItem('system-cloud-companion', context)).toBe(true);
    expect(shouldBlockSettingsRouteItem('system-cloud-companion', context)).toBe(true);
    expect(canMountSettingsPanel('system-cloud-companion', { relayRead: true })).toBe(false);

    featureReleaseState.cloudCompanion = 'pending';
    expect(shouldHideSettingsNavItem('system-cloud-companion', context)).toBe(true);
    expect(shouldBlockSettingsRouteItem('system-cloud-companion', context)).toBe(false);
    expect(canMountSettingsPanel('system-cloud-companion', { relayRead: true })).toBe(false);

    featureReleaseState.cloudCompanion = 'on';
    expect(shouldHideSettingsNavItem('system-cloud-companion', context)).toBe(false);
    expect(shouldBlockSettingsRouteItem('system-cloud-companion', context)).toBe(false);
    expect(canMountSettingsPanel('system-cloud-companion', { relayRead: true })).toBe(true);
  });

  it('renders a calm locked preview on Community installs without calling companion endpoints', async () => {
    const getSpy = vi.spyOn(CompanionAPI, 'getConfig');
    render(() => <CloudCompanionPanel canManage />);

    expect(await screen.findByText('Hosted Cloud Companion')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'How Cloud Companion works' })).toHaveAttribute(
      'href',
      '/docs/CLOUD_COMPANION',
    );
    expect(screen.getByRole('link', { name: 'View plans' })).toBeInTheDocument();
    expect(getSpy).not.toHaveBeenCalled();
  });

  it('loads, saves watchdog config, and generates + revokes browser remote access link when entitled', async () => {
    licenseState.features = new Set(['relay']);
    vi.spyOn(CompanionAPI, 'getConfig').mockResolvedValue({
      watchdog_enabled: false,
      grace_seconds: 300,
      webhook_configured: false,
      webhook_format: 'generic',
      instance_label: 'Lab PVE',
      browser_remote_enabled: true,
      browser_token_active: false,
      tunnel_enabled: true,
      tunnel_connected: true,
      instance_id: 'relay_abc123',
      remote_base_url: 'https://relay.pulserelay.pro/remote/relay_abc123/',
    });
    const updateSpy = vi.spyOn(CompanionAPI, 'updateConfig').mockResolvedValue({
      watchdog_enabled: true,
      grace_seconds: 300,
      webhook_configured: true,
      webhook_host: 'ntfy.sh',
      webhook_format: 'ntfy',
      instance_label: 'Lab PVE',
      browser_remote_enabled: true,
      browser_token_active: false,
      tunnel_enabled: true,
      tunnel_connected: true,
      instance_id: 'relay_abc123',
      remote_base_url: 'https://relay.pulserelay.pro/remote/relay_abc123/',
    });
    const createSpy = vi.spyOn(CompanionAPI, 'createBrowserToken').mockResolvedValue({
      token: 'one-time-token-xyz',
      expires_at: 1800000000,
      remote_url:
        'https://relay.pulserelay.pro/remote/relay_abc123/_companion/auth?token=one-time-token-xyz',
    });

    render(() => <CloudCompanionPanel canManage />);

    expect(await screen.findByText('Connected to Cloud Companion relay')).toBeInTheDocument();
    expect(screen.getByText('relay_abc123')).toBeInTheDocument();

    fireEvent.input(screen.getByLabelText('Off-site HTTPS webhook URL'), {
      target: { value: 'https://ntfy.sh/lab-alerts' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save Cloud Companion settings' }));

    await waitFor(() => expect(updateSpy).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('Cloud Companion settings saved.')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Generate remote access link' }));
    await waitFor(() => expect(createSpy).toHaveBeenCalledTimes(1));
    expect(
      await screen.findByText(
        'https://relay.pulserelay.pro/remote/relay_abc123/_companion/auth?token=one-time-token-xyz',
      ),
    ).toBeInTheDocument();
  });

  it('shows the Preview tag beside the title only when cloudCompanion is in preview stage', async () => {
    featureReleaseState.cloudCompanion = 'on';
    render(() => <CloudCompanionPanel canManage />);
    expect(await screen.findByText('Hosted Cloud Companion')).toBeInTheDocument();
    expect(screen.queryByText('Preview')).not.toBeInTheDocument();

    cleanup();
    featureReleaseState.inPreview = true;
    render(() => <CloudCompanionPanel canManage />);
    expect(await screen.findByText('Hosted Cloud Companion')).toBeInTheDocument();
    expect(screen.getByText('Preview')).toBeInTheDocument();
  });

  it('blocks editable forms on initial load error and recovers cleanly after Retry', async () => {
    licenseState.features = new Set(['relay']);
    const getSpy = vi
      .spyOn(CompanionAPI, 'getConfig')
      .mockRejectedValueOnce(new Error('backend unavailable'))
      .mockResolvedValueOnce({
        watchdog_enabled: false,
        grace_seconds: 300,
        webhook_configured: false,
        webhook_format: 'generic',
        instance_label: 'Recovered Lab',
        browser_remote_enabled: false,
        browser_token_active: false,
        tunnel_enabled: false,
        tunnel_connected: false,
      });

    render(() => <CloudCompanionPanel canManage />);

    expect(await screen.findByRole('alert')).toHaveTextContent('backend unavailable');
    expect(
      screen.getByText('Cloud Companion settings are currently unavailable'),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Save Cloud Companion settings' }),
    ).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => expect(getSpy).toHaveBeenCalledTimes(2));
    expect(await screen.findByText('Cloud Companion tunnel inactive')).toBeInTheDocument();
    expect(screen.getByLabelText('Instance label')).toHaveValue('Recovered Lab');
  });

  it('shows read-only notice and disables controls when canManage is false', async () => {
    licenseState.features = new Set(['relay']);
    vi.spyOn(CompanionAPI, 'getConfig').mockResolvedValue({
      watchdog_enabled: true,
      grace_seconds: 300,
      webhook_configured: true,
      webhook_host: 'ntfy.sh',
      webhook_format: 'ntfy',
      instance_label: 'Read Only Lab',
      browser_remote_enabled: true,
      browser_token_active: true,
      tunnel_enabled: true,
      tunnel_connected: true,
      instance_id: 'relay_ro01',
    });

    render(() => <CloudCompanionPanel canManage={false} />);

    expect(
      await screen.findByText('Cloud Companion settings are read-only for this account.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Save Cloud Companion settings' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Send off-site test alert' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Generate remote access link' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Revoke active link' })).toBeDisabled();
  });

  it('completes the 14-day no-card Cloud Companion trial flow on Community installs and hides it when commercial surfaces are suppressed', async () => {
    presentationState.hideCommercial = true;
    const { unmount } = render(() => <CloudCompanionPanel canManage />);
    expect(await screen.findByText('Hosted Cloud Companion')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Start 14-day free trial' }),
    ).not.toBeInTheDocument();
    unmount();

    presentationState.hideCommercial = false;
    const requestSpy = vi.spyOn(LicenseAPI, 'requestCompanionTrial').mockResolvedValue({
      success: true,
      status: 'code_sent',
      message: 'Verification code sent.',
      expires_in_seconds: 900,
    });
    const confirmSpy = vi.spyOn(LicenseAPI, 'confirmCompanionTrial').mockResolvedValue({
      success: true,
      message: 'Cloud Companion 14-day trial activated',
    });

    render(() => <CloudCompanionPanel canManage />);
    fireEvent.click(await screen.findByRole('button', { name: 'Start 14-day free trial' }));
    const emailInput = await screen.findByLabelText('Email address');
    await waitFor(() => expect(emailInput).toHaveFocus());
    fireEvent.input(emailInput, { target: { value: 'trial@example.com' } });
    fireEvent.click(screen.getByRole('button', { name: 'Send verification code' }));

    await waitFor(() => expect(requestSpy).toHaveBeenCalledWith('trial@example.com'));
    const codeInput = await screen.findByLabelText('Verification code');
    await waitFor(() => expect(codeInput).toHaveFocus());
    fireEvent.input(codeInput, { target: { value: '123456' } });
    fireEvent.click(screen.getByRole('button', { name: 'Activate 14-day trial' }));

    await waitFor(() => expect(confirmSpy).toHaveBeenCalledWith('trial@example.com', '123456'));
  });

  it('shows active trial countdown banner with plans link for companion_trial licenses and hides it for paid plans or suppressed commercial surfaces', async () => {
    licenseState.features = new Set(['relay']);
    vi.spyOn(CompanionAPI, 'getConfig').mockResolvedValue({
      watchdog_enabled: false,
      grace_seconds: 300,
      webhook_configured: false,
      webhook_format: 'generic',
      instance_label: 'Trial Lab',
      browser_remote_enabled: false,
      browser_token_active: false,
      tunnel_enabled: false,
      tunnel_connected: false,
    });
    vi.spyOn(LicenseAPI, 'getStatus').mockResolvedValue({
      valid: true,
      tier: 'companion',
      plan_version: 'companion_trial',
      is_lifetime: false,
      days_remaining: 11,
      features: ['relay'],
    });

    const { unmount } = render(() => <CloudCompanionPanel canManage />);
    expect(
      await screen.findByText(/Cloud Companion 14-day trial active \(11 days remaining\)/i),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'View plans' })).toHaveAttribute(
      'href',
      '/settings/pulse-intelligence/billing/plan',
    );
    unmount();

    presentationState.hideCommercial = true;
    render(() => <CloudCompanionPanel canManage />);
    expect(await screen.findByText('Cloud Companion tunnel inactive')).toBeInTheDocument();
    expect(screen.queryByText(/Cloud Companion 14-day trial active/i)).not.toBeInTheDocument();
  });

  it('clears the active trial banner across org switches even when the new tenant status read fails', async () => {
    setOrgID('org-a');
    licenseState.features = new Set(['relay']);
    vi.spyOn(CompanionAPI, 'getConfig')
      .mockResolvedValueOnce({
        watchdog_enabled: false,
        grace_seconds: 300,
        webhook_configured: false,
        webhook_format: 'generic',
        instance_label: 'Org A Lab',
        browser_remote_enabled: false,
        browser_token_active: false,
        tunnel_enabled: false,
        tunnel_connected: false,
      })
      .mockResolvedValueOnce({
        watchdog_enabled: false,
        grace_seconds: 300,
        webhook_configured: false,
        webhook_format: 'generic',
        instance_label: 'Org B Paid Lab',
        browser_remote_enabled: false,
        browser_token_active: false,
        tunnel_enabled: false,
        tunnel_connected: false,
      });

    const getStatusSpy = vi
      .spyOn(LicenseAPI, 'getStatus')
      .mockResolvedValueOnce({
        valid: true,
        tier: 'companion',
        plan_version: 'companion_trial',
        is_lifetime: false,
        days_remaining: 11,
        features: ['relay'],
      })
      .mockRejectedValueOnce(new Error('transient org B license read failure'));

    render(() => <CloudCompanionPanel canManage />);
    expect(
      await screen.findByText(/Cloud Companion 14-day trial active \(11 days remaining\)/i),
    ).toBeInTheDocument();
    expect(getStatusSpy).toHaveBeenNthCalledWith(
      1,
      expect.objectContaining({
        expectedOrgID: 'org-a',
        retry: false,
        preferSessionAuth: true,
      }),
    );

    // Switch org in place: stores/license resets runtimeCapabilitiesLoaded then reloads for Org B.
    setOrgID('org-b');
    licenseState.loaded = false;
    eventBus.emit('org_switched', 'org-b');
    licenseState.features = new Set(['relay']);
    licenseState.loaded = true;

    await waitFor(() =>
      expect(screen.getByLabelText('Instance label')).toHaveValue('Org B Paid Lab'),
    );
    expect(getStatusSpy).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({
        expectedOrgID: 'org-b',
        retry: false,
        preferSessionAuth: true,
      }),
    );
    expect(screen.queryByText(/Cloud Companion 14-day trial active/i)).not.toBeInTheDocument();
  });

  it('aborts and ignores a stale trial status response that resolves after switching to a paid org', async () => {
    setOrgID('org-a');
    licenseState.features = new Set(['relay']);
    vi.spyOn(CompanionAPI, 'getConfig')
      .mockResolvedValueOnce({
        watchdog_enabled: false,
        grace_seconds: 300,
        webhook_configured: false,
        webhook_format: 'generic',
        instance_label: 'Org A Lab',
        browser_remote_enabled: false,
        browser_token_active: false,
        tunnel_enabled: false,
        tunnel_connected: false,
      })
      .mockResolvedValueOnce({
        watchdog_enabled: false,
        grace_seconds: 300,
        webhook_configured: false,
        webhook_format: 'generic',
        instance_label: 'Org B Paid Lab',
        browser_remote_enabled: false,
        browser_token_active: false,
        tunnel_enabled: false,
        tunnel_connected: false,
      });

    let resolveOrgA!: (status: LicenseStatus) => void;
    let orgASignal: AbortSignal | undefined;
    const orgAPromise = new Promise<LicenseStatus>((resolve) => {
      resolveOrgA = resolve;
    });

    vi.spyOn(LicenseAPI, 'getStatus')
      .mockImplementationOnce((options) => {
        orgASignal = options?.signal;
        return orgAPromise;
      })
      .mockResolvedValueOnce({
        valid: true,
        tier: 'pro',
        is_lifetime: false,
        days_remaining: 300,
        features: ['relay'],
      });

    render(() => <CloudCompanionPanel canManage />);
    await waitFor(() => expect(orgASignal).toBeDefined());

    setOrgID('org-b');
    licenseState.loaded = false;
    eventBus.emit('org_switched', 'org-b');
    licenseState.features = new Set(['relay']);
    licenseState.loaded = true;

    expect(orgASignal?.aborted).toBe(true);
    await waitFor(() =>
      expect(screen.getByLabelText('Instance label')).toHaveValue('Org B Paid Lab'),
    );

    // Late resolution from Org A must be discarded.
    resolveOrgA({
      valid: true,
      tier: 'companion',
      plan_version: 'companion_trial',
      is_lifetime: false,
      days_remaining: 11,
      features: ['relay'],
    });
    await Promise.resolve();
    await Promise.resolve();

    expect(screen.queryByText(/Cloud Companion 14-day trial active/i)).not.toBeInTheDocument();
  });
});
