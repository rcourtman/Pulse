import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal, Show } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { ObjectDrawerHeader } from '../ObjectDrawerHeader';

describe('ObjectDrawerHeader', () => {
  afterEach(() => cleanup());

  it('makes the full header surface a keyboard-accessible collapse control', async () => {
    const onCollapse = vi.fn();

    const { container } = render(() => (
      <ObjectDrawerHeader collapseLabel="Collapse alpha details" onCollapse={onCollapse}>
        <h2>alpha</h2>
      </ObjectDrawerHeader>
    ));

    const collapse = screen.getByRole('button', { name: 'Collapse alpha details' });
    expect(collapse).toHaveClass('absolute', 'inset-0');
    expect(container.querySelector('[data-object-drawer-header-actions]')).toBeNull();

    await fireEvent.click(collapse);
    expect(onCollapse).toHaveBeenCalledTimes(1);

    collapse.focus();
    expect(collapse).toHaveFocus();
    expect(collapse.tagName).toBe('BUTTON');
  });

  it('keeps object-specific header actions independent from collapse', async () => {
    const onCollapse = vi.fn();
    const onAction = vi.fn();

    render(() => (
      <ObjectDrawerHeader
        collapseLabel="Collapse container details"
        onCollapse={onCollapse}
        actions={<button onClick={onAction}>Restart</button>}
      >
        <h2>container</h2>
      </ObjectDrawerHeader>
    ));

    await fireEvent.click(screen.getByRole('button', { name: 'Restart' }));
    expect(onAction).toHaveBeenCalledTimes(1);
    expect(onCollapse).not.toHaveBeenCalled();
  });

  it('omits the actions wrapper when conditional action slots resolve empty and mounts it reactively', () => {
    const [url, setUrl] = createSignal('');
    const HeaderActions = () => (
      <>
        <Show when={url().trim()}>
          <a href={url()}>Open</a>
        </Show>
      </>
    );

    const { container } = render(() => (
      <ObjectDrawerHeader
        collapseLabel="Collapse guest details"
        onCollapse={vi.fn()}
        actions={<HeaderActions />}
      >
        <h2>grafana-prod</h2>
      </ObjectDrawerHeader>
    ));

    const header = container.firstElementChild as HTMLElement;
    expect(container.querySelector('[data-object-drawer-header-actions]')).toBeNull();
    expect(header.className).not.toContain('flex-wrap');

    setUrl('https://grafana.lab.local');
    const actionsWrapper = container.querySelector(
      '[data-object-drawer-header-actions]',
    ) as HTMLElement | null;
    expect(actionsWrapper).not.toBeNull();
    expect(screen.getByRole('link', { name: 'Open' })).toBeInTheDocument();
    // Single compact link stays inline on mobile instead of wrapping to a second row.
    expect(actionsWrapper?.className).not.toContain('order-3');
    expect(actionsWrapper?.className).not.toContain('w-full');
    expect(header.className).not.toContain('flex-wrap');

    setUrl('');
    expect(container.querySelector('[data-object-drawer-header-actions]')).toBeNull();
  });

  it('wraps multi-action slots and action groups onto a second row below sm', () => {
    const { container: multiContainer } = render(() => (
      <ObjectDrawerHeader
        collapseLabel="Collapse check details"
        onCollapse={vi.fn()}
        actions={
          <>
            <button type="button">Test now</button>
            <button type="button">Pause</button>
          </>
        }
      >
        <h2>api-health</h2>
      </ObjectDrawerHeader>
    ));

    const multiHeader = multiContainer.firstElementChild as HTMLElement;
    const multiActions = multiContainer.querySelector(
      '[data-object-drawer-header-actions]',
    ) as HTMLElement | null;
    expect(multiHeader.className).toContain('flex-wrap');
    expect(multiHeader.className).toContain('sm:flex-nowrap');
    expect(multiActions?.className).toContain('order-3');
    expect(multiActions?.className).toContain('w-full');
    expect(multiActions?.className).toContain('sm:order-none');

    cleanup();

    const { container: groupContainer } = render(() => (
      <ObjectDrawerHeader
        collapseLabel="Collapse machine details"
        onCollapse={vi.fn()}
        actions={
          <div class="flex flex-wrap items-center gap-1.5 sm:justify-end">
            <button type="button">Remove from Pulse</button>
          </div>
        }
      >
        <h2>prod-worker-01.lab.local</h2>
      </ObjectDrawerHeader>
    ));

    const groupHeader = groupContainer.firstElementChild as HTMLElement;
    const groupActions = groupContainer.querySelector(
      '[data-object-drawer-header-actions]',
    ) as HTMLElement | null;
    expect(groupHeader.className).toContain('flex-wrap');
    expect(groupActions?.className).toContain('order-3');
    expect(groupActions?.className).toContain('w-full');
  });
});
