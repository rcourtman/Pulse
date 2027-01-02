import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { observeServerClockSample, resetServerClockOffset } from '@/utils/relativeTimeClock';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';

import { resetAIRuntimeState } from '@/stores/aiRuntimeState';
import type { AISettings as AISettingsType } from '@/types/ai';
import { AISettings, AIPatrolSettings } from '../AISettings';
import { hasUnsavedSettingsPanelDraft } from '../settingsUnsavedChanges';

const getSettingsMock = vi.fn();
const updateSettingsMock = vi.fn();
const getModelsMock = vi.fn();
const testProviderMock = vi.fn();
const testConnectionMock = vi.fn();
const runPatrolModelReadinessMock = vi.fn();
const getPatrolStatusMock = vi.fn();
const getPatrolCostPreviewMock = vi.fn();
const getPatrolModelGuidanceMock = vi.fn();
const fetchAgentCapabilitiesManifestMock = vi.fn();
const notificationSuccessMock = vi.fn();
const notificationErrorMock = vi.fn();
const notificationInfoMock = vi.fn();
const notificationWarningMock = vi.fn();
const loggerDebugMock = vi.fn();
const loggerErrorMock = vi.fn();
const hasFeatureMock = vi.fn();
const loadLicenseStatusMock = vi.fn();
const loadCommercialPostureMock = vi.fn();
const commercialPostureMock = vi.fn();
const entitlementsMock = vi.fn();
const presentationPolicyHidesUpgradePromptsMock = vi.fn();
const presentationPolicyHidesCommercialSurfacesMock = vi.fn();
const getRuntimeCapabilityBlockMock = vi.fn();
const refreshAIAvailabilityMock = vi.fn();

vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: { rounds: () => null, use: () => undefined },
}));

vi.mock('@/stores/aiAvailability', () => ({
  aiAvailabilityStore: {
    enabled: true,
    setEnabled: vi.fn(),
    refreshEnabledFromServer: (...args: unknown[]) => refreshAIAvailabilityMock(...args),
  },
}));

vi.mock('@/api/ai', () => ({
  AIAPI: {
    getSettings: (...args: unknown[]) => getSettingsMock(...args),
    updateSettings: (...args: unknown[]) => updateSettingsMock(...args),
    getModels: (...args: unknown[]) => getModelsMock(...args),
    testProvider: (...args: unknown[]) => testProviderMock(...args),
    testConnection: (...args: unknown[]) => testConnectionMock(...args),
  },
}));

vi.mock('@/api/patrol', () => ({
  getPatrolStatus: (...args: unknown[]) => getPatrolStatusMock(...args),
  runPatrolModelReadiness: (...args: unknown[]) => runPatrolModelReadinessMock(...args),
}));

vi.mock('@/api/aiPatrolCost', () => ({
  getPatrolCostPreview: (...args: unknown[]) => getPatrolCostPreviewMock(...args),
  getPatrolModelGuidance: (...args: unknown[]) => getPatrolModelGuidanceMock(...args),
}));

vi.mock('@/api/agentCapabilities', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/agentCapabilities')>();
  return {
    ...actual,
    fetchAgentCapabilitiesManifest: (...args: unknown[]) =>
      fetchAgentCapabilitiesManifestMock(...args),
  };
});

vi.mock('@/stores/notifications', () => ({
  notificationStore: {
    success: (...args: unknown[]) => notificationSuccessMock(...args),
    error: (...args: unknown[]) => notificationErrorMock(...args),
    info: (...args: unknown[]) => notificationInfoMock(...args),
    warning: (...args: unknown[]) => notificationWarningMock(...args),
  },
}));

vi.mock('@/utils/logger', () => ({
  logger: {
    debug: (...args: unknown[]) => loggerDebugMock(...args),
    error: (...args: unknown[]) => loggerErrorMock(...args),
  },
}));

vi.mock('@/stores/license', () => ({
  hasFeature: (...args: unknown[]) => hasFeatureMock(...args),
  getRuntimeCapabilityBlock: (...args: unknown[]) => getRuntimeCapabilityBlockMock(...args),
  loadRuntimeCapabilities: (...args: unknown[]) => loadLicenseStatusMock(...args),
  runtimeCapabilities: () => ({ capabilities: [], runtime: undefined }),
}));

vi.mock('@/stores/licenseCommercial', () => ({
  canOfferCommercialTrial: () => commercialPostureMock()?.trial_eligible !== false,
  commercialPosture: (...args: unknown[]) => commercialPostureMock(...args),
  entitlements: (...args: unknown[]) => entitlementsMock(...args),
  getUpgradeActionDestination: () => ({ href: 'https://example.com/upgrade', external: true }),
  loadCommercialPosture: (...args: unknown[]) => loadCommercialPostureMock(...args),
  loadRuntimeCapabilities: (...args: unknown[]) => loadLicenseStatusMock(...args),
}));

vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyHidesCommercialSurfaces: () => presentationPolicyHidesCommercialSurfacesMock(),
  presentationPolicyHidesUpgradePrompts: () => presentationPolicyHidesUpgradePromptsMock(),
}));

const baseSettings = (): AISettingsType => ({
  enabled: false,
  model: '',
  configured: false,
  custom_context: '',
  auth_method: 'api_key',
  oauth_connected: false,
  anthropic_configured: false,
  openai_configured: false,
  openrouter_configured: false,
  deepseek_configured: false,
  gemini_configured: false,
  ollama_configured: false,
  ollama_base_url: 'http://localhost:11434',
  ollama_keep_alive: '',
  configured_providers: [],
});

type AISettingsTestPage = 'provider' | 'patrol';

const getTestComponent = (page: AISettingsTestPage) => {
  switch (page) {
    case 'patrol':
      return AIPatrolSettings;
    default:
      return AISettings;
  }
};

const renderComponent = (page: AISettingsTestPage = 'provider') => {
  const Component = getTestComponent(page);
  return render(() => (
    <Router>
      <Route path="/" component={() => <Component />} />
    </Router>
  ));
};

const resetAllMocks = () => {
  refreshAIAvailabilityMock.mockReset();
  getSettingsMock.mockReset();
  updateSettingsMock.mockReset();
  getModelsMock.mockReset();
  testProviderMock.mockReset();
  testConnectionMock.mockReset();
  runPatrolModelReadinessMock.mockReset();
  getPatrolStatusMock.mockReset().mockResolvedValue({});
  getPatrolCostPreviewMock.mockReset();
  getPatrolModelGuidanceMock.mockReset();
  fetchAgentCapabilitiesManifestMock.mockReset();
  notificationSuccessMock.mockReset();
  notificationErrorMock.mockReset();
  notificationInfoMock.mockReset();
  notificationWarningMock.mockReset();
  loggerDebugMock.mockReset();
  loggerErrorMock.mockReset();
  hasFeatureMock.mockReset();
  loadLicenseStatusMock.mockReset();
  loadCommercialPostureMock.mockReset();
  commercialPostureMock.mockReset();
  entitlementsMock.mockReset();
  presentationPolicyHidesUpgradePromptsMock.mockReset();
  presentationPolicyHidesCommercialSurfacesMock.mockReset();
  getRuntimeCapabilityBlockMock.mockReset();
};

const setupDefaultMocks = () => {
  hasFeatureMock.mockReturnValue(true);
  loadCommercialPostureMock.mockResolvedValue(undefined);
  commercialPostureMock.mockReturnValue({ trial_eligible: true });
  entitlementsMock.mockReturnValue({ trial_eligible: true });
  getSettingsMock.mockResolvedValue(baseSettings());
  getModelsMock.mockResolvedValue({ models: [] });
  getPatrolCostPreviewMock.mockResolvedValue(null);
  getPatrolModelGuidanceMock.mockResolvedValue({ rules: [] });
  testConnectionMock.mockResolvedValue({ success: true, message: 'ok' });
  testProviderMock.mockResolvedValue({
    success: true,
    message: 'OpenRouter reachable',
    provider: 'openrouter',
  });
  fetchAgentCapabilitiesManifestMock.mockResolvedValue(null);
  presentationPolicyHidesUpgradePromptsMock.mockReturnValue(false);
  presentationPolicyHidesCommercialSurfacesMock.mockReturnValue(false);
  getRuntimeCapabilityBlockMock.mockReturnValue(undefined);
};

