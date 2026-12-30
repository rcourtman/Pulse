import type { ActionAuditRecord } from '@/types/actionAudit';
import { formatBytes, formatRelativeTime } from '@/utils/format';

interface APTActionPresentationFact {
  label: string;
  value: string;
}

interface APTActionPresentation {
  title: string;
  safetyPosture: string;
  approvalPosture: string;
  parameterAuthority: string;
  parametersValid: boolean;
  authorityBoundary: string;
  facts: APTActionPresentationFact[];
  /** What happened, in a sentence. The facts below it carry the details. */
  outcome?: string;
  /** Replaces the general headline, where that would claim too much. */
  outcomeTitle?: string;
  nextStep: string;
}

// Why an update stopped before it changed anything, and what helps.
const updateRefusals: Record<string, [outcome: string, nextStep: string]> = {
  package_manager_busy: [
    'Another package manager is running on this machine, such as its own daily update.',
    'Wait a few minutes, then try again.',
  ],
  package_index_refresh_failed: [
    'APT couldn’t refresh all of its package lists, so Pulse can’t tell what is waiting.',
    'Check that this machine can reach its package repositories, then try again.',
  ],
  package_index_refresh_dns_failed: [
    'This machine couldn’t look up the address of a package server.',
    'Check its DNS settings, then try again.',
  ],
  package_index_refresh_unreachable: [
    'This machine couldn’t connect to a package server.',
    'Check its network connection and any proxy or firewall, then try again.',
  ],
  package_index_refresh_rejected: [
    'A package server refused the request or no longer has these packages.',
    'Check the package sources set up on this machine, then try again.',
  ],
  package_index_refresh_untrusted: [
    'This machine doesn’t trust the signature of a package source.',
    'That source’s signing key may be missing or expired. Replace the key, then try again.',
  ],
  package_index_refresh_disk_full: [
    'APT couldn’t refresh its package lists because the disk is full.',
    'Free some space on this machine, then try again.',
  ],
  package_install_not_started: [
    'APT stopped before it installed anything.',
    'Read APT’s message in the Pulse agent’s log on this machine. A failed download or a full disk are common causes.',
  ],
  package_inventory_changed: [
    'The updates waiting on this machine changed after this plan was made.',
    'Review the new list on the Software updates page, then start again from there.',
  ],
  package_manager_unhealthy: [
    'An earlier package change on this machine was left unfinished.',
    'Run “dpkg --configure -a” and “apt-get -f install” on this machine, then try again.',
  ],
};

const plural = (count: number) => `${count} ${count === 1 ? 'update' : 'updates'}`;

const parseCount = (value: string): number | undefined => {
  const parsed = Number(value);
  return Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : undefined;
};

const formatPhase = (value: string, workflow: 'update' | 'cleanup'): string | undefined => {
  switch (value.trim()) {
    case 'preflight':
      return 'Safety check before changes';
    case 'refresh':
      return workflow === 'update' ? 'Refresh update information' : undefined;
    case 'install':
      return workflow === 'update' ? 'Install updates' : undefined;
    case 'clean':
      return workflow === 'cleanup' ? 'Clear downloaded package data' : undefined;
    case 'verify':
      return 'Check the result';
    case 'complete':
      return 'Completed workflow';
    default:
      return undefined;
  }
};

const getPolicyReasonCodes = (audit: ActionAuditRecord): string[] =>
  (audit.plan.policyDecision?.authorities ?? []).flatMap((authority) => authority.reasonCodes);

const hasExactEmptyParameters = (audit: ActionAuditRecord): boolean =>
  audit.request.params === undefined || Object.keys(audit.request.params).length === 0;

