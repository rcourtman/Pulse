import { isFeatureAvailable } from '@/utils/featureReleases';
import { For, Show, createMemo, type Component } from 'solid-js';
import ChevronDownIcon from 'lucide-solid/icons/chevron-down';
import type { ActionAuditRecord, ActionDetailResponse, ActionResultV2 } from '@/types/actionAudit';
import {
  formatActionName,
  formatEvidenceClass,
  formatPolicyAuthority,
  formatPolicyReason,
  getActionOriginLabel,
  getActionResourcePresentation,
  verificationTruthLabel,
} from './actionPresentation';
import { getAPTActionPresentation } from './aptActionPresentation';

type OutcomeHeadline = {
  tone: 'success' | 'warning' | 'danger';
  title: string;
  detail?: string;
};

const getOutcomeHeadline = (truth: ActionResultV2): OutcomeHeadline => {
  const execSummary = truth.execution.summary?.trim();
  const compSummary = truth.compensation.summary?.trim();
  const verifySummary = truth.verification.summary?.trim();

  if (truth.execution.status === 'failed' || truth.execution.status === 'inconclusive') {
    if (truth.compensation.status === 'succeeded') {
      return {
        tone: 'warning',
        title: 'Action failed, and Pulse confirmed the previous state was restored.',
        detail: execSummary || compSummary,
      };
    }
    if (truth.compensation.status === 'inconclusive') {
      return {
        tone: 'warning',
        title: 'Action failed. The agent reported rolling back, but restoration was not verified.',
        detail: execSummary || compSummary,
      };
    }
    if (truth.compensation.status === 'failed') {
      return {
        tone: 'danger',
        title: 'Action failed and automatic recovery did not complete.',
        detail: compSummary || execSummary,
      };
    }
    if (truth.execution.status === 'failed') {
      return {
        tone: 'danger',
        title: 'Action failed.',
        detail: execSummary || verifySummary,
      };
    }
  }

  if (truth.execution.status === 'not_run') {
    return {
      tone: 'warning',
      title: 'Action stopped before making changes.',
      detail: execSummary,
    };
  }

  if (truth.verification.status === 'contradicted') {
    return {
      tone: 'danger',
      title: 'Action ran, but the resource is not in the expected state.',
      detail: verifySummary || execSummary,
    };
  }

  if (truth.execution.status === 'succeeded' && truth.verification.status === 'confirmed') {
    return {
      tone: 'success',
      title: 'Action completed and was verified.',
      detail: verifySummary || execSummary,
    };
  }

  return {
    tone: 'warning',
    title: 'Action finished, but the outcome could not be fully verified.',
    detail: verifySummary || execSummary,
  };
};

const outcomeHeadlineClass = (tone: OutcomeHeadline['tone']): string => {
  switch (tone) {
    case 'success':
      return 'border-emerald-300 bg-emerald-50 text-emerald-950 dark:border-emerald-800 dark:bg-emerald-950/40 dark:text-emerald-100';
    case 'danger':
      return 'border-red-300 bg-red-50 text-red-950 dark:border-red-800 dark:bg-red-950/40 dark:text-red-100';
    default:
      return 'border-amber-300 bg-amber-50 text-amber-950 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-100';
  }
};

