import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { batch, createMemo, createSignal, onCleanup, Show } from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { PlatformWindowedRows } from '../PlatformWindowedRows';
import { PlatformWindowedList } from '../PlatformWindowedList';
import { InlineDetailTableRow } from '@/components/shared/InlineDetailTableRow';
import {
  PlatformSortableTableHead,
  PlatformTableShell,
  createPlatformTableSortState,
} from '../sharedPlatformPage';

describe('PlatformWindowedRows', () => {
  afterEach(cleanup);

  it('keeps phone touch scrolling on the browser-native page path', () => {
    const addEventListenerSpy = vi.spyOn(window, 'addEventListener');
    const items = () => Array.from({ length: 1_000 }, (_, index) => index);
    render(() => (
      <table>
        <tbody>
          <PlatformWindowedRows items={items}>
            {(item) => <tr data-row-id={item} />}
          </PlatformWindowedRows>
        </tbody>
      </table>
    ));

    const eventTypes = addEventListenerSpy.mock.calls.map(([eventType]) => String(eventType));
    expect(eventTypes).toEqual(expect.arrayContaining(['scroll', 'wheel', 'resize']));
    expect(eventTypes.some((eventType) => eventType.startsWith('touch'))).toBe(false);
  });

  it('mounts small tables in full without virtual spacer rows', () => {
    const items = () => Array.from({ length: 20 }, (_, index) => index);
    const { container } = render(() => (
      <table>
        <tbody>
          <PlatformWindowedRows items={items}>
            {(item) => <tr data-row-id={item} />}
          </PlatformWindowedRows>
        </tbody>
      </table>
    ));

    expect(container.querySelectorAll('[data-row-id]')).toHaveLength(20);
    expect(container.querySelectorAll('[data-platform-window-spacer]')).toHaveLength(0);
  });

  it('keeps estate-sized tables within the shared mounted-row budget', () => {
    const items = () => Array.from({ length: 1_000 }, (_, index) => index);
    const { container } = render(() => (
      <table>
        <tbody>
          <PlatformWindowedRows items={items}>
            {(item) => <tr data-row-id={item} />}
          </PlatformWindowedRows>
        </tbody>
      </table>
    ));

    expect(container.querySelectorAll('[data-row-id]')).toHaveLength(140);
    expect(container.querySelectorAll('[data-platform-window-spacer]')).toHaveLength(2);
  });

  it('keeps the native sort heading focused while reordering a bounded estate-sized table', async () => {
    const { container } = render(() => {
      const items = Array.from({ length: 1_000 }, (_, id) => ({ id }));
      const sort = createPlatformTableSortState({
        storageKey: 'windowedHeader',
        sortKeys: ['id'] as const,
      });
      return (
        <PlatformTableShell
          header={
            <PlatformSortableTableHead kind="numeric-value" sort={sort} sortKey="id">
              ID
            </PlatformSortableTableHead>
          }
          body={
            <PlatformWindowedRows items={() => sort.sortRows(items, (item) => item.id)}>
              {(item) => (
                <tr data-row-id={item.id}>
                  <td>{item.id}</td>
                </tr>
              )}
            </PlatformWindowedRows>
          }
        />
      );
    });
    try {
      const button = screen.getByRole('button', { name: 'ID' });
      button.focus();
      await fireEvent.click(button);
      await fireEvent.click(button);
      expect(screen.getByRole('columnheader', { name: 'ID' })).toHaveAttribute('scope', 'col');
      expect(screen.getByRole('columnheader', { name: 'ID' })).toHaveAttribute(
        'aria-sort',
        'descending',
      );
      expect(button).toHaveFocus();
      expect(container.querySelector('[data-row-id]')).toHaveAttribute('data-row-id', '999');
      expect(container.querySelectorAll('[data-row-id]')).toHaveLength(140);
      const spacers = container.querySelectorAll('[data-platform-window-spacer] > td');
      expect(spacers).toHaveLength(2);
      for (const spacer of spacers) expect(spacer).toHaveAttribute('colspan', '1');
    } finally {
      localStorage.removeItem('windowedHeaderSortKey');
      localStorage.removeItem('windowedHeaderSortDirection');
    }
  });

  it('spans spacer rows over the visible header cells only', () => {
    // A wider span creates phantom fixed-layout columns that take the width a
    // phone's visible column percentages leave over.
    const items = () => Array.from({ length: 1_000 }, (_, index) => index);
    const { container } = render(() => (
      <table>
        <thead>
          <tr>
            <th>Name</th>
            <th style={{ display: 'none' }}>Cluster</th>
            <th colspan={2}>Ready</th>
          </tr>
        </thead>
        <tbody>
          <PlatformWindowedRows items={items}>
            {(item) => <tr data-row-id={item} />}
          </PlatformWindowedRows>
        </tbody>
      </table>
    ));

    const spacerCells = container.querySelectorAll<HTMLTableCellElement>(
      '[data-platform-window-spacer] > td',
    );
    expect(spacerCells).toHaveLength(2);
    for (const cell of spacerCells) expect(cell.colSpan).toBe(3);
  });

  it('preserves keyed row component state when live snapshots replace row objects', async () => {
    let mounts = 0;
    let disposals = 0;
    const [items, setItems] = createSignal([{ id: 'node-a', label: 'First snapshot' }]);

    const StatefulRow = (props: { item: { id: string; label: string } }) => {
      mounts += 1;
      onCleanup(() => {
        disposals += 1;
      });
      return (
        <tr>
          <td>{props.item.label}</td>
          <td>
            <input aria-label="Row-local state" />
          </td>
        </tr>
      );
    };

    render(() => (
      <table>
        <tbody>
          <PlatformWindowedRows items={items}>
            {(item) => <StatefulRow item={item} />}
          </PlatformWindowedRows>
        </tbody>
      </table>
    ));

    const input = screen.getByRole('textbox', {
      name: 'Row-local state',
    }) as HTMLInputElement;
    input.value = 'still editing';
    setItems([{ id: 'node-a', label: 'Refreshed snapshot' }]);

    expect(await screen.findByText('Refreshed snapshot')).toBeInTheDocument();
    expect(mounts).toBe(1);
    expect(disposals).toBe(0);
    expect(screen.getByRole('textbox', { name: 'Row-local state' })).toBe(input);
    expect(input).toHaveValue('still editing');
  });

  it.each(['table', 'list'] as const)(
    'preserves editing state in retained %s items when the scroll window moves',
    async (kind) => {
      let scrollTop = 0;
      const rect = vi
        .spyOn(Element.prototype, 'getBoundingClientRect')
        .mockImplementation(function (this: Element) {
          const top = this.getAttribute('data-platform-window-spacer') === 'top' ? -scrollTop : 0;
          return {
            x: 0,
            y: top,
            top,
            left: 0,
            right: 200,
            bottom: top + 40,
            width: 200,
            height: 40,
            toJSON: () => ({}),
          } as DOMRect;
        });
      const height = Object.getOwnPropertyDescriptor(window, 'innerHeight');
      Object.defineProperty(window, 'innerHeight', { configurable: true, value: 120 });
      const visibility = (Element.prototype as Element & { checkVisibility?: () => boolean })
        .checkVisibility;
      (Element.prototype as Element & { checkVisibility?: () => boolean }).checkVisibility = () =>
        true;
      const items = Array.from({ length: 30 }, (_, id) => ({ id }));
      try {
        const content = (item: { id: number }) => <input aria-label={`Draft ${item.id}`} />;
        const { container } = render(() =>
          kind === 'table' ? (
            <table>
              <tbody>
                <PlatformWindowedRows items={() => items} windowSize={8} enableThreshold={8}>
                  {(item, index) => (
                    <tr data-row={item.id} data-position={index()}>
                      <td>{content(item)}</td>
                    </tr>
                  )}
                </PlatformWindowedRows>
              </tbody>
            </table>
          ) : (
            <PlatformWindowedList items={() => items} windowSize={8} enableThreshold={8}>
              {(item, index) => (
                <div data-row={item.id} data-position={index()}>
                  {content(item)}
                </div>
              )}
            </PlatformWindowedList>
          ),
        );
        const draft = screen.getByRole('textbox', { name: 'Draft 4' }) as HTMLInputElement;
        await fireEvent.input(draft, { target: { value: 'keep this edit' } });
        scrollTop = 160;
        await fireEvent.scroll(window);
        expect(container.querySelector('[data-platform-window-spacer="top"]')).not.toHaveStyle({
          height: '0px',
        });
        expect(screen.getByRole('textbox', { name: 'Draft 4' })).toBe(draft);
        expect(draft).toHaveValue('keep this edit');
        expect(container.querySelector('[data-row="4"]')).toHaveAttribute('data-position', '4');
        expect(container.querySelectorAll('[data-row]')).toHaveLength(8);
      } finally {
        cleanup();
        rect.mockRestore();
        if (height) Object.defineProperty(window, 'innerHeight', height);
        if (visibility)
          (Element.prototype as Element & { checkVisibility?: () => boolean }).checkVisibility =
            visibility;
        else Reflect.deleteProperty(Element.prototype, 'checkVisibility');
      }
    },
  );

  it('renders keyed rows once in their latest order', async () => {
    const [items, setItems] = createSignal([
      { key: 'alpha', label: 'Alpha' },
      { key: 'mike', label: 'Mike' },
      { key: 'zulu', label: 'Zulu' },
    ]);
    const { container } = render(() => (
      <table>
        <tbody>
          <PlatformWindowedRows items={items} keyExtractor={(item) => item.key}>
            {(item) => <tr data-row-key={item.key}>{item.label}</tr>}
          </PlatformWindowedRows>
        </tbody>
      </table>
    ));

    setItems([
      { key: 'zulu', label: 'Zulu refreshed' },
      { key: 'mike', label: 'Mike refreshed' },
      { key: 'alpha', label: 'Alpha refreshed' },
    ]);

    expect(await screen.findByText('Zulu refreshed')).toBeInTheDocument();
    expect([...container.querySelectorAll('[data-row-key]')].map((row) => row.textContent)).toEqual(
      ['Zulu refreshed', 'Mike refreshed', 'Alpha refreshed'],
    );
  });

  it.each([1200, 2400])(
    'keeps an expanded %ipx drawer mounted while scrolling inside it',
    async (drawerHeight) => {
      let scrollTop = 0;
      const rect = vi
        .spyOn(Element.prototype, 'getBoundingClientRect')
        .mockImplementation(function (this: Element) {
          const top = this.getAttribute('data-platform-window-spacer') === 'top' ? -scrollTop : 0;
          const height = this.hasAttribute('data-test-drawer') ? drawerHeight : 40;
          return {
            x: 0,
            y: top,
            top,
            left: 0,
            right: 200,
            bottom: top + height,
            width: 200,
            height,
            toJSON: () => ({}),
          } as DOMRect;
        });
      const height = Object.getOwnPropertyDescriptor(window, 'innerHeight');
      Object.defineProperty(window, 'innerHeight', { configurable: true, value: 120 });
      const visibility = (Element.prototype as Element & { checkVisibility?: () => boolean })
        .checkVisibility;
      (Element.prototype as Element & { checkVisibility?: () => boolean }).checkVisibility = () =>
        true;
      const [expanded, setExpanded] = createSignal(false);
      const items = Array.from({ length: 100 }, (_, id) => ({ id }));
      try {
        const { container } = render(() => (
          <table>
            <tbody>
              <PlatformWindowedRows items={() => items} windowSize={8} enableThreshold={8}>
                {(item) => (
                  <>
                    <tr data-row={item.id}>
                      <td>Resource {item.id}</td>
                    </tr>
                    <Show when={item.id === 0 && expanded()}>
                      <InlineDetailTableRow data-test-drawer colSpan={1}>
                        <input aria-label="Drawer draft" />
                      </InlineDetailTableRow>
                    </Show>
                  </>
                )}
              </PlatformWindowedRows>
            </tbody>
          </table>
        ));
        setExpanded(true);
        const draft = await screen.findByRole('textbox', { name: 'Drawer draft' });
        await fireEvent.input(draft, { target: { value: 'keep while reading Details' } });
        scrollTop = drawerHeight - 200;
        await fireEvent.scroll(window);
        expect(screen.getByRole('textbox', { name: 'Drawer draft' })).toBe(draft);
        expect(draft).toHaveValue('keep while reading Details');
        expect(container.querySelectorAll('[data-row]')).toHaveLength(8);

        // Leaving the drawer advances the bounded window, while its measured
        // height remains in the native scroll extent above the mounted rows.
        scrollTop = drawerHeight + 400;
        await fireEvent.scroll(window);
        await waitFor(() => expect(container.querySelector('[data-row="0"]')).toBeNull());
        const spacer = container.querySelector<HTMLElement>('[data-platform-window-spacer="top"]')!;
        expect(parseFloat(spacer.style.height)).toBeGreaterThan(drawerHeight);
        expect(container.querySelectorAll('[data-row]')).toHaveLength(8);

        scrollTop = 0;
        await fireEvent.scroll(window);
        await screen.findByRole('textbox', { name: 'Drawer draft' });
        setExpanded(false);
        await waitFor(() =>
          expect(screen.queryByRole('textbox', { name: 'Drawer draft' })).toBeNull(),
        );
        scrollTop = 400;
        await fireEvent.scroll(window);
        await waitFor(() => expect(parseFloat(spacer.style.height)).toBeLessThan(drawerHeight));
        expect(parseFloat(spacer.style.height)).toBeGreaterThan(0);
      } finally {
        cleanup();
        rect.mockRestore();
        if (height) Object.defineProperty(window, 'innerHeight', height);
        if (visibility)
          (Element.prototype as Element & { checkVisibility?: () => boolean }).checkVisibility =
            visibility;
        else Reflect.deleteProperty(Element.prototype, 'checkVisibility');
      }
    },
  );

  it('keeps estate-sized card lists within their configured mounted-item budget', () => {
    const items = () => Array.from({ length: 1_000 }, (_, index) => index);
    const { container } = render(() => (
      <PlatformWindowedList items={items} enableThreshold={24} windowSize={32}>
        {(item) => <article data-card-id={item} />}
      </PlatformWindowedList>
    ));

    expect(container.querySelectorAll('[data-card-id]')).toHaveLength(32);
    expect(container.querySelectorAll('[data-platform-window-spacer]')).toHaveLength(2);
  });

  it('keeps the caller estimate when the leading row is a short group header', () => {
    // Regression: a grouped card list renders a short group header first. The
    // viewport measurement used to sample only that leading sibling, collapse
    // the estimate to the header height and desynchronise the window from the
    // real scroll position, so a host's rows vanished while scrolling (#2130).
    const items = () => [
      { kind: 'group' as const },
      ...Array.from({ length: 40 }, (_, index) => ({ kind: 'resource' as const, index })),
    ];
    const originalRect = Element.prototype.getBoundingClientRect;
    const originalVisibility = (Element.prototype as Element & { checkVisibility?: () => boolean })
      .checkVisibility;
    Element.prototype.getBoundingClientRect = function (this: Element) {
      const raw = (this as HTMLElement).getAttribute?.('data-height');
      const height = raw ? Number(raw) : 0;
      return {
        height,
        width: 0,
        top: 0,
        left: 0,
        right: 0,
        bottom: height,
        x: 0,
        y: 0,
        toJSON: () => ({}),
      } as DOMRect;
    };
    (Element.prototype as Element & { checkVisibility?: () => boolean }).checkVisibility = () =>
      true;

    try {
      const { container } = render(() => (
        <PlatformWindowedList
          items={items}
          estimatedItemHeight={200}
          enableThreshold={4}
          windowSize={8}
        >
          {(item) => (
            <article data-item-kind={item.kind} data-height={item.kind === 'group' ? 30 : 200} />
          )}
        </PlatformWindowedList>
      ));

      const bottomSpacer = container.querySelector(
        '[data-platform-window-spacer="bottom"]',
      ) as HTMLElement;
      // 41 items, 8 mounted: 33 unmounted rows at the caller's 200px estimate.
      expect(bottomSpacer.style.height).toBe('6600px');
    } finally {
      Element.prototype.getBoundingClientRect = originalRect;
      if (originalVisibility) {
        (Element.prototype as Element & { checkVisibility?: () => boolean }).checkVisibility =
          originalVisibility;
      } else {
        Reflect.deleteProperty(Element.prototype, 'checkVisibility');
      }
    }
  });
});

