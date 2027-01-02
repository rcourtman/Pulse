import type { BackupCollectionDisabledReason, BackupCollectionStatus } from '@/types/api';

export type PBSBackupCollectionOffReason =
  'polling_disabled' | 'backups_disabled' | 'datastores_disabled';

export interface DisabledBackupCollectionState {
  pollingDisabled: boolean;
  disabledPveConnections: readonly string[];
  disabledPbsConnections: ReadonlyMap<string, BackupCollectionDisabledReason>;
  hasDisabledCollection: boolean;
}

export interface DisabledBackupCollectionNotice {
  headline: string;
  body: string;
  shortCue: string;
  coverageProtectedLabel: string;
  showRecoverySettingsLink: boolean;
  showInfrastructureSettingsLink: boolean;
}

export interface PBSBackupCollectionOffPresentation {
  reason: PBSBackupCollectionOffReason;
  headerBadge: string;
  cellLabel: string;
  statusSuffix: string;
  detail: string;
}

const NAMED_CONNECTION_LIMIT = 4;

interface NamedDisabledConnection {
  provider: 'pve' | 'pbs';
  instance: string;
  reason: BackupCollectionDisabledReason;
}

const formatList = (items: readonly string[]): string => {
  if (items.length <= 1) return items[0] ?? '';
  return `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`;
};

const disabledReasonSummary = (
  provider: 'pve' | 'pbs',
  reason: BackupCollectionDisabledReason,
): string => {
  if (provider === 'pve') return 'Backup monitoring off';
  return reason === 'datastores_disabled' ? 'Datastore monitoring off' : 'Backup snapshots off';
};

const connectionDisplayLabel = (entry: NamedDisabledConnection): string =>
  `${entry.provider === 'pbs' ? 'PBS' : 'Proxmox VE'} connection ${entry.instance}`;

const connectionWithReason = (entry: NamedDisabledConnection): string =>
  `${connectionDisplayLabel(entry)} (${disabledReasonSummary(entry.provider, entry.reason)})`;

export function summarizeDisabledBackupCollection(
  pveCollection?: BackupCollectionStatus,
  pbsCollection?: BackupCollectionStatus,
): DisabledBackupCollectionState {
  const pollingDisabled =
    pveCollection?.pollingEnabled === false || pbsCollection?.pollingEnabled === false;

  const pveNames = new Map<string, string>();
  for (const entry of pveCollection?.disabledConnections ?? []) {
    const trimmed = entry.instance.trim();
    if (!trimmed) continue;
    const key = trimmed.toLowerCase();
    if (!pveNames.has(key)) pveNames.set(key, trimmed);
  }
  const disabledPveConnections = Array.from(pveNames.values()).sort((a, b) =>
    a.localeCompare(b, undefined, { sensitivity: 'base' }),
  );

  const disabledPbsConnections = new Map<string, BackupCollectionDisabledReason>();
  for (const entry of pbsCollection?.disabledConnections ?? []) {
    const trimmed = entry.instance.trim();
    if (!trimmed) continue;
    const existing = disabledPbsConnections.get(trimmed);
    if (!existing || entry.reason === 'backups_disabled') {
      disabledPbsConnections.set(trimmed, entry.reason);
    }
  }

  return {
    pollingDisabled,
    disabledPveConnections,
    disabledPbsConnections,
    hasDisabledCollection:
      pollingDisabled || disabledPveConnections.length > 0 || disabledPbsConnections.size > 0,
  };
}

