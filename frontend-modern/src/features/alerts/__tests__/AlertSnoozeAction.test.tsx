import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Alert } from '@/types/api';
import { eventBus } from '@/stores/events';
import type { SnoozeResult } from '../useAlertSnoozeState';
import type { AlertOverviewState } from '../useAlertOverviewState';
import type { AlertIncidentTimelineState } from '../useAlertIncidentTimelineState';

import { RELATIVE_TIME_TICK_MS } from '@/utils/relativeTimeClock';
import { AlertSnoozeAction } from '../AlertSnoozeAction';

function makeAlert(): Alert {
  return {
    id: 'cpu:vm/100',
    type: 'cpu',
    level: 'critical',
    resourceId: 'vm/100',
    resourceName: 'vm-100',
    message: 'CPU is critical',
    startTime: '2026-08-27T11:00:00Z',
    acknowledged: false,
  } as Alert;
}

function makeSnoozedAlert(): Alert {
  return {
    ...makeAlert(),
    operationalRecord: {
      id: 'alert:cpu:vm/100',
      canonicalSpecId: 'cpu',
      subjectResourceId: 'vm/100',
      state: 'suppressed',
      severity: 'critical',
      firstObservedAt: '2026-08-27T11:00:00Z',
      lastObservedAt: '2026-08-27T11:59:00Z',
      stateChangedAt: new Date(Date.now() - 60_000).toISOString(),
      evidenceIds: [],
      causeKey: 'cpu:vm/100',
      relatedResourceIds: [],
      suppression: {
        at: new Date(Date.now() - 60_000).toISOString(),
        by: 'admin',
        reason: 'user_snooze',
        expiresAt: new Date(Date.now() + 3_600_000).toISOString(),
      },
    },
  };
}