describe('AISettings model loading error states', () => {
  beforeEach(() => {
    resetAIRuntimeState();
    resetAllMocks();
    setupDefaultMocks();
  });

  afterEach(() => {
    cleanup();
  });

  it('keeps Provider & Models focused on provider setup and runtime cost controls', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
    });

    renderComponent();

    expect(await screen.findByText('Provider Configuration')).toBeInTheDocument();
    expect(screen.getByText('30-day Budget')).toBeInTheDocument();
    expect(screen.getByText('30-day Budget').parentElement).toHaveClass('flex-wrap');
    expect(screen.getByLabelText('30-day Budget')).toHaveAccessibleDescription(
      /Pauses AI calls when Pulse’s 30-day estimate reaches this limit\. Set your provider’s cap too\./,
    );
    expect(screen.getByText('No cap')).toBeInTheDocument();
    expect(screen.queryByText(/usage alerts/i)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Enable Pulse Intelligence' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Test Connection/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Save provider settings/i })).toBeInTheDocument();
    expect(screen.queryByText('Assistant chat actions')).not.toBeInTheDocument();
    expect(screen.queryByText('External agents')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Service Context/i })).not.toBeInTheDocument();
    expect(screen.queryByText('Patrol mode')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Open Patrol/i })).not.toBeInTheDocument();
    expect(screen.queryByText(/Set how much Patrol can do/i)).not.toBeInTheDocument();
  });

  it('keeps model identifiers and provider secrets out of login credential autofill', async () => {
    renderComponent();

    const modelInput = await screen.findByLabelText('Default model identifier');
    expect(modelInput).toHaveAttribute('autocomplete', 'off');
    expect(modelInput.closest('form')).toHaveAttribute('autocomplete', 'off');

    expect(await screen.findByLabelText('Anthropic API key')).toHaveAttribute(
      'autocomplete',
      'new-password',
    );
  });

  it('shows Patrol scheduling and readiness without rendering the operator loop', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      patrol_interval_minutes: 180,
      alert_triggered_analysis: true,
      patrol_alert_triggers_enabled: true,
      patrol_anomaly_triggers_enabled: false,
      patrol_alert_trigger_min_severity: 'warning',
    });

    renderComponent('patrol');

    expect(await screen.findByText('Patrol mode')).toBeInTheDocument();
    expect(screen.getByLabelText('How often')).toHaveValue('180');
    expect(screen.getByLabelText('Look when an alert starts or clears')).toBeInTheDocument();
    expect(screen.getByLabelText('Look when something behaves unlike before')).toBeInTheDocument();
    expect(screen.getByLabelText('Enable container update risk analysis')).toBeInTheDocument();
    expect(screen.getByLabelText('Look right away for')).toHaveValue('warning');
    expect(screen.getByText('AI model')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Open Patrol/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Save Patrol settings/i })).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Enable Pulse Intelligence' }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Test Connection/i })).not.toBeInTheDocument();
    expect(screen.queryByText('Provider Configuration')).not.toBeInTheDocument();
    expect(screen.queryByText('External agents')).not.toBeInTheDocument();
  });

  it('describes Watch only for plan-locked installs instead of telling the user to choose a mode', async () => {
    hasFeatureMock.mockImplementation((feature: string) => feature !== 'ai_autofix');
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      patrol_interval_minutes: 180,
    });

    renderComponent('patrol');

    expect(await screen.findByText('Patrol mode')).toBeInTheDocument();
    expect(screen.getByText(/Patrol's AI runs in Watch only here/i)).toBeInTheDocument();
    expect(screen.queryByText(/Choose a Patrol mode on the Patrol page/i)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /Open Patrol/i })).toBeInTheDocument();
  });

  describe('container update risk lock', () => {
    const lockedPatrolSettings = () => ({
      ...baseSettings(),
      enabled: true,
      configured: true,
      // The backend masks this to false when the install lacks ai_alerts.
      alert_triggered_analysis: false,
    });
    const containerRiskToggle = () =>
      screen.getByLabelText('Enable container update risk analysis');
    const lockExplanation = () => {
      const describedBy = containerRiskToggle().getAttribute('aria-describedby');
      expect(describedBy).toBeTruthy();
      return document.getElementById(describedBy!)!;
    };

    it('links a plan lock to Plans & Billing on a free install', async () => {
      hasFeatureMock.mockImplementation((feature: string) => feature !== 'ai_alerts');
      // Free installs hide proactive upgrade prompts, but a lock the operator
      // reads in Settings still says where the plan lives.
      presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);
      getSettingsMock.mockResolvedValue(lockedPatrolSettings());

      renderComponent('patrol');

      await screen.findByLabelText('Enable container update risk analysis');
      expect(containerRiskToggle()).toBeDisabled();
      expect(lockExplanation()).toHaveTextContent(
        "Higher license plan required. This install's plan does not include container update risk.",
      );
      const link = within(lockExplanation()).getByRole('link', { name: 'Plans & Billing' });
      expect(link).toHaveAttribute('href', 'https://example.com/upgrade');
    });

    it('links Plans & Billing when upgrade prompts are allowed', async () => {
      hasFeatureMock.mockImplementation((feature: string) => feature !== 'ai_alerts');
      getSettingsMock.mockResolvedValue(lockedPatrolSettings());

      renderComponent('patrol');

      await screen.findByLabelText('Enable container update risk analysis');
      expect(containerRiskToggle()).toBeDisabled();
      const link = within(lockExplanation()).getByRole('link', { name: 'Plans & Billing' });
      expect(link).toHaveAttribute('href', 'https://example.com/upgrade');
    });

    it('drops plan and Pro wording when commercial surfaces are hidden', async () => {
      hasFeatureMock.mockImplementation((feature: string) => feature !== 'ai_alerts');
      presentationPolicyHidesCommercialSurfacesMock.mockReturnValue(true);
      presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);
      getSettingsMock.mockResolvedValue(lockedPatrolSettings());

      renderComponent('patrol');

      await screen.findByLabelText('Enable container update risk analysis');
      expect(containerRiskToggle()).toBeDisabled();
      expect(lockExplanation()).toHaveTextContent(
        'Not available. This install does not include container update risk.',
      );
      expect(lockExplanation().textContent).not.toMatch(/plan|Pro\b/i);
      expect(within(lockExplanation()).queryByRole('link')).toBeNull();
    });

    it('points a licensed community runtime at the Pro runtime download', async () => {
      hasFeatureMock.mockImplementation((feature: string) => feature !== 'ai_alerts');
      getRuntimeCapabilityBlockMock.mockImplementation((feature: string) =>
        feature === 'ai_alerts'
          ? {
              key: 'ai_alerts',
              reason: 'paid_runtime_required',
              action_url: 'https://pulserelay.pro/download.html',
            }
          : undefined,
      );
      getSettingsMock.mockResolvedValue(lockedPatrolSettings());

      renderComponent('patrol');

      await screen.findByLabelText('Enable container update risk analysis');
      expect(lockExplanation()).toHaveTextContent(
        'Pulse Pro runtime required. Your license is active, but this install is running this runtime. Switch it to Pulse Pro to use container update risk.',
      );
      expect(
        within(lockExplanation()).getByRole('link', { name: 'Switch to Pulse Pro' }),
      ).toHaveAttribute('href', '/settings/pulse-intelligence/billing/plan');
    });

    it('keeps Pro runtime wording out when commercial surfaces are hidden', async () => {
      hasFeatureMock.mockImplementation((feature: string) => feature !== 'ai_alerts');
      presentationPolicyHidesCommercialSurfacesMock.mockReturnValue(true);
      presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);
      getRuntimeCapabilityBlockMock.mockImplementation((feature: string) =>
        feature === 'ai_alerts'
          ? {
              key: 'ai_alerts',
              reason: 'paid_runtime_required',
              action_url: 'https://pulserelay.pro/download.html',
            }
          : undefined,
      );
      getSettingsMock.mockResolvedValue(lockedPatrolSettings());

      renderComponent('patrol');

      await screen.findByLabelText('Enable container update risk analysis');
      expect(containerRiskToggle()).toBeDisabled();
      expect(lockExplanation()).toHaveTextContent(
        'Not available. This install does not include container update risk.',
      );
      expect(lockExplanation().textContent).not.toMatch(/\bPro\b|runtime|plan/i);
      expect(within(lockExplanation()).queryByRole('link')).toBeNull();
    });

    it('shows no lock explanation when the install includes the feature', async () => {
      getSettingsMock.mockResolvedValue({
        ...lockedPatrolSettings(),
        alert_triggered_analysis: true,
      });

      renderComponent('patrol');

      await screen.findByLabelText('Enable container update risk analysis');
      expect(containerRiskToggle()).toBeEnabled();
      expect(containerRiskToggle()).not.toHaveAttribute('aria-describedby');
      expect(screen.queryByText(/Higher license plan required/)).toBeNull();
    });
  });

  it('saves Patrol trigger settings from Pulse Intelligence Patrol settings', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      patrol_alert_triggers_enabled: true,
      patrol_anomaly_triggers_enabled: false,
      patrol_alert_trigger_min_severity: 'critical',
      alert_triggered_analysis: true,
    });
    updateSettingsMock.mockImplementation(async (payload: Record<string, unknown>) => ({
      ...baseSettings(),
      enabled: true,
      configured: true,
      ...payload,
    }));

    renderComponent('patrol');

    await screen.findByLabelText('Look when an alert starts or clears');
    fireEvent.change(screen.getByLabelText('Look right away for'), {
      target: { value: 'warning' },
    });
    fireEvent.click(screen.getByLabelText('Look when an alert starts or clears'));
    fireEvent.click(screen.getByLabelText('Look when something behaves unlike before'));
    fireEvent.click(screen.getByLabelText('Enable container update risk analysis'));
    fireEvent.click(screen.getByRole('button', { name: /Save Patrol settings/i }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledWith(
        expect.objectContaining({
          patrol_alert_triggers_enabled: false,
          patrol_anomaly_triggers_enabled: true,
          patrol_alert_trigger_min_severity: 'warning',
          alert_triggered_analysis: false,
        }),
      );
    });
    await waitFor(() => {
      expect(notificationSuccessMock).toHaveBeenCalledWith('Patrol settings saved');
    });
  });

  it('reports an unsaved Patrol edit to the Settings leave guard until it is saved', async () => {
    getSettingsMock.mockResolvedValue({ ...baseSettings(), enabled: true, configured: true });
    updateSettingsMock.mockImplementation(async (payload: Record<string, unknown>) => ({
      ...baseSettings(),
      enabled: true,
      configured: true,
      ...payload,
    }));

    renderComponent('patrol');

    const anomalyTrigger = await screen.findByLabelText(
      'Look when something behaves unlike before',
    );
    expect(hasUnsavedSettingsPanelDraft()).toBe(false);

    fireEvent.click(anomalyTrigger);
    expect(hasUnsavedSettingsPanelDraft()).toBe(true);

    fireEvent.click(screen.getByRole('button', { name: /Save Patrol settings/i }));
    await waitFor(() => expect(hasUnsavedSettingsPanelDraft()).toBe(false));
  });

  it('shows the alert severity selector only while alert triggers are on and writes it on Save', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      patrol_interval_minutes: 180,
      patrol_alert_triggers_enabled: false,
      patrol_alert_trigger_min_severity: 'critical',
    });
    updateSettingsMock.mockImplementation(async (payload: Record<string, unknown>) => ({
      ...baseSettings(),
      enabled: true,
      configured: true,
      ...payload,
    }));

    renderComponent('patrol');

    await waitFor(() => {
      expect(screen.getByLabelText('How often')).toHaveValue('180');
    });
    const alertToggle = screen.getByLabelText('Look when an alert starts or clears');
    expect(alertToggle).toHaveAttribute('aria-pressed', 'false');
    expect(screen.queryByLabelText('Look right away for')).toBeNull();

    fireEvent.click(alertToggle);
    fireEvent.change(screen.getByLabelText('Look right away for'), {
      target: { value: 'warning' },
    });
    fireEvent.click(alertToggle);
    expect(screen.queryByLabelText('Look right away for')).toBeNull();
    fireEvent.click(alertToggle);
    expect(screen.getByLabelText('Look right away for')).toHaveValue('warning');
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(updateSettingsMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: /Save Patrol settings/i }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledTimes(1);
    });
    expect(updateSettingsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        patrol_alert_triggers_enabled: true,
        patrol_alert_trigger_min_severity: 'warning',
      }),
    );
  });

  describe('sustained alert help line', () => {
    const sustainedAlertHelp = /Patrol also looks at warnings that stay active for 10 minutes/;
    const alertTriggerSettings = (minSeverity: 'warning' | 'critical') => ({
      ...baseSettings(),
      enabled: true,
      configured: true,
      patrol_interval_minutes: 180,
      patrol_alert_triggers_enabled: true,
      patrol_alert_trigger_min_severity: minSeverity,
    });

    it('distinguishes immediate critical investigations from the delayed warning exception', async () => {
      getSettingsMock.mockResolvedValue(alertTriggerSettings('critical'));

      renderComponent('patrol');

      const selector = await screen.findByLabelText('Look right away for');
      await waitFor(() => expect(selector).toHaveValue('critical'));
      expect(within(selector).getByRole('option', { name: 'Critical only' })).toHaveValue(
        'critical',
      );
      expect(within(selector).getByRole('option', { name: 'Warning and critical' })).toHaveValue(
        'warning',
      );
      expect(selector).toHaveAccessibleDescription(
        'In Ask first and Autopilot, Patrol also looks at warnings that stay active for 10 minutes, at most 4 an hour.',
      );

      fireEvent.change(selector, { target: { value: 'warning' } });
      expect(screen.queryByText(sustainedAlertHelp)).toBeNull();
      expect(selector).not.toHaveAccessibleDescription();

      fireEvent.change(selector, { target: { value: 'critical' } });
      expect(screen.getByText(sustainedAlertHelp)).toBeInTheDocument();
    });

    it('stays hidden when warnings already wake Patrol as they fire', async () => {
      getSettingsMock.mockResolvedValue(alertTriggerSettings('warning'));

      renderComponent('patrol');

      const selector = await screen.findByLabelText('Look right away for');
      await waitFor(() => expect(selector).toHaveValue('warning'));
      expect(screen.queryByText(sustainedAlertHelp)).toBeNull();
    });

    it('stays hidden on an install that can only run Watch only', async () => {
      hasFeatureMock.mockImplementation((feature: string) => feature !== 'ai_autofix');
      getSettingsMock.mockResolvedValue(alertTriggerSettings('critical'));

      renderComponent('patrol');

      const selector = await screen.findByLabelText('Look right away for');
      await waitFor(() => expect(selector).toHaveValue('critical'));
      expect(screen.getByText(/Patrol's AI runs in Watch only here/i)).toBeInTheDocument();
      expect(screen.queryByText(sustainedAlertHelp)).toBeNull();
    });
  });

  it('keeps an unsaved alert severity edit in the form when the Patrol save is rejected', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      patrol_interval_minutes: 180,
      patrol_alert_triggers_enabled: true,
      patrol_alert_trigger_min_severity: 'critical',
    });
    updateSettingsMock
      .mockRejectedValueOnce(new Error('Settings store unavailable'))
      .mockImplementation(async (payload: Record<string, unknown>) => ({
        ...baseSettings(),
        enabled: true,
        configured: true,
        patrol_interval_minutes: 360,
        patrol_alert_triggers_enabled: true,
        patrol_alert_trigger_min_severity: 'critical',
        ...payload,
      }));

    renderComponent('patrol');

    await waitFor(() => {
      expect(screen.getByLabelText('How often')).toHaveValue('180');
    });
    fireEvent.change(screen.getByLabelText('Look right away for'), {
      target: { value: 'warning' },
    });
    fireEvent.click(screen.getByRole('button', { name: /Save Patrol settings/i }));

    await waitFor(() => {
      expect(notificationErrorMock).toHaveBeenCalledWith(
        expect.stringContaining('Settings store unavailable'),
      );
    });
    expect(notificationSuccessMock).not.toHaveBeenCalled();
    expect(screen.getByLabelText('Look right away for')).toHaveValue('warning');

    fireEvent.click(screen.getByRole('button', { name: /Save Patrol settings/i }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledTimes(2);
    });
    expect(updateSettingsMock).toHaveBeenLastCalledWith(
      expect.objectContaining({ patrol_alert_trigger_min_severity: 'warning' }),
    );
    await waitFor(() => {
      expect(notificationSuccessMock).toHaveBeenCalledWith('Patrol settings saved');
    });
    // The form reloads from the saved response, so an unchanged severity is
    // not sent again.
    expect(screen.getByLabelText('How often')).toHaveValue('360');

    fireEvent.click(screen.getByRole('button', { name: /Save Patrol settings/i }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledTimes(3);
    });
    expect(updateSettingsMock.mock.calls[2][0]).not.toHaveProperty(
      'patrol_alert_trigger_min_severity',
    );
  });

  it('names each Patrol trigger toggle with an accessible name containing its visible label', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      patrol_alert_triggers_enabled: true,
      patrol_finding_notifications_enabled: true,
    });

    renderComponent('patrol');

    await screen.findByLabelText('Look when an alert starts or clears');
    for (const visibleLabel of [
      'An alert starts or clears',
      'Something behaves unlike before',
      'Container update risk',
      'Tell me about new problems',
    ]) {
      const row = screen.getByText(visibleLabel).parentElement?.parentElement;
      expect(row, visibleLabel).toBeTruthy();
      const escaped = visibleLabel.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      expect(
        within(row as HTMLElement).getByRole('button', { name: new RegExp(escaped, 'i') }),
      ).toHaveAttribute('aria-pressed');
    }
  });

  it('shows inline warning when getModels throws a network error', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      anthropic_configured: true,
      configured_providers: ['anthropic'],
    });
    getModelsMock.mockRejectedValue(new Error('Network request failed'));

    renderComponent();

    await waitFor(() => {
      expect(screen.getByText(/Failed to load models: Network request failed/)).toBeInTheDocument();
    });
  });

  it('shows inline warning when API returns an error field', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      anthropic_configured: true,
      configured_providers: ['anthropic'],
    });
    getModelsMock.mockResolvedValue({ models: [], error: 'Invalid API key' });

    renderComponent();

    await waitFor(() => {
      expect(screen.getByText(/Failed to load models: Invalid API key/)).toBeInTheDocument();
    });
  });

  it('clears error and retries when Refresh is clicked', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      anthropic_configured: true,
      configured_providers: ['anthropic'],
    });
    getModelsMock.mockRejectedValueOnce(new Error('Temporary failure'));

    renderComponent();

    await waitFor(() => {
      expect(screen.getByText(/Failed to load models: Temporary failure/)).toBeInTheDocument();
    });

    // Now mock a successful response for retry
    getModelsMock.mockResolvedValueOnce({
      models: [{ id: 'anthropic:claude-sonnet-4-20250514', name: 'Claude Sonnet' }],
    });

    fireEvent.click(screen.getByRole('button', { name: /refresh/i }));

    await waitFor(() => {
      expect(screen.queryByText(/Failed to load models/)).not.toBeInTheDocument();
    });

    // Verify retry actually completed and models loaded
    expect(getModelsMock).toHaveBeenCalledTimes(2);
  });

  it('does not show warning when models load successfully', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      anthropic_configured: true,
      configured_providers: ['anthropic'],
    });
    getModelsMock.mockResolvedValue({
      models: [{ id: 'anthropic:claude-sonnet-4-20250514', name: 'Claude Sonnet' }],
    });

    renderComponent();

    await waitFor(() => {
      expect(getModelsMock).toHaveBeenCalled();
    });

    expect(screen.queryByText(/Failed to load models/)).not.toBeInTheDocument();
  });

  it('clears stale models when API returns error with empty list', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      anthropic_configured: true,
      configured_providers: ['anthropic'],
    });
    // First call succeeds with models, second returns error with empty list
    getModelsMock
      .mockResolvedValueOnce({
        models: [{ id: 'anthropic:claude-sonnet-4-20250514', name: 'Claude Sonnet' }],
      })
      .mockResolvedValueOnce({ models: [], error: 'API key revoked' });

    renderComponent();

    await waitFor(() => {
      expect(getModelsMock).toHaveBeenCalledTimes(1);
      expect(screen.getByTitle('Select shared default model')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /refresh/i })).not.toBeDisabled();
    });

    // Trigger a refresh that returns an error
    fireEvent.click(screen.getByRole('button', { name: /refresh/i }));

    await waitFor(() => {
      expect(getModelsMock).toHaveBeenCalledTimes(2);
      expect(screen.getByText(/Failed to load models: API key revoked/)).toBeInTheDocument();
    });

    // Stale model options should be cleared — fallback text input should be shown instead of select
    expect(
      screen.getByPlaceholderText('Configure a provider below to see available models'),
    ).toBeInTheDocument();
  });

  it('keeps large provider catalogs searchable without dumping older models into settings', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      model: 'openrouter:minimax/minimax-m2.5',
      openrouter_configured: true,
      configured_providers: ['openrouter'],
    });
    getModelsMock.mockResolvedValue({
      models: [
        {
          id: 'openrouter:minimax/minimax-m2.5',
          name: 'MiniMax: MiniMax M2.5',
          notable: true,
        },
        {
          id: 'openrouter:legacy/model-v1',
          name: 'Legacy Model V1',
          notable: false,
        },
        {
          id: 'anthropic:claude-sonnet-4-20250514',
          name: 'Claude Sonnet 4',
          notable: true,
        },
      ],
    });

    renderComponent();

    const pickerButton = await screen.findByTitle('Select shared default model');
    expect(screen.getByText('MiniMax: MiniMax M2.5 via OpenRouter')).toBeInTheDocument();

    fireEvent.click(pickerButton);

    expect(screen.queryByText('Legacy Model V1 via OpenRouter')).not.toBeInTheDocument();
    expect(screen.queryByText('Claude Sonnet 4')).not.toBeInTheDocument();
    expect(screen.getByText('Show 1 older models')).toBeInTheDocument();

    fireEvent.input(screen.getByPlaceholderText('Search configured provider models'), {
      target: { value: 'legacy' },
    });

    expect(screen.getByText('Legacy Model V1 via OpenRouter')).toBeInTheDocument();
  });

  it('shows the OpenRouter route for a gateway-hosted DeepSeek default model', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      model: 'openrouter:deepseek/deepseek-v4-pro',
      openrouter_configured: true,
      deepseek_configured: true,
      configured_providers: ['openrouter', 'deepseek'],
    });
    getModelsMock.mockResolvedValue({
      models: [
        {
          id: 'openrouter:deepseek/deepseek-v4-pro',
          name: 'DeepSeek: DeepSeek V4 Pro',
          provider: 'openrouter',
          notable: true,
        },
        {
          id: 'deepseek:deepseek-v4-pro',
          name: 'DeepSeek: DeepSeek V4 Pro',
          provider: 'deepseek',
          notable: true,
        },
      ],
    });

    renderComponent();

    await waitFor(() => {
      expect(screen.getByTitle('Select shared default model')).toBeInTheDocument();
    });

    expect(screen.getByText('DeepSeek: DeepSeek V4 Pro via OpenRouter')).toBeInTheDocument();
    expect(
      screen.getByText(/Default: DeepSeek: DeepSeek V4 Pro via OpenRouter/),
    ).toBeInTheDocument();
  });
});

