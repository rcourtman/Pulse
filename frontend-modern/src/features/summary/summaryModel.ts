import type { NotificationHealth } from '@/api/notifications';
import type { PatrolRounds } from '@/api/patrol';
import type { PhonePushes } from '@/features/alerts/useNotificationDeliveryHealth';
import { getMetricAlertPresentation } from '@/features/alerts/metricAlertPresentation';
import {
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
  isPressingPatrolCheck,
} from '@/features/patrol/patrolRoundsPresentation';
import { buildResourcePagePath } from '@/features/platformNavigation/resourcePagePath';
import {
  describeStorageAlertHeadline,
  getStorageAlertForecastDaysToFull,
} from '@/features/storageBackups/storageRowAlertPresentation';
import { ACTIONS_PATH, AVAILABILITY_PATH, PATROL_PATH } from '@/routing/resourceLinks';
import type { UnifiedFinding } from '@/stores/aiIntelligence';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { getAlertsForUnifiedResource, getUnifiedResourceAlertResourceIds } from '@/utils/alerts';
import { isAlertMirroredFinding } from '@/utils/findingAlertIdentity';

// Summary answers "Is everything OK? If not, what needs me?" from what the app
// already holds. It judges nothing itself: health is the server's verdict as
// the Map reads it, alerts are worded as the Alerts page words them, and
// backups are rated by the same assessment the Backups page shows. Patrol's
// everyday checks add what none of those say: upkeep, which can wait.

export type SummaryTone = 'critical' | 'warning' | 'quiet' | 'off' | 'ok';

/** One thing with something wrong, however many problems it has. */
export interface SummaryNeed {
  id: string;
  tone: 'critical' | 'warning';
  subject: string;
  /** The machine or cluster the subject is on, when it is not one itself. */
  where?: string;
  /** Its worst problem, in words. */
  text: string;
  /** The rest of its problems, worst first. */
  others: string[];
  sinceMs?: number;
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
  href: string | null;
}

export interface SummaryHost extends SummaryGuest {
  temperatureC?: number;
  guests: SummaryGuest[];
  /** "9 guests, 1 off", or empty when nothing runs on it. */
  contents: string;
}

export interface SummaryGroup {
  id: MapPlatform;
  label: string;
  hosts: SummaryHost[];
}

export interface SummaryPool {
  id: string;
  name: string;
  where?: string;
  tone: SummaryTone;
  usedPercent?: number;
  /** When it fills, or what is wrong with it. */
  note?: string;
  href: string | null;
}

export interface SummaryCheck {
  id: string;
  name: string;
  tone: SummaryTone;
  latencyMs?: number;
  note?: string;
  href: string;
}

interface SummaryUnread {
  id: string;
  name: string;
  text: string;
  href: string | null;
}

