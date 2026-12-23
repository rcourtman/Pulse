import { cleanup, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it } from 'vitest';
import { FittedTabBar, fitTabBar } from '../FittedTabBar';

/** A bar that needs less room at each tighter spacing, as the stylesheet makes the real one do. */
const NEEDS = { roomy: 900, snug: 800, close: 700, small: 600, bare: 500 };
const giveWidths = (bar: HTMLElement, room: () => number) => {
  const need = () => NEEDS[(bar.dataset.fit ?? 'roomy') as keyof typeof NEEDS];
  Object.defineProperty(bar, 'clientWidth', { get: room });
  Object.defineProperty(bar, 'scrollWidth', { get: () => Math.max(room(), need()) });
};

describe('FittedTabBar', () => {
  afterEach(cleanup);

  it('keeps the roomiest spacing that fits, and loosens again when there is room', () => {
    const bar = document.createElement('nav');
    let room = 1000;
    giveWidths(bar, () => room);
    const fitAt = (width: number) => {
      room = width;
      fitTabBar(bar);
      return bar.dataset.fit;
    };
    expect([1000, 850, 750, 650, 550].map(fitAt)).toEqual([
      undefined,
      'snug',
      'close',
      'small',
      'bare',
    ]);
    expect(fitAt(400)).toBe('bare');
    expect(fitAt(1000)).toBeUndefined();
  });

  it('measures again when the tabs change without the window changing', async () => {
    const [tabs, setTabs] = createSignal(['Proxmox']);
    render(() => (
      <FittedTabBar class="flex" label="Primary navigation" contents={tabs}>
        {tabs().join(' ')}
      </FittedTabBar>
    ));
    const bar = screen.getByRole('navigation', { name: 'Primary navigation' });
    let room = 1000;
    giveWidths(bar, () => room);
    room = 750;
    expect(bar.dataset.fit).toBeUndefined();
    setTabs(['Proxmox', 'Docker']);
    await waitFor(() => expect(bar.dataset.fit).toBe('close'));
  });
});