describe('saved chat control level compatibility', () => {
  beforeEach(() => {
    resetAllMocks();
    setupDefaultMocks();
  });
  afterEach(() => {
    cleanup();
  });

  // Pulse Mobile's chat still reads the saved control level, so web settings
  // saves must leave it (and the chat model) exactly as stored.
  it.each(['autonomous', 'suggest', 'controlled', 'read_only', 'unknown'])(
    'leaves the saved %s control level alone when provider settings save',
    async (level) => {
      const saved = {
        ...baseSettings(),
        control_level: level,
        patrol_autonomy_level: 'full',
      };
      getSettingsMock.mockResolvedValue(saved);
      updateSettingsMock.mockResolvedValue(saved);
      renderComponent();
      fireEvent.click(await screen.findByRole('button', { name: /Save provider settings/i }));
      await waitFor(() => expect(updateSettingsMock).toHaveBeenCalledTimes(1));
      expect(updateSettingsMock.mock.calls[0][0]).not.toHaveProperty('control_level');
      expect(updateSettingsMock.mock.calls[0][0]).not.toHaveProperty('chat_model');
      expect(updateSettingsMock.mock.calls[0][0]).not.toHaveProperty('patrol_autonomy_level');
    },
  );

  it.each(['provider', 'patrol'] as const)(
    'renders no chat action mode on the %s page',
    async (page) => {
      renderComponent(page);
      await waitFor(() => expect(getSettingsMock).toHaveBeenCalledTimes(1));
      expect(screen.queryByLabelText('Chat action mode')).toBeNull();
      expect(screen.queryByText('Pulse Assistant model')).toBeNull();
    },
  );
});