export const ActionDecisionPacket: Component<{
  audit: ActionAuditRecord;
  detail?: ActionDetailResponse;
}> = (props) => {
  const networkMembers = createMemo(() => {
    if (
      !isFeatureAvailable('dockerNetworkUpdate') ||
      props.audit.request.capabilityName !== 'update'
    )
      return;
    const rows: unknown = props.audit.request.params?.networkMembers;
    if (!Array.isArray(rows) || rows.length < 2 || rows.length > 16) return;
    const members = rows.filter(
      (
        m,
      ): m is { name: string; running: boolean; image: string; imageId: string; target: string } =>
        m &&
        typeof m.name === 'string' &&
        typeof m.running === 'boolean' &&
        typeof m.image === 'string' &&
        typeof m.imageId === 'string' &&
        typeof m.target === 'string',
    );
    return members.length === rows.length ? members : undefined;
  });
  const policy = () => props.audit.plan.policyDecision;
  const result = () => props.audit.result?.actionResultV2;
  const apt = () => getAPTActionPresentation(props.audit);
  const firstEvidence = () => result()?.verification.evidence?.[0];
  // The execution summary is the plain sentence; the agent's raw report stays
  // one click away for anyone diagnosing the action.
  const agentDetails = () => {
    const output = props.audit.result?.output?.trim();
    return output && !apt() && output !== result()?.execution.summary?.trim() ? output : undefined;
  };
  const originLabel = () => getActionOriginLabel(props.audit.origin);
  const resource = createMemo(() =>
    getActionResourcePresentation(props.audit.request.resourceId, props.audit.resource),
  );
  const expiry = createMemo(() => {
    const value = new Date(props.audit.plan.expiresAt ?? '');
    return Number.isNaN(value.valueOf()) ? 'Not recorded' : value.toLocaleString();
  });
  // Prefer read-time names for blast-radius entries; fall back to the raw
  // plan IDs so nothing is hidden when a resource cannot be resolved.
  const blastRadiusEntries = createMemo(() => {
    const ids = props.audit.plan.predictedBlastRadius ?? [];
    const named = new Map((props.audit.blastRadius ?? []).map((entry) => [entry.id, entry.name]));
    return ids.map((id) => ({ id, name: named.get(id)?.trim() || '' }));
  });

  const outcomeHeadline = createMemo(() => {
    const truth = result();
    return truth ? getOutcomeHeadline(truth) : null;
  });

  return (
    <div class="space-y-2.5 wrap-anywhere" data-testid="action-decision-packet">
      <Show when={networkMembers()}>
        {(members) => (
          <section class="space-y-1 rounded-md border border-border bg-surface-alt p-3 text-sm">
            <h3 class="font-semibold">Update together</h3>
            <p>Running apps will be offline while the VPN restarts. Stopped apps stay stopped.</p>
            <For each={members()}>
              {(m, i) => {
                const upgrade = () =>
                  i() === 0 ||
                  String(props.audit.request.params?.upgradeClients ?? '')
                    .split(',')
                    .includes(m.name);
                return (
                  <details class="py-1">
                    <summary class="cursor-pointer">
                      <strong>
                        {m.name}
                        {!m.running && ' (stopped)'}
                      </strong>{' '}
                      · {upgrade() ? 'Update image' : 'Reconnect only'}
                    </summary>
                    <div class="break-all text-xs text-muted">
                      <p>{m.image}</p>
                      <p>Current image ID {m.imageId}</p>
                      <Show when={upgrade()}>
                        <p>Proposed digest {m.target}</p>
                      </Show>
                    </div>
                  </details>
                );
              }}
            </For>
            <p class="text-xs text-muted">
              If VPN health cannot be verified, clients stay stopped. Restoring containers cannot
              undo data changes.
            </p>
          </section>
        )}
      </Show>
      <Show when={result()}>
        {(truth) => (
          <section aria-labelledby="action-result-heading" class="space-y-2">
            <h3
              id="action-result-heading"
              class="text-xs font-semibold uppercase tracking-wide text-muted"
            >
              Recorded outcome
            </h3>
            <Show when={outcomeHeadline()}>
              {(headline) => (
                <div
                  data-testid="action-outcome-headline"
                  class={`rounded-md border p-3 text-xs ${outcomeHeadlineClass(headline().tone)}`}
                >
                  <div class="font-semibold">{headline().title}</div>
                  <Show when={headline().detail}>
                    {(detail) => <p class="mt-0.5 break-words">{detail()}</p>}
                  </Show>
                </div>
              )}
            </Show>
            <Show when={apt()?.facts.length}>
              <div
                data-testid="apt-action-facts"
                class="rounded-md border border-border bg-surface p-3"
              >
                <div class="text-[11px] font-semibold uppercase tracking-wide text-muted">
                  Agent-reported facts
                </div>
                <dl class="mt-2 grid gap-2 text-xs sm:grid-cols-2">
                  <For each={apt()?.facts ?? []}>
                    {(fact) => (
                      <div>
                        <dt class="text-muted">{fact.label}</dt>
                        <dd class="font-medium">{fact.value}</dd>
                      </div>
                    )}
                  </For>
                </dl>
              </div>
            </Show>
            <div
              data-testid="action-execution-truth"
              class="rounded-md border border-border bg-surface p-3"
            >
              <div class="text-[11px] font-semibold uppercase tracking-wide text-muted">
                Execution
              </div>
              <div class="mt-0.5 text-[13px] font-semibold">
                {truth().execution.status === 'not_run'
                  ? 'Skipped before execution'
                  : formatActionName(truth().execution.status)}
              </div>
              <Show when={truth().execution.reasonCode}>
                <div class="mt-0.5 text-xs text-muted">
                  Reason: {formatActionName(truth().execution.reasonCode!)}
                </div>
              </Show>
              <Show when={truth().execution.summary && !apt()}>
                <p class="mt-1.5 text-xs">{truth().execution.summary}</p>
              </Show>
              <Show when={agentDetails()}>
                <details class="mt-2 rounded-sm border border-border-subtle p-2.5 text-xs">
                  <summary class="cursor-pointer font-medium">Agent details</summary>
                  <p class="mt-1.5 break-words font-mono text-muted">{agentDetails()}</p>
                </details>
              </Show>
            </div>
            <div
              data-testid="action-verification-truth"
              class="rounded-md border border-border bg-surface p-3"
            >
              <div class="text-[11px] font-semibold uppercase tracking-wide text-muted">
                Verification
              </div>
              <div class="mt-0.5 text-[13px] font-semibold">
                {verificationTruthLabel(
                  truth().verification.status,
                  truth().verification.evidenceClass,
                )}
              </div>
              <div class="mt-0.5 text-xs text-muted">
                Source: {formatEvidenceClass(truth().verification.evidenceClass)}
              </div>
              <Show when={truth().verification.reasonCode}>
                <div class="mt-0.5 text-xs text-muted">
                  Reason: {formatActionName(truth().verification.reasonCode!)}
                </div>
              </Show>
              <Show
                when={
                  truth().verification.summary &&
                  (!apt() || truth().verification.summary !== truth().execution.summary)
                }
              >
                <p class="mt-1.5 text-xs">{truth().verification.summary}</p>
              </Show>
              <Show when={(truth().verification.evidence ?? []).length > 0}>
                <details class="mt-2 rounded-sm border border-border-subtle p-2.5 text-xs">
                  <summary class="cursor-pointer font-medium">Evidence details</summary>
                  <ul class="mt-1.5 space-y-1.5">
                    <For each={truth().verification.evidence}>
                      {(evidence) => (
                        <li>
                          <div>
                            {apt()
                              ? 'Typed read-after-write observation'
                              : evidence.summary || evidence.method}
                          </div>
                          <div class="text-muted">
                            Observed by {evidence.observerId} · {evidence.observerTrustDomain}
                          </div>
                          <div class="text-muted">
                            Observed {new Date(evidence.observedAt).toLocaleString()} · Pulse
                            received {new Date(evidence.receivedAt).toLocaleString()}
                          </div>
                        </li>
                      )}
                    </For>
                  </ul>
                </details>
              </Show>
            </div>
            <div
              data-testid="action-compensation-truth"
              class="rounded-md border border-border bg-surface p-3"
            >
              <div class="text-[11px] font-semibold uppercase tracking-wide text-muted">
                Recovery
              </div>
              <div class="mt-0.5 text-[13px] font-semibold">
                {formatActionName(truth().compensation.status)}
              </div>
              <div class="mt-0.5 text-xs text-muted">
                Support: {formatActionName(truth().compensation.support)}
              </div>
              <Show when={truth().compensation.strategy}>
                <div class="mt-0.5 text-xs">Strategy: {truth().compensation.strategy}</div>
              </Show>
              <Show when={truth().compensation.summary}>
                <p class="mt-1.5 text-xs">{truth().compensation.summary}</p>
              </Show>
            </div>
            <Show when={apt()}>
              {(presentation) => (
                <div
                  data-testid="apt-action-next-step"
                  class="rounded-md border border-blue-200 bg-blue-50 p-3 text-xs text-blue-900 dark:border-blue-800 dark:bg-blue-950/40 dark:text-blue-200"
                >
                  <div class="font-semibold">What to do next</div>
                  <p class="mt-0.5">{presentation().nextStep}</p>
                </div>
              )}
            </Show>
          </section>
        )}
      </Show>

      <section
        aria-labelledby="action-intent-heading"
        class="rounded-md border border-border bg-surface p-3"
      >
        <h3
          id="action-intent-heading"
          class="text-[11px] font-semibold uppercase tracking-wide text-muted"
        >
          Action plan
        </h3>
        <dl class="mt-2 grid gap-x-4 gap-y-2 text-xs sm:grid-cols-2">
          <div>
            <dt class="text-muted">Action</dt>
            <dd class="font-medium">{formatActionName(props.audit.request.capabilityName)}</dd>
          </div>
          <div>
            <dt class="text-muted">Resource</dt>
            <dd class="font-medium">{resource().label}</dd>
            <dd class="break-all text-xs text-muted">{props.audit.request.resourceId}</dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-muted">Reason</dt>
            <dd>{props.audit.request.reason}</dd>
          </div>
          <Show when={originLabel()}>
            {(label) => (
              <div>
                <dt class="text-muted">Origin</dt>
                <dd class="font-medium">{label()}</dd>
              </div>
            )}
          </Show>
          <Show when={props.audit.plan.preflight?.currentState}>
            <div>
              <dt class="text-muted">State when planned</dt>
              <dd>{props.audit.plan.preflight?.currentState}</dd>
            </div>
          </Show>
          <Show when={props.audit.plan.preflight?.intendedChange}>
            <div>
              <dt class="text-muted">Intended change</dt>
              <dd>{props.audit.plan.preflight?.intendedChange}</dd>
            </div>
          </Show>
          <div>
            <dt class="text-muted">Plan expiry</dt>
            <dd>{expiry()}</dd>
          </div>
          <div>
            <dt class="text-muted">Rollback declared</dt>
            <dd>{props.audit.plan.rollbackAvailable ? 'Yes' : 'No'}</dd>
          </div>
        </dl>
        <Show when={blastRadiusEntries().length > 0}>
          <div class="mt-2">
            <div class="text-xs text-muted">Potentially affected</div>
            <ul class="mt-1 list-disc pl-5 text-xs">
              <For each={blastRadiusEntries()}>
                {(entry) => (
                  <li>
                    <Show when={entry.name} fallback={<span class="break-all">{entry.id}</span>}>
                      {entry.name}
                      <span class="ml-1 break-all text-[11px] text-muted">({entry.id})</span>
                    </Show>
                  </li>
                )}
              </For>
            </ul>
          </div>
        </Show>
      </section>

      <Show when={apt()}>
        {(presentation) => (
          <section
            aria-labelledby="action-safety-heading"
            data-testid="apt-action-safety"
            class="rounded-md border border-border bg-surface p-3"
          >
            <h3
              id="action-safety-heading"
              class="text-[11px] font-semibold uppercase tracking-wide text-muted"
            >
              Safety and authority
            </h3>
            <dl class="mt-2 grid gap-x-4 gap-y-2 text-xs sm:grid-cols-2">
              <div>
                <dt class="text-muted">Risk posture</dt>
                <dd class="font-medium">{presentation().safetyPosture}</dd>
              </div>
              <div>
                <dt class="text-muted">Decision required</dt>
                <dd class="font-medium">{presentation().approvalPosture}</dd>
              </div>
              <div class="sm:col-span-2">
                <dt class="text-muted">Operator-selected parameters</dt>
                <dd>{presentation().parameterAuthority}</dd>
              </div>
              <div class="sm:col-span-2">
                <dt class="text-muted">What this action can do</dt>
                <dd>{presentation().authorityBoundary}</dd>
              </div>
            </dl>
          </section>
        )}
      </Show>

      <Show
        when={policy()?.status === 'resolved'}
        fallback={
          <section
            aria-labelledby="action-policy-heading"
            class="rounded-md border border-amber-300 bg-amber-50 p-3 dark:bg-amber-950/40"
          >
            <h3 id="action-policy-heading" class="text-xs font-semibold text-base-content">
              Policy evidence unavailable
            </h3>
            <p class="mt-1 text-xs text-amber-700 dark:text-amber-200">
              This older action has no server-recorded policy provenance. Re-plan it before acting.
            </p>
          </section>
        }
      >
        <details
          data-testid="action-policy-provenance"
          class="group rounded-md border border-border bg-surface"
        >
          <summary class="flex cursor-pointer list-none items-center justify-between gap-3 px-3 py-2.5 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-blue-500">
            <span>
              <span
                id="action-policy-heading"
                class="block text-xs font-semibold text-base-content"
              >
                Policy evidence
              </span>
              <span class="mt-0.5 block text-[11px] text-muted">
                {policy()?.authorities.length ?? 0}{' '}
                {(policy()?.authorities.length ?? 0) === 1 ? 'authority' : 'authorities'} checked at
                planning. Pulse checks current authority again before execution.
              </span>
            </span>
            <ChevronDownIcon
              class="h-4 w-4 shrink-0 text-muted transition-transform group-open:rotate-180"
              aria-hidden="true"
            />
          </summary>
          <div class="border-t border-border-subtle px-3 pb-3 pt-2.5">
            <p class="text-xs text-muted">Server decision {policy()?.decisionId}</p>
            <div class="mt-2 space-y-1.5">
              <For each={policy()?.authorities ?? []}>
                {(authority) => (
                  <div class="rounded-sm border border-border-subtle bg-surface-hover p-2.5">
                    <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
                      <span class="font-medium">{formatPolicyAuthority(authority)}</span>
                      <span class="text-muted">
                        {authority.status === 'consulted'
                          ? 'Consulted'
                          : formatActionName(authority.status)}
                      </span>
                    </div>
                    <div class="mt-0.5 text-[11px] text-muted">
                      {authority.sourceId}
                      <Show when={authority.revision}> · {authority.revision}</Show>
                    </div>
                    <ul class="mt-1.5 list-disc pl-5 text-xs text-base-content">
                      <For each={authority.reasonCodes}>
                        {(reason) => <li>{formatPolicyReason(reason)}</li>}
                      </For>
                    </ul>
                  </div>
                )}
              </For>
            </div>
            <p class="mt-2 text-[11px] text-muted">
              This is the immutable planning-time policy record. It does not authorize execution by
              itself.
            </p>
          </div>
        </details>
      </Show>

      <Show when={props.detail?.attempt || props.detail?.receipt}>
        <section
          aria-labelledby="action-delivery-heading"
          data-testid="action-delivery-truth"
          class="rounded-md border border-border bg-surface p-3"
        >
          <h3
            id="action-delivery-heading"
            class="text-[11px] font-semibold uppercase tracking-wide text-muted"
          >
            Durable delivery record
          </h3>
          <p class="mt-1.5 text-xs font-medium">
            {props.detail?.receipt
              ? 'One agent receipt is recorded for this action.'
              : props.audit.result?.actionResultV2?.execution.reasonCode === 'operator_force_failed'
                ? 'The audit was closed without an agent receipt. The operation outcome remains unknown.'
                : props.detail?.attempt?.state === 'receipt_pending'
                  ? 'The action was sent once and Pulse is waiting for the durable agent receipt.'
                  : 'Pulse recorded the delivery attempt before sending it.'}
          </p>
          <p class="mt-0.5 text-xs text-muted">
            Refreshing or reconnecting re-reads this action record. It does not create another
            action.
          </p>
          <dl class="mt-2 grid gap-x-4 gap-y-2 text-xs sm:grid-cols-2">
            <Show when={firstEvidence()?.observedAt}>
              <div>
                <dt class="text-muted">Agent observation</dt>
                <dd>{new Date(firstEvidence()!.observedAt).toLocaleString()}</dd>
              </div>
            </Show>
            <Show when={props.detail?.receipt?.receivedAt}>
              <div>
                <dt class="text-muted">Receipt recorded by Pulse</dt>
                <dd>{new Date(props.detail!.receipt!.receivedAt).toLocaleString()}</dd>
              </div>
            </Show>
          </dl>
          <details class="mt-2 rounded-sm border border-border-subtle p-2.5 text-xs">
            <summary class="cursor-pointer font-medium">Delivery identifiers</summary>
            <div class="mt-1.5 break-all text-muted">
              Action {props.audit.id}
              <Show when={props.detail?.attempt?.id}> · Attempt {props.detail?.attempt?.id}</Show>
              <Show when={props.detail?.receipt?.transportRequestId}>
                {' '}
                · Transport {props.detail?.receipt?.transportRequestId}
              </Show>
            </div>
          </details>
        </section>
      </Show>
    </div>
  );
};