const getUpdateFacts = (summary: string): APTActionPresentationFact[] => {
  const match = summary.match(
    /^APT package updates: phase=([^;]+); (\d+) pending before, (\d+) pending after; package manager health: (healthy|unhealthy|unknown); recovery required: (true|false); reboot required: (true|false)$/,
  );
  if (!match) return [];
  const before = parseCount(match[2]);
  const after = parseCount(match[3]);
  const phase = formatPhase(match[1], 'update');
  if (before === undefined || after === undefined || !phase) return [];
  const health =
    match[4] === 'healthy'
      ? 'Known healthy'
      : match[4] === 'unhealthy'
        ? 'Known unhealthy'
        : 'Unknown';
  return [
    { label: 'Last phase reached', value: phase },
    { label: 'Updates before', value: String(before) },
    { label: 'Updates remaining', value: String(after) },
    { label: 'Update system health', value: health },
    { label: 'Recovery required', value: match[5] === 'true' ? 'Yes' : 'No' },
    {
      label: 'Reboot required',
      value: match[6] === 'true' ? 'Yes (fact only, no reboot was authorized)' : 'No',
    },
  ];
};

const getCleanupFacts = (summary: string): APTActionPresentationFact[] => {
  const match = summary.match(
    /^APT package cache: phase=([^;]+); (\d+) bytes before, (\d+) bytes after, (\d+) bytes reclaimed; rollback available: false; rescan required: (true|false)$/,
  );
  if (!match) return [];
  const before = parseCount(match[2]);
  const after = parseCount(match[3]);
  const reclaimed = parseCount(match[4]);
  const phase = formatPhase(match[1], 'cleanup');
  if (
    before === undefined ||
    after === undefined ||
    reclaimed === undefined ||
    !phase ||
    after > before ||
    reclaimed !== before - after
  )
    return [];
  return [
    { label: 'Last phase reached', value: phase },
    { label: 'Downloaded package data before', value: formatBytes(before) },
    { label: 'Downloaded package data after', value: formatBytes(after) },
    { label: 'Space reclaimed', value: formatBytes(reclaimed) },
    { label: 'Rollback', value: 'Unavailable (cleanup is irreversible)' },
    { label: 'Fresh rescan required', value: match[5] === 'true' ? 'Yes' : 'No' },
  ];
};

const getFactValue = (facts: APTActionPresentationFact[], label: string): string =>
  facts.find((fact) => fact.label === label)?.value ?? '';

const isAPTAction = (audit: Pick<ActionAuditRecord, 'request'>): boolean =>
  audit.request.capabilityName === 'install_os_updates' ||
  audit.request.capabilityName === 'clean_package_cache';

// As old as a backup may be before Patrol's schedules ask for a newer one.
const RECENT_BACKUP_MS = 7 * 24 * 60 * 60 * 1000;

/** What someone could go back to if the updates break a Proxmox guest. */
export const getGuestBackupNote = (
  audit: ActionAuditRecord,
  now: number,
): { recent: boolean; text: string } | undefined => {
  const backup = audit.resource?.guestBackup;
  if (!backup) return undefined;
  const madeAt = Date.parse(backup.lastAt ?? '');
  // A date ahead of the clock says nothing about how old the backup is.
  if (!(madeAt > 0) || madeAt > now + 5 * 60 * 1000) {
    return {
      recent: false,
      text: 'Pulse hasn’t seen a backup of this guest. If an update breaks something, there may be nothing to go back to. Consider making a backup in Proxmox first.',
    };
  }
  const recent = now - madeAt <= RECENT_BACKUP_MS;
  const made = `Last backup: ${formatRelativeTime(madeAt, { now })}.`;
  return {
    recent,
    text: recent
      ? `${made} Before updating, check that you can restore this backup in Proxmox.`
      : `${made} If an update breaks something, restoring it loses everything since then. Consider making a backup in Proxmox first.`,
  };
};

