import { For, createEffect, createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, waitFor } from '@solidjs/testing-library';
import { TooltipPortal } from '@/components/shared/TooltipPortal';

describe('TooltipPortal', () => {
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('disposes computations from a compound visibility prop after deferred positioning', () => {
    vi.useFakeTimers();
    const [detailsOpen, setDetailsOpen] = createSignal(false);
    const readDetailsOpen = vi.fn(() => detailsOpen());
    const [hovered, setHovered] = createSignal(false);
    const [x, setX] = createSignal(120);
    const [reading, setReading] = createSignal('48%');
    const observed = vi.fn();
    const Content = () => {
      createEffect(() => observed(reading()));
      return <span>{reading()}</span>;
    };

    // Like StackedMemoryBar, this JSX condition creates a memo in the prop getter.
    const { unmount } = render(() => (
      <TooltipPortal when={!readDetailsOpen() && hovered()} x={x()} y={90}>
        <Content />
      </TooltipPortal>
    ));
    const portal = () => document.querySelector('[data-tooltip-portal]');

    setHovered(true);
    vi.advanceTimersToNextFrame();
    expect(portal()).toHaveTextContent('48%');
    setReading('61%');
    setX(200);
    window.dispatchEvent(new Event('resize'));
    vi.advanceTimersToNextFrame();
    expect(portal()).toHaveTextContent('61%');
    expect(portal()?.closest('foreignObject')).toHaveAttribute('x', '200');

    setHovered(false);
    expect(portal()).toBeNull();
    observed.mockClear();
    setReading('73%');
    expect(observed).not.toHaveBeenCalled();
    setHovered(true);
    vi.advanceTimersToNextFrame();
    expect(portal()).toHaveTextContent('73%');

    unmount();
    observed.mockClear();
    readDetailsOpen.mockClear();
    setReading('80%');
    setDetailsOpen(true);
    expect(observed).not.toHaveBeenCalled();
    expect(readDetailsOpen).not.toHaveBeenCalled();
  });

  it('cancels pending measurements on a rapid leave and on unmount', () => {
    vi.useFakeTimers();
    const measure = vi.spyOn(HTMLDivElement.prototype, 'getBoundingClientRect');
    const [visible, setVisible] = createSignal(false);
    const { unmount } = render(() => (
      <TooltipPortal when={visible()} x={120} y={90}>
        Memory
      </TooltipPortal>
    ));

    setVisible(true);
    setVisible(false);
    vi.advanceTimersToNextFrame();
    expect(measure).not.toHaveBeenCalled();
    setVisible(true);
    vi.advanceTimersToNextFrame();
    expect(measure).toHaveBeenCalledTimes(1);
    window.dispatchEvent(new Event('resize'));
    unmount();
    vi.advanceTimersToNextFrame();
    expect(measure).toHaveBeenCalledTimes(1);
    expect(document.querySelector('[data-tooltip-portal]')).toBeNull();
  });

  it('does not render floating portal content for a coarse touch pointer', () => {
    vi.stubGlobal(
      'matchMedia',
      vi.fn().mockReturnValue({
        matches: false,
        media: '(hover: hover) and (pointer: fine)',
      }),
    );
    const addListener = vi.spyOn(window, 'addEventListener');

    render(() => (
      <TooltipPortal when x={120} y={80}>
        <span>Touch-only detail</span>
      </TooltipPortal>
    ));

    expect(document.body.querySelector('[data-tooltip-portal="true"]')).toBeNull();
    expect(addListener.mock.calls.filter(([type]) => type === 'resize')).toHaveLength(0);
  });

  it('renders portal content without inline styles', async () => {
    const raf = vi
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((callback: FrameRequestCallback) => {
        callback(0);
        return 1;
      });

    render(() => (
      <TooltipPortal when x={120} y={80}>
        <span>Memory Composition</span>
      </TooltipPortal>
    ));

    await waitFor(() => {
      expect(document.body.querySelector('[data-tooltip-portal="true"]')).not.toBeNull();
    });

    const tooltip = document.body.querySelector(
      '[data-tooltip-portal="true"]',
    ) as HTMLElement | null;
    const portal = tooltip?.closest('foreignObject');
    expect(tooltip?.textContent).toContain('Memory Composition');
    expect(Number.parseFloat(portal?.getAttribute('x') ?? '0')).toBeGreaterThan(0);
    expect(Number.parseFloat(portal?.getAttribute('y') ?? '0')).toBeGreaterThan(0);
    expect(document.body.querySelector('[style]')).toBeNull();
    expect(raf).toHaveBeenCalled();
  });

  it('repositions when a hidden portal becomes visible with live coordinates', async () => {
    const raf = vi
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((callback: FrameRequestCallback) => {
        callback(0);
        return 1;
      });

    const getBoundingClientRect = vi
      .spyOn(HTMLDivElement.prototype, 'getBoundingClientRect')
      .mockReturnValue({
        width: 180,
        height: 40,
        left: 0,
        top: 0,
        right: 180,
        bottom: 40,
        x: 0,
        y: 0,
        toJSON: () => ({}),
      } as DOMRect);

    const [when, setWhen] = createSignal(false);
    const [x, setX] = createSignal(0);
    const [y, setY] = createSignal(0);

    render(() => (
      <TooltipPortal when={when()} x={x()} y={y()}>
        <span>Memory Composition</span>
      </TooltipPortal>
    ));

    setX(240);
    setY(180);
    setWhen(true);

    await waitFor(() => {
      const tooltip = document.body.querySelector('[data-tooltip-portal="true"]');
      const portal = tooltip?.closest('foreignObject');
      expect(tooltip).not.toBeNull();
      expect(Number.parseFloat(portal?.getAttribute('x') ?? '0')).toBeGreaterThan(0);
      expect(Number.parseFloat(portal?.getAttribute('y') ?? '0')).toBeGreaterThan(0);
    });

    expect(raf).toHaveBeenCalled();
    expect(getBoundingClientRect).toHaveBeenCalled();
  });

  it('repositions while the portal stays visible and coordinates keep changing', async () => {
    vi.spyOn(window, 'requestAnimationFrame').mockImplementation(
      (callback: FrameRequestCallback) => {
        callback(0);
        return 1;
      },
    );

    vi.spyOn(HTMLDivElement.prototype, 'getBoundingClientRect').mockReturnValue({
      width: 180,
      height: 40,
      left: 0,
      top: 0,
      right: 180,
      bottom: 40,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    } as DOMRect);

    const [x, setX] = createSignal(180);
    const [y, setY] = createSignal(120);

    render(() => (
      <TooltipPortal when x={x()} y={y()}>
        <span>Memory Composition</span>
      </TooltipPortal>
    ));

    const readPortalPosition = () => {
      const portal = document.body.querySelector('foreignObject');
      return {
        x: Number.parseFloat(portal?.getAttribute('x') ?? 'NaN'),
        y: Number.parseFloat(portal?.getAttribute('y') ?? 'NaN'),
      };
    };

    await waitFor(() => {
      const position = readPortalPosition();
      expect(position.x).toBeGreaterThan(0);
      expect(position.y).toBeGreaterThan(0);
    });

    const initialPosition = readPortalPosition();

    setX(320);
    setY(220);

    await waitFor(() => {
      const position = readPortalPosition();
      expect(position.x).toBeGreaterThan(initialPosition.x + 100);
      expect(position.y).toBeGreaterThan(initialPosition.y + 80);
    });
  });

  it('holds a window resize listener only while the portal is visible', () => {
    const addListener = vi.spyOn(window, 'addEventListener');
    const removeListener = vi.spyOn(window, 'removeEventListener');
    const resizeCalls = (spy: { mock: { calls: unknown[][] } }) =>
      spy.mock.calls.filter(([type]) => type === 'resize').length;

    const [when, setWhen] = createSignal(false);

    render(() => (
      <>
        <For each={[1, 2, 3]}>
          {() => (
            <TooltipPortal when={false} x={40} y={40}>
              <span>Hidden row tooltip</span>
            </TooltipPortal>
          )}
        </For>
        <TooltipPortal when={when()} x={120} y={80}>
          <span>Memory Composition</span>
        </TooltipPortal>
      </>
    ));

    expect(resizeCalls(addListener)).toBe(0);

    setWhen(true);
    expect(resizeCalls(addListener)).toBe(1);
    expect(resizeCalls(removeListener)).toBe(0);

    setWhen(false);
    expect(resizeCalls(addListener)).toBe(1);
    expect(resizeCalls(removeListener)).toBe(1);
  });

  it('follows a window resize while the portal is open', async () => {
    const innerWidth = Object.getOwnPropertyDescriptor(window, 'innerWidth');
    const setInnerWidth = (value: number) =>
      Object.defineProperty(window, 'innerWidth', { configurable: true, value, writable: true });

    vi.spyOn(window, 'requestAnimationFrame').mockImplementation(
      (callback: FrameRequestCallback) => {
        callback(0);
        return 1;
      },
    );
    vi.spyOn(HTMLDivElement.prototype, 'getBoundingClientRect').mockReturnValue({
      width: 180,
      height: 40,
      left: 0,
      top: 0,
      right: 180,
      bottom: 40,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    } as DOMRect);

    try {
      setInnerWidth(1024);
      render(() => (
        <TooltipPortal when x={900} y={120}>
          <span>Memory Composition</span>
        </TooltipPortal>
      ));

      const readPortal = () => {
        const portal = document.body.querySelector('foreignObject');
        return {
          viewBox: portal?.closest('svg')?.getAttribute('viewBox'),
          x: Number.parseFloat(portal?.getAttribute('x') ?? 'NaN'),
        };
      };

      await waitFor(() => {
        expect(readPortal().viewBox).toBe(`0 0 1024 ${window.innerHeight}`);
        expect(readPortal().x).toBe(810);
      });

      setInnerWidth(600);
      window.dispatchEvent(new Event('resize'));

      await waitFor(() => {
        expect(readPortal().viewBox).toBe(`0 0 600 ${window.innerHeight}`);
        // Clamped inside the narrower viewport: 600 - 180 wide - 4 padding.
        expect(readPortal().x).toBe(416);
      });
    } finally {
      if (innerWidth) Object.defineProperty(window, 'innerWidth', innerWidth);
    }
  });

  it('opens against the live viewport after resizes it did not listen to', async () => {
    const innerWidth = Object.getOwnPropertyDescriptor(window, 'innerWidth');
    const setInnerWidth = (value: number) =>
      Object.defineProperty(window, 'innerWidth', { configurable: true, value, writable: true });

    vi.spyOn(window, 'requestAnimationFrame').mockImplementation(
      (callback: FrameRequestCallback) => {
        callback(0);
        return 1;
      },
    );
    vi.spyOn(HTMLDivElement.prototype, 'getBoundingClientRect').mockReturnValue({
      width: 180,
      height: 40,
      left: 0,
      top: 0,
      right: 180,
      bottom: 40,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    } as DOMRect);

    try {
      setInnerWidth(1024);
      const [when, setWhen] = createSignal(false);
      render(() => (
        <TooltipPortal when={when()} x={900} y={120}>
          <span>Memory Composition</span>
        </TooltipPortal>
      ));

      setInnerWidth(600);
      window.dispatchEvent(new Event('resize'));
      setWhen(true);

      await waitFor(() => {
        const portal = document.body.querySelector('foreignObject');
        expect(portal?.closest('svg')?.getAttribute('viewBox')).toBe(
          `0 0 600 ${window.innerHeight}`,
        );
        expect(Number.parseFloat(portal?.getAttribute('x') ?? 'NaN')).toBe(416);
      });
    } finally {
      if (innerWidth) Object.defineProperty(window, 'innerWidth', innerWidth);
    }
  });
});
