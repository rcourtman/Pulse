import { getResourceVmid, resolveProxmoxPlatformScope } from '@/features/proxmox/proxmoxPageModel';
import { isPulseAgentPlatformResource } from '@/utils/agentResources';
import { getWorkloadTypePresentation } from '@/utils/workloadTypePresentation';
import type { Resource } from '@/types/resource';
import type { HostPackageUpdateStatus } from '@/types/api';
import { getActionReadinessRefusal } from '@/utils/actionReadiness';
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
  // The count is real, but there may be more than it says.
  caveat?: string;
  // The agent on a Proxmox node looked inside this container.
  fromNode?: boolean;
  report?: HostPackageUpdateStatus;
  packages?: HostPackageUpdateStatus['packages'];
  security?: number;
  keptBack?: number;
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
  /** The other resource in a uniquely matched guest and agent pair. */
  linkedResource?: { id: string; separateReport: boolean };
  sources?: [local: UpdateRow, node: UpdateRow];
  checks: UpdateCheck[];
  state: 'pending' | 'reported' | 'unknown';
  reboot: boolean;
  security: number;
};

function time(value?: string) {
  const parsed = Date.parse(value ?? '');
  return parsed > 0 ? parsed : undefined;
}

const day = 24 * 60 * 60_000;
const clockSkew = 5 * 60_000;
// Debian and Ubuntu refresh their lists once a day at a random time, so two
// refreshes can be well over a day apart.
const listWindow = 2 * day;
const staleListsProblem = 'Package lists are missing or over a month old';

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
      : // A stopped container still has the image that was compared.
        resource.status === 'offline' && check.source !== 'Image registry'
        ? 'System offline'
        : !check.checkedAt
          ? 'Check time unavailable'
          : check.checkedAt > now + clockSkew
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
  // An install that stopped halfway can leave nothing waiting, so zero updates
  // doesn't mean that this machine is up to date.
  if (check.report?.needsRepair) {
    return {
      ...check,
      count: check.count || undefined,
      problem: 'Package manager needs repair',
      inspectionDetail:
        'An earlier package change was left unfinished, so APT can’t install anything. Run “dpkg --configure -a” and “apt-get -f install” on this machine. If an install is running there right now, wait for it instead. Pulse looks again within minutes.',
    };
  }

  // Receiving a cached result again cannot make its package lists newer.
  const lists = listProblem(check, now);
  if (!lists) return check;
  // Old lists can't show that nothing is left, but what they do show is still
  // waiting: the agent compares them with what is installed right now.
  return check.count
    ? { ...check, ...lists, problem: undefined, caveat: lists.problem }
    : { ...check, ...lists };
}

