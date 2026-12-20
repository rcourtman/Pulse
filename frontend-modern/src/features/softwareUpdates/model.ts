import { getResourceVmid } from '@/features/proxmox/proxmoxPageModel';
import { getWorkloadTypePresentation } from '@/utils/workloadTypePresentation';
import type { Resource } from '@/types/resource';
import type { HostPackageUpdateStatus } from '@/types/api';
import { hasCurrentProxmoxUpdateEvidence } from '@/utils/proxmoxUpdateEvidence';
import {
  isContainerUpdatePinned,
  isContainerUpdateLocalImage,
} from '@/components/shared/containerUpdateBadgeModel';

export type UpdateCheck = {
  source: 'APT' | 'Proxmox' | 'Image registry';
  checkedAt?: number;
  aptRefreshMarkerAt?: number;
  metadataDetail?: string;
  inspectionDetail?: string;
  // A missing count always means unknown, even if the wire value defaults to zero.
  count?: number;
  problem?: string;
  coverage?: 'missingPackages' | 'missingImages' | 'disabled' | 'unsupported' | 'local' | 'pinned';
  packages?: HostPackageUpdateStatus['packages'];
  rebootRequired?: boolean;
  image?: string;
  installed?: string;
  available?: string;
};

export type UpdateKind = 'machines' | 'images';

export type UpdateRow = {
  kind: UpdateKind;
  id: string;
  name: string;
  parent?: string;
  resource: Resource;
  guest?: string;
  checks: UpdateCheck[];
  state: 'pending' | 'reported' | 'unknown';
  reboot: boolean;
  conflict: boolean;
};

function time(value?: string) {
  const parsed = Date.parse(value ?? '');
  return parsed > 0 ? parsed : undefined;
}

const day = 24 * 60 * 60_000;

function metadataProblem(issue: HostPackageUpdateStatus['aptMetadataIssue']) {
  switch (issue) {
    case 'lists-missing':
      return {
        problem: 'No local package lists found',
        metadataDetail:
          'The agent found no usable package lists in the standard APT folder. Check whether this machine keeps its lists elsewhere or clears them after use.',
      };
    case 'refresh-unknown':
      return {
        problem: 'Package lists found, refresh time unknown',
        metadataDetail:
          'The agent found a local package list but no usable refresh time. Check when this machine last refreshed its lists.',
      };
    case 'unverifiable':
      return {
        problem: 'Unable to verify package lists',
        metadataDetail:
          'The agent could not verify the local APT files or their timestamps. Check the APT folder and the machine’s clock.',
      };
    case 'incomplete':
      return {
        problem: 'Package list check incomplete',
        metadataDetail:
          'The agent reached its scan limit before finding a usable list. Check the package lists on this machine.',
      };
    default:
      return { problem: 'APT list refresh unknown' };
  }
}

function observation(check: UpdateCheck, resource: Resource, now: number): UpdateCheck {
  if (check.problem) return check;
  if (check.source === 'APT' && resource.agent?.stale) {
    return { ...check, rebootRequired: undefined, problem: 'Agent stopped reporting' };
  }
  const problem =
    resource.health?.verdict === 'stale'
      ? 'Monitoring data is stale'
      : resource.status === 'offline'
        ? 'System offline'
        : !check.checkedAt
          ? 'Check time unavailable'
          : check.checkedAt > now + 5 * 60_000
            ? 'Check time is in the future'
            : now - check.checkedAt > day
              ? 'Last check was over a day ago'
              : check.count === undefined || !Number.isSafeInteger(check.count) || check.count < 0
                ? 'Invalid update count'
                : undefined;
  if (problem)
    return {
      ...check,
      rebootRequired: undefined,
      problem,
      count:
        Number.isSafeInteger(check.count) && (check.count ?? -1) >= 0 ? check.count : undefined,
    };
  if (check.source !== 'APT') return check;

  // Use the same review window for both clocks. Receiving a cached result
  // again cannot make its package lists newer.
  const marker = check.aptRefreshMarkerAt;
  const apt = resource.agent?.packageUpdates;
  if (apt?.aptMetadataIssue) {
    return {
      ...check,
      aptRefreshMarkerAt: undefined,
      ...metadataProblem(apt.aptRefreshMarkerAt ? undefined : apt.aptMetadataIssue),
    };
  }
  if (!marker || !check.checkedAt || marker > check.checkedAt || marker > now) {
    return { ...check, aptRefreshMarkerAt: undefined, problem: 'APT list refresh unknown' };
  }
  if (now - marker > day) {
    return { ...check, problem: 'APT list refresh over 24 hours ago' };
  }
  return check;
}

