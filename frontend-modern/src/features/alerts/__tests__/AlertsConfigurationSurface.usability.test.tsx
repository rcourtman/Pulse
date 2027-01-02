import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

const navigateMock = vi.hoisted(() => vi.fn());

vi.mock('@solidjs/router', () => ({
  useNavigate: () => navigateMock,
}));

const stateMock = vi.hoisted(() => ({
  isConfigLoaded: vi.fn(() => true),
  configLoadError: vi.fn((): string | null => null),
  destConfigLoadError: vi.fn((): string | null => null),
  isReloadingConfig: vi.fn(() => false),
  isLoadingDestinations: vi.fn(() => false),
  isSavingConfig: vi.fn(() => false),
  blockedThresholdValidationIssue: vi.fn(
    (): { message: string; locationLabel: string; path: string } | null => null,
  ),
  saveError: vi.fn((): string | null => null),
  clearSaveError: vi.fn(),
  loadAlertConfiguration: vi.fn(),
  saveAlertConfiguration: vi.fn(),
  guardedSetHasUnsavedChanges: vi.fn(),
  emailConfig: vi.fn(() => ({ enabled: false })),
  appriseConfig: vi.fn(() => ({ enabled: false })),
  webhooks: vi.fn(() => []),
}));

vi.mock('../useAlertsConfigurationState', () => ({
  useAlertsConfigurationState: (props: { setHasUnsavedChanges: (value: boolean) => void }) => ({
    ...stateMock,
    guardedSetHasUnsavedChanges: (value: boolean) => {
      stateMock.guardedSetHasUnsavedChanges(value);
      props.setHasUnsavedChanges(value);
    },
  }),
}));

vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({ loading: () => false }),
}));

vi.mock('../tabs/ThresholdsTab', () => ({
  ThresholdsTab: (props: { setHasUnsavedChanges?: (value: boolean) => void }) => (
    <div data-testid="thresholds-tab">
      <input aria-label="Threshold value" onInput={() => props.setHasUnsavedChanges?.(true)} />
    </div>
  ),
}));
vi.mock('../tabs/DestinationsTab', () => ({
  DestinationsTab: (props: { setHasUnsavedChanges?: (value: boolean) => void }) => (
    <div data-testid="destinations-tab">
      <input aria-label="SMTP server" onInput={() => props.setHasUnsavedChanges?.(true)} />
    </div>
  ),
}));
vi.mock('../tabs/ScheduleTab', () => ({
  ScheduleTab: (props: { setHasUnsavedChanges?: (value: boolean) => void }) => (
    <div data-testid="schedule-tab">
      <input aria-label="Schedule field" onInput={() => props.setHasUnsavedChanges?.(true)} />
    </div>
  ),
}));

import { AlertsConfigurationSurface } from '../AlertsConfigurationSurface';

const baseProps = () => ({
  activeTab: () => 'thresholds' as const,
  allResources: () => [],
  byType: () => [],
  children: () => [],
  activeAlerts: {},
  removeAlerts: vi.fn(),
  setOverviewOverrides: vi.fn(),
  hasUnsavedChanges: () => true,
  setHasUnsavedChanges: vi.fn(),
});

