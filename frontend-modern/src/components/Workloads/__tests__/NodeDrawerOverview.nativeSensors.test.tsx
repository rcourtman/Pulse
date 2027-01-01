import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { HostNativeSensor } from '@/types/api';
import type { Resource } from '@/types/resource';
import { nodeFromResource } from '@/utils/resourceStateAdapters';

const chartsApiMocks = vi.hoisted(() => ({ getMetricsHistory: vi.fn() }));
vi.mock('@/api/charts', async () => ({
  ...(await vi.importActual<typeof import('@/api/charts')>('@/api/charts')),
  ChartsAPI: { getMetricsHistory: chartsApiMocks.getMetricsHistory },
}));
const agentMetadataMocks = vi.hoisted(() => ({ getMetadata: vi.fn(), updateMetadata: vi.fn() }));
vi.mock('@/api/agentMetadata', async () => ({
  ...(await vi.importActual<typeof import('@/api/agentMetadata')>('@/api/agentMetadata')),
  AgentMetadataAPI: agentMetadataMocks,
}));
vi.mock('@/stores/license', () => ({
  isRangeLocked: () => false,
  loadRuntimeCapabilities: vi.fn(),
  maxHistoryDays: () => 7,
}));

import { NodeDrawer } from '../NodeDrawer';
import '../GuestDrawerHistory';

const makeProxmoxNodeResource = (nativeSensors?: HostNativeSensor[], stale = false): Resource => ({
  id: 'node-pve-sensors',
  type: 'agent',
  name: 'pve-ryzen',
  displayName: 'PVE Ryzen',
  platformId: 'homelab',
  platformType: 'proxmox-pve',
  sourceType: 'hybrid',
  sources: ['proxmox-pve', 'agent'],
  status: 'online',
  lastSeen: 1794934800000,
  cpu: { current: 18 },
  memory: { current: 42, total: 64 * 1024 ** 3, used: 27 * 1024 ** 3 },
  disk: { current: 22, total: 500 * 1024 ** 3, used: 110 * 1024 ** 3 },
  platformData: {
    linkedAgentId: 'agent:pve-ryzen',
    proxmox: { nodeName: 'pve-ryzen', pveVersion: 'pve-manager/9.3.1' },
  },
  agent: {
    agentId: 'pve-ryzen',
    stale,
    sensors: {
      native: nativeSensors,
      gpu: [{ id: '0', name: 'AMD Radeon', temperatureCelsius: 52, utilizationPercent: 10 }],
    },
  },
});

