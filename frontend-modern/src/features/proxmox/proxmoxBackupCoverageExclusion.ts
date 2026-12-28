import type { AlertConfig, BackupAlertConfig, RawOverrideConfig } from '@/types/alerts';
import type { WorkloadReference } from './proxmoxBackupRecoveryModel';

const parsePositiveVmid = (vmid: string | undefined): number | undefined => {
  const trimmed = vmid?.trim() ?? '';
  if (!/^\d+$/.test(trimmed)) return undefined;
  const parsed = Number.parseInt(trimmed, 10);
  return parsed > 0 ? parsed : undefined;
};

const isKeyPart = (value: string | undefined): value is string => {
  const trimmed = value?.trim() ?? '';
  return trimmed.length > 0 && !trimmed.includes('/');
};

export function coverageExclusionCandidateKeys(workload: WorkloadReference): string[] {
  const keys: string[] = [];
  const add = (key: string | undefined) => {
    const trimmed = key?.trim();
    if (!trimmed || keys.includes(trimmed)) return;
    keys.push(trimmed);
  };

  const instance = isKeyPart(workload.instance) ? workload.instance.trim() : undefined;
  const vmid = parsePositiveVmid(workload.vmid);
  const isGuest = workload.type === 'vm' || workload.type === 'ct';

  if (isGuest && instance && vmid !== undefined) {
    add(`guest:${instance}:${vmid}`);
    const nodes = [workload.nativeNode, workload.node, ...(workload.nativeNodeAliases ?? [])];
    for (const node of nodes) {
      if (isKeyPart(node)) {
        add(`${instance}:${node.trim()}:${vmid}`);
      }
    }
  }
  add(workload.resourceId);
  return keys;
}

const isBackupOverrideDefault = (
  backup: BackupAlertConfig,
  defaults?: BackupAlertConfig,
): boolean => {
  const hasFreshness = (backup.freshHours ?? 0) > 0 || (backup.staleHours ?? 0) > 0;
  const hasDays = (backup.warningDays ?? 0) > 0 || (backup.criticalDays ?? 0) > 0;
  const differsEnabled =
    !backup.inheritEnabled && Boolean(backup.enabled) !== Boolean(defaults?.enabled);
  const hasFilters = backup.alertOrphaned !== undefined || (backup.ignoreVMIDs?.length ?? 0) > 0;
  return !backup.excludeFromCoverage && !hasFreshness && !hasDays && !differsEnabled && !hasFilters;
};

/**
 * Returns an updated AlertConfig with per-workload Recovery Coverage exclusion
 * set or cleared for `workload`, preserving all other alert settings and
 * avoiding cross-cluster VMID collisions by using instance-scoped keys.
 */
export function buildCoverageExclusionAlertConfig(
  config: AlertConfig,
  workload: WorkloadReference,
  excluded: boolean,
): AlertConfig {
  const candidates = coverageExclusionCandidateKeys(workload);
  const nextOverrides: Record<string, RawOverrideConfig> = { ...(config.overrides ?? {}) };

  if (candidates.length === 0) {
    return { ...config, overrides: nextOverrides };
  }

  if (excluded) {
    const targetKey = candidates.find((key) => Boolean(nextOverrides[key])) ?? candidates[0];
    const previous = nextOverrides[targetKey];
    const existingBackup = previous?.backup;
    const nextBackup: BackupAlertConfig = existingBackup
      ? {
          ...existingBackup,
          ...(existingBackup.inheritEnabled
            ? { enabled: Boolean(config.backupDefaults?.enabled) }
            : {}),
          excludeFromCoverage: true,
        }
      : {
          inheritEnabled: true,
          enabled: Boolean(config.backupDefaults?.enabled),
          warningDays: 0,
          criticalDays: 0,
          excludeFromCoverage: true,
        };
    nextOverrides[targetKey] = {
      ...(previous ?? {}),
      backup: nextBackup,
    };
    return { ...config, overrides: nextOverrides };
  }

  for (const key of candidates) {
    const existing = nextOverrides[key];
    if (!existing?.backup?.excludeFromCoverage) continue;
    const { excludeFromCoverage: _removed, ...remainingBackup } = existing.backup;
    const nextOverride: RawOverrideConfig = { ...existing };
    if (isBackupOverrideDefault(remainingBackup as BackupAlertConfig, config.backupDefaults)) {
      delete nextOverride.backup;
    } else {
      nextOverride.backup = remainingBackup.inheritEnabled
        ? {
            ...(remainingBackup as BackupAlertConfig),
            enabled: Boolean(config.backupDefaults?.enabled),
          }
        : (remainingBackup as BackupAlertConfig);
    }
    if (Object.keys(nextOverride).length === 0) {
      delete nextOverrides[key];
    } else {
      nextOverrides[key] = nextOverride;
    }
  }

  return { ...config, overrides: nextOverrides };
}