describe('AlertsConfigurationSurface action accessibility', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
    stateMock.isConfigLoaded.mockReturnValue(true);
    stateMock.configLoadError.mockReturnValue(null);
    stateMock.blockedThresholdValidationIssue.mockReturnValue(null);
    stateMock.saveError.mockReturnValue(null);
  });

  it('reserves the measured save bar while editing and releases it on discard', () => {
    const [dirty, setDirty] = createSignal(true);
    let resize: () => void = () => {};
    const disconnect = vi.fn();
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: () => void) {
          resize = callback;
        }
        observe() {}
        disconnect = disconnect;
      },
    );
    try {
      render(() => (
        <div class="app-scroll-shell">
          <AlertsConfigurationSurface {...baseProps()} hasUnsavedChanges={dirty} />
        </div>
      ));
      const bar = screen.getByTestId('alerts-unsaved-changes-bar');
      const shell = bar.closest<HTMLElement>('.app-scroll-shell')!;
      const inset = () => shell.style.getPropertyValue('--pulse-alert-actions-inset');
      shell.getBoundingClientRect = () => new DOMRect(0, 0, 320, 740);
      bar.getBoundingClientRect = () => new DOMRect(12, 560, 296, 100);
      resize();
      expect(inset()).toBe('180px');
      bar.getBoundingClientRect = () => new DOMRect(12, 500.5, 296, 159.5);
      resize();
      expect(inset()).toBe('240px');
      setDirty(false);
      expect(inset()).toBe('');
      expect(disconnect).toHaveBeenCalled();
      window.dispatchEvent(new Event('resize'));
      expect(inset()).toBe('');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('gives Save Changes and Discard buttons touch-safe mobile targets and focus-visible rings', () => {
    render(() => <AlertsConfigurationSurface {...baseProps()} />);

    const save = screen.getByRole('button', { name: 'Save Changes' });
    const discard = screen.getByRole('button', { name: 'Discard' });
    for (const button of [save, discard]) {
      expect(button).toHaveAttribute('type', 'button');
      expect(button.className).toContain('min-h-11');
      expect(button.className).toContain('focus-visible:ring-2');
    }
  });

  it('gives the config-load error Reload button an explicit type and focus-visible ring', () => {
    stateMock.isConfigLoaded.mockReturnValue(false);
    stateMock.configLoadError.mockReturnValue('Failed to load alert configuration');

    render(() => <AlertsConfigurationSurface {...baseProps()} hasUnsavedChanges={() => false} />);

    const reload = screen.getByRole('button', { name: 'Reload settings' });
    expect(reload).toHaveAttribute('type', 'button');
    expect(reload.className).toContain('min-h-11');
    expect(reload.className).toContain('focus-visible:ring-2');
  });

  it.each([
    ['destinations', 'destinations-tab', 'SMTP server'],
    ['thresholds', 'thresholds-tab', 'Threshold value'],
    ['schedule', 'schedule-tab', 'Schedule field'],
  ] as const)(
    'keeps focus on %s inputs when the first edit mounts and later clears the unsaved-changes bar',
    async (tab, tabTestId, inputLabel) => {
      const [hasUnsavedChanges, setHasUnsavedChanges] = createSignal(false);
      const { container } = render(() => (
        <AlertsConfigurationSurface
          {...baseProps()}
          activeTab={() => tab}
          hasUnsavedChanges={hasUnsavedChanges}
          setHasUnsavedChanges={setHasUnsavedChanges}
        />
      ));

      expect(screen.queryByTestId('alerts-unsaved-changes-bar')).not.toBeInTheDocument();

      const activeTabEl = screen.getByTestId(tabTestId);
      const input = screen.getByLabelText(inputLabel) as HTMLInputElement;
      input.focus();
      expect(document.activeElement).toBe(input);

      const movedNodes: Node[] = [];
      const observer = new MutationObserver((records) => {
        for (const record of records) {
          for (const node of record.removedNodes) {
            movedNodes.push(node);
          }
        }
      });
      observer.observe(container, { childList: true, subtree: true });

      try {
        fireEvent.input(input, { target: { value: 's' } });
        await Promise.resolve();
        for (const record of observer.takeRecords()) {
          for (const node of record.removedNodes) {
            movedNodes.push(node);
          }
        }

        expect(screen.getByTestId('alerts-unsaved-changes-bar')).toBeInTheDocument();
        expect(screen.getByTestId('alerts-unsaved-changes-spacer').className).toContain('h-52');
        expect(document.activeElement).toBe(input);
        expect(movedNodes).not.toContain(activeTabEl);

        setHasUnsavedChanges(false);
        await Promise.resolve();
        for (const record of observer.takeRecords()) {
          for (const node of record.removedNodes) {
            movedNodes.push(node);
          }
        }

        expect(screen.queryByTestId('alerts-unsaved-changes-bar')).not.toBeInTheDocument();
        expect(screen.queryByTestId('alerts-unsaved-changes-spacer')).not.toBeInTheDocument();
        expect(document.activeElement).toBe(input);
        expect(movedNodes).not.toContain(activeTabEl);
      } finally {
        observer.disconnect();
      }
    },
  );

  it('shows a direct navigation button in the unsaved-changes bar when saving from Notifications or Schedule is blocked by an invalid threshold pair', () => {
    stateMock.blockedThresholdValidationIssue.mockReturnValue({
      message: 'Mail queue: Queue Crit (1000) must be greater than or equal to Queue Warn (1500).',
      locationLabel: 'Thresholds → Proxmox (Mail Gateways)',
      path: '/alerts/thresholds/proxmox#pmg',
    });

    render(() => <AlertsConfigurationSurface {...baseProps()} activeTab={() => 'destinations'} />);

    const alert = screen.getByTestId('alerts-save-validation-alert');
    expect(alert).toHaveAttribute('role', 'alert');
    expect(alert).toHaveTextContent('Queue Crit (1000)');

    const openBtn = screen.getByRole('button', {
      name: 'Open Thresholds → Proxmox (Mail Gateways)',
    });
    expect(openBtn).toHaveAttribute('type', 'button');
    expect(openBtn.className).toContain('min-h-11');
    fireEvent.click(openBtn);
    expect(navigateMock).toHaveBeenCalledWith('/alerts/thresholds/proxmox#pmg');
  });

  it('navigates and scrolls to Schedule and Notifications sections for non-threshold save blocks', async () => {
    const anchor = document.createElement('div');
    anchor.id = 'email-notifications';
    anchor.scrollIntoView = vi.fn();
    document.body.appendChild(anchor);
    try {
      stateMock.blockedThresholdValidationIssue.mockReturnValue({
        message: 'Enter only the SMTP host name, not a URL or port.',
        locationLabel: 'Notifications → Email',
        path: '/alerts/notifications#email-notifications',
      });

      render(() => <AlertsConfigurationSurface {...baseProps()} activeTab={() => 'schedule'} />);

      const openBtn = screen.getByRole('button', { name: 'Open Notifications → Email' });
      fireEvent.click(openBtn);
      await Promise.resolve();
      expect(navigateMock).toHaveBeenCalledWith('/alerts/notifications#email-notifications');
      expect(anchor.scrollIntoView).toHaveBeenCalledWith({ block: 'start' });
    } finally {
      anchor.remove();
    }
  });

  it('renders a dismissible inline alert inside the unsaved-changes bar when a save fails', () => {
    stateMock.saveError.mockReturnValue(
      'Thresholds and schedule were saved, but notification destinations failed to save: SMTP store unavailable',
    );

    render(() => <AlertsConfigurationSurface {...baseProps()} activeTab={() => 'schedule'} />);

    const alert = screen.getByTestId('alerts-save-error-alert');
    expect(alert).toHaveAttribute('role', 'alert');
    expect(alert).toHaveTextContent(
      'Thresholds and schedule were saved, but notification destinations failed to save: SMTP store unavailable',
    );

    const dismissBtn = screen.getByRole('button', { name: 'Dismiss' });
    expect(dismissBtn).toHaveAttribute('type', 'button');
    expect(dismissBtn.className).toContain('min-h-11');
    fireEvent.click(dismissBtn);
    expect(stateMock.clearSaveError).toHaveBeenCalledTimes(1);
  });

  it('keeps Save Changes enabled and hides DestinationsTab when canManageDestinations is false even if destConfigLoadError is set', () => {
    stateMock.destConfigLoadError.mockReturnValue('Notification settings could not be loaded.');

    const thresholdsView = render(() => (
      <AlertsConfigurationSurface {...baseProps()} canManageDestinations={() => false} />
    ));
    expect(screen.getByRole('button', { name: 'Save Changes' })).not.toBeDisabled();
    thresholdsView.unmount();

    render(() => (
      <AlertsConfigurationSurface
        {...baseProps()}
        activeTab={() => 'destinations'}
        canManageDestinations={() => false}
      />
    ));
    expect(screen.queryByTestId('destinations-tab')).not.toBeInTheDocument();
  });

  it('returns focus to the last field when Discard removes its own bar', async () => {
    const [changed, setChanged] = createSignal(false);
    stateMock.loadAlertConfiguration.mockResolvedValue(undefined);
    render(() => (
      <AlertsConfigurationSurface
        {...baseProps()}
        hasUnsavedChanges={changed}
        setHasUnsavedChanges={setChanged}
      />
    ));
    const field = screen.getByLabelText('Threshold value');
    field.focus();
    fireEvent.input(field, { target: { value: '90' } });
    const discard = screen.getByRole('button', { name: /^Discard/ });
    discard.focus();
    fireEvent.click(discard);
    setChanged(false);
    await vi.waitFor(() => expect(field).toHaveFocus());
  });
});
