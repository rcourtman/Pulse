import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import SoftwareUpdates from '@/pages/SoftwareUpdates';
import type { Resource } from '@/types/resource';

const [resources, setResources] = createSignal<Resource[]>([]);
const [loading, setLoading] = createSignal(false);
const [error, setError] = createSignal(false);
const refetch = vi.fn(async () => []);
vi.mock('@/features/platformPage/RecordOwnerLink', () => ({ RecordOwnerLink: () => null }));
vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({ resources, loading, error, refetch }),
}));

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  setResources([]);
  setLoading(false);
  setError(false);
});

function server(count: number): Resource {
  return {
    id: 'one',
    type: 'agent',
    name: 'web',
    displayName: 'Web server',
    platformId: 'local',
    platformType: 'generic',
    sourceType: 'agent',
    status: 'online',
    lastSeen: Date.now(),
    agent: {
      packageUpdates: {
        manager: 'apt',
        supported: true,
        pendingCount: count,
        checkedAt: new Date().toISOString(),
        aptRefreshMarkerAt: new Date(Date.now() - 3600000).toISOString(),
        rebootRequired: true,
        packages: count ? [{ name: 'curl', installedVersion: '1.2', availableVersion: '2.1' }] : [],
      },
    },
  };
}

describe('Software updates', () => {
  it('dates local zeros from the recorded refresh and expires them while the page is open', () => {
    vi.useFakeTimers();
    const resource = server(0);
    const report = resource.agent!.packageUpdates!;
    report.aptRefreshMarkerAt = new Date(Date.now() - 12 * 3600000).toISOString();
    setResources([resource]);
    render(() => <SoftwareUpdates />);
    const row = () => screen.getByRole('row', { name: /Web server/ });
    expect(screen.getByText('1 of 1')).toBeTruthy();
    expect(row().textContent).toContain('No updates found in local lists');
    expect(row().textContent).toContain('APT list refresh recorded 12h ago');
    expect(screen.getByText(/Some repositories may still be out of date/)).toBeTruthy();
    expect(Array.from(row().querySelectorAll('time'), (t) => t.dateTime)).toEqual([
      report.aptRefreshMarkerAt,
      report.checkedAt,
    ]);
    fireEvent.click(row());
    expect(screen.getByText(/Some repositories may have failed to refresh/)).toBeTruthy();
    vi.advanceTimersByTime(3600000);
    expect(row().textContent).toContain('APT list refresh recorded 13h ago');
    vi.advanceTimersByTime(11 * 3600000 + 60000);
    expect(screen.getByText('0 of 1')).toBeTruthy();
    expect(screen.getByRole('button', { name: /Restart required 1/ })).toBeTruthy();
    expect(row().textContent).toContain('APT list refresh over 24 hours ago');
    expect(row().textContent).not.toContain('No updates found');
    expect(screen.getByText('The agent last reported 0 pending packages.')).toBeTruthy();
  });

  it('keeps the refresh age with the count it describes', () => {
    const resource = server(2);
    const proxmox = {
      pendingUpdatesStatus: 'checked',
      pendingUpdatesCheckedAt: new Date().toISOString(),
      pendingUpdates: 0,
    } as const;
    setResources([resource]);
    render(() => <SoftwareUpdates />);
    const row = () => screen.getByRole('row', { name: /Web server/ });
    expect(row().textContent).toContain('APT list refresh recorded 1h ago');
    setResources([{ ...resource, proxmox }]);
    expect(row().textContent).toContain('Reports disagree');
    expect(row().textContent).not.toContain('refresh recorded');
    setResources([{ ...resource, proxmox, agent: { ...resource.agent, stale: true } }]);
    expect(row().textContent).toContain('Proxmox · No updates reported');
    expect(row().textContent).not.toContain('refresh recorded');
    setResources([{ ...resource, agent: { ...resource.agent, aptCheckState: 'disabled' } }]);
    expect(row().textContent).toContain('APT checks are off');
    expect(row().textContent).not.toContain('refresh recorded');
  });

  it('retains the expanded machine across updates and removes vanished rows', () => {
    setResources([server(2)]);
    render(() => <SoftwareUpdates />);
    const button = screen.getByRole('button', { name: /Web server/ });
    fireEvent.click(button);
    expect(screen.getByText('curl')).toBeTruthy();
    expect(screen.getByText(/Version details unavailable for 1 package/)).toBeTruthy();
    setResources([server(1)]);
    expect(button.getAttribute('aria-expanded')).toBe('true');
    expect(screen.queryByText(/Version details unavailable/)).toBeNull();
    fireEvent.click(button);
    expect(screen.queryByText('curl')).toBeNull();
    setResources([]);
    expect(screen.queryByText('Web server')).toBeNull();
  });

  it('combines package search and status filters, then clears them together', () => {
    setResources([server(2), { ...server(1), id: 'two', displayName: 'Backup', agent: undefined }]);
    render(() => <SoftwareUpdates />);
    fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'CuRL' } });
    expect(screen.queryByText('Backup')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /Needs checking/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(screen.getByText('Backup')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /Restart required 1/ }));
    expect(screen.getByText('Web server')).toBeTruthy();
    expect(screen.queryByText('Backup')).toBeNull();
  });

  it('brings matching versions forward without presenting unverified counts as current', () => {
    const machine = server(8);
    const report = machine.agent!.packageUpdates!;
    report.aptRefreshMarkerAt = undefined;
    report.packages = Array.from({ length: 7 }, (_, i) => ({
      name: 'tool-' + i,
      installedVersion: '1',
      availableVersion: '2',
    }));
    setResources([machine]);
    render(() => <SoftwareUpdates />);
    expect(screen.getByRole('button', { name: 'Machines, With updates unknown' })).toBeTruthy();
    expect(screen.getByText('Last reported · 8 packages')).toBeTruthy();
    fireEvent.input(screen.getByRole('searchbox'), { target: { value: 'TOOL-6' } });
    expect(screen.getByText('Previously reported packages')).toBeTruthy();
    expect(screen.getByText('tool-6')).toBeTruthy();
    expect(screen.queryByText('tool-0')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /Web server/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Show all 7 reported' }));
    expect(screen.getByText('tool-0')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Show matches' }));
    expect(screen.queryByText('tool-0')).toBeNull();
    expect(screen.getByText(/Version details unavailable for 1 package/)).toBeTruthy();
  });

  it('keeps coverage and filters scoped to the same kind, including unknown and excluded rows', () => {
    const failed = server(0);
    failed.agent!.packageUpdates!.error = 'failed';
    const image = {
      ...server(0),
      id: 'image',
      displayName: 'Worker',
      type: 'app-container' as const,
      agent: undefined,
      docker: { image: 'worker:stable' },
    };
    const disabled = {
      ...server(1),
      id: 'off',
      displayName: 'Disabled',
      agent: { aptCheckState: 'disabled' as const },
    };
    setResources([failed, image, disabled]);
    render(() => <SoftwareUpdates />);
    const button = (name: string) => screen.getByRole('button', { name });
    expect(screen.getAllByText('0 of 1')).toHaveLength(2);
    expect(button('Machines, None reported unknown').hasAttribute('disabled')).toBe(true);
    fireEvent.click(button('Machines, Needs checking 1'));
    expect(screen.getByText('Web server')).toBeTruthy();
    expect(screen.queryByText('Worker')).toBeNull();
    fireEvent.click(button('Container images, Needs checking 1'));
    expect(screen.getByText('Worker')).toBeTruthy();
    expect(screen.queryByText('Web server')).toBeNull();
    fireEvent.click(button('Machines, Off or excluded 1'));
    expect(screen.getByText('Disabled')).toBeTruthy();
    setResources([disabled]);
    expect(screen.getByText('All excluded')).toBeTruthy();
    expect(screen.queryByText('Container images')).toBeNull();
    setResources([server(1)]);
    const active = button('Machines, Off or excluded 0');
    expect(active.getAttribute('aria-pressed')).toBe('true');
    fireEvent.click(active);
    expect(screen.getByText('Web server')).toBeTruthy();
  });

  it('offers retry on a failed load and only shows empty after a successful load', () => {
    setLoading(true);
    render(() => <SoftwareUpdates />);
    expect(screen.getByText(/Loading update checks/)).toBeTruthy();
    setLoading(false);
    setError(true);
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(refetch).toHaveBeenCalledOnce();
    setError(false);
    expect(screen.getByText(/No machines or containers/)).toBeTruthy();
  });
});
