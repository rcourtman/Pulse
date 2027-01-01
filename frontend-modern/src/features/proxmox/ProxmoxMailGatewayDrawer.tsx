import { For, Show, createMemo, type Component } from 'solid-js';
import { createNonSuspendingQuery } from '@/hooks/createNonSuspendingQuery';
import { getServerNow } from '@/utils/relativeTimeClock';
import {
  compactDetailRows,
  compactDetailSections,
  makeDetailRow,
  type DetailSection,
} from '@/components/shared/DetailSectionTable';
import { InfoCardFrame } from '@/components/shared/InfoCardFrame';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { LoadingSpinner } from '@/components/shared/LoadingSpinner';
import { StatusDot } from '@/components/shared/StatusDot';
import { TableCell, TableHead, TableRow } from '@/components/shared/Table';
import { TechnicalDetailsSection } from '@/components/shared/TechnicalDetailsDisclosure';
import {
  PlatformDetailTable,
  PlatformDetailTableBody,
  PlatformDetailTableHeader,
  formatPlatformTableIntegerValue,
  formatPlatformTablePercentValue,
  formatPlatformTableUptimeValue,
  getPlatformTableCellClassForKind,
  getPlatformTableHeadClassForKind,
  PlatformResponsiveTableLabel,
  PlatformTableNumberValue,
} from '@/features/platformPage/sharedPlatformPage';
import {
  getResourceStaleness,
  hasUnrelatedImpairedSourceFor,
} from '@/features/platformPage/resourceStaleness';
import {
  getSourceLastReadingMs,
  resolveStaleSourceAge,
} from '@/features/platformPage/staleSourceSummary';
import { getResourceSourceStatus } from '@/utils/resourceSourceHealth';
import type { StatusIndicatorVariant } from '@/utils/status';
import { formatBytes } from '@/utils/format';
import { asTrimmedString } from '@/utils/stringUtils';
import { apiFetch } from '@/utils/apiClient';
import type {
  PMGInstance,
  PMGMailStats,
  PMGNodeStatus,
  PMGQuarantineTotals,
  PMGRelayDomain,
  PMGSpamBucket,
} from '@/types/api';
import type { Resource } from '@/types/resource';

// The Mail tab of a Mail Gateway's resource drawer: mail flow, quarantine,
// spam scores, per-node queues and the busiest domains. The drawer around it
// owns the header, status, alerts and history, so this body is headless. It
// fetches the full PMGInstance when the tab opens so the row keeps its slim
// payload.

interface PMGInstancesResponse {
  data: PMGInstance[];
  meta: { total: number };
}

async function fetchPMGInstance(id: string, signal?: AbortSignal): Promise<PMGInstance | null> {
  const response = await apiFetch(`/api/pmg/instances?id=${encodeURIComponent(id)}`, { signal });
  if (!response.ok) {
    throw new Error(`Failed to load PMG instance (${response.status})`);
  }
  const payload = (await response.json()) as PMGInstancesResponse;
  return payload?.data?.[0] ?? null;
}

function classifyNode(
  node: PMGNodeStatus,
  isStale = false,
): { variant: StatusIndicatorVariant; label: string } {
  const raw = (node.status ?? '').toLowerCase();
  if (raw === 'online' || raw === 'ok') {
    return isStale
      ? { variant: 'muted', label: 'Last reported online' }
      : { variant: 'success', label: 'Online' };
  }
  if (raw === 'degraded' || raw === 'warning') return { variant: 'warning', label: 'Degraded' };
  if (raw === 'offline' || raw === 'down') return { variant: 'danger', label: 'Offline' };
  if (raw === 'unreachable') return { variant: 'danger', label: 'Unreachable' };
  return { variant: 'muted', label: raw || '—' };
}

