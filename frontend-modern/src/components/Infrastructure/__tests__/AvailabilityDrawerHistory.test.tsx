import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { createSignal } from 'solid-js';
import { render, fireEvent, screen, waitFor, cleanup } from '@solidjs/testing-library';
import {
  AvailabilityHistoryAPI,
  type AvailabilityHistoryResponse,
} from '@/api/availabilityHistory';
import { eventBus } from '@/stores/events';
import AvailabilityDrawerHistory from '../AvailabilityDrawerHistory';

const makeHistoryResponse = (
  overrides: Partial<AvailabilityHistoryResponse['targets'][0]> = {},
): AvailabilityHistoryResponse => ({
  start: '2026-11-23T12:00:00Z',
  end: '2026-11-24T12:00:00Z',
  targets: [
    {
      targetId: 'target-1',
      summary: {
        reachableSeconds: 84600,
        unreachableSeconds: 1800,
        indeterminateSeconds: 0,
        unknownSeconds: 0,
        coveragePercent: 100,
        availabilityPercent: 97.92,
        reachableLatencyMillis: {
          average: 24,
          min: 8,
          max: 51,
        },
      },
      buckets: [
        {
          start: '2026-11-23T12:00:00Z',
          end: '2026-11-23T20:00:00Z',
          reachableSeconds: 28800,
          unreachableSeconds: 0,
          indeterminateSeconds: 0,
          unknownSeconds: 0,
          latencyMillis: { average: 18, min: 8, max: 26 },
        },
        {
          start: '2026-11-23T20:00:00Z',
          end: '2026-11-24T04:00:00Z',
          reachableSeconds: 27000,
          unreachableSeconds: 1800,
          indeterminateSeconds: 0,
          unknownSeconds: 0,
          latencyMillis: { average: 32, min: 15, max: 51 },
        },
        {
          start: '2026-11-24T04:00:00Z',
          end: '2026-11-24T12:00:00Z',
          reachableSeconds: 28800,
          unreachableSeconds: 0,
          indeterminateSeconds: 0,
          unknownSeconds: 0,
          latencyMillis: { average: 22, min: 12, max: 30 },
        },
      ],
      revisionBoundaries: [{ revision: 2, at: '2026-11-23T22:00:00Z' }],
      ...overrides,
    },
  ],
});

