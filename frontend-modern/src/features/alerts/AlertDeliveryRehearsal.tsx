import { focusIfLost, keepButtonFocus } from '@/utils/focusIfLost';
import {
  batch,
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  For,
  onCleanup,
  onMount,
  Show,
  untrack,
} from 'solid-js';
import { createStore, reconcile, unwrap } from 'solid-js/store';
import {
  NotificationsAPI,
  type DeliveryRehearsal,
  type RehearsalOutcome,
  type RehearsalStatus,
  type Webhook,
} from '@/api/notifications';
import { Button } from '@/components/shared/Button';
import { CalloutCard } from '@/components/shared/CalloutCard';
import { StatusIndicatorBadge } from '@/components/shared/StatusIndicatorBadge';
import { TechnicalDetailsDisclosure } from '@/components/shared/TechnicalDetailsDisclosure';
import type { StatusIndicatorVariant } from '@/utils/status';
import { FormSelect } from '@/components/shared/FormSelect';
import { formControl, formField, formLabel } from '@/components/shared/Form';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import {
  getAlertDeliveryLogDiagnosis,
  isPartialEmailDelivery,
  isUnretriedDeliveryFailure,
  PARTIAL_EMAIL_LABEL,
} from '@/utils/alertDestinationsPresentation';
import {
  formatAlertSeverityLabel,
  getAlertSeverityBadgeClass,
} from '@/utils/alertSeverityPresentation';
import { sessionCanWriteSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanAccessAlertDestinations } from '@/stores/sessionSettingsCapabilities';
import { getOrgID } from '@/utils/apiClient';
import type { DeliveryLogDestinationTarget } from './AlertDeliveryLogCard';

function formatRehearsalTimestamp(value?: string): string | null {
  if (!value || value.trim().startsWith('0001-')) return null;
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime()) || parsed.getUTCFullYear() <= 1) return null;
  return parsed.toLocaleString();
}

const outcomeLabels: Record<RehearsalStatus, string> = {
  not_started: 'Not started',
  pending: 'Pending',
  deferred: 'Deferred',
  passed: 'Passed',
  failed: 'Failed',
  suppressed: 'Suppressed',
  unavailable: 'Unavailable',
};
const outcomeVariants: Record<RehearsalStatus, StatusIndicatorVariant> = {
  not_started: 'muted',
  pending: 'info',
  deferred: 'info',
  passed: 'success',
  failed: 'danger',
  suppressed: 'muted',
  unavailable: 'danger',
};

function OutcomeBadge(props: { outcome: RehearsalOutcome }) {
  // One refused address fails the check even when the relay accepted mail for others.
  const partial = () => isPartialEmailDelivery(props.outcome);
  return (
    <StatusIndicatorBadge
      variant={partial() ? 'warning' : outcomeVariants[props.outcome.status]}
      label={partial() ? PARTIAL_EMAIL_LABEL : outcomeLabels[props.outcome.status]}
      title={props.outcome.message}
      dot
    />
  );
}

const WEBHOOK_DESTINATION_PREFIX = 'webhook:';

interface ResolvedRehearsalDestination {
  type: DeliveryLogDestinationTarget['type'] | undefined;
  status: 'active' | 'disabled' | 'removed' | 'unknown';
  target: DeliveryLogDestinationTarget | null;
}

function rehearsalDestinationType(destination: DeliveryRehearsal['destinations'][number]) {
  // A webhook named Email is still a webhook, even without settings access.
  if (destination.id.startsWith(WEBHOOK_DESTINATION_PREFIX)) return 'webhook';
  if (destination.name === 'Email') return 'email';
  if (destination.name === 'Apprise') return 'apprise';
  return undefined;
}

function resolveRehearsalDestination(
  destination: DeliveryRehearsal['destinations'][number],
  options: {
    destinationsAvailable?: boolean;
    webhooks?: readonly Webhook[];
    emailEnabled?: boolean;
    appriseEnabled?: boolean;
  },
): ResolvedRehearsalDestination {
  const type = rehearsalDestinationType(destination);
  if (options.destinationsAvailable !== true) {
    return { type, status: 'unknown', target: null };
  }
  if (type === 'webhook') {
    const webhookId = destination.id.slice(WEBHOOK_DESTINATION_PREFIX.length);
    const webhook = options.webhooks?.find((candidate) => candidate.id === webhookId);
    if (webhook) {
      return {
        type,
        status: webhook.enabled ? 'active' : 'disabled',
        target: {
          type,
          sectionId: 'webhook-notifications',
          webhookId: webhook.id,
        },
      };
    }
    return { type, status: 'removed', target: null };
  }
  if (type === 'email') {
    return {
      type,
      status: options.emailEnabled === false ? 'disabled' : 'active',
      target: { type, sectionId: 'email-notifications' },
    };
  }
  if (type === 'apprise') {
    return {
      type,
      status: options.appriseEnabled === false ? 'disabled' : 'active',
      target: { type, sectionId: 'apprise-notifications' },
    };
  }
  return { type, status: 'unknown', target: null };
}

const isFailedOutcome = (status: RehearsalStatus): boolean =>
  status === 'failed' || status === 'unavailable';
const isAttentionOutcome = (status: RehearsalStatus): boolean =>
  isFailedOutcome(status) || status === 'suppressed';
