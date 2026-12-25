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
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getPreferredInfrastructureDisplayName } from '@/utils/resourceIdentity';
import { showError, showSuccess } from '@/utils/toast';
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

/** Where an instruction applies, as links to those resources. */
const ObjectiveScope: Component<{
  objective: PatrolObjective;
  resourceById: ReadonlyMap<string, Resource>;
}> = (props) => {
  const ids = () => props.objective.scope.resource_ids;
  return (
    <Show when={ids().length > 0} fallback="Everything">
      <For each={ids().slice(0, MAX_NAMED_RESOURCES)}>
        {(id, index) => (
          <>
            {index() > 0 ? ', ' : ''}
            <Show when={props.resourceById.get(id)} fallback="Something Pulse no longer sees">
              {(resource) => {
                const name = () => getPreferredInfrastructureDisplayName(resource());
                return (
                  <Show
                    when={buildResourcePagePath({ id, resource: resource() })}
                    fallback={name()}
                  >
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
      <Show when={ids().length > MAX_NAMED_RESOURCES}>
        {` and ${ids().length - MAX_NAMED_RESOURCES} more`}
      </Show>
    </Show>
  );
};

export const PatrolObjectivesPanel: Component = () => {
  let dialogReturnFocus: HTMLElement | null = null;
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
      if (target && document.contains(target)) target.focus();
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
    <section
      class="rounded-lg border border-border bg-surface"
      aria-labelledby="patrol-objectives-title"
    >
      <div class="flex flex-col gap-3 border-b border-border px-4 py-4 sm:flex-row sm:items-start sm:justify-between sm:px-5">
        <div>
          <h2 id="patrol-objectives-title" class="text-base font-semibold text-base-content">
            What you asked Patrol to watch
          </h2>
          <p class="mt-1 max-w-3xl text-sm leading-5 text-muted">
            Say it in your own words. You can also do this from any VM or container.
          </p>
        </div>
        <Show when={canManageObjectives()}>
          <Button
            variant="primary"
            size="sm"
            class="min-h-11 sm:min-h-0"
            onClick={(event) => openCreate(event.currentTarget)}
          >
            <PlusIcon class="mr-2 h-4 w-4" aria-hidden="true" />
            Add instruction
          </Button>
        </Show>
      </div>

      <div class="p-4 sm:p-5">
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
                <div class="rounded-lg border border-dashed border-border px-4 py-4">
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
                      Pick one below and choose where it applies. These work without an AI model.
                    </p>
                    <p class="mt-3 text-xs font-medium text-base-content">Start with</p>
                    <div class="mt-2 flex flex-wrap gap-2" aria-label="Example instructions">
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
                <p class="mb-3 text-sm text-muted" aria-live="polite">
                  <Show when={count().active > 0} fallback="Everything here is paused.">
                    <span class="text-base-content">{describePatrolWatchCount(count())}.</span>
                  </Show>
                  <Show when={count().attention > 0}>
                    {' '}
                    <span class="font-medium text-amber-700 dark:text-amber-300">
                      {count().attention} {count().attention === 1 ? 'needs' : 'need'} attention.
                    </span>
                  </Show>
                </p>
                <div class="divide-y divide-border rounded-lg border border-border">
                  <For each={orderedObjectives()}>
                    {(objective) => {
                      const presentation = () => presentPatrolWatch(objective);
                      return (
                        <article class="flex flex-col gap-3 p-4 lg:flex-row lg:items-start lg:justify-between">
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
                            <p class="mt-2 text-xs text-muted">
                              <ObjectiveScope objective={objective} resourceById={resourceById()} />
                            </p>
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
                                      onClick={() => setConfirmingDeleteId(objective.id)}
                                    >
                                      <TrashIcon class="mr-2 h-4 w-4" aria-hidden="true" />
                                      Delete
                                    </Button>
                                  </>
                                }
                              >
                                <span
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
                                  variant="ghost"
                                  size="sm"
                                  class="min-h-11 sm:min-h-0"
                                  disabled={mutatingId() === objective.id}
                                  onClick={() => setConfirmingDeleteId('')}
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
                Patrol can watch whether something is running, and its disk, processor, memory and
                temperature, by itself. For anything else it needs an AI model.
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
              placeholder="Anything your AI model should know"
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
    </section>
  );
};

export default PatrolObjectivesPanel;
