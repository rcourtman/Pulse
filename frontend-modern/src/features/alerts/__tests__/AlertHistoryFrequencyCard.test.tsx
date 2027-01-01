import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import * as tooltipModule from '@/components/shared/Tooltip';
import { AlertHistoryFrequencyCard } from '../AlertHistoryFrequencyCard';
import type { AlertHistoryState } from '../useAlertHistoryState';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const counts = (critical: number, warning: number, info: number) => ({ critical, warning, info });

function createFrequencyCardState(options?: {
  withAxis?: boolean;
  buckets?: number[];
  severityBuckets?: ReturnType<typeof counts>[];
  severities?: string[];
}) {
  const [selectedBarIndex, setSelectedBarIndex] = createSignal<number | null>(null);
  const buckets = options?.buckets ?? [0, 1, 2];
  const state = {
    alertData: () => (options?.severities ?? []).map((severity) => ({ severity })),
    selectedBucketDetails: () => null,
    bucketDurationLabel: () => '1 hour',
    rangeSummary: () => null,
    selectedBarIndex,
    setSelectedBarIndex,
    alertTrends: () => ({
      buckets,
      severityBuckets: options?.severityBuckets ?? buckets.map((value) => counts(0, value, 0)),
      max: Math.max(...buckets, 1),
      bucketTimes: buckets.map((_, index) => index * 60 * 60 * 1000),
      bucketSize: 1,
    }),
    formatBucketRange: (start: number) => `Period ${start}`,
    axisTicks: () =>
      options?.withAxis
        ? [
            { label: 'Start', position: 0, align: 'start' },
            { label: 'End', position: 1, align: 'end' },
          ]
        : [],
  } as unknown as AlertHistoryState;

  return { selectedBarIndex, state };
}

