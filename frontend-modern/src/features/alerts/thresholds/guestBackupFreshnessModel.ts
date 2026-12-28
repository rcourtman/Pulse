import {
  getGuestOverrideIdentity,
  guestOverrideIdCandidates,
  guestOverrideStorageId,
} from '@/features/alerts/guestOverrideIdentity';
import { getAlertResourceDisplayLabel } from '@/features/alerts/helpers';
import { compareNaturalIgnoringCase } from '@/utils/naturalCompare';
import type { BackupAlertConfig, RawOverrideConfig } from '@/types/alerts';
import type { Resource as UnifiedResource } from '@/types/resource';
import { DEFAULT_BACKUP_FRESH_HOURS, DEFAULT_BACKUP_STALE_HOURS } from './constants';
import { getBackupFreshStaleValidationError } from './helpers';
import { upsertOverride } from './thresholdsOverrideMutationModel';
import type { Override } from './types';

export const MIN_BACKUP_FRESHNESS_HOURS = 1;
export const MAX_BACKUP_FRESHNESS_HOURS = 10000;

export interface GuestBackupFreshnessTarget {
  storageId: string;
  resourceId: string;
  candidateIds: string[];
  name: string;
  resourceType: 'VM' | 'Container' | 'Guest';
  vmid?: number;
  node?: string;
  instance?: string;
}

export interface GuestBackupFreshnessRow extends GuestBackupFreshnessTarget {
  /** Explicit positive integer Fresh Hours override, or undefined when inheriting Global Defaults. */
  freshHours?: number;
  /** Explicit positive integer Stale Hours override, or undefined when inheriting Global Defaults. */
  staleHours?: number;
  /** Effective Fresh Hours shown on Workloads after applying Global Defaults. */
  effectiveFreshHours: number;
  /** Effective Stale Hours shown on Workloads (never below effectiveFreshHours). */
  effectiveStaleHours: number;
  /** Whether a persisted Fresh or Stale Hours override exists on this guest. */
  hasSavedOverride: boolean;
  /** True when the saved override does not match a guest currently in live inventory. */
  isOfflineOrMissing: boolean;
}

export interface GuestBackupFreshnessCandidate extends GuestBackupFreshnessTarget {
  groupLabel: string;
}

export interface GuestBackupFreshnessState {
  globalFreshHours: number;
  globalStaleHours: number;
  rows: GuestBackupFreshnessRow[];
  availableCandidates: GuestBackupFreshnessCandidate[];
  savedOverrideCount: number;
}

export function sanitizeBackupFreshnessHours(value: unknown): number | undefined {
  if (value === undefined || value === null || value === '') return undefined;
  const numeric = typeof value === 'number' ? value : Number(value);
  if (!Number.isFinite(numeric)) return undefined;
  const rounded = Math.round(numeric);
  if (rounded <= 0) return undefined;
  return Math.min(MAX_BACKUP_FRESHNESS_HOURS, Math.max(MIN_BACKUP_FRESHNESS_HOURS, rounded));
}

export function hasBackupFreshnessOverride(backup?: Partial<BackupAlertConfig>): boolean {
  if (!backup) return false;
  return (
    sanitizeBackupFreshnessHours(backup.freshHours) !== undefined ||
    sanitizeBackupFreshnessHours(backup.staleHours) !== undefined
  );
}

const compareByNameThenVmid = (
  left: { name: string; vmid?: number; storageId: string },
  right: { name: string; vmid?: number; storageId: string },
): number => {
  const byName = compareNaturalIgnoringCase(left.name, right.name);
  if (byName !== 0) return byName;
  const vmidDiff = (left.vmid ?? 0) - (right.vmid ?? 0);
  if (vmidDiff !== 0) return vmidDiff;
  return left.storageId.localeCompare(right.storageId);
};

const uniqueKeys = (storageId: string, candidateIds: readonly string[]): string[] => {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const key of [storageId, ...candidateIds]) {
    if (!key || seen.has(key)) continue;
    seen.add(key);
    out.push(key);
  }
  return out;
};

