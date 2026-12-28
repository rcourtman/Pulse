import { describe, expect, it } from 'vitest';
import type { BackupAlertConfig, RawOverrideConfig } from '@/types/alerts';
import type { Resource as UnifiedResource } from '@/types/resource';
import {
  applyGuestBackupFreshnessUpdate,
  getGuestBackupFreshnessOverrideValidationError,
  resolveGuestBackupFreshnessState,
} from '../guestBackupFreshnessModel';
import type { Override } from '../types';

const makeGuest = (overrides: {
  id: string;
  name: string;
  type: 'vm' | 'container';
  vmid: number;
  node: string;
  instance: string;
}): UnifiedResource =>
  ({
    id: overrides.id,
    name: overrides.name,
    type: overrides.type,
    status: 'running',
    platformId: overrides.instance,
    proxmox: {
      vmid: overrides.vmid,
      node: overrides.node,
      instance: overrides.instance,
    },
  }) as unknown as UnifiedResource;

const globalDefaults: BackupAlertConfig = {
  enabled: true,
  warningDays: 7,
  criticalDays: 14,
  freshHours: 24,
  staleHours: 72,
  alertOrphaned: true,
  ignoreVMIDs: [],
};

describe('guestBackupFreshnessModel', () => {
  it('separates guests with saved or draft overrides from available candidates and retains offline overrides', () => {
    const guests = [
      makeGuest({
        id: 'pve1:node1:101',
        name: 'daily-web',
        type: 'vm',
        vmid: 101,
        node: 'node1',
        instance: 'pve1',
      }),
      makeGuest({
        id: 'pve1:node1:105',
        name: 'weekly-archive',
        type: 'vm',
        vmid: 105,
        node: 'node1',
        instance: 'pve1',
      }),
      makeGuest({
        id: 'pve1:node2:202',
        name: 'monthly-lxc',
        type: 'container',
        vmid: 202,
        node: 'node2',
        instance: 'pve1',
      }),
    ];

    const rawOverridesConfig: Record<string, RawOverrideConfig> = {
      'guest:pve1:105': {
        backup: {
          enabled: true,
          warningDays: 0,
          criticalDays: 0,
          freshHours: 192,
          staleHours: 216,
        },
      },
      'guest:pve-offline:999': {
        backup: {
          enabled: true,
          warningDays: 0,
          criticalDays: 0,
          freshHours: 168,
        },
      },
    };

    const state = resolveGuestBackupFreshnessState({
      guests,
      overrides: [],
      rawOverridesConfig,
      backupDefaults: globalDefaults,
      draftStorageIds: ['guest:pve1:202'],
    });

    expect(state.globalFreshHours).toBe(24);
    expect(state.globalStaleHours).toBe(72);
    expect(state.savedOverrideCount).toBe(2);
    expect(state.availableCandidates.map((c) => c.name)).toEqual(['daily-web']);

    const weeklyRow = state.rows.find((row) => row.name === 'weekly-archive');
    expect(weeklyRow).toMatchObject({
      storageId: 'guest:pve1:105',
      freshHours: 192,
      staleHours: 216,
      effectiveFreshHours: 192,
      effectiveStaleHours: 216,
      hasSavedOverride: true,
      isOfflineOrMissing: false,
    });

    const draftRow = state.rows.find((row) => row.name === 'monthly-lxc');
    expect(draftRow).toMatchObject({
      storageId: 'guest:pve1:202',
      freshHours: undefined,
      staleHours: undefined,
      effectiveFreshHours: 24,
      effectiveStaleHours: 72,
      hasSavedOverride: false,
      isOfflineOrMissing: false,
    });

    const offlineRow = state.rows.find((row) => row.storageId === 'guest:pve-offline:999');
    expect(offlineRow).toMatchObject({
      freshHours: 168,
      staleHours: undefined,
      effectiveFreshHours: 168,
      effectiveStaleHours: 168,
      hasSavedOverride: true,
      isOfflineOrMissing: true,
    });
  });

  it('preserves backupDefaults.enabled and zero alert days when creating a per-guest freshness override (#5915, #1126)', () => {
    const guest = makeGuest({
      id: 'pve1:node1:105',
      name: 'weekly-archive',
      type: 'vm',
      vmid: 105,
      node: 'node1',
      instance: 'pve1',
    });

    const initialState = resolveGuestBackupFreshnessState({
      guests: [guest],
      overrides: [],
      rawOverridesConfig: {},
      backupDefaults: globalDefaults,
    });

    const result = applyGuestBackupFreshnessUpdate({
      overrides: [],
      rawOverridesConfig: {},
      backupDefaults: globalDefaults,
      target: initialState.availableCandidates[0],
      freshHours: 192,
      staleHours: 216,
    });

    expect(result.rawOverridesConfig['guest:pve1:105']?.backup).toEqual({
      inheritEnabled: true,
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 192,
      staleHours: 216,
    });
    expect(result.overrides).toHaveLength(1);
    expect(result.overrides[0].backup).toEqual({
      inheritEnabled: true,
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 192,
      staleHours: 216,
    });

    // When global backup alerts are disabled, adding freshness hours must inherit the disabled switch.
    const disabledResult = applyGuestBackupFreshnessUpdate({
      overrides: [],
      rawOverridesConfig: {},
      backupDefaults: { ...globalDefaults, enabled: false },
      target: initialState.availableCandidates[0],
      freshHours: 168,
      staleHours: undefined,
    });
    expect(disabledResult.rawOverridesConfig['guest:pve1:105']?.backup).toEqual({
      inheritEnabled: true,
      enabled: false,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 168,
    });

    // Resetting an inheriting freshness-only override prunes cleanly even if backupDefaults.enabled flipped.
    const resetAfterGlobalToggle = applyGuestBackupFreshnessUpdate({
      overrides: result.overrides,
      rawOverridesConfig: result.rawOverridesConfig,
      backupDefaults: { ...globalDefaults, enabled: false },
      target: initialState.availableCandidates[0],
      freshHours: undefined,
      staleHours: undefined,
    });
    expect(resetAfterGlobalToggle.rawOverridesConfig).toEqual({});
    expect(resetAfterGlobalToggle.overrides).toEqual([]);
  });

  it('preserves existing CPU thresholds, note, and custom backup alert toggle when updating or resetting freshness hours', () => {
    const target = {
      storageId: 'guest:pve1:105',
      resourceId: 'pve1:node1:105',
      candidateIds: ['guest:pve1:105', 'pve1:node1:105'],
      name: 'weekly-archive',
      resourceType: 'VM' as const,
      vmid: 105,
      node: 'node1',
      instance: 'pve1',
    };

    const existingOverrides: Override[] = [
      {
        id: 'pve1:node1:105',
        name: 'weekly-archive',
        type: 'guest',
        resourceType: 'VM',
        vmid: 105,
        node: 'node1',
        instance: 'pve1',
        note: 'Backed up Sundays',
        thresholds: { cpu: 92 },
        backup: { enabled: false, warningDays: 10, criticalDays: 20 },
      },
    ];
    const existingRaw: Record<string, RawOverrideConfig> = {
      'pve1:node1:105': {
        cpu: { trigger: 92, clear: 87 },
        note: 'Backed up Sundays',
        backup: { enabled: false, warningDays: 10, criticalDays: 20 },
      },
    };

    const updated = applyGuestBackupFreshnessUpdate({
      overrides: existingOverrides,
      rawOverridesConfig: existingRaw,
      backupDefaults: globalDefaults,
      target,
      freshHours: 192,
      staleHours: 216,
    });

    expect(updated.rawOverridesConfig['pve1:node1:105']).toBeUndefined();
    expect(updated.rawOverridesConfig['guest:pve1:105']).toEqual({
      cpu: { trigger: 92, clear: 87 },
      note: 'Backed up Sundays',
      backup: {
        enabled: false,
        warningDays: 10,
        criticalDays: 20,
        freshHours: 192,
        staleHours: 216,
      },
    });

    // Resetting freshness hours keeps the guest's CPU override, note, and disabled/custom-day backup policy.
    const reset = applyGuestBackupFreshnessUpdate({
      overrides: updated.overrides,
      rawOverridesConfig: updated.rawOverridesConfig,
      backupDefaults: globalDefaults,
      target,
      freshHours: undefined,
      staleHours: undefined,
    });

    expect(reset.rawOverridesConfig['guest:pve1:105']).toEqual({
      cpu: { trigger: 92, clear: 87 },
      note: 'Backed up Sundays',
      backup: {
        enabled: false,
        warningDays: 10,
        criticalDays: 20,
      },
    });
  });

  it('removes the backup block and empty override entry when resetting a freshness-only override', () => {
    const target = {
      storageId: 'guest:pve1:105',
      resourceId: 'pve1:node1:105',
      candidateIds: ['guest:pve1:105', 'pve1:node1:105'],
      name: 'weekly-archive',
      resourceType: 'VM' as const,
      vmid: 105,
      node: 'node1',
      instance: 'pve1',
    };

    const updated = applyGuestBackupFreshnessUpdate({
      overrides: [],
      rawOverridesConfig: {},
      backupDefaults: globalDefaults,
      target,
      freshHours: 192,
      staleHours: 216,
    });

    const reset = applyGuestBackupFreshnessUpdate({
      overrides: updated.overrides,
      rawOverridesConfig: updated.rawOverridesConfig,
      backupDefaults: globalDefaults,
      target,
      freshHours: undefined,
      staleHours: undefined,
    });

    expect(reset.rawOverridesConfig).toEqual({});
    expect(reset.overrides).toEqual([]);
  });

  it('preserves excludeFromCoverage when updating or resetting per-guest freshness hours', () => {
    const target = {
      storageId: 'guest:pve1:105',
      resourceId: 'pve1:node1:105',
      candidateIds: ['guest:pve1:105', 'pve1:node1:105'],
      name: 'pbs-vm',
      resourceType: 'VM' as const,
      vmid: 105,
      node: 'node1',
      instance: 'pve1',
    };

    const existingRaw: Record<string, RawOverrideConfig> = {
      'guest:pve1:105': {
        backup: {
          enabled: true,
          warningDays: 0,
          criticalDays: 0,
          excludeFromCoverage: true,
        },
      },
    };

    const updated = applyGuestBackupFreshnessUpdate({
      overrides: [],
      rawOverridesConfig: existingRaw,
      backupDefaults: globalDefaults,
      target,
      freshHours: 192,
      staleHours: undefined,
    });
    expect(updated.rawOverridesConfig['guest:pve1:105']?.backup).toEqual({
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 192,
      excludeFromCoverage: true,
    });

    const reset = applyGuestBackupFreshnessUpdate({
      overrides: updated.overrides,
      rawOverridesConfig: updated.rawOverridesConfig,
      backupDefaults: globalDefaults,
      target,
      freshHours: undefined,
      staleHours: undefined,
    });
    expect(reset.rawOverridesConfig['guest:pve1:105']?.backup).toEqual({
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      excludeFromCoverage: true,
    });

    // When the existing exclusion override carries inheritEnabled: true, updating and
    // resetting freshness hours preserves inheritEnabled and syncs enabled to global defaults.
    const inheritingExcludedRaw: Record<string, RawOverrideConfig> = {
      'guest:pve1:105': {
        backup: {
          inheritEnabled: true,
          enabled: true,
          warningDays: 0,
          criticalDays: 0,
          excludeFromCoverage: true,
        },
      },
    };
    const updatedInheriting = applyGuestBackupFreshnessUpdate({
      overrides: [],
      rawOverridesConfig: inheritingExcludedRaw,
      backupDefaults: { ...globalDefaults, enabled: false },
      target,
      freshHours: 192,
      staleHours: undefined,
    });
    expect(updatedInheriting.rawOverridesConfig['guest:pve1:105']?.backup).toEqual({
      inheritEnabled: true,
      enabled: false,
      warningDays: 0,
      criticalDays: 0,
      freshHours: 192,
      excludeFromCoverage: true,
    });
    const resetInheriting = applyGuestBackupFreshnessUpdate({
      overrides: updatedInheriting.overrides,
      rawOverridesConfig: updatedInheriting.rawOverridesConfig,
      backupDefaults: { ...globalDefaults, enabled: true },
      target,
      freshHours: undefined,
      staleHours: undefined,
    });
    expect(resetInheriting.rawOverridesConfig['guest:pve1:105']?.backup).toEqual({
      inheritEnabled: true,
      enabled: true,
      warningDays: 0,
      criticalDays: 0,
      excludeFromCoverage: true,
    });
  });

  it('flags an explicit per-guest Fresh Hours greater than Stale Hours', () => {
    expect(
      getGuestBackupFreshnessOverrideValidationError({
        'guest:pve1:105': {
          backup: {
            enabled: true,
            warningDays: 0,
            criticalDays: 0,
            freshHours: 192,
            staleHours: 120,
          },
        },
      }),
    ).toContain('Stale Hours (120h) must be greater than or equal to Fresh Hours (192h)');

    expect(
      getGuestBackupFreshnessOverrideValidationError({
        'guest:pve1:105': {
          backup: { enabled: true, warningDays: 0, criticalDays: 0, freshHours: 192 },
        },
      }),
    ).toBeUndefined();
  });
});
