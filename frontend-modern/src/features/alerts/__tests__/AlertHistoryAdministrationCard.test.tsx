import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { AlertHistoryAdministrationCard } from '../AlertHistoryAdministrationCard';
import type { AlertHistoryState } from '../useAlertHistoryState';

describe('AlertHistoryAdministrationCard', () => {
  afterEach(cleanup);

  it('stacks cleanly on narrow viewports with a 44px touch target and invokes clearAlertHistory', () => {
    const clearAlertHistory = vi.fn().mockResolvedValue(undefined);
    render(() => (
      <AlertHistoryAdministrationCard
        state={
          {
            alertHistory: () => [{ id: 'alert-1' }],
            clearAlertHistory,
          } as unknown as AlertHistoryState
        }
      />
    ));

    const clearButton = screen.getByRole('button', { name: 'Clear All History' });
    expect(clearButton).toHaveAttribute('type', 'button');
    expect(clearButton).toHaveClass('min-h-11', 'sm:min-h-0');

    fireEvent.click(clearButton);
    expect(clearAlertHistory).toHaveBeenCalledTimes(1);
  });
});
