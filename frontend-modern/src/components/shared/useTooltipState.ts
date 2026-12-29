import { createEffect, createSignal, onCleanup } from 'solid-js';
import type { Accessor } from 'solid-js';
import {
  resolveTooltipPosition,
  sanitizeTooltipContent,
  type TooltipOptions,
  type TooltipPosition,
  type TooltipViewportRect,
} from './tooltipModel';
import { supportsHoverTooltips } from './hoverCapability';

interface TooltipStateOptions extends TooltipOptions {
  content: string;
  visible: boolean;
  x: number;
  y: number;
}

interface TooltipPortalStateOptions extends TooltipOptions {
  maxWidth?: number;
  when: boolean;
  x: number;
  y: number;
}

interface TooltipLayoutStateOptions {
  align: Accessor<TooltipOptions['align'] | undefined>;
  direction: Accessor<TooltipOptions['direction'] | undefined>;
  maxWidth: Accessor<number | undefined>;
  visible: Accessor<boolean>;
  x: Accessor<number>;
  y: Accessor<number>;
}

interface TooltipInstance {
  hide: () => void;
  show: (content: string, x: number, y: number, options?: TooltipOptions) => void;
}

let tooltipInstance: TooltipInstance | null = null;
let endPressedTooltip: (() => void) | null = null;

function useTooltipLayoutState(options: TooltipLayoutStateOptions): {
  maxWidth: Accessor<number>;
  position: Accessor<TooltipPosition>;
  setTooltipRef: (el: HTMLDivElement) => void;
  viewport: Accessor<TooltipViewportRect>;
} {
  let tooltipRef: HTMLDivElement | undefined;
  let positionRafId: number | null = null;
  let activeLayout: (TooltipOptions & { x: number; y: number }) | undefined;
  const [position, setPosition] = createSignal<TooltipPosition>({ left: 0, top: 0 });
  const [viewport, setViewport] = createSignal<TooltipViewportRect>({
    height: typeof window === 'undefined' ? 0 : window.innerHeight,
    width: typeof window === 'undefined' ? 0 : window.innerWidth,
  });

  const updateViewport = () => {
    if (typeof window === 'undefined') return;
    setViewport({ height: window.innerHeight, width: window.innerWidth });
  };

  const updatePosition = () => {
    if (typeof window === 'undefined' || !tooltipRef || !activeLayout) return;
    updateViewport();
    const rect = tooltipRef.getBoundingClientRect();
    setPosition(
      resolveTooltipPosition({
        ...activeLayout,
        rect,
        viewportHeight: window.innerHeight,
        viewportWidth: window.innerWidth,
      }),
    );
  };

  const schedulePositionUpdate = () => {
    if (typeof window === 'undefined') return;
    if (positionRafId !== null) {
      window.cancelAnimationFrame(positionRafId);
    }
    positionRafId = window.requestAnimationFrame(() => {
      positionRafId = null;
      updatePosition();
    });
  };

  // Only an open tooltip follows the viewport. Hidden instances (one per metric
  // bar or sparkline on every table row) hold no window listener; the viewport
  // is re-read when they open.
  createEffect(() => {
    if (typeof window === 'undefined' || !options.visible()) return;
    updateViewport();
    const handleResize = () => {
      updateViewport();
      schedulePositionUpdate();
    };
    window.addEventListener('resize', handleResize);
    onCleanup(() => window.removeEventListener('resize', handleResize));
  });

  createEffect(() => {
    if (!options.visible()) {
      activeLayout = undefined;
      tooltipRef = undefined;
      if (typeof window !== 'undefined' && positionRafId !== null) {
        window.cancelAnimationFrame(positionRafId);
        positionRafId = null;
      }
      setPosition({ left: options.x(), top: options.y() });
      return;
    }

    // JSX prop getters can create memos (for example, a compound `when`).
    // Read them under this effect's owner. The animation frame only measures
    // the DOM and positions it using the latest snapshot.
    activeLayout = {
      align: options.align(),
      direction: options.direction(),
      maxWidth: options.maxWidth(),
      x: options.x(),
      y: options.y(),
    };
    schedulePositionUpdate();
  });

  onCleanup(() => {
    if (typeof window !== 'undefined' && positionRafId !== null) {
      window.cancelAnimationFrame(positionRafId);
      positionRafId = null;
    }
  });

  return {
    maxWidth: () =>
      Math.max(48, Math.min(options.maxWidth() ?? 240, Math.max(48, viewport().width - 8))),
    position,
    setTooltipRef: (el) => {
      tooltipRef = el;
      if (activeLayout) {
        schedulePositionUpdate();
      }
    },
    viewport,
  };
}