describe('opt-in measured table extent reservation', () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });
  it.each([true, false])(
    'keeps native extent through retirement and releases it on close/filter (enabled: %s)',
    async (reserve) => {
      let scrollTop = 0;
      let reportedTableTruncated = false;
      const rowHeight = (element: Element): number =>
        element.hasAttribute('data-platform-window-spacer')
          ? parseFloat((element as HTMLElement).style.height) || 0
          : element.hasAttribute('data-inline-detail-row')
            ? 4_800
            : 32;
      vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (
        this: Element,
      ) {
        const height =
          this.tagName === 'TABLE' && reportedTableTruncated
            ? 6_432
            : this.tagName === 'TABLE'
              ? 32 +
                [...this.querySelectorAll('tbody > tr')].reduce(
                  (sum, row) => sum + rowHeight(row),
                  0,
                )
              : rowHeight(this);
        const top = this.getAttribute('data-platform-window-spacer') === 'top' ? -scrollTop : 0;
        return {
          x: 0,
          y: top,
          top,
          left: 0,
          right: 390,
          bottom: top + height,
          width: 390,
          height,
          toJSON: () => ({}),
        } as DOMRect;
      });
      const [items, setItems] = createSignal(Array.from({ length: 200 }, (_, id) => ({ id })));
      const [expanded, setExpanded] = createSignal(true);
      const { container } = render(() => (
        <div class="table-scroll-shell" style={{ 'min-height': '12px' }}>
          <table>
            <thead>
              <tr>
                <th>Name</th>
              </tr>
            </thead>
            <tbody>
              <PlatformWindowedRows
                items={items}
                windowSize={8}
                enableThreshold={8}
                estimatedRowHeight={32}
                reserveScrollExtent={reserve}
              >
                {(item) => (
                  <>
                    <tr data-row={item.id}>
                      <td>Row {item.id}</td>
                    </tr>
                    <Show when={item.id === 0 && expanded()}>
                      <InlineDetailTableRow>
                        <span>Tall evidence</span>
                      </InlineDetailTableRow>
                    </Show>
                  </>
                )}
              </PlatformWindowedRows>
            </tbody>
          </table>
        </div>
      ));
      const shell = container.querySelector<HTMLElement>('.table-scroll-shell')!;
      await waitFor(() => expect(shell.style.minHeight).toBe(reserve ? '11232px' : '12px'));
      scrollTop = 8_000;
      reportedTableTruncated = true;
      await fireEvent.scroll(window);
      await waitFor(() => expect(container.querySelector('[data-row="0"]')).toBeNull());
      expect(shell.style.minHeight).toBe(reserve ? '11232px' : '12px');
      expect(container.querySelectorAll('[data-row]')).toHaveLength(8);
      scrollTop = 0;
      reportedTableTruncated = false;
      await fireEvent.scroll(window);
      await waitFor(() =>
        expect(container.querySelector('[data-inline-detail-row]')).toBeInTheDocument(),
      );
      setExpanded(false);
      await waitFor(() => expect(shell.style.minHeight).toBe(reserve ? '6432px' : '12px'));
      setItems(items().slice(0, 3));
      await waitFor(() => expect(container.querySelectorAll('[data-row]')).toHaveLength(3));
      expect(container.querySelector('[data-platform-window-spacer]')).toBeNull();
      expect(shell.style.minHeight).toBe('12px');
    },
  );

  it('preserves nested store proxies on caller wrapper rows across filter toggles and reconcile updates', () => {
    const [resources, setResources] = createStore([
      { id: 'r1', status: 'stale' },
      { id: 'r2', status: 'online' },
    ]);
    const rows = createMemo(() =>
      resources.map((resource) => ({ id: `row-${resource.id}`, resource })),
    );
    const [onlySecond, setOnlySecond] = createSignal(false);
    const filtered = createMemo(() => (onlySecond() ? [rows()[1]] : rows()));
    const hasStale = createMemo(() => filtered().some((row) => row.resource.status === 'stale'));

    render(() => (
      <div>
        <Show when={hasStale()}>
          <div data-testid="stale-banner">stale</div>
        </Show>
        <table>
          <tbody>
            <PlatformWindowedRows items={filtered} estimatedRowHeight={32}>
              {(row) => (
                <tr data-row={row.id}>
                  <td>{row.resource.status}</td>
                </tr>
              )}
            </PlatformWindowedRows>
          </tbody>
        </table>
      </div>
    ));

    expect(screen.getByTestId('stale-banner')).toBeInTheDocument();
    setOnlySecond(true);
    expect(screen.queryByTestId('stale-banner')).not.toBeInTheDocument();
    setOnlySecond(false);
    expect(screen.getByTestId('stale-banner')).toBeInTheDocument();

    batch(() => {
      setResources(0, reconcile({ id: 'r1', status: 'online' }));
    });
    expect(screen.queryByTestId('stale-banner')).not.toBeInTheDocument();
  });
});