describe('AISettings load failure error state', () => {
  beforeEach(() => {
    resetAllMocks();
    setupDefaultMocks();
  });

  afterEach(() => {
    cleanup();
  });

  it('shows persistent error banner and hides form when settings fail to load', async () => {
    getSettingsMock.mockRejectedValue(new Error('Network error'));

    renderComponent();

    await waitFor(() => {
      expect(screen.getByText(/Unable to load Provider & Models settings/)).toBeInTheDocument();
    });

    // Retry button should be present
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument();

    // Save button should NOT be present (form is hidden)
    expect(screen.queryByRole('button', { name: /Save .* settings/i })).not.toBeInTheDocument();
  });

  it('clears error and shows form after successful retry', async () => {
    getSettingsMock.mockRejectedValueOnce(new Error('Network error'));

    renderComponent();

    await waitFor(() => {
      expect(screen.getByText(/Unable to load Provider & Models settings/)).toBeInTheDocument();
    });

    // Now mock a successful response for retry
    getSettingsMock.mockResolvedValueOnce({
      ...baseSettings(),
      configured: true,
      anthropic_configured: true,
      configured_providers: ['anthropic'],
    });
    getModelsMock.mockResolvedValueOnce({ models: [] });

    fireEvent.click(screen.getByRole('button', { name: /retry/i }));

    // Wait for the form to fully render after successful retry (not just banner disappearing during loading)
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /Save provider settings/i })).toBeInTheDocument();
    });

    // Error banner should be gone
    expect(screen.queryByText(/Unable to load Provider & Models settings/)).not.toBeInTheDocument();

    // Verify retry actually called getSettings again
    expect(getSettingsMock).toHaveBeenCalledTimes(2);
  });
});

describe('AISettings OpenRouter flow', () => {
  beforeEach(() => {
    resetAllMocks();
    setupDefaultMocks();

    updateSettingsMock.mockImplementation(async (payload: Record<string, unknown>) => {
      if (typeof payload.openrouter_api_key === 'string') {
        return {
          ...baseSettings(),
          model: 'openrouter:openai/gpt-4o-mini',
          configured: true,
          openrouter_configured: true,
          configured_providers: ['openrouter'],
        } satisfies AISettingsType;
      }
      return baseSettings();
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('configures OpenRouter and runs provider test from the OpenRouter panel', async () => {
    renderComponent();

    await waitFor(() => {
      expect(getSettingsMock).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: /openrouter/i }));
    fireEvent.input(await screen.findByPlaceholderText('sk-or-...'), {
      target: { value: 'sk-or-configured' },
    });
    fireEvent.click(screen.getByRole('button', { name: /Save provider settings/i }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledWith(
        expect.objectContaining({
          model: '',
          openrouter_api_key: 'sk-or-configured',
        }),
      );
    });

    const payload = updateSettingsMock.mock.calls[0]?.[0] as Record<string, unknown>;
    expect(payload).toMatchObject({
      model: '',
      openrouter_api_key: 'sk-or-configured',
    });
    expect(payload).not.toMatchObject({
      model: 'openrouter:openai/gpt-4o-mini',
    });

    // Ignore preflight call triggered after save; validate explicit test button action.
    testProviderMock.mockClear();
    fireEvent.click(await screen.findByRole('button', { name: /^Test$/ }));

    await waitFor(() => {
      expect(testProviderMock).toHaveBeenCalledTimes(1);
      expect(testProviderMock).toHaveBeenCalledWith('openrouter', 'openrouter:openai/gpt-4o-mini');
    });
  });

  it('tests the pending model selection instead of the previously saved provider model', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      enabled: true,
      model: 'openrouter:openai/gpt-4o-mini',
      openrouter_configured: true,
      configured_providers: ['openrouter'],
    });
    getModelsMock.mockResolvedValue({ models: [] });

    renderComponent();

    await waitFor(() => {
      expect(testProviderMock).toHaveBeenCalled();
    });

    testProviderMock.mockClear();
    fireEvent.input(screen.getByLabelText('Default model identifier'), {
      target: { value: 'openrouter:anthropic/claude-sonnet-4' },
    });
    fireEvent.click(screen.getByRole('button', { name: /openrouter/i }));
    fireEvent.click(await screen.findByRole('button', { name: /^Test$/ }));

    await waitFor(() => {
      expect(testProviderMock).toHaveBeenCalledTimes(1);
      expect(testProviderMock).toHaveBeenCalledWith(
        'openrouter',
        'openrouter:anthropic/claude-sonnet-4',
      );
    });
  });
});

describe('AISettings Ollama provider options', () => {
  beforeEach(() => {
    resetAllMocks();
    setupDefaultMocks();
  });

  afterEach(() => {
    cleanup();
  });

  it('keeps saved passwords write-only and supports replacement and explicit clearing', async () => {
    const saved = {
      ...baseSettings(),
      configured: true,
      model: 'ollama:llama3',
      ollama_configured: true,
      configured_providers: ['ollama'],
      ollama_username: 'monitor',
      ollama_password_set: true,
    };
    getSettingsMock.mockResolvedValue(saved);
    updateSettingsMock.mockResolvedValue(saved);
    renderComponent();
    fireEvent.click(await screen.findByRole('button', { name: /ollama/i }));
    const password = (await screen.findByLabelText('Ollama Password')) as HTMLInputElement;
    expect(password.type).toBe('password');
    expect(password.value).toBe('');
    expect(screen.getByText('Ollama password is saved.')).toBeInTheDocument();
    fireEvent.input(screen.getByLabelText('Ollama Keep Alive'), { target: { value: '24h' } });
    fireEvent.click(screen.getByRole('button', { name: /Save provider settings/i }));
    await waitFor(() => expect(updateSettingsMock).toHaveBeenCalledTimes(1));
    expect(updateSettingsMock.mock.calls[0][0]).not.toHaveProperty('ollama_password');

    fireEvent.input(password, { target: { value: ' replacement with spaces ' } });
    fireEvent.input(screen.getByLabelText('Ollama Username'), { target: { value: 'new-monitor' } });
    fireEvent.click(screen.getByRole('button', { name: /Save provider settings/i }));
    await waitFor(() => expect(updateSettingsMock).toHaveBeenCalledTimes(2));
    expect(updateSettingsMock.mock.calls[1][0]).toEqual(
      expect.objectContaining({
        ollama_username: 'new-monitor',
        ollama_password: ' replacement with spaces ',
      }),
    );
    await waitFor(() => expect(password.value).toBe(''));

    fireEvent.input(screen.getByLabelText('Ollama Username'), { target: { value: '' } });
    fireEvent.click(screen.getByLabelText('Clear saved Ollama password'));
    fireEvent.click(screen.getByRole('button', { name: /Save provider settings/i }));
    await waitFor(() => expect(updateSettingsMock).toHaveBeenCalledTimes(3));
    expect(updateSettingsMock.mock.calls[2][0]).toEqual(
      expect.objectContaining({
        ollama_username: '',
        clear_ollama_password: true,
      }),
    );
    expect(updateSettingsMock.mock.calls[2][0]).not.toHaveProperty('ollama_password');
  });

  it('saves Ollama keep alive through the provider settings panel', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      model: 'ollama:llama3',
      ollama_configured: true,
      configured_providers: ['ollama'],
      ollama_keep_alive: '30s',
    });
    updateSettingsMock.mockImplementation(async (payload: Record<string, unknown>) => ({
      ...baseSettings(),
      configured: true,
      model: 'ollama:llama3',
      ollama_configured: true,
      configured_providers: ['ollama'],
      ollama_base_url: 'http://localhost:11434',
      ollama_keep_alive: (payload.ollama_keep_alive as string) ?? '30s',
    }));

    renderComponent();

    // Configured providers start collapsed; open the Ollama accordion to edit
    // its advanced options, the same way an operator would.
    fireEvent.click(await screen.findByRole('button', { name: /ollama/i }));
    fireEvent.input(await screen.findByLabelText('Ollama Keep Alive'), {
      target: { value: '24h' },
    });
    fireEvent.click(screen.getByRole('button', { name: /Save provider settings/i }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledWith(
        expect.objectContaining({
          model: 'ollama:llama3',
          ollama_keep_alive: '24h',
        }),
      );
    });
  });

  it('offers the server-authored suggested model as the Ollama pull command', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      model: 'ollama:llama3',
      ollama_configured: true,
      configured_providers: ['ollama'],
      providers: [
        {
          id: 'ollama',
          display_name: 'Ollama',
          description: 'Local models',
          protocol: 'ollama',
          requires_api_key: false,
          user_configurable: true,
          gateway: false,
          configured: true,
          env_vars: [],
          suggested_model: 'served-model:7b',
          suggested_model_note: 'Needs 8 GB of free memory.',
        },
      ],
    });

    renderComponent();
    fireEvent.click(await screen.findByRole('button', { name: /ollama/i }));

    expect(await screen.findByText('ollama pull served-model:7b')).toBeInTheDocument();
    expect(screen.getByText('Needs 8 GB of free memory.')).toBeInTheDocument();
  });

  it('shows no Ollama pull command when the server suggests no model', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      model: 'ollama:llama3',
      ollama_configured: true,
      configured_providers: ['ollama'],
    });

    renderComponent();
    fireEvent.click(await screen.findByRole('button', { name: /ollama/i }));

    await screen.findByLabelText('Ollama Keep Alive');
    expect(screen.queryByText(/ollama pull/)).not.toBeInTheDocument();
  });
});

describe('AISettings OpenAI-compatible provider lifecycle', () => {
  beforeEach(() => {
    resetAllMocks();
    setupDefaultMocks();
  });

  afterEach(() => {
    cleanup();
  });

  it('saves a keyless custom endpoint as provider configuration', async () => {
    updateSettingsMock.mockImplementation(async (payload: Record<string, unknown>) => ({
      ...baseSettings(),
      openai_configured: true,
      configured: false,
      openai_base_url: payload.openai_base_url as string,
      configured_providers: ['openai'],
    }));

    renderComponent();
    fireEvent.click(await screen.findByRole('button', { name: /openai/i }));
    fireEvent.input(await screen.findByLabelText('OpenAI Custom Base URL'), {
      target: { value: 'http://127.0.0.1:8080/v1' },
    });
    fireEvent.click(screen.getByRole('button', { name: /Save provider settings/i }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledWith(
        expect.objectContaining({
          openai_base_url: 'http://127.0.0.1:8080/v1',
        }),
      );
    });
    expect(updateSettingsMock.mock.calls[0]?.[0]).not.toHaveProperty('openai_api_key');
  });

  it('removes endpoint, credentials, and selected models through the lifecycle API', async () => {
    const configured = {
      ...baseSettings(),
      enabled: true,
      configured: true,
      model: 'openai:opaque-local-model',
      chat_model: 'openai:opaque-local-model',
      patrol_model: 'openai:opaque-local-model',
      openai_configured: true,
      openai_base_url: 'http://127.0.0.1:8080/v1',
      configured_providers: ['openai' as const],
    };
    getSettingsMock.mockResolvedValue(configured);
    updateSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: false,
      model: '',
      openai_base_url: '',
    });
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true);

    renderComponent();
    fireEvent.click(await screen.findByRole('button', { name: /openai/i }));
    fireEvent.click(await screen.findByRole('button', { name: 'Remove' }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledWith({
        remove_providers: ['openai'],
      });
    });
    // AI is now off, so Patrol entry points must re-read availability.
    await waitFor(() => expect(refreshAIAvailabilityMock).toHaveBeenCalled());
    expect(confirmSpy).toHaveBeenCalledWith(expect.stringContaining('only configured provider'));
    confirmSpy.mockRestore();
  });
});

