import { describe, expect, it } from 'vitest';
import {
  buildNodeModalMonitoringPayload,
  getNodeEndpointHelp,
  getNodeEndpointPlaceholder,
  getNodeGuestUrlPlaceholder,
  getNodeModalDefaultFormData,
  getNodeModalTestResultPresentation,
  getNodeMonitoringCoverageCopy,
  getNodeProductName,
  getNodeTokenIdPlaceholder,
  getNodeUsernameHelp,
  getNodeUsernamePlaceholder,
  isPVENodeAllowedByFilter,
  parsePVENodeFilterList,
} from '@/utils/nodeModalPresentation';

describe('nodeModalPresentation', () => {
  it('returns canonical default form data per proxmox node type', () => {
    expect(getNodeModalDefaultFormData('pve')).toMatchObject({
      authType: 'token',
      setupMode: 'auto',
      verifySSL: true,
      monitorPhysicalDisks: false,
      includeNodes: '',
      excludeNodes: '',
      clusterEndpointOverrides: {},
      clusterNodeDisplayNames: {},
    });
    expect(getNodeModalDefaultFormData('pbs')).toMatchObject({
      authType: 'token',
      setupMode: 'auto',
      verifySSL: true,
      excludeDatastores: '',
    });
    expect(getNodeModalDefaultFormData('pmg')).toMatchObject({
      authType: 'password',
      setupMode: 'manual',
      monitorMailStats: true,
      monitorQueues: true,
    });
  });

  it('returns canonical node product and field copy', () => {
    expect(getNodeProductName('pve')).toBe('Proxmox VE');
    expect(getNodeProductName('pbs')).toBe('Proxmox Backup Server');
    expect(getNodeProductName('pmg')).toBe('Proxmox Mail Gateway');

    expect(getNodeEndpointPlaceholder('pve')).toBe('https://proxmox.example.com:8006');
    expect(getNodeEndpointPlaceholder('pbs')).toBe('https://backup.example.com:8007');
    expect(getNodeEndpointPlaceholder('pmg')).toBe('https://mail-gateway.example.com:8006');

    expect(getNodeGuestUrlPlaceholder('pve')).toBe('https://pve.yourdomain.com');
    expect(getNodeGuestUrlPlaceholder('pbs')).toBe('https://pbs.yourdomain.com');
    expect(getNodeGuestUrlPlaceholder('pmg')).toBe('https://pmg.yourdomain.com');
  });

  it('returns canonical auth hints and monitoring coverage text', () => {
    expect(getNodeEndpointHelp('pve')).toBeNull();
    expect(getNodeEndpointHelp('pbs')).toContain('Default port is 8007');
    expect(getNodeEndpointHelp('pmg')).toContain('Default port is 8006');

    expect(getNodeUsernamePlaceholder('pve')).toBe('root@pam');
    expect(getNodeUsernamePlaceholder('pbs')).toBe('admin@pbs');
    expect(getNodeUsernamePlaceholder('pmg')).toBe('root@pam');

    expect(getNodeUsernameHelp('pve')).toBeNull();
    expect(getNodeUsernameHelp('pbs')).toContain('admin@pbs');
    expect(getNodeUsernameHelp('pmg')).toContain('api@pmg');

    expect(getNodeTokenIdPlaceholder('pve')).toBe('pulse-monitor@pve!pulse-token');
    expect(getNodeTokenIdPlaceholder('pbs')).toBe('pulse-monitor@pbs!pulse-token');

    expect(getNodeMonitoringCoverageCopy('pmg')).toContain('mail flow analytics');
    expect(getNodeMonitoringCoverageCopy('pve')).toContain('virtual machines');
  });

  it('builds canonical monitoring payloads per proxmox node type', () => {
    const pvePayload = buildNodeModalMonitoringPayload('pve', getNodeModalDefaultFormData('pve'));
    expect(pvePayload).toMatchObject({
      monitorVMs: true,
      monitorContainers: true,
      monitorStorage: true,
      monitorBackups: true,
      monitorPhysicalDisks: false,
      physicalDiskPollingMinutes: 5,
      includeNodes: [],
      excludeNodes: [],
    });

    const pbsPayload = buildNodeModalMonitoringPayload('pbs', getNodeModalDefaultFormData('pbs'));
    expect(pbsPayload).toMatchObject({
      monitorBackups: true,
      monitorDatastores: true,
      monitorSyncJobs: true,
      monitorVerifyJobs: true,
      monitorPruneJobs: true,
      monitorGarbageJobs: true,
      verificationExpected: true,
      excludeDatastores: [],
    });

    const pmgPayload = buildNodeModalMonitoringPayload('pmg', getNodeModalDefaultFormData('pmg'));
    expect(pmgPayload).toMatchObject({
      monitorMailStats: true,
      monitorQueues: true,
      monitorQuarantine: true,
      monitorDomainStats: false,
    });
  });

  it('keeps saved-connection-only choices out of the shared pve payload', () => {
    // This payload also builds the setup token, whose decoder rejects unknown fields.
    const form = {
      ...getNodeModalDefaultFormData('pve'),
      monitorPhysicalDisks: true,
      physicalDiskAgentOnly: true,
      disableGuestAgentReads: true,
    };
    expect(getNodeModalDefaultFormData('pve')).toMatchObject({
      physicalDiskAgentOnly: false,
      disableGuestAgentReads: false,
    });
    const payload = buildNodeModalMonitoringPayload('pve', form);
    expect(payload).toMatchObject({ monitorPhysicalDisks: true });
    expect(payload).not.toHaveProperty('physicalDiskAgentOnly');
    expect(payload).not.toHaveProperty('disableGuestAgentReads');
  });

  it('propagates per-surface scope toggles and normalized cluster node filters through the pve payload', () => {
    const form = {
      ...getNodeModalDefaultFormData('pve'),
      monitorVMs: false,
      monitorContainers: true,
      monitorStorage: false,
      monitorBackups: true,
      includeNodes: ' pve1, PVE1, , pve2 ',
      excludeNodes: 'pve3, pve3\npve4',
    };
    expect(buildNodeModalMonitoringPayload('pve', form)).toMatchObject({
      monitorVMs: false,
      monitorContainers: true,
      monitorStorage: false,
      monitorBackups: true,
      includeNodes: ['pve1', 'pve2'],
      excludeNodes: ['pve3', 'pve4'],
    });
  });

  it('parses and evaluates PVE cluster node filters case-insensitively with exclude precedence', () => {
    expect(parsePVENodeFilterList(' pve-a , PVE-A , , pve-b ')).toEqual(['pve-a', 'pve-b']);
    expect(parsePVENodeFilterList(' ,  ')).toEqual([]);

    expect(isPVENodeAllowedByFilter('pve1', [], [])).toBe(true);
    expect(isPVENodeAllowedByFilter('PVE1', ['pve1', 'pve2'], [])).toBe(true);
    expect(isPVENodeAllowedByFilter('pve3', ['pve1', 'pve2'], [])).toBe(false);
    expect(isPVENodeAllowedByFilter('pve2', ['pve1', 'pve2'], ['PVE2'])).toBe(false);
    expect(isPVENodeAllowedByFilter('pve1', [], ['pve3'])).toBe(true);
    expect(isPVENodeAllowedByFilter('pve3', [], ['pve3'])).toBe(false);
  });

  it('propagates per-surface scope toggles through the pbs payload', () => {
    const form = {
      ...getNodeModalDefaultFormData('pbs'),
      monitorBackups: false,
      monitorDatastores: true,
      monitorSyncJobs: false,
      monitorVerifyJobs: true,
      monitorPruneJobs: false,
      monitorGarbageJobs: false,
      verificationExpected: false,
      excludeDatastores: 'external-*, *removable*',
    };
    expect(buildNodeModalMonitoringPayload('pbs', form)).toMatchObject({
      monitorBackups: false,
      monitorDatastores: true,
      monitorSyncJobs: false,
      monitorVerifyJobs: true,
      monitorPruneJobs: false,
      monitorGarbageJobs: false,
      verificationExpected: false,
      excludeDatastores: ['external-*', '*removable*'],
    });
  });

  it('returns canonical node test result presentation', () => {
    expect(getNodeModalTestResultPresentation('success')).toMatchObject({
      icon: 'success',
      panelClass: expect.stringContaining('bg-green-50'),
    });
    expect(getNodeModalTestResultPresentation('warning')).toMatchObject({
      icon: 'warning',
      panelClass: expect.stringContaining('bg-amber-50'),
    });
    expect(getNodeModalTestResultPresentation('error')).toMatchObject({
      icon: 'error',
      panelClass: expect.stringContaining('bg-red-50'),
    });
  });
});
