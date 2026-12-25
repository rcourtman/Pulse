import { Show, createMemo, createSignal, type Accessor, type Component, type JSX } from 'solid-js';

import { createSummaryInteractiveRowPreviewHandlers } from '@/components/shared/summaryInteractionA11y';

interface RowHistoryLensOptions {
  /** Whether hovering or focusing this row may open its history. */
  enabled: Accessor<boolean>;
  /** Whether there is a line to draw; until then the row keeps its bars. */
  hasHistory: Accessor<boolean>;
  onPreview?: () => void;
  onPreviewEnd?: () => void;
}

/**
 * One table row's History hover: the pointer and focus handlers that open and
 * close it, whether its sparklines replace the bars yet, and the cursor those
 * sparklines share.
 */
export const createRowHistoryLens = (options: RowHistoryLensOptions) => {
  const [active, setActive] = createSignal(false);
  const [cursorRatio, setCursorRatio] = createSignal<number | null>(null);
  const visible = createMemo(() => options.enabled() && active() && options.hasHistory());
  const handlers = createSummaryInteractiveRowPreviewHandlers({
    onPreview: () => {
      if (!options.enabled()) return;
      setActive(true);
      options.onPreview?.();
    },
    onPreviewClear: () => {
      setActive(false);
      setCursorRatio(null);
      options.onPreviewEnd?.();
    },
  });
  return { active, visible, handlers, cursorRatio, setCursorRatio };
};

/**
 * Swapping out a measured bar on hover discards its ResizeObserver width.
 * Keep it in the same grid cell while the preview is visible. Permanent
 * Trends mode only needs the sparkline.
 */
export const MetricBarWithHistory: Component<{
  trends?: boolean;
  preview: boolean;
  bar: JSX.Element;
  children: JSX.Element;
}> = (props) => (
  <div class="grid grid-cols-1 items-center">
    <Show when={!props.trends}>
      <div
        class="col-start-1 row-start-1 min-w-0"
        classList={{ invisible: props.preview }}
        inert={props.preview}
      >
        {props.bar}
      </div>
    </Show>
    <Show when={props.trends || props.preview}>
      <div class="col-start-1 row-start-1 min-w-0">{props.children}</div>
    </Show>
  </div>
);
