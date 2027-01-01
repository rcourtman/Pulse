import { focusIfLost, keepButtonFocus } from '@/utils/focusIfLost';
import {
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  onCleanup,
  onMount,
  Show,
  type Accessor,
} from 'solid-js';

import { AlertsAPI } from '@/api/alerts';
import { Button } from '@/components/shared/Button';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanWriteAlertPolicy } from '@/stores/sessionSettingsCapabilities';
import type { DeadManStatus } from '@/types/alerts';
import {
  getDeadManPingUrlIssue,
  MAX_DEAD_MAN_PING_URL_LENGTH,
} from '@/utils/alertDeadManPresentation';
import { getOrgID } from '@/utils/apiClient';
import { formatRelativeTime } from '@/utils/format';
import { logger } from '@/utils/logger';
import { getServerClockOffsetMs, useRelativeTimeNow } from '@/utils/relativeTimeClock';

interface AlertDeadManDestinationSectionProps {
  pingUrl: Accessor<string>;
  setPingUrl: (value: string) => void;
  setHasUnsavedChanges: (value: boolean) => void;
  savedConfigured?: Accessor<boolean>;
  statusRefreshVersion?: Accessor<number>;
  canWrite?: boolean;
}

const REDACTED_PING_URL = '***REDACTED***';
// Pulse pings the watchdog every minute, so a status read once at mount goes
// stale while the panel stays open.
export const DEAD_MAN_STATUS_POLL_MS = 30_000;
// A read pending this long at a poll tick counts as a full interval old. The
// slack absorbs timer jitter: the next tick can land a few milliseconds short
// of a full interval after the read the previous tick started.
const DEAD_MAN_STATUS_STALE_MS = DEAD_MAN_STATUS_POLL_MS - 1_000;
// Allow an ordinary background read time to settle. Starting another request
// does not make the last received snapshot current.
const DEAD_MAN_STATUS_READ_OVERDUE_MS = 2 * DEAD_MAN_STATUS_POLL_MS;

const mutedStatusClass = 'bg-surface text-muted ring-1 ring-inset ring-border';
const warningStatusClass = 'bg-amber-100 text-amber-900 dark:bg-amber-900/25 dark:text-amber-100';
const dangerStatusClass = 'bg-red-100 text-red-900 dark:bg-red-900/25 dark:text-red-100';

const statusPresentation: Record<DeadManStatus['state'], { label: string; class: string }> = {
  disabled: {
    label: 'Not configured',
    class: mutedStatusClass,
  },
  starting: {
    label: 'Starting',
    class: 'bg-blue-100 text-blue-800 dark:bg-blue-900/25 dark:text-blue-100',
  },
  healthy: {
    label: 'Heartbeat healthy',
    class: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/25 dark:text-emerald-100',
  },
  delivery_failed: {
    label: 'Delivery failing',
    class: warningStatusClass,
  },
  monitor_stalled: {
    label: 'Monitoring stalled',
    class: dangerStatusClass,
  },
  misconfigured: {
    label: 'Configuration invalid',
    class: dangerStatusClass,
  },
  configuration_unavailable: {
    label: 'Configuration unavailable',
    class: dangerStatusClass,
  },
};

const readPresentation = {
  checking: { label: 'Checking status…', class: mutedStatusClass },
  overdue: { label: 'Status read overdue', class: warningStatusClass },
  unavailable: { label: 'Status unavailable', class: warningStatusClass },
};
const oldHeartbeat = { label: 'No recent heartbeat', class: warningStatusClass };

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

const isTimestamp = (value: unknown): value is string =>
  typeof value === 'string' && Date.parse(value) > 0;

// Match the watchdog's UTC timestamps regardless of the browser's time zone.
const watchdogTimeUtc = (timestamp: string) =>
  `${new Date(timestamp).toISOString().slice(0, 19).replace('T', ' ')} UTC`;

