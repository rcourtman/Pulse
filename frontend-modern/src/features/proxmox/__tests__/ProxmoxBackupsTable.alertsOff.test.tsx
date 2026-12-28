import { Route, Router } from '@solidjs/router';
import { cleanup, render, screen } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import type { AlertConfig } from '@/types/alerts';
import type { Resource } from '@/types/resource';

import { ProxmoxBackupsTable } from '../ProxmoxBackupsTable';

const state = vi.hoisted(() => ({ config: null as unknown, canOpenSettings: true }));

vi.mock('@/utils/apiClient', () => ({
  apiFetch: () =>
    Promise.resolve(
      new Response(
        JSON.stringify({
          data: { guestSnapshots: [], storageBackups: [], backupTasks: [], backups: [] },
          meta: {},
        }),
      ),
    ),
  apiFetchJSON: () => Promise.resolve({ data: [] }),
}));
vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({ config: () => state.config }),
}));
vi.mock('@/stores/sessionSettingsCapabilities', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/stores/sessionSettingsCapabilities')>()),
  sessionCanAccessAlertPolicyConfiguration: () => state.canOpenSettings,
}));

const guest = {
  id: 'vm-100',
  type: 'vm',
  name: 'web',
  displayName: 'web',
  status: 'running',
  platformType: 'proxmox-pve',
  lastSeen: Date.now(),
  proxmox: { instance: 'home', nodeName: 'pmx1', vmid: 100 },
} as unknown as Resource;

const mount = async (config: Partial<AlertConfig> | null) => {
  state.config = config;
  render(() => (
    <Router>
      <Route
        path="/*"
        component={() => (
          <ProxmoxBackupsTable workloads={[guest]} servers={[]} emptyIcon={<span />} />
        )}
      />
    </Router>
  ));
  await screen.findByText('Backup health');
};
const hint = () => document.querySelector('[data-backup-alerts-off]');
const off = { enabled: false } as AlertConfig['backupDefaults'];

describe('ProxmoxBackupsTable backup alerts hint', () => {
  beforeEach(() => {
    state.canOpenSettings = true;
    resetCreateNonSuspendingQueryCacheForTest();
  });
  afterEach(cleanup);

  it('says backup alerts are off and links to the setting', async () => {
    await mount({ enabled: true, backupDefaults: off, overrides: {} });
    expect(hint()).toHaveTextContent('Backup alerts are off.');
    expect(screen.getByRole('link', { name: 'Open backup alert settings' })).toHaveAttribute(
      'href',
      '/alerts/thresholds/proxmox#backups',
    );
  });

  it('leaves the link out for a session that cannot open the setting', async () => {
    state.canOpenSettings = false;
    await mount({ enabled: true, backupDefaults: off, overrides: {} });
    expect(hint()).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Open backup alert settings' })).toBeNull();
  });

  it('says backup alerts are off when overrides only inherit the disabled global switch', async () => {
    await mount({
      enabled: true,
      backupDefaults: off,
      overrides: {
        'guest:home:100': {
          backup: {
            inheritEnabled: true,
            enabled: true,
            warningDays: 0,
            criticalDays: 0,
            excludeFromCoverage: true,
          },
        },
      },
    });
    expect(hint()).toHaveTextContent('Backup alerts are off.');
  });

  it.each([
    ['the setting is unread', null],
    ['backup alerts are on', { enabled: true, backupDefaults: { ...off!, enabled: true } }],
    [
      'one guest has its own turned on',
      { enabled: true, backupDefaults: off, overrides: { 'vm-1': { backup: { enabled: true } } } },
    ],
    ['all alerts are off', { enabled: false, backupDefaults: off }],
  ])('says nothing when %s', async (_name, config) => {
    await mount(config as Partial<AlertConfig> | null);
    expect(hint()).toBeNull();
  });
});
