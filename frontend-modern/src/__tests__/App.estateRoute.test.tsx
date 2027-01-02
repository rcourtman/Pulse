import { cleanup, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, expect, it, vi } from 'vitest';

type Availability = 'on' | 'off' | 'pending';
const [summary, setSummary] = createSignal<Availability>('pending');
let pathname = '/map';

vi.mock('@/utils/featureReleases', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/utils/featureReleases')>()),
  // Summary waits for the build to say what it is. The map is in every build.
  getFeatureAvailability: (feature: string) => (feature === 'summary' ? summary() : 'on'),
}));
vi.mock('@solidjs/router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@solidjs/router')>()),
  useLocation: () => ({ pathname, search: '', hash: '' }),
}));
vi.mock('@/pages/Summary', () => ({ default: () => <div>Summary page</div> }));
vi.mock('@/pages/InfrastructureMap', () => ({ default: () => <div>Map page</div> }));
vi.mock('@/pages/NotFound', () => ({ default: () => <div>Page not found</div> }));

import { EstateRoute } from '@/App';
import { FEATURE_PENDING_LIMIT_MS } from '@/components/FeatureRelease';

const open = (path: string, availability: Availability) => {
  pathname = path;
  setSummary(availability);
  render(() => <EstateRoute />);
};

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

it('shows the map by itself at its address when the build does not say what it is', async () => {
  vi.useFakeTimers();
  open('/map', 'pending');
  await vi.advanceTimersByTimeAsync(FEATURE_PENDING_LIMIT_MS);
  vi.useRealTimers();
  expect(await screen.findByText('Map page')).toBeInTheDocument();
  expect(screen.queryByText('Page not found')).not.toBeInTheDocument();

  setSummary('on');
  expect(await screen.findByText('Summary page')).toBeInTheDocument();
  expect(screen.queryByText('Map page')).not.toBeInTheDocument();
});

it('keeps the map, and not Summary, where Summary is off', async () => {
  open('/map/', 'off');
  expect(await screen.findByText('Map page')).toBeInTheDocument();
  cleanup();
  open('/summary', 'off');
  expect(await screen.findByText('Page not found')).toBeInTheDocument();
});