// The collapsed result counts each destination once. A complete failure
// takes precedence over a partial send on the other phase.
function failureSummary(checks: RehearsalOutcome[][]) {
  let failed = 0;
  let partial = 0;
  for (const outcomes of checks) {
    const errors = outcomes.filter((outcome) => isFailedOutcome(outcome.status));
    if (!errors.length) continue;
    if (errors.every(isPartialEmailDelivery)) partial++;
    else failed++;
  }
  return [failed && `${failed} failed`, partial && `${partial} partial`]
    .filter(Boolean)
    .join(' · ');
}

const DEFINITE_REJECTION_FALLBACKS: Record<number, string> = {
  400: 'Choose a valid rehearsal level and tags.',
  401: 'Sign in again to change delivery rehearsals.',
  403: 'You do not have permission to change delivery rehearsals.',
  404: 'Delivery rehearsal not found.',
  409: 'Finish the current delivery rehearsal before starting another.',
};

// Definite 4xx rejections (excluding 408/429 timeouts/throttles) prove the
// server did not admit a new rehearsal for the pending idempotency ID.
function definiteRehearsalRejection(error: unknown): { status: number; message: string } | null {
  const status =
    error && typeof error === 'object' && 'status' in error && typeof error.status === 'number'
      ? error.status
      : undefined;
  if (status === undefined || !(status in DEFINITE_REJECTION_FALLBACKS)) return null;
  const raw = error instanceof Error ? error.message.trim() : '';
  const message = raw
    ? `${raw.charAt(0).toUpperCase()}${raw.slice(1)}${/[.!?]$/.test(raw) ? '' : '.'}`
    : DEFINITE_REJECTION_FALLBACKS[status];
  return { status, message };
}

function wasNotRetried(outcome?: RehearsalOutcome) {
  return outcome?.status === 'failed' && isUnretriedDeliveryFailure(outcome);
}

function rehearsalDiagnosis(outcome?: RehearsalOutcome, type?: string) {
  if (!outcome?.failureClass) return undefined;
  return getAlertDeliveryLogDiagnosis({ ...outcome, type });
}

function OutcomeDetails(props: {
  title: string;
  type?: string;
  outcome: RehearsalOutcome;
  hideMessage?: boolean;
  hideFailureClass?: boolean;
  guidance?: string;
}) {
  const partial = () => isPartialEmailDelivery(props.outcome);
  return (
    <div class="min-w-0 space-y-2">
      <h5 class="text-sm font-medium text-base-content">{props.title}</h5>
      <Show when={!props.hideMessage && !partial()}>
        <p class="break-words text-sm text-muted">{props.outcome.message}</p>
      </Show>
      <dl class="space-y-1 text-xs text-muted">
        <Show when={props.outcome.attempts > 0}>
          <div class="flex gap-2">
            <dt>Attempts</dt>
            <dd>{props.outcome.attempts}</dd>
          </div>
        </Show>
        <Show when={formatRehearsalTimestamp(props.outcome.nextAt)}>
          {(formatted) => (
            <div>
              <dt class="inline">Next eligible check: </dt>
              <dd class="inline">
                <time dateTime={props.outcome.nextAt}>{formatted()}</time>
              </dd>
            </div>
          )}
        </Show>
        <Show
          when={
            !partial() && !props.hideFailureClass && rehearsalDiagnosis(props.outcome, props.type)
          }
        >
          {(diagnosis) => (
            <div class="flex flex-wrap items-center gap-1.5">
              <dt class="inline">Failure category:</dt>
              <dd class="inline font-medium text-base-content">{diagnosis().label}</dd>
              <Show when={wasNotRetried(props.outcome)}>
                <span
                  class="inline-flex items-center rounded-sm border border-border px-1.5 py-0.5 text-[11px] font-medium leading-none text-base-content"
                  data-testid="rehearsal-not-retried"
                >
                  Not retried
                </span>
              </Show>
            </div>
          )}
        </Show>
      </dl>
      <Show when={props.guidance}>
        <p
          class="break-words text-xs leading-relaxed text-muted"
          data-testid="rehearsal-failure-guidance"
        >
          {props.guidance}
        </p>
      </Show>
      <Show when={props.outcome.diagnostic}>
        <p class="break-words rounded-sm bg-surface-alt p-2 text-xs leading-relaxed text-muted">
          {props.outcome.diagnostic}
        </p>
      </Show>
    </div>
  );
}

type RehearsalDestination = DeliveryRehearsal['destinations'][number];

function destinationNote({ firing, recovery }: RehearsalDestination, policy: RehearsalOutcome) {
  if (
    firing.status !== 'passed' &&
    firing.status !== 'not_started' &&
    firing.message !== policy.message
  )
    return { phase: 'firing' as const, label: 'Alert', outcome: firing };
  if (
    recovery.status !== 'passed' &&
    recovery.status !== 'not_started' &&
    recovery.message !== policy.message
  )
    return { phase: 'recovery' as const, label: 'Recovery', outcome: recovery };
  return undefined;
}

// A refusal on a later attempt does not rule out an earlier copy.
// Show the check for that refusal in the details, below the warning.
function immediateFix(outcome?: RehearsalOutcome, type?: string) {
  if (outcome && isPartialEmailDelivery(outcome)) return rehearsalDiagnosis(outcome, type)?.step;
  return outcome?.reason === 'delivery_failed' && wasNotRetried(outcome)
    ? rehearsalDiagnosis(outcome, type)?.step
    : undefined;
}

