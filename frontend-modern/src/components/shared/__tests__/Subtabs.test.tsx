import { fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';

import { Subtabs } from '@/components/shared/Subtabs';

describe('Subtabs', () => {
  it('keeps long tab sets on one scrollable row', () => {
    render(() => (
      <Subtabs
        value="history"
        onChange={vi.fn()}
        ariaLabel="Resource detail sections"
        tabs={[
          { value: 'overview', label: 'Overview' },
          { value: 'performance', label: 'Performance' },
          { value: 'history', label: 'History' },
        ]}
      />
    ));

    const tablist = screen.getByRole('tablist', { name: 'Resource detail sections' });
    expect(tablist).toHaveClass('overflow-x-auto');
    expect(tablist).toHaveClass('scrollbar-hide');
    expect(tablist).toHaveClass('gap-3', 'sm:gap-6');
    expect(tablist).not.toHaveClass('flex-wrap');

    const historyTab = within(tablist).getByRole('tab', { name: 'History' });
    expect(historyTab).toHaveAttribute('aria-selected', 'true');
    expect(historyTab).toHaveClass('shrink-0');
    expect(historyTab).toHaveClass('whitespace-nowrap');
    expect(historyTab).toHaveClass('min-h-9', 'text-xs', 'sm:min-h-10', 'sm:text-sm');
  });

  it('reveals a newly selected tab horizontally without scrolling vertical ancestors', async () => {
    const previousScrollIntoView = Element.prototype.scrollIntoView;
    const scrollIntoView = vi.fn();
    Object.defineProperty(Element.prototype, 'scrollIntoView', {
      configurable: true,
      value: scrollIntoView,
    });

    try {
      const [value, setValue] = createSignal('overview');
      render(() => (
        <Subtabs
          value={value()}
          onChange={setValue}
          ariaLabel="Threshold platform"
          tabs={[
            { value: 'overview', label: 'Overview' },
            { value: 'kubernetes', label: 'Kubernetes' },
            { value: 'systems', label: 'Machines' },
          ]}
        />
      ));

      const tablist = screen.getByRole('tablist', { name: 'Threshold platform' });
      const machines = screen.getByRole('tab', { name: 'Machines' });
      Object.defineProperties(tablist, {
        clientWidth: { configurable: true, value: 100 },
        scrollWidth: { configurable: true, value: 300 },
        scrollLeft: { configurable: true, writable: true, value: 0 },
      });
      Object.defineProperties(machines, {
        offsetLeft: { configurable: true, value: 220 },
        offsetWidth: { configurable: true, value: 70 },
      });
      scrollIntoView.mockClear();
      fireEvent.click(machines);

      await waitFor(() => {
        expect(machines).toHaveAttribute('aria-selected', 'true');
        expect(tablist.scrollLeft).toBe(198);
      });
      expect(scrollIntoView).not.toHaveBeenCalled();
    } finally {
      if (previousScrollIntoView) {
        Object.defineProperty(Element.prototype, 'scrollIntoView', {
          configurable: true,
          value: previousScrollIntoView,
        });
      } else {
        Reflect.deleteProperty(Element.prototype, 'scrollIntoView');
      }
    }
  });

  it('moves focus across enabled tabs with standard tab-list keys without changing selection', () => {
    const onChange = vi.fn();
    render(() => (
      <Subtabs
        value="overview"
        onChange={onChange}
        ariaLabel="Resource detail sections"
        tabs={[
          { value: 'overview', label: 'Overview' },
          { value: 'performance', label: 'Performance', disabled: true },
          { value: 'history', label: 'History' },
          { value: 'manage', label: 'Manage' },
        ]}
      />
    ));

    const overview = screen.getByRole('tab', { name: 'Overview' });
    const history = screen.getByRole('tab', { name: 'History' });
    const manage = screen.getByRole('tab', { name: 'Manage' });

    overview.focus();
    fireEvent.keyDown(overview, { key: 'ArrowRight' });
    expect(history).toHaveFocus();

    fireEvent.keyDown(history, { key: 'End' });
    expect(manage).toHaveFocus();

    fireEvent.keyDown(manage, { key: 'ArrowRight' });
    expect(overview).toHaveFocus();

    fireEvent.keyDown(overview, { key: 'ArrowLeft' });
    expect(manage).toHaveFocus();

    fireEvent.keyDown(manage, { key: 'Home' });
    expect(overview).toHaveFocus();
    expect(overview).toHaveAttribute('aria-selected', 'true');
    expect(onChange).not.toHaveBeenCalled();
  });

  it('keeps keyboard-focused tabs available for manual activation', () => {
    const onChange = vi.fn();
    render(() => (
      <Subtabs
        value="overview"
        onChange={onChange}
        ariaLabel="Resource detail sections"
        tabs={[
          { value: 'overview', label: 'Overview' },
          { value: 'history', label: 'History' },
        ]}
      />
    ));

    const overview = screen.getByRole('tab', { name: 'Overview' });
    const history = screen.getByRole('tab', { name: 'History' });
    overview.focus();
    fireEvent.keyDown(overview, { key: 'ArrowRight' });
    fireEvent.click(history);

    expect(history).toHaveFocus();
    expect(onChange).toHaveBeenCalledOnce();
    expect(onChange).toHaveBeenCalledWith('history');
  });

  it('shows phone scroll affordances when the tab rail is clipped', async () => {
    render(() => (
      <Subtabs
        value="overview"
        onChange={vi.fn()}
        ariaLabel="Resource detail sections"
        tabs={[
          { value: 'overview', label: 'Overview' },
          { value: 'history', label: 'History' },
          { value: 'manage', label: 'Manage' },
          { value: 'deployments', label: 'Deployments' },
        ]}
      />
    ));

    const tablist = screen.getByRole('tablist', { name: 'Resource detail sections' });
    const scrollBy = vi.fn();
    Object.defineProperties(tablist, {
      clientWidth: { configurable: true, value: 180 },
      scrollWidth: { configurable: true, value: 420 },
      scrollLeft: { configurable: true, writable: true, value: 0 },
      scrollBy: { configurable: true, value: scrollBy },
    });
    window.dispatchEvent(new Event('resize'));

    const scrollRight = await screen.findByRole('button', {
      name: 'Resource detail sections: scroll right',
    });
    expect(scrollRight).toHaveClass('sm:hidden');
    expect(screen.queryByRole('button', { name: /scroll left/i })).not.toBeInTheDocument();

    await fireEvent.click(scrollRight);
    expect(scrollBy).toHaveBeenCalledWith({ left: 126, behavior: 'smooth' });

    tablist.scrollLeft = 120;
    tablist.dispatchEvent(new Event('scroll'));
    expect(
      await screen.findByRole('button', { name: 'Resource detail sections: scroll left' }),
    ).toBeInTheDocument();
  });

  it('anchors the tab rail to the bottom edge when a trailing control is rendered', () => {
    render(() => (
      <Subtabs
        value="overview"
        onChange={vi.fn()}
        ariaLabel="Guest drawer sections"
        tabs={[
          { value: 'overview', label: 'Overview' },
          { value: 'manage', label: 'Manage' },
        ]}
        trailing={<select aria-label="History range" />}
      />
    ));

    const tablist = screen.getByRole('tablist', { name: 'Guest drawer sections' });
    expect(tablist.parentElement).toHaveClass('self-end');
    expect(screen.getByRole('combobox', { name: 'History range' })).toBeInTheDocument();
  });

  it('renders leading heading, tabs, trailing controls, and actions in one unified drawer bar', () => {
    render(() => (
      <Subtabs
        value="overview"
        onChange={vi.fn()}
        ariaLabel="Node drawer sections"
        tabs={[
          { value: 'overview', label: 'Overview' },
          { value: 'manage', label: 'Manage' },
        ]}
        leading={<h2>pve1</h2>}
        trailing={<select aria-label="History range" />}
        actions={<button type="button">Collapse pve1 details</button>}
      />
    ));

    expect(screen.getByRole('heading', { name: 'pve1' })).toBeInTheDocument();
    expect(screen.getByRole('tablist', { name: 'Node drawer sections' })).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: 'History range' })).toBeInTheDocument();
    const collapse = screen.getByRole('button', { name: 'Collapse pve1 details' });
    expect(collapse).toBeInTheDocument();
    // The heading keeps a share of a phone's width, so wide actions wrap below it.
    expect(screen.getByRole('heading', { name: 'pve1' }).parentElement).toHaveClass('basis-2/5');
    expect(collapse.parentElement).toHaveClass('max-md:ml-auto');
  });
});