describe('AvailabilityDrawerHistory', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  afterEach(() => {
    cleanup();
  });

  it('renders status timeline, response-time chart, summary metrics, and range switching', async () => {
    const batchSpy = vi
      .spyOn(AvailabilityHistoryAPI, 'batch')
      .mockResolvedValue(makeHistoryResponse());

    render(() => <AvailabilityDrawerHistory targetId="target-1" enabled />);

    expect(await screen.findByTestId('availability-drawer-timeline')).toBeInTheDocument();
    expect(screen.getByTestId('availability-drawer-latency-chart')).toBeInTheDocument();
    expect(screen.getByText('97.92% uptime')).toBeInTheDocument();
    expect(screen.getByText('30m downtime')).toBeInTheDocument();
    expect(screen.getByText('Avg 24 ms (8-51 ms)')).toBeInTheDocument();
    expect(screen.getByText('Config changed')).toBeInTheDocument();

    // Keyboard arrow inspection updates both readouts cleanly.
    const timelineGroup = screen.getByRole('group', { name: /Availability status timeline/i });
    expect(timelineGroup).toHaveClass('bg-page');
    expect(timelineGroup).not.toHaveClass('bg-base-200/70');
    fireEvent.keyDown(timelineGroup, { key: 'ArrowRight' });
    expect(screen.getByTestId('availability-timeline-readout')).toHaveTextContent('Reachable');
    expect(screen.getByTestId('availability-timeline-readout')).toHaveTextContent('18 ms');

    // Switching range re-queries AvailabilityHistoryAPI with the chosen range.
    fireEvent.click(screen.getByRole('button', { name: '7d' }));
    await waitFor(() => {
      expect(batchSpy).toHaveBeenCalledWith(['target-1'], '7d');
    });
  });

  it('omits the response-time chart when buckets have no latency measurements', async () => {
    vi.spyOn(AvailabilityHistoryAPI, 'batch').mockResolvedValue(
      makeHistoryResponse({
        summary: {
          reachableSeconds: 86400,
          unreachableSeconds: 0,
          indeterminateSeconds: 0,
          unknownSeconds: 0,
          coveragePercent: 100,
          availabilityPercent: 100,
        },
        buckets: [
          {
            start: '2026-11-23T12:00:00Z',
            end: '2026-11-24T12:00:00Z',
            reachableSeconds: 86400,
            unreachableSeconds: 0,
            indeterminateSeconds: 0,
            unknownSeconds: 0,
          },
        ],
        revisionBoundaries: [],
      }),
    );

    render(() => <AvailabilityDrawerHistory targetId="target-1" protocol="push" enabled />);

    expect(await screen.findByTestId('availability-drawer-timeline')).toBeInTheDocument();
    expect(screen.queryByTestId('availability-drawer-latency-chart')).toBeNull();
    expect(screen.getByText('No outages')).toBeInTheDocument();
  });

  it.each([
    [1, false],
    [2, true],
  ])('marks revision %i as a config change: %s', async (revision, marked) => {
    vi.spyOn(AvailabilityHistoryAPI, 'batch').mockResolvedValue(
      makeHistoryResponse({ revisionBoundaries: [{ revision, at: '2026-11-23T22:00:00Z' }] }),
    );
    render(() => <AvailabilityDrawerHistory targetId="target-1" enabled />);
    expect(await screen.findByTestId('availability-drawer-timeline')).toBeInTheDocument();
    expect(screen.queryByText('Config changed') !== null).toBe(marked);
  });

  it('shows a calm empty state when no history has been observed yet', async () => {
    vi.spyOn(AvailabilityHistoryAPI, 'batch').mockResolvedValue(
      makeHistoryResponse({
        summary: {
          reachableSeconds: 0,
          unreachableSeconds: 0,
          indeterminateSeconds: 0,
          unknownSeconds: 86400,
          coveragePercent: 0,
        },
        buckets: [
          {
            start: '2026-11-23T12:00:00Z',
            end: '2026-11-24T12:00:00Z',
            reachableSeconds: 0,
            unreachableSeconds: 0,
            indeterminateSeconds: 0,
            unknownSeconds: 86400,
          },
        ],
      }),
    );

    render(() => <AvailabilityDrawerHistory targetId="target-1" enabled />);

    expect(await screen.findByTestId('availability-drawer-history-empty')).toBeInTheDocument();
  });

  it('shows an error alert with mobile-sized retry when history fetch fails', async () => {
    const batchSpy = vi
      .spyOn(AvailabilityHistoryAPI, 'batch')
      .mockRejectedValueOnce(new Error('History API offline'))
      .mockResolvedValueOnce(makeHistoryResponse());

    render(() => <AvailabilityDrawerHistory targetId="target-1" enabled />);

    const alert = await screen.findByTestId('availability-drawer-history-error');
    expect(alert).toHaveAttribute('role', 'alert');
    expect(alert.className).toContain('border-amber-300');
    expect(alert).toHaveTextContent('History API offline');
    const retryBtn = screen.getByRole('button', { name: 'Retry' });
    expect(retryBtn).toHaveClass('min-h-11', 'sm:min-h-0');
    fireEvent.click(retryBtn);
    expect(await screen.findByTestId('availability-drawer-timeline')).toBeInTheDocument();
    expect(batchSpy).toHaveBeenCalledTimes(2);
  });

  it('clears prior target history immediately when switching targets or organizations', async () => {
    let resolveTarget2!: (value: AvailabilityHistoryResponse) => void;
    const target2Pending = new Promise<AvailabilityHistoryResponse>((resolve) => {
      resolveTarget2 = resolve;
    });
    const batchSpy = vi
      .spyOn(AvailabilityHistoryAPI, 'batch')
      .mockResolvedValueOnce(makeHistoryResponse())
      .mockReturnValueOnce(target2Pending)
      .mockResolvedValueOnce(
        makeHistoryResponse({
          targetId: 'target-2',
          summary: {
            reachableSeconds: 86400,
            unreachableSeconds: 0,
            indeterminateSeconds: 0,
            unknownSeconds: 0,
            coveragePercent: 100,
            availabilityPercent: 100,
            reachableLatencyMillis: { average: 9, min: 5, max: 14 },
          },
        }),
      );

    const [targetId, setTargetId] = createSignal('target-1');
    render(() => <AvailabilityDrawerHistory targetId={targetId()} enabled />);

    expect(await screen.findByText('97.92% uptime')).toBeInTheDocument();

    setTargetId('target-2');
    expect(await screen.findByTestId('availability-drawer-history-loading')).toBeInTheDocument();
    expect(screen.queryByText('97.92% uptime')).not.toBeInTheDocument();

    resolveTarget2(
      makeHistoryResponse({
        targetId: 'target-2',
        summary: {
          reachableSeconds: 80000,
          unreachableSeconds: 6400,
          indeterminateSeconds: 0,
          unknownSeconds: 0,
          coveragePercent: 100,
          availabilityPercent: 92.59,
          reachableLatencyMillis: { average: 41, min: 19, max: 77 },
        },
      }),
    );
    expect(await screen.findByText('92.59% uptime')).toBeInTheDocument();

    eventBus.emit('org_switched', 'org-b');
    expect(await screen.findByText('100% uptime')).toBeInTheDocument();
    expect(batchSpy).toHaveBeenCalledTimes(3);
  });

  it('supports keyboard Home/End, focus readout, and response-time SVG keyboard inspection', async () => {
    vi.spyOn(AvailabilityHistoryAPI, 'batch').mockResolvedValue(makeHistoryResponse());

    const { container } = render(() => <AvailabilityDrawerHistory targetId="target-1" enabled />);

    expect(await screen.findByTestId('availability-drawer-timeline')).toBeInTheDocument();

    const timelineGroup = screen.getByRole('group', { name: /Availability status timeline/i });
    fireEvent.focus(timelineGroup);
    expect(screen.getByTestId('availability-timeline-readout')).toHaveTextContent('22 ms');
    const liveRegion = container.querySelector('[aria-live="polite"]');
    expect(liveRegion).toHaveTextContent(/Reachable.*22 ms/);

    fireEvent.keyDown(timelineGroup, { key: 'Home' });
    expect(screen.getByTestId('availability-timeline-readout')).toHaveTextContent('18 ms');
    fireEvent.keyDown(timelineGroup, { key: 'End' });
    expect(screen.getByTestId('availability-timeline-readout')).toHaveTextContent('22 ms');
    fireEvent.keyDown(timelineGroup, { key: 'Escape' });
    expect(screen.getByTestId('availability-timeline-readout')).toHaveTextContent('100% observed');

    const latencyChart = screen.getByRole('img', { name: /Response time trend/i });
    expect(latencyChart).toHaveAttribute('tabindex', '0');
    fireEvent.focus(latencyChart);
    expect(screen.getByTestId('availability-latency-readout')).toHaveTextContent('22 ms');
    fireEvent.keyDown(latencyChart, { key: 'ArrowLeft' });
    expect(screen.getByTestId('availability-latency-readout')).toHaveTextContent('32 ms');
    fireEvent.keyDown(latencyChart, { key: 'Home' });
    expect(screen.getByTestId('availability-latency-readout')).toHaveTextContent('18 ms');
  });

  it('uses semantic surface fills on loading skeletons instead of dead DaisyUI classes', () => {
    vi.spyOn(AvailabilityHistoryAPI, 'batch').mockReturnValue(new Promise(() => {}));

    render(() => <AvailabilityDrawerHistory targetId="target-1" enabled />);

    const loading = screen.getByTestId('availability-drawer-history-loading');
    const skeletons = loading.querySelectorAll('.animate-pulse');
    expect(skeletons).toHaveLength(2);
    for (const skeleton of skeletons) {
      expect(skeleton).toHaveClass('bg-surface-alt', 'dark:bg-surface-hover');
      expect(skeleton).not.toHaveClass('bg-base-200/70');
    }
  });

  it('refreshes while open, but not under someone inspecting an interval', async () => {
    vi.useFakeTimers();
    try {
      const summary = makeHistoryResponse().targets[0].summary!;
      const averaging = (average: number) =>
        makeHistoryResponse({
          summary: { ...summary, reachableLatencyMillis: { average, min: 8, max: 90 } },
        });
      const batch = vi
        .spyOn(AvailabilityHistoryAPI, 'batch')
        .mockResolvedValueOnce(averaging(24))
        .mockResolvedValueOnce(averaging(41))
        .mockRejectedValueOnce(new Error('offline'))
        .mockResolvedValue(averaging(63));
      render(() => <AvailabilityDrawerHistory targetId="target-1" />);
      await vi.advanceTimersByTimeAsync(0);
      expect(screen.getByText(/^Avg 24 ms \(/)).toBeInTheDocument();

      await vi.advanceTimersByTimeAsync(30_000);
      expect(screen.getByText(/^Avg 41 ms \(/)).toBeInTheDocument();

      const timeline = screen.getByRole('group', { name: /Availability status timeline/ });
      fireEvent.keyDown(timeline, { key: 'Home' });
      await vi.advanceTimersByTimeAsync(90_000);
      expect(batch).toHaveBeenCalledTimes(2);

      fireEvent.keyDown(timeline, { key: 'Escape' });
      await vi.advanceTimersByTimeAsync(30_000);
      expect(batch).toHaveBeenCalledTimes(3);
      expect(screen.getByText(/^Avg 41 ms \(/)).toBeInTheDocument();
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();

      await vi.advanceTimersByTimeAsync(30_000);
      expect(screen.getByText(/^Avg 63 ms \(/)).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });
});
