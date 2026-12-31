import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import { ThresholdsTableDockerServiceGapSection } from '@/components/Alerts/ThresholdsTableDockerServiceGapSection';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import { ALERT_THRESHOLDS_DOCKER_SERVICE_PRESENTATION } from '@/utils/alertThresholdsPresentation';
import { FACTORY_DOCKER_DEFAULTS } from '@/utils/alertThresholdDefaults';

type DockerDefaultsShape = typeof FACTORY_DOCKER_DEFAULTS;

function renderSection(warn = 10, crit = 50, hostsDisabledInitial = false) {
  const [dockerDefaults, setDockerDefaultsSignal] = createSignal<DockerDefaultsShape>({
    ...FACTORY_DOCKER_DEFAULTS,
    serviceWarnGapPercent: warn,
    serviceCriticalGapPercent: crit,
  });
  const [disableAllDockerHosts, setDisableAllDockerHosts] = createSignal(hostsDisabledInitial);
  const [disableAllDockerServices, setDisableAllDockerServices] = createSignal(false);
  const setHasUnsavedChanges = vi.fn();
  const setDockerDefaults = vi.fn((update: (prev: DockerDefaultsShape) => DockerDefaultsShape) => {
    setDockerDefaultsSignal((prev) => update(prev));
  });
  const presentation = ALERT_THRESHOLDS_DOCKER_SERVICE_PRESENTATION;

  const props = {
    state: {
      dockerServicePresentation: presentation,
      serviceWarnInputId: 'docker-service-warn-gap',
      serviceCriticalInputId: 'docker-service-critical-gap',
      serviceGapValidationMessage: () => {
        const current = dockerDefaults();
        return current.serviceCriticalGapPercent > 0 &&
          current.serviceWarnGapPercent > current.serviceCriticalGapPercent
          ? presentation.gapValidationMessage
          : '';
      },
    },
    tableProps: {
      get dockerDefaults() {
        return dockerDefaults();
      },
      setDockerDefaults,
      disableAllDockerHosts,
      disableAllDockerServices,
      setDisableAllDockerServices,
      setHasUnsavedChanges,
    },
  } as unknown as ThresholdsTableSectionProps;

  const utils = render(() => <ThresholdsTableDockerServiceGapSection {...props} />);
  return {
    ...utils,
    dockerDefaults,
    setDockerDefaultsSignal,
    setDisableAllDockerHosts,
    setHasUnsavedChanges,
  };
}

afterEach(cleanup);

