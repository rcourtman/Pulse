import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { Route, Router } from '@solidjs/router';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetCreateNonSuspendingQueryCacheForTest } from '@/hooks/createNonSuspendingQuery';
import { eventBus } from '@/stores/events';
import { syncSessionSettingsCapabilities } from '@/stores/sessionSettingsCapabilities';
import type { AlertConfig } from '@/types/alerts';
import type { SecurityStatusSettingsCapabilities } from '@/types/config';
import { protectionPolicy, protectionPosture } from '@/utils/__fixtures__/protectionPosture';
import {
  buildCoverageExclusionAlertConfig,
  coverageExclusionCandidateKeys,
} from '../proxmoxBackupCoverageExclusion';
import { ProxmoxBackupsTable } from '../ProxmoxBackupsTable';
import {
  BACKUP_IDENTITY_NOW,
  identityGuest,
  identityPBS,
  identitySnapshot,
} from '../__fixtures__/backupIdentity';
import { revealCoverageDetail } from '../__fixtures__/coverageDetail';

const api = vi.hoisted(() => ({
  fetch: vi.fn(),
  json: vi.fn(),
  width: 1200,
  orgId: 'default' as string | null,
}));
vi.mock('@/utils/apiClient', () => ({
  apiFetch: api.fetch,
  apiFetchJSON: api.json,
  getOrgID: () => api.orgId,
}));
vi.mock('@/hooks/useObservedElementWidth', () => ({
  useObservedElementWidth: () => ({ setElement: () => {}, width: () => api.width }),
}));

const baseAlertConfig = (): AlertConfig =>
  ({
    enabled: true,
    guestDefaults: {},
    nodeDefaults: {},
    storageDefault: { trigger: 85, clear: 80 },
    backupDefaults: {
      enabled: true,
      warningDays: 7,
      criticalDays: 14,
      freshHours: 24,
      staleHours: 72,
      alertOrphaned: true,
      ignoreVMIDs: [],
    },
    overrides: {},
  }) as unknown as AlertConfig;

