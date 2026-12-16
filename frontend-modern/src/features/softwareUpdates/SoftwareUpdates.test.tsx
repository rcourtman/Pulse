import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import SoftwareUpdates from '@/pages/SoftwareUpdates';
import type { Resource } from '@/types/resource';

const [resources, setResources] = createSignal<Resource[]>([]);
const [loading, setLoading] = createSignal(false);
const [error, setError] = createSignal(false);
const refetch = vi.fn(async () => []);
vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({ resources, loading, error, refetch }),
}));

afterEach(() => {
  cleanup();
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
        packages: [{ name: 'curl', installedVersion: '1.2', availableVersion: '2.1' }],
      },
    },
  };
}

describe('Software updates', () => {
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
