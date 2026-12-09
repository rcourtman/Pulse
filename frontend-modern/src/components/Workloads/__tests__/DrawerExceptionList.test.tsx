import { cleanup, render, screen, within } from '@solidjs/testing-library';
import { afterEach, describe, expect, it } from 'vitest';

import { DrawerExceptionList } from '../DrawerExceptionList';

afterEach(() => cleanup());

describe('DrawerExceptionList', () => {
  it('renders a single fact with table semantics and suppresses a State row already covered by Needs attention', () => {
    const alertMessage =
      'Sync job s-primary-vault failed on datastore primary-vault (copying from backup-vault)';

    const { unmount } = render(() => (
      <DrawerExceptionList
        testId="pool-exceptions"
        rows={[
          {
            label: 'State',
            value: `Degraded: ${alertMessage}`,
            tone: 'warning',
          },
        ]}
        coveredMessages={[alertMessage]}
      />
    ));

    expect(screen.queryByTestId('pool-exceptions')).toBeNull();
    unmount();

    render(() => (
      <DrawerExceptionList
        testId="guest-exceptions"
        rows={[
          {
            label: 'Last completed backup',
            value: '21d ago',
            tone: 'warning',
          },
        ]}
        coveredMessages={[alertMessage]}
      />
    ));

    const section = screen.getByTestId('guest-exceptions');
    expect(within(section).getByText('Worth checking')).toBeInTheDocument();
    const cell = within(section).getByText('21d ago').closest('td');
    expect(cell).toHaveClass('text-amber-700');
  });
});
