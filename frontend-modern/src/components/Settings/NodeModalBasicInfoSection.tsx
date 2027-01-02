import { Component, For, Show, createMemo } from 'solid-js';
import type { NodeModalProps, NodeProxyAgentOption } from '@/components/Settings/nodeModalModel';
import type { NodeModalState } from '@/components/Settings/useNodeModalState';
import { FormSelect } from '@/components/shared/FormSelect';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { SectionHeader } from '@/components/shared/SectionHeader';
import { controlClass, formField, formHelpText, labelClass } from '@/components/shared/Form';
import {
  getNodeEndpointHelp,
  getNodeEndpointPlaceholder,
  getNodeGuestUrlPlaceholder,
} from '@/utils/nodeModalPresentation';

interface NodeModalBasicInfoSectionProps {
  modalProps: NodeModalProps;
  state: NodeModalState;
}

type ProxySelectOption = NodeProxyAgentOption & { missing?: boolean };

const withProxyChoice = (
  options: readonly ProxySelectOption[],
  id?: string,
): readonly ProxySelectOption[] =>
  id && !options.some((option) => option.id === id)
    ? [...options, { id, label: id, missing: true }]
    : options;

const formatProxyOptionLabel = (option: ProxySelectOption): string => {
  if (option.missing) {
    return `Via agent: ${option.label} (not currently reporting)`;
  }
  const details = [option.paired ? 'paired' : undefined, option.state].filter(Boolean);
  return details.length > 0
    ? `Via agent: ${option.label} (${details.join(' · ')})`
    : `Via agent: ${option.label}`;
};

