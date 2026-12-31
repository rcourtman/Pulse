import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

const mockIsMobile = vi.fn(() => false);

vi.mock('@/hooks/useBreakpoint', () => ({
  useBreakpoint: () => ({ isMobile: mockIsMobile }),
}));

import { ThresholdsTableDockerHostsSection } from '../ThresholdsTableDockerHostsSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';

function makeSectionProps(overrides: {
  disableAllDockerHosts?: () => boolean;
  setDisableAllDockerHosts?: (value: boolean) => void;
  disableAllDockerHostsOffline: () => boolean;
  setDisableAllDockerHostsOffline: (value: boolean) => void;
  setHasUnsavedChanges: (value: boolean) => void;
  canWritePolicy?: () => boolean;
}): ThresholdsTableSectionProps {
  return {
    state: {
      hasSection: (id: string) => id === 'dockerHosts',
      sectionTitles: { dockerHosts: 'Container Runtimes' },
      dockerHostsWithOverrides: () => [
        {
          id: 'docker-host-1',
          name: 'docker-prod-01',
          type: 'dockerHost',
          editable: false,
          disabled: false,
          disableConnectivity: true,
          hasOverride: false,
          thresholds: {},
          defaults: {},
        },
      ],
      isCollapsed: () => false,
      toggleSection: vi.fn(),
      registerSection: () => () => {},
      CONTAINER_RUNTIMES_FILTER_EMPTY_STATE: 'No container runtimes match your filter.',
      startEditing: vi.fn(),
      saveEdit: vi.fn(),
      cancelEdit: vi.fn(),
      removeOverride: vi.fn(),
      toggleNodeConnectivity: vi.fn(),
      editingId: () => null,
      editingThresholds: () => ({}),
      setEditingThresholds: vi.fn(),
      editingNote: () => '',
      setEditingNote: vi.fn(),
      hasActiveAlert: () => false,
    } as unknown as ThresholdsTableSectionProps['state'],
    tableProps: {
      containerRuntimes: [],
      activeAlerts: {},
      canWritePolicy: overrides.canWritePolicy,
      disableAllDockerHosts: overrides.disableAllDockerHosts ?? (() => false),
      setDisableAllDockerHosts: overrides.setDisableAllDockerHosts ?? vi.fn(),
      disableAllDockerHostsOffline: overrides.disableAllDockerHostsOffline,
      setDisableAllDockerHostsOffline: overrides.setDisableAllDockerHostsOffline,
      setHasUnsavedChanges: overrides.setHasUnsavedChanges,
    } as unknown as ThresholdsTableSectionProps['tableProps'],
  };
}

describe('ThresholdsTableDockerHostsSection', () => {
  afterEach(() => {
    cleanup();
    vi.clearAllMocks();
    mockIsMobile.mockReturnValue(false);
  });

  it.each([false, true])(
    'exposes the global Offline alerts default toggle and marks unsaved changes (mobile=%s)',
    (mobile) => {
      mockIsMobile.mockReturnValue(mobile);
      const [offlineDisabled, setOfflineDisabled] = createSignal(false);
      const setDisableAllDockerHostsOffline = vi.fn((next: boolean) => setOfflineDisabled(next));
      const setHasUnsavedChanges = vi.fn();

      render(() => (
        <ThresholdsTableDockerHostsSection
          {...makeSectionProps({
            disableAllDockerHostsOffline: offlineDisabled,
            setDisableAllDockerHostsOffline,
            setHasUnsavedChanges,
          })}
        />
      ));

      const globalOfflineToggle = screen.getByRole('button', {
        name: /Offline alerts default/i,
      });
      expect(globalOfflineToggle.textContent?.trim()).toBe('On');

      fireEvent.click(globalOfflineToggle);

      expect(setDisableAllDockerHostsOffline).toHaveBeenCalledWith(true);
      expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
      expect(
        screen.getByRole('button', { name: /Offline alerts default/i }).textContent?.trim(),
      ).toBe('Off');
    },
  );

  it('shows a re-enable control and disables Offline alerts default when all Docker alerts are disabled', () => {
    const [hostsDisabled, setHostsDisabled] = createSignal(true);
    const setDisableAllDockerHosts = vi.fn((next: boolean) => setHostsDisabled(next));
    const setHasUnsavedChanges = vi.fn();

    render(() => (
      <ThresholdsTableDockerHostsSection
        {...makeSectionProps({
          disableAllDockerHosts: hostsDisabled,
          setDisableAllDockerHosts,
          disableAllDockerHostsOffline: () => false,
          setDisableAllDockerHostsOffline: vi.fn(),
          setHasUnsavedChanges,
        })}
      />
    ));

    expect(screen.getByRole('status')).toHaveTextContent(
      /All Docker alerts \(runtimes, containers, update alerts, and Swarm services\) are disabled\./,
    );
    const offlineToggle = screen.getByRole('button', { name: /Offline alerts default/i });
    expect(offlineToggle).toBeDisabled();
    expect(offlineToggle.textContent?.trim()).toBe('Off');

    fireEvent.click(screen.getByRole('button', { name: 'Re-enable Docker alerts' }));
    expect(setDisableAllDockerHosts).toHaveBeenCalledWith(false);
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
    expect(screen.queryByRole('button', { name: 'Re-enable Docker alerts' })).toBeNull();
    expect(screen.getByRole('button', { name: /Offline alerts default/i })).not.toBeDisabled();
  });

  it('hides the re-enable action in read-only mode', () => {
    render(() => (
      <ThresholdsTableDockerHostsSection
        {...makeSectionProps({
          disableAllDockerHosts: () => true,
          disableAllDockerHostsOffline: () => false,
          setDisableAllDockerHostsOffline: vi.fn(),
          setHasUnsavedChanges: vi.fn(),
          canWritePolicy: () => false,
        })}
      />
    ));

    expect(screen.getByRole('status')).toHaveTextContent(/All Docker alerts/);
    expect(screen.queryByRole('button', { name: 'Re-enable Docker alerts' })).toBeNull();
  });
});
