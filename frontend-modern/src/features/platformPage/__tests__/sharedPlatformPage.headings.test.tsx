import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  PlatformErrorState,
  PlatformPageHeading,
  PlatformTableEmptyState,
} from '../sharedPlatformPage';

afterEach(cleanup);

describe('platform page heading outline', () => {
  it('names the platform page with one visually hidden h1', () => {
    render(() => <PlatformPageHeading title="Kubernetes" />);

    const heading = screen.getByRole('heading', { level: 1, name: 'Kubernetes' });
    expect(heading).toHaveClass('sr-only');
  });

  // The empty and error states replace a platform view's table, so they sit
  // directly under the page h1; an h3 there would skip a heading level.
  it('titles platform empty and error states one level under the page heading', () => {
    const onRefresh = vi.fn();
    render(() => (
      <>
        <PlatformPageHeading title="Kubernetes" />
        <PlatformTableEmptyState
          title="No Kubernetes clusters"
          description="Install the Pulse agent on a Kubernetes node."
        />
        <PlatformErrorState
          title="Kubernetes data unavailable"
          description="Refresh the resource snapshot."
          onRefresh={onRefresh}
        />
      </>
    ));

    expect(screen.getByRole('heading', { level: 2, name: 'No Kubernetes clusters' })).toBeVisible();
    expect(
      screen.getByRole('heading', { level: 2, name: 'Kubernetes data unavailable' }),
    ).toBeVisible();
    expect(screen.queryAllByRole('heading', { level: 3 })).toHaveLength(0);
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent('Kubernetes data unavailable');
    const icon = alert.querySelector('svg');
    expect(icon).toHaveAttribute('aria-hidden', 'true');
    expect(icon).toHaveClass('text-amber-700', 'dark:text-amber-300');
    const refreshBtn = screen.getByRole('button', { name: 'Refresh' });
    expect(refreshBtn).toHaveClass('min-h-11', 'sm:min-h-10');
    refreshBtn.click();
    expect(onRefresh).toHaveBeenCalledOnce();
  });
});