export function formatInterruptionDuration(durationSeconds: number): string {
  const totalMinutes = Math.max(1, Math.round(durationSeconds / 60));
  if (totalMinutes < 60) return `${totalMinutes} min`;
  if (totalMinutes < 1_440) {
    const hours = Math.floor(totalMinutes / 60);
    const minutes = totalMinutes % 60;
    return minutes > 0 ? `${hours}h ${minutes}m` : `${hours}h`;
  }
  const days = Math.floor(totalMinutes / 1_440);
  const hours = Math.floor((totalMinutes % 1_440) / 60);
  return hours > 0 ? `${days}d ${hours}h` : `${days}d`;
}

const isCount = (value: unknown): value is number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= 0;

function isWatchdogStatus(value: unknown): value is DeadManStatus {
  if (
    !isRecord(value) ||
    typeof value.configured !== 'boolean' ||
    typeof value.state !== 'string' ||
    !Object.hasOwn(statusPresentation, value.state) ||
    !isCount(value.heartbeatIntervalSeconds) ||
    value.heartbeatIntervalSeconds === 0 ||
    !isCount(value.recommendedGraceSeconds) ||
    value.recommendedGraceSeconds === 0 ||
    !isCount(value.consecutiveFailures)
  ) {
    return false;
  }

  const { lastSuccessAt, lastMonitoringProgress, lastAttemptAt, lastError, lastInterruption } =
    value;
  if (
    ((value.state === 'healthy' || lastSuccessAt !== undefined) && !isTimestamp(lastSuccessAt)) ||
    (lastMonitoringProgress !== undefined && !isTimestamp(lastMonitoringProgress)) ||
    (lastAttemptAt !== undefined && !isTimestamp(lastAttemptAt)) ||
    (lastError !== undefined && typeof lastError !== 'string')
  ) {
    return false;
  }

  return (
    lastInterruption === undefined ||
    (isRecord(lastInterruption) &&
      isTimestamp(lastInterruption.from) &&
      isTimestamp(lastInterruption.to) &&
      isCount(lastInterruption.durationSeconds) &&
      typeof lastInterruption.cleanShutdown === 'boolean')
  );
}

