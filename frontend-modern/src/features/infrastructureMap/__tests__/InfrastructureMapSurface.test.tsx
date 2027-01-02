import { MemoryRouter, Route, Router } from '@solidjs/router';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest';

import {
  recordInfrastructureMapExport,
  recordInfrastructureMapOpen,
} from '@/api/infrastructureMapActivity';
import * as patrolApi from '@/api/patrol';
import { showPressedTooltip } from '@/components/shared/Tooltip';
import { WebSocketContext, type WebSocketStore } from '@/contexts/appRuntime';
import { aiAvailabilityStore } from '@/stores/aiAvailability';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import type { SecurityStatusSettingsCapabilities } from '@/types/config';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { InfrastructureMap } from '@/pages/InfrastructureMap';
import { observeServerDateHeader, resetServerClockOffset } from '@/utils/relativeTimeClock';
import { temperatureStore } from '@/utils/temperature';
import { showError, showSuccess } from '@/utils/toast';
import { formatBackupAge } from '../InfrastructureMapDrawer';
import { EstateViewTabs } from '../EstateViewTabs';
import { chooseEstateView, chosenEstateView } from '../estateView';
import { EstateNavEntry, estateSwitcherEntry } from '../InfrastructureMapEntry';
import { buildInfrastructureMapModel } from '../infrastructureMapModel';
import {
  fitServiceDiagram,
  fitServiceDiagramToWidth,
  flowServiceDiagram,
} from '../infrastructureMapDiagram';
import { buildMapExportSvg, downloadMapImage } from '../infrastructureMapExport';
import {
  INFRASTRUCTURE_MAP_PREFS_KEY,
  InfrastructureMapSurface,
} from '../InfrastructureMapSurface';

const resourcesMock = vi.hoisted(() => ({
  value: [] as Resource[],
  read: undefined as (() => Resource[]) | undefined,
}));
vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({
    resources: () => resourcesMock.read?.() ?? resourcesMock.value,
    snapshot: () => resourcesMock.read?.() ?? resourcesMock.value,
    loading: () => false,
  }),
}));
vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useDarkMode: () => () => false,
}));
const kiosk = vi.hoisted(() => ({ on: false }));
vi.mock('@/hooks/useKioskMode', () => ({ useKioskMode: () => () => kiosk.on }));
// jsdom lays nothing out, so the page would never get a width to draw at.
vi.mock('@/hooks/useObservedElementWidth', () => ({
  useObservedElementWidth: () => ({ setElement: () => undefined, width: () => 1200 }),
}));
vi.mock('@/api/infrastructureMapActivity', () => ({
  recordInfrastructureMapOpen: vi.fn(),
  recordInfrastructureMapExport: vi.fn(),
}));
vi.mock('@/utils/toast', () => ({ showSuccess: vi.fn(), showError: vi.fn() }));
// The shared tooltip a press shows on every device. Watched, so a test can
// read what a tap said.
vi.mock('@/components/shared/Tooltip', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/components/shared/Tooltip')>()),
  showPressedTooltip: vi.fn(),
}));
// The real download draws to a canvas and saves a file. The SVG builder stays
// real, so a test can read what the saved image would contain.
vi.mock('../infrastructureMapExport', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../infrastructureMapExport')>()),
  downloadMapImage: vi.fn(),
}));
// The real fit, watched: a test reads the room the page offered the drawing.
vi.mock('../infrastructureMapDiagram', async (importOriginal) => {
  const real = await importOriginal<typeof import('../infrastructureMapDiagram')>();
  return {
    ...real,
    fitServiceDiagram: vi.fn(real.fitServiceDiagram),
    fitServiceDiagramToWidth: vi.fn(real.fitServiceDiagramToWidth),
    flowServiceDiagram: vi.fn(real.flowServiceDiagram),
  };
});

const resource = (partial: Partial<Resource> & Pick<Resource, 'id' | 'type' | 'name'>): Resource =>
  ({
    displayName: partial.name,
    platformId: partial.id,
    platformType: 'generic',
    sourceType: 'api',
    status: 'online',
    lastSeen: 1,
    ...partial,
  }) as Resource;

// A host and a guest on one reported subnet.
const lab = (): Resource[] => [
  resource({
    id: 'pve',
    type: 'agent',
    name: 'tower-secret-name',
    platformType: 'proxmox-pve',
    agent: { networkInterfaces: [{ name: 'vmbr0', addresses: ['192.168.10.11/24'] }] },
  }),
  resource({
    id: 'vm-lan',
    type: 'vm',
    name: 'payroll-internal',
    platformType: 'proxmox-pve',
    parentId: 'pve',
    status: 'running',
    identity: { ips: ['192.168.10.50'] },
  }),
];

const saveImage = () => fireEvent.click(screen.getByRole('button', { name: 'Save image' }));

// A signed-in session, by what Settings would open for it.
const signedInWith = (granted: Partial<SecurityStatusSettingsCapabilities>) =>
  syncSessionSettingsCapabilities({
    requiresAuth: true,
    settingsCapabilities: granted as SecurityStatusSettingsCapabilities,
  });
const administrator = () => signedInWith({ availabilityRead: true, infrastructureRead: true });

describe('Ways into the pages about the whole estate', () => {
  afterEach(() => {
    cleanup();
    window.history.replaceState(null, '', '/');
  });

  const enter = (path: string) => {
    window.history.replaceState(null, '', path);
    render(() => (
      <Router>
        <Route path="*" component={EstateNavEntry} />
      </Router>
    ));
    return screen
      .getAllByRole('link')
      .map((link) => [
        link.textContent,
        ...['href', 'aria-current'].map((a) => link.getAttribute(a)),
      ]);
  };

  it.each([
    ['/summary', 'page'],
    ['/map', 'page'],
    ['/software-updates', 'page'],
    ['/other', null],
  ])('has one entry for Summary with its map, and marks it on %s', (path, current) => {
    expect(enter(path)).toEqual([['Summary', '/summary', current]]);
    expect(estateSwitcherEntry()).toMatchObject({ label: 'Summary', route: '/summary' });
    expect(estateSwitcherEntry().paths.includes(path)).toBe(current === 'page');
  });

  it('opens the view last chosen', () => {
    chooseEstateView('map');
    onTestFinished(() => chooseEstateView('cards'));
    expect(localStorage.getItem('pulse-summary-view')).toBe('map');
    expect(enter('/other')).toEqual([['Summary', '/map', null]]);
    expect(estateSwitcherEntry().route).toBe('/map');
  });
});

describe('The switch between cards and map', () => {
  afterEach(() => {
    cleanup();
    kiosk.on = false;
    chooseEstateView('cards');
  });

  const show = () =>
    render(() => (
      <MemoryRouter>
        <Route path="*" component={() => <EstateViewTabs active="cards" />} />
      </MemoryRouter>
    ));

  it('links to each view, remembers the choice, and leaves a wall display alone', () => {
    show();
    const views = within(screen.getByRole('navigation', { name: 'Show systems as' }));
    const links = views.getAllByRole('link');
    expect(links.map((link) => [link.textContent, link.getAttribute('href')])).toEqual([
      ['Cards', '/summary'],
      ['Map', '/map'],
    ]);
    expect(links.map((link) => link.getAttribute('aria-current'))).toEqual(['page', null]);
    fireEvent.click(links[1]);
    expect(chosenEstateView()).toBe('map');
    cleanup();
    kiosk.on = true;
    show();
    expect(screen.queryByRole('navigation', { name: 'Show systems as' })).toBeNull();
  });
});

describe('The map inside Summary', () => {
  beforeEach(() => {
    localStorage.clear();
    resourcesMock.value = lab();
  });
  afterEach(cleanup);

  const show = () =>
    render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <InfrastructureMapSurface lead={() => <p>tower-secret-name is offline</p>} />
          )}
        />
      </MemoryRouter>
    ));
  const openOptions = () => fireEvent.click(screen.getByRole('button', { name: 'Options' }));

  it('leaves the title to Summary and keeps what is used less behind one button', () => {
    show();
    expect(screen.queryByRole('heading', { name: 'Map' })).toBeNull();
    expect(screen.getByText('tower-secret-name is offline')).toBeInTheDocument();
    for (const name of ['Save image', 'Hide names', 'Live traffic', 'Detailed']) {
      expect(screen.queryByRole('button', { name })).toBeNull();
    }
    openOptions();
    const menu = within(screen.getByRole('menu', { name: 'Options' }));
    expect(menu.getByRole('menuitemcheckbox', { name: 'Live traffic' })).toBeInTheDocument();
    vi.mocked(downloadMapImage).mockClear();
    fireEvent.click(menu.getByRole('menuitem', { name: 'Save image' }));
    expect(downloadMapImage).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('filters issues beside Search without opening Options and lets the last one recover', () => {
    const offline = resource({ id: 'machine', name: 'machine', type: 'agent', status: 'offline' });
    const [list, update] = createSignal([...lab(), offline]);
    resourcesMock.read = list;
    onTestFinished(() => {
      resourcesMock.read = undefined;
    });
    show();
    const filter = screen.getByTestId('infrastructure-map-attention-filter');
    expect(filter).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(filter);
    expect(filter).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('infrastructure-map-filter-bar')).toHaveTextContent(
      'Critical & Warning',
    );
    update(lab());
    expect(screen.getByText('Nothing needs attention')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeVisible();
    fireEvent.click(filter);
    expect(screen.queryByTestId('infrastructure-map-filter-bar')).toBeNull();
    expect(screen.queryByTestId('infrastructure-map-attention-filter')).toBeNull();
  });

  it('keeps the focus on an option that was ticked, and when readings arrive', () => {
    const [readings, setReadings] = createSignal(lab());
    resourcesMock.read = readings;
    show();
    openOptions();
    const option = screen.getByRole('menuitemcheckbox', { name: 'Live traffic' });
    const before = option.getAttribute('aria-checked');
    option.focus();
    fireEvent.click(option);
    expect(option).not.toHaveAttribute('aria-checked', before);
    expect(option).toHaveFocus();
    setReadings(lab());
    expect(option).toHaveFocus();
    fireEvent.keyDown(option, { key: 'Escape' });
    expect(screen.queryByRole('menu')).toBeNull();
    resourcesMock.read = undefined;
  });

  it('keeps a focused action when another group appears and returns to Options if it vanishes', async () => {
    const idle = lab().map((r) => ({ ...r, lastSeen: Date.now() }));
    const busy = [{ ...idle[0], network: { rxBytes: 2_097_152, txBytes: 524_288 } }, idle[1]];
    const [readings, update] = createSignal(idle);
    resourcesMock.read = readings;
    onTestFinished(() => {
      resourcesMock.read = undefined;
    });
    show();
    openOptions();
    const save = screen.getByRole('menuitem', { name: 'Save image' });
    save.focus();
    update(busy);
    const traffic = screen.getByRole('menuitem', { name: 'What is busiest' });
    expect(save).toHaveFocus();
    update(idle);
    expect(traffic).not.toBeInTheDocument();
    expect(save).toHaveFocus();
    update(busy);
    screen.getByRole('menuitem', { name: 'What is busiest' }).focus();
    update(idle);
    await waitFor(() => expect(screen.getByRole('button', { name: 'Options' })).toHaveFocus());
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('hides the names above the map with the names on it', () => {
    show();
    openOptions();
    fireEvent.click(screen.getByRole('menuitemcheckbox', { name: 'Hide names' }));
    expect(screen.getByRole('menuitemcheckbox', { name: 'Hide names' })).toBeChecked();
    expect(document.body.textContent).not.toContain('tower-secret-name');
  });
});

describe('Map visit history', () => {
  const start = () => {
    resourcesMock.value = lab();
    window.history.replaceState({ unrelated: true }, '', '/map');
    const shell = document.createElement('div');
    shell.className = 'app-scroll-shell';
    document.body.append(shell);
    render(
      () => (
        <Router>
          <Route path="/map" component={InfrastructureMap} />
          <Route path="/other" component={() => <a href="/map">Fresh visit</a>} />
        </Router>
      ),
      { container: shell },
    );
    return shell;
  };
  afterEach(() => {
    cleanup();
    document.querySelector('.app-scroll-shell')?.remove();
    window.history.replaceState(null, '', '/');
    vi.unstubAllGlobals();
  });

  it('scrolls keyboard focus into the shell above the sticky legend without moving on pointer focus', async () => {
    const shell = start();
    await waitFor(() => expect(shell.querySelectorAll('[data-map-hit]').length).toBeGreaterThan(1));
    await new Promise(requestAnimationFrame);
    const items = shell.querySelectorAll<SVGElement>('[data-map-hit]');
    const first = items[0]!;
    const last = items[items.length - 1]!;
    const legend = screen.getByRole('list', { name: 'Legend' });
    shell.getBoundingClientRect = () => new DOMRect(0, 0, 950, 600);
    legend.getBoundingClientRect = () => new DOMRect(0, 560, 950, 40);
    first.getBoundingClientRect = () => new DOMRect(0, 18 - shell.scrollTop, 70, 32);
    last.getBoundingClientRect = () => new DOMRect(0, 800 - shell.scrollTop, 70, 32);
    first.focus();
    fireEvent.keyDown(first, { key: 'End' });
    await waitFor(() => expect(shell.scrollTop).toBe(276));
    expect(document.activeElement).toBe(last);
    fireEvent.keyDown(last, { key: 'Home' });
    await waitFor(() => expect(shell.scrollTop).toBe(14));
    fireEvent.pointerDown(last, { pointerType: 'mouse' });
    last.focus();
    await new Promise(requestAnimationFrame);
    expect(shell.scrollTop).toBe(14);
  });

  it.each([
    [220, 104], // Include the connected peer when the group fits.
    [780, 26], // Keep the pinned tile in view when the group is taller.
  ])(
    'clears the sticky bar when pinning a trace %i pixels tall',
    async (height, expectedScroll) => {
      const shell = start();
      const guest = await screen.findByRole('link', { name: /^payroll-internal,/ });
      await new Promise(requestAnimationFrame);
      shell.getBoundingClientRect = () => new DOMRect(0, 0, 950, 600);
      guest.getBoundingClientRect = () => new DOMRect(20, 510 - shell.scrollTop, 70, 32);
      const rings = shell.querySelector('[data-map-rings]')!;
      rings.getBoundingClientRect = () => new DOMRect(0, 400 - shell.scrollTop, 300, height);
      fireEvent.pointerOver(guest);
      fireEvent.keyDown(document.body, { key: ' ' });
      const bar = screen.getByTestId('infrastructure-map-inspector');
      bar.getBoundingClientRect = () => new DOMRect(0, 520, 950, 80);
      await waitFor(() => expect(shell.scrollTop).toBe(expectedScroll));
    },
  );

  it('keeps the current search off the URL and restores it only on return', async () => {
    const shell = start();
    const search = () => screen.getByTestId('infrastructure-map-search');
    await waitFor(() => expect(history.state?.mapVisit).toBeDefined());
    expect(history.state.unrelated).toBe(true);
    fireEvent.input(search(), { target: { value: 'payroll' } });
    await new Promise(requestAnimationFrame);
    shell.scrollTop = 312;
    fireEvent.scroll(shell);
    const saved = history.state;
    expect(JSON.stringify(saved)).not.toContain('payroll');
    expect(location.pathname + location.search + location.hash).toBe('/map');
    const go = (path: string, state: unknown) => {
      history.replaceState(state, '', path);
      window.dispatchEvent(new PopStateEvent('popstate', { state }));
    };
    go('/other', null);
    await screen.findByText('Fresh visit');
    shell.scrollTop = 0;
    go('/map', saved);
    await waitFor(() => expect(search()).toHaveValue('payroll'));
    await waitFor(() => expect(shell.scrollTop).toBe(312));
    go('/other', null);
    await screen.findByText('Fresh visit');
    go('/map', null);
    await waitFor(() => expect(search()).toHaveValue(''));
    await waitFor(() => expect(shell.scrollTop).toBe(0));
  });

  it('gives an overlay a history step and restores its own search on Forward', async () => {
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));
    start();
    await waitFor(() => expect(history.state?.mapPanel).toBe(0));
    const base = history.state;
    const host = document.querySelector('[data-map-hit][aria-label^="tower-secret-name,"]')!;
    fireEvent.click(host);
    const field = await screen.findByTestId('infrastructure-map-drawer-search');
    fireEvent.input(field, { target: { value: 'payroll' } });
    await waitFor(() => expect(history.state?.mapPanel).toBe(1));
    const list = () => screen.getByTestId('infrastructure-map-drawer-list').parentElement!;
    await new Promise(requestAnimationFrame);
    list().scrollTop = 172;
    fireEvent.scroll(list());
    expect(history.state.mapVisit).toBe(base.mapVisit);
    expect(JSON.stringify(history.state)).not.toContain('tower-secret-name');
    history.back();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    history.forward();
    await waitFor(() =>
      expect(screen.getByTestId('infrastructure-map-drawer-search')).toHaveValue('payroll'),
    );
    await waitFor(() => expect(list().scrollTop).toBe(172));
    fireEvent.click(screen.getByRole('button', { name: 'Close drawer' }));
    await waitFor(() => expect(history.state?.mapPanel).toBe(0));
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});

describe('InfrastructureMapSurface use counting', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    resourcesMock.value = lab();
    vi.mocked(downloadMapImage).mockResolvedValue('png');
  });
  afterEach(cleanup);

  it('counts the page as opened once it is on screen, and passes nothing from the map', () => {
    render(() => <InfrastructureMapSurface />);

    expect(recordInfrastructureMapOpen).toHaveBeenCalledTimes(1);
    expect(vi.mocked(recordInfrastructureMapOpen).mock.calls[0]).toEqual([]);
    expect(recordInfrastructureMapExport).not.toHaveBeenCalled();
  });

  it('counts a saved image', async () => {
    render(() => <InfrastructureMapSurface />);

    saveImage();

    await waitFor(() => expect(showSuccess).toHaveBeenCalled());
    expect(vi.mocked(recordInfrastructureMapExport).mock.calls).toEqual([[{ namesHidden: false }]]);
  });

  it('counts a save with names hidden, and passes only that one fact', async () => {
    render(() => <InfrastructureMapSurface />);

    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    saveImage();

    await waitFor(() => expect(showSuccess).toHaveBeenCalled());
    expect(vi.mocked(recordInfrastructureMapExport).mock.calls).toEqual([[{ namesHidden: true }]]);
    // The image drawn from what was handed to the save has no name or address.
    const [savedModel, savedOptions] = vi.mocked(downloadMapImage).mock.calls[0];
    const { svg } = buildMapExportSvg(savedModel, savedOptions);
    expect(svg).not.toContain('tower-secret-name');
    expect(svg).not.toContain('payroll-internal');
    expect(svg).not.toContain('192.168.10');
  });

  it('does not count an image that could not be saved', async () => {
    vi.mocked(downloadMapImage).mockRejectedValue(new Error('no canvas'));
    render(() => <InfrastructureMapSurface />);

    saveImage();

    await waitFor(() => expect(showError).toHaveBeenCalled());
    expect(recordInfrastructureMapExport).not.toHaveBeenCalled();
  });
});

// jsdom has no ResizeObserver. This one records what is watched and lets a
// test report a resize.
class WatchedBoxes {
  static all: WatchedBoxes[] = [];
  boxes: Element[] = [];
  constructor(private readonly report: () => void) {
    WatchedBoxes.all.push(this);
  }
  observe(box: Element) {
    this.boxes.push(box);
  }
  unobserve() {}
  disconnect() {
    this.boxes = [];
  }
  resize() {
    this.report();
  }
}

describe('InfrastructureMapSurface fit to the window', () => {
  // What the page keeps free under the drawing on a wide window.
  const BELOW = 60;
  const roomOffered = () => vi.mocked(fitServiceDiagram).mock.calls.at(-1)?.[1];
  const pageWatcher = () =>
    WatchedBoxes.all.find((watcher) => watcher.boxes.includes(document.body));

  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    WatchedBoxes.all = [];
    vi.stubGlobal('ResizeObserver', WatchedBoxes);
    resourcesMock.value = lab();
  });
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('refits when a banner above the page takes room without changing its width', async () => {
    render(() => <InfrastructureMapSurface />);
    expect(roomOffered()).toEqual({ width: 1200, height: window.innerHeight - BELOW });

    // An 82px banner appears above: the map now starts lower in the window.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      top: 82,
    } as DOMRect);
    pageWatcher()?.resize();

    await waitFor(() =>
      expect(roomOffered()).toEqual({ width: 1200, height: window.innerHeight - 82 - BELOW }),
    );
  });

  it('gives the room back when the banner is dismissed', async () => {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      top: 82,
    } as DOMRect);
    render(() => <InfrastructureMapSurface />);
    expect(roomOffered()).toEqual({ width: 1200, height: window.innerHeight - 82 - BELOW });

    vi.mocked(HTMLElement.prototype.getBoundingClientRect).mockReturnValue({ top: 0 } as DOMRect);
    pageWatcher()?.resize();

    await waitFor(() =>
      expect(roomOffered()).toEqual({ width: 1200, height: window.innerHeight - BELOW }),
    );
  });

  it('leaves room for the navigation bar a window that is not wide keeps at its foot', () => {
    // The bar publishes its height. It is shown up to 1279px wide, not only on a phone.
    document.documentElement.style.setProperty('--pulse-mobile-nav-height', '45px');
    try {
      render(() => <InfrastructureMapSurface />);
      expect(roomOffered()).toEqual({ width: 1200, height: window.innerHeight - BELOW - 45 });
    } finally {
      document.documentElement.style.removeProperty('--pulse-mobile-nav-height');
    }
  });

  it('refits when the bar changes height and nothing else does', async () => {
    render(() => <InfrastructureMapSurface />);
    expect(roomOffered()).toEqual({ width: 1200, height: window.innerHeight - BELOW });

    document.documentElement.style.setProperty('--pulse-mobile-nav-height', '85px');
    try {
      await waitFor(() =>
        expect(roomOffered()).toEqual({ width: 1200, height: window.innerHeight - BELOW - 85 }),
      );
    } finally {
      document.documentElement.style.removeProperty('--pulse-mobile-nav-height');
    }
  });

  it('leaves room for the lines a wrapped legend adds', async () => {
    render(() => <InfrastructureMapSurface />);
    const legend = screen.getByRole('list', { name: 'Legend' });
    // Three lines of 16px text with two 4px gaps.
    Object.defineProperty(legend, 'offsetHeight', { configurable: true, value: 56 });
    WatchedBoxes.all.find((watcher) => watcher.boxes.includes(legend))?.resize();

    await waitFor(() =>
      expect(roomOffered()).toEqual({ width: 1200, height: window.innerHeight - BELOW - 40 }),
    );
  });

  it('stops watching when the page is left', () => {
    const { unmount } = render(() => <InfrastructureMapSurface />);
    const watcher = pageWatcher();
    expect(watcher).toBeDefined();

    unmount();

    expect(watcher?.boxes).toEqual([]);
  });
});

// A Docker host with one container inside another's network, which is the
// one connection between two tiles this estate states.
const behindVpn = (): Resource[] => {
  const hex = (seed: string): string =>
    [...seed]
      .map((char) => char.charCodeAt(0).toString(16).padStart(2, '0'))
      .join('')
      .padEnd(64, '0')
      .slice(0, 64);
  const box = (name: string, docker: NonNullable<Resource['docker']>): Resource =>
    resource({
      id: `c-${name}`,
      type: 'app-container',
      name,
      platformType: 'docker',
      parentId: 'tower',
      status: 'running',
      docker: {
        hostSourceId: 'tower-daemon',
        containerId: hex(name),
        containerState: 'running',
        image: `example/${name}:latest`,
        ...docker,
      },
    });
  return [
    resource({ id: 'tower', type: 'docker-host', name: 'Tower', platformType: 'docker' }),
    box('gluetun', { networkMode: 'bridge', networks: [{ name: 'bridge' }] }),
    box('qbittorrent', { networkMode: `container:${hex('gluetun')}` }),
    box('sonarr', { networkMode: 'bridge', networks: [{ name: 'bridge' }] }),
  ];
};

