import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { ThresholdsTableSMARTDefaultsCard } from '../ThresholdsTableSMARTDefaultsCard';
import { ALERT_THRESHOLDS_DIMMED_CLASS } from '@/utils/alertResourceTablePresentation';

afterEach(cleanup);

describe('ThresholdsTableSMARTDefaultsCard', () => {
  it('updates health, counter, and percentage defaults and marks the form dirty', async () => {
    const [agentDefaults, setAgentDefaults] = createSignal<Record<string, number | undefined>>({
      smartHealthFailure: 1,
      smartPending: 1,
      smartLifeWarning: 10,
    });
    const setHasUnsavedChanges = vi.fn();

    render(() => (
      <ThresholdsTableSMARTDefaultsCard
        state={{} as never}
        tableProps={
          {
            get agentDefaults() {
              return agentDefaults();
            },
            setAgentDefaults,
            setHasUnsavedChanges,
          } as never
        }
      />
    ));

    const toggle = screen.getByLabelText('Alert on failed SMART health status');
    expect(toggle.getAttribute('aria-pressed')).toBe('true');

    await fireEvent.click(toggle);
    await fireEvent.input(screen.getByLabelText('Pending sectors threshold'), {
      target: { value: '4' },
    });
    await fireEvent.input(screen.getByLabelText('Life remaining warning percentage'), {
      target: { value: '25' },
    });

    expect(toggle.getAttribute('aria-pressed')).toBe('false');
    expect(agentDefaults().smartHealthFailure).toBe(0);
    expect(agentDefaults().smartPending).toBe(4);
    expect(agentDefaults().smartLifeWarning).toBe(25);
    expect(setHasUnsavedChanges).toHaveBeenCalledTimes(3);
  });

  it('clamps negative counters and percentages above 100 immediately with status feedback', async () => {
    const [agentDefaults, setAgentDefaults] = createSignal<Record<string, number | undefined>>({});

    render(() => (
      <ThresholdsTableSMARTDefaultsCard
        state={{} as never}
        tableProps={
          {
            get agentDefaults() {
              return agentDefaults();
            },
            setAgentDefaults,
            setHasUnsavedChanges: vi.fn(),
          } as never
        }
      />
    ));

    const mediaInput = screen.getByLabelText('Media errors threshold') as HTMLInputElement;
    const spareInput = screen.getByLabelText('NVMe spare warning percentage') as HTMLInputElement;

    await fireEvent.input(mediaInput, { target: { value: '-3' } });
    await fireEvent.input(spareInput, { target: { value: '120' } });

    expect(agentDefaults().smartMediaErrors).toBe(0);
    expect(agentDefaults().smartSpareWarning).toBe(100);
    expect(mediaInput.value).toBe('0');
    expect(spareInput.value).toBe('100');
    expect(screen.getByText('Adjusted to 0 (minimum: 0).')).toBeInTheDocument();
    expect(screen.getByText('Adjusted to 100% (allowed: 0 to 100%).')).toBeInTheDocument();

    await fireEvent.input(spareInput, { target: { value: '25' } });
    expect(screen.queryByText('Adjusted to 100% (allowed: 0 to 100%).')).toBeNull();
  });

  it('clears stale clamp notices when agent defaults reset externally', async () => {
    const [agentDefaults, setAgentDefaults] = createSignal<Record<string, number | undefined>>({
      smartLifeWarning: 10,
      smartSpareWarning: 20,
    });

    render(() => (
      <ThresholdsTableSMARTDefaultsCard
        state={{} as never}
        tableProps={
          {
            get agentDefaults() {
              return agentDefaults();
            },
            setAgentDefaults,
            setHasUnsavedChanges: vi.fn(),
          } as never
        }
      />
    ));

    const lifeInput = screen.getByLabelText(
      'Life remaining warning percentage',
    ) as HTMLInputElement;
    await fireEvent.input(lifeInput, { target: { value: '150' } });
    expect(screen.getByText('Adjusted to 100% (allowed: 0 to 100%).')).toBeInTheDocument();

    setAgentDefaults({ smartLifeWarning: 10, smartSpareWarning: 20 });
    expect(lifeInput.value).toBe('10');
    expect(screen.queryByText('Adjusted to 100% (allowed: 0 to 100%).')).toBeNull();
  });

  it('shows inline alert, aria-invalid, quick fixes, and equal-tier notice for inverted SMART pairs without mutating warning mid-type', async () => {
    const [agentDefaults, setAgentDefaults] = createSignal<Record<string, number | undefined>>({
      smartLifeWarning: 10,
      smartLifeCritical: 5,
      smartSpareWarning: 20,
      smartSpareCritical: 10,
    });
    const setHasUnsavedChanges = vi.fn();

    render(() => (
      <ThresholdsTableSMARTDefaultsCard
        state={{} as never}
        tableProps={
          {
            get agentDefaults() {
              return agentDefaults();
            },
            setAgentDefaults,
            setHasUnsavedChanges,
          } as never
        }
      />
    ));

    const lifeWarnInput = screen.getByLabelText(
      'Life remaining warning percentage',
    ) as HTMLInputElement;
    const lifeCritInput = screen.getByLabelText(
      'Life remaining critical percentage',
    ) as HTMLInputElement;

    // Simulate select-all + typing "20" character by character.
    await fireEvent.input(lifeCritInput, { target: { value: '' } });
    await fireEvent.input(lifeCritInput, { target: { value: '2' } });
    expect(agentDefaults().smartLifeWarning).toBe(10);
    expect(agentDefaults().smartLifeCritical).toBe(2);

    await fireEvent.input(lifeCritInput, { target: { value: '20' } });
    expect(agentDefaults().smartLifeWarning).toBe(10);
    expect(agentDefaults().smartLifeCritical).toBe(20);
    expect(lifeWarnInput).toHaveAttribute('aria-invalid', 'true');
    expect(lifeCritInput).toHaveAttribute('aria-invalid', 'true');
    expect(screen.getByRole('alert')).toHaveTextContent('Life remaining: warning (10%)');

    await fireEvent.click(screen.getByRole('button', { name: 'Raise warning to 20%' }));
    expect(agentDefaults().smartLifeWarning).toBe(20);
    expect(agentDefaults().smartLifeCritical).toBe(20);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(lifeWarnInput).not.toHaveAttribute('aria-invalid');
    expect(screen.getByRole('status')).toHaveTextContent(
      'Life remaining warning and critical are both 20%',
    );
  });

  it('preserves saved numeric values while clearing an input and restores on blur', async () => {
    const [agentDefaults, setAgentDefaults] = createSignal<Record<string, number | undefined>>({
      smartPending: 5,
      smartLifeWarning: 20,
    });
    const setHasUnsavedChanges = vi.fn();

    render(() => (
      <ThresholdsTableSMARTDefaultsCard
        state={{} as never}
        tableProps={
          {
            get agentDefaults() {
              return agentDefaults();
            },
            setAgentDefaults,
            setHasUnsavedChanges,
          } as never
        }
      />
    ));

    const pendingInput = screen.getByLabelText('Pending sectors threshold') as HTMLInputElement;
    pendingInput.value = '';
    await fireEvent.input(pendingInput, { target: { value: '' } });

    expect(agentDefaults().smartPending).toBe(5);
    expect(setHasUnsavedChanges).not.toHaveBeenCalled();

    await fireEvent.blur(pendingInput);
    expect(pendingInput.value).toBe('5');

    await fireEvent.input(pendingInput, { target: { value: '0' } });
    expect(agentDefaults().smartPending).toBe(0);
    expect(setHasUnsavedChanges).toHaveBeenCalledTimes(1);
  });

  it('uses themed border and input tokens with no undefined DaisyUI classes', () => {
    const [agentDefaults, setAgentDefaults] = createSignal<Record<string, number | undefined>>({
      smartHealthFailure: 1,
    });

    const { container } = render(() => (
      <ThresholdsTableSMARTDefaultsCard
        state={{} as never}
        tableProps={
          {
            get agentDefaults() {
              return agentDefaults();
            },
            setAgentDefaults,
            setHasUnsavedChanges: vi.fn(),
          } as never
        }
      />
    ));

    const html = container.innerHTML;
    expect(html).not.toContain('border-base-300');
    expect(html).not.toContain('input-bordered');
    expect(html).not.toContain('toggle-warning');
    expect(html).not.toContain('text-warning');
    expect(container.querySelector('section')?.className).toContain('border-border');
    expect(screen.getByLabelText('Reallocated sectors threshold').className).toContain(
      'border-border',
    );
  });

  it('shows a disabled badge and paused status notice when all machine alerts are disabled', () => {
    const [disableAllAgents, setDisableAllAgents] = createSignal(true);
    const [agentDefaults, setAgentDefaults] = createSignal<Record<string, number | undefined>>({
      smartHealthFailure: 1,
      smartPending: 2,
    });

    const { container } = render(() => (
      <ThresholdsTableSMARTDefaultsCard
        state={{} as never}
        tableProps={
          {
            disableAllAgents,
            get agentDefaults() {
              return agentDefaults();
            },
            setAgentDefaults,
            setHasUnsavedChanges: vi.fn(),
          } as never
        }
      />
    ));

    expect(screen.getByText('Disabled')).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent(
      'SMART alert rules are paused while all machine alerts are disabled.',
    );
    expect(container.querySelector('section')?.className).toContain(ALERT_THRESHOLDS_DIMMED_CLASS);

    setDisableAllAgents(false);
    expect(screen.queryByText('Disabled')).toBeNull();
    expect(screen.queryByRole('status')).toBeNull();
    expect(container.querySelector('section')?.className).not.toContain(
      ALERT_THRESHOLDS_DIMMED_CLASS,
    );
  });
});
