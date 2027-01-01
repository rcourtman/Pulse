import { createRoot } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { agentSensorResourceId } from '@/features/alerts/agentSensorIdentity';
import type { Resource } from '@/types/resource';
import { useResourceDetailDrawerDerivedState } from '../useResourceDetailDrawerDerivedState';

const activation = vi.hoisted(() => ({ config: null as unknown }));
vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    config: () => activation.config,
    detectionEnabled: () => true,
  }),
}));

const machine = {
  id: 'agent-render',
  name: 'render',
  displayName: 'render',
  type: 'agent',
  platformId: 'render',
  platformType: 'agent',
  sourceType: 'agent',
  status: 'online',
  lastSeen: Date.now(),
  agent: {
    agentId: 'render',
    hostname: 'render',
    sensors: {
      gpu: [
        { id: '0', name: 'NVIDIA RTX A4000', temperatureCelsius: 88 },
        { id: '1', name: 'NVIDIA RTX A4000', temperatureCelsius: 88 },
      ],
    },
  },
} as unknown as Resource;

const gpuTones = () =>
  createRoot((dispose) => {
    const derived = useResourceDetailDrawerDerivedState({
      resource: machine,
      debugEnabled: () => false,
      resourceIntelligence: () => null,
    });
    const tones = derived.temperatureRows().map((row) => [row.label, row.tone]);
    dispose();
    return tones;
  });

afterEach(() => {
  activation.config = null;
});

describe('machine drawer GPU temperatures', () => {
  it('colours only the GPU that is over its own limit', () => {
    activation.config = { enabled: true, overrides: {} };
    expect(gpuTones()).toEqual([
      ['GPU 0', undefined],
      ['GPU 1', undefined],
    ]);

    activation.config = {
      enabled: true,
      overrides: {
        [agentSensorResourceId('render', 'nvidia-smi/1')]: {
          temperature: { trigger: 85, clear: 80 },
        },
      },
    };
    expect(gpuTones()).toEqual([
      ['GPU 0', undefined],
      ['GPU 1', 'danger'],
    ]);
  });
});
