import { fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { describe, expect, it, vi } from 'vitest';
import { createSignal, type Component } from 'solid-js';
import { createStableTabList, utilityNavTabEquals } from '@/components/shared/stableNavTabs';
import {
  MobileNavBar,
  type MobileNavBarPrimaryTab,
  type MobileNavBarUtilityTab,
} from '@/components/shared/MobileNavBar';

const TextIcon: Component<{ class?: string }> = (props) => <span class={props.class}>Icon</span>;
const PatrolIcon: Component<{ class?: string }> = (props) => (
  <svg aria-label="Pulse Patrol" class={props.class} viewBox="0 0 24 24">
    <title>Pulse Patrol</title>
    <circle cx="12" cy="12" r="8" />
  </svg>
);

function makePrimary(
  id: string,
  label: string,
  overrides: Partial<MobileNavBarPrimaryTab> = {},
): MobileNavBarPrimaryTab {
  return {
    id,
    label,
    route: `/${id}/overview`,
    settingsRoute: '/settings/infrastructure',
    tooltip: label,
    enabled: true,
    live: true,
    icon: TextIcon,
    alwaysShow: true,
    ...overrides,
  };
}

function makeUtility(
  id: MobileNavBarUtilityTab['id'],
  label: string,
  overrides: Partial<MobileNavBarUtilityTab> = {},
): MobileNavBarUtilityTab {
  return {
    id,
    label,
    route: id === 'ai' ? '/patrol' : `/${id}`,
    tooltip: label,
    badge: null,
    count: undefined,
    breakdown: undefined,
    icon: id === 'ai' ? PatrolIcon : TextIcon,
    ...overrides,
  };
}

describe('MobileNavBar', () => {
  it('keeps the phone bottom nav above the safe area and hidden from the desktop breakpoint', () => {
    render(() => (
      <MobileNavBar
        activeTab={() => 'standalone'}
        primaryTabs={() => [makePrimary('standalone', 'Machines')]}
        utilityTabs={() => []}
        onPrimaryClick={vi.fn()}
        onUtilityClick={vi.fn()}
      />
    ));

    const nav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    expect(nav).toHaveClass('pb-safe', 'lg:hidden');
  });

  it('changes the platform icon along with its name', () => {
    const [active, setActive] = createSignal<'standalone' | 'proxmox'>('standalone');
    const MachinesIcon: Component = () => <i data-testid="machines-icon" />;
    const ProxmoxIcon: Component = () => <i data-testid="proxmox-icon" />;
    render(() => (
      <MobileNavBar
        activeTab={active}
        primaryTabs={() => [
          makePrimary('standalone', 'Machines', { icon: MachinesIcon }),
          makePrimary('proxmox', 'Proxmox', { icon: ProxmoxIcon }),
        ]}
        utilityTabs={() => []}
        onPrimaryClick={vi.fn()}
        onUtilityClick={vi.fn()}
      />
    ));

    expect(screen.getByTestId('machines-icon')).toBeInTheDocument();
    setActive('proxmox');
    expect(screen.getByTestId('proxmox-icon')).toBeInTheDocument();
    expect(screen.queryByTestId('machines-icon')).toBeNull();
  });

  it('renders a dedicated platform switcher and places Settings directly in the 4th slot', async () => {
    const { container } = render(() => (
      <MobileNavBar
        activeTab={() => 'standalone'}
        primaryTabs={() => [
          makePrimary('standalone', 'Machines'),
          makePrimary('proxmox', 'Proxmox'),
        ]}
        utilityTabs={() => [
          makeUtility('settings', 'Settings'),
          makeUtility('ai', 'Patrol'),
          makeUtility('alerts', 'Alerts'),
        ]}
        onPrimaryClick={() => {}}
        onUtilityClick={() => {}}
      />
    ));

    const fixedRail = container.querySelector('[data-mobile-nav-rail="fixed"]');
    expect(fixedRail).toBeTruthy();
    expect(fixedRail).toHaveClass('px-0.5', 'py-0.5');
    expect(fixedRail).not.toHaveClass('py-1');
    expect(
      Array.from(fixedRail?.querySelectorAll('[data-tab-id]') ?? []).map((item) =>
        item.getAttribute('data-tab-id'),
      ),
    ).toEqual(['platform-switcher', 'alerts', 'ai', 'settings']);
    expect(screen.queryByRole('button', { name: 'More navigation' })).toBeNull();

    const platformSwitcher = screen.getByRole('button', {
      name: 'Switch platform, current Machines',
    });
    expect(platformSwitcher).toHaveAttribute('aria-haspopup', 'menu');
    expect(platformSwitcher).toHaveAttribute('aria-expanded', 'false');
    expect(platformSwitcher).toHaveAttribute('aria-current', 'page');
    expect(screen.getByRole('link', { name: 'Alerts' })).toHaveAttribute('href', '/alerts');
    expect(screen.getByRole('link', { name: 'Patrol' })).toHaveAttribute('href', '/patrol');
    expect(screen.getByRole('link', { name: 'Settings' })).toHaveAttribute('href', '/settings');
    fireEvent.click(platformSwitcher);

    const platformMenu = await screen.findByRole('menu', { name: 'Switch platform' });
    expect(platformSwitcher).toHaveAttribute('aria-expanded', 'true');
    expect(
      within(platformMenu)
        .getAllByRole('menuitem')
        .map((item) => item.getAttribute('data-tab-id')),
    ).toEqual(['proxmox', 'standalone']);
    expect(within(platformMenu).getByRole('menuitem', { name: 'Machines' })).toHaveAttribute(
      'aria-current',
      'page',
    );
    expect(within(platformMenu).getByRole('menuitem', { name: 'Machines' }).tagName).toBe('A');
    expect(within(platformMenu).getByRole('menuitem', { name: 'Machines' })).toHaveAttribute(
      'href',
      '/standalone/overview',
    );

    expect(platformSwitcher).toHaveClass('min-h-10', 'gap-0.5', 'py-0.5', 'text-[10px]');
  });

  it('uses More menu only when multiple secondary utilities overflow', async () => {
    const onUtilityClick = vi.fn();
    render(() => (
      <MobileNavBar
        activeTab={() => 'proxmox'}
        primaryTabs={() => [makePrimary('proxmox', 'Proxmox')]}
        utilityTabs={() => [
          makeUtility('alerts', 'Alerts'),
          makeUtility('ai', 'Patrol'),
          makeUtility('settings', 'Settings'),
          makeUtility('docs' as unknown as MobileNavBarUtilityTab['id'], 'Docs', {
            route: '/docs',
          }),
        ]}
        onPrimaryClick={() => {}}
        onUtilityClick={onUtilityClick}
      />
    ));

    const more = screen.getByRole('button', { name: 'More navigation' });
    expect(more).toHaveAttribute('aria-haspopup', 'menu');
    expect(more).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(more);

    const menu = await screen.findByRole('menu', { name: 'More navigation destinations' });
    expect(more).toHaveAttribute('aria-expanded', 'true');
    expect(within(menu).queryByRole('group', { name: 'Infrastructure' })).toBeNull();
    expect(within(menu).getByRole('group', { name: 'Pulse' })).toBeInTheDocument();
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((item) => item.getAttribute('data-tab-id')),
    ).toEqual(['settings', 'docs']);
    fireEvent.click(within(menu).getByRole('menuitem', { name: 'Settings' }));
    expect(onUtilityClick).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'settings', route: '/settings' }),
    );
  });

  it('preserves route callbacks for fixed and platform destinations', async () => {
    const onPrimaryClick = vi.fn();
    const onUtilityClick = vi.fn();
    render(() => (
      <MobileNavBar
        activeTab={() => 'proxmox'}
        primaryTabs={() => [
          makePrimary('proxmox', 'Proxmox'),
          makePrimary('standalone', 'Machines'),
        ]}
        utilityTabs={() => [makeUtility('alerts', 'Alerts'), makeUtility('settings', 'Settings')]}
        onPrimaryClick={onPrimaryClick}
        onUtilityClick={onUtilityClick}
      />
    ));

    fireEvent.click(screen.getByRole('link', { name: 'Alerts' }));
    expect(onUtilityClick).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'alerts', route: '/alerts' }),
    );

    const platformSwitcher = screen.getByRole('button', {
      name: 'Switch platform, current Proxmox',
    });
    fireEvent.click(platformSwitcher);
    const platformMenu = await screen.findByRole('menu', { name: 'Switch platform' });
    fireEvent.click(within(platformMenu).getByRole('menuitem', { name: 'Machines' }));
    expect(onPrimaryClick).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'standalone', route: '/standalone/overview' }),
    );
    expect(screen.queryByRole('menu')).toBeNull();

    fireEvent.click(screen.getByRole('link', { name: 'Settings' }));
    expect(onUtilityClick).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'settings', route: '/settings' }),
    );
  });

  it('renders non-overlapping inline badges and keeps icon labels decorative', async () => {
    render(() => (
      <MobileNavBar
        activeTab={() => 'ai'}
        primaryTabs={() => [
          makePrimary('proxmox', 'Proxmox'),
          makePrimary('standalone', 'Machines', { enabled: false }),
        ]}
        utilityTabs={() => [
          makeUtility('alerts', 'Alerts', {
            count: 5,
            breakdown: { critical: 2, warning: 3 },
          }),
          makeUtility('ai', 'Patrol', { count: 2, countLabel: '2 open work items' }),
          makeUtility('settings', 'Settings', { badge: 'update' }),
        ]}
        onPrimaryClick={() => {}}
        onUtilityClick={() => {}}
      />
    ));

    const nav = screen.getByRole('navigation', { name: 'Mobile navigation' });
    const alertsLink = within(nav).getByRole('link', { name: 'Alerts 2 3' });
    // The text icon is deliberately a stub: its hidden "Icon" text is not
    // a visible label. Test label order/boundaries and badge contents directly.
    expect(alertsLink.firstElementChild).toHaveClass('order-2');
    expect(alertsLink.firstElementChild?.textContent).toBe('Alerts ');
    expect(alertsLink.querySelector('[data-mobile-nav-badge="alerts"]')).toHaveTextContent(/^2 3$/);
    expect(alertsLink.querySelector('.absolute')).toBeNull();
    expect(alertsLink).toHaveAccessibleDescription('2 critical, 3 warning');
    const patrolLink = within(nav).getByRole('link', { name: 'Patrol: 2 open work items' });
    expect(patrolLink.firstElementChild).toHaveClass('order-2');
    expect(patrolLink.firstElementChild?.textContent).toBe('Patrol ');
    expect(patrolLink.querySelector('[data-mobile-nav-badge="count"]')).toHaveTextContent(/^2$/);
    expect(patrolLink.querySelector('.absolute')).toBeNull();
    expect(within(nav).queryByRole('link', { name: 'Pulse Patrol Patrol' })).toBeNull();

    const settingsLink = within(nav).getByRole('link', { name: 'Settings' });
    expect(settingsLink.querySelector('[data-mobile-nav-badge="update"]')).toBeTruthy();

    fireEvent.click(within(nav).getByRole('button', { name: 'Switch platform, current Proxmox' }));
    const menu = await screen.findByRole('menu', { name: 'Switch platform' });
    const machinesItem = within(menu).getByRole('menuitem', { name: 'Machines Setup' });
    expect(machinesItem.firstElementChild?.textContent).toBe('Machines ');
    expect(machinesItem.lastElementChild).toHaveTextContent(/^Setup$/);
  });

  it('supports menu arrow keys, Escape focus return, and outside dismissal', async () => {
    render(() => (
      <MobileNavBar
        activeTab={() => 'proxmox'}
        primaryTabs={() => [
          makePrimary('proxmox', 'Proxmox'),
          makePrimary('standalone', 'Machines'),
        ]}
        utilityTabs={() => [
          makeUtility('alerts', 'Alerts'),
          makeUtility('settings', 'Settings'),
          makeUtility('docs' as unknown as MobileNavBarUtilityTab['id'], 'Docs', {
            route: '/docs',
          }),
        ]}
        onPrimaryClick={() => {}}
        onUtilityClick={() => {}}
      />
    ));

    const platformSwitcher = screen.getByRole('button', {
      name: 'Switch platform, current Proxmox',
    });
    platformSwitcher.focus();
    fireEvent.keyDown(platformSwitcher, { key: 'ArrowDown' });
    const menu = await screen.findByRole('menu', { name: 'Switch platform' });
    const items = within(menu).getAllByRole('menuitem');
    await waitFor(() => expect(items[0]).toHaveFocus());

    fireEvent.keyDown(items[0], { key: 'ArrowDown' });
    expect(items[1]).toHaveFocus();
    fireEvent.keyDown(items[1], { key: 'Home' });
    expect(items[0]).toHaveFocus();
    fireEvent.keyDown(items[0], { key: 'End' });
    expect(items[1]).toHaveFocus();
    fireEvent.keyDown(items[1], { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
    expect(platformSwitcher).toHaveFocus();

    // Tab moves on from the trigger, not from the top of the page.
    fireEvent.keyDown(platformSwitcher, { key: 'ArrowDown' });
    const reopened = await screen.findByRole('menu', { name: 'Switch platform' });
    const [firstItem] = within(reopened).getAllByRole('menuitem');
    await waitFor(() => expect(firstItem).toHaveFocus());
    fireEvent.keyDown(firstItem, { key: 'Tab' });
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
    expect(platformSwitcher).toHaveFocus();

    const more = screen.getByRole('button', { name: 'More navigation' });
    fireEvent.click(more);
    await screen.findByRole('menu', { name: 'More navigation destinations' });
    fireEvent.pointerDown(document.body);
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
  });

  it.each([
    { key: 'k', ctrlKey: true },
    { key: 'K', metaKey: true },
    { key: '?', shiftKey: true },
  ])(
    'hands focus to the trigger before the palette or shortcut help opens with %o',
    async (shortcut) => {
      render(() => (
        <MobileNavBar
          activeTab={() => 'kubernetes'}
          primaryTabs={() => [
            makePrimary('kubernetes', 'Kubernetes'),
            makePrimary('vmware', 'vSphere'),
          ]}
          utilityTabs={() => []}
          onPrimaryClick={vi.fn()}
          onUtilityClick={vi.fn()}
        />
      ));
      const trigger = screen.getByRole('button', { name: 'Switch platform, current Kubernetes' });
      fireEvent.click(trigger);
      const item = screen.getByRole('menuitem', { name: 'Kubernetes' });
      await waitFor(() => expect(item).toHaveFocus());
      fireEvent.keyDown(item, { key: 'k' });
      fireEvent.keyDown(item, { key: '?', altKey: true });
      expect(item).toHaveFocus();
      expect(fireEvent.keyDown(item, shortcut)).toBe(true);
      expect(trigger).toHaveFocus();
      expect(trigger).toHaveAttribute('aria-expanded', 'false');
      expect(screen.queryByRole('menu')).toBeNull();
    },
  );

  it('lists Summary before the platforms in the page switcher', async () => {
    render(() => (
      <MobileNavBar
        activeTab={() => 'docker'}
        primaryTabs={() => [
          makePrimary('docker', 'Docker'),
          makePrimary('proxmox', 'Proxmox'),
          makePrimary('summary', 'Summary'),
        ]}
        utilityTabs={() => []}
        onPrimaryClick={() => {}}
        onUtilityClick={() => {}}
      />
    ));

    fireEvent.click(document.querySelector('[data-tab-id="platform-switcher"]')!);
    const items = await screen.findAllByRole('menuitem');
    expect(items.map((item) => item.getAttribute('data-tab-id'))).toEqual([
      'summary',
      'proxmox',
      'docker',
    ]);
  });

  it('omits More when every supplied destination fits the fixed set', () => {
    render(() => (
      <MobileNavBar
        activeTab={() => null}
        primaryTabs={() => [makePrimary('proxmox', 'Proxmox')]}
        utilityTabs={() => [makeUtility('alerts', 'Alerts'), makeUtility('ai', 'Patrol')]}
        onPrimaryClick={() => {}}
        onUtilityClick={() => {}}
      />
    ));

    expect(screen.queryByRole('button', { name: 'More navigation' })).toBeNull();
    expect(screen.getByRole('link', { name: 'Proxmox' })).toHaveAttribute(
      'href',
      '/proxmox/overview',
    );
    screen.getAllByRole('link').forEach((link) => {
      expect(link).not.toHaveAttribute('aria-current');
    });
  });

  it('keeps destination DOM identity when tab arrays are rebuilt with equal content', async () => {
    const buildTabs = () => [
      makeUtility('alerts', 'Alerts', { count: 3, breakdown: { warning: 2, critical: 1 } }),
      makeUtility('ai', 'Patrol'),
    ];
    const [rawTabs, setRawTabs] = createSignal(buildTabs(), { equals: false });
    const utilityTabs = createStableTabList(rawTabs, utilityNavTabEquals);
    const { container } = render(() => (
      <MobileNavBar
        activeTab={() => null}
        primaryTabs={() => [makePrimary('proxmox', 'Proxmox')]}
        utilityTabs={() => [...utilityTabs()]}
        onPrimaryClick={() => {}}
        onUtilityClick={() => {}}
      />
    ));

    const destinationsBefore = [
      ...container.querySelectorAll<HTMLElement>('[data-mobile-nav-destination]'),
    ];
    expect(destinationsBefore.length).toBeGreaterThan(0);

    // A state frame carrying an unchanged alerts array rebuilds the tab
    // objects; identical content must not recreate the rendered destinations.
    setRawTabs(buildTabs());
    await waitFor(() => {
      const destinationsAfter = [
        ...container.querySelectorAll<HTMLElement>('[data-mobile-nav-destination]'),
      ];
      expect(destinationsAfter).toHaveLength(destinationsBefore.length);
      destinationsAfter.forEach((destination, index) => {
        expect(destination).toBe(destinationsBefore[index]);
      });
      destinationsBefore.forEach((destination) => {
        expect(destination.isConnected).toBe(true);
      });
    });
  });
});