function formatAge(seconds: number): string {
  if (!seconds || seconds <= 0) return '—';
  if (seconds < 60) return `${seconds}s`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m`;
  if (seconds < 86_400) return `${Math.floor(seconds / 3600)}h`;
  return `${Math.floor(seconds / 86_400)}d`;
}

const inOut = (inValue: number | undefined, outValue: number | undefined): string =>
  `${formatPlatformTableIntegerValue(inValue ?? 0, '0')} / ${formatPlatformTableIntegerValue(outValue ?? 0, '0')}`;

const bytesOrDash = (value: number | undefined): string =>
  value && value > 0 ? formatBytes(value) : '—';

// StackedBar renders a horizontal stacked bar from labelled segments.
// Each segment carries a tone (color), value, and label; segments with
// 0 value collapse out. An optional legend with name + count + share
// renders below.
interface StackedSegment {
  key: string;
  label: string;
  value: number;
  tone: string;
}

function StackedBar(props: { segments: StackedSegment[]; ariaLabel: string; legend?: boolean }) {
  const total = createMemo(() => props.segments.reduce((sum, s) => sum + Math.max(0, s.value), 0));
  const visible = createMemo(() => props.segments.filter((s) => s.value > 0));
  return (
    <div class="space-y-2">
      <Show
        when={total() > 0}
        fallback={<div class="relative h-2.5 w-full overflow-hidden rounded-full bg-surface-alt" />}
      >
        <div
          class="relative flex h-2.5 w-full overflow-hidden rounded-full bg-surface-alt"
          role="img"
          aria-label={props.ariaLabel}
        >
          <For each={visible()}>
            {(seg) => (
              <div
                class={seg.tone}
                style={{ width: `${(seg.value / total()) * 100}%` }}
                title={`${seg.label}: ${formatPlatformTableIntegerValue(seg.value)}`}
              />
            )}
          </For>
        </div>
      </Show>
      <Show when={props.legend !== false}>
        <div class="flex flex-wrap gap-x-3 gap-y-1 text-[11px]">
          <For each={props.segments}>
            {(seg) => {
              const share = total() > 0 ? (seg.value / total()) * 100 : 0;
              return (
                <div class="flex items-center gap-1.5">
                  <span class={`inline-block h-2 w-2 rounded-xs ${seg.tone}`} aria-hidden="true" />
                  <span class="text-muted">{seg.label}</span>
                  <span class="text-base-content font-semibold tabular-nums">
                    {formatPlatformTableIntegerValue(seg.value)}
                  </span>
                  <Show when={total() > 0}>
                    <span class="text-muted tabular-nums text-[10px]">
                      {formatPlatformTablePercentValue(share)}
                    </span>
                  </Show>
                </div>
              );
            }}
          </For>
        </div>
      </Show>
    </div>
  );
}

// SpamHistogram renders a compact bar chart of count per spam-score bucket.
// The bucket label (eg "0", "1-3", "10+") sits below each bar and its compact
// count sits visibly above so touch and keyboard users do not depend on hover
// tooltips. Tones use the canonical metric severity palette based on the
// bucket's numeric floor: <=0 = clean = normal, >=5 = warning, >=10 = critical.
// The card clips what does not fit, so the columns shrink to keep the highest
// level in view when levels 0 to 10 share a four-card row.
export function classifySpamScoreTone(score: string): string {
  const match = score.trim().match(/-?\d+(?:\.\d+)?/);
  const numeric = match ? Number(match[0]) : Number.NaN;
  if (Number.isFinite(numeric)) {
    if (numeric <= 0) return 'bg-metric-normal-bg';
    if (numeric >= 10) return 'bg-metric-critical-bg';
    if (numeric >= 5) return 'bg-metric-warning-bg';
    return 'bg-blue-500/60';
  }
  return 'bg-blue-500/60';
}

export function formatCompactSpamCount(count: number): string {
  const safe = Math.max(0, Math.round(count));
  if (safe < 1_000) return formatPlatformTableIntegerValue(safe);
  if (safe < 10_000) return `${(safe / 1_000).toFixed(1).replace(/\.0$/, '')}k`;
  if (safe < 1_000_000) return `${Math.round(safe / 1_000)}k`;
  return `${(safe / 1_000_000).toFixed(1).replace(/\.0$/, '')}M`;
}

function SpamHistogram(props: { buckets: PMGSpamBucket[] }) {
  const maxCount = createMemo(() => Math.max(0, ...props.buckets.map((b) => Math.max(0, b.count))));
  return (
    <div class="flex h-24 items-end gap-0.5" role="img" aria-label="Spam score distribution">
      <For each={props.buckets}>
        {(bucket) => {
          const count = Math.max(0, bucket.count);
          const heightPct = maxCount() > 0 ? (count / maxCount()) * 100 : 0;
          const tone = classifySpamScoreTone(bucket.score);
          const exactCount = formatPlatformTableIntegerValue(count);
          return (
            <div
              class="flex h-full min-w-0 flex-1 flex-col items-center justify-end gap-1"
              data-spam-histogram-bucket={bucket.score}
            >
              <span
                class="shrink-0 text-[9px] leading-none font-medium text-base-content tabular-nums"
                data-spam-histogram-count={bucket.score}
                title={`Score ${bucket.score}: ${exactCount}`}
              >
                {formatCompactSpamCount(count)}
              </span>
              <div class="flex min-h-0 w-full flex-1 items-end">
                <div
                  class={`min-h-[2px] w-full rounded-xs ${tone}`}
                  style={{ height: `${Math.max(heightPct, 4)}%` }}
                  data-spam-histogram-bar={bucket.score}
                  title={`Score ${bucket.score}: ${exactCount}`}
                />
              </div>
              <span class="shrink-0 text-[10px] text-muted font-mono tabular-nums">
                {bucket.score}
              </span>
            </div>
          );
        }}
      </For>
    </div>
  );
}

const inboundSegments = (stats: PMGMailStats): StackedSegment[] => {
  const countIn = Math.max(0, stats.countIn ?? 0);
  const spam = Math.max(0, stats.spamIn ?? 0);
  const virus = Math.max(0, stats.virusIn ?? 0);
  const bounces = Math.max(0, stats.bouncesIn ?? 0);
  const greylist = Math.max(0, stats.greylistCount ?? 0);
  const rbl = Math.max(0, stats.rblRejects ?? 0);
  const pregreet = Math.max(0, stats.pregreetRejects ?? 0);
  // PMG counts greylisted, SPF, RBL and pregreet rejects in count_in too, and
  // junk_in is its own sum of everything it refused. It has no field of its own
  // for SPF here, so the unnamed rest of junk_in is shown as such.
  const named = spam + virus + greylist + rbl + pregreet;
  const otherJunk = Math.max(0, (stats.junkIn ?? 0) - named);
  const clean = Math.max(0, countIn - (named + otherJunk + bounces));
  return [
    { key: 'clean', label: 'Clean', value: clean, tone: 'bg-metric-normal-bg' },
    { key: 'spam', label: 'Spam', value: spam, tone: 'bg-metric-warning-bg' },
    { key: 'virus', label: 'Virus', value: virus, tone: 'bg-metric-critical-bg' },
    { key: 'bounces', label: 'Bounces', value: bounces, tone: 'bg-orange-500/60' },
    { key: 'greylist', label: 'Greylist', value: greylist, tone: 'bg-blue-500/60' },
    { key: 'rbl', label: 'RBL', value: rbl, tone: 'bg-purple-500/60' },
    { key: 'pregreet', label: 'Pregreet', value: pregreet, tone: 'bg-slate-500/60' },
    ...(otherJunk > 0
      ? [{ key: 'other', label: 'Other junk', value: otherJunk, tone: 'bg-pink-500/60' }]
      : []),
  ];
};

// Pulse reads only the spam and virus quarantines. The API still carries the
// other two as 0, so name them only when they hold something.
const quarantineSegments = (quarantine: PMGQuarantineTotals): StackedSegment[] =>
  [
    { key: 'spam', label: 'Spam', value: quarantine.spam ?? 0, tone: 'bg-metric-warning-bg' },
    { key: 'virus', label: 'Virus', value: quarantine.virus ?? 0, tone: 'bg-metric-critical-bg' },
    {
      key: 'attachment',
      label: 'Attachment',
      value: quarantine.attachment ?? 0,
      tone: 'bg-orange-500/60',
    },
    {
      key: 'blacklisted',
      label: 'Blacklisted',
      value: quarantine.blacklisted ?? 0,
      tone: 'bg-slate-500/60',
    },
  ].filter(({ key, value }) => key === 'spam' || key === 'virus' || value > 0);

const relayDomainLabel = (domain: PMGRelayDomain): string => {
  const comment = asTrimmedString(domain.comment);
  return comment ? `${domain.domain} (${comment})` : domain.domain;
};

// The mail-flow content cards: each figure is a detail row, and the two
// pictures (inbound disposition, spam scores) sit under their card's rows.
const buildMailGatewayMailFlowSections = (instance: PMGInstance): DetailSection[] => {
  const stats = instance.mailStats;
  const quarantine = instance.quarantine;
  const spamBuckets = instance.spamDistribution ?? [];
  const relayDomains = (instance.relayDomains ?? []).filter((domain) =>
    asTrimmedString(domain.domain),
  );
  // "day" is the gateway's calendar day so far, not the last 24 hours.
  const reported = asTrimmedString(stats?.timeframe);
  const timeframe = reported === 'day' ? 'today' : reported;
  return compactDetailSections([
    stats
      ? {
          label: timeframe ? `Mail flow (${timeframe})` : 'Mail flow',
          testId: 'pmg-mail-flow-section',
          rows: compactDetailRows([
            makeDetailRow('Mail in / out', inOut(stats.countIn, stats.countOut)),
            makeDetailRow('Spam in / out', inOut(stats.spamIn, stats.spamOut)),
            makeDetailRow('Virus in / out', inOut(stats.virusIn, stats.virusOut)),
            makeDetailRow('Bounces in / out', inOut(stats.bouncesIn, stats.bouncesOut)),
            makeDetailRow(
              'Bytes in / out',
              `${bytesOrDash(stats.bytesIn)} / ${bytesOrDash(stats.bytesOut)}`,
            ),
            makeDetailRow('Greylisted', formatPlatformTableIntegerValue(stats.greylistCount, '0')),
            makeDetailRow('Junk in', formatPlatformTableIntegerValue(stats.junkIn, '0')),
            makeDetailRow('RBL rejects', formatPlatformTableIntegerValue(stats.rblRejects, '0')),
            makeDetailRow(
              'Pregreet rejects',
              formatPlatformTableIntegerValue(stats.pregreetRejects, '0'),
            ),
            makeDetailRow(
              'Avg process',
              stats.averageProcessTimeMs ? `${Math.round(stats.averageProcessTimeMs)}ms` : '—',
            ),
          ]),
          footerContent: (
            <StackedBar
              segments={inboundSegments(stats)}
              ariaLabel="Inbound mail disposition breakdown"
            />
          ),
        }
      : null,
    quarantine
      ? {
          label: 'Quarantine',
          testId: 'pmg-quarantine-section',
          rows: compactDetailRows(
            quarantineSegments(quarantine).map((segment) =>
              makeDetailRow(segment.label, formatPlatformTableIntegerValue(segment.value, '0')),
            ),
          ),
          footerContent: (
            <StackedBar
              segments={quarantineSegments(quarantine)}
              ariaLabel="Quarantine breakdown by category"
              legend={true}
            />
          ),
        }
      : null,
    spamBuckets.length > 0
      ? {
          label: 'Spam scores',
          testId: 'pmg-spam-scores-section',
          rows: compactDetailRows([
            makeDetailRow(
              'Buckets',
              `${spamBuckets.length} bucket${spamBuckets.length === 1 ? '' : 's'}`,
            ),
          ]),
          footerContent: <SpamHistogram buckets={spamBuckets} />,
        }
      : null,
    relayDomains.length > 0
      ? {
          label: 'Relay domains',
          testId: 'pmg-relay-domains-section',
          rows: compactDetailRows([
            makeDetailRow('Domains', relayDomains.map(relayDomainLabel).join(', '), {
              wrap: true,
            }),
          ]),
        }
      : null,
  ]);
};

const CARD_HEADING_CLASS = 'text-[10px] font-semibold uppercase tracking-wide text-base-content';

type PMGRawNode = {
  name?: string;
  status?: string;
  queueStatus?: {
    active?: number;
    deferred?: number;
    hold?: number;
    incoming?: number;
    total?: number;
    oldestAge?: number;
  };
};

type PMGExtendedMeta = {
  nodes?: PMGRawNode[];
  connectionHealth?: string;
  queueDeferred?: number;
  queueHold?: number;
  queueTotal?: number;
};

const readPmgExtendedMeta = (resource: Resource): PMGExtendedMeta | undefined => {
  const direct = resource.pmg as (Resource['pmg'] & PMGExtendedMeta) | undefined;
  if (direct) return direct;
  const platformPmg = (resource.platformData as { pmg?: PMGExtendedMeta } | undefined)?.pmg;
  return platformPmg;
};

const CONNECTED_PMG_SOURCE_STATUSES = new Set(['online', 'running', 'healthy', 'connected', 'ok']);
const ERROR_PMG_SOURCE_STATUS = /^(error|failed|unauthorized)$/;

// Whether a gateway's PMG poll explicitly failed (API error, authentication
// rejected) or merely went quiet. Each calls for a different response: a
// failure points at the connection in Settings, silence at the network or
// the gateway itself.
type MailGatewayFreshnessKind = 'stale' | 'collection-error';

interface MailGatewayStaleNotice {
  kind: MailGatewayFreshnessKind;
  connectionFailed?: true;
  badge: string;
  age: string | null;
  detail: string;
  error?: string;
  lastReadingMs?: number;
}

// A passing availability check can keep the gateway online without updating
// its mail readings. Use the PMG poll's own delivery state and backend health
// staleness so collection errors and silent PMG polls never read as current,
// while keeping initial pending discovery quiet.
export const getMailGatewayStaleNotice = (
  resource: Resource,
  nowMs = getServerNow(),
): MailGatewayStaleNotice | null => {
  const explicitTopLevelStale = resource.sourceStatus?.pmg?.status === 'stale';
  const entry = getResourceSourceStatus(resource, 'pmg');
  const status = typeof entry?.status === 'string' ? entry.status.trim().toLowerCase() : '';
  const error = asTrimmedString(entry?.error);
  // The monitor publishes an offline PMG record with a new LastSeen on a
  // connection failure. A recent source sighting here is not a mail reading.
  const connectionHealth = asTrimmedString(readPmgExtendedMeta(resource)?.connectionHealth);
  if (connectionHealth?.toLowerCase() === 'unhealthy') {
    return {
      kind: 'collection-error',
      connectionFailed: true,
      badge: 'Poll failed',
      age: null,
      detail: error ? `PMG API connection failed: ${error}` : 'PMG API connection failed',
      ...(error ? { error } : {}),
    };
  }
  if (!explicitTopLevelStale && CONNECTED_PMG_SOURCE_STATUSES.has(status)) return null;

  if (!explicitTopLevelStale && status === 'pending' && !error) return null;

  const unrelatedImpaired = hasUnrelatedImpairedSourceFor(resource, 'pmg', {
    countSourceErrors: true,
  });
  const healthStale = !unrelatedImpaired ? getResourceStaleness(resource) : null;
  const impairedSource =
    explicitTopLevelStale ||
    (Boolean(entry) && status !== 'pending' && status !== 'unknown' && status !== '');
  const staleFromHealth = Boolean(healthStale);
  if (!impairedSource && !error && !staleFromHealth) return null;

  const explicitFailure = ERROR_PMG_SOURCE_STATUS.test(status);
  const unestablishedError =
    Boolean(error) &&
    !explicitTopLevelStale &&
    (status === '' || status === 'unknown' || status === 'pending');
  const kind: MailGatewayFreshnessKind =
    explicitFailure || unestablishedError ? 'collection-error' : 'stale';

  const lastReadingMs = getSourceLastReadingMs(resource, 'pmg');
  const age = resolveStaleSourceAge(lastReadingMs, healthStale?.age ?? null, nowMs);
  const ageSuffix = age ? ` (last report ${age} ago)` : '';
  const prefix =
    error && (explicitFailure || unestablishedError)
      ? 'PMG collection error'
      : 'PMG has not updated this gateway recently';
  const detail = error
    ? `${prefix}: ${error}${ageSuffix}`
    : status === 'unauthorized'
      ? `PMG API authentication failed${ageSuffix}`
      : explicitFailure
        ? `PMG collection failed${ageSuffix}`
        : age
          ? `No PMG report for ${age}`
          : prefix;
  return {
    kind,
    badge: age ? `Readings stale · ${age}` : 'Readings stale',
    age,
    detail,
    ...(error ? { error } : {}),
    ...(lastReadingMs !== null ? { lastReadingMs } : {}),
  };
};

export const hasStaleMailGatewayReadings = (resource: Resource): boolean =>
  Boolean(getMailGatewayStaleNotice(resource));

const isBadMailGatewayConnection = (status: string): boolean =>
  status === 'degraded' || status === 'warning' || status === 'offline' || status === 'error';

// PMG's cluster status reports a member's role, which the poller also carries as
// its status. A role says nothing about whether the node is healthy.
const PMG_CLUSTER_ROLES = new Set(['master', 'node', '-']);

export function describeMailGatewayDegradation(
  resource: Resource,
  instance?: PMGInstance | null,
): string[] {
  const status = (instance?.status || resource.status || '').trim().toLowerCase();
  const meta = readPmgExtendedMeta(resource);
  const connectionHealth = (instance?.connectionHealth || meta?.connectionHealth || '')
    .trim()
    .toLowerCase();
  const impairedConnection = isBadMailGatewayConnection(connectionHealth);
  if (!impairedConnection && !isBadMailGatewayConnection(status)) return [];

  const reasons: string[] = [];
  const rawNodes: PMGRawNode[] = instance?.nodes ?? meta?.nodes ?? [];
  const unhealthyNodes = rawNodes.filter((node) => {
    const nodeStatus = (node.status ?? '').trim().toLowerCase();
    return (
      Boolean(nodeStatus) &&
      nodeStatus !== 'online' &&
      nodeStatus !== 'ok' &&
      !PMG_CLUSTER_ROLES.has(nodeStatus)
    );
  });
  for (const node of unhealthyNodes) {
    const label = asTrimmedString(node.name) || 'Cluster node';
    const state = (node.status ?? 'degraded').trim().toLowerCase();
    reasons.push(`Cluster node ${label} is ${state}.`);
  }

  const deferred =
    rawNodes.length > 0
      ? rawNodes.reduce((sum, node) => sum + (node.queueStatus?.deferred ?? 0), 0)
      : (meta?.queueDeferred ?? 0);
  const hold =
    rawNodes.length > 0
      ? rawNodes.reduce((sum, node) => sum + (node.queueStatus?.hold ?? 0), 0)
      : (meta?.queueHold ?? 0);
  const totalQueued =
    rawNodes.length > 0
      ? rawNodes.reduce((sum, node) => sum + (node.queueStatus?.total ?? 0), 0)
      : (meta?.queueTotal ?? 0);

  if (deferred > 0 || hold > 0) {
    const parts: string[] = [];
    if (deferred > 0) parts.push(`${formatPlatformTableIntegerValue(deferred)} deferred`);
    if (hold > 0) parts.push(`${formatPlatformTableIntegerValue(hold)} on hold`);
    const partial = rawNodes.some((node) => !node.queueStatus);
    const totalSuffix =
      totalQueued > 0 ? ` (${formatPlatformTableIntegerValue(totalQueued)} total queued)` : '';
    reasons.push(
      `Mail queue backlog${partial ? ' on reporting nodes' : ''}: ${parts.join(', ')}${totalSuffix}.`,
    );
  }

  if (impairedConnection && unhealthyNodes.length === 0) {
    reasons.push(
      `PMG API reported ${connectionHealth} connection health for this gateway (one or more polling checks or cluster services reported non-healthy status).`,
    );
  }

  // The registry can set warning on a quiet source without any new provider
  // verdict. Only the actual provider reasons above survive that distinction.
  const quietWarning =
    (status === 'degraded' || status === 'warning') && hasStaleMailGatewayReadings(resource);
  if (reasons.length === 0 && !quietWarning) {
    reasons.push(
      `Proxmox Mail Gateway reported ${status || 'degraded'} status with no active alert rules triggered. Check cluster nodes and mail queue posture in the Mail tab.`,
    );
  }

  return reasons;
}

export const ProxmoxMailGatewayMailFlow: Component<{ resource: Resource }> = (props) => {
  const id = () => asTrimmedString(props.resource.pmg?.instanceId) || props.resource.id;
  const instanceQuery = createNonSuspendingQuery<PMGInstance | null, string>({
    source: id,
    fetcher: (instanceId, signal) => fetchPMGInstance(instanceId, signal),
    initialValue: null,
    cacheKey: (instanceId) => `pmg-instance:${instanceId}`,
  });

  const failed = () => Boolean(instanceQuery.error());
  const isInitialLoading = () => !instanceQuery.resolvedOnce();
  const loaded = createMemo(() =>
    failed() || isInitialLoading() ? undefined : instanceQuery.value(),
  );
  const nodes = createMemo<PMGNodeStatus[]>(() => loaded()?.nodes ?? []);
  const topDomains = createMemo(() =>
    (loaded()?.domainStats ?? [])
      .slice()
      .sort((a, b) => (b.mailCount ?? 0) - (a.mailCount ?? 0))
      .slice(0, 8),
  );
  const flowSections = createMemo(() => {
    const value = loaded();
    return value ? buildMailGatewayMailFlowSections(value) : [];
  });
  const degradationReasons = createMemo(() =>
    describeMailGatewayDegradation(props.resource, loaded() ?? null),
  );
  const staleReadings = createMemo(() => hasStaleMailGatewayReadings(props.resource));
  const name = () =>
    asTrimmedString(props.resource.displayName) ||
    asTrimmedString(props.resource.name) ||
    props.resource.id;
  const facts = () =>
    [
      asTrimmedString(loaded()?.version) || asTrimmedString(props.resource.pmg?.version),
      asTrimmedString(loaded()?.host),
    ].filter((fact): fact is string => Boolean(fact));

  return (
    <div class="space-y-3" data-testid="pmg-mail-flow">
      <Show
        when={!failed()}
        fallback={
          <InlineNotice
            tone="danger"
            role="alert"
            actionLabel="Retry"
            actionAriaLabel={`Retry loading mail flow for ${name()}`}
            actionOnClick={() => void instanceQuery.refetch()}
          >
            Could not load mail flow for {name()}.
          </InlineNotice>
        }
      >
        <Show
          when={!isInitialLoading()}
          fallback={
            <p role="status" class="flex items-center gap-2 text-xs text-muted">
              <LoadingSpinner size="sm" tone="muted" />
              Loading mail flow
            </p>
          }
        >
          <Show
            when={loaded()}
            fallback={
              <InlineNotice tone="info" role="status">
                This gateway has not reported mail flow yet.
              </InlineNotice>
            }
          >
            <Show when={degradationReasons().length > 0}>
              <InlineNotice tone="warning" role="status" data-testid="pmg-degradation-notice">
                <span class="font-medium">Why degraded:</span> {degradationReasons().join(' ')}
              </InlineNotice>
            </Show>

            <Show when={facts().length > 0}>
              <div
                data-testid="pmg-mail-flow-facts"
                class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted"
              >
                <For each={facts()}>{(fact) => <span class="wrap-anywhere">{fact}</span>}</For>
              </div>
            </Show>

            <Show when={flowSections().length > 0}>
              <TechnicalDetailsSection dataTestId="pmg-mail-flow-cards" sections={flowSections()} />
            </Show>

            <InfoCardFrame data-testid="pmg-cluster-nodes">
              <div class="mb-2 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
                <div class="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                  <h3 class={CARD_HEADING_CLASS}>Cluster nodes</h3>
                  <span class="text-[10px] text-muted" data-testid="pmg-queue-legend">
                    Queue: active / deferred / hold / incoming
                  </span>
                </div>
                <span class="text-[10px] text-muted tabular-nums">
                  {nodes().length} node{nodes().length === 1 ? '' : 's'}
                </span>
              </div>
              <Show
                when={nodes().length > 0}
                fallback={<p class="text-xs text-muted">No cluster nodes reported.</p>}
              >
                <PlatformDetailTable class="min-w-0 table-fixed text-xs">
                  <PlatformDetailTableHeader>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('name')} platform-table-mobile-w-30 md:w-[24%]`}
                    >
                      Node
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('text')} platform-table-mobile-w-15 md:w-[14%]`}
                    >
                      Role
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15 md:w-[16%]`}
                    >
                      <PlatformResponsiveTableLabel compact="Up" full="Uptime" />
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15 md:w-[16%]`}
                    >
                      <PlatformResponsiveTableLabel compact="Ld" full="Load" />
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15 md:w-[15%]`}
                      title="Queue (active / deferred / hold / incoming)"
                    >
                      <PlatformResponsiveTableLabel compact="Queue" full="Queue" />
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-10 platform-table-narrow-hidden md:w-[15%]`}
                    >
                      <PlatformResponsiveTableLabel compact="Old" full="Oldest" />
                    </TableHead>
                  </PlatformDetailTableHeader>
                  <PlatformDetailTableBody>
                    <For each={nodes()}>
                      {(node) => {
                        const cls = classifyNode(node, staleReadings());
                        return (
                          <TableRow>
                            <TableCell class={getPlatformTableCellClassForKind('name')}>
                              <div class="flex min-w-0 items-start gap-2">
                                <StatusDot
                                  size="sm"
                                  variant={cls.variant}
                                  title={cls.label}
                                  ariaHidden
                                  class="mt-1"
                                />
                                <span class="min-w-0 whitespace-normal font-mono text-[11px] font-semibold text-base-content wrap-anywhere">
                                  {node.name || '—'}
                                </span>
                              </div>
                            </TableCell>
                            <TableCell
                              class={`${getPlatformTableCellClassForKind('text')} text-[11px] text-base-content`}
                            >
                              {asTrimmedString(node.role) || '—'}
                            </TableCell>
                            <TableCell
                              class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                            >
                              {formatPlatformTableUptimeValue(node.uptime)}
                            </TableCell>
                            <TableCell
                              class={`${getPlatformTableCellClassForKind('numeric-value')} text-[11px] text-base-content tabular-nums`}
                            >
                              {asTrimmedString(node.loadAvg) || '—'}
                            </TableCell>
                            <TableCell
                              class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                            >
                              <Show
                                when={node.queueStatus}
                                fallback={
                                  <span class="block whitespace-normal break-words text-[10px] text-muted">
                                    Not reported
                                  </span>
                                }
                              >
                                {(queue) => (
                                  <>
                                    <span class="font-semibold">
                                      <PlatformTableNumberValue
                                        value={queue().total}
                                        format={formatPlatformTableIntegerValue}
                                      />
                                    </span>
                                    <span
                                      class="ml-1 text-muted text-[10px] font-mono"
                                      title="active/deferred/hold/incoming"
                                    >
                                      {`${queue().active}/${queue().deferred}/${queue().hold}/${queue().incoming}`}
                                    </span>
                                  </>
                                )}
                              </Show>
                            </TableCell>
                            <TableCell
                              class={`${getPlatformTableCellClassForKind('numeric-value')} platform-table-narrow-hidden text-base-content`}
                            >
                              {/* qshape only says which age bucket mail is in, and
                                  its last one is open-ended, so this is a minimum. */}
                              {node.queueStatus?.oldestAge
                                ? `≥${formatAge(node.queueStatus.oldestAge)}`
                                : '—'}
                            </TableCell>
                          </TableRow>
                        );
                      }}
                    </For>
                  </PlatformDetailTableBody>
                </PlatformDetailTable>
              </Show>
            </InfoCardFrame>

            <InfoCardFrame data-testid="pmg-top-domains">
              <div class="mb-2 flex items-baseline justify-between gap-2">
                <h3 class={CARD_HEADING_CLASS}>Top domains</h3>
                <span class="text-[10px] text-muted tabular-nums">
                  top {formatPlatformTableIntegerValue(topDomains().length)}
                </span>
              </div>
              <Show
                when={topDomains().length > 0}
                fallback={<p class="text-xs text-muted">No domain stats reported.</p>}
              >
                <PlatformDetailTable class="min-w-0 table-fixed text-xs">
                  <PlatformDetailTableHeader>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('name')} platform-table-mobile-w-30 md:w-[28%]`}
                    >
                      Domain
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15 md:w-[14%]`}
                    >
                      Mail
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15 md:w-[14%]`}
                    >
                      Spam
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15 md:w-[14%]`}
                    >
                      Virus
                    </TableHead>
                    <TableHead
                      class={`${getPlatformTableHeadClassForKind('numeric-value')} platform-table-mobile-w-15 md:w-[30%]`}
                    >
                      Bytes
                    </TableHead>
                  </PlatformDetailTableHeader>
                  <PlatformDetailTableBody>
                    <For each={topDomains()}>
                      {(domain) => (
                        <TableRow>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('name')} font-mono text-[11px] text-base-content`}
                          >
                            {/* Domains are compared and copied, so they wrap
                                rather than truncate. */}
                            <span
                              class="block whitespace-normal wrap-anywhere"
                              data-testid="pmg-top-domain-name"
                            >
                              {domain.domain || '—'}
                            </span>
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                          >
                            <PlatformTableNumberValue
                              value={domain.mailCount}
                              format={formatPlatformTableIntegerValue}
                            />
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                          >
                            <PlatformTableNumberValue
                              value={domain.spamCount}
                              format={formatPlatformTableIntegerValue}
                            />
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} text-base-content`}
                          >
                            <PlatformTableNumberValue
                              value={domain.virusCount}
                              format={formatPlatformTableIntegerValue}
                            />
                          </TableCell>
                          <TableCell
                            class={`${getPlatformTableCellClassForKind('numeric-value')} text-muted tabular-nums`}
                          >
                            {bytesOrDash(domain.bytes)}
                          </TableCell>
                        </TableRow>
                      )}
                    </For>
                  </PlatformDetailTableBody>
                </PlatformDetailTable>
              </Show>
            </InfoCardFrame>
          </Show>
        </Show>
      </Show>
    </div>
  );
};