describe('InfrastructureMapSurface connections', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    resourcesMock.value = behindVpn();
  });
  afterEach(() => {
    cleanup();
    resourcesMock.read = undefined;
  });

  const draw = () => render(() => <InfrastructureMapSurface />);
  const tile = (container: HTMLElement, name: string) => {
    const found = container.querySelector(`[aria-label^="${name},"]`);
    if (!found) throw new Error(`no tile for ${name}`);
    return found;
  };
  const rings = (container: HTMLElement) => [
    ...container.querySelectorAll('[data-map-rings] > rect'),
  ];
  // Where the rings are, in a fixed order.
  const ringed = (container: HTMLElement) => rings(container).map(place).sort();
  // The outline of a tile's target, which a ring round that tile repeats.
  const place = (element: Element) => {
    const rect = element.tagName.toLowerCase() === 'rect' ? element : element.querySelector('rect');
    return ['x', 'y', 'width', 'height'].map((name) => rect?.getAttribute(name));
  };

  it('draws an available estate on mount without changing a control', () => {
    const { container } = draw();

    expect(tile(container, 'qbittorrent')).toBeInTheDocument();
    expect(tile(container, 'gluetun')).toBeInTheDocument();
  });

  it('names connected containers on hover, first tap and in a filtered view', () => {
    const { container } = draw();
    const provider = tile(container, 'gluetun');
    fireEvent.pointerOver(provider);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent(
      'Network for 1 container (qbittorrent)',
    );
    tap(provider);
    expect(said().at(-1)).toContain('Network for 1 container (qbittorrent)');
    press(document.body, 'mouse');
    fireEvent.input(screen.getByTestId('infrastructure-map-search'), {
      target: { value: 'gluetun' },
    });
    for (const layout of ['By host', 'By role']) {
      fireEvent.click(screen.getByRole('button', { name: layout }));
      expect(screen.getByTestId('infrastructure-map-filter-bar')).toHaveTextContent(
        '1 match + 1 connected container',
      );
      expect(tile(container, 'qbittorrent')).toBeInTheDocument();
      expect(tile(container, 'gluetun')).toBeInTheDocument();
    }
  });

  it('dismisses a pin before clearing a search, and keeps ordinary typing in Search', async () => {
    const { container } = draw();
    const input = screen.getByRole('textbox', { name: 'Search map resources' });
    input.focus();
    fireEvent.input(input, { target: { value: 'gluetun' } });
    fireEvent.pointerOver(tile(container, 'gluetun'));
    expect(fireEvent.keyDown(input, { key: ' ' })).toBe(true);
    expect(screen.queryByRole('button', { name: 'Close pinned details' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Pin details' }));
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    expect(input).toHaveValue('gluetun');
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(input).toHaveValue('');
    fireEvent.input(input, { target: { value: 'not-present' } });
    expect(screen.getByText('No matching resources')).toBeVisible();
    input.blur();
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }), { detail: 1 });
    expect(input).toHaveValue('');
    await Promise.resolve();
    expect(input).not.toHaveFocus();

    // The button goes away with the filter, so a key press continues in Search.
    fireEvent.input(input, { target: { value: 'not-present' } });
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    await Promise.resolve();
    expect(input).toHaveFocus();
  });

  it('keeps a pinned trace while crossing tiles, updates it live and clears it on removal', () => {
    const [list, update] = createSignal(behindVpn());
    resourcesMock.read = list;
    const { container } = draw();
    fireEvent.pointerOver(tile(container, 'gluetun'));
    fireEvent.click(screen.getByRole('button', { name: 'Pin details' }));
    const details = screen.getByTestId('infrastructure-map-inspector');
    expect(within(details).getByRole('link', { name: 'Open' }).getAttribute('href')).toContain(
      'gluetun',
    );
    expect(within(details).getByRole('link', { name: 'qbittorrent' })).toHaveAttribute(
      'href',
      tile(container, 'qbittorrent').getAttribute('href'),
    );
    fireEvent.pointerOver(tile(container, 'sonarr'));
    fireEvent.pointerLeave(screen.getByTestId('infrastructure-map-stage'));
    fireEvent.scroll(window);
    expect(details).toHaveTextContent('Network for 1 container (qbittorrent)');
    within(details).getByRole('link', { name: 'qbittorrent' }).focus();
    update(behindVpn().filter((item) => item.name !== 'qbittorrent'));
    expect(details.querySelector('#infrastructure-map-inspector-content')).toHaveFocus();
    expect(details).not.toHaveTextContent('qbittorrent');
    expect(within(details).queryByRole('link', { name: 'qbittorrent' })).toBeNull();
    expect(details).toHaveTextContent('gluetun');
    within(details).getByRole('button', { name: 'Close pinned details' }).focus();
    update(behindVpn().filter((item) => item.name !== 'gluetun'));
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    expect(screen.getByRole('textbox', { name: 'Search map resources' })).toHaveFocus();
    fireEvent.pointerOver(tile(container, 'sonarr'));
    expect(screen.getByRole('button', { name: 'Pin details' })).toBeVisible();
  });

  it('pins a resource with Space and dismisses it on Escape, outside press or hiding names', () => {
    const { container } = draw();
    const provider = tile(container, 'gluetun');
    fireEvent.focusIn(provider);
    fireEvent.keyDown(provider, { key: ' ' });
    expect(screen.getByRole('button', { name: 'Close pinned details' })).toBeVisible();
    fireEvent.keyDown(provider, { key: 'Escape' });
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    fireEvent.pointerOver(provider);
    fireEvent.keyDown(document.body, { key: ' ' });
    press(document.body, 'mouse');
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    fireEvent.pointerOver(provider);
    fireEvent.click(screen.getByRole('button', { name: 'Pin details' }));
    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    expect(container.textContent).not.toContain('qbittorrent');
    expect(container.querySelector('svg a[href]')).toBeNull();
  });

  it('keeps host alerts complete and distinct from the workloads left by a search', () => {
    const alerts = Object.fromEntries(
      ['Array', 'Cache', 'Drive', 'Fan'].map((label, index): [string, Alert] => [
        label,
        {
          id: label,
          level: 'warning',
          type: 'disk',
          resourceId: 'tower',
          instance: 'lab',
          value: 82,
          threshold: 80,
          resourceName: 'Tower',
          node: 'Tower',
          message: `${label} warning ${index + 1}`,
          startTime: new Date().toISOString(),
          acknowledged: false,
        },
      ]),
    );
    resourcesMock.value[0] = {
      ...resourcesMock.value[0],
      status: 'degraded',
      health: { verdict: 'attention', reasons: [] },
      incidentSummary: 'Rebuild in progress',
    };
    const [activeAlerts, setAlerts] = createSignal(alerts);
    const socket = {
      get activeAlerts() {
        return activeAlerts();
      },
    } as WebSocketStore;
    const { container } = render(() => (
      <WebSocketContext.Provider value={socket}>
        <InfrastructureMapSurface />
      </WebSocketContext.Provider>
    ));
    fireEvent.input(screen.getByTestId('infrastructure-map-search'), {
      target: { value: 'gluetun' },
    });
    const host = tile(container, 'Tower');
    expect(host.getAttribute('aria-label')).toContain('2 of 3 workloads');
    fireEvent.pointerOver(host);
    expect(screen.queryByRole('button', { name: 'Pin details' })).toBeNull();
    fireEvent.click(host);
    const drawer = screen.getByTestId('infrastructure-map-drawer');
    expect(drawer).toHaveTextContent('4 active alerts');
    expect(drawer).toHaveTextContent('2 of 3 workloads');
    expect(within(drawer).getByRole('link', { name: 'View alerts' })).toHaveAttribute(
      'href',
      '/alerts',
    );
    const last = within(drawer).getByText('Fan warning 4');
    expect(last).not.toBeVisible();
    const scrollArea = within(drawer).getByTestId('infrastructure-map-drawer-list').parentElement!;
    expect(scrollArea).toContainElement(last);
    expect(scrollArea).not.toContainElement(within(drawer).getByLabelText('Close drawer'));
    const moreAlerts = within(drawer).getByText('1 more alert').closest('summary')!;
    fireEvent.click(moreAlerts);
    expect(last).toBeVisible();
    const observation = within(drawer).getByText('Rebuild in progress');
    expect(observation).not.toBeVisible();
    fireEvent.click(within(drawer).getByText('1 other warning'));
    expect(observation).toBeVisible();
    fireEvent.click(moreAlerts);
    expect(last).not.toBeVisible();
    expect(observation).toBeVisible();

    // Two reports can share one message. Their count still adds up and
    // other observations never fill a perceived gap in the alert list.
    setAlerts({ ...alerts, copy: { ...alerts.Cache, id: 'copy' } });
    expect(drawer).toHaveTextContent('5 active alerts');
    expect(drawer).toHaveTextContent('Cache warning 2 · 2 alerts');
    expect(drawer).toHaveTextContent('1 more message');
    expect(drawer).toHaveTextContent('1 other warning');
    const prefix = 'Disk with a very long mount point '.repeat(4);
    setAlerts({
      Array: { ...alerts.Array, message: prefix + 'sda' },
      Cache: { ...alerts.Cache, message: prefix + 'sdb' },
    });
    expect(drawer).toHaveTextContent('2 active alerts');
    expect(drawer).toHaveTextContent(prefix + 'sda');
    expect(drawer).toHaveTextContent(prefix + 'sdb');
    expect(drawer).not.toHaveTextContent(' · 2 alerts');
  });

  it('shows the last valid contact for an offline host without an empty workload search', () => {
    const [list, update] = createSignal([
      resource({
        id: 'machine',
        name: 'windy',
        type: 'agent',
        status: 'offline',
        lastSeen: Date.now() - 86_400_000,
        cpu: { current: 95 },
        memory: { current: 94 },
        agent: {
          sensors: {
            temperatureCelsius: { core: 91 },
            gpu: [{ name: 'Lab GPU', utilizationPercent: 90, temperatureCelsius: 88 }],
          },
        },
      }),
    ]);
    resourcesMock.read = list;
    const { container } = draw();
    fireEvent.input(screen.getByTestId('infrastructure-map-search'), {
      target: { value: 'windy' },
    });
    const machine = tile(container, 'windy');
    expect(machine.getAttribute('aria-label')).not.toContain('Machine · Critical · Machine');
    fireEvent.pointerOver(machine);
    const inspection = screen.getByTestId('infrastructure-map-inspector');
    expect(inspection).toHaveTextContent('Last seen 1d ago');
    expect(inspection).toHaveTextContent('Lab GPU');
    expect(inspection).not.toHaveTextContent(/95%|94%|91°C|90%|88°C/);
    expect(screen.getByRole('group', { name: 'Infrastructure map' })).not.toHaveTextContent('91°C');
    fireEvent.click(machine);
    const drawer = screen.getByTestId('infrastructure-map-drawer');
    expect(drawer).toHaveTextContent('Last seen 1d ago');
    expect(drawer).not.toHaveTextContent('0 resources');
    expect(drawer).toHaveTextContent('No workloads reported on this host.');
    expect(within(drawer).queryByRole('textbox')).toBeNull();
    update([{ ...list()[0], lastSeen: Date.now() + 60_000 }]);
    expect(drawer).toHaveTextContent('Last report unknown');
    update([{ ...list()[0], status: 'online', lastSeen: Date.now() }]);
    expect(drawer).not.toHaveTextContent(/Last report|Last seen/);
    expect(drawer).toHaveTextContent('CPU 95%');
    expect(drawer).toHaveTextContent('91°C');
  });

  it('draws the first snapshot and draws again when the SVG remounts', () => {
    const [resources, setResources] = createSignal<Resource[]>([]);
    resourcesMock.read = resources;
    const { container } = render(() => (
      <MemoryRouter>
        <Route path="/" component={() => <InfrastructureMapSurface />} />
      </MemoryRouter>
    ));
    expect(screen.queryByRole('group', { name: 'Infrastructure map' })).not.toBeInTheDocument();

    setResources(behindVpn());
    const first = screen.getByRole('group', { name: 'Infrastructure map' });
    expect(tile(container, 'qbittorrent')).toBeInTheDocument();

    setResources([]);
    expect(first).not.toBeInTheDocument();
    setResources(behindVpn());
    expect(screen.getByRole('group', { name: 'Infrastructure map' })).not.toBe(first);
    expect(tile(container, 'qbittorrent')).toBeInTheDocument();
  });

  it('draws no ring until a tile is pointed at, then rings the tile it is joined to', async () => {
    const { container } = draw();
    expect(rings(container)).toHaveLength(0);

    fireEvent.pointerOver(tile(container, 'qbittorrent'));

    // What it uses, and the machine it runs on.
    expect(ringed(container)).toEqual(
      [place(tile(container, 'gluetun')), place(tile(container, 'Tower'))].sort(),
    );
    expect(await screen.findByText('Uses the network of gluetun')).toBeTruthy();

    // A tile with no stated connection rings only its machine.
    fireEvent.pointerOver(tile(container, 'sonarr'));
    expect(ringed(container)).toEqual([place(tile(container, 'Tower'))]);

    fireEvent.pointerOver(tile(container, 'gluetun'));
    expect(ringed(container)).toContainEqual(place(tile(container, 'qbittorrent')));

    fireEvent.pointerLeave(container.querySelector('svg[role="group"]')!);
    expect(rings(container)).toHaveLength(0);
  });

  it('rings the same tile for a keyboard user, while the tile has focus', () => {
    const { container } = draw();

    fireEvent.focusIn(tile(container, 'qbittorrent'));
    expect(ringed(container)).toEqual(
      [place(tile(container, 'gluetun')), place(tile(container, 'Tower'))].sort(),
    );

    fireEvent.focusOut(tile(container, 'qbittorrent'));
    expect(rings(container)).toHaveLength(0);
  });

  describe('with a keyboard', () => {
    const tiles = (container: HTMLElement) => [
      ...container.querySelectorAll<SVGElement>('[data-map-hit]'),
    ];
    const stops = (container: HTMLElement) => [
      ...container.querySelectorAll<SVGElement>(
        'svg[aria-label="Infrastructure map"] [tabindex="0"]',
      ),
    ];
    // False when the page kept the key for itself.
    const key = (element: Element, name: string, extra: KeyboardEventInit = {}) =>
      fireEvent.keyDown(element, { key: name, ...extra });
    const hint = () => screen.queryByText('Arrow keys move between tiles');

    it('is one stop for the Tab key, the first tile, with every other tile out of its way', () => {
      const { container } = draw();
      const all = tiles(container);
      expect(all.length).toBeGreaterThan(2);
      expect(stops(container)).toEqual([all[0]]);
      expect(all.slice(1).every((element) => element.getAttribute('tabindex') === '-1')).toBe(true);
    });

    it('moves the stop to the tile that takes focus, and keeps it and the focus when the map is drawn again', () => {
      const { container } = draw();
      (tile(container, 'qbittorrent') as SVGElement).focus();
      expect(document.activeElement).toBe(tile(container, 'qbittorrent'));
      expect(stops(container)).toEqual([tile(container, 'qbittorrent')]);

      // The drawing is put in again. The same resource in the same place
      // keeps its element, so the focus never left it.
      const before = tile(container, 'qbittorrent');
      fireEvent.click(screen.getByRole('button', { name: 'Compact' }));
      expect(tile(container, 'qbittorrent')).toBe(before);
      expect(document.activeElement).toBe(tile(container, 'qbittorrent'));
      expect(stops(container)).toEqual([tile(container, 'qbittorrent')]);
      expect(tiles(container).filter((element) => element.hasAttribute('tabindex'))).toHaveLength(
        tiles(container).length,
      );
    });

    it('keeps the element a pointer or a key is on when a refresh only changes what tiles read', () => {
      const [resources, setResources] = createSignal<Resource[]>(behindVpn());
      resourcesMock.read = resources;
      const { container } = draw();
      const before = tiles(container);
      const sonarr = tile(container, 'sonarr');
      const read = sonarr.getAttribute('aria-label');
      const marks = () => [
        ...container.querySelectorAll(
          'svg[aria-label="Infrastructure map"] > g[aria-hidden="true"]:first-child > *',
        ),
      ];
      const drawnBefore = marks();
      const artwork = drawnBefore.map((mark) => mark.outerHTML).join('');
      (tile(container, 'qbittorrent') as SVGElement).focus();

      // The same estate with one container stopped: a refresh like most.
      setResources(
        behindVpn().map((resource) =>
          resource.name === 'sonarr'
            ? {
                ...resource,
                status: 'stopped',
                docker: { ...resource.docker, containerState: 'exited' },
              }
            : resource,
        ),
      );

      // Every target is the element it was, in the same order, and the one
      // whose reading changed says the new one.
      expect(tiles(container)).toEqual(before);
      expect(tiles(container).every((element, index) => element === before[index])).toBe(true);
      expect(tile(container, 'sonarr')).toBe(sonarr);
      expect(sonarr.getAttribute('aria-label')).not.toBe(read);
      expect(document.activeElement).toBe(tile(container, 'qbittorrent'));
      expect(stops(container)).toEqual([tile(container, 'qbittorrent')]);
      // Under the targets the stopped container is drawn anew, and the rest of
      // the artwork is left where it is.
      const kept = drawnBefore.filter((mark) => mark.isConnected);
      expect(
        marks()
          .map((mark) => mark.outerHTML)
          .join(''),
      ).not.toBe(artwork);
      expect(kept.length).toBeLessThan(drawnBefore.length);
      expect(kept.length).toBeGreaterThan(drawnBefore.length / 2);
    });

    it('gives a place on the map a new element when a different resource is drawn there', () => {
      const [resources, setResources] = createSignal<Resource[]>(behindVpn());
      resourcesMock.read = resources;
      const { container } = draw();
      const before = tiles(container);
      const sonarr = tile(container, 'sonarr');
      const at = before.indexOf(sonarr as SVGElement);

      setResources(
        behindVpn().map((resource) =>
          resource.name === 'sonarr'
            ? { ...resource, id: 'c-zeta-box', name: 'zeta-box', displayName: 'zeta-box' }
            : resource,
        ),
      );

      const now = tiles(container);
      expect(now).toHaveLength(before.length);
      expect(sonarr.isConnected).toBe(false);
      expect(now[at]).toBe(tile(container, 'zeta-box'));
      expect(now[at]).not.toBe(sonarr);
      // The tiles on either side are the same resources, and the same elements.
      expect(tile(container, 'qbittorrent')).toBe(
        before[before.indexOf(tile(container, 'qbittorrent') as SVGElement)],
      );
      expect(now.filter((element, index) => element !== before[index])).toEqual([now[at]]);
    });

    it('keeps the focus on the map, on the tile now in its place, when the focused thing is gone', () => {
      const [resources, setResources] = createSignal<Resource[]>(behindVpn());
      resourcesMock.read = resources;
      const { container } = draw();
      const all = tiles(container);
      const focused = tile(container, 'sonarr') as SVGElement;
      const at = all.indexOf(focused);
      focused.focus();
      expect(document.activeElement).toBe(focused);

      setResources(behindVpn().filter((resource) => resource.name !== 'sonarr'));

      const now = tiles(container);
      expect(now.length).toBe(all.length - 1);
      const inItsPlace = now[Math.min(at, now.length - 1)];
      expect(document.activeElement).toBe(inItsPlace);
      expect(stops(container)).toEqual([inItsPlace]);
    });

    it('takes no focus when the map is drawn again while the focus is elsewhere', () => {
      const { container } = draw();
      const button = screen.getByRole('button', { name: 'Compact' });
      button.focus();
      fireEvent.click(button);
      expect(document.activeElement).toBe(button);
      expect(stops(container)).toEqual([tiles(container)[0]]);
    });

    it('moves the focus to another tile on an arrow, Home or End, and keeps the key from the page', () => {
      const { container } = draw();
      const all = tiles(container);
      all[0].focus();
      expect(document.activeElement).toBe(all[0]);

      expect(key(all[0], 'End')).toBe(false);
      expect(document.activeElement).toBe(all[all.length - 1]);
      expect(key(all[all.length - 1], 'Home')).toBe(false);
      expect(document.activeElement).toBe(all[0]);

      expect(key(all[0], 'ArrowRight')).toBe(false);
      expect(document.activeElement).not.toBe(all[0]);
      expect(all).toContain(document.activeElement);
    });

    it('leaves the page a key that moves nowhere, or is held with another', () => {
      const { container } = draw();
      const all = tiles(container);
      all[0].focus();

      expect(key(all[0], 'Home')).toBe(true);
      expect(key(all[0], 'ArrowRight', { ctrlKey: true })).toBe(true);
      expect(key(all[0], 'PageDown')).toBe(true);
      expect(document.activeElement).toBe(all[0]);
    });

    it('says the arrow keys move between tiles, to a keyboard user, until one has been used', () => {
      const { container } = draw();
      const first = tile(container, 'qbittorrent');

      // A pointer is told nothing about keys.
      fireEvent.pointerOver(first);
      expect(hint()).toBeNull();

      fireEvent.keyDown(document.body, { key: 'Tab' });
      fireEvent.focusIn(first);
      expect(hint()).not.toBeNull();

      // Home and End are not what the hint is about.
      key(first, 'End');
      const last = tiles(container)[tiles(container).length - 1];
      fireEvent.focusIn(last);
      expect(hint()).not.toBeNull();

      key(last, 'ArrowLeft');
      fireEvent.focusIn(first);
      expect(hint()).toBeNull();
    });

    it('lets a tap do what it did, whatever key is pressed between the touch and its click', () => {
      const { container } = draw();
      const target = tile(container, 'qbittorrent');
      press(target, 'touch');
      fireEvent.keyDown(document.body, { key: 'Shift' });
      const click = new MouseEvent('click', { bubbles: true, cancelable: true });
      target.dispatchEvent(click);
      // The first tap reads the tile; it does not open it.
      expect(click.defaultPrevented).toBe(true);
      expect(said().at(-1)).toContain('Tap again to open');
    });

    it('gives a map with nothing on it no instructions for moving between tiles', () => {
      resourcesMock.value = [];
      render(() => (
        <MemoryRouter>
          <Route path="/" component={() => <InfrastructureMapSurface />} />
        </MemoryRouter>
      ));
      expect(screen.getByText('Nothing to draw yet')).toBeInTheDocument();
      expect(screen.queryByText(/Arrow keys move between tiles\./)).toBeNull();
    });

    it('says nothing about keys to a tile that took focus from a press of the pointer', () => {
      const { container } = draw();
      fireEvent.keyDown(document.body, { key: 'Tab' });
      press(tile(container, 'qbittorrent'), 'mouse');
      fireEvent.focusIn(tile(container, 'qbittorrent'));
      expect(hint()).toBeNull();
    });
  });

  it('says how a thing gets onto the map, and links the guide that explains it', () => {
    draw();

    expect(screen.getByText('Hover or focus a tile to see connections.')).toBeTruthy();
    const guide = screen.getByRole('link', { name: 'How the map works' });
    expect(guide.getAttribute('href')).toBe('/docs/MAP');
  });

  it('writes the connection under the tile and keeps lines out of the legend', () => {
    const { container } = draw();

    expect(container.querySelector('svg[role="group"]')?.textContent).toContain('via gluetun');
    expect(screen.queryByText('Shared network')).toBeNull();
    expect(screen.queryByText('Proxy route')).toBeNull();
  });

  // A press and the click a browser makes of it. jsdom has no PointerEvent,
  // so the press carries its pointer type as a plain property.
  const press = (element: Element, pointerType: string) => {
    const event = new Event('pointerdown', { bubbles: true });
    Object.defineProperty(event, 'pointerType', { value: pointerType });
    element.dispatchEvent(event);
  };
  const tap = (element: Element, pointerType = 'touch'): MouseEvent => {
    press(element, pointerType);
    const click = new MouseEvent('click', { bubbles: true, cancelable: true });
    element.dispatchEvent(click);
    return click;
  };
  const said = () => vi.mocked(showPressedTooltip).mock.calls.map(([text]) => text);

  it('answers a first tap on a touch screen with what the tile is, and does not open it', () => {
    const { container } = draw();
    const qbittorrent = tile(container, 'qbittorrent');
    expect(qbittorrent.hasAttribute('href')).toBe(true);

    const click = tap(qbittorrent);

    // The link was not followed: the tap asked what this is.
    expect(click.defaultPrevented).toBe(true);
    expect(said()).toHaveLength(1);
    const lines = said()[0].split('\n');
    expect(lines[0]).toBe('qbittorrent');
    expect(lines).toContain('Uses the network of gluetun');
    expect(lines.at(-1)).toBe('Tap again to open');
    expect(vi.mocked(showPressedTooltip).mock.calls[0][1]).toBe(qbittorrent);
    // The tapped tile is marked, since no pointer rests on it, and what it
    // is connected to is ringed, as pointing at it does.
    expect(place(rings(container)[0])).toEqual(place(tile(container, 'qbittorrent')));
    expect(rings(container).slice(1).map(place).sort()).toEqual(
      [place(tile(container, 'gluetun')), place(tile(container, 'Tower'))].sort(),
    );
    expect(rings(container)[0].getAttribute('fill-opacity')).toBe('0.2');
    expect(rings(container)[1].getAttribute('fill-opacity')).toBe('0.06');
  });

  it('opens the tile on a second tap', () => {
    const { container } = draw();
    const qbittorrent = tile(container, 'qbittorrent');

    tap(qbittorrent);
    const second = tap(qbittorrent);

    expect(second.defaultPrevented).toBe(false);
    expect(said()).toHaveLength(1);
    expect(rings(container)).toHaveLength(0);
  });

  it('ends what a tap showed at the next press elsewhere, and answers a tap on another tile', () => {
    const { container } = draw();

    tap(tile(container, 'qbittorrent'));
    press(document.body, 'touch');
    expect(rings(container)).toHaveLength(0);

    // The tile tapped before is no longer armed: tapping it shows it again.
    expect(tap(tile(container, 'qbittorrent')).defaultPrevented).toBe(true);
    // A tap on a different tile shows that one, and does not open it.
    const other = tap(tile(container, 'gluetun'));
    expect(other.defaultPrevented).toBe(true);
    expect(said().at(-1)?.split('\n')[0]).toBe('gluetun');
    expect(place(rings(container)[0])).toEqual(place(tile(container, 'gluetun')));
    expect(rings(container).slice(1).map(place)).toContainEqual(
      place(tile(container, 'qbittorrent')),
    );
  });

  it('keeps a stationary tile ready for the second tap across browser scroll anchoring', () => {
    const { container } = draw();
    const guest = tile(container, 'qbittorrent');
    const bounds = vi
      .spyOn(guest, 'getBoundingClientRect')
      .mockReturnValue(new DOMRect(10, 200, 40, 40));
    tap(guest);
    window.dispatchEvent(new Event('scroll'));
    expect(rings(container)).toHaveLength(3);
    expect(tap(guest).defaultPrevented).toBe(false);

    tap(guest);
    bounds.mockReturnValue(new DOMRect(10, 160, 40, 40));
    window.dispatchEvent(new Event('scroll'));
    expect(rings(container)).toHaveLength(0);
    expect(tap(guest).defaultPrevented).toBe(true);
  });

  it('ends what a tap showed when the page is scrolled', () => {
    const { container } = draw();

    tap(tile(container, 'qbittorrent'));
    expect(rings(container)).toHaveLength(3);
    window.dispatchEvent(new Event('scroll'));

    expect(rings(container)).toHaveLength(0);
  });

  it("ends a pointer's inspector readout when the page scrolls, and keeps the readout of the tile with focus", () => {
    const { container } = draw();

    // A pointer was resting on a tile: scrolling dismisses pointer inspection.
    fireEvent.pointerOver(tile(container, 'qbittorrent'));
    expect(rings(container)).toHaveLength(2);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('qbittorrent');
    window.dispatchEvent(new Event('scroll'));
    expect(rings(container)).toHaveLength(0);
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();

    // The keyboard brought a tile into view: the bottom inspector follows
    // focus while the tile remains in the viewport, without moving focus.
    const focused = tile(container, 'qbittorrent');
    const active = vi.spyOn(document, 'activeElement', 'get').mockReturnValue(focused);
    const at = (top: number) =>
      ({ left: 100, right: 140, width: 40, top, bottom: top + 40, height: 40 }) as DOMRect;
    const where = vi.spyOn(focused, 'getBoundingClientRect').mockReturnValue(at(300));
    fireEvent.focusIn(focused);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('qbittorrent');
    expect(focused).toHaveAttribute('aria-describedby', 'infrastructure-map-inspector-content');
    expect(focused).toHaveAccessibleDescription(/Uses the network of gluetun/);
    where.mockReturnValue(at(210));
    window.dispatchEvent(new Event('scroll'));
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('qbittorrent');
    expect(rings(container)).toHaveLength(2);

    // A scroll of something that does not hold the map moves no tile.
    const menu = document.createElement('div');
    document.body.append(menu);
    where.mockReturnValue(at(-500));
    menu.dispatchEvent(new Event('scroll'));
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('qbittorrent');
    menu.remove();

    // Scrolled off the screen the tile clears the inspector, and gets it back
    // when it returns into view.
    where.mockReturnValue(at(-90));
    window.dispatchEvent(new Event('scroll'));
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    expect(rings(container)).toHaveLength(0);
    where.mockReturnValue(at(40));
    window.dispatchEvent(new Event('scroll'));
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('qbittorrent');

    // Escape dismisses the inspector and restores the legend while keeping focus.
    fireEvent.keyDown(focused, { key: 'Escape' });
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    expect(focused).not.toHaveAttribute('aria-describedby');
    expect(focused).toHaveAccessibleDescription('');
    active.mockRestore();
  });

  it('swaps into the legend footprint without refitting the map, preserves accessible descriptions, and handles non-network inspect targets', () => {
    resourcesMock.value = [
      resource({
        id: 'pve-node',
        type: 'agent',
        name: 'pve-alpha',
        platformType: 'proxmox-pve',
        status: 'online',
        cpu: { current: 24 },
        proxmox: { cpus: 16 },
        memory: { current: 58, used: 37 * 1024 ** 3, total: 64 * 1024 ** 3 },
        network: { rxBytes: 12 * 1024 ** 2, txBytes: 2 * 1024 ** 2 },
        agent: {
          networkInterfaces: [
            { name: 'vmbr0', addresses: ['192.168.10.10/24'] },
            { name: 'vmbr1', addresses: ['192.168.11.10/24'] },
            { name: 'vmbr2', addresses: ['192.168.12.10/24'] },
            { name: 'vmbr3', addresses: ['192.168.13.10/24'] },
            { name: 'vmbr4', addresses: ['192.168.14.10/24'] },
            { name: 'vmbr5', addresses: ['192.168.15.10/24'] },
            { name: 'vmbr6', addresses: ['192.168.16.10/24'] },
          ],
        },
      }),
      resource({
        id: 'vm-1',
        type: 'vm',
        name: 'app-one',
        parentId: 'pve-node',
        platformType: 'proxmox-pve',
        status: 'running',
        identity: { ips: ['192.168.10.21'] },
      }),
      resource({
        id: 'pool-tank',
        type: 'pool',
        name: 'tank',
        parentId: 'pve-node',
        platformType: 'proxmox-pve',
        status: 'degraded',
        disk: { current: 78, used: 780 * 1024 ** 3, total: 1000 * 1024 ** 3 },
        storage: {
          vdevLayout: 'raidz1',
          type: 'zfspool',
          zfsPoolState: 'DEGRADED',
          zfsReadErrors: 3,
          zfsChecksumErrors: 1,
        },
      }),
    ];

    const { container } = draw();
    const fitCallsBeforeHover = vi.mocked(fitServiceDiagram).mock.calls.length;

    // Inspect targets omit native SVG <title> so the browser never draws a floating tooltip over the map.
    for (const inspectEl of container.querySelectorAll('[data-map-inspect]')) {
      expect(inspectEl.querySelector('title')).toBeNull();
      expect(inspectEl.getAttribute('aria-label')).toBeTruthy();
    }

    // Hovering a degraded storage pool puts ZFS anomaly text ahead of pool usage / metadata
    // and never triggers a map refit.
    const poolTile = tile(container, 'tank');
    fireEvent.pointerOver(poolTile);
    const inspector = screen.getByTestId('infrastructure-map-inspector');
    const text = inspector.textContent ?? '';
    expect(text).toContain('DEGRADED');
    expect(text).toContain('4 ZFS errors');
    expect(text).toContain('78% used');
    expect(text.indexOf('DEGRADED')).toBeLessThan(text.indexOf('78% used'));

    // Focusing the SAME already-hovered tile still synchronizes aria-describedby to real readout text
    // (never just "Inspected item"), and Escape clears the accessible description.
    const activeSpy = vi.spyOn(document, 'activeElement', 'get').mockReturnValue(poolTile);
    fireEvent.focusIn(poolTile);
    expect(poolTile).toHaveAccessibleDescription(/4 ZFS errors/);
    expect(poolTile).not.toHaveAccessibleDescription('Inspected item');
    fireEvent.keyDown(poolTile, { key: 'Escape' });
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    expect(poolTile).toHaveAccessibleDescription('');
    activeSpy.mockRestore();

    // Direct focus without prior hover also populates the accessible description.
    const directSpy = vi.spyOn(document, 'activeElement', 'get').mockReturnValue(poolTile);
    fireEvent.focusIn(poolTile);
    expect(poolTile).toHaveAccessibleDescription(/DEGRADED.*4 ZFS errors/);

    // Pressing Tab synchronously restores legend interactivity before native focus traversal.
    const legend = container.querySelector('ul[aria-label="Legend"]') as HTMLUListElement;
    expect(legend.inert).toBe(true);
    fireEvent.keyDown(poolTile, { key: 'Tab' });
    expect(legend.inert).toBe(false);
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    directSpy.mockRestore();

    // Hovering a host count inspect badge or all-networks overflow pill shows its scene label in the footer.
    const hostCountBadge = container.querySelector(
      '[data-map-inspect][aria-label^="Inspect pve-alpha"]',
    );
    expect(hostCountBadge).not.toBeNull();
    fireEvent.pointerOver(hostCountBadge!);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent(
      /Inspect pve-alpha/,
    );

    const moreNetworksPill = container.querySelector(
      '[data-map-inspect][aria-label^="Inspect all "]',
    );
    expect(moreNetworksPill).not.toBeNull();
    fireEvent.pointerOver(moreNetworksPill!);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent(/Inspect all /);

    // Leaving the combined stage restores the legend without triggering fitServiceDiagram.
    fireEvent.pointerLeave(screen.getByTestId('infrastructure-map-stage'));
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    expect(legend).not.toHaveClass('invisible');
    expect(vi.mocked(fitServiceDiagram).mock.calls.length).toBe(fitCallsBeforeHover);
  });

  describe('a gateway nothing monitors', () => {
    const ADD_CHECK =
      '/settings/monitoring/availability?add=target&targetKind=router&name=Gateway&address=192.168.0.1&from=map';
    beforeEach(() => {
      resourcesMock.value = [
        resource({
          id: 'tower',
          type: 'docker-host',
          name: 'Tower',
          platformType: 'docker',
          agent: { defaultGateways: [{ address: '192.168.0.1', interface: 'eth0' }] },
        }),
        ...behindVpn().slice(1),
      ];
    });

    it('opens the form that adds a check for it, with its address filled in', () => {
      const { container } = draw();
      const gateway = tile(container, '192.168.0.1');

      expect(gateway.getAttribute('href')).toBe(ADD_CHECK);
      expect(gateway.getAttribute('aria-label')).toBe(
        '192.168.0.1, Default gateway, not monitored, add a check',
      );
      // A mouse follows the link at once, as on any tile.
      expect(tap(gateway, 'mouse').defaultPrevented).toBe(false);
    });

    it('says on a touch screen what a second tap will do', () => {
      const { container } = draw();
      const gateway = tile(container, '192.168.0.1');

      expect(tap(gateway).defaultPrevented).toBe(true);
      expect(said()[0].split('\n')).toEqual([
        '192.168.0.1',
        'Default gateway, not monitored',
        'Used by Tower',
        'Tap again to add a check',
      ]);
      expect(tap(tile(container, '192.168.0.1')).defaultPrevented).toBe(false);
    });

    it('offers no check to a session Settings would turn away from the form', () => {
      signedInWith({ availabilityRead: false, infrastructureRead: false });
      try {
        const { container } = draw();
        const gateway = tile(container, '192.168.0.1');

        expect(gateway.hasAttribute('href')).toBe(false);
        expect(gateway.getAttribute('aria-label')).toBe(
          '192.168.0.1, Default gateway, not monitored',
        );
        // A tap still says what the tile is, and promises nothing.
        expect(tap(gateway).defaultPrevented).toBe(true);
        expect(said()[0].split('\n')).toEqual([
          '192.168.0.1',
          'Default gateway, not monitored',
          'Used by Tower',
        ]);
      } finally {
        administrator();
      }
    });

    it('offers no check in kiosk mode, where the shell turns Settings away', () => {
      administrator();
      kiosk.on = true;
      try {
        const { container } = draw();
        const gateway = tile(container, '192.168.0.1');

        expect(gateway.hasAttribute('href')).toBe(false);
        expect(gateway.getAttribute('aria-label')).toBe(
          '192.168.0.1, Default gateway, not monitored',
        );
      } finally {
        kiosk.on = false;
      }
    });

    it('is no link while names are hidden, when its address is not on the page', () => {
      const { container } = draw();
      fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));

      const gateway = tile(container, 'Gateway');
      expect(gateway.hasAttribute('href')).toBe(false);
      expect(container.innerHTML).not.toContain('192.168.0.1');
    });
  });

  it('opens a tile at once for a mouse, which can hover to read it first', () => {
    const { container } = draw();

    const click = tap(tile(container, 'qbittorrent'), 'mouse');

    expect(click.defaultPrevented).toBe(false);
    expect(said()).toHaveLength(0);
  });
});