describe('AISettings saved values outside the usual choices', () => {
  beforeEach(() => {
    resetAIRuntimeState();
    resetAllMocks();
    setupDefaultMocks();
  });

  afterEach(() => {
    cleanup();
  });

  it('accepts a budget with cents and any whole number of seconds', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      cost_budget_usd_30d: 12.5,
      request_timeout_seconds: 100,
    });
    renderComponent();
    const budget = (await screen.findByLabelText('30-day Budget')) as HTMLInputElement;
    const timeout = screen.getByLabelText('Request Timeout') as HTMLInputElement;
    expect(budget.step).toBe('any');
    expect(timeout.step).toBe('1');

    fireEvent.input(timeout, { target: { value: '' } });
    fireEvent.blur(timeout);
    expect(timeout).toHaveValue(100);
  });

  it('shows a saved schedule that is not one of the usual choices', async () => {
    getSettingsMock.mockResolvedValue({ ...baseSettings(), patrol_interval_minutes: 90 });
    renderComponent('patrol');
    const schedule = (await screen.findByLabelText('How often')) as HTMLSelectElement;
    expect(schedule).toHaveValue('90');
    expect(schedule.selectedOptions[0]).toHaveTextContent('Every 90 minutes');

    fireEvent.change(schedule, { target: { value: '1440' } });
    expect(screen.getByText('Current setting').parentElement).toHaveTextContent('Daily');
    fireEvent.click(screen.getByRole('button', { name: 'Discard changes' }));
    expect(schedule).toHaveValue('90');
  });

  describe('a set time of day', () => {
    const daily = {
      ...baseSettings(),
      patrol_interval_minutes: 1440,
      patrol_time_of_day: '03:00',
      patrol_timezone: 'America/Toronto',
    };
    const saveWith = (settings: Record<string, unknown>) => {
      getSettingsMock.mockResolvedValue(settings);
      updateSettingsMock.mockImplementation(async (payload: Record<string, unknown>) => ({
        ...settings,
        ...payload,
      }));
      renderComponent('patrol');
    };
    const save = async () => {
      fireEvent.click(screen.getByRole('button', { name: /Save Patrol settings/i }));
      await waitFor(() => expect(updateSettingsMock).toHaveBeenCalled());
      return updateSettingsMock.mock.calls[0][0] as Record<string, unknown>;
    };

    it('is offered only for whole days and starts at 03:00 in the browser zone', async () => {
      saveWith({ ...baseSettings(), patrol_interval_minutes: 360 });
      const schedule = await screen.findByLabelText('How often');
      await waitFor(() => expect(schedule).toHaveValue('360'));
      expect(screen.queryByLabelText('Check at a set time')).toBeNull();

      fireEvent.change(schedule, { target: { value: '1440' } });
      expect(screen.queryByLabelText('Time')).toBeNull();
      fireEvent.click(screen.getByLabelText('Check at a set time'));
      expect(screen.getByLabelText('Time')).toHaveValue('03:00');
      fireEvent.change(screen.getByLabelText('Time'), { target: { value: '04:30' } });
      fireEvent.change(screen.getByLabelText('Timezone'), { target: { value: 'Europe/London' } });
      expect(screen.getByText('Current setting').parentElement).toHaveTextContent(
        'Daily at 04:30 (Europe/London)',
      );

      expect(await save()).toMatchObject({
        patrol_interval_minutes: 1440,
        patrol_time_of_day: '04:30',
        patrol_timezone: 'Europe/London',
      });
    });

    it('shows the next check the server reports, until the time is edited', async () => {
      const next = new Date();
      next.setUTCFullYear(next.getUTCFullYear() + 1, 0, 15);
      next.setUTCHours(8, 0, 0, 0);
      getPatrolStatusMock.mockResolvedValue({ next_patrol_at: next.toISOString() });
      saveWith(daily);
      expect(await screen.findByTestId('patrol-next-check')).toHaveTextContent(/15.*0?3:00/);

      fireEvent.change(screen.getByLabelText('Time'), { target: { value: '05:00' } });
      expect(screen.queryByTestId('patrol-next-check')).toBeNull();
    });

    it('is left out of a save that does not change it', async () => {
      saveWith(daily);
      await screen.findByLabelText('Time');
      fireEvent.change(screen.getByLabelText('Look right away for'), {
        target: { value: 'warning' },
      });
      const payload = await save();
      expect(payload).not.toHaveProperty('patrol_time_of_day');
      expect(payload).not.toHaveProperty('patrol_timezone');
    });

    it('is cleared by turning it off or choosing a shorter interval', async () => {
      saveWith(daily);
      await screen.findByLabelText('Time');
      fireEvent.click(screen.getByLabelText('Check at a set time'));
      expect(await save()).toMatchObject({ patrol_time_of_day: '' });
      cleanup();

      updateSettingsMock.mockClear();
      saveWith(daily);
      await screen.findByLabelText('Time');
      fireEvent.change(screen.getByLabelText('How often'), { target: { value: '720' } });
      expect(await save()).toMatchObject({
        patrol_interval_minutes: 720,
        patrol_time_of_day: '',
      });
    });
  });

  it('checks the shared default model when Patrol has none of its own', async () => {
    getSettingsMock.mockResolvedValue({ ...baseSettings(), model: 'ollama:qwen3:8b' });
    runPatrolModelReadinessMock.mockRejectedValue(new Error('offline'));
    renderComponent('patrol');
    fireEvent.click(await screen.findByRole('button', { name: 'Check Patrol model' }));
    expect(runPatrolModelReadinessMock).toHaveBeenCalledWith(
      { model: 'ollama:qwen3:8b' },
      expect.anything(),
    );
  });

  it('keeps other unsaved edits when a provider is removed', async () => {
    const configured = {
      ...baseSettings(),
      enabled: true,
      configured: true,
      openai_configured: true,
      groq_configured: true,
      configured_providers: ['openai' as const, 'groq' as const],
    };
    getSettingsMock.mockResolvedValue(configured);
    updateSettingsMock.mockResolvedValue({
      ...configured,
      openai_configured: false,
      configured_providers: ['groq' as const],
    });
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true);
    renderComponent();

    fireEvent.input(await screen.findByLabelText('30-day Budget'), { target: { value: '25' } });
    fireEvent.click(screen.getByRole('button', { name: /^openai/i }));
    fireEvent.input(screen.getByLabelText('OpenAI API key'), { target: { value: 'sk-new' } });
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }));

    await waitFor(() => expect(notificationSuccessMock).toHaveBeenCalledWith('OpenAI removed'));
    expect(screen.getByLabelText('30-day Budget')).toHaveValue(25);
    expect(screen.getByLabelText('OpenAI API key')).toHaveValue('');
    expect(hasUnsavedSettingsPanelDraft()).toBe(true);
    confirmSpy.mockRestore();
  });
});

