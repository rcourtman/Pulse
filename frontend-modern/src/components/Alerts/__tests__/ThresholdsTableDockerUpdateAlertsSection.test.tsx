import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import { ThresholdsTableDockerUpdateAlertsSection } from '@/components/Alerts/ThresholdsTableDockerUpdateAlertsSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import { ALERT_THRESHOLDS_DOCKER_UPDATE_PRESENTATION } from '@/utils/alertThresholdsPresentation';
import { FACTORY_DOCKER_DEFAULTS } from '@/utils/alertThresholdDefaults';

type DockerDefaultsShape = typeof FACTORY_DOCKER_DEFAULTS;

// The card owns the only UI lever for updateAlertDelayHours (#1545): the
// toggle must write -1 (off) — never 0, which the backend resets to 24 —
// and restore the previous positive delay when re-enabled.
function renderSection(
  initialDelayHours: number,
  overrides: { hostsDisabled?: boolean; containersDisabled?: boolean } = {},
) {
  const [dockerDefaults, setDockerDefaultsSignal] = createSignal<DockerDefaultsShape>({
    ...FACTORY_DOCKER_DEFAULTS,
    updateAlertDelayHours: initialDelayHours,
  });
  const [disableAllDockerHosts, setDisableAllDockerHosts] = createSignal(
    overrides.hostsDisabled ?? false,
  );
  const [disableAllDockerContainers, setDisableAllDockerContainers] = createSignal(
    overrides.containersDisabled ?? false,
  );
  const setHasUnsavedChanges = vi.fn();
  const setDockerDefaults = vi.fn((update: (prev: DockerDefaultsShape) => DockerDefaultsShape) => {
    setDockerDefaultsSignal((prev) => update(prev));
  });

  const props = {
    state: {
      dockerUpdatePresentation: ALERT_THRESHOLDS_DOCKER_UPDATE_PRESENTATION,
      dockerUpdateDelayInputId: 'docker-update-alert-delay',
    },
    tableProps: {
      get dockerDefaults() {
        return dockerDefaults();
      },
      disableAllDockerHosts,
      disableAllDockerContainers,
      setDockerDefaults,
      setHasUnsavedChanges,
    },
  } as unknown as ThresholdsTableSectionProps;

  const utils = render(() => <ThresholdsTableDockerUpdateAlertsSection {...props} />);
  return {
    ...utils,
    dockerDefaults,
    setDockerDefaultsSignal,
    setDisableAllDockerHosts,
    setDisableAllDockerContainers,
    setHasUnsavedChanges,
  };
}

afterEach(cleanup);

describe('ThresholdsTableDockerUpdateAlertsSection', () => {
  it('renders the delay input while enabled and hides it when off', () => {
    const { dockerDefaults } = renderSection(24);

    const input = screen.getByLabelText('Delay (hours)') as HTMLInputElement;
    expect(input.value).toBe('24');

    fireEvent.click(screen.getByRole('button', { pressed: true }));

    expect(dockerDefaults().updateAlertDelayHours).toBe(-1);
    expect(screen.queryByLabelText('Delay (hours)')).toBeNull();
  });

  it('saves -1 on toggle off and restores the prior delay on toggle on', () => {
    const { dockerDefaults, setHasUnsavedChanges } = renderSection(48);

    const toggle = screen.getByRole('button', { pressed: true });
    fireEvent.click(toggle);
    expect(dockerDefaults().updateAlertDelayHours).toBe(-1);

    fireEvent.click(toggle);
    expect(dockerDefaults().updateAlertDelayHours).toBe(48);
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
  });

  it('falls back to the factory delay when enabling from a persisted off state', () => {
    const { dockerDefaults } = renderSection(-1);

    expect(screen.queryByLabelText('Delay (hours)')).toBeNull();

    fireEvent.click(screen.getByRole('button', { pressed: false }));
    expect(dockerDefaults().updateAlertDelayHours).toBe(
      FACTORY_DOCKER_DEFAULTS.updateAlertDelayHours,
    );
  });

  it('clamps delay input edits to a positive whole number of hours with immediate status feedback', () => {
    const { dockerDefaults } = renderSection(24);

    const input = screen.getByLabelText('Delay (hours)') as HTMLInputElement;
    expect(input.className).toContain('min-h-11');

    fireEvent.input(input, { target: { value: '0' } });
    // 0 would read as "unset" server-side and silently become 24; the input
    // clamps to the minimum positive delay instead and updates DOM immediately.
    expect(dockerDefaults().updateAlertDelayHours).toBe(1);
    expect(input.value).toBe('1');
    expect(screen.getByRole('status')).toHaveTextContent('Adjusted to 1 hour (minimum: 1 hour).');

    fireEvent.input(input, { target: { value: '7' } });
    fireEvent.input(input, { target: { value: '72' } });
    expect(dockerDefaults().updateAlertDelayHours).toBe(72);
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('preserves empty backspace editing without clobbering state and restores on blur', () => {
    const { dockerDefaults, setHasUnsavedChanges } = renderSection(24);

    const input = screen.getByLabelText('Delay (hours)') as HTMLInputElement;
    input.value = '';
    fireEvent.input(input, { target: { value: '' } });

    expect(input.value).toBe('');
    expect(dockerDefaults().updateAlertDelayHours).toBe(24);
    expect(setHasUnsavedChanges).not.toHaveBeenCalled();

    fireEvent.blur(input);
    expect(input.value).toBe('24');
  });

  it('clears stale clamp notice and syncs remembered delay on external defaults updates', () => {
    const { dockerDefaults, setDockerDefaultsSignal } = renderSection(24);

    const input = screen.getByLabelText('Delay (hours)') as HTMLInputElement;
    fireEvent.input(input, { target: { value: '0' } });
    expect(screen.getByRole('status')).toHaveTextContent('Adjusted to 1 hour (minimum: 1 hour).');

    // Editing an unrelated dockerDefaults field must not clear this field's clamp notice.
    setDockerDefaultsSignal((prev) => ({ ...prev, serviceCriticalGapPercent: 80 }));
    expect(screen.getByRole('status')).toHaveTextContent('Adjusted to 1 hour (minimum: 1 hour).');

    setDockerDefaultsSignal((prev) => ({ ...prev, updateAlertDelayHours: 72 }));
    expect(input.value).toBe('72');
    expect(screen.queryByRole('status')).toBeNull();

    // Toggling off and back on restores the externally loaded delay (72h), not the initial 24h.
    const toggle = screen.getByRole('button', { pressed: true });
    fireEvent.click(toggle);
    expect(dockerDefaults().updateAlertDelayHours).toBe(-1);
    fireEvent.click(toggle);
    expect(dockerDefaults().updateAlertDelayHours).toBe(72);
  });

  it('notes when update alerts are paused by disabled Docker host or container alerts (#7984 parity)', () => {
    const { setDisableAllDockerHosts, setDisableAllDockerContainers } = renderSection(24, {
      hostsDisabled: true,
    });

    expect(screen.getByRole('status')).toHaveTextContent(
      'Container update alerts are paused while all Docker alerts are disabled under Container Runtimes.',
    );

    setDisableAllDockerHosts(false);
    setDisableAllDockerContainers(true);
    expect(screen.getByRole('status')).toHaveTextContent(
      'Container update alerts are paused while container alerts are disabled.',
    );

    setDisableAllDockerContainers(false);
    expect(screen.queryByRole('status')).toBeNull();
  });
});
