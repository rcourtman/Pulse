import { For, Index, Show, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import RefreshIcon from 'lucide-solid/icons/refresh-cw';
import {
  getPatrolDigest,
  PATROL_DIGEST_DEFAULT_DAYS,
  type InvestigationOutcome,
  type PatrolAutonomyLevel,
  type PatrolDigest,
} from '@/api/patrol';
import { Button, ButtonLink } from '@/components/shared/Button';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { isPatrolReadUnavailable } from './patrolReadAccess';

// The digest rolls up retained records. Open findings, approvals and spend
// can still exist when no run history is available.
const REFRESH_INTERVAL_MS = 60_000;

const usdFormatter = new Intl.NumberFormat(undefined, {
  style: 'currency',
  currency: 'USD',
  minimumFractionDigits: 2,
  maximumFractionDigits: 2,
});

// Besides the investigation outcomes, the digest counts a run that ended on an
// error with no outcome as "failed", the bucket telemetry uses for that state.
type DigestOutcomeKey = InvestigationOutcome | 'failed';

// Same order and wording as the digest email (PatrolDigestOutcomeOrder and
// internal/api/patrol_digest_email.go), most actionable first.
const INVESTIGATION_OUTCOME_COPY: Array<{
  key: DigestOutcomeKey;
  label: string;
  singularLabel?: string;
}> = [
  { key: 'needs_attention', singularLabel: 'needs you', label: 'need you' },
  { key: 'fix_failed', label: 'fix failed' },
  { key: 'fix_verification_failed', label: 'fix not confirmed' },
  { key: 'cannot_fix', label: 'could not fix' },
  { key: 'timed_out', label: 'timed out' },
  { key: 'failed', label: 'ended with an error' },
  { key: 'unclassified', label: 'finished without a clear conclusion' },
  { key: 'fix_queued', label: 'fix waiting for approval' },
  { key: 'fix_executed', label: 'fix run' },
  { key: 'fix_verification_unknown', label: 'fix run, result unknown' },
  { key: 'fix_verified', label: 'fixed and verified' },
  { key: 'resolved', label: 'resolved' },
  { key: 'fix_rejected', label: 'fix declined' },
  { key: 'interrupted', label: 'interrupted by a restart' },
];

const plural = (count: number, singular: string, pluralForm = `${singular}s`): string =>
  `${count} ${count === 1 ? singular : pluralForm}`;

const formatSpend = ({ calls, pricing_known, estimated_usd }: PatrolDigest['spend']): string => {
  if (!calls) return usdFormatter.format(0);
  if (!pricing_known && !estimated_usd) return 'Unknown';
  const amount =
    estimated_usd > 0 && estimated_usd < 0.01
      ? `<${usdFormatter.format(0.01)}`
      : usdFormatter.format(estimated_usd);
  return pricing_known ? amount : `${amount} (partial)`;
};

const formatDigestError = (error: unknown): string =>
  error instanceof Error && error.message
    ? error.message
    : 'The weekly summary could not be loaded.';

const formatWindowDate = (iso: string): string => {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
};

export function describeDigestInvestigationOutcomes(
  byOutcome: Record<string, number>,
  limit = 2,
): string[] {
  const lines: string[] = [];
  for (const entry of INVESTIGATION_OUTCOME_COPY) {
    const count = byOutcome[entry.key] ?? 0;
    if (count > 0)
      lines.push(
        `${count} ${count === 1 && entry.singularLabel ? entry.singularLabel : entry.label}`,
      );
    if (lines.length >= limit) break;
  }
  return lines;
}

const openCount = (open: PatrolDigest['findings']['open_by_severity']) =>
  open.critical + open.warning + open.watch + open.info;

export function describeDigestOpenFindings(digest: PatrolDigest): string {
  const open = digest.findings.open_by_severity;
  const openTotal = openCount(open);
  if (!openTotal) return digest.findings.new ? 'None still open.' : 'No new issues recorded.';
  const parts: string[] = [];
  if (open.critical > 0) parts.push(`${open.critical} critical`);
  if (open.warning > 0) parts.push(`${open.warning} warning`);
  const detail = parts.length > 0 ? ` (${parts.join(', ')})` : '';
  return `${openTotal} still open${detail}.`;
}

interface DigestTile {
  id: string;
  visible: boolean;
  value: string;
  label: string;
  details: string[];
  tone?: 'default' | 'positive' | 'attention';
}

export function buildDigestTiles(
  digest: PatrolDigest,
  effectiveMode?: PatrolAutonomyLevel,
  nowMs?: number,
): DigestTile[] {
  const { runs, findings, investigations, actions, alerts, spend } = digest;
  const resolvedMode = effectiveMode ?? digest.mode;

  const runDetails = [
    runs.checks
      ? `${plural(runs.checks, 'check')}. Up to ${plural(runs.resources_covered, 'resource')} per run.`
      : 'No resource checks recorded.',
  ];
  if (alerts.reviewed > 0) runDetails.push(`${plural(alerts.reviewed, 'alert')} looked into.`);
  if (runs.last_run_at) {
    runDetails.push(`Last run ${formatRelativeTime(runs.last_run_at, { now: nowMs })}.`);
  }

  const resolvedDetails: string[] = [];
  const fixed = findings.fixed ?? 0;
  if (fixed > 0) resolvedDetails.push(`${fixed} closed by a fix Pulse ran and verified.`);
  if (findings.auto_resolved > 0) {
    resolvedDetails.push(`${findings.auto_resolved} cleared by Patrol on its own.`);
  }
  if (findings.dismissed > 0) resolvedDetails.push(`${findings.dismissed} dismissed by you.`);
  if (findings.suppressed > 0) resolvedDetails.push(`${findings.suppressed} muted for good.`);
  if (resolvedDetails.length === 0) {
    resolvedDetails.push(
      findings.resolved > 0 ? 'Resolved by you.' : 'No issues were resolved this period.',
    );
  }

  const investigationDetails = describeDigestInvestigationOutcomes(
    investigations.by_outcome,
    INVESTIGATION_OUTCOME_COPY.length,
  ).map((line, index, lines) => line + (index === lines.length - 1 ? '.' : ','));
  if (investigations.total === 0) {
    // Runs whose outcome has no wording here still happened, so only an empty
    // week may say that nothing was investigated.
    investigationDetails.push(
      resolvedMode === 'monitor'
        ? 'Patrol is watch only, so it reports issues without investigating them.'
        : 'No investigations recorded.',
    );
  }

  const actionDetails: string[] = [];
  if (actions.executed > 0) {
    actionDetails.push(`${actions.verified} of ${actions.executed} verified afterwards.`);
  } else {
    if (actions.proposed) actionDetails.push(`${actions.proposed} proposed.`);
    if (actions.approved) actionDetails.push(`${actions.approved} approved.`);
  }
  if (actions.failed > 0) actionDetails.push(`${plural(actions.failed, 'action')} failed.`);
  if (actions.rejected > 0) actionDetails.push(`${actions.rejected} declined by you.`);
  if (actionDetails.length === 0 && actions.pending === 0) {
    actionDetails.push(
      resolvedMode === 'monitor'
        ? 'Patrol is watch only, so no fixes were proposed.'
        : 'No fixes recorded.',
    );
  }

  const spendDetails = [`${plural(spend.calls, 'model call')}.`];
  if (spend.calls > 0 && !spend.pricing_known) {
    spendDetails.push('Some calls used a model with no known price.');
  }

  const hasRuns = runs.total > 0;
  // Keep each row in the same slot so a quiet refresh cannot move the
  // focused approval link when the other rows disappear or come back.
  return [
    {
      id: 'new',
      visible: hasRuns || findings.new > 0 || openCount(findings.open_by_severity) > 0,
      value: String(findings.new),
      label: 'New issues',
      details: [describeDigestOpenFindings(digest)],
      tone:
        findings.open_by_severity.critical + findings.open_by_severity.warning > 0
          ? 'attention'
          : 'default',
    },
    {
      id: 'resolved',
      visible: hasRuns || findings.resolved + findings.dismissed + findings.suppressed > 0,
      value: String(findings.resolved),
      label: 'Issues resolved',
      details: resolvedDetails,
      tone:
        runs.checks > 0 &&
        fixed > 0 &&
        fixed === findings.resolved &&
        digest.window.history_complete &&
        !runs.failed &&
        !actions.failed
          ? 'positive'
          : 'default',
    },
    {
      id: 'actions',
      visible: hasRuns || Object.values(actions).some((count) => count > 0),
      value: String(actions.executed),
      label: 'Fixes run',
      details: actionDetails,
      tone: actions.pending || actions.failed ? 'attention' : 'default',
    },
    {
      id: 'investigated',
      visible: hasRuns || investigations.total > 0,
      value: String(investigations.total),
      label: 'Investigated',
      details: investigationDetails,
    },
    {
      id: 'runs',
      visible: hasRuns,
      value: String(runs.total),
      label: 'Patrol runs',
      details: runDetails,
    },
    {
      id: 'spend',
      visible: hasRuns || spend.calls > 0,
      value: formatSpend(spend),
      label: 'Estimated spend',
      details: spendDetails,
    },
  ];
}

export function PatrolWeeklyDigestCard(
  props: { onInitialLoad?: () => void; effectiveAutonomyMode?: PatrolAutonomyLevel } = {},
) {
  const now = useRelativeTimeNow();
  const [digest, setDigest] = createSignal<PatrolDigest | null>(null);
  const [loading, setLoading] = createSignal(true);
  const [error, setError] = createSignal('');

  let latest = 0;
  let initial = true;
  const load = async (quiet = false) => {
    const request = ++latest;
    if (!quiet) setLoading(true);
    try {
      const current = await getPatrolDigest(PATROL_DIGEST_DEFAULT_DAYS);
      if (request !== latest) return;
      if (!current) throw new Error('Pulse returned an empty summary.');
      setDigest(current);
      setError('');
    } catch (cause) {
      if (request !== latest) return;
      if (isPatrolReadUnavailable(cause)) setDigest(null);
      setError(formatDigestError(cause));
    } finally {
      if (request === latest) {
        setLoading(false);
        if (initial) {
          initial = false;
          props.onInitialLoad?.();
        }
      }
    }
  };

  onMount(() => {
    void load();
    const refresh = () => {
      if (document.visibilityState === 'visible') void load(true);
    };
    const timer = window.setInterval(refresh, REFRESH_INTERVAL_MS);
    document.addEventListener('visibilitychange', refresh);
    onCleanup(() => {
      latest++;
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', refresh);
    });
  });

  const windowLabel = createMemo(() => {
    const current = digest();
    if (!current) return `Last ${PATROL_DIGEST_DEFAULT_DAYS} days`;
    if (!current.window.history_complete) {
      const since = current.window.history_since && formatWindowDate(current.window.history_since);
      return since
        ? `Last ${current.window.days} days. Runs since ${since} (older runs are no longer kept)`
        : `Last ${current.window.days} days (partial run history)`;
    }
    return `Last ${current.window.days} days`;
  });

  const tiles = createMemo(() => {
    const current = digest();
    return current ? buildDigestTiles(current, props.effectiveAutonomyMode, now()) : [];
  });

  const pendingCount = createMemo(() => digest()?.actions.pending ?? 0);
  const failedRuns = () => digest()?.runs.failed ?? 0;
  const emptyHistory = () => {
    const current = digest();
    if (!current || current.runs.total) return '';
    return current.window.history_complete
      ? `Patrol has not run in the last ${current.window.days} days`
      : 'No runs in the available history.';
  };

  return (
    <section
      class="@container overflow-hidden rounded-lg border border-border bg-surface wrap-anywhere"
      aria-labelledby="patrol-weekly-digest-title"
    >
      <div class="flex items-center justify-between gap-3 border-b border-border bg-surface-alt px-3 py-2 sm:px-4">
        <div>
          <h2 id="patrol-weekly-digest-title" class="text-sm font-semibold text-base-content">
            AI checks this week
          </h2>
          <p class="text-xs leading-5 text-muted">
            {windowLabel()}.{' '}
            <Show when={failedRuns() > 0}>
              <span class="font-medium text-amber-700 dark:text-amber-300">
                {plural(failedRuns(), 'run')} failed.
              </span>
            </Show>
          </p>
        </div>
        <Button
          variant="secondary"
          size="sm"
          class="min-h-11 min-w-11 shrink-0 gap-1.5 sm:min-h-0 sm:min-w-0"
          onClick={() => void load()}
          disabled={loading()}
          aria-label="Refresh this week's summary"
        >
          <RefreshIcon
            class={`h-4 w-4 ${loading() ? 'motion-safe:animate-spin' : ''}`}
            aria-hidden="true"
          />
          <span class="hidden sm:inline">Refresh</span>
        </Button>
      </div>

      <div aria-live="polite">
        <Show when={error()}>
          {(message) => (
            <div
              role="alert"
              class="m-3 flex flex-wrap items-center justify-between gap-2 rounded-md border border-red-200 bg-red-50 p-3 text-sm text-red-800 dark:border-red-800/60 dark:bg-red-950/30 dark:text-red-200"
            >
              <div class="min-w-0 flex-[1_1_13rem]">
                <p class="font-semibold">
                  {digest()
                    ? 'Refresh failed. Showing the last available summary.'
                    : "This week's summary is unavailable"}
                </p>
                <p class="mt-1 text-xs leading-5">{message()}</p>
              </div>
              <Button
                variant="secondary"
                size="sm"
                class="min-h-11 shrink-0 sm:min-h-0"
                disabled={loading()}
                onClick={() => void load()}
              >
                {loading() ? 'Retrying…' : 'Retry'}
              </Button>
            </div>
          )}
        </Show>

        <Show when={loading() && !digest()}>
          <p role="status" class="px-4 py-8 text-center text-sm text-muted">
            Adding up this week…
          </p>
        </Show>
        <Show when={emptyHistory()}>
          {(message) => <p class="px-3 py-3 text-sm text-muted sm:px-4">{message()}</p>}
        </Show>
        <Show when={tiles().some((tile) => tile.visible)}>
          <dl class="divide-y divide-border">
            <Index each={tiles()}>
              {(tile) => (
                <div
                  hidden={!tile().visible}
                  class="flex flex-wrap items-baseline justify-between gap-x-3 px-3 py-2 sm:px-4 @xl:grid @xl:grid-cols-[8rem_6rem_minmax(0,1fr)]"
                  data-digest-tile={tile().id}
                >
                  <Show when={tile().visible}>
                    <dt class="text-sm font-medium text-base-content">{tile().label}</dt>
                    <dd
                      class={`text-sm font-semibold tabular-nums ${
                        tile().tone === 'attention'
                          ? 'text-amber-700 dark:text-amber-300'
                          : tile().tone === 'positive' && !error()
                            ? 'text-emerald-700 dark:text-emerald-300'
                            : 'text-base-content'
                      }`}
                    >
                      {tile().value}
                    </dd>
                    <dd class="min-w-0 basis-full text-xs leading-5 text-muted @xl:text-sm">
                      <For each={tile().details}>{(line) => <span>{line} </span>}</For>
                      <Show when={tile().id === 'actions' && pendingCount() > 0}>
                        <div>
                          <ButtonLink
                            href="/actions"
                            variant="secondary"
                            size="sm"
                            class="mt-1 min-h-11 max-w-full whitespace-normal sm:min-h-0"
                          >
                            {plural(pendingCount(), 'fix', 'fixes')} waiting for your approval
                          </ButtonLink>
                        </div>
                      </Show>
                    </dd>
                  </Show>
                </div>
              )}
            </Index>
          </dl>
        </Show>
      </div>
    </section>
  );
}

export default PatrolWeeklyDigestCard;