function inspectionProblem(issue: HostPackageUpdateStatus['aptInspectionIssue']) {
  switch (issue) {
    case 'tmp-read-only':
      return {
        problem: 'APT temporary folder is read-only',
        inspectionDetail:
          'APT couldn’t write to /tmp. On systemd, check that the agent service uses PrivateTmp=true.',
      };
    case 'tmp-denied':
      return {
        problem: 'APT can’t write to /tmp',
        inspectionDetail:
          'Check whether the agent’s service account can create temporary files in /tmp.',
      };
    case 'tmp-full':
      return {
        problem: 'No space for APT temporary files',
        inspectionDetail: 'Check how much free space the agent service has in /tmp.',
      };
    case 'timeout':
      return {
        problem: 'Package check timed out',
        inspectionDetail:
          'The agent will try again at the next scheduled check. If this keeps happening, check system load.',
      };
    case 'output-limit':
      return {
        problem: 'APT output exceeded the check limit',
        inspectionDetail:
          'The agent discarded the incomplete result. Review the pending updates locally on this machine.',
      };
    default:
      return { problem: 'Package check failed' };
  }
}

function packageChecks(resource: Resource): UpdateCheck[] {
  const checks: UpdateCheck[] = [];
  const apt = resource.agent?.packageUpdates;
  const state = resource.agent?.aptCheckState;
  if (state === 'disabled' || state === 'disabled-after-upgrade') {
    checks.push({
      source: 'APT',
      coverage: 'disabled',
      problem: 'APT checks are off on this machine',
    });
  } else if (state === 'unsupported') {
    checks.push({ source: 'APT', coverage: 'unsupported', problem: 'Package checks unsupported' });
  } else if (apt) {
    const check: UpdateCheck = { source: 'APT', checkedAt: time(apt.checkedAt) };
    if (resource.agent?.identityConflict) {
      check.problem = 'Multiple machines share this agent identity';
    } else if (!apt.supported) {
      check.coverage = 'unsupported';
      check.problem = 'Package checks unsupported';
    } else if (apt.error) {
      const issue =
        state === 'enabled' && apt.manager === 'apt' ? apt.aptInspectionIssue : undefined;
      Object.assign(check, inspectionProblem(issue));
    } else if ((apt.packages?.length ?? 0) > apt.pendingCount) {
      check.problem = 'Inconsistent package count';
    } else {
      check.count = apt.pendingCount;
      check.aptRefreshMarkerAt = time(apt.aptRefreshMarkerAt);
      check.packages = apt.packages;
      check.rebootRequired = apt.rebootRequired;
    }
    checks.push(check);
  }
  const pve = resource.proxmox;
  if (
    pve &&
    (pve.pendingUpdatesStatus ||
      pve.pendingUpdatesCheckedAt ||
      pve.pendingUpdates !== undefined ||
      pve.pveVersion)
  ) {
    const checked = hasCurrentProxmoxUpdateEvidence(pve);
    const problem = checked
      ? undefined
      : pve.pendingUpdatesReason === 'permission_denied'
        ? 'Proxmox update access unavailable'
        : pve.pendingUpdatesStatus === 'stale'
          ? 'Proxmox update check is stale'
          : pve.pendingUpdatesStatus === 'not_checked'
            ? 'Proxmox has not checked for updates'
            : 'Proxmox update check unavailable';
    // A successful Proxmox check omits a zero count on the wire.
    checks.push({
      source: 'Proxmox',
      checkedAt: time(pve.pendingUpdatesCheckedAt),
      problem,
      count: checked ? (pve.pendingUpdates ?? 0) : undefined,
    });
  }
  if (!checks.length && ['agent', 'vm', 'system-container', 'pbs', 'pmg'].includes(resource.type)) {
    checks.push({
      source: 'APT',
      coverage: 'missingPackages',
      problem: 'No package report from an agent',
    });
  }
  return checks;
}

function imageCheck(resource: Resource): UpdateCheck {
  const update = resource.docker?.updateStatus;
  const coverage = isContainerUpdatePinned(update)
    ? 'pinned'
    : isContainerUpdateLocalImage(update)
      ? 'local'
      : !update?.error && typeof update?.updateAvailable !== 'boolean'
        ? 'missingImages'
        : undefined;
  // Older agents sent a false result after a failed local image inspection.
  // Match Docker alert evaluation: that result cannot establish "unchanged".
  const missingDigest = update?.updateAvailable === false && !update.currentDigest?.trim();
  const problem =
    coverage === 'pinned'
      ? 'Pinned image'
      : coverage === 'local'
        ? 'Local image'
        : coverage === 'missingImages'
          ? 'No image check reported'
          : update?.error
            ? 'Image check failed'
            : missingDigest
              ? 'Installed image digest unavailable'
              : undefined;
  return {
    source: 'Image registry',
    coverage,
    checkedAt: time(update?.lastChecked),
    problem,
    count: problem ? undefined : Number(update?.updateAvailable),
    image: resource.docker?.image,
    installed: update?.currentDigest,
    available: !problem && update?.updateAvailable ? update.latestDigest : undefined,
  };
}

