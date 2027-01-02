import type { NotificationHealth } from '@/api/notifications';
import type { PatrolRounds } from '@/api/patrol';
import type { PhonePushes } from '@/features/alerts/useNotificationDeliveryHealth';
import { getMetricAlertPresentation } from '@/features/alerts/metricAlertPresentation';
import {
  DEGRADED_STATUS,
  describeResourceAttention,
  getMapCollectionError,
  resolveMapHealth,
  type InfrastructureMapModel,
  type MapHealth,
  type MapHost,
  type MapItem,
  type MapPlatform,
  type MapPool,
} from '@/features/infrastructureMap/infrastructureMapModel';
import { patrolChecksOfFinding } from '@/features/patrol/patrolNeeds';
import {
  groupPatrolRoundIssues,
  namePatrolThings,
} from '@/features/patrol/patrolRoundsPresentation';
import { buildResourcePagePath } from '@/features/platformNavigation/resourcePagePath';
import { parseStandaloneTimestampMs } from '@/features/standalone/standaloneStaleness';
import { isCephType } from '@/features/storageBackups/storageDomain';
import {
  describeStorageAlertHeadline,
  getStorageAlertForecastDaysToFull,
} from '@/features/storageBackups/storageRowAlertPresentation';
import { ACTIONS_PATH, PATROL_PATH } from '@/routing/resourceLinks';
import type { UnifiedFinding } from '@/stores/aiIntelligence';
import type { ActiveAlertsHydrationStatus } from '@/stores/websocket';
import type { Alert } from '@/types/api';
import { isStorage, type Resource } from '@/types/resource';
import type { AlertDestinationsDeliveryPausedReason } from '@/utils/alertDestinationsPresentation';
import { getAlertsForUnifiedResource, getUnifiedResourceAlertResourceIds } from '@/utils/alerts';
import { getFilesystemByteUsagePercent } from '@/utils/filesystemByteUsage';
import { isAlertMirroredFinding } from '@/utils/findingAlertIdentity';
import { normalizeDiskArray } from '@/utils/format';
import { getPreferredResourceHostname } from '@/utils/resourceIdentity';
import { describeDegraded, isPlainlyDegraded } from './degradedWords';
import { plainWords } from './plainWords';

// Summary answers "Is everything OK? If not, what needs me?" from what the app
// already holds. It judges nothing itself: health is the server's verdict as
// the Map reads it, alerts are worded as the Alerts page words them, and
// backups are rated by the same assessment the Backups page shows. Patrol's
// everyday checks add what none of those say: upkeep, which can wait.

export type SummaryTone = 'critical' | 'warning' | 'quiet' | 'off' | 'ok';
type ProblemTone = 'critical' | 'warning';

/**
 * What a problem costs if it is left, worst first: something does not work,
 * data is at risk, room for it is running out, or something is under strain.
 */
const BROKEN = 0;
const AT_RISK = 1;
const FILLING = 2;
const STRAINED = 3;
type Harm = typeof BROKEN | typeof AT_RISK | typeof FILLING | typeof STRAINED;

export type SummaryReading = 'cpu' | 'memory' | 'disk' | 'temperature';

/** One thing with something wrong, however many problems it has. */
export interface SummaryNeed {
  id: string;
  tone: ProblemTone;
  harm: Harm;
  subject: string;
  /** The machine or cluster the subject is on, when it is not one itself. */
  where?: string;
  /** Its worst problem, in words. */
  text: string;
  /** The rest of its problems, worst first. */
  others: string[];
  /** An open alert is about it, so Alerts lists it too. */
  alerted?: boolean;
  /** Already back under its alert level, and open only until it stays there. */
  easing?: boolean;
  sinceMs?: number;
  /** A report time is not the start of an outage. */
  lastSeenMs?: number;
  source?: 'Patrol' | 'Health check';
  href: string;
}

interface SummaryUpkeepThing {
  id: string;
  name: string;
  where?: string;
  /** What Patrol saw on it, in words. */
  text: string;
  href: string | null;
}

/** One job that can wait, and everything it is waiting on. */
export interface SummaryUpkeep {
  id: string;
  /** The job, when it is the same on several things. */
  text: string;
  things: SummaryUpkeepThing[];
}

export interface SummaryGuest {
  id: string;
  name: string;
  tone: SummaryTone;
  /** Why it is marked. Absent when nothing is wrong with it. */
  note?: string;
  /** Not running, whether or not that is a problem. */
  off: boolean;
  cpu?: number;
  memory?: number;
  disk?: number;
  /** The readings an alert is open on. The others are as they should be. */
  alarms?: Partial<Record<SummaryReading, ProblemTone>>;
  /** The guest a container runs in. */
  where?: string;
  /** Key of the logo the Map draws for it, when it is an app the Map knows. */
  icon?: string;
  href: string | null;
}

export interface SummaryHost extends SummaryGuest {
  lastSeenMs?: number;
  /** What kind of host it is, such as "Proxmox". */
  platform: string;
  kind: MapPlatform;
  temperatureC?: number;
  /** Everything that runs on it, with the containers inside its own guests. */
  guests: SummaryGuest[];
  /** "9 guests, 1 off", or empty when nothing runs on it. */
  contents: string;
  /** How many of those have something wrong. */
  troubled: number;
}

export interface SummaryPool {
  id: string;
  name: string;
  where?: string;
  tone: SummaryTone;
  usedPercent?: number;
  /** Set when an alert is open on how full it is. */
  alarm?: ProblemTone;
  /** When it fills, or what is wrong with it. */
  note?: string;
  href: string | null;
}

interface SummaryUnread {
  id: string;
  name: string;
  text: string;
  /** Already in the list of what needs you. */
  listed: boolean;
  href: string | null;
}

export interface SummaryModel {
  backupGuests: ReadonlyMap<string, string>;
  needs: SummaryNeed[];
  /** Backups that didn't fail but need a look, separate from routine maintenance. */
  backupReview?: SummaryUpkeep;
  /** Nothing here is broken. It never raises the alarm and never sends one. */
  upkeep: SummaryUpkeep[];
  /** Containers left stopped, by id. They count as off, here and on the map. */
  resting: string[];
  /** Set once Patrol has looked at everything. */
  patrol?: { checked: number; atMs?: number };
  acknowledgedAlerts: number;
  minorFindings: number;
  /** By platform, then by name, so a host stays where you last saw it. */
  hosts: SummaryHost[];
  guestCount: number;
  /** Storage and the machines' own disks, fullest first. */
  pools: SummaryPool[];
  /** Physical disks: how many report their health, and how many are healthy. */
  disks: { read: number; healthy: number; unread: number };
  /** Checks that are not paused, and how many of them answer. */
  checks: { total: number; answering: number };
  /** Systems Pulse is configured to read and currently cannot. */
  unread: SummaryUnread[];
  /** Newest reading across the estate. */
  latestSampleAtMs?: number;
  samplesExpired: boolean;
}

