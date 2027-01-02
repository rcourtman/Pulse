import { Suspense } from 'solid-js';
import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { RouteErrorBoundary } from '@/components/ErrorBoundary';
import { lazy } from '@/utils/lazyView';

vi.mock('@/utils/logger', () => ({ logError: vi.fn() }));

const page = { default: () => <p>The page</p> };

const show = (load: () => Promise<typeof page>) => {
  const Page = lazy(load);
  render(() => (
    <RouteErrorBoundary>
      <Suspense>
        <Page />
      </Suspense>
    </RouteErrorBoundary>
  ));
};

describe('a page whose file is downloaded when it opens', () => {
  afterEach(cleanup);

  it.each([
    ['Chrome', 'Failed to fetch dynamically imported module: http://pulse/assets/Docker.js'],
    ['Firefox', 'error loading dynamically imported module: http://pulse/assets/Docker.js'],
    ['Safari', 'Importing a module script failed.'],
  ])('opens after %s lost the download twice', async (_browser, message) => {
    const load = vi
      .fn(async () => page)
      .mockRejectedValueOnce(new TypeError(message))
      .mockRejectedValueOnce(new TypeError(message));
    show(load);

    expect(await screen.findByText('The page')).toBeInTheDocument();
    expect(load).toHaveBeenCalledTimes(3);
  });

  it('says so when the file cannot be downloaded at all', async () => {
    const load = vi.fn().mockRejectedValue(new TypeError('Importing a module script failed.'));
    show(load);

    expect(await screen.findByText('Pulse could not download it')).toBeInTheDocument();
    expect(load).toHaveBeenCalledTimes(3);
  });

  it('does not run a file again that fails by itself', async () => {
    const load = vi.fn().mockRejectedValue(new Error('broken page'));
    show(load);

    expect(
      await screen.findByText('An unexpected error stopped it from displaying'),
    ).toBeInTheDocument();
    expect(load).toHaveBeenCalledTimes(1);
  });
});