export function describeDisabledBackupCollection(
  state: DisabledBackupCollectionState,
): DisabledBackupCollectionNotice | null {
  if (!state.hasDisabledCollection) return null;

  const disabledEntries: NamedDisabledConnection[] = [
    ...Array.from(state.disabledPbsConnections.entries())
      .sort(([left], [right]) => left.localeCompare(right, undefined, { sensitivity: 'base' }))
      .map(([instance, reason]) => ({ provider: 'pbs' as const, instance, reason })),
    ...state.disabledPveConnections.map((instance) => ({
      provider: 'pve' as const,
      instance,
      reason: 'backups_disabled' as const,
    })),
  ];

  const formatConnectionsList = (entries: readonly NamedDisabledConnection[]): string => {
    const visible = entries.slice(0, NAMED_CONNECTION_LIMIT).map(connectionWithReason);
    const remaining = entries.length - visible.length;
    if (remaining > 0) {
      visible.push(`${remaining} more`);
    }
    return formatList(visible);
  };

  if (state.pollingDisabled) {
    const perConnectionNote =
      disabledEntries.length > 0
        ? ` Backup collection is also turned off for ${formatConnectionsList(disabledEntries)}.`
        : '';
    return {
      headline: 'Backup polling is turned off.',
      body: `Pulse is not polling Proxmox VE or PBS backups, so protection counts and restore points may be empty or out of date.${perConnectionNote}`,
      shortCue: 'Polling off',
      coverageProtectedLabel: 'Protected at last read',
      showRecoverySettingsLink: true,
      showInfrastructureSettingsLink: disabledEntries.length > 0,
    };
  }

  if (disabledEntries.length === 1) {
    const single = disabledEntries[0];
    const reasonText =
      single.provider === 'pbs'
        ? single.reason === 'datastores_disabled'
          ? 'datastore monitoring is turned off'
          : 'backup snapshot collection is turned off'
        : 'backup monitoring is turned off';
    return {
      headline: `Backup collection is turned off for ${connectionDisplayLabel(single)}.`,
      body: `Pulse is not reading backups from ${single.instance} because ${reasonText}, so coverage and restore points may be incomplete.`,
      shortCue: 'Collection off',
      coverageProtectedLabel: 'Protected (active sources)',
      showRecoverySettingsLink: false,
      showInfrastructureSettingsLink: true,
    };
  }

  return {
    headline: `Backup collection is turned off for ${disabledEntries.length} Proxmox connections.`,
    body: `Pulse is not reading backups from ${formatConnectionsList(disabledEntries)}, so coverage and restore points may be incomplete.`,
    shortCue: 'Collection off',
    coverageProtectedLabel: 'Protected (active sources)',
    showRecoverySettingsLink: false,
    showInfrastructureSettingsLink: true,
  };
}

export function getPBSBackupCollectionOffPresentation(
  serverName: string,
  state?: DisabledBackupCollectionState | null,
): PBSBackupCollectionOffPresentation | null {
  if (!state || !state.hasDisabledCollection) return null;
  const trimmed = serverName.trim();
  const perConnection = trimmed ? state.disabledPbsConnections.get(trimmed) : undefined;
  const alsoPollingOff =
    state.pollingDisabled && perConnection
      ? ' Global backup polling is also turned off in Settings → System → Recovery.'
      : '';

  if (perConnection === 'backups_disabled') {
    return {
      reason: 'backups_disabled',
      headerBadge: 'Backup snapshots off',
      cellLabel: 'Snapshots off',
      statusSuffix: 'Backup snapshots off',
      detail: `Backup snapshot collection is turned off for this PBS connection in Settings → Infrastructure. Pulse is not reading its backups, and 0 listed does not mean this datastore is empty.${alsoPollingOff}`,
    };
  }
  if (perConnection === 'datastores_disabled') {
    return {
      reason: 'datastores_disabled',
      headerBadge: 'Datastore monitoring off',
      cellLabel: 'Collection off',
      statusSuffix: 'Datastore monitoring off',
      detail: `Datastore monitoring is turned off for this PBS connection in Settings → Infrastructure, so Pulse does not collect its backup snapshots.${alsoPollingOff}`,
    };
  }
  if (state.pollingDisabled) {
    return {
      reason: 'polling_disabled',
      headerBadge: 'Backup polling off',
      cellLabel: 'Polling off',
      statusSuffix: 'Backup polling off',
      detail:
        'Global backup polling is turned off in Settings → System → Recovery. Pulse is not updating PBS backup entries, and 0 listed does not mean this datastore is empty.',
    };
  }
  return null;
}
