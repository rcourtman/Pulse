import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { InfrastructureMapDrawer, formatBackupAge } from '../InfrastructureMapDrawer';
import { buildInfrastructureMapModel } from '../infrastructureMapModel';
import { buildServiceDiagram, type ServiceDiagram } from '../infrastructureMapServices';
import type { Resource } from '@/types/resource';
import { temperatureStore } from '@/utils/temperature';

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
    expect(panel).toHaveAttribute('role', 'complementary');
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

  // A touch screen opens this panel where a pointer reads the host's card, so
  // the panel has to say what the card says about the host.
  it('says what a host is connected to and its GPU', () => {
    const machine = (id: string, name: string, extra: Partial<Resource>): Resource => ({
      id,
      type: 'agent',
      name,
      displayName: name,
      platformId: id,
      platformType: 'agent',
      sourceType: 'agent',
      status: 'online',
      lastSeen: 1,
      ...extra,
    });
    const diagram = buildServiceDiagram(
      buildInfrastructureMapModel([
        machine('agent:apollo', 'Apollo-114', {
          agent: {
            sensors: {
              gpu: [
                {
                  id: 'gpu0',
                  name: 'NVIDIA GeForce RTX 4070',
                  utilizationPercent: 42,
                  temperatureCelsius: 54,
                },
              ],
            },
          },
          relationships: [
            {
              sourceId: 'agent:apollo',
              targetId: 'agent:meridian',
              type: 'communicates_with',
              confidence: 0.9,
              active: true,
              discoverer: 'host_socket_table',
              observedAt: '2026-01-01T00:00:00Z',
              lastSeenAt: '2026-01-01T00:00:00Z',
              metadata: { port: 5432 },
            },
          ],
        }),
        machine('agent:meridian', 'Meridian-731', {}),
        machine('agent:lone', 'Spectrum-709', {}),
        machine('vm:db', 'postgres-01', { type: 'vm', parentId: 'agent:lone' }),
      ]),
    );
    const open = (id: string) =>
      render(() => (
        <InfrastructureMapDrawer
          target={{ kind: 'group', groupKey: `host:${id}` }}
          diagram={diagram}
          activeNetworkId={null}
          hrefForResourceId={() => null}
          onSelectTarget={() => {}}
          onFilterByNetwork={() => {}}
          onClose={() => {}}
        />
      ));

    open('agent:apollo');
    const connections = () => screen.queryByTestId('infrastructure-map-drawer-host-connections');
    expect(connections()).toHaveTextContent('Talks (:5432) to Meridian-731');
    expect(screen.getByTestId('infrastructure-map-drawer')).toHaveTextContent(
      'GPU RTX 4070 · 42% · 54°C',
    );
    temperatureStore.setUnit('fahrenheit');
    try {
      expect(screen.getByTestId('infrastructure-map-drawer')).toHaveTextContent(
        'GPU RTX 4070 · 42% · 129°F',
      );
    } finally {
      temperatureStore.setUnit('celsius');
    }
    cleanup();

    open('agent:meridian');
    expect(connections()).toHaveTextContent('Receives (:5432) from Apollo-114');
    cleanup();

    // What a host runs is the list below, not a connection.
    open('agent:lone');
    expect(screen.getByText('postgres-01')).toBeInTheDocument();
    expect(connections()).not.toBeInTheDocument();
  });

  it('omits zero and epoch backup timestamps instead of showing year-one ages (#7657)', () => {
    const nowMs = Date.parse('2026-12-27T23:00:00Z');
    const threeHoursAgo = '2026-12-27T20:00:00Z';
    expect(formatBackupAge('0001-01-01T00:00:00Z', nowMs)).toBe('');
    expect(formatBackupAge('0001-01-01T00:00:00+00:00', nowMs)).toBe('');
    expect(formatBackupAge('1970-01-01T00:00:00Z', nowMs)).toBe('');
    expect(formatBackupAge('2026-09-31T00:00:00Z', nowMs)).toBe('');
    expect(formatBackupAge(threeHoursAgo, nowMs)).toBe('Backed up 3h ago');

    const base = {
      platformType: 'proxmox-pve',
      sourceType: 'api',
      status: 'running',
      lastSeen: nowMs,
    } as const;
    const resources: Resource[] = [
      {
        ...base,
        id: 'pve-2',
        platformId: 'pve-2',
        type: 'agent',
        name: 'Proxmox 2',
        displayName: 'Proxmox 2',
        status: 'online',
      } as Resource,
      {
        ...base,
        id: 'ct-pulse',
        platformId: 'ct-pulse',
        type: 'system-container',
        name: 'Pulse',
        displayName: 'Pulse',
        parentId: 'pve-2',
        proxmox: { lastBackup: '0001-01-01T00:00:00Z' },
      } as Resource,
      {
        ...base,
        id: 'ct-backed-up',
        platformId: 'ct-backed-up',
        type: 'system-container',
        name: 'BackedUp',
        displayName: 'BackedUp',
        parentId: 'pve-2',
        proxmox: { lastBackup: threeHoursAgo },
      } as Resource,
    ];
    const diagram = buildServiceDiagram(buildInfrastructureMapModel(resources, { nowMs }));
    vi.useFakeTimers();
    try {
      vi.setSystemTime(nowMs);
      render(() => (
        <InfrastructureMapDrawer
          target={{ kind: 'group', groupKey: 'host:pve-2' }}
          diagram={diagram}
          activeNetworkId={null}
          hrefForResourceId={() => null}
          onSelectTarget={() => {}}
          onFilterByNetwork={() => {}}
          onClose={() => {}}
        />
      ));
      const drawerText = screen.getByTestId('infrastructure-map-drawer').textContent ?? '';
      expect(drawerText).toContain('Pulse');
      expect(drawerText).not.toMatch(/739\d{3}d/);
      expect(drawerText).toContain('Backed up 3h ago');
    } finally {
      vi.useRealTimers();
    }
  });
});