export interface SummaryModel {
  needs: SummaryNeed[];
  /** Nothing here is broken. It never raises the alarm and never sends one. */
  upkeep: SummaryUpkeep[];
  /** Set once Patrol has looked at everything. */
  patrol?: { checked: number; atMs?: number };
  acknowledgedAlerts: number;
  minorFindings: number;
  groups: SummaryGroup[];
  hostCount: number;
  guestCount: number;
  /** Fullest first, with anything unhealthy ahead of that. */
  pools: SummaryPool[];
  /** How many of those, from the first, have something to say. */
  poolsMarked: number;
  checks: SummaryCheck[];
  checksDown: number;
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
  ['backup', 'Backup servers'],
  ['mail', 'Mail gateways'],
  ['machine', 'Machines'],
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

const plural = (count: number, one: string, many: string): string =>
  `${count.toLocaleString()} ${count === 1 ? one : many}`;

const epoch = (value: string | undefined): number | undefined => {
  const parsed = value ? Date.parse(value) : Number.NaN;
  return Number.isFinite(parsed) && parsed > 0 ? parsed : undefined;
};

const alertTone = (level: string): 'critical' | 'warning' =>
  level === 'critical' ? 'critical' : 'warning';

// How busy something is says nothing about whether it runs or is healthy.
const LOAD_ALERTS =
  /^(cpu|memory|temperature|disk-?temperature|disk-?(read|write)|network-?(in|out)|message-age|snapshot-age|custom-sensor|docker-container-memory-limit)$/i;

/** A newer image is a job for a quiet evening, though an alert announces it. */
const isWaitingUpdate = (alert: Alert): boolean =>
  alert.type === 'docker-container-update' && alert.level !== 'critical';

/** Patrol's checks that an alert of this type already speaks for. */
const checksOfAlert = (type: string): readonly string[] => {
  if (LOAD_ALERTS.test(type)) return [];
  if (/^(disk|usage|forecast)$/.test(type)) return ['disk'];
  if (type === 'backup-age') return ['backup'];
  if (type === 'docker-container-update') return ['image'];
  return ['running', 'health'];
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

export function buildSummaryModel(input: SummaryInput): SummaryModel {
  const { resources, map, nowMs } = input;
  const byId = new Map(resources.map((resource) => [resource.id, resource] as const));
  const activeAlerts = Object.fromEntries(input.alerts.map((alert) => [alert.id, alert] as const));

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
  type Problem = Omit<SummaryNeed, 'id' | 'others'>;
  const problems = new Map<string, Problem[]>();
  const add = (thing: string, problem: Problem) => {
    const known = problems.get(thing);
    if (known) known.push(problem);
    else problems.set(thing, [problem]);
  };

  // An alert names its resource by whichever id its source uses. One about a
  // ZFS pool or its device names the storage it belongs to first.
  const ownerById = new Map<string, Resource>();
  for (const resource of resources) {
    for (const id of getUnifiedResourceAlertResourceIds(resource)) ownerById.set(id, resource);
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

  const explained = new Set<string>();
  const updates: SummaryUpkeepThing[] = [];
  for (const alert of input.alerts) {
    const owner = ownerOf(clean(alert.resourceId));
    if (owner) explained.add(owner.id);
    say((owner ?? machineOf(alert))?.id, checksOfAlert(alert.type));
    if (alert.acknowledged) continue;
    const subject = clean(alert.resourceName) || (owner ? resourceName(owner) : 'Pulse');
    const where = clean(alert.nodeDisplayName) || clean(alert.node);
    const id = owner?.id ?? (clean(alert.resourceId) || alert.id);
    const line = {
      // A connection's address is not a place anyone would recognise.
      ...(where && !alreadyNames(subject, where) && !where.includes('://') ? { where } : {}),
      text: withoutSubject(alertText(alert, nowMs), subject),
      href: hrefFor(owner ?? machineOf(alert)) ?? '/alerts',
    };
    if (isWaitingUpdate(alert)) {
      updates.push({ id, name: subject, ...line });
      continue;
    }
    add(id, {
      tone: alertTone(alert.level),
      subject,
      ...line,
      sinceMs: epoch(alert.startTime),
    });
  }

  let minorFindings = 0;
  for (const finding of input.findings) {
    if (finding.status !== 'active' || isAlertMirroredFinding(finding)) continue;
    const owner = byId.get(finding.resourceId) ?? ownerOf(finding.resourceId);
    if (finding.severity !== 'critical' && finding.severity !== 'warning') {
      minorFindings += 1;
      continue;
    }
    if (owner) explained.add(owner.id);
    say(owner?.id ?? finding.resourceId, patrolChecksOfFinding(finding.category));
    const subject = clean(finding.resourceName) || (owner ? resourceName(owner) : 'Pulse');
    const where = clean(finding.node);
    add(owner?.id ?? (clean(finding.resourceId) || finding.id), {
      tone: finding.severity,
      subject,
      ...(where && !alreadyNames(subject, where) ? { where } : {}),
      text: withoutSubject(clean(finding.title), subject),
      sinceMs: epoch(finding.detectedAt),
      href: PATROL_PATH,
    });
  }

  // Anything else the server marks, so the list can never say "all fine" over
  // a red row further down. A mark that only repeats a problem already listed,
  // on the thing it is part of or on one of its parts, gets no second line
  // unless it is worse. A Swarm task is its service's problem, and a failing
  // check is listed as the check.
  const marked = resources.flatMap((resource) => {
    if (resource.type === 'docker-task' || explained.has(resource.id)) return [];
    const tone = toneOf(resolveMapHealth(resource, Boolean(map.liveSamplesExpired)));
    if (tone !== 'critical' && tone !== 'warning') return [];
    const codes = (resource.health?.reasons ?? []).map((reason) => reason.code);
    if (codes.some((code) => code.endsWith('_alert'))) return [];
    if (hasFailingCheck(resource)) return [];
    return [{ resource, tone }];
  });
  // What has a line of its own, and what only owns something that has one. The
  // second says nothing about the owner's other parts, so it never hides them.
  const listed = new Map<string, number>();
  const ownsListed = new Map<string, number>();
  const cover = (
    where: Map<string, number>,
    id: string | undefined,
    tone: 'critical' | 'warning',
  ) => {
    if (id) where.set(id, Math.min(where.get(id) ?? Infinity, TONE_RANK[tone]));
  };
  for (const [thing, list] of problems) {
    for (const { tone } of list) {
      cover(listed, thing, tone);
      cover(ownsListed, byId.get(thing)?.parentId, tone);
    }
  }
  const covered = (resource: Resource, tone: SummaryTone): boolean =>
    Math.min(
      listed.get(resource.id) ?? Infinity,
      ownsListed.get(resource.id) ?? Infinity,
      listed.get(resource.parentId ?? '') ?? Infinity,
    ) <= TONE_RANK[tone];
  // Owners before their parts, so a part finds its owner already listed.
  const isPart = (resource: Resource) => Number(Boolean(resource.parentId));
  for (const { resource, tone } of marked.sort((a, b) => isPart(a.resource) - isPart(b.resource))) {
    say(resource.id, ['running', 'health', 'disk']);
    if (covered(resource, tone)) continue;
    const where = ownerName(resource);
    add(resource.id, {
      tone,
      subject: resourceName(resource),
      ...(where ? { where } : {}),
      text: withoutSubject(
        unreadText(resource) ?? describeResourceAttention(resource)[0] ?? 'Needs attention',
        resourceName(resource),
      ),
      href: hrefFor(resource) ?? '/alerts',
    });
    cover(listed, resource.id, tone);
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
  for (const group of groupPatrolRoundIssues(input.rounds, alreadySaid)) {
    const things = group.issues.map(({ resourceId, name, check }): SummaryUpkeepThing => {
      const resource = byId.get(resourceId);
      const where = resource && ownerName(resource);
      return {
        id: resourceId,
        name,
        ...(where && !alreadyNames(name, where) ? { where } : {}),
        text: check.summary.replace(/\.$/, ''),
        href: hrefFor(resource),
      };
    });
    if (!isPressingPatrolCheck(group.id)) {
      upkeep.push({ id: group.id, text: group.title, things });
      continue;
    }
    // Broken, though nothing raised an alert about it.
    for (const { id, name, where, text, href } of things) {
      add(id, {
        tone: 'warning',
        subject: name,
        ...(where ? { where } : {}),
        text: withoutSubject(text.replace(/^It /, `${name} `), name),
        href: href ?? PATROL_PATH,
      });
    }
  }

  if (updates.length > 0) {
    upkeep.push({
      id: 'image_update',
      text: `${updates.length} containers have a newer image waiting`,
      things: updates.sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true })),
    });
  }

  const byUrgency = (a: Problem, b: Problem): number =>
    TONE_RANK[a.tone] - TONE_RANK[b.tone] || (b.sinceMs ?? 0) - (a.sinceMs ?? 0);
  const needs: SummaryNeed[] = [...problems].map(([id, list]) => {
    const [first, ...rest] = list.sort(byUrgency);
    return {
      id,
      ...first,
      others: [...new Set(rest.map((problem) => problem.text))].filter(
        (text) => text !== first.text,
      ),
    };
  });
  if (input.pendingActions > 0) {
    needs.push({
      id: 'actions',
      tone: 'warning',
      subject: 'Actions',
      text: `${plural(input.pendingActions, 'action is', 'actions are')} waiting for your decision`,
      others: [],
      href: ACTIONS_PATH,
    });
  }
  needs.sort(
    (a, b) => byUrgency(a, b) || a.subject.localeCompare(b.subject) || a.id.localeCompare(b.id),
  );
  const needById = new Map(needs.map((need) => [need.id, need] as const));
  // Patrol can know of a problem the health verdict does not. A thing never
  // looks better in its own row than in the list above it.
  const toneOfThing = (id: string, health: MapHealth): SummaryTone => {
    const tone = toneOf(health);
    const listed = needById.get(id)?.tone;
    return listed && TONE_RANK[listed] < TONE_RANK[tone] ? listed : tone;
  };

  // ---- Hosts, and what runs on them ----
  const isOff = (id: string, tone: SummaryTone): boolean => {
    const status = byId.get(id)?.status;
    return tone === 'off' || status === 'offline' || status === 'stopped';
  };
  // Something that is not running has no load, and "0%" would read as one.
  const readings = (id: string, off: boolean, item: { cpu?: number; memory?: number }) =>
    off ? { off } : { off, cpu: item.cpu, memory: item.memory, disk: byId.get(id)?.disk?.current };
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
              item.attentionReasons,
            ),
      ...readings(item.id, isOff(item.id, tone), item),
      href: hrefFor(byId.get(item.id)),
    };
  };
  const toHost = (host: MapHost): SummaryHost => {
    const tone = toneOfThing(host.id, host.health);
    const hostOff = isOff(host.id, tone);
    const guests = host.sections
      .flatMap((section) => section.items)
      .map(toGuest)
      .sort(
        (a, b) =>
          Number(isSummaryProblem(b.tone)) - Number(isSummaryProblem(a.tone)) ||
          Number(a.off) - Number(b.off) ||
          a.name.localeCompare(b.name, undefined, { numeric: true }),
      );
    const off = guests.filter((guest) => guest.off).length;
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
          : noteFor(tone, needById.get(host.id), host.attentionReasons),
      ...readings(host.id, hostOff, host),
      temperatureC: hostOff ? undefined : host.temperatureC,
      href: hrefFor(byId.get(host.id)),
      guests,
      contents: guests.length
        ? `${plural(guests.length, one, many)}${off ? `, ${off.toLocaleString()} off` : ''}`
        : '',
    };
  };

  const byPlatform = new Map<MapPlatform, SummaryHost[]>();
  const pools: SummaryPool[] = [];
  const checks: SummaryCheck[] = [];
  const addPool = (pool: MapPool, where: string | undefined) => {
    const resource = byId.get(pool.id);
    const alerts = resource ? getAlertsForUnifiedResource(resource, activeAlerts, true) : [];
    const forecast = alerts.find((alert) => getStorageAlertForecastDaysToFull(alert) !== null);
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
      note:
        fault ??
        (forecast ? describeStorageAlertHeadline(forecast) : undefined) ??
        noteFor(tone, needById.get(pool.id), pool.attentionReasons),
      href: hrefFor(resource),
    });
  };
  for (const block of map.blocks) {
    if (block.kind === 'group') {
      for (const pool of block.group.pools) addPool(pool, block.group.name);
    }
    for (const host of block.kind === 'group' ? block.group.hosts : [block.host]) {
      for (const pool of host.pools) addPool(pool, host.isResource ? host.name : undefined);
      if (host.platform === 'checks') {
        for (const item of host.sections.flatMap((section) => section.items)) {
          const tone = toneOfThing(item.id, item.health);
          checks.push({
            id: item.id,
            name: item.name,
            tone,
            latencyMs: isSummaryProblem(tone) ? undefined : item.latencyMs,
            note: noteFor(tone, needById.get(item.id), item.attentionReasons),
            href: hrefFor(byId.get(item.id)) ?? AVAILABILITY_PATH,
          });
        }
        continue;
      }
      if (!host.isResource) continue;
      const list = byPlatform.get(host.platform) ?? [];
      list.push(toHost(host));
      byPlatform.set(host.platform, list);
    }
  }
  pools.sort(
    (a, b) =>
      Number(isSummaryProblem(b.tone) || Boolean(b.note)) -
        Number(isSummaryProblem(a.tone) || Boolean(a.note)) ||
      TONE_RANK[a.tone] - TONE_RANK[b.tone] ||
      (b.usedPercent ?? -1) - (a.usedPercent ?? -1) ||
      a.name.localeCompare(b.name),
  );
  checks.sort((a, b) => TONE_RANK[a.tone] - TONE_RANK[b.tone] || a.name.localeCompare(b.name));

  // Only systems Pulse reads directly. A guest whose host is unreadable is
  // that same fault, not another one.
  const unread: SummaryUnread[] = [];
  for (const host of [...byPlatform.values()].flat()) {
    const text = unreadText(byId.get(host.id));
    if (!text && host.tone !== 'quiet') continue;
    unread.push({
      id: host.id,
      name: host.name,
      text: text ?? 'No recent reading',
      href: host.href,
    });
  }

  const groups = GROUPS.flatMap(([id, label]) => {
    // By name, so a host stays where you last saw it.
    const hosts = byPlatform
      .get(id)
      ?.sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
    return hosts ? [{ id, label, hosts }] : [];
  });
  const hosts = groups.flatMap((group) => group.hosts);
  const { rounds } = input;
  return {
    needs,
    upkeep,
    ...(rounds?.enabled && rounds.completed_at && rounds.total > 0
      ? { patrol: { checked: rounds.total, atMs: epoch(rounds.completed_at) } }
      : {}),
    acknowledgedAlerts: input.alerts.filter((alert) => alert.acknowledged).length,
    minorFindings,
    groups,
    hostCount: hosts.length,
    guestCount: hosts.reduce((sum, host) => sum + host.guests.length, 0),
    pools,
    poolsMarked: pools.filter((pool) => isSummaryProblem(pool.tone) || pool.note).length,
    checks,
    checksDown: checks.filter((check) => isSummaryProblem(check.tone)).length,
    unread,
    latestSampleAtMs: map.latestSampleAtMs,
    samplesExpired: Boolean(map.liveSamplesExpired),
  };
}

