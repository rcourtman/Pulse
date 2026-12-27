import {
  Component,
  Show,
  createEffect,
  createMemo,
  createSignal,
  onCleanup,
  type JSX,
} from 'solid-js';
import {
  MonitoredSystemLedgerAPI,
  type MonitoredSystemLedgerPreviewResponse,
} from '@/api/monitoredSystemLedger';
import type { NodeConfig, NodeConfigWithStatus } from '@/types/nodes';
import { NodeModalAuthenticationSection } from '@/components/Settings/NodeModalAuthenticationSection';
import { NodeModalBasicInfoSection } from '@/components/Settings/NodeModalBasicInfoSection';
import { NodeModalClusterMembersSection } from '@/components/Settings/NodeModalClusterMembersSection';
import { NodeModalMonitoringSection } from '@/components/Settings/NodeModalMonitoringSection';
import { NodeModalStatusFooter } from '@/components/Settings/NodeModalStatusFooter';
import { useNodeModalState } from '@/components/Settings/useNodeModalState';
import type { NodeModalProps, NodeProxyAgentOption } from '@/components/Settings/nodeModalModel';
import type { InfrastructurePlatformSettingsProps } from '@/components/Settings/proxmoxSettingsModel';
import { notificationStore } from '@/stores/notifications';
import { logger } from '@/utils/logger';
import {
  buildNodeImportPlan,
  type NodeImportPlanCandidate,
} from '../../infrastructureImportPlanModel';
import { NodeCandidateImportPlan } from './NodeCandidateImportPlan';

type NodeSlotType = 'pve' | 'pbs' | 'pmg';

interface NodeCredentialSlotProps {
  nodeType: NodeSlotType;
  settings: InfrastructurePlatformSettingsProps;
  editingNode?: NodeConfigWithStatus | null;
  prefillNode?: Partial<NodeConfig>;
  proxyAgentOptions?: readonly NodeProxyAgentOption[];
  importCandidate?: NodeImportPlanCandidate | null;
  initialAddress?: string;
  onCancel: () => void;
  onSaved: () => void;
  onToggleEnabled?: () => void;
  togglePending?: boolean;
  connectionEnabled?: boolean;
  onDelete?: () => void;
  deletePending?: boolean;
  deleteConfirming?: boolean;
  deleteError?: string | null;
  attachedAgentsContent?: JSX.Element;
}

