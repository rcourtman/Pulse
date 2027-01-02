import { useLocation } from '@solidjs/router';
import {
  For,
  Show,
  createEffect,
  createMemo,
  createSignal,
  createUniqueId,
  onCleanup,
  onMount,
  type Component,
} from 'solid-js';
import {
  getPatrolUpdateSubjects,
  installPatrolUpdatesNow,
  savePatrolUpdates,
  setPatrolStopped,
  stopPatrolUpdates,
  type PatrolUpdateSchedule as Schedule,
  type PatrolUpdateStatus,
  type PatrolUpdateSubject,
} from '@/api/patrol';
import { Button } from '@/components/shared/Button';
import { HelpIcon } from '@/components/shared/HelpIcon';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import { UpgradeButtonLink } from '@/components/shared/UpgradeLink';
import { getUpgradeActionDestination } from '@/stores/licenseCommercial';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import { presentationPolicyHidesUpgradePrompts } from '@/stores/sessionPresentationPolicy';
import { focusWhenShown } from '@/utils/focusRescue';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { PatrolCard } from './PatrolCard';
import {
  PATROL_NEEDS_PRO,
  PATROL_UPDATES_REFRESH_MS,
  canUpdateNow,
  patrolListNote,
  describePatrolUpdateSchedule,
  patrolBackupAge,
  patrolKeptBack,
  PatrolUpdateFields,
  PatrolUpdateFirst,
  suggestedPatrolUpdateSchedule,
} from './PatrolUpdateFields';
import { PatrolUpdateGap } from './PatrolUpdateGap';
import {
  PATROL_CHECKS_UPDATE,
  PATROL_STOPPED_UPDATES,
  patrolUpdateNextStep,
  patrolWaitsForAnother,
} from './patrolUpdateHold';
import { usePatrolResourceName } from './usePatrolResourceName';
import { isPatrolReadUnavailable } from './patrolReadAccess';
import { patrolBehindOnSecurity } from './patrolRoundsPresentation';
import {
  sessionCanActOnPatrolActions,
  sessionCanManagePatrolSettings,
} from './patrolSessionAccess';
import {
  KEEP_UPDATED_QUERY,
  KEEP_UPDATED_SECURITY,
  UPDATE_GAPS_ID,
} from './patrolWorkspaceRouting';

const TOUCH = 'min-h-11 sm:min-h-0';
const CHOOSE_ID = 'patrol-choose-updates';

const KINDS = [
  ['system-container', 'LXC containers'],
  ['vm', 'VMs'],
  ['app-container', 'Docker containers'],
  ['agent', 'Machines'],
] as const;

interface Draft {
  schedule: Schedule;
  triggerId: string;
  chosen: ReadonlySet<string>;
  /** What gets the same updates before the others, if someone chose that. */
  first: string;
  /** Set when a schedule that several things share is being changed. */
  changing: boolean;
}

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
const updates = (n: number) => count(n, 'update', 'updates');
const errorText = (cause: unknown) =>
  cause instanceof Error && cause.message ? cause.message : 'Pulse could not save that. Try again.';
const nameOf = (subject: PatrolUpdateSubject) => subject.name || 'Something Pulse no longer sees';
const showsGap = ({ plan, status }: PatrolUpdateSubject) =>
  !plan?.stopped && !status.installing && status.gap;

const goesFirst = (subjects: readonly PatrolUpdateSubject[]) =>
  subjects.length > 1 ? subjects.find((subject) => subject.plan?.first) : undefined;

const scheduleLabel = (schedule: Schedule) =>
  `${describePatrolUpdateSchedule(schedule)} (${schedule.timezone?.trim() || 'time zone unavailable'})`;

const scheduleKey = (schedule: Schedule) =>
  [
    schedule.days.join(),
    schedule.start_minute,
    schedule.end_minute,
    schedule.timezone,
    schedule.backup_days,
  ].join('|');

const scheduleOf = (schedule: Schedule): Schedule => ({
  days: schedule.days,
  start_minute: schedule.start_minute,
  end_minute: schedule.end_minute,
  timezone: schedule.timezone,
  backup_days: schedule.backup_days,
  first: schedule.first,
});