describe('AlertHistoryFrequencyCard', () => {
  it('uses native, visible-focus period buttons with WCAG-sized pointer targets', () => {
    const { state } = createFrequencyCardState();
    const { container } = render(() => <AlertHistoryFrequencyCard state={state} />);

    const group = screen.getByRole('group', {
      name: 'Filter alert history by time period',
    });
    expect(group).toHaveClass('overflow-x-auto');

    const buckets = Array.from(
      container.querySelectorAll<HTMLButtonElement>('[data-alert-frequency-bucket]'),
    );
    expect(buckets).toHaveLength(3);
    for (const bucket of buckets) {
      expect(bucket.tagName).toBe('BUTTON');
      expect(bucket).toHaveAttribute('type', 'button');
      expect(bucket).toHaveClass('h-12');
      expect(bucket).toHaveClass('min-w-6');
      expect(bucket).toHaveClass('focus-visible:ring-2');
    }
  });

  it('selects and clears a period while keeping aria-pressed in sync', () => {
    const { selectedBarIndex, state } = createFrequencyCardState();
    const { container } = render(() => <AlertHistoryFrequencyCard state={state} />);
    const secondBucket = container.querySelector<HTMLButtonElement>(
      '[data-alert-frequency-bucket="1"]',
    );

    expect(secondBucket).not.toBeNull();
    expect(secondBucket).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(secondBucket!);
    expect(selectedBarIndex()).toBe(1);
    expect(secondBucket).toHaveAttribute('aria-pressed', 'true');

    fireEvent.click(secondBucket!);
    expect(selectedBarIndex()).toBeNull();
    expect(secondBucket).toHaveAttribute('aria-pressed', 'false');
  });

  it('keeps the time axis inside the same horizontal scroll surface as the bars', () => {
    const { state } = createFrequencyCardState({ withAxis: true });
    const { container } = render(() => <AlertHistoryFrequencyCard state={state} />);
    const scrollSurface = container.querySelector('[data-alert-frequency-scroll]');
    const axisTicks = screen.getAllByTestId('alert-frequency-axis-tick');

    expect(scrollSurface).not.toBeNull();
    expect(axisTicks).toHaveLength(2);
    expect(axisTicks.every((tick) => scrollSurface!.contains(tick))).toBe(true);
  });
  it('stacks each period by severity in the legend colours, critical at the base', () => {
    const { state } = createFrequencyCardState({
      buckets: [3, 0],
      severityBuckets: [counts(1, 2, 0), counts(0, 0, 0)],
    });
    const { container } = render(() => <AlertHistoryFrequencyCard state={state} />);

    const bar = container.querySelector(
      '[data-alert-frequency-bucket="0"] [data-alert-frequency-bar]',
    );
    const segments = Array.from(
      bar!.querySelectorAll<HTMLElement>('[data-alert-frequency-segment]'),
    );
    // The bar stacks from the bottom (flex-col-reverse), so the first segment
    // sits on the baseline.
    expect(bar).toHaveClass('flex-col-reverse');
    expect(segments.map((segment) => segment.dataset.alertFrequencySegment)).toEqual([
      'critical',
      'warning',
    ]);
    expect(segments[0]).toHaveClass('bg-red-500');
    expect(segments[1]).toHaveClass('bg-amber-700', 'dark:bg-yellow-500');
    expect(segments[0].style.height).toBe(`${(1 / 3) * 100}%`);
    expect(
      container.querySelectorAll(
        '[data-alert-frequency-bucket="1"] [data-alert-frequency-segment]',
      ),
    ).toHaveLength(0);

    const button = container.querySelector('[data-alert-frequency-bucket="0"]');
    expect(button?.getAttribute('aria-label')).toContain('3 alerts (1 critical, 2 warnings)');
  });

  it('scales bars from the busiest period so a burst stands well clear', () => {
    const { state } = createFrequencyCardState({ buckets: [1, 4, 25, 0] });
    const { container } = render(() => <AlertHistoryFrequencyCard state={state} />);
    const heights = Array.from(
      container.querySelectorAll<HTMLElement>('[data-alert-frequency-bar]'),
    ).map((bar) => bar.style.height);

    // Square root of each period's share of the busiest: 25 alerts read five
    // times taller than one (the old log scale drew 8px, 13px and 26px, so a
    // 25-alert burst looked barely three times one alert).
    expect(heights).toEqual(['8px', '16px', '40px', '0px']);
  });

  it('counts every severity in the legend, info only when present', () => {
    const { state } = createFrequencyCardState({
      severities: ['critical', 'warning', 'warning', 'info', 'Critical'],
    });
    const { container } = render(() => <AlertHistoryFrequencyCard state={state} />);
    const legend = container.querySelector('[data-alert-frequency-legend]');
    expect(legend?.textContent).toBe('2 critical2 warnings1 info');

    cleanup();
    const quiet = createFrequencyCardState({ severities: ['warning'] });
    const view = render(() => <AlertHistoryFrequencyCard state={quiet.state} />);
    expect(view.container.querySelector('[data-alert-frequency-legend]')?.textContent).toBe(
      '0 critical1 warning',
    );
  });

  it('rings the selected period and keeps every other bar at full strength', () => {
    const { state } = createFrequencyCardState();
    const { container } = render(() => <AlertHistoryFrequencyCard state={state} />);
    fireEvent.click(container.querySelector('[data-alert-frequency-bucket="2"]')!);

    // Dimming the rest would drop their fills under 3:1 on the light surface,
    // and they still carry severity and remain clickable.
    const bars = Array.from(container.querySelectorAll('[data-alert-frequency-bar]'));
    expect(bars[2]).toHaveClass('ring-2');
    expect(bars[1]).not.toHaveClass('ring-2');
    for (const bar of bars) expect(bar.className).not.toMatch(/opacity-/);
  });

  it('shows scroll hints only for periods outside the visible chart', () => {
    const { state } = createFrequencyCardState({ buckets: [0, 1, 2, 3, 4, 5] });
    const { container } = render(() => <AlertHistoryFrequencyCard state={state} />);
    const scrollSurface = container.querySelector<HTMLDivElement>('[data-alert-frequency-scroll]')!;

    Object.defineProperty(scrollSurface, 'scrollWidth', { value: 900, configurable: true });
    Object.defineProperty(scrollSurface, 'clientWidth', { value: 320, configurable: true });
    scrollSurface.scrollLeft = 0;

    window.dispatchEvent(new Event('resize'));
    const hints = () => container.querySelector('[data-alert-frequency-scroll-hint]');
    expect(hints()).toHaveTextContent(/^Scroll later →$/);

    scrollSurface.scrollLeft = 240;
    fireEvent.scroll(scrollSurface);
    expect(hints()).toHaveTextContent('← Scroll earlier');
    expect(hints()).toHaveTextContent('Scroll later →');

    scrollSurface.scrollLeft = scrollSurface.scrollWidth - scrollSurface.clientWidth;
    fireEvent.scroll(scrollSurface);
    expect(hints()).toHaveTextContent(/^← Scroll earlier$/);
    expect(container.querySelector('[data-alert-frequency-fade="left"]')).not.toBeNull();

    Object.defineProperty(scrollSurface, 'clientWidth', { value: 900 });
    scrollSurface.scrollLeft = 0;
    window.dispatchEvent(new Event('resize'));
    expect(hints()).toBeNull();
    expect(screen.getByText('No alerts · 1 hour per bar')).toBeVisible();
  });

  it('opens tooltips on full-button hover and keyboard focus without native title collision and dismisses on Escape or unmount', () => {
    const showSpy = vi.spyOn(tooltipModule, 'showTooltip').mockImplementation(() => undefined);
    const hideSpy = vi.spyOn(tooltipModule, 'hideTooltip').mockImplementation(() => undefined);
    const { state } = createFrequencyCardState({
      buckets: [0, 3],
      severityBuckets: [counts(0, 0, 0), counts(1, 2, 0)],
    });
    const view = render(() => <AlertHistoryFrequencyCard state={state} />);

    const quietButton = view.container.querySelector<HTMLButtonElement>(
      '[data-alert-frequency-bucket="0"]',
    )!;
    const activeButton = view.container.querySelector<HTMLButtonElement>(
      '[data-alert-frequency-bucket="1"]',
    )!;
    const activeBar = activeButton.querySelector('[data-alert-frequency-bar]')!;
    expect(activeBar).not.toHaveAttribute('title');

    fireEvent.focus(activeButton);
    expect(showSpy).toHaveBeenLastCalledWith(
      '3 alerts: 1 critical, 2 warnings\n1 hour period\nPeriod 3600000',
      expect.any(Number),
      expect.any(Number),
      { align: 'center', direction: 'up' },
    );

    fireEvent.keyDown(activeButton, { key: 'Escape' });
    expect(hideSpy).toHaveBeenCalledTimes(1);

    fireEvent.mouseEnter(quietButton);
    expect(showSpy).toHaveBeenLastCalledWith(
      'No alerts\n1 hour period\nPeriod 0',
      expect.any(Number),
      expect.any(Number),
      { align: 'center', direction: 'up' },
    );

    fireEvent.blur(quietButton);
    expect(hideSpy).toHaveBeenCalledTimes(2);

    view.unmount();
    expect(hideSpy).toHaveBeenCalledTimes(3);
  });

  it('highlights selected quiet periods visibly and shows the selected bucket count summary', () => {
    const { selectedBarIndex, state } = createFrequencyCardState({
      buckets: [0, 3],
      severityBuckets: [counts(0, 0, 0), counts(1, 2, 0)],
    });
    const stateWithSelection = {
      ...state,
      selectedBucketDetails: () =>
        selectedBarIndex() === null
          ? null
          : {
              rangeLabel: `Period ${selectedBarIndex()! * 3600000}`,
              start: selectedBarIndex()! * 3600000,
              end: (selectedBarIndex()! + 1) * 3600000,
            },
    } as unknown as AlertHistoryState;

    const { container } = render(() => <AlertHistoryFrequencyCard state={stateWithSelection} />);
    const quietButton = container.querySelector<HTMLButtonElement>(
      '[data-alert-frequency-bucket="0"]',
    )!;
    const activeButton = container.querySelector<HTMLButtonElement>(
      '[data-alert-frequency-bucket="1"]',
    )!;

    fireEvent.click(quietButton);
    expect(quietButton).toHaveClass('bg-blue-500/15', 'ring-1');
    expect(container.querySelector('[data-alert-frequency-selection-summary]')).toHaveTextContent(
      'No alerts',
    );

    fireEvent.click(activeButton);
    expect(activeButton).toHaveClass('bg-blue-500/15', 'ring-1');
    expect(quietButton).not.toHaveClass('bg-blue-500/15');
    expect(container.querySelector('[data-alert-frequency-selection-summary]')).toHaveTextContent(
      '3 alerts (1 critical, 2 warnings)',
    );
  });

  it('preserves period button focus, scroll position, and live tooltip content when trend counts update', () => {
    const showSpy = vi.spyOn(tooltipModule, 'showTooltip').mockImplementation(() => undefined);
    const hideSpy = vi.spyOn(tooltipModule, 'hideTooltip').mockImplementation(() => undefined);
    const [selectedBarIndex, setSelectedBarIndex] = createSignal<number | null>(null);
    const [timeFilter, setTimeFilter] = createSignal<'24h' | '7d'>('24h');
    const [trends, setTrends] = createSignal({
      buckets: [0, 1, 2],
      severityBuckets: [counts(0, 0, 0), counts(0, 1, 0), counts(1, 1, 0)],
      max: 2,
      bucketTimes: [0, 3600000, 7200000],
      bucketSize: 1,
    });
    const state = {
      timeFilter,
      alertData: () => [],
      selectedBucketDetails: () => null,
      bucketDurationLabel: () => '1 hour',
      rangeSummary: () => null,
      selectedBarIndex,
      setSelectedBarIndex,
      alertTrends: trends,
      formatBucketRange: (start: number) => `Period ${start}`,
      axisTicks: () => [],
    } as unknown as AlertHistoryState;

    const { container } = render(() => <AlertHistoryFrequencyCard state={state} />);
    const scrollSurface = container.querySelector<HTMLDivElement>('[data-alert-frequency-scroll]')!;
    Object.defineProperty(scrollSurface, 'scrollWidth', { value: 900, configurable: true });
    Object.defineProperty(scrollSurface, 'clientWidth', { value: 320, configurable: true });
    scrollSurface.scrollLeft = 140;

    const secondBucket = container.querySelector<HTMLButtonElement>(
      '[data-alert-frequency-bucket="1"]',
    )!;
    secondBucket.focus();
    fireEvent.focus(secondBucket);
    expect(document.activeElement).toBe(secondBucket);
    expect(showSpy).toHaveBeenLastCalledWith(
      '1 alert: 1 warning\n1 hour period\nPeriod 3600000',
      expect.any(Number),
      expect.any(Number),
      { align: 'center', direction: 'up' },
    );

    // Live alert arrives in the same period window: keep button DOM, focus, scroll position, and refresh tooltip.
    setTrends({
      buckets: [0, 3, 2],
      severityBuckets: [counts(0, 0, 0), counts(1, 2, 0), counts(1, 1, 0)],
      max: 3,
      bucketTimes: [0, 3600000, 7200000],
      bucketSize: 1,
    });
    expect(container.querySelector<HTMLButtonElement>('[data-alert-frequency-bucket="1"]')).toBe(
      secondBucket,
    );
    expect(document.activeElement).toBe(secondBucket);
    expect(scrollSurface.scrollLeft).toBe(140);
    expect(showSpy).toHaveBeenLastCalledWith(
      '3 alerts: 1 critical, 2 warnings\n1 hour period\nPeriod 3600000',
      expect.any(Number),
      expect.any(Number),
      { align: 'center', direction: 'up' },
    );

    // Switching period layout snaps back to the latest edge and hides an out-of-range tooltip.
    setTimeFilter('7d');
    setTrends({
      buckets: [1],
      severityBuckets: [counts(1, 0, 0)],
      max: 1,
      bucketTimes: [0],
      bucketSize: 6,
    });
    expect(hideSpy).toHaveBeenCalledTimes(1);
    expect(scrollSurface.scrollLeft).toBe(900);
  });

  it('returns a keyboard to the period after Clear filter', () => {
    const { state } = createFrequencyCardState();
    const { container } = render(() => <AlertHistoryFrequencyCard state={state} />);
    const bucket = container.querySelector<HTMLButtonElement>('[data-alert-frequency-bucket="1"]')!;
    fireEvent.click(bucket);
    const clear = screen.getByRole('button', { name: 'Clear filter' });
    clear.focus();
    fireEvent.click(clear, { detail: 0 });
    expect(bucket).toHaveFocus();
  });
});
