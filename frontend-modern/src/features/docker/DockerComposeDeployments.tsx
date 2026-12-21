import { A } from '@solidjs/router';
import { For, Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import { ResourceActionsAPI } from '@/api/resourceActions';
import { Button } from '@/components/shared/Button';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import { buildActionReviewPath } from '@/features/actions/actionRouting';
import { eventBus } from '@/stores/events';
import { sessionCanApproveActions } from '@/stores/sessionSettingsCapabilities';
import type { ActionAuditRecord, ActionAuditState } from '@/types/actionAudit';
import { getOrgID } from '@/utils/apiClient';
import { formatAbsoluteTime, formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import type { StatusIndicatorVariant } from '@/utils/status';

type ObsKey = 'danger' | 'warning' | 'success' | 'muted';

const OBS_TONE: Record<ObsKey, string> = {
  danger: 'font-medium text-red-700 dark:text-red-300',
  warning: 'font-medium text-amber-700 dark:text-amber-300',
  success: 'text-emerald-700 dark:text-emerald-300',
  muted: 'text-muted',
};

const STATE_BADGE: Record<ActionAuditState, [label: string, accent: string, pill: string]> = {
  planned: ['Ready to review', 'border-l-slate-400', 'bg-surface-alt text-muted'],
  pending_approval: [
    'Approval required',
    'border-l-amber-500',
    'bg-amber-100 text-amber-800 dark:bg-amber-950/50 dark:text-amber-300',
  ],
  approved: [
    'Ready to run',
    'border-l-sky-500',
    'bg-sky-100 text-sky-700 dark:bg-sky-950/50 dark:text-sky-300',
  ],
  executing: [
    'Running',
    'border-l-blue-500',
    'bg-blue-100 text-blue-700 dark:bg-blue-950/50 dark:text-blue-300',
  ],
  completed: [
    'Completed',
    'border-l-emerald-500',
    'bg-emerald-100 text-emerald-700 dark:bg-emerald-950/40 dark:text-emerald-300',
  ],
  failed: [
    'Failed',
    'border-l-red-500',
    'bg-red-100 text-red-700 dark:bg-red-950/50 dark:text-red-300',
  ],
  rejected: ['Rejected', 'border-l-slate-400', 'bg-surface-alt text-muted'],
  expired: ['Expired', 'border-l-slate-400', 'bg-surface-alt text-muted'],
};

const imageObsMap: Record<'waiting' | 'different' | 'not_running' | 'matched', [string, ObsKey]> = {
  waiting: ['Waiting for fresh container and image inventory', 'warning'],
  different: ['The service runs a different image digest', 'warning'],
  not_running: ['The service container is stopped', 'danger'],
  matched: ['The running image matches the reviewed digest', 'success'],
};

const endpointObsMap: Record<'waiting' | 'unconfigured' | 'failed' | 'passed', [string, ObsKey]> = {
  waiting: ['Waiting for a fresh HTTP check on the reviewed deployment', 'warning'],
  unconfigured: ['No linked HTTP check. Add one under Service checks.', 'muted'],
  failed: ['An HTTP check failed on the reviewed deployment', 'danger'],
  passed: ['The linked HTTP checks passed on the reviewed deployment', 'success'],
};

const deploymentState = (record: ActionAuditRecord): [string, string, string] =>
  record.state === 'failed' &&
  record.result?.actionResultV2?.execution.reasonCode === 'operator_force_failed'
    ? [
        'Outcome unknown',
        'border-l-amber-500',
        'bg-amber-100 text-amber-800 dark:bg-amber-950/50 dark:text-amber-300',
      ]
    : (STATE_BADGE[record.state] ?? [
        record.state.replaceAll('_', ' '),
        'border-l-slate-400',
        'bg-surface-alt text-muted',
      ]);

const parseTimestampMs = (value: string | undefined): number | null => {
  const parsed = Date.parse(value ?? '');
  return Number.isFinite(parsed) && parsed > 0 ? parsed : null;
};

const FOCUS_CLASS =
  'rounded-xs focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500';

export function DockerComposeDeployments(props: { runtime: string; project: string }) {
  const [open, setOpen] = createSignal(false);
  const [revision, setRevision] = createSignal(0);
  const [records, setRecords] = createSignal<ActionAuditRecord[]>([]);
  const [error, setError] = createSignal('');
  const [loading, setLoading] = createSignal(false);
  const canReadDeployments = createMemo(() => sessionCanApproveActions());
  const refresh = () => setRevision((n) => n + 1);
  const offOrg = eventBus.on('org_switched', refresh);
  const offMembership = eventBus.on('organizations_changed', refresh);
  onCleanup(() => {
    offOrg();
    offMembership();
  });
  const readNow = createMemo<() => number | undefined>(() =>
    open() && records().length > 0 ? useRelativeTimeNow() : () => undefined,
  );
  createEffect(() => {
    const runtime = props.runtime,
      project = props.project;
    revision();
    setRecords([]);
    setError('');
    setLoading(false);
    if (!open() || !canReadDeployments()) return;
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    setLoading(true);
    void ResourceActionsAPI.listComposeDeployments(
      runtime,
      project,
      getOrgID() || 'default',
      controller.signal,
    )
      .then((response) => {
        if (!controller.signal.aborted) setRecords(response.actions);
      })
      .catch((cause) => {
        if (!controller.signal.aborted) {
          setError(
            cause instanceof Error && cause.message.trim()
              ? cause.message.trim()
              : 'Could not read deployment history for this application.',
          );
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
  });

  const renderObs = (entry: [string, ObsKey] | undefined) => (
    <Show when={entry}>
      {(item) => (
        <p class={`flex items-center gap-2 ${OBS_TONE[item()[1]]}`}>
          <StatusDot size="sm" variant={item()[1] as StatusIndicatorVariant} ariaHidden />
          <span>{item()[0]}</span>
        </p>
      )}
    </Show>
  );

  return (
    <details
      class="rounded-lg border border-border bg-surface p-4 text-sm"
      onToggle={(e) => setOpen(e.currentTarget.open)}
    >
      <summary class={`cursor-pointer font-semibold ${FOCUS_CLASS}`}>Service deployments</summary>
      <Show
        when={canReadDeployments()}
        fallback={
          <p data-testid="docker-compose-deployments-restricted" class="mt-2 text-xs text-muted">
            Service deployment history requires administrator privileges or action approval access.
          </p>
        }
      >
        <div class="mt-2">
          <Button size="mdCompact" onClick={refresh} disabled={loading()} aria-busy={loading()}>
            {loading() ? 'Refreshing…' : 'Refresh observations'}
          </Button>
        </div>
        <Show when={loading()}>
          <p role="status" class="mt-3 text-xs text-muted">
            Reading deployment history…
          </p>
        </Show>
        <Show when={error()}>
          {(message) => (
            <InlineNotice tone="danger" role="alert" class="mt-3">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span class="wrap-break-word">{message()}</span>
                <button
                  type="button"
                  class={`min-h-11 font-semibold underline underline-offset-2 hover:no-underline sm:min-h-0 ${FOCUS_CLASS}`}
                  onClick={refresh}
                >
                  Retry
                </button>
              </div>
            </InlineNotice>
          )}
        </Show>
        <Show when={!loading() && !error()}>
          <ol class="mt-2 divide-y divide-border">
            <For
              each={records()}
              fallback={
                <li class="mt-2 text-muted">No reviewed service updates for this application.</li>
              }
            >
              {(record) => {
                const serviceName = () =>
                  String(record.request.params?.composeService || 'Service update');
                const afterImage = () => String(record.request.params?.afterImage || '').trim();
                const badge = () => deploymentState(record);
                const updatedAtMs = () => parseTimestampMs(record.updatedAt);
                return (
                  <li class={`space-y-1.5 border-l-2 py-3 pl-3 ${badge()[1]}`}>
                    <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                      <span
                        class={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${badge()[2]}`}
                      >
                        {badge()[0]}
                      </span>
                      <A
                        class={`font-medium text-blue-600 hover:underline dark:text-blue-400 ${FOCUS_CLASS}`}
                        href={buildActionReviewPath(record.id)}
                        aria-label={`${serviceName()} · ${badge()[0]}`}
                      >
                        {serviceName()}
                      </A>
                      <Show when={updatedAtMs()} keyed>
                        {(ts) => {
                          const rel = () => formatRelativeTime(ts, { now: readNow()() });
                          return (
                            <time
                              class="text-xs text-muted"
                              dateTime={record.updatedAt}
                              title={formatAbsoluteTime(ts)}
                            >
                              {rel()
                                ? `${rel()} · ${formatAbsoluteTime(ts)}`
                                : formatAbsoluteTime(ts)}
                            </time>
                          );
                        }}
                      </Show>
                    </div>
                    <Show when={afterImage()}>
                      {(image) => <p class="break-all font-mono text-xs text-muted">{image()}</p>}
                    </Show>
                    <Show when={record.result?.actionResultV2?.execution.summary}>
                      {(summary) => <p>{summary()}</p>}
                    </Show>
                    <Show when={record.composeObservation}>
                      {(observation) => (
                        <div class="space-y-1 pt-0.5 text-xs">
                          {renderObs(imageObsMap[observation().image])}
                          {renderObs(endpointObsMap[observation().endpoint])}
                        </div>
                      )}
                    </Show>
                    <Show when={record.result?.actionResultV2?.compensation.summary}>
                      {(summary) => (
                        <details class="pt-0.5">
                          <summary
                            class={`cursor-pointer text-xs font-medium text-muted hover:text-base-content ${FOCUS_CLASS}`}
                          >
                            Recovery
                          </summary>
                          <p class="mt-1 text-xs text-muted">{summary()}</p>
                        </details>
                      )}
                    </Show>
                  </li>
                );
              }}
            </For>
          </ol>
        </Show>
      </Show>
    </details>
  );
}