describe('MobileNavBar clearance publishing', () => {
  const NAV_HEIGHT_VARIABLE = '--pulse-mobile-nav-height';

  const renderBar = () =>
    render(() => (
      <MobileNavBar
        activeTab={() => 'proxmox'}
        primaryTabs={() => [makePrimary('proxmox', 'Proxmox')]}
        utilityTabs={() => [makeUtility('alerts', 'Alerts')]}
        onPrimaryClick={() => {}}
        onUtilityClick={() => {}}
      />
    ));

  it('publishes its measured height so overlays can clear it', () => {
    const { unmount } = renderBar();

    // Anything sitting on top of this bar reads the published value rather
    // than hardcoding one. Five call sites once hardcoded 5rem against a bar
    // that measures ~45px, leaving a band below the Assistant backdrop that
    // was neither dimmed nor click-blocked.
    expect(document.documentElement.style.getPropertyValue(NAV_HEIGHT_VARIABLE)).toMatch(
      /^\d+(\.\d+)?px$/,
    );

    unmount();
  });

  it('stops publishing once the bar is gone', () => {
    const { unmount } = renderBar();
    expect(document.documentElement.style.getPropertyValue(NAV_HEIGHT_VARIABLE)).not.toBe('');

    unmount();

    // A stale height would keep reserving space for a bar that is no longer
    // rendered, so consumers must fall back to the declared default.
    expect(document.documentElement.style.getPropertyValue(NAV_HEIGHT_VARIABLE)).toBe('');
  });

  it('measures after mount rather than from the ref', () => {
    Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
      configurable: true,
      get() {
        return this.tagName === 'NAV' && this.isConnected ? 68 : 0;
      },
    });

    render(() => (
      <MobileNavBar
        activeTab={() => 'standalone'}
        primaryTabs={() => [makePrimary('standalone', 'Machines')]}
        utilityTabs={() => []}
        onPrimaryClick={vi.fn()}
        onUtilityClick={vi.fn()}
      />
    ));

    expect(document.documentElement.style.getPropertyValue(NAV_HEIGHT_VARIABLE)).toBe('68px');
  });

  it('counts waiting approvals on Alerts even when no alert is active', () => {
    render(() => (
      <MobileNavBar
        activeTab={() => null}
        primaryTabs={() => [makePrimary('proxmox', 'Proxmox')]}
        utilityTabs={() => [
          makeUtility('alerts', 'Alerts', {
            approvals: { count: 1, label: '1 action awaits approval' },
          }),
        ]}
        onPrimaryClick={() => {}}
        onUtilityClick={() => {}}
      />
    ));

    expect(screen.getByRole('link', { name: 'Alerts 1' })).toHaveAccessibleDescription(
      '1 action awaits approval',
    );
  });
});
