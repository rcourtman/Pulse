import { describe, expect, it } from 'vitest';
import {
  buildCustomSensorRows,
  buildNativeSensorChipGroups,
  buildTemperatureRows,
  getAgentSensorTemperatureTone,
  HOST_AGENT_STOPPED_REPORTING_REASON,
  formatInteger,
  formatSensorName,
  formatSourceType,
  toAgentFromResource,
  toNodeFromProxmox,
} from '@/components/Infrastructure/resourceDetailMappers';
import { agentSensorResourceId } from '@/features/alerts/agentSensorIdentity';
import type { AlertConfig } from '@/types/alerts';
import type { Alert } from '@/types/api';
import type { PhysicalDiskCollectionStatus, Resource } from '@/types/resource';
import { temperatureStore } from '@/utils/temperature';

const createHybridHostResource = (): Resource =>
  ({
    id: 'resource:host:hash-1',
    type: 'agent',
    name: 'tower',
    displayName: 'Tower',
    platformId: 'tower',
    platformType: 'proxmox-pve',
    sourceType: 'hybrid',
    status: 'online',
    lastSeen: Date.now(),
    cpu: { current: 15 },
    memory: { current: 0.25, total: 1024, used: 256, free: 768 },
    disk: { current: 0.25, total: 2048, used: 512, free: 1536 },
    platformData: {
      proxmox: {
        nodeName: 'pve-node-1',
      },
      agent: {
        agentId: 'agent-canonical',
        agentVersion: '1.2.3',
        hostname: 'tower.local',
        osName: 'Unraid',
        kernelVersion: '6.1.0',
      },
    },
  }) as unknown as Resource;

