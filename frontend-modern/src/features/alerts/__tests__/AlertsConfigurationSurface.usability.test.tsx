import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

const stateMock = vi.hoisted(() => ({
  isConfigLoaded: vi.fn(() => true),
  configLoadError: vi.fn((): string | null => null),
  destConfigLoadError: vi.fn((): string | null => null),
  isReloadingConfig: vi.fn(() => false),
  isLoadingDestinations: vi.fn(() => false),
  isSavingConfig: vi.fn(() => false),
  loadAlertConfiguration: vi.fn(),
  saveAlertConfiguration: vi.fn(),
  emailConfig: vi.fn(() => ({ enabled: false })),
  appriseConfig: vi.fn(() => ({ enabled: false })),
  webhooks: vi.fn(() => []),
}));

vi.mock('../useAlertsConfigurationState', () => ({
  useAlertsConfigurationState: () => stateMock,
}));

vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({ loading: () => false }),
}));

vi.mock('../tabs/ThresholdsTab', () => ({
  ThresholdsTab: () => <div data-testid="thresholds-tab" />,
}));
vi.mock('../tabs/DestinationsTab', () => ({
  DestinationsTab: () => <div data-testid="destinations-tab" />,
}));
vi.mock('../tabs/ScheduleTab', () => ({ ScheduleTab: () => <div data-testid="schedule-tab" /> }));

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
  alertsActivationState: () => null,
  alertsActivationConfig: () => null,
  setAlertsActivationState: vi.fn(),
});

describe('AlertsConfigurationSurface action accessibility', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
    stateMock.isConfigLoaded.mockReturnValue(true);
    stateMock.configLoadError.mockReturnValue(null);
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
});
