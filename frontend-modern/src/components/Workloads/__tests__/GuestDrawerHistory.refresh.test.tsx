import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { createSignal, type JSX } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ChartsAPI, type AllMetricsHistoryResponse, type HistoryTimeRange } from '@/api/charts';
import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { GuestDrawerHistory } from '../GuestDrawerHistory';
import type { GuestDrawerHistoryTarget } from '../guestDrawerModel';

vi.mock('@/stores/license', () => ({
  loadRuntimeCapabilities: vi.fn(async () => undefined),
}));

afterEach(() => {
  cleanup();
  resetCreateNonSuspendingQueryCacheForTest();
  syncSessionPresentationPolicy(null);
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const target: GuestDrawerHistoryTarget = { resourceType: 'agent', resourceId: 'pbs-host' };
const response = (value = 42, resourceId = target.resourceId): AllMetricsHistoryResponse => ({
  resourceType: 'agent',
  resourceId,
  range: '24h',
  start: 1_700_000_000_000,
  end: 1_700_000_060_000,
  source: 'store',
  metrics: {
    cpu: [
      { timestamp: 1_700_000_000_000, value: value - 1, min: value - 1, max: value - 1 },
      { timestamp: 1_700_000_060_000, value, min: value, max: value },
    ],
  },
});
// The plan lock links to Plans & Billing, which needs a router.
const renderInRouter = (component: () => JSX.Element) =>
  render(() => (
    <Router>
      <Route path="/*" component={component} />
    </Router>
  ));
const paths = (container: HTMLElement) =>
  container.querySelectorAll('[data-testid="guest-history-plot"] path');

// Chromium blurs a focused element as it leaves the DOM; jsdom does not. Model
// that so focus handoffs cannot depend on blur never firing on removal.
const blurFocusedOnRemoval = () => {
  const blurIfInside = (node: Node) => {
    const active = document.activeElement;
    if (active instanceof HTMLElement && node.contains(active)) active.blur();
  };
  const remove = Element.prototype.remove;
  const removeChild = Node.prototype.removeChild;
  const replaceChild = Node.prototype.replaceChild;
  vi.spyOn(Element.prototype, 'remove').mockImplementation(function (this: Element) {
    blurIfInside(this);
    remove.call(this);
  });
  vi.spyOn(Node.prototype, 'removeChild').mockImplementation(function <T extends Node>(
    this: Node,
    child: T,
  ) {
    blurIfInside(child);
    return removeChild.call(this, child) as T;
  });
  vi.spyOn(Node.prototype, 'replaceChild').mockImplementation(function <T extends Node>(
    this: Node,
    node: Node,
    child: T,
  ) {
    blurIfInside(child);
    return replaceChild.call(this, node, child) as T;
  });
};

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<T>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}

describe('GuestDrawerHistory refresh recovery', () => {
  const live: AllMetricsHistoryResponse = {
    ...response(),
    source: 'live',
    metrics: { cpu: [{ timestamp: 1_700_000_060_000, value: 0, min: 0, max: 0 }] },
  };

  it('describes a live zero as a current reading even when its series is isolated', async () => {
    vi.spyOn(ChartsAPI, 'getMetricsHistory').mockResolvedValue(live);
    render(() => <GuestDrawerHistory target={target} range="24h" currentMetrics={{ cpu: 99 }} />);
    const time = await screen.findByTestId('guest-history-hover-time');
    const chart = screen.getByRole('img', { name: 'Utilization history' });
    expect(time).toHaveTextContent('Current');
    expect(time).toHaveAttribute('datetime', new Date(live.end).toISOString());
    expect(chart).toHaveAccessibleDescription(/1 current reading[.].*CPU 0[.]0%/);
    fireEvent.click(screen.getByRole('button', { name: 'CPU 0.0%' }));
    expect(chart).toHaveAccessibleDescription(/Showing CPU only[.] 1 current reading[.]/);
    expect(screen.queryByRole('slider')).not.toBeInTheDocument();
  });

  it('labels a retained live reading as last known until retry succeeds', async () => {
    vi.useFakeTimers();
    const retry = deferred<AllMetricsHistoryResponse>();
    const vm = { resourceType: 'vm', resourceId: 'libvirt:guest-1' } as const;
    const fetch = vi
      .spyOn(ChartsAPI, 'getMetricsHistory')
      .mockResolvedValueOnce({ ...live, ...vm })
      .mockRejectedValueOnce(new Error('Unavailable'))
      .mockReturnValueOnce(retry.promise)
      .mockResolvedValueOnce({ ...response(37), ...vm });
    const { container } = render(() => <GuestDrawerHistory target={vm} range="24h" />);
    await vi.advanceTimersByTimeAsync(0);
    const chart = screen.getByRole('img', { name: 'Utilization history' });
    const time = screen.getByTestId('guest-history-hover-time');
    const status = screen.getByRole('status', { name: 'History refresh status' });
    const timestamp = time.getAttribute('datetime');
    await vi.advanceTimersByTimeAsync(30_000);
    expect(status).toHaveTextContent('History refresh failed. Showing the last known reading.');
    expect(container).not.toHaveTextContent(/showing the current reading/i);
    expect(time).toHaveTextContent('Last known');
    expect(time).toHaveAccessibleName(/Last known observation/);
    expect(time).toHaveAttribute('datetime', timestamp);
    expect(chart).toHaveAccessibleDescription(/1 last known reading[.].*CPU 0[.]0%/);
    expect(container.querySelectorAll('[data-history-observation="cpu"]')).toHaveLength(1);
    fireEvent.click(screen.getByRole('button', { name: 'Retry history' }));
    expect(time).toHaveTextContent('Last known');
    expect(fetch.mock.calls[2][0]).toMatchObject({ ...vm, range: '24h' });
    retry.resolve({ ...live, ...vm });
    await vi.advanceTimersByTimeAsync(0);
    expect(status).toBeEmptyDOMElement();
    expect(time).toHaveTextContent('Current');
    expect(chart).toHaveAccessibleDescription(/1 current reading/);
    expect(screen.getByTestId('history-source-notice')).toHaveTextContent(
      'Showing the current reading.',
    );
    await vi.advanceTimersByTimeAsync(30_000);
    expect(time).toHaveTextContent('Latest stored');
    expect(chart).toHaveAccessibleDescription(/2 stored observation times[.].*CPU 37[.]0%/);
    expect(screen.queryByTestId('history-source-notice')).not.toBeInTheDocument();
    expect(fetch).toHaveBeenCalledTimes(4);
  });

  it('withdraws a cached live reply before refreshing when reporting stops, then resumes on a new report', async () => {
    const pending = deferred<AllMetricsHistoryResponse>();
    const fetch = vi
      .spyOn(ChartsAPI, 'getMetricsHistory')
      .mockResolvedValueOnce({ ...response(42), source: 'live' })
      .mockReturnValueOnce(pending.promise)
      .mockResolvedValueOnce({ ...response(77), source: 'live' });
    const [reporting, setReporting] = createSignal(true);
    const { container } = render(() => (
      <GuestDrawerHistory
        target={target}
        range="24h"
        liveReadingsAvailable={reporting()}
        currentMetrics={{ cpu: 99 }}
      />
    ));
    await waitFor(() => expect(container).toHaveTextContent('Current'));
    setReporting(false);
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    expect(container).not.toHaveTextContent('Current');
    expect(container.querySelector('[data-history-current]')).toBeNull();
    expect(paths(container)).toHaveLength(0);
    // An API response from a different delivery generation cannot restore a
    // current reading while the canonical source is still unreported.
    pending.resolve({ ...response(66), source: 'live' });
    await pending.promise;
    await Promise.resolve();
    expect(container).not.toHaveTextContent('Current');
    expect(paths(container)).toHaveLength(0);
    setReporting(true);
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(3));
    await waitFor(() => expect(container).toHaveTextContent('77.0%'));
    expect(container).toHaveTextContent('Current');
  });

  it('retains real stored observations while a reporting transition refreshes history', async () => {
    const pending = deferred<AllMetricsHistoryResponse>();
    const fetch = vi
      .spyOn(ChartsAPI, 'getMetricsHistory')
      .mockResolvedValueOnce(response(37))
      .mockReturnValueOnce(pending.promise);
    const [reporting, setReporting] = createSignal(true);
    const { container } = render(() => (
      <GuestDrawerHistory target={target} range="24h" liveReadingsAvailable={reporting()} />
    ));
    await waitFor(() => expect(paths(container)).toHaveLength(1));
    setReporting(false);
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    expect(paths(container)).toHaveLength(1);
    expect(container).toHaveTextContent('Latest stored');
    expect(container).toHaveTextContent('37.0%');
    pending.resolve(response(38));
    await waitFor(() => expect(container).toHaveTextContent('38.0%'));
    expect(container).not.toHaveTextContent('Current');
  });

  it('offers one scoped retry after initial failure without claiming collection or exposing errors', async () => {
    const pending = deferred<AllMetricsHistoryResponse>();
    const fetch = vi
      .spyOn(ChartsAPI, 'getMetricsHistory')
      .mockRejectedValueOnce(new Error('private diagnostic detail'))
      .mockReturnValueOnce(pending.promise);
    const { container } = render(() => <GuestDrawerHistory target={target} range="24h" />);
    await screen.findByText('Failed to load history data');
    const retry = screen.getByRole('button', { name: 'Retry history' });
    expect(screen.queryByText('No stored history in this range')).not.toBeInTheDocument();
    expect(screen.queryByText(/previously loaded/)).not.toBeInTheDocument();
    expect(container).not.toHaveTextContent('private diagnostic detail');
    expect(paths(container)).toHaveLength(0);
    fireEvent.click(retry);
    fireEvent.click(retry);
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    expect(retry).toHaveAttribute('aria-disabled', 'true');
    expect(retry).toHaveAttribute('aria-busy', 'true');
    expect(fetch.mock.calls[1][0]).toMatchObject({ ...target, range: '24h' });
    pending.resolve(response());
    await waitFor(() => expect(paths(container)).toHaveLength(1));
    // The charts poll on their own; once recovered there is nothing to retry.
    expect(screen.queryByRole('button', { name: /history/i })).not.toBeInTheDocument();
  });

  it('retains only the current history on a failed poll and updates its already-mounted status region', async () => {
    vi.useFakeTimers();
    vi.spyOn(ChartsAPI, 'getMetricsHistory')
      .mockResolvedValueOnce(response())
      .mockRejectedValueOnce(new Error('Unavailable'));
    const { container } = render(() => <GuestDrawerHistory target={target} range="24h" />);
    const status = screen.getByRole('status', { name: 'History refresh status' });
    expect(status).toBeEmptyDOMElement();
    await vi.advanceTimersByTimeAsync(0);
    const original = paths(container)[0].getAttribute('d');
    await vi.advanceTimersByTimeAsync(30_000);
    expect(paths(container)).toHaveLength(1);
    expect(paths(container)[0]).toHaveAttribute('d', original);
    expect(status).toHaveTextContent('History refresh failed. Showing previously loaded history.');
    expect(status).toHaveAttribute('aria-live', 'polite');
    expect(status).toHaveAttribute('aria-atomic', 'true');
    expect(screen.queryByText('Loading history')).not.toBeInTheDocument();
  });

  it('moves keyboard focus into the history region when a successful retry removes its button', async () => {
    vi.useFakeTimers();
    const pending = deferred<AllMetricsHistoryResponse>();
    vi.spyOn(ChartsAPI, 'getMetricsHistory')
      .mockResolvedValueOnce(response())
      .mockRejectedValueOnce(new Error('Unavailable'))
      .mockReturnValueOnce(pending.promise);
    blurFocusedOnRemoval();
    const { container } = render(() => <GuestDrawerHistory target={target} range="24h" />);
    await vi.advanceTimersByTimeAsync(30_000);
    const original = paths(container)[0].getAttribute('d');
    const retry = screen.getByRole('button', { name: 'Retry history' });
    retry.focus();
    fireEvent.click(retry);
    expect(paths(container)[0]).toHaveAttribute('d', original);
    expect(retry).toHaveFocus();
    pending.resolve(response(12));
    await vi.advanceTimersByTimeAsync(0);
    expect(paths(container)[0]).not.toHaveAttribute('d', original);
    expect(screen.queryByRole('button', { name: /history/i })).not.toBeInTheDocument();
    expect(screen.getByTestId('guest-history-region')).toHaveFocus();
    expect(screen.getByRole('status', { name: 'History refresh status' })).toBeEmptyDOMElement();
  });

  it('settles a slow retry when a background poll supersedes it', async () => {
    vi.useFakeTimers();
    const pending = deferred<AllMetricsHistoryResponse>();
    const fetch = vi
      .spyOn(ChartsAPI, 'getMetricsHistory')
      .mockRejectedValueOnce(new Error('Unavailable'))
      .mockReturnValueOnce(pending.promise)
      .mockResolvedValueOnce(response(12));
    const { container } = render(() => <GuestDrawerHistory target={target} range="24h" />);
    await vi.advanceTimersByTimeAsync(0);
    const retry = screen.getByRole('button', { name: 'Retry history' });
    fireEvent.click(retry);
    expect(retry).toHaveAttribute('aria-disabled', 'true');
    await vi.advanceTimersByTimeAsync(30_000);
    expect(fetch).toHaveBeenCalledTimes(3);
    expect(fetch.mock.calls[1][0].signal!.aborted).toBe(true);
    // The poll recovered, so the retry control is gone rather than stuck busy.
    expect(screen.queryByRole('button', { name: /history/i })).not.toBeInTheDocument();
    const latest = paths(container)[0].getAttribute('d');
    pending.resolve(response(99));
    await vi.advanceTimersByTimeAsync(0);
    expect(paths(container)[0]).toHaveAttribute('d', latest);
  });

  it('offers no manual refresh while history loads normally', async () => {
    vi.useFakeTimers();
    vi.spyOn(ChartsAPI, 'getMetricsHistory').mockResolvedValue(response());
    const { container } = render(() => <GuestDrawerHistory target={target} range="24h" />);
    await vi.advanceTimersByTimeAsync(0);
    expect(paths(container)).toHaveLength(1);
    expect(screen.queryByRole('button', { name: /history/i })).not.toBeInTheDocument();
  });

  it('retains the failure after a failed retry and allows another attempt', async () => {
    vi.spyOn(ChartsAPI, 'getMetricsHistory')
      .mockRejectedValueOnce(new Error('Unavailable'))
      .mockRejectedValueOnce(new Error('Still unavailable'))
      .mockResolvedValueOnce(response());
    const { container } = render(() => <GuestDrawerHistory target={target} range="24h" />);
    await screen.findByText('Failed to load history data');
    const retry = screen.getByRole('button', { name: 'Retry history' });
    fireEvent.click(retry);
    await waitFor(() => expect(retry).toHaveAttribute('aria-disabled', 'false'));
    expect(screen.getByText('Failed to load history data')).toBeInTheDocument();
    expect(paths(container)).toHaveLength(0);
    fireEvent.click(retry);
    await waitFor(() => expect(paths(container)).toHaveLength(1));
  });

  it.each(['resource', 'range'] as const)(
    'does not label a failed replacement %s as retained history',
    async (change) => {
      vi.useFakeTimers();
      const fetch = vi
        .spyOn(ChartsAPI, 'getMetricsHistory')
        .mockResolvedValueOnce(response())
        .mockRejectedValueOnce(new Error('Poll failed'))
        .mockRejectedValueOnce(new Error('Replacement failed'))
        .mockResolvedValueOnce(response(12, 'replacement'));
      const [currentTarget, setTarget] = createSignal<GuestDrawerHistoryTarget>(target);
      const [range, setRange] = createSignal<HistoryTimeRange>('24h');
      const { container } = render(() => (
        <GuestDrawerHistory target={currentTarget()} range={range()} />
      ));
      await vi.advanceTimersByTimeAsync(30_000);
      expect(paths(container)).toHaveLength(1);
      if (change === 'resource') setTarget({ ...target, resourceId: 'replacement' });
      else setRange('6h');
      await vi.advanceTimersByTimeAsync(0);
      expect(paths(container)).toHaveLength(0);
      expect(screen.queryByText(/previously loaded/)).not.toBeInTheDocument();
      expect(screen.getByText('Failed to load history data')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Retry history' }));
      await vi.advanceTimersByTimeAsync(0);
      expect(fetch.mock.calls[3][0]).toMatchObject({ ...currentTarget(), range: range() });
      expect(paths(container)).toHaveLength(1);
    },
  );

  it.each(['empty', 'invalid'] as const)(
    'does not present %s history or current readings as previously loaded observations',
    async (observation) => {
      vi.useFakeTimers();
      vi.spyOn(ChartsAPI, 'getMetricsHistory')
        .mockResolvedValueOnce({
          ...response(),
          metrics:
            observation === 'empty'
              ? {}
              : { cpu: [{ timestamp: NaN, value: NaN, min: NaN, max: NaN }] },
        })
        .mockRejectedValueOnce(new Error('Unavailable'));
      const { container } = render(() => (
        <GuestDrawerHistory target={target} range="24h" currentMetrics={{ cpu: 42 }} />
      ));
      await vi.advanceTimersByTimeAsync(30_000);
      expect(screen.getByText('Failed to load history data')).toBeInTheDocument();
      expect(screen.queryByText(/previously loaded/)).not.toBeInTheDocument();
      expect(screen.queryByText('No stored history in this range')).not.toBeInTheDocument();
      expect(paths(container)).toHaveLength(0);
    },
  );

  it('keeps qualified live readings without charts when the first read fails or the range is locked', async () => {
    const pending = deferred<AllMetricsHistoryResponse>();
    const fetch = vi
      .spyOn(ChartsAPI, 'getMetricsHistory')
      .mockRejectedValueOnce(new Error('store offline'))
      .mockReturnValueOnce(pending.promise);
    const [range, setRange] = createSignal<HistoryTimeRange>('24h');
    const { container } = renderInRouter(() => (
      <GuestDrawerHistory
        target={target}
        range={range()}
        currentMetrics={{ cpu: 12, memory: 0 }}
        deferredMetrics={{
          disk: { lastKnownValue: 61, message: 'Filesystem read paused.' },
          netin: { lastKnownValue: 2048, valueLabel: 'freshness unknown', message: 'No time.' },
        }}
      />
    ));
    await screen.findByText('Failed to load history data');
    expect(paths(container)).toHaveLength(0);
    const readings = screen.getByTestId('guest-history-live-readings');
    expect(readings).toHaveTextContent('Latest readings');
    expect(readings.querySelector('[data-live-reading="cpu"]')).toHaveTextContent(
      'CPU12.0%current',
    );
    // A measured zero is a reading, not an absence.
    expect(readings.querySelector('[data-live-reading="memory"]')).toHaveTextContent(
      'Memory0.0%current',
    );
    expect(readings.querySelector('[data-live-reading="disk"]')).toHaveTextContent(
      'Disk61.0%last known',
    );
    expect(readings.querySelector('[data-live-reading="netin"]')).toHaveAttribute(
      'data-live-reading-qualifier',
      'freshness unknown',
    );
    expect(readings.querySelector('[data-history-deferred="disk"]')).toHaveTextContent(
      'Disk reading: Filesystem read paused.',
    );
    expect(readings.querySelector('[data-live-reading="diskread"]')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Retry history' }));
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
    pending.resolve(response());
    await waitFor(() => expect(paths(container)).toHaveLength(1));
    expect(screen.queryByTestId('guest-history-live-readings')).not.toBeInTheDocument();

    // Every range is free, so a longer range reads history like any other.
    setRange('14d');
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(3));
    expect(screen.queryByText(/requires a higher license plan/)).not.toBeInTheDocument();
  });

  it('offers no refresh and reads nothing when the target is absent', async () => {
    const fetch = vi.spyOn(ChartsAPI, 'getMetricsHistory');
    renderInRouter(() => <GuestDrawerHistory target={null} range="14d" />);
    expect(screen.queryByRole('button', { name: /history/i })).not.toBeInTheDocument();
    expect(fetch).not.toHaveBeenCalled();
  });
});

const accessTarget = { resourceType: 'agent', resourceId: 'pbs-host' } as const;
const accessResponse = (range: HistoryTimeRange): AllMetricsHistoryResponse => ({
  ...accessTarget,
  range,
  start: 1000,
  end: 2000,
  source: 'store',
  metrics: {
    cpu: [
      { timestamp: 1000, value: 41, min: 41, max: 41 },
      { timestamp: 2000, value: 42, min: 42, max: 42 },
    ],
  },
});
const accessPaths = (container: HTMLElement) =>
  container.querySelectorAll('[data-testid="guest-history-plot"] path');
const settleAccess = () => vi.advanceTimersByTimeAsync(0);

describe('drawer History access failures', () => {
  it.each([
    [401, 'Sign in again or check your API token.'],
    [403, 'Access denied. Check your permissions and license plan.'],
  ])(
    'removes samples, inspection and current legends after %s; retry stays scoped',
    async (status, message) => {
      vi.useFakeTimers();
      let deny = false;
      let complete!: (value: AllMetricsHistoryResponse) => void;
      const fetch = vi.spyOn(ChartsAPI, 'getMetricsHistory').mockImplementation(async (request) => {
        if (deny) throw Object.assign(new Error('private transport detail'), { status });
        return accessResponse(request.range!);
      });
      const [range, setRange] = createSignal<HistoryTimeRange>('1h');
      const view = render(() => (
        <GuestDrawerHistory target={accessTarget} range={range()} currentMetrics={{ cpu: 99 }} />
      ));
      await settleAccess();
      setRange('24h');
      await settleAccess();
      expect(accessPaths(view.container)).toHaveLength(1);
      const inspection = screen.getByRole('slider', { name: 'Inspect Utilization history' });
      fireEvent.focus(inspection);
      expect(view.container).toHaveTextContent('42.0%');
      const region = screen.getByRole('status', { name: 'History refresh status' });
      deny = true;
      await vi.advanceTimersByTimeAsync(30_000);
      expect(accessPaths(view.container)).toHaveLength(0);
      expect(screen.queryByRole('slider')).not.toBeInTheDocument();
      expect(view.container).not.toHaveTextContent('42.0%');
      expect(view.container).not.toHaveTextContent('99.0%');
      expect(view.container).not.toHaveTextContent('private transport detail');
      expect(region).toHaveTextContent(message);
      expect(region).not.toHaveTextContent('previously loaded');
      const retry = screen.getByRole('button', { name: 'Retry history' });
      retry.focus();
      fetch.mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            complete = resolve;
          }),
      );
      fireEvent.click(retry);
      fireEvent.click(retry);
      expect(retry).toHaveFocus();
      expect(retry).toHaveAttribute('aria-disabled', 'true');
      expect(accessPaths(view.container)).toHaveLength(0);
      expect(region).toHaveTextContent(message);
      expect(fetch.mock.calls.at(-1)![0]).toMatchObject({
        ...accessTarget,
        range: '24h',
        maxPoints: 240,
      });
      complete(accessResponse('24h'));
      await settleAccess();
      expect(accessPaths(view.container)).toHaveLength(1);
      expect(region).toBeEmptyDOMElement();
      // Recovered: the Retry button goes, and keyboard focus stays in the charts.
      expect(screen.queryByRole('button', { name: 'Retry history' })).not.toBeInTheDocument();
      expect(screen.getByTestId('guest-history-region')).toHaveFocus();
    },
  );

  it('does not resurrect another cached range or remount after denial', async () => {
    vi.useFakeTimers();
    const fetch = vi
      .spyOn(ChartsAPI, 'getMetricsHistory')
      .mockImplementation(async (request) => accessResponse(request.range!));
    const [range, setRange] = createSignal<HistoryTimeRange>('1h');
    const view = render(() => <GuestDrawerHistory target={accessTarget} range={range()} />);
    await settleAccess();
    setRange('24h');
    await settleAccess();
    expect(accessPaths(view.container)).toHaveLength(1);
    fetch.mockRejectedValueOnce(Object.assign(new Error('denied'), { status: 403 }));
    await vi.advanceTimersByTimeAsync(30_000);
    fetch.mockImplementation(() => new Promise(() => {}));
    setRange('1h');
    expect(accessPaths(view.container)).toHaveLength(0);
    view.unmount();
    const next = render(() => <GuestDrawerHistory target={accessTarget} range="24h" />);
    expect(accessPaths(next.container)).toHaveLength(0);
  });
});