describe('AlertSnoozeAction', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it('uses accessible targets and prevents duplicate preset submission', async () => {
    let finishSnooze: (() => void) | undefined;
    const handleSnooze = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finishSnooze = resolve;
        }),
    );
    const loadIncidentTimeline = vi.fn().mockResolvedValue(undefined);
    const state = {
      snoozeProcessingAlerts: () => new Set<string>(),
      processingAlerts: () => new Set<string>(),
      handleSnooze,
      handleUnsnooze: vi.fn(),
    } as unknown as AlertOverviewState;
    const timelineState = {
      expandedIncidents: () => new Set(['cpu:vm/100']),
      loadIncidentTimeline,
    } as unknown as AlertIncidentTimelineState;

    render(() => (
      <AlertSnoozeAction alert={makeAlert()} state={state} timelineState={timelineState} />
    ));

    const trigger = screen.getByRole('button', { name: 'Snooze' });
    expect(trigger).toHaveAttribute('type', 'button');
    expect(trigger).toHaveClass('min-h-11', 'focus:ring-2');
    trigger.focus();
    fireEvent.click(trigger);

    const dialog = screen.getByRole('dialog', { name: 'Snooze this alert' });
    expect(within(dialog).getByText('vm-100 · CPU')).toHaveClass('wrap-anywhere');
    const oneHour = within(dialog).getByRole('button', { name: /^For 1 hour\b/ });
    expect(oneHour).toHaveClass(
      'min-h-11',
      'focus:ring-2',
      'hover:border-blue-500',
      'hover:bg-blue-50/70',
      'dark:hover:border-blue-400',
      'dark:hover:bg-blue-950/30',
    );
    expect(oneHour).not.toHaveClass('hover:border-primary', 'hover:bg-primary/5');
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveClass(
      'min-h-11',
      'focus:ring-2',
    );

    oneHour.focus();
    fireEvent.click(oneHour);
    expect(handleSnooze).toHaveBeenCalledOnce();
    expect(oneHour).toHaveFocus();
    expect(oneHour).toBeEnabled();
    expect(oneHour).toHaveAttribute('aria-disabled', 'true');
    expect(within(dialog).getByRole('button', { name: /^For 2 hours/ })).toBeDisabled();
    expect(oneHour.parentElement).toHaveAttribute('aria-busy', 'true');
    fireEvent.click(oneHour);
    expect(handleSnooze).toHaveBeenCalledOnce();

    finishSnooze?.();
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(trigger).toHaveFocus();
    expect(loadIncidentTimeline).toHaveBeenCalledWith(
      'cpu:vm/100',
      'cpu:vm/100',
      '2026-08-27T11:00:00Z',
    );
  });

  it('keeps the last save result with the current control and clears it on retry', async () => {
    const [alert, setAlert] = createSignal(makeAlert());
    let fail = true;
    const handleSnooze = vi.fn(
      async (_alert: Alert, _until: Date, show: (outcome: SnoozeResult) => boolean) => {
        if (fail) {
          show({ kind: 'error', message: 'Snooze failed. Try again.' });
          throw new Error('offline');
        }
        setAlert(makeSnoozedAlert());
        show({ kind: 'success', message: 'Snoozed until noon' });
      },
    );
    const state = {
      snoozeProcessingAlerts: () => new Set<string>(),
      processingAlerts: () => new Set<string>(),
      handleSnooze,
    } as unknown as AlertOverviewState;
    const timelineState = {
      expandedIncidents: () => new Set<string>(),
    } as unknown as AlertIncidentTimelineState;
    render(() => <AlertSnoozeAction alert={alert()} state={state} timelineState={timelineState} />);
    fireEvent.click(screen.getByRole('button', { name: 'Snooze' }));
    const dialog = screen.getByRole('dialog');
    const choice = within(dialog).getByRole('button', { name: /^For 1 hour/ });
    choice.focus();
    fireEvent.click(choice);
    await waitFor(() => expect(choice).not.toHaveAttribute('aria-disabled', 'true'));
    expect(screen.getByRole('alert')).toHaveTextContent('Snooze failed. Try again.');
    expect(dialog).toContainElement(screen.getByRole('alert'));
    expect(choice).toHaveFocus();
    fail = false;
    fireEvent.click(choice);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('status')).toHaveTextContent('Snoozed until noon');
    expect(screen.getByRole('status')).toHaveClass('sr-only');
    setAlert(makeAlert());
    expect(screen.getByRole('status')).toBeEmptyDOMElement();
  });

  it('keeps Resume focusable and blocks repeat actions while saving', async () => {
    const [alert, setAlert] = createSignal(makeSnoozedAlert());
    const [pending, setPending] = createSignal(new Set<string>());
    let finish!: () => void;
    const handleUnsnooze = vi.fn(async () => {
      setPending(new Set([alert().id]));
      setAlert(makeAlert());
      await new Promise<void>((resolve) => {
        finish = resolve;
      });
      setPending(new Set<string>());
    });
    const state = {
      snoozeProcessingAlerts: pending,
      processingAlerts: () => new Set<string>(),
      handleUnsnooze,
    } as unknown as AlertOverviewState;
    const timelineState = {
      expandedIncidents: () => new Set<string>(),
    } as unknown as AlertIncidentTimelineState;
    render(() => <AlertSnoozeAction alert={alert()} state={state} timelineState={timelineState} />);

    const trigger = screen.getByRole('button', { name: 'Resume' });
    trigger.focus();
    fireEvent.click(trigger);
    expect(screen.getByRole('button', { name: 'Snooze' })).toBe(trigger);
    expect(trigger).toBeEnabled();
    expect(trigger).toHaveAttribute('aria-disabled', 'true');
    expect(trigger).toHaveFocus();
    fireEvent.click(trigger);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(handleUnsnooze).toHaveBeenCalledOnce();

    finish();
    await waitFor(() => expect(trigger).toHaveAttribute('aria-disabled', 'false'));
    expect(trigger).toHaveFocus();
    fireEvent.click(trigger);
    expect(screen.getByRole('dialog')).toBeInTheDocument();
  });

  it('flips from Resume back to Snooze on the shared clock when a snooze expires', () => {
    vi.useFakeTimers();
    try {
      const start = Date.parse('2026-08-27T12:00:00Z');
      vi.setSystemTime(start);
      const snoozedAlert: Alert = {
        ...makeAlert(),
        operationalRecord: {
          id: 'alert:cpu:vm/100',
          canonicalSpecId: 'cpu',
          subjectResourceId: 'vm/100',
          state: 'suppressed',
          severity: 'critical',
          firstObservedAt: '2026-08-27T11:00:00Z',
          lastObservedAt: '2026-08-27T11:59:00Z',
          stateChangedAt: new Date(start - 60_000).toISOString(),
          evidenceIds: [],
          causeKey: 'cpu:vm/100',
          relatedResourceIds: [],
          suppression: {
            at: new Date(start - 60_000).toISOString(),
            by: 'admin',
            reason: 'user_snooze',
            expiresAt: new Date(start + RELATIVE_TIME_TICK_MS - 5_000).toISOString(),
          },
        },
      };
      const state = {
        snoozeProcessingAlerts: () => new Set<string>(),
        processingAlerts: () => new Set<string>(),
        handleSnooze: vi.fn(),
        handleUnsnooze: vi.fn(),
      } as unknown as AlertOverviewState;
      const timelineState = {
        expandedIncidents: () => new Set<string>(),
        loadIncidentTimeline: vi.fn(),
      } as unknown as AlertIncidentTimelineState;

      render(() => (
        <AlertSnoozeAction alert={snoozedAlert} state={state} timelineState={timelineState} />
      ));

      expect(screen.getByRole('button', { name: 'Resume' })).toBeInTheDocument();
      vi.advanceTimersByTime(RELATIVE_TIME_TICK_MS);
      expect(screen.getByRole('button', { name: 'Snooze' })).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('closes the snooze dialog and skips timeline reload when switching organizations mid-request', async () => {
    let finishSnooze: (() => void) | undefined;
    const handleSnooze = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finishSnooze = resolve;
        }),
    );
    const loadIncidentTimeline = vi.fn().mockResolvedValue(undefined);
    const state = {
      snoozeProcessingAlerts: () => new Set<string>(),
      processingAlerts: () => new Set<string>(),
      handleSnooze,
      handleUnsnooze: vi.fn(),
    } as unknown as AlertOverviewState;
    const timelineState = {
      expandedIncidents: () => new Set(['cpu:vm/100']),
      loadIncidentTimeline,
    } as unknown as AlertIncidentTimelineState;

    render(() => (
      <AlertSnoozeAction alert={makeAlert()} state={state} timelineState={timelineState} />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Snooze' }));
    const dialog = screen.getByRole('dialog', { name: 'Snooze this alert' });
    fireEvent.click(within(dialog).getByRole('button', { name: /^For 1 hour\b/ }));
    expect(handleSnooze).toHaveBeenCalledOnce();

    eventBus.emit('org_switched', 'org-b');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    finishSnooze?.();
    await Promise.resolve();
    await Promise.resolve();
    expect(loadIncidentTimeline).not.toHaveBeenCalled();
  });

  it('skips timeline reload when an in-flight resume settles after org_switched or unmount', async () => {
    let finishUnsnooze: (() => void) | undefined;
    const handleUnsnooze = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finishUnsnooze = resolve;
        }),
    );
    const loadIncidentTimeline = vi.fn().mockResolvedValue(undefined);
    const snoozedAlert = makeSnoozedAlert();
    const state = {
      snoozeProcessingAlerts: () => new Set<string>(),
      processingAlerts: () => new Set<string>(),
      handleSnooze: vi.fn(),
      handleUnsnooze,
    } as unknown as AlertOverviewState;
    const timelineState = {
      expandedIncidents: () => new Set(['cpu:vm/100']),
      loadIncidentTimeline,
    } as unknown as AlertIncidentTimelineState;

    const { unmount } = render(() => (
      <AlertSnoozeAction alert={snoozedAlert} state={state} timelineState={timelineState} />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Resume' }));
    expect(handleUnsnooze).toHaveBeenCalledOnce();
    unmount();

    finishUnsnooze?.();
    await Promise.resolve();
    await Promise.resolve();
    expect(loadIncidentTimeline).not.toHaveBeenCalled();
  });
});
