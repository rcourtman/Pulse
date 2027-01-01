import { createRoot } from 'solid-js';
import { describe, expect, it } from 'vitest';

import { buildProjectedOverrides } from '@/features/alerts/alertOverridesModel';
import {
  agentGPUResourceId,
  parseAgentGPUResourceId,
  parseAgentSensorResourceId,
} from '@/features/alerts/agentSensorIdentity';
import type { HostGPUSensor } from '@/types/api';
import type { Resource } from '@/types/resource';

import type { Override, ThresholdsTableProps } from '../../types';
import { useThresholdsHostData } from '../useThresholdsHostData';

const MODEL = 'NVIDIA GeForce RTX 4090';

const gpu = (id: string, name = MODEL): HostGPUSensor => ({
  id,
  name,
  temperatureCelsius: 61,
  utilizationPercent: 42.4,
  memoryUsedBytes: 6 * 2 ** 30,
  memoryTotalBytes: 24 * 2 ** 30,
});

const machine = (
  id: string,
  hostId: string,
  name: string,
  gpus: HostGPUSensor[],
  status: Resource['status'] = 'online',
): Resource =>
  ({
    id,
    name,
    displayName: name,
    type: 'agent',
    status,
    agent: { agentId: hostId, sensors: { gpu: gpus } },
  }) as unknown as Resource;

const gpuOverride = (
  hostId: string,
  gpuId: string,
  thresholds: Override['thresholds'],
): Override => ({
  id: agentGPUResourceId(hostId, gpuId),
  name: `GPU ${gpuId}`,
  type: 'agentGPU',
  thresholds,
});

const gpuRows = (agents: Resource[], overrides: Override[] = [], search = '') =>
  createRoot((dispose) => {
    const data = useThresholdsHostData({
      props: {
        agents,
        overrides: () => overrides,
        agentDefaults: {},
        nodeDefaults: {},
      } as unknown as ThresholdsTableProps,
      editingId: () => null,
      searchTerm: () => search,
    });
    const result = {
      rows: data.agentGPUsWithOverrides(),
      groups: data.agentGPUsGroupedByAgent(),
      total: data.agentGPUsTotal(),
    };
    dispose();
    return result;
  });

describe('agentGPUResourceId', () => {
  it('matches the backend key and stays apart from sensor keys', () => {
    expect(agentGPUResourceId('host-1', '0')).toBe('agent:host-1/gpu:30');
    expect(parseAgentGPUResourceId('agent:host-1/gpu:30')).toEqual({
      hostId: 'host-1',
      gpuId: '0',
    });
    expect(parseAgentSensorResourceId('agent:host-1/gpu:30')).toBeNull();
    expect(parseAgentGPUResourceId('agent:host-1/sensor:30')).toBeNull();
  });
});

describe('useThresholdsHostData machine GPUs', () => {
  it('lists each GPU under its machine, Off by default, with its readings', () => {
    const { rows, groups, total } = gpuRows([
      machine('res-1', 'host-1', 'ai-box', [gpu('0'), gpu('1')]),
      machine('res-2', 'host-2', 'desk', [gpu('0', 'NVIDIA T400')]),
      machine('res-3', 'host-3', 'nas', []),
    ]);

    expect(total).toBe(3);
    expect(groups['res-1'].map((row) => row.name)).toEqual([`${MODEL}, GPU 0`, `${MODEL}, GPU 1`]);
    expect(groups['res-2'].map((row) => row.name)).toEqual(['NVIDIA T400']);
    expect(groups['res-3']).toBeUndefined();
    expect(rows[1]).toMatchObject({
      id: 'agent:host-1/gpu:31',
      type: 'agentGPU',
      node: 'ai-box',
      subtitle: '61°C · GPU 42% · Memory 25%',
      thresholds: {},
      defaults: { temperature: 0, gpu: 0, memory: 0 },
      presentationDefaults: true,
      hasOverride: false,
    });
  });

  it('keeps GPUs with saved limits that are missing, silent or on an unknown machine', () => {
    const overrides = [
      gpuOverride('host-1', '0', { temperature: 85 }),
      gpuOverride('host-1', '3', { gpu: 95 }),
      gpuOverride('gone', '0', { memory: 90 }),
    ];
    const online = gpuRows([machine('res-1', 'host-1', 'ai-box', [gpu('0')])], overrides);
    expect(
      online.rows.map((row) => [row.name, row.hasOverride, row.readingMessage, row.thresholds]),
    ).toEqual([
      [MODEL, true, undefined, { temperature: 85 }],
      [
        'GPU 3',
        true,
        'Not reported by this machine. Saved alert settings are retained.',
        { gpu: 95 },
      ],
      ['GPU 0', true, 'Machine not found. Saved alert settings are retained.', { memory: 90 }],
    ]);

    const offline = gpuRows([machine('res-1', 'host-1', 'ai-box', [gpu('0')], 'offline')]);
    expect(offline.rows[0]).toMatchObject({
      subtitle: undefined,
      readingMessage: 'Machine is not reporting, so there is no current reading.',
    });
  });

  it('searches by model and machine', () => {
    const agents = [
      machine('res-1', 'host-1', 'ai-box', [gpu('0')]),
      machine('res-2', 'host-2', 'desk', [gpu('0', 'NVIDIA T400')]),
    ];
    expect(gpuRows(agents, [], 't400').rows.map((row) => row.node)).toEqual(['desk']);
    expect(gpuRows(agents, [], 'AI-box').rows.map((row) => row.name)).toEqual([MODEL]);
  });
});

describe('buildProjectedOverrides machine GPUs', () => {
  it('projects all three limits with the machine name', () => {
    const box = machine('res-1', 'host-1', 'ai-box', []);
    const id = agentGPUResourceId('host-1', '0');
    const limit = (trigger: number) => ({ trigger, clear: trigger - 5 });

    const projected = buildProjectedOverrides({
      rawConfig: { [id]: { temperature: limit(85), gpu: limit(95), memory: limit(90) } },
      nodeResources: [],
      vmResources: [],
      containerResources: [],
      storageResources: [],
      agentResourceList: [box],
      containerRuntimeResources: [],
      getChildren: () => [],
      pbsInstanceById: new Map(),
      allResources: [box],
    } as unknown as Parameters<typeof buildProjectedOverrides>[0]);

    expect(projected).toEqual([
      expect.objectContaining({
        id,
        name: 'GPU 0',
        type: 'agentGPU',
        node: 'ai-box',
        thresholds: { temperature: 85, gpu: 95, memory: 90 },
      }),
    ]);
  });
});
