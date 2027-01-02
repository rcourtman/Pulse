import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { UpdateHistoryEntry } from '@/api/updates';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { SecurityStatus } from '@/types/config';
import { UpdateHistorySection } from '../UpdateHistorySection';
import { UpdateInstallGuide } from '../UpdateInstallGuide';

const entry: UpdateHistoryEntry = {
  event_id: 'event-1',
  timestamp: '2026-07-09T14:39:00Z',
  action: 'update',
  channel: 'stable',
  version_from: '6.0.4',
  version_to: '6.0.5',
  deployment_type: 'systemd',
  initiated_by: 'user',
  initiated_via: 'ui',
  status: 'success',
  duration_ms: 30_000,
  backup_path: '/var/lib/pulse/backup-1',
};
vi.mock('@/api/updates', () => ({
  UpdatesAPI: { listUpdateHistory: vi.fn(async () => [entry]) },
}));

const admin = { systemSettingsRead: true } as SecurityStatus['settingsCapabilities'];

const renderUpdates = () =>
  render(() => (
    <>
      <UpdateInstallGuide
        versionInfo={{
          version: '6.0.5',
          build: 'release',
          runtime: 'go',
          isDocker: false,
          isSourceBuild: false,
          isDevelopment: false,
          deploymentType: 'systemd',
        }}
        updateInfo={{
          available: true,
          currentVersion: '6.0.5',
          latestVersion: '6.1.0',
          releaseNotes: '',
          downloadUrl: 'https://example.invalid/pulse.tar.gz',
          isPrerelease: false,
          isMajorUpgrade: false,
        }}
        updatePlan={{ canAutoUpdate: true, requiresRoot: true, rollbackSupport: true }}
        isInstalling={false}
        isProRuntime={false}
        onInstallUpdate={vi.fn()}
      />
      <UpdateHistorySection />
    </>
  ));

afterEach(() => {
  cleanup();
  syncSessionPresentationPolicy(null);
});

// The server refuses both requests for these sessions, so the buttons could only fail.
describe('installing and rolling back Pulse from Settings', () => {
  it('is offered to an administrator', async () => {
    syncSessionPresentationPolicy({ requiresAuth: true, settingsCapabilities: admin });
    renderUpdates();
    expect(await screen.findByRole('button', { name: /^Roll back/ })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Install Update' })).toBeEnabled();
  });

  it.each([
    [
      'a token that may only read settings',
      { requiresAuth: true, settingsCapabilities: admin, tokenScopes: ['settings:read'] },
    ],
    [
      'a read-only session',
      {
        requiresAuth: true,
        settingsCapabilities: admin,
        presentationPolicy: {
          demoMode: true,
          readOnly: true,
          hideCommercial: true,
          hideUpgrade: true,
        },
      },
    ],
  ])('is not offered to %s, which still sees the history', async (_name, status) => {
    syncSessionPresentationPolicy(status);
    renderUpdates();
    expect(await screen.findByText('Succeeded')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Roll back/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Install Update' })).toBeNull();
  });
});