export interface SummaryInput {
  resources: readonly Resource[];
  map: InfrastructureMapModel;
  alerts: readonly Alert[];
  findings: readonly UnifiedFinding[];
  /** Patrol's last look at everything, where it takes one and may be shown. */
  rounds: PatrolRounds | null;
  pendingActions: number;
  nowMs: number;
}

const GROUPS: ReadonlyArray<readonly [MapPlatform, string]> = [
  ['proxmox', 'Proxmox'],
  ['vmware', 'vSphere'],
  ['kubernetes', 'Kubernetes'],
  ['docker', 'Docker'],
  ['unraid', 'Unraid'],
  ['truenas', 'TrueNAS'],
  ['backup', 'Backup server'],
  ['mail', 'Mail gateway'],
  ['machine', 'Machine'],
];

const TONE_RANK: Record<SummaryTone, number> = { critical: 0, warning: 1, quiet: 2, off: 3, ok: 4 };

const clean = (value: string | undefined | null): string => (value ?? '').trim();

const toneOf = (health: MapHealth): SummaryTone => {
  switch (health) {
    case 'critical':
      return 'critical';
    case 'attention':
      return 'warning';
    case 'stale':
    case 'unknown':
      return 'quiet';
    case 'off':
      return 'off';
    default:
      return 'ok';
  }
};

export const isSummaryProblem = (tone: SummaryTone): boolean =>
  tone === 'critical' || tone === 'warning';

/** An agent's alerts name its host this way. Nobody else calls it that. */
const withoutAgentSuffix = (name: string): string => name.replace(/ \(Host Agent\)$/, '');

const plural = (count: number, one: string, many: string): string =>
  `${count.toLocaleString()} ${count === 1 ? one : many}`;

const epoch = (value: string | undefined): number | undefined => {
  const parsed = value ? Date.parse(value) : Number.NaN;
  return Number.isFinite(parsed) && parsed > 0 ? parsed : undefined;
};

const alertTone = (level: string): ProblemTone => (level === 'critical' ? 'critical' : 'warning');

// How busy something is says nothing about whether it runs or is healthy.
const LOAD_ALERTS =
  /^(cpu|memory|temperature|disk-?temperature|disk-?(read|write)|network-?(in|out)|message-age|snapshot-age|custom-sensor|docker-container-memory-limit)$/i;

const STORAGE_ALERTS =
  /disk|storage|zfs|raid|smart|usage|forecast|backup|snapshot|dataset|pool|ceph|parity/i;
const FULLNESS_ALERTS = /^(usage|disk|disk-usage|forecast|disk-forecast)$/i;
const DISK_FAULT_ALERTS = /^disk-(health|wearout)$/;
const STRAIN_ALERTS = /^(queue|quarantine)-/i;

/** Stopped without an error, which is how a container somebody stopped looks. */
const isCleanStop = (alert: Alert): boolean =>
  alert.type === 'docker-container-state' &&
  alert.level !== 'critical' &&
  /^exited \(0\)/i.test(clean(alert.metadata?.status as string | undefined));

const harmOfAlert = (alert: Alert): Harm => {
  const type = alert.type.replace(/^requested-/, '');
  if (LOAD_ALERTS.test(type) || STRAIN_ALERTS.test(type) || isCleanStop(alert)) return STRAINED;
  if (FULLNESS_ALERTS.test(type)) return FILLING;
  return STORAGE_ALERTS.test(type) ? AT_RISK : BROKEN;
};

const HARM_OF_FINDING: Record<string, Harm> = {
  reliability: BROKEN,
  capacity: FILLING,
  backup: AT_RISK,
};

const LEFT_STOPPED_MS = 24 * 60 * 60 * 1000;

/**
 * Stopped cleanly and left that way for a day. A service that went down with
 * its host looks the same at first, so until then it is among what needs you.
 */
const isLeftStopped = (alert: Alert, resource: Resource | undefined, nowMs: number): boolean => {
  if (!isCleanStop(alert)) return false;
  // Docker counts in days from the second day on.
  if (/\b(day|week|month|year)s? ago$/i.test(clean(alert.metadata?.status as string))) return true;
  const since = epoch(resource?.docker?.finishedAt) ?? epoch(alert.startTime);
  return since !== undefined && nowMs - since > LEFT_STOPPED_MS;
};

/** A newer image is a job for a quiet evening, though an alert announces it. */
const isWaitingUpdate = (alert: Alert): boolean =>
  alert.type === 'docker-container-update' && alert.level !== 'critical';

/** Patrol's checks that an alert of this type already speaks for. */
const checksOfAlert = (alertType: string): readonly string[] => {
  // An alert somebody asked Patrol for speaks for the same check as Pulse's own.
  const type = alertType.replace(/^requested-/, '');
  // What an app does says nothing about whether the machine under it runs.
  if (LOAD_ALERTS.test(type) || alertType === 'requested-app') return [];
  if (/^(disk|disk-forecast|usage|forecast)$/.test(type)) return ['disk'];
  if (type === 'backup-age') return ['backup'];
  if (type === 'docker-container-update') return ['image'];
  return ['running', 'health'];
};

/** Better already, going by a reading recent enough to trust. */
const isEasing = (alert: Alert, nowMs: number): boolean => {
  const reading = getMetricAlertPresentation(alert, nowMs);
  return Boolean(reading && !reading.stale && reading.phase !== 'breaching');
};

const alertText = (alert: Alert, nowMs: number): string =>
  getMetricAlertPresentation(alert, nowMs)?.summary || clean(alert.summary) || clean(alert.message);

/**
 * A message without the name its row already starts with: "Container
 * \"web\" is restarting" beside "web" reads "Restarting". Left alone when the
 * name is not the message's subject.
 */
export const withoutSubject = (text: string, subject: string): string => {
  const name = subject.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const rest = text.replace(
    new RegExp(`^(?:[\\w-]+ ){0,2}(["']?)${name}\\1 (?:is |has )?`, 'i'),
    '',
  );
  return rest === text || rest.length < 3 ? text : rest.charAt(0).toUpperCase() + rest.slice(1);
};

