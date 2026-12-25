import type { JSX } from 'solid-js';

// A function, so that each button draws a dot of its own. Tables keep their
// options in module constants, and a dot built there once would be one element
// for the life of the app: it stayed in the last page that drew it, and held
// that whole page in memory after the page was left. Solid renders a function
// child, which its element type does not say.
export const filterChipStatusDot = (className: string): JSX.Element =>
  (() => (
    <span class={`h-2 w-2 rounded-full ${className}`} aria-hidden="true" />
  )) as unknown as JSX.Element;