export const NodeModalBasicInfoSection: Component<NodeModalBasicInfoSectionProps> = (props) => {
  const { modalProps, state } = props;
  const isClusterEdit = () =>
    Boolean(
      modalProps.editingNode &&
      modalProps.editingNode.type === 'pve' &&
      'isCluster' in modalProps.editingNode &&
      modalProps.editingNode.isCluster,
    );
  const supportsAgentProxy = () =>
    state.isEditingExistingNode() &&
    (modalProps.nodeType === 'pve' || modalProps.nodeType === 'pbs');
  const selectedProxyAgentId = createMemo(() => state.formData().proxyAgentId.trim());
  const savedOptions = createMemo(() => {
    const node = modalProps.editingNode;
    const savedId = node && 'proxyAgentId' in node ? node.proxyAgentId?.trim() : '';
    return withProxyChoice(modalProps.proxyAgentOptions ?? [], savedId);
  });
  // A ledger refresh can drop the draft agent. Keep the select aligned with
  // Test and Save without replacing the saved option when the draft changes.
  const proxyOptions = createMemo(() => withProxyChoice(savedOptions(), selectedProxyAgentId()));
  const selectedProxyOption = createMemo<ProxySelectOption | undefined>(() => {
    const currentId = selectedProxyAgentId();
    if (!currentId) return undefined;
    return proxyOptions().find((option) => option.id === currentId);
  });
  const proxyTokenFilename = () =>
    modalProps.nodeType === 'pbs' ? 'proxmox-pbs-proxy.json' : 'proxmox-pve-proxy.json';
  const proxyRouteHelp = () => {
    if (selectedProxyAgentId()) {
      return 'Test connection checks API access through this agent, not background polling.';
    }
    if ((modalProps.proxyAgentOptions?.length ?? 0) > 0) {
      return 'Direct polling connects from the Pulse server to the Endpoint URL. Choose a Pulse Agent for outbound read-only API access instead.';
    }
    return 'Direct polling connects from the Pulse server to the Endpoint URL. Install a Pulse Agent with --enable-proxmox for outbound read-only API access.';
  };

  return (
    <div>
      <SectionHeader
        title="Basic information"
        size="sm"
        class="mb-4"
        titleClass="text-base-content"
      />
      <Show
        when={state.guidedSetupMode() !== 'agent'}
        fallback={
          <p class="text-sm text-muted">
            The agent reports this host's address and name when it starts. After it connects, edit
            the connection to change its name, guest URL, collection scope or certificate checks.
          </p>
        }
      >
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
          <div class={formField}>
            <label for="node-endpoint-url" class={labelClass('flex items-center gap-1')}>
              Endpoint URL <span class="text-red-600 dark:text-red-400">*</span>
            </label>
            <input
              id="node-endpoint-url"
              type="text"
              value={state.formData().host}
              onInput={(event) => state.updateField('host', event.currentTarget.value)}
              placeholder={getNodeEndpointPlaceholder(modalProps.nodeType)}
              required
              class={controlClass()}
            />
            <Show when={getNodeEndpointHelp(modalProps.nodeType)}>
              {(help) => <p class={formHelpText}>{help()}</p>}
            </Show>
          </div>

          <div class={formField}>
            <label for="node-name" class={labelClass('flex items-center gap-1')}>
              {isClusterEdit() ? 'Cluster Name' : 'Node Name'}{' '}
              <span class="text-muted text-xs font-normal">(Optional)</span>
            </label>
            <input
              id="node-name"
              type="text"
              value={state.formData().name}
              onInput={(event) => state.updateField('name', event.currentTarget.value)}
              placeholder={
                isClusterEdit() ? 'Defaults to the cluster name' : 'Defaults to the host name'
              }
              class={controlClass()}
            />
            <p class={formHelpText}>
              Pulse shows this name across its monitoring views. If you leave it empty, Pulse names
              it after the {isClusterEdit() ? 'cluster' : 'host'}.
            </p>
          </div>

          <div class={formField}>
            <label for="node-guest-url" class={labelClass('flex items-center gap-1')}>
              Guest URL <span class="text-muted text-xs font-normal">(Optional)</span>
            </label>
            <input
              id="node-guest-url"
              type="text"
              value={state.formData().guestURL}
              onInput={(event) => state.updateField('guestURL', event.currentTarget.value)}
              placeholder={getNodeGuestUrlPlaceholder(modalProps.nodeType)}
              class={controlClass()}
            />
            <p class={formHelpText}>
              Optional guest-accessible URL for navigation. If specified, this URL will be used when
              opening the web UI instead of the Endpoint URL.
            </p>
          </div>

          <Show when={supportsAgentProxy()}>
            <FormSelect
              id="node-proxy-agent"
              label="API polling route"
              value={state.formData().proxyAgentId}
              onChange={(event) => state.updateField('proxyAgentId', event.currentTarget.value)}
              help={proxyRouteHelp()}
            >
              <option value="">Direct polling (from Pulse server)</option>
              <For each={proxyOptions()}>
                {(option) => <option value={option.id}>{formatProxyOptionLabel(option)}</option>}
              </For>
            </FormSelect>
          </Show>
        </div>

        <Show when={supportsAgentProxy() && selectedProxyOption()}>
          {(option) => {
            const reporting = () => !option().missing && option().state === 'active';
            return (
              <InlineNotice
                tone={reporting() ? 'info' : 'warning'}
                role="status"
                aria-label="Agent proxy polling route"
                aria-live="polite"
                aria-atomic="true"
                class="mt-4"
              >
                <p class="font-medium wrap-anywhere">
                  Selected proxy: {option().label} — agent{' '}
                  {reporting()
                    ? 'reporting'
                    : option().missing
                      ? 'not currently reporting'
                      : (option().state ?? 'not active')}
                </p>
                <p>
                  The test uses the agent’s local read-only token, not the direct TLS settings or
                  API credentials below. Default path:{' '}
                  <code class="wrap-anywhere">/var/lib/pulse-agent/{proxyTokenFilename()}</code>.
                </p>
              </InlineNotice>
            );
          }}
        </Show>
      </Show>
    </div>
  );
};
