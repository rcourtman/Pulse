import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { AlertIntentPoliciesAPI, type AlertIntentPolicyDocument } from '@/api/alertIntentPolicies';
import {
  getResourceOperatorState,
  setResourceOperatorState,
  type ResourceOperatorState,
} from '@/api/resourceOperatorState';
import { notifyResourceOperatorStateChanged } from '@/api/resourceOperatorStateEvents';
import { syncSessionPresentationPolicy } from '@/stores/sessionPresentationPolicy';
import type { Resource } from '@/types/resource';
import { setOrgID } from '@/utils/apiClient';
import { AlertIntentPolicyPanel } from '../AlertIntentPolicyPanel';

vi.mock('@/api/alertIntentPolicies', () => ({
  AlertIntentPoliciesAPI: {
    get: vi.fn(),
    update: vi.fn(),
    preview: vi.fn(),
  },
}));

vi.mock('@/api/resourceOperatorState', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/resourceOperatorState')>();
  return {
    ...actual,
    getResourceOperatorState: vi.fn().mockResolvedValue(null),
    setResourceOperatorState: vi.fn(),
  };
});

const baseDocument = (): AlertIntentPolicyDocument => ({
  schemaVersion: 1,
  revision: 0,
  defaults: {
    'state.offline': {
      graceSeconds: 30,
      honorOperatorState: true,
      backupOffline: { enabled: true, postGraceSeconds: 60, maxDeferralSeconds: 3600 },
    },
  },
  resourceTypes: {},
  resources: {},
});

const resource: Resource = {
  id: 'vm-canonical',
  type: 'vm',
  name: 'database',
  displayName: 'database',
  platformId: 'node-a',
  platformType: 'proxmox-pve',
  sourceType: 'api',
  status: 'running',
  lastSeen: Date.now(),
};

const dockerHost = (sourceId: string, type: Resource['type'] = 'docker-host'): Resource =>
  ({
    id: `agent-${sourceId}`,
    type,
    name: 'dock',
    displayName: 'dock',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: Date.now(),
    docker: { hostname: 'dock', hostSourceId: sourceId, runtime: 'docker' },
  }) as unknown as Resource;