export function useTooltipState(options: TooltipStateOptions): {
  maxWidth: Accessor<number>;
  position: Accessor<TooltipPosition>;
  sanitizedContent: Accessor<string>;
  setTooltipRef: (el: HTMLDivElement) => void;
  viewport: Accessor<TooltipViewportRect>;
} {
  const layout = useTooltipLayoutState({
    align: () => options.align,
    direction: () => options.direction,
    maxWidth: () => options.maxWidth,
    visible: () => options.visible,
    x: () => options.x,
    y: () => options.y,
  });

  return {
    maxWidth: layout.maxWidth,
    position: layout.position,
    sanitizedContent: () => sanitizeTooltipContent(options.content),
    setTooltipRef: layout.setTooltipRef,
    viewport: layout.viewport,
  };
}

export function useTooltipPortalState(options: TooltipPortalStateOptions): {
  maxWidth: Accessor<number>;
  position: Accessor<TooltipPosition>;
  setTooltipRef: (el: HTMLDivElement) => void;
  viewport: Accessor<TooltipViewportRect>;
} {
  return useTooltipLayoutState({
    align: () => options.align,
    direction: () => options.direction,
    maxWidth: () => options.maxWidth ?? 320,
    // Matches the portal's render gate: a touch device never shows it.
    visible: () => options.when && supportsHoverTooltips(),
    x: () => options.x,
    y: () => options.y,
  });
}

export function createTooltipSystemState() {
  const [visible, setVisible] = createSignal(false);
  const [content, setContent] = createSignal('');
  const [position, setPosition] = createSignal({ x: 0, y: 0 });
  const [options, setOptions] = createSignal<TooltipOptions>({});

  tooltipInstance = {
    show: (contentValue, x, y, nextOptions) => {
      setContent(contentValue);
      setPosition({ x, y });
      setOptions(nextOptions ?? {});
      setVisible(true);
    },
    hide: () => {
      setVisible(false);
    },
  };

  return {
    content,
    options,
    position,
    visible,
  };
}

export function showTooltip(content: string, x: number, y: number, options?: TooltipOptions) {
  if (!supportsHoverTooltips()) {
    if (!endPressedTooltip) tooltipInstance?.hide();
    return;
  }
  endPressedTooltip?.();
  tooltipInstance?.show(content, x, y, options);
}

/**
 * For a press that asks why, such as a tap on a locked control. Hover UI stays
 * off on touch screens, but this was asked for, so it shows on every device.
 * A touch screen has no real mouse-leave to end it, and the synthesized one
 * arrives as soon as the tooltip mounts, so there the next press or scroll does.
 */
export function showPressedTooltip(content: string, target: Element, keepOnScroll?: () => boolean) {
  endPressedTooltip?.();
  const rect = target.getBoundingClientRect();
  tooltipInstance?.show(content, rect.left + rect.width / 2, rect.top, {
    align: 'center',
    direction: 'up',
  });
  const dismiss = () => {
    endPressedTooltip?.();
    tooltipInstance?.hide();
  };
  const scrolled = () => {
    if (!keepOnScroll?.()) dismiss();
  };
  document.addEventListener('pointerdown', dismiss, true);
  window.addEventListener('scroll', scrolled, true);
  const detach = () => {
    document.removeEventListener('pointerdown', dismiss, true);
    window.removeEventListener('scroll', scrolled, true);
    endPressedTooltip = null;
  };
  endPressedTooltip = detach;
  // A refreshed or unmounted control can retire its own message on touch.
  return () => {
    if (endPressedTooltip === detach) dismiss();
  };
}

export function hideTooltip() {
  if (endPressedTooltip && !supportsHoverTooltips()) return;
  endPressedTooltip?.();
  tooltipInstance?.hide();
}