/** Lets someone hand the updates of many things to Patrol in one go. */
export const PatrolUpdatesPanel: Component = () => {
  const location = useLocation();
  const Name = usePatrolResourceName();
  const now = useRelativeTimeNow();
  // A reload with nothing new keeps the rows, and with them an open dialog and the focus.
  const [subjects, setSubjects] = createSignal<PatrolUpdateSubject[] | null>(null, {
    equals: (a, b) => JSON.stringify(a) === JSON.stringify(b),
  });
  const [draft, setDraft] = createSignal<Draft | null>(null);
  const [progress, setProgress] = createSignal('');
  const [stopping, setStopping] = createSignal('');
  const [errors, setErrors] = createSignal<string[]>([]);
  const [stopped, setStopped] = createSignal(false);
  const [untilRestart, setUntilRestart] = createSignal(false);

  // Without permission to read it, or on an older server, nothing is shown. A read
  // that fails otherwise is said, because this is also where changes are stopped.
  const [unread, setUnread] = createSignal(false);
  const load = () =>
    getPatrolUpdateSubjects()
      .then((view) => {
        setSubjects(view.subjects);
        setStopped(view.stopped);
        setUntilRestart(view.untilRestart);
        setUnread(false);
      })
      .catch((cause) => setUnread(!isPatrolReadUnavailable(cause)));
  const wantsPicker = () =>
    new URLSearchParams(location.search).get(KEEP_UPDATED_QUERY) === KEEP_UPDATED_SECURITY;
  const wantsGaps = createMemo(() => location.hash === `#${UPDATE_GAPS_ID}` && !wantsPicker());
  let pendingVisit: AbortController | undefined;
  onCleanup(() => pendingVisit?.abort());
  const loadForVisit = () => {
    const reading = load();
    if (!wantsGaps() || subjects()) return;
    // Follow the link once, after the list arrives, unless the person has moved on.
    pendingVisit?.abort();
    const pending = new AbortController();
    pendingVisit = pending;
    const cancel = () => pending.abort();
    for (const event of ['pointerdown', 'touchstart', 'wheel', 'keydown']) {
      document.addEventListener(event, cancel, {
        capture: true,
        passive: true,
        signal: pending.signal,
      });
    }
    void reading.then(() => {
      if (pending.signal.aborted) return;
      cancel();
      if (!subjects() || !wantsGaps() || document.activeElement !== document.body) return;
      // The latest read may no longer have a gap. Never pick another setup action.
      const target =
        document.getElementById(UPDATE_GAPS_ID) ?? document.getElementById('patrol-protection-tab');
      target?.focus({ preventScroll: true });
      target?.scrollIntoView?.({ block: 'center' });
    });
  };
  onMount(loadForVisit);
  // An update can start, and end, while someone is looking.
  const refresh = window.setInterval(() => {
    if (
      !document.hidden &&
      !draft() &&
      !progress() &&
      (stopped() || all().some((subject) => subject.plan))
    ) {
      void load();
    }
  }, PATROL_UPDATES_REFRESH_MS);
  onCleanup(() => window.clearInterval(refresh));

  const all = createMemo(() => subjects() ?? []);
  const needsPro = createMemo(() => all().some((subject) => subject.status.needs_pro));
  const canChange = createMemo(() => sessionCanActOnPatrolActions());
  const available = createMemo(() =>
    all().filter((subject) => !subject.status.gap && !subject.plan),
  );
  const waiting = createMemo(() => available().filter((subject) => subject.status.waiting > 0));
  const keptBack = createMemo(() =>
    available().reduce((sum, subject) => sum + (subject.status.kept_back ?? 0), 0),
  );
  const schedules = createMemo(() => {
    const groups = new Map<string, { schedule: Schedule; subjects: PatrolUpdateSubject[] }>();
    for (const subject of all()) {
      if (!subject.plan) continue;
      const key = scheduleKey(subject.plan);
      const group = groups.get(key) ?? { schedule: scheduleOf(subject.plan), subjects: [] };
      group.subjects.push(subject);
      groups.set(key, group);
    }
    return [...groups.values()].sort((a, b) => b.subjects.length - a.subjects.length);
  });
  const emptyCount = () => {
    if (available().some(({ status }) => status.stale_lists))
      return "Pulse can't tell which updates are waiting. Some package lists are missing or old.";
    const local = available().find(({ status }) => status.local_lists);
    if (local) return patrolListNote(local.status);
    return 'No updates are waiting now.';
  };
  const gaps = createMemo(() => {
    const reasons = new Map<string, { status: PatrolUpdateStatus; names: string[] }>();
    for (const subject of all()) {
      const { status } = subject;
      if (!status.gap || subject.plan) continue;
      // Only the commands dialog acts on a particular host.
      const key = JSON.stringify([
        status.gap,
        status.fix,
        status.fix === 'commands' && status.fix_host_id,
      ]);
      const group = reasons.get(key) ?? { status, names: [] };
      group.names.push(nameOf(subject));
      reasons.set(key, group);
    }
    // What a person can fix comes first, and the most there is to win.
    return [...reasons.values()].sort(
      (a, b) =>
        Number(Boolean(b.status.fix)) - Number(Boolean(a.status.fix)) ||
        b.names.length - a.names.length,
    );
  });
  // A scheduled resource already explains its gap in its own row.
  const scheduledTarget = createMemo(() => {
    if (!wantsGaps() || gaps().length) return;
    return schedules()
      .flatMap((group) => group.subjects)
      .find(showsGap);
  });
  const offered = createMemo(() =>
    draft()?.changing
      ? all().filter((subject) => draft()!.chosen.has(subject.resource_id))
      : available(),
  );
  const chosen = createMemo(() =>
    offered().filter((subject) => draft()?.chosen.has(subject.resource_id)),
  );

  const start = (ids: readonly string[] = []) => {
    setErrors([]);
    setDraft({
      schedule: suggestedPatrolUpdateSchedule(true),
      triggerId: CHOOSE_ID,
      chosen: new Set(ids),
      first: '',
      changing: false,
    });
  };

  // "Keep them updated" next to waiting security updates leads here.
  let handedOver = false;
  createEffect(() => {
    const rounds = patrolRoundsStore.rounds();
    if (handedOver || !wantsPicker() || !subjects() || !rounds) return;
    handedOver = true;
    if (needsPro() || !canChange()) return;
    const behind = patrolBehindOnSecurity(rounds);
    start(
      available()
        .map((subject) => subject.resource_id)
        .filter((id) => behind.has(id)),
    );
  });

  const choose = (ids: readonly string[], on: boolean) =>
    setDraft((current) => {
      if (!current) return current;
      const next = new Set(current.chosen);
      for (const id of ids) {
        if (on) next.add(id);
        else next.delete(id);
      }
      return { ...current, chosen: next };
    });

  const save = async () => {
    const { schedule, first } = draft()!;
    const todo = chosen();
    const failed: string[] = [];
    const unsaved = new Set<string>();
    setErrors([]);
    for (const [index, subject] of todo.entries()) {
      setProgress(`Saving ${index + 1} of ${todo.length}`);
      try {
        await savePatrolUpdates(
          subject.resource_id,
          {
            ...schedule,
            backup_days: subject.status.guest ? schedule.backup_days : 0,
            first: subject.resource_id === first,
          },
          subject.plan?.revision ?? 0,
        );
      } catch (cause) {
        failed.push(`${nameOf(subject)}: ${errorText(cause)}`);
        unsaved.add(subject.resource_id);
      }
    }
    await load();
    setProgress('');
    setErrors(failed);
    // What could not be saved stays chosen, so that nobody has to pick it again.
    setDraft((current) => (current && unsaved.size > 0 ? { ...current, chosen: unsaved } : null));
  };

  const change = async (subject: PatrolUpdateSubject, action: () => Promise<unknown>) => {
    setProgress('Saving');
    setErrors([]);
    try {
      await action();
      setStopping('');
      await load();
    } catch (cause) {
      setErrors([`${nameOf(subject)}: ${errorText(cause)}`]);
    } finally {
      setProgress('');
    }
  };

  const Planned: Component<{ subject: PatrolUpdateSubject }> = (props) => {
    const plan = () => props.subject.plan!;
    const status = () => props.subject.status;
    const waits = () => patrolWaitsForAnother(props.subject);
    const trouble = () =>
      !status().installing &&
      Boolean(
        plan().stopped ||
        status().changed ||
        (status().gap && !status().passing) ||
        (plan().last_run?.state === 'skipped' && !waits() && !plan().held?.by_other),
      );
    return (
      <li class="flex flex-wrap items-center justify-between gap-1 py-1 sm:gap-3 sm:py-2">
        <div class="flex min-w-0 grow basis-40 items-start gap-2 text-sm">
          <StatusDot
            variant={trouble() ? 'warning' : 'success'}
            class="mt-1.5"
            ariaLabel={trouble() ? 'Needs you' : 'Fine'}
          />
          <p
            id={scheduledTarget() === props.subject ? UPDATE_GAPS_ID : undefined}
            tabIndex={scheduledTarget() === props.subject ? -1 : undefined}
            class="min-w-0 wrap-break-word"
          >
            <Name id={props.subject.resource_id} name={nameOf(props.subject)} />
            <span class="text-muted">
              :{' '}
              <Show
                when={showsGap(props.subject)}
                fallback={
                  status().changed
                    ? `Patrol installs nothing here. ${status().blocked ?? ''}`
                    : plan().stopped
                      ? `${PATROL_STOPPED_UPDATES} ${plan().last_run?.summary ?? ''}`
                      : status().installing
                        ? 'Patrol is installing updates now.'
                        : [
                            status().waiting > 0
                              ? status().due
                                ? `${updates(status().waiting)} waiting. ${patrolUpdateNextStep(props.subject, stopped())}`.trim()
                                : `${updates(status().waiting)} waiting for the next window.`
                              : status().stale_lists
                                ? 'Its package lists are missing or old. Patrol fetches new ones in the next window.'
                                : status().kept_back
                                  ? ''
                                  : patrolListNote(status()) || 'No updates waiting.',
                            patrolKeptBack(status().kept_back),
                            plan().last_run && !(waits() && plan().last_run!.state === 'skipped')
                              ? `Last time, ${formatRelativeTime(plan().last_run!.at, { now: now() })}: ${plan().last_run!.summary}`
                              : '',
                            plan().watch ? PATROL_CHECKS_UPDATE : '',
                          ]
                            .filter(Boolean)
                            .join(' ')
                }
              >
                <PatrolUpdateGap status={status()} onChanged={() => void load()} />
              </Show>
              <Show when={status().reboot_required}> It needs a restart to finish.</Show>
            </span>
          </p>
        </div>
        <Show when={canChange()}>
          <div class="flex shrink-0 gap-1 max-sm:[&>button]:px-2">
            <Show
              when={stopping() === props.subject.resource_id}
              fallback={
                <>
                  <Show
                    when={
                      (plan().stopped || status().changed) && !status().gap && !status().needs_pro
                    }
                  >
                    <Button
                      variant="secondary"
                      size="sm"
                      class={TOUCH}
                      aria-label={`Carry on updating ${nameOf(props.subject)}`}
                      disabled={Boolean(progress())}
                      onClick={() =>
                        void change(props.subject, () =>
                          savePatrolUpdates(
                            props.subject.resource_id,
                            scheduleOf(plan()),
                            plan().revision,
                            true,
                          ),
                        )
                      }
                    >
                      Carry on
                    </Button>
                  </Show>
                  <Show when={!stopped() && canUpdateNow(props.subject)}>
                    <Button
                      variant="ghost"
                      size="sm"
                      class={TOUCH}
                      aria-label={`Update ${nameOf(props.subject)} now`}
                      disabled={Boolean(progress())}
                      onClick={() =>
                        void change(props.subject, () =>
                          installPatrolUpdatesNow(props.subject.resource_id, plan().revision),
                        )
                      }
                    >
                      Update now
                    </Button>
                  </Show>
                  <Button
                    variant="ghost"
                    size="sm"
                    class={TOUCH}
                    data-turn-off
                    aria-label={`Turn off updates for ${nameOf(props.subject)}`}
                    onClick={() => setStopping(props.subject.resource_id)}
                  >
                    Turn off
                  </Button>
                </>
              }
            >
              <Button
                variant="danger"
                size="sm"
                class={TOUCH}
                isLoading={Boolean(progress())}
                onClick={() =>
                  void change(props.subject, () => stopPatrolUpdates(props.subject.resource_id))
                }
              >
                Stop updating it
              </Button>
              <Button
                ref={focusWhenShown}
                variant="ghost"
                size="sm"
                class={TOUCH}
                aria-label={`Keep updating ${nameOf(props.subject)}`}
                onClick={(event) => {
                  const actions = event.currentTarget.parentElement;
                  setStopping('');
                  queueMicrotask(() =>
                    actions?.querySelector<HTMLElement>('[data-turn-off]')?.focus(),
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
  };

  const stopEverything = async (stop: boolean) => {
    setProgress('Saving');
    setErrors([]);
    try {
      await setPatrolStopped(stop);
      await load();
      return true;
    } catch (cause) {
      setErrors([errorText(cause)]);
      return false;
    } finally {
      setProgress('');
    }
  };

  const EverythingStops: Component = () => {
    const descriptionId = createUniqueId();
    const [asking, setAsking] = createSignal(false);
    let askButton: HTMLButtonElement | undefined;
    return (
      <Show
        when={!stopped()}
        fallback={
          <InlineNotice tone="warning" role="status">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <p>
                All changes are stopped. Pulse installs no updates and carries out no action.
                {untilRestart()
                  ? ' Pulse could not save this, so it ends when Pulse restarts. Check that its disk is not full.'
                  : ''}
              </p>
              <Show when={!draft() && sessionCanManagePatrolSettings()}>
                <Button
                  variant="secondary"
                  size="sm"
                  class={TOUCH}
                  isLoading={Boolean(progress())}
                  onClick={() => void stopEverything(false)}
                >
                  Allow changes again
                </Button>
              </Show>
            </div>
          </InlineNotice>
        }
      >
        <Show when={sessionCanManagePatrolSettings()}>
          <Show
            when={asking()}
            fallback={
              <Button
                ref={askButton}
                variant="secondary"
                size="sm"
                class={TOUCH}
                disabled={Boolean(progress())}
                onClick={() => setAsking(true)}
              >
                Stop all changes
              </Button>
            }
          >
            <div class="flex flex-wrap items-center gap-2">
              <p id={descriptionId} class="text-sm text-base-content">
                Pulse then installs no updates on what it monitors and carries out no action, for
                anyone, until you allow it again. An update that has already begun is finished. It
                doesn't cover updating Pulse itself or adding agents.
              </p>
              <Button
                variant="danger"
                size="sm"
                class={TOUCH}
                isLoading={Boolean(progress())}
                onClick={() => void stopEverything(true).then((done) => done && setAsking(false))}
              >
                Stop all changes
              </Button>
              <Button
                ref={focusWhenShown}
                variant="ghost"
                size="sm"
                class={TOUCH}
                aria-describedby={descriptionId}
                onClick={() => {
                  setAsking(false);
                  queueMicrotask(() => askButton?.focus());
                }}
              >
                Cancel
              </Button>
            </div>
          </Show>
        </Show>
      </Show>
    );
  };

  // Patrol takes turns by itself: the same updates go to one machine first.
  const UpdateAll: Component<{ subjects: PatrolUpdateSubject[] }> = (props) => {
    const descriptionId = createUniqueId();
    const [asking, setAsking] = createSignal(false);
    let askButton: HTMLButtonElement | undefined;
    const ready = () => (stopped() ? [] : props.subjects.filter(canUpdateNow));
    const start = async () => {
      setErrors([]);
      setProgress('Saving');
      const failed: string[] = [];
      for (const subject of ready()) {
        try {
          await installPatrolUpdatesNow(subject.resource_id, subject.plan!.revision);
        } catch (cause) {
          failed.push(`${nameOf(subject)}: ${errorText(cause)}`);
        }
      }
      await load();
      setProgress('');
      setErrors(failed);
    };
    return (
      <Show when={ready().length > 1}>
        <Show
          when={asking()}
          fallback={
            <Button
              ref={askButton}
              variant="secondary"
              size="sm"
              class={`ml-auto ${TOUCH}`}
              disabled={Boolean(progress())}
              onClick={() => setAsking(true)}
            >
              Update {ready().length} now
            </Button>
          }
        >
          <div class="flex w-full flex-wrap items-center gap-2 py-1">
            <p id={descriptionId} class="text-sm text-muted">
              Patrol updates them one at a time. The same updates go to one of them first, and to
              the others once that one has worked for 15 minutes.
            </p>
            <Button
              variant="primary"
              size="sm"
              class={TOUCH}
              isLoading={Boolean(progress())}
              onClick={() => void start()}
            >
              Update {ready().length} now
            </Button>
            <Button
              ref={focusWhenShown}
              variant="ghost"
              size="sm"
              class={TOUCH}
              aria-describedby={descriptionId}
              onClick={() => {
                setAsking(false);
                queueMicrotask(() => askButton?.focus());
              }}
            >
              Cancel
            </Button>
          </div>
        </Show>
      </Show>
    );
  };

  const Picker: Component<{ draft: Draft }> = (props) => (
    <form
      class="space-y-4"
      aria-label="Keep these updated"
      tabIndex={-1}
      ref={(form) =>
        queueMicrotask(() => {
          // A delayed security-update handoff must not interrupt another control.
          if (document.activeElement === document.body) form.focus();
        })
      }
      onSubmit={(event) => {
        event.preventDefault();
        void save();
      }}
    >
      <Show
        when={!props.draft.changing}
        fallback={<p class="text-sm text-muted">For {chosen().map(nameOf).join(', ')}</p>}
      >
        <For each={KINDS}>
          {([kind, label]) => {
            const here = () => offered().filter((subject) => subject.type === kind);
            const ids = () => here().map((subject) => subject.resource_id);
            const everyone = () => ids().every((id) => props.draft.chosen.has(id));
            return (
              <Show when={here().length > 0}>
                <fieldset>
                  <legend class="sr-only">{label}</legend>
                  <div class="flex items-center gap-2">
                    <span class="text-sm font-medium text-base-content" aria-hidden="true">
                      {label}
                    </span>
                    <Button
                      variant="ghost"
                      size="sm"
                      class={TOUCH}
                      aria-label={`${everyone() ? 'Clear' : `Choose all ${ids().length}`} ${label}`}
                      onClick={() => choose(ids(), !everyone())}
                    >
                      {everyone() ? 'Clear' : `Choose all ${ids().length}`}
                    </Button>
                  </div>
                  <div class="mt-1 grid gap-x-4 sm:grid-cols-2 lg:grid-cols-3">
                    <For each={here()}>
                      {(subject) => (
                        <label class="flex min-h-11 cursor-pointer items-center gap-2 text-sm sm:min-h-8">
                          <input
                            type="checkbox"
                            class="h-4 w-4 shrink-0"
                            checked={props.draft.chosen.has(subject.resource_id)}
                            onChange={(event) =>
                              choose([subject.resource_id], event.currentTarget.checked)
                            }
                          />
                          <span class="min-w-0 wrap-anywhere text-base-content">
                            {nameOf(subject)}
                          </span>
                          <Show when={subject.status.waiting > 0}>
                            <span class="shrink-0 text-xs text-muted">
                              {updates(subject.status.waiting)}
                            </span>
                          </Show>
                          <Show when={subject.status.kept_back}>
                            <span class="shrink-0 text-xs text-muted">
                              {subject.status.kept_back} kept back
                            </span>
                          </Show>
                        </label>
                      )}
                    </For>
                  </div>
                </fieldset>
              </Show>
            );
          }}
        </For>
      </Show>
      <PatrolUpdateFields
        schedule={props.draft.schedule}
        guest={chosen().some((subject) => subject.status.guest)}
        onChange={(schedule) => setDraft((current) => current && { ...current, schedule })}
      />
      <Show when={chosen().length > 1}>
        <PatrolUpdateFirst
          things={chosen().map((subject) => ({ id: subject.resource_id, name: nameOf(subject) }))}
          first={props.draft.first}
          onChange={(first) => setDraft((current) => current && { ...current, first })}
        />
      </Show>
      <p class="text-sm text-base-content">
        Saving lets Patrol install updates on this schedule without asking again.
        <Show when={stopped()}> Saving does not lift the stop.</Show>
        <Show when={chosen().some((subject) => subject.plan?.stopped || subject.status.changed)}>
          {' '}
          Stopped updates still require Carry on.
        </Show>
      </p>
      <div class="flex flex-wrap items-center gap-2">
        <Button
          type="submit"
          variant="primary"
          size="sm"
          class={TOUCH}
          disabled={chosen().length === 0}
          isLoading={Boolean(progress())}
        >
          {props.draft.changing
            ? 'Save'
            : chosen().length === 0
              ? 'Choose what to keep updated'
              : `Keep ${count(chosen().length, 'thing', 'things')} updated`}
        </Button>
        <Button
          variant="ghost"
          size="sm"
          class={TOUCH}
          disabled={Boolean(progress())}
          onClick={() => {
            const { triggerId } = props.draft;
            setDraft(null);
            queueMicrotask(() => document.getElementById(triggerId)?.focus());
          }}
        >
          Cancel
        </Button>
        <span role="status" class="text-xs text-muted">
          {progress()}
        </span>
      </div>
    </form>
  );

  return (
    <>
      <Show when={unread()}>
        <InlineNotice
          tone="warning"
          role="alert"
          actionLabel="Try again"
          actionOnClick={loadForVisit}
        >
          Pulse could not load what Patrol keeps updated.
          {subjects() ? ' What you see here may be out of date.' : ' Your schedules still apply.'}
        </InlineNotice>
      </Show>
      <Show when={all().length > 0 || stopped()}>
        <PatrolCard
          id="patrol-updates-title"
          title="Automatic updates"
          testId="patrol-updates"
          help={
            <HelpIcon
              size="xs"
              class="-my-2"
              inline={{
                title: 'Automatic updates',
                description:
                  'Choose what Patrol may update by itself, and when. It updates one thing at a time, checks that what worked before still works, and stops if something broke.',
              }}
            />
          }
          aside={
            <Show when={canChange() && !draft() && available().length > 0}>
              <Show
                when={!needsPro()}
                fallback={
                  <Show
                    when={!presentationPolicyHidesUpgradePrompts()}
                    fallback={<p class="shrink-0 text-sm text-base-content">{PATROL_NEEDS_PRO}</p>}
                  >
                    <UpgradeButtonLink
                      destination={getUpgradeActionDestination('ai_autofix')}
                      size="sm"
                      mobileFullWidth={false}
                      class={`shrink-0 ${TOUCH}`}
                    >
                      Get Pro to turn this on
                    </UpgradeButtonLink>
                  </Show>
                }
              >
                <Button
                  id={CHOOSE_ID}
                  variant={schedules().length > 0 ? 'secondary' : 'primary'}
                  size="sm"
                  class={`shrink-0 ${TOUCH}`}
                  onClick={() => start()}
                >
                  {schedules().length > 0 ? 'Keep more updated' : 'Choose what to keep updated'}
                </Button>
              </Show>
            </Show>
          }
        >
          <div class="space-y-2 px-3 py-2 sm:space-y-3 sm:px-4 sm:py-3">
            <Show when={errors().length > 0}>
              <InlineNotice tone="danger" role="alert">
                <p>Some of that could not be saved.</p>
                <ul class="mt-1 list-disc pl-5">
                  <For each={errors()}>{(message) => <li>{message}</li>}</For>
                </ul>
              </InlineNotice>
            </Show>
            <Show when={stopped()}>
              <EverythingStops />
            </Show>
            <Show
              when={draft()}
              fallback={
                <>
                  <Show when={needsPro() && schedules().length > 0}>
                    <p class="text-sm text-base-content">
                      Patrol isn't installing updates now, because that needs Pulse Pro. These
                      schedules are kept.
                    </p>
                  </Show>
                  <Show when={waiting().length > 0}>
                    <p class="text-sm text-base-content">
                      {updates(waiting().reduce((sum, subject) => sum + subject.status.waiting, 0))}{' '}
                      waiting on{' '}
                      {count(waiting().length, 'unscheduled resource', 'unscheduled resources')}.
                    </p>
                  </Show>
                  <Show when={keptBack() > 0}>
                    <p class="text-sm text-muted">{patrolKeptBack(keptBack())}</p>
                  </Show>
                  <Show when={schedules().length === 0 && waiting().length === 0 && !keptBack()}>
                    <p class="text-sm text-muted">
                      {available().length > 0
                        ? `Patrol can keep ${count(available().length, 'thing', 'things')} updated here. ${emptyCount()}`
                        : "Patrol can't update anything here yet."}
                    </p>
                  </Show>
                  <For each={schedules()}>
                    {(group) => (
                      <section aria-label={`Updated ${scheduleLabel(group.schedule)}`}>
                        <div class="flex flex-wrap items-center justify-between gap-x-3">
                          <h3 class="min-w-0 wrap-anywhere text-sm font-medium text-base-content">
                            {count(group.subjects.length, 'thing', 'things')},{' '}
                            {scheduleLabel(group.schedule)}
                            {group.schedule.backup_days > 0
                              ? `, with a backup from ${patrolBackupAge(group.schedule.backup_days)}`
                              : ''}
                            {goesFirst(group.subjects)
                              ? `. ${nameOf(goesFirst(group.subjects)!)} goes first`
                              : ''}
                          </h3>
                          <Show when={canChange() && !needsPro()}>
                            <UpdateAll subjects={group.subjects} />
                            <Button
                              variant="ghost"
                              size="sm"
                              class={TOUCH}
                              id={`patrol-change-updates-${group.subjects[0].resource_id}`}
                              aria-label={`Change ${scheduleLabel(group.schedule)}`}
                              onClick={(event) => {
                                setErrors([]);
                                setDraft({
                                  schedule: group.schedule,
                                  triggerId: event.currentTarget.id,
                                  chosen: new Set(
                                    group.subjects
                                      .filter((subject) => !subject.status.gap)
                                      .map((subject) => subject.resource_id),
                                  ),
                                  first: goesFirst(group.subjects)?.resource_id ?? '',
                                  changing: true,
                                });
                              }}
                            >
                              Change
                            </Button>
                          </Show>
                        </div>
                        <ul class="divide-y divide-border-subtle">
                          <For each={group.subjects}>
                            {(subject) => <Planned subject={subject} />}
                          </For>
                        </ul>
                      </section>
                    )}
                  </For>
                  <Show when={!stopped()}>
                    <EverythingStops />
                  </Show>
                </>
              }
            >
              {(current) => <Picker draft={current()} />}
            </Show>
            <Show when={gaps().length > 0}>
              <details
                class="text-xs text-muted"
                aria-labelledby={UPDATE_GAPS_ID}
                open={wantsGaps() || available().length + schedules().length === 0}
              >
                <summary id={UPDATE_GAPS_ID} class={`cursor-pointer ${TOUCH}`}>
                  {count(
                    gaps().reduce((sum, { names }) => sum + names.length, 0),
                    "thing Patrol can't update yet",
                    "things Patrol can't update yet",
                  )}
                </summary>
                <ul class="mt-3 space-y-1.5 sm:mt-1">
                  <For each={gaps()}>
                    {({ status, names }) => (
                      <li class="wrap-anywhere">
                        <p class="text-base-content">
                          <PatrolUpdateGap status={status} onChanged={() => void load()} />
                        </p>
                        <Show when={!wantsGaps() && names.length > 6} fallback={names.join(', ')}>
                          <details class="pt-3 pb-1.5 sm:py-0">
                            <summary class={`cursor-pointer ${TOUCH}`}>
                              {names.slice(0, 6).join(', ')} and {names.length - 6} more
                            </summary>
                            {names.slice(6).join(', ')}
                          </details>
                        </Show>
                      </li>
                    )}
                  </For>
                </ul>
              </details>
            </Show>
          </div>
        </PatrolCard>
      </Show>
    </>
  );
};