export function resolveGuestBackupFreshnessState(args: {
  guests: readonly UnifiedResource[];
  overrides: readonly Override[];
  rawOverridesConfig: Record<string, RawOverrideConfig>;
  backupDefaults: BackupAlertConfig;
  draftStorageIds?: readonly string[];
}): GuestBackupFreshnessState {
  const globalFreshHours =
    sanitizeBackupFreshnessHours(args.backupDefaults.freshHours) ?? DEFAULT_BACKUP_FRESH_HOURS;
  const globalStaleHours = Math.max(
    sanitizeBackupFreshnessHours(args.backupDefaults.staleHours) ?? DEFAULT_BACKUP_STALE_HOURS,
    globalFreshHours,
  );

  const overridesById = new Map<string, Override>();
  for (const override of args.overrides) {
    overridesById.set(override.id, override);
  }

  const draftSet = new Set(args.draftStorageIds ?? []);
  const matchedKeys = new Set<string>();
  const rows: GuestBackupFreshnessRow[] = [];
  const availableCandidates: GuestBackupFreshnessCandidate[] = [];

  for (const guest of args.guests) {
    const identity = getGuestOverrideIdentity(guest);
    const candidateIds = guestOverrideIdCandidates(guest);
    const resolvedCandidates = candidateIds.length > 0 ? candidateIds : [guest.id];
    const storageId = guestOverrideStorageId(guest) || guest.id;
    const allKeys = uniqueKeys(storageId, resolvedCandidates);

    const rawOverride = allKeys
      .map((key) => args.rawOverridesConfig[key])
      .find((entry): entry is RawOverrideConfig => Boolean(entry));
    const projectedOverride = allKeys
      .map((key) => overridesById.get(key))
      .find((entry): entry is Override => Boolean(entry));

    const backup = rawOverride?.backup ?? projectedOverride?.backup;
    const freshHours = sanitizeBackupFreshnessHours(backup?.freshHours);
    const staleHours = sanitizeBackupFreshnessHours(backup?.staleHours);
    const hasSavedOverride = freshHours !== undefined || staleHours !== undefined;
    const isDraft = draftSet.has(storageId);

    const target: GuestBackupFreshnessTarget = {
      storageId,
      resourceId: guest.id,
      candidateIds: allKeys,
      name: getAlertResourceDisplayLabel(guest),
      resourceType: guest.type === 'vm' ? 'VM' : 'Container',
      vmid: identity?.vmid,
      node: identity?.node || undefined,
      instance: identity?.instance ?? guest.platformId ?? undefined,
    };

    if (hasSavedOverride || isDraft) {
      allKeys.forEach((key) => matchedKeys.add(key));
      const effectiveFreshHours = freshHours ?? globalFreshHours;
      const effectiveStaleHours = Math.max(staleHours ?? globalStaleHours, effectiveFreshHours);
      rows.push({
        ...target,
        freshHours,
        staleHours,
        effectiveFreshHours,
        effectiveStaleHours,
        hasSavedOverride,
        isOfflineOrMissing: false,
      });
    } else {
      availableCandidates.push({
        ...target,
        groupLabel: target.node || target.instance || 'Proxmox',
      });
    }
  }

  // Retain saved per-guest freshness overrides whose guest is currently offline
  // or not yet present in live inventory so operators can still view or clear them.
  for (const [key, rawOverride] of Object.entries(args.rawOverridesConfig)) {
    if (matchedKeys.has(key)) continue;
    if (!hasBackupFreshnessOverride(rawOverride?.backup)) continue;
    const projectedOverride = overridesById.get(key);
    const freshHours = sanitizeBackupFreshnessHours(rawOverride.backup?.freshHours);
    const staleHours = sanitizeBackupFreshnessHours(rawOverride.backup?.staleHours);
    const effectiveFreshHours = freshHours ?? globalFreshHours;
    const effectiveStaleHours = Math.max(staleHours ?? globalStaleHours, effectiveFreshHours);
    const resourceType =
      projectedOverride?.resourceType === 'VM'
        ? 'VM'
        : projectedOverride?.resourceType === 'Container'
          ? 'Container'
          : 'Guest';
    rows.push({
      storageId: key,
      resourceId: key,
      candidateIds: [key],
      name: projectedOverride?.name?.trim() || key,
      resourceType,
      vmid: projectedOverride?.vmid,
      node: projectedOverride?.node || undefined,
      instance: projectedOverride?.instance || undefined,
      freshHours,
      staleHours,
      effectiveFreshHours,
      effectiveStaleHours,
      hasSavedOverride: true,
      isOfflineOrMissing: true,
    });
  }

  rows.sort(compareByNameThenVmid);
  availableCandidates.sort((left, right) => {
    const byGroup = compareNaturalIgnoringCase(left.groupLabel, right.groupLabel);
    if (byGroup !== 0) return byGroup;
    return compareByNameThenVmid(left, right);
  });

  return {
    globalFreshHours,
    globalStaleHours,
    rows,
    availableCandidates,
    savedOverrideCount: rows.filter((row) => row.hasSavedOverride).length,
  };
}

