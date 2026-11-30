import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { ThresholdsTableSMARTDefaultsCard } from '../ThresholdsTableSMARTDefaultsCard';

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

  it('clamps negative counters and percentages above 100 and normalizes display on blur', async () => {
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

    await fireEvent.blur(mediaInput);
    await fireEvent.blur(spareInput);
    expect(mediaInput.value).toBe('0');
    expect(spareInput.value).toBe('100');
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
});
