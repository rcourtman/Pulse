import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { setHasUnsavedWebhookDraft } from '@/components/Alerts/webhookDraft';
import { Alerts } from '@/pages/Alerts';
import { createAlertAcknowledgementRequests } from '@/stores/alertAcknowledgementRequests';
import { createSignal, onCleanup } from 'solid-js';
import type { SecurityStatus } from '@/types/config';
import { eventBus } from '@/stores/events';
import { notificationStore } from '@/stores/notifications';
import { syncSessionCapabilities } from '@/stores/sessionCapabilities';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import { getAlertDeactivationSuccess } from '@/utils/alertActivationPresentation';
import { setOrgID } from '@/utils/apiClient';

const navigateSpy = vi.hoisted(() => vi.fn());
const leaveGuards = vi.hoisted(() => ({
  handlers: [] as Array<
    (event: { to: string | number; from: { pathname: string }; preventDefault: () => void }) => void
  >,
}));
const presentationPolicyIsReadOnlyMock = vi.hoisted(() => vi.fn(() => false));
const activationStateMock = vi.hoisted(() => vi.fn(() => 'active'));
const activateMock = vi.hoisted(() => vi.fn(async () => true));
const deactivateMock = vi.hoisted(() => vi.fn(async () => true));
const locationState = vi.hoisted(() => ({
  pathname: '/alerts',
  hash: '',
  search: '',
  query: {},
}));
// The store's request owner, one per test, as the app keeps one per store.
const storeFixture = vi.hoisted(() => ({ alertAcknowledgementRequests: undefined as unknown }));
const overviewTabSpy = vi.hoisted(() =>
  vi.fn((props: { alertsDisabled: () => boolean; acknowledgementRequests?: unknown }) => (
    <div data-testid="overview-tab">{props.alertsDisabled() ? 'disabled' : 'enabled'}</div>
  )),
);
const historyTabSpy = vi.hoisted(() => vi.fn(() => <div data-testid="history-tab">History</div>));
const configurationSurfaceSpy = vi.hoisted(() =>
  vi.fn(() => <div data-testid="alerts-config-surface">Config</div>),
);

vi.mock('@solidjs/router', async () => {
  const actual = await vi.importActual<typeof import('@solidjs/router')>('@solidjs/router');
  return {
    ...actual,
    useLocation: () => locationState,
    useNavigate: () => navigateSpy,
    useBeforeLeave: (handler: (typeof leaveGuards.handlers)[number]) => {
      leaveGuards.handlers.push(handler);
    },
  };
});

vi.mock('@/contexts/appRuntime', () => ({
  useWebSocket: () => ({
    activeAlerts: {},
    activeAlertsHydrationStatus: () => 'ready',
    refreshActiveAlerts: vi.fn(async () => undefined),
    updateAlert: vi.fn(),
    removeAlerts: vi.fn(),
    alertAcknowledgementRequests: storeFixture.alertAcknowledgementRequests,
  }),
}));

vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({
    get: vi.fn(),
    resources: () => [],
    byType: () => [],
    children: () => [],
  }),
}));

vi.mock('@/stores/license', () => ({
  hasFeature: () => true,
  runtimeCapabilitiesLoaded: () => true,
  runtimeCapabilitiesLoading: () => false,
  loadRuntimeCapabilities: vi.fn(async () => undefined),
}));

vi.mock('@/stores/notifications', () => ({
  notificationStore: { success: vi.fn(), error: vi.fn() },
}));

vi.mock('@/stores/aiAvailability', () => ({
  aiAvailabilityStore: {
    enabled: false,
  },
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    activationState: () => activationStateMock(),
    detectionEnabled: () => true,
    notificationDeliveryEnabled: () => activationStateMock() === 'active',
    isLoading: () => false,
    activate: activateMock,
    deactivate: deactivateMock,
    refreshConfig: vi.fn(async () => undefined),
    config: () => null,
  }),
}));

vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyIsReadOnly: () => presentationPolicyIsReadOnlyMock(),
}));

vi.mock('@/utils/logger', () => ({
  logger: { error: vi.fn() },
}));

vi.mock('@/features/alerts/OverviewTab', () => ({
  OverviewTab: overviewTabSpy,
}));