function DestinationResult(props: {
  destination: RehearsalDestination;
  previous?: RehearsalDestination;
  policy: RehearsalOutcome;
  summarized: (phase: 'firing' | 'recovery', status: RehearsalStatus) => boolean;
  id: string;
  resolved: ResolvedRehearsalDestination;
  onJumpToDestination?: (target: DeliveryLogDestinationTarget) => void;
}) {
  const note = () => destinationNote(props.destination, props.policy);
  const needsAttention = () =>
    isAttentionOutcome(props.destination.firing.status) ||
    isAttentionOutcome(props.destination.recovery.status) ||
    props.resolved.status === 'disabled';
  const jumpTarget = () =>
    needsAttention() && props.onJumpToDestination ? props.resolved.target : null;
  const inlineNote = () => {
    const current = note();
    if (!current) return;
    const { phase, outcome } = current;
    if (props.summarized(phase, outcome.status)) return;
    // Pending already covers the first attempt. Keep the exact queue
    // state in details and leave holds and retry advice visible.
    if (
      outcome.status === 'pending' &&
      !outcome.failureClass &&
      (outcome.reason === 'queue' || outcome.reason === 'sending')
    ) {
      return;
    }
    return current;
  };
  const partialNote = () => {
    const current = note();
    return current && isPartialEmailDelivery(current.outcome);
  };
  const noteDiagnosis = () => rehearsalDiagnosis(note()?.outcome, props.resolved.type);
  const guidance = (outcome: RehearsalOutcome) =>
    rehearsalDiagnosis(outcome, props.resolved.type)?.step;
  const inlineFix = () => immediateFix(note()?.outcome, props.resolved.type);
  // As in delivery activity, keep the first instruction in a run of
  // matching rows. Each destination still has its own cause and details.
  const repeated = createMemo(() => {
    const previous = props.previous;
    const fix = inlineFix();
    if (!previous || !fix) return false;
    const prior = destinationNote(previous, props.policy);
    return (
      prior?.phase === note()?.phase &&
      immediateFix(prior?.outcome, rehearsalDestinationType(previous)) === fix
    );
  });
  const detailGuidance = (phase: 'firing' | 'recovery') => {
    const outcome = props.destination[phase];
    const shared = partialNote() && isPartialEmailDelivery(outcome);
    if ((shared || note()?.phase === phase) && inlineFix() && !repeated()) return undefined;
    return guidance(outcome);
  };

  return (
    <li class="min-w-0 py-4" aria-labelledby={props.id}>
      <div class="grid min-w-0 grid-cols-2 items-start gap-x-4 gap-y-2 md:grid-cols-[minmax(0,1fr)_7rem_7rem]">
        <div class="col-span-2 min-w-0 md:col-span-1">
          <div class="flex items-start justify-between gap-3">
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <h4 id={props.id} class="min-w-0 break-words text-sm font-medium text-base-content">
                  {props.destination.name}
                </h4>
                <Show
                  when={props.resolved.status === 'disabled' || props.resolved.status === 'removed'}
                >
                  <span
                    data-testid="rehearsal-destination-state"
                    title={
                      props.resolved.status === 'removed'
                        ? 'This webhook is no longer configured.'
                        : 'This destination is currently turned off.'
                    }
                    class="inline-flex shrink-0 items-center rounded-sm border border-border bg-surface-alt px-1.5 py-0.5 text-[11px] font-medium leading-none text-muted"
                  >
                    {props.resolved.status === 'removed' ? 'Removed' : 'Disabled'}
                  </span>
                </Show>
              </div>
              <Show when={!partialNote() && noteDiagnosis()}>
                {(diagnosis) => (
                  <div class="mt-1.5 flex flex-wrap items-center gap-1.5 text-xs">
                    <Show when={!repeated() && wasNotRetried(note()?.outcome)}>
                      <span
                        class="inline-flex items-center rounded-sm border border-border px-1.5 py-0.5 text-[11px] font-medium leading-none text-base-content"
                        data-testid="rehearsal-not-retried"
                      >
                        Not retried
                      </span>
                    </Show>
                    <span class="font-medium text-red-700 dark:text-red-300">
                      {diagnosis().label}
                    </span>
                  </div>
                )}
              </Show>
            </div>
            <Show when={jumpTarget()}>
              {(target) => (
                <button
                  type="button"
                  data-testid="rehearsal-jump-destination"
                  aria-label={`Open settings for ${props.destination.name}`}
                  onClick={() => props.onJumpToDestination?.(target())}
                  class="inline-flex min-h-11 shrink-0 items-center rounded-xs text-xs font-medium text-blue-700 underline decoration-blue-700/40 underline-offset-2 transition hover:text-blue-800 hover:decoration-current focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-1 sm:min-h-0 dark:text-blue-300 dark:decoration-blue-300/40 dark:hover:text-blue-200 dark:focus-visible:ring-offset-surface"
                >
                  Open settings
                </button>
              )}
            </Show>
          </div>
          <Show when={repeated() ? undefined : inlineNote()}>
            {(reason) => (
              <p class="mt-1 break-words text-xs leading-relaxed text-muted">
                <Show when={!partialNote()}>
                  <span class="font-medium">{reason().label}: </span>
                </Show>
                {inlineFix() ?? reason().outcome.message}
              </p>
            )}
          </Show>
        </div>
        <div class="flex min-w-0 flex-col items-start gap-1">
          <span class="text-xs text-muted md:sr-only">Alert</span>
          <OutcomeBadge outcome={props.destination.firing} />
        </div>
        <div class="flex min-w-0 flex-col items-start gap-1">
          <span class="text-xs text-muted md:sr-only">Recovery</span>
          <OutcomeBadge outcome={props.destination.recovery} />
        </div>
      </div>
      <TechnicalDetailsDisclosure
        title="Delivery details"
        subtitle=""
        dataTestId={`${props.id}-details`}
        class="mt-2 text-muted"
        contentClass="mt-3 grid min-w-0 gap-4 border-t border-border pt-3 md:grid-cols-2"
        keepMounted
      >
        <OutcomeDetails
          type={props.resolved.type}
          title="Firing notification"
          outcome={props.destination.firing}
          guidance={detailGuidance('firing')}
          hideMessage={inlineNote()?.phase === 'firing'}
          hideFailureClass={Boolean(noteDiagnosis()) && !repeated() && note()?.phase === 'firing'}
        />
        <OutcomeDetails
          type={props.resolved.type}
          title="Recovery notification"
          outcome={props.destination.recovery}
          guidance={detailGuidance('recovery')}
          hideMessage={inlineNote()?.phase === 'recovery'}
          hideFailureClass={Boolean(noteDiagnosis()) && !repeated() && note()?.phase === 'recovery'}
        />
      </TechnicalDetailsDisclosure>
    </li>
  );
}

