import { For, Show, type Component } from 'solid-js';
import XIcon from 'lucide-solid/icons/x';
import { ActionIconButton, Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { FilterSegmentedControl } from '@/components/shared/FilterToolbar';
import { formControlDense } from '@/components/shared/Form';
import { StatusDot } from '@/components/shared/StatusDot';
import { getSimpleStatusIndicator } from '@/utils/status';
import {
  useWorkloadWebLinksState,
  type WorkloadWebLinksStateProps,
} from './useWorkloadWebLinksState';
import {
  getWorkloadWebLinkPlaceholder,
  getWorkloadWebLinkValue,
  type WorkloadWebLinkFilter,
} from './workloadWebLinksModel';

interface WorkloadWebLinksDialogProps extends WorkloadWebLinksStateProps {
  returnFocus: () => HTMLElement | undefined;
}

/** Bulk web-link panel, loaded on first open by WorkloadWebLinksAction. */
const WorkloadWebLinksDialog: Component<WorkloadWebLinksDialogProps> = (props) => {
  const state = useWorkloadWebLinksState(props);
  let form: HTMLFormElement | undefined;

  return (
    <Dialog
      isOpen
      onClose={state.close}
      layout="drawer-right"
      panelClass="max-w-full sm:max-w-2xl"
      ariaLabelledBy={`${state.formId}-title`}
      returnFocus={props.returnFocus}
    >
      <div class="flex h-full min-h-0 flex-col" data-testid="workload-web-links">
        <header class="flex shrink-0 items-start justify-between gap-2.5 border-b border-border bg-surface-alt/70 px-3.5 py-2.5">
          <div class="min-w-0">
            <h2
              id={`${state.formId}-title`}
              class="text-[13px] font-semibold leading-snug text-base-content"
            >
              Web links
            </h2>
            <p class="mt-0.5 text-[11px] leading-snug text-muted">
              Add the address you open in your browser for each {state.noun.one}. Pulse shows it as
              a link beside the {state.noun.one}.
            </p>
          </div>
          <ActionIconButton
            type="button"
            onClick={state.close}
            label="Close web links"
            title="Close"
            tone="muted"
            size="sm"
          >
            <XIcon class="h-4 w-4" aria-hidden="true" />
          </ActionIconButton>
        </header>

        <div class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border px-3.5 py-1.5">
          <p class="text-[11px] tabular-nums text-muted" data-testid="workload-web-links-summary">
            {state.linkedCount()} of {state.rows().length} in this view have a link
          </p>
          <FilterSegmentedControl
            aria-label={`Show ${state.noun.many}`}
            value={state.filter()}
            onChange={(value) => state.setFilter(value as WorkloadWebLinkFilter)}
            options={[
              { value: 'all', label: 'All' },
              { value: 'missing', label: 'Without a link' },
            ]}
          />
        </div>

        <form
          ref={form}
          id={state.formId}
          noValidate
          class="min-h-0 flex-1 overflow-y-auto overscroll-contain px-3.5"
          onSubmit={(event) => {
            event.preventDefault();
            void state.save();
          }}
        >
          <Show
            when={state.visibleRows().length > 0}
            fallback={
              <p class="py-6 text-center text-xs text-muted">
                {state.rows().length === 0
                  ? `No ${state.noun.many} in this view.`
                  : `Every ${state.noun.one} in this view has a link.`}
              </p>
            }
          >
            <ul class="divide-y divide-border/70">
              <For each={state.visibleRows()}>
                {(row) => {
                  const inputId = `${state.formId}-${row.metadataId.replace(/[^a-zA-Z0-9_-]/g, '_')}`;
                  const errorId = `${inputId}-error`;
                  const status = () => getSimpleStatusIndicator(row.status);
                  const error = () => state.errors()[row.metadataId];
                  return (
                    <li class="flex flex-col gap-1 py-1.5 sm:flex-row sm:items-start sm:gap-3">
                      <div class="min-w-0 sm:w-52 sm:shrink-0 sm:pt-1">
                        <label
                          for={inputId}
                          class="flex items-center gap-1.5 text-xs font-medium text-base-content"
                        >
                          <StatusDot
                            variant={status().variant}
                            ariaLabel={status().label}
                            title={status().label}
                            size="xs"
                          />
                          <span class="break-all">{row.name}</span>
                        </label>
                        <Show when={row.detail}>
                          <p class="pl-3 text-[11px] leading-snug text-muted">{row.detail}</p>
                        </Show>
                      </div>
                      <div class="min-w-0 flex-1">
                        <input
                          id={inputId}
                          data-metadata-id={row.metadataId}
                          type="url"
                          inputMode="url"
                          autocomplete="off"
                          spellcheck={false}
                          class={formControlDense}
                          placeholder={getWorkloadWebLinkPlaceholder(row)}
                          value={getWorkloadWebLinkValue(row, state.drafts())}
                          onInput={(event) => state.setDraft(row, event.currentTarget.value)}
                          disabled={state.saving()}
                          aria-invalid={error() ? 'true' : undefined}
                          aria-describedby={error() ? errorId : undefined}
                        />
                        <Show when={error()}>
                          <p id={errorId} class="mt-1 text-xs text-red-700 dark:text-red-300">
                            {error()}
                          </p>
                        </Show>
                      </div>
                    </li>
                  );
                }}
              </For>
            </ul>
          </Show>
        </form>

        <footer class="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border bg-surface-alt/70 px-3.5 py-2">
          <p class="text-[11px] tabular-nums text-muted" role="status" aria-live="polite">
            {state.changes().length === 0
              ? 'No unsaved changes'
              : `${state.changes().length} unsaved ${state.changes().length === 1 ? 'change' : 'changes'}`}
          </p>
          <div class="flex items-center gap-2">
            <Show when={state.changes().length > 0}>
              <Button
                variant="ghost"
                size="sm"
                onClick={(event) => {
                  const fromKeyboard = event.detail === 0;
                  state.discardChanges();
                  // This button is gone now. Keep a keyboard user in the dialog.
                  if (fromKeyboard) form?.querySelector<HTMLInputElement>('input')?.focus();
                }}
                disabled={state.saving()}
              >
                Discard
              </Button>
            </Show>
            <Button
              type="submit"
              form={state.formId}
              variant="primary"
              size="sm"
              disabled={state.changes().length === 0}
              isLoading={state.saving()}
            >
              {state.changes().length > 1 ? `Save ${state.changes().length} links` : 'Save'}
            </Button>
          </div>
        </footer>
      </div>
    </Dialog>
  );
};

export default WorkloadWebLinksDialog;
