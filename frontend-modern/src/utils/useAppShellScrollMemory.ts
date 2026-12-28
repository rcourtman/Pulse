import { useBeforeLeave, useLocation } from '@solidjs/router';
import { createRenderEffect, on, onCleanup } from 'solid-js';
import { clearPendingAppShellRestoreTop } from '@/utils/appShellScrollRestoration';

const HISTORY_KEY = 'appShellScrollTop';

const sectionOf = (path: string): string => path.split('/')[1] ?? '';

/**
 * Pulse scrolls an element inside the window, so the browser can't keep a
 * page's place. This does what the browser would: another section opens at its
 * top, and Back or Forward returns to where a page was left. Moving within a
 * section keeps the place, because its tabs can sit part of the way down.
 */
export function useAppShellScrollMemory(
  shell: () => HTMLElement | undefined,
  restore: (scrollTop: number | null) => void,
): void {
  const location = useLocation<{ [HISTORY_KEY]?: number }>();

  useBeforeLeave((event) => {
    const element = shell();
    if (!element || typeof event.to !== 'string' || event.options?.replace) return;
    if (new URL(event.to, window.location.href).pathname === location.pathname) return;
    // Still the entry being left: the router adds the next one once it is drawn.
    window.history.replaceState({ ...window.history.state, [HISTORY_KEY]: element.scrollTop }, '');
  });

  // A render effect, so that a page that scrolls to something as it opens still can.
  createRenderEffect(
    on(
      () => location.pathname,
      (path, previous) => {
        const element = shell();
        if (!element || previous === undefined) return;
        // Only Back and Forward bring an entry's own state with them. Listening
        // for popstate is no use: the router's listener runs first and can have
        // drawn the page by then.
        const kept = location.state?.[HISTORY_KEY];
        const returning = typeof kept === 'number';
        if (!returning && sectionOf(path) === sectionOf(previous)) return;

        // Whatever the page being left was still doing must not move this one.
        // It may be part way through a smooth scroll, which Firefox carries on
        // with unless it is sent somewhere else first.
        clearPendingAppShellRestoreTop();
        const top = returning ? kept : 0;
        element.scrollTop = top === 0 ? 1 : 0;
        element.scrollTop = top;
        restore(returning ? top : null);
        // A page can be too short to restore until its data arrives. Stop
        // waiting when that page leaves, even for a tab in the same section.
        if (returning) onCleanup(() => restore(null));
      },
    ),
  );
}