// A host aggregate counts the same updates as its child containers. Use only
// individual image checks. A hybrid machine keeps both reports in a single row.
export function softwareUpdateRows(resources: readonly Resource[], now: number): UpdateRow[] {
  const rows: UpdateRow[] = [];
  for (const resource of resources) {
    const kind = resource.type === 'app-container' && resource.docker ? 'images' : 'machines';
    const reports = kind === 'images' ? [imageCheck(resource)] : packageChecks(resource);
    if (!reports.length) continue;
    const checks = reports.map((check) => observation(check, resource, now));
    const valid = checks.filter((check) => !check.problem);
    const conflict = new Set(valid.map((check) => check.count)).size > 1;
    const state =
      conflict || !valid.length
        ? 'unknown'
        : valid.some((check) => check.count)
          ? 'pending'
          : 'reported';
    rows.push({
      kind,
      id: resource.id,
      resource,
      guest:
        resource.type === 'vm' || resource.type === 'system-container'
          ? [getWorkloadTypePresentation(resource.type).label, getResourceVmid(resource)]
              .filter(Boolean)
              .join(' ')
          : undefined,
      name: resource.displayName || resource.name || resource.id,
      parent: resource.parentName,
      checks,
      state,
      conflict,
      // A recent local restart flag is independent of package list age.
      reboot: checks.some((check) => check.rebootRequired),
    });
  }
  const rank = { pending: 0, unknown: 1, reported: 2 };
  return rows.sort(
    (a, b) =>
      rank[a.state] - rank[b.state] ||
      Number(b.reboot) - Number(a.reboot) ||
      a.name.localeCompare(b.name) ||
      a.id.localeCompare(b.id),
  );
}

export const sectionNames = {
  packages: 'Package updates',
  images: 'Image updates',
  verify: 'Unverified reports',
  missingPackages: 'No package report',
  missingImages: 'No image check',
  disabled: 'APT checks off',
  unsupported: 'Package checks unsupported',
  local: 'Local images',
  pinned: 'Pinned images',
  reported: 'No updates reported',
};
export type Section = keyof typeof sectionNames;
export const primarySections: Section[] = ['packages', 'images', 'verify'];
export const coverageSections = (Object.keys(sectionNames) as Section[]).filter(
  (section) => !primarySections.includes(section),
);
export type Bucket = UpdateRow['state'] | 'excluded';

// A missing second source does not disqualify a current result. Only a
// standalone check can be grouped as missing, off or inapplicable.
export function sectionFor(row: UpdateRow): Section {
  if (row.state === 'pending') return row.kind === 'images' ? 'images' : 'packages';
  if (row.state === 'reported') return 'reported';
  return (row.checks.length === 1 && row.checks[0].coverage) || 'verify';
}

export function bucketFor(row: UpdateRow): Bucket {
  switch (sectionFor(row)) {
    case 'disabled':
    case 'unsupported':
    case 'pinned':
    case 'local':
      return 'excluded';
    default:
      return row.state;
  }
}

export type CoverageFilter = { kind: UpdateKind; bucket?: Bucket } | 'reboot' | undefined;

export function matchesCoverage(row: UpdateRow, filter: CoverageFilter) {
  if (!filter) return true;
  if (filter === 'reboot') return row.reboot;
  return row.kind === filter.kind && (!filter.bucket || bucketFor(row) === filter.bucket);
}

export function updateCoverage(rows: readonly UpdateRow[]) {
  const counts = () => ({ pending: 0, reported: 0, unknown: 0, excluded: 0 });
  const coverage = { machines: counts(), images: counts(), reboot: 0 };
  for (const row of rows) {
    coverage[row.kind][bucketFor(row)]++;
    // Restart can overlap an unverified report. It never changes coverage.
    if (row.reboot) coverage.reboot++;
  }
  return coverage;
}

export function matchingPackages(row: UpdateRow, query: string) {
  return query
    ? (row.checks
        .find((check) => check.source === 'APT')
        ?.packages?.filter((pkg) => pkg.name.toLowerCase().includes(query)) ?? [])
    : [];
}

export function matchesUpdate(row: UpdateRow, query: string) {
  const matches = (text?: string) => text?.toLowerCase().includes(query);
  return (
    !query ||
    matches(row.name) ||
    matches(row.parent) ||
    matches(row.guest) ||
    row.checks.some((check) => matches(check.image)) ||
    matchingPackages(row, query).length > 0
  );
}

export function groupUpdates(rows: UpdateRow[]) {
  const groups = new Map<Section, UpdateRow[]>();
  for (const row of rows) {
    const key = sectionFor(row);
    const group = groups.get(key);
    if (group) group.push(row);
    else groups.set(key, [row]);
  }
  return groups;
}
