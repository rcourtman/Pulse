import type { JSX } from 'solid-js';

/**
 * The notices above a page's data, as one outlined block with a line between
 * each instead of a coloured box apiece. Each notice keeps its text colour, and
 * its own words say how serious it is. Takes no room when nothing is shown.
 */
export function PlatformNoticeStack(props: { children: JSX.Element }) {
  return (
    <div
      class="divide-y divide-border overflow-hidden rounded-lg border border-border bg-surface empty:hidden [&>*]:rounded-none! [&>*]:border-x-0! [&>*]:border-b-0! [&>*]:border-border! [&>*]:bg-transparent! [&>*]:py-0! sm:[&>*]:py-1.5! [&>*:first-child]:border-t-0! [&_details[open]]:pb-2"
      data-testid="platform-notice-stack"
    >
      {props.children}
    </div>
  );
}