describe('AlertIntentPolicyPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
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
    vi.mocked(getResourceOperatorState).mockResolvedValue(null);
    vi.mocked(AlertIntentPoliciesAPI.get).mockResolvedValue(baseDocument());
    vi.mocked(AlertIntentPoliciesAPI.update).mockImplementation(async (document) => ({
      ...document,
      revision: document.revision + 1,
    }));
    vi.mocked(AlertIntentPoliciesAPI.preview).mockResolvedValue({
      resourceId: resource.id,
      resourceType: resource.type,
      signal: 'state.offline',
      status: 'pending_grace',
      reason: 'grace_period',
      effective: {
        graceSeconds: 30,
        honorOperatorState: true,
        sources: { graceSeconds: 'defaults.state.offline' },
        explicit: true,
      },
      remainingSeconds: 30,
      contexts: [],
      warnings: [],
    });
  });

  afterEach(() => cleanup());

  it('tells same-named Docker hosts apart in the resource picker', async () => {
    render(() => (
      <AlertIntentPolicyPanel
        resources={[
          dockerHost('proxmox-lxc-docker:lab:pve1:200'),
          dockerHost('proxmox-lxc-docker:site:pve2:300'),
          resource,
          {
            ...resource,
            id: 'container-1',
            type: 'app-container',
            name: 'nginx',
            displayName: 'nginx',
            docker: { hostname: 'dock', hostSourceId: 'proxmox-lxc-docker:lab:pve1:200' },
          } as unknown as Resource,
        ]}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    fireEvent.click(await screen.findByLabelText('Resource'));
    await screen.findByRole('option', { name: 'dock (lab) · docker-host' });
    expect(screen.getByRole('option', { name: 'dock (site) · docker-host' })).toBeInTheDocument();
    expect(screen.getByRole('option', { name: 'database · vm' })).toBeInTheDocument();
    expect(screen.getByRole('option', { name: 'nginx · app-container' })).toBeInTheDocument();
  });

  it('counts a machine agent that also runs Docker as a Docker host in the picker', async () => {
    const withAddress = (host: Resource, address: string): Resource => ({
      ...host,
      identity: { ips: [address] } as Resource['identity'],
    });
    render(() => (
      <AlertIntentPolicyPanel
        resources={[
          withAddress(dockerHost('machine-home', 'agent'), '192.168.1.50'),
          withAddress(dockerHost('machine-work', 'agent'), '10.20.0.7'),
        ]}
      />
    ));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    fireEvent.click(await screen.findByLabelText('Resource'));
    await screen.findByRole('option', { name: 'dock (192.168.1.50) · agent' });
    expect(screen.getByRole('option', { name: 'dock (10.20.0.7) · agent' })).toBeInTheDocument();
  });

  it('selects the first canonical resource when inventory arrives after policy load', async () => {
    const [resources, setResources] = createSignal<Resource[]>([]);
    render(() => <AlertIntentPolicyPanel resources={resources()} />);

    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    setResources([resource]);
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    expect(await screen.findByLabelText('Resource')).toHaveValue('database · vm');
  });

  it('opens directly on a row-selected resource and signal', async () => {
    render(() => (
      <AlertIntentPolicyPanel
        resources={[resource]}
        selectionTarget={{
          resourceId: resource.id,
          signal: 'metric.memory',
          requestId: 1,
        }}
      />
    ));

    expect(await screen.findByRole('button', { name: 'Hide policies' })).toBeInTheDocument();
    expect(screen.getByLabelText('Resource')).toHaveValue('database · vm');
    expect(screen.getByLabelText('Signal')).toHaveValue('metric.memory');
  });

  it('keeps a row-selected machine sensor that the resource list does not hold', async () => {
    const sensorId = 'agent:host-1/sensor:6170706c65736d632d6973612d303330302f74656d7031';
    render(() => (
      <AlertIntentPolicyPanel
        resources={[resource]}
        selectionTarget={{
          resourceId: sensorId,
          signal: 'metric.temperature',
          label: 'TB0T · macbook-pve',
          requestId: 1,
        }}
      />
    ));

    expect(await screen.findByRole('button', { name: 'Hide policies' })).toBeInTheDocument();
    const select = screen.getByLabelText('Resource');
    expect(select).toHaveValue('TB0T · macbook-pve');
    expect(screen.getByLabelText('Signal')).toHaveValue('metric.temperature');
    expect(screen.getByRole('button', { name: 'Preview current policy' })).toBeDisabled();
    expect(
      screen.getByText('Preview is available for listed resources, not machine disks or sensors.'),
    ).toBeInTheDocument();

    fireEvent.input(await screen.findByLabelText(/^Wait before alerting \(seconds\)/), {
      target: { value: '600' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save override' }));

    await waitFor(() => expect(AlertIntentPoliciesAPI.update).toHaveBeenCalledTimes(1));
    const saved = vi.mocked(AlertIntentPoliciesAPI.update).mock.calls[0][0];
    expect(saved.resources?.[sensorId]?.['metric.temperature']).toEqual({ graceSeconds: 600 });
  });

  it('does not replay a row handoff when the resource list changes', async () => {
    const sensorId = 'agent:host-1/sensor:6162';
    const [resources, setResources] = createSignal<Resource[]>([resource]);
    render(() => (
      <AlertIntentPolicyPanel
        resources={resources()}
        selectionTarget={{
          resourceId: sensorId,
          signal: 'metric.temperature',
          label: 'TB0T · macbook-pve',
          requestId: 1,
        }}
      />
    ));

    fireEvent.click(await screen.findByLabelText('Resource'));
    fireEvent.click(screen.getByRole('option', { name: 'database · vm' }));
    fireEvent.change(screen.getByLabelText('Signal'), { target: { value: 'metric.cpu' } });
    setResources([resource, { ...resource, id: 'vm-other', name: 'other', displayName: 'other' }]);

    await waitFor(() => expect(screen.getByLabelText('Resource')).toHaveValue('database · vm'));
    expect(screen.getByLabelText('Signal')).toHaveValue('metric.cpu');
  });

  it('saves field-level resource overrides without disabling inherited policy', async () => {
    render(() => <AlertIntentPolicyPanel resources={[resource]} />);

    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));
    const grace = await screen.findByLabelText(/^Wait before alerting \(seconds\)/);
    expect(grace).toHaveValue(null);
    expect(screen.getByLabelText('Maintenance and muting')).toHaveValue('inherit');
    expect(screen.getByLabelText('During backups')).toHaveValue('inherit');

    fireEvent.input(grace, { target: { value: '75' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save override' }));

    await waitFor(() => expect(AlertIntentPoliciesAPI.update).toHaveBeenCalledTimes(1));
    const saved = vi.mocked(AlertIntentPoliciesAPI.update).mock.calls[0][0];
    expect(saved.resources?.[resource.id]?.['state.offline']).toEqual({ graceSeconds: 75 });
  });

  it('stores the powered-off default on the guest resource type', async () => {
    render(() => <AlertIntentPolicyPanel resources={[resource]} />);

    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));
    const tolerance = await screen.findByLabelText(
      /^VM \/ container powered-off tolerance \(seconds\)/,
    );
    expect(tolerance).toHaveValue(30);
    fireEvent.input(tolerance, { target: { value: '300' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }));

    await waitFor(() => expect(AlertIntentPoliciesAPI.update).toHaveBeenCalledTimes(1));
    const saved = vi.mocked(AlertIntentPoliciesAPI.update).mock.calls[0][0];
    expect(saved.resourceTypes?.guest?.['state.offline']).toEqual(
      expect.objectContaining({
        graceSeconds: 300,
        honorOperatorState: true,
        backupOffline: { enabled: true, postGraceSeconds: 60, maxDeferralSeconds: 3600 },
      }),
    );
  });

  it('preserves explicit zero and rejects non-integer overrides locally', async () => {
    render(() => <AlertIntentPolicyPanel resources={[resource]} />);

    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));
    const grace = await screen.findByLabelText(/^Wait before alerting \(seconds\)/);

    fireEvent.input(grace, { target: { value: '0' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save override' }));
    await waitFor(() => expect(AlertIntentPoliciesAPI.update).toHaveBeenCalledTimes(1));
    expect(
      vi.mocked(AlertIntentPoliciesAPI.update).mock.calls[0][0].resources?.[resource.id]?.[
        'state.offline'
      ],
    ).toEqual({ graceSeconds: 0 });

    vi.mocked(AlertIntentPoliciesAPI.update).mockClear();
    fireEvent.input(grace, { target: { value: '1.5' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save override' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Wait before alerting must be a whole number of seconds.',
    );
    expect(AlertIntentPoliciesAPI.update).not.toHaveBeenCalled();
  });

  it('previews the selected canonical resource with readable status, contexts, and warnings', async () => {
    vi.mocked(AlertIntentPoliciesAPI.preview).mockResolvedValueOnce({
      resourceId: resource.id,
      resourceType: resource.type,
      signal: 'incident.availability',
      status: 'pending_grace',
      reason: 'grace_period',
      effective: {
        graceSeconds: 300,
        honorOperatorState: true,
        sources: { graceSeconds: 'defaults.incident.availability' },
        explicit: true,
      },
      remainingSeconds: 245,
      contexts: [
        {
          kind: 'operator_state',
          active: true,
          evidence: 'Planned patch window',
          expiresAt: '2026-12-06T14:00:00Z',
        },
      ],
      warnings: ['Availability probe failure thresholds are evaluated before alert grace.'],
    });
    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    const toggle = screen.getByRole('button', { name: 'Configure policies' });
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(toggle).toHaveAttribute('aria-controls');
    expect(
      screen.getByText('Guests wait 30s · Quiet during maintenance · Waits longer during backups'),
    ).toBeInTheDocument();

    fireEvent.click(toggle);
    expect(screen.getByRole('button', { name: 'Hide policies' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    fireEvent.change(screen.getByLabelText('Signal'), {
      target: { value: 'incident.availability' },
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Preview current policy' }));

    await waitFor(() =>
      expect(AlertIntentPoliciesAPI.preview).toHaveBeenCalledWith(
        expect.objectContaining({
          resourceId: resource.id,
          resourceType: resource.type,
          signal: 'incident.availability',
          conditionActive: true,
        }),
        { expectedOrgID: 'default', retry: false },
      ),
    );
    expect(await screen.findByText('Would wait before alerting')).toBeInTheDocument();
    expect(screen.getByText('Wait applies · 5m wait')).toBeInTheDocument();
    expect(screen.getByText(/Monitoring mode: Planned patch window/)).toBeInTheDocument();
    expect(
      screen.getByText('Availability probe failure thresholds are evaluated before alert grace.'),
    ).toBeInTheDocument();
  });

  it('warns when the override form has unsaved edits relative to the saved preview policy', async () => {
    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    expect(
      screen.queryByText(
        'Preview checks the saved policy. Save override first to preview your edits.',
      ),
    ).not.toBeInTheDocument();

    const grace = await screen.findByLabelText(/^Wait before alerting \(seconds\)/);
    fireEvent.input(grace, { target: { value: '120' } });

    expect(
      screen.getByText(
        'Preview checks the saved policy. Save override first to preview your edits.',
      ),
    ).toBeInTheDocument();
  });

  it('recovers from an initial policy load failure via Retry instead of staying stuck loading', async () => {
    vi.mocked(AlertIntentPoliciesAPI.get)
      .mockRejectedValueOnce(new Error('Store temporarily unavailable'))
      .mockResolvedValueOnce(baseDocument());

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('Store temporarily unavailable');

    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));
    expect(screen.queryByText('Loading alert delays…')).not.toBeInTheDocument();
    expect(screen.getByText('Alert delays are unavailable until they load.')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByLabelText(/^Wait before alerting \(seconds\)/)).toBeInTheDocument();
    expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(2);
  });

  it('guards destructive override removal behind inline confirmation', async () => {
    vi.mocked(AlertIntentPoliciesAPI.get).mockResolvedValueOnce({
      ...baseDocument(),
      resources: {
        [resource.id]: {
          'state.offline': { graceSeconds: 180 },
        },
      },
    });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    fireEvent.click(await screen.findByRole('button', { name: 'Remove override' }));
    expect(AlertIntentPoliciesAPI.update).not.toHaveBeenCalled();
    expect(screen.getByRole('region', { name: 'Confirm override removal' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(
      screen.queryByRole('region', { name: 'Confirm override removal' }),
    ).not.toBeInTheDocument();
    expect(AlertIntentPoliciesAPI.update).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Remove override' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm remove' }));

    await waitFor(() => expect(AlertIntentPoliciesAPI.update).toHaveBeenCalledTimes(1));
    expect(vi.mocked(AlertIntentPoliciesAPI.update).mock.calls[0][0].resources).toEqual({});
  });

  it('explains Maintenance and muting, shows muted resource status, restores normal monitoring, and refreshes active preview', async () => {
    const pbsResource: Resource = {
      id: 'pbs:remote-backup',
      type: 'pbs',
      name: 'Remote Backup',
      displayName: 'Remote Backup',
      platformId: 'pbs:remote-backup',
      platformType: 'proxmox-pbs',
      sourceType: 'api',
      status: 'online',
      lastSeen: Date.now(),
    };
    const mutedState: ResourceOperatorState = {
      canonicalId: pbsResource.id,
      monitoringMode: 'muted',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: true,
      note: 'Offsite PBS',
      setAt: '2026-12-13T05:00:00Z',
    };
    const normalState: ResourceOperatorState = {
      ...mutedState,
      monitoringMode: 'normal',
      setAt: '2026-12-13T07:05:00Z',
    };
    vi.mocked(getResourceOperatorState).mockResolvedValue(mutedState);
    vi.mocked(setResourceOperatorState).mockResolvedValue(normalState);
    vi.mocked(AlertIntentPoliciesAPI.preview)
      .mockResolvedValueOnce({
        resourceId: pbsResource.id,
        resourceType: pbsResource.type,
        signal: 'state.offline',
        status: 'expected_transient',
        reason: 'operator_muted',
        effective: {
          graceSeconds: 300,
          honorOperatorState: true,
          sources: { graceSeconds: 'defaults.state.offline' },
          explicit: true,
        },
        contexts: [{ kind: 'operator_state', active: true, evidence: 'muted' }],
        warnings: [],
      })
      .mockResolvedValueOnce({
        resourceId: pbsResource.id,
        resourceType: pbsResource.type,
        signal: 'state.offline',
        status: 'pending_grace',
        reason: 'grace_period',
        effective: {
          graceSeconds: 300,
          honorOperatorState: true,
          sources: { graceSeconds: 'defaults.state.offline' },
          explicit: true,
        },
        remainingSeconds: 300,
        contexts: [],
        warnings: [],
      });

    render(() => <AlertIntentPolicyPanel resources={[pbsResource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    expect(
      await screen.findByText(
        "Decides whether this signal follows the resource's monitoring mode.",
      ),
    ).toBeInTheDocument();
    const statusBanner = await screen.findByTestId('alert-intent-resource-operator-state');
    expect(statusBanner).toHaveTextContent('Resource monitoring mode: Alerts muted');

    fireEvent.click(screen.getByRole('button', { name: 'Preview current policy' }));
    expect(await screen.findByText('Held back as expected')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Resume normal monitoring' }));
    await waitFor(() => expect(setResourceOperatorState).toHaveBeenCalledTimes(1));
    expect(setResourceOperatorState).toHaveBeenCalledWith(
      pbsResource.id,
      expect.objectContaining({
        monitoringMode: 'normal',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: true,
        note: 'Offsite PBS',
      }),
      { expectedOrgID: 'default', retry: false },
    );

    expect(
      await screen.findByText('Normal monitoring restored for Remote Backup.'),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('alert-intent-resource-operator-state')).not.toBeInTheDocument();
    // Active preview automatically re-runs and reflects the restored normal state.
    expect(await screen.findByText('Would wait before alerting')).toBeInTheDocument();
  });

  it('hides quick resume in read-only sessions and explains retired resources without offering un-retire', async () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: true,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: undefined,
    });
    vi.mocked(getResourceOperatorState).mockResolvedValueOnce({
      canonicalId: resource.id,
      monitoringMode: 'muted',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: false,
      setAt: '2026-12-13T05:00:00Z',
    });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    expect(await screen.findByTestId('alert-intent-resource-operator-state')).toHaveTextContent(
      'Resource monitoring mode: Alerts muted',
    );
    expect(
      screen.queryByRole('button', { name: 'Resume normal monitoring' }),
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
    vi.mocked(getResourceOperatorState).mockResolvedValueOnce({
      canonicalId: resource.id,
      monitoringMode: 'muted',
      lifecycleState: 'retired',
      intentionallyOffline: false,
      neverAutoRemediate: false,
      setAt: '2026-12-13T05:00:00Z',
    });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(2));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const retiredBanner = await screen.findByTestId('alert-intent-resource-operator-state');
    expect(retiredBanner).toHaveTextContent('Resource monitoring mode: Retired');
    expect(retiredBanner).toHaveTextContent(
      "Restore Active lifecycle in the resource's Manage tab",
    );
    expect(
      screen.queryByRole('button', { name: 'Resume normal monitoring' }),
    ).not.toBeInTheDocument();
  });

  it('shows fallback Manage guidance in the preview card if operator-state lookup failed', async () => {
    vi.mocked(getResourceOperatorState).mockRejectedValueOnce(new Error('temporary error'));
    vi.mocked(AlertIntentPoliciesAPI.preview).mockResolvedValueOnce({
      resourceId: resource.id,
      resourceType: resource.type,
      signal: 'state.offline',
      status: 'expected_transient',
      reason: 'operator_muted',
      effective: {
        graceSeconds: 300,
        honorOperatorState: true,
        sources: { graceSeconds: 'defaults.state.offline' },
        explicit: true,
      },
      contexts: [{ kind: 'operator_state', active: true, evidence: 'muted' }],
      warnings: [],
    });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Preview current policy' }));

    expect(
      await screen.findByText(/Restore Normal monitoring in the resource's Manage tab/i),
    ).toBeInTheDocument();
  });

  it('defaults honorOperatorState to checked matching backend factory default and warns on unsaved default edits', async () => {
    vi.mocked(AlertIntentPoliciesAPI.get).mockResolvedValueOnce({
      schemaVersion: 1,
      revision: 0,
      defaults: {
        'state.offline': {
          backupOffline: { enabled: true, postGraceSeconds: 90, maxDeferralSeconds: 1800 },
        },
      },
      resourceTypes: {
        guest: {
          'state.offline': { graceSeconds: 120 },
        },
      },
      resources: {},
    });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const honorCheckbox = await screen.findByLabelText(
      'Stay quiet during maintenance or when expected offline',
    );
    expect(honorCheckbox).toBeChecked();
    expect(screen.getByLabelText('Wait longer while a Proxmox backup runs')).toBeChecked();
    expect(
      screen.queryByText(
        'Defaults have unsaved edits. Save them to apply them to alerts and preview.',
      ),
    ).not.toBeInTheDocument();

    const tolerance = screen.getByLabelText(/^VM \/ container powered-off tolerance \(seconds\)/);
    fireEvent.input(tolerance, { target: { value: '180' } });
    expect(
      screen.getByText(
        'Defaults have unsaved edits. Save them to apply them to alerts and preview.',
      ),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }));
    await waitFor(() => expect(AlertIntentPoliciesAPI.update).toHaveBeenCalledTimes(1));
    const saved = vi.mocked(AlertIntentPoliciesAPI.update).mock.calls[0][0];
    expect(saved.resourceTypes?.guest?.['state.offline']).toEqual({
      graceSeconds: 180,
      honorOperatorState: true,
      backupOffline: { enabled: true, postGraceSeconds: 90, maxDeferralSeconds: 1800 },
    });
    expect(saved.defaults?.['incident.availability']?.honorOperatorState).toBe(true);
    expect(
      screen.queryByText(
        'Defaults have unsaved edits. Save them to apply them to alerts and preview.',
      ),
    ).not.toBeInTheDocument();
  });

  it('lists saved per-resource overrides including non-inventory sensors and lets operators select and remove them', async () => {
    const sensorId = 'agent:macbook-pve/sensor:tb0t';
    vi.mocked(AlertIntentPoliciesAPI.get).mockResolvedValueOnce({
      ...baseDocument(),
      resources: {
        [resource.id]: {
          'state.offline': { graceSeconds: 300, honorOperatorState: false },
        },
        [sensorId]: {
          'metric.temperature': { graceSeconds: 900 },
        },
      },
    });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const list = await screen.findByTestId('alert-intent-saved-overrides');
    expect(list).toHaveTextContent('database · vm');
    expect(list).toHaveTextContent('Wait 5m · Alerts during maintenance');
    expect(list).toHaveTextContent(sensorId);
    expect(list).toHaveTextContent('Not in current inventory');
    expect(list).toHaveTextContent('Wait 15m');

    fireEvent.click(
      screen.getByRole('button', {
        name: `Edit ${sensorId} Temperature threshold override`,
      }),
    );
    expect(screen.getByLabelText('Resource')).toHaveValue(sensorId);
    expect(screen.getByLabelText('Signal')).toHaveValue('metric.temperature');
    expect(screen.getByLabelText(/^Wait before alerting \(seconds\)/)).toHaveValue(900);

    fireEvent.click(screen.getByRole('button', { name: 'Remove override' }));
    fireEvent.click(screen.getByRole('button', { name: 'Confirm remove' }));
    await waitFor(() => expect(AlertIntentPoliciesAPI.update).toHaveBeenCalledTimes(1));
    expect(vi.mocked(AlertIntentPoliciesAPI.update).mock.calls[0][0].resources).toEqual({
      [resource.id]: {
        'state.offline': { graceSeconds: 300, honorOperatorState: false },
      },
    });
  });

  it('shows preview policy provenance and hides mutating controls in read-only sessions', async () => {
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: true,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: undefined,
    });
    vi.mocked(AlertIntentPoliciesAPI.get).mockResolvedValueOnce({
      ...baseDocument(),
      resources: {
        [resource.id]: {
          'state.offline': { graceSeconds: 300, honorOperatorState: false },
        },
      },
    });
    vi.mocked(AlertIntentPoliciesAPI.preview).mockResolvedValueOnce({
      resourceId: resource.id,
      resourceType: resource.type,
      signal: 'state.offline',
      status: 'pending_grace',
      reason: 'grace_period',
      effective: {
        graceSeconds: 300,
        honorOperatorState: false,
        sources: {
          graceSeconds: 'resources.vm-canonical.state.offline',
          honorOperatorState: 'resources.vm-canonical.state.offline',
        },
        explicit: true,
      },
      remainingSeconds: 245,
      contexts: [],
      warnings: [],
    });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    expect(screen.queryByRole('button', { name: 'Save defaults' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Save override' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Remove override' })).not.toBeInTheDocument();

    // Policy-editing inputs and selects stay disabled while inspection and preview remain usable.
    expect(
      screen.getByLabelText(/^VM \/ container powered-off tolerance \(seconds\)/),
    ).toBeDisabled();
    expect(screen.getByLabelText(/^Wait before an availability alert \(seconds\)/)).toBeDisabled();
    expect(
      screen.getByLabelText('Stay quiet during maintenance or when expected offline'),
    ).toBeDisabled();
    expect(screen.getByLabelText('Wait longer while a Proxmox backup runs')).toBeDisabled();
    expect(screen.getByLabelText(/^Wait before alerting \(seconds\)/)).toBeDisabled();
    expect(screen.getByLabelText('Maintenance and muting')).toBeDisabled();
    expect(screen.getByLabelText('During backups')).toBeDisabled();
    expect(screen.getByLabelText('Resource')).toBeEnabled();
    expect(screen.getByLabelText('Signal')).toBeEnabled();
    expect(screen.getByLabelText('Preview with backup active')).toBeEnabled();
    expect(screen.getByTestId('alert-intent-saved-overrides')).toHaveTextContent('Viewing');
    expect(screen.queryByText('Editing')).not.toBeInTheDocument();

    fireEvent.click(await screen.findByRole('button', { name: 'Preview current policy' }));
    expect(await screen.findByTestId('alert-intent-preview-provenance')).toHaveTextContent(
      'Wait from resource override · Alerts during maintenance (resource override)',
    );
  });

  it('preserves keyboard focus across saved-override selection and supports Escape cancellation on override removal', async () => {
    const sensorId = 'agent:macbook-pve/sensor:tb0t';
    vi.mocked(AlertIntentPoliciesAPI.get).mockResolvedValueOnce({
      ...baseDocument(),
      resources: {
        [resource.id]: {
          'state.offline': { graceSeconds: 300, honorOperatorState: false },
        },
        [sensorId]: {
          'metric.temperature': { graceSeconds: 900 },
        },
      },
    });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const editSensorBtn = await screen.findByRole('button', {
      name: `Edit ${sensorId} Temperature threshold override`,
    });
    editSensorBtn.focus();
    fireEvent.click(editSensorBtn);

    const graceInput = screen.getByLabelText(/^Wait before alerting \(seconds\)/);
    await waitFor(() => expect(document.activeElement).toBe(graceInput));

    const removeBtn = screen.getByRole('button', { name: 'Remove override' });
    removeBtn.focus();
    fireEvent.click(removeBtn);

    const cancelBtn = await screen.findByRole('button', { name: 'Cancel' });
    await waitFor(() => expect(document.activeElement).toBe(cancelBtn));

    fireEvent.keyDown(cancelBtn, { key: 'Escape' });
    await waitFor(() =>
      expect(
        screen.queryByRole('region', { name: 'Confirm override removal' }),
      ).not.toBeInTheDocument(),
    );
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Remove override' })),
    );
    expect(AlertIntentPoliciesAPI.update).not.toHaveBeenCalled();
  });

  it('uses View labels and moves focus safely when selecting saved overrides in read-only sessions', async () => {
    const sensorId = 'agent:macbook-pve/sensor:tb0t';
    syncSessionPresentationPolicy({
      presentationPolicy: {
        readOnly: true,
        demoMode: false,
        hideCommercial: false,
        hideUpgrade: true,
      },
      tokenScopes: undefined,
    });
    vi.mocked(AlertIntentPoliciesAPI.get).mockResolvedValueOnce({
      ...baseDocument(),
      resources: {
        [resource.id]: {
          'state.offline': { graceSeconds: 300 },
        },
        [sensorId]: {
          'metric.temperature': { graceSeconds: 900 },
        },
      },
    });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const viewSensorBtn = await screen.findByRole('button', {
      name: `View ${sensorId} Temperature threshold override`,
    });
    viewSensorBtn.focus();
    fireEvent.click(viewSensorBtn);

    // Non-inventory sensors cannot be previewed, so read-only focus lands on Signal rather than document.body.
    await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText('Signal')));
    expect(screen.getByTestId('alert-intent-saved-overrides')).toHaveTextContent('Viewing');
    expect(
      screen.queryByText(
        'Preview checks the saved policy. Save override first to preview your edits.',
      ),
    ).not.toBeInTheDocument();
  });

  it('clears the shown preview when toggling Preview with backup active without wiping draft edits', async () => {
    vi.mocked(AlertIntentPoliciesAPI.preview).mockResolvedValueOnce({
      resourceId: resource.id,
      resourceType: resource.type,
      signal: 'state.offline',
      status: 'expected_transient',
      reason: 'backup_active',
      effective: {
        graceSeconds: 30,
        honorOperatorState: true,
        backupOffline: { enabled: true, postGraceSeconds: 60, maxDeferralSeconds: 3600 },
        sources: { backupOffline: 'defaults.state.offline' },
        explicit: true,
      },
      contexts: [{ kind: 'backup', active: true, evidence: 'Backup running' }],
      warnings: [],
    });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const grace = await screen.findByLabelText(/^Wait before alerting \(seconds\)/);
    fireEvent.input(grace, { target: { value: '120' } });

    const backupToggle = screen.getByLabelText('Preview with backup active');
    fireEvent.click(backupToggle);
    fireEvent.click(screen.getByRole('button', { name: 'Preview current policy' }));
    expect(await screen.findByText('Held back as expected')).toBeInTheDocument();

    fireEvent.click(backupToggle);
    expect(screen.queryByText('Held back as expected')).not.toBeInTheDocument();
    expect(grace).toHaveValue(120);
  });

  it('drops late preview responses and re-enables Preview when resource or signal changes mid-flight', async () => {
    const secondResource: Resource = {
      ...resource,
      id: 'vm-web',
      name: 'web-app',
      displayName: 'web-app',
    };
    let resolveFirstPreview!: (
      value: Awaited<ReturnType<typeof AlertIntentPoliciesAPI.preview>>,
    ) => void;
    vi.mocked(AlertIntentPoliciesAPI.preview)
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveFirstPreview = resolve;
          }),
      )
      .mockResolvedValueOnce({
        resourceId: secondResource.id,
        resourceType: secondResource.type,
        signal: 'metric.cpu',
        status: 'would_activate',
        reason: 'no_grace',
        effective: {
          graceSeconds: 0,
          honorOperatorState: true,
          sources: { graceSeconds: 'default' },
          explicit: false,
        },
        contexts: [],
        warnings: [],
      });

    render(() => <AlertIntentPolicyPanel resources={[resource, secondResource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const previewButton = await screen.findByRole('button', { name: 'Preview current policy' });
    fireEvent.click(previewButton);
    expect(previewButton).toBeDisabled();

    // Switching resource immediately frees the Preview button for the new target.
    fireEvent.click(screen.getByLabelText('Resource'));
    fireEvent.click(screen.getByRole('option', { name: 'web-app · vm' }));
    expect(previewButton).toBeEnabled();

    fireEvent.change(screen.getByLabelText('Signal'), { target: { value: 'metric.cpu' } });
    fireEvent.click(previewButton);
    expect(await screen.findByText('Would activate alert')).toBeInTheDocument();

    // Late settlement from the earlier database offline preview must be ignored.
    resolveFirstPreview({
      resourceId: resource.id,
      resourceType: resource.type,
      signal: 'state.offline',
      status: 'expected_transient',
      reason: 'operator_muted',
      effective: {
        graceSeconds: 30,
        honorOperatorState: true,
        sources: { graceSeconds: 'defaults.state.offline' },
        explicit: true,
      },
      contexts: [{ kind: 'operator_state', active: true, evidence: 'database muted' }],
      warnings: [],
    });
    await Promise.resolve();
    await Promise.resolve();

    expect(screen.queryByText('Held back as expected')).not.toBeInTheDocument();
    expect(screen.getByText('Would activate alert')).toBeInTheDocument();
  });

  it('clears a stale save confirmation when a subsequent preview fails', async () => {
    vi.mocked(AlertIntentPoliciesAPI.preview).mockRejectedValueOnce(
      new Error('Preview service temporarily unavailable'),
    );

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    fireEvent.click(await screen.findByRole('button', { name: 'Save defaults' }));
    expect(await screen.findByText('Defaults saved.')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Preview current policy' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Preview service temporarily unavailable',
    );
    expect(screen.queryByText('Defaults saved.')).not.toBeInTheDocument();
  });

  it('binds expectedOrgID on reads/writes/previews and ignores late settlements after an organization switch', async () => {
    setOrgID('org-alpha');
    let resolvePreview!: (
      value: Awaited<ReturnType<typeof AlertIntentPoliciesAPI.preview>>,
    ) => void;
    vi.mocked(AlertIntentPoliciesAPI.preview).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolvePreview = resolve;
        }),
    );

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() =>
      expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledWith({
        expectedOrgID: 'org-alpha',
        retry: false,
      }),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Save defaults' }));
    await waitFor(() =>
      expect(AlertIntentPoliciesAPI.update).toHaveBeenCalledWith(expect.any(Object), {
        expectedOrgID: 'org-alpha',
        retry: false,
      }),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Preview current policy' }));
    await waitFor(() =>
      expect(AlertIntentPoliciesAPI.preview).toHaveBeenCalledWith(expect.any(Object), {
        expectedOrgID: 'org-alpha',
        retry: false,
      }),
    );

    setOrgID('org-beta');
    resolvePreview({
      resourceId: resource.id,
      resourceType: resource.type,
      signal: 'state.offline',
      status: 'expected_transient',
      reason: 'backup_active',
      effective: {
        graceSeconds: 30,
        honorOperatorState: true,
        sources: { graceSeconds: 'defaults.state.offline' },
        explicit: true,
      },
      contexts: [],
      warnings: [],
    });
    await Promise.resolve();
    await Promise.resolve();

    expect(screen.queryByText('Held back as expected')).not.toBeInTheDocument();
  });

  it('binds expectedOrgID on operator-state reads and quick-resume writes', async () => {
    setOrgID('org-alpha');
    const mutedState: ResourceOperatorState = {
      canonicalId: resource.id,
      monitoringMode: 'muted',
      lifecycleState: 'active',
      intentionallyOffline: false,
      neverAutoRemediate: false,
      setAt: '2026-12-29T04:00:00Z',
    };
    const normalState: ResourceOperatorState = {
      ...mutedState,
      monitoringMode: 'normal',
      setAt: '2026-12-29T05:00:00Z',
    };
    vi.mocked(getResourceOperatorState).mockResolvedValue(mutedState);
    vi.mocked(setResourceOperatorState).mockResolvedValueOnce(normalState);

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    await waitFor(() =>
      expect(getResourceOperatorState).toHaveBeenCalledWith(resource.id, {
        expectedOrgID: 'org-alpha',
        retry: false,
      }),
    );

    const resumeButton = await screen.findByRole('button', { name: 'Resume normal monitoring' });
    fireEvent.click(resumeButton);

    await waitFor(() =>
      expect(setResourceOperatorState).toHaveBeenCalledWith(
        resource.id,
        expect.objectContaining({ monitoringMode: 'normal', intentionallyOffline: false }),
        { expectedOrgID: 'org-alpha', retry: false },
      ),
    );
  });

  it('resyncs normalized default inputs after saving defaults and preserves unsaved default edits when saving an override', async () => {
    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const offlineGraceInput = (await screen.findByLabelText(
      /VM \/ container powered-off tolerance/i,
    )) as HTMLInputElement;
    fireEvent.input(offlineGraceInput, { target: { value: '00120' } });
    expect(
      screen.getByText(
        'Defaults have unsaved edits. Save them to apply them to alerts and preview.',
      ),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }));
    expect(await screen.findByText('Defaults saved.')).toBeInTheDocument();
    expect(offlineGraceInput.value).toBe('120');
    expect(
      screen.queryByText(
        'Defaults have unsaved edits. Save them to apply them to alerts and preview.',
      ),
    ).not.toBeInTheDocument();

    // Unsaved default edits must stay intact when saving a per-resource override.
    fireEvent.input(offlineGraceInput, { target: { value: '240' } });
    const overrideGraceInput = screen.getByLabelText(/^Wait before alerting \(seconds\)/);
    fireEvent.input(overrideGraceInput, { target: { value: '90' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save override' }));
    expect(await screen.findByText('Override saved.')).toBeInTheDocument();
    expect(offlineGraceInput.value).toBe('240');
    expect(
      screen.getByText(
        'Defaults have unsaved edits. Save them to apply them to alerts and preview.',
      ),
    ).toBeInTheDocument();
  });

  it('invalidates a stale preview on same-org operator-state changes and ignores cross-org notifications', async () => {
    setOrgID('org-alpha');
    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    fireEvent.click(await screen.findByRole('button', { name: 'Preview current policy' }));
    expect(await screen.findByText('Would wait before alerting')).toBeInTheDocument();

    // Cross-org notification for the same resource ID must be ignored.
    notifyResourceOperatorStateChanged(
      resource.id,
      {
        canonicalId: resource.id,
        monitoringMode: 'muted',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        setAt: '2026-12-29T05:00:00Z',
      },
      'org-beta',
    );
    expect(screen.queryByTestId('alert-intent-resource-operator-state')).not.toBeInTheDocument();
    expect(screen.getByText('Would wait before alerting')).toBeInTheDocument();

    // Same-org notification updates the banner and clears the now-stale preview.
    notifyResourceOperatorStateChanged(
      resource.id,
      {
        canonicalId: resource.id,
        monitoringMode: 'muted',
        lifecycleState: 'active',
        intentionallyOffline: false,
        neverAutoRemediate: false,
        setAt: '2026-12-29T05:05:00Z',
      },
      'org-alpha',
    );
    expect(await screen.findByTestId('alert-intent-resource-operator-state')).toHaveTextContent(
      'Resource monitoring mode: Alerts muted',
    );
    expect(screen.queryByText('Would wait before alerting')).not.toBeInTheDocument();
  });

  it('preserves unsaved per-resource override edits when saving defaults and normalizes override inputs on save', async () => {
    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const offlineGraceInput = (await screen.findByLabelText(
      /^VM \/ container powered-off tolerance \(seconds\)/,
    )) as HTMLInputElement;
    const overrideGraceInput = screen.getByLabelText(
      /^Wait before alerting \(seconds\)/,
    ) as HTMLInputElement;
    const operatorModeSelect = screen.getByLabelText('Maintenance and muting') as HTMLSelectElement;
    const backupModeSelect = screen.getByLabelText('During backups') as HTMLSelectElement;

    fireEvent.input(overrideGraceInput, { target: { value: '0090' } });
    fireEvent.change(operatorModeSelect, { target: { value: 'ignore' } });
    fireEvent.change(backupModeSelect, { target: { value: 'enabled' } });
    fireEvent.input(offlineGraceInput, { target: { value: '180' } });

    expect(
      screen.getByText(
        'Preview checks the saved policy. Save defaults and override first to preview your edits.',
      ),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }));
    expect(await screen.findByText('Defaults saved.')).toBeInTheDocument();

    // Unsaved per-resource override edits must survive saving defaults.
    expect(overrideGraceInput.value).toBe('0090');
    expect(operatorModeSelect.value).toBe('ignore');
    expect(backupModeSelect.value).toBe('enabled');
    expect(
      screen.getByText(
        'Preview checks the saved policy. Save override first to preview your edits.',
      ),
    ).toBeInTheDocument();

    // Saving the override normalizes leading zeros and clears the unsaved preview notice.
    fireEvent.click(screen.getByRole('button', { name: 'Save override' }));
    expect(await screen.findByText('Override saved.')).toBeInTheDocument();
    expect(overrideGraceInput.value).toBe('90');
    expect(screen.queryByText(/Preview checks the saved policy\./)).not.toBeInTheDocument();
  });

  it('recovers from a 409 revision conflict with plain guidance and a Reload latest policies action', async () => {
    vi.mocked(AlertIntentPoliciesAPI.update)
      .mockRejectedValueOnce(new Error('alert_intent_policy_revision_conflict: got 0 want 1'))
      .mockImplementationOnce(async (doc) => ({ ...doc, revision: doc.revision + 1 }));
    vi.mocked(AlertIntentPoliciesAPI.get)
      .mockResolvedValueOnce(baseDocument())
      .mockResolvedValueOnce({
        ...baseDocument(),
        revision: 1,
        resourceTypes: {
          guest: {
            'state.offline': {
              graceSeconds: 45,
              honorOperatorState: true,
              backupOffline: { enabled: true, postGraceSeconds: 60, maxDeferralSeconds: 3600 },
            },
          },
        },
      });

    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const offlineGraceInput = (await screen.findByLabelText(
      /^VM \/ container powered-off tolerance \(seconds\)/,
    )) as HTMLInputElement;
    fireEvent.input(offlineGraceInput, { target: { value: '240' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(
      'Alert delays were updated elsewhere. Reload the latest policies before saving again.',
    );
    expect(alert).not.toHaveTextContent('alert_intent_policy_revision_conflict');

    fireEvent.click(screen.getByRole('button', { name: 'Reload latest policies' }));
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(offlineGraceInput.value).toBe('45'));
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();

    fireEvent.input(offlineGraceInput, { target: { value: '240' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }));
    expect(await screen.findByText('Defaults saved.')).toBeInTheDocument();
    expect(vi.mocked(AlertIntentPoliciesAPI.update).mock.calls[1][0].revision).toBe(1);
  });

  it('warns next to Preview when defaults have unsaved edits, marks invalid inputs aria-invalid, and clears stale banners on edit', async () => {
    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    await waitFor(() => expect(AlertIntentPoliciesAPI.get).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: 'Configure policies' }));

    const offlineGraceInput = (await screen.findByLabelText(
      /^VM \/ container powered-off tolerance \(seconds\)/,
    )) as HTMLInputElement;
    fireEvent.input(offlineGraceInput, { target: { value: '120' } });
    expect(
      screen.getByText(
        'Preview checks the saved policy. Save defaults first to preview your edits.',
      ),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }));
    expect(await screen.findByText('Defaults saved.')).toBeInTheDocument();

    const overrideGraceInput = screen.getByLabelText(
      /^Wait before alerting \(seconds\)/,
    ) as HTMLInputElement;
    fireEvent.input(overrideGraceInput, { target: { value: '1.5' } });
    // Editing clears stale save confirmation.
    expect(screen.queryByText('Defaults saved.')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Save override' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Wait before alerting must be a whole number of seconds.',
    );
    expect(overrideGraceInput).toHaveAttribute('aria-invalid', 'true');

    // Fixing the invalid input clears both aria-invalid and the validation alert.
    fireEvent.input(overrideGraceInput, { target: { value: '60' } });
    expect(overrideGraceInput).not.toHaveAttribute('aria-invalid');
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('takes the keyboard to the field that stopped a save and ties it to the reason', async () => {
    render(() => <AlertIntentPolicyPanel resources={[resource]} />);
    fireEvent.click(await screen.findByRole('button', { name: 'Configure policies' }));
    const field = await screen.findByLabelText(/^Wait before an availability alert/);
    fireEvent.input(field, { target: { value: '99999999' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save defaults' }));
    await waitFor(() => expect(field).toHaveFocus());
    expect(field).toHaveAccessibleDescription(/must be between 0 and/);
  });
});
