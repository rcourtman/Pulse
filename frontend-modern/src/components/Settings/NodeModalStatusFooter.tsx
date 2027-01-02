import { Component, For, Show } from 'solid-js';
import type { NodeModalProps } from '@/components/Settings/nodeModalModel';
import type { NodeModalState } from '@/components/Settings/useNodeModalState';
import { ExternalTextLink } from '@/components/shared/ExternalTextLink';
import { isCertificateConnectionError } from '@/utils/connectionErrorPresentation';
import { CERTIFICATE_HELP_DOC_URL } from '@/utils/docsLinks';
import { logger } from '@/utils/logger';

interface NodeModalStatusFooterProps {
  modalProps: NodeModalProps;
  state: NodeModalState;
  onToggleEnabled?: () => void;
  togglePending?: boolean;
  connectionEnabled?: boolean;
  onDelete?: () => void;
  deletePending?: boolean;
  deleteConfirming?: boolean;
  deleteError?: string | null;
  saveDisabled?: boolean;
  saveDisabledReason?: string;
}

export const NodeModalStatusFooter: Component<NodeModalStatusFooterProps> = (props) => {
  const { modalProps, state } = props;
  const guidedSetupOnlyMode = () => state.guidedSetupMode() !== null;
  const guidedSetupFooterHint = () =>
    state.formData().setupMode === 'agent'
      ? 'Run the generated command on the host. Pulse adds the node automatically after the agent starts.'
      : 'Run the generated command on the host. Pulse adds the API connection automatically after the setup script finishes.';

  return (
    <>
      <Show when={state.testResult() && !state.testResult()?.endpoint}>
        {(() => {
          const result = state.testResult();
          logger.debug('Test result display', {
            status: result?.status,
            message: result?.message,
          });
          return null;
        })()}
        <div
          class={state.testResultPresentation().panelClass}
          role="status"
          aria-label="Connection test result"
          aria-live="polite"
          aria-atomic="true"
        >
          <div class="flex items-start gap-2">
            <Show when={state.testResultPresentation().icon === 'success'}>
              <svg
                width="16"
                height="16"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                class="shrink-0 mt-0.5"
              >
                <path d="M9 12l2 2 4-4"></path>
                <circle cx="12" cy="12" r="10"></circle>
              </svg>
            </Show>
            <Show when={state.testResultPresentation().icon === 'warning'}>
              <svg
                width="16"
                height="16"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                class="shrink-0 mt-0.5"
              >
                <path d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z"></path>
              </svg>
            </Show>
            <Show when={state.testResultPresentation().icon === 'error'}>
              <svg
                width="16"
                height="16"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                class="shrink-0 mt-0.5"
              >
                <circle cx="12" cy="12" r="10"></circle>
                <line x1="15" y1="9" x2="9" y2="15"></line>
                <line x1="9" y1="9" x2="15" y2="15"></line>
              </svg>
            </Show>
            <div class={`flex-1 ${state.testResultPresentation().textClass}`}>
              <p>{state.testResult()?.message}</p>
              <Show
                when={
                  state.testResult()?.status === 'error' &&
                  isCertificateConnectionError(state.testResult()?.message)
                }
              >
                <p class="mt-1">
                  <ExternalTextLink href={CERTIFICATE_HELP_DOC_URL} variant="inlineInherit">
                    How to fix certificate errors
                  </ExternalTextLink>
                </p>
              </Show>
              <Show when={state.testResult()?.isCluster}>
                <p class="mt-1 text-xs opacity-80">
                  Cluster detected. Peer access unconfirmed. Not saved.
                </p>
              </Show>
              <Show when={state.testResult()?.warnings && state.testResult()!.warnings!.length > 0}>
                <div class="mt-2 space-y-1">
                  <p class="text-xs font-semibold opacity-90">Warnings:</p>
                  <ul class="text-xs space-y-0.5 opacity-80">
                    <For each={state.testResult()?.warnings}>
                      {(warning) => <li>• {warning}</li>}
                    </For>
                  </ul>
                </div>
              </Show>
            </div>
          </div>
        </div>
      </Show>

      <Show when={props.deleteConfirming}>
        <div class="mx-6 mb-2 rounded-md border border-border bg-surface-alt px-4 py-3 text-xs text-muted">
          Removing forgets this connection from Pulse. Credentials on the platform itself are
          untouched.
        </div>
      </Show>

      <Show when={props.deleteError}>
        {(message) => (
          <div
            role="alert"
            class="mx-6 mb-2 rounded-md border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-800 dark:border-rose-900/25 dark:bg-rose-950/25 dark:text-rose-200"
          >
            {message()}
          </div>
        )}
      </Show>

      <div class="sticky bottom-0 z-10 -mx-4 -mb-4 mt-auto flex flex-col gap-3 border-t border-border bg-surface px-4 py-3 shadow-[0_-8px_16px_rgba(15,23,42,0.06)] sm:flex-row sm:flex-wrap sm:items-center sm:justify-between sm:px-6">
        <div class="flex min-w-0 flex-wrap items-center gap-3">
          <Show when={state.isEditingExistingNode() && props.onDelete}>
            <button
              type="button"
              onClick={props.onDelete}
              disabled={props.togglePending || props.deletePending}
              class={`flex-1 px-4 py-2 text-sm rounded-md transition-colors disabled:opacity-50 disabled:cursor-not-allowed sm:flex-none ${
                props.deleteConfirming
                  ? 'bg-rose-600 text-white hover:bg-rose-700'
                  : 'border border-rose-300 text-rose-700 hover:bg-rose-50 dark:border-rose-900/25 dark:text-rose-300 dark:hover:bg-rose-950/25'
              }`}
            >
              {props.deletePending
                ? 'Deleting…'
                : props.deleteConfirming
                  ? 'Click again to confirm'
                  : 'Delete connection'}
            </button>
          </Show>
          <Show
            when={!guidedSetupOnlyMode()}
            fallback={
              <p class="max-w-md text-xs leading-5 text-muted">{guidedSetupFooterHint()}</p>
            }
          >
            <button
              type="button"
              onClick={state.handleTestConnection}
              disabled={state.isTesting() || props.togglePending || props.deletePending}
              class="flex-1 px-4 py-2 text-sm border border-border text-base-content rounded-md hover:bg-surface-hover transition-colors disabled:opacity-50 disabled:cursor-not-allowed sm:flex-none"
            >
              {state.isTesting() ? 'Testing…' : 'Test connection'}
            </button>
          </Show>
        </div>

        <div class="flex min-w-0 flex-wrap items-center justify-end gap-3">
          <Show when={state.isEditingExistingNode() && props.onToggleEnabled}>
            <button
              type="button"
              onClick={props.onToggleEnabled}
              disabled={props.togglePending || props.deletePending}
              class="w-full px-4 py-2 text-sm border border-border text-base-content rounded-md hover:bg-surface-hover transition-colors disabled:opacity-50 disabled:cursor-not-allowed sm:w-auto"
            >
              {props.togglePending
                ? props.connectionEnabled
                  ? 'Pausing…'
                  : 'Resuming…'
                : props.connectionEnabled
                  ? 'Pause connection'
                  : 'Resume connection'}
            </button>
          </Show>
          <Show when={modalProps.showBackToDiscovery && modalProps.onBackToDiscovery}>
            <button
              type="button"
              onClick={() => {
                modalProps.onBackToDiscovery!();
                modalProps.onClose();
              }}
              class="w-full px-4 py-2 text-sm border border-border text-base-content rounded-md hover:bg-surface-hover transition-colors flex items-center justify-center gap-2 sm:w-auto"
            >
              <svg
                width="16"
                height="16"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
              >
                <line x1="19" y1="12" x2="5" y2="12"></line>
                <polyline points="12 19 5 12 12 5"></polyline>
              </svg>
              Back to Discovery
            </button>
          </Show>
          <button
            type="button"
            onClick={modalProps.onClose}
            disabled={props.togglePending || props.deletePending}
            class="flex-1 px-4 py-2 text-sm border border-border text-base-content rounded-md hover:bg-surface-hover transition-colors sm:flex-none"
          >
            {guidedSetupOnlyMode() ? 'Close' : 'Cancel'}
          </button>
          <Show when={!guidedSetupOnlyMode()}>
            <button
              type="submit"
              disabled={props.togglePending || props.deletePending || props.saveDisabled}
              title={props.saveDisabled ? props.saveDisabledReason : undefined}
              class="flex-1 px-4 py-2 text-sm bg-blue-600 text-white rounded-md hover:bg-blue-700 transition-colors disabled:opacity-50 disabled:cursor-not-allowed sm:flex-none"
            >
              {state.isEditingExistingNode() ? 'Save changes' : 'Add node'}
            </button>
          </Show>
        </div>
      </div>
    </>
  );
};
