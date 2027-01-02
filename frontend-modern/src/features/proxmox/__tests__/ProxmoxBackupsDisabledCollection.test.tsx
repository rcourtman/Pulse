import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import { protectionPolicy, protectionPosture } from '@/utils/__fixtures__/protectionPosture';
import type { Resource } from '@/types/resource';
import { ProxmoxBackupsTable } from '../ProxmoxBackupsTable';
import { BACKUP_IDENTITY_NOW, identityGuest, identityPBS } from '../__fixtures__/backupIdentity';

vi.mock('@/api/license', () => ({
  LicenseAPI: {
    getRuntimeCapabilities: async () => ({
      capabilities: [],
      limits: [],
      blocked_capabilities: [],
      hosted_mode: false,
      runtime: { build: 'community', label: 'Synthetic Community runtime' },
    }),
  },
}));
vi.mock('@/hooks/useObservedElementWidth', () => ({
  useObservedElementWidth: () => ({ setElement: () => {}, width: () => 1200 }),
}));
vi.mock('@/utils/logger', () => ({
  logger: { warn: vi.fn(), debug: vi.fn(), error: vi.fn() },
}));

const json = (body: unknown) =>
  new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  });

const guest = identityGuest('vm-101', 'pve-prod', 'pve-1');

const makePbsServer = (name: string, datastore: string): Resource => ({
  id: `pbs-${name}`,
  type: 'pbs',
  name,
  displayName: name,
  platformId: name,
  platformType: 'proxmox-pbs',
  sourceType: 'api',
  sources: ['pbs'],
  status: 'online',
  lastSeen: BACKUP_IDENTITY_NOW,
  pbs: {
    instanceId: `pbs-${name}`,
    connectionHealth: 'connected',
    datastores: [
      {
        name: datastore,
        total: 2_000_000_000_000,
        used: 500_000_000_000,
        available: 1_500_000_000_000,
        usagePercent: 25,
        status: 'available',
      },
    ],
  },
});

const makeSessionPolicy = ({
  readOnly,
  settingsAllowed,
}: {
  readOnly: boolean;
  settingsAllowed: boolean;
}) => ({
  requiresAuth: readOnly,
  presentationPolicy: {
    demoMode: false,
    readOnly,
    hideCommercial: false,
    hideUpgrade: false,
  },
  settingsCapabilities: {
    infrastructureRead: settingsAllowed,
    availabilityRead: settingsAllowed,
    pulseIntelligenceRead: settingsAllowed,
    diagnosticsRead: settingsAllowed,
    systemLogsRead: settingsAllowed,
    reportingRead: settingsAllowed,
    systemSettingsRead: settingsAllowed,
    patrolRun: settingsAllowed,
    apiAccessRead: settingsAllowed,
    apiAccessWrite: settingsAllowed,
    authenticationRead: settingsAllowed,
    authenticationWrite: settingsAllowed,
    singleSignOnRead: settingsAllowed,
    singleSignOnWrite: settingsAllowed,
    roles: settingsAllowed,
    users: settingsAllowed,
    auditLog: settingsAllowed,
    auditWebhooksRead: settingsAllowed,
    auditWebhooksWrite: settingsAllowed,
    relayRead: settingsAllowed,
    relayWrite: settingsAllowed,
    billingAdmin: settingsAllowed,
  },
});

const pbsMain = makePbsServer('pbs-main', 'primary');
const pbsDr = makePbsServer('pbs-dr', 'offsite');