function listProblem(
  check: UpdateCheck,
  now: number,
): (Partial<UpdateCheck> & { problem: string }) | undefined {
  const { report, checkedAt, aptRefreshMarkerAt: marker } = check;
  if (report?.aptMetadataIssue) {
    return {
      aptRefreshMarkerAt: undefined,
      ...metadataProblem(report.aptRefreshMarkerAt ? undefined : report.aptMetadataIssue),
    };
  }
  if (report?.staleLists) {
    return {
      problem: staleListsProblem,
      aptRefreshMarkerAt: undefined,
      metadataDetail: 'APT can record a refresh without updating the local package lists.',
    };
  }
  // The node's agent checks the container's lists but reports no refresh time.
  if (check.fromNode) return;
  if (!marker || !checkedAt || marker > checkedAt || marker > now + clockSkew) {
    return { aptRefreshMarkerAt: undefined, problem: 'APT list refresh unknown' };
  }
  return now - marker > listWindow ? { problem: 'APT list refresh over 2 days ago' } : undefined;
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

// Systems without APT. TrueNAS and Proxmox appliances have it, but TrueNAS
// blocks its use.
const otherSystems =
  /windows|macos|darwin|bsd|esxi|vmware|xcp-ng|xenserver|truenas|unraid|talos|coreos|flatcar|bottlerocket|fedora|centos|rocky|alma|red hat|rhel|oracle|amazon|suse|\barch\b|manjaro|alpine|nixos|gentoo|slackware|\bvoid\b|synology|photon/i;

function withoutApt(resource: Resource) {
  const { agent } = resource;
  if (['truenas', 'unraid', 'vmware-vsphere', 'xcp-ng'].includes(resource.platformType)) {
    return resource.type === 'agent';
  }
  return [agent?.osName, agent?.platform, agent?.hostProfile, resource.proxmox?.osName].some(
    (name) => name && otherSystems.test(name),
  );
}

function aptReport(apt: HostPackageUpdateStatus): UpdateCheck {
  if ((apt.packages?.length ?? 0) > apt.pendingCount) {
    return { source: 'APT', checkedAt: time(apt.checkedAt), problem: 'Inconsistent package count' };
  }
  return {
    source: 'APT',
    checkedAt: time(apt.checkedAt),
    report: apt,
    count: apt.pendingCount,
    aptRefreshMarkerAt: time(apt.aptRefreshMarkerAt),
    packages: [...(apt.packages ?? [])].sort((a, b) => Number(!!b.security) - Number(!!a.security)),
    security: apt.packages?.filter((pkg) => pkg.security).length,
    keptBack: apt.keptBackCount,
    rebootRequired: apt.rebootRequired,
  };
}

const nodeCannotCheck = 'The node’s agent can’t check its containers';
// The agent's own words, from pkg/agents/host/report.go.
const needsService = 'package update inspection needs the pulse-agent system service';

function packageChecks(resource: Resource): UpdateCheck[] {
  const checks: UpdateCheck[] = [];
  const agent = resource.agent;
  const inside = resource.type === 'system-container' && !agent && resource.proxmox?.packageUpdates;
  const apt = agent?.packageUpdates;
  const state = agent?.aptCheckState;
  if (inside) {
    checks.push(
      inside.error
        ? {
            source: 'APT',
            fromNode: true,
            checkedAt: time(inside.checkedAt),
            ...(inside.error === needsService
              ? {
                  problem: nodeCannotCheck,
                  inspectionDetail:
                    'The agent on this container’s Proxmox node checks and updates containers only when its systemd service is named pulse-agent.service. Rename the service on the node, or run an agent inside this container.',
                }
              : {
                  problem: 'Package check failed',
                  inspectionDetail:
                    'The agent on this container’s Proxmox node couldn’t check it. That agent’s log says why.',
                }),
          }
        : { ...aptReport(inside), fromNode: true },
    );
  } else if (state === 'disabled' || state === 'disabled-after-upgrade') {
    checks.push({
      source: 'APT',
      coverage: 'disabled',
      problem: 'APT checks are off on this machine',
    });
  } else if (state === 'unsupported' || apt?.supported === false) {
    checks.push({ source: 'APT', coverage: 'unsupported', problem: 'Package checks unsupported' });
  } else if (apt) {
    const checkedAt = time(apt.checkedAt);
    if (agent?.identityConflict) {
      checks.push({
        source: 'APT',
        checkedAt,
        problem: 'Multiple machines share this agent identity',
      });
    } else if (apt.error) {
      const issue =
        state === 'enabled' && apt.manager === 'apt' ? apt.aptInspectionIssue : undefined;
      checks.push({ source: 'APT', checkedAt, ...inspectionProblem(issue) });
    } else {
      checks.push(aptReport(apt));
    }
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
  if (!checks.length && withoutApt(resource)) {
    checks.push({ source: 'APT', coverage: 'unsupported', problem: 'No APT on this system' });
  }
  if (!checks.length && state === 'enabled') {
    checks.push({ source: 'APT', problem: 'Waiting for a package report' });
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
              ? noDigest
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

// A linked agent and node inspect the same container independently. Either
// list can be incomplete, so keep both reports but count the machine once.
function linkedRows(rows: UpdateRow[]) {
  const guests = new Map<string, UpdateRow | null>();
  const agents = new Map<string, UpdateRow | null>();
  for (const row of rows) {
    const { type, agent, proxmox } = row.resource;
    if (type === 'vm' || type === 'system-container') {
      const id = proxmox?.sourceId;
      if (id) guests.set(id, guests.has(id) ? null : row);
    } else if (type === 'agent' && agent) {
      const id = agent.linkedVmId || agent.linkedContainerId;
      if (id) agents.set(id, agents.has(id) ? null : row);
    }
  }
  const covered = new Set<UpdateRow>();
  for (const [id, host] of agents) {
    const guest = guests.get(id);
    const agent = host?.resource.agent;
    if (!guest || !host || !agent || agent.identityConflict) continue;
    const vm = guest.resource.type === 'vm';
    if (vm ? agent.linkedContainerId : agent.linkedVmId) continue;
    host.guest = guest.guest;
    host.parent = guest.parent;
    covered.add(guest);
    host.linkedResource = {
      id: guest.id,
      separateReport: guest.checks.some((check) => check.fromNode),
    };
    if (host.linkedResource.separateReport) {
      guest.linkedResource = { id: host.id, separateReport: true };
      host.sources = [{ ...host }, guest];
      host.checks = [...host.checks, ...guest.checks];
      if (guest.state === 'pending' || bucketFor(host.sources[0]) === 'excluded')
        host.state = guest.state;
      host.security = Math.max(host.security, guest.security);
      host.reboot ||= guest.reboot;
    }
  }
  return rows.filter((row) => !covered.has(row));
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
    // Proxmox can report nothing for a machine that needs repair.
    const broken = checks.some((check) => check.report?.needsRepair);
    const state =
      broken || !valid.length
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
      security: valid.reduce((most, check) => Math.max(most, check.security ?? 0), 0),
      // A recent local restart flag is independent of package list age.
      reboot: checks.some((check) => check.rebootRequired),
    });
  }
  const rank = { pending: 0, unknown: 1, reported: 2 };
  return linkedRows(rows).sort(
    (a, b) =>
      rank[a.state] - rank[b.state] ||
      Number(!!b.security) - Number(!!a.security) ||
      Number(b.reboot) - Number(a.reboot) ||
      a.name.localeCompare(b.name) ||
      a.id.localeCompare(b.id),
  );
}

type UpdateAction = {
  name?: 'install_os_updates' | 'check_os_updates';
  unavailable?: string;
  needsCommands?: boolean;
};

// What someone can do about a row from here. The server decides; this only
// explains its answer, or why it was never asked.
export function updateAction(row: UpdateRow): UpdateAction | undefined {
  if (row.sources) return updateAction(row.sources[0]);
  const { resource } = row;
  const check = row.checks.find((item) => item.source === 'APT');
  const { agent } = resource;
  if (check?.report?.needsRepair) return;
  if (row.kind !== 'machines' || check?.coverage || check?.count === undefined) return;
  // Only the newest result can be acted on. An old one explains itself.
  if (agent?.stale || resource.status === 'offline') return;
  const name = check.count > 0 ? 'install_os_updates' : 'check_os_updates';
  if (name === 'install_os_updates' && runsProxmox(resource)) {
    return {
      unavailable:
        'Update this machine in Proxmox, under Updates. It needs a full upgrade that can also remove packages, which Pulse doesn’t do.',
    };
  }
  const refusal = getActionReadinessRefusal(resource.actionReadiness, name);
  if (refusal) return { unavailable: refusal };
  if (resource.capabilities?.some((capability) => capability.name === name)) return { name };
  if (agent && !agent.commandsEnabled) {
    return {
      needsCommands: true,
      unavailable:
        'To install updates or refresh the package lists from here, turn on remote commands for this agent. Checks work without them.',
    };
  }
}

function runsProxmox({ type, agent, proxmox, pbs, pmg }: Resource) {
  return (
    type === 'agent' &&
    ((!!proxmox && !agent?.linkedVmId && !agent?.linkedContainerId) ||
      !!pbs ||
      !!pmg ||
      /proxmox/i.test(agent?.osName ?? ''))
  );
}

export const sectionNames = {
  packages: 'Package updates',
  images: 'Image updates',
  verify: 'Couldn’t check',
  missingPackages: 'Not set up',
  missingImages: 'No image check',
  disabled: 'APT checks off',
  unsupported: 'Package checks unsupported',
  local: 'Local images',
  pinned: 'Pinned images',
  reported: 'No updates reported',
};
export type Section = keyof typeof sectionNames;

const noDigest = 'Installed image digest unavailable';
// Problems that fresh package lists solve.
const oldLists = [
  'APT list refresh over 2 days ago',
  staleListsProblem,
  'No local package lists found',
];

/** What to do about a row without a current result, in one short line. */
export function nextStep(row: UpdateRow): string | undefined {
  const check = row.checks.find((item) => item.problem);
  if (sectionFor(row) !== 'verify' || !check) return;
  const { resource } = row;
  const { agent } = resource;
  if (check.report?.needsRepair) return 'Finish the interrupted install on this machine.';
  if (agent?.identityConflict) return 'Give each machine its own agent identity.';
  if (resource.status === 'offline' || agent?.stale || resource.health?.verdict === 'stale') {
    return row.kind === 'images'
      ? 'Check that its host is online and reporting.'
      : 'Check that it is online and reporting.';
  }
  if (check.source === 'Proxmox') {
    return resource.proxmox?.pendingUpdatesReason === 'permission_denied'
      ? 'Give Pulse access to node updates in Proxmox.'
      : 'Check the node’s update status in Proxmox.';
  }
  if (check.problem === noDigest) return 'Update the Pulse agent on its host.';
  if (check.source === 'Image registry') return 'Check that its host can reach the registry.';
  if (agent?.aptCheckState === 'enabled' && !agent.packageUpdates) {
    return 'Nothing to do yet. The first report takes a few minutes.';
  }
  if (check.problem === nodeCannotCheck) {
    return 'Rename the agent’s service on its node to pulse-agent.service.';
  }
  if (oldLists.includes(check.problem!)) return 'Run “apt-get update” on this machine.';
  return 'Open this row to see what to check.';
}

/** A page about one kind of system, which lists the updates of what it shows. */
export type UpdatesPage = 'docker' | 'proxmox' | 'standalone';

/** Undefined for a system on another page. Software updates itself lists it. */
export function updatesPageFor({ kind, resource }: UpdateRow): UpdatesPage | undefined {
  if (kind === 'images') return 'docker';
  if (resolveProxmoxPlatformScope(resource)) return 'proxmox';
  if (isPulseAgentPlatformResource(resource)) return 'standalone';
  return resource.docker ? 'docker' : undefined;
}

/** Count affected machines and containers, even when several share an image. */
export function updatesHeadline(rows: readonly UpdateRow[], page?: UpdatesPage): string {
  const { machines, images, security, reboot, linked } = updateCoverage(rows);
  const pending = machines.pending + images.pending;
  const unchecked = machines.unknown + images.unknown + linked.unknown;
  const fixes = security ? `, ${security} with security fixes` : '';
  const sentences = [];
  if (!pending) {
    sentences.push(
      machines.reported || images.reported
        ? 'No updates found in what Pulse could check.'
        : 'Pulse has no current update results.',
    );
  } else if (page) {
    sentences.push(`${pending} ${pending === 1 ? 'thing has' : 'things have'} updates${fixes}.`);
  } else {
    if (machines.pending) {
      const who = machines.pending === 1 ? '1 machine has' : `${machines.pending} machines have`;
      const what = security === machines.pending ? 'security updates' : `package updates${fixes}`;
      sentences.push(`${who} ${what}.`);
    }
    if (images.pending) {
      sentences.push(
        images.pending === 1
          ? '1 container has an image update.'
          : `${images.pending} containers have image updates.`,
      );
    }
  }
  if (reboot) sentences.push(`${reboot} ${reboot === 1 ? 'needs' : 'need'} a restart.`);
  if (unchecked) sentences.push(`${unchecked} couldn’t be checked.`);
  return sentences.join(' ');
}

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
  // Proxmox only answers when it was given access. Without it, the machine's own
  // choice decides.
  const [check, ...others] = row.checks.filter(
    (check) => check.source !== 'Proxmox' || check.count !== undefined,
  );
  return (!others.length && check?.coverage) || 'verify';
}

