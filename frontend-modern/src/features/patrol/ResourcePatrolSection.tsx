import { For, Show, createMemo, createSignal, type Component } from 'solid-js';
import CheckIcon from 'lucide-solid/icons/check';
import MinusIcon from 'lucide-solid/icons/minus';
import {
  createPatrolObjective,
  deletePatrolObjective,
  readPatrolInstruction,
  updatePatrolObjective,
  type PatrolInstructionPart,
  type PatrolObjective,
} from '@/api/patrol';
import { Button } from '@/components/shared/Button';
import { FormTextarea } from '@/components/shared/FormTextarea';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import { useKioskMode } from '@/hooks/useKioskMode';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { patrolWatchStore } from '@/stores/patrolWatches';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanAccessAlertDestinations } from '@/stores/sessionSettingsCapabilities';
import { focusWhenShown, rescueFocus } from '@/utils/focusRescue';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { PatrolAppConnection } from './PatrolAppConnection';
import { ResourcePatrolChecks } from './ResourcePatrolChecks';
import { PatrolUpdateSchedule } from './PatrolUpdateSchedule';
import { presentPatrolWatch } from './patrolWatchPresentation';
import {
  sessionCanManagePatrolObjectives,
  sessionCanManagePatrolSettings,
} from './patrolSessionAccess';

interface ResourcePatrolSectionProps {
  resourceId: string;
  resourceName: string;
  /** False for things with no disk of their own, such as a Docker container. */
  hasDisk?: boolean;
}

const DISK_SUGGESTION = 'Tell me 7 days before the disk fills up';
const SUGGESTIONS = ['Tell me if it stops', DISK_SUGGESTION] as const;

const LINK_CLASS = 'text-blue-600 underline underline-offset-2 dark:text-blue-400';

const errorText = (error: unknown, fallback: string) =>
  error instanceof Error && error.message ? error.message : fallback;

