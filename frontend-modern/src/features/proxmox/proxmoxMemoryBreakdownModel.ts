import type { HostMemoryShare } from '@/components/Workloads/WorkloadHostMemory';
import type { Alert } from '@/types/api';
import type { GuestHostMemory, LXCMemoryReading, Resource } from '@/types/resource';
import { indexOwnAlertsForUnifiedResources } from '@/utils/alerts';
import { getMemoryObservationPresentation } from '@/utils/memoryObservation';
import { formatBytes } from '@/utils/format';
import { hasImpairedResourceSource } from '@/utils/resourceSourceHealth';
import { getMetricAlertPresentation } from '@/features/alerts/metricAlertPresentation';

interface MemoryException {
  percent: number;
  limitReading?: string;
  reason: string;
  detail: string;
  critical: boolean;
}

export interface HostGuest {
  guest: Resource;
  bytes?: number;
  issue?: MemoryException;
  guestPercent?: number;
}

function isCurrentHostSample(m: GuestHostMemory | undefined, now: number): m is GuestHostMemory {
  return (
    !!m &&
    Number.isSafeInteger(m.usedBytes) &&
    m.usedBytes >= 0 &&
    Date.parse(m.observedAt) <= now &&
    now < Date.parse(m.expiresAt)
  );
}

function containerSample(guest: Resource, now: number) {
  const m = guest.proxmox?.lxcMemory;
  if (!m || guest.type === 'vm') return;
  if (
    !isCurrentHostSample(m, now) ||
    ![m.usedBytes, m.limitBytes, m.swapBytes, m.swapLimitBytes, m.oomKills].every(
      (n) => Number.isSafeInteger(n) && n >= 0,
    ) ||
    m.limitBytes === 0 ||
    m.usedBytes > m.limitBytes ||
    m.swapBytes > m.swapLimitBytes
  )
    return;

  return m;
}

function currentGuestPercent(guest: Resource) {
  const memory = guest.memory;
  if (!memory) return;
  const observation = getMemoryObservationPresentation(memory.current, memory.observation, true, {
    includeCurrent: false,
    guestKind: guest.type === 'vm' ? 'vm' : 'container',
    agentStale: guest.agent?.stale,
  });
  if (!observation || observation.state === 'current') return memory.current;
}

function containerLimit(m: LXCMemoryReading): MemoryException | undefined {
  // This describes remaining capacity, not a new alert. Old kills alone never
  // qualify. With no swap configured, require the last 5% of RAM.
  const percent = (100 * m.usedBytes) / m.limitBytes;
  const noSwap = m.swapLimitBytes === 0;
  if (noSwap ? percent < 95 : percent < 90 || m.swapBytes / m.swapLimitBytes < 0.99) return;
  const swap = noSwap
    ? 'No swap configured'
    : `${formatBytes(m.swapLimitBytes - m.swapBytes)} of ${formatBytes(m.swapLimitBytes)} swap left`;
  const history = m.oomKills
    ? ` · ${m.oomKills} out-of-memory ${m.oomKills === 1 ? 'kill' : 'kills'} since container start`
    : '';
  return {
    percent,
    critical: true,
    limitReading: `${formatBytes(m.usedBytes)} / ${formatBytes(m.limitBytes)}`,
    reason: noSwap
      ? 'No swap'
      : m.swapBytes === m.swapLimitBytes
        ? 'Swap full'
        : 'Swap nearly full',
    detail: `Host reading excludes file cache. ${swap}${history}`,
  };
}