/** "Tower (sdf)" already says it is on Tower. "pve10" does not say it is on pve1. */
const alreadyNames = (subject: string, where: string): boolean =>
  subject.startsWith(where) && !/^[.-]?\w/.test(subject.slice(where.length));

const resourceName = (resource: Resource): string =>
  clean(resource.displayName) || clean(resource.name) || resource.id;

/** Why Pulse cannot read a system, in plain words, or null when it can. */
const unreadText = (resource: Resource | undefined): string | null => {
  const failure = getMapCollectionError(resource);
  if (!failure) return null;
  const cause = clean(failure.error);
  return cause ? `Pulse can't read it: ${cause}` : "Pulse can't read it";
};

/**
 * Kubernetes still answers for a node it calls not ready, and after five minutes
 * that opens a warning. Until then, or while the node is cordoned and gets no
 * alert, it must not rank above the same node once the alert is open.
 */
const isNotReadyNode = (resource: Resource): boolean =>
  resource.type === 'k8s-node' && resource.kubernetes?.ready === false;

/** What a physical disk says is wrong with itself, in words. */
const diskFault = (resource: Resource): string | undefined => {
  if (resource.type !== 'physical_disk') return undefined;
  const faults = (resource.physicalDisk?.risk?.reasons ?? []).filter(
    (reason) => reason.severity === 'critical' || reason.severity === 'warning',
  );
  // One worn drive reports both, and only this one says it plainly.
  const plain = faults.find((reason) => reason.code === 'wearout_low') ?? faults[0];
  return clean(plain?.summary) || undefined;
};

