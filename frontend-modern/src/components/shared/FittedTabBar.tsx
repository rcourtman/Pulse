import { createEffect, onCleanup, onMount, type JSX } from 'solid-js';

/**
 * From the window's own spacing down to the tightest, which also drops the
 * icons. The rules are in `index.css` under `.tabs[data-fit]`.
 */
const SPACINGS = [undefined, 'snug', 'close', 'small', 'bare'] as const;

export const fitTabBar = (bar: HTMLElement): void => {
  for (const spacing of SPACINGS) {
    if (spacing) bar.dataset.fit = spacing;
    else delete bar.dataset.fit;
    if (bar.scrollWidth <= bar.clientWidth) return;
  }
};

/**
 * The desktop tab bar. How many tabs there are depends on what Pulse monitors,
 * so the window's width alone cannot say how much room each may take. The bar
 * keeps the roomiest spacing at which every tab is on screen.
 */
export function FittedTabBar(props: {
  class: string;
  label: string;
  /** Reads whatever decides the tabs, so the bar is measured again when it changes. */
  contents: () => unknown;
  children: JSX.Element;
}) {
  let bar!: HTMLElement;
  let frame = 0;
  const measure = () => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => fitTabBar(bar));
  };

  createEffect(() => {
    props.contents();
    measure();
  });
  onMount(() => {
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(bar);
    onCleanup(() => observer.disconnect());
  });
  onCleanup(() => cancelAnimationFrame(frame));

  return (
    <nav
      ref={bar}
      class={`tabs items-end gap-1 xl:gap-2 overflow-x-auto whitespace-nowrap border-b border-border scrollbar-hide ${props.class}`}
      aria-label={props.label}
    >
      {props.children}
    </nav>
  );
}
