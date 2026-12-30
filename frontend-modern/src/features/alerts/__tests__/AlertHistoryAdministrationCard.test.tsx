import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { AlertHistoryAdministrationCard } from '../AlertHistoryAdministrationCard';
import type { AlertHistoryState } from '../useAlertHistoryState';

describe('AlertHistoryAdministrationCard', () => {
  afterEach(() => {
    syncSessionPresentationPolicy(null);
    cleanup();
  });

  it('requires inline confirmation with 44px touch targets before invoking clearAlertHistory', () => {
    const [clearingHistory, setClearingHistory] = createSignal(false);
    const clearAlertHistory = vi.fn().mockResolvedValue(undefined);
    render(() => (
      <AlertHistoryAdministrationCard
        state={
          {
            alertHistory: () => [{ id: 'alert-1' }],
            clearingHistory,
            clearAlertHistory,
          } as unknown as AlertHistoryState
        }
      />
    ));

    const clearButton = screen.getByRole('button', { name: 'Clear All History' });
    expect(clearButton).toHaveAttribute('type', 'button');
    expect(clearButton).toHaveClass('min-h-11', 'sm:min-h-0');

    expect(screen.queryByText('Administrative Actions')).toBeNull();
    expect(screen.queryByText(/permanently/i)).toBeNull();
    fireEvent.click(clearButton);
    expect(clearAlertHistory).not.toHaveBeenCalled();
    expect(
      screen.getByRole('group', { name: 'Confirm clearing alert history' }),
    ).toHaveAccessibleDescription(/permanently deletes all .*cannot be undone/);

    const cancelButton = screen.getByRole('button', { name: 'Cancel' });
    const confirmButton = screen.getByRole('button', { name: 'Confirm Clear All History' });
    expect(cancelButton).toHaveClass('min-h-11', 'sm:min-h-0');
    expect(confirmButton).toHaveClass('min-h-11', 'sm:min-h-0');
    expect(cancelButton).toHaveFocus();

    fireEvent.click(cancelButton);
    expect(screen.queryByText(/permanently/i)).toBeNull();
    expect(clearAlertHistory).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'Clear All History' })).toHaveFocus();

    fireEvent.click(screen.getByRole('button', { name: 'Clear All History' }));
    setClearingHistory(true);
    const busyConfirm = screen.getByRole('button', { name: 'Clearing...' });
    expect(busyConfirm).toBeDisabled();
    expect(busyConfirm).toHaveAttribute('aria-busy', 'true');

    setClearingHistory(false);
    fireEvent.click(screen.getByRole('button', { name: 'Confirm Clear All History' }));
    expect(clearAlertHistory).toHaveBeenCalledTimes(1);
  });

  it('hides the clear history card in read-only and monitoring:read-only token sessions', () => {
    const state = {
      alertHistory: () => [{ id: 'alert-1' }],
      clearingHistory: () => false,
      clearAlertHistory: vi.fn(),
    } as unknown as AlertHistoryState;

    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: true,
        demoMode: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
    });
    const { unmount } = render(() => <AlertHistoryAdministrationCard state={state} />);
    expect(screen.queryByRole('button', { name: 'Clear All History' })).not.toBeInTheDocument();
    unmount();

    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: ['monitoring:read'],
    });
    render(() => <AlertHistoryAdministrationCard state={state} />);
    expect(screen.queryByRole('button', { name: 'Clear All History' })).not.toBeInTheDocument();
  });
});