const deviceName = (path: unknown): string =>
  typeof path === 'string' ? path.trim().replace(/^\/dev\//, '') : '';

const mountOf = (alert: Alert): string => clean(alert.metadata?.mountpoint as string | undefined);

const readingOfAlert = (type: string): SummaryReading | null => {
  const base = type
    .trim()
    .toLowerCase()
    .replace(/^requested-/, '');
  if (base === 'cpu' || base === 'memory' || base === 'disk' || base === 'temperature') return base;
  if (base === 'docker-container-memory-limit') return 'memory';
  if (base === 'disk-usage' || base === 'usage') return 'disk';
  return null;
};

/** A row shows one of a thing's disks. True unless the alert is about another. */
const isShownDisk = (resource: Resource, alert: Alert): boolean => {
  const mount = mountOf(alert);
  const disk = [...(resource.agent?.disks ?? []), ...(resource.proxmox?.disks ?? [])].find(
    (one) => mount && clean(one.mountpoint) === mount,
  );
  return !disk || disk.total === resource.disk?.total;
};

/**
 * A machine's own disks, as a machine reports them. An Unraid or TrueNAS disk
 * is part of an array or pool, which is listed as storage.
 */
const ownDisks = (host: MapHost, resource: Resource) => {
  if (host.platform === 'unraid' || host.platform === 'truenas') return [];
  const reported = normalizeDiskArray(resource.agent?.disks);
  if (reported) return reported;
  const { total, used } = resource.disk ?? {};
  if (!total || used === undefined) return [];
  return [{ mountpoint: '/', total, used, usage: resource.disk?.current ?? 0 }];
};

/** Marked because a check on it fails, which the check's own row explains. */
const hasFailingCheck = (resource: Resource | undefined): boolean =>
  resource !== undefined &&
  resource.type !== 'network-endpoint' &&
  resource.health?.reasons?.[0]?.code === 'availability_failed';

const noteFor = (
  tone: SummaryTone,
  listed: { text: string } | undefined,
  reasons: readonly string[] | undefined,
): string | undefined => {
  if (isSummaryProblem(tone)) return listed?.text ?? reasons?.[0] ?? 'Needs attention';
  if (tone === 'quiet') return 'No recent reading';
  return undefined;
};

/**
 * Ceph reports each pool, and Proxmox the storage that mounts it. The Storage
 * page shows the two as one, and so does this: by the pool's id, its storage.
 */
const mountedCephPools = (
  map: InfrastructureMapModel,
  byId: ReadonlyMap<string, Resource>,
): Map<string, Resource> => {
  const isCephsOwn = (resource: Resource): boolean =>
    resource.storage?.type === 'ceph' && resource.proxmox?.nodeName === 'cluster';
  const mounts = new Map<string, Resource>();
  for (const block of map.blocks) {
    const held = (block.kind === 'group' ? block.group.pools : block.host.pools)
      .flatMap((pool) => byId.get(pool.id) ?? [])
      .filter((resource) => isCephType(resource.storage?.type));
    for (const pool of held.filter(isCephsOwn)) {
      const mount = held.find(
        (other) =>
          !isCephsOwn(other) && (other.name === pool.name || other.storage?.pool === pool.name),
      );
      if (mount) mounts.set(pool.id, mount);
    }
  }
  return mounts;
};

export function buildSummaryModel(input: SummaryInput): SummaryModel {
  const { resources, map, nowMs } = input;
  const byId = new Map(resources.map((resource) => [resource.id, resource] as const));
  // Alert and Patrol names can predate a rename. Use the same current identity
  // for the backup verdict and its issue, even when a different alert leads.
  const backupGuests = new Map<string, string>();
  const seen = new Map<string, string>();
  for (const guest of resources) {
    if (
      guest.platformType !== 'proxmox-pve' ||
      (guest.type !== 'vm' && guest.type !== 'system-container')
    )
      continue;
    const name = resourceName(guest);
    const previous = seen.get(name);
    if (previous) backupGuests.set(previous, `${name} (${previous})`);
    else seen.set(name, guest.id);
    backupGuests.set(guest.id, previous ? `${name} (${guest.id})` : name);
  }
  const activeAlerts = Object.fromEntries(input.alerts.map((alert) => [alert.id, alert] as const));

  const mapHosts = map.blocks.flatMap((block) =>
    block.kind === 'group' ? block.group.hosts : [block.host],
  );
  const hostNames = new Map(mapHosts.map((host) => [host.id, host.name] as const));
  // Storage a whole cluster shares is on the cluster, by the name it goes by.
  const clusterOfPool = new Map(
    map.blocks.flatMap((block) =>
      block.kind === 'group'
        ? block.group.pools.map((pool) => [pool.id, block.group.name] as const)
        : [],
    ),
  );
  // Some alerts only report a hostname, which is not always what the host is
  // called here. A hostname two hosts share stands for neither.
  const nameByHostname = new Map<string, string>();
  for (const host of mapHosts) {
    const resource = byId.get(host.id);
    const hostname = resource && getPreferredResourceHostname(resource)?.toLowerCase();
    if (!hostname) continue;
    const known = nameByHostname.get(hostname);
    nameByHostname.set(hostname, known === undefined || known === host.name ? host.name : '');
  }
  const nameOfHost = (reported: string): string =>
    nameByHostname.get(reported.toLowerCase()) || reported;
  const mounts = mountedCephPools(map, byId);
  /** By the name its place has everywhere else on the page. A host is not on anything. */
  const placeOf = (owner: Resource | undefined, reported: string): string =>
    owner && hostNames.has(owner.id)
      ? ''
      : clusterOfPool.get(owner?.id ?? '') ||
        hostNames.get(owner?.parentId ?? '') ||
        nameOfHost(reported);
  /** A reported name can be out of date or match a different host's hostname. */
  const subjectName = (owner: Resource | undefined, reported: string): string =>
    owner ? (hostNames.get(owner.id) ?? reported) : nameOfHost(reported);

  const ownerName = (resource: Resource): string | undefined => {
    const parent = resource.parentId ? byId.get(resource.parentId) : undefined;
    return parent ? resourceName(parent) : clean(resource.parentName) || undefined;
  };
  const hrefFor = (resource: Resource | undefined): string | null => {
    if (!resource) return null;
    const parent = resource.parentId ? byId.get(resource.parentId) : undefined;
    return buildResourcePagePath({
      id: resource.id,
      resource: parent
        ? {
            ...resource,
            parentName: resource.parentName || parent.name,
            platformType: resource.platformType || parent.platformType,
            sources: resource.sources?.length ? resource.sources : parent.sources,
          }
        : resource,
    });
  };

  // ---- What needs you ----
  type Problem = Omit<SummaryNeed, 'id' | 'others'> & {
    /** Set where two entries for one thing can each raise the same alert. */
    kind?: string;
  };
  const problems = new Map<string, Problem[]>();
  const add = (thing: string, reported: Problem) => {
    const problem = { ...reported, text: plainWords(reported.text) };
    const known = problems.get(thing);
    if (known) known.push(problem);
    else problems.set(thing, [problem]);
  };

  // An alert names its resource by whichever id its source uses. One about a
  // ZFS pool or its device names the storage it belongs to first.
  const ownerById = new Map<string, Resource>();
  for (const resource of resources) {
    const owner = mounts.get(resource.id) ?? resource;
    for (const id of getUnifiedResourceAlertResourceIds(resource)) ownerById.set(id, owner);
  }
  const ownerOf = (id: string): Resource | undefined =>
    ownerById.get(id) ?? ownerById.get(id.split('/zfs-pool:')[0]);
  const machineOf = (alert: Alert): Resource | undefined =>
    resources.find(
      (resource) => getAlertsForUnifiedResource(resource, { [alert.id]: alert }, true).length > 0,
    );

  // What is already said about each thing, in the terms of Patrol's checks.
  const said = new Map<string, Set<string>>();
  const say = (thing: string | undefined, checks: readonly string[]) => {
    if (!thing) return;
    said.set(thing, new Set([...(said.get(thing) ?? []), ...checks]));
  };

  const isMount = new Set([...mounts.values()].map((resource) => resource.id));
  const explained = new Set<string>();
  // An alert about one disk of a machine names the disk, which Pulse does not
  // list. The machine is marked for it all the same.
  const machineOfNeed = new Map<string, string>();
  const updates: SummaryUpkeepThing[] = [];
  const leftStopped: SummaryUpkeepThing[] = [];
  /** Disks an alert says are failing. A sleeping disk stops saying so itself. */
  const failingDisks = new Set<string>();
  const alarms = new Map<string, NonNullable<SummaryGuest['alarms']>>();
  const raise = (thing: Resource | undefined, alert: Alert) => {
    const reading = readingOfAlert(alert.type);
    if (!thing || !reading) return;
    // The row shows one disk. An alert about another one is not about it.
    if (reading === 'disk' && !isShownDisk(thing, alert)) return;
    // Back to normal, and the alert only waits to be sure it stays there.
    if (getMetricAlertPresentation(alert, nowMs)?.phase === 'recovering') return;
    const known = alarms.get(thing.id) ?? {};
    if (known[reading] !== 'critical') {
      alarms.set(thing.id, { ...known, [reading]: alertTone(alert.level) });
    }
  };
  const isOn = (resource: Resource, machine: Resource): boolean => {
    for (let at = byId.get(resource.parentId ?? ''); at; at = byId.get(at.parentId ?? '')) {
      if (at.id === machine.id) return true;
    }
    return false;
  };
  for (const alert of input.alerts) {
    const owner = ownerOf(clean(alert.resourceId));
    if (owner) explained.add(owner.id);
    const machine = owner ? undefined : machineOf(alert);
    let disk: Resource | undefined;
    if (DISK_FAULT_ALERTS.test(alert.type)) {
      // An agent's disk alert names the device, a Proxmox one the disk's path.
      const device = deviceName(alert.metadata?.device ?? alert.metadata?.disk_path);
      disk =
        owner ??
        resources.find(
          (one) =>
            device &&
            machine &&
            deviceName(one.physicalDisk?.devPath) === device &&
            isOn(one, machine),
        );
      if (disk) {
        explained.add(disk.id);
        failingDisks.add(disk.id);
      }
    }
    say((owner ?? machine)?.id, checksOfAlert(alert.type));
    if (alert.acknowledged) continue;
    raise(owner ?? machine, alert);
    const reported =
      withoutAgentSuffix(clean(alert.resourceName)) || (owner ? resourceName(owner) : 'Pulse');
    const subject = subjectName(owner, reported);
    const where = placeOf(owner, clean(alert.nodeDisplayName) || clean(alert.node));
    const id = owner?.id ?? (clean(alert.resourceId) || alert.id);
    const line = {
      // A connection's address is not a place anyone would recognise.
      ...(where && !alreadyNames(subject, where) && !where.includes('://') ? { where } : {}),
      text: withoutSubject(alertText(alert, nowMs), reported) || 'Needs attention',
      // The machine's own page may not show its disks.
      href: hrefFor(disk) ?? hrefFor(owner ?? machine) ?? '/alerts',
    };
    if (isWaitingUpdate(alert)) {
      updates.push({ id, name: subject, ...line });
      continue;
    }
    if (isLeftStopped(alert, owner, nowMs)) {
      leftStopped.push({ id, name: subject, ...line, text: 'Stopped for more than a day' });
      continue;
    }
    if (machine) machineOfNeed.set(id, machine.id);
    add(id, {
      tone: alertTone(alert.level),
      harm: harmOfAlert(alert),
      subject,
      ...line,
      ...(isMount.has(id) ? { kind: alert.type } : {}),
      ...(isEasing(alert, nowMs) ? { easing: true } : {}),
      alerted: true,
      sinceMs: epoch(alert.startTime),
    });
  }

  let minorFindings = 0;
  for (const finding of input.findings) {
    if (finding.status !== 'active' || isAlertMirroredFinding(finding)) continue;
    const owner =
      mounts.get(finding.resourceId) ?? byId.get(finding.resourceId) ?? ownerOf(finding.resourceId);
    if (finding.severity !== 'critical' && finding.severity !== 'warning') {
      minorFindings += 1;
      continue;
    }
    if (owner) explained.add(owner.id);
    say(owner?.id ?? finding.resourceId, patrolChecksOfFinding(finding.category));
    const reported = clean(finding.resourceName) || (owner ? resourceName(owner) : 'Pulse');
    const subject = subjectName(owner, reported);
    const where = placeOf(owner, clean(finding.node));
    add(owner?.id ?? (clean(finding.resourceId) || finding.id), {
      tone: finding.severity,
      harm: HARM_OF_FINDING[finding.category] ?? STRAINED,
      subject,
      ...(where && !alreadyNames(subject, where) ? { where } : {}),
      text: withoutSubject(clean(finding.title), reported),
      source: 'Patrol',
      sinceMs: epoch(finding.detectedAt),
      href: PATROL_PATH,
    });
  }

  // Anything else the server marks, so the list can never say "all fine" over
  // a red row further down. A mark that only repeats a problem already listed,
  // on the thing it is part of or on one of its parts, gets no second line
  // unless it is worse. A busy machine explains nothing about its parts, and
  // nothing but the disk itself says which disk is failing. A Swarm task is its
  // service's problem, and a failing check is listed as the check.
  const marked = resources.flatMap((source) => {
    const resource = mounts.get(source.id) ?? source;
    if (resource.type === 'docker-task' || explained.has(resource.id)) return [];
    const mark = toneOf(resolveMapHealth(source, Boolean(map.liveSamplesExpired)));
    const tone = mark === 'critical' && isNotReadyNode(source) ? 'warning' : mark;
    if (tone !== 'critical' && tone !== 'warning') return [];
    const codes = (source.health?.reasons ?? []).map((reason) => reason.code);
    if (codes.some((code) => code.endsWith('_alert'))) return [];
    if (hasFailingCheck(resource)) return [];
    return [{ resource, source, tone }];
  });
  // What has a line of its own, and what only owns something that has one. The
  // second says nothing about the owner's other parts, so it never hides them.
  const listed = new Map<string, number>();
  const ownsListed = new Map<string, number>();
  const explainsParts = new Map<string, number>();
  const cover = (where: Map<string, number>, id: string | undefined, tone: ProblemTone) => {
    if (id) where.set(id, Math.min(where.get(id) ?? Infinity, TONE_RANK[tone]));
  };
  for (const [thing, list] of problems) {
    for (const { tone, harm } of list) {
      cover(listed, thing, tone);
      if (harm !== STRAINED) cover(explainsParts, thing, tone);
      cover(ownsListed, byId.get(thing)?.parentId, tone);
    }
  }
  const covered = (resource: Resource, tone: SummaryTone): boolean =>
    Math.min(
      listed.get(resource.id) ?? Infinity,
      ownsListed.get(resource.id) ?? Infinity,
      (diskFault(resource) ? undefined : explainsParts.get(resource.parentId ?? '')) ?? Infinity,
    ) <= TONE_RANK[tone];
  // An owner marked "degraded" and nothing more names its marked parts. Only a
  // disk that says what is wrong with it then still gets a line of its own.
  const markedParts = new Map<string, Resource[]>();
  for (const { resource } of marked) {
    const owner = resource.parentId;
    if (owner) markedParts.set(owner, [...(markedParts.get(owner) ?? []), resource]);
  }
  const degradedText = (resource: Resource): string | undefined => {
    const own = describeDegraded(resource);
    if (own) return own;
    const names = [...(markedParts.get(resource.id) ?? [])]
      .sort((a, b) => resourceName(a).localeCompare(resourceName(b), undefined, { numeric: true }))
      .map((part) => {
        const why = isPlainlyDegraded(part) ? describeDegraded(part) : undefined;
        return why ? `${resourceName(part)} (${why})` : resourceName(part);
      });
    return names.length > 0 ? `Needs attention: ${namePatrolThings(names, 2)}` : undefined;
  };
  /** The server's words for a mark, or what the resource itself reports when those say nothing. */
  const attentionWords = (
    resource: Resource | undefined,
    reasons: readonly string[] | undefined,
  ): readonly string[] | undefined => {
    if (!resource || !isPlainlyDegraded(resource) || reasons?.[0] !== DEGRADED_STATUS) {
      return reasons;
    }
    const text = degradedText(resource);
    return text ? [text] : reasons;
  };
  // Owners before their parts, so a part finds its owner already listed.
  const isPart = (resource: Resource) => Number(Boolean(resource.parentId));
  marked.sort((a, b) => isPart(a.resource) - isPart(b.resource));
  for (const { resource, source, tone } of marked) {
    say(resource.id, ['running', 'health', 'disk']);
    if (covered(resource, tone)) continue;
    const where = placeOf(resource, ownerName(resource) ?? '');
    add(resource.id, {
      tone,
      harm: isStorage(resource) ? AT_RISK : BROKEN,
      source: 'Health check',
      subject: resourceName(resource),
      ...(where ? { where } : {}),
      text: withoutSubject(
        unreadText(resource) ??
          diskFault(resource) ??
          attentionWords(source, describeResourceAttention(source))?.[0] ??
          'Needs attention',
        resourceName(resource),
      ),
      href: hrefFor(resource) ?? '/alerts',
    });
    cover(listed, resource.id, tone);
    cover(explainsParts, resource.id, tone);
  }

  // ---- What Patrol's checks add ----
  // A stopped host stops what is on it, and a failing disk marks its pool.
  const parts = new Map<string, string[]>();
  for (const { id, parentId } of resources) {
    if (parentId) parts.set(parentId, [...(parts.get(parentId) ?? []), id]);
  }
  const alreadySaid = (thing: string, check: string): boolean => {
    if (said.get(thing)?.has(check)) return true;
    if (check !== 'running' && check !== 'health') return false;
    if (said.get(byId.get(thing)?.parentId ?? '')?.has(check)) return true;
    return (
      check === 'health' && (parts.get(thing) ?? []).some((part) => said.get(part)?.has(check))
    );
  };
  const upkeep: SummaryUpkeep[] = [];
  let backupReview: SummaryUpkeep | undefined;
  const roundsOnce = input.rounds && {
    ...input.rounds,
    resources: (input.rounds.resources ?? []).filter((round) => !mounts.has(round.resource_id)),
  };
  for (const group of groupPatrolRoundIssues(roundsOnce, alreadySaid)) {
    const things = group.issues.map(({ resourceId, name: reported, check }): SummaryUpkeepThing => {
      const resource = byId.get(resourceId);
      const name =
        backupGuests.get(resourceId) ??
        (!resource && group.id === 'backup'
          ? `${resourceId} (last reported as ${reported})`
          : reported);
      const where = resource && placeOf(resource, ownerName(resource) ?? '');
      return {
        id: resourceId,
        name,
        ...(where && !alreadyNames(name, where) ? { where } : {}),
        text: check.summary.replace(/\.$/, ''),
        href: hrefFor(resource),
      };
    });
    if (!group.pressing && group.id === 'backup') {
      backupReview = {
        id: group.id,
        text: `Review backups for ${plural(things.length, 'system', 'systems')}`,
        things,
      };
      continue;
    }
    if (!group.pressing) {
      upkeep.push({ id: group.id, text: group.title, things });
      continue;
    }
    // Broken, though nothing raised an alert about it.
    for (const { id, name, where, text, href } of things) {
      add(id, {
        tone: 'warning',
        source: 'Patrol',
        harm: group.id === 'disk' ? FILLING : group.id === 'backup' ? AT_RISK : BROKEN,
        subject: name,
        ...(where ? { where } : {}),
        text: withoutSubject(text.replace(/^It /, `${name} `), name),
        href: href ?? PATROL_PATH,
      });
    }
  }

  const byName = (a: { name: string }, b: { name: string }): number =>
    a.name.localeCompare(b.name, undefined, { numeric: true });
  if (leftStopped.length > 0) {
    upkeep.push({
      id: 'left_stopped',
      text: `${leftStopped.length} containers have been stopped for more than a day`,
      things: leftStopped.sort(byName),
    });
  }
  if (updates.length > 0) {
    upkeep.push({
      id: 'image_update',
      text: `${updates.length} containers have a newer image waiting`,
      things: updates.sort(byName),
    });
  }

  // What is still wrong comes before what is getting better by itself, and what
  // costs most before what is newest.
  const byUrgency = (a: Problem, b: Problem): number =>
    TONE_RANK[a.tone] - TONE_RANK[b.tone] ||
    Number(a.easing ?? false) - Number(b.easing ?? false) ||
    a.harm - b.harm ||
    (b.sinceMs ?? 0) - (a.sinceMs ?? 0);
  const lastSeen = (id: string) => {
    const resource = byId.get(id);
    if (resource?.status !== 'offline' || isNotReadyNode(resource)) return undefined;
    const seen = parseStandaloneTimestampMs(resource.lastSeen);
    return seen && seen <= nowMs ? seen : undefined;
  };
  const needs: SummaryNeed[] = [...problems].map(([id, list]) => {
    const [{ kind, ...first }, ...rest] = list.sort(byUrgency);
    const more = rest.filter((problem) => !kind || problem.kind !== kind);
    return {
      id,
      ...first,
      subject: backupGuests.get(id) ?? first.subject,
      lastSeenMs: lastSeen(id),
      ...(list.some((problem) => problem.alerted) ? { alerted: true } : {}),
      others: [...new Set(more.map((problem) => problem.text))].filter(
        (text) => text !== first.text,
      ),
    };
  });
  if (input.pendingActions > 0) {
    needs.push({
      id: 'actions',
      tone: 'warning',
      harm: STRAINED,
      subject: 'Actions',
      text: `${plural(input.pendingActions, 'action is', 'actions are')} waiting for your decision`,
      others: [],
      href: ACTIONS_PATH,
    });
  }
  needs.sort(
    (a, b) => byUrgency(a, b) || a.subject.localeCompare(b.subject) || a.id.localeCompare(b.id),
  );
  // Worst first, so a machine takes its worst part's line unless it has its own.
  const needById = new Map<string, SummaryNeed>();
  for (const need of [...needs].reverse()) {
    const machine = machineOfNeed.get(need.id);
    if (machine) needById.set(machine, need);
  }
  for (const need of needs) needById.set(need.id, need);
  // Patrol can know of a problem the health verdict does not. A thing never
  // looks better in its own row than in the list above it.
  const resting = leftStopped.map((thing) => thing.id).filter((id) => !needById.has(id));
  const restful = new Set(resting);
  const toneOfThing = (id: string, health: MapHealth): SummaryTone => {
    const tone = restful.has(id) ? 'off' : toneOf(health);
    const listed = needById.get(id)?.tone;
    return listed && TONE_RANK[listed] < TONE_RANK[tone] ? listed : tone;
  };

  // ---- Hosts, and what runs on them ----
  // The Map marks a host by its worst disk. One that went silent still has to
  // say so here, or its last readings pass for live ones.
  const hostHealth = (host: MapHost): MapHealth => {
    const resource = byId.get(host.id);
    const own = resource && resolveMapHealth(resource, Boolean(map.liveSamplesExpired));
    return own && toneOf(own) === 'quiet' ? own : host.health;
  };
  const isOff = (id: string, tone: SummaryTone): boolean => {
    const status = byId.get(id)?.status;
    return tone === 'off' || status === 'offline' || status === 'stopped';
  };
  // Something that is not running has no load, and "0%" would read as one.
  const readings = (id: string, off: boolean, item: { cpu?: number; memory?: number }) =>
    off
      ? { off }
      : {
          off,
          cpu: item.cpu,
          memory: item.memory,
          disk: byId.get(id)?.disk?.current,
          alarms: alarms.get(id),
        };
  const toGuest = (item: MapItem): SummaryGuest => {
    const tone = toneOfThing(item.id, item.health);
    return {
      id: item.id,
      name: item.name,
      tone,
      // The check has its own row, so its guest only says which kind of trouble.
      note:
        hasFailingCheck(byId.get(item.id)) && !needById.has(item.id)
          ? 'Its check is failing'
          : noteFor(
              tone,
              needById.get(item.id) ?? updates.find((update) => update.id === item.id),
              attentionWords(byId.get(item.id), item.attentionReasons),
            ),
      ...readings(item.id, isOff(item.id, tone), item),
      ...(item.app?.icon ? { icon: item.app.icon } : {}),
      href: hrefFor(byId.get(item.id)),
    };
  };
  const itemsOf = (host: MapHost): MapItem[] => host.sections.flatMap((section) => section.items);
  // A guest that runs Docker is one machine. The Map draws it once, and so does
  // this: its containers join the host the guest is on.
  const placed = new Set(mapHosts.flatMap(itemsOf).map((item) => item.id));
  const dockerIn = new Map<string, MapHost>();
  for (const host of mapHosts) {
    if (host.insideGuestId && placed.has(host.insideGuestId)) {
      dockerIn.set(host.insideGuestId, host);
    }
  }
  const withDocker = (guest: SummaryGuest): SummaryGuest[] => {
    const docker = dockerIn.get(guest.id);
    if (!docker) return [guest];
    const tone = toneOfThing(docker.id, docker.health);
    const containers = itemsOf(docker).map((item) => ({ ...toGuest(item), where: guest.name }));
    // Docker marked only for one of its containers says so in that one's row.
    const own = needById.has(docker.id) || !containers.some((one) => isSummaryProblem(one.tone));
    return own && isSummaryProblem(tone) && TONE_RANK[tone] < TONE_RANK[guest.tone]
      ? [
          { ...guest, tone, note: noteFor(tone, needById.get(docker.id), docker.attentionReasons) },
          ...containers,
        ]
      : [guest, ...containers];
  };
  const toHost = (host: MapHost, platform: string): SummaryHost => {
    const tone = toneOfThing(host.id, hostHealth(host));
    const hostOff = isOff(host.id, tone);
    // What needs you first, then what runs, by name. A guest's containers stay
    // with it.
    const troubled = (row: SummaryGuest[]) => row.some((one) => isSummaryProblem(one.tone));
    const guests = itemsOf(host)
      .map((item) => withDocker(toGuest(item)))
      .sort(
        (a, b) =>
          Number(troubled(b)) - Number(troubled(a)) ||
          Number(a[0].off) - Number(b[0].off) ||
          a[0].name.localeCompare(b[0].name, undefined, { numeric: true }),
      )
      .flat();
    const off = guests.filter((guest) => guest.off).length;
    const inside = guests.filter((guest) => guest.where).length;
    const [one, many] =
      host.platform === 'docker'
        ? ['container', 'containers']
        : host.platform === 'kubernetes'
          ? ['pod', 'pods']
          : host.platform === 'truenas' || host.platform === 'unraid' || host.platform === 'machine'
            ? ['app or VM', 'apps and VMs']
            : ['guest', 'guests'];
    return {
      id: host.id,
      name: host.name,
      tone,
      // A host marked only for something on it says so in that thing's own row.
      note:
        !needById.has(host.id) && guests.some((guest) => isSummaryProblem(guest.tone))
          ? undefined
          : noteFor(
              tone,
              needById.get(host.id),
              attentionWords(byId.get(host.id), host.attentionReasons),
            ),
      ...readings(host.id, hostOff, host),
      platform,
      kind: host.platform,
      lastSeenMs: lastSeen(host.id),
      temperatureC: hostOff ? undefined : host.temperatureC,
      href: hrefFor(byId.get(host.id)),
      guests,
      contents: guests.length
        ? `${plural(guests.length - inside, one, many)}${
            inside ? ` and ${plural(inside, 'container', 'containers')}` : ''
          }${off ? `, ${off.toLocaleString()} off` : ''}`
        : '',
      troubled: guests.filter((guest) => isSummaryProblem(guest.tone)).length,
    };
  };

  const byPlatform = new Map<MapPlatform, MapHost[]>();
  const pools: SummaryPool[] = [];
  const checks = { total: 0, answering: 0 };
  const addPool = (pool: MapPool, where: string | undefined) => {
    if (mounts.has(pool.id)) return;
    const resource = byId.get(pool.id);
    const alerts = resource ? getAlertsForUnifiedResource(resource, activeAlerts, true) : [];
    const forecast = alerts.find((alert) => getStorageAlertForecastDaysToFull(alert) !== null);
    const full = alerts.find(
      (alert) => !alert.acknowledged && FULLNESS_ALERTS.test(alert.type.replace(/^requested-/, '')),
    );
    const tone = toneOfThing(pool.id, pool.health);
    const fault = pool.rebuildInProgress
      ? 'Rebuilding'
      : pool.zfsState
        ? pool.zfsState.charAt(0) + pool.zfsState.slice(1).toLowerCase()
        : pool.zfsErrorCount
          ? plural(pool.zfsErrorCount, 'error', 'errors')
          : undefined;
    pools.push({
      id: pool.id,
      name: pool.name,
      ...(where ? { where } : {}),
      tone,
      usedPercent: pool.usedPercent,
      ...(full ? { alarm: alertTone(full.level) } : {}),
      note:
        fault ??
        (forecast ? describeStorageAlertHeadline(forecast) : undefined) ??
        noteFor(tone, needById.get(pool.id), pool.attentionReasons),
      href: hrefFor(resource),
    });
  };
  /** By size and by how much of it is used: two disks are often the same size. */
  const isSameDisk = (pool: MapPool, total: number, used: number): boolean =>
    pool.totalBytes !== undefined &&
    pool.usedBytes !== undefined &&
    Math.abs(pool.totalBytes - total) < total / 100 &&
    Math.abs(pool.usedBytes - used) < total / 100;
  const addOwnDisks = (host: MapHost, listedPools: readonly MapPool[]) => {
    const resource = byId.get(host.id);
    const tone = toneOfThing(host.id, hostHealth(host));
    if (!resource || tone === 'quiet' || isOff(host.id, tone)) return;
    const alerts = getAlertsForUnifiedResource(resource, activeAlerts, true).filter(
      (alert) => !alert.acknowledged && readingOfAlert(alert.type) === 'disk',
    );
    for (const { mountpoint, total, used, usage } of ownDisks(host, resource)) {
      const mount = clean(mountpoint);
      // The figure the tables show and the alerts fire on.
      const percent = getFilesystemByteUsagePercent({ total, used, usage });
      if (!mount || percent === null) continue;
      // The same disk can also be storage, which already has a row.
      if (listedPools.some((pool) => isSameDisk(pool, total, used))) continue;
      const full = alerts.find((alert) => mountOf(alert) === mount);
      const alarm = full && alertTone(full.level);
      pools.push({
        id: `${host.id}:${mount}`,
        name: mount === '/' ? 'Root disk' : mount,
        where: host.name,
        tone: alarm ?? 'ok',
        usedPercent: Math.min(100, percent),
        ...(full ? { alarm, note: alertText(full, nowMs) } : {}),
        href: hrefFor(resource),
      });
    }
  };
  for (const block of map.blocks) {
    const shared = block.kind === 'group' ? block.group.pools : [];
    if (block.kind === 'group') {
      for (const pool of shared) addPool(pool, block.group.name);
    }
    for (const host of block.kind === 'group' ? block.group.hosts : [block.host]) {
      for (const pool of host.pools) addPool(pool, host.isResource ? host.name : undefined);
      if (host.platform === 'checks') {
        for (const item of itemsOf(host)) {
          const tone = toneOfThing(item.id, item.health);
          if (tone === 'off') continue;
          checks.total += 1;
          if (tone === 'ok') checks.answering += 1;
        }
        continue;
      }
      if (!host.isResource || dockerIn.get(host.insideGuestId ?? '') === host) continue;
      byPlatform.set(host.platform, [...(byPlatform.get(host.platform) ?? []), host]);
      addOwnDisks(host, [...host.pools, ...shared]);
    }
  }
  pools.sort(
    (a, b) => (b.usedPercent ?? -1) - (a.usedPercent ?? -1) || a.name.localeCompare(b.name),
  );

  const hosts = GROUPS.flatMap(([id, label]) =>
    (byPlatform.get(id) ?? [])
      .map((host) => toHost(host, label))
      .sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true })),
  );

  // Only systems Pulse reads directly. A guest whose host is unreadable is
  // that same fault, not another one.
  const unread = hosts.flatMap((host): SummaryUnread[] => {
    const text = unreadText(byId.get(host.id));
    const silent = host.off && isSummaryProblem(host.tone);
    if (!text && !silent && host.tone !== 'quiet') return [];
    return [
      {
        id: host.id,
        name: host.name,
        text: text ?? (silent ? 'Not reporting' : 'No recent reading'),
        listed: needs.some((need) => need.id === host.id),
        href: host.href,
      },
    ];
  });

  const disks = { read: 0, healthy: 0, unread: 0 };
  for (const disk of resources) {
    if (disk.type !== 'physical_disk') continue;
    const tone = toneOf(resolveMapHealth(disk, Boolean(map.liveSamplesExpired)));
    const reported = clean(disk.physicalDisk?.health).toUpperCase();
    if (isSummaryProblem(tone) || failingDisks.has(disk.id)) disks.read += 1;
    else if (tone !== 'ok' || !reported || reported === 'UNKNOWN') disks.unread += 1;
    else {
      disks.read += 1;
      disks.healthy += 1;
    }
  }

  // With one host, "on" that host is the same words on every line.
  const onlyHost = hosts.length === 1 ? hosts[0].name : undefined;
  const withoutOnlyHost = <T extends { where?: string }>(row: T): T =>
    row.where === onlyHost ? { ...row, where: undefined } : row;

  const { rounds } = input;
  return {
    backupGuests,
    needs: needs.map(withoutOnlyHost),
    backupReview: backupReview && {
      ...backupReview,
      things: backupReview.things.map(withoutOnlyHost),
    },
    upkeep: upkeep.map((job) => ({ ...job, things: job.things.map(withoutOnlyHost) })),
    resting,
    ...(rounds?.enabled && rounds.completed_at && rounds.total > 0
      ? { patrol: { checked: rounds.total, atMs: epoch(rounds.completed_at) } }
      : {}),
    acknowledgedAlerts: input.alerts.filter((alert) => alert.acknowledged).length,
    minorFindings,
    hosts,
    guestCount: hosts.reduce((sum, host) => sum + host.guests.length, 0),
    pools: pools.map(withoutOnlyHost),
    disks,
    checks,
    unread,
    latestSampleAtMs: map.latestSampleAtMs,
    samplesExpired: Boolean(map.liveSamplesExpired),
  };
}

