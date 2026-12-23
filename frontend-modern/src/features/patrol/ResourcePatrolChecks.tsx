import { For, Show, createEffect, createSignal, on, type Component } from 'solid-js';
import { getPatrolRoundChecks, type PatrolRoundCheck } from '@/api/patrol';
import { Button } from '@/components/shared/Button';
import { StatusDot } from '@/components/shared/StatusDot';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import type { StatusIndicatorVariant } from '@/utils/status';
import { showError } from '@/utils/toast';
import { patrolRoundCheckLabel } from './patrolRoundsPresentation';
import { sessionCanManagePatrolObjectives } from './patrolSessionAccess';

const VARIANT: Record<PatrolRoundCheck['state'], StatusIndicatorVariant> = {
  ok: 'success',
  note: 'info',
  attention: 'warning',
  unknown: 'muted',
};
const STATE_LABEL: Record<PatrolRoundCheck['state'], string> = {
  ok: 'Fine',
  note: 'Worth knowing',
  attention: 'Needs you',
  unknown: "Can't check",
};

/** What Patrol checks on one thing by itself, and what it found last time. */
export const ResourcePatrolChecks: Component<{ resourceId: string }> = (props) => {
  patrolRoundsStore.use();
  const now = useRelativeTimeNow();
  const [checks, setChecks] = createSignal<PatrolRoundCheck[]>([]);
  const [busy, setBusy] = createSignal('');

  const load = async (resourceId: string) => {
    // Without a round there is nothing to show, and the rest still works.
    const next = await getPatrolRoundChecks(resourceId).catch(() => []);
    if (props.resourceId === resourceId) setChecks(next);
  };
  createEffect(
    on(
      () => [props.resourceId, patrolRoundsStore.rounds()?.completed_at] as const,
      ([resourceId], previous) => {
        if (previous?.[0] !== resourceId) setChecks([]);
        void load(resourceId);
      },
    ),
  );

  const accept = async (check: PatrolRoundCheck) => {
    setBusy(check.id);
    try {
      await patrolRoundsStore.change({
        resource_id: props.resourceId,
        check: check.id,
        accepted: !check.accepted,
      });
      await load(props.resourceId);
    } catch (cause) {
      showError(cause instanceof Error ? cause.message : 'Pulse could not save that.');
    } finally {
      setBusy('');
    }
  };

  return (
    <Show when={checks().length > 0}>
      <section aria-label="What Patrol checks here" data-testid="resource-patrol-checks">
        <div class="flex flex-wrap items-baseline justify-between gap-x-3">
          <h4 class="text-sm font-semibold text-base-content">Patrol checks this by itself</h4>
          <Show when={patrolRoundsStore.rounds()?.completed_at}>
            {(at) => (
              <span class="text-xs text-muted">
                Last look {formatRelativeTime(at(), { now: now() })}
              </span>
            )}
          </Show>
        </div>
        <ul class="mt-1.5 divide-y divide-border rounded-lg border border-border">
          <For each={checks()}>
            {(check) => {
              const variant = () => (check.accepted ? 'info' : VARIANT[check.state]);
              return (
                <li class="flex flex-col gap-1 px-3 py-2 text-sm sm:flex-row sm:items-center sm:justify-between">
                  <div class="flex min-w-0 items-start gap-2">
                    <StatusDot
                      variant={variant()}
                      ariaLabel={STATE_LABEL[check.state]}
                      title={STATE_LABEL[check.state]}
                      class="mt-1.5"
                    />
                    <p class="min-w-0 wrap-break-word">
                      <span class="text-base-content">{patrolRoundCheckLabel(check.id)}</span>
                      <span class="text-muted">
                        : {check.summary}
                        {check.accepted ? ' You said this is fine.' : ''}
                      </span>
                    </p>
                  </div>
                  <Show
                    when={
                      check.state === 'attention' &&
                      (check.accepted || check.id !== 'automatic_updates') &&
                      sessionCanManagePatrolObjectives()
                    }
                  >
                    <Button
                      variant="ghost"
                      size="sm"
                      class="min-h-11 shrink-0 self-start sm:min-h-0 sm:self-auto"
                      isLoading={busy() === check.id}
                      onClick={() => void accept(check)}
                    >
                      {check.accepted ? 'Ask me again' : 'This is fine'}
                    </Button>
                  </Show>
                </li>
              );
            }}
          </For>
        </ul>
      </section>
    </Show>
  );
};