describe('AISettings provider save failure context', () => {
  beforeEach(() => {
    resetAllMocks();
    setupDefaultMocks();
  });

  afterEach(() => {
    cleanup();
  });

  it('names the provider and selected model when a settings save fails after preflight', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      enabled: true,
      model: 'openrouter:deepseek/deepseek-r1',
      patrol_model: 'openrouter:deepseek/deepseek-r1',
      openrouter_configured: true,
      deepseek_configured: true,
      configured_providers: ['openrouter', 'deepseek'],
    });
    getModelsMock.mockResolvedValue({
      models: [
        {
          id: 'openrouter:deepseek/deepseek-r1',
          name: 'DeepSeek R1 via OpenRouter',
        },
      ],
    });
    testProviderMock.mockImplementation(async (provider: string) => ({
      success: provider !== 'openrouter',
      message:
        provider === 'openrouter' ? 'Provider authentication issue' : `${provider} reachable`,
      recommendation:
        provider === 'openrouter'
          ? 'Check the API key or provider authentication in Provider & Models settings, then retry.'
          : undefined,
      cause: provider === 'openrouter' ? 'provider_auth' : undefined,
      provider,
    }));
    updateSettingsMock.mockRejectedValue(new Error('Unable to save Provider & Models settings.'));

    renderComponent();

    await waitFor(() => {
      expect(testProviderMock).toHaveBeenCalledWith(
        'openrouter',
        'openrouter:deepseek/deepseek-r1',
      );
    });

    fireEvent.click(screen.getByRole('button', { name: /Save provider settings/i }));

    await waitFor(() => {
      expect(notificationErrorMock).toHaveBeenCalledWith(
        expect.stringContaining('OpenRouter provider'),
      );
    });
    const message = String(notificationErrorMock.mock.calls.at(-1)?.[0] ?? '');
    expect(message).toContain('model openrouter:deepseek/deepseek-r1');
    expect(message).toContain('Provider authentication issue');
    expect(message).toContain('Check the API key or provider authentication');
    expect(message).toContain('Unable to save Provider & Models settings.');
  });

  it('warns with Patrol provider and model when settings save but Patrol is not ready', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      enabled: true,
      model: 'openrouter:deepseek/deepseek-r1',
      patrol_model: 'openrouter:deepseek/deepseek-r1',
      openrouter_configured: true,
      configured_providers: ['openrouter'],
    });
    updateSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      enabled: true,
      model: 'openrouter:deepseek/deepseek-r1',
      patrol_model: 'openrouter:deepseek/deepseek-r1',
      openrouter_configured: true,
      configured_providers: ['openrouter'],
      patrol_readiness: {
        status: 'not_ready',
        ready: false,
        cause: 'model_unsupported_tools',
        summary:
          'The selected Patrol model is a reasoning-only model family that commonly does not emit tool calls.',
        provider: 'openrouter',
        model: 'openrouter:deepseek/deepseek-r1',
        checks: [],
      },
    });

    renderComponent();

    await waitFor(() => {
      expect(screen.getByRole('button', { name: /Save provider settings/i })).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: /Save provider settings/i }));

    await waitFor(() => {
      expect(notificationWarningMock).toHaveBeenCalledWith(
        expect.stringContaining('Provider & Models settings saved, but Patrol is not ready'),
      );
    });
    const message = String(notificationWarningMock.mock.calls.at(-1)?.[0] ?? '');
    expect(message).toContain('Provider: OpenRouter');
    expect(message).toContain('Model: openrouter:deepseek/deepseek-r1');
    expect(message).toContain('reasoning-only model family');
    expect(notificationSuccessMock).not.toHaveBeenCalledWith('Provider & Models settings saved');
  });

  it('does not attach provider context to specific backend validation errors', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      enabled: true,
      model: 'openrouter:deepseek/deepseek-r1',
      openrouter_configured: true,
      configured_providers: ['openrouter'],
    });
    testProviderMock.mockResolvedValue({
      success: false,
      message: 'OpenRouter returned 401 during provider preflight',
      provider: 'openrouter',
    });
    updateSettingsMock.mockRejectedValue(new Error('Patrol interval must be at least 10 minutes'));

    renderComponent();

    await waitFor(() => {
      expect(testProviderMock).toHaveBeenCalledWith(
        'openrouter',
        'openrouter:deepseek/deepseek-r1',
      );
    });

    fireEvent.click(screen.getByRole('button', { name: /Save provider settings/i }));

    await waitFor(() => {
      expect(notificationErrorMock).toHaveBeenCalledWith(
        'Patrol interval must be at least 10 minutes',
      );
    });
    const message = String(notificationErrorMock.mock.calls.at(-1)?.[0] ?? '');
    expect(message).not.toContain('OpenRouter provider');
    expect(message).not.toContain('openrouter:deepseek/deepseek-r1');
  });

  it('renders dimensioned model readiness without certifying higher autonomy', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      model: 'ollama:qwen3:8b',
      patrol_model: 'ollama:qwen3:8b',
      ollama_configured: true,
      configured_providers: ['ollama'],
    });
    runPatrolModelReadinessMock.mockResolvedValue({
      probe_version: 'patrol-readiness/v1',
      success: true,
      status: 'pass',
      provider: 'ollama',
      model: 'qwen3:8b',
      duration_ms: 9_100,
      max_verified_mode: 'monitor',
      summary: 'Verified for Watch only on this install.',
      recommendation: 'Keep higher autonomy disabled until an extended canary passes.',
      dimensions: {
        connectivity: { status: 'pass', summary: 'Connected.' },
        tool_protocol: { status: 'pass', summary: 'Passed.', attempts: 3, passed: 3 },
        context_quality: { status: 'pass', summary: 'Passed.', attempts: 2, passed: 2 },
        latency: { status: 'pass', summary: 'Passed.', warm_p50_ms: 1_000 },
      },
      modes: {
        monitor: { status: 'verified', summary: 'Verified.' },
        approval: { status: 'not_suitable', summary: 'Continuation failed.' },
        assisted: { status: 'not_assessed', summary: 'Extended canary required.' },
        full: { status: 'not_assessed', summary: 'Governed canary required.' },
      },
      metadata: { context_window: 32768, quantization_level: 'Q4_K_M' },
      recorded_at: '2026-07-13T08:00:00Z',
      recorded_at_unix: 1783929600,
    });

    renderComponent('patrol');
    const button = await screen.findByRole('button', { name: 'Check Patrol model' });
    fireEvent.click(button);

    expect(await screen.findByText('Verified for Watch only')).toBeInTheDocument();
    // The age is measured on the server's clock, whatever the browser says.
    const recordedAt = 1783929600_000;
    const now = vi.spyOn(Date, 'now').mockReturnValue(recordedAt + 3_600_000);
    try {
      resetServerClockOffset();
      observeServerClockSample(recordedAt + 3_000);
      expect(screen.getByText(/last evaluated just now/)).toBeInTheDocument();
      // A small skew is ignored by design, so the check can look a moment ahead.
      now.mockReturnValue(recordedAt - 2_000);
      resetServerClockOffset();
      expect(screen.getByText(/last evaluated just now/)).toBeInTheDocument();
    } finally {
      now.mockRestore();
      resetServerClockOffset();
    }
    expect(screen.getByText('Tool protocol')).toBeInTheDocument();
    expect(screen.getByText('Context quality')).toBeInTheDocument();
    expect(screen.getByText('Autonomy suitability')).toBeInTheDocument();
    expect(screen.getByText('Safe auto-fix')).toBeInTheDocument();
    expect(screen.getByText('Autopilot')).toBeInTheDocument();
    expect(screen.getAllByText('Not assessed')).toHaveLength(2);
    expect(screen.getByText(/Context 32,768 tokens/)).toBeInTheDocument();
    expect(runPatrolModelReadinessMock).toHaveBeenCalledWith(
      { model: 'ollama:qwen3:8b' },
      expect.anything(),
    );
  });

  it('surfaces per-scenario evaluation detail for a failed readiness run (issues #1624/#1614)', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      model: 'ollama:qwen3:8b',
      patrol_model: 'ollama:qwen3:8b',
      ollama_configured: true,
      configured_providers: ['ollama'],
    });
    runPatrolModelReadinessMock.mockResolvedValue({
      probe_version: 'patrol-readiness/v1',
      success: false,
      transport_healthy: true,
      patrol_capable: false,
      status: 'warning',
      provider: 'ollama',
      model: 'qwen3:8b',
      duration_ms: 20_500,
      summary:
        'The provider is healthy for ordinary chat, but the selected model did not demonstrate Patrol’s streaming tool protocol.',
      details: [
        'Scenario "typed-tool" tool protocol: expected exactly one tool call, got 0 (the model hit the generation cap before finishing: done_reason=length)',
        'Scenario "backup-failure" tool protocol: nonce did not match',
      ],
      dimensions: {
        connectivity: { status: 'pass', summary: 'Connected.' },
        tool_protocol: { status: 'fail', summary: 'Failed.', attempts: 3, passed: 0 },
        context_quality: { status: 'fail', summary: 'Failed.', attempts: 2, passed: 0 },
        latency: { status: 'pass', summary: 'Passed.', warm_p50_ms: 1_000 },
      },
      modes: {
        monitor: { status: 'not_suitable', summary: 'Protocol failed.' },
        approval: { status: 'not_suitable', summary: 'Protocol failed.' },
        assisted: { status: 'not_assessed', summary: 'Extended canary required.' },
        full: { status: 'not_assessed', summary: 'Governed canary required.' },
      },
      recorded_at: '2026-07-13T08:00:00Z',
      recorded_at_unix: 1783929600,
    });

    renderComponent('patrol');
    fireEvent.click(await screen.findByRole('button', { name: 'Check Patrol model' }));

    expect(
      await screen.findByText('Provider connected. Patrol capability not verified'),
    ).toBeInTheDocument();
    expect(screen.getByText('Evaluation detail')).toBeInTheDocument();
    expect(screen.getByText(/expected exactly one tool call, got 0/)).toBeInTheDocument();
    expect(screen.getByText(/done_reason=length/)).toBeInTheDocument();
    expect(screen.getByText(/nonce did not match/)).toBeInTheDocument();
  });

  it('cancels an in-flight local model readiness evaluation', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      model: 'ollama:qwen3:8b',
      patrol_model: 'ollama:qwen3:8b',
      ollama_configured: true,
      configured_providers: ['ollama'],
    });
    runPatrolModelReadinessMock.mockImplementation(
      (_body: unknown, signal: AbortSignal) =>
        new Promise((_resolve, reject) => {
          signal.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')));
        }),
    );

    renderComponent('patrol');
    fireEvent.click(await screen.findByRole('button', { name: 'Check Patrol model' }));
    const cancelButton = await screen.findByRole('button', { name: 'Cancel check' });
    fireEvent.click(cancelButton);

    await waitFor(() => {
      expect(notificationInfoMock).toHaveBeenCalledWith('Patrol model evaluation cancelled.');
    });
    expect(await screen.findByRole('button', { name: 'Check Patrol model' })).toBeInTheDocument();
  });

  it('shows the last persisted readiness result and its age after a reload without re-running the check', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      model: 'ollama:qwen3:8b',
      patrol_model: 'ollama:qwen3:8b',
      ollama_configured: true,
      configured_providers: ['ollama'],
      patrol_model_readiness: {
        probe_version: 'patrol-readiness/v1',
        success: true,
        status: 'pass',
        provider: 'ollama',
        model: 'qwen3:8b',
        duration_ms: 9_100,
        max_verified_mode: 'monitor',
        summary: 'Verified for Watch only on this install.',
        recommendation: 'Keep higher autonomy disabled until an extended canary passes.',
        dimensions: {
          connectivity: { status: 'pass', summary: 'Connected.' },
          tool_protocol: { status: 'pass', summary: 'Passed.', attempts: 3, passed: 3 },
          context_quality: { status: 'pass', summary: 'Passed.', attempts: 2, passed: 2 },
          latency: { status: 'pass', summary: 'Passed.', warm_p50_ms: 1_000 },
        },
        modes: {
          monitor: { status: 'verified', summary: 'Verified.' },
          approval: { status: 'not_suitable', summary: 'Continuation failed.' },
          assisted: { status: 'not_assessed', summary: 'Extended canary required.' },
          full: { status: 'not_assessed', summary: 'Governed canary required.' },
        },
        recorded_at: '2026-07-13T08:00:00Z',
        recorded_at_unix: Math.floor(Date.now() / 1000) - 2 * 60 * 60,
      },
    });

    renderComponent('patrol');

    expect(await screen.findByText('Verified for Watch only')).toBeInTheDocument();
    expect(screen.getByText(/last evaluated 2h ago/)).toBeInTheDocument();
    expect(runPatrolModelReadinessMock).not.toHaveBeenCalled();
  });

  it('hydrates, updates, resets, and clears patrol_reasoning_effort in Patrol settings (#7280)', async () => {
    const initial = {
      ...baseSettings(),
      enabled: true,
      configured: true,
      model: 'openai:qwen3-8b',
      patrol_model: 'openai:qwen3-8b',
      openai_configured: true,
      openai_base_url: 'http://127.0.0.1:8080/v1',
      configured_providers: ['openai'] as AISettingsType['configured_providers'],
    };
    getSettingsMock.mockResolvedValue(initial);
    updateSettingsMock
      .mockResolvedValueOnce({
        ...initial,
        patrol_reasoning_effort: 'none',
      })
      .mockResolvedValueOnce({
        ...initial,
      });

    renderComponent('patrol');

    const effortSelect = (await screen.findByLabelText(
      'How much the model thinks',
    )) as HTMLSelectElement;
    expect(effortSelect.value).toBe('');
    expect(
      screen.queryByText(/Save Patrol settings before running Check Patrol model/i),
    ).not.toBeInTheDocument();
    expect(hasUnsavedSettingsPanelDraft()).toBe(false);

    // Changing to 'none' marks draft unsaved and shows the save-before-check note.
    fireEvent.change(effortSelect, { target: { value: 'none' } });
    expect(effortSelect.value).toBe('none');
    expect(hasUnsavedSettingsPanelDraft()).toBe(true);
    expect(
      screen.getByText(/Save Patrol settings before running Check Patrol model/i),
    ).toBeInTheDocument();

    // Resetting restores the saved default and clears the unsaved note.
    fireEvent.click(screen.getByRole('button', { name: 'Discard changes' }));
    expect(effortSelect.value).toBe('');
    expect(hasUnsavedSettingsPanelDraft()).toBe(false);
    expect(
      screen.queryByText(/Save Patrol settings before running Check Patrol model/i),
    ).not.toBeInTheDocument();

    // Saving 'none' sends patrol_reasoning_effort: 'none'.
    fireEvent.change(effortSelect, { target: { value: 'none' } });
    fireEvent.click(screen.getByRole('button', { name: /Save Patrol settings/i }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledTimes(1);
    });
    expect(updateSettingsMock.mock.calls[0][0]).toMatchObject({
      patrol_reasoning_effort: 'none',
    });
    expect(effortSelect.value).toBe('none');
    expect(
      screen.queryByText(/Save Patrol settings before running Check Patrol model/i),
    ).not.toBeInTheDocument();

    // Clearing back to default sends patrol_reasoning_effort: ''.
    fireEvent.change(effortSelect, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: /Save Patrol settings/i }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledTimes(2);
    });
    expect(updateSettingsMock.mock.calls[1][0]).toMatchObject({
      patrol_reasoning_effort: '',
    });
    expect(effortSelect.value).toBe('');
  });

  it('omits patrol_reasoning_effort from PUT payload when unchanged and hydrates saved values', async () => {
    const initial = {
      ...baseSettings(),
      enabled: true,
      configured: true,
      model: 'openai:qwen3-8b',
      patrol_model: 'openai:qwen3-8b',
      patrol_reasoning_effort: 'none' as const,
      openai_configured: true,
      configured_providers: ['openai'] as AISettingsType['configured_providers'],
    };
    getSettingsMock.mockResolvedValue(initial);
    updateSettingsMock.mockResolvedValue({
      ...initial,
      patrol_interval_minutes: 720,
    });

    renderComponent('patrol');

    const effortSelect = (await screen.findByLabelText(
      'How much the model thinks',
    )) as HTMLSelectElement;
    expect(effortSelect.value).toBe('none');

    const scheduleSelect = screen.getByLabelText('How often') as HTMLSelectElement;
    fireEvent.change(scheduleSelect, { target: { value: '720' } });
    fireEvent.click(screen.getByRole('button', { name: /Save Patrol settings/i }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledTimes(1);
    });
    expect(updateSettingsMock.mock.calls[0][0]).toMatchObject({
      patrol_interval_minutes: 720,
    });
    expect(updateSettingsMock.mock.calls[0][0]).not.toHaveProperty('patrol_reasoning_effort');
  });
});

