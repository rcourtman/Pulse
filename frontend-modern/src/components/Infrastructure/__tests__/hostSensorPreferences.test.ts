import { describe, expect, it } from 'vitest';

import { HOST_METRICS_HISTORY_GROUPS } from '@/components/shared/hostMetricsHistoryModel';
import { agentSensorHistoryMetric } from '@/features/alerts/agentSensorIdentity';
import type { HostNativeSensor } from '@/types/api';

import {
  getSensorCurrentMetrics,
  hasTemperatureSensors,
  withSensorHistorySeries,
  withSensorNames,
} from '../hostSensorPreferences';
import { buildNativeSensorChipGroups } from '../resourceDetailMappers';

const sensor = (
  chip: string,
  channel: string,
  label: string,
  value?: number,
): HostNativeSensor => ({
  id: `${chip}/${channel}`,
  chip,
  channel,
  label,
  kind: channel.startsWith('fan') ? 'fan' : 'temperature',
  unit: channel.startsWith('fan') ? 'rpm' : 'celsius',
  value,
  status: value === undefined ? 'invalid' : 'ok',
});

const native = [
  sensor('applesmc-isa-0300', 'temp1', 'TB0T', 34.2),
  sensor('nvme-pci-0100', 'temp1', 'Composite', 41),
  sensor('nvme-pci-0200', 'temp1', 'Composite'),
];
const groups = buildNativeSensorChipGroups({ native });
const thermals = (preferences: Parameters<typeof withSensorHistorySeries>[2]) =>
  withSensorHistorySeries(HOST_METRICS_HISTORY_GROUPS, groups, preferences).find(
    (group) => group.id === 'thermals',
  )!.series;

describe('host sensor preferences', () => {
  it('encodes the stored metric type like the backend', () => {
    expect(agentSensorHistoryMetric('applesmc-isa-0300/temp1')).toBe(
      'sensor:6170706c65736d632d6973612d303330302f74656d7031',
    );
  });

  it('leaves the charts alone until a sensor is chosen for history', () => {
    expect(withSensorHistorySeries(HOST_METRICS_HISTORY_GROUPS, groups, {})).toBe(
      HOST_METRICS_HISTORY_GROUPS,
    );
    expect(thermals({ 'applesmc-isa-0300/temp1': { name: 'Battery' } })).toHaveLength(1);
  });

  it('charts chosen sensors by name, and tells apart drives that share a label', () => {
    const series = thermals({
      'nvme-pci-0200/temp1': { history: true },
      'nvme-pci-0100/temp1': { history: true },
      'applesmc-isa-0300/temp1': { name: 'Battery', history: true },
      'usb-hid-0/temp1': { history: true },
    });
    expect(series.map((item) => item.label)).toEqual([
      'CPU',
      'Battery',
      'Composite (nvme-pci-0100/temp1)',
      'Composite (nvme-pci-0200/temp1)',
      // Unplugged: no chip label to show, and its history stays charted.
      'usb-hid-0/temp1',
    ]);
    expect(new Set(series.map((item) => item.color)).size).toBe(series.length);
    expect(series.every((item) => item.unit === 'C')).toBe(true);
  });

  it('offers only usable readings of chosen sensors as current values', () => {
    expect(
      getSensorCurrentMetrics(
        { native },
        {
          'applesmc-isa-0300/temp1': { history: true },
          'nvme-pci-0100/temp1': { name: 'Boot drive' },
          'nvme-pci-0200/temp1': { history: true },
        },
      ),
    ).toEqual({ [agentSensorHistoryMetric('applesmc-isa-0300/temp1')]: 34.2 });
  });

  it('shows a saved name and keeps the chip label in the title', () => {
    const [battery] = withSensorNames(groups, { 'applesmc-isa-0300/temp1': { name: 'Battery' } });
    expect(battery.rows[0].label).toBe('Battery');
    expect(battery.rows[0].valueTitle).toContain('TB0T · applesmc-isa-0300/temp1');
  });

  it('does not count fans as temperature sensors', () => {
    const fans = buildNativeSensorChipGroups({ native: [sensor('nct6798', 'fan1', 'CPU', 900)] });
    expect(hasTemperatureSensors(fans)).toBe(false);
    expect(hasTemperatureSensors(groups)).toBe(true);
  });
});