/** Where someone tells Patrol, in their own words, what to look after here. */
export const ResourcePatrolSection: Component<ResourcePatrolSectionProps> = (props) => {
  patrolWatchStore.use();
  const now = useRelativeTimeNow();
  const alerts = useAlertsActivation();
  const kioskMode = useKioskMode();
  const canOpenNotifications = () =>
    !kioskMode() && !presentationPolicyIsReadOnly() && sessionCanAccessAlertDestinations();
  const renderNotificationsLink = (label: string) => (
    <a href="/alerts/notifications" class={LINK_CLASS}>
      {label}
    </a>
  );
  const [text, setText] = createSignal('');
  const [parts, setParts] = createSignal<PatrolInstructionPart[] | null>(null);
  const [busy, setBusy] = createSignal(false);
  let instruction: HTMLTextAreaElement | undefined;
  const [busyId, setBusyId] = createSignal('');
  const [removingId, setRemovingId] = createSignal('');
  const [error, setError] = createSignal('');
  const [appInstruction, setAppInstruction] = createSignal('');

  const canManage = createMemo(() => sessionCanManagePatrolObjectives());
  const objectives = createMemo(() =>
    patrolWatchStore
      .forResource(props.resourceId)
      .filter((objective) => objective.status !== 'archived'),
  );
  const existing = createMemo(() => new Set(objectives().map((objective) => objective.brief)));
  const isNew = (part: PatrolInstructionPart) =>
    part.ready && Boolean(part.brief) && !existing().has(part.brief!);
  const startable = createMemo(() => (parts() ?? []).filter(isNew));
  const suggestions = createMemo(() => {
    const app = appInstruction();
    return [...(app ? [app] : []), ...SUGGESTIONS].filter(
      (brief) => !existing().has(brief) && (props.hasDisk !== false || brief !== DISK_SUGGESTION),
    );
  });

  const read = async () => {
    if (!text().trim() || busy()) return;
    setBusy(true);
    setError('');
    try {
      setParts(await readPatrolInstruction(text().trim(), props.resourceId));
    } catch (cause) {
      setError(errorText(cause, 'Patrol could not read that. Try again.'));
    } finally {
      setBusy(false);
    }
  };

  const start = async () => {
    setBusy(true);
    setError('');
    try {
      for (const part of startable()) {
        await createPatrolObjective({ brief: part.brief!, resource_ids: [props.resourceId] });
      }
      setText('');
      setParts(null);
    } catch (cause) {
      setError(errorText(cause, 'Patrol could not save that. Try again.'));
    } finally {
      await patrolWatchStore.refresh();
      setBusy(false);
    }
  };

  const change = async (objective: PatrolObjective, action: () => Promise<unknown>) => {
    setBusyId(objective.id);
    setError('');
    try {
      await action();
      setRemovingId('');
    } catch (cause) {
      setError(errorText(cause, 'Patrol could not change that. Try again.'));
    } finally {
      await patrolWatchStore.refresh();
      setBusyId('');
    }
  };

  const partHeading = (part: PatrolInstructionPart) => {
    const heading = part.brief || part.text;
    const capitalized = heading.charAt(0).toUpperCase() + heading.slice(1);
    return part.brief && existing().has(part.brief)
      ? `${capitalized} (already watching)`
      : capitalized;
  };

  return (
    <div ref={rescueFocus} class="space-y-4" data-testid="resource-patrol-section">
      <Show when={error()}>
        <InlineNotice tone="danger" role="alert">
          {error()}
        </InlineNotice>
      </Show>

      <ResourcePatrolChecks resourceId={props.resourceId} />

      <PatrolUpdateSchedule resourceId={props.resourceId} />

      <Show when={sessionCanManagePatrolSettings()}>
        <PatrolAppConnection
          resourceId={props.resourceId}
          onChange={(app) => {
            setAppInstruction(app?.instruction ?? '');
            void patrolWatchStore.refresh();
          }}
        />
      </Show>

      <Show when={canManage()}>
        <Show
          when={parts()}
          fallback={
            <form
              class="space-y-2"
              onSubmit={(event) => {
                event.preventDefault();
                void read();
              }}
            >
              <FormTextarea
                ref={instruction}
                label={`What else should Patrol look after in ${props.resourceName}?`}
                rows="2"
                maxlength="2048"
                density="compact"
                fieldBaseClass="block"
                textareaClass="mt-1.5"
                value={text()}
                onInput={(event) => setText(event.currentTarget.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
                    event.preventDefault();
                    void read();
                  }
                }}
                placeholder="For example: tell me if it stops, or if memory stays over 90%"
              />
              <div class="flex flex-wrap items-center gap-2">
                <Button
                  type="submit"
                  variant="primary"
                  size="sm"
                  class="min-h-11 sm:min-h-0"
                  disabled={!text().trim()}
                  isLoading={busy()}
                >
                  Continue
                </Button>
                <For each={suggestions()}>
                  {(suggestion) => (
                    <Button
                      variant="secondary"
                      size="sm"
                      class="min-h-11 sm:min-h-0"
                      disabled={busy()}
                      onClick={() => {
                        setText(suggestion);
                        void read();
                      }}
                    >
                      {suggestion}
                    </Button>
                  )}
                </For>
              </div>
            </form>
          }
        >
          {(understood) => (
            <section
              class="rounded-lg border border-border p-3 focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
              ref={focusWhenShown}
              tabindex="-1"
              aria-label="How Patrol understood you"
            >
              <h3 class="text-sm font-semibold text-base-content">
                {startable().length > 0
                  ? 'Patrol will do this'
                  : 'Patrol has nothing new to start from that'}
              </h3>
              <ul class="mt-2 space-y-2">
                <For each={understood()}>
                  {(part) => (
                    <li class="flex items-start gap-2 text-sm">
                      <Show
                        when={isNew(part)}
                        fallback={
                          <MinusIcon
                            class="mt-0.5 h-4 w-4 shrink-0 text-muted"
                            aria-hidden="true"
                          />
                        }
                      >
                        <CheckIcon
                          class="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400"
                          aria-hidden="true"
                        />
                      </Show>
                      <div class="min-w-0">
                        <p class="wrap-break-word text-base-content">{partHeading(part)}</p>
                        <p class="text-xs text-muted">{part.detail}</p>
                      </div>
                    </li>
                  )}
                </For>
              </ul>
              <div class="mt-3 flex flex-wrap gap-2">
                <Show when={startable().length > 0}>
                  <Button
                    variant="primary"
                    size="sm"
                    class="min-h-11 sm:min-h-0"
                    isLoading={busy()}
                    onClick={() => void start()}
                  >
                    Start watching
                  </Button>
                </Show>
                <Button
                  variant="secondary"
                  size="sm"
                  class="min-h-11 sm:min-h-0"
                  disabled={busy()}
                  onClick={() => {
                    setParts(null);
                    queueMicrotask(() => instruction?.focus());
                  }}
                >
                  Change it
                </Button>
              </div>
            </section>
          )}
        </Show>
      </Show>

      <section aria-label="What Patrol is watching here">
        <Show
          when={objectives().length > 0}
          fallback={
            <p class="text-sm text-muted">
              {patrolWatchStore.failed() && !patrolWatchStore.loaded()
                ? "Pulse couldn't load your instructions."
                : patrolWatchStore.loaded()
                  ? 'You have not given Patrol any instructions here yet.'
                  : 'Loading…'}
            </p>
          }
        >
          <h3 class="text-sm font-semibold text-base-content">Your instructions</h3>
          <ul class="mt-1.5 divide-y divide-border rounded-lg border border-border">
            <For each={objectives()}>
              {(objective) => {
                const presentation = () => presentPatrolWatch(objective);
                const paused = () => objective.status === 'paused';
                const pending = () => busyId() === objective.id;
                return (
                  <li class="flex flex-col gap-2 px-3 py-2 sm:flex-row sm:items-center sm:justify-between">
                    <div class="flex min-w-0 items-start gap-2">
                      <StatusDot
                        variant={presentation().variant}
                        ariaLabel={presentation().label}
                        title={presentation().label}
                        class="mt-1.5"
                      />
                      <div class="min-w-0">
                        <p class="wrap-break-word text-sm text-base-content">{objective.brief}</p>
                        <p class="text-xs text-muted">
                          {presentation().detail}
                          <Show when={!paused() && objective.watch?.checked_at}>
                            {(checkedAt) => (
                              <> Checked {formatRelativeTime(checkedAt(), { now: now() })}.</>
                            )}
                          </Show>
                        </p>
                      </div>
                    </div>
                    <Show when={canManage()}>
                      <div class="flex shrink-0 gap-1">
                        <Show
                          when={removingId() === objective.id}
                          fallback={
                            <>
                              <Button
                                variant="ghost"
                                size="sm"
                                class="min-h-11 sm:min-h-0"
                                disabled={pending()}
                                aria-label={`${paused() ? 'Resume' : 'Pause'}: ${objective.brief}`}
                                onClick={() =>
                                  void change(objective, () =>
                                    updatePatrolObjective(objective.id, {
                                      revision: objective.revision,
                                      status: paused() ? 'active' : 'paused',
                                    }),
                                  )
                                }
                              >
                                {paused() ? 'Resume' : 'Pause'}
                              </Button>
                              <Button
                                variant="ghost"
                                size="sm"
                                class="min-h-11 sm:min-h-0"
                                disabled={pending()}
                                data-remove-watch
                                aria-label={`Remove: ${objective.brief}`}
                                onClick={() => setRemovingId(objective.id)}
                              >
                                Remove
                              </Button>
                            </>
                          }
                        >
                          <Button
                            variant="danger"
                            size="sm"
                            class="min-h-11 sm:min-h-0"
                            isLoading={pending()}
                            onClick={() =>
                              void change(objective, () =>
                                deletePatrolObjective(objective.id, objective.revision),
                              )
                            }
                          >
                            Stop watching
                          </Button>
                          <Button
                            ref={focusWhenShown}
                            variant="ghost"
                            size="sm"
                            class="min-h-11 sm:min-h-0"
                            aria-label={`Keep watching: ${objective.brief}`}
                            disabled={pending()}
                            onClick={(event) => {
                              const actions = event.currentTarget.parentElement;
                              setRemovingId('');
                              queueMicrotask(() =>
                                actions?.querySelector<HTMLElement>('[data-remove-watch]')?.focus(),
                              );
                            }}
                          >
                            Keep
                          </Button>
                        </Show>
                      </div>
                    </Show>
                  </li>
                );
              }}
            </For>
          </ul>
          <p class="mt-1.5 text-xs text-muted">
            <Show
              when={alerts.activationState() === null || alerts.notificationDeliveryEnabled()}
              fallback={
                <>
                  Notifications are off, so Patrol only shows problems here.
                  <Show when={canOpenNotifications()}>
                    {' '}
                    {renderNotificationsLink('View notification settings')}
                  </Show>
                </>
              }
            >
              Patrol tells you the same way as{' '}
              <Show when={canOpenNotifications()} fallback="your other alerts">
                {renderNotificationsLink('your other alerts')}
              </Show>
              .
            </Show>
          </p>
        </Show>
      </section>
    </div>
  );
};