export function applyGuestBackupFreshnessUpdate(args: {
  overrides: Override[];
  rawOverridesConfig: Record<string, RawOverrideConfig>;
  backupDefaults: BackupAlertConfig;
  target: GuestBackupFreshnessTarget;
  freshHours: number | undefined;
  staleHours: number | undefined;
}): {
  overrides: Override[];
  rawOverridesConfig: Record<string, RawOverrideConfig>;
} {
  const keys = uniqueKeys(args.target.storageId, args.target.candidateIds);
  const existingOverride = args.overrides.find((entry) => keys.includes(entry.id));
  const previousRaw = keys
    .map((key) => args.rawOverridesConfig[key])
    .find((entry): entry is RawOverrideConfig => Boolean(entry));
  const existingBackup = previousRaw?.backup ?? existingOverride?.backup;

  const nextFresh = sanitizeBackupFreshnessHours(args.freshHours);
  const nextStale = sanitizeBackupFreshnessHours(args.staleHours);
  const preserveExcluded = existingBackup?.excludeFromCoverage === true;
  const inheritEnabled = existingBackup ? existingBackup.inheritEnabled === true : true;
  const resolvedEnabled = inheritEnabled
    ? Boolean(args.backupDefaults.enabled)
    : Boolean(existingBackup?.enabled);

  let nextBackup: BackupAlertConfig | undefined;
  if (nextFresh !== undefined || nextStale !== undefined) {
    // Preserve the guest's backup-age alert policy verbatim: display-only
    // overrides inherit backupDefaults.enabled via inheritEnabled, while
    // explicit guest switches keep their saved enabled flag without copying
    // non-zero global days (#5915, #1126).
    nextBackup = {
      ...(inheritEnabled ? { inheritEnabled: true } : {}),
      enabled: resolvedEnabled,
      warningDays: existingBackup?.warningDays ?? 0,
      criticalDays: existingBackup?.criticalDays ?? 0,
      ...(nextFresh !== undefined ? { freshHours: nextFresh } : {}),
      ...(nextStale !== undefined ? { staleHours: nextStale } : {}),
      ...(preserveExcluded ? { excludeFromCoverage: true } : {}),
      ...(existingBackup?.alertOrphaned !== undefined
        ? { alertOrphaned: existingBackup.alertOrphaned }
        : {}),
      ...(existingBackup?.ignoreVMIDs?.length ? { ignoreVMIDs: existingBackup.ignoreVMIDs } : {}),
    };
  } else if (existingBackup) {
    const hasCustomDays =
      (existingBackup.warningDays ?? 0) > 0 || (existingBackup.criticalDays ?? 0) > 0;
    const differsEnabled =
      !inheritEnabled && Boolean(existingBackup.enabled) !== Boolean(args.backupDefaults.enabled);
    const hasFilters =
      existingBackup.alertOrphaned !== undefined || (existingBackup.ignoreVMIDs?.length ?? 0) > 0;
    if (hasCustomDays || differsEnabled || preserveExcluded || hasFilters) {
      nextBackup = {
        ...(inheritEnabled ? { inheritEnabled: true } : {}),
        enabled: resolvedEnabled,
        warningDays: existingBackup.warningDays ?? 0,
        criticalDays: existingBackup.criticalDays ?? 0,
        ...(preserveExcluded ? { excludeFromCoverage: true } : {}),
        ...(existingBackup.alertOrphaned !== undefined
          ? { alertOrphaned: existingBackup.alertOrphaned }
          : {}),
        ...(existingBackup.ignoreVMIDs?.length ? { ignoreVMIDs: existingBackup.ignoreVMIDs } : {}),
      };
    }
  }

  const strippedOverrides = args.overrides.filter((entry) => !keys.includes(entry.id));
  const nextRawConfig: Record<string, RawOverrideConfig> = { ...args.rawOverridesConfig };
  keys.forEach((key) => {
    delete nextRawConfig[key];
  });

  const nextRaw: RawOverrideConfig = previousRaw ? { ...previousRaw } : {};
  if (nextBackup) {
    nextRaw.backup = nextBackup;
  } else {
    delete nextRaw.backup;
  }

  const hasRemainingOverride =
    Object.keys(nextRaw).length > 0 ||
    Boolean(
      existingOverride &&
      (Object.keys(existingOverride.thresholds ?? {}).length > 0 ||
        existingOverride.disabled ||
        existingOverride.disableConnectivity ||
        existingOverride.poweredOffSeverity !== undefined ||
        (typeof existingOverride.note === 'string' && existingOverride.note.trim().length > 0) ||
        existingOverride.snapshot !== undefined ||
        nextBackup !== undefined),
    );

  if (!hasRemainingOverride) {
    return {
      overrides: strippedOverrides,
      rawOverridesConfig: nextRawConfig,
    };
  }

  nextRawConfig[args.target.storageId] = nextRaw;

  const updatedOverride: Override = {
    ...(existingOverride ?? {
      id: args.target.storageId,
      name: args.target.name,
      type: 'guest' as const,
      resourceType: args.target.resourceType === 'Guest' ? 'VM' : args.target.resourceType,
      vmid: args.target.vmid,
      node: args.target.node,
      instance: args.target.instance,
      thresholds: {},
    }),
    id: args.target.storageId,
    backup: nextBackup,
  };

  return {
    overrides: upsertOverride(strippedOverrides, updatedOverride),
    rawOverridesConfig: nextRawConfig,
  };
}

export function getGuestBackupFreshnessOverrideValidationError(
  rawOverridesConfig?: Record<string, RawOverrideConfig>,
): string | undefined {
  if (!rawOverridesConfig) return undefined;
  for (const [key, override] of Object.entries(rawOverridesConfig)) {
    const backup = override?.backup;
    if (!backup) continue;
    const fresh = sanitizeBackupFreshnessHours(backup.freshHours);
    const stale = sanitizeBackupFreshnessHours(backup.staleHours);
    const pairError = getBackupFreshStaleValidationError(fresh, stale);
    if (pairError) {
      return `Per-guest backup freshness (${key}): Stale Hours (${stale}h) must be greater than or equal to Fresh Hours (${fresh}h).`;
    }
  }
  return undefined;
}