describe('ThresholdsTableDockerServiceGapSection', () => {
  it('clamps gap inputs to 1..100 with immediate DOM sync, status feedback, and touch-safe sizing', () => {
    const { dockerDefaults } = renderSection(10, 50);

    const warnInput = screen.getByLabelText('Warning gap %') as HTMLInputElement;
    const critInput = screen.getByLabelText('Critical gap %') as HTMLInputElement;
    expect(warnInput.className).toContain('min-h-11');
    expect(critInput.className).toContain('min-h-11');

    fireEvent.input(warnInput, { target: { value: '0' } });
    expect(dockerDefaults().serviceWarnGapPercent).toBe(1);
    expect(warnInput.value).toBe('1');
    expect(screen.getByText('Adjusted to 1% (allowed: 1 to 100%).')).toBeInTheDocument();

    fireEvent.input(critInput, { target: { value: '150' } });
    expect(dockerDefaults().serviceCriticalGapPercent).toBe(100);
    expect(critInput.value).toBe('100');
    expect(screen.getByText('Adjusted to 100% (allowed: 1 to 100%).')).toBeInTheDocument();

    fireEvent.input(critInput, { target: { value: '60' } });
    expect(screen.queryByText('Adjusted to 100% (allowed: 1 to 100%).')).toBeNull();
  });

  it('preserves empty backspace editing until blur and does not mutate warning while typing critical character by character', () => {
    const { dockerDefaults, setHasUnsavedChanges } = renderSection(10, 50);

    const critInput = screen.getByLabelText('Critical gap %') as HTMLInputElement;
    critInput.value = '';
    fireEvent.input(critInput, { target: { value: '' } });
    expect(critInput.value).toBe('');
    expect(dockerDefaults().serviceCriticalGapPercent).toBe(50);
    expect(setHasUnsavedChanges).not.toHaveBeenCalled();

    fireEvent.blur(critInput);
    expect(critInput.value).toBe('50');

    // Type "75" character by character into Critical: intermediate "7" (< 10) must not alter Warning (10).
    fireEvent.input(critInput, { target: { value: '7' } });
    expect(dockerDefaults().serviceWarnGapPercent).toBe(10);
    expect(dockerDefaults().serviceCriticalGapPercent).toBe(7);
    expect(screen.getByRole('alert')).toBeInTheDocument();

    fireEvent.input(critInput, { target: { value: '75' } });
    expect(dockerDefaults().serviceWarnGapPercent).toBe(10);
    expect(dockerDefaults().serviceCriticalGapPercent).toBe(75);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('surfaces role=alert with aria-invalid and one-click quick fixes for inverted gaps', () => {
    const { dockerDefaults } = renderSection(10, 50);

    const warnInput = screen.getByLabelText('Warning gap %') as HTMLInputElement;
    const critInput = screen.getByLabelText('Critical gap %') as HTMLInputElement;

    fireEvent.input(warnInput, { target: { value: '6' } });
    fireEvent.input(warnInput, { target: { value: '65' } });
    expect(dockerDefaults().serviceWarnGapPercent).toBe(65);
    expect(dockerDefaults().serviceCriticalGapPercent).toBe(50);
    expect(warnInput).toHaveAttribute('aria-invalid', 'true');
    expect(critInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Critical gap must be greater than or equal to the warning gap when enabled.',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Set critical to 65%' }));
    expect(dockerDefaults().serviceCriticalGapPercent).toBe(65);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(warnInput).not.toHaveAttribute('aria-invalid');
  });

  it('clears stale clamp notices when docker defaults reset externally', () => {
    const { setDockerDefaultsSignal } = renderSection(10, 50);

    const warnInput = screen.getByLabelText('Warning gap %') as HTMLInputElement;
    const critInput = screen.getByLabelText('Critical gap %') as HTMLInputElement;

    fireEvent.input(warnInput, { target: { value: '0' } });
    fireEvent.input(critInput, { target: { value: '150' } });
    expect(screen.getByText('Adjusted to 1% (allowed: 1 to 100%).')).toBeInTheDocument();
    expect(screen.getByText('Adjusted to 100% (allowed: 1 to 100%).')).toBeInTheDocument();

    setDockerDefaultsSignal((prev) => ({
      ...prev,
      serviceWarnGapPercent: 10,
      serviceCriticalGapPercent: 50,
    }));
    expect(warnInput.value).toBe('10');
    expect(critInput.value).toBe('50');
    expect(screen.queryByText('Adjusted to 1% (allowed: 1 to 100%).')).toBeNull();
    expect(screen.queryByText('Adjusted to 100% (allowed: 1 to 100%).')).toBeNull();
  });

  it('shows service alerts as off and locked when all Docker alerts are disabled (#7984 parity)', () => {
    const { setDisableAllDockerHosts, setHasUnsavedChanges } = renderSection(10, 50, true);

    const toggle = screen.getByRole('button', { pressed: false });
    expect(toggle).toBeDisabled();
    expect(screen.getByRole('status')).toHaveTextContent(
      'Swarm service alerts are off while all Docker alerts are disabled under Container Runtimes.',
    );

    fireEvent.click(toggle);
    expect(setHasUnsavedChanges).not.toHaveBeenCalled();

    setDisableAllDockerHosts(false);
    expect(screen.getByRole('button', { pressed: true })).not.toBeDisabled();
    expect(screen.queryByRole('status')).toBeNull();
  });
});
