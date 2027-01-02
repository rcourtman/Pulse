import { cleanup, fireEvent, render, screen, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AvailabilityTargetsAPI } from '@/api/availabilityTargets';
import { AvailabilityTargetSlot } from '../CredentialSlots/AvailabilityTargetSlot';

vi.mock('@/api/availabilityTargets', () => ({
  AvailabilityTargetsAPI: {
    create: vi.fn(),
    list: vi.fn(),
    remove: vi.fn(),
    rotatePushToken: vi.fn(),
    test: vi.fn(),
    testSaved: vi.fn(),
    update: vi.fn(),
  },
}));

const featureMocks = vi.hoisted(() => ({
  enabled: new Set<string>(['infrastructureMap', 'availabilityPushChecks']),
}));

vi.mock('@/utils/featureReleases', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/utils/featureReleases')>();
  return {
    ...actual,
    isFeatureAvailable: (feature: string) => featureMocks.enabled.has(feature),
  };
});

const resourceMocks = vi.hoisted(() => ({
  resources: [] as Array<Record<string, unknown>>,
}));

vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({
    resources: () => resourceMocks.resources,
  }),
}));

const licenseMocks = vi.hoisted(() => ({
  features: new Set<string>(),
  loaded: true,
}));

vi.mock('@/stores/license', () => ({
  hasFeature: (feature: string) => licenseMocks.features.has(feature),
  loadRuntimeCapabilities: vi.fn().mockResolvedValue(undefined),
  runtimeCapabilitiesLoaded: () => licenseMocks.loaded,
}));

vi.mock('@/stores/licenseCommercial', () => ({
  getUpgradeActionDestination: (feature: string) => ({
    href: `https://example.test/upgrade?feature=${feature}`,
    external: true,
  }),
}));

vi.mock('@/stores/sessionPresentationPolicy', () => ({
  presentationPolicyHidesCommercialSurfaces: () => false,
}));

const agentHostResource = (agentId: string, displayName: string) => ({
  id: `agent:${agentId}`,
  type: 'agent',
  name: displayName,
  displayName,
  platformId: agentId,
  platformType: 'agent',
  sourceType: 'agent',
  sources: ['agent'],
  status: 'online',
  lastSeen: 1_700_000_000_000,
  agent: { agentId },
});

const mockedCreate = vi.mocked(AvailabilityTargetsAPI.create);
const mockedList = vi.mocked(AvailabilityTargetsAPI.list);
const mockedUpdate = vi.mocked(AvailabilityTargetsAPI.update);
const mockedTest = vi.mocked(AvailabilityTargetsAPI.test);
const mockedRotatePushToken = vi.mocked(AvailabilityTargetsAPI.rotatePushToken);