vi.mock('@/features/alerts/tabs/HistoryTab', () => ({
  HistoryTab: historyTabSpy,
}));

vi.mock('@/features/alerts/AlertsConfigurationSurface', () => ({
  AlertsConfigurationSurface: configurationSurfaceSpy,
}));

vi.mock('@/pages/Actions', () => ({
  default: () => <div data-testid="actions-section">Actions list</div>,
}));

const actionInboxMock = vi.hoisted(() => ({ pendingActionCount: 0 }));
vi.mock('@/stores/actionInbox', () => ({ actionInboxStore: actionInboxMock }));

const admittedStatus = {
  detailLevel: 'privileged',
  hasAuthentication: true,
  requiresAuth: true,
  currentUsername: 'alice',
  apiTokenHint: 'hint-a',
  tokenScopes: ['settings:read', 'settings:write'],
} as SecurityStatus;

describe('Alerts read-only presentation', () => {
  beforeEach(() => {
    cleanup();
    setOrgID('default');
    navigateSpy.mockReset();
    leaveGuards.handlers.length = 0;
    presentationPolicyIsReadOnlyMock.mockReset();
    presentationPolicyIsReadOnlyMock.mockReturnValue(false);
    activationStateMock.mockReset();
    activationStateMock.mockReturnValue('active');
    activateMock.mockReset().mockResolvedValue(true);
    deactivateMock.mockReset().mockResolvedValue(true);
    vi.mocked(notificationStore.success).mockClear();
    vi.mocked(notificationStore.error).mockClear();
    overviewTabSpy.mockClear();
    historyTabSpy.mockClear();
    configurationSurfaceSpy.mockClear();
    locationState.pathname = '/alerts';
    locationState.hash = '';
    locationState.search = '';
    storeFixture.alertAcknowledgementRequests = createAlertAcknowledgementRequests();
    actionInboxMock.pendingActionCount = 0;
  });

  afterEach(() => {
    syncSessionCapabilities(null);
    syncSessionSettingsCapabilities({ requiresAuth: false });
    cleanup();
  });

  it('withholds configuration until the current security status is known', () => {
    locationState.pathname = '/alerts/destinations';
    render(() => <Alerts securityStatus={null} />);
    expect(screen.queryByTestId('alerts-config-surface')).not.toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('Alert settings access is unavailable');
    expect(configurationSurfaceSpy).not.toHaveBeenCalled();
  });

  for (const detailLevel of ['authenticated', 'privileged'] as const)
    it(`admits a ${detailLevel} reader on an install that requires login`, () => {
      render(() => <Alerts securityStatus={{ ...admittedStatus, detailLevel }} />);
      expect(screen.getByTestId('alerts-config-surface')).toBeInTheDocument();
    });

  it('preserves configuration access on an auth-free install', () => {
    render(() => (
      <Alerts
        securityStatus={{ detailLevel: 'public', requiresAuth: false, hasAuthentication: false }}
      />
    ));
    expect(screen.getByTestId('alerts-config-surface')).toBeInTheDocument();
  });

  for (const detailLevel of ['public', undefined] as const)
    it(`withholds configuration from ${detailLevel ?? 'unresolved'} login discovery`, () => {
      locationState.pathname = '/alerts/thresholds';
      render(() => (
        <Alerts securityStatus={{ requiresAuth: true, hasAuthentication: true, detailLevel }} />
      ));
      expect(screen.queryByTestId('alerts-config-surface')).not.toBeInTheDocument();
      expect(screen.getByRole('status')).toHaveTextContent('Alert settings access is unavailable');
    });

  it('retires a signed-in editor when status becomes public and admits only a fresh authenticated editor', async () => {
    const retired = vi.fn();
    configurationSurfaceSpy.mockImplementation(() => {
      onCleanup(retired);
      return <div data-testid="alerts-config-surface">Config</div>;
    });
    const [status, setStatus] = createSignal<SecurityStatus>(admittedStatus);
    render(() => <Alerts securityStatus={status()} />);
    expect(screen.getByTestId('alerts-config-surface')).toBeInTheDocument();
    setStatus({ requiresAuth: true, hasAuthentication: true, detailLevel: 'public' });
    await waitFor(() => expect(retired).toHaveBeenCalledTimes(1));
    expect(screen.queryByTestId('alerts-config-surface')).not.toBeInTheDocument();
    setStatus({ ...admittedStatus, detailLevel: 'authenticated' });
    await screen.findByTestId('alerts-config-surface');
    expect(configurationSurfaceSpy).toHaveBeenCalledTimes(2);
  });

  it('keeps equivalent reader facts mounted, but retires user, token, scope and workspace lifetimes', async () => {
    const retired = vi.fn();
    configurationSurfaceSpy.mockImplementation(() => {
      onCleanup(retired);
      return <div data-testid="alerts-config-surface">Config</div>;
    });
    const [status, setStatus] = createSignal<SecurityStatus | null>(admittedStatus);
    render(() => <Alerts securityStatus={status()} />);
    await screen.findByTestId('alerts-config-surface');
    expect(configurationSurfaceSpy).toHaveBeenCalledTimes(1);
    setStatus({ ...admittedStatus, tokenScopes: admittedStatus.tokenScopes!.slice().reverse() });
    await Promise.resolve();
    expect(retired).not.toHaveBeenCalled();
    expect(configurationSurfaceSpy).toHaveBeenCalledTimes(1);
    for (const delta of [
      { currentUsername: 'bob' },
      { apiTokenHint: 'hint-b' },
      { tokenScopes: ['settings:read'] },
    ]) {
      const previous = retired.mock.calls.length;
      setStatus({ ...status()!, ...delta });
      await waitFor(() => expect(retired).toHaveBeenCalledTimes(previous + 1));
    }
    const previous = retired.mock.calls.length;
    setOrgID('tenant-b');
    eventBus.emit('org_switched', 'tenant-b');
    await waitFor(() => expect(retired).toHaveBeenCalledTimes(previous + 1));
    setStatus(null);
    await waitFor(() =>
      expect(screen.queryByTestId('alerts-config-surface')).not.toBeInTheDocument(),
    );
  });

  it('hands the store acknowledgement requests to the overview', async () => {
    render(() => <Alerts securityStatus={admittedStatus} />);

    expect(await screen.findByTestId('overview-tab')).toBeInTheDocument();
    expect(overviewTabSpy.mock.calls.at(-1)?.[0].acknowledgementRequests).toBe(
      storeFixture.alertAcknowledgementRequests,
    );
  });

  it('hides the scrollbar on the touch-scrollable mobile tab rail', () => {
    render(() => <Alerts securityStatus={admittedStatus} />);

    const navigation = document.querySelector('nav.touch-scroll');
    expect(navigation).not.toBeNull();
    expect(navigation).toHaveClass('scrollbar-hide');
  });

  it('keeps the active mobile destination visible when the tab rail narrows', async () => {
    locationState.pathname = '/alerts/schedule';

    render(() => <Alerts securityStatus={admittedStatus} />);

    const navigation = document.querySelector<HTMLElement>('nav.touch-scroll');
    expect(navigation).not.toBeNull();
    const scheduleTab = Array.from(navigation?.querySelectorAll('button') ?? []).find(
      (button) => button.textContent?.trim() === 'Schedule',
    );
    expect(scheduleTab).toHaveAttribute('aria-current', 'page');
    if (!navigation || !scheduleTab) throw new Error('Expected the active Schedule mobile tab');

    Object.defineProperties(navigation, {
      clientWidth: { configurable: true, value: 336 },
      scrollWidth: { configurable: true, value: 391 },
      scrollLeft: { configurable: true, writable: true, value: 0 },
    });
    Object.defineProperties(scheduleTab, {
      offsetLeft: { configurable: true, value: 315 },
      offsetWidth: { configurable: true, value: 74 },
    });

    window.dispatchEvent(new Event('resize'));

    await waitFor(() => expect(navigation?.scrollLeft).toBe(55));
  });

  it('hides alerts management affordances in read-only sessions', async () => {
    presentationPolicyIsReadOnlyMock.mockReturnValue(true);
    activationStateMock.mockReturnValue('pending_review');

    render(() => <Alerts securityStatus={admittedStatus} />);

    await waitFor(() => {
      expect(screen.getByTestId('overview-tab')).toBeInTheDocument();
    });

    expect(screen.queryByLabelText('Send notifications')).not.toBeInTheDocument();
    expect(screen.getAllByText('Overview').length).toBeGreaterThan(0);
    expect(screen.getAllByText('History').length).toBeGreaterThan(0);
    expect(screen.queryByText('Thresholds')).not.toBeInTheDocument();
    expect(screen.queryByText('Notifications')).not.toBeInTheDocument();
    expect(screen.queryByText('Schedule')).not.toBeInTheDocument();
    expect(screen.queryByTestId('alerts-config-surface')).not.toBeInTheDocument();
    expect(overviewTabSpy).toHaveBeenCalled();
    expect(overviewTabSpy.mock.calls.at(-1)?.[0].alertsDisabled()).toBe(false);
  });

  it('redirects read-only configuration routes back to overview', async () => {
    presentationPolicyIsReadOnlyMock.mockReturnValue(true);
    activationStateMock.mockReturnValue('pending_review');
    locationState.pathname = '/alerts/thresholds';

    render(() => <Alerts securityStatus={admittedStatus} />);

    await waitFor(() => {
      expect(navigateSpy).toHaveBeenCalledWith('/alerts/overview', { replace: true });
    });
    expect(screen.queryByTestId('alerts-config-surface')).not.toBeInTheDocument();
  });

  it('keeps configuration surfaces available in writable sessions', async () => {
    presentationPolicyIsReadOnlyMock.mockReturnValue(false);
    activationStateMock.mockReturnValue('active');
    locationState.pathname = '/alerts/thresholds';

    render(() => <Alerts securityStatus={admittedStatus} />);

    await waitFor(() => {
      expect(screen.getByTestId('alerts-config-surface')).toBeInTheDocument();
    });
    expect(screen.queryByLabelText('Send notifications')).not.toBeInTheDocument();
    expect(screen.getAllByText('Thresholds').length).toBeGreaterThan(0);
    expect(navigateSpy).not.toHaveBeenCalledWith('/alerts/overview', { replace: true });
  });

  it('keeps alert truth and configuration visible while external notifications are paused', async () => {
    presentationPolicyIsReadOnlyMock.mockReturnValue(false);
    activationStateMock.mockReturnValue('pending_review');

    render(() => <Alerts securityStatus={admittedStatus} />);

    expect(await screen.findByTestId('overview-tab')).toBeInTheDocument();
    expect(screen.getByTestId('alerts-config-surface')).toBeInTheDocument();
    // The switch keeps one name; its position says delivery is off. A label
    // reading "Notifications paused" beside an off switch read as "not paused".
    expect(screen.getByRole('checkbox', { name: 'Send notifications' })).not.toBeChecked();
    expect(screen.queryByText('Notifications paused')).not.toBeInTheDocument();
    expect(screen.getAllByText('Thresholds').length).toBeGreaterThan(0);
    expect(screen.queryByText('Alerts are paused')).not.toBeInTheDocument();
    expect(overviewTabSpy.mock.calls.at(-1)?.[0].alertsDisabled()).toBe(false);
  });

  it('asks before leaving the page with unsaved configuration, and only then', async () => {
    locationState.pathname = '/alerts/thresholds';
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false);
    try {
      render(() => <Alerts securityStatus={admittedStatus} />);
      await screen.findByTestId('alerts-config-surface');
      const surface = configurationSurfaceSpy.mock.calls.at(-1) as unknown as [
        { setHasUnsavedChanges: (unsaved: boolean) => void },
      ];
      const leave = (to: string | number) => {
        const preventDefault = vi.fn();
        leaveGuards.handlers.at(-1)!({
          to,
          from: { pathname: '/alerts/thresholds' },
          preventDefault,
        });
        return preventDefault;
      };

      // Nothing to lose: leaving is silent.
      expect(leave('/proxmox/overview')).not.toHaveBeenCalled();
      expect(confirmSpy).not.toHaveBeenCalled();

      surface[0].setHasUnsavedChanges(true);

      // Narrowing the same page keeps the edits, so it never asks.
      expect(leave('/alerts/thresholds?q=web')).not.toHaveBeenCalled();
      expect(confirmSpy).not.toHaveBeenCalled();

      // Leaving the page asks, and declining keeps the operator here.
      expect(leave('/proxmox/overview')).toHaveBeenCalledTimes(1);
      expect(confirmSpy).toHaveBeenCalledWith(
        'You have unsaved changes that will be lost. Discard changes and leave?',
      );

      confirmSpy.mockReturnValue(true);
      expect(leave('/proxmox/overview')).not.toHaveBeenCalled();
    } finally {
      confirmSpy.mockRestore();
    }
  });

  it('asks before another tab drops an open webhook form', async () => {
    locationState.pathname = '/alerts/notifications';
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false);
    try {
      render(() => <Alerts securityStatus={admittedStatus} />);
      await screen.findByTestId('alerts-config-surface');
      const preventDefault = vi.fn();
      const leave = () =>
        leaveGuards.handlers.at(-1)!({
          to: '/alerts/thresholds',
          from: { pathname: '/alerts/notifications' },
          preventDefault,
        });
      leave();
      expect(confirmSpy).not.toHaveBeenCalled();
      setHasUnsavedWebhookDraft(true);
      leave();
      expect(confirmSpy).toHaveBeenCalledTimes(1);
      expect(preventDefault).toHaveBeenCalledTimes(1);
    } finally {
      setHasUnsavedWebhookDraft(false);
      confirmSpy.mockRestore();
    }
  });

  it('names the delivery switch the same way whether it is on or off', async () => {
    presentationPolicyIsReadOnlyMock.mockReturnValue(false);
    activationStateMock.mockReturnValue('active');

    render(() => <Alerts securityStatus={admittedStatus} />);

    expect(await screen.findByTestId('overview-tab')).toBeInTheDocument();
    const toggle = screen.getByRole('checkbox', { name: 'Send notifications' });
    expect(toggle).toBeChecked();
    // A long translated label must be able to move below the page title.
    expect(toggle.closest('[data-page-header]')).toHaveClass('flex-wrap');
    expect(screen.queryByText('Notifications enabled')).not.toBeInTheDocument();
  });

  it.each([true, false])(
    'only gives delivery feedback to the initiating workspace (old save: %s)',
    async (success) => {
      let finishOutgoing!: (result: boolean) => void;
      deactivateMock.mockReturnValueOnce(
        new Promise<boolean>((resolve) => {
          finishOutgoing = resolve;
        }),
      );
      setOrgID('west');
      render(() => <Alerts securityStatus={admittedStatus} />);
      const toggle = screen.getByRole('checkbox', { name: 'Send notifications' });
      fireEvent.click(toggle);
      expect(deactivateMock).toHaveBeenCalledOnce();

      // An equal-looking policy still belongs to a different editor. Do not
      // turn a retired result into either a success or a failure here.
      setOrgID('east');
      eventBus.emit('org_switched', 'east');
      finishOutgoing(success);
      await Promise.resolve();
      expect(notificationStore.success).not.toHaveBeenCalled();
      expect(notificationStore.error).not.toHaveBeenCalled();

      // The destination's own action still gives the existing feedback.
      fireEvent.change(toggle, { target: { checked: false } });
      await waitFor(() =>
        expect(notificationStore.success).toHaveBeenCalledExactlyOnceWith(
          getAlertDeactivationSuccess(),
        ),
      );
      expect(deactivateMock).toHaveBeenCalledTimes(2);
      expect(notificationStore.error).not.toHaveBeenCalled();
    },
  );

  it('hides configuration tabs, skips AlertsConfigurationSurface, redirects config routes, and hides Send notifications for monitoring:read tokens', async () => {
    const monitoringReadStatus = {
      detailLevel: 'authenticated',
      hasAuthentication: true,
      requiresAuth: true,
      apiTokenHint: 'mon...read',
      tokenScopes: ['monitoring:read'],
      settingsCapabilities: { infrastructureRead: false, discoveryRead: false },
    } as SecurityStatus;
    syncSessionCapabilities(monitoringReadStatus);
    syncSessionSettingsCapabilities(monitoringReadStatus);
    locationState.pathname = '/alerts/thresholds';

    render(() => <Alerts securityStatus={monitoringReadStatus} />);

    await waitFor(() => {
      expect(navigateSpy).toHaveBeenCalledWith('/alerts/overview', { replace: true });
    });
    expect(screen.queryByTestId('alerts-config-surface')).not.toBeInTheDocument();
    expect(configurationSurfaceSpy).not.toHaveBeenCalled();
    expect(screen.queryByText('Thresholds')).not.toBeInTheDocument();
    expect(screen.queryByText('Notifications')).not.toBeInTheDocument();
    expect(screen.queryByText('Schedule')).not.toBeInTheDocument();
    expect(screen.queryByRole('checkbox', { name: 'Send notifications' })).not.toBeInTheDocument();
    expect(screen.getAllByText('Overview').length).toBeGreaterThan(0);
    expect(screen.getAllByText('History').length).toBeGreaterThan(0);
  });

  it('keeps Send notifications toggle for monitoring:write tokens without settings:read while hiding configuration tabs', async () => {
    const monitoringWriteStatus = {
      detailLevel: 'authenticated',
      hasAuthentication: true,
      requiresAuth: true,
      apiTokenHint: 'mon...write',
      tokenScopes: ['monitoring:read', 'monitoring:write'],
      settingsCapabilities: { infrastructureRead: false, discoveryRead: false },
    } as SecurityStatus;
    syncSessionCapabilities(monitoringWriteStatus);
    syncSessionSettingsCapabilities(monitoringWriteStatus);
    locationState.pathname = '/alerts/overview';

    render(() => <Alerts securityStatus={monitoringWriteStatus} />);

    expect(await screen.findByTestId('overview-tab')).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Send notifications' })).toBeChecked();
    expect(screen.queryByTestId('alerts-config-surface')).not.toBeInTheDocument();
    expect(configurationSurfaceSpy).not.toHaveBeenCalled();
    expect(screen.queryByText('Thresholds')).not.toBeInTheDocument();
    expect(screen.queryByText('Notifications')).not.toBeInTheDocument();
    expect(screen.queryByText('Schedule')).not.toBeInTheDocument();
  });

  it('hides configuration tabs, Send notifications toggle, and redirects direct config routes for non-admin browser viewers', async () => {
    const viewerStatus = {
      detailLevel: 'authenticated',
      hasAuthentication: true,
      requiresAuth: true,
      currentUsername: 'viewer',
      settingsCapabilities: {
        infrastructureRead: false,
        discoveryRead: false,
        alertPolicyWrite: false,
      },
    } as SecurityStatus;
    syncSessionCapabilities(viewerStatus);
    syncSessionSettingsCapabilities(viewerStatus);
    locationState.pathname = '/alerts/schedule';

    render(() => <Alerts securityStatus={viewerStatus} />);

    await waitFor(() => {
      expect(navigateSpy).toHaveBeenCalledWith('/alerts/overview', { replace: true });
    });
    expect(screen.queryByTestId('alerts-config-surface')).not.toBeInTheDocument();
    expect(configurationSurfaceSpy).not.toHaveBeenCalled();
    expect(screen.queryByText('Thresholds')).not.toBeInTheDocument();
    expect(screen.queryByText('Notifications')).not.toBeInTheDocument();
    expect(screen.queryByText('Schedule')).not.toBeInTheDocument();
    expect(screen.queryByRole('checkbox', { name: 'Send notifications' })).not.toBeInTheDocument();
  });

  it('gives RBAC alert operators Thresholds, Schedule, and Send notifications without Notifications tab or destination access', async () => {
    const operatorStatus = {
      detailLevel: 'authenticated',
      hasAuthentication: true,
      requiresAuth: true,
      currentUsername: 'operator',
      settingsCapabilities: {
        infrastructureRead: false,
        discoveryRead: false,
        alertPolicyWrite: true,
      },
    } as SecurityStatus;
    syncSessionCapabilities(operatorStatus);
    syncSessionSettingsCapabilities(operatorStatus);
    locationState.pathname = '/alerts/overview';

    const overviewView = render(() => <Alerts securityStatus={operatorStatus} />);

    expect(await screen.findByTestId('overview-tab')).toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'Send notifications' })).toBeChecked();
    expect(screen.getByTestId('alerts-config-surface')).toBeInTheDocument();
    expect(screen.getAllByText('Thresholds').length).toBeGreaterThan(0);
    expect(screen.getAllByText('Schedule').length).toBeGreaterThan(0);
    expect(screen.queryByText('Notifications')).not.toBeInTheDocument();
    const lastSurfaceCall = configurationSurfaceSpy.mock.calls.at(-1) as unknown as [
      { canManageDestinations?: () => boolean },
    ];
    expect(lastSurfaceCall[0].canManageDestinations?.()).toBe(false);
    overviewView.unmount();

    // Direct /alerts/notifications redirects back to overview, while /alerts/thresholds stays open.
    navigateSpy.mockReset();
    locationState.pathname = '/alerts/notifications';
    const destRedirectView = render(() => <Alerts securityStatus={operatorStatus} />);
    await waitFor(() => {
      expect(navigateSpy).toHaveBeenCalledWith('/alerts/overview', { replace: true });
    });
    destRedirectView.unmount();

    navigateSpy.mockReset();
    locationState.pathname = '/alerts/thresholds';
    render(() => <Alerts securityStatus={operatorStatus} />);
    expect(await screen.findByTestId('alerts-config-surface')).toBeInTheDocument();
    expect(navigateSpy).not.toHaveBeenCalledWith('/alerts/overview', { replace: true });
  });

  it('preserves configuration tabs and AlertsConfigurationSurface for org managers', async () => {
    const orgManagerStatus = {
      detailLevel: 'authenticated',
      hasAuthentication: true,
      requiresAuth: true,
      currentUsername: 'org-owner',
      settingsCapabilities: { infrastructureRead: true, discoveryRead: false },
    } as SecurityStatus;
    syncSessionCapabilities(orgManagerStatus);
    syncSessionSettingsCapabilities(orgManagerStatus);
    locationState.pathname = '/alerts/notifications';

    render(() => <Alerts securityStatus={orgManagerStatus} />);

    expect(await screen.findByTestId('alerts-config-surface')).toBeInTheDocument();
    expect(screen.getAllByText('Thresholds').length).toBeGreaterThan(0);
    expect(screen.getAllByText('Notifications').length).toBeGreaterThan(0);
    expect(screen.getAllByText('Schedule').length).toBeGreaterThan(0);
    expect(navigateSpy).not.toHaveBeenCalledWith('/alerts/overview', { replace: true });
  });

  it.each(['/actions', '/actions/history'])(
    'opens the Actions section at %s without redirecting',
    async (pathname) => {
      locationState.pathname = pathname;
      render(() => <Alerts securityStatus={admittedStatus} />);

      expect(await screen.findByTestId('actions-section')).toBeInTheDocument();
      expect(screen.getByRole('heading', { level: 1, name: 'Actions' })).toBeInTheDocument();
      expect(screen.queryByTestId('alerts-overview')).not.toBeInTheDocument();
      expect(navigateSpy).not.toHaveBeenCalled();
    },
  );

  it('opens Actions from the sections list and counts what waits for approval', () => {
    actionInboxMock.pendingActionCount = 2;
    render(() => <Alerts securityStatus={admittedStatus} />);

    const [desktop, phone] = screen.getAllByRole('button', {
      name: /^Actions\s*, 2 actions await approval$/,
    });
    expect(phone).toBeInTheDocument();
    fireEvent.click(desktop);
    expect(navigateSpy).toHaveBeenCalledWith('/actions');
  });

  it('leaves Actions out of the sections for a session that cannot approve', () => {
    const viewer = {
      ...admittedStatus,
      settingsCapabilities: { actionApprove: false },
    } as SecurityStatus;
    syncSessionSettingsCapabilities(viewer);
    render(() => <Alerts securityStatus={viewer} />);

    expect(screen.getAllByRole('button', { name: 'History' }).length).toBeGreaterThan(0);
    expect(screen.queryByRole('button', { name: /^Actions/ })).not.toBeInTheDocument();
  });
});
