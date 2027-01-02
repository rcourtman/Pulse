import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal } from 'solid-js';

const [shipped, setShipped] = createSignal<'on' | 'off' | 'pending'>('off');
const setGuideAvailable = (available: boolean) => setShipped(available ? 'on' : 'off');

vi.mock('@/utils/featureReleases', () => ({
  getFeatureGuideAvailability: () => shipped(),
}));

const loadVersionInfo = vi.fn<() => Promise<boolean>>();
vi.mock('@/stores/updates', () => ({ updateStore: { loadVersionInfo: () => loadVersionInfo() } }));

import Docs from '../Docs';

const buildAnswersOn = async () => {
  await Promise.resolve();
  setShipped('on');
  return true;
};

const missing = "That document is not part of this installation's shipped documentation set.";
const guide = '# Map\n\n## Tiles\n\nWhat each tile is.';

function mount() {
  render(() => (
    <Router>
      <Route path="/docs/*docPath" component={Docs} />
    </Router>
  ));
}

describe('the guide of a feature this build does not show', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(() => {
    setGuideAvailable(false);
    loadVersionInfo.mockReset();
    loadVersionInfo.mockReturnValue(new Promise(() => {}));
    window.history.replaceState(null, '', '/docs/MAP');
    fetchMock.mockReset();
    fetchMock.mockImplementation(async () => {
      return new Response(guide, { headers: { 'Content-Type': 'text/plain' } });
    });
    vi.stubGlobal('fetch', fetchMock);
    vi.stubGlobal('scrollTo', vi.fn());
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    window.history.replaceState(null, '', '/');
  });

  it('is not part of the shipped set and is never fetched', async () => {
    mount();

    expect(await screen.findByText(missing)).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
    expect(screen.queryByText('What each tile is.')).not.toBeInTheDocument();
  });

  it('claims nothing while the build has not said what it is, then opens the guide', async () => {
    setShipped('pending');
    mount();

    expect(await screen.findByRole('status')).toHaveTextContent('Loading documentation');
    expect(screen.queryByText(missing)).not.toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();

    setShipped('on');

    expect(await screen.findByText('What each tile is.')).toBeInTheDocument();
    expect(screen.queryByText(missing)).not.toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('asks the build itself, which the app does only for a signed-in reader', async () => {
    setShipped('pending');
    loadVersionInfo.mockImplementation(buildAnswersOn);
    mount();

    expect(await screen.findByText('What each tile is.')).toBeInTheDocument();
  });

  it('offers another try when the build could not be asked', async () => {
    setShipped('pending');
    loadVersionInfo.mockResolvedValueOnce(false);
    mount();

    expect(await screen.findByRole('alert')).toHaveTextContent('This guide could not be loaded.');
    expect(screen.queryByText(missing)).not.toBeInTheDocument();

    loadVersionInfo.mockImplementation(buildAnswersOn);
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));

    expect(await screen.findByText('What each tile is.')).toBeInTheDocument();
  });

  it('says a held guide is not shipped once the build has said it is a release', async () => {
    setShipped('pending');
    mount();
    expect(await screen.findByRole('status')).toHaveTextContent('Loading documentation');

    setShipped('off');

    expect(await screen.findByText(missing)).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('opens once the build shows the feature', async () => {
    mount();
    expect(await screen.findByText(missing)).toBeInTheDocument();

    setGuideAvailable(true);

    expect(await screen.findByText('What each tile is.')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText(missing)).not.toBeInTheDocument());
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});
