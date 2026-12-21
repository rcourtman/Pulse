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
  disableAllDockerHostsOffline: () => boolean;
  setDisableAllDockerHostsOffline: (value: boolean) => void;
  setHasUnsavedChanges: (value: boolean) => void;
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
      disableAllDockerHosts: () => false,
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
});
