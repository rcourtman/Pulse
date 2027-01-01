import { A } from '@solidjs/router';
import {
  For,
  Show,
  createMemo,
  createSignal,
  createUniqueId,
  onCleanup,
  onMount,
  type Component,
} from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import PlusIcon from 'lucide-solid/icons/plus';
import PencilIcon from 'lucide-solid/icons/pencil';
import PauseIcon from 'lucide-solid/icons/pause';
import PlayIcon from 'lucide-solid/icons/play';
import TrashIcon from 'lucide-solid/icons/trash-2';
import XIcon from 'lucide-solid/icons/x';
import { Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { FormTextarea } from '@/components/shared/FormTextarea';
import { ResourcePicker, type SelectedResource } from '@/components/Settings/ResourcePicker';
import {
  createPatrolObjective,
  deletePatrolObjective,
  getPatrolObjectives,
  updatePatrolObjective,
  type PatrolObjective,
} from '@/api/patrol';
import { StatusIndicatorBadge } from '@/components/shared/StatusIndicatorBadge';
import { buildResourcePagePath } from '@/features/platformNavigation/resourcePagePath';
import { useResources } from '@/hooks/useResources';
import type { Resource } from '@/types/resource';
import { formatRelativeTime } from '@/utils/format';
import { focusWhenShown } from '@/utils/focusRescue';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getPreferredInfrastructureDisplayName } from '@/utils/resourceIdentity';
import { showError, showSuccess } from '@/utils/toast';
import { HelpIcon } from '@/components/shared/HelpIcon';
import { PatrolCard } from './PatrolCard';
import { sessionCanManagePatrolObjectives } from './patrolSessionAccess';
import {
  countPatrolWatches,
  describePatrolWatchCount,
  presentPatrolWatch,
} from './patrolWatchPresentation';

const formatObjectiveError = (error: unknown): string =>
  error instanceof Error ? error.message : 'The instruction could not be saved.';

const STARTER_OBJECTIVES = [
  'Tell me if it stops',
  'Tell me 7 days before the disk fills up',
  'Tell me if memory stays above 90%',
] as const;

const MAX_NAMED_RESOURCES = 4;
const WATCH_ONLY = 'Watching does not authorize changes.';

/** Where an instruction applies, as links to those resources. */
const ObjectiveScope: Component<{
  objective: PatrolObjective;
  resourceById: ReadonlyMap<string, Resource>;
}> = (props) => {
  const ids = () => props.objective.scope.resource_ids;
  const names = (start: number, end?: number) => (
    <For each={ids().slice(start, end)}>
      {(id, index) => (
        <>
          {index() > 0 ? ', ' : ''}
          <Show when={props.resourceById.get(id)} fallback="Something Pulse no longer sees">
            {(resource) => {
              const name = () => getPreferredInfrastructureDisplayName(resource());
              return (
                <Show when={buildResourcePagePath({ id, resource: resource() })} fallback={name()}>
                  {(href) => (
                    <A
                      href={href()}
                      class="text-blue-600 underline-offset-2 hover:underline dark:text-blue-400"
                    >
                      {name()}
                    </A>
                  )}
                </Show>
              );
            }}
          </Show>
        </>
      )}
    </For>
  );
  const remaining = () => ids().length - MAX_NAMED_RESOURCES;
  return (
    <Show when={ids().length > 0} fallback="Everything">
      {names(0, MAX_NAMED_RESOURCES)}
      <Show when={remaining() > 0}>
        <details>
          <summary class="w-fit cursor-pointer rounded-xs py-3.5 font-medium text-blue-700 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 sm:py-1 dark:text-blue-300">
            {remaining()} more {remaining() === 1 ? 'resource' : 'resources'}
          </summary>
          {names(MAX_NAMED_RESOURCES)}
        </details>
      </Show>
    </Show>
  );
};

