import { createSignal } from 'solid-js';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { MonitoringAPI } from '@/api/monitoring';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { DockerHostDrawerManagement } from '../DockerHostDrawerOverview';

vi.mock('@/stores/systemSettings', () => ({
  areSystemSettingsLoaded: () => true,
  shouldHideDockerUpdateActions: () => true,
}));
vi.mock('@/api/monitoring', () => ({ MonitoringAPI: { checkDockerUpdates: vi.fn() } }));

afterEach(() => {
  syncSessionPresentationPolicy({ requiresAuth: false });
  cleanup();
  vi.clearAllMocks();
  vi.useRealTimers();
});

describe('mounted Docker update evidence', () => {
  it('ages the retained check without dispatch and keeps policy and command admission', () => {
    const start = Date.parse('2026-10-10T12:00:00Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    const original = {
      id: 'docker-lab',
      type: 'docker-host',
      docker: {
        hostSourceId: 'docker-lab',
        updatesAvailableCount: 3,
        updatesLastCheckedAt: new Date(start - 60_000).toISOString(),
        command: { type: 'update_check', status: 'queued' },
      },
    } as Resource;
    const [host, setHost] = createSignal(original);
    render(() => <DockerHostDrawerManagement host={host()} />);
    const check = screen.getByRole('button', { name: 'Check updates' });
    expect(check).toBeDisabled();
    expect(screen.getByText('1 min ago')).toBeInTheDocument();
    vi.advanceTimersByTime(60_000);
    expect(screen.getByText('2 mins ago')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Check updates' })).toBe(check);
    expect(check).toBeDisabled();
    expect(screen.queryByRole('button', { name: /Update all/ })).not.toBeInTheDocument();
    expect(MonitoringAPI.checkDockerUpdates).not.toHaveBeenCalled();
    expect(host()).toBe(original);
    setHost({
      ...original,
      docker: { ...original.docker!, collectionMode: 'typed-helper-summary' },
    });
    expect(screen.queryByText('Last checked')).not.toBeInTheDocument();
    vi.advanceTimersByTime(30_000);
    expect(screen.queryByRole('button', { name: 'Check updates' })).not.toBeInTheDocument();
  });

  it('surfaces failed command reason inline, guards Go zero-time, and marks check busy', async () => {
    let finishCheck!: () => void;
    vi.mocked(MonitoringAPI.checkDockerUpdates).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishCheck = () => resolve({ success: true });
        }),
    );

    const [host, setHost] = createSignal({
      id: 'docker-lab',
      type: 'docker-host',
      docker: {
        hostSourceId: 'docker-lab',
        updatesAvailableCount: 2,
        updatesLastCheckedAt: '0001-01-01T00:00:00Z',
        command: {
          type: 'update_check',
          status: 'failed',
          failureReason: 'Registry rate limit exceeded (HTTP 429)',
        },
      },
    } as Resource);

    render(() => <DockerHostDrawerManagement host={host()} />);

    // Go zero-time must not render as a bogus relative age.
    expect(screen.queryByText('Last checked')).not.toBeInTheDocument();

    const errorBanner = screen.getByTestId('docker-host-command-error');
    expect(errorBanner).toHaveAttribute('role', 'alert');
    expect(errorBanner).toHaveTextContent('Registry rate limit exceeded (HTTP 429)');
    expect(screen.getByText('Failed')).toHaveClass('text-red-700');

    const checkBtn = screen.getByRole('button', { name: 'Check updates' });
    await fireEvent.click(checkBtn);
    expect(screen.getByRole('button', { name: 'Queuing check…' })).toHaveAttribute(
      'aria-busy',
      'true',
    );
    finishCheck();
    expect(await screen.findByText('Check queued.')).toBeInTheDocument();

    // Non-failed command message renders visibly inline with success status tone.
    setHost({
      id: 'docker-lab',
      type: 'docker-host',
      docker: {
        hostSourceId: 'docker-lab',
        updatesAvailableCount: 0,
        command: {
          type: 'update_check',
          status: 'completed',
          message: 'Checked 4 images with no newer digests.',
        },
      },
    } as Resource);
    expect(screen.queryByTestId('docker-host-command-error')).not.toBeInTheDocument();
    expect(screen.getByText('Completed')).toHaveClass('text-emerald-700');
    expect(screen.getByTestId('docker-host-command-message')).toHaveTextContent(
      'Checked 4 images with no newer digests.',
    );
  });

  it('hides update controls in read-only, non-admin, and unscoped token sessions while preserving facts', () => {
    const host = {
      id: 'docker-lab',
      type: 'docker-host',
      docker: {
        hostSourceId: 'docker-lab',
        updatesAvailableCount: 3,
        updatesLastCheckedAt: '2026-10-10T11:55:00Z',
        command: {
          type: 'update_check',
          status: 'completed',
          message: 'Checked 4 images; 3 updates available.',
        },
      },
    } as Resource;

    // Read-only demo session
    syncSessionPresentationPolicy({
      requiresAuth: false,
      presentationPolicy: {
        demoMode: true,
        readOnly: true,
        hideCommercial: true,
        hideUpgrade: true,
      },
      settingsCapabilities: { infrastructureRead: true } as never,
    });
    render(() => <DockerHostDrawerManagement host={host} />);
    expect(screen.getByText('Container updates')).toBeInTheDocument();
    expect(screen.getByText('3')).toBeInTheDocument();
    expect(screen.getByText('Completed')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Check updates' })).toBeNull();
    expect(screen.queryByRole('button', { name: /Update all/ })).toBeNull();

    // monitoring:read API token without docker:manage
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read'],
      settingsCapabilities: { infrastructureRead: false } as never,
    });
    expect(screen.queryByRole('button', { name: 'Check updates' })).toBeNull();

    // Non-admin browser viewer
    syncSessionPresentationPolicy({
      requiresAuth: true,
      settingsCapabilities: { infrastructureRead: false } as never,
    });
    expect(screen.queryByRole('button', { name: 'Check updates' })).toBeNull();

    // API token with docker:manage restores Check updates
    syncSessionPresentationPolicy({
      requiresAuth: true,
      tokenScopes: ['monitoring:read', 'docker:manage'],
      settingsCapabilities: { infrastructureRead: false } as never,
    });
    expect(screen.getByRole('button', { name: 'Check updates' })).toBeInTheDocument();
  });
});
