import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { InfrastructureMapDrawer } from '../InfrastructureMapDrawer';
import type { ServiceDiagram } from '../infrastructureMapServices';

const emptyDiagram = (): ServiceDiagram => ({
  gateways: [],
  hostFrames: [],
  groups: [],
  links: [],
  serviceCount: 0,
  networks: [],
  exposed: [],
  estateTrafficBytes: 0,
  hasLinkSpeeds: false,
});

describe('InfrastructureMapDrawer', () => {
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  it('distinguishes genuinely empty network views from search misses in the all-networks drawer', () => {
    const onClose = vi.fn();
    render(() => (
      <InfrastructureMapDrawer
        target={{ kind: 'all-networks' }}
        diagram={emptyDiagram()}
        activeNetworkId={null}
        hrefForResourceId={() => null}
        onSelectTarget={() => {}}
        onFilterByNetwork={() => {}}
        onClose={onClose}
      />
    ));

    expect(screen.getByText('No networks reported in this view.')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Clear search' })).not.toBeInTheDocument();

    const search = screen.getByTestId('infrastructure-map-drawer-search') as HTMLInputElement;
    fireEvent.input(search, { target: { value: 'vlan-99' } });
    expect(screen.getByText('No networks match your search.')).toBeInTheDocument();
    const clearButton = screen.getByRole('button', { name: 'Clear search' });
    fireEvent.click(clearButton);
    expect(search.value).toBe('');
    expect(screen.getByText('No networks reported in this view.')).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('renders as a docked in-page aside without a modal dialog role and handles Escape cleanly', () => {
    const onClose = vi.fn();
    render(() => (
      <InfrastructureMapDrawer
        target={{ kind: 'all-networks' }}
        diagram={emptyDiagram()}
        activeNetworkId={null}
        hrefForResourceId={() => null}
        onSelectTarget={() => {}}
        onFilterByNetwork={() => {}}
        onClose={onClose}
      />
    ));

    const panel = screen.getByTestId('infrastructure-map-drawer');
    expect(panel.tagName).toBe('ASIDE');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

    const search = screen.getByTestId('infrastructure-map-drawer-search') as HTMLInputElement;
    fireEvent.input(search, { target: { value: 'vmbr0' } });
    fireEvent.keyDown(search, { key: 'Escape' });
    expect(search.value).toBe('');
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('mounts a narrow inspector outside the scroll shell and docks it at the wide breakpoint', async () => {
    const media = Object.assign(new EventTarget(), { matches: false });
    vi.stubGlobal('matchMedia', () => media);
    const onClose = vi.fn();
    const { unmount } = render(() => (
      <main data-testid="scroll-shell">
        <InfrastructureMapDrawer
          dockedHeight={460}
          target={{ kind: 'all-networks' }}
          diagram={emptyDiagram()}
          activeNetworkId={null}
          hrefForResourceId={() => null}
          onSelectTarget={() => {}}
          onFilterByNetwork={() => {}}
          onClose={onClose}
        />
      </main>
    ));

    const shell = screen.getByTestId('scroll-shell');
    const inspector = () => screen.getByTestId('infrastructure-map-drawer');
    const search = () => screen.getByRole('textbox');
    expect(shell).not.toContainElement(inspector());
    expect(inspector().style.maxHeight).toBe('');
    const close = () => screen.getByRole('button', { name: 'Close drawer' });
    await waitFor(() => expect(close()).toHaveFocus());
    fireEvent.keyDown(close(), { key: 'Tab', shiftKey: true });
    expect(search()).toHaveFocus();
    fireEvent.keyDown(search(), { key: 'Tab' });
    expect(close()).toHaveFocus();
    fireEvent.input(search(), { target: { value: 'vmbr0' } });

    media.matches = true;
    media.dispatchEvent(new Event('change'));
    expect(shell).toContainElement(inspector());
    expect(inspector().style.maxHeight).toBe('460px');
    expect(search()).toHaveValue('vmbr0');
    await waitFor(() => expect(inspector()).toHaveFocus());

    media.matches = false;
    media.dispatchEvent(new Event('change'));
    expect(shell).not.toContainElement(inspector());
    expect(inspector().style.maxHeight).toBe('');
    fireEvent.click(screen.getByRole('button', { name: 'Close drawer' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    unmount();
    expect(screen.queryByTestId('infrastructure-map-drawer')).not.toBeInTheDocument();
  });

  it('keeps the focus on a network when a refresh changes and reorders the list', () => {
    const network = (id: string, netTotalBytes: number) =>
      ({ id, label: id, kind: 'bridge', memberCount: 2, colorIndex: 0, netTotalBytes }) as never;
    const [diagram, setDiagram] = createSignal<ServiceDiagram>({
      ...emptyDiagram(),
      networks: [network('vmbr0', 4096), network('vmbr1', 2048), network('vmbr2', 1024)],
    });
    render(() => (
      <InfrastructureMapDrawer
        target={{ kind: 'all-networks' }}
        diagram={diagram()}
        activeNetworkId={null}
        hrefForResourceId={() => null}
        onSelectTarget={() => {}}
        onFilterByNetwork={() => {}}
        onClose={() => {}}
      />
    ));

    const row = screen.getByRole('button', { name: /^vmbr2 / });
    row.focus();
    setDiagram({
      ...emptyDiagram(),
      networks: [network('vmbr2', 9 * 1024 * 1024), network('vmbr0', 4096)],
    });
    expect(row).toHaveFocus();
    expect(row).toHaveTextContent('9.00 MB/s');
    const names = screen.getAllByRole('button', { name: /^vmbr/ }).map((one) => one.textContent);
    expect(names).toHaveLength(2);
    expect(names[0]).toContain('vmbr2');
  });
});