// Only an exact parent and the guest's own live measurement can name a
// workload. A node alert, allocation or relative share cannot establish this.
export function hostGuestsByNode(
  guests: readonly Resource[],
  active: Record<string, Alert>,
  enabled: boolean,
  now: number,
): Map<string, HostGuest[]> {
  const result = new Map<string, HostGuest[]>();
  const alerts = indexOwnAlertsForUnifiedResources(guests, active, enabled);
  for (const guest of guests) {
    const parent = guest.parentId;
    if (
      !parent ||
      !guest.proxmox ||
      guest.proxmox.template ||
      !['vm', 'system-container', 'oci-container'].includes(guest.type) ||
      !['running', 'online'].includes(guest.status) ||
      (guest.proxmox.runtimeStatus && guest.proxmox.runtimeStatus !== 'running') ||
      guest.id === parent
    )
      continue;
    const impaired = hasImpairedResourceSource(guest, 'proxmox');
    const agent = impaired ? undefined : containerSample(guest, now);
    const provider = guest.proxmox.hostMemory;
    const sample =
      agent ?? (!impaired && isCurrentHostSample(provider, now) ? provider : undefined);
    let issue = agent && containerLimit(agent);
    if (!issue && !impaired) {
      for (const alert of alerts.get(guest.id) ?? []) {
        const status = alert.metricStatus;
        if (
          alert.type !== 'memory' ||
          alert.resourceId === parent ||
          alert.level === 'info' ||
          alert.acknowledged ||
          status?.phase !== 'breaching' ||
          status.unit !== '%' ||
          status.value < status.trigger ||
          status.value < 0 ||
          status.value > 100 ||
          Date.parse(status.observedAt) > now
        )
          continue;
        const presentation = getMetricAlertPresentation(alert, now);
        if (!presentation || presentation.stale) continue;
        issue = {
          percent: status.value,
          critical: alert.level === 'critical',
          reason: presentation.phaseLabel,
          detail: presentation.summary + '. ' + presentation.detail,
        };
        break;
      }
    }
    const entry: HostGuest = {
      guest,
      bytes: sample?.usedBytes,
      issue,
      guestPercent:
        issue?.percent ??
        (agent ? (100 * agent.usedBytes) / agent.limitBytes : currentGuestPercent(guest)),
    };
    const entries = result.get(parent);
    if (entries) entries.push(entry);
    else result.set(parent, [entry]);
  }
  for (const entries of result.values()) {
    entries.sort(
      (a, b) => (b.bytes ?? -1) - (a.bytes ?? -1) || a.guest.id.localeCompare(b.guest.id),
    );
  }
  return result;
}

// Node and guest samples are taken independently and can overlap. Never
// shrink measured amounts to fit, or claim the remainder belongs to the OS.
export function hostBreakdown(entries: HostGuest[], used?: number) {
  const measured = entries.filter((item) => item.bytes !== undefined);
  const total = measured.reduce((sum, item) => sum + item.bytes!, 0);
  const remainder =
    used !== undefined && Number.isFinite(used) && used >= total ? used - total : undefined;
  const issues = entries
    .filter((item) => item.issue)
    .sort(
      (a, b) =>
        Number(b.issue!.critical) - Number(a.issue!.critical) ||
        b.issue!.percent - a.issue!.percent,
    );
  return {
    measured,
    remainder,
    issues,
    missing: entries.length - measured.length,
    total,
  };
}

export function hostMemoryShares(nodes: readonly Resource[], entries: Map<string, HostGuest[]>) {
  const shares = new Map<string, HostMemoryShare>();
  for (const node of nodes) {
    const capacity = node.memory?.total;
    if (
      !capacity ||
      !Number.isFinite(capacity) ||
      capacity <= 0 ||
      node.status !== 'online' ||
      hasImpairedResourceSource(node, 'proxmox') ||
      ['error', 'stale', 'degraded'].includes(
        node.proxmox?.connectionHealth?.trim().toLowerCase() ?? '',
      )
    )
      continue;
    entries.get(node.id)?.forEach(({ guest, bytes, issue, guestPercent }) => {
      if (bytes !== undefined && bytes <= capacity)
        shares.set(guest.id, { bytes, capacity, guestPercent, warning: issue?.reason });
    });
  }
  return shares;
}