describe('buildCoverageExclusionAlertConfig', () => {
  it('uses instance-scoped guest keys so identical VMIDs on two clusters never collide', () => {
    const eastPbsVm = {
      key: 'resource:east-pbs',
      resourceId: 'pve:east:vm:100',
      type: 'vm' as const,
      typeLabel: 'VM',
      vmid: '100',
      label: 'pbs-east (VM 100)',
      name: 'pbs-east',
      node: 'pve-e1',
      nativeNode: 'pve-e1',
      instance: 'east',
    };
    const westPbsVm = {
      ...eastPbsVm,
      key: 'resource:west-pbs',
      resourceId: 'pve:west:vm:100',
      label: 'pbs-west (VM 100)',
      name: 'pbs-west',
      node: 'pve-w1',
      nativeNode: 'pve-w1',
      instance: 'west',
    };

    expect(coverageExclusionCandidateKeys(eastPbsVm)).toEqual([
      'guest:east:100',
      'east:pve-e1:100',
      'pve:east:vm:100',
    ]);

    const afterExcludeEast = buildCoverageExclusionAlertConfig(baseAlertConfig(), eastPbsVm, true);
    expect(afterExcludeEast.overrides['guest:east:100']?.backup).toEqual({
      inheritEnabled: true,
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      excludeFromCoverage: true,
    });
    expect(afterExcludeEast.overrides['guest:west:100']).toBeUndefined();

    const afterIncludeWest = buildCoverageExclusionAlertConfig(afterExcludeEast, westPbsVm, false);
    expect(afterIncludeWest.overrides['guest:east:100']?.backup?.excludeFromCoverage).toBe(true);
  });

  it('prunes inheriting coverage exclusions after global toggle changes and keeps explicit switches unmarked', () => {
    const workload = {
      key: 'resource:pbs-vm',
      resourceId: 'pve:cluster-a:vm:201',
      type: 'vm' as const,
      typeLabel: 'VM',
      vmid: '201',
      label: 'pbs-vm (VM 201)',
      name: 'pbs-vm',
      node: 'pve1',
      nativeNode: 'pve1',
      instance: 'cluster-a',
    };

    const excluded = buildCoverageExclusionAlertConfig(baseAlertConfig(), workload, true);
    expect(excluded.overrides['guest:cluster-a:201']?.backup).toEqual({
      inheritEnabled: true,
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      excludeFromCoverage: true,
    });

    // Even if global backupDefaults.enabled flipped to false before re-including,
    // an inheriting exclusion-only override must prune cleanly.
    const globalOffConfig: AlertConfig = {
      ...excluded,
      backupDefaults: { ...excluded.backupDefaults!, enabled: false },
    };
    const included = buildCoverageExclusionAlertConfig(globalOffConfig, workload, false);
    expect(included.overrides['guest:cluster-a:201']).toBeUndefined();

    // Combining with an inheriting freshness override keeps inheritEnabled and syncs enabled.
    const withInheritingFreshness: AlertConfig = {
      ...baseAlertConfig(),
      backupDefaults: { ...baseAlertConfig().backupDefaults!, enabled: false },
      overrides: {
        'guest:cluster-a:201': {
          backup: {
            inheritEnabled: true,
            enabled: true,
            warningDays: 0,
            criticalDays: 0,
            freshHours: 168,
          },
        },
      },
    };
    const excludedWithFresh = buildCoverageExclusionAlertConfig(
      withInheritingFreshness,
      workload,
      true,
    );
    expect(excludedWithFresh.overrides['guest:cluster-a:201']?.backup).toEqual({
      inheritEnabled: true,
      enabled: false,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 168,
      excludeFromCoverage: true,
    });
    const includedWithFresh = buildCoverageExclusionAlertConfig(excludedWithFresh, workload, false);
    expect(includedWithFresh.overrides['guest:cluster-a:201']?.backup).toEqual({
      inheritEnabled: true,
      enabled: false,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 168,
    });
  });

  it('preserves existing threshold and backup settings when toggling and prunes empty overrides on re-include', () => {
    const workload = {
      key: 'resource:pbs-vm',
      resourceId: 'pve:cluster-a:vm:200',
      type: 'vm' as const,
      typeLabel: 'VM',
      vmid: '200',
      label: 'pbs-vm (VM 200)',
      name: 'pbs-vm',
      node: 'pve1',
      nativeNode: 'pve1',
      instance: 'cluster-a',
    };

    const withFreshness: AlertConfig = {
      ...baseAlertConfig(),
      overrides: {
        'guest:cluster-a:200': {
          note: 'PBS appliance',
          backup: {
            enabled: false,
            warningDays: 0,
            criticalDays: 0,
            freshHours: 168,
          },
        },
        'pve:cluster-a:vm:200': {
          backup: {
            enabled: true,
            warningDays: 0,
            criticalDays: 0,
            excludeFromCoverage: true,
          },
        },
      },
    };

    const excluded = buildCoverageExclusionAlertConfig(withFreshness, workload, true);
    expect(excluded.overrides['guest:cluster-a:200']).toEqual({
      note: 'PBS appliance',
      backup: {
        enabled: false,
        warningDays: 0,
        criticalDays: 0,
        freshHours: 168,
        excludeFromCoverage: true,
      },
    });

    const included = buildCoverageExclusionAlertConfig(excluded, workload, false);
    expect(included.overrides['guest:cluster-a:200']).toEqual({
      note: 'PBS appliance',
      backup: {
        enabled: false,
        warningDays: 0,
        criticalDays: 0,
        freshHours: 168,
      },
    });
    expect(included.overrides['pve:cluster-a:vm:200']).toBeUndefined();
  });
});

