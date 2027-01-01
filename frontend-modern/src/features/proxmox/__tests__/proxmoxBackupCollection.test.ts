import { describe, expect, it } from 'vitest';
import {
  describeDisabledBackupCollection,
  getPBSBackupCollectionOffPresentation,
  summarizeDisabledBackupCollection,
} from '../proxmoxBackupCollection';

describe('proxmoxBackupCollection', () => {
  it('returns inactive state when polling is enabled and no connections are disabled', () => {
    const state = summarizeDisabledBackupCollection(
      { pollingEnabled: true },
      { pollingEnabled: true },
    );
    expect(state.hasDisabledCollection).toBe(false);
    expect(describeDisabledBackupCollection(state)).toBeNull();
    expect(getPBSBackupCollectionOffPresentation('pbs-main', state)).toBeNull();
  });

  it('describes global backup polling turned off and flags every PBS server', () => {
    const state = summarizeDisabledBackupCollection(
      { pollingEnabled: false },
      { pollingEnabled: false },
    );
    const notice = describeDisabledBackupCollection(state);
    expect(notice).toEqual({
      headline: 'Backup polling is turned off.',
      body: 'Pulse is not polling Proxmox VE or PBS backups, so protection counts and restore points may be empty or out of date.',
      shortCue: 'Polling off',
      coverageProtectedLabel: 'Protected at last read',
      showRecoverySettingsLink: true,
      showInfrastructureSettingsLink: false,
    });
    expect(getPBSBackupCollectionOffPresentation('pbs-main', state)).toMatchObject({
      reason: 'polling_disabled',
      headerBadge: 'Backup polling off',
      cellLabel: 'Polling off',
    });
  });

  it('distinguishes PBS backup snapshot and datastore monitoring toggles alongside PVE', () => {
    const state = summarizeDisabledBackupCollection(
      {
        pollingEnabled: true,
        disabledConnections: [{ instance: 'pve-lab', reason: 'backups_disabled' }],
      },
      {
        pollingEnabled: true,
        disabledConnections: [
          { instance: 'pbs-dr', reason: 'backups_disabled' },
          { instance: 'pbs-cold', reason: 'datastores_disabled' },
        ],
      },
    );
    const notice = describeDisabledBackupCollection(state);
    expect(notice?.headline).toBe('Backup collection is turned off for 3 Proxmox connections.');
    expect(notice?.body).toContain('PBS connection pbs-cold (Datastore monitoring off)');
    expect(notice?.body).toContain('PBS connection pbs-dr (Backup snapshots off)');
    expect(notice?.body).toContain('Proxmox VE connection pve-lab (Backup monitoring off)');
    expect(notice?.showRecoverySettingsLink).toBe(false);
    expect(notice?.showInfrastructureSettingsLink).toBe(true);

    expect(getPBSBackupCollectionOffPresentation('pbs-main', state)).toBeNull();
    expect(getPBSBackupCollectionOffPresentation('pbs-dr', state)).toMatchObject({
      reason: 'backups_disabled',
      headerBadge: 'Backup snapshots off',
      cellLabel: 'Snapshots off',
    });
    expect(getPBSBackupCollectionOffPresentation('pbs-cold', state)).toMatchObject({
      reason: 'datastores_disabled',
      headerBadge: 'Datastore monitoring off',
      cellLabel: 'Collection off',
    });
  });

  it('mentions both global polling and per-connection flags when both are off', () => {
    const state = summarizeDisabledBackupCollection(
      { pollingEnabled: false },
      {
        pollingEnabled: false,
        disabledConnections: [{ instance: 'pbs-dr', reason: 'backups_disabled' }],
      },
    );
    const notice = describeDisabledBackupCollection(state);
    expect(notice?.headline).toBe('Backup polling is turned off.');
    expect(notice?.body).toContain('PBS connection pbs-dr (Backup snapshots off)');
    expect(notice?.showRecoverySettingsLink).toBe(true);
    expect(notice?.showInfrastructureSettingsLink).toBe(true);
    expect(getPBSBackupCollectionOffPresentation('pbs-dr', state)?.detail).toContain(
      'Global backup polling is also turned off in Settings → System → Recovery.',
    );
  });
});