describe('InfrastructureMapSurface with nothing to draw', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    resourcesMock.read = undefined;
    resourcesMock.value = [];
  });
  afterEach(() => {
    cleanup();
    administrator();
  });

  it('offers the way to add a system to a session that can use it', () => {
    administrator();
    render(() => (
      <MemoryRouter>
        <Route path="/" component={() => <InfrastructureMapSurface />} />
      </MemoryRouter>
    ));

    expect(screen.getByText('Nothing to draw yet')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Add a system' })).toHaveAttribute(
      'href',
      '/settings/infrastructure',
    );
  });

  it('offers no way to add a system in kiosk mode', () => {
    administrator();
    kiosk.on = true;
    try {
      render(() => (
        <MemoryRouter>
          <Route path="/" component={() => <InfrastructureMapSurface />} />
        </MemoryRouter>
      ));

      expect(screen.getByText('Nothing to draw yet')).toBeInTheDocument();
      expect(screen.queryByRole('link', { name: 'Add a system' })).not.toBeInTheDocument();
    } finally {
      kiosk.on = false;
    }
  });

  it('sends a session that cannot add one to an administrator instead', () => {
    signedInWith({ availabilityRead: false, infrastructureRead: false });
    render(() => (
      <MemoryRouter>
        <Route path="/" component={() => <InfrastructureMapSurface />} />
      </MemoryRouter>
    ));

    expect(screen.getByText('Nothing to draw yet')).toBeInTheDocument();
    expect(screen.getByText(/Ask a Pulse administrator to add one\./)).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Add a system' })).not.toBeInTheDocument();
  });
});