export const getAPTActionPresentation = (
  audit: ActionAuditRecord,
): APTActionPresentation | undefined => {
  if (!isAPTAction(audit)) return undefined;

  const isUpdate = audit.request.capabilityName === 'install_os_updates';
  const parametersValid = hasExactEmptyParameters(audit);
  const reasons = getPolicyReasonCodes(audit);
  const summary = audit.result?.actionResultV2?.execution.summary?.trim() ?? '';
  const facts = isUpdate ? getUpdateFacts(summary) : getCleanupFacts(summary);
  const verification = audit.result?.actionResultV2?.verification;
  const recoveryRequired = getFactValue(facts, 'Recovery required') === 'Yes';
  const health = getFactValue(facts, 'Update system health');
  const rescanRequired = getFactValue(facts, 'Fresh rescan required') === 'Yes';

  let nextStep = 'Review the server policy and exact scope before making a decision.';
  if (audit.result?.actionResultV2 && facts.length === 0) {
    nextStep =
      'Refresh this action record and review the canonical result before deciding what to do next.';
  } else if (verification?.status === 'confirmed') {
    nextStep = isUpdate
      ? 'Review the remaining-update and reboot facts. A reboot, if needed, is a separate governed action.'
      : 'Review the measured space reclaimed. Create another cleanup plan only if a fresh scan still shows pressure.';
  } else if (audit.result?.actionResultV2) {
    if (isUpdate && recoveryRequired) {
      nextStep =
        'Do not retry. Repair the host update system, run a fresh scan, and create a new plan only after health is known.';
    } else if (isUpdate && health === 'Unknown') {
      nextStep =
        'Do not retry automatically. Run a fresh host scan so update-system health and remaining updates are known.';
    } else if (!isUpdate && rescanRequired) {
      nextStep =
        'Do not retry automatically. Run a fresh scan to measure the current cache pressure before creating another plan.';
    } else {
      nextStep =
        'Review the separate execution and verification results, then rescan before creating another plan.';
    }
  }

  const refusal = isUpdate
    ? updateRefusals[audit.result?.actionResultV2?.execution.reasonCode ?? '']
    : undefined;
  const before = Number(getFactValue(facts, 'Updates before'));
  const remaining = Number(getFactValue(facts, 'Updates remaining'));
  let outcome: string | undefined;
  let outcomeTitle: string | undefined;
  if (refusal && !recoveryRequired) {
    [outcome, nextStep] = refusal;
  } else if (isUpdate && facts.length && verification?.status === 'confirmed') {
    outcome = remaining
      ? `Installed ${plural(Math.max(0, before - remaining))}. ${plural(remaining)} still waiting.`
      : `Installed ${plural(before)}. Nothing else is waiting.`;
    if (before > remaining) {
      // "Verified" would read as if the services had been checked too.
      outcomeTitle = 'Updates installed.';
      outcome += ' This install checked the packages, not whether your services still work.';
    }
    nextStep = getFactValue(facts, 'Reboot required').startsWith('Yes')
      ? 'Restart this machine when it suits you, so that everything uses the new versions. Pulse doesn’t restart it.'
      : 'The system isn’t asking for a restart.';
  }

  return {
    title: isUpdate ? 'Install operating system updates' : 'Clear downloaded package data',
    safetyPosture: reasons.includes('capability_auto_elevated')
      ? 'Elevated change'
      : reasons.includes('capability_auto_low_risk')
        ? 'Low-risk automation eligible'
        : 'Server policy controlled',
    approvalPosture:
      audit.plan.approvalPolicy === 'admin'
        ? 'Administrator approval required'
        : audit.plan.requiresApproval
          ? 'Explicit approval required'
          : 'No separate approval required by this plan',
    parameterAuthority: parametersValid
      ? 'None. This typed action accepts no command, path, package selection, removal choice, or reboot request.'
      : 'Unexpected parameters are present. Close this review and create a new plan.',
    parametersValid,
    authorityBoundary: isUpdate
      ? 'The agent may refresh update information and install the complete approved update set. It cannot remove packages or reboot the host.'
      : 'The agent may clear only downloaded package data on the pressured filesystem. It cannot choose paths, remove installed packages, or reboot the host.',
    facts,
    outcome,
    outcomeTitle,
    nextStep,
  };
};
