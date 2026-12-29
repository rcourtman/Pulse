import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import {
  clearResourceOperatorState,
  getResourceOperatorState,
  setResourceOperatorState,
  type ResourceOperatorState,
} from '@/api/resourceOperatorState';
import { notifyResourceOperatorStateChanged } from '@/api/resourceOperatorStateEvents';
import { eventBus } from '@/stores/events';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { Resource } from '@/types/resource';
import { apiFetchJSON, setOrgID } from '@/utils/apiClient';
import { ProxmoxBackupServersTable } from '../ProxmoxBackupServersTable';

vi.mock('@/utils/apiClient', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/utils/apiClient')>();
  return {
    ...actual,
    apiFetchJSON: vi.fn(),
  };
});

const makeApiOnlyPbs = (id = 'pbs:remote-backup', name = 'Remote Backup'): Resource =>
  ({
    id,
    type: 'pbs',
    name,
    displayName: name,
    platformId: id,
    platformType: 'proxmox-pbs',
    sourceType: 'api',
    status: 'online',
    lastSeen: 1_700_000_000_000,
    pbs: {
      instanceId: id,
      nodeName: 'remote-pbs',
      version: '3.2.1',
      connectionHealth: 'healthy',
      datastores: [
        {
          name: 'offsite-store',
          total: 1_000_000,
          used: 400_000,
          available: 600_000,
          usagePercent: 40,
        },
      ],
    },
    platformData: {
      sources: ['pbs'],
      pbs: { instanceId: id, hostname: 'remote-pbs', datastoreCount: 1 },
    },
  }) as Resource;