export function AlertDeadManDestinationSection(props: AlertDeadManDestinationSectionProps) {
  // Mirrors PUT /api/alerts/deadman/config (`requireAlertPolicyManager` + `monitoring:write`).
  const canWrite = () =>
    (props.canWrite ?? (!presentationPolicyIsReadOnly() && sessionCanWriteAlertPolicy())) === true;
  const inputId = `alert-deadman-url-${createUniqueId()}`;
  let input: HTMLInputElement | undefined;
  const titleId = `${inputId}-title`;
  const helpId = `${inputId}-help`;
  const pendingId = `${inputId}-pending`;
  const errorId = `${inputId}-error`;
  const org = getOrgID() || 'default';
  const requestOptions = { expectedOrgID: org, retry: false, cache: 'no-store' as const };
  const [statusRead, setStatusRead] = createSignal({
    snapshot: null as DeadManStatus | null,
    checkedAt: Date.now(),
    failed: false,
  });
  const status = () => statusRead().snapshot;
  // A disabled check can still have a recorded interruption or a previous reading.
  const readings = createMemo(() => {
    const snapshot = status();
    if (
      snapshot?.state === 'disabled' &&
      !snapshot.lastSuccessAt &&
      !snapshot.lastAttemptAt &&
      !snapshot.lastMonitoringProgress &&
      !snapshot.lastInterruption &&
      !snapshot.consecutiveFailures
    ) {
      return null;
    }
    return snapshot;
  });
  const [loading, setLoading] = createSignal(false);
  const [showUrl, setShowUrl] = createSignal(false);
  const [sawStoredUrl, setSawStoredUrl] = createSignal(false);

  // The status read has no timeout. Every read gets a sequence number, and a
  // read's outcome applies only when it is newer than the last read that
  // settled: a success records a fresh snapshot, a failure keeps the last
  // snapshot but marks the read unavailable. A slow or hung read cannot overwrite a newer
  // outcome or block later reads, and reads slower than the poll interval
  // still land in order. A background read waits while the newest read is
  // younger than one poll interval (less a second of timer slack); a Refresh
  // still pending at such a poll counts as stalled and frees the button.
  // Nothing applies after the panel unmounts or after an organization switch.
  let latestStarted = 0;
  let latestSettled = 0;
  let pendingSince: number | undefined;
  let foregroundRequest = 0;
  let foregroundSince = 0;
  let disposed = false;
  const isCurrentReader = () => !disposed && (getOrgID() || 'default') === org;
  onCleanup(() => {
    disposed = true;
  });
  const loadStatus = async (background = false, force = false) => {
    if (!isCurrentReader()) return;
    const startedAt = Date.now();
    if (background) {
      if (loading() && startedAt - foregroundSince >= DEAD_MAN_STATUS_STALE_MS) {
        setLoading(false);
      }
      if (pendingSince !== undefined && startedAt - pendingSince < DEAD_MAN_STATUS_STALE_MS) {
        return;
      }
    } else if (!force && loading()) {
      return;
    }
    const request = ++latestStarted;
    pendingSince = startedAt;
    if (!background) {
      foregroundRequest = request;
      foregroundSince = startedAt;
      setLoading(true);
    }
    try {
      const next = await AlertsAPI.getDeadManStatus(requestOptions);
      if (!isCurrentReader() || request < latestSettled) return;
      // HTTP success alone cannot replace the last confirmed watchdog evidence.
      if (!isWatchdogStatus(next)) throw new Error('Unexpected external watchdog status response');
      latestSettled = request;
      setStatusRead({ snapshot: next, checkedAt: Date.now(), failed: false });
    } catch (error) {
      if (!isCurrentReader() || request < latestSettled) return;
      latestSettled = request;
      logger.error('Failed to load external watchdog status', error);
      setStatusRead((previous) => ({ ...previous, failed: true }));
    } finally {
      if (isCurrentReader()) {
        if (request === latestStarted) pendingSince = undefined;
        // A Refresh is answered by its own read or by any newer one.
        if (request >= foregroundRequest) setLoading(false);
      }
    }
  };

  // Last success and Monitor progress keep aging on the shared clock, and the
  // status is re-read in the background so a moving age never describes a
  // heartbeat that has since been sent.
  const now = useRelativeTimeNow();
  onMount(() => {
    void loadStatus();
    const timer = setInterval(() => void loadStatus(true), DEAD_MAN_STATUS_POLL_MS);
    onCleanup(() => clearInterval(timer));
  });

  let lastRefreshVersion: number | undefined;
  createEffect(() => {
    const version = props.statusRefreshVersion?.();
    if (version === undefined) return;
    if (lastRefreshVersion === undefined) {
      lastRefreshVersion = version;
      return;
    }
    if (version === lastRefreshVersion) return;
    lastRefreshVersion = version;
    void loadStatus(false, true);
  });

  const readIssue = createMemo(() => {
    const { checkedAt, failed } = statusRead();
    if (failed) return 'unavailable';
    // Subscribe to the shared tick so overdue reads update while mounted, but
    // measure elapsed read age on the local clock so a server wall-clock offset
    // never marks a fresh read overdue or hides a stalled read.
    const localNow = now() - getServerClockOffsetMs();
    if (localNow - checkedAt >= DEAD_MAN_STATUS_READ_OVERDUE_MS) return 'overdue';
    return null;
  });
  const heartbeatOverdue = (snapshot: DeadManStatus) =>
    snapshot.state === 'healthy' &&
    now() - Date.parse(snapshot.lastSuccessAt ?? '') >= snapshot.recommendedGraceSeconds * 1_000;

  const presentation = createMemo(() => {
    const issue = readIssue();
    if (issue) return readPresentation[issue];
    const snapshot = status();
    if (!snapshot) return readPresentation.checking;
    // Reading status is not a heartbeat. Don't keep reporting a healthy
    // heartbeat past Pulse's recommended grace if the sender hasn't advanced it.
    if (heartbeatOverdue(snapshot)) {
      return oldHeartbeat;
    }
    return statusPresentation[snapshot.state];
  });
  const hasStoredUrl = () => props.pingUrl() === REDACTED_PING_URL;
  const hasSavedUrl = () => (props.savedConfigured ? props.savedConfigured() : sawStoredUrl());
  createEffect(() => {
    if (hasStoredUrl()) {
      setSawStoredUrl(true);
      setShowUrl(false);
    } else if (props.savedConfigured && !props.savedConfigured()) {
      setSawStoredUrl(false);
    }
  });
  const inputValue = () => (hasStoredUrl() ? '' : props.pingUrl());
  const urlIssue = createMemo(() => getDeadManPingUrlIssue(props.pingUrl()));
  const pendingRemoval = createMemo(
    () => hasSavedUrl() && !hasStoredUrl() && inputValue().trim() === '',
  );
  const pendingReplacement = createMemo(
    () => hasSavedUrl() && !hasStoredUrl() && inputValue().trim() !== '',
  );

  return (
    <SettingsPanel
      id="external-watchdog"
      titleId={titleId}
      title="External watchdog"
      action={
        <div class="flex flex-wrap items-center gap-2">
          <span
            role="status"
            class={`rounded-full px-2.5 py-1 text-xs font-semibold ${presentation().class}`}
          >
            {presentation().label}
          </span>
          <Button
            variant="outline"
            size="xs"
            disabled={loading()}
            aria-busy={loading()}
            onClick={(event) => void keepButtonFocus(event.currentTarget, () => loadStatus())}
          >
            {loading() ? 'Refreshing…' : 'Refresh'}
          </Button>
        </div>
      }
      class="min-w-0 scroll-mt-24"
    >
      <div class="space-y-4">
        <Show when={status()?.state === 'monitor_stalled'}>
          <p class="rounded-md border border-border bg-surface-alt px-3 py-2 text-xs leading-5 text-base-content">
            Delivery is unconfirmed. Check the watchdog for the failure signal and any alerts. Last
            success only confirms a healthy ping.
          </p>
        </Show>

        <div>
          <label for={inputId} class="mb-1.5 block text-sm font-medium text-base-content">
            Healthchecks-compatible success ping URL
          </label>
          <div class="flex min-w-0 gap-2">
            <input
              ref={input}
              id={inputId}
              type={showUrl() ? 'text' : 'password'}
              value={inputValue()}
              disabled={!canWrite()}
              maxLength={MAX_DEAD_MAN_PING_URL_LENGTH}
              spellcheck={false}
              // Browsers ignore "off" on a masked field and fill in the saved Pulse
              // login, which then reads as an unsaved change nobody made.
              autocomplete="new-password"
              placeholder={
                !canWrite()
                  ? hasStoredUrl() || hasSavedUrl()
                    ? 'Configured'
                    : 'Not configured'
                  : hasStoredUrl()
                    ? 'Replace URL'
                    : 'https://…'
              }
              aria-invalid={canWrite() && urlIssue() ? 'true' : undefined}
              aria-describedby={[
                canWrite() && urlIssue() && errorId,
                canWrite() && (pendingRemoval() || pendingReplacement()) && pendingId,
                helpId,
              ]
                .filter(Boolean)
                .join(' ')}
              class={`min-w-0 flex-1 rounded-md border bg-surface px-3 py-2 font-mono text-sm text-base-content shadow-xs focus:outline-hidden focus:ring-2 disabled:cursor-not-allowed disabled:opacity-60 ${
                canWrite() && urlIssue()
                  ? 'border-red-400 focus:border-red-500 focus:ring-red-500/20 dark:border-red-700'
                  : 'border-border focus:border-blue-500 focus:ring-blue-500/20'
              }`}
              onInput={(event) => {
                if (!canWrite()) return;
                props.setPingUrl(event.currentTarget.value);
                props.setHasUnsavedChanges(true);
              }}
            />
            <Show when={canWrite()}>
              <Show
                when={!hasStoredUrl()}
                fallback={
                  <button
                    type="button"
                    class="min-h-11 shrink-0 rounded-md border border-red-300 px-3 py-2 text-sm font-medium text-red-700 hover:bg-red-50 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-red-500 sm:min-h-0 dark:border-red-800 dark:text-red-300 dark:hover:bg-red-950/25"
                    onClick={() => {
                      props.setPingUrl('');
                      props.setHasUnsavedChanges(true);
                      focusIfLost(() => input);
                    }}
                  >
                    Remove
                  </button>
                }
              >
                <Button
                  variant="outline"
                  size="settingsAction"
                  aria-pressed={showUrl()}
                  onClick={() => setShowUrl((value) => !value)}
                >
                  {showUrl() ? 'Hide' : 'Show'}
                </Button>
              </Show>
            </Show>
          </div>
          <Show when={canWrite() && urlIssue() ? urlIssue() : null}>
            {(issue) => (
              <div
                id={errorId}
                role="alert"
                data-testid="deadman-url-error"
                class="mt-2 flex flex-col gap-2 rounded-md border border-red-200 bg-red-50 px-3 py-2 text-xs leading-5 text-red-800 sm:flex-row sm:items-center sm:justify-between dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-200"
              >
                <span class="min-w-0 flex-1">{issue().message}</span>
                <Show when={issue().suggestedUrl && issue().actionLabel}>
                  <button
                    type="button"
                    class="inline-flex min-h-11 shrink-0 items-center justify-center rounded-md border border-red-300 bg-surface px-2.5 py-1 text-xs font-medium text-red-800 hover:bg-red-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-red-500 sm:min-h-0 dark:border-red-800 dark:text-red-200 dark:hover:bg-red-950/50"
                    onClick={() => {
                      const suggested = issue().suggestedUrl;
                      if (!canWrite() || !suggested) return;
                      props.setPingUrl(suggested);
                      props.setHasUnsavedChanges(true);
                      focusIfLost(() => input);
                    }}
                  >
                    {issue().actionLabel}
                  </button>
                </Show>
              </div>
            )}
          </Show>
          <Show when={canWrite() && (pendingRemoval() || pendingReplacement())}>
            <div
              data-testid="deadman-pending-change"
              class="mt-2 flex flex-col gap-2 rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs leading-5 text-amber-900 sm:flex-row sm:items-center sm:justify-between dark:border-amber-800 dark:bg-amber-950/30 dark:text-amber-100"
            >
              <span id={pendingId} class="min-w-0 flex-1">
                {pendingRemoval()
                  ? 'Saving removes the URL. Pause the old check separately.'
                  : 'Saving replaces the URL. Pause the old check separately.'}
              </span>
              <button
                type="button"
                class="inline-flex min-h-11 shrink-0 items-center justify-center rounded-md border border-amber-400 bg-surface px-2.5 py-1 text-xs font-medium text-amber-900 hover:bg-amber-100 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-amber-500 sm:min-h-0 dark:border-amber-700 dark:text-amber-100 dark:hover:bg-amber-950/50"
                onClick={() => {
                  if (!canWrite()) return;
                  props.setPingUrl(REDACTED_PING_URL);
                  setShowUrl(false);
                  focusIfLost(() => input);
                }}
              >
                Keep saved URL
              </button>
            </div>
          </Show>
          <p id={helpId} class="mt-2 text-xs leading-5 text-muted">
            <Show
              when={hasStoredUrl()}
              fallback={
                <>
                  Use a watchdog on another machine to detect Pulse outages. Set it to expect a ping
                  every minute with a three-minute grace period.
                </>
              }
            >
              Pulse checks in every minute. Allow a three-minute grace period.
              <Show when={canWrite()}> Removing the URL won’t pause the remote check.</Show>
            </Show>
          </p>
        </div>

        <Show when={readIssue()}>
          <p class="text-xs leading-5 text-muted">
            <Show when={status()} fallback="No watchdog status received yet.">
              {(lastKnown) =>
                heartbeatOverdue(lastKnown())
                  ? 'Last known status: Heartbeat healthy when reported. No recent heartbeat.'
                  : `Last known status: ${statusPresentation[lastKnown().state].label}.`
              }
            </Show>
          </p>
        </Show>

        <Show when={readings()}>
          {(current) => (
            <div class="grid gap-3 rounded-md border border-border bg-page p-3 text-xs sm:grid-cols-2 lg:grid-cols-4">
              <div>
                <div class="font-medium text-muted">Last success</div>
                <div class="mt-1 text-base-content">
                  <Show when={current().lastSuccessAt} fallback="Never">
                    {(timestamp) => (
                      <time datetime={timestamp()} title={watchdogTimeUtc(timestamp())}>
                        {formatRelativeTime(timestamp(), { emptyText: 'Never', now: now() })}
                      </time>
                    )}
                  </Show>
                </div>
                <Show when={current().lastAttemptAt}>
                  {(timestamp) => (
                    <div class="mt-2 flex flex-wrap gap-x-1.5">
                      <div class="font-medium text-muted">Last ping attempt</div>
                      <time class="text-base-content" datetime={timestamp()}>
                        {watchdogTimeUtc(timestamp())}
                      </time>
                    </div>
                  )}
                </Show>
              </div>
              <div>
                <div class="font-medium text-muted">Monitor progress</div>
                <div class="mt-1 text-base-content">
                  <Show when={current().lastMonitoringProgress} fallback="Waiting">
                    {(timestamp) => (
                      <time datetime={timestamp()} title={watchdogTimeUtc(timestamp())}>
                        {formatRelativeTime(timestamp(), { emptyText: 'Waiting', now: now() })}
                      </time>
                    )}
                  </Show>
                </div>
              </div>
              <div>
                <div class="font-medium text-muted">Consecutive failures</div>
                <div class="mt-1 text-base-content">{current().consecutiveFailures}</div>
              </div>
              <div>
                <div class="font-medium text-muted">Last interruption</div>
                <div class="mt-1 text-base-content">
                  <Show when={current().lastInterruption} fallback="None recorded">
                    {(gap) => (
                      <>
                        <div>
                          {formatInterruptionDuration(gap().durationSeconds)} (
                          {gap().cleanShutdown ? 'clean restart' : 'unexpected stop'})
                        </div>
                        <div class="mt-1.5 text-muted">
                          {gap().cleanShutdown ? 'Stopped: ' : 'Last known progress: '}
                          <time datetime={gap().from}>{watchdogTimeUtc(gap().from)}</time>
                        </div>
                        <div class="mt-1 text-muted">
                          Restarted: <time datetime={gap().to}>{watchdogTimeUtc(gap().to)}</time>
                        </div>
                      </>
                    )}
                  </Show>
                </div>
              </div>
            </div>
          )}
        </Show>

        <Show when={status()?.lastError}>
          {(message) => (
            <p class="rounded-md border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-700 dark:bg-amber-950/25 dark:text-amber-100">
              {message()}
            </p>
          )}
        </Show>

        <details class="text-xs leading-5 text-muted">
          <summary class="min-h-11 w-fit cursor-pointer rounded-xs py-3 font-medium text-base-content hover:underline focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 sm:py-1">
            What Pulse sends
          </summary>
          <div class="mt-2 space-y-2">
            <p>
              Pings contain only Pulse health and UTC timestamps, never system names, alert contents
              or credentials.
            </p>
            <p>
              Pulse tries to send <code>/fail</code> if monitoring stalls. One stuck system won’t
              trigger it while other checks keep finishing. Examples of a polling stall include
            </p>
            <ul class="list-disc space-y-1 pl-5">
              <li>
                A check runs more than two minutes past its time limit and no other check has
                finished since it started.
              </li>
              <li>
                Due checks wait for the same time limit plus two minutes without a worker picking up
                or returning work, even if another worker still holds an older assignment.
              </li>
            </ul>
            <p>
              After a restart, Pulse reports gaps of two minutes or more to the watchdog and records
              them in alert history.
            </p>
          </div>
        </details>
      </div>
    </SettingsPanel>
  );
}
