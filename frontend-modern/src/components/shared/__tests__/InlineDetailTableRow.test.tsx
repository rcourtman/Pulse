import { fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { Show, createSignal } from 'solid-js';
import { describe, expect, it, vi } from 'vitest';

import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import { SummaryRowActionButton } from '@/components/shared/SummaryRowActionButton';
import { Table, TableBody, TableRow } from '@/components/shared/Table';

function renderResourceRow(controlsId = 'detail:alpha') {
  const [open, setOpen] = createSignal(false);
  const [menuOpen, setMenuOpen] = createSignal(false);
  const toggle = vi.fn(() => setOpen((value) => !value));
  const scope = vi.fn();
  render(() => (
    <main tabindex="-1">
      <Table>
        <TableBody>
          <TableRow onClick={toggle}>
            <td>
              <span>Alpha name</span>
              <SummaryRowActionButton kind="scope" pressed subjectLabel="Alpha" onAction={scope} />
              <SummaryRowActionButton
                kind="disclosure"
                subjectLabel="Alpha"
                controlsId={controlsId}
                expanded={open()}
                onAction={toggle}
                hideWhenRowTappableOnMobile
              />
              <button
                type="button"
                aria-haspopup="menu"
                aria-expanded={menuOpen()}
                onClick={(event) => {
                  event.stopPropagation();
                  setMenuOpen(true);
                }}
                onKeyDown={(event) => {
                  event.stopPropagation();
                  if (event.key === 'Escape' && menuOpen()) {
                    event.preventDefault();
                    setMenuOpen(false);
                  }
                }}
              >
                Actions
              </button>
            </td>
          </TableRow>
          <Show when={open()}>
            <InlineDetailTableRow cellId="detail:alpha">
              <button type="button">Detail</button>
              <input aria-label="Editor" onKeyDown={(event) => event.preventDefault()} />
              <div role="dialog" aria-label="Nested">
                <button type="button">Cancel</button>
              </div>
            </InlineDetailTableRow>
          </Show>
        </TableBody>
      </Table>
    </main>
  ));
  const disclosure = screen.getByRole('button', { name: 'Expand Alpha' });
  return { disclosure, toggle, scope };
}

describe('InlineDetailTableRow', () => {
  it.each(['disclosure', 'detail', 'actions'])(
    'closes only the expanded row from %s before Escape reaches kiosk',
    async (from) => {
      const { disclosure, toggle } = renderResourceRow();
      disclosure.focus();
      fireEvent.keyDown(disclosure, { key: 'Enter' });
      expect(disclosure).toHaveAttribute('aria-expanded', 'true');
      const target =
        from === 'disclosure'
          ? disclosure
          : screen.getByRole('button', { name: from === 'detail' ? 'Detail' : 'Actions' });
      target.focus();
      if (from === 'actions') {
        fireEvent.click(target);
        fireEvent.keyDown(target, { key: 'Escape' });
        expect(target).toHaveAttribute('aria-expanded', 'false');
        expect(target).toHaveFocus();
        expect(disclosure).toHaveAttribute('aria-expanded', 'true');
      }
      const kiosk = vi.fn();
      window.addEventListener('keydown', kiosk);
      try {
        expect(fireEvent.keyDown(target, { key: 'Escape' })).toBe(false);
        expect(kiosk).not.toHaveBeenCalled();
        expect(toggle).toHaveBeenCalledTimes(2);
        expect(disclosure).toHaveAttribute('aria-expanded', 'false');
        await waitFor(() => expect(disclosure).toHaveFocus());
        fireEvent.keyDown(screen.getByRole('main'), { key: 'Escape' });
        expect(kiosk).toHaveBeenCalledTimes(1);
      } finally {
        window.removeEventListener('keydown', kiosk);
      }
    },
  );

  it('anchors a whole-row click without scrolling', async () => {
    const { disclosure } = renderResourceRow();
    screen.getByRole('main').focus();
    const focus = vi.spyOn(disclosure, 'focus');
    fireEvent.click(screen.getByText('Alpha name'));
    await waitFor(() => expect(disclosure).toHaveFocus());
    expect(focus).toHaveBeenCalledWith({ preventScroll: true });
  });

  it('leaves focus alone when a selected row returns on refresh', () => {
    const { toggle } = renderResourceRow();
    const main = screen.getByRole('main');
    const actions = screen.getByRole('button', { name: 'Actions' });
    main.focus();
    // A prior click that did not open the row must not count as activation.
    fireEvent.click(actions);
    toggle();
    expect(main).toHaveFocus();
    toggle();
    actions.focus();
    toggle();
    expect(actions).toHaveFocus();
  });

  it('leaves nested, modified, already handled and scope keys to their owners', () => {
    const { disclosure, scope, toggle } = renderResourceRow();
    fireEvent.click(disclosure);
    const detail = screen.getByRole('button', { name: 'Detail' });
    fireEvent.keyDown(detail, { key: 'Escape', shiftKey: true });
    fireEvent.keyDown(detail, { key: 'Escape', isComposing: true });
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Escape' });
    fireEvent.keyDown(screen.getByRole('button', { name: 'Cancel' }), { key: 'Escape' });
    const pin = screen.getByRole('button', { name: 'Unpin summary scope for Alpha' });
    pin.focus();
    fireEvent.keyDown(pin, { key: 'Escape' });
    expect(pin).not.toHaveFocus();
    expect(scope).not.toHaveBeenCalled();
    expect(toggle).toHaveBeenCalledTimes(1);
    expect(disclosure).toHaveAttribute('aria-expanded', 'true');
  });

  it('leaves focus and Escape alone if the disclosure controls a different detail', () => {
    const { toggle } = renderResourceRow('detail:elsewhere');
    const main = screen.getByRole('main');
    main.focus();
    fireEvent.click(screen.getByText('Alpha name'));
    expect(main).toHaveFocus();
    const detail = screen.getByRole('button', { name: 'Detail' });
    detail.focus();
    expect(fireEvent.keyDown(detail, { key: 'Escape' })).toBe(true);
    expect(detail).toHaveFocus();
    expect(toggle).toHaveBeenCalledTimes(1);
  });

  it('renders the canonical inline detail shell with caller row attributes', () => {
    render(() => (
      <Table>
        <TableBody>
          <InlineDetailTableRow
            cellId="detail-row-a"
            colspan={4}
            data-inline-detail-for="row-a"
            data-platform-detail-row="row-a"
          >
            <div>Detail content</div>
          </InlineDetailTableRow>
        </TableBody>
      </Table>
    ));

    const detail = screen.getByText('Detail content');
    const row = detail.closest('tr');
    const cell = detail.closest('td');

    expect(row).toHaveAttribute('data-inline-detail-for', 'row-a');
    expect(row).toHaveAttribute('data-platform-detail-row', 'row-a');
    expect(cell).toHaveAttribute('id', 'detail-row-a');
    expect(cell).toHaveAttribute('colspan', '4');
    expect(cell).toHaveClass('p-0');
    expect(cell).toHaveClass('border-b');
    expect(cell).toHaveClass('bg-surface-alt');
    expect(detail.parentElement).toHaveClass('px-2');
    expect(detail.parentElement).toHaveClass('sm:px-4');
    expect(detail.parentElement).toHaveClass('sticky');
    expect(detail.parentElement).toHaveClass('left-0');
    expect(detail.parentElement).toHaveClass('min-w-0');
    expect(detail.parentElement).toHaveClass('whitespace-normal');
    expect(detail.parentElement).toHaveClass('max-w-[100cqi]');
    expect(detail.parentElement).toHaveClass('lg:static');
    expect(detail.parentElement).toHaveClass('lg:max-w-none');
  });

  it('contains clicks inside the detail content by default', () => {
    const onRowClick = vi.fn();

    render(() => (
      <Table>
        <TableBody>
          <InlineDetailTableRow colspan={1} onClick={onRowClick}>
            <button type="button">Nested action</button>
          </InlineDetailTableRow>
        </TableBody>
      </Table>
    ));

    screen.getByRole('button', { name: 'Nested action' }).click();

    expect(onRowClick).not.toHaveBeenCalled();
  });

  it('spans only the summary cells visible at the current responsive layout', async () => {
    const consumerRef = vi.fn();
    render(() => (
      <Table>
        <TableBody>
          <tr>
            <td>Identity</td>
            <td style={{ display: 'none' }}>Desktop-only detail</td>
            <td>State</td>
          </tr>
          <InlineDetailTableRow ref={consumerRef} colspan={3}>
            <div>Responsive detail content</div>
          </InlineDetailTableRow>
        </TableBody>
      </Table>
    ));

    await waitFor(() => {
      expect(screen.getByText('Responsive detail content').closest('td')).toHaveAttribute(
        'colspan',
        '2',
      );
    });
  });

  it('re-spans when a summary column is removed or restored while the row stays open', async () => {
    const [showSystem, setShowSystem] = createSignal(true);
    render(() => (
      <Table>
        <TableBody>
          <tr>
            <td>Machine</td>
            <Show when={showSystem()}>
              <td>System</td>
            </Show>
            <td>Seen</td>
          </tr>
          <InlineDetailTableRow colspan={3}>
            <div>Column picker detail</div>
          </InlineDetailTableRow>
        </TableBody>
      </Table>
    ));
    const detailCell = () => screen.getByText('Column picker detail').closest('td');

    await waitFor(() => expect(detailCell()).toHaveAttribute('colspan', '3'));
    setShowSystem(false);
    await waitFor(() => expect(detailCell()).toHaveAttribute('colspan', '2'));
    setShowSystem(true);
    await waitFor(() => expect(detailCell()).toHaveAttribute('colspan', '3'));
    // The relayout nudge for a growing span must not leave a width behind.
    expect(detailCell()?.style.width).toBe('');
  });

  it('forces one layout of the widened detail cell when its span grows, none when it shrinks', async () => {
    const [showSystem, setShowSystem] = createSignal(false);
    render(() => (
      <Table>
        <TableBody>
          <tr>
            <td>Machine</td>
            <Show when={showSystem()}>
              <td>System</td>
            </Show>
            <td>Seen</td>
          </tr>
          <InlineDetailTableRow colspan={showSystem() ? 3 : 2}>
            <div>Growing span detail</div>
          </InlineDetailTableRow>
        </TableBody>
      </Table>
    ));
    const detailCell = screen.getByText('Growing span detail').closest('td')!;
    await waitFor(() => expect(detailCell).toHaveAttribute('colspan', '2'));

    // jsdom has no layout, so record the forced layout reads Chromium needs to
    // recompute fixed-layout column widths for the widened cell.
    const layoutReads: Array<{ width: string; colspan: string | null }> = [];
    const offsetWidth = vi
      .spyOn(HTMLElement.prototype, 'offsetWidth', 'get')
      .mockImplementation(function (this: HTMLElement) {
        if (this === detailCell) {
          layoutReads.push({ width: this.style.width, colspan: this.getAttribute('colspan') });
        }
        return 0;
      });
    try {
      // The requested span and the summary cells change in the same update.
      setShowSystem(true);
      await waitFor(() => expect(detailCell).toHaveAttribute('colspan', '3'));
      await new Promise((resolve) => setTimeout(resolve, 0));
      expect(layoutReads).toEqual([{ width: '0px', colspan: '3' }]);
      expect(detailCell.style.width).toBe('');

      layoutReads.length = 0;
      setShowSystem(false);
      await waitFor(() => expect(detailCell).toHaveAttribute('colspan', '2'));
      await new Promise((resolve) => setTimeout(resolve, 0));
      expect(layoutReads).toEqual([]);
    } finally {
      offsetWidth.mockRestore();
    }
  });

  it('re-measures for a summary cell span change but not for churn inside a cell', async () => {
    const [uptimeSpan, setUptimeSpan] = createSignal(1);
    const [reading, setReading] = createSignal({ value: '24%', tone: 'text-green-600' });
    const [busy, setBusy] = createSignal(false);
    render(() => (
      <Table>
        <TableBody>
          <tr>
            <td>Machine</td>
            <td colspan={uptimeSpan()}>
              <span class={reading().tone}>{reading().value}</span>
              <Show when={busy()}>
                <em>refreshing</em>
              </Show>
            </td>
          </tr>
          <InlineDetailTableRow colspan={2}>
            <div>Live metric detail</div>
          </InlineDetailTableRow>
        </TableBody>
      </Table>
    ));
    const detailCell = () => screen.getByText('Live metric detail').closest('td');
    await waitFor(() => expect(detailCell()).toHaveAttribute('colspan', '2'));

    const getComputedStyleSpy = vi.spyOn(window, 'getComputedStyle');
    try {
      setReading({ value: '91%', tone: 'text-red-600' });
      setBusy(true);
      await new Promise((resolve) => setTimeout(resolve, 0));
      expect(getComputedStyleSpy).not.toHaveBeenCalled();

      setUptimeSpan(2);
      await waitFor(() => expect(detailCell()).toHaveAttribute('colspan', '3'));
      expect(getComputedStyleSpy).toHaveBeenCalled();
    } finally {
      getComputedStyleSpy.mockRestore();
    }
  });

  it('re-spans when a summary cell is hidden in place while the row stays open', async () => {
    const [hideUptime, setHideUptime] = createSignal(false);
    render(() => (
      <Table>
        <TableBody>
          <tr>
            <td>Machine</td>
            <td style={{ display: hideUptime() ? 'none' : undefined }}>Uptime</td>
            <td>Seen</td>
          </tr>
          <InlineDetailTableRow colspan={3}>
            <div>Hidden cell detail</div>
          </InlineDetailTableRow>
        </TableBody>
      </Table>
    ));
    const detailCell = () => screen.getByText('Hidden cell detail').closest('td');

    await waitFor(() => expect(detailCell()).toHaveAttribute('colspan', '3'));
    setHideUptime(true);
    await waitFor(() => expect(detailCell()).toHaveAttribute('colspan', '2'));
  });

  it('follows a changed requested span when there is no summary row to measure', async () => {
    const [colspan, setColspan] = createSignal(5);
    render(() => (
      <Table>
        <TableBody>
          <InlineDetailTableRow colspan={colspan()}>
            <div>Requested span detail</div>
          </InlineDetailTableRow>
        </TableBody>
      </Table>
    ));
    const detailCell = () => screen.getByText('Requested span detail').closest('td');

    await waitFor(() => expect(detailCell()).toHaveAttribute('colspan', '5'));
    setColspan(6);
    await waitFor(() => expect(detailCell()).toHaveAttribute('colspan', '6'));
  });

  it('restores focus to the controlling disclosure when focused detail content closes', async () => {
    const consumerRef = vi.fn();
    const Fixture = () => {
      const [open, setOpen] = createSignal(true);
      return (
        <Table>
          <TableBody>
            <tr>
              <td>
                <button type="button" aria-controls="detail-row-focus">
                  Resource details
                </button>
              </td>
            </tr>
            <Show when={open()}>
              <InlineDetailTableRow ref={consumerRef} cellId="detail-row-focus" colspan={1}>
                <button type="button" onClick={() => setOpen(false)}>
                  Close details
                </button>
              </InlineDetailTableRow>
            </Show>
          </TableBody>
        </Table>
      );
    };

    render(() => <Fixture />);
    const disclosure = screen.getByRole('button', { name: 'Resource details' });
    const disclosureFocus = vi.spyOn(disclosure, 'focus');
    const close = screen.getByRole('button', { name: 'Close details' });
    expect(consumerRef).toHaveBeenCalledWith(close.closest('tr'));
    close.focus();
    await fireEvent.click(close);

    await waitFor(() => expect(disclosure).toHaveFocus());
    expect(disclosureFocus).toHaveBeenCalledWith({ preventScroll: true });
  });
});
