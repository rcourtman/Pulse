import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { AlertHistoryAdministrationCard } from '../AlertHistoryAdministrationCard';
import type { AlertHistoryState } from '../useAlertHistoryState';

describe('AlertHistoryAdministrationCard', () => {
  afterEach(cleanup);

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

    fireEvent.click(clearButton);
    expect(clearAlertHistory).not.toHaveBeenCalled();

    const cancelButton = screen.getByRole('button', { name: 'Cancel' });
    const confirmButton = screen.getByRole('button', { name: 'Confirm Clear All History' });
    expect(cancelButton).toHaveClass('min-h-11', 'sm:min-h-0');
    expect(confirmButton).toHaveClass('min-h-11', 'sm:min-h-0');

    fireEvent.click(cancelButton);
    expect(clearAlertHistory).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'Clear All History' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Clear All History' }));
    setClearingHistory(true);
    const busyConfirm = screen.getByRole('button', { name: 'Clearing...' });
    expect(busyConfirm).toBeDisabled();
    expect(busyConfirm).toHaveAttribute('aria-busy', 'true');

    setClearingHistory(false);
    fireEvent.click(screen.getByRole('button', { name: 'Confirm Clear All History' }));
    expect(clearAlertHistory).toHaveBeenCalledTimes(1);
  });
});