function retryDescription(outcome: RehearsalOutcome) {
  if (!outcome.failureClass || outcome.attempts < 1) return;
  const { status, reason } = outcome;
  if (status === 'suppressed' && reason === 'cancelled') return 'retries cancelled';
  if (
    (status === 'deferred' && reason === 'scheduled') ||
    (status === 'pending' && reason === 'retry')
  ) {
    return 'retrying automatically';
  }
}

function outcomeSummary(run: DeliveryRehearsal | null, phase: 'firing' | 'recovery') {
  const outcomes = run?.destinations.map((destination) => destination[phase]) ?? [];
  const shared = new Set<RehearsalStatus>();
  const totals: string[] = [];
  const order: RehearsalStatus[] = [
    'passed',
    'failed',
    'pending',
    'deferred',
    'suppressed',
    'unavailable',
    'not_started',
  ];
  for (const status of order) {
    const group = outcomes.filter((outcome) => outcome.status === status);
    if (!group.length) continue;
    if (status === 'failed') {
      totals.push(failureSummary(group.map((outcome) => [outcome])));
      continue;
    }
    // A deferred destination might be waiting for quiet hours or grouping.
    // Move a retry notice to the total only when it applies to the entire group.
    const retry = group.length > 1 && retryDescription(group[0]);
    if (
      retry &&
      group.every((o) => retryDescription(o) === retry && o.message === group[0].message)
    ) {
      shared.add(status);
      totals.push(`${group.length} ${retry}`);
    } else {
      totals.push(`${group.length} ${outcomeLabels[status].toLowerCase()}`);
    }
  }
  return { text: totals.join(' · '), shared };
}

function finishAdvice(run: DeliveryRehearsal): string {
  if (
    run.destinations.some(
      ({ firing }) => firing.status === 'pending' || firing.status === 'deferred',
    )
  ) {
    return 'Finishing cancels pending alerts.';
  }
  return run.destinations.some(
    ({ firing }) => firing.status === 'passed' || isPartialEmailDelivery(firing),
  )
    ? 'Check your inbox or service before sending recovery.'
    : 'Only destinations that accepted the alert can receive recovery.';
}