export const NodeCredentialSlot: Component<NodeCredentialSlotProps> = (props) => {
  const prefill: Partial<NodeConfig> | undefined =
    props.prefillNode ?? (props.initialAddress ? { host: props.initialAddress } : undefined);
  const importApprovalRequiredMessage =
    'Approve the import plan before generating setup commands or adding this source.';
  const [importApproved, setImportApproved] = createSignal(false);
  const [previewingImportImpact, setPreviewingImportImpact] = createSignal(false);
  const [importImpactPreview, setImportImpactPreview] =
    createSignal<MonitoredSystemLedgerPreviewResponse | null>(null);
  const [importImpactPreviewError, setImportImpactPreviewError] = createSignal<string | null>(null);

  const handleSave = async (nodeData: Partial<NodeConfig>) => {
    // The configured-nodes state no longer tracks which node the workspace is
    // editing, so the edit target must travel with the save call; otherwise
    // edits are misrouted to the add endpoint (#1605).
    const saved = await props.settings.saveNode(nodeData, props.editingNode ?? null);
    if (saved) {
      props.onSaved();
    }
  };

  const modalProps: NodeModalProps = {
    isOpen: true,
    nodeType: props.nodeType,
    // Infrastructure polling replaces the configured-node object while this
    // slot deliberately remains mounted. Keep that prop reactive so an
    // untouched form can adopt the latest server snapshot; useNodeModalState
    // owns the complementary dirty guard that protects user edits.
    get editingNode() {
      return props.editingNode ?? undefined;
    },
    prefillNode: prefill,
    get proxyAgentOptions() {
      return props.proxyAgentOptions;
    },
    get connectedBackupServers() {
      return props.settings
        .pbsNodes()
        .filter(
          (node) =>
            node.status === 'connected' &&
            !('monitorBackups' in node && node.monitorBackups === false),
        )
        .map((node) => node.displayName || node.name);
    },
    onClose: props.onCancel,
    onSave: handleSave,
    get securityStatus() {
      return props.settings.securityStatus() ?? undefined;
    },
    get temperatureMonitoringEnabled() {
      return props.settings.resolveTemperatureMonitoringEnabled(props.editingNode ?? null);
    },
    get temperatureMonitoringLocked() {
      return props.settings.temperatureMonitoringLocked();
    },
    get savingTemperatureSetting() {
      return props.settings.savingTemperatureSetting();
    },
    setupHandoffDisabled: () => Boolean(props.importCandidate && !importApproved()),
    setupHandoffDisabledReason: importApprovalRequiredMessage,
    onToggleTemperatureMonitoring: async (enabled) => {
      const target = props.editingNode;
      if (target?.id) {
        await props.settings.handleNodeTemperatureMonitoringChange(target.id, enabled);
      } else {
        await props.settings.handleTemperatureMonitoringChange(enabled);
      }
    },
  };

  const state = useNodeModalState(modalProps);
  const importPlan = createMemo(() =>
    buildNodeImportPlan(props.nodeType, state.formData(), props.importCandidate),
  );

  let previewGeneration = 0;
  onCleanup(() => {
    previewGeneration += 1;
  });
  let previousImportPlanSignature = '';

  createEffect(() => {
    const signature = importPlan()?.signature ?? '';
    if (signature === previousImportPlanSignature) {
      return;
    }
    previousImportPlanSignature = signature;
    // Pending results belong to the old plan, including an A → B → A edit.
    previewGeneration += 1;
    setPreviewingImportImpact(false);
    setImportApproved(false);
    setImportImpactPreview(null);
    setImportImpactPreviewError(null);
  });

  const saveBlockedByImportPlan = () => Boolean(importPlan() && !importApproved());

  const handlePreviewImportImpact = async () => {
    const plan = importPlan();
    if (!plan?.previewRequest) {
      setImportImpactPreviewError('Enter an endpoint before previewing impact.');
      return;
    }

    const generation = ++previewGeneration;
    setPreviewingImportImpact(true);
    setImportImpactPreviewError(null);
    try {
      const preview = await MonitoredSystemLedgerAPI.preview(plan.previewRequest);
      if (generation !== previewGeneration) return;
      setImportImpactPreview(preview);
    } catch (error) {
      if (generation !== previewGeneration) return;
      logger.error('[Infrastructure Import Plan] Impact preview failed', error);
      setImportImpactPreview(null);
      setImportImpactPreviewError(
        error instanceof Error ? error.message : 'Unable to calculate import impact right now.',
      );
    } finally {
      if (generation === previewGeneration) setPreviewingImportImpact(false);
    }
  };

  const handleSubmit = (event: Event) => {
    if (saveBlockedByImportPlan()) {
      event.preventDefault();
      notificationStore.error(importApprovalRequiredMessage);
      return;
    }
    state.handleSubmit(event);
  };

  return (
    <form onSubmit={handleSubmit} class="flex min-h-full flex-col gap-6">
      <div class="space-y-6 pb-2">
        <Show when={!state.isEditingExistingNode()}>
          <section
            aria-label="Infrastructure connection sequence"
            class="rounded-md border border-border bg-surface-alt px-4 py-3"
          >
            <div class="grid gap-3 text-sm sm:grid-cols-3">
              <div class="flex items-start gap-2">
                <span class="mt-0.5 inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-blue-600 text-xs font-semibold text-white">
                  1
                </span>
                <div>
                  <div class="font-medium text-base-content">Endpoint</div>
                  <div class="text-xs text-muted">API address and name</div>
                </div>
              </div>
              <div class="flex items-start gap-2">
                <span class="mt-0.5 inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-blue-600 text-xs font-semibold text-white">
                  2
                </span>
                <div>
                  <div class="font-medium text-base-content">Authentication</div>
                  <div class="text-xs text-muted">
                    {props.nodeType === 'pmg'
                      ? 'Username and password'
                      : 'Assisted setup, token or password'}
                  </div>
                </div>
              </div>
              <div class="flex items-start gap-2">
                <span class="mt-0.5 inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full bg-blue-600 text-xs font-semibold text-white">
                  3
                </span>
                <div>
                  <div class="font-medium text-base-content">Coverage</div>
                  <div class="text-xs text-muted">Monitoring scope</div>
                </div>
              </div>
            </div>
          </section>
        </Show>
        {importPlan() && (
          <NodeCandidateImportPlan
            plan={importPlan()!}
            approved={importApproved()}
            onApprovedChange={setImportApproved}
            onPreviewImpact={handlePreviewImportImpact}
            preview={importImpactPreview()}
            previewing={previewingImportImpact()}
            previewError={importImpactPreviewError()}
          />
        )}
        <NodeModalBasicInfoSection modalProps={modalProps} state={state} />
        <NodeModalClusterMembersSection
          modalProps={modalProps}
          state={state}
          defaultCollapsedWhenHealthy={state.isEditingExistingNode()}
        />
        <NodeModalAuthenticationSection modalProps={modalProps} state={state} />
        <NodeModalMonitoringSection modalProps={modalProps} state={state} />
        {props.attachedAgentsContent}
      </div>
      <NodeModalStatusFooter
        modalProps={modalProps}
        state={state}
        onToggleEnabled={props.onToggleEnabled}
        togglePending={props.togglePending}
        connectionEnabled={props.connectionEnabled}
        onDelete={props.onDelete}
        deletePending={props.deletePending}
        deleteConfirming={props.deleteConfirming}
        deleteError={props.deleteError}
        saveDisabled={saveBlockedByImportPlan()}
        saveDisabledReason={importApprovalRequiredMessage}
      />
    </form>
  );
};