describe('ProxmoxBackupsTable Recovery Coverage exclusion and optional verification', () => {
  const appVm = {
    ...identityGuest('pve:cluster-a:vm:101', 'cluster-a', 'pve1'),
    name: 'app-01',
    proxmox: { vmid: 101, node: 'pve1', nodeName: 'pve1', instance: 'cluster-a' },
  };
  const pbsVm = {
    ...identityGuest('pve:cluster-a:vm:102', 'cluster-a', 'pve1'),
    name: 'pbs-appliance',
    proxmox: { vmid: 102, node: 'pve1', nodeName: 'pve1', instance: 'cluster-a' },
  };

  let alertConfig: AlertConfig;
  let putError: Error | null;

  beforeEach(() => {
    resetCreateNonSuspendingQueryCacheForTest();
    vi.clearAllMocks();
    api.width = 1200;
    api.orgId = 'default';
    alertConfig = baseAlertConfig();
    putError = null;
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: {
        infrastructureRead: true,
        alertPolicyWrite: true,
      } as SecurityStatusSettingsCapabilities,
    });
    window.history.replaceState({}, '', '/proxmox/backups/coverage');

    api.fetch.mockImplementation((url: string) => {
      const payload = url.includes('/api/backups/pbs')
        ? {
            backups: [
              identityPBS({
                id: 'pbs-app-101',
                vmid: '101',
                namespace: 'cluster-a',
                verified: false,
                backupTime: new Date(BACKUP_IDENTITY_NOW - 3_600_000).toISOString(),
              }),
            ],
          }
        : {
            backupTasks: [],
            storageBackups: [],
            guestSnapshots: [
              identitySnapshot({
                id: 'snap-pbs-102',
                vmid: 102,
                instance: 'cluster-a',
                node: 'pve1',
                time: new Date(BACKUP_IDENTITY_NOW - 7_200_000).toISOString(),
              }),
            ],
          };
      return Promise.resolve(
        new Response(JSON.stringify({ data: payload }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      );
    });

    api.json.mockImplementation((url: string, options?: RequestInit) => {
      if (url === '/api/alerts/config' && (!options?.method || options.method === 'GET')) {
        return Promise.resolve(alertConfig);
      }
      if (url === '/api/alerts/config' && options?.method === 'PUT') {
        if (putError) return Promise.reject(putError);
        alertConfig = { ...alertConfig, ...JSON.parse(options.body as string) };
        return Promise.resolve({ success: true });
      }
      if (url.startsWith('/api/recovery/postures')) {
        const isExcluded = Boolean(
          alertConfig.overrides['guest:cluster-a:102']?.backup?.excludeFromCoverage,
        );
        const appPosture = {
          ...protectionPosture(appVm.id),
          state: 'protected' as const,
          reason: 'recent' as const,
          verification: 'unverified' as const,
          explanation: 'A recent backup is available. Verification is optional on this PBS server.',
          providerStates: [
            {
              ...protectionPosture(appVm.id).providerStates[0],
              verificationExpected: false,
            },
          ],
        };
        const pbsPosture = isExcluded
          ? {
              ...protectionPosture(pbsVm.id),
              state: 'excluded' as const,
              reason: 'excluded' as const,
              coverage: 'complete' as const,
              explanation:
                'This resource is excluded from Recovery Coverage. Existing backup history is still shown.',
            }
          : {
              ...protectionPosture(pbsVm.id),
              state: 'unprotected' as const,
              reason: 'snapshots-only' as const,
              coverage: 'complete' as const,
              explanation:
                'Only guest snapshots were found. A snapshot is not a separate backup, so it does not count.',
            };
        return Promise.resolve({
          data: [appPosture, pbsPosture],
          policy: protectionPolicy,
        });
      }
      return Promise.resolve({});
    });
  });

  afterEach(() => {
    cleanup();
    syncSessionSettingsCapabilities(null);
  });

  const mountTable = () =>
    render(() => (
      <Router>
        <Route
          path="/proxmox/backups/:view?"
          component={() => <ProxmoxBackupsTable emptyIcon={<span />} workloads={[appVm, pbsVm]} />}
        />
      </Router>
    ));

  it('excludes and re-includes a workload from Coverage, preserves restore evidence, filters by Excluded, and surfaces optional verification', async () => {
    mountTable();

    await waitFor(() => {
      expect(screen.getByText('pbs-appliance')).toBeVisible();
      expect(screen.getByText('1 / 2')).toBeVisible();
    });

    // Check optional verification disclosure on app-01 (#5181)
    const appRow = screen.getByText('app-01').closest('tr')!;
    fireEvent.click(appRow);
    await waitFor(() => {
      expect(screen.getByTestId('proxmox-coverage-detail')).toBeVisible();
    });
    fireEvent.click(screen.getByRole('button', { name: /more details/i }));
    await waitFor(() => {
      expect(screen.getByText('Verification Optional')).toBeVisible();
    });

    // Expand pbs-appliance and exclude it from Recovery Coverage (#4909)
    const pbsRow = screen.getByText('pbs-appliance').closest('tr')!;
    fireEvent.click(pbsRow);
    const detail = await revealCoverageDetail(await screen.findByTestId('proxmox-coverage-detail'));
    const excludeButton = within(detail).getByRole('button', { name: 'Exclude from coverage' });
    fireEvent.click(excludeButton);

    await waitFor(() => {
      expect(screen.getByText('1 / 1')).toBeVisible();
      expect(screen.getByText('· 1 excluded')).toBeVisible();
    });
    expect(document.querySelector('[data-backup-verdict="protected"]')).not.toBeNull();
    expect(alertConfig.overrides['guest:cluster-a:102']?.backup?.excludeFromCoverage).toBe(true);

    // Existing snapshot evidence remains visible inside the excluded row drawer
    expect(
      screen
        .getByTestId('proxmox-coverage-detail')
        .querySelector('[data-coverage-evidence-point="snapshot:snap-pbs-102"]'),
    ).toBeVisible();

    // Filter to Excluded workloads
    fireEvent.click(screen.getByRole('button', { name: 'Excluded' }));
    await waitFor(() => {
      const rows = Array.from(document.querySelectorAll('tr[data-proxmox-backup-row="coverage"]'));
      expect(rows).toHaveLength(1);
      expect(rows[0]).toHaveTextContent('pbs-appliance');
    });

    // Re-include the workload in Recovery Coverage
    const includeButton = within(screen.getByTestId('proxmox-coverage-detail')).getByRole(
      'button',
      { name: 'Include in coverage' },
    );
    fireEvent.click(includeButton);

    await waitFor(() => {
      expect(screen.getByText('1 / 2')).toBeVisible();
    });
    expect(alertConfig.overrides['guest:cluster-a:102']).toBeUndefined();
  });

  it('keeps other rows from replacing an in-flight exclusion through the posture refresh', async () => {
    mountTable();
    const open = async (name: string) => {
      fireEvent.click((await screen.findByText(name)).closest('tr')!);
      const detail = revealCoverageDetail(await screen.findByTestId('proxmox-coverage-detail'));
      return within(detail).getByRole('button', { name: 'Exclude from coverage' });
    };
    const first = await open('pbs-appliance');
    const respond = api.json.getMockImplementation()!;
    let finishWrite: () => void;
    let finishRefresh: () => void;
    api.json.mockImplementation(async (url: string, options?: RequestInit) => {
      if (options?.method === 'PUT' && !finishWrite) {
        await new Promise<void>((resolve) => {
          finishWrite = resolve;
        });
      }
      if (url.startsWith('/api/recovery/postures') && !finishRefresh) {
        await new Promise<void>((resolve) => {
          finishRefresh = resolve;
        });
      }
      return respond(url, options);
    });

    fireEvent.click(first);
    await waitFor(() => expect(finishWrite).toBeDefined());
    expect(first).toHaveAttribute('aria-busy', 'true');
    const other = await open('app-01');
    expect(other).toBeDisabled();
    expect(other).not.toHaveAttribute('aria-busy');
    expect(screen.getByText('Saving another row…')).toBeVisible();
    const calls = api.json.mock.calls.length;
    fireEvent.click(other);
    expect(api.json.mock.calls).toHaveLength(calls);

    alertConfig.enabled = false;
    finishWrite!();
    await waitFor(() => expect(finishRefresh).toBeDefined());
    expect(other).toBeDisabled();
    finishRefresh!();
    await waitFor(() => expect(other).toBeEnabled());
    fireEvent.click(other);
    await waitFor(() => {
      expect(alertConfig.overrides['guest:cluster-a:101']?.backup?.excludeFromCoverage).toBe(true);
    });
    expect(alertConfig.overrides['guest:cluster-a:102']?.backup?.excludeFromCoverage).toBe(true);
    expect(alertConfig.enabled).toBe(false);
    const writes = api.json.mock.calls.filter(([, options]) => options?.method === 'PUT');
    expect(writes.map(([, options]) => Object.keys(JSON.parse(options.body)))).toEqual([
      ['overrides'],
      ['overrides'],
    ]);
  });

  it('hides the exclude button when the session lacks alert-policy write permission and reports save errors clearly', async () => {
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: {
        infrastructureRead: false,
        alertPolicyWrite: false,
      } as SecurityStatusSettingsCapabilities,
    });
    mountTable();

    await waitFor(() => {
      expect(screen.getByText('pbs-appliance')).toBeVisible();
    });
    fireEvent.click(screen.getByText('pbs-appliance').closest('tr')!);
    const detail = await revealCoverageDetail(await screen.findByTestId('proxmox-coverage-detail'));
    expect(within(detail).queryByRole('button', { name: 'Exclude from coverage' })).toBeNull();

    // Restore write permission and verify failed save shows an alert notice
    cleanup();
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: {
        infrastructureRead: true,
        alertPolicyWrite: true,
      } as SecurityStatusSettingsCapabilities,
    });
    putError = new Error('Forbidden');
    mountTable();

    await waitFor(() => {
      expect(screen.getByText('pbs-appliance')).toBeVisible();
    });
    fireEvent.click(screen.getByText('pbs-appliance').closest('tr')!);
    const writableDetail = await revealCoverageDetail(
      await screen.findByTestId('proxmox-coverage-detail'),
    );
    fireEvent.click(within(writableDetail).getByRole('button', { name: 'Exclude from coverage' }));

    await waitFor(() => {
      expect(
        within(screen.getByTestId('proxmox-coverage-detail')).getByRole('alert'),
      ).toHaveTextContent('Could not update Recovery Coverage exclusion. Forbidden');
    });
    putError = null;
    const retry = within(writableDetail).getByRole('button', { name: 'Exclude from coverage' });
    expect(retry).toBeEnabled();
    fireEvent.click(retry);
    await waitFor(() => expect(screen.getByText('· 1 excluded')).toBeVisible());
    expect(document.querySelector('[data-coverage-exclusion-error]')).toBeNull();
  });

  it('binds exclusion reads/writes to the active organization and aborts PUT if organization switches mid-flight', async () => {
    api.orgId = 'org-alpha';
    mountTable();

    await waitFor(() => {
      expect(screen.getByText('pbs-appliance')).toBeVisible();
    });
    const respond = api.json.getMockImplementation()!;
    let resolveConfigRead!: (value: AlertConfig) => void;
    api.json.mockImplementation((url: string, options?: RequestInit) => {
      if (url === '/api/alerts/config' && (!options?.method || options.method === 'GET')) {
        return new Promise<AlertConfig>((resolve) => {
          resolveConfigRead = resolve;
        });
      }
      return respond(url, options);
    });

    fireEvent.click(screen.getByText('pbs-appliance').closest('tr')!);
    const detail = await revealCoverageDetail(await screen.findByTestId('proxmox-coverage-detail'));
    const excludeButton = within(detail).getByRole('button', { name: 'Exclude from coverage' });
    fireEvent.click(excludeButton);

    await waitFor(() => expect(resolveConfigRead).toBeDefined());
    expect(api.json).toHaveBeenCalledWith(
      '/api/alerts/config',
      expect.objectContaining({
        expectedOrgID: 'org-alpha',
        retry: false,
        cache: 'no-store',
      }),
    );

    // Switch organization before GET /api/alerts/config resolves: PUT must never run.
    api.orgId = 'org-beta';
    eventBus.emit('org_switched', 'org-beta');
    resolveConfigRead(alertConfig);
    await Promise.resolve();
    await Promise.resolve();

    const writes = api.json.mock.calls.filter(([, options]) => options?.method === 'PUT');
    expect(writes).toHaveLength(0);
    await waitFor(() => {
      expect(
        within(screen.getByTestId('proxmox-coverage-detail')).getByRole('button', {
          name: 'Exclude from coverage',
        }),
      ).toBeEnabled();
    });

    // Toggling again in org-beta binds both GET and PUT to org-beta and refreshes alertsActivation.
    api.json.mockImplementation(respond);
    api.json.mockClear();
    fireEvent.click(
      within(screen.getByTestId('proxmox-coverage-detail')).getByRole('button', {
        name: 'Exclude from coverage',
      }),
    );
    await waitFor(() => expect(screen.getByText('· 1 excluded')).toBeVisible());
    expect(api.json).toHaveBeenCalledWith(
      '/api/alerts/config',
      expect.objectContaining({
        expectedOrgID: 'org-beta',
        retry: false,
        method: 'PUT',
      }),
    );
    const configReads = api.json.mock.calls.filter(
      ([url, options]) =>
        url === '/api/alerts/config' && (!options?.method || options.method === 'GET'),
    );
    expect(configReads.length).toBeGreaterThanOrEqual(2);
  });

  it('shows Verification Optional only for PBS providers with verificationExpected false, not PVE', async () => {
    const respond = api.json.getMockImplementation()!;
    api.json.mockImplementation((url: string, options?: RequestInit) => {
      if (url.startsWith('/api/recovery/postures')) {
        const baseProvider = protectionPosture(appVm.id).providerStates[0];
        return Promise.resolve({
          data: [
            {
              ...protectionPosture(appVm.id),
              state: 'protected' as const,
              reason: 'recent' as const,
              verification: 'unverified' as const,
              providerStates: [
                {
                  ...baseProvider,
                  provider: 'proxmox-pbs',
                  scope: 'pbs-s3',
                  verificationExpected: false,
                },
                {
                  ...baseProvider,
                  provider: 'proxmox-pbs',
                  scope: 'pbs-local',
                  verificationExpected: true,
                },
                {
                  ...baseProvider,
                  provider: 'proxmox-pve',
                  source: 'pve-backup-enumeration',
                  scope: 'pve-main',
                  verificationExpected: false,
                },
              ],
            },
          ],
          policy: protectionPolicy,
        });
      }
      return respond(url, options);
    });

    mountTable();
    await waitFor(() => expect(screen.getByText('app-01')).toBeVisible());

    fireEvent.click(screen.getByText('app-01').closest('tr')!);
    const detail = await revealCoverageDetail(await screen.findByTestId('proxmox-coverage-detail'));

    const optionalLabels = within(detail).getAllByText('Verification Optional');
    expect(optionalLabels).toHaveLength(1);
    const pbsOptionalRow = optionalLabels[0].closest('tr') ?? optionalLabels[0].parentElement!;
    expect(pbsOptionalRow).toHaveTextContent('Scope pbs-s3');

    const pveScope = within(detail).getByText('Scope pve-main');
    expect(pveScope.closest('tr') ?? pveScope.parentElement!).not.toHaveTextContent(
      'Verification Optional',
    );
    const pbsRequiredScope = within(detail).getByText('Scope pbs-local');
    expect(pbsRequiredScope.closest('tr') ?? pbsRequiredScope.parentElement!).not.toHaveTextContent(
      'Verification Optional',
    );
  });
});
