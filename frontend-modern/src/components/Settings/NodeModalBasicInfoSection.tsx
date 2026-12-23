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
  const selectedProxyAgentId = () => state.formData().proxyAgentId.trim();
  const savedProxyAgentId = () => {
    const node = modalProps.editingNode;
    return node &&
      (node.type === 'pve' || node.type === 'pbs') &&
      'proxyAgentId' in node &&
      typeof node.proxyAgentId === 'string'
      ? node.proxyAgentId.trim()
      : '';
  };
  const proxyOptions = createMemo<ProxySelectOption[]>(() => {
    const options: ProxySelectOption[] = [...(modalProps.proxyAgentOptions ?? [])];
    const savedId = savedProxyAgentId();
    if (savedId && !options.some((option) => option.id === savedId)) {
      options.push({ id: savedId, label: savedId, missing: true });
    }
    return options;
  });
  const selectedProxyOption = createMemo<ProxySelectOption | undefined>(() => {
    const currentId = selectedProxyAgentId();
    if (!currentId) return undefined;
    return proxyOptions().find((option) => option.id === currentId);
  });
  const proxyTokenFilename = () =>
    modalProps.nodeType === 'pbs' ? 'proxmox-pbs-proxy.json' : 'proxmox-pve-proxy.json';
  const proxyRouteHelp = () => {
    if (selectedProxyAgentId()) {
      return 'Read-only API polling routes outbound through the selected Pulse Agent using its local Proxmox proxy token. Use Test connection to verify the proxy channel.';
    }
    if ((modalProps.proxyAgentOptions?.length ?? 0) > 0) {
      return 'Pulse polls the Endpoint URL directly from this server. Choose a Pulse Agent to route read-only Proxmox API polling outbound through that agent instead.';
    }
    return 'Pulse polls the Endpoint URL directly from this server. Install a Pulse Agent with --enable-proxmox to enable outbound agent proxy polling.';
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
              Endpoint URL <span class="text-red-500">*</span>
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
              <span class="text-slate-500 text-xs font-normal">(Optional)</span>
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
              Guest URL <span class="text-slate-500 text-xs font-normal">(Optional)</span>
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
                <p class="font-medium">
                  {reporting()
                    ? `Polling via Pulse Agent proxy (${option().label})`
                    : `Polling via Pulse Agent proxy (${option().label}) — agent ${option().missing ? 'not currently reporting' : (option().state ?? 'not active')}`}
                </p>
                <p>
                  Direct TLS and API credentials below are not used while polling through an agent
                  proxy. The selected agent reads its local read-only token from{' '}
                  <code>/var/lib/pulse-agent/{proxyTokenFilename()}</code>.
                </p>
              </InlineNotice>
            );
          }}
        </Show>
      </Show>
    </div>
  );
};
