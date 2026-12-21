import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { TableCardHeader } from '@/components/shared/TableCardHeader';
import { PlatformHostScopedTableTitle } from '../PlatformHostScope';

afterEach(cleanup);

describe('PlatformHostScopedTableTitle and TableCardHeader focus styling', () => {
  it('renders defined Tailwind v4 focus ring tokens on scoped heading and clear controls', async () => {
    const onClearScope = vi.fn();
    const onClearHeader = vi.fn();

    render(() => (
      <>
        <TableCardHeader
          title="Guests"
          showClearAction
          clearLabel="Clear"
          clearAriaLabel="Clear filter"
          onClear={onClearHeader}
        />
        <PlatformHostScopedTableTitle
          noun="VMs"
          hostLabel="Tower"
          count={2}
          clearLabel="Show all hosts"
          onClear={onClearScope}
          headingId="vms-heading"
          headingRef={() => {}}
        />
      </>
    ));

    const heading = screen.getByRole('heading', { name: /VMs on Tower/ });
    expect(heading).toHaveClass('focus:outline-hidden', 'focus-visible:ring-blue-500/60');
    expect(heading).not.toHaveClass('focus-visible:ring-primary/40');

    const showAllButton = screen.getByRole('button', { name: 'Show all hosts' });
    expect(showAllButton).toHaveClass(
      'focus:outline-hidden',
      'focus-visible:ring-blue-500/60',
      'focus-visible:ring-offset-surface',
    );
    expect(showAllButton).not.toHaveClass('focus-visible:ring-primary/40');

    const clearHeaderButton = screen.getByRole('button', { name: 'Clear filter' });
    expect(clearHeaderButton).toHaveClass(
      'focus:outline-hidden',
      'focus-visible:ring-blue-500/60',
      'focus-visible:ring-offset-surface',
    );
    expect(clearHeaderButton).not.toHaveClass('focus-visible:ring-primary/40');

    await fireEvent.click(showAllButton);
    await fireEvent.click(clearHeaderButton);
    expect(onClearScope).toHaveBeenCalledTimes(1);
    expect(onClearHeader).toHaveBeenCalledTimes(1);
  });
});
