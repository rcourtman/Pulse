import { Show, type Component, type JSX } from 'solid-js';
import ChevronRightIcon from 'lucide-solid/icons/chevron-right';
import { StatusDot } from '@/components/shared/StatusDot';
import type { StatusIndicatorVariant } from '@/utils/status';

/** One block of the Patrol page. All of them have the same heading and the same edges. */
export const PatrolCard: Component<{
  id: string;
  title: string;
  /** A question mark, or something as small, right after the title. */
  help?: JSX.Element;
  /** What stands at the other end of the heading. */
  aside?: JSX.Element;
  testId?: string;
  children: JSX.Element;
}> = (props) => (
  <section
    aria-labelledby={props.id}
    class="overflow-hidden rounded-lg border border-border bg-surface"
    data-testid={props.testId}
  >
    <div class="flex min-h-10 flex-wrap items-center gap-x-1 gap-y-1.5 border-b border-border bg-surface-alt px-3 py-1.5 sm:px-4">
      <h2 id={props.id} class="text-sm font-semibold text-base-content">
        {props.title}
      </h2>
      {props.help}
      <Show when={props.aside}>
        <div class="ml-auto flex shrink-0 items-center gap-1 text-xs text-muted">{props.aside}</div>
      </Show>
    </div>
    {props.children}
  </section>
);

/**
 * One line that says what it is about in a few words. The sentences come once
 * somebody opens it.
 */
export const PatrolDisclosure: Component<{
  variant: StatusIndicatorVariant;
  title: JSX.Element;
  /** Short facts at the end of the line. */
  aside?: JSX.Element;
  open?: boolean;
  onToggle?: (open: boolean) => void;
  children: JSX.Element;
}> = (props) => (
  <details
    class="group"
    open={props.open}
    onToggle={(event) => props.onToggle?.(event.currentTarget.open)}
  >
    <summary class="flex min-h-11 cursor-pointer list-none items-center gap-2 px-3 py-1.5 text-sm hover:bg-surface-hover focus:outline-hidden focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-blue-500 sm:min-h-9 sm:px-4 [&::-webkit-details-marker]:hidden">
      <ChevronRightIcon
        class="h-4 w-4 shrink-0 text-muted transition-transform group-open:rotate-90"
        aria-hidden="true"
      />
      <StatusDot variant={props.variant} />
      <span class="min-w-0 flex-1 wrap-break-word">{props.title}</span>
      <Show when={props.aside}>
        <span class="flex shrink-0 items-center gap-2 text-xs text-muted">{props.aside}</span>
      </Show>
    </summary>
    <div class="border-t border-border bg-surface-alt px-3 py-2.5 text-sm sm:py-3 sm:pl-10 sm:pr-4">
      {props.children}
    </div>
  </details>
);
