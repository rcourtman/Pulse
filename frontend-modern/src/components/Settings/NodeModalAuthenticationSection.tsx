import { Component, Show, createEffect, createMemo, createSignal } from 'solid-js';
import { ChevronDown, ChevronRight } from 'lucide-solid';
import type { NodeModalProps } from '@/components/Settings/nodeModalModel';
import { NodeModalSetupGuideSection } from '@/components/Settings/NodeModalSetupGuideSection';
import type { NodeModalState } from '@/components/Settings/useNodeModalState';
import { SectionHeader } from '@/components/shared/SectionHeader';
import { controlClass, formField, formHelpText, labelClass } from '@/components/shared/Form';
import {
  getNodeTokenIdPlaceholder,
  getNodeUsernameHelp,
  getNodeUsernamePlaceholder,
} from '@/utils/nodeModalPresentation';

interface NodeModalAuthenticationSectionProps {
  modalProps: NodeModalProps;
  state: NodeModalState;
}

export const NodeModalAuthenticationSection: Component<NodeModalAuthenticationSectionProps> = (
  props,
) => {
  const { modalProps, state } = props;
  const [setupGuideExpanded, setSetupGuideExpanded] = createSignal(false);
  const editingNodeId = createMemo(() => modalProps.editingNode?.id ?? null);
  const usesAgentProxy = () =>
    state.isEditingExistingNode() &&
    (modalProps.nodeType === 'pve' || modalProps.nodeType === 'pbs') &&
    state.formData().proxyAgentId.trim() !== '';
  createEffect(() => {
    editingNodeId();
    setSetupGuideExpanded(false);
  });

  return (
    <div>
      <SectionHeader title="Authentication" size="sm" class="mb-4" titleClass="text-base-content" />

      <div class="mb-4">
        <div class="flex gap-4">
          <label class="flex items-center">
            <input
              type="radio"
              name="authType"
              value="password"
              checked={state.formData().authType === 'password'}
              onChange={() => state.updateField('authType', 'password')}
              class="mr-2"
            />
            <span class="text-sm text-base-content">Username & Password</span>
          </label>
          <Show when={modalProps.nodeType !== 'pmg'}>
            <label class="flex items-center">
              <input
                type="radio"
                name="authType"
                value="token"
                checked={state.formData().authType === 'token'}
                onChange={() => state.updateField('authType', 'token')}
                class="mr-2"
              />
              <span class="text-sm text-base-content">
                API Token{' '}
                <span class="text-green-700 dark:text-green-400 text-xs ml-1">(Recommended)</span>
              </span>
            </label>
          </Show>
        </div>
        <Show when={modalProps.nodeType === 'pmg'}>
          <p class="text-xs text-muted mt-2">
            Proxmox Mail Gateway does not support API tokens. Use a service account with password
            authentication (for example <code>root@pam</code> or a dedicated <code>api@pmg</code>{' '}
            user).
          </p>
        </Show>
      </div>

      <Show when={state.formData().authType === 'password'}>
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
          <div class={formField}>
            <label for="node-auth-username" class={labelClass()}>
              Username <span class="text-red-600 dark:text-red-400">*</span>
            </label>
            <input
              id="node-auth-username"
              type="text"
              value={state.formData().user}
              onInput={(event) => state.updateField('user', event.currentTarget.value)}
              placeholder={getNodeUsernamePlaceholder(modalProps.nodeType)}
              required={state.formData().authType === 'password' && !usesAgentProxy()}
              class={controlClass()}
            />
            <Show when={getNodeUsernameHelp(modalProps.nodeType)}>
              {(help) => <p class={formHelpText}>{help()}</p>}
            </Show>
          </div>

          <div class={formField}>
            <label for="node-auth-password" class={labelClass('flex items-center gap-2')}>
              Password
              <Show when={!state.isEditingExistingNode()}>
                <span class="text-red-600 dark:text-red-400">*</span>
              </Show>
            </label>
            <input
              id="node-auth-password"
              type="password"
              value={state.formData().password}
              onInput={(event) => state.updateField('password', event.currentTarget.value)}
              placeholder={
                state.isEditingExistingNode() ? 'Leave blank to keep existing' : 'Password'
              }
              required={state.formData().authType === 'password' && !state.isEditingExistingNode()}
              class={controlClass()}
            />
          </div>
        </div>
      </Show>

      <Show when={state.formData().authType === 'token'}>
        <div class="space-y-4">
          <Show
            when={state.isEditingExistingNode()}
            fallback={<NodeModalSetupGuideSection modalProps={modalProps} state={state} />}
          >
            <div class="rounded-md border border-border bg-surface-alt">
              <button
                type="button"
                aria-expanded={setupGuideExpanded()}
                onClick={() => setSetupGuideExpanded((open) => !open)}
                class="flex w-full items-center justify-between gap-3 px-3 py-2.5 text-left text-sm transition-colors hover:bg-surface-hover"
              >
                <div class="min-w-0">
                  <div class="font-medium text-base-content">
                    Setup scripts &amp; host telemetry agent
                  </div>
                  <p class="text-xs text-muted">
                    Expand to re-run assisted setup, install a host agent, or switch to a manual API
                    token.
                  </p>
                </div>
                <span class="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-blue-700 dark:text-blue-300">
                  {setupGuideExpanded() ? 'Hide' : 'Show'}
                  <Show
                    when={setupGuideExpanded()}
                    fallback={<ChevronRight class="h-4 w-4" aria-hidden="true" />}
                  >
                    <ChevronDown class="h-4 w-4" aria-hidden="true" />
                  </Show>
                </span>
              </button>
              <Show when={setupGuideExpanded()}>
                <div class="border-t border-border p-3">
                  <NodeModalSetupGuideSection modalProps={modalProps} state={state} />
                </div>
              </Show>
            </div>
          </Show>

          <Show when={state.formData().setupMode === 'manual'}>
            <div class="rounded-md border border-border bg-surface-alt px-3 py-2 text-xs leading-5 text-muted">
              Advanced manual token path: use this only when you already created the API token
              yourself. API Inventory and Host Telemetry Agent register the source automatically
              without copying token credentials into this form.
            </div>

            <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div class={formField}>
                <label for="node-auth-token-id" class={labelClass()}>
                  Token ID <span class="text-red-600 dark:text-red-400">*</span>
                </label>
                <input
                  id="node-auth-token-id"
                  type="text"
                  value={state.formData().tokenName}
                  onInput={(event) => state.updateField('tokenName', event.currentTarget.value)}
                  placeholder={getNodeTokenIdPlaceholder(modalProps.nodeType)}
                  required={
                    state.formData().authType === 'token' &&
                    state.formData().setupMode === 'manual' &&
                    !usesAgentProxy()
                  }
                  class={controlClass('font-mono')}
                />
                <p class={formHelpText}>Full token ID from Proxmox (user@realm!tokenname).</p>
              </div>

              <div class={formField}>
                <label for="node-auth-token-value" class={labelClass('flex items-center gap-2')}>
                  Token Value
                  <Show when={!state.isEditingExistingNode()}>
                    <span class="text-red-600 dark:text-red-400">*</span>
                  </Show>
                </label>
                <input
                  id="node-auth-token-value"
                  type="password"
                  value={state.formData().tokenValue}
                  onInput={(event) => state.updateField('tokenValue', event.currentTarget.value)}
                  placeholder={
                    state.isEditingExistingNode()
                      ? 'Leave blank to keep existing'
                      : 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx'
                  }
                  required={
                    state.formData().authType === 'token' &&
                    state.formData().setupMode === 'manual' &&
                    !state.isEditingExistingNode()
                  }
                  class={controlClass('font-mono')}
                />
                <p class={formHelpText}>The secret value shown when creating the token.</p>
              </div>
            </div>
          </Show>
        </div>
      </Show>
    </div>
  );
};