beforeEach(() => {
  agentMetadataMocks.getMetadata.mockResolvedValue({ id: 'pve-ryzen' });
  chartsApiMocks.getMetricsHistory.mockResolvedValue({
    resourceType: 'node',
    resourceId: 'node-pve-sensors',
    range: '24h',
    start: 1794848400000,
    end: 1794934800000,
    source: 'store',
    metrics: {},
  });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe('NodeDrawerOverview native hardware sensors (#7167)', () => {
  it('renders chip-grouped sensors.native inside Details without disturbing top-level Sensors', () => {
    const node = nodeFromResource(
      makeProxmoxNodeResource([
        {
          id: 'spd5118-i2c-0-50/temp1',
          chip: 'spd5118-i2c-0-50',
          adapter: 'SMBus PIIX4 adapter at 0b00',
          channel: 'temp1',
          label: 'temp1',
          kind: 'temperature',
          unit: 'celsius',
          value: 55.5,
          status: 'ok',
        },
        {
          id: 'spd5118-i2c-0-51/temp1',
          chip: 'spd5118-i2c-0-51',
          adapter: 'SMBus PIIX4 adapter at 0b00',
          channel: 'temp1',
          label: 'temp1',
          kind: 'temperature',
          unit: 'celsius',
          value: 56.0,
          status: 'ok',
        },
        {
          id: 'r8169_0_300:00/temp1',
          chip: 'r8169_0_300:00',
          adapter: 'PCI adapter',
          channel: 'temp1',
          label: 'temp1',
          kind: 'temperature',
          unit: 'celsius',
          value: 58.0,
          status: 'ok',
        },
        {
          id: 'mt7921_phy0/temp1',
          chip: 'mt7921_phy0',
          adapter: 'PCI adapter',
          channel: 'temp1',
          label: 'temp1',
          kind: 'temperature',
          unit: 'celsius',
          value: 58.5,
          status: 'ok',
        },
        {
          id: 'nct6798-isa-0290/fan1',
          chip: 'nct6798-isa-0290',
          channel: 'fan1',
          label: 'CPU Fan',
          kind: 'fan',
          unit: 'rpm',
          value: 1320,
          status: 'ok',
        },
        {
          id: 'nct6798-isa-0290/temp8',
          chip: 'nct6798-isa-0290',
          channel: 'temp8',
          label: 'Open Channel',
          kind: 'temperature',
          unit: 'celsius',
          value: -127,
          status: 'invalid',
        },
      ]),
    )!;

    render(() => <NodeDrawer node={node} />);

    // Existing GPU summary stays outside Details.
    const topSensors = within(screen.getByTestId('node-drawer-sensors'));
    expect(topSensors.getByText('AMD Radeon · 52°C · 10%')).toBeVisible();

    const details = screen.getByTestId('node-technical-details') as HTMLDetailsElement;
    expect(details).not.toHaveAttribute('open');
    fireEvent.click(within(details).getByText('Details'));

    const nativeSection = within(screen.getByTestId('node-drawer-native-sensors'));
    expect(nativeSection.getByText('Hardware sensors')).toBeVisible();
    const chipGroups = nativeSection.getAllByTestId('native-sensor-chip-group');
    expect(chipGroups.map((el) => el.getAttribute('data-sensor-chip'))).toEqual([
      'mt7921_phy0',
      'nct6798-isa-0290',
      'r8169_0_300:00',
      'spd5118-i2c-0-50',
      'spd5118-i2c-0-51',
    ]);
    expect(nativeSection.getByText('55.5°C')).toBeVisible();
    expect(nativeSection.getByText('56.0°C')).toBeVisible();
    expect(nativeSection.getByText('58.0°C')).toBeVisible();
    expect(nativeSection.getByText('58.5°C')).toBeVisible();
    expect(nativeSection.getByText('1,320 RPM')).toBeVisible();
    expect(nativeSection.getByText('Invalid')).toBeVisible();
    expect(nativeSection.queryByText('-127.0°C')).toBeNull();
  });

  it('qualifies silent-agent native readings as last known, removes them when cleared, and escapes labels', () => {
    const rawLabel = '<img src=x onerror=alert(1)> DIMM';
    const [node, setNode] = createSignal(
      nodeFromResource(
        makeProxmoxNodeResource(
          [
            {
              id: 'spd5118-i2c-0-50/temp1',
              chip: 'spd5118-i2c-0-50',
              channel: 'temp1',
              label: rawLabel,
              kind: 'temperature',
              unit: 'celsius',
              value: 54.5,
              status: 'ok',
            },
          ],
          false,
        ),
      )!,
    );

    render(() => <NodeDrawer node={node()} />);
    const details = screen.getByTestId('node-technical-details') as HTMLDetailsElement;
    details.open = true;

    const nativeSection = screen.getByTestId('node-drawer-native-sensors');
    expect(within(nativeSection).getByText(rawLabel)).toBeVisible();
    expect(nativeSection.querySelector('img')).toBeNull();
    expect(within(nativeSection).getByText('54.5°C')).toBeVisible();

    setNode({ ...node(), sensorsStale: true });
    expect(within(nativeSection).getByText('54.5°C (last known)')).toHaveAttribute(
      'title',
      'spd5118-i2c-0-50/temp1 · Last known reading, not current: host agent stopped reporting',
    );

    setNode({ ...node(), sensors: undefined, sensorsStale: false });
    expect(screen.queryByTestId('node-drawer-native-sensors')).toBeNull();
  });

  it('charts a chosen sensor with the CPU and offers the sensor picker (#3565)', async () => {
    agentMetadataMocks.getMetadata.mockResolvedValue({
      id: 'pve-ryzen',
      sensorPreferences: { 'applesmc-isa-0300/temp1': { name: 'Battery', history: true } },
    });
    const node = nodeFromResource(
      makeProxmoxNodeResource([
        {
          id: 'applesmc-isa-0300/temp1',
          chip: 'applesmc-isa-0300',
          channel: 'temp1',
          label: 'TB0T',
          kind: 'temperature',
          unit: 'celsius',
          value: 34.2,
          status: 'ok',
        },
      ]),
    )!;
    render(() => <NodeDrawer node={node} />);

    expect(agentMetadataMocks.getMetadata).toHaveBeenCalledWith('pve-ryzen');
    const charts = within(await screen.findByTestId('guest-history-region'));
    expect((await charts.findAllByText('Battery')).length).toBeGreaterThan(0);

    (screen.getByTestId('node-technical-details') as HTMLDetailsElement).open = true;
    const sensors = within(screen.getByTestId('node-drawer-native-sensors'));
    expect(sensors.getByText('Battery')).toBeVisible();
    fireEvent.click(sensors.getByRole('button', { name: 'Manage sensors' }));
    const dialog = within(await screen.findByRole('dialog', { name: 'Manage sensors' }));
    expect(await dialog.findByDisplayValue('Battery')).toBeVisible();
    expect(dialog.getByText('TB0T')).toBeVisible();
  });
});