export const EMPTY_SUMMARY: SummaryModel = {
  needs: [],
  upkeep: [],
  acknowledgedAlerts: 0,
  minorFindings: 0,
  groups: [],
  hostCount: 0,
  guestCount: 0,
  pools: [],
  poolsMarked: 0,
  checks: [],
  checksDown: 0,
  unread: [],
  samplesExpired: false,
};

/** The one sentence at the top of the page. */
export function summaryHeadline(model: SummaryModel): string {
  if (model.samplesExpired) return 'These readings are out of date';
  if (model.needs.length === 0) {
    const nothing = model.upkeep.length > 0 ? 'Nothing urgent needs you' : 'Nothing needs you';
    return model.unread.length > 0 ? `${nothing} in what Pulse can read` : nothing;
  }
  return model.needs.length === 1 ? '1 thing needs you' : `${model.needs.length} things need you`;
}

/** Where alerts go, in one sentence, or null while Pulse has not said. */
export function describeAlertDelivery(
  health: NotificationHealth | null,
  phonePushes: PhonePushes,
): { text: string; tone: SummaryTone } | null {
  if (!health) return null;
  if (health.queue.status === 'degraded') {
    return { text: 'Some alert notifications are failing to send', tone: 'warning' };
  }
  const destinations = health.destinations;
  if (!destinations?.available) return null;
  if (destinations.enabledCount === 0) {
    if (phonePushes === 'unknown') return null;
    return phonePushes === 'on'
      ? { text: 'Alerts are sent to Pulse Mobile only', tone: 'ok' }
      : { text: 'Alerts are not sent anywhere', tone: 'warning' };
  }
  return {
    text: `Alerts are sent to ${plural(destinations.enabledCount, 'destination', 'destinations')}`,
    tone: 'ok',
  };
}