export const PatrolObjectivesPanel: Component = () => {
  let dialogReturnFocus: HTMLElement | null = null;
  let addButton: HTMLButtonElement | undefined;
  const { resources } = useResources();
  const [state, setState] = createStore<{ objectives: PatrolObjective[] }>({ objectives: [] });
  const objectives = () => state.objectives;
  let loaded = false;
  let latestRequest = 0;
  const [loading, setLoading] = createSignal(true);
  const [loadError, setLoadError] = createSignal('');
  const [dialogOpen, setDialogOpen] = createSignal(false);
  const [editing, setEditing] = createSignal<PatrolObjective | null>(null);
  const [brief, setBrief] = createSignal('');
  const [context, setContext] = createSignal('');
  const [selectedResources, setSelectedResources] = createSignal<SelectedResource[]>([]);
  const [scopeOpen, setScopeOpen] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  const [mutatingId, setMutatingId] = createSignal('');
  const [confirmingDeleteId, setConfirmingDeleteId] = createSignal('');
  const scopePanelId = createUniqueId();

  const resourceById = createMemo(
    () => new Map(resources().map((resource) => [resource.id, resource])),
  );
  const canManageObjectives = createMemo(() => sessionCanManagePatrolObjectives());
  const count = createMemo(() => countPatrolWatches(objectives()));
  const now = useRelativeTimeNow();
  // What needs someone comes first. Everything else keeps its order.
  const orderedObjectives = createMemo(() => {
    const needsAttention = (objective: PatrolObjective) =>
      presentPatrolWatch(objective).variant === 'warning';
    return [
      ...objectives().filter(needsAttention),
      ...objectives().filter((objective) => !needsAttention(objective)),
    ];
  });

  const loadObjectives = async (quiet = false) => {
    if (!quiet) setLoading(true);
    const request = ++latestRequest;
    try {
      const next = await getPatrolObjectives();
      if (request !== latestRequest) return;
      // Update in place, so a refresh never replaces a row someone is using.
      setState('objectives', reconcile(next, { key: 'id' }));
      loaded = true;
      setLoadError('');
    } catch (error) {
      // One missed refresh is no reason to take the list off the screen.
      if (request === latestRequest && !(quiet && loaded)) {
        setLoadError(formatObjectiveError(error));
      }
    } finally {
      if (!quiet) setLoading(false);
    }
  };

  onMount(() => {
    void loadObjectives();
    const refresh = () => {
      if (document.visibilityState === 'visible' && !dialogOpen()) void loadObjectives(true);
    };
    const timer = window.setInterval(refresh, 15_000);
    document.addEventListener('visibilitychange', refresh);
    onCleanup(() => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', refresh);
    });
  });

  const resetForm = () => {
    setEditing(null);
    setBrief('');
    setContext('');
    setSelectedResources([]);
    setScopeOpen(false);
    setSaving(false);
  };

  const restoreDialogFocus = () => {
    const target = dialogReturnFocus;
    dialogReturnFocus = null;
    queueMicrotask(() => {
      // An example goes away with the first instruction.
      (target && document.contains(target) ? target : addButton)?.focus();
    });
  };

  const closeDialog = () => {
    if (saving()) return;
    setDialogOpen(false);
    resetForm();
    restoreDialogFocus();
  };

  const openCreate = (trigger: HTMLElement, starterBrief = '') => {
    if (!canManageObjectives()) return;
    dialogReturnFocus = trigger;
    resetForm();
    setBrief(starterBrief);
    setScopeOpen(true);
    setDialogOpen(true);
  };

  const openEdit = (objective: PatrolObjective, trigger: HTMLElement) => {
    if (!canManageObjectives()) return;
    setConfirmingDeleteId('');
    dialogReturnFocus = trigger;
    // A copy, so that a refresh can't change the revision being edited.
    setEditing({ ...objective });
    setBrief(objective.brief);
    setContext(objective.optional_context ?? '');
    const selected = objective.scope.resource_ids.map((id) => {
      const resource = resourceById().get(id);
      return {
        id,
        type: resource?.type ?? 'agent',
        name: resource ? getPreferredInfrastructureDisplayName(resource) : id,
      } satisfies SelectedResource;
    });
    setSelectedResources(selected);
    setScopeOpen(selected.length > 0);
    setDialogOpen(true);
  };

  const saveObjective = async () => {
    if (!canManageObjectives()) return;
    const normalizedBrief = brief().trim();
    if (!normalizedBrief) return;
    setSaving(true);
    try {
      const current = editing();
      const payload = {
        brief: normalizedBrief,
        optional_context: context().trim(),
        resource_ids: selectedResources().map((resource) => resource.id),
      };
      if (current) {
        await updatePatrolObjective(current.id, { revision: current.revision, ...payload });
        showSuccess('Instruction saved', 'Patrol is working out how to watch it.');
      } else {
        await createPatrolObjective(payload);
        showSuccess('Instruction added', 'Patrol is working out how to watch it.');
      }
      setDialogOpen(false);
      resetForm();
      restoreDialogFocus();
      await loadObjectives(true);
    } catch (error) {
      showError('Could not save the instruction', formatObjectiveError(error));
      setSaving(false);
    }
  };

  const setObjectiveStatus = async (objective: PatrolObjective, status: 'active' | 'paused') => {
    if (!canManageObjectives()) return;
    setConfirmingDeleteId('');
    setMutatingId(objective.id);
    try {
      await updatePatrolObjective(objective.id, { revision: objective.revision, status });
      await loadObjectives(true);
    } catch (error) {
      showError('Could not update the instruction', formatObjectiveError(error));
    } finally {
      setMutatingId('');
    }
  };

  const cancelDelete = (button: HTMLElement) => {
    const actions = button.parentElement;
    setConfirmingDeleteId('');
    queueMicrotask(() => actions?.querySelector<HTMLElement>('[data-delete-instruction]')?.focus());
  };

  const removeObjective = async (objective: PatrolObjective) => {
    if (!canManageObjectives()) return;
    setMutatingId(objective.id);
    try {
      await deletePatrolObjective(objective.id, objective.revision);
      setConfirmingDeleteId('');
      // A refresh that began before the delete would bring it back.
      latestRequest += 1;
      setState('objectives', (current) => current.filter((item) => item.id !== objective.id));
      showSuccess('Instruction deleted');
    } catch (error) {
      showError('Could not delete the instruction', formatObjectiveError(error));
    } finally {
      setMutatingId('');
    }
  };

  return (
    <PatrolCard
      id="patrol-objectives-title"
      title="What you asked Patrol to watch"
      help={
        <HelpIcon
          size="xs"
          class="-my-2"
          inline={{
            title: 'What you asked Patrol to watch',
            description: 'Say it in your own words. You can also do this from any VM or container.',
          }}
        />
      }
      aside={
        <Show when={canManageObjectives()}>
          <Button
            ref={addButton}
            variant="primary"
            size="sm"
            class="min-h-11 sm:min-h-0"
            aria-label="Add instruction"
            onClick={(event) => openCreate(event.currentTarget)}
          >
            <PlusIcon class="mr-2 h-4 w-4" aria-hidden="true" />
            <span>
              Add<span class="hidden sm:inline"> instruction</span>
            </span>
          </Button>
        </Show>
      }
    >
      <div class="px-3 py-2 sm:px-4 sm:py-3">
        <Show
          when={!loading()}
          fallback={
            <p role="status" class="py-3 text-sm text-muted">
              Loading…
            </p>
          }
        >
          <Show
            when={!loadError()}
            fallback={
              <div
                role="alert"
                class="rounded-lg border border-red-300 bg-red-50 p-4 text-sm text-red-900 dark:border-red-800/60 dark:bg-red-950/30 dark:text-red-100"
              >
                <p>What Patrol is watching could not be loaded.</p>
                <Button
                  class="mt-3 min-h-11 sm:min-h-0"
                  size="sm"
                  onClick={() => void loadObjectives()}
                >
                  Try again
                </Button>
              </div>
            }
          >
            <Show
              when={objectives().length > 0}
              fallback={
                <div>
                  <Show
                    when={canManageObjectives()}
                    fallback={
                      <>
                        <p class="text-sm font-semibold text-base-content">
                          Patrol hasn't been asked to watch anything yet
                        </p>
                        <p class="mt-1 max-w-2xl text-xs leading-5 text-muted">
                          Instructions added by an administrator appear here with how each one is
                          doing.
                        </p>
                      </>
                    }
                  >
                    <p class="text-sm font-semibold text-base-content">Nothing yet</p>
                    <p class="mt-1 max-w-2xl text-xs leading-5 text-muted">
                      Choose a check and where it applies. These work without AI.
                    </p>
                    <div
                      class="mt-2 flex flex-wrap gap-2"
                      role="group"
                      aria-label="Example instructions"
                    >
                      <For each={STARTER_OBJECTIVES}>
                        {(starter) => (
                          <Button
                            variant="secondary"
                            size="sm"
                            class="min-h-11 sm:min-h-0"
                            onClick={(event) => openCreate(event.currentTarget, starter)}
                          >
                            {starter}
                          </Button>
                        )}
                      </For>
                    </div>
                  </Show>
                </div>
              }
            >
              <>
                <p class="mb-2 text-sm text-muted sm:mb-3" aria-live="polite">
                  <Show when={count().active > 0} fallback="Everything here is paused.">
                    <span class="text-base-content">{describePatrolWatchCount(count())}.</span>
                  </Show>
                  <Show when={count().attention > 0}>
                    {' '}
                    <span class="font-medium text-amber-700 dark:text-amber-300">
                      {count().attention} {count().attention === 1 ? 'needs' : 'need'} attention.
                    </span>
                  </Show>{' '}
                  {WATCH_ONLY}
                </p>
                <div class="divide-y divide-border rounded-lg border border-border">
                  <For each={orderedObjectives()}>
                    {(objective) => {
                      const presentation = () => presentPatrolWatch(objective);
                      return (
                        <article class="flex flex-col gap-3 p-3 sm:p-4 lg:flex-row lg:items-start lg:justify-between">
                          <div class="min-w-0 flex-1">
                            <div class="flex flex-wrap items-center gap-2">
                              <h3 class="wrap-break-word text-sm font-semibold text-base-content">
                                {objective.brief}
                              </h3>
                              <StatusIndicatorBadge
                                variant={presentation().variant}
                                label={presentation().label}
                                size="xs"
                                shape="rounded"
                              />
                            </div>
                            <p class="mt-1 text-sm text-muted">
                              {presentation().detail}
                              <Show when={objective.watch?.checked_at}>
                                {(checkedAt) => (
                                  <> Last look {formatRelativeTime(checkedAt(), { now: now() })}.</>
                                )}
                              </Show>
                            </p>
                            <div class="mt-2 wrap-anywhere text-xs text-muted">
                              <ObjectiveScope objective={objective} resourceById={resourceById()} />
                            </div>
                          </div>
                          <Show when={canManageObjectives()}>
                            <div class="flex flex-wrap items-center gap-2">
                              <Show
                                when={confirmingDeleteId() === objective.id}
                                fallback={
                                  <>
                                    <Button
                                      variant="ghost"
                                      size="sm"
                                      class="min-h-11 sm:min-h-0"
                                      disabled={mutatingId() === objective.id}
                                      onClick={() =>
                                        void setObjectiveStatus(
                                          objective,
                                          objective.status === 'paused' ? 'active' : 'paused',
                                        )
                                      }
                                    >
                                      {objective.status === 'paused' ? (
                                        <PlayIcon class="mr-2 h-4 w-4" aria-hidden="true" />
                                      ) : (
                                        <PauseIcon class="mr-2 h-4 w-4" aria-hidden="true" />
                                      )}
                                      {objective.status === 'paused' ? 'Resume' : 'Pause'}
                                    </Button>
                                    <Button
                                      variant="ghost"
                                      size="sm"
                                      class="min-h-11 sm:min-h-0"
                                      onClick={(event) => openEdit(objective, event.currentTarget)}
                                    >
                                      <PencilIcon class="mr-2 h-4 w-4" aria-hidden="true" />
                                      Edit
                                    </Button>
                                    <Button
                                      variant="ghost"
                                      size="sm"
                                      class="min-h-11 sm:min-h-0"
                                      disabled={mutatingId() === objective.id}
                                      data-delete-instruction
                                      onClick={() => setConfirmingDeleteId(objective.id)}
                                    >
                                      <TrashIcon class="mr-2 h-4 w-4" aria-hidden="true" />
                                      Delete
                                    </Button>
                                  </>
                                }
                              >
                                <span
                                  id={`${scopePanelId}-delete`}
                                  role="status"
                                  class="w-full text-xs font-medium text-red-700 dark:text-red-300 sm:w-auto"
                                >
                                  Stop watching this?
                                </span>
                                <Button
                                  variant="danger"
                                  size="sm"
                                  class="min-h-11 sm:min-h-0"
                                  disabled={mutatingId() === objective.id}
                                  isLoading={mutatingId() === objective.id}
                                  onClick={() => void removeObjective(objective)}
                                >
                                  Confirm delete
                                </Button>
                                <Button
                                  ref={focusWhenShown}
                                  aria-describedby={`${scopePanelId}-delete`}
                                  variant="ghost"
                                  size="sm"
                                  class="min-h-11 sm:min-h-0"
                                  disabled={mutatingId() === objective.id}
                                  onClick={(event) => cancelDelete(event.currentTarget)}
                                >
                                  Cancel
                                </Button>
                              </Show>
                            </div>
                          </Show>
                        </article>
                      );
                    }}
                  </For>
                </div>
              </>
            </Show>
          </Show>
        </Show>
      </div>

      <Dialog
        isOpen={dialogOpen()}
        onClose={closeDialog}
        closeOnBackdrop={!saving()}
        ariaLabelledBy="patrol-objective-dialog-title"
        ariaDescribedBy="patrol-objective-dialog-description"
        panelClass="max-w-3xl"
      >
        <div class="flex max-h-[min(92vh,900px)] flex-col">
          <header class="flex items-start justify-between gap-4 border-b border-border px-5 py-4">
            <div>
              <h2
                id="patrol-objective-dialog-title"
                class="text-lg font-semibold text-base-content"
              >
                {editing() ? 'Edit instruction' : 'Tell Patrol what to look after'}
              </h2>
              <p id="patrol-objective-dialog-description" class="mt-1 text-sm text-muted">
                {WATCH_ONLY} Simple checks for running status, disk, CPU, memory and temperature
                work without AI. Other checks may need a model.
              </p>
            </div>
            <Button
              variant="ghost"
              size="icon"
              aria-label="Close instruction dialog"
              onClick={closeDialog}
            >
              <XIcon class="h-5 w-5" aria-hidden="true" />
            </Button>
          </header>
          <div class="space-y-5 overflow-y-auto px-5 py-4">
            <FormTextarea
              label="What should Patrol look after?"
              autofocus
              rows="3"
              maxlength="2048"
              density="compact"
              fieldBaseClass="block"
              textareaClass="mt-2"
              value={brief()}
              onInput={(event) => setBrief(event.currentTarget.value)}
              placeholder="Tell me if it stops"
            />
            <FormTextarea
              label="Useful context (optional)"
              rows="2"
              maxlength="4096"
              density="compact"
              fieldBaseClass="block"
              textareaClass="mt-2"
              value={context()}
              onInput={(event) => setContext(event.currentTarget.value)}
              help="Adding context requires an AI model."
            />
            <div class="rounded-lg border border-border">
              <button
                type="button"
                class="flex min-h-11 w-full items-center justify-between gap-3 rounded-lg px-4 py-3 text-left text-sm font-medium text-base-content focus:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500"
                aria-expanded={scopeOpen()}
                aria-controls={scopePanelId}
                onClick={() => setScopeOpen((value) => !value)}
              >
                <span>Where</span>
                <span class="text-xs font-normal text-muted">
                  {selectedResources().length === 0
                    ? 'Everything'
                    : `${selectedResources().length} selected`}
                </span>
              </button>
              <Show when={scopeOpen()}>
                <div id={scopePanelId} class="border-t border-border p-4">
                  <Show when={selectedResources().length === 0}>
                    <p class="mb-2 text-xs text-muted">No selection means everything.</p>
                  </Show>
                  <ResourcePicker
                    maxSelection={64}
                    selected={selectedResources}
                    onSelectionChange={setSelectedResources}
                  />
                </div>
              </Show>
            </div>
          </div>
          <footer class="flex gap-2 border-t border-border px-5 py-3 max-sm:[&>button]:flex-1 sm:justify-end sm:py-4">
            <Button onClick={closeDialog} disabled={saving()}>
              Cancel
            </Button>
            <Button
              variant="primary"
              disabled={!brief().trim()}
              isLoading={saving()}
              onClick={() => void saveObjective()}
            >
              {editing() ? 'Save' : 'Start watching'}
            </Button>
          </footer>
        </div>
      </Dialog>
    </PatrolCard>
  );
};

export default PatrolObjectivesPanel;