describe('ProxmoxBackupsTable disabled backup collection truth', () => {
  const fetchMock = vi.fn<typeof fetch>();

  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(BACKUP_IDENTITY_NOW);
    resetCreateNonSuspendingQueryCacheForTest();
    syncSessionPresentationPolicy(makeSessionPolicy({ readOnly: false, settingsAllowed: true }));
    fetchMock.mockReset();
    vi.stubGlobal('fetch', fetchMock);
  });

  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
    vi.useRealTimers();
    syncSessionPresentationPolicy(makeSessionPolicy({ readOnly: false, settingsAllowed: true }));
  });

  it('flags a PBS connection with backup snapshots off in the banner, coverage strip, servers table, and datastore drawer', async () => {
    fetchMock.mockImplementation(async (url) => {
      const pathname = new URL(String(url), 'https://pulse.invalid').pathname;
      if (pathname === '/api/backups/pve') {
        return json({
          data: { backupTasks: [], storageBackups: [], guestSnapshots: [] },
          meta: {
            totalBackupTasks: 0,
            totalStorageBackups: 0,
            totalGuestSnapshots: 0,
            collection: { pollingEnabled: true },
          },
        });
      }
      if (pathname === '/api/backups/pbs') {
        return json({
          data: {
            backups: [
              identityPBS({
                id: 'pbs-main-1',
                instance: 'pbs-main',
                datastore: 'primary',
                vmid: '101',
              }),
            ],
          },
          meta: {
            totalBackups: 1,
            collection: {
              pollingEnabled: true,
              disabledConnections: [{ instance: 'pbs-dr', reason: 'backups_disabled' }],
            },
          },
        });
      }
      if (pathname === '/api/recovery/postures') {
        return json({
          data: [
            {
              ...protectionPosture(guest.id),
              evaluatedAt: new Date(BACKUP_IDENTITY_NOW).toISOString(),
              state: 'protected',
              reason: 'recent-verified',
            },
          ],
          policy: protectionPolicy,
        });
      }
      return json({});
    });

    render(() => (
      <Router>
        <Route
          path="/*"
          component={() => (
            <ProxmoxBackupsTable
              emptyIcon={<span />}
              workloads={[guest]}
              servers={[pbsMain, pbsDr]}
            />
          )}
        />
      </Router>
    ));

    await vi.advanceTimersByTimeAsync(0);

    const banner = await screen.findByTestId('proxmox-backups-collection-disabled-banner');
    expect(banner).toHaveTextContent('Backup collection is turned off for PBS connection pbs-dr.');
    expect(banner).toHaveTextContent('Open Infrastructure settings');
    expect(banner).not.toHaveTextContent('Open Recovery settings');

    // Coverage strip must not display a green protected verdict while collection is off.
    expect(document.querySelector('[data-backup-verdict]')).toHaveAttribute(
      'data-backup-verdict',
      'attention',
    );
    expect(document.querySelector('[data-backup-verdict-collection-off]')).toHaveTextContent(
      'Collection off',
    );
    expect(document.querySelector('[data-backup-protected-row]')).toHaveTextContent(
      'Protected (active sources)',
    );

    // Backup servers table marks pbs-dr as off while leaving active pbs-main clean.
    const drHeader = document.querySelector('[data-backup-server-group="pbs-dr"]');
    expect(drHeader).toHaveTextContent('Backup snapshots off');
    const mainHeader = document.querySelector('[data-backup-server-group="pbs-main"]');
    expect(mainHeader).not.toHaveTextContent('Backup snapshots off');
    expect(
      document.querySelector('[data-backup-server-backups-off="backups_disabled"]'),
    ).toHaveTextContent('Snapshots off');

    // Expanding the offsite datastore drawer explains why backup collection is off.
    const toggle = screen.getByRole('button', { name: /pbs-dr · datastore offsite/i });
    await fireEvent.click(toggle);
    expect(document.body).toHaveTextContent('Backup collection');
    expect(document.body).toHaveTextContent(
      'Backup snapshot collection is turned off for this PBS connection in Settings → Infrastructure.',
    );
  });

  it('links to the Recovery page, which holds the backup polling switch', async () => {
    fetchMock.mockImplementation(async (url) => {
      const pathname = new URL(String(url), 'https://pulse.invalid').pathname;
      if (pathname === '/api/backups/pve') {
        return json({
          data: { backupTasks: [], storageBackups: [], guestSnapshots: [] },
          meta: {
            totalBackupTasks: 0,
            totalStorageBackups: 0,
            totalGuestSnapshots: 0,
            collection: { pollingEnabled: false },
          },
        });
      }
      if (pathname === '/api/backups/pbs') {
        return json({
          data: { backups: [] },
          meta: {
            totalBackups: 0,
            collection: { pollingEnabled: false },
          },
        });
      }
      if (pathname === '/api/recovery/postures') {
        return json({ data: [], policy: protectionPolicy });
      }
      return json({});
    });

    render(() => (
      <Router>
        <Route
          path="/*"
          component={() => (
            <ProxmoxBackupsTable emptyIcon={<span />} workloads={[]} servers={[pbsMain]} />
          )}
        />
      </Router>
    ));

    await vi.advanceTimersByTimeAsync(0);

    const banner = await screen.findByTestId('proxmox-backups-collection-disabled-banner');
    expect(within(banner).getByRole('link', { name: 'Open Recovery settings' })).toHaveAttribute(
      'href',
      '/settings/system-recovery',
    );
  });

  it('hides Settings links for read-only/restricted viewers and explains global backup polling off on empty By date view', async () => {
    syncSessionPresentationPolicy(makeSessionPolicy({ readOnly: true, settingsAllowed: false }));

    fetchMock.mockImplementation(async (url) => {
      const pathname = new URL(String(url), 'https://pulse.invalid').pathname;
      if (pathname === '/api/backups/pve') {
        return json({
          data: { backupTasks: [], storageBackups: [], guestSnapshots: [] },
          meta: {
            totalBackupTasks: 0,
            totalStorageBackups: 0,
            totalGuestSnapshots: 0,
            collection: { pollingEnabled: false },
          },
        });
      }
      if (pathname === '/api/backups/pbs') {
        return json({
          data: { backups: [] },
          meta: {
            totalBackups: 0,
            collection: { pollingEnabled: false },
          },
        });
      }
      if (pathname === '/api/recovery/postures') {
        return json({ data: [], policy: protectionPolicy });
      }
      return json({});
    });

    render(() => (
      <Router>
        <Route
          path="/*"
          component={() => (
            <ProxmoxBackupsTable emptyIcon={<span />} workloads={[]} servers={[pbsMain]} />
          )}
        />
      </Router>
    ));

    await vi.advanceTimersByTimeAsync(0);

    const banner = await screen.findByTestId('proxmox-backups-collection-disabled-banner');
    expect(banner).toHaveTextContent('Backup polling is turned off.');
    expect(banner).not.toHaveTextContent('Open Recovery settings');
    expect(banner).not.toHaveTextContent('Open Infrastructure settings');

    const byDateTab = screen.getByRole('link', { name: 'By date' });
    await fireEvent.click(byDateTab);
    await vi.advanceTimersByTimeAsync(0);

    expect(document.body).toHaveTextContent(
      'Pulse is not polling Proxmox VE or PBS backups. Missing restore points do not mean no backups exist.',
    );
  });
});
