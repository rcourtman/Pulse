import { describe, expect, it } from 'vitest';
import { getAgentCapabilityLabel } from '@/utils/agentCapabilityPresentation';

describe('agentCapabilityPresentation', () => {
  it('uses canonical labels for unified agent capabilities', () => {
    expect(getAgentCapabilityLabel('agent')).toBe('Agent');
    expect(getAgentCapabilityLabel('docker')).toBe('Docker');
    expect(getAgentCapabilityLabel('kubernetes')).toBe('Kubernetes');
    expect(getAgentCapabilityLabel('proxmox')).toBe('Proxmox');
    expect(getAgentCapabilityLabel('truenas')).toBe('TrueNAS');
    expect(getAgentCapabilityLabel('availability')).toBe('Availability');
  });
});
