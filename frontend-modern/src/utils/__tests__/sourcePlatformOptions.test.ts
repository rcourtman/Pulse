import { describe, expect, it } from 'vitest';
import { buildSourcePlatformOptions, orderSourcePlatformKeys } from '@/utils/sourcePlatformOptions';

describe('sourcePlatformOptions', () => {
  it('orders canonical source platform keys with preferred source ordering', () => {
    expect(orderSourcePlatformKeys(['truenas', 'pbs', 'availability', 'agent', 'docker'])).toEqual([
      'agent',
      'availability',
      'truenas',
      'proxmox-pbs',
      'docker',
    ]);
  });

  it('builds canonical source option labels from shared platform labels', () => {
    expect(buildSourcePlatformOptions(['pbs', 'proxmox', 'custom-source'])).toEqual([
      { key: 'proxmox-pve', label: 'PVE' },
      { key: 'proxmox-pbs', label: 'PBS' },
      { key: 'custom-source', label: 'Custom Source' },
    ]);
    expect(buildSourcePlatformOptions(['network-endpoint'])).toEqual([
      { key: 'availability', label: 'Availability' },
    ]);
  });

  it('puts every platform in the default order with its customer-facing label', () => {
    const options = buildSourcePlatformOptions([
      'vmware-vsphere',
      'kubernetes',
      'docker',
      'proxmox-pmg',
      'proxmox-pbs',
      'proxmox-pve',
      'truenas',
      'availability',
      'agent',
    ]);
    expect(options.map((option) => option.key)).toEqual([
      'agent',
      'availability',
      'truenas',
      'proxmox-pve',
      'proxmox-pbs',
      'proxmox-pmg',
      'docker',
      'kubernetes',
      'vmware-vsphere',
    ]);
    expect(options.find((option) => option.key === 'docker')?.label).toBe('Docker / Podman');
  });
});