describe('AISettings provider setup flow', () => {
  beforeEach(() => {
    resetAllMocks();
    setupDefaultMocks();
  });

  afterEach(() => {
    cleanup();
  });

  it('warns from setup when the saved provider leaves Patrol not ready', async () => {
    updateSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      model: 'openrouter:deepseek/deepseek-r1',
      patrol_model: 'openrouter:deepseek/deepseek-r1',
      openrouter_configured: true,
      configured_providers: ['openrouter'],
      patrol_readiness: {
        status: 'not_ready',
        ready: false,
        cause: 'model_unsupported_tools',
        summary:
          'The selected Patrol model is a reasoning-only model family that commonly does not emit tool calls.',
        provider: 'openrouter',
        model: 'openrouter:deepseek/deepseek-r1',
        checks: [],
      },
    });

    renderComponent();

    await waitFor(() => {
      expect(getSettingsMock).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: /enable pulse intelligence/i }));
    const setupDialog = await screen.findByRole('dialog', {
      name: 'Set up Pulse Intelligence',
    });
    expect(within(setupDialog).getByText('Set Up Pulse Intelligence')).toBeInTheDocument();
    fireEvent.click(within(setupDialog).getByRole('button', { name: /OpenRouter/i }));
    fireEvent.input(screen.getByPlaceholderText('sk-or-...'), {
      target: { value: 'sk-or-test' },
    });
    fireEvent.click(within(setupDialog).getByRole('button', { name: 'Enable Pulse Intelligence' }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledWith({
        enabled: true,
        openrouter_api_key: 'sk-or-test',
      });
    });
    await waitFor(() => {
      expect(notificationWarningMock).toHaveBeenCalledWith(
        expect.stringContaining('Pulse Intelligence enabled, but Patrol is not ready'),
      );
    });
    const message = String(notificationWarningMock.mock.calls.at(-1)?.[0] ?? '');
    expect(message).toContain('Provider: OpenRouter');
    expect(message).toContain('Model: openrouter:deepseek/deepseek-r1');
    expect(message).toContain('reasoning-only model family');
    expect(notificationSuccessMock).not.toHaveBeenCalledWith(
      expect.stringContaining('Pulse Intelligence enabled. This is the Assistant'),
    );
  });

  it('keeps the setup buttons outside the scrolling provider list', async () => {
    renderComponent();
    await waitFor(() => {
      expect(getSettingsMock).toHaveBeenCalledTimes(1);
    });
    fireEvent.click(screen.getByRole('button', { name: /enable pulse intelligence/i }));
    const setupDialog = await screen.findByRole('dialog', { name: 'Set up Pulse Intelligence' });
    const scrolling = within(setupDialog)
      .getByRole('button', { name: /OpenRouter/i })
      .closest('.overflow-y-auto');
    expect(scrolling).toHaveClass('min-h-0');
    expect(scrolling).not.toContainElement(
      within(setupDialog).getByRole('button', { name: 'Enable Pulse Intelligence' }),
    );
  });

  it('says that the provider cannot be reached instead of calling Patrol ready', async () => {
    updateSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      ollama_configured: true,
      configured_providers: ['ollama'],
      patrol_readiness: { status: 'ready', ready: true, summary: 'Ready', checks: [] },
    });
    testProviderMock.mockResolvedValue({
      success: false,
      message: 'Provider connection issue',
      provider: 'ollama',
    });

    renderComponent();
    await waitFor(() => {
      expect(getSettingsMock).toHaveBeenCalledTimes(1);
    });
    fireEvent.click(screen.getByRole('button', { name: /enable pulse intelligence/i }));
    const setupDialog = await screen.findByRole('dialog', { name: 'Set up Pulse Intelligence' });
    fireEvent.click(within(setupDialog).getByRole('button', { name: /Ollama/i }));
    fireEvent.click(within(setupDialog).getByRole('button', { name: 'Enable Pulse Intelligence' }));

    await waitFor(() => {
      expect(notificationWarningMock).toHaveBeenCalledWith(
        expect.stringMatching(/^Pulse cannot use Ollama yet\. .*Provider connection issue/),
      );
    });
    expect(notificationSuccessMock).toHaveBeenCalledWith('Pulse Intelligence enabled');
    expect(notificationSuccessMock).not.toHaveBeenCalledWith(expect.stringContaining('ready'));
    expect(screen.getByText(/Pulse cannot use your provider yet/)).toBeInTheDocument();
  });

  it('names the setup provider when provider setup save fails generically', async () => {
    updateSettingsMock.mockRejectedValue(new Error('Unable to save Provider & Models settings.'));

    renderComponent();

    await waitFor(() => {
      expect(getSettingsMock).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: /enable pulse intelligence/i }));
    const setupDialog = await screen.findByRole('dialog', {
      name: 'Set up Pulse Intelligence',
    });
    expect(within(setupDialog).getByText('Set Up Pulse Intelligence')).toBeInTheDocument();
    fireEvent.click(within(setupDialog).getByRole('button', { name: /OpenRouter/i }));
    fireEvent.input(screen.getByPlaceholderText('sk-or-...'), {
      target: { value: 'sk-or-test' },
    });
    fireEvent.click(within(setupDialog).getByRole('button', { name: 'Enable Pulse Intelligence' }));

    await waitFor(() => {
      expect(notificationErrorMock).toHaveBeenCalledWith(
        expect.stringContaining('OpenRouter provider'),
      );
    });
    expect(String(notificationErrorMock.mock.calls.at(-1)?.[0] ?? '')).toContain(
      'Unable to save Provider & Models settings.',
    );
  });

  it.each([
    ['Codex plan', 'codex_subscription_enabled'],
    ['Claude plan', 'claude_subscription_enabled'],
  ])('sets up the %s as a credential-free local login', async (optionName, enabledField) => {
    updateSettingsMock.mockResolvedValue({
      ...baseSettings(),
      enabled: true,
      configured: true,
      [enabledField]: true,
    });

    renderComponent();

    await waitFor(() => {
      expect(getSettingsMock).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: /enable pulse intelligence/i }));
    const setupDialog = await screen.findByRole('dialog', {
      name: 'Set up Pulse Intelligence',
    });
    fireEvent.click(within(setupDialog).getByRole('button', { name: new RegExp(optionName) }));

    expect(
      within(setupDialog).getByText(/No API key or OAuth token is stored in Pulse/),
    ).toBeInTheDocument();
    expect(setupDialog.querySelector('input')).toBeNull();

    fireEvent.click(within(setupDialog).getByRole('button', { name: 'Enable Pulse Intelligence' }));

    await waitFor(() => {
      expect(updateSettingsMock).toHaveBeenCalledWith({
        enabled: true,
        [enabledField]: true,
      });
    });
  });

  it('keeps legacy quickstart-only installs on the provider setup path', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: true,
      enabled: false,
      model: 'quickstart:pulse-hosted',
    });

    renderComponent();

    await waitFor(() => {
      expect(getSettingsMock).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: /enable pulse intelligence/i }));

    expect(getModelsMock).not.toHaveBeenCalled();
    expect(updateSettingsMock).not.toHaveBeenCalled();
    expect(await screen.findByText('Set Up Pulse Intelligence')).toBeInTheDocument();
    expect(screen.getByText('Connect a provider to power Patrol.')).toBeInTheDocument();
    expect(
      screen.queryByText(/Patrol quickstart ready • 25\/25 runs left • no API key needed yet/i),
    ).not.toBeInTheDocument();
  });

  it('keeps retired hosted quickstart guidance out of default provider setup', async () => {
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: false,
      enabled: false,
    });

    renderComponent();

    await waitFor(() => {
      expect(getSettingsMock).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: /enable pulse intelligence/i }));

    expect(updateSettingsMock).not.toHaveBeenCalled();
    expect(await screen.findByText('Set Up Pulse Intelligence')).toBeInTheDocument();
    expect(screen.getByText('Connect a provider to power Patrol.')).toBeInTheDocument();
    expect(
      screen.queryByText(/Hosted quickstart requires an activated entitlement/i),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /open hosted handoff/i })).not.toBeInTheDocument();
  });

  it('keeps retired hosted quickstart guidance hidden when upgrade prompts are disabled', async () => {
    presentationPolicyHidesUpgradePromptsMock.mockReturnValue(true);
    getSettingsMock.mockResolvedValue({
      ...baseSettings(),
      configured: false,
      enabled: false,
    });

    renderComponent();

    await waitFor(() => {
      expect(getSettingsMock).toHaveBeenCalledTimes(1);
    });

    fireEvent.click(screen.getByRole('button', { name: /enable pulse intelligence/i }));

    expect(updateSettingsMock).not.toHaveBeenCalled();
    expect(await screen.findByText('Set Up Pulse Intelligence')).toBeInTheDocument();
    expect(screen.getByText('Connect a provider to power Patrol.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /open hosted handoff/i })).not.toBeInTheDocument();
    expect(
      screen.queryByText(/Hosted quickstart requires an activated entitlement/i),
    ).not.toBeInTheDocument();
  });
});