describe('InfrastructureMapSurface on a phone', () => {
  const asWindow = (width: number) => vi.stubGlobal('innerWidth', width);
  const lastFlow = () => vi.mocked(flowServiceDiagram).mock.calls.at(-1);
  const pressed = () =>
    screen
      .getByRole('group', { name: 'Map detail' })
      .querySelector('[aria-pressed="true"]')
      ?.getAttribute('aria-label');

  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    resourcesMock.read = undefined;
    resourcesMock.value = lab();
  });
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  const openOptions = () => {
    fireEvent.click(screen.getByRole('button', { name: 'Options' }));
    return within(screen.getByRole('menu', { name: 'Options' }));
  };

  it('fits Options above the phone navigation and opens upwards on a short screen', () => {
    asWindow(320);
    vi.stubGlobal('innerHeight', 700);
    document.documentElement.style.setProperty('--pulse-mobile-nav-height', '48px');
    onTestFinished(() => {
      document.documentElement.style.removeProperty('--pulse-mobile-nav-height');
    });
    render(() => <InfrastructureMapSurface />);
    const trigger = screen.getByRole('button', { name: 'Options' });
    trigger.getBoundingClientRect = () => new DOMRect(250, 236, 44, 44);
    openOptions();
    const menu = screen.getByRole('menu', { name: 'Options' });
    expect(menu.style.maxHeight).toBe('364px');
    vi.stubGlobal('innerHeight', 390);
    fireEvent(window, new Event('resize'));
    expect(menu).toHaveClass('bottom-full');
    expect(menu.style.maxHeight).toBe('228px');
  });

  it('keeps sharing and the way back to names in Options on a standalone phone', () => {
    asWindow(390);
    render(() => <InfrastructureMapSurface />);
    expect(screen.queryByRole('button', { name: 'Save image' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Hide names' })).toBeNull();
    const menu = openOptions();
    const names = menu.getByRole('menuitemcheckbox', { name: 'Hide names' });
    fireEvent.click(names);
    expect(names).toBeChecked();
    fireEvent.keyDown(names, { key: 'Escape' });
    const restore = openOptions().getByRole('menuitemcheckbox', { name: 'Hide names' });
    fireEvent.click(restore);
    expect(restore).not.toBeChecked();
    expect(screen.getByRole('menuitem', { name: 'Save image' })).toBeVisible();
  });

  it('lets a phone with a saved detail setting switch both ways', () => {
    asWindow(390);
    localStorage.setItem(INFRASTRUCTURE_MAP_PREFS_KEY, JSON.stringify({ density: 'names' }));
    render(() => <InfrastructureMapSurface />);
    const menu = openOptions();
    const detailed = menu.getByRole('menuitemradio', { name: 'Detailed' });
    const compact = menu.getByRole('menuitemradio', { name: 'Compact' });
    expect(detailed).toBeChecked();
    fireEvent.click(compact);
    expect(compact).toBeChecked();
    fireEvent.click(detailed);
    expect(detailed).toBeChecked();
  });

  it('draws the map at full size and lets the page scroll, instead of fitting it to the screen', () => {
    asWindow(390);
    render(() => <InfrastructureMapSurface />);

    expect(fitServiceDiagram).not.toHaveBeenCalled();
    expect(fitServiceDiagramToWidth).not.toHaveBeenCalled();
    // At the width the page has, with no height to fit to.
    expect(lastFlow()?.[1]).toBe(1200);
    const svg = screen.getByRole('group', { name: 'Infrastructure map' });
    expect(svg.getAttribute('viewBox')).toBe(`0 0 1200 ${svg.getAttribute('height')}`);
  });

  it('opens with icons alone on any estate, and writes names when asked', () => {
    asWindow(390);
    render(() => <InfrastructureMapSurface />);

    // This two-thing estate opens with names on a desktop.
    const menu = openOptions();
    expect(menu.getByRole('menuitemradio', { name: 'Compact' })).toBeChecked();
    expect(lastFlow()?.[2]).toBe('marks');

    const detailed = menu.getByRole('menuitemradio', { name: 'Detailed' });
    fireEvent.click(detailed);
    expect(detailed).toBeChecked();
    expect(lastFlow()?.[2]).toBe('names');
  });

  it('names small phone search results and respects a chosen density', () => {
    asWindow(390);
    resourcesMock.value = behindVpn();
    render(() => <InfrastructureMapSurface />);
    const input = screen.getByTestId('infrastructure-map-search');
    fireEvent.input(input, { target: { value: 'gluetun' } });
    expect(lastFlow()?.[2]).toBe('names');
    fireEvent.input(input, { target: { value: '' } });
    expect(lastFlow()?.[2]).toBe('marks');
    const menu = openOptions();
    fireEvent.click(menu.getByRole('menuitemradio', { name: 'Compact' }));
    fireEvent.input(input, { target: { value: 'gluetun' } });
    expect(lastFlow()?.[2]).toBe('marks');
  });

  it('keeps fitting the map to one screen on a tablet and a desktop', () => {
    for (const width of [768, 1440]) {
      vi.clearAllMocks();
      asWindow(width);
      const view = render(() => <InfrastructureMapSurface />);

      expect(flowServiceDiagram, String(width)).not.toHaveBeenCalled();
      expect(fitServiceDiagram, String(width)).toHaveBeenCalled();
      expect(pressed(), String(width)).toBe('Detailed');
      view.unmount();
    }
  });

  it('keeps focus in the toolbar when controls move into and out of Options', async () => {
    asWindow(390);
    render(() => <InfrastructureMapSurface />);
    openOptions().getByRole('menuitem', { name: 'Save image' }).focus();
    asWindow(844);
    window.dispatchEvent(new Event('resize'));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Options' })).toHaveFocus());
    expect(screen.queryByRole('menu')).toBeNull();
    expect(screen.getByRole('button', { name: 'Detailed' })).toBeVisible();
    openOptions().getByRole('menuitem', { name: 'Save image' }).focus();
    asWindow(1024);
    window.dispatchEvent(new Event('resize'));
    await waitFor(() => expect(screen.getByRole('button', { name: 'By host' })).toHaveFocus());
    expect(screen.getByRole('button', { name: 'Save image' })).toBeVisible();
    screen.getByRole('button', { name: 'Detailed' }).focus();
    asWindow(390);
    window.dispatchEvent(new Event('resize'));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Options' })).toHaveFocus());
  });

  it('changes over when the window is made narrow or wide again', async () => {
    asWindow(1440);
    render(() => <InfrastructureMapSurface />);
    expect(flowServiceDiagram).not.toHaveBeenCalled();

    asWindow(390);
    window.dispatchEvent(new Event('resize'));
    await waitFor(() => expect(flowServiceDiagram).toHaveBeenCalled());

    vi.mocked(fitServiceDiagram).mockClear();
    asWindow(1440);
    window.dispatchEvent(new Event('resize'));
    await waitFor(() => expect(fitServiceDiagram).toHaveBeenCalled());
  });
});

describe('InfrastructureMapSurface on a window too short for a readable map', () => {
  type Fit = typeof fitServiceDiagram;
  let realFit: Fit;
  // The fit, made to say how large the map is drawn on a page of so many
  // screens. The first room asked about is the one screen the window has.
  const fitsAt = (scaleOn: (screens: number) => number) => {
    let screenHeight: number | undefined;
    vi.mocked(fitServiceDiagram).mockImplementation((diagram, space, ...rest) => {
      screenHeight ??= space.height;
      return {
        ...realFit(diagram, space, ...rest),
        scale: scaleOn(space.height / screenHeight),
      };
    });
  };
  // The width fit, made to say its page runs to so many of those screens.
  const widthFitRunsTo = (screens: number) => {
    const real = vi.mocked(fitServiceDiagramToWidth).getMockImplementation()!;
    vi.mocked(fitServiceDiagramToWidth).mockImplementation((...args) => {
      const fitted = real(...args);
      const oneScreen = vi.mocked(fitServiceDiagram).mock.calls[0][1].height;
      return {
        scale: 1,
        scene: { ...fitted.scene, height: oneScreen * screens },
      };
    });
    return () => vi.mocked(fitServiceDiagramToWidth).mockImplementation(real);
  };
  const drawnAt = () => {
    const svg = screen.getByRole('group', { name: 'Infrastructure map' });
    return Number(svg.getAttribute('width')) / Number(svg.getAttribute('viewBox')?.split(' ')[2]);
  };
  const heightsOffered = () =>
    vi.mocked(fitServiceDiagram).mock.calls.map(([, space]) => space.height);
  const pressed = () =>
    screen
      .getByRole('group', { name: 'Map detail' })
      .querySelector('[aria-pressed="true"]')
      ?.getAttribute('aria-label');

  beforeEach(async () => {
    realFit = (
      await vi.importActual<typeof import('../infrastructureMapDiagram')>(
        '../infrastructureMapDiagram',
      )
    ).fitServiceDiagram;
    vi.clearAllMocks();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    resourcesMock.read = undefined;
    resourcesMock.value = lab();
  });
  afterEach(() => {
    cleanup();
    vi.mocked(fitServiceDiagram).mockImplementation(realFit);
  });

  it('keeps a map that reads on one screen to one screen', () => {
    render(() => <InfrastructureMapSurface />);

    expect(new Set(heightsOffered()).size).toBe(1);
    expect(fitServiceDiagramToWidth).not.toHaveBeenCalled();
  });

  it('enlarges a dense overview without laying it out again and fits a new filter or layout', () => {
    fitsAt(() => 0.3);
    const restore = widthFitRunsTo(11);
    try {
      render(() => <InfrastructureMapSurface />);
      const enlarge = screen.getByRole('button', { name: 'Enlarge map' });
      const fits = heightsOffered();
      fireEvent.click(enlarge);
      expect(screen.getByRole('button', { name: 'Fit' })).toHaveTextContent('350%');
      expect(heightsOffered()).toEqual(fits);
      fireEvent.input(screen.getByTestId('infrastructure-map-search'), {
        target: { value: 'lab' },
      });
      expect(screen.getByTestId('infrastructure-map-zoom-reset')).toHaveAttribute(
        'aria-description',
        'Current zoom 100%',
      );
      fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
      expect(screen.getByRole('button', { name: 'Fit' })).toHaveTextContent('125%');
      fireEvent.click(screen.getByRole('button', { name: 'By role' }));
      expect(screen.getByTestId('infrastructure-map-zoom-reset')).toHaveAttribute(
        'aria-description',
        'Current zoom 100%',
      );
    } finally {
      restore();
    }
  });

  it('keeps names when a short scroll brings them up to a readable size', () => {
    fitsAt((screens) => (screens > 1 ? 0.95 : 0.5));
    render(() => <InfrastructureMapSurface />);

    expect(pressed()).toBe('Detailed');
    expect(drawnAt()).toBeCloseTo(0.95, 2);
    expect(fitServiceDiagramToWidth).not.toHaveBeenCalled();
  });

  it('offers compact half a screen more when names would take over two screens', () => {
    fitsAt((screens) => (screens === 1.5 ? 0.95 : 0.5));
    render(() => <InfrastructureMapSurface />);

    const heights = heightsOffered();
    expect(heights.at(-1)).toBe(heights[0] * 1.5);
    expect(fitServiceDiagramToWidth).not.toHaveBeenCalled();
    // Icons alone make the shorter page, so they are what scrolls.
    expect(pressed()).toBe('Compact');
  });

  it('fits the width and lets the page scroll when half a screen more is still too small', () => {
    fitsAt(() => 0.5);
    render(() => <InfrastructureMapSurface />);

    const [, width, density, minScale] = vi.mocked(fitServiceDiagramToWidth).mock.calls.at(-1)!;
    expect([width, density, minScale]).toEqual([1200, 'marks', 1]);
    // The drawing on the page is that one, larger than one screen made it.
    expect(drawnAt()).toBeGreaterThan(0.5);
    expect(pressed()).toBe('Compact');
  });

  it('keeps an estate that would run past four screens on one, where no page that long reads either', () => {
    fitsAt(() => 0.5);
    const restore = widthFitRunsTo(11);
    render(() => <InfrastructureMapSurface />);

    // Four screens were tried, and the one-screen overview is what is drawn.
    const heights = heightsOffered();
    expect(heights.at(-1)).toBe(heights[0] * 4);
    expect(drawnAt()).toBeCloseTo(0.5, 2);
    restore();
  });

  it('draws that estate on four screens when it reads there', () => {
    fitsAt((screens) => (screens === 4 ? 0.95 : 0.5));
    const restore = widthFitRunsTo(11);
    render(() => <InfrastructureMapSurface />);

    expect(drawnAt()).toBeCloseTo(0.95, 2);
    restore();
  });

  it('does not lay out again an estate far too large for four screens', () => {
    // A thousand resources: each layout is a long wait, and this runs on
    // every refresh.
    vi.mocked(fitServiceDiagram).mockImplementation((diagram, space, ...rest) => {
      const fitted = realFit(diagram, space, ...rest);
      return { scale: 0.3, scene: { ...fitted.scene, width: 4000, height: 6000 } };
    });
    render(() => <InfrastructureMapSurface />);

    expect(new Set(heightsOffered()).size).toBe(1);
    expect(fitServiceDiagramToWidth).not.toHaveBeenCalled();
    expect(drawnAt()).toBeCloseTo(0.3, 2);
  });

  it('does the same for the detail a user chose', () => {
    fitsAt(() => 0.5);
    render(() => <InfrastructureMapSurface />);

    fireEvent.click(screen.getByRole('button', { name: 'Detailed' }));
    expect(pressed()).toBe('Detailed');
    expect(vi.mocked(fitServiceDiagramToWidth).mock.calls.at(-1)?.[2]).toBe('names');
  });
});

describe('InfrastructureMapSurface live traffic and network telemetry', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    resourcesMock.read = undefined;
    resourcesMock.value = [
      resource({
        id: 'pve-net',
        type: 'agent',
        name: 'pve-net',
        platformType: 'proxmox-pve',
        network: { rxBytes: 2_097_152, txBytes: 524_288 },
        agent: {
          networkInterfaces: [
            { name: 'eno1', addresses: ['192.168.10.11/24'], speedMbps: 10000, linkUp: true },
            { name: 'eno2', speedMbps: 1000, linkUp: false },
          ],
        },
      }),
      resource({
        id: 'vm-fw',
        type: 'vm',
        name: 'fw-guest',
        platformType: 'proxmox-pve',
        parentId: 'pve-net',
        status: 'running',
        identity: { ips: ['192.168.10.50'] },
        network: { rxBytes: 400, txBytes: 200 },
        proxmox: {
          networkInterfaces: [{ name: 'net0', bridge: 'vmbr0', firewall: true }],
        },
      }),
      resource({
        id: 'vm-idle',
        type: 'vm',
        name: 'idle-guest',
        platformType: 'proxmox-pve',
        parentId: 'pve-net',
        status: 'running',
        identity: { ips: ['192.168.10.51'] },
        network: { rxBytes: 0, txBytes: 0 },
      }),
      resource({
        id: 'chk-router',
        type: 'network-endpoint',
        name: 'core-router',
        platformType: 'availability',
        status: 'online',
        availability: {
          targetKind: 'router',
          address: '192.168.10.1',
          available: true,
          latencyMillis: 2.4,
        },
      }),
    ];
  });
  afterEach(cleanup);

  const tile = (container: HTMLElement, name: string) => {
    const found = container.querySelector(`[aria-label^="${name},"]`);
    if (!found) throw new Error(`no tile for ${name}`);
    return found;
  };

  it('starts with Live traffic enabled, shows Active traffic in the legend, and toggles cleanly', () => {
    render(() => <InfrastructureMapSurface />);

    const toggle = screen.getByTestId('infrastructure-map-live-traffic');
    expect(toggle).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('infrastructure-map-legend-traffic')).toHaveTextContent(
      'Live flow: light → heavy',
    );
    expect(vi.mocked(fitServiceDiagram).mock.calls.at(-1)?.[3]).toMatchObject({
      liveTraffic: true,
      layoutMode: 'hosts',
    });

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-pressed', 'false');
    expect(screen.queryByTestId('infrastructure-map-legend-traffic')).not.toBeInTheDocument();
    expect(vi.mocked(fitServiceDiagram).mock.calls.at(-1)?.[3]).toMatchObject({
      liveTraffic: false,
      layoutMode: 'hosts',
    });

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('infrastructure-map-legend-traffic')).toHaveTextContent(
      'Live flow: light → heavy',
    );
    expect(vi.mocked(fitServiceDiagram).mock.calls.at(-1)?.[3]).toMatchObject({
      liveTraffic: true,
      layoutMode: 'hosts',
    });
  });

  it('shows network throughput, check latency, link speed, link-down count, and firewall state in tooltips', async () => {
    const { container } = render(() => <InfrastructureMapSurface />);

    fireEvent.pointerOver(tile(container, 'pve-net'));
    expect(await screen.findByText(/Link 10G/)).toBeInTheDocument();
    expect(screen.getByText(/1 link down/)).toBeInTheDocument();
    expect(screen.getByText(/Net ↓ 2\.00 MB\/s ↑ 512 KB\/s/)).toBeInTheDocument();

    fireEvent.pointerOver(tile(container, 'fw-guest'));
    expect(await screen.findByText(/NIC firewall flag/)).toBeInTheDocument();
    expect(screen.getByText(/Net <1 KB\/s/)).toBeInTheDocument();

    fireEvent.pointerOver(tile(container, 'idle-guest'));
    await waitFor(() =>
      expect(screen.getAllByText('idle-guest').some((el) => el.tagName === 'SPAN')).toBe(true),
    );
    expect(screen.queryByText(/Net /)).not.toBeInTheDocument();

    fireEvent.pointerOver(tile(container, 'core-router'));
    expect(await screen.findByText(/Latency 2\.4 ms/)).toBeInTheDocument();
  });

  it('shows the estate live traffic summary pill, opens the Live traffic drawer, and toggles curved arc flow', async () => {
    resourcesMock.value = [
      ...resourcesMock.value,
      resource({
        id: 'docker-app-host',
        type: 'docker-host',
        name: 'docker-app-host',
        platformType: 'docker',
      }),
      resource({
        id: 'ctr-app',
        type: 'app-container',
        name: 'plex',
        platformType: 'docker',
        parentId: 'docker-app-host',
        status: 'running',
        network: { rxBytes: 5_242_880, txBytes: 1_048_576 },
        docker: {
          hostSourceId: 'docker-app-host',
          containerId: 'a'.repeat(64),
          containerState: 'running',
          image: 'lscr.io/linuxserver/plex:latest',
          networkMode: 'bridge',
          networks: [
            { name: 'bridge' },
            { name: 'media-net' },
            { name: 'proxy-net' },
            { name: 'internal-net' },
          ],
        },
      }),
      resource({
        id: 'chk-web',
        type: 'network-endpoint',
        name: 'app-https',
        platformType: 'availability',
        status: 'online',
        availability: {
          targetKind: 'service',
          address: 'https://app.example.com',
          protocol: 'https',
          applicationStatusCode: 200,
          available: true,
          latencyMillis: 14,
          linkedResourceId: 'ctr-app',
          certificateMonitoring: true,
          certificateExpiryWarningDays: 14,
          certificate: {
            observedAt: new Date().toISOString(),
            notBefore: '2026-01-01T00:00:00Z',
            notAfter: new Date(Date.now() + 5 * 86_400_000).toISOString(),
            fingerprintSha256: 'abc',
            trustStatus: 'trusted',
            chainValid: true,
            hostnameValid: true,
            selfSigned: false,
          },
        },
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);

    // Estate traffic pill names the top active mover above threshold, spotlights on hover, and opens the Live traffic drawer.
    const pill = screen.getByTestId('infrastructure-map-traffic-summary');
    expect(pill.textContent).toContain('plex');
    expect(pill.textContent).toContain('↓');
    fireEvent.mouseEnter(pill);
    expect(
      container.querySelectorAll('[data-map-rings] .pulse-map-link-arc').length,
    ).toBeGreaterThan(0);
    fireEvent.mouseLeave(pill);

    fireEvent.click(pill);
    const drawer = screen.getByTestId('infrastructure-map-drawer');
    expect(drawer).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Live traffic' })).toBeInTheDocument();
    const list = screen.getByTestId('infrastructure-map-drawer-list');
    // Defaults to Traffic sort with the busiest talker first.
    expect(list.querySelectorAll('li')[0]?.textContent).toContain('plex');
    const sortGroup = screen.getByTestId('infrastructure-map-drawer-sort');
    expect(sortGroup.querySelectorAll('button')[1]).toHaveAttribute('aria-pressed', 'true');
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByTestId('infrastructure-map-drawer')).not.toBeInTheDocument();

    // Hovering a connected tile draws static curved connection arcs without animating unmeasured edges.
    fireEvent.pointerOver(tile(container, 'plex'));
    expect(await screen.findByText(/Docker net: internal-net, media-net \+1/)).toBeInTheDocument();
    expect(
      container.querySelectorAll('[data-map-rings] .pulse-map-link-arc').length,
    ).toBeGreaterThan(0);
    expect(container.querySelectorAll('[data-map-rings] .pulse-map-link-flow')).toHaveLength(0);

    // Toggling Live traffic off keeps static curved arcs intact.
    fireEvent.click(screen.getByTestId('infrastructure-map-live-traffic'));
    expect(
      container.querySelectorAll('[data-map-rings] .pulse-map-link-arc').length,
    ).toBeGreaterThan(0);
    expect(container.querySelectorAll('[data-map-rings] .pulse-map-link-flow')).toHaveLength(0);

    // Availability check tooltip combines probeSummary + latency and includes cert warning.
    fireEvent.pointerOver(tile(container, 'app-https'));
    expect(await screen.findByText(/HTTPS 200 · 14 ms/, { selector: 'span' })).toBeInTheDocument();
    expect(screen.getByText(/Cert expiring soon/, { selector: 'span' })).toBeInTheDocument();

    // Hide names strips user-defined Docker network names from tooltips.
    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    fireEvent.pointerOver(tile(container, 'Plex'));
    await waitFor(() => expect(screen.queryByText(/Docker net:/)).not.toBeInTheDocument());
  });

  it('hides the estate live traffic summary pill when estate traffic is below threshold', () => {
    resourcesMock.value = [
      resource({
        id: 'pve-quiet',
        type: 'agent',
        name: 'pve-quiet',
        platformType: 'proxmox-pve',
        network: { rxBytes: 1024, txBytes: 512 },
      }),
    ];

    render(() => <InfrastructureMapSurface />);
    expect(screen.queryByTestId('infrastructure-map-traffic-summary')).not.toBeInTheDocument();
  });

  it('highlights member tiles and shows a rich tooltip when hovering a network pill', async () => {
    resourcesMock.value = [
      resource({
        id: 'pve-net',
        type: 'agent',
        name: 'pve-net',
        platformType: 'proxmox-pve',
        network: { rxBytes: 2_097_152, txBytes: 524_288 },
        agent: {
          networkInterfaces: [
            { name: 'eno1', addresses: ['192.168.10.11/24'], speedMbps: 10000, linkUp: true },
            { name: 'eno2', speedMbps: 1000, linkUp: false },
          ],
        },
      }),
      resource({
        id: 'vm-busy',
        type: 'vm',
        name: 'busy-guest',
        platformType: 'proxmox-pve',
        parentId: 'pve-net',
        status: 'running',
        identity: { ips: ['192.168.10.50'] },
        network: { rxBytes: 10_485_760, txBytes: 2_097_152 },
      }),
      resource({
        id: 'vm-peer',
        type: 'vm',
        name: 'peer-guest',
        platformType: 'proxmox-pve',
        parentId: 'pve-net',
        status: 'running',
        identity: { ips: ['192.168.10.51'] },
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);
    const networkPill = container.querySelector(
      '[data-map-inspect][aria-label^="Inspect network "]',
    );
    expect(networkPill).not.toBeNull();

    // Hovering a network pill draws colour-matched rings on member tiles and shows its summary card.
    fireEvent.pointerOver(networkPill!);
    expect(
      container.querySelectorAll('[data-map-rings] .pulse-map-network-ring').length,
    ).toBeGreaterThanOrEqual(2);
    expect(await screen.findByText('Click to inspect or filter')).toBeInTheDocument();
    expect(screen.getByText(/Traffic 12\.0 MB\/s/)).toBeInTheDocument();
    expect(screen.getByText(/10G link/)).toBeInTheDocument();
    expect(screen.queryByText(/1 link down/)).not.toBeInTheDocument();

    // Hovering a tile clears network rings and switches cleanly to the tile tooltip.
    fireEvent.pointerOver(tile(container, 'busy-guest'));
    expect(container.querySelectorAll('[data-map-rings] .pulse-map-network-ring')).toHaveLength(0);
    expect(screen.queryByText('Click to inspect or filter')).not.toBeInTheDocument();
    expect(await screen.findByText(/Net ↓ 10\.0 MB\/s ↑ 2\.00 MB\/s/)).toBeInTheDocument();

    // Hovering the network pill again restores network rings, and Escape dismisses them.
    fireEvent.pointerOver(networkPill!);
    expect(
      container.querySelectorAll('[data-map-rings] .pulse-map-network-ring').length,
    ).toBeGreaterThanOrEqual(2);
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(container.querySelectorAll('[data-map-rings] .pulse-map-network-ring')).toHaveLength(0);
    expect(screen.queryByText('Click to inspect or filter')).not.toBeInTheDocument();

    // Pointer leave also clears network hover rings and tooltip.
    fireEvent.pointerOver(networkPill!);
    expect(
      container.querySelectorAll('[data-map-rings] .pulse-map-network-ring').length,
    ).toBeGreaterThanOrEqual(2);
    fireEvent.pointerLeave(container.querySelector('svg[role="group"]')!);
    expect(container.querySelectorAll('[data-map-rings] .pulse-map-network-ring')).toHaveLength(0);
  });

  it('shows full-duplex link utilization and Link busy warning in tile tooltips', async () => {
    resourcesMock.value = [
      resource({
        id: 'host-sat',
        type: 'agent',
        name: 'sat-host',
        platformType: 'proxmox-pve',
        network: { rxBytes: 110_000_000, txBytes: 5_000_000 },
        agent: {
          networkInterfaces: [
            { name: 'eno1', addresses: ['10.40.0.10/24'], speedMbps: 1000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'host-mod',
        type: 'agent',
        name: 'mod-host',
        platformType: 'proxmox-pve',
        network: { rxBytes: 50_000_000, txBytes: 250_000_000 },
        agent: {
          networkInterfaces: [
            { name: 'eno1', addresses: ['10.40.0.11/24'], speedMbps: 10000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'host-idle',
        type: 'agent',
        name: 'idle-host',
        platformType: 'proxmox-pve',
        network: { rxBytes: 10_000, txBytes: 5_000 },
        agent: {
          networkInterfaces: [
            { name: 'eno1', addresses: ['10.40.0.12/24'], speedMbps: 10000, linkUp: true },
          ],
        },
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);

    fireEvent.pointerOver(tile(container, 'sat-host'));
    expect(await screen.findByText(/Link 1G \(88%\) · Link busy/)).toBeInTheDocument();

    fireEvent.pointerOver(tile(container, 'mod-host'));
    expect(await screen.findByText(/Link 10G \(20%\)/)).toBeInTheDocument();
    expect(screen.queryByText(/Link busy/)).not.toBeInTheDocument();

    fireEvent.pointerOver(tile(container, 'idle-host'));
    expect(await screen.findByText(/Link 10G/)).toBeInTheDocument();
    expect(screen.queryByText(/Link 10G \(/)).not.toBeInTheDocument();
  });
});

describe('InfrastructureMapSurface layout toggle, exposed drawer, and enriched tooltips', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    resourcesMock.read = undefined;
    vi.mocked(downloadMapImage).mockResolvedValue('png');
    resourcesMock.value = [
      resource({
        id: 'pve-spec',
        type: 'agent',
        name: 'pve-spec',
        platformType: 'proxmox-pve',
        memory: { current: 50, total: 64 * 1024 ** 3, used: 32 * 1024 ** 3 },
        proxmox: { cpus: 16, pveVersion: '8.3.1' },
        agent: {
          networkInterfaces: [
            { name: 'eno1', addresses: ['10.20.0.10/24'], speedMbps: 10000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'vm-app',
        type: 'vm',
        name: 'app-vm',
        platformType: 'proxmox-pve',
        parentId: 'pve-spec',
        status: 'running',
        identity: { ips: ['10.20.0.50'] },
        proxmox: { vmid: 105 },
      }),
      resource({
        id: 'ct-dns',
        type: 'system-container',
        name: 'dns-ct',
        platformType: 'proxmox-pve',
        parentId: 'pve-spec',
        status: 'running',
        identity: { ips: ['10.20.0.52'] },
        proxmox: { vmid: 102 },
      }),
      resource({
        id: 'pool-nvme',
        type: 'pool',
        name: 'nvme-pool',
        platformType: 'proxmox-pve',
        parentId: 'pve-spec',
        disk: {
          current: 65,
          total: 4 * 1024 ** 4,
          used: Math.round(2.6 * 1024 ** 4),
        },
        storage: { vdevLayout: 'mirror', type: 'zfspool' },
      }),
      resource({
        id: 'docker-exp',
        type: 'docker-host',
        name: 'docker-exp',
        platformType: 'docker',
      }),
      resource({
        id: 'ctr-traefik',
        type: 'app-container',
        name: 'traefik',
        platformType: 'docker',
        parentId: 'docker-exp',
        status: 'running',
        docker: {
          hostSourceId: 'docker-exp',
          containerId: '1'.repeat(64),
          containerState: 'running',
          image: 'traefik:v3',
          networkMode: 'proxy-net',
          networks: [{ name: 'proxy-net' }],
        },
      }),
      resource({
        id: 'ctr-notes',
        type: 'app-container',
        name: 'notes',
        platformType: 'docker',
        parentId: 'docker-exp',
        status: 'running',
        docker: {
          hostSourceId: 'docker-exp',
          containerId: '2'.repeat(64),
          containerState: 'running',
          image: 'example/notes:latest',
          composeProject: 'workspace',
          networkMode: 'proxy-net',
          networks: [{ name: 'proxy-net' }],
          labels: {
            'traefik.http.routers.notes.rule': 'Host(`notes.home.arpa`)',
          },
        },
      }),
      resource({
        id: 'ctr-grafana',
        type: 'app-container',
        name: 'grafana',
        platformType: 'docker',
        parentId: 'docker-exp',
        status: 'running',
        docker: {
          hostSourceId: 'docker-exp',
          containerId: '3'.repeat(64),
          containerState: 'running',
          image: 'grafana/grafana:latest',
          composeProject: 'workspace',
          networkMode: 'bridge',
          networks: [{ name: 'bridge' }],
          ports: [{ publicPort: 3000, privatePort: 3000, protocol: 'tcp' }],
        },
      }),
    ];
  });
  afterEach(cleanup);

  const tile = (container: HTMLElement, name: string) => {
    const found = container.querySelector(`[aria-label^="${name},"]`);
    if (!found) throw new Error(`no tile for ${name}`);
    return found;
  };

  it('defaults to By host layout and passes layoutMode to fitServiceDiagram and downloadMapImage when toggled', async () => {
    render(() => <InfrastructureMapSurface />);

    const layoutGroup = screen.getByTestId('infrastructure-map-layout');
    const byHostButton = screen.getByRole('button', { name: 'By host' });
    const byRoleButton = screen.getByRole('button', { name: 'By role' });
    expect(layoutGroup).toContainElement(byHostButton);
    expect(byHostButton).toHaveAttribute('aria-pressed', 'true');
    expect(byRoleButton).toHaveAttribute('aria-pressed', 'false');
    expect(vi.mocked(fitServiceDiagram).mock.calls.at(-1)?.[3]).toMatchObject({
      liveTraffic: true,
      layoutMode: 'hosts',
    });

    fireEvent.click(byRoleButton);
    expect(byHostButton).toHaveAttribute('aria-pressed', 'false');
    expect(byRoleButton).toHaveAttribute('aria-pressed', 'true');
    expect(vi.mocked(fitServiceDiagram).mock.calls.at(-1)?.[3]).toMatchObject({
      liveTraffic: true,
      layoutMode: 'roles',
    });

    saveImage();
    await waitFor(() => expect(showSuccess).toHaveBeenCalledTimes(1));
    expect(vi.mocked(downloadMapImage).mock.calls.at(-1)?.[1]?.layoutMode).toBe('roles');

    fireEvent.click(byHostButton);
    expect(byHostButton).toHaveAttribute('aria-pressed', 'true');
    expect(vi.mocked(fitServiceDiagram).mock.calls.at(-1)?.[3]).toMatchObject({
      liveTraffic: true,
      layoutMode: 'hosts',
    });

    saveImage();
    await waitFor(() => expect(showSuccess).toHaveBeenCalledTimes(2));
    expect(vi.mocked(downloadMapImage).mock.calls.at(-1)?.[1]?.layoutMode).toBe('hosts');
  });

  it('isolates the overlay and returns focus after clearing its search and closing', async () => {
    vi.stubGlobal('matchMedia', () => ({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));
    try {
      const { container } = render(() => <InfrastructureMapSurface />);
      const trigger = screen.getByTestId('infrastructure-map-exposed-summary');
      trigger.focus();
      fireEvent.click(trigger);
      const dialog = screen.getByRole('dialog', { name: 'Published & routed' });
      await waitFor(() => expect(dialog.contains(document.activeElement)).toBe(true));
      expect(container).toHaveAttribute('inert');
      const search = screen.getByTestId('infrastructure-map-drawer-search');
      search.focus();
      fireEvent.input(search, { target: { value: 'notes' } });
      fireEvent.keyDown(search, { key: 'Escape' });
      expect(search).toHaveValue('');
      expect(dialog).toBeInTheDocument();
      fireEvent.keyDown(search, { key: 'Escape' });
      expect(dialog).not.toBeInTheDocument();
      expect(container).not.toHaveAttribute('inert');
      await waitFor(() => expect(trigger).toHaveFocus());
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('opens the Published & routed drawer from the exposed summary pill and filters Proxied vs Published ports', async () => {
    render(() => <InfrastructureMapSurface />);

    const exposedPill = screen.getByTestId('infrastructure-map-exposed-summary');
    expect(exposedPill).toHaveAccessibleName('2 published & routed');

    fireEvent.click(exposedPill);
    expect(screen.getByTestId('infrastructure-map-drawer')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Published & routed' })).toBeInTheDocument();

    const list = screen.getByTestId('infrastructure-map-exposed-list');
    expect(list).toHaveTextContent('notes');
    expect(list).toHaveTextContent('notes.home.arpa');
    expect(list).toHaveTextContent('via traefik');
    expect(list).toHaveTextContent('grafana');
    expect(list).toHaveTextContent(':3000');

    const filterGroup = screen.getByTestId('infrastructure-map-exposed-filter');
    const proxiedButton = filterGroup.querySelectorAll('button')[1];
    const portsButton = filterGroup.querySelectorAll('button')[2];
    expect(proxiedButton).toHaveTextContent('Proxied');
    expect(portsButton).toHaveTextContent('Published ports');

    fireEvent.click(proxiedButton);
    expect(proxiedButton).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('infrastructure-map-exposed-list')).toHaveTextContent('notes');
    expect(screen.getByTestId('infrastructure-map-exposed-list')).not.toHaveTextContent('grafana');

    fireEvent.click(portsButton);
    expect(portsButton).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('infrastructure-map-exposed-list')).toHaveTextContent('grafana');
    expect(screen.getByTestId('infrastructure-map-exposed-list')).not.toHaveTextContent('notes');

    // Reset to All and search by hostname.
    fireEvent.click(filterGroup.querySelectorAll('button')[0]);
    const search = screen.getByTestId('infrastructure-map-drawer-search');
    fireEvent.input(search, { target: { value: 'notes.home.arpa' } });
    expect(screen.getByTestId('infrastructure-map-exposed-list')).toHaveTextContent('notes');
    expect(screen.getByTestId('infrastructure-map-exposed-list')).not.toHaveTextContent('grafana');

    // Close drawer, enable Hide names, and reopen to confirm hostnames are stripped while ports stay visible.
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByTestId('infrastructure-map-drawer')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    fireEvent.click(screen.getByTestId('infrastructure-map-exposed-summary'));
    const hiddenList = screen.getByTestId('infrastructure-map-exposed-list');
    expect(hiddenList).toHaveTextContent(':3000');
    expect(hiddenList).not.toHaveTextContent('notes.home.arpa');
  });

  it('enriches hover tooltips with host hardware specs, VMIDs, Compose stacks, and storage pool usage', async () => {
    const { container } = render(() => <InfrastructureMapSurface />);

    fireEvent.pointerOver(tile(container, 'pve-spec'));
    expect(await screen.findByText(/16 cores · 64 GB RAM · PVE 8\.3/)).toBeInTheDocument();

    fireEvent.pointerOver(tile(container, 'app-vm'));
    expect(await screen.findByText(/VM 105/, { selector: 'span' })).toBeInTheDocument();

    fireEvent.pointerOver(tile(container, 'dns-ct'));
    expect(await screen.findByText(/CT 102/, { selector: 'span' })).toBeInTheDocument();

    fireEvent.pointerOver(tile(container, 'notes'));
    expect(await screen.findByText(/Stack workspace/)).toBeInTheDocument();

    fireEvent.pointerOver(tile(container, 'nvme-pool'));
    expect(await screen.findByText(/mirror · 4 TB · 65% used/)).toBeInTheDocument();
  });

  it('shows the link-speed legend item only when link speeds are reported', () => {
    const view = render(() => <InfrastructureMapSurface />);
    const speedLegend = screen.getByTestId('infrastructure-map-legend-speed');
    expect(speedLegend).toHaveTextContent('10G');
    expect(speedLegend).toHaveTextContent('1G');
    expect(speedLegend).toHaveTextContent('Link speed');
    view.unmount();

    resourcesMock.value = lab();
    render(() => <InfrastructureMapSurface />);
    expect(screen.queryByTestId('infrastructure-map-legend-speed')).not.toBeInTheDocument();
  });

  it('opens the host inspector drawer when clicking a host frame inspect count badge in By host view', () => {
    const { container } = render(() => <InfrastructureMapSurface />);

    const hostInspect = container.querySelector(
      '[data-map-inspect][aria-label="Inspect pve-spec (2)"]',
    );
    expect(hostInspect).not.toBeNull();

    fireEvent.click(hostInspect!);
    expect(screen.getByTestId('infrastructure-map-drawer')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'pve-spec' })).toBeInTheDocument();

    const list = screen.getByTestId('infrastructure-map-drawer-list');
    expect(list).toHaveTextContent('app-vm');
    expect(list).toHaveTextContent('dns-ct');
    expect(list).not.toHaveTextContent('notes');

    // A layout change can fire pointerover without any pointer movement.
    const guest = tile(container, 'app-vm');
    fireEvent.pointerOver(guest, { pointerType: 'mouse' });
    expect(screen.queryByTestId('infrastructure-map-inspector')).toBeNull();
    fireEvent.pointerMove(guest, { pointerType: 'mouse' });
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('app-vm');
  });

  it('labels a connection once and removes route hostnames under Hide names', () => {
    resourcesMock.value = [
      ...resourcesMock.value,
      resource({
        id: 'chk-notes',
        type: 'network-endpoint',
        name: 'notes-https',
        platformType: 'availability',
        status: 'online',
        availability: {
          targetKind: 'service',
          address: 'https://notes.home.arpa',
          protocol: 'https',
          applicationStatusCode: 200,
          available: true,
          latencyMillis: 12,
          linkedResourceId: 'ctr-notes',
        },
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);
    const linkLabels = () =>
      [...container.querySelectorAll('[data-map-rings] .pulse-map-link-label')].map(
        (element) => element.textContent?.trim() ?? '',
      );

    fireEvent.pointerOver(tile(container, 'traefik'));
    const captions = [...container.querySelectorAll('text[data-map-tile="ctr-notes"]')];
    expect(captions.map((caption) => caption.textContent)).toContain('notes.home.arpa');
    expect(linkLabels()).not.toContain('notes.home.arpa');

    fireEvent.pointerOver(tile(container, 'notes-https'));
    expect(linkLabels()).toContain('checks');

    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    fireEvent.pointerOver(tile(container, 'Traefik'));
    expect(linkLabels()).toContain('routes');
    expect(linkLabels().join(' ')).not.toContain('notes.home.arpa');
    expect(container).not.toHaveTextContent('notes.home.arpa');
  });
});

describe('InfrastructureMapSurface spotlight, thermal/disk telemetry, and traffic proportion bars', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    resourcesMock.read = undefined;
  });
  afterEach(cleanup);

  const tile = (container: HTMLElement, name: string) => {
    const found = container.querySelector(`[aria-label^="${name},"]`);
    if (!found) throw new Error(`no tile for ${name}`);
    return found;
  };

  it('applies spotlight dimming for linked tiles and network pills, and clears on pointerLeave', () => {
    resourcesMock.value = [
      resource({
        id: 'pve-a',
        type: 'agent',
        name: 'pve-a',
        platformType: 'proxmox-pve',
        agent: {
          networkInterfaces: [
            { name: 'vmbr0', addresses: ['10.30.0.10/24'], speedMbps: 10000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'vm-alpha',
        type: 'vm',
        name: 'alpha-vm',
        platformType: 'proxmox-pve',
        parentId: 'pve-a',
        status: 'running',
        identity: { ips: ['10.30.0.50'] },
      }),
      resource({
        id: 'pve-b',
        type: 'agent',
        name: 'pve-b',
        platformType: 'proxmox-pve',
        agent: {
          networkInterfaces: [
            { name: 'vmbr1', addresses: ['10.40.0.10/24'], speedMbps: 1000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'vm-beta',
        type: 'vm',
        name: 'beta-vm',
        platformType: 'proxmox-pve',
        parentId: 'pve-b',
        status: 'running',
        identity: { ips: ['10.40.0.50'] },
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);
    const svg = container.querySelector('svg[role="group"]')!;
    expect(svg.classList.contains('pulse-map-spotlight')).toBe(false);

    // Each resource has several SVG marks. They must all switch together,
    // even when the pointer moves between guests without leaving the map.
    const expectSpotlight = (lit: string[]) => {
      expect(svg.classList.contains('pulse-map-spotlight')).toBe(true);
      for (const id of ['vm-alpha', 'pve-a', 'vm-beta', 'pve-b']) {
        const marks = svg.querySelectorAll(`[data-map-tile="${id}"]`);
        expect(marks.length).toBeGreaterThan(0);
        for (const mark of marks) {
          expect(mark.classList.contains('pulse-map-spotlight-lit')).toBe(lit.includes(id));
        }
      }
    };
    fireEvent.pointerOver(tile(container, 'alpha-vm'));
    expectSpotlight(['vm-alpha', 'pve-a']);
    fireEvent.pointerOver(tile(container, 'beta-vm'));
    expectSpotlight(['vm-beta', 'pve-b']);

    // Pointer leave restores all tiles to full brightness.
    fireEvent.pointerLeave(svg);
    expect(svg.classList.contains('pulse-map-spotlight')).toBe(false);
    expect(svg.querySelectorAll('.pulse-map-spotlight-lit')).toHaveLength(0);

    // Hovering a network pill spotlights all member tiles on that subnet.
    const networkPill = container.querySelector(
      '[data-map-inspect][aria-label^="Inspect network "]',
    );
    expect(networkPill).not.toBeNull();
    fireEvent.pointerOver(networkPill!);
    expect(svg.classList.contains('pulse-map-spotlight')).toBe(true);
    expect(svg.querySelectorAll('.pulse-map-spotlight-lit').length).toBeGreaterThanOrEqual(2);

    fireEvent.pointerLeave(svg);
    expect(svg.classList.contains('pulse-map-spotlight')).toBe(false);
    expect(svg.querySelectorAll('.pulse-map-spotlight-lit')).toHaveLength(0);
  });

  it('does not warn about VM memory that may be cache', async () => {
    const vm = (id: string, source: string) =>
      resource({
        id,
        type: 'vm',
        name: id,
        platformType: 'proxmox-pve',
        parentId: 'pve-mem',
        status: 'running',
        memory: {
          current: 96,
          total: 16 * 1024 ** 3,
          used: 0.96 * 16 * 1024 ** 3,
          observation: { state: 'current', source, observedAt: '2026-12-24T10:00:00Z' },
        },
      });
    resourcesMock.value = [
      resource({ id: 'pve-mem', type: 'agent', name: 'pve-mem', platformType: 'proxmox-pve' }),
      vm('appliance', 'status-mem'),
      vm('measured', 'guest-agent-meminfo'),
    ];
    const { container } = render(() => <InfrastructureMapSurface />);

    fireEvent.pointerOver(tile(container, 'appliance'));
    const inspector = await screen.findByTestId('infrastructure-map-inspector');
    expect(inspector).toHaveTextContent('Memory 96% (may include cache)');
    expect(inspector).not.toHaveTextContent(/high memory/i);

    fireEvent.pointerOver(tile(container, 'measured'));
    await waitFor(() => expect(inspector).toHaveTextContent('Map load: high memory (96%)'));
  });

  it('displays host temperature and physical disk summary in hover tooltips and drawer rows', async () => {
    resourcesMock.value = [
      resource({
        id: 'pve-therm',
        type: 'agent',
        name: 'pve-therm',
        platformType: 'proxmox-pve',
        proxmox: { cpus: 16, pveVersion: '8.3.1', temperature: 48 },
        agent: {
          networkInterfaces: [
            { name: 'eno1', addresses: ['10.50.0.10/24'], speedMbps: 10000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'vm-therm',
        type: 'vm',
        name: 'therm-guest',
        platformType: 'proxmox-pve',
        parentId: 'pve-therm',
        status: 'running',
        identity: { ips: ['10.50.0.50'] },
      }),
      resource({
        id: 'disk-nvme-1',
        type: 'physical_disk',
        name: 'nvme0n1',
        platformType: 'proxmox-pve',
        parentId: 'pve-therm',
        physicalDisk: { diskType: 'nvme', temperature: 44, health: 'PASSED' },
      }),
      resource({
        id: 'disk-nvme-2',
        type: 'physical_disk',
        name: 'nvme1n1',
        platformType: 'proxmox-pve',
        parentId: 'pve-therm',
        physicalDisk: { diskType: 'nvme', temperature: 41, health: 'PASSED' },
      }),
      resource({
        id: 'disk-hdd-1',
        type: 'physical_disk',
        name: 'sda',
        platformType: 'proxmox-pve',
        parentId: 'pve-therm',
        physicalDisk: { diskType: 'hdd', temperature: 36, health: 'PASSED' },
      }),
      resource({
        id: 'disk-hdd-2',
        type: 'physical_disk',
        name: 'sdb',
        platformType: 'proxmox-pve',
        parentId: 'pve-therm',
        physicalDisk: { diskType: 'hdd', temperature: 35, health: 'PASSED' },
      }),
      resource({
        id: 'disk-hdd-3',
        type: 'physical_disk',
        name: 'sdc',
        platformType: 'proxmox-pve',
        parentId: 'pve-therm',
        physicalDisk: { diskType: 'hdd', temperature: 37, health: 'PASSED' },
      }),
      resource({
        id: 'disk-hdd-4',
        type: 'physical_disk',
        name: 'sdd',
        platformType: 'proxmox-pve',
        parentId: 'pve-therm',
        physicalDisk: { diskType: 'hdd', temperature: 38, health: 'FAILED' },
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);

    fireEvent.pointerOver(tile(container, 'pve-therm'));
    const inspector = await screen.findByTestId('infrastructure-map-inspector');
    expect(inspector).toHaveTextContent('48°C');
    expect(inspector).toHaveTextContent('1 unhealthy');
    expect(inspector).toHaveTextContent('Disks: 2× NVMe · 4× HDD · max 44°C');
    // Unhealthy disk anomaly leads ahead of disk summary.
    expect(inspector.textContent!.indexOf('1 unhealthy')).toBeLessThan(
      inspector.textContent!.indexOf('Disks: 2× NVMe'),
    );

    temperatureStore.setUnit('fahrenheit');
    try {
      expect(inspector).toHaveTextContent('118°F');
      expect(inspector).toHaveTextContent('Disks: 2× NVMe · 4× HDD · max 111°F');
      expect(screen.getByRole('group', { name: 'Infrastructure map' })).toHaveTextContent('118°F');
    } finally {
      temperatureStore.setUnit('celsius');
    }

    // Open the network drawer to verify thermal and physical disk info in drawer rows.
    const networkPill = container.querySelector(
      '[data-map-inspect][aria-label^="Inspect network "]',
    );
    expect(networkPill).not.toBeNull();
    fireEvent.click(networkPill!);
    const drawerList = screen.getByTestId('infrastructure-map-drawer-list');
    expect(drawerList).toHaveTextContent('48°C');
    expect(drawerList).toHaveTextContent('Disks: 2× NVMe · 4× HDD');
    expect(drawerList).toHaveTextContent('1 disk unhealthy');

    temperatureStore.setUnit('fahrenheit');
    try {
      expect(drawerList).toHaveTextContent('118°F');
      expect(drawerList.textContent).not.toContain('48°C');
    } finally {
      temperatureStore.setUnit('celsius');
    }
  });

  it('renders proportional traffic bars in the Live traffic drawer scaled relative to the top talker', () => {
    resourcesMock.value = [
      resource({
        id: 'pve-flow',
        type: 'agent',
        name: 'pve-flow',
        platformType: 'proxmox-pve',
      }),
      resource({
        id: 'vm-top',
        type: 'vm',
        name: 'top-talker',
        platformType: 'proxmox-pve',
        parentId: 'pve-flow',
        status: 'running',
        network: { rxBytes: 8_000_000, txBytes: 2_000_000 },
      }),
      resource({
        id: 'vm-half',
        type: 'vm',
        name: 'half-talker',
        platformType: 'proxmox-pve',
        parentId: 'pve-flow',
        status: 'running',
        network: { rxBytes: 4_000_000, txBytes: 1_000_000 },
      }),
      resource({
        id: 'vm-trickle',
        type: 'vm',
        name: 'trickle-talker',
        platformType: 'proxmox-pve',
        parentId: 'pve-flow',
        status: 'running',
        network: { rxBytes: 10_000, txBytes: 10_000 },
      }),
    ];

    render(() => <InfrastructureMapSurface />);
    fireEvent.click(screen.getByTestId('infrastructure-map-traffic-summary'));

    const bars = screen.getAllByTestId('infrastructure-map-traffic-bar');
    expect(bars).toHaveLength(3);
    const widths = bars.map((bar) => (bar.firstElementChild as HTMLElement | null)?.style.width);
    expect(widths).toEqual(['100%', '50%', '4%']);
  });
});

describe('InfrastructureMapSurface persisted preferences, networks summary, keyboard shortcuts, and operational telemetry', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
    resourcesMock.read = undefined;
  });
  afterEach(() => {
    cleanup();
    localStorage.removeItem(INFRASTRUCTURE_MAP_PREFS_KEY);
  });

  const tile = (container: HTMLElement, name: string) => {
    const found = container.querySelector(`[aria-label^="${name},"]`);
    if (!found) throw new Error(`no tile for ${name}`);
    return found;
  };

  it('persists layout mode, density, and live traffic to localStorage and restores on remount without persisting Hide names', () => {
    resourcesMock.value = lab();

    const first = render(() => <InfrastructureMapSurface />);
    fireEvent.click(screen.getByRole('button', { name: 'By role' }));
    fireEvent.click(screen.getByRole('button', { name: 'Compact' }));
    fireEvent.click(screen.getByTestId('infrastructure-map-live-traffic'));
    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));

    const saved = JSON.parse(localStorage.getItem(INFRASTRUCTURE_MAP_PREFS_KEY) ?? '{}');
    expect(saved).toEqual({
      layoutMode: 'roles',
      density: 'marks',
      liveTraffic: false,
    });
    expect(saved).not.toHaveProperty('namesHidden');

    first.unmount();

    const second = render(() => <InfrastructureMapSurface />);
    expect(screen.getByRole('button', { name: 'By role' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('button', { name: 'Compact' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('infrastructure-map-live-traffic')).toHaveAttribute(
      'aria-pressed',
      'false',
    );
    expect(screen.getByRole('button', { name: 'Hide names' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
    second.unmount();

    // Corrupt JSON falls back cleanly to defaults.
    localStorage.setItem(INFRASTRUCTURE_MAP_PREFS_KEY, '{not-valid-json');
    render(() => <InfrastructureMapSurface />);
    expect(screen.getByRole('button', { name: 'By host' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('infrastructure-map-live-traffic')).toHaveAttribute(
      'aria-pressed',
      'true',
    );
  });

  it('shows the networks summary pill when multiple networks exist, renders proportional traffic bars, and filters in one click', () => {
    resourcesMock.value = lab();
    const singleNet = render(() => <InfrastructureMapSurface />);
    expect(screen.queryByTestId('infrastructure-map-networks-summary')).not.toBeInTheDocument();
    singleNet.unmount();

    resourcesMock.value = [
      resource({
        id: 'pve-lan',
        type: 'agent',
        name: 'pve-lan',
        platformType: 'proxmox-pve',
        agent: {
          networkInterfaces: [
            { name: 'vmbr0', addresses: ['10.10.0.10/24'], speedMbps: 10000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'vm-lan-busy',
        type: 'vm',
        name: 'lan-busy',
        platformType: 'proxmox-pve',
        parentId: 'pve-lan',
        status: 'running',
        identity: { ips: ['10.10.0.50'] },
        network: { rxBytes: 8_000_000, txBytes: 2_000_000 },
      }),
      resource({
        id: 'pve-iot',
        type: 'agent',
        name: 'pve-iot',
        platformType: 'proxmox-pve',
        agent: {
          networkInterfaces: [
            { name: 'vmbr1', addresses: ['10.20.0.10/24'], speedMbps: 1000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'vm-iot-light',
        type: 'vm',
        name: 'iot-light',
        platformType: 'proxmox-pve',
        parentId: 'pve-iot',
        status: 'running',
        identity: { ips: ['10.20.0.50'] },
        network: { rxBytes: 2_000_000, txBytes: 500_000 },
      }),
    ];

    render(() => <InfrastructureMapSurface />);

    const summaryPill = screen.getByTestId('infrastructure-map-networks-summary');
    expect(summaryPill).toHaveTextContent('2 networks');

    fireEvent.click(summaryPill);
    expect(screen.getByTestId('infrastructure-map-drawer')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Networks' })).toBeInTheDocument();

    const networkList = screen.getByTestId('infrastructure-map-network-list');
    expect(networkList.querySelectorAll('li')).toHaveLength(2);

    const bars = screen.getAllByTestId('infrastructure-map-network-traffic-bar');
    expect(bars).toHaveLength(2);
    const widths = bars
      .map((bar) => (bar.firstElementChild as HTMLElement | null)?.style.width)
      .sort();
    expect(widths).toEqual(['100%', '25%']);

    const filterButtons = screen.getAllByRole('button', { name: /^Filter map by / });
    expect(filterButtons).toHaveLength(2);
    fireEvent.click(filterButtons[0]!);

    expect(screen.queryByTestId('infrastructure-map-drawer')).not.toBeInTheDocument();
    expect(screen.getByTestId('infrastructure-map-filter-bar')).toHaveTextContent('Network:');

    // Reopening the networks drawer marks the filtered network as Active with a descriptive label.
    fireEvent.click(screen.getByTestId('infrastructure-map-networks-summary'));
    expect(screen.getByRole('button', { name: /^Clear .* network filter$/ })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
  });

  it('supports keyboard shortcuts for search focus and zoom while ignoring keys typed in search input', () => {
    resourcesMock.value = lab();
    render(() => <InfrastructureMapSurface />);

    const searchInput = screen.getByTestId('infrastructure-map-search') as HTMLInputElement;
    const zoomReset = screen.getByTestId('infrastructure-map-zoom-reset');
    expect(searchInput.title).toContain('Press / to focus.');
    expect(zoomReset).toHaveTextContent('100%');

    // '+' and '=' zoom in, '-' zooms out, '0' resets zoom.
    fireEvent.keyDown(document.body, { key: '+' });
    expect(zoomReset).toHaveTextContent('125%');

    fireEvent.keyDown(document.body, { key: '=' });
    expect(zoomReset).toHaveTextContent('150%');

    fireEvent.keyDown(document.body, { key: '-' });
    expect(zoomReset).toHaveTextContent('125%');

    fireEvent.keyDown(document.body, { key: '0' });
    expect(zoomReset).toHaveTextContent('100%');

    // '/' focuses the map search input.
    fireEvent.keyDown(document.body, { key: '/' });
    expect(document.activeElement).toBe(searchInput);

    // Shortcuts typed inside the search input must not alter zoom.
    fireEvent.keyDown(searchInput, { key: '+' });
    fireEvent.keyDown(searchInput, { key: '=' });
    fireEvent.keyDown(searchInput, { key: '-' });
    expect(zoomReset).toHaveTextContent('100%');

    // Modifier-held shortcuts are ignored.
    searchInput.blur();
    fireEvent.keyDown(document.body, { key: '+', ctrlKey: true });
    expect(zoomReset).toHaveTextContent('100%');
  });

  it('zooms around the pointer in steps that follow a pinch, and lets go of a drag released elsewhere', () => {
    resourcesMock.value = lab();
    render(() => <InfrastructureMapSurface />);
    const viewport = screen.getByTestId('infrastructure-map-viewport');
    viewport.getBoundingClientRect = () => new DOMRect(0, 0, 950, 600);
    const drawing = viewport.firstElementChild as HTMLElement;
    const view = () => {
      const [x, y, , scale] = drawing.style.transform.match(/-?[\d.]+(?=px|\)|,)/g)!.map(Number);
      return { x, y, scale };
    };
    const wheel = (deltaY: number, more: WheelEventInit = {}) =>
      fireEvent.wheel(viewport, { deltaY, ctrlKey: true, clientX: 575, clientY: 200, ...more });

    // One step of a trackpad pinch is a small step here too.
    wheel(-4);
    expect(view().scale).toBeLessThan(1.05);
    for (let step = 0; step < 6; step += 1) wheel(-120);
    const { x, y, scale } = view();
    expect(scale).toBeGreaterThan(3);
    // The point 100px right of the middle and 200px down is still under the pointer.
    expect(100 * scale + x).toBeCloseTo(100, 1);
    expect(200 * scale + y).toBeCloseTo(200, 1);

    // jsdom has no PointerEvent, so a mouse event carries the pointer's fields.
    const pointer = (type: string, buttons: number, clientX: number) =>
      fireEvent(
        viewport,
        Object.assign(
          new MouseEvent(type, { bubbles: true, button: 0, buttons, clientX, clientY: 100 }),
          { pointerId: 1, pointerType: 'mouse' },
        ),
      );
    pointer('pointerdown', 1, 100);
    pointer('pointermove', 1, 110);
    const dragged = view().x;
    expect(dragged).toBeCloseTo(x + 10, 1);
    // The button came up where the map could not hear it.
    pointer('pointermove', 0, 300);
    pointer('pointermove', 0, 320);
    expect(view().x).toBe(dragged);

    for (let step = 0; step < 8; step += 1) wheel(120);
    expect(screen.getByTestId('infrastructure-map-zoom-reset')).toHaveTextContent('100%');
    expect(drawing.style.transform).toBe('');
  });

  it('surfaces uptime, backup recency, pending updates, and ZFS pool anomalies in hover tooltips and drawer rows', async () => {
    const threeHoursAgo = new Date(Date.now() - 3 * 3600 * 1000).toISOString();
    resourcesMock.value = [
      resource({
        id: 'pve-ops',
        type: 'agent',
        name: 'pve-ops',
        platformType: 'proxmox-pve',
        proxmox: { cpus: 8, uptime: 14 * 86400, pendingUpdates: 3 },
        agent: {
          networkInterfaces: [
            { name: 'vmbr0', addresses: ['10.60.0.10/24'], speedMbps: 10000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'vm-ops',
        type: 'vm',
        name: 'ops-vm',
        platformType: 'proxmox-pve',
        parentId: 'pve-ops',
        status: 'running',
        identity: { ips: ['10.60.0.50'] },
        proxmox: {
          vmid: 201,
          uptime: 14 * 86400,
          pendingUpdates: 3,
          lastBackup: threeHoursAgo,
        },
      }),
      resource({
        id: 'pool-zfs',
        type: 'pool',
        name: 'tank-zfs',
        platformType: 'proxmox-pve',
        parentId: 'pve-ops',
        status: 'degraded',
        disk: {
          current: 72,
          total: 8 * 1024 ** 4,
          used: Math.round(5.76 * 1024 ** 4),
        },
        storage: {
          vdevLayout: 'raidz1',
          type: 'zfspool',
          zfsPoolState: 'DEGRADED',
          rebuildInProgress: true,
          zfsReadErrors: 1,
          zfsChecksumErrors: 1,
        },
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);

    // Hovering ops-vm surfaces uptime, backup recency, and pending updates.
    fireEvent.pointerOver(tile(container, 'ops-vm'));
    expect(await screen.findByText(/Up 14d/, { selector: 'span' })).toBeInTheDocument();
    expect(screen.getByText(/Backed up 3h ago/, { selector: 'span' })).toBeInTheDocument();
    expect(screen.getByText(/3 updates/, { selector: 'span' })).toBeInTheDocument();

    // Hovering tank-zfs surfaces ZFS pool anomalies.
    fireEvent.pointerOver(tile(container, 'tank-zfs'));
    expect(await screen.findByText(/DEGRADED/, { selector: 'span' })).toBeInTheDocument();
    expect(screen.getByText(/Rebuilding/, { selector: 'span' })).toBeInTheDocument();
    expect(screen.getByText(/2 ZFS errors/, { selector: 'span' })).toBeInTheDocument();

    // Open host drawer to verify uptime, backup age, and pending updates in resource rows.
    const hostInspect = container.querySelector(
      '[data-map-inspect][aria-label="Inspect pve-ops (1)"]',
    );
    expect(hostInspect).not.toBeNull();
    fireEvent.click(hostInspect!);
    const hostList = screen.getByTestId('infrastructure-map-drawer-list');
    expect(hostList).toHaveTextContent('Up 14d');
    expect(hostList).toHaveTextContent('Backed up 3h ago');
    expect(hostList).toHaveTextContent('3 updates');

    // Close drawer, switch to By role, and inspect Storage group for ZFS anomaly badges.
    fireEvent.keyDown(document, { key: 'Escape' });
    fireEvent.click(screen.getByRole('button', { name: 'By role' }));
    const storageInspect = container.querySelector(
      '[data-map-inspect][aria-label^="Inspect Storage"]',
    );
    expect(storageInspect).not.toBeNull();
    fireEvent.click(storageInspect!);

    const storageList = screen.getByTestId('infrastructure-map-drawer-list');
    expect(storageList).toHaveTextContent('DEGRADED');
    expect(storageList).toHaveTextContent('Rebuilding');
    expect(storageList).toHaveTextContent('2 ZFS errors');
  });

  it('keeps disk-only busy workloads aligned between the Live pill and the Live traffic drawer', () => {
    resourcesMock.value = [
      resource({
        id: 'nas-1',
        type: 'agent',
        name: 'nas-1',
        platformType: 'truenas',
        status: 'online',
      }),
      resource({
        id: 'app-media',
        type: 'app-container',
        name: 'jellyfin',
        platformType: 'docker',
        parentId: 'nas-1',
        status: 'running',
        diskIO: { readRate: 16 * 1024 * 1024, writeRate: 0 },
        docker: { image: 'jellyfin/jellyfin:latest' },
      }),
      resource({
        id: 'app-sync',
        type: 'app-container',
        name: 'syncthing',
        platformType: 'docker',
        parentId: 'nas-1',
        status: 'running',
        network: { rxBytes: 2 * 1024 * 1024, txBytes: 0 },
        docker: { image: 'syncthing/syncthing:latest' },
      }),
    ];

    render(() => <InfrastructureMapSurface />);

    const pill = screen.getByTestId('infrastructure-map-traffic-summary');
    expect(pill).toHaveTextContent('Busiest: jellyfin');
    expect(pill).toHaveTextContent('Read 16M/s');
    expect(pill).toHaveTextContent('1 more active');

    fireEvent.click(pill);
    const list = screen.getByTestId('infrastructure-map-drawer-list');
    const items = list.querySelectorAll('li');
    expect(items).toHaveLength(2);
    expect(items[0]?.textContent).toContain('jellyfin');
    expect(items[0]?.textContent).toContain('Disk R');
    expect(items[1]?.textContent).toContain('syncthing');
    expect(screen.getAllByTestId('infrastructure-map-traffic-bar')).toHaveLength(2);
  });

  it('pauses live traffic indicators and displays sample age when telemetry samples have expired', () => {
    const fiveMinutesAgo = Date.now() - 5 * 60 * 1000;
    resourcesMock.value = [
      resource({
        id: 'pve-stale',
        type: 'agent',
        name: 'pve-stale',
        platformType: 'proxmox-pve',
        status: 'online',
        lastSeen: fiveMinutesAgo,
        network: { rxBytes: 40 * 1024 * 1024, txBytes: 0 },
        agent: {
          networkInterfaces: [
            { name: 'eno1', addresses: ['10.10.0.10/24'], speedMbps: 10000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'vm-stale',
        type: 'vm',
        name: 'jellyfin',
        platformType: 'proxmox-pve',
        parentId: 'pve-stale',
        status: 'running',
        lastSeen: fiveMinutesAgo,
        network: { rxBytes: 30 * 1024 * 1024, txBytes: 0 },
        diskIO: { readRate: 12 * 1024 * 1024, writeRate: 0 },
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);

    expect(screen.queryByTestId('infrastructure-map-traffic-summary')).not.toBeInTheDocument();
    expect(screen.queryByTestId('infrastructure-map-legend-traffic')).not.toBeInTheDocument();
    const staleBadge = screen.getByTestId('infrastructure-map-stale-samples');
    expect(staleBadge).toHaveTextContent(/Last sample 5m ago/);
    expect(container.querySelectorAll('.pulse-map-flow')).toHaveLength(0);
    expect(container.querySelectorAll('.pulse-map-packet')).toHaveLength(0);
  });

  it('clears search text and folded bridge filters when Hide names is enabled and separates speed legend styling', () => {
    const plugged = (name: string, vlan: number): Resource =>
      resource({
        id: `vm-${name}`,
        type: 'vm',
        name,
        platformType: 'proxmox-pve',
        parentId: 'pve-priv',
        status: 'running',
        proxmox: {
          clusterName: 'private-cluster',
          networkInterfaces: [
            { name: 'net0', addresses: [], bridge: 'private-bridge', ...(vlan ? { vlan } : {}) },
          ],
        },
      });

    resourcesMock.value = [
      resource({
        id: 'pve-priv',
        type: 'agent',
        name: 'secret-pve-host',
        platformType: 'proxmox-pve',
        clusterId: 'private-cluster',
        agent: {
          networkInterfaces: [
            { name: 'eno1', addresses: ['10.90.0.10/24'], speedMbps: 10000, linkUp: true },
          ],
        },
      }),
      plugged('svc-0', 0),
      plugged('svc-10', 10),
      plugged('svc-20', 20),
      plugged('svc-30', 30),
      plugged('svc-40', 40),
      plugged('svc-50', 50),
      plugged('svc-60', 60),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);

    // Link speed legend uses neutral slate swatches rather than blue live-flow styling.
    const speedLegend = screen.getByTestId('infrastructure-map-legend-speed');
    expect(speedLegend.innerHTML).toContain('bg-slate-400');
    expect(speedLegend.innerHTML).not.toContain('bg-blue-600');

    // Type a private hostname into search and select the folded private bridge filter.
    const searchInput = screen.getByTestId('infrastructure-map-search') as HTMLInputElement;
    fireEvent.input(searchInput, { target: { value: 'secret-pve-host' } });
    expect(searchInput.value).toBe('secret-pve-host');

    const bridgePill = container.querySelector(
      '[data-map-inspect][aria-label^="Inspect network private-bridge"]',
    );
    expect(bridgePill).not.toBeNull();
    fireEvent.click(bridgePill!);
    fireEvent.click(screen.getByRole('button', { name: 'Filter map' }));
    expect(screen.getByTestId('infrastructure-map-filter-bar')).toHaveTextContent(
      'Network: private-bridge',
    );

    // Enabling Hide names clears both search text and the active folded bridge filter without leaking raw IDs.
    const fitsBeforeHiding = vi.mocked(fitServiceDiagram).mock.calls.length;
    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    expect(searchInput.value).toBe('');
    expect(screen.queryByTestId('infrastructure-map-filter-bar')).not.toBeInTheDocument();
    expect(container.textContent).not.toContain('private-cluster');
    expect(container.textContent).not.toContain('private-bridge');
    expect(container.textContent).not.toContain('secret-pve-host');
    // One press is one change: the map is never fitted with names hidden and
    // the search or the network filter still applied.
    const filtersFitted = (from: number) =>
      vi
        .mocked(fitServiceDiagram)
        .mock.calls.slice(from)
        .map((call) => call[3]?.memory?.key);
    expect(filtersFitted(fitsBeforeHiding).length).toBeGreaterThan(0);
    expect(new Set(filtersFitted(fitsBeforeHiding))).toEqual(new Set(['null']));

    // Clearing several filters is one change too, not one drawing for each.
    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    fireEvent.input(searchInput, { target: { value: 'secret-pve-host' } });
    fireEvent.click(
      container.querySelector('[data-map-inspect][aria-label^="Inspect network private-bridge"]')!,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Filter map' }));
    expect(screen.getByTestId('infrastructure-map-filter-bar')).toHaveTextContent(
      'Network: private-bridge',
    );
    const fitsBeforeClearing = vi.mocked(fitServiceDiagram).mock.calls.length;
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(screen.queryByTestId('infrastructure-map-filter-bar')).not.toBeInTheDocument();
    expect(filtersFitted(fitsBeforeClearing).length).toBeGreaterThan(0);
    expect(new Set(filtersFitted(fitsBeforeClearing))).toEqual(new Set(['null']));
  });

  it('expires mixed-age guests while host keeps reporting, and updates stale age and open hover tooltips during outages', async () => {
    vi.useFakeTimers();
    try {
      const startMs = Date.parse('2026-11-27T22:00:00Z');
      vi.setSystemTime(startMs);

      const makeSnapshot = (hostSeen: number, guestSeen: number): Resource[] => [
        resource({
          id: 'pve-live',
          type: 'agent',
          name: 'pve-live',
          platformType: 'proxmox-pve',
          status: 'online',
          lastSeen: hostSeen,
          agent: {
            networkInterfaces: [
              { name: 'eno1', addresses: ['10.80.0.10/24'], speedMbps: 10000, linkUp: true },
            ],
          },
        }),
        resource({
          id: 'vm-payroll',
          type: 'vm',
          name: 'payroll-internal',
          platformType: 'proxmox-pve',
          parentId: 'pve-live',
          status: 'running',
          lastSeen: guestSeen,
          network: { rxBytes: 0, txBytes: 40 * 1024 * 1024 },
          identity: { ips: ['10.80.0.50'] },
        }),
      ];

      const [liveList, setLiveList] = createSignal<Resource[]>(makeSnapshot(startMs, startMs));
      resourcesMock.read = liveList;

      const { container } = render(() => <InfrastructureMapSurface />);
      expect(screen.getByTestId('infrastructure-map-traffic-summary')).toHaveTextContent(
        'payroll-internal',
      );

      // Hover the active guest so the tooltip is open before its sample expires.
      fireEvent.pointerOver(tile(container, 'payroll-internal'));
      expect(screen.getByText(/40\.0 MB\/s/)).toBeInTheDocument();

      // Advance 1 minute: host refreshes, guest does not -> still within 2m freshness window.
      vi.advanceTimersByTime(60_000);
      setLiveList(makeSnapshot(Date.now(), startMs));
      expect(screen.getByTestId('infrastructure-map-traffic-summary')).toHaveTextContent(
        'payroll-internal',
      );

      // Advance past 2 minutes while host keeps refreshing -> guest expires and open tooltip drops the stale rate.
      vi.advanceTimersByTime(65_000);
      setLiveList(makeSnapshot(Date.now(), startMs));
      expect(screen.queryByTestId('infrastructure-map-traffic-summary')).not.toBeInTheDocument();
      expect(screen.queryByText(/40\.0 MB\/s/)).not.toBeInTheDocument();

      // Now stop all reports (complete outage) and advance 10 minutes -> stale badge tracks real elapsed age.
      const lastHostSeen = Date.now();
      vi.advanceTimersByTime(10 * 60_000 + 1_000);
      expect(screen.getByTestId('infrastructure-map-stale-samples')).toHaveTextContent(
        'Last sample 10m ago',
      );
      expect(lastHostSeen).toBeGreaterThan(startMs);
    } finally {
      vi.useRealTimers();
    }
  });

  it('expires samples at the exact 120s boundary and keeps stale-age ticking across frequent metadata updates', () => {
    vi.useFakeTimers();
    try {
      const now = Date.parse('2026-11-27T22:10:00Z');
      vi.setSystemTime(now);
      const exactlyExpired = now - 120_000;

      const makeStale = (tag: string): Resource[] => [
        resource({
          id: 'pve-boundary',
          type: 'agent',
          name: 'pve-boundary',
          platformType: 'proxmox-pve',
          status: 'online',
          lastSeen: exactlyExpired,
          tags: [tag],
        }),
        resource({
          id: 'vm-boundary',
          type: 'vm',
          name: 'payroll-internal',
          platformType: 'proxmox-pve',
          parentId: 'pve-boundary',
          status: 'running',
          lastSeen: exactlyExpired,
          network: { rxBytes: 0, txBytes: 40 * 1024 * 1024 },
        }),
      ];

      const [list, setList] = createSignal<Resource[]>(makeStale('v0'));
      resourcesMock.read = list;

      render(() => <InfrastructureMapSurface />);

      // Exactly 120,000 ms old is already expired on first render (no stuck Live pill).
      expect(screen.queryByTestId('infrastructure-map-traffic-summary')).not.toBeInTheDocument();
      expect(screen.getByTestId('infrastructure-map-stale-samples')).toHaveTextContent(
        'Last sample 2m ago',
      );

      // Metadata-only updates every 5 seconds for 8 minutes must NOT reset the 15s stale-age interval.
      for (let i = 1; i <= 96; i += 1) {
        vi.advanceTimersByTime(5_000);
        setList(makeStale(`v${i}`));
      }
      expect(screen.getByTestId('infrastructure-map-stale-samples')).toHaveTextContent(
        'Last sample 10m ago',
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('redraws at most every few seconds while the readings of a silent estate expire', () => {
    vi.useFakeTimers();
    try {
      const now = Date.now();
      // Sixty guests that all stopped reporting, last seen half a second apart.
      resourcesMock.read = () => [
        resource({ id: 'pve-silent', type: 'agent', name: 'silent', lastSeen: now }),
        ...Array.from({ length: 60 }, (_, index) =>
          resource({
            id: `vm-${index}`,
            type: 'vm',
            name: `guest-${index}`,
            parentId: 'pve-silent',
            status: 'running',
            lastSeen: now - 60_000 + index * 500,
            network: { rxBytes: 0, txBytes: 40 * 1024 * 1024 },
          }),
        ),
      ];
      const { container } = render(() => <InfrastructureMapSurface />);
      const active = () => container.querySelectorAll('.pulse-map-active').length;
      const first = active();
      expect(first).toBeGreaterThan(0);
      let redraws = 0;
      let shown = first;
      for (let elapsed = 0; elapsed < 100_000; elapsed += 250) {
        vi.advanceTimersByTime(250);
        if (active() !== shown) redraws += 1;
        shown = active();
      }
      expect(shown).toBe(0);
      expect(redraws).toBeGreaterThan(1);
      expect(redraws).toBeLessThanOrEqual(8);
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps focus on the legend docs link when hovering a tile, and preserves a keyboard-focused tile readout on stage pointer leave', () => {
    resourcesMock.value = [
      resource({
        id: 'pve-mix',
        type: 'agent',
        name: 'pve-mix',
        platformType: 'proxmox-pve',
      }),
      resource({
        id: 'vm-alpha',
        type: 'vm',
        name: 'vm-alpha',
        platformType: 'proxmox-pve',
        parentId: 'pve-mix',
        status: 'running',
      }),
      resource({
        id: 'vm-beta',
        type: 'vm',
        name: 'vm-beta',
        platformType: 'proxmox-pve',
        parentId: 'pve-mix',
        status: 'running',
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);
    const stage = screen.getByTestId('infrastructure-map-stage');
    const legend = screen.getByRole('list', { name: 'Legend' });
    const docsLink = screen.getByRole('link', { name: 'How the map works' });
    const alphaTile = tile(container, 'vm-alpha');
    const betaTile = tile(container, 'vm-beta');

    // 1. Focusing "How the map works" inside the legend must not be displaced by pointer hover on a tile.
    docsLink.focus();
    fireEvent.focusIn(docsLink);
    fireEvent.pointerOver(alphaTile);
    expect(document.activeElement).toBe(docsLink);
    expect(legend.inert).toBe(false);
    expect(screen.queryByTestId('infrastructure-map-inspector')).not.toBeInTheDocument();

    // Blur legend back to map tile.
    fireEvent.focusOut(docsLink, { relatedTarget: alphaTile });
    (alphaTile as SVGElement).focus();
    fireEvent.focusIn(alphaTile);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('vm-alpha');
    expect(alphaTile.getAttribute('aria-describedby')).toBe('infrastructure-map-inspector-content');

    // 2. Hovering another tile and then leaving the stage restores the keyboard-focused tile readout.
    fireEvent.pointerOver(betaTile);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('vm-beta');
    fireEvent.pointerLeave(stage);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('vm-alpha');
    expect(alphaTile.getAttribute('aria-describedby')).toBe('infrastructure-map-inspector-content');

    // Pressing Escape dismisses the focused tile readout, and leaving the stage afterward keeps it dismissed.
    fireEvent.keyDown(alphaTile, { key: 'Escape' });
    expect(screen.queryByTestId('infrastructure-map-inspector')).not.toBeInTheDocument();
    expect(alphaTile.getAttribute('aria-describedby')).toBeNull();
    fireEvent.pointerLeave(stage);
    expect(screen.queryByTestId('infrastructure-map-inspector')).not.toBeInTheDocument();
  });

  it('keeps an Escape-dismissed tile dismissed across inventory redraws, and keeps an offscreen focused tile hidden on stage leave', () => {
    const [list, setList] = createSignal<Resource[]>([
      resource({
        id: 'pve-redraw',
        type: 'agent',
        name: 'pve-redraw',
        platformType: 'proxmox-pve',
      }),
      resource({
        id: 'vm-keep',
        type: 'vm',
        name: 'vm-keep',
        platformType: 'proxmox-pve',
        parentId: 'pve-redraw',
        status: 'running',
      }),
      resource({
        id: 'vm-drop',
        type: 'vm',
        name: 'vm-drop',
        platformType: 'proxmox-pve',
        parentId: 'pve-redraw',
        status: 'running',
      }),
    ]);
    resourcesMock.read = list;

    const { container } = render(() => <InfrastructureMapSurface />);
    const stage = screen.getByTestId('infrastructure-map-stage');

    // 1. Focus vm-keep, dismiss with Escape, then remove unrelated vm-drop to force an SVG redraw.
    const before = tile(container, 'vm-keep') as SVGElement;
    before.focus();
    fireEvent.focusIn(before);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('vm-keep');
    fireEvent.keyDown(before, { key: 'Escape' });
    expect(screen.queryByTestId('infrastructure-map-inspector')).not.toBeInTheDocument();

    setList(list().filter((item) => item.id !== 'vm-drop'));
    const after = tile(container, 'vm-keep') as SVGElement;
    expect(after).not.toBe(before);
    expect(document.activeElement).toBe(after);
    expect(after.getAttribute('aria-describedby')).toBeNull();
    expect(screen.queryByTestId('infrastructure-map-inspector')).not.toBeInTheDocument();

    // 2. Focus vm-keep fresh, scroll it above the viewport, then leave the stage -> stays hidden.
    fireEvent.focusOut(after, { relatedTarget: null });
    after.focus();
    fireEvent.focusIn(after);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent('vm-keep');

    const rectSpy = vi
      .spyOn(after, 'getBoundingClientRect')
      .mockReturnValue(new DOMRect(0, -40, 120, 24));
    try {
      window.dispatchEvent(new Event('scroll'));
      expect(screen.queryByTestId('infrastructure-map-inspector')).not.toBeInTheDocument();
      fireEvent.pointerLeave(stage);
      expect(after.getAttribute('aria-describedby')).toBeNull();
      expect(screen.queryByTestId('infrastructure-map-inspector')).not.toBeInTheDocument();
    } finally {
      rectSpy.mockRestore();
    }

    // 3. Zoomed-in tile clipped below the map viewport container stays hidden on stage leave.
    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    const viewport = screen.getByTestId('infrastructure-map-viewport');
    const clipSpy = vi
      .spyOn(viewport, 'getBoundingClientRect')
      .mockReturnValue(new DOMRect(48, 330, 1175, 376));
    const clippedTileSpy = vi
      .spyOn(after, 'getBoundingClientRect')
      .mockReturnValue(new DOMRect(500, 750, 180, 32));
    try {
      fireEvent.pointerLeave(stage);
      expect(after.getAttribute('aria-describedby')).toBeNull();
      expect(screen.queryByTestId('infrastructure-map-inspector')).not.toBeInTheDocument();
    } finally {
      clipSpy.mockRestore();
      clippedTileSpy.mockRestore();
    }
  });

  it('shows a filter-aware stale-readings banner for partial stalls, sourceStatus staleness, and live recovery', () => {
    const now = Date.now();
    const freshTs = now - 10_000;
    const makeSnapshot = (staleActive: boolean): Resource[] => [
      resource({
        id: 'pve-fresh',
        type: 'agent',
        name: 'pve-fresh',
        platformType: 'proxmox-pve',
        status: 'online',
        lastSeen: freshTs,
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: { proxmox: { status: 'online' } },
      }),
      resource({
        id: 'vm-fresh',
        type: 'vm',
        name: 'vm-fresh',
        platformType: 'proxmox-pve',
        parentId: 'pve-fresh',
        status: 'running',
        lastSeen: freshTs,
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: { proxmox: { status: 'online' } },
      }),
      resource({
        id: 'pve-stale',
        type: 'agent',
        name: 'pve-stale',
        platformType: 'proxmox-pve',
        status: 'online',
        lastSeen: freshTs,
        sourceStatus: { proxmox: { status: staleActive ? 'stale' : 'online' } },
      }),
      resource({
        id: 'vm-stale',
        type: 'vm',
        name: 'vm-stale',
        platformType: 'proxmox-pve',
        parentId: 'pve-stale',
        status: 'running',
        lastSeen: freshTs,
        health: {
          verdict: staleActive ? 'stale' : 'ok',
          reasons: staleActive ? [{ code: 'telemetry_stale', detail: '12m' }] : [],
        },
        sourceStatus: { proxmox: { status: staleActive ? 'stale' : 'online' } },
      }),
    ];

    const [list, setList] = createSignal<Resource[]>(makeSnapshot(true));
    resourcesMock.read = list;

    render(() => <InfrastructureMapSurface />);

    // Partial stall: pve-fresh is still fresh (liveSamplesExpired is false), yet
    // both pve-stale (sourceStatus stale) and vm-stale (verdict stale) trigger the banner.
    const notice = screen.getByTestId('infrastructure-map-stale-notice');
    expect(notice).toHaveAttribute('role', 'status');
    expect(notice).toHaveTextContent('Some map readings are stale.');
    expect(notice).toHaveTextContent('2 resources in this view have stopped reporting.');

    // Narrowing search to fresh-only resources hides the banner in By host layout.
    const search = screen.getByTestId('infrastructure-map-search');
    fireEvent.input(search, { target: { value: 'vm-fresh' } });
    expect(screen.queryByTestId('infrastructure-map-stale-notice')).not.toBeInTheDocument();

    // Switching to By role layout keeps the banner hidden for fresh-only matches,
    // and shows a singular count when narrowed to one stale VM.
    fireEvent.click(screen.getByRole('button', { name: /By role/i }));
    expect(screen.queryByTestId('infrastructure-map-stale-notice')).not.toBeInTheDocument();
    fireEvent.input(search, { target: { value: 'vm-stale' } });
    expect(screen.getByTestId('infrastructure-map-stale-notice')).toHaveTextContent(
      '1 resource in this view has stopped reporting.',
    );

    // Zero-match filter hides the stale notice.
    fireEvent.input(search, { target: { value: 'does-not-exist' } });
    expect(screen.queryByTestId('infrastructure-map-stale-notice')).not.toBeInTheDocument();

    // Clearing search restores the full notice; Hide names keeps it without leaking hostnames.
    fireEvent.input(search, { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: /Hide names/i }));
    const redactedNotice = screen.getByTestId('infrastructure-map-stale-notice');
    expect(redactedNotice).toHaveTextContent('2 resources in this view have stopped reporting.');
    expect(redactedNotice).not.toHaveTextContent('pve-stale');

    // Live recovery clears the stale notice automatically.
    setList(makeSnapshot(false));
    expect(screen.queryByTestId('infrastructure-map-stale-notice')).not.toBeInTheDocument();
  });

  it('expires health on the snapshot deadline even when a rate has a later deadline', () => {
    vi.useFakeTimers();
    try {
      const now = Date.now();
      resourcesMock.value = [
        resource({
          id: 'node',
          type: 'agent',
          name: 'node',
          platformType: 'proxmox-pve',
          lastSeen: now - 119_000,
          network: { rxBytes: 400_000, txBytes: 0, rxObservedAt: now },
        }),
      ];
      const { container } = render(() => <InfrastructureMapSurface />);
      expect(screen.queryByTestId('infrastructure-map-stale-notice')).not.toBeInTheDocument();
      vi.advanceTimersByTime(1_100);
      expect(screen.getByTestId('infrastructure-map-stale-notice')).toBeVisible();
      expect(container.querySelector('[data-map-hit][aria-label^="node,"]')).toHaveAttribute(
        'aria-label',
        expect.stringContaining('Not reporting'),
      );
    } finally {
      vi.useRealTimers();
    }
  });

  it('shows a whole-estate stale warning alongside the expired sample pill and clears on fresh telemetry', () => {
    vi.useFakeTimers();
    try {
      const now = Date.parse('2026-12-02T17:50:00Z');
      vi.setSystemTime(now);

      const makeSnapshot = (ts: number): Resource[] => [
        resource({
          id: 'pve-whole',
          type: 'agent',
          name: 'pve-whole',
          platformType: 'proxmox-pve',
          status: 'online',
          health: { verdict: 'ok', reasons: [] },
          lastSeen: ts,
        }),
        resource({
          id: 'vm-whole',
          type: 'vm',
          name: 'vm-whole',
          platformType: 'proxmox-pve',
          parentId: 'pve-whole',
          status: 'running',
          health: { verdict: 'ok', reasons: [] },
          lastSeen: ts,
        }),
      ];

      const [list, setList] = createSignal<Resource[]>(makeSnapshot(now));
      resourcesMock.read = list;

      const { container } = render(() => <InfrastructureMapSurface />);
      const label = (name: string) =>
        container
          .querySelector(`[data-map-hit][aria-label^="${name},"]`)
          ?.getAttribute('aria-label');
      expect(label('vm-whole')).toContain('Running');
      vi.advanceTimersByTime(15 * 60_000 + 100);
      expect(label('pve-whole')).toContain('Not reporting');
      expect(label('vm-whole')).toContain('Not reporting');
      fireEvent.click(screen.getByRole('button', { name: 'By role' }));
      expect(label('vm-whole')).toContain('Not reporting');

      const notice = screen.getByTestId('infrastructure-map-stale-notice');
      expect(notice).toHaveTextContent('Map readings are stale.');
      expect(notice).toHaveTextContent('No fresh telemetry has arrived recently.');
      expect(screen.getByTestId('infrastructure-map-stale-samples')).toHaveTextContent(
        'Last sample 15m ago',
      );

      // Fresh telemetry clears both the warning banner and the expired sample pill.
      setList(makeSnapshot(Date.now() - 5_000));
      expect(label('vm-whole')).toContain('Running');
      expect(screen.queryByTestId('infrastructure-map-stale-notice')).not.toBeInTheDocument();
      expect(screen.queryByTestId('infrastructure-map-stale-samples')).not.toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('uses WCAG AA active attention contrast, truncates long traffic pills, dismisses attention chip, and clears map search on Escape', () => {
    const now = Date.now();
    resourcesMock.value = [
      resource({
        id: 'pve-a11y',
        type: 'agent',
        name: 'pve-a11y',
        platformType: 'proxmox-pve',
        status: 'online',
        lastSeen: now,
        agent: {
          networkInterfaces: [
            { name: 'vmbr0', addresses: ['10.10.0.10/24'], speedMbps: 10000, linkUp: true },
          ],
        },
      }),
      resource({
        id: 'vm-busy-long',
        type: 'vm',
        name: 'prod-postgres-primary-cluster-node-01',
        platformType: 'proxmox-pve',
        parentId: 'pve-a11y',
        status: 'running',
        lastSeen: now,
        network: { rxBytes: 80 * 1024 * 1024, txBytes: 12 * 1024 * 1024 },
      }),
      resource({
        id: 'vm-degraded',
        type: 'vm',
        name: 'billing-api-01',
        platformType: 'proxmox-pve',
        parentId: 'pve-a11y',
        status: 'degraded',
        lastSeen: now,
      }),
    ];

    render(() => <InfrastructureMapSurface />);

    // Traffic pill keeps max-w-full/min-w-0 and truncates inner text so phones never clip it.
    const trafficPill = screen.getByTestId('infrastructure-map-traffic-summary');
    expect(trafficPill.className).toContain('max-w-full');
    expect(trafficPill.className).toContain('min-w-0');
    expect(trafficPill.querySelector('span.truncate')).not.toBeNull();
    expect(trafficPill.querySelector('.md\\:hidden')).toHaveTextContent('Traffic');

    // Activating the attention filter uses WCAG AA amber-700 in light mode and renders a dismissible chip.
    const attentionPill = screen.getByTestId('infrastructure-map-attention-filter');
    fireEvent.click(attentionPill);
    expect(attentionPill).toHaveAttribute('aria-pressed', 'true');
    expect(attentionPill.className).toContain('bg-amber-700');
    expect(attentionPill.className).not.toContain('bg-amber-600');

    const clearAttention = screen.getByRole('button', { name: 'Clear attention filter' });
    fireEvent.click(clearAttention);
    expect(attentionPill).toHaveAttribute('aria-pressed', 'false');
    expect(screen.queryByTestId('infrastructure-map-filter-bar')).not.toBeInTheDocument();

    // Pressing Escape inside map search clears the query cleanly.
    const search = screen.getByTestId('infrastructure-map-search') as HTMLInputElement;
    expect(search).toHaveAttribute('aria-keyshortcuts', '/');
    fireEvent.input(search, { target: { value: 'billing' } });
    expect(search.value).toBe('billing');
    fireEvent.keyDown(search, { key: 'Escape' });
    expect(search.value).toBe('');
  });

  it('filters Not reporting (stale) resources in the drawer, clears drawer search on Escape without closing, and ticks backup ages live', () => {
    vi.useFakeTimers();
    try {
      const startMs = Date.parse('2026-12-07T12:00:00Z');
      vi.setSystemTime(startMs);
      const backupIso = new Date(startMs - 55 * 60_000).toISOString();

      resourcesMock.value = [
        resource({
          id: 'pve-drawer',
          type: 'agent',
          name: 'pve-drawer',
          platformType: 'proxmox-pve',
          status: 'online',
          lastSeen: startMs,
        }),
        resource({
          id: 'vm-ok',
          type: 'vm',
          name: 'web-01',
          platformType: 'proxmox-pve',
          parentId: 'pve-drawer',
          status: 'running',
          lastSeen: startMs,
          proxmox: { vmid: 101, lastBackup: backupIso },
        }),
        resource({
          id: 'vm-stale-1',
          type: 'vm',
          name: 'legacy-worker-01',
          platformType: 'proxmox-pve',
          parentId: 'pve-drawer',
          status: 'running',
          lastSeen: startMs - 20 * 60_000,
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '20m' }] },
          sourceStatus: { proxmox: { status: 'stale' } },
        }),
        resource({
          id: 'vm-stale-2',
          type: 'vm',
          name: 'legacy-worker-02',
          platformType: 'proxmox-pve',
          parentId: 'pve-drawer',
          status: 'running',
          lastSeen: startMs - 20 * 60_000,
          health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '20m' }] },
          sourceStatus: { proxmox: { status: 'stale' } },
        }),
        resource({
          id: 'vm-warn',
          type: 'vm',
          name: 'billing-01',
          platformType: 'proxmox-pve',
          parentId: 'pve-drawer',
          status: 'degraded',
          lastSeen: startMs,
        }),
      ];

      const [readings, setReadings] = createSignal(resourcesMock.value);
      resourcesMock.read = readings;
      const { container } = render(() => <InfrastructureMapSurface />);
      const inspectBadge = container.querySelector('[data-map-inspect][aria-label*="pve-drawer"]');
      expect(inspectBadge).not.toBeNull();
      fireEvent.click(inspectBadge!);

      const drawer = screen.getByTestId('infrastructure-map-drawer');
      expect(drawer).toBeInTheDocument();

      // Status filter chips account for all 4 resources including Not reporting (2).
      const statusGroup = screen.getByRole('group', { name: 'Status filter' });
      expect(statusGroup).toHaveTextContent('All4');
      expect(statusGroup).toHaveTextContent('Needs attention1');
      expect(statusGroup).toHaveTextContent('Not reporting2');
      expect(statusGroup).toHaveTextContent('Healthy1');

      // Live backup age starts at <1h ago and advances to 1h ago while the drawer stays open.
      expect(screen.getByTestId('infrastructure-map-drawer-list')).toHaveTextContent(
        'Backed up <1h ago',
      );
      vi.advanceTimersByTime(10 * 60_000);
      expect(screen.getByTestId('infrastructure-map-drawer-list')).toHaveTextContent(
        'Backed up 1h ago',
      );

      // The whole snapshot has now expired, including the previously healthy VM.
      expect(statusGroup).toHaveTextContent('Not reporting3');
      expect(statusGroup).not.toHaveTextContent('Healthy');
      const staleChip = screen.getByRole('button', { name: /Not reporting/ });
      fireEvent.click(staleChip);
      expect(staleChip).toHaveAttribute('aria-pressed', 'true');
      const staleList = screen.getByTestId('infrastructure-map-drawer-list');
      expect(staleList.querySelectorAll('li')).toHaveLength(3);
      expect(staleList).toHaveTextContent('web-01');
      expect(staleList).not.toHaveTextContent('billing-01');

      // New samples restore the healthy VM, leaving both explicitly stale workers.
      setReadings((previous) =>
        previous.map((entry) =>
          entry.lastSeen === startMs ? { ...entry, lastSeen: Date.now() } : entry,
        ),
      );
      expect(statusGroup).toHaveTextContent('Healthy1');
      expect(staleList.querySelectorAll('li')).toHaveLength(2);
      expect(staleList).toHaveTextContent('legacy-worker-01');
      expect(staleList).toHaveTextContent('legacy-worker-02');
      expect(staleList).not.toHaveTextContent('web-01');

      // Pressing Escape inside a non-empty drawer search clears the query without closing the drawer.
      const drawerSearch = screen.getByTestId(
        'infrastructure-map-drawer-search',
      ) as HTMLInputElement;
      fireEvent.input(drawerSearch, { target: { value: 'legacy-worker-01' } });
      expect(
        screen.getByTestId('infrastructure-map-drawer-list').querySelectorAll('li'),
      ).toHaveLength(1);
      fireEvent.keyDown(drawerSearch, { key: 'Escape' });
      expect(screen.getByTestId('infrastructure-map-drawer')).toBeInTheDocument();
      expect(drawerSearch.value).toBe('');
      expect(
        screen.getByTestId('infrastructure-map-drawer-list').querySelectorAll('li'),
      ).toHaveLength(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('hides desktop zoom controls on phone viewports and resets zoom when entering phone width', () => {
    resourcesMock.value = [
      resource({ id: 'pve-1', type: 'agent', name: 'pve-1', platformType: 'proxmox-pve' }),
      resource({
        id: 'ct-100',
        type: 'system-container',
        name: 'jellyfin',
        platformType: 'proxmox-pve',
        parentId: 'pve-1',
      }),
    ];

    render(() => <InfrastructureMapSurface />);

    const zoomGroup = screen.getByRole('group', { name: 'Map zoom' });
    expect(zoomGroup).toHaveClass('hidden', 'md:inline-flex');

    const zoomReset = screen.getByTestId('infrastructure-map-zoom-reset');
    fireEvent.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(zoomReset).toHaveTextContent('125%');

    const prevWidth = window.innerWidth;
    try {
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: 390 });
      window.dispatchEvent(new Event('resize'));
      expect(zoomReset).toHaveTextContent('100%');
    } finally {
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: prevWidth });
      window.dispatchEvent(new Event('resize'));
    }
  });

  it('keeps a spare interface in host details without claiming an incident', async () => {
    resourcesMock.value = [
      resource({
        id: 'agent:spare',
        type: 'agent',
        name: 'Lab',
        platformType: 'agent',
        health: { verdict: 'ok', reasons: [] },
        agent: { networkInterfaces: [{ name: 'eno2', linkUp: false }] },
      }),
    ];
    const { container } = render(() => <InfrastructureMapSurface />);
    expect(screen.queryByTestId('infrastructure-map-attention-filter')).toBeNull();
    fireEvent.click(container.querySelector('[data-map-hit][aria-label^="Lab,"]')!);
    const drawer = await screen.findByTestId('infrastructure-map-drawer');
    expect(screen.queryByTestId('infrastructure-map-drawer-host-warnings')).toBeNull();
    expect(drawer).toHaveTextContent('1 network interface down');
    expect(drawer).not.toHaveTextContent('needs attention');
    expect(drawer.querySelector('a[href="/alerts"]')).toBeNull();
  });

  it('surfaces Unraid identity, runtime sections, warning pill, hover explanation, and host warning drawer on click', async () => {
    resourcesMock.value = [
      resource({
        id: 'agent:tower',
        type: 'agent',
        name: 'Tower',
        platformType: 'docker',
        sources: ['agent', 'docker'],
        status: 'warning',
        health: { verdict: 'attention', reasons: [{ code: 'degraded' }] },
        agent: {
          hostProfile: 'unraid',
          hostname: 'Tower',
          osName: 'Unraid',
          osVersion: '7.0.1',
          storageRiskSummary: 'Tower Array usage at 82% (above 80% warning)',
        },
        docker: { dockerVersion: '27.3.1' },
      }),
      resource({
        id: 'storage:tower-array',
        type: 'storage',
        name: 'Tower Array',
        parentId: 'agent:tower',
        status: 'warning',
        disk: {
          current: 82,
          total: 30_000_000_000_000,
          used: 24_600_000_000_000,
          free: 5_400_000_000_000,
        },
      }),
      resource({
        id: 'docker:tower/plex',
        type: 'app-container',
        name: 'plex',
        platformType: 'docker',
        parentId: 'agent:tower',
        status: 'running',
        docker: { image: 'lscr.io/linuxserver/plex:latest' },
      }),
      resource({
        id: 'vm:tower/ubuntu',
        type: 'vm',
        name: 'ubuntu-vm',
        platformType: 'agent',
        parentName: 'Tower',
        status: 'online',
        virtualMachine: { hypervisor: 'libvirt', runtimeState: 'running', vcpus: 4 },
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);

    // Host header displays Unraid badge and warning pill; body distinguishes VMS and DOCKER.
    const svgText =
      container.querySelector('svg[aria-label="Infrastructure map"]')?.textContent ?? '';
    expect(svgText).toContain('Tower');
    expect(svgText).toContain('Unraid');
    expect(svgText).toContain('DISK 82%');
    expect(svgText).toContain('VMS');
    expect(svgText).toContain('DOCKER');

    // Hovering Tower explains why it needs attention in the bottom inspector bar.
    const towerHit = container.querySelector(
      '[data-map-hit][aria-label^="Tower,"]',
    ) as HTMLElement | null;
    expect(towerHit).not.toBeNull();
    fireEvent.pointerOver(towerHit!, { pointerType: 'mouse' });
    const inspector = await screen.findByTestId('infrastructure-map-inspector');
    expect(inspector).toHaveTextContent('Tower Array usage at 82%');
    expect(inspector).toHaveTextContent('Click to inspect warnings');

    // Clicking Tower opens the docked host drawer with explicit warning details and direct links.
    fireEvent.click(towerHit!);
    const drawer = await screen.findByTestId('infrastructure-map-drawer');
    expect(drawer).toHaveTextContent('Unraid');
    const warningsBox = await screen.findByTestId('infrastructure-map-drawer-host-warnings');
    expect(warningsBox).toHaveTextContent('Tower Array usage at 82%');
    expect(warningsBox).not.toHaveTextContent('View alerts');
    expect(screen.getByTestId('infrastructure-map-drawer-list')).toHaveTextContent('ubuntu-vm');
    expect(screen.getByTestId('infrastructure-map-drawer-list')).toHaveTextContent('plex');

    // Host drawer includes local storage pools with usage percentage and routes pool link to host page.
    const poolsBox = await screen.findByTestId('infrastructure-map-drawer-host-pools');
    expect(poolsBox).toHaveTextContent('Tower Array');
    expect(poolsBox).toHaveTextContent('82%');
    const poolLink = poolsBox.querySelector('a');
    expect(poolLink?.getAttribute('href')).toBe('/standalone/machines?q=Tower');
  });

  it('suppresses hrefs under Hide names, handles 0-workload host drawers, and explains high pool usage and WAYS IN host identity', async () => {
    resourcesMock.value = [
      resource({
        id: 'agent:mac',
        type: 'agent',
        name: 'RICHARD-MAC-MINI.local',
        platformType: 'agent',
        agent: { platform: 'darwin', osName: 'darwin', osVersion: '15.2' },
      }),
      resource({
        id: 'agent:tower',
        type: 'agent',
        name: 'Tower',
        platformType: 'docker',
        sources: ['agent', 'docker'],
        agent: { hostProfile: 'unraid', osName: 'Unraid', osVersion: '7.0.1' },
      }),
      resource({
        id: 'docker:tower/traefik',
        type: 'app-container',
        name: 'traefik',
        platformType: 'docker',
        parentId: 'agent:tower',
        status: 'running',
        docker: { image: 'traefik:v3.1' },
      }),
      resource({
        id: 'storage:tower-array',
        type: 'storage',
        name: 'Tower Array',
        parentId: 'agent:tower',
        status: 'online',
        disk: {
          current: 84,
          total: 30_000_000_000_000,
          used: 25_200_000_000_000,
          free: 4_800_000_000_000,
        },
      }),
    ];

    const { container } = render(() => <InfrastructureMapSurface />);

    // Hovering a WAYS IN proxy tile reveals which host it runs on.
    const traefikHit = container.querySelector(
      '[data-map-hit][aria-label^="traefik,"]',
    ) as HTMLElement | null;
    expect(traefikHit).not.toBeNull();
    fireEvent.pointerOver(traefikHit!, { pointerType: 'mouse' });
    expect(await screen.findByTestId('infrastructure-map-inspector')).toHaveTextContent('On Tower');

    // Hovering a high-usage pool with healthy status still explains its 84% storage warning bar.
    const poolHit = container.querySelector(
      '[data-map-hit][aria-label^="Tower Array,"]',
    ) as HTMLElement | null;
    expect(poolHit).not.toBeNull();
    fireEvent.pointerOver(poolHit!, { pointerType: 'mouse' });
    expect(await screen.findByTestId('infrastructure-map-inspector')).toHaveTextContent(
      'Storage 84% full',
    );

    // Clicking a 0-workload host shows an honest empty-workload message instead of "No matching resources".
    const macHit = container.querySelector(
      '[data-map-hit][aria-label^="RICHARD-MAC-MINI.local,"]',
    ) as HTMLElement | null;
    expect(macHit).not.toBeNull();
    fireEvent.click(macHit!);
    const drawer = await screen.findByTestId('infrastructure-map-drawer');
    expect(drawer).toHaveTextContent('No workloads reported on this host.');
    fireEvent.keyDown(document, { key: 'Escape' });

    // Enabling Hide names removes hrefs from all map tiles and obfuscates data-map-tile IDs.
    expect(container.querySelectorAll('svg a[href]').length).toBeGreaterThan(0);
    expect(container.querySelector('[data-map-tile="agent:tower"]')).not.toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    expect(container.querySelectorAll('svg a[href]').length).toBe(0);
    expect(container.querySelector('[data-map-tile="agent:tower"]')).toBeNull();
    expect(container.querySelector('[data-map-tile="docker:tower/traefik"]')).toBeNull();
    const tileTokens = [...container.querySelectorAll('[data-map-tile]')].map((el) =>
      el.getAttribute('data-map-tile'),
    );
    expect(tileTokens.length).toBeGreaterThan(0);
    expect(tileTokens.every((token) => token?.startsWith('tile-'))).toBe(true);
  });

  it('clears drawer search on Hide names, resets stale drawer health filters, and supports keyboard inspect targets', async () => {
    const [resources, setResources] = createSignal<Resource[]>([
      resource({
        id: 'agent:tower',
        type: 'agent',
        name: 'Tower',
        platformType: 'docker',
        sources: ['agent', 'docker'],
        agent: {
          hostProfile: 'unraid',
          osName: 'Unraid',
          networkInterfaces: [{ name: 'eth0', addresses: ['192.168.10.20/24'] }],
        },
      }),
      resource({
        id: 'docker:tower/radarr',
        type: 'app-container',
        name: 'radarr',
        platformType: 'docker',
        parentId: 'agent:tower',
        status: 'degraded',
        health: { verdict: 'attention', reasons: [{ code: 'unhealthy' }] },
        docker: { image: 'lscr.io/linuxserver/radarr:latest' },
      }),
      resource({
        id: 'docker:tower/sonarr',
        type: 'app-container',
        name: 'sonarr',
        platformType: 'docker',
        parentId: 'agent:tower',
        status: 'running',
        docker: { image: 'lscr.io/linuxserver/sonarr:latest' },
      }),
    ]);
    resourcesMock.read = resources;

    const { container } = render(() => <InfrastructureMapSurface />);

    // Keyboard Enter on a [data-map-inspect] network pill opens the drawer.
    const networkInspect = container.querySelector(
      '[data-map-inspect][aria-label^="Inspect network "]',
    ) as SVGElement | null;
    expect(networkInspect).not.toBeNull();
    expect(networkInspect?.getAttribute('tabindex')).toBe('-1');
    const first = container.querySelector<SVGElement>('[data-map-hit][tabindex="0"]')!;
    first.focus();
    fireEvent.keyDown(first, { key: 'ArrowUp' });
    const headers = [...container.querySelectorAll<SVGElement>('[data-map-inspect]')];
    for (const header of headers) {
      expect(header).toHaveFocus();
      expect(header).toHaveAttribute('tabindex', '0');
      expect(first).toHaveAttribute('tabindex', '-1');
      fireEvent.keyDown(header, { key: 'ArrowRight' });
    }
    expect(headers[0]).toHaveFocus();
    fireEvent.keyDown(headers[0], { key: 'ArrowLeft' });
    expect(headers.at(-1)).toHaveFocus();
    fireEvent.keyDown(headers.at(-1)!, { key: 'ArrowDown' });
    expect(first).toHaveFocus();
    expect(first).toHaveAttribute('tabindex', '0');
    networkInspect!.focus();
    fireEvent.keyDown(networkInspect!, { key: 'Enter' });
    expect(await screen.findByTestId('infrastructure-map-drawer')).toBeInTheDocument();
    fireEvent.keyDown(document, { key: 'Escape' });

    // Open Tower host drawer, filter to "Needs attention", then heal radarr live:
    // the stale "Needs attention" filter resets automatically to "All" instead of showing an empty list.
    const towerHit = container.querySelector(
      '[data-map-hit][aria-label^="Tower,"]',
    ) as HTMLElement | null;
    expect(towerHit).not.toBeNull();
    fireEvent.click(towerHit!);
    const drawer = await screen.findByTestId('infrastructure-map-drawer');
    const attentionBtn = Array.from(drawer.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('Needs attention'),
    );
    expect(attentionBtn).toBeTruthy();
    fireEvent.click(attentionBtn!);
    expect(drawer).toHaveTextContent('radarr');
    expect(drawer).not.toHaveTextContent('sonarr');

    // Type a hostname/service in the drawer search box, then toggle Hide names: drawer search clears.
    const drawerSearch = drawer.querySelector(
      'input[inputmode="search"]',
    ) as HTMLInputElement | null;
    expect(drawerSearch).not.toBeNull();
    fireEvent.input(drawerSearch!, { target: { value: 'radarr' } });
    expect(drawerSearch!.value).toBe('radarr');

    // Live-heal radarr while drawer is open with attention filter selected.
    setResources((prev) =>
      prev.map((item) =>
        item.id === 'docker:tower/radarr'
          ? { ...item, status: 'running', health: { verdict: 'ok', reasons: [] } }
          : item,
      ),
    );
    await Promise.resolve();
    expect(drawer).toHaveTextContent('radarr');
    // Clear search and verify sonarr is visible because attention filter auto-reset to All.
    fireEvent.input(drawerSearch!, { target: { value: '' } });
    expect(drawer).toHaveTextContent('sonarr');

    // Toggle Hide names while drawer search has text: query clears immediately.
    fireEvent.input(drawerSearch!, { target: { value: 'secret-host' } });
    expect(drawerSearch!.value).toBe('secret-host');
    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    expect(drawerSearch!.value).toBe('');
  });

  it('suppresses navigation links and View alerts in kioskMode and Hide names, and keeps cluster search matches visible', async () => {
    resourcesMock.value = [
      resource({
        id: 'pve:delly',
        type: 'agent',
        name: 'delly',
        platformType: 'proxmox-pve',
        clusterId: 'HOMELAB',
        status: 'warning',
        health: { verdict: 'attention', reasons: [{ code: 'degraded' }] },
        proxmox: { clusterName: 'HOMELAB', isClusterMember: true },
      }),
      resource({
        id: 'pve:delly2',
        type: 'agent',
        name: 'delly2',
        platformType: 'proxmox-pve',
        clusterId: 'HOMELAB',
        status: 'online',
        proxmox: { clusterName: 'HOMELAB', isClusterMember: true },
      }),
    ];

    // Searching a cluster name in By host shows matches instead of "No matching resources".
    const { container, unmount } = render(() => <InfrastructureMapSurface />);
    const searchInput = screen.getByTestId('infrastructure-map-search') as HTMLInputElement;
    fireEvent.input(searchInput, { target: { value: 'HOMELAB' } });
    expect(screen.queryByText('No matching resources')).toBeNull();
    expect(container.querySelector('svg[aria-label="Infrastructure map"]')).not.toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));

    // Open delly host drawer under Hide names -> View alerts link is hidden.
    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    const proxmoxHit = container.querySelector(
      '[data-map-hit][aria-label^="Proxmox 1,"]',
    ) as HTMLElement | null;
    expect(proxmoxHit).not.toBeNull();
    fireEvent.click(proxmoxHit!);
    const hiddenDrawer = await screen.findByTestId('infrastructure-map-drawer');
    expect(hiddenDrawer.querySelector('a[href="/alerts"]')).toBeNull();
    unmount();

    // In kioskMode, SVG links, drawer View alerts, and footer How the map works are all hidden.
    kiosk.on = true;
    try {
      const kioskView = render(() => <InfrastructureMapSurface />);
      expect(kioskView.container.querySelectorAll('svg a[href]').length).toBe(0);
      expect(kioskView.container.querySelector('a[href*="/docs/"]')).toBeNull();
      const dellyHit = kioskView.container.querySelector(
        '[data-map-hit][aria-label^="delly,"]',
      ) as HTMLElement | null;
      expect(dellyHit).not.toBeNull();
      fireEvent.click(dellyHit!);
      const kioskDrawer = await screen.findByTestId('infrastructure-map-drawer');
      expect(kioskDrawer.querySelector('a[href="/alerts"]')).toBeNull();
      expect(kioskDrawer.querySelector('a[href]')).toBeNull();
      kioskView.unmount();
    } finally {
      kiosk.on = false;
    }
  });

  it('distinguishes collection errors from quiet staleness in the map banner, host header, drawer, Critical & warning filter, Hide names, and live recovery', async () => {
    const now = Date.now();
    const freshTs = now - 10_000;
    const makeSnapshot = (mode: 'mixed' | 'error-only' | 'healthy'): Resource[] => [
      resource({
        id: 'pve-ok',
        type: 'agent',
        name: 'pve-ok',
        platformType: 'proxmox-pve',
        status: 'online',
        lastSeen: freshTs,
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: { proxmox: { status: 'online' } },
      }),
      resource({
        id: 'vm-ok',
        type: 'vm',
        name: 'vm-ok',
        platformType: 'proxmox-pve',
        parentId: 'pve-ok',
        status: 'running',
        lastSeen: freshTs,
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: { proxmox: { status: 'online' } },
      }),
      resource({
        id: 'pve-err',
        type: 'agent',
        name: 'pve-err',
        platformType: 'proxmox-pve',
        status: 'online',
        lastSeen: freshTs,
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: {
          proxmox:
            mode === 'healthy'
              ? { status: 'online' }
              : {
                  status: 'error',
                  error: 'dial tcp 10.20.30.40:8006: 401 Unauthorized',
                },
        },
      }),
      resource({
        id: 'vm-err',
        type: 'vm',
        name: 'vm-err',
        platformType: 'proxmox-pve',
        parentId: 'pve-err',
        status: 'running',
        lastSeen: freshTs,
        health: { verdict: 'ok', reasons: [] },
        sourceStatus: {
          proxmox:
            mode === 'healthy'
              ? { status: 'online' }
              : { status: 'error', error: 'PVE poll failed on 10.20.30.40' },
        },
      }),
      resource({
        id: 'pve-stale',
        type: 'agent',
        name: 'pve-stale',
        platformType: 'proxmox-pve',
        status: 'online',
        lastSeen: freshTs,
        sourceStatus: {
          proxmox: { status: mode === 'mixed' ? 'stale' : 'online' },
        },
      }),
    ];

    const [list, setList] = createSignal<Resource[]>(makeSnapshot('mixed'));
    resourcesMock.read = list;

    const { container } = render(() => <InfrastructureMapSurface />);

    // Mixed view: banner names both collection errors and quiet staleness separately.
    const mixedNotice = screen.getByTestId('infrastructure-map-stale-notice');
    expect(mixedNotice).toHaveTextContent(
      'Some map collections failed and other readings are stale.',
    );
    expect(mixedNotice).toHaveTextContent(
      '2 resources in this view reported collection errors and 1 has stopped reporting.',
    );

    // Host header renders the POLL ERR attention pill instead of false green.
    expect(container.querySelector('svg[aria-label="Infrastructure map"]')?.textContent).toContain(
      'POLL ERR',
    );

    // Attention filter keeps collection-error resources visible and hides quiet stale/healthy ones.
    const attentionToggle = screen.getByRole('button', { name: /2 need attention/i });
    fireEvent.click(attentionToggle);
    const filteredNotice = screen.getByTestId('infrastructure-map-stale-notice');
    expect(filteredNotice).toHaveTextContent('Some map collections failed.');
    expect(filteredNotice).toHaveTextContent(
      '2 resources in this view reported collection errors.',
    );

    // Opening the failed host drawer shows Collection error heading, failure detail, and tile badge.
    const errHostHit = container.querySelector(
      '[data-map-hit][aria-label^="pve-err,"]',
    ) as HTMLElement | null;
    expect(errHostHit).not.toBeNull();
    fireEvent.click(errHostHit!);
    const warningsBox = await screen.findByTestId('infrastructure-map-drawer-host-warnings');
    expect(warningsBox).toHaveTextContent('Collection error');
    expect(warningsBox).toHaveTextContent('Proxmox VE collection error');
    expect(warningsBox).toHaveTextContent('401 Unauthorized');
    const drawerList = screen.getByTestId('infrastructure-map-drawer-list');
    expect(drawerList).toHaveTextContent('vm-err');
    expect(drawerList).toHaveTextContent('Collection error');

    // Hide names redacts raw IP/error strings in the drawer and keeps banner count without hostnames.
    fireEvent.click(screen.getByRole('button', { name: /Hide names/i }));
    expect(screen.getByTestId('infrastructure-map-stale-notice')).not.toHaveTextContent('pve-err');
    expect(screen.getByTestId('infrastructure-map-drawer-host-warnings')).not.toHaveTextContent(
      '10.20.30.40',
    );
    expect(screen.getByTestId('infrastructure-map-drawer-host-warnings')).toHaveTextContent(
      'Collection error',
    );

    // Live recovery clears collection-error notice automatically.
    fireEvent.click(screen.getByRole('button', { name: /Clear filters/i }));
    setList(makeSnapshot('healthy'));
    expect(screen.queryByTestId('infrastructure-map-stale-notice')).not.toBeInTheDocument();
  });

  it('anchors map freshness, live traffic expiry, and backup ages to synced server time under skewed browser clocks', () => {
    const serverMs = Date.parse('2026-12-14T18:49:12.000Z');
    const skewedFastMs = serverMs + 3_600_000;
    vi.useFakeTimers({ now: skewedFastMs });

    try {
      const makeEstate = (lastSeenMs: number): Resource[] => [
        resource({
          id: 'pve-clock',
          type: 'agent',
          name: 'pve-clock',
          platformType: 'proxmox-pve',
          status: 'online',
          lastSeen: lastSeenMs,
          health: { verdict: 'ok', reasons: [] },
          sourceStatus: { proxmox: { status: 'online' } },
        }),
        resource({
          id: 'vm-clock',
          type: 'vm',
          name: 'web-gateway',
          platformType: 'proxmox-pve',
          parentId: 'pve-clock',
          status: 'running',
          lastSeen: lastSeenMs,
          health: { verdict: 'ok', reasons: [] },
          sourceStatus: { proxmox: { status: 'online' } },
          network: { rxBytes: 42_000_000, txBytes: 18_000_000, observedAt: lastSeenMs },
        }),
      ];

      const [list, setList] = createSignal<Resource[]>(makeEstate(serverMs - 15_000));
      resourcesMock.read = list;

      render(() => <InfrastructureMapSurface />);

      // Before syncing server time, the +1h skewed browser falsely flags the live estate stale
      // and reports "Last sample 1h ago".
      expect(screen.getByTestId('infrastructure-map-stale-notice')).toHaveTextContent(
        'Map readings are stale.',
      );
      expect(screen.getByText(/Last sample 1h ago/i)).toBeInTheDocument();

      // Syncing from a live HTTP Date header clears the false stale banner immediately
      // and restores live traffic indicators.
      observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
        requestStartedAtMs: skewedFastMs - 20,
        responseReceivedAtMs: skewedFastMs,
      });
      expect(screen.queryByTestId('infrastructure-map-stale-notice')).not.toBeInTheDocument();
      expect(screen.queryByText(/Last sample 1h ago/i)).not.toBeInTheDocument();
      expect(buildInfrastructureMapModel(list()).liveSamplesExpired).toBeFalsy();
      expect(formatBackupAge(new Date(serverMs - 20 * 60_000).toISOString())).toBe(
        'Backed up <1h ago',
      );

      // Under a -1h slow browser clock, syncing truthfully restores the stale banner and 25m sample age.
      cleanup();
      resetServerClockOffset();
      const skewedSlowMs = serverMs - 3_600_000;
      vi.setSystemTime(skewedSlowMs);
      setList(makeEstate(serverMs - 25 * 60_000));
      render(() => <InfrastructureMapSurface />);
      expect(screen.queryByTestId('infrastructure-map-stale-notice')).not.toBeInTheDocument();

      observeServerDateHeader('Mon, 14 Dec 2026 18:49:12 GMT', {
        requestStartedAtMs: skewedSlowMs - 20,
        responseReceivedAtMs: skewedSlowMs,
      });
      expect(screen.getByTestId('infrastructure-map-stale-notice')).toHaveTextContent(
        'Map readings are stale.',
      );
      expect(screen.getByText(/Last sample 25m ago/i)).toBeInTheDocument();
      expect(buildInfrastructureMapModel(list()).liveSamplesExpired).toBe(true);
    } finally {
      resetServerClockOffset();
      vi.useRealTimers();
    }
  });
});

describe('Patrol on the map', () => {
  const looked = (
    id: string,
    state: patrolApi.PatrolRoundResource['state'],
    summary = '',
  ): patrolApi.PatrolRoundResource => ({
    resource_id: id,
    name: id,
    type: id.startsWith('local-') ? 'storage' : 'vm',
    state,
    issues: summary ? [{ id: 'space', state: 'attention', summary }] : [],
  });
  const load = async (
    resources: patrolApi.PatrolRoundResource[],
    completedAt = '2026-12-24T10:05:00Z',
  ) => {
    vi.mocked(patrolApi.getPatrolRounds).mockResolvedValue({
      enabled: true,
      completed_at: completedAt,
      total: resources.length,
      attention: resources.filter((item) => item.state === 'attention').length,
      resources,
      checks: [],
    });
    await patrolRoundsStore.refresh();
  };
  beforeEach(async () => {
    localStorage.clear();
    resourcesMock.read = undefined;
    resourcesMock.value = lab();
    aiAvailabilityStore.setEnabled(true);
    const rounds = vi.spyOn(patrolApi, 'getPatrolRounds');
    const watches = vi.spyOn(patrolApi, 'getPatrolObjectives').mockResolvedValue([]);
    onTestFinished(() => {
      rounds.mockRestore();
      watches.mockRestore();
    });
    await load([], '2026-12-24T10:00:00Z');
  });
  afterEach(() => {
    cleanup();
    kiosk.on = false;
    syncSessionPresentationPolicy(null);
    patrolRoundsStore.clear();
    aiAvailabilityStore.clear();
  });

  const show = (lead = false) =>
    render(() => (
      <MemoryRouter>
        <Route
          path="*"
          component={() => (
            <InfrastructureMapSurface lead={lead ? () => <p>Summary</p> : undefined} />
          )}
        />
      </MemoryRouter>
    ));

  const warning = () => looked('vm-lan', 'attention', 'Check the disk on payroll-internal.');

  const patrolKey = () =>
    within(screen.getByRole('list', { name: 'Legend' })).queryByText('Patrol finding');

  it('keeps quiet rounds in the label and reacts to visible warnings without a sweep', async () => {
    const { container } = show();
    const tile = container.querySelector('[aria-label^="payroll-internal,"]')!;
    const quiet = () => {
      expect(patrolKey()).toBeNull();
      expect(
        container.querySelector('[data-map-patrol], [data-patrol-sweep], [data-map-patrol-look]'),
      ).toBeNull();
      expect(screen.queryByTestId('infrastructure-map-patrol')).toBeNull();
    };
    await load([looked('vm-lan', 'ok')]);
    quiet();
    expect(tile.getAttribute('aria-label')).toContain('found nothing wrong');
    await load([looked('elsewhere', 'attention', 'Another disk.')]);
    quiet();
    await load([warning()]);
    expect(tile.getAttribute('aria-label')).toContain(
      'Patrol: Check the disk on payroll-internal.',
    );
    expect(container.querySelectorAll('[data-map-patrol="attention"] path')).toHaveLength(1);
    const badge = container.querySelector('[data-map-patrol]')!;
    const key = patrolKey()!;
    for (const shape of ['rect', 'path']) {
      expect(key.querySelector(shape)?.isEqualNode(badge.querySelector(shape))).toBe(true);
    }
    const link = screen.getByRole('link', { name: 'Open Patrol' });
    expect(link).toHaveAttribute('href', '/patrol');
    expect(link.querySelector('svg')).toBeNull();
    const accepted = warning();
    accepted.issues![0].accepted = true;
    await load([accepted]);
    quiet();
    expect(tile.getAttribute('aria-label')).not.toContain('Check the disk');
  });

  it('keeps warnings out of exports and hides private details and links with names', async () => {
    await load([warning()]);
    const { container } = show();
    vi.mocked(downloadMapImage).mockClear().mockResolvedValue('png');
    saveImage();
    const [model, options] = vi.mocked(downloadMapImage).mock.calls[0];
    expect(buildMapExportSvg(model, options).svg).not.toMatch(/patrol|Check the disk/i);
    fireEvent.click(screen.getByRole('button', { name: 'Hide names' }));
    expect(screen.queryByTestId('infrastructure-map-patrol')).toBeNull();
    expect(container.querySelector('[data-map-patrol="attention"]')).not.toBeNull();
    expect(patrolKey()).toBeInTheDocument();
    const tile = container.querySelector('[aria-label*="Patrol needs attention"]')!;
    expect(tile).not.toHaveAttribute('href');
    fireEvent.pointerOver(tile);
    expect(screen.getByTestId('infrastructure-map-inspector')).toHaveTextContent(
      'Patrol needs attention',
    );
    expect(container.innerHTML).not.toMatch(/payroll-internal|vm-lan|Check the disk/);
  });

  it.each(['kiosk', 'restricted', 'read-only', 'Summary'])(
    'keeps the warning without a Patrol shortcut in %s mode',
    async (mode) => {
      kiosk.on = mode === 'kiosk';
      if (mode === 'restricted')
        syncSessionPresentationPolicy({ tokenScopes: ['monitoring:read'] });
      if (mode === 'read-only') {
        syncSessionPresentationPolicy({
          presentationPolicy: {
            readOnly: true,
            demoMode: false,
            hideCommercial: false,
            hideUpgrade: true,
          },
        });
      }
      await load([warning()]);
      const { container } = show(mode === 'Summary');
      expect(container.querySelectorAll('[data-map-patrol="attention"]')).toHaveLength(1);
      expect(patrolKey()).toBeInTheDocument();
      expect(screen.queryByTestId('infrastructure-map-patrol')).toBeNull();
    },
  );

  const sharedCephStorage = () => [
    resource({
      id: 'pve-1',
      type: 'agent',
      name: 'pve-1',
      platformType: 'proxmox-pve',
      clusterId: 'lab',
      proxmox: { instance: 'lab', clusterName: 'lab', isClusterMember: true },
    }),
    resource({
      id: 'ceph-raw',
      type: 'storage',
      name: 'ceph-rbd',
      platformType: 'proxmox-pve',
      clusterId: 'lab',
      status: 'online',
      storage: { type: 'ceph', shared: true },
      proxmox: { instance: 'lab' },
      disk: { current: 91, total: 100_000_000_000, used: 91_000_000_000 },
    }),
    resource({
      id: 'ceph-pve',
      type: 'storage',
      name: 'ceph-rbd',
      platformType: 'proxmox-pve',
      clusterId: 'lab',
      status: 'online',
      storage: { type: 'rbd', shared: true },
      proxmox: { instance: 'lab' },
      disk: { current: 91, total: 100_000_000_000, used: 91_000_000_000 },
    }),
  ];

  const sharedStorageTile = () => {
    resourcesMock.value = sharedCephStorage();
    const { container } = show();
    fireEvent.click(screen.getByRole('button', { name: 'By role' }));
    const tiles = container.querySelectorAll('[aria-label^="ceph-rbd,"]');
    expect(tiles).toHaveLength(1);
    return tiles[0];
  };

  it('updates a grouped warning and opens the affected member from the tile and inspector', async () => {
    const tile = sharedStorageTile();
    expect(tile.getAttribute('href')).toContain('ceph-pve');
    fireEvent.pointerOver(tile);
    fireEvent.click(screen.getByRole('button', { name: 'Pin details' }));
    const details = screen.getByTestId('infrastructure-map-inspector');
    const open = () => within(details).getByRole('link', { name: 'Open' }).getAttribute('href');
    await load([
      looked('ceph-pve', 'ok'),
      looked('ceph-raw', 'attention', 'The disk is 91% full.'),
    ]);
    expect(tile.getAttribute('aria-label')).toContain('Patrol: The disk is 91% full.');
    expect(tile.getAttribute('aria-label')).not.toContain('found nothing wrong');
    expect(document.querySelectorAll('[data-map-patrol]')).toHaveLength(1);
    expect(tile.getAttribute('href')).toContain('ceph-raw');
    expect(open()).toBe(tile.getAttribute('href'));
    expect(details).toHaveTextContent('The disk is 91% full.');
    await load([looked('ceph-pve', 'ok'), looked('ceph-raw', 'ok')]);
    expect(document.querySelector('[data-map-patrol]')).toBeNull();
    expect(tile.getAttribute('href')).toContain('ceph-pve');
    expect(open()).toBe(tile.getAttribute('href'));
    expect(details).not.toHaveTextContent('The disk is 91% full.');
  });

  it('does not call them well while Patrol could not check one', async () => {
    await load([looked('ceph-pve', 'ok'), looked('ceph-raw', 'unknown')]);
    const tile = sharedStorageTile();
    expect(tile.getAttribute('aria-label')).not.toContain('Patrol');
    await load([looked('ceph-pve', 'ok'), looked('ceph-raw', 'ok')]);
    expect(tile.getAttribute('aria-label')).toContain('found nothing wrong');
  });

  it('keeps same-named host-local storage pools as separate navigable tiles in By role (#7656)', () => {
    resourcesMock.value = [
      resource({ id: 'pve-1', type: 'agent', name: 'pve-1', platformType: 'proxmox-pve' }),
      resource({ id: 'pve-2', type: 'agent', name: 'pve-2', platformType: 'proxmox-pve' }),
      resource({
        id: 'local-1',
        type: 'storage',
        name: 'local-zfs',
        platformType: 'proxmox-pve',
        parentId: 'pve-1',
        status: 'online',
        disk: { current: 23, total: 100_000_000_000, used: 23_000_000_000 },
      }),
      resource({
        id: 'local-2',
        type: 'storage',
        name: 'local-zfs',
        platformType: 'proxmox-pve',
        parentId: 'pve-2',
        status: 'degraded',
        disk: { current: 96, total: 100_000_000_000, used: 96_000_000_000 },
      }),
    ];
    const { container } = show();
    fireEvent.click(screen.getByRole('button', { name: 'By role' }));
    const tiles = Array.from(container.querySelectorAll('[aria-label^="local-zfs,"]'));
    expect(tiles).toHaveLength(2);
    expect(tiles.map((el) => el.getAttribute('href'))).toEqual([
      expect.stringContaining('local-1'),
      expect.stringContaining('local-2'),
    ]);
    expect(tiles[0].getAttribute('aria-label')).toContain('pve-1');
    expect(tiles[0].getAttribute('aria-label')).toContain('23%');
    expect(tiles[1].getAttribute('aria-label')).toContain('pve-2');
    expect(tiles[1].getAttribute('aria-label')).toContain('Needs attention');
    fireEvent.pointerOver(tiles[1]);
    fireEvent.click(screen.getByRole('button', { name: 'Pin details' }));
    const details = screen.getByTestId('infrastructure-map-inspector');
    expect(details).toHaveTextContent('96%');
    expect(within(details).getByRole('link', { name: 'Open' }).getAttribute('href')).toContain(
      'local-2',
    );
  });
});