export function AlertDeliveryRehearsal(props: {
  hasUnsavedChanges?: () => boolean;
  requestedRehearsalID?: () => string | undefined;
  canWrite?: boolean;
  webhooks?: Webhook[];
  destinationsAvailable?: boolean;
  emailEnabled?: boolean;
  appriseEnabled?: boolean;
  onJumpToDestination?: (target: DeliveryLogDestinationTarget) => void;
}) {
  const inputID = `delivery-rehearsal-${createUniqueId()}`;
  // Mirrors POST /api/notifications/rehearsals and .../recover (`RequireOrgManager` + `settings:write`).
  const canWriteRehearsals = () =>
    (props.canWrite ??
      (!presentationPolicyIsReadOnly() &&
        sessionCanAccessAlertDestinations() &&
        sessionCanWriteSettings())) === true;
  const org = getOrgID() || 'default';
  const requestOptions = { expectedOrgID: org, retry: false } as const;
  const [historyRows, setHistoryRows] = createStore<DeliveryRehearsal[]>([]);
  const history = () => historyRows;
  const setHistory = (rows: DeliveryRehearsal[]) => setHistoryRows(reconcile(rows));
  const [selection, setSelection] = createStore<{ run: DeliveryRehearsal | null }>({ run: null });
  const selected = () => selection.run;
  const summary = createMemo(() => ({
    firing: outcomeSummary(selected(), 'firing'),
    recovery: outcomeSummary(selected(), 'recovery'),
  }));
  const setSelected = (run: DeliveryRehearsal | null) => {
    // A selected report must not mutate a history row when its identity changes.
    // Reconcile only within one run so its native disclosures survive polling.
    const snapshot = run ? structuredClone(unwrap(run)) : null;
    batch(() => {
      if (snapshot?.id !== selection.run?.id) setSelection('run', null);
      setSelection('run', reconcile(snapshot));
    });
  };
  const [level, setLevel] = createSignal<DeliveryRehearsal['level']>('warning');
  const [tags, setTags] = createSignal('');
  const [loading, setLoading] = createSignal(true);
  const [refreshing, setRefreshing] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [unavailable, setUnavailable] = createSignal(false);
  const [uncertainStart, setUncertainStart] = createSignal(false);
  const [expanded, setExpanded] = createSignal(false);
  let linkedRequestID: string | undefined;
  let lastRequestedID: string | undefined;
  let summaryElement: HTMLElement | undefined;
  let reportHeading: HTMLHeadingElement | undefined;
  let focusedLinkID: string | undefined;
  let pendingRequest: { id: string; level: DeliveryRehearsal['level']; tags: string[] } | undefined;
  let disposed = false;
  let readSequence = 0;
  let selectionVersion = 0;
  const current = () => !disposed && (getOrgID() || 'default') === org;
  const active = createMemo(() => history().find((run) => !run.recoveredAt));
  const focusReport = (id: string, version: number, force = false) => {
    if (!force && focusedLinkID === id) return;
    queueMicrotask(() => {
      if (!current() || version !== selectionVersion) return;
      (reportHeading?.isConnected ? reportHeading : summaryElement)?.focus();
      focusedLinkID = id;
    });
  };
  const keepFocus = (button: HTMLButtonElement, action: () => unknown) =>
    void keepButtonFocus(button, action, () => summaryElement);
  const selectedOutsideHistory = () =>
    selected() && !history().some((row) => row.id === selected()!.id);
  const mergeRun = (run: DeliveryRehearsal) => {
    setHistory(
      [run, ...history().filter((row) => row.id !== run.id)]
        .sort((a, b) => b.createdAt.localeCompare(a.createdAt))
        .slice(0, 20),
    );
    setSelected(run);
  };
  const clearDraftError = () => {
    if (!uncertainStart() && !unavailable()) setError('');
  };
  const discardPendingStart = () => {
    pendingRequest = undefined;
    setUncertainStart(false);
    if (!unavailable()) setError('');
  };
  const refresh = async (manual = false, revealActive = false) => {
    if (!current()) return;
    const sequence = ++readSequence;
    const version = selectionVersion;
    const requestedLink = linkedRequestID;
    const wantedID =
      linkedRequestID || (!pendingRequest && !revealActive ? selected()?.id : undefined);
    if (manual) setRefreshing(true);
    try {
      const runs = await NotificationsAPI.listRehearsals(requestOptions);
      if (!current() || sequence !== readSequence) return;
      let wanted = runs.find((run) => run.id === wantedID);
      if (wantedID && !wanted)
        wanted = await NotificationsAPI.getRehearsal(wantedID, requestOptions);
      if (!current() || sequence !== readSequence) return;
      setHistory(runs);
      const reconciled = pendingRequest && runs.find((run) => run.id === pendingRequest!.id);
      const otherActive =
        pendingRequest && !reconciled ? runs.find((run) => !run.recoveredAt) : undefined;
      if ((unavailable() || manual) && !uncertainStart()) setError('');
      setUnavailable(false);
      if (reconciled) {
        pendingRequest = undefined;
        setUncertainStart(false);
        mergeRun(reconciled);
        setError('');
        focusReport(reconciled.id, selectionVersion);
      } else if (otherActive) {
        pendingRequest = undefined;
        setUncertainStart(false);
        setError('');
        if (version === selectionVersion) {
          setSelected(otherActive);
          linkedRequestID = undefined;
          focusReport(otherActive.id, version);
        }
      } else if (version === selectionVersion) {
        const nextRun = revealActive
          ? (runs.find((run) => !run.recoveredAt) ?? runs[0] ?? null)
          : (wanted ?? runs[0] ?? null);
        setSelected(nextRun);
        linkedRequestID = undefined;
        if (requestedLink) focusReport(requestedLink, version);
        else if (revealActive && nextRun) focusReport(nextRun.id, version);
      }
    } catch {
      if (current() && sequence === readSequence) {
        setUnavailable(true);
        setError('Rehearsal evidence is unavailable. Refresh before taking another action.');
        if (requestedLink) focusReport(requestedLink, version);
      }
    } finally {
      if (current() && sequence === readSequence) {
        setLoading(false);
        setRefreshing(false);
      }
    }
  };
  const start = async () => {
    if (
      !current() ||
      !canWriteRehearsals() ||
      busy() ||
      unavailable() ||
      props.hasUnsavedChanges?.() ||
      active()
    )
      return;
    const routingTags = tags()
      .split(',')
      .map((tag) => tag.trim())
      .filter(Boolean);
    if (
      !pendingRequest &&
      (routingTags.length > 32 ||
        routingTags.some((tag) => new TextEncoder().encode(tag).length > 64))
    ) {
      setError('Use at most 32 routing tags, each no longer than 64 bytes.');
      return;
    }
    pendingRequest ??= { id: crypto.randomUUID(), level: level(), tags: routingTags };
    setBusy(true);
    setError('');
    ++readSequence;
    try {
      const run = await NotificationsAPI.startRehearsal(pendingRequest, requestOptions);
      if (!current()) return;
      pendingRequest = undefined;
      setUncertainStart(false);
      ++selectionVersion;
      mergeRun(run);
      setUnavailable(false);
      focusReport(run.id, selectionVersion);
    } catch (caught) {
      if (!current()) return;
      const rejected = definiteRehearsalRejection(caught);
      if (rejected) {
        pendingRequest = undefined;
        setUncertainStart(false);
        setError(rejected.message);
        if (rejected.status === 409) void refresh(false, true);
      } else {
        setUncertainStart(true);
        setError(
          'The request could not be confirmed. Refresh to look for its recorded result. Retrying this same request will not create a second rehearsal.',
        );
      }
    } finally {
      if (current()) setBusy(false);
    }
  };
  const recover = async () => {
    const run = selected();
    if (
      !current() ||
      !canWriteRehearsals() ||
      !run ||
      run.recoveredAt ||
      busy() ||
      unavailable() ||
      props.hasUnsavedChanges?.()
    )
      return;
    setBusy(true);
    setError('');
    ++readSequence;
    try {
      const result = await NotificationsAPI.recoverRehearsal(run.id, requestOptions);
      if (!current()) return;
      ++selectionVersion;
      mergeRun(result);
      focusReport(result.id, selectionVersion, true);
    } catch (caught) {
      if (!current()) return;
      const rejected = definiteRehearsalRejection(caught);
      if (rejected) {
        setError(rejected.message);
        if (rejected.status === 404) void refresh();
      } else {
        setUnavailable(true);
        setError(
          'The recovery request could not be confirmed. Refresh to reconcile its recorded state before trying again.',
        );
      }
    } finally {
      if (current()) setBusy(false);
    }
  };
  onMount(() => {
    void refresh();
    const timer = setInterval(() => {
      if (expanded() && !busy() && document.visibilityState === 'visible') void refresh();
    }, 5000);
    onCleanup(() => clearInterval(timer));
  });
  createEffect(() => {
    const id = props.requestedRehearsalID?.();
    if (id === lastRequestedID) return;
    lastRequestedID = id;
    linkedRequestID = id;
    focusedLinkID = undefined;
    if (!id) return;
    ++selectionVersion;
    setSelected(null);
    setLoading(true);
    setExpanded(true);
    void untrack(refresh);
  });
  onCleanup(() => {
    disposed = true;
    ++readSequence;
  });

  const summaryFailureLabel = createMemo(() => {
    const activeRun = active();
    const target = activeRun ?? history()[0];
    if (!target) return null;
    const summary = failureSummary(target.destinations.map((d) => [d.firing, d.recovery]));
    if (summary) return activeRun ? summary : `Last rehearsal: ${summary}`;
    if (!isFailedOutcome(target.policy.status)) return null;
    return activeRun ? 'Failed' : 'Last rehearsal failed';
  });

  return (
    <SettingsPanel
      title="Delivery rehearsal"
      description="Sends real messages to saved destinations."
      bodyClass="space-y-4"
      action={
        <Button
          size="sm"
          aria-label="Refresh rehearsal"
          isLoading={refreshing()}
          disabled={busy() || refreshing()}
          onClick={(event) => keepFocus(event.currentTarget, () => refresh(true))}
        >
          Refresh
        </Button>
      }
    >
      <details
        class="group"
        data-testid="delivery-rehearsal"
        open={expanded()}
        onToggle={(event) => {
          const wasExpanded = expanded();
          setExpanded(event.currentTarget.open);
          if (event.currentTarget.open && !wasExpanded) void refresh();
        }}
      >
        <summary
          ref={summaryElement}
          class="cursor-pointer rounded-md py-3 text-sm font-medium text-link focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 sm:py-0"
        >
          <span>Rehearse alert delivery</span>
          <Show when={!expanded() && !loading() && active()}>
            <span
              data-testid="rehearsal-summary-status"
              class="ml-2 inline-flex items-center rounded-sm bg-blue-100 px-1.5 py-0.5 align-middle text-[11px] font-medium text-blue-800 dark:bg-blue-900/40 dark:text-blue-200"
            >
              In progress
            </span>
          </Show>
          <Show when={!expanded() && !loading() && summaryFailureLabel()}>
            {(label) => (
              <span
                data-testid="rehearsal-summary-failure"
                class="ml-2 inline-flex items-center rounded-sm bg-red-100 px-1.5 py-0.5 align-middle text-[11px] font-medium text-red-800 dark:bg-red-900/40 dark:text-red-200"
              >
                {label()}
              </span>
            )}
          </Show>
        </summary>
        <div class="mt-4 space-y-5">
          <Show when={props.hasUnsavedChanges?.()}>
            <CalloutCard
              tone="warning"
              scale="compact"
              padding="sm"
              role="status"
              description="Save or discard your settings changes before rehearsing. Only saved settings are used."
            />
          </Show>
          <Show when={error()}>
            <CalloutCard
              tone="danger"
              scale="compact"
              padding="sm"
              role="alert"
              description={error()}
            />
          </Show>
          <Show when={unavailable() && !!linkedRequestID}>
            <Button
              onClick={() => {
                linkedRequestID = undefined;
                ++selectionVersion;
                setSelected(null);
                void refresh();
                focusIfLost(() => summaryElement);
              }}
            >
              Show recent rehearsals
            </Button>
          </Show>
          <Show
            when={canWriteRehearsals()}
            fallback={
              <p class="text-xs leading-5 text-muted" data-testid="rehearsal-readonly-notice">
                Starting or finishing a delivery rehearsal requires{' '}
                <code class="font-mono text-base-content">settings:write</code>. Saved rehearsal
                results remain available to inspect below.
              </p>
            }
          >
            <Show when={!active() || uncertainStart()}>
              <div class="flex flex-wrap items-end gap-3">
                <FormSelect
                  id={`${inputID}-level`}
                  label="Rehearsal severity"
                  fieldClass="min-w-32 flex-1 sm:max-w-40"
                  value={level()}
                  disabled={busy() || !!active() || uncertainStart()}
                  onChange={(event) => {
                    setLevel(event.currentTarget.value as DeliveryRehearsal['level']);
                    clearDraftError();
                  }}
                >
                  <option value="info">Info</option>
                  <option value="warning">Warning</option>
                  <option value="critical">Critical</option>
                </FormSelect>
                <label class={`${formField} min-w-40 flex-[2]`} for={`${inputID}-tags`}>
                  <span class={formLabel}>
                    Routing tags{' '}
                    <span class="text-xs font-normal text-muted">optional, comma-separated</span>
                  </span>
                  <input
                    id={`${inputID}-tags`}
                    class={formControl}
                    value={tags()}
                    maxLength={2080}
                    disabled={busy() || !!active() || uncertainStart()}
                    onInput={(event) => {
                      setTags(event.currentTarget.value);
                      clearDraftError();
                    }}
                  />
                </label>
                <div class="flex flex-wrap items-center gap-2">
                  <Button
                    variant={active() ? 'secondary' : 'primary'}
                    isLoading={busy()}
                    disabled={
                      loading() || unavailable() || !!active() || !!props.hasUnsavedChanges?.()
                    }
                    onClick={(event) => keepFocus(event.currentTarget, start)}
                  >
                    {uncertainStart() ? 'Retry same rehearsal request' : 'Send rehearsal alert'}
                  </Button>
                  <Show when={uncertainStart()}>
                    <Button
                      variant="outline"
                      disabled={busy()}
                      onClick={(event) => keepFocus(event.currentTarget, discardPendingStart)}
                    >
                      Start over
                    </Button>
                  </Show>
                </div>
              </div>
            </Show>
          </Show>
          <Show when={active() && selected()?.id !== active()?.id}>
            <Button
              variant="primary"
              onClick={() => {
                linkedRequestID = undefined;
                ++selectionVersion;
                setSelected(active()!);
                focusReport(active()!.id, selectionVersion, true);
              }}
            >
              Resume current rehearsal
            </Button>
          </Show>
          <Show when={loading()}>
            <p role="status" class="text-sm text-muted">
              Loading rehearsal evidence…
            </p>
          </Show>
          <Show when={!loading() && !selected() && !unavailable()}>
            <p class="py-4 text-sm text-muted">
              {canWriteRehearsals()
                ? 'No rehearsal in the last seven days. Start with a warning to check your saved routes.'
                : 'No rehearsal in the last seven days.'}
            </p>
          </Show>
          <Show when={selected()}>
            {(run) => (
              <div
                class="space-y-4"
                aria-live="polite"
                aria-busy={busy()}
                data-testid="rehearsal-report"
              >
                <div class="flex flex-wrap items-start justify-between gap-3 border-t border-border pt-4">
                  <div class="min-w-0 space-y-1">
                    <h3
                      ref={reportHeading}
                      tabIndex={-1}
                      class="text-base font-medium text-heading"
                      aria-label={
                        formatRehearsalTimestamp(run().createdAt)
                          ? `Delivery results. Rehearsal started ${formatRehearsalTimestamp(run().createdAt)}`
                          : 'Delivery results'
                      }
                    >
                      Delivery results
                    </h3>
                    <Show when={formatRehearsalTimestamp(run().createdAt)}>
                      {(formatted) => (
                        <p class="text-xs text-muted">
                          <time dateTime={run().createdAt}>{formatted()}</time>
                        </p>
                      )}
                    </Show>
                    <div class="flex flex-wrap items-center gap-1.5 text-xs text-muted">
                      <span class={getAlertSeverityBadgeClass(run().level)}>
                        {formatAlertSeverityLabel(run().level)}
                      </span>
                      <Show when={run().tags.length > 0}>
                        <span class="break-words">{run().tags.join(', ')}</span>
                      </Show>
                    </div>
                  </div>
                  <Show
                    when={!run().recoveredAt}
                    fallback={
                      <div class="space-y-1 text-xs text-muted">
                        <span>Recovery requested</span>
                        <Show when={formatRehearsalTimestamp(run().recoveredAt)}>
                          {(formatted) => (
                            <time class="block" dateTime={run().recoveredAt}>
                              {formatted()}
                            </time>
                          )}
                        </Show>
                      </div>
                    }
                  >
                    <Show
                      when={canWriteRehearsals()}
                      fallback={<span class="text-xs text-muted">In progress</span>}
                    >
                      <div class="min-w-0 max-w-xs space-y-1">
                        <Button
                          variant="primary"
                          aria-label="Send recovery and finish rehearsal"
                          aria-describedby={`${inputID}-finish`}
                          aria-busy={busy()}
                          isLoading={busy()}
                          disabled={busy() || unavailable() || !!props.hasUnsavedChanges?.()}
                          onClick={(event) => keepFocus(event.currentTarget, recover)}
                        >
                          Send recovery and finish
                        </Button>
                        <p id={`${inputID}-finish`} class="text-xs text-muted">
                          {finishAdvice(run())}
                        </p>
                      </div>
                    </Show>
                  </Show>
                </div>
                <Show when={unavailable()}>
                  <p class="text-sm text-red-700 dark:text-red-300">
                    The results below are from the last successful read. Current outcomes are
                    unknown.
                  </p>
                </Show>
                <Show when={run().policy.status !== 'passed'}>
                  <CalloutCard
                    tone={isFailedOutcome(run().policy.status) ? 'danger' : 'warning'}
                    scale="compact"
                    padding="sm"
                    title={outcomeLabels[run().policy.status]}
                    description={run().policy.message}
                  />
                </Show>
                <Show
                  when={run().destinations.length > 0}
                  fallback={
                    <CalloutCard
                      tone="warning"
                      scale="compact"
                      padding="sm"
                      description="No saved destinations were available. Configure and save a destination for your next rehearsal."
                    />
                  }
                >
                  <div class="space-y-1 text-sm text-base-content">
                    <p>
                      <span class="text-muted">Alert delivery: </span>
                      {summary().firing.text}
                    </p>
                    <Show
                      when={
                        Boolean(run().recoveredAt) ||
                        run().destinations.some(
                          (destination) => destination.recovery.status !== 'not_started',
                        )
                      }
                    >
                      <p data-testid="rehearsal-recovery-summary">
                        <span class="text-muted">Recovery delivery: </span>
                        {summary().recovery.text}
                      </p>
                    </Show>
                  </div>
                  <div>
                    <div
                      aria-hidden="true"
                      class="hidden grid-cols-[minmax(0,1fr)_7rem_7rem] gap-4 border-b border-border pb-2 text-xs font-medium text-muted md:grid"
                    >
                      <span>Destination</span>
                      <span>Alert</span>
                      <span>Recovery</span>
                    </div>
                    <ul class="divide-y divide-border" aria-label="Destination delivery results">
                      <For each={run().destinations}>
                        {(destination, index) => (
                          <DestinationResult
                            destination={destination}
                            previous={run().destinations[index() - 1]}
                            policy={run().policy}
                            summarized={(phase, status) => summary()[phase].shared.has(status)}
                            id={`${inputID}-${encodeURIComponent(destination.id)}`}
                            resolved={resolveRehearsalDestination(destination, {
                              destinationsAvailable: props.destinationsAvailable,
                              webhooks: props.webhooks,
                              emailEnabled: props.emailEnabled,
                              appriseEnabled: props.appriseEnabled,
                            })}
                            onJumpToDestination={props.onJumpToDestination}
                          />
                        )}
                      </For>
                    </ul>
                  </div>
                </Show>
              </div>
            )}
          </Show>
          <div class="space-y-3 border-t border-border pt-3">
            <Show when={history().length > 1 || selectedOutsideHistory()}>
              <TechnicalDetailsDisclosure
                title="Recent rehearsals"
                subtitle="Saved for seven days"
                dataTestId={`${inputID}-history-disclosure`}
                class="text-muted"
                keepMounted
              >
                <FormSelect
                  id={`${inputID}-history`}
                  label={
                    selectedOutsideHistory()
                      ? 'Recent rehearsals and linked result'
                      : 'Recent rehearsals (up to 20, retained for seven days)'
                  }
                  value={selected()?.id}
                  disabled={busy()}
                  onChange={(event) => {
                    linkedRequestID = undefined;
                    ++selectionVersion;
                    setSelected(
                      history().find((row) => row.id === event.currentTarget.value) ?? null,
                    );
                  }}
                >
                  <Show when={selectedOutsideHistory()}>
                    <option value={selected()!.id}>
                      Linked rehearsal ·{' '}
                      {formatRehearsalTimestamp(selected()!.createdAt) ?? 'Time unavailable'}
                    </option>
                  </Show>
                  <For each={history()}>
                    {(run) => (
                      <option value={run.id}>
                        {formatRehearsalTimestamp(run.createdAt) ?? 'Time unavailable'} ·{' '}
                        {formatAlertSeverityLabel(run.level)}
                        {run.recoveredAt ? ' · recovery requested' : ' · current'}
                      </option>
                    )}
                  </For>
                </FormSelect>
              </TechnicalDetailsDisclosure>
            </Show>
            <TechnicalDetailsDisclosure
              title="How this works"
              subtitle="Routes, policies and recovery"
              dataTestId={`${inputID}-help`}
              class="text-muted"
              keepMounted
            >
              <div class="space-y-3 text-sm leading-relaxed text-muted">
                <p>
                  Sends clearly labelled messages to saved email, webhook and Apprise destinations
                  through real routing, grouping, quiet hours and retries. It creates no
                  infrastructure incident.
                </p>
                <p>
                  This sample follows the performance-alert quiet-hours category, including your
                  saved setting for suppressing critical performance alerts.
                </p>
                <p>
                  Metric detection, resource maintenance, push notifications and the external
                  watchdog are separate checks. Rehearsals share ordinary destination rate limits
                  and delivery health.
                </p>
                <p>
                  Use Recent delivery activity for individual attempts and transport diagnostics.
                </p>
                <Show when={selected()?.policy.status === 'passed'}>
                  <p>{selected()!.policy.message}</p>
                </Show>
              </div>
            </TechnicalDetailsDisclosure>
          </div>
        </div>
      </details>
    </SettingsPanel>
  );
}