export function bucketFor(row: UpdateRow): Bucket {
  switch (sectionFor(row)) {
    case 'disabled':
    case 'missingPackages':
    case 'unsupported':
    case 'pinned':
    case 'local':
      return 'excluded';
    default:
      return row.state;
  }
}

// A machine can have updates through one check while the other is off
// or failed. Keep these filters usable without adding a second machine.
function hasBucket(row: UpdateRow, bucket: Bucket) {
  return (
    bucketFor(row) === bucket ||
    ((bucket === 'unknown' || bucket === 'excluded') &&
      !!row.sources?.some((source) => bucketFor(source) === bucket))
  );
}

export function needsChecking(row: UpdateRow) {
  return hasBucket(row, 'unknown');
}

export type CoverageFilter =
  { kind: UpdateKind; bucket?: Bucket } | 'reboot' | 'security' | undefined;

export function matchesCoverage(row: UpdateRow, filter: CoverageFilter) {
  if (!filter) return true;
  if (filter === 'reboot') return row.reboot;
  if (filter === 'security') return row.security > 0;
  return row.kind === filter.kind && (!filter.bucket || hasBucket(row, filter.bucket));
}

export function updateCoverage(rows: readonly UpdateRow[]) {
  const counts = () => ({ pending: 0, reported: 0, unknown: 0, excluded: 0 });
  const coverage = {
    machines: counts(),
    images: counts(),
    reboot: 0,
    security: 0,
    linked: counts(),
  };
  for (const row of rows) {
    const bucket = bucketFor(row);
    coverage[row.kind][bucket]++;
    if (row.sources) {
      if (bucket !== 'unknown' && needsChecking(row)) coverage.linked.unknown++;
      if (bucket !== 'excluded' && hasBucket(row, 'excluded')) coverage.linked.excluded++;
    }
    // Restart can overlap an unverified report. It never changes coverage.
    if (row.reboot) coverage.reboot++;
    if (row.security) coverage.security++;
  }
  return coverage;
}

export function matchingPackages(row: UpdateRow, query: string) {
  return query
    ? row.checks.flatMap(
        (check) => check.packages?.filter((pkg) => pkg.name.toLowerCase().includes(query)) ?? [],
      )
    : [];
}

export function matchesUpdate(row: UpdateRow, query: string) {
  const matches = (text?: string) => text?.toLowerCase().includes(query);
  return (
    !query ||
    matches(row.name) ||
    matches(row.sources?.[1].name) ||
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