describe('ProxmoxBackupServersTable operator monitoring controls', () => {
  const apiFetchJSONMock = vi.mocked(apiFetchJSON);

  beforeEach(() => {
    apiFetchJSONMock.mockReset();
    setOrgID('default');
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: undefined,
    });
  });

  afterEach(() => {
    cleanup();
  });

  it('surfaces a muted API-only PBS server on the server header and disclosure, and resumes normal monitoring while preserving other overrides', async () => {
    const mutedState: ResourceOperatorState = {
      canonicalId: 'pbs:remote-backup',
      monitoringMode: 'muted',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: true,
      note: 'Remote offsite server',
      setAt: '2026-12-13T05:00:00Z',
    };
    const normalState: ResourceOperatorState = {
      ...mutedState,
      monitoringMode: 'normal',
      setAt: '2026-12-13T07:05:00Z',
    };

    apiFetchJSONMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === '/api/resources/pbs%3Aremote-backup/operator-state?view=lookup') {
        return { configured: true, state: mutedState };
      }
      if (url === '/api/resources/pbs%3Aremote-backup/operator-state' && init?.method === 'PUT') {
        return normalState;
      }
      throw new Error(`Unexpected request: ${url}`);
    });

    const { container } = render(() => <ProxmoxBackupServersTable servers={[makeApiOnlyPbs()]} />);

    const header = container.querySelector<HTMLElement>(
      '[data-backup-server-group="Remote Backup"]',
    )!;
    expect(await within(header).findByText('Alerts muted')).toBeInTheDocument();
    const resumeButton = within(header).getByRole('button', {
      name: 'Resume normal monitoring for Remote Backup',
    });
    expect(resumeButton).toHaveTextContent('Resume monitoring');

    // Expanding the datastore row also surfaces the muted state and monitoring hint.
    fireEvent.click(
      screen.getByRole('button', {
        name: 'Expand details for Remote Backup · datastore offsite-store',
      }),
    );
    expect(
      screen.getByText('Remote Backup · Alerts muted · CPU, memory, network, disk, monitoring'),
    ).toBeInTheDocument();

    // Clicking Resume monitoring sends PUT with normal mode while preserving note and remediation lock.
    fireEvent.click(resumeButton);
    await waitFor(() => expect(within(header).queryByText('Alerts muted')).not.toBeInTheDocument());
    const putCall = apiFetchJSONMock.mock.calls.find(
      ([url, init]) =>
        url === '/api/resources/pbs%3Aremote-backup/operator-state' && init?.method === 'PUT',
    );
    expect(putCall).toBeDefined();
    expect(JSON.parse(putCall![1]!.body as string)).toMatchObject({
      monitoringMode: 'normal',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: true,
      note: 'Remote offsite server',
    });
    expect(
      screen.getByText('Remote Backup · CPU, memory, network, disk, monitoring'),
    ).toBeInTheDocument();
  });

  it('hides quick resume in read-only sessions and for retired servers while keeping the status badge visible', async () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: true,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: undefined,
    });
    apiFetchJSONMock.mockResolvedValue({
      configured: true,
      state: {
        canonicalId: 'pbs:remote-backup',
        monitoringMode: 'muted',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        setAt: '2026-12-13T05:00:00Z',
      },
    });

    const { container } = render(() => <ProxmoxBackupServersTable servers={[makeApiOnlyPbs()]} />);
    const header = container.querySelector<HTMLElement>(
      '[data-backup-server-group="Remote Backup"]',
    )!;
    expect(await within(header).findByText('Alerts muted')).toBeInTheDocument();
    expect(
      within(header).queryByRole('button', { name: /Resume normal monitoring/i }),
    ).not.toBeInTheDocument();

    cleanup();
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: false,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: undefined,
    });
    apiFetchJSONMock.mockResolvedValue({
      configured: true,
      state: {
        canonicalId: 'pbs:remote-backup',
        monitoringMode: 'muted',
        lifecycleState: 'retired',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        setAt: '2026-12-13T05:00:00Z',
      },
    });

    const retiredView = render(() => <ProxmoxBackupServersTable servers={[makeApiOnlyPbs()]} />);
    const retiredHeader = retiredView.container.querySelector<HTMLElement>(
      '[data-backup-server-group="Remote Backup"]',
    )!;
    expect(await within(retiredHeader).findByText('Retired')).toBeInTheDocument();
    expect(
      within(retiredHeader).queryByRole('button', { name: /Resume normal monitoring/i }),
    ).not.toBeInTheDocument();
  });

  it('syncs the server header badge immediately when operator state is changed or cleared elsewhere', async () => {
    apiFetchJSONMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url.endsWith('?view=lookup')) {
        return { configured: false };
      }
      if (init?.method === 'PUT') {
        return {
          canonicalId: 'pbs:remote-backup',
          monitoringMode: 'muted',
          lifecycleState: 'active',
          intentionallyOffline: false,
          neverAutoRemediate: false,
          setAt: '2026-12-13T07:10:00Z',
        } satisfies ResourceOperatorState;
      }
      if (init?.method === 'DELETE') {
        return undefined;
      }
      throw new Error(`Unexpected request: ${url}`);
    });

    const { container } = render(() => <ProxmoxBackupServersTable servers={[makeApiOnlyPbs()]} />);
    await waitFor(() =>
      expect(apiFetchJSONMock).toHaveBeenCalledWith(
        '/api/resources/pbs%3Aremote-backup/operator-state?view=lookup',
        { expectedOrgID: 'default', cache: 'no-store' },
      ),
    );
    const header = container.querySelector<HTMLElement>(
      '[data-backup-server-group="Remote Backup"]',
    )!;
    expect(within(header).queryByText('Alerts muted')).not.toBeInTheDocument();

    // Mutate through the shared API helper (as Manage tab or alert card would).
    await setResourceOperatorState('pbs:remote-backup', {
      monitoringMode: 'muted',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: false,
    });
    expect(await within(header).findByText('Alerts muted')).toBeInTheDocument();

    await clearResourceOperatorState('pbs:remote-backup');
    await waitFor(() => expect(within(header).queryByText('Alerts muted')).not.toBeInTheDocument());
    expect(getResourceOperatorState).toBeTypeOf('function');
  });

  it('binds expectedOrgID, ignores cross-org updates, and resets PBS operator badges on org switch', async () => {
    setOrgID('org-a');
    const mutedState: ResourceOperatorState = {
      canonicalId: 'pbs:remote-backup',
      monitoringMode: 'muted',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: false,
      setAt: '2026-12-29T05:00:00Z',
    };
    apiFetchJSONMock.mockImplementation(async (_url: string, init?: { expectedOrgID?: string }) => {
      if (init?.expectedOrgID === 'org-a') {
        return { configured: true, state: mutedState };
      }
      return { configured: false };
    });

    const { container } = render(() => <ProxmoxBackupServersTable servers={[makeApiOnlyPbs()]} />);
    const header = container.querySelector<HTMLElement>(
      '[data-backup-server-group="Remote Backup"]',
    )!;
    expect(await within(header).findByText('Alerts muted')).toBeInTheDocument();

    // Cross-org clear must not disturb org-a's badge.
    notifyResourceOperatorStateChanged('pbs:remote-backup', null, 'org-b');
    expect(within(header).getByText('Alerts muted')).toBeInTheDocument();

    // Switching org clears org-a's badge and re-fetches under org-b.
    setOrgID('org-b');
    eventBus.emit('org_switched', 'org-b');
    await waitFor(() =>
      expect(apiFetchJSONMock).toHaveBeenCalledWith(
        '/api/resources/pbs%3Aremote-backup/operator-state?view=lookup',
        { expectedOrgID: 'org-b', cache: 'no-store' },
      ),
    );
    expect(within(header).queryByText('Alerts muted')).not.toBeInTheDocument();
  });
});
