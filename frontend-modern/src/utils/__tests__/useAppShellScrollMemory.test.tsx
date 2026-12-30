import {
  Route,
  Router,
  useNavigate,
  type Navigator,
  type RouteSectionProps,
} from '@solidjs/router';
import { cleanup, render, waitFor } from '@solidjs/testing-library';
import { onMount, type JSX } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  readPendingAppShellRestoreTop,
  schedulePendingAppShellRestoreTop,
} from '@/utils/appShellScrollRestoration';
import { useAppShellScrollMemory } from '@/utils/useAppShellScrollMemory';

describe('useAppShellScrollMemory', () => {
  const restore = vi.fn();
  let shell: { scrollTop: number };
  let go: Navigator;

  const open = async (path: string, options?: { replace: boolean }) => {
    go(path, options);
    await waitFor(() =>
      expect(window.location.pathname + window.location.search + window.location.hash).toBe(path),
    );
  };
  const back = async (path: string) => {
    window.history.back();
    await waitFor(() => expect(document.body.textContent).toContain(`at ${path}`));
  };

  beforeEach(() => {
    window.history.replaceState(null, '', '/proxmox/overview');
    restore.mockReset();
    shell = { scrollTop: 0 };
    const Root = (props: { children?: JSX.Element }) => {
      go = useNavigate();
      useAppShellScrollMemory(() => shell as HTMLElement, restore);
      return <>{props.children}</>;
    };
    render(() => (
      <Router root={Root}>
        <Route
          path="/alerts"
          component={() => {
            onMount(() => go('/alerts/overview', { replace: true }));
            return null;
          }}
        />
        <Route
          path="*path"
          component={(props: RouteSectionProps) => <p>at /{props.params.path}</p>}
        />
      </Router>
    ));
  });
  afterEach(cleanup);

  it('opens another section at its top and returns to where the first was left', async () => {
    shell.scrollTop = 700;
    await open('/alerts/overview');
    expect(shell.scrollTop).toBe(0);
    expect(restore.mock.calls).toEqual([[null]]);

    shell.scrollTop = 40;
    await back('/proxmox/overview');
    expect(shell.scrollTop).toBe(700);
    expect(restore).toHaveBeenLastCalledWith(700);
  });

  it('cancels an unfinished return before it can move the next alert tab', async () => {
    await open('/alerts/overview');
    shell.scrollTop = 249;
    await open('/alerts/notifications');
    await back('/alerts/overview');
    expect(restore).toHaveBeenLastCalledWith(249);

    // The expanded row is now closed. The shell is still waiting for
    // Overview to be tall enough when the user follows the warning link.
    shell.scrollTop = 36;
    await open('/alerts/notifications#notification-delivery-activity');
    expect(restore).toHaveBeenLastCalledWith(null);
    expect(shell.scrollTop).toBe(36);
  });

  it('does not take a section that redirects as it opens for a return', async () => {
    shell.scrollTop = 700;
    go('/alerts');
    await waitFor(() => expect(window.location.pathname).toBe('/alerts/overview'));
    expect(shell.scrollTop).toBe(0);
    expect(restore.mock.calls).toEqual([[null]]);
    await back('/proxmox/overview');
    expect(restore).toHaveBeenLastCalledWith(700);
  });

  it('does not let the page being left move the next one', async () => {
    const moves: number[] = [];
    let at = 0;
    Object.defineProperty(shell, 'scrollTop', {
      get: () => at,
      set: (top: number) => {
        at = top;
        moves.push(top);
      },
    });
    // Sent where it already is, Firefox would carry on with a smooth scroll.
    schedulePendingAppShellRestoreTop(900);
    await open('/alerts/overview');
    expect(moves).toEqual([1, 0]);
    expect(readPendingAppShellRestoreTop()).toBeNull();
  });

  it('keeps the place inside a section, for a query and for a redirect', async () => {
    shell.scrollTop = 300;
    await open('/proxmox/overview?resource=vm-1');
    await open('/proxmox/storage');
    await open('/proxmox/backups', { replace: true });
    expect(shell.scrollTop).toBe(300);
    expect(restore).not.toHaveBeenCalled();
  });
});