export const EMPTY_SUMMARY: SummaryModel = {
  backupGuests: new Map(),
  needs: [],
  upkeep: [],
  resting: [],
  acknowledgedAlerts: 0,
  minorFindings: 0,
  hosts: [],
  guestCount: 0,
  pools: [],
  disks: { read: 0, healthy: 0, unread: 0 },
  checks: { total: 0, answering: 0 },
  unread: [],
  samplesExpired: false,
};

/** The one sentence at the top of the page. */
export function summaryHeadline(
  model: SummaryModel,
  alerts: ActiveAlertsHydrationStatus = 'ready',
  backupNotice?: string,
): string {
  if (model.samplesExpired) return 'These readings are out of date';
  // Without the alerts, an all-clear or a count would only be a guess.
  if (alerts === 'pending') return 'Reading your alerts...';
  if (model.needs.length === 0) {
    if (alerts === 'unavailable') return 'Pulse could not read your alerts';
    if (model.backupReview) return 'Backups need attention';
    if (backupNotice) return backupNotice;
    const nothing = model.upkeep.length > 0 ? 'Nothing urgent needs you' : 'Nothing needs you';
    return model.unread.length > 0 ? `${nothing} in what Pulse can read` : nothing;
  }
  const critical = model.needs.filter((need) => need.tone === 'critical').length;
  const warnings = model.needs.length - critical;
  return [
    critical && plural(critical, 'critical issue', 'critical issues'),
    warnings && plural(warnings, 'warning', 'warnings'),
  ]
    .filter(Boolean)
    .join(' and ');
}

/** Where alerts go, in a few words, or null while Pulse has not said. */
export function describeAlertDelivery(
  health: NotificationHealth | null,
  phonePushes: PhonePushes,
  paused: AlertDestinationsDeliveryPausedReason | null = null,
): { text: string; tone: SummaryTone } | null {
  // Nothing is sent while delivery is off, whatever is set up to receive it.
  if (paused === 'detection_off') return { text: 'Alerts are switched off', tone: 'warning' };
  if (paused) return { text: 'Notifications are paused', tone: 'warning' };
  if (!health) return null;
  if (health.queue.status === 'degraded') {
    return { text: 'Some are failing to send', tone: 'warning' };
  }
  const destinations = health.destinations;
  if (!destinations?.available) return null;
  if (destinations.enabledCount === 0) {
    if (phonePushes === 'unknown') return null;
    // Pulse is never told whether a phone is paired, so it can't promise one.
    return phonePushes === 'on'
      ? { text: 'Sent to paired phones only', tone: 'quiet' }
      : { text: 'Not sent anywhere', tone: 'warning' };
  }
  return {
    text: `Sent to ${plural(destinations.enabledCount, 'destination', 'destinations')}`,
    tone: 'ok',
  };
}
