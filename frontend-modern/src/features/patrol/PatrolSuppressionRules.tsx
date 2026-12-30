import {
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
import {
  deleteManualSuppressionRule,
  getSuppressionRules,
  isManualSuppressionRule,
  type PatrolSuppressionRule,
} from '@/api/patrol';
import { Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { eventBus } from '@/stores/events';
import { getOrgID } from '@/utils/apiClient';
import {
  sessionCanManagePatrolSuppressionRules,
  sessionCanTriagePatrolFindings,
} from './patrolSessionAccess';

export const PATROL_SUPPRESSION_RULES_PATH = '/patrol/activity#patrol-suppression-rules';

const ruleScope = (rule: PatrolSuppressionRule) => ({
  resource: rule.resource_id ? rule.resource_name?.trim() || rule.resource_id : 'All resources',
  category: rule.category || 'All categories',
});

// Show IDs up front for namesakes and for multiple rules covering the same scope.
function manualRuleRows(rules: PatrolSuppressionRule[]) {
  const resources = new Map<string, Set<string>>();
  const scopes = new Map<string, number>();
  const rows = rules.filter(isManualSuppressionRule).map((rule) => {
    const { resource, category } = ruleScope(rule);
    const name = resource.trim().replace(/\s+/g, ' ').toLowerCase();
    const scope = JSON.stringify([rule.resource_id || '', rule.category || '']);
    const ids = resources.get(name) ?? new Set<string>();
    ids.add(rule.resource_id || '');
    resources.set(name, ids);
    scopes.set(scope, (scopes.get(scope) ?? 0) + 1);
    return { rule, resource, category, ids, scope };
  });
  return rows.map(({ rule, resource, category, ids, scope }) => {
    const namesake = ids.size > 1 && Boolean(rule.resource_id) && rule.resource_id !== resource;
    const repeated = (scopes.get(scope) ?? 0) > 1;
    const target = [resource, category, namesake && rule.resource_id, repeated && rule.id]
      .filter(Boolean)
      .join(', ');
    return { rule, resource, category, target, namesake, repeated };
  });
}

const sameRule = (left: PatrolSuppressionRule, right: PatrolSuppressionRule) =>
  [
    'id',
    'resource_id',
    'resource_name',
    'category',
    'description',
    'created_at',
    'created_from',
    'finding_id',
  ].every(
    (key) => left[key as keyof PatrolSuppressionRule] === right[key as keyof PatrolSuppressionRule],
  );

/** A reversible manual-rule control inside Patrol's existing Activity flow. */
export function PatrolSuppressionRules(props: { openForLink?: boolean } = {}) {
  const [open, setOpen] = createSignal(false);
  const [rules, setRules] = createSignal<PatrolSuppressionRule[]>();
  const [selected, setSelected] = createSignal<PatrolSuppressionRule>();
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [notice, setNotice] = createSignal('');
  const canManageRules = createMemo(() => sessionCanManagePatrolSuppressionRules());
  const manualRules = createMemo(() => manualRuleRows(rules() ?? []));
  const otherCount = createMemo(() => (rules()?.length ?? 0) - manualRules().length);
  let loadedOrg = '';
  let generation = 0;
  let request: AbortController | undefined;
  let summary: HTMLElement | undefined;
  let trigger: HTMLElement | undefined;
  let review: HTMLDivElement | undefined;
  const descriptionId = createUniqueId();

  // The dialog restores focus without scrolling. Keep the result in view even
  // when the removed rule was far down the page.
  createEffect(() => {
    if (open() && !busy() && (rules() || error())) {
      queueMicrotask(() => {
        if (summary && document.activeElement === summary)
          summary.scrollIntoView?.({ block: 'start' });
      });
    }
  });

  const currentOrg = () => getOrgID() || 'default';
  const begin = () => {
    request?.abort();
    request = new AbortController();
    return { generation: ++generation, controller: request, org: currentOrg() };
  };
  const isCurrent = (run: ReturnType<typeof begin>) =>
    run.generation === generation && !run.controller.signal.aborted && run.org === currentOrg();
  const invalidate = () => {
    ++generation;
    request?.abort();
    trigger = summary;
    setRules(undefined);
    setSelected(undefined);
    setBusy(false);
    setNotice('');
    setError('Organisation or access changed. Reload rules before making changes.');
  };
  const offOrg = eventBus.on('org_switched', invalidate);
  const offMembership = eventBus.on('organizations_changed', invalidate);
  onCleanup(() => {
    ++generation;
    request?.abort();
    offOrg();
    offMembership();
  });

  const load = async () => {
    if (busy()) return;
    const run = begin();
    setBusy(true);
    setSelected(undefined);
    setRules(undefined);
    setError('');
    setNotice('');
    try {
      const data = await getSuppressionRules(run.org, run.controller.signal);
      if (!isCurrent(run)) return;
      loadedOrg = run.org;
      setRules(data);
    } catch {
      if (isCurrent(run))
        setError('Rules could not be loaded. Check your access and reload rules.');
    } finally {
      if (run.generation === generation) {
        if (run.org !== currentOrg()) invalidate();
        else setBusy(false);
      }
    }
  };
  const choose = (rule: PatrolSuppressionRule, button: HTMLElement) => {
    if (!canManageRules() || busy() || !rules() || !isManualSuppressionRule(rule)) return;
    if (loadedOrg !== currentOrg()) return invalidate();
    trigger = button;
    setNotice('');
    setSelected({ ...rule });
  };
  const remove = async () => {
    const rule = selected();
    if (!canManageRules() || !rule || busy() || !rules()) return;
    if (loadedOrg !== currentOrg()) return invalidate();
    const run = begin();
    // Both buttons are disabled while the exact rule is checked.
    review?.focus({ preventScroll: true });
    setBusy(true);
    setError('');
    try {
      // A fresh authorised read verifies the exact displayed scope/origin.
      // Do not act on a stale, edited, missing or cross-tenant confirmation.
      const before = await getSuppressionRules(run.org, run.controller.signal);
      if (!isCurrent(run)) return;
      const current = before.find((entry) => entry.id === rule.id);
      if (!current || !isManualSuppressionRule(current) || !sameRule(current, rule)) {
        throw new Error('The confirmed rule is no longer current.');
      }
      await deleteManualSuppressionRule(current, run.org, run.controller.signal);
      if (!isCurrent(run)) return;
      const after = await getSuppressionRules(run.org, run.controller.signal);
      if (!isCurrent(run)) return;
      if (after.some((entry) => entry.id === rule.id)) throw new Error('Rule still present.');
      // The deleted row is gone; return focus to a stable control, not its
      // detached button. Cancellation returns to the selected row instead.
      trigger = summary;
      setRules(after);
      setSelected(undefined);
      setNotice(
        'Rule removed. Future matching findings can appear. Dismissed findings and history were not reopened or removed. Other rules may still cover the same scope.',
      );
    } catch {
      if (!isCurrent(run)) return;
      trigger = summary;
      setSelected(undefined);
      setRules(undefined);
      setError('Removal could not be confirmed. Reload rules before trying again.');
    } finally {
      if (run.generation === generation) {
        if (run.org !== currentOrg()) invalidate();
        else setBusy(false);
      }
    }
  };
  const openFromLink = () => {
    setOpen(true);
    if (!rules() && !busy()) void load();
    queueMicrotask(() => summary?.focus());
  };
  const openFromHash = () => {
    if (window.location.hash === '#patrol-suppression-rules') openFromLink();
  };
  onMount(() => {
    openFromHash();
    window.addEventListener('hashchange', openFromHash);
    onCleanup(() => window.removeEventListener('hashchange', openFromHash));
  });
  createEffect(() => {
    // Router state can update before pushState changes window.location. The
    // confirmed route hash supplied by the owner is already authoritative.
    if (props.openForLink) untrack(openFromLink);
  });

  return (
    <details
      id="patrol-suppression-rules"
      class="rounded-lg border border-border bg-surface"
      open={open()}
      onToggle={(event) => {
        const next = event.currentTarget.open;
        setOpen(next);
        if (next && !rules() && !busy() && !error()) void load();
      }}
    >
      <summary
        ref={summary}
        class="min-h-11 scroll-mt-3 cursor-pointer rounded-lg px-4 py-3 text-sm font-semibold text-base-content focus-visible:outline-2 focus-visible:outline-blue-500 sm:px-5"
      >
        What Patrol ignores for good
      </summary>
      <Show when={open()}>
        <div class="space-y-3 border-t border-border p-4 sm:p-5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <p class="min-w-0 flex-1 basis-64 text-sm leading-5 text-muted">
              Patrol ignores findings that match these rules.{' '}
              <Show when={canManageRules()} fallback="You can only view rules in this session.">
                Remove a rule to allow future findings unless another rule still applies.
              </Show>
            </p>
            <Button
              variant="secondary"
              size="sm"
              class="min-h-11"
              disabled={busy()}
              onClick={() => {
                summary?.focus({ preventScroll: true });
                void load();
              }}
            >
              {busy() ? 'Checking rules…' : 'Reload rules'}
            </Button>
          </div>
          <Show when={error()}>
            <p role="alert" class="text-sm text-red-700 dark:text-red-300">
              {error()}
            </p>
          </Show>
          <Show when={notice()}>
            <p role="status" class="text-sm text-base-content">
              {notice()}
            </p>
          </Show>
          <Show when={rules()}>
            <Show
              when={manualRules().length > 0}
              fallback={<p class="text-sm text-muted">No manually created suppression rules.</p>}
            >
              <ul class="space-y-3" aria-label="Manually created suppression rules">
                <For each={manualRules()}>
                  {({ rule, resource, category, target, namesake, repeated }) => {
                    const hasResourceId = rule.resource_id && rule.resource_id !== resource;
                    const label = hasResourceId && !namesake ? 'Resource and rule IDs' : 'Rule ID';
                    const resourceId = () => (
                      <p class="break-all text-xs text-muted">Resource ID: {rule.resource_id}</p>
                    );
                    const ruleId = () => (
                      <p class="break-all text-xs text-muted">Rule ID: {rule.id}</p>
                    );
                    return (
                      <li class="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-3 gap-y-1 rounded-md border border-border p-3 text-sm text-base-content">
                        <div class="col-span-2 min-w-0 space-y-1 break-words sm:col-span-1">
                          <p class="font-medium">
                            {resource} · <span class="capitalize">{category}</span>
                          </p>
                          <Show when={!rule.resource_id || !rule.category}>
                            <p class="font-medium text-amber-800 dark:text-amber-200">
                              Broad rule: matches{' '}
                              {!rule.resource_id ? 'all resources' : 'this resource'} in{' '}
                              {!rule.category ? 'all categories' : rule.category}.
                            </p>
                          </Show>
                          <Show when={namesake || (repeated && hasResourceId)}>{resourceId()}</Show>
                          <Show when={repeated}>{ruleId()}</Show>
                          <p class="whitespace-pre-wrap text-muted">
                            {rule.description || 'No reason recorded.'}
                          </p>
                        </div>
                        <Show when={!repeated}>
                          <details class="col-start-1 row-start-2 min-w-0 space-y-1">
                            <summary
                              class="min-h-11 w-fit max-w-full cursor-pointer rounded-sm py-3 text-xs font-medium text-base-content focus-visible:outline-2 focus-visible:outline-blue-500 sm:min-h-6 sm:py-1"
                              aria-label={`${label} for ${target}`}
                            >
                              {label}
                            </summary>
                            <Show when={hasResourceId && !namesake}>{resourceId()}</Show>
                            {ruleId()}
                          </details>
                        </Show>
                        <Show when={canManageRules()}>
                          <Button
                            variant="secondary"
                            size="sm"
                            class="col-start-2 row-start-2 min-h-11 sm:row-start-1"
                            disabled={busy()}
                            aria-label={`Remove rule for ${target}`}
                            onClick={(event) => choose(rule, event.currentTarget)}
                          >
                            Remove rule
                          </Button>
                        </Show>
                      </li>
                    );
                  }}
                </For>
              </ul>
            </Show>
            <p class="text-xs leading-5 text-muted">
              <Show when={otherCount() > 0}>
                {otherCount()} other remembered{' '}
                {otherCount() === 1 ? 'decision is' : 'decisions are'} not manual rules and cannot
                be removed here.{' '}
              </Show>
              <Show
                when={sessionCanTriagePatrolFindings()}
                fallback="Individual dismissals are listed in Everything Patrol found."
              >
                To undo a single dismissal, use Reopen finding in Everything Patrol found.
              </Show>
            </p>
          </Show>
        </div>
      </Show>
      <Dialog
        isOpen={Boolean(selected())}
        ariaLabel="Remove suppression rule?"
        ariaDescribedBy={`${descriptionId}-scope ${descriptionId}`}
        onClose={() => {
          if (!busy()) setSelected(undefined);
        }}
        returnFocus={() => trigger}
      >
        <Show when={selected()}>
          {(rule) => (
            <div class="flex min-h-0 flex-col">
              <div class="shrink-0 space-y-3 px-5 pt-5">
                <h2 class="text-base font-semibold text-base-content">Remove suppression rule?</h2>
                <p id={descriptionId} class="text-sm leading-5 text-muted">
                  Only this exact manual rule will be removed. Future matches can appear unless
                  another rule covers them. Existing dismissals and history stay unchanged.
                </p>
              </div>
              <div
                ref={review}
                role="region"
                aria-label="Rule scope and reason"
                tabindex="0"
                class="min-h-0 space-y-4 overflow-y-auto px-5 py-4 focus-visible:outline-2 focus-visible:outline-blue-500"
              >
                <Show when={!rule().resource_id || !rule().category}>
                  <p class="break-words text-sm font-medium text-amber-800 dark:text-amber-200">
                    This broad rule covers {!rule().resource_id ? 'all resources' : 'this resource'}{' '}
                    in {!rule().category ? 'all categories' : rule().category}.
                  </p>
                </Show>
                <dl
                  id={`${descriptionId}-scope`}
                  class="space-y-2 break-words text-sm text-base-content"
                >
                  <div>
                    <dt class="font-medium">Resource</dt>
                    <dd class="break-words">{ruleScope(rule()).resource}</dd>
                  </div>
                  <Show when={rule().resource_id}>
                    <div>
                      <dt class="font-medium">Resource ID</dt>
                      <dd class="break-all">{rule().resource_id}</dd>
                    </div>
                  </Show>
                  <div>
                    <dt class="font-medium">Category</dt>
                    <dd>{ruleScope(rule()).category}</dd>
                  </div>
                  <div>
                    <dt class="font-medium">Rule ID</dt>
                    <dd class="break-all">{rule().id}</dd>
                  </div>
                </dl>
                <dl class="text-sm text-base-content">
                  <div>
                    <dt class="font-medium">Reason</dt>
                    <dd class="whitespace-pre-wrap break-words">
                      {rule().description || 'No reason recorded.'}
                    </dd>
                  </div>
                </dl>
              </div>
              <div class="flex shrink-0 flex-wrap gap-2 border-t border-border px-5 py-4">
                <Button
                  variant="secondary"
                  class="min-h-11"
                  autofocus
                  disabled={busy()}
                  onClick={() => setSelected(undefined)}
                >
                  Cancel
                </Button>
                <Button
                  variant="danger"
                  class="min-h-11"
                  disabled={busy()}
                  onClick={() => void remove()}
                >
                  {busy() ? 'Verifying removal…' : 'Remove this rule'}
                </Button>
              </div>
            </div>
          )}
        </Show>
      </Dialog>
    </details>
  );
}