describe('resourceDetailMappers', () => {
  describe('formatInteger', () => {
    it('returns dash for undefined', () => {
      expect(formatInteger(undefined)).toBe('—');
    });

    it('returns dash for null', () => {
      expect(formatInteger(undefined)).toBe('—');
    });

    it('returns dash for NaN', () => {
      expect(formatInteger(NaN)).toBe('—');
    });

    it('formats integer with commas', () => {
      expect(formatInteger(1000)).toBe('1,000');
      expect(formatInteger(1000000)).toBe('1,000,000');
    });

    it('rounds decimal values', () => {
      expect(formatInteger(1000.7)).toBe('1,001');
      expect(formatInteger(1000.3)).toBe('1,000');
    });

    it('handles zero', () => {
      expect(formatInteger(0)).toBe('0');
    });

    it('handles negative numbers', () => {
      expect(formatInteger(-1000)).toBe('-1,000');
    });
  });

  describe('formatSourceType', () => {
    it('returns Hybrid for hybrid', () => {
      expect(formatSourceType('hybrid')).toBe('Hybrid');
    });

    it('returns Agent for agent', () => {
      expect(formatSourceType('agent')).toBe('Agent');
    });

    it('returns API for api', () => {
      expect(formatSourceType('api')).toBe('API');
    });

    it('returns unknown source type as-is', () => {
      expect(formatSourceType('unknown-source' as any)).toBe('unknown-source');
    });
  });

  describe('formatSensorName', () => {
    it('strips sensor prefixes and title-cases the remainder with the shared helper', () => {
      expect(formatSensorName('fan1_cpu_temp')).toBe('Cpu Temp');
      expect(formatSensorName('disk_0_temp')).toBe('0 Temp');
      expect(formatSensorName('')).toBe('');
    });
  });

  describe('buildTemperatureRows', () => {
    it('surfaces macOS thermal pressure without inventing Celsius temperatures', () => {
      const rows = buildTemperatureRows({
        thermalState: {
          source: 'pmset',
          pressure: 'constrained',
          limitsPercent: {
            cpu_speed_limit: 80,
            scheduler_limit: 100,
          },
        },
      });

      expect(rows).toEqual([
        {
          label: 'Thermal pressure',
          value: 'Constrained',
          valueTitle: 'Constrained via pmset',
        },
        {
          label: 'Speed Limit',
          value: '80%',
          valueTitle: 'Speed Limit 80%',
        },
      ]);
    });

    it('surfaces typed GPU utilization and memory readings', () => {
      const rows = buildTemperatureRows({
        temperatureCelsius: {
          gpu_nvidia_0: 63,
          cpu_package: 41,
        },
        gpu: [
          {
            id: '0',
            name: 'NVIDIA RTX A6000',
            temperatureCelsius: 63,
            utilizationPercent: 0,
            memoryUsedBytes: 2 * 1024 * 1024 * 1024,
            memoryTotalBytes: 48 * 1024 * 1024 * 1024,
          },
        ],
      });

      expect(rows).toEqual([
        {
          label: 'GPU 0',
          value: 'NVIDIA RTX A6000 · 63°C · 0% · 2.00 GB / 48.0 GB',
          valueTitle: 'NVIDIA RTX A6000 · 63°C · 0% · 2.00 GB / 48.0 GB',
        },
        {
          label: 'Package',
          value: '41°C',
          valueTitle: '41.0°C',
        },
      ]);

      temperatureStore.setUnit('fahrenheit');
      try {
        expect(
          buildTemperatureRows({
            temperatureCelsius: { cpu_package: 41 },
            additional: { vrm_temp: 55.6 },
            smart: [
              {
                device: 'sdb',
                temperature: 38,
                collection: { temperature: { state: 'available', source: 'smartctl' } },
              },
            ],
          }),
        ).toEqual([
          { label: 'Package', value: '106°F', valueTitle: '105.8°F' },
          { label: 'VRM Temp', value: '132°F', valueTitle: '132.1°F' },
          { label: 'Disk sdb', value: '100°F', valueTitle: '100.4°F' },
        ]);
      } finally {
        temperatureStore.setUnit('celsius');
      }
    });

    it('surfaces host power, fan, and additional sensor rows', () => {
      const rows = buildTemperatureRows({
        temperatureCelsius: {
          cpu_package: 41,
        },
        additional: {
          vrm_temp: 55.6,
        },
        fanRpm: {
          chassis_fan: 1199.6,
        },
        powerWatts: {
          cpu_package: 82.4,
          dram: 13.2,
        },
      });

      expect(rows).toEqual([
        {
          label: 'Package',
          value: '41°C',
          valueTitle: '41.0°C',
        },
        {
          label: 'VRM Temp',
          value: '56°C',
          valueTitle: '55.6°C',
        },
        {
          label: 'Chassis Fan',
          value: '1,200 RPM',
          valueTitle: 'Chassis Fan 1,200 RPM',
        },
        {
          label: 'CPU Package Power',
          value: '82.4 W',
          valueTitle: 'CPU Package Power 82.4 W',
        },
        {
          label: 'DRAM Power',
          value: '13.2 W',
          valueTitle: 'DRAM Power 13.2 W',
        },
      ]);
    });

    it('marks a silent agent disk temperature as last known and drops disks without one', () => {
      const rows = buildTemperatureRows({
        smart: [
          {
            device: 'sda',
            temperature: 71,
            // A host agent past its reporting lease keeps its last reading.
            collection: {
              temperature: {
                state: 'unavailable',
                source: 'host_agent',
                reason: 'host agent stopped reporting',
              },
            },
          },
          {
            device: 'sdb',
            temperature: 38,
            collection: { temperature: { state: 'available', source: 'smartctl' } },
          },
          {
            device: 'sdc',
            temperature: 0,
            collection: {
              temperature: {
                state: 'unsupported',
                source: 'smartctl',
                reason: 'device did not expose a temperature reading',
              },
            },
          },
        ],
      });

      expect(rows).toEqual([
        {
          label: 'Disk sda',
          value: '71°C (last known)',
          valueTitle: 'Last known reading, not current: host agent stopped reporting',
        },
        { label: 'Disk sdb', value: '38°C', valueTitle: '38.0°C' },
      ]);
    });

    it("marks a silent agent's sensor readings last known and leaves disks to their own state", () => {
      const rows = buildTemperatureRows(
        {
          thermalState: { pressure: 'serious' },
          temperatureCelsius: { 'cpu.package': 45 },
          fanRpm: { chassis_fan: 1200 },
          smart: [
            {
              device: 'sda',
              temperature: 38,
              collection: { temperature: { state: 'available', source: 'smartctl' } },
            },
          ],
        },
        { lastKnownReason: HOST_AGENT_STOPPED_REPORTING_REASON },
      );

      const lastKnown = 'Last known reading, not current: host agent stopped reporting';
      expect(rows).toEqual([
        { label: 'Thermal pressure', value: 'Serious (last known)', valueTitle: lastKnown },
        { label: 'Cpu.package', value: '45°C (last known)', valueTitle: lastKnown },
        { label: 'Chassis Fan', value: '1,200 RPM (last known)', valueTitle: lastKnown },
        // A disk row follows its own collection state, which the backend
        // withdraws when the lease expires.
        { label: 'Disk sda', value: '38°C', valueTitle: '38.0°C' },
      ]);
      expect(buildTemperatureRows({ temperatureCelsius: { 'cpu.package': 45 } })).toEqual([
        { label: 'Cpu.package', value: '45°C', valueTitle: '45.0°C' },
      ]);
    });

    it('lists a SMART row only for a positive reading in any state, never a standby disk', () => {
      const states: (PhysicalDiskCollectionStatus | undefined)[] = [
        undefined,
        { temperature: { state: 'available', source: 'smartctl' } },
        { temperature: { state: 'unavailable', source: 'smartctl' } },
      ];
      for (const collection of states) {
        for (const temperature of [0, -3]) {
          expect(
            buildTemperatureRows({ smart: [{ device: 'sda', temperature, collection }] }),
          ).toEqual([]);
        }
      }

      expect(
        buildTemperatureRows({
          smart: [
            {
              device: 'sda',
              temperature: 44,
              standby: true,
              collection: { temperature: { state: 'unavailable', source: 'smartctl' } },
            },
            {
              device: 'sdb',
              temperature: 39,
              collection: { temperature: { state: 'missing', source: 'smartctl' } },
            },
          ],
        }),
      ).toEqual([
        {
          label: 'Disk sdb',
          value: '39°C (last known)',
          valueTitle: 'Last known reading, not current',
        },
      ]);
    });

    it('omits redundant flat lm-sensors maps when sensors.native is present while keeping GPU, power, and SMART rows', () => {
      const rows = buildTemperatureRows({
        temperatureCelsius: {
          cpu_package: 54,
          gpu_nvidia_0: 63,
          gpu_nvidia_1: 58,
        },
        additional: {
          spd5118_temp1: 55.5,
          r8169_0_300_temp1: 58,
        },
        fanRpm: {
          chassis_fan: 1200,
        },
        powerWatts: {
          cpu_package: 42.3,
        },
        gpu: [
          {
            id: '0',
            name: 'NVIDIA RTX 4090',
            temperatureCelsius: 63,
            utilizationPercent: 25,
          },
        ],
        smart: [
          {
            device: 'nvme0n1',
            temperature: 41,
            collection: { temperature: { state: 'available', source: 'smartctl' } },
          },
        ],
        native: [
          {
            id: 'spd5118-i2c-0-50/temp1',
            chip: 'spd5118-i2c-0-50',
            channel: 'temp1',
            label: 'temp1',
            kind: 'temperature',
            unit: 'celsius',
            value: 55.5,
            status: 'ok',
          },
        ],
      });

      expect(rows).toEqual([
        {
          label: 'GPU 0',
          value: 'NVIDIA RTX 4090 · 63°C · 25%',
          valueTitle: 'NVIDIA RTX 4090 · 63°C · 25%',
        },
        {
          label: 'Nvidia 1',
          value: '58°C',
          valueTitle: '58.0°C',
        },
        {
          label: 'CPU Package Power',
          value: '42.3 W',
          valueTitle: 'CPU Package Power 42.3 W',
        },
        {
          label: 'Disk nvme0n1',
          value: '41°C',
          valueTitle: '41.0°C',
        },
      ]);
    });
  });

  describe('buildNativeSensorChipGroups', () => {
    it('groups native sensors by exact chip, keeps duplicate chips separate, and disambiguates duplicate labels within a chip', () => {
      const groups = buildNativeSensorChipGroups({
        native: [
          {
            id: 'spd5118-i2c-0-51/temp1',
            chip: 'spd5118-i2c-0-51',
            adapter: 'SMBus PIIX4 adapter at 0b00',
            channel: 'temp1',
            label: 'temp1',
            kind: 'temperature',
            unit: 'celsius',
            value: 56.25,
            status: 'ok',
          },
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
            id: 'nvme-pci-0200/temp2',
            chip: 'nvme-pci-0200',
            adapter: 'PCI adapter',
            channel: 'temp2',
            label: 'Sensor 1',
            kind: 'temperature',
            unit: 'celsius',
            value: 44,
            status: 'ok',
          },
          {
            id: 'nvme-pci-0100/temp2',
            chip: 'nvme-pci-0100',
            adapter: 'PCI adapter',
            channel: 'temp2',
            label: 'Sensor 1',
            kind: 'temperature',
            unit: 'celsius',
            value: 39.5,
            status: 'ok',
          },
          {
            id: 'nct6798-isa-0290/fan2',
            chip: 'nct6798-isa-0290',
            adapter: 'ISA adapter',
            channel: 'fan2',
            label: 'Chassis Fan',
            kind: 'fan',
            unit: 'rpm',
            value: 1450.4,
            status: 'ok',
          },
          {
            id: 'nct6798-isa-0290/temp10',
            chip: 'nct6798-isa-0290',
            channel: 'temp10',
            label: 'Aux',
            kind: 'temperature',
            unit: 'celsius',
            value: 41.2,
            status: 'ok',
          },
          {
            id: 'nct6798-isa-0290/temp2',
            chip: 'nct6798-isa-0290',
            channel: 'temp2',
            label: 'Aux',
            kind: 'temperature',
            unit: 'celsius',
            value: 37.0,
            status: 'ok',
          },
          // Duplicate id should keep the first entry.
          {
            id: 'spd5118-i2c-0-50/temp1',
            chip: 'spd5118-i2c-0-50',
            channel: 'temp1',
            label: 'temp1',
            kind: 'temperature',
            unit: 'celsius',
            value: 99.9,
            status: 'ok',
          },
        ],
      });

      expect(groups).toEqual([
        {
          chip: 'nct6798-isa-0290',
          adapter: 'ISA adapter',
          rows: [
            {
              id: 'nct6798-isa-0290/temp2',
              label: 'Aux (temp2)',
              value: '37.0°C',
              valueTitle: 'nct6798-isa-0290/temp2 · 37.0°C · OK',
              status: 'ok',
            },
            {
              id: 'nct6798-isa-0290/temp10',
              label: 'Aux (temp10)',
              value: '41.2°C',
              valueTitle: 'nct6798-isa-0290/temp10 · 41.2°C · OK',
              status: 'ok',
            },
            {
              id: 'nct6798-isa-0290/fan2',
              label: 'Chassis Fan',
              value: '1,450 RPM',
              valueTitle: 'nct6798-isa-0290/fan2 · 1,450 RPM · OK',
              status: 'ok',
            },
          ],
        },
        {
          chip: 'nvme-pci-0100',
          adapter: 'PCI adapter',
          rows: [
            {
              id: 'nvme-pci-0100/temp2',
              label: 'Sensor 1',
              value: '39.5°C',
              valueTitle: 'nvme-pci-0100/temp2 · 39.5°C · OK',
              status: 'ok',
            },
          ],
        },
        {
          chip: 'nvme-pci-0200',
          adapter: 'PCI adapter',
          rows: [
            {
              id: 'nvme-pci-0200/temp2',
              label: 'Sensor 1',
              value: '44.0°C',
              valueTitle: 'nvme-pci-0200/temp2 · 44.0°C · OK',
              status: 'ok',
            },
          ],
        },
        {
          chip: 'spd5118-i2c-0-50',
          adapter: 'SMBus PIIX4 adapter at 0b00',
          rows: [
            {
              id: 'spd5118-i2c-0-50/temp1',
              label: 'temp1',
              value: '55.5°C',
              valueTitle: 'spd5118-i2c-0-50/temp1 · 55.5°C · OK',
              status: 'ok',
            },
          ],
        },
        {
          chip: 'spd5118-i2c-0-51',
          adapter: 'SMBus PIIX4 adapter at 0b00',
          rows: [
            {
              id: 'spd5118-i2c-0-51/temp1',
              label: 'temp1',
              value: '56.3°C',
              valueTitle: 'spd5118-i2c-0-51/temp1 · 56.3°C · OK',
              status: 'ok',
            },
          ],
        },
      ]);
    });

    it('marks invalid, unavailable, and silent-agent last-known native sensor readings explicitly', () => {
      const groups = buildNativeSensorChipGroups(
        {
          native: [
            {
              id: 'applesmc-isa-0300/temp1',
              chip: 'applesmc-isa-0300',
              channel: 'temp1',
              label: 'TA0P',
              kind: 'temperature',
              unit: 'celsius',
              value: -127,
              status: 'invalid',
            },
            {
              id: 'applesmc-isa-0300/temp2',
              chip: 'applesmc-isa-0300',
              channel: 'temp2',
              label: 'TB0T',
              kind: 'temperature',
              unit: 'celsius',
              status: 'ok',
            },
            {
              id: 'r8169_0_300:00/temp1',
              chip: 'r8169_0_300:00',
              channel: 'temp1',
              label: 'temp1',
              kind: 'temperature',
              unit: 'celsius',
              value: 58,
              status: 'ok',
            },
          ],
        },
        { lastKnownReason: HOST_AGENT_STOPPED_REPORTING_REASON },
      );

      expect(groups).toEqual([
        {
          chip: 'applesmc-isa-0300',
          rows: [
            {
              id: 'applesmc-isa-0300/temp1',
              label: 'TA0P',
              value: 'Invalid (last known)',
              valueTitle:
                'applesmc-isa-0300/temp1 · Invalid reading (-127.0°C) · Last known reading, not current: host agent stopped reporting',
              status: 'invalid',
            },
            {
              id: 'applesmc-isa-0300/temp2',
              label: 'TB0T',
              value: 'Unavailable (last known)',
              valueTitle:
                'applesmc-isa-0300/temp2 · Unavailable · Last known reading, not current: host agent stopped reporting',
              status: 'ok',
              unavailable: true,
            },
          ],
        },
        {
          chip: 'r8169_0_300:00',
          rows: [
            {
              id: 'r8169_0_300:00/temp1',
              label: 'temp1',
              value: '58.0°C (last known)',
              valueTitle:
                'r8169_0_300:00/temp1 · Last known reading, not current: host agent stopped reporting',
              status: 'ok',
            },
          ],
        },
      ]);
    });

    it('applies per-sensor override and open-alert tones on live temperature sensors only', () => {
      const pkgId = 'coretemp-isa-0000/temp1';
      const coreId = 'coretemp-isa-0000/temp2';
      const fanId = 'nct6775-isa-0290/fan1';
      const config = {
        hysteresisMargin: 5,
        overrides: {
          [agentSensorResourceId('lab-box', pkgId)]: { temperature: { trigger: 80, clear: 75 } },
          [agentSensorResourceId('lab-box', coreId)]: { temperature: { trigger: 80, clear: 75 } },
        },
      } as unknown as AlertConfig;
      const alerts: Alert[] = [
        {
          id: 'alert-core',
          type: 'temperature',
          level: 'warning',
          resourceId: agentSensorResourceId('lab-box', coreId),
          resourceName: 'lab-box (Core 0)',
          node: 'lab-box',
          instance: 'agent',
          message: 'Core 0 high',
          value: 81,
          threshold: 80,
          startTime: '2026-12-31T10:00:00Z',
          acknowledged: false,
        },
      ];
      const groups = buildNativeSensorChipGroups(
        {
          native: [
            {
              id: pkgId,
              chip: 'coretemp-isa-0000',
              channel: 'temp1',
              label: 'Package id 0',
              kind: 'temperature',
              unit: 'celsius',
              value: 84,
              status: 'ok',
            },
            {
              id: coreId,
              chip: 'coretemp-isa-0000',
              channel: 'temp2',
              label: 'Core 0',
              kind: 'temperature',
              unit: 'celsius',
              value: 71,
              status: 'ok',
            },
            {
              id: 'coretemp-isa-0000/temp3',
              chip: 'coretemp-isa-0000',
              channel: 'temp3',
              label: 'Core 1',
              kind: 'temperature',
              unit: 'celsius',
              value: 85,
              status: 'ok',
            },
            {
              id: fanId,
              chip: 'coretemp-isa-0000',
              channel: 'fan1',
              label: 'CPU Fan',
              kind: 'fan',
              unit: 'rpm',
              value: 1400,
              status: 'ok',
            },
          ],
        },
        {
          resolveNativeSensorTone: (sensorId, celsius) =>
            getAgentSensorTemperatureTone(config, 'agent:lab-box', alerts, sensorId, celsius),
        },
      );
      expect(groups[0]?.rows.map((r) => ({ id: r.id, tone: r.tone }))).toEqual([
        { id: pkgId, tone: 'danger' },
        { id: coreId, tone: 'warning' },
        { id: 'coretemp-isa-0000/temp3', tone: undefined },
        { id: fanId, tone: undefined },
      ]);
      // Retained/stale readings withhold live alert tone.
      const staleGroups = buildNativeSensorChipGroups(
        {
          native: [
            {
              id: pkgId,
              chip: 'coretemp-isa-0000',
              channel: 'temp1',
              label: 'Package id 0',
              kind: 'temperature',
              unit: 'celsius',
              value: 84,
              status: 'ok',
            },
          ],
        },
        {
          lastKnownReason: HOST_AGENT_STOPPED_REPORTING_REASON,
          resolveNativeSensorTone: (sensorId, celsius) =>
            getAgentSensorTemperatureTone(config, 'agent:lab-box', alerts, sensorId, celsius),
        },
      );
      expect(staleGroups[0]?.rows[0]?.tone).toBeUndefined();
    });
  });

  describe('GPU temperature tone', () => {
    it('colours a GPU row by the limit set on that GPU, and not when retained', () => {
      const config = {
        enabled: true,
        overrides: {
          [agentSensorResourceId('render', 'nvidia-smi/1')]: {
            temperature: { trigger: 85, clear: 80 },
          },
        },
      } as unknown as AlertConfig;
      const sensors = {
        gpu: [
          { id: '0', name: 'NVIDIA RTX A4000', temperatureCelsius: 90 },
          { id: '1', name: 'NVIDIA RTX A4000', temperatureCelsius: 90 },
        ],
      };
      const resolveNativeSensorTone = (sensorId: string, celsius: number) =>
        getAgentSensorTemperatureTone(config, 'render', [], sensorId, celsius);

      const live = buildTemperatureRows(sensors, { resolveNativeSensorTone });
      expect(live[0].tone).toBeUndefined();
      expect(live[1].tone).toBeDefined();

      const retained = buildTemperatureRows(sensors, {
        lastKnownReason: HOST_AGENT_STOPPED_REPORTING_REASON,
        resolveNativeSensorTone,
      });
      expect(retained[1].tone).toBeUndefined();
    });
  });

  describe('buildCustomSensorRows', () => {
    it('converts °C custom sensors to Fahrenheit when Fahrenheit is active', () => {
      temperatureStore.setUnit('fahrenheit');
      try {
        const rows = buildCustomSensorRows({
          custom: [
            {
              id: 'exhaust_temp',
              name: 'Exhaust Air',
              unit: '°C',
              value: 42,
              status: 'ok',
              observedAt: '2026-12-31T10:00:00Z',
            },
          ],
        });
        expect(rows[0]).toMatchObject({ label: 'Exhaust Air', value: '108°F' });
      } finally {
        temperatureStore.setUnit('celsius');
      }
    });

    it('formats units, status, and stale last-good values without treating them as temperatures', () => {
      expect(
        buildCustomSensorRows({
          custom: [
            {
              id: 'queue_depth',
              name: 'Queue depth',
              unit: 'items',
              value: 12.25,
              status: 'warning',
              observedAt: '2026-07-30T19:00:00Z',
            },
            {
              id: 'cache_hit_rate',
              name: 'Cache hit rate',
              unit: '%',
              value: 98.5,
              status: 'error',
              observedAt: '2026-07-30T18:55:00Z',
              error: 'probe timed out',
              stale: true,
            },
          ],
        }),
      ).toEqual([
        {
          label: 'Cache hit rate',
          value: '98.5% (stale)',
          valueTitle: '98.5% (stale) · Error · probe timed out',
        },
        {
          label: 'Queue depth',
          value: '12.25 items',
          valueTitle: '12.25 items · Warning',
        },
      ]);
    });

    it('shows unavailable for a failed sensor with no last-good value', () => {
      expect(
        buildCustomSensorRows({
          custom: [
            {
              id: 'failed',
              name: 'Failed probe',
              status: 'error',
              observedAt: '2026-07-30T19:00:00Z',
              error: 'invalid output',
            },
          ],
        }),
      ).toEqual([
        {
          label: 'Failed probe',
          value: 'Unavailable',
          valueTitle: 'Unavailable · Error · invalid output',
        },
      ]);
    });

    it('groups boolean and timestamp metrics and formats their typed values', () => {
      expect(
        buildCustomSensorRows({
          custom: [
            {
              id: 'backup_age',
              name: 'Last file backup',
              group: 'Main server',
              subgroup: 'Backup',
              kind: 'timestamp',
              value: 7_200,
              status: 'warning',
              observedAt: '2026-07-30T20:00:00Z',
              eventAt: '2026-07-30T18:00:00Z',
            },
            {
              id: 'dns_online',
              name: 'DNS online',
              group: 'Main server',
              subgroup: 'Services',
              kind: 'boolean',
              value: 0,
              status: 'critical',
              observedAt: '2026-07-30T20:00:00Z',
            },
          ],
        }),
      ).toEqual([
        {
          label: 'Main server / Backup / Last file backup',
          value: '2h ago',
          valueTitle: '2h ago · Warning',
        },
        {
          label: 'Main server / Services / DNS online',
          value: 'Offline',
          valueTitle: 'Offline · Critical',
        },
      ]);
    });

    it('formats an online boolean metric with an OK status', () => {
      expect(
        buildCustomSensorRows({
          custom: [
            {
              id: 'service_online',
              name: 'Checkout',
              group: 'Main server',
              subgroup: 'Services',
              kind: 'boolean',
              value: 1,
              status: 'ok',
              observedAt: '2026-07-30T20:00:00Z',
            },
          ],
        }),
      ).toEqual([
        {
          label: 'Main server / Services / Checkout',
          value: 'Online',
          valueTitle: 'Online · OK',
        },
      ]);
    });

    it('qualifies custom metrics as last known when the host agent is stale or errored without duplicating per-metric stale labels', () => {
      expect(
        buildCustomSensorRows(
          {
            custom: [
              {
                id: 'ups_load',
                name: 'Load',
                group: 'UPS',
                kind: 'number',
                value: 24,
                unit: '%',
                status: 'ok',
                observedAt: '2026-12-21T18:00:00Z',
              },
              {
                id: 'ups_temp',
                name: 'Temp',
                group: 'UPS',
                kind: 'number',
                value: 31,
                unit: '°C',
                status: 'warning',
                stale: true,
                observedAt: '2026-12-21T18:00:00Z',
              },
            ],
          },
          { lastKnownReason: 'host agent stopped reporting' },
        ),
      ).toEqual([
        {
          label: 'UPS / Load',
          value: '24% (last known)',
          valueTitle:
            '24% (last known) · OK · Last known reading, not current: host agent stopped reporting',
        },
        {
          label: 'UPS / Temp',
          value: '31°C (stale)',
          valueTitle:
            '31°C (stale) · Warning · Last known reading, not current: host agent stopped reporting',
        },
      ]);
    });
  });

  describe('toNodeFromProxmox', () => {
    it('preserves canonical linkedAgentId for hybrid hosts', () => {
      const node = toNodeFromProxmox(createHybridHostResource());

      expect(node?.linkedAgentId).toBe('agent-canonical');
    });
  });

  describe('toAgentFromResource', () => {
    it('uses the canonical actionable agent id instead of the hashed resource id', () => {
      const agent = toAgentFromResource(createHybridHostResource());

      expect(agent?.id).toBe('agent-canonical');
      expect(agent?.id).not.toBe('resource:host:hash-1');
    });

    it('reports no uptime for a silent agent, whose last report is not how long it has been up', () => {
      const base = createHybridHostResource();
      const reporting = { ...base, uptime: 2_500_000 } as Resource;
      expect(toAgentFromResource(reporting)?.uptimeSeconds).toBe(2_500_000);

      const silent = { ...reporting, agent: { stale: true } } as Resource;
      expect(toAgentFromResource(silent)?.uptimeSeconds).toBe(0);
    });

    it('preserves the local infrastructure display name for governed resources', () => {
      const agent = toAgentFromResource({
        ...createHybridHostResource(),
        name: 'secret-host',
        displayName: 'Tower',
        policy: {
          sensitivity: 'restricted',
          routing: { scope: 'local-only', redact: ['hostname', 'alias'] },
        },
        aiSafeSummary: 'restricted host summary safe for remote AI consumption',
      });

      expect(agent?.displayName).toBe('Tower');
    });
  });
});