describe('AISettings Patrol cost preview and model guidance', () => {
  const flashProjection = (overrides: Record<string, unknown> = {}) => ({
    provider: 'gemini',
    model: 'gemini-2.5-flash',
    model_route: 'gemini:gemini-2.5-flash',
    billed_per_token: true,
    pricing_known: true,
    pricing_as_of: '2026-06-04',
    input_usd_per_mtok: 0.3,
    output_usd_per_mtok: 2.5,
    per_run_input_tokens: 104_528,
    per_run_output_tokens: 4_491,
    per_run_source: 'default',
    history_run_count: 0,
    per_run_usd: 0.0426,
    interval_minutes: 360,
    scheduled_runs_per_day: 4,
    triggered_runs_per_day: 0,
    triggered_per_run_usd: 0,
    scheduled_projected_30d_usd: 5.11,
    projected_30d_usd: 5.11,
    interval_estimates: [
      { interval_minutes: 60, scheduled_runs_per_day: 24, projected_30d_usd: 30.67 },
      { interval_minutes: 180, scheduled_runs_per_day: 8, projected_30d_usd: 10.22 },
      { interval_minutes: 360, scheduled_runs_per_day: 4, projected_30d_usd: 5.11 },
      { interval_minutes: 720, scheduled_runs_per_day: 2, projected_30d_usd: 2.56 },
      { interval_minutes: 1440, scheduled_runs_per_day: 1, projected_30d_usd: 1.28 },
    ],
    budget_usd_30d: 20,
    spend_30d_usd: 3.2,
    spend_30d_known: true,
    patrol_spend_30d_usd: 2.5,
    budget_reached: false,
    recommended_interval_minutes: 360,
    recommendation_reason: 'fits_budget_share',
    recommendation_target_usd: 10,
    ...overrides,
  });

  const sonnetProjection = (intervalMinutes: number) =>
    flashProjection({
      provider: 'anthropic',
      model: 'claude-sonnet-5',
      model_route: 'anthropic:claude-sonnet-5',
      input_usd_per_mtok: 2,
      output_usd_per_mtok: 10,
      per_run_usd: 0.254,
      interval_minutes: intervalMinutes,
      scheduled_runs_per_day: 1440 / intervalMinutes,
      scheduled_projected_30d_usd: intervalMinutes === 360 ? 30.5 : 7.62,
      projected_30d_usd: intervalMinutes === 360 ? 30.5 : 7.62,
      interval_estimates: [
        { interval_minutes: 60, scheduled_runs_per_day: 24, projected_30d_usd: 183 },
        { interval_minutes: 180, scheduled_runs_per_day: 8, projected_30d_usd: 61 },
        { interval_minutes: 360, scheduled_runs_per_day: 4, projected_30d_usd: 30.5 },
        { interval_minutes: 720, scheduled_runs_per_day: 2, projected_30d_usd: 15.25 },
        { interval_minutes: 1440, scheduled_runs_per_day: 1, projected_30d_usd: 7.62 },
      ],
      recommended_interval_minutes: 1440,
    });

  const cloudSettings = (overrides: Partial<AISettingsType> = {}): AISettingsType => ({
    ...baseSettings(),
    enabled: true,
    configured: true,
    model: 'gemini:gemini-2.5-flash',
    gemini_configured: true,
    anthropic_configured: true,
    ollama_configured: true,
    configured_providers: ['gemini', 'anthropic', 'ollama'],
    patrol_interval_minutes: 360,
    cost_budget_usd_30d: 20,
    ...overrides,
  });

  const cloudModels = () => ({
    models: [
      {
        id: 'gemini:gemini-2.5-flash',
        name: 'Gemini 2.5 Flash',
        provider: 'gemini',
        notable: true,
      },
      {
        id: 'gemini:gemini-2.5-flash-lite',
        name: 'Gemini 2.5 Flash-Lite',
        provider: 'gemini',
        notable: true,
      },
      {
        id: 'anthropic:claude-sonnet-5',
        name: 'Claude Sonnet 5',
        provider: 'anthropic',
        notable: true,
      },
      { id: 'ollama:qwen3:8b', name: 'qwen3:8b', provider: 'ollama', notable: true },
    ],
  });

  const guidance = () => ({
    rules: [
      {
        provider: 'gemini',
        model_prefix: 'gemini-',
        exclude: ['!flash-lite'],
        level: 'caution',
        reason: 'Flash-Lite could not file Patrol verdicts on a Pro install.',
      },
      {
        provider: 'gemini',
        model_prefix: 'gemini-2.5-flash',
        exclude: ['lite'],
        level: 'suggested',
        reason: 'Lowest-cost standard tier for this provider.',
      },
      {
        provider: 'ollama',
        model_prefix: 'qwen3:8b',
        model_exact: true,
        level: 'recommended',
        reason: 'Passed the Patrol tool-call check.',
      },
    ],
  });

  it('shows the monthly estimate, assumptions, and spend against budget next to the Patrol model', async () => {
    getSettingsMock.mockResolvedValue(cloudSettings());
    getModelsMock.mockResolvedValue(cloudModels());
    getPatrolCostPreviewMock.mockResolvedValue(flashProjection());
    getPatrolModelGuidanceMock.mockResolvedValue(guidance());

    renderComponent('patrol');

    const preview = await screen.findByTestId('patrol-cost-preview');
    expect(preview).toHaveTextContent('About $5.11 a month for Patrol');
    expect(preview).toHaveTextContent(
      '4 scheduled runs a day × about 105k tokens in and 4k out per run',
    );
    expect(preview).toHaveTextContent('roughly three quarters of a word');
    expect(preview).toHaveTextContent(
      'Spent so far: about $3.20 of your $20 30-day budget ($2.50 of that was Patrol).',
    );
    expect(getPatrolCostPreviewMock).toHaveBeenCalledWith(
      { model: 'gemini:gemini-2.5-flash', intervalMinutes: 360 },
      expect.anything(),
    );
    // The schedule options carry the same estimate so the trade-off is visible where it is made.
    const schedule = screen.getByLabelText('How often') as HTMLSelectElement;
    const daily = Array.from(schedule.options).find((option) => option.value === '1440');
    expect(daily?.textContent).toContain('≈ $1.28/month');
    expect(screen.getByTestId('patrol-schedule-cost')).toHaveTextContent(
      'About $5.11 a month for Patrol with gemini:gemini-2.5-flash. Estimate.',
    );
  });

  it('pins guided models at the top of the Patrol picker and warns on known failures', async () => {
    getSettingsMock.mockResolvedValue(
      cloudSettings({ patrol_model: 'gemini:gemini-2.5-flash-lite' }),
    );
    getModelsMock.mockResolvedValue(cloudModels());
    getPatrolCostPreviewMock.mockResolvedValue(flashProjection());
    getPatrolModelGuidanceMock.mockResolvedValue(guidance());

    renderComponent('patrol');

    // The selection itself carries the warning once the picker is closed.
    expect(
      await screen.findByText('Flash-Lite could not file Patrol verdicts on a Pro install.'),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByTitle('Select Patrol model'));
    expect(await screen.findByText('Suggested for Patrol')).toBeInTheDocument();
    expect(screen.getByText('Recommended for Patrol')).toBeInTheDocument();
    expect(screen.getByText('Suggested starting point')).toBeInTheDocument();
    expect(screen.getAllByText('Caution').length).toBeGreaterThan(0);
    const listbox = screen.getByRole('listbox', { name: 'Select Patrol model' });
    const optionNames = within(listbox)
      .getAllByRole('option')
      .map((option) => option.getAttribute('aria-label') || '');
    const pinnedOllama = optionNames.findIndex((name) => name.startsWith('qwen3:8b'));
    const pinnedFlash = optionNames.findIndex((name) => name.startsWith('Gemini 2.5 Flash.'));
    const groupedLite = optionNames.findIndex((name) => name.startsWith('Gemini 2.5 Flash-Lite'));
    expect(pinnedOllama).toBeGreaterThanOrEqual(0);
    expect(pinnedFlash).toBeGreaterThan(pinnedOllama);
    expect(groupedLite).toBeGreaterThan(pinnedFlash);
  });

  it('slows the default schedule when a per-token model is picked and explains why', async () => {
    getSettingsMock.mockResolvedValue(cloudSettings({ model: 'ollama:qwen3:8b' }));
    getModelsMock.mockResolvedValue(cloudModels());
    getPatrolCostPreviewMock.mockImplementation(
      async (query: { model?: string; intervalMinutes?: number }) =>
        query.model === 'anthropic:claude-sonnet-5'
          ? sonnetProjection(query.intervalMinutes ?? 360)
          : flashProjection({
              provider: 'ollama',
              model: 'qwen3:8b',
              model_route: 'ollama:qwen3:8b',
              billed_per_token: false,
              projected_30d_usd: 0,
              scheduled_projected_30d_usd: 0,
              recommended_interval_minutes: 0,
              recommendation_reason: 'not_billed_per_token',
            }),
    );

    renderComponent('patrol');

    expect(await screen.findByTestId('patrol-cost-preview')).toHaveTextContent(
      'No per-token bill for Patrol',
    );
    const schedule = screen.getByLabelText('How often') as HTMLSelectElement;
    expect(schedule.value).toBe('360');

    fireEvent.click(screen.getByTitle('Select Patrol model'));
    fireEvent.click(await screen.findByRole('option', { name: /^Claude Sonnet 5/ }));

    await waitFor(() => {
      expect(schedule.value).toBe('1440');
    });
    expect(await screen.findByTestId('patrol-schedule-auto-adjust')).toHaveTextContent(
      'Schedule set to once a day because claude-sonnet-5 bills per token: about $7.62 a month instead of $30.50 at every 6 hours',
    );
    expect(screen.getByTestId('patrol-cost-preview')).toHaveTextContent(
      'Change it under Patrol › Schedule.',
    );
    expect(screen.getByTestId('patrol-schedule-cost').parentElement).toHaveTextContent(
      'Changed from every 6 hours to keep the per-token bill down.',
    );
  });

  it('leaves a schedule the install already chose untouched when the model changes', async () => {
    getSettingsMock.mockResolvedValue(
      cloudSettings({ model: 'ollama:qwen3:8b', patrol_interval_minutes: 720 }),
    );
    getModelsMock.mockResolvedValue(cloudModels());
    getPatrolCostPreviewMock.mockImplementation(
      async (query: { model?: string; intervalMinutes?: number }) =>
        query.model === 'anthropic:claude-sonnet-5'
          ? sonnetProjection(query.intervalMinutes ?? 720)
          : flashProjection({ billed_per_token: false, recommended_interval_minutes: 0 }),
    );

    renderComponent('patrol');
    await screen.findByTestId('patrol-cost-preview');
    const schedule = screen.getByLabelText('How often') as HTMLSelectElement;
    expect(schedule.value).toBe('720');

    fireEvent.click(screen.getByTitle('Select Patrol model'));
    fireEvent.click(await screen.findByRole('option', { name: /^Claude Sonnet 5/ }));

    await waitFor(() => {
      expect(getPatrolCostPreviewMock).toHaveBeenCalledWith(
        { model: 'anthropic:claude-sonnet-5', intervalMinutes: 720 },
        expect.anything(),
      );
    });
    expect(schedule.value).toBe('720');
    expect(screen.queryByTestId('patrol-schedule-auto-adjust')).not.toBeInTheDocument();
  });

  it('shows a reached budget as a pause, not a healthy estimate', async () => {
    getSettingsMock.mockResolvedValue(cloudSettings());
    getModelsMock.mockResolvedValue(cloudModels());
    getPatrolCostPreviewMock.mockResolvedValue(
      flashProjection({ spend_30d_usd: 20.4, budget_reached: true }),
    );

    renderComponent('patrol');

    const preview = await screen.findByTestId('patrol-cost-preview');
    expect(preview).toHaveTextContent(
      'Budget reached: about $20.40 of your $20 30-day budget is spent, so Patrol is paused',
    );
  });
});