describe('AvailabilityTargetSlot', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    featureMocks.enabled = new Set(['infrastructureMap', 'availabilityPushChecks']);
    resourceMocks.resources = [];
    licenseMocks.features = new Set(['external_probe']);
    licenseMocks.loaded = true;
    mockedCreate.mockResolvedValue({
      id: 'target-1',
      name: 'Rack sensor',
      address: 'rack-sensor.local',
      targetKind: 'device',
      protocol: 'tcp',
      port: 6053,
      enabled: true,
    });
  });

  afterEach(() => cleanup());

  it('prefills ESPHome devices as TCP availability targets', async () => {
    const onSaved = vi.fn();
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={onSaved} />);

    fireEvent.change(screen.getByLabelText('Preset'), {
      target: { value: 'esphome-device' },
    });

    await waitFor(() => expect(screen.getByLabelText('Probe')).toHaveValue('tcp'));
    expect(screen.getByLabelText('Target type')).toHaveValue('device');
    expect(screen.getByLabelText('Port')).toHaveValue('6053');

    fireEvent.input(screen.getByLabelText('Name'), {
      target: { value: 'Rack sensor' },
    });
    fireEvent.input(screen.getByPlaceholderText('sensor.local'), {
      target: { value: 'rack-sensor.local' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

    await waitFor(() =>
      expect(mockedCreate).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'Rack sensor',
          targetKind: 'device',
          address: 'rack-sensor.local',
          protocol: 'tcp',
          port: 6053,
          enabled: true,
        }),
      ),
    );
    expect(onSaved).toHaveBeenCalledTimes(1);
  });

  it('starts from the name and address a link filled in, as a ping check to save', async () => {
    render(() => (
      <AvailabilityTargetSlot
        initialTargetKind="router"
        initialName="Gateway"
        initialAddress="192.168.0.1"
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    expect(screen.getByLabelText('Name')).toHaveValue('Gateway');
    expect(screen.getByLabelText('Target type')).toHaveValue('router');
    expect(screen.getByDisplayValue('192.168.0.1')).toBeInTheDocument();
    // Its type already says what it is, so nothing is offered.
    expect(screen.queryByTestId('availability-kind-suggestion')).toBeNull();

    // Nothing is saved until the owner says so.
    expect(mockedCreate).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: /^Add .*check$/ }));
    await waitFor(() =>
      expect(mockedCreate).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'Gateway',
          targetKind: 'router',
          address: '192.168.0.1',
          protocol: 'icmp',
          enabled: true,
        }),
      ),
    );
  });

  it('offers every kind of thing a check can be on, in one list', () => {
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

    const options = [...screen.getByLabelText('Target type').querySelectorAll('option')];
    expect(options.map((option) => [option.value, option.textContent])).toEqual([
      ['service', 'Website or service'],
      ['machine', 'Machine or server'],
      ['router', 'Router or firewall'],
      ['switch', 'Switch'],
      ['access_point', 'Access point'],
      ['device', 'Other device'],
    ]);
  });

  it('offers network gear when the name says so, and changes nothing until asked', async () => {
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);
    expect(screen.queryByTestId('availability-kind-suggestion')).toBeNull();

    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Core switch' } });

    // Offered, and the type is still what it was.
    expect(screen.getByTestId('availability-kind-suggestion')).toHaveTextContent(
      'This looks like your switch.',
    );
    expect(screen.getByLabelText('Target type')).toHaveValue('service');

    fireEvent.click(screen.getByRole('button', { name: 'Use Switch' }));
    expect(screen.getByLabelText('Target type')).toHaveValue('switch');
    // Said once the type says it, the offer goes.
    expect(screen.queryByTestId('availability-kind-suggestion')).toBeNull();
    expect(screen.getByRole('button', { name: 'Add switch check' })).toBeInTheDocument();
  });

  it('offers a router for a check on a monitored machine’s default gateway', () => {
    resourceMocks.resources = [
      {
        id: 'host-1',
        type: 'agent',
        name: 'tower',
        agent: { defaultGateways: [{ address: '192.168.0.1' }] },
      } as never,
    ];
    render(() => (
      <AvailabilityTargetSlot
        initialName="Fritz"
        initialAddress="192.168.0.1"
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));

    expect(screen.getByTestId('availability-kind-suggestion')).toHaveTextContent(
      'This looks like your router.',
    );
    expect(screen.getByRole('button', { name: 'Use Router or firewall' })).toBeInTheDocument();
  });

  it('starts machine add routes as machine reachability checks', async () => {
    const onSaved = vi.fn();
    render(() => (
      <AvailabilityTargetSlot initialTargetKind="machine" onCancel={vi.fn()} onSaved={onSaved} />
    ));

    expect(screen.getByLabelText('Preset')).toHaveValue('ping-machine');
    expect(screen.getByLabelText('Target type')).toHaveValue('machine');
    expect(screen.getByPlaceholderText('mac-mini')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('server.local')).toBeInTheDocument();

    fireEvent.input(screen.getByLabelText('Name'), {
      target: { value: 'mac-mini' },
    });
    fireEvent.input(screen.getByPlaceholderText('server.local'), {
      target: { value: 'mac-mini.local' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Add machine check' }));

    await waitFor(() =>
      expect(mockedCreate).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'mac-mini',
          targetKind: 'machine',
          address: 'mac-mini.local',
          protocol: 'icmp',
          enabled: true,
        }),
      ),
    );
    expect(onSaved).toHaveBeenCalledTimes(1);
  });

  it('binds an explicit canonical resource id in the saved target', async () => {
    resourceMocks.resources = [
      {
        id: 'docker-service:api',
        type: 'docker-service',
        name: 'api',
        displayName: 'Customer API',
        platformId: 'docker-main',
        platformType: 'docker',
        sourceType: 'agent',
        status: 'online',
        lastSeen: Date.now(),
      },
    ];
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

    fireEvent.input(screen.getByLabelText('Name'), {
      target: { value: 'Customer API' },
    });
    fireEvent.input(screen.getByPlaceholderText('service.local'), {
      target: { value: 'api.example.test' },
    });
    fireEvent.change(screen.getByLabelText('Link to resource (optional)'), {
      target: { value: 'docker-service:api' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

    await waitFor(() =>
      expect(mockedCreate).toHaveBeenCalledWith(
        expect.objectContaining({
          linkedResourceId: 'docker-service:api',
        }),
      ),
    );
  });

  it('creates literal-response UDP checks without implying DNS validation', async () => {
    const onSaved = vi.fn();
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={onSaved} />);

    fireEvent.change(screen.getByLabelText('Probe'), { target: { value: 'udp' } });
    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'UDP echo' } });
    fireEvent.input(screen.getByLabelText(/^Address/), { target: { value: 'echo.internal' } });
    fireEvent.input(screen.getByLabelText('Port'), { target: { value: '9000' } });
    fireEvent.input(screen.getByLabelText(/^Request payload/), { target: { value: 'PING\\n' } });
    fireEvent.input(screen.getByLabelText(/^Expected response \(optional\)/), {
      target: { value: 'PONG\\n' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

    await waitFor(() =>
      expect(mockedCreate).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'UDP echo',
          address: 'echo.internal',
          protocol: 'udp',
          port: 9000,
          udpMode: 'response_required',
          udpRequest: 'PING\\n',
          udpExpectedResponse: 'PONG\\n',
        }),
      ),
    );
    expect(onSaved).toHaveBeenCalledTimes(1);
  });

  it('explains UDP limits beside both policies without adding them to other probes', () => {
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);
    const policyHelp =
      'Many UDP services stay silent. “Accept open or filtered” shows no reply as unclear instead of down. A reply that the port is closed still fails the check.';
    const requestHelp =
      'Sent exactly as typed, up to 512 bytes. Hex and escape codes are not converted.';
    const responseHelp = 'The reply must match exactly. Leave empty to accept any reply.';

    expect(screen.queryByText(policyHelp)).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText('Probe'), { target: { value: 'udp' } });
    expect(screen.getByLabelText('UDP result policy')).toHaveValue('response_required');
    expect(screen.getByLabelText('UDP result policy')).toHaveAccessibleDescription(policyHelp);
    expect(screen.getByText(requestHelp)).toBeInTheDocument();
    expect(screen.getByText(responseHelp)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText('UDP result policy'), {
      target: { value: 'open_or_filtered' },
    });
    expect(screen.getByLabelText('UDP result policy')).toHaveAccessibleDescription(policyHelp);

    for (const protocol of ['tcp', 'https']) {
      fireEvent.change(screen.getByLabelText('Probe'), { target: { value: protocol } });
      expect(screen.queryByLabelText('UDP result policy')).not.toBeInTheDocument();
      for (const help of [policyHelp, requestHelp, responseHelp]) {
        expect(screen.queryByText(help)).not.toBeInTheDocument();
      }
    }
  });

  it.each(['response_required', 'open_or_filtered'])(
    'keeps an empty response expectation and literal request in %s mode',
    async (udpMode) => {
      render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);
      fireEvent.change(screen.getByLabelText('Probe'), { target: { value: 'udp' } });
      fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'UDP reply' } });
      fireEvent.input(screen.getByLabelText(/^Address/), {
        target: { value: 'echo.internal' },
      });
      fireEvent.input(screen.getByLabelText('Port'), { target: { value: '9000' } });
      fireEvent.change(screen.getByLabelText('UDP result policy'), {
        target: { value: udpMode },
      });
      fireEvent.input(screen.getByLabelText(/^Request payload/), {
        target: { value: 'PING\\n\\x00' },
      });
      expect(screen.getByLabelText(/^Expected response \(optional\)/)).toHaveValue('');
      fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

      await waitFor(() =>
        expect(mockedCreate).toHaveBeenCalledWith(
          expect.objectContaining({
            protocol: 'udp',
            port: 9000,
            udpMode,
            udpRequest: 'PING\\n\\x00',
            udpExpectedResponse: '',
          }),
        ),
      );
    },
  );

  it('enables HTTPS certificate monitoring with a 30-day warning by default', async () => {
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

    fireEvent.change(screen.getByLabelText('Probe'), { target: { value: 'https' } });
    expect(screen.getByLabelText('Monitor TLS certificate validity')).toBeChecked();
    expect(screen.getByLabelText('Expiry warning (days)')).toHaveValue('30');

    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Pulse UI' } });
    fireEvent.input(screen.getByPlaceholderText('https://service.local/status'), {
      target: { value: 'pulse.example.test' },
    });
    fireEvent.input(screen.getByLabelText('Expiry warning (days)'), {
      target: { value: '45' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

    await waitFor(() =>
      expect(mockedCreate).toHaveBeenCalledWith(
        expect.objectContaining({
          protocol: 'https',
          certificateMonitoringDisabled: false,
          certificateExpiryWarningDays: 45,
        }),
      ),
    );
  });

  it('sends the HTTPS server verification choice with the response contract', async () => {
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

    fireEvent.change(screen.getByLabelText('Probe'), { target: { value: 'https' } });
    expect(screen.getByLabelText('Allow an unverified certificate')).not.toBeChecked();
    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Wiki' } });
    fireEvent.input(screen.getByLabelText(/^URL or host/), {
      target: { value: 'https://wiki.example.test/health' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

    await waitFor(() => expect(mockedCreate).toHaveBeenCalled());
    expect(mockedCreate.mock.calls.at(-1)?.[0].http).toEqual(
      expect.objectContaining({ tlsFingerprintSha256: '', insecureSkipVerify: false }),
    );

    fireEvent.input(screen.getByLabelText('Pinned certificate fingerprint (optional)'), {
      target: { value: ' AB:CD ' },
    });
    fireEvent.click(screen.getByLabelText('Allow an unverified certificate'));
    fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

    await waitFor(() => expect(mockedCreate).toHaveBeenCalledTimes(2));
    expect(mockedCreate.mock.calls.at(-1)?.[0].http).toEqual(
      expect.objectContaining({ tlsFingerprintSha256: 'AB:CD', insecureSkipVerify: true }),
    );
  });

  it('loads and clears saved HTTPS server verification fields when editing', async () => {
    const fingerprint = 'ab'.repeat(32);
    mockedList.mockResolvedValue([
      {
        id: 'target-tls',
        name: 'Internal Wiki',
        address: 'https://wiki.example.test/health',
        protocol: 'https',
        enabled: true,
        http: {
          method: 'GET',
          authentication: { type: 'none' },
          expectedStatusMin: 200,
          expectedStatusMax: 399,
          tlsFingerprintSha256: fingerprint,
          insecureSkipVerify: true,
        },
      },
    ]);
    mockedUpdate.mockResolvedValue({
      id: 'target-tls',
      name: 'Internal Wiki',
      address: 'https://wiki.example.test/health',
      protocol: 'https',
      enabled: true,
    });

    render(() => (
      <AvailabilityTargetSlot editingTargetId="target-tls" onCancel={vi.fn()} onSaved={vi.fn()} />
    ));

    await waitFor(() =>
      expect(screen.getByLabelText('Pinned certificate fingerprint (optional)')).toHaveValue(
        fingerprint,
      ),
    );
    expect(screen.getByLabelText('Allow an unverified certificate')).toBeChecked();

    fireEvent.input(screen.getByLabelText('Pinned certificate fingerprint (optional)'), {
      target: { value: '' },
    });
    fireEvent.click(screen.getByLabelText('Allow an unverified certificate'));
    fireEvent.click(screen.getByRole('button', { name: 'Save target' }));

    await waitFor(() => expect(mockedUpdate).toHaveBeenCalled());
    const [, payload] = mockedUpdate.mock.calls.at(-1)!;
    expect(payload.http).toEqual(
      expect.objectContaining({ tlsFingerprintSha256: '', insecureSkipVerify: false }),
    );
  });

  it('creates an HTTP application response contract from the proof question', async () => {
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

    fireEvent.change(screen.getByLabelText('Probe'), { target: { value: 'https' } });
    expect(
      screen.getByRole('heading', { name: 'What proves this service is working?' }),
    ).toBeInTheDocument();
    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Orders API' } });
    fireEvent.input(screen.getByLabelText(/^URL or host/), {
      target: { value: 'https://orders.example.test/health' },
    });
    fireEvent.change(screen.getByLabelText('Request method'), { target: { value: 'POST' } });
    fireEvent.input(screen.getByLabelText('Accepted status from'), { target: { value: '200' } });
    fireEvent.input(screen.getByLabelText('Accepted status to'), { target: { value: '204' } });
    fireEvent.input(screen.getByLabelText(/^Request body \(optional\)/), {
      target: { value: '{"operation":"health"}' },
    });
    fireEvent.change(screen.getByLabelText('Authentication'), { target: { value: 'bearer' } });
    fireEvent.input(screen.getByLabelText('Bearer token'), { target: { value: 'token-value' } });
    fireEvent.click(screen.getByRole('button', { name: 'Add header' }));
    fireEvent.input(screen.getByLabelText('Header name'), { target: { value: 'X-Tenant' } });
    fireEvent.input(screen.getByLabelText('Header value'), { target: { value: 'tenant-a' } });
    fireEvent.input(screen.getByPlaceholderText('data.status'), {
      target: { value: 'data.status' },
    });
    fireEvent.input(screen.getByPlaceholderText('ok'), {
      target: { value: 'healthy' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

    await waitFor(() => expect(mockedCreate).toHaveBeenCalled());
    expect(mockedCreate.mock.calls.at(-1)?.[0]).toEqual(
      expect.objectContaining({
        protocol: 'https',
        http: expect.objectContaining({
          method: 'POST',
          body: '{"operation":"health"}',
          expectedStatusMin: 200,
          expectedStatusMax: 204,
          authentication: { type: 'bearer', bearerToken: 'token-value' },
          headers: [expect.objectContaining({ name: 'X-Tenant', value: 'tenant-a' })],
          jsonPath: 'data.status',
          jsonEquals: 'healthy',
        }),
      }),
    );
  });

  it('keeps the same header fields while their text changes', () => {
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);
    fireEvent.change(screen.getByLabelText('Probe'), { target: { value: 'http' } });
    fireEvent.click(screen.getByRole('button', { name: 'Add header' }));
    const name = screen.getByLabelText('Header name');
    const value = screen.getByLabelText('Header value');

    fireEvent.input(name, { target: { value: 'X' } });
    fireEvent.input(value, { target: { value: 'a' } });

    expect(screen.getByLabelText('Header name')).toBe(name);
    expect(screen.getByLabelText('Header value')).toBe(value);
    expect(name).toHaveValue('X');
  });

  it('does not undo a pause when the other edits are saved', async () => {
    mockedList.mockResolvedValue([
      { id: 'target-1', name: 'NAS', address: 'nas.local', protocol: 'icmp', enabled: true },
    ]);
    const [enabled, setEnabled] = createSignal(true);
    render(() => (
      <AvailabilityTargetSlot
        editingTargetId="target-1"
        connectionEnabled={enabled()}
        onCancel={vi.fn()}
        onSaved={vi.fn()}
      />
    ));
    await waitFor(() => expect(screen.getByLabelText('Name')).toHaveValue('NAS'));
    fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Attic NAS' } });

    setEnabled(false);
    fireEvent.click(screen.getByRole('button', { name: 'Save target' }));

    await waitFor(() =>
      expect(mockedUpdate).toHaveBeenCalledWith(
        'target-1',
        expect.objectContaining({ name: 'Attic NAS', enabled: false }),
      ),
    );
  });

  it('sends emptied fields, which the server would otherwise keep', async () => {
    mockedList.mockResolvedValue([
      {
        id: 'target-1',
        name: 'Orders API',
        address: 'https://orders.example.test',
        protocol: 'https',
        enabled: true,
        port: 8443,
        linkedResourceId: 'agent:nas',
        group: 'Orders',
        http: {
          method: 'GET',
          authentication: { type: 'none' },
          expectedStatusMin: 200,
          expectedStatusMax: 299,
          textContains: 'healthy',
          jsonPath: 'status',
          jsonEquals: 'ok',
        },
      },
    ]);
    render(() => (
      <AvailabilityTargetSlot editingTargetId="target-1" onCancel={vi.fn()} onSaved={vi.fn()} />
    ));
    await waitFor(() => expect(screen.getByLabelText('Port')).toHaveValue('8443'));
    expect(screen.getByLabelText(/^Group/)).toHaveValue('Orders');
    for (const label of [
      'Port',
      /^Group/,
      'Response contains text (optional)',
      /^JSON path/,
      'JSON value equals (optional)',
    ]) {
      fireEvent.input(screen.getByLabelText(label), { target: { value: '' } });
    }
    fireEvent.change(screen.getByLabelText('Link to resource (optional)'), {
      target: { value: '' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save target' }));

    await waitFor(() => expect(mockedUpdate).toHaveBeenCalled());
    expect(mockedUpdate.mock.calls.at(-1)?.[1]).toEqual(
      expect.objectContaining({
        port: 0,
        linkedResourceId: '',
        group: '',
        http: expect.objectContaining({ textContains: '', jsonPath: '', jsonEquals: '' }),
      }),
    );
  });

  it('preserves write-only HTTP values when editing without re-entering them', async () => {
    mockedList.mockResolvedValue([
      {
        id: 'target-1',
        name: 'Orders API',
        address: 'https://orders.example.test/health',
        protocol: 'https',
        enabled: true,
        http: {
          method: 'POST',
          headers: [{ id: 'tenant-header', name: 'X-Tenant' }],
          authentication: { type: 'basic', username: 'pulse' },
          expectedStatusMin: 200,
          expectedStatusMax: 299,
          jsonPath: 'status',
          jsonEquals: 'healthy',
        },
        httpSecrets: {
          bodyConfigured: true,
          passwordConfigured: true,
          bearerTokenConfigured: false,
          headers: [{ id: 'tenant-header', valueConfigured: true }],
        },
      },
    ]);
    mockedUpdate.mockResolvedValue({
      id: 'target-1',
      name: 'Orders API',
      address: 'https://orders.example.test/health',
      protocol: 'https',
      enabled: true,
    });

    render(() => (
      <AvailabilityTargetSlot editingTargetId="target-1" onCancel={vi.fn()} onSaved={vi.fn()} />
    ));
    await waitFor(() => expect(screen.getByLabelText('Request method')).toHaveValue('POST'));
    expect(screen.getByLabelText('Password')).toHaveAttribute(
      'placeholder',
      'Saved. Leave blank to keep it',
    );
    expect(screen.getByLabelText(/^Request body \(optional\)/)).toHaveAttribute(
      'placeholder',
      'Saved. Leave blank to keep it',
    );
    // The request body composes FormTextarea, which links its size note.
    expect(screen.getByLabelText(/^Request body \(optional\)/)).toHaveAccessibleDescription(
      'Up to 8 KiB. Kept out of history and test output.',
    );
    expect(screen.getByLabelText('Header value')).toHaveAttribute(
      'placeholder',
      'Saved. Leave blank to keep it',
    );

    fireEvent.click(screen.getByRole('button', { name: 'Save target' }));
    await waitFor(() => expect(mockedUpdate).toHaveBeenCalled());
    const [, payload] = mockedUpdate.mock.calls.at(-1)!;
    expect(payload.http?.body).toBeUndefined();
    expect(payload.http?.authentication.password).toBeUndefined();
    expect(payload.http?.headers).toEqual([
      { id: 'tenant-header', name: 'X-Tenant', value: undefined },
    ]);
  });

  it('can explicitly remove a stored POST body without changing the request method', async () => {
    mockedList.mockResolvedValue([
      {
        id: 'target-1',
        name: 'Orders API',
        address: 'https://orders.example.test/health',
        protocol: 'https',
        enabled: true,
        http: {
          method: 'POST',
          headers: [],
          authentication: { type: 'none' },
          expectedStatusMin: 200,
          expectedStatusMax: 299,
        },
        httpSecrets: {
          bodyConfigured: true,
          passwordConfigured: false,
          bearerTokenConfigured: false,
          headers: [],
        },
      },
    ]);
    mockedUpdate.mockResolvedValue({
      id: 'target-1',
      name: 'Orders API',
      address: 'https://orders.example.test/health',
      protocol: 'https',
      enabled: true,
    });

    render(() => (
      <AvailabilityTargetSlot editingTargetId="target-1" onCancel={vi.fn()} onSaved={vi.fn()} />
    ));
    await waitFor(() => expect(screen.getByLabelText('Request method')).toHaveValue('POST'));
    fireEvent.click(screen.getByRole('button', { name: 'Remove stored body' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save target' }));

    await waitFor(() => expect(mockedUpdate).toHaveBeenCalled());
    const [, payload] = mockedUpdate.mock.calls.at(-1)!;
    expect(payload.http?.method).toBe('POST');
    expect(payload.http?.body).toBe('');
  });

  it('explains a reachable endpoint with an unexpected response', async () => {
    mockedTest.mockResolvedValue({
      success: false,
      latencyMillis: 18,
      outcome: 'unreachable',
      transportOutcome: 'reachable',
      application: { outcome: 'failed', statusCode: 503, failureCode: 'status_mismatch' },
      error: 'http response status 503 was outside the expected 200-299 range',
    });
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);
    fireEvent.change(screen.getByLabelText('Probe'), { target: { value: 'http' } });
    fireEvent.input(screen.getByLabelText(/^URL or host/), {
      target: { value: 'http://orders.example.test/health' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Test probe' }));

    expect(
      await screen.findByText(/The server answered in 18 ms, but not with the expected response/),
    ).toBeInTheDocument();
    expect(screen.getByText(/HTTP 503/)).toBeInTheDocument();
  });

  it('shows the fingerprint of a certificate the check refused', async () => {
    mockedTest.mockResolvedValue({
      success: false,
      latencyMillis: 12,
      outcome: 'unreachable',
      transportOutcome: 'unreachable',
      error: 'https certificate is not trusted, so the request was not sent',
      certificate: {
        observedAt: '2026-11-20T00:00:00Z',
        notBefore: '2026-01-01T00:00:00Z',
        notAfter: '2027-01-01T00:00:00Z',
        fingerprintSha256: 'ab'.repeat(32),
        trustStatus: 'self-signed',
        chainValid: false,
        hostnameValid: true,
        selfSigned: true,
      },
    });
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);
    fireEvent.change(screen.getByLabelText('Probe'), { target: { value: 'https' } });
    fireEvent.input(screen.getByLabelText(/^URL or host/), {
      target: { value: 'https://wiki.example.test/health' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Test probe' }));

    expect(
      await screen.findByText(
        `https certificate is not trusted, so the request was not sent (presented certificate SHA-256: ${'ab'.repeat(32)})`,
      ),
    ).toBeInTheDocument();
  });

  describe('external probe assignment', () => {
    it('offers connected agent hosts and saves the assignment when licensed', async () => {
      resourceMocks.resources = [agentHostResource('host-edge-01', 'Edge 01')];
      render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

      const localLocation = screen.getByRole('checkbox', { name: /This Pulse server/ });
      const edgeLocation = screen.getByRole('checkbox', { name: /Edge 01/ });
      expect(localLocation).toBeChecked();
      expect(edgeLocation).not.toBeDisabled();
      expect(screen.queryByRole('link', { name: 'View plans' })).not.toBeInTheDocument();

      fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Remote MQTT' } });
      fireEvent.input(screen.getByPlaceholderText('service.local'), {
        target: { value: 'mqtt.remote.local' },
      });
      fireEvent.click(edgeLocation);
      fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

      await waitFor(() =>
        expect(mockedCreate).toHaveBeenCalledWith(
          expect.objectContaining({
            probeAgentId: '',
            observationLocationIds: ['pulse:local', 'agent:host-edge-01'],
          }),
        ),
      );
    });

    it('locks the control behind the canonical upgrade gate when unlicensed', () => {
      licenseMocks.features = new Set();
      resourceMocks.resources = [agentHostResource('host-edge-01', 'Edge 01')];
      render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

      // Discoverability is the point of the Pro gate: the control stays visible.
      const edgeLocation = screen.getByRole('checkbox', { name: /Edge 01/ });
      expect(edgeLocation).toBeDisabled();
      expect(screen.getByRole('heading', { name: 'External Probes' })).toBeInTheDocument();
      expect(screen.getByRole('link', { name: 'View plans' })).toHaveAttribute(
        'href',
        'https://example.test/upgrade?feature=external_probe',
      );
    });

    it('saves a local target unlicensed without any license friction', async () => {
      licenseMocks.features = new Set();
      render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

      fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Local ping' } });
      fireEvent.input(screen.getByPlaceholderText('service.local'), {
        target: { value: 'printer.local' },
      });
      fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

      await waitFor(() =>
        expect(mockedCreate).toHaveBeenCalledWith(
          expect.objectContaining({
            probeAgentId: '',
            observationLocationIds: ['pulse:local'],
          }),
        ),
      );
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    });

    it('clears an assignment with an explicit empty string', async () => {
      resourceMocks.resources = [agentHostResource('host-edge-01', 'Edge 01')];
      mockedList.mockResolvedValue([
        {
          id: 'target-1',
          name: 'Remote MQTT',
          address: 'mqtt.remote.local',
          protocol: 'tcp',
          port: 1883,
          enabled: true,
          probeAgentId: 'host-edge-01',
        },
      ]);
      mockedUpdate.mockResolvedValue({
        id: 'target-1',
        name: 'Remote MQTT',
        address: 'mqtt.remote.local',
        protocol: 'tcp',
        enabled: true,
      });

      render(() => (
        <AvailabilityTargetSlot editingTargetId="target-1" onCancel={vi.fn()} onSaved={vi.fn()} />
      ));

      await waitFor(() => expect(screen.getByRole('checkbox', { name: /Edge 01/ })).toBeChecked());

      fireEvent.click(screen.getByRole('checkbox', { name: /This Pulse server/ }));
      fireEvent.click(screen.getByRole('checkbox', { name: /Edge 01/ }));
      fireEvent.click(screen.getByRole('button', { name: 'Save target' }));

      await waitFor(() => expect(mockedUpdate).toHaveBeenCalled());
      const [, payload] = mockedUpdate.mock.calls.at(-1)!;
      expect(payload.probeAgentId).toBe('');
      expect(payload.observationLocationIds).toEqual(['pulse:local']);
      expect(Object.prototype.hasOwnProperty.call(payload, 'probeAgentId')).toBe(true);
    });

    it('keeps a saved assignment selectable when its host is not currently connected', async () => {
      mockedList.mockResolvedValue([
        {
          id: 'target-1',
          name: 'Remote MQTT',
          address: 'mqtt.remote.local',
          protocol: 'tcp',
          enabled: true,
          probeAgentId: 'host-gone',
        },
      ]);

      render(() => (
        <AvailabilityTargetSlot editingTargetId="target-1" onCancel={vi.fn()} onSaved={vi.fn()} />
      ));

      await waitFor(() =>
        expect(screen.getByRole('checkbox', { name: /host-gone/ })).toBeChecked(),
      );
      expect(screen.getByText('Not currently connected')).toBeInTheDocument();
    });

    it('falls back to the upgrade gate when the server answers 402 license_required', async () => {
      resourceMocks.resources = [agentHostResource('host-edge-01', 'Edge 01')];
      mockedCreate.mockRejectedValueOnce(
        Object.assign(new Error('external probe requires a paid feature'), {
          status: 402,
          feature: 'external_probe',
        }),
      );

      render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

      fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Remote MQTT' } });
      fireEvent.input(screen.getByPlaceholderText('service.local'), {
        target: { value: 'mqtt.remote.local' },
      });
      fireEvent.click(screen.getByRole('checkbox', { name: /Edge 01/ }));
      fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

      await waitFor(() =>
        expect(screen.getByRole('heading', { name: 'External Probes' })).toBeInTheDocument(),
      );
      expect(screen.getByRole('checkbox', { name: /Edge 01/ })).toBeDisabled();
      expect(screen.getByRole('link', { name: 'View plans' })).toBeInTheDocument();
    });
  });

  describe('DNS resolution checks', () => {
    it('submits a DNS check payload from the DNS resolver preset and custom DNS fields', async () => {
      mockedCreate.mockResolvedValue({
        id: 'dns-1',
        name: 'Pi-hole DNS',
        targetKind: 'service',
        address: '192.168.1.53',
        protocol: 'dns',
        port: 53,
        enabled: true,
        dns: {
          queryName: 'nas.home.arpa',
          recordType: 'AAAA',
          transport: 'tcp',
          expectedValue: '2001:db8::50',
        },
      });
      const onSaved = vi.fn();

      render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={onSaved} />);

      fireEvent.change(screen.getByLabelText('Preset'), { target: { value: 'dns-resolver' } });
      expect(await screen.findByTestId('availability-dns-section')).toBeInTheDocument();
      expect(screen.getByTestId('availability-dns-query-name')).toHaveValue('example.com');

      fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Pi-hole DNS' } });
      fireEvent.input(screen.getByLabelText(/^DNS server address/), {
        target: { value: '192.168.1.53' },
      });
      fireEvent.input(screen.getByTestId('availability-dns-query-name'), {
        target: { value: 'nas.home.arpa' },
      });
      fireEvent.change(screen.getByTestId('availability-dns-record-type'), {
        target: { value: 'AAAA' },
      });
      fireEvent.change(screen.getByTestId('availability-dns-transport'), {
        target: { value: 'tcp' },
      });
      fireEvent.input(screen.getByTestId('availability-dns-expected-value'), {
        target: { value: '2001:db8::50' },
      });

      fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

      await waitFor(() => expect(mockedCreate).toHaveBeenCalled());
      expect(mockedCreate).toHaveBeenCalledWith(
        expect.objectContaining({
          name: 'Pi-hole DNS',
          address: '192.168.1.53',
          protocol: 'dns',
          port: 53,
          dns: {
            queryName: 'nas.home.arpa',
            recordType: 'AAAA',
            transport: 'tcp',
            expectedValue: '2001:db8::50',
          },
        }),
      );
      expect(onSaved).toHaveBeenCalled();
    });

    it('formats DNS test probe feedback without HTTP status phrasing', async () => {
      mockedTest.mockResolvedValue({
        success: true,
        latencyMillis: 9,
        outcome: 'reachable',
        transportOutcome: 'reachable',
        application: { outcome: 'passed', statusCode: 0 },
      });

      render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

      fireEvent.change(screen.getByLabelText('Preset'), { target: { value: 'dns-resolver' } });
      fireEvent.input(screen.getByLabelText(/^DNS server address/), {
        target: { value: '1.1.1.1' },
      });
      fireEvent.click(screen.getByRole('button', { name: 'Test probe' }));

      expect(
        await screen.findByText('DNS server answered in 9 ms and returned a matching record.'),
      ).toBeInTheDocument();
    });
  });

  describe('push heartbeat checks', () => {
    it('hides push preset and protocol when availabilityPushChecks feature gate is off', () => {
      featureMocks.enabled = new Set(['infrastructureMap']);
      render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);

      expect(screen.queryByRole('option', { name: 'Push / Heartbeat' })).not.toBeInTheDocument();
      expect(
        screen.queryByRole('option', { name: 'Scheduled job / backup (Push)' }),
      ).not.toBeInTheDocument();
      expect(screen.queryByTestId('availability-push-config')).not.toBeInTheDocument();
    });

    it('follows the method with the failure threshold until the user sets one', () => {
      render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);
      const threshold = () => screen.getByLabelText(/^Failure threshold/);
      const choose = (label: string, value: string) =>
        fireEvent.change(screen.getByLabelText(label), { target: { value } });

      choose('Preset', 'push-job');
      expect(threshold()).toHaveValue('1');
      choose('Probe', 'icmp');
      expect(threshold()).toHaveValue('2');

      fireEvent.input(threshold(), { target: { value: '4' } });
      choose('Preset', 'push-job');
      expect(threshold()).toHaveValue('4');
    });

    it('creates a push check, reveals the generated ping URL, and rotates the token', async () => {
      const onSaved = vi.fn();
      mockedCreate.mockResolvedValueOnce({
        id: 'push-1',
        name: 'Nightly restic backup',
        targetKind: 'service',
        address: '',
        protocol: 'push',
        enabled: true,
        failureThreshold: 1,
        push: {
          token: 'initial-token-0123456789abcdef',
          scheduleType: 'cron',
          cronExpression: '0 3 * * *',
          graceSeconds: 600,
        },
      });
      mockedRotatePushToken.mockResolvedValueOnce({
        id: 'push-1',
        name: 'Nightly restic backup',
        targetKind: 'service',
        address: '',
        protocol: 'push',
        enabled: true,
        failureThreshold: 1,
        push: {
          token: 'rotated-token-fedcba9876543210',
          scheduleType: 'cron',
          cronExpression: '0 3 * * *',
          graceSeconds: 600,
        },
      });

      render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={onSaved} />);

      fireEvent.change(screen.getByLabelText('Preset'), { target: { value: 'push-job' } });
      expect(await screen.findByTestId('availability-push-config')).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Test probe' })).not.toBeInTheDocument();
      expect(screen.queryByLabelText(/^Address/)).not.toBeInTheDocument();

      fireEvent.input(screen.getByLabelText('Name'), {
        target: { value: 'Nightly restic backup' },
      });
      fireEvent.change(screen.getByLabelText('Schedule type'), { target: { value: 'cron' } });
      fireEvent.input(screen.getByLabelText(/^Cron expression \(5-field UTC\)/), {
        target: { value: '0 3 * * *' },
      });
      fireEvent.input(screen.getByLabelText(/^Grace period \(seconds\)/), {
        target: { value: '600' },
      });

      fireEvent.click(screen.getByRole('button', { name: 'Add service/device check' }));

      await waitFor(() =>
        expect(mockedCreate).toHaveBeenCalledWith(
          expect.objectContaining({
            name: 'Nightly restic backup',
            protocol: 'push',
            address: '',
            failureThreshold: 1,
            push: {
              scheduleType: 'cron',
              cronExpression: '0 3 * * *',
              graceSeconds: 600,
            },
          }),
        ),
      );

      // Keeps dialog open so the operator can copy the generated Ping URL.
      expect(onSaved).not.toHaveBeenCalled();
      const pingUrlInput = await screen.findByLabelText('Ping URL');
      expect((pingUrlInput as HTMLInputElement).value).toContain(
        '/api/push/initial-token-0123456789abcdef',
      );

      // Two-step rotate confirmation prevents accidental URL revocation.
      fireEvent.click(screen.getByRole('button', { name: 'Rotate URL' }));
      fireEvent.click(screen.getByRole('button', { name: 'Confirm rotate URL' }));

      await waitFor(() => expect(mockedRotatePushToken).toHaveBeenCalledWith('push-1'));
      await waitFor(() =>
        expect((screen.getByLabelText('Ping URL') as HTMLInputElement).value).toContain(
          '/api/push/rotated-token-fedcba9876543210',
        ),
      );

      fireEvent.click(screen.getByRole('button', { name: 'Done' }));
      expect(onSaved).toHaveBeenCalledTimes(1);
    });
  });

  it('asks for a missing address at the field instead of sending it', async () => {
    render(() => <AvailabilityTargetSlot onCancel={vi.fn()} onSaved={vi.fn()} />);
    const address = screen.getByLabelText(/^Address/);
    for (const button of ['Test probe', /^Add /]) {
      fireEvent.click(screen.getByRole('button', { name: button }));
      expect(screen.getByRole('alert')).toHaveTextContent('Enter the address to check.');
      expect(address).toHaveAttribute('aria-invalid', 'true');
      expect(address).toHaveFocus();
      fireEvent.input(address, { target: { value: '192.0.2.10' } });
      expect(screen.queryByText('Enter the address to check.')).not.toBeInTheDocument();
      fireEvent.input(address, { target: { value: ' ' } });
    }
    expect(AvailabilityTargetsAPI.test).not.toHaveBeenCalled();
    expect(AvailabilityTargetsAPI.create).not.toHaveBeenCalled();
  });
});
