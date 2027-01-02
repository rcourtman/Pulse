import {
  Component,
  Match,
  Show,
  Suspense,
  Switch,
  createEffect,
  createMemo,
  createSignal,
  lazy,
  on,
  onCleanup,
  untrack,
} from 'solid-js';
import { useLocation, useNavigate } from '@solidjs/router';
import X from 'lucide-solid/icons/x';
import {
  presentationPolicyHidesCommercialSurfaces,
  presentationPolicyIsReadOnly,
  sessionPresentationPolicyResolved,
} from '@/stores/sessionPresentationPolicy';
import {
  hasFeature,
  isHostedModeEnabled,
  runtimeCapabilitiesLoadError,
  runtimeCapabilitiesLoaded,
} from '@/stores/license';
import { copyToClipboard } from '@/utils/clipboard';
import { createLocalStorageBooleanSignal } from '@/utils/localStorage';
import { notificationStore } from '@/stores/notifications';
import { updateStore } from '@/stores/updates';
import { eventBus } from '@/stores/events';
import { Dialog } from '@/components/shared/Dialog';
import { extractConnectionCommandAccessContext } from '@/components/shared/hostCommandAccessContext';

const EnableRemoteCommandsDialog = lazy(
  () => import('@/components/shared/EnableRemoteCommandsDialog'),
);
import { ActionIconButton, Button, ButtonLink } from '@/components/shared/Button';
import { AgentProfilesPanel } from './AgentProfilesPanel';
import { focusIfLost, restoreFocusAfterBusy } from '@/utils/focusIfLost';
import {
  INFRASTRUCTURE_MSP_REFERRAL_DISMISSED_STORAGE_KEY,
  PULSE_MSP_INFRASTRUCTURE_REFERRAL_URL,
  SELF_HOSTED_PRO_BILLING_PRESENTATION,
  infrastructureLooksProviderSized,
} from './selfHostedBillingPresentation';
import { startsWithFirstSystem } from '@/features/firstSystem/firstSystem';
import { START_PATH } from '@/routing/resourceLinks';
import { ConnectionEditor } from './ConnectionEditor/ConnectionEditor';
import { NodeCredentialSlot } from './ConnectionEditor/CredentialSlots/NodeCredentialSlot';
import { TrueNASCredentialSlot } from './ConnectionEditor/CredentialSlots/TrueNASCredentialSlot';
import { VMwareCredentialSlot } from './ConnectionEditor/CredentialSlots/VMwareCredentialSlot';
import type { Connection, ConnectionType, ProbeCandidate } from '@/api/connections';
import type { TrueNASConnection } from '@/api/truenas';
import type { VMwareConnection } from '@/api/vmware';
import type { NodeConfig, NodeConfigWithStatus } from '@/types/nodes';
import { InfrastructureDiscoverySettingsDialog } from './InfrastructureDiscoverySettingsDialog';
import { AptPermission, aptAgents, aptStatus, canExplainApt } from '../AptChecks';
import { InfrastructureAgentDoctorPage } from './InfrastructureAgentDoctorPage';
import {
  InfrastructureInstallerSection,
  type InfrastructureInstallerFocus,
} from './InfrastructureInstallerSection';
import { InfrastructureSourceManager } from './InfrastructureSourceManager';
import { InfrastructureSourcePicker } from './InfrastructureSourcePicker';
import {
  connectionAgentIdentitySummary,
  connectionAgentVersionPresentation,
  connectionLastActivityText,
  type InfrastructureRowProxyRoute,
  type InfrastructureSystemRow,
} from './connectionsTableModel';
import type { NodeProxyAgentOption } from './nodeModalModel';
import {
  AGENT_PROFILES_ANCHOR,
  buildInfrastructureOnboardingPath,
  deriveCommandAccessRequestFromSearch,
  buildInfrastructureAgentDoctorPath,
  buildInfrastructureWorkspacePath,
  deriveAgentDoctorScopeFromLocation,
  deriveAgentDoctorFromLocation,
  deriveAddStepFromLocation,
  isCommandAccessInstallerStep,
  type InfrastructureAddStep,
  type InfrastructurePanelStep,
} from './infrastructureWorkspaceModel';
import {
  collectInfrastructureAgentDoctorTargets,
  resolveKnownAgentCommandPlatform,
} from './infrastructureAgentUpdateCommandsModel';
import type { InfrastructurePlatformSettingsProps } from './proxmoxSettingsModel';
import { useConnectionsLedger } from './useConnectionsLedger';
import { useAgentFleetDiagnostics } from './useAgentFleetDiagnostics';
import { useConnectionRowActions } from './useConnectionRowActions';
import {
  InfrastructureOperationsStateProvider,
  useInfrastructureOperationsContext,
} from './useInfrastructureOperationsState';
import {
  getInfrastructureOnboardingProductPresentation,
  getInfrastructureSourcePickerItemForRouteStep,
  getInfrastructureSourceStrategyPresentation,
  type InfrastructureOnboardingConnectionType,
} from '@/utils/infrastructureOnboardingPresentation';
import {
  filterRepresentedDiscoveredServers,
  type DiscoveredServer,
} from './infrastructureSettingsModel';
import type { NodeImportPlanCandidate } from './infrastructureImportPlanModel';

type InfrastructureWorkspaceProps = InfrastructurePlatformSettingsProps;

type ManagedAddTypeStep = Exclude<InfrastructureAddStep, 'detect'>;

interface AgentUninstallCommands {
  linux: string;
  windows: string;
}

const ADD_DIALOG_TITLE_ID = 'infrastructure-add-dialog-title';
const ADD_DIALOG_DESCRIPTION_ID = 'infrastructure-add-dialog-description';
const EDIT_DIALOG_TITLE_ID = 'infrastructure-edit-dialog-title';
const EDIT_DIALOG_DESCRIPTION_ID = 'infrastructure-edit-dialog-description';

const ADD_STEP_TO_TYPE: Record<ManagedAddTypeStep, ConnectionType> = {
  agent: 'agent',
  'linux-host': 'agent',
  unraid: 'agent',
  docker: 'agent',
  kubernetes: 'agent',
  pve: 'pve',
  pbs: 'pbs',
  pmg: 'pmg',
  truenas: 'truenas',
  vmware: 'vmware',
};

const ADD_STEP_TO_INSTALLER_FOCUS: Partial<
  Record<ManagedAddTypeStep, InfrastructureInstallerFocus>
> = {
  agent: 'agent',
  'linux-host': 'linux-host',
  unraid: 'unraid',
  docker: 'docker',
  kubernetes: 'kubernetes',
};

const trimSentenceTerminal = (value: string): string => value.trim().replace(/\.+$/, '');

const CONNECTION_STATE_BADGES: Record<string, string> = {
  active: 'bg-green-100 text-green-800 dark:bg-green-900/25 dark:text-green-300',
  degraded: 'bg-amber-100 text-amber-800 dark:bg-amber-900/25 dark:text-amber-300',
  unauthorized: 'bg-amber-100 text-amber-800 dark:bg-amber-900/25 dark:text-amber-300',
  unreachable: 'bg-rose-100 text-rose-800 dark:bg-rose-900/25 dark:text-rose-300',
  offline: 'bg-rose-100 text-rose-800 dark:bg-rose-900/25 dark:text-rose-300',
  error: 'bg-rose-100 text-rose-800 dark:bg-rose-900/25 dark:text-rose-300',
};

const formatConnectionStateLabel = (state?: string): string =>
  state ? state.charAt(0).toUpperCase() + state.slice(1) : 'Unknown';

const connectionStateBadgeClass = (state?: string): string =>
  (state && CONNECTION_STATE_BADGES[state]) || 'bg-surface-alt text-muted';

const describeManagedSourceType = (type: ConnectionType | null): string => {
  if (!type) return 'Infrastructure';
  if (
    type === 'agent' ||
    type === 'vmware' ||
    type === 'truenas' ||
    type === 'pve' ||
    type === 'pbs' ||
    type === 'pmg'
  ) {
    return getInfrastructureOnboardingProductPresentation(
      type as InfrastructureOnboardingConnectionType,
    ).label;
  }
  if (type === 'docker') return 'Docker';
  if (type === 'kubernetes') return 'Kubernetes';
  return type;
};

const rawAgentIdForConnection = (connection: Connection): string => {
  const id = connection.id.trim();
  return id.startsWith('agent:') ? id.slice('agent:'.length).trim() : id;
};

const InfrastructureWorkspaceContent: Component<InfrastructureWorkspaceProps> = (props) => {
  const navigate = useNavigate();
  const location = useLocation();
  const ledger = useConnectionsLedger();
  const operations = useInfrastructureOperationsContext();
  const rowActions = useConnectionRowActions({ onMutated: () => ledger.reload() });

  const [showAgentProfiles, setShowAgentProfiles] = createSignal(false);
  // Keep the row under edit synced to the live ledger: mutations inside the
  // manage flow (e.g. removing an attached Pulse Agent) reload the ledger, and
  // a frozen snapshot would keep rendering the removed attachment as if the
  // action had no effect (#1602). Fall back to the snapshot while the ledger
  // catches up so the flow doesn't flash empty mid-reload.
  const [editingRowSource, setEditingRowSource] = createSignal<InfrastructureSystemRow | null>(
    null,
  );
  const editingRow = createMemo<InfrastructureSystemRow | null>(() => {
    const source = editingRowSource();
    if (!source) return null;
    return ledger.rows().find((row) => row.id === source.id) ?? source;
  });
  const [showDiscoverySettings, setShowDiscoverySettings] = createSignal(false);
  const [selectedDiscoveredSource, setSelectedDiscoveredSource] =
    createSignal<DiscoveredServer | null>(null);
  const [probeAddress, setProbeAddress] = createSignal<string>();
  const [selectedProbeCandidate, setSelectedProbeCandidate] = createSignal<ProbeCandidate | null>(
    null,
  );
  const [editFocusReturnConnectionId, setEditFocusReturnConnectionId] = createSignal<string | null>(
    null,
  );
  const [enableCommandsConnection, setEnableCommandsConnection] = createSignal<Connection | null>(
    null,
  );
  const readOnly = createMemo(() => presentationPolicyIsReadOnly());
  const routeStep = createMemo<InfrastructurePanelStep | null>(() => {
    if (readOnly()) return null;
    return deriveAddStepFromLocation(location.pathname, location.search ?? '');
  });
  // Keep a picker handoff out of the URL and retire it on Back, close or a route change.
  createEffect(() => {
    if (routeStep() !== 'detect') setProbeAddress(undefined);
  });
  const showAgentDoctor = createMemo(
    () =>
      !readOnly() &&
      deriveAgentDoctorFromLocation(location.pathname, location.search ?? '') &&
      routeStep() === null,
  );
  const agentDoctorScope = createMemo(() =>
    deriveAgentDoctorScopeFromLocation(location.pathname, location.search ?? ''),
  );
  const agentDiagnostics = useAgentFleetDiagnostics(showAgentDoctor);
  const activeAddType = createMemo<ConnectionType | null>(() => {
    const step = routeStep();
    if (!step || step === 'pick' || step === 'detect') return null;
    return ADD_STEP_TO_TYPE[step as ManagedAddTypeStep];
  });
  const activeCatalogItem = createMemo(() =>
    getInfrastructureSourcePickerItemForRouteStep(routeStep()),
  );
  const activeInstallerFocus = createMemo<InfrastructureInstallerFocus>(() => {
    const step = routeStep();
    if (!step || step === 'pick' || step === 'detect') return 'agent';
    return ADD_STEP_TO_INSTALLER_FOCUS[step as ManagedAddTypeStep] ?? 'agent';
  });
  const editingConnection = createMemo<Connection | null>(() => editingRow()?.connection ?? null);
  // The editor keeps the connection it opened with so polls cannot remount it.
  // Pausing changes that connection, so the pause control reads the live copy.
  const currentConnection = (connection: Connection): Connection => {
    const live = editingConnection();
    return live?.id === connection.id ? live : connection;
  };
  const attachedAgentConnections = createMemo(() =>
    (editingRow()?.attachedConnections ?? []).filter((connection) => connection.type === 'agent'),
  );

  const findEditableNode = (connection: Connection): NodeConfigWithStatus | null => {
    const accessor =
      connection.type === 'pve'
        ? props.pveNodes
        : connection.type === 'pbs'
          ? props.pbsNodes
          : connection.type === 'pmg'
            ? props.pmgNodes
            : null;
    if (!accessor) return null;
    return accessor().find((node) => node.name === connection.name) ?? null;
  };

  const aggregatorSuffix = (id: string): string => {
    const colonIndex = id.indexOf(':');
    return colonIndex === -1 ? id : id.slice(colonIndex + 1);
  };

  const findEditableVMware = (connection: Connection): VMwareConnection | null => {
    const suffix = aggregatorSuffix(connection.id);
    return props.vmwareSettings.connections().find((conn) => conn.id === suffix) ?? null;
  };

  const findEditableTrueNAS = (connection: Connection): TrueNASConnection | null => {
    const suffix = aggregatorSuffix(connection.id);
    return props.trueNASSettings.connections().find((conn) => conn.id === suffix) ?? null;
  };

  const realAgentConnections = createMemo(() =>
    ledger
      .connections()
      .filter((connection) => connection.type === 'agent' && !connection.integrationSource?.trim()),
  );

  const realAgentsById = createMemo(() => {
    const map = new Map<string, Connection>();
    for (const connection of realAgentConnections()) {
      const id = rawAgentIdForConnection(connection);
      if (id) map.set(id, connection);
    }
    return map;
  });

  const configuredProxmoxNodesByKey = createMemo(() => {
    const map = new Map<string, NodeConfigWithStatus>();
    for (const node of props.pveNodes()) {
      map.set(`pve:${node.name}`, node);
    }
    for (const node of props.pbsNodes()) {
      map.set(`pbs:${node.name}`, node);
    }
    return map;
  });

  const rows = createMemo(() => {
    const configured = configuredProxmoxNodesByKey();
    const agentsById = realAgentsById();
    return ledger.rows().map((row) => {
      if (row.ownerType !== 'pve' && row.ownerType !== 'pbs') return row;
      const node = configured.get(`${row.ownerType}:${row.connection.name}`);
      if (!node) return row;
      const proxyAgentId = 'proxyAgentId' in node ? (node.proxyAgentId?.trim() ?? '') : '';
      let proxyRoute: InfrastructureRowProxyRoute;
      if (proxyAgentId) {
        const agent = agentsById.get(proxyAgentId);
        proxyRoute = {
          mode: 'agent-proxy',
          agentId: proxyAgentId,
          agentLabel: agent?.name?.trim() || proxyAgentId,
          agentState: agent?.state,
          agentReporting: agent?.state === 'active',
        };
      } else {
        proxyRoute = { mode: 'direct' };
      }
      return { ...row, proxyRoute };
    });
  });

  const editingProxyAgentOptions = createMemo<NodeProxyAgentOption[]>(() => {
    const row = editingRow();
    const pairedIds = new Set<string>();
    for (const attached of row?.attachedConnections ?? []) {
      if (attached.type === 'agent') {
        const id = rawAgentIdForConnection(attached);
        if (id) pairedIds.add(id);
      }
    }
    for (const member of row?.members ?? []) {
      if (member.agentConnection?.type === 'agent') {
        const id = rawAgentIdForConnection(member.agentConnection);
        if (id) pairedIds.add(id);
      }
    }
    return realAgentConnections()
      .map((connection) => {
        const id = rawAgentIdForConnection(connection);
        return {
          id,
          label: connection.name?.trim() || id,
          state: connection.state,
          paired: pairedIds.has(id),
        } satisfies NodeProxyAgentOption;
      })
      .filter((option) => option.id.length > 0)
      .sort((left, right) => {
        if (Boolean(left.paired) !== Boolean(right.paired)) return left.paired ? -1 : 1;
        const leftActive = left.state === 'active';
        const rightActive = right.state === 'active';
        if (leftActive !== rightActive) return leftActive ? -1 : 1;
        return left.label.localeCompare(right.label);
      });
  });

  const editingProxyAgentId = createMemo(() => {
    const connection = editingConnection();
    if (!connection || (connection.type !== 'pve' && connection.type !== 'pbs')) return '';
    const node = findEditableNode(connection);
    return node && 'proxyAgentId' in node ? (node.proxyAgentId?.trim() ?? '') : '';
  });

  // A deliberate exception (14 November 2026) to keeping upgrade prompts off
  // free installs: provider-sized installs get one dismissible line pointing
  // at Pulse MSP, a separate product. It never renders for hosted runtimes,
  // which include every MSP client workspace, for demo or white-label
  // sessions, or for read-only users, and closing it hides it for good. A
  // failed capabilities read falls back to hosted_mode false, so only a
  // successful read can clear the hosted check.
  const [mspReferralDismissed, setMspReferralDismissed] = createLocalStorageBooleanSignal(
    INFRASTRUCTURE_MSP_REFERRAL_DISMISSED_STORAGE_KEY,
    false,
  );
  const showMspReferral = createMemo(
    () =>
      !mspReferralDismissed() &&
      !readOnly() &&
      sessionPresentationPolicyResolved() &&
      !presentationPolicyHidesCommercialSurfaces() &&
      runtimeCapabilitiesLoaded() &&
      !runtimeCapabilitiesLoadError() &&
      !isHostedModeEnabled() &&
      ledger.resolvedOnce() &&
      infrastructureLooksProviderSized(rows()),
  );

  const agentDoctorTargets = createMemo(() =>
    collectInfrastructureAgentDoctorTargets({
      rows: rows(),
      connections: ledger.connections(),
      diagnostics: agentDiagnostics.data().agents,
      diagnosticsAvailable: agentDiagnostics.resolvedOnce() && !agentDiagnostics.error(),
      targetVersion: updateStore.versionInfo()?.agentUpdateTargetVersion,
      scopedAgentIds: agentDoctorScope(),
    }),
  );
  const visibleDiscoveredNodes = createMemo(() =>
    filterRepresentedDiscoveredServers(
      props.discoveredNodes(),
      [...props.pveNodes(), ...props.pbsNodes(), ...props.pmgNodes()],
      rows(),
    ),
  );

  const agentUninstallCommands = createMemo<AgentUninstallCommands>(() => ({
    linux: operations.getUninstallCommand(),
    windows: operations.getWindowsUninstallCommand(),
  }));

  const handleCopy = async (text: string) => {
    const ok = await copyToClipboard(text);
    if (ok) {
      notificationStore.success('Copied to clipboard');
    } else {
      notificationStore.error('Copy failed');
    }
  };

  const navigateToWorkspace = (replace = false) => {
    navigate(buildInfrastructureWorkspacePath(), { replace, scroll: false });
  };

  const resetInlineEditorState = () => {
    props.vmwareSettings.closeDialog();
    props.trueNASSettings.closeDialog();
    setShowAgentProfiles(false);
  };

  const openAddFlow = (step: InfrastructurePanelStep) => {
    setSelectedDiscoveredSource(null);
    setSelectedProbeCandidate(null);
    navigate(buildInfrastructureOnboardingPath(step), { scroll: false });
  };

  const openAddFlowFromProbe = (candidate: ProbeCandidate) => {
    setSelectedDiscoveredSource(null);
    setSelectedProbeCandidate(candidate);
    navigate(buildInfrastructureOnboardingPath(candidate.type as ManagedAddTypeStep), {
      scroll: false,
    });
  };

  const reviewDiscoveredSource = (server: DiscoveredServer) => {
    setSelectedDiscoveredSource(server);
    navigate(buildInfrastructureOnboardingPath(server.type), { scroll: false });
  };

  const openEditFlow = (row: InfrastructureSystemRow) => {
    setEditFocusReturnConnectionId(row.id);
    setEditingRowSource(row);
  };

  const closeAddFlow = () => {
    resetInlineEditorState();
    setSelectedDiscoveredSource(null);
    setSelectedProbeCandidate(null);
    navigateToWorkspace(Boolean(routeStep()));
  };

  // Someone adding their first system came from the start page, so closing
  // returns there. That page moves on by itself once a system has reported.
  const dismissAddFlow = () => {
    if (startsWithFirstSystem([]) !== true) {
      closeAddFlow();
      return;
    }
    resetInlineEditorState();
    navigate(START_PATH, { replace: true });
  };

  // The focus-return timeout can outlive this component (and, in tests, the
  // DOM environment), so it must be cleared on disposal.
  let focusReturnTimer: number | undefined;
  onCleanup(() => window.clearTimeout(focusReturnTimer));

  const closeEditFlow = () => {
    const focusReturnConnectionId = editFocusReturnConnectionId();
    const connection = editingConnection();
    if (connection) {
      rowActions.cancelRemove(connection.id);
    }
    for (const attached of attachedAgentConnections()) {
      rowActions.cancelRemove(attached.id);
    }
    resetInlineEditorState();
    setEditingRowSource(null);
    setEditFocusReturnConnectionId(null);
    if (focusReturnConnectionId && typeof document !== 'undefined') {
      window.clearTimeout(focusReturnTimer);
      focusReturnTimer = window.setTimeout(() => {
        const focusTarget = Array.from(
          document.querySelectorAll<HTMLElement>('[data-infrastructure-manage-id]'),
        ).find(
          (element) =>
            element.getAttribute('data-infrastructure-manage-id') === focusReturnConnectionId,
        );
        const activeElement = document.activeElement;
        const focusReturnIsStillPending =
          !activeElement ||
          activeElement === document.body ||
          activeElement === document.documentElement ||
          !document.contains(activeElement);
        // The shared dialog restores its captured trigger without scrolling,
        // but this delayed lookup covers rows recreated while the dialog was
        // open. Only use that fallback while focus remains unclaimed: the
        // operator may already have moved to another control during the delay.
        // Keep the fallback from pulling a lower infrastructure row into view.
        if (focusReturnIsStillPending) {
          focusTarget?.focus({ preventScroll: true });
        }
      }, 250);
    }
  };

  // Each step replaces the last, along with the button that was pressed.
  let addDialogHeading: HTMLHeadingElement | undefined;
  createEffect(
    on(routeStep, (step, previous) => {
      if (step && previous && step !== previous) focusIfLost(() => addDialogHeading);
    }),
  );

  const handleRetryInventory = () => {
    ledger.reload();
    // The editor reads saved node settings separately from the ledger.
    // Recover that read too after an outage, without a page reload.
    if (!readOnly()) eventBus.emit('refresh_nodes');
  };

  const handleAddSaved = () => {
    ledger.reload();
    void props.loadDiscoveredNodes();
    closeAddFlow();
  };

  const handleEditSaved = () => {
    ledger.reload();
    closeEditFlow();
  };

  createEffect(() => {
    setShowAgentProfiles(activeAddType() === 'agent' && location.hash === AGENT_PROFILES_ANCHOR);
  });

  // A link that asks for command access (Patrol, for a host whose agent has
  // commands off) opens the installer with the option ticked, once per
  // arrival, so the owner can still untick it. A token that is minting ignores
  // the change, so this waits for it.
  let commandAccessAppliedFor = '';
  createEffect(() => {
    const search = location.search ?? '';
    if (
      !isCommandAccessInstallerStep(routeStep()) ||
      !deriveCommandAccessRequestFromSearch(search)
    ) {
      commandAccessAppliedFor = '';
      return;
    }
    if (commandAccessAppliedFor === search || operations.isGeneratingToken()) return;
    commandAccessAppliedFor = search;
    untrack(() => void operations.setEnableCommands(true));
  });

  createEffect(() => {
    if (!editingConnection()) return;
    if (ledger.loading()) return;
    if (!ledger.findById(editingConnection()!.id)) {
      closeEditFlow();
    }
  });

  createEffect(() => {
    if (readOnly() && editingConnection()) {
      closeEditFlow();
    }
  });

  createEffect(() => {
    if (readOnly() && showDiscoverySettings()) {
      setShowDiscoverySettings(false);
    }
  });

  createEffect(() => {
    const selected = selectedDiscoveredSource();
    const activeType = activeAddType();
    if (selected && activeType && activeType !== selected.type) {
      setSelectedDiscoveredSource(null);
    }

    const probed = selectedProbeCandidate();
    if (probed && activeType && activeType !== probed.type) {
      setSelectedProbeCandidate(null);
    }
  });

  const importCandidateForNodeType = (
    type: 'pve' | 'pbs' | 'pmg',
    candidate?: ProbeCandidate | null,
  ): NodeImportPlanCandidate | null => {
    const discovered = selectedDiscoveredSource();
    if (discovered && discovered.type === type) {
      return { kind: 'discovery', server: discovered };
    }

    const probed = candidate ?? selectedProbeCandidate();
    if (probed && probed.type === type) {
      return { kind: 'probe', candidate: probed };
    }

    return null;
  };

  const renderNodeSlot = (
    type: 'pve' | 'pbs' | 'pmg',
    // Accessor rather than value: the editing target refreshes whenever the
    // configured-nodes list reloads, and reading it here would make the whole
    // slot's JSX expression track that signal and remount the editor (wiping
    // in-progress form input). The accessor defers the read to the prop
    // getter, so refreshed node objects flow into the mounted editor instead.
    editingNode?: (() => NodeConfigWithStatus | null) | null,
    editingRow?: Connection | null,
    prefillNode?: Partial<NodeConfig>,
    importCandidate?: NodeImportPlanCandidate | null,
  ) => {
    const connectionId = editingRow?.id ?? null;
    return (
      <NodeCredentialSlot
        nodeType={type}
        settings={props}
        editingNode={editingNode?.() ?? null}
        prefillNode={prefillNode}
        proxyAgentOptions={
          editingRow && (type === 'pve' || type === 'pbs') ? editingProxyAgentOptions() : undefined
        }
        importCandidate={importCandidate ?? null}
        onCancel={editingRow ? closeEditFlow : dismissAddFlow}
        onSaved={editingRow ? handleEditSaved : handleAddSaved}
        onToggleEnabled={
          editingRow
            ? () => {
                void rowActions.togglePause(currentConnection(editingRow));
              }
            : undefined
        }
        togglePending={connectionId ? rowActions.pendingAction(connectionId) === 'pause' : false}
        connectionEnabled={editingRow ? currentConnection(editingRow).enabled : undefined}
        onDelete={
          editingRow
            ? () => {
                void rowActions.requestRemove(editingRow);
              }
            : undefined
        }
        deletePending={connectionId ? rowActions.pendingAction(connectionId) === 'remove' : false}
        deleteConfirming={connectionId ? rowActions.confirmingRemove(connectionId) : false}
        deleteError={connectionId ? rowActions.actionError(connectionId) : null}
        attachedAgentsContent={
          editingRow ? (
            <Show when={attachedAgentConnections().length > 0}>
              {renderAttachedAgentAugmentations(attachedAgentConnections())}
            </Show>
          ) : undefined
        }
      />
    );
  };

  const canShowAgentProfiles = () =>
    runtimeCapabilitiesLoaded() &&
    (hasFeature('agent_profiles') || !presentationPolicyHidesCommercialSurfaces());

  const renderAgentAddSlot = () => (
    <div class="space-y-4">
      <Show when={canShowAgentProfiles()}>
        <div class="flex items-center justify-end">
          <Button
            type="button"
            variant="outline"
            size="xs"
            aria-expanded={showAgentProfiles()}
            onClick={() => setShowAgentProfiles((value) => !value)}
          >
            {showAgentProfiles() ? 'Hide agent profiles' : 'Manage agent profiles'}
          </Button>
        </div>
      </Show>
      <Show when={showAgentProfiles() && canShowAgentProfiles()}>
        <div
          id={AGENT_PROFILES_ANCHOR.slice(1)}
          class="rounded-xl border border-border bg-surface p-4 shadow-xs"
        >
          <div class="mb-4 space-y-1">
            <div class="text-base font-semibold text-base-content">Agent profiles</div>
            <div class="text-sm text-muted">
              Manage reusable install defaults for agent-based systems.
            </div>
          </div>
          <AgentProfilesPanel />
        </div>
      </Show>
      <InfrastructureInstallerSection focus={activeInstallerFocus()} />
    </div>
  );

  // A monitoring-only agent sets its command ceiling locally at install time,
  // so Pulse cannot raise it from here. Open the focused inline setup dialog
  // directly rather than dropping the operator into the full onboarding wizard.
  const openEnableCommandsDialog = (connection: Connection) => {
    closeEditFlow();
    setEnableCommandsConnection(connection);
  };

  const enableCommandsTarget = createMemo(() => {
    const connection = enableCommandsConnection();
    return connection ? extractConnectionCommandAccessContext(connection) : null;
  });

  const liveEnableCommandsEnabled = createMemo(() => {
    const connection = enableCommandsConnection();
    if (!connection) return false;
    const latest = ledger.findById(connection.id) ?? connection;
    return latest.agentIdentity?.commandsEnabled === true;
  });

  const openAgentDoctorForConnection = (connectionId: string) => {
    closeEditFlow();
    navigate(buildInfrastructureAgentDoctorPath([connectionId]), { scroll: false });
  };

  const renderRemoteCommandsSetup = (connection: Connection) => (
    <Show when={connection.agentIdentity && !connection.agentIdentity.commandsEnabled}>
      <section class="rounded-xl border border-border bg-surface p-4" aria-label="Remote commands">
        <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
          <div class="space-y-1">
            <div class="text-sm font-semibold text-base-content">Remote commands are off</div>
            <p class="text-xs text-muted">
              Pulse cannot apply container updates or other actions on {connection.name}. Command
              access is granted on the host, not from Pulse.
            </p>
          </div>
          <Show when={!readOnly()}>
            <Button
              variant="outline"
              size="settingsAction"
              class="shrink-0"
              onClick={() => openEnableCommandsDialog(connection)}
            >
              Enable remote commands
            </Button>
          </Show>
        </div>
      </section>
    </Show>
  );

  const aptInventory = createMemo(() => aptAgents(props.agentStateResources()));
  const aptEntries = createMemo(() =>
    Array.from(aptInventory().values()).sort(
      (a, b) =>
        Number(b.aptCheckState === 'disabled-after-upgrade') -
        Number(a.aptCheckState === 'disabled-after-upgrade'),
    ),
  );
  const renderAgentConnectionDetails = (connection: Connection) => {
    const agent = () => aptInventory().get(connection.id);
    const removePending = () => rowActions.pendingAction(connection.id) === 'remove';
    restoreFocusAfterBusy(removePending);
    const removeConfirming = () => rowActions.confirmingRemove(connection.id);
    const error = () => rowActions.actionError(connection.id);
    const versionPresentation = () => connectionAgentVersionPresentation(connection);
    const identitySummary = () => connectionAgentIdentitySummary(connection);
    const formattedLastSeen = () => {
      if (!connection.lastSeen) return 'No activity yet';
      const relative = connectionLastActivityText(connection);
      const parsed = Date.parse(connection.lastSeen);
      if (!Number.isFinite(parsed)) return relative;
      return `${relative} (${new Date(parsed).toLocaleString()})`;
    };
    const infoCard = (label: string, value: string) => (
      <div class="rounded-lg border border-border bg-surface-alt px-3 py-3">
        <div class="text-[11px] font-medium uppercase tracking-wide text-muted">{label}</div>
        <div class="mt-1 text-sm text-base-content">{value}</div>
      </div>
    );

    return (
      <div class="space-y-6 p-4">
        <section class="rounded-xl border border-border bg-surface p-4">
          <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <div class="rounded-lg border border-border bg-surface-alt px-3 py-3">
              <div class="text-[11px] font-medium uppercase tracking-wide text-muted">
                Connection state
              </div>
              <div class="mt-1.5">
                <span
                  class={`inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium ${connectionStateBadgeClass(connection.state)}`}
                >
                  {formatConnectionStateLabel(connection.state)}
                </span>
              </div>
            </div>
            {infoCard('Last seen', formattedLastSeen())}
            <Show when={versionPresentation()}>
              {(presentation) => (
                <div class="rounded-lg border border-border bg-surface-alt px-3 py-3">
                  <div class="text-[11px] font-medium uppercase tracking-wide text-muted">
                    Pulse Agent version
                  </div>
                  <Show
                    when={presentation().badgeLabel !== 'Agent version'}
                    fallback={
                      <div class="mt-1 text-sm text-base-content" title={presentation().title}>
                        {presentation().detail}
                      </div>
                    }
                  >
                    <div class="mt-2 flex flex-wrap items-center gap-2">
                      <span class={presentation().badgeClassName}>{presentation().badgeLabel}</span>
                      <span class="text-sm text-base-content" title={presentation().title}>
                        {presentation().detail}
                      </span>
                    </div>
                  </Show>
                </div>
              )}
            </Show>
            <Show when={identitySummary()}>
              {(summary) => infoCard('Operating system', summary())}
            </Show>
            <Show when={connection.agentIdentity?.hostname?.trim()}>
              {(hostname) => infoCard('Reported hostname', hostname())}
            </Show>
            <Show when={connection.agentIdentity?.reportIp?.trim()}>
              {(reportIp) => infoCard('Reported IP', reportIp())}
            </Show>
            <Show when={connection.agentIdentity?.kernelVersion?.trim()}>
              {(kernelVersion) => infoCard('Kernel', kernelVersion())}
            </Show>
            <Show when={connection.agentIdentity?.architecture?.trim()}>
              {(architecture) => infoCard('Architecture', architecture())}
            </Show>
            <Show when={connection.agentIdentity?.commandsEnabled}>
              {infoCard('Remote commands', 'Enabled')}
            </Show>
          </div>

          <Show when={agent()}>
            {(entry) => (
              <Show
                when={canExplainApt(entry())}
                fallback={
                  <div class="mt-4">
                    {infoCard('Package update checks (APT)', aptStatus(entry()))}
                  </div>
                }
              >
                <div class="mt-4">
                  <AptPermission agents={[entry()]} individual />
                </div>
              </Show>
            )}
          </Show>

          <Show when={connection.lastError?.message}>
            <div class="mt-4 rounded-md border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-800 dark:border-rose-900/25 dark:bg-rose-950/25 dark:text-rose-200">
              {connection.lastError?.message}
            </div>
          </Show>
        </section>

        {renderRemoteCommandsSetup(connection)}

        <section class="rounded-xl border border-border bg-surface p-4">
          <div class="space-y-3">
            <div class="space-y-1">
              <div class="text-sm font-semibold text-base-content">Uninstall commands</div>
              <p class="text-xs text-muted">
                Removing the source forgets it from Pulse. Uninstall the agent on the host as well
                if you want to detach it completely. The commands use the host's saved connection
                and credentials, not a new installation token.
              </p>
            </div>

            {(() => {
              const detectedPlatform = () =>
                resolveKnownAgentCommandPlatform(connection.agentIdentity?.platform);
              const showUnixUninstall = () => detectedPlatform() !== 'windows';
              const showWindowsUninstall = () =>
                detectedPlatform() === 'windows' || detectedPlatform() === null;
              return (
                <div
                  class={`grid gap-3 ${showUnixUninstall() && showWindowsUninstall() ? 'lg:grid-cols-2' : ''}`}
                >
                  <Show when={showUnixUninstall()}>
                    <div class="rounded-lg border border-border bg-surface-alt px-3 py-3">
                      <div class="text-[11px] font-medium uppercase tracking-wide text-muted">
                        Linux / macOS / FreeBSD
                      </div>
                      <div class="mt-1 line-clamp-3 break-all font-mono text-[11px] text-base-content">
                        {agentUninstallCommands().linux}
                      </div>
                      <Button
                        variant="outline"
                        size="settingsAction"
                        onClick={() => void handleCopy(agentUninstallCommands().linux)}
                        class="mt-3"
                      >
                        Copy uninstall command
                      </Button>
                    </div>
                  </Show>

                  <Show when={showWindowsUninstall()}>
                    <div class="rounded-lg border border-border bg-surface-alt px-3 py-3">
                      <div class="text-[11px] font-medium uppercase tracking-wide text-muted">
                        Windows PowerShell
                      </div>
                      <div class="mt-1 line-clamp-3 break-all font-mono text-[11px] text-base-content">
                        {agentUninstallCommands().windows}
                      </div>
                      <Button
                        variant="outline"
                        size="settingsAction"
                        onClick={() => void handleCopy(agentUninstallCommands().windows)}
                        class="mt-3"
                      >
                        Copy uninstall command
                      </Button>
                    </div>
                  </Show>
                </div>
              );
            })()}
          </div>
        </section>

        <Show when={removeConfirming()}>
          <div
            role="alert"
            class="rounded-md border border-border bg-surface-alt px-4 py-3 text-xs text-muted"
          >
            Click remove again to confirm. Pulse will forget this agent, but it will still be
            installed on the host until you run the uninstall command.
          </div>
        </Show>

        <Show when={error()}>
          {(message) => (
            <div
              role="alert"
              class="rounded-md border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-800 dark:border-rose-900/25 dark:bg-rose-950/25 dark:text-rose-200"
            >
              {message()}
            </div>
          )}
        </Show>

        <div class="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
          <Show when={!readOnly()}>
            <Button
              variant="outline"
              size="settingsAction"
              onClick={() => openAgentDoctorForConnection(connection.id)}
            >
              Open in Agent Doctor
            </Button>
          </Show>
          <Button
            variant={removeConfirming() ? 'danger' : 'dangerOutline'}
            size="settingsAction"
            onClick={() => void rowActions.requestRemove(connection)}
            disabled={removePending()}
          >
            {removePending()
              ? 'Removing…'
              : removeConfirming()
                ? 'Click again to confirm'
                : 'Remove source'}
          </Button>
        </div>
      </div>
    );
  };

  const renderAttachedAgentAugmentations = (connections: readonly Connection[]) => {
    if (connections.length === 0) return null;

    return (
      <section class="space-y-4 rounded-xl border border-border bg-surface p-4">
        <div class="space-y-1">
          <div class="text-sm font-semibold text-base-content">Pulse Agent augmentation</div>
          <p class="text-xs text-muted">
            This source is also collecting local host telemetry through the Pulse Agent. You can
            remove the agent attachment here without removing the primary platform connection.
          </p>
        </div>

        <div class="space-y-3">
          {connections.map((connection) => {
            const removePending = () => rowActions.pendingAction(connection.id) === 'remove';
            restoreFocusAfterBusy(removePending);
            const removeConfirming = () => rowActions.confirmingRemove(connection.id);
            const error = () => rowActions.actionError(connection.id);
            const versionPresentation = () => connectionAgentVersionPresentation(connection);

            return (
              <div class="rounded-lg border border-border bg-surface-alt px-4 py-4">
                <div class="flex flex-wrap items-start justify-between gap-4">
                  <div class="space-y-1">
                    <div class="text-sm font-medium text-base-content">{connection.name}</div>
                    <Show when={connection.address && connection.address !== connection.name}>
                      <div class="wrap-break-word text-xs text-muted">{connection.address}</div>
                    </Show>
                    <Show when={versionPresentation()}>
                      {(presentation) => (
                        <div class="flex flex-wrap items-center gap-2 pt-1">
                          <span class={presentation().badgeClassName}>
                            {presentation().badgeLabel}
                          </span>
                          <span class="text-xs text-muted" title={presentation().title}>
                            {presentation().detail}
                          </span>
                        </div>
                      )}
                    </Show>
                  </div>
                  <div class="flex flex-wrap items-center gap-2">
                    <Show
                      when={
                        editingProxyAgentId() !== '' &&
                        rawAgentIdForConnection(connection) === editingProxyAgentId()
                      }
                    >
                      <span
                        class="inline-flex items-center rounded-full bg-sky-100 px-2 py-0.5 text-[11px] font-medium text-sky-800 dark:bg-sky-950/40 dark:text-sky-200"
                        title="Selected as the outbound Proxmox API proxy for this connection"
                      >
                        API proxy
                      </span>
                    </Show>
                    <span
                      class={`inline-flex items-center rounded-full px-2 py-0.5 text-[11px] font-medium ${connectionStateBadgeClass(connection.state)}`}
                    >
                      {formatConnectionStateLabel(connection.state)}
                    </span>
                    <span class="text-xs text-muted">{connectionLastActivityText(connection)}</span>
                  </div>
                </div>

                <div class="mt-3 empty:hidden">{renderRemoteCommandsSetup(connection)}</div>

                <Show when={error()}>
                  {(message) => (
                    <div
                      role="alert"
                      class="mt-3 rounded-md border border-rose-300 bg-rose-50 px-3 py-2 text-xs text-rose-800 dark:border-rose-900/25 dark:bg-rose-950/25 dark:text-rose-200"
                    >
                      {message()}
                    </div>
                  )}
                </Show>

                <Show when={removeConfirming()}>
                  <span class="sr-only" role="alert">
                    Press again to remove the Pulse Agent.
                  </span>
                </Show>
                <div class="mt-4 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
                  <Show when={!readOnly()}>
                    <Button
                      variant="outline"
                      size="settingsAction"
                      onClick={() => openAgentDoctorForConnection(connection.id)}
                    >
                      Open in Agent Doctor
                    </Button>
                  </Show>
                  <Button
                    variant="outline"
                    size="settingsAction"
                    onClick={() => void handleCopy(agentUninstallCommands().linux)}
                  >
                    Copy uninstall command
                  </Button>
                  <Button
                    variant={removeConfirming() ? 'danger' : 'dangerOutline'}
                    size="settingsAction"
                    onClick={() => void rowActions.requestRemove(connection)}
                    disabled={removePending()}
                  >
                    {removePending()
                      ? 'Removing…'
                      : removeConfirming()
                        ? 'Click again to confirm'
                        : 'Remove Pulse Agent'}
                  </Button>
                </div>
              </div>
            );
          })}
        </div>
      </section>
    );
  };

  const renderUnavailableSavedConfiguration = (
    connection: Connection,
    platform: 'TrueNAS' | 'VMware',
    state:
      | InfrastructureWorkspaceProps['trueNASSettings']
      | InfrastructureWorkspaceProps['vmwareSettings'],
  ) => (
    <div class="space-y-3">
      <div
        role={state.loading() ? 'status' : 'alert'}
        class="rounded-md border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-900/25 dark:bg-amber-950/25 dark:text-amber-200"
      >
        <Show
          when={state.loading()}
          fallback={
            <>
              Saved {platform} configuration for {connection.name} is unavailable. Retry to verify
              access and read it again before editing. This does not confirm removal.
            </>
          }
        >
          Reading saved {platform} configuration for {connection.name}…
        </Show>
      </div>
      <Button
        type="button"
        variant="secondary"
        size="mdCompact"
        disabled={state.loading()}
        onClick={() => void state.loadConnections()}
      >
        Retry saved configuration
      </Button>
    </div>
  );

  const renderConnectionSlot = (context: {
    mode: 'add' | 'edit';
    type: ConnectionType;
    candidate?: ProbeCandidate | null;
    onCancel: () => void;
    onSaved: () => void;
  }) => {
    if (context.mode === 'edit') {
      // Connection-ledger polls replace otherwise identical connection
      // snapshots (for example when lastSeen advances). Do not make the
      // credential-slot owner depend on those snapshots: recreating the slot
      // discards its local form state before the operator can save. The
      // selected source identity remains owned by editingRowSource until this
      // flow closes, while the live row and attached-agent details continue
      // to update elsewhere in the dialog.
      const connection = untrack(editingConnection);
      if (!connection) {
        return (
          <div
            role="alert"
            class="rounded-md border border-rose-300 bg-rose-50 px-4 py-3 text-sm text-rose-800 dark:border-rose-900/25 dark:bg-rose-950/25 dark:text-rose-200"
          >
            The selected connection is no longer available. Reload and try again.
          </div>
        );
      }

      switch (context.type) {
        case 'pve':
        case 'pbs':
        case 'pmg': {
          // Non-keyed Show: node-list refreshes replace the matched object on
          // every reload, and a keyed (or eagerly computed) branch would
          // remount the editor each time, resetting unsaved form input. Only
          // the node disappearing entirely swaps to the fallback.
          const nodeType = context.type;
          return (
            <Show
              when={findEditableNode(connection)}
              fallback={
                <div class="space-y-3">
                  <div
                    role="alert"
                    class="rounded-md border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-900/25 dark:bg-amber-950/25 dark:text-amber-200"
                  >
                    Saved configuration for {connection.name} is unavailable. Retry to read it again
                    before editing.
                  </div>
                  <Button
                    type="button"
                    variant="secondary"
                    size="mdCompact"
                    disabled={ledger.loading()}
                    onClick={handleRetryInventory}
                  >
                    Retry saved configuration
                  </Button>
                </div>
              }
            >
              {(editableNode) => renderNodeSlot(nodeType, editableNode, connection)}
            </Show>
          );
        }
        case 'vmware': {
          return (
            <Show
              when={findEditableVMware(connection)}
              fallback={renderUnavailableSavedConfiguration(
                connection,
                'VMware',
                props.vmwareSettings,
              )}
            >
              {(editableConnection) => (
                <VMwareCredentialSlot
                  state={props.vmwareSettings}
                  editingConnection={editableConnection()}
                  onCancel={context.onCancel}
                  onSaved={context.onSaved}
                  onToggleEnabled={() => void rowActions.togglePause(currentConnection(connection))}
                  togglePending={rowActions.pendingAction(connection.id) === 'pause'}
                  connectionEnabled={currentConnection(connection).enabled}
                  onDelete={() => void rowActions.requestRemove(connection)}
                  deletePending={rowActions.pendingAction(connection.id) === 'remove'}
                  deleteConfirming={rowActions.confirmingRemove(connection.id)}
                  deleteError={rowActions.actionError(connection.id)}
                />
              )}
            </Show>
          );
        }
        case 'truenas': {
          return (
            <Show
              when={findEditableTrueNAS(connection)}
              fallback={renderUnavailableSavedConfiguration(
                connection,
                'TrueNAS',
                props.trueNASSettings,
              )}
            >
              {(editableConnection) => (
                <TrueNASCredentialSlot
                  state={props.trueNASSettings}
                  editingConnection={editableConnection()}
                  onCancel={context.onCancel}
                  onSaved={context.onSaved}
                  onToggleEnabled={() => void rowActions.togglePause(currentConnection(connection))}
                  togglePending={rowActions.pendingAction(connection.id) === 'pause'}
                  connectionEnabled={currentConnection(connection).enabled}
                  onDelete={() => void rowActions.requestRemove(connection)}
                  deletePending={rowActions.pendingAction(connection.id) === 'remove'}
                  deleteConfirming={rowActions.confirmingRemove(connection.id)}
                  deleteError={rowActions.actionError(connection.id)}
                />
              )}
            </Show>
          );
        }
        default:
          return (
            <div class="text-sm text-muted">
              Editing is not available for the {context.type} source type here yet.
            </div>
          );
      }
    }

    const discoveredPrefill = () => {
      const discovered = selectedDiscoveredSource();
      if (discovered && discovered.type === context.type) {
        return {
          type: discovered.type,
          name: discovered.hostname?.trim() || discovered.ip,
          host: `https://${discovered.hostname?.trim() || discovered.ip}:${discovered.port}`,
        } satisfies Partial<NodeConfig>;
      }

      const probed = selectedProbeCandidate();
      if (probed && probed.type === context.type) {
        const url = (() => {
          try {
            return new URL(probed.host);
          } catch {
            return null;
          }
        })();
        const derivedName = url?.hostname || probed.host.replace(/^https?:\/\//, '').split(':')[0];
        return {
          type: probed.type as NodeConfig['type'],
          name: derivedName,
          host: probed.host,
        } satisfies Partial<NodeConfig>;
      }

      return undefined;
    };

    switch (context.type) {
      case 'pve':
      case 'pbs':
      case 'pmg':
        return renderNodeSlot(
          context.type,
          undefined,
          undefined,
          discoveredPrefill(),
          importCandidateForNodeType(context.type, context.candidate),
        );
      case 'truenas':
        return (
          <TrueNASCredentialSlot
            state={props.trueNASSettings}
            onCancel={context.onCancel}
            onSaved={context.onSaved}
          />
        );
      case 'vmware':
        return (
          <VMwareCredentialSlot
            state={props.vmwareSettings}
            onCancel={context.onCancel}
            onSaved={context.onSaved}
          />
        );
      case 'agent':
        return renderAgentAddSlot();
      default:
        return (
          <div class="text-sm text-muted">
            No credential form is wired up for the {context.type} source type yet.
          </div>
        );
    }
  };

  const addDialogTitle = createMemo(() => {
    const step = routeStep();
    if (!step || step === 'pick') return 'Add infrastructure';
    if (step === 'detect') return 'Detect API platform';
    const catalogItem = activeCatalogItem();
    if (catalogItem) return `Add ${catalogItem.label}`;
    return `Add ${describeManagedSourceType(activeAddType())}`;
  });

  const addDialogDescription = createMemo(() => {
    const step = routeStep();
    if (!step || step === 'pick') {
      return 'Choose the system, device, host, or service you want Pulse to monitor.';
    }
    if (step === 'detect') {
      return 'Probe a management API endpoint and let Pulse open the matching credential flow when it recognizes the platform.';
    }
    const discovered = selectedDiscoveredSource();
    if (discovered && discovered.type === activeAddType()) {
      const endpoint = `https://${discovered.hostname?.trim() || discovered.ip}:${discovered.port}`;
      return `Pulse discovered ${endpoint}. Review the endpoint, finish the credentials, and then save it as a monitored source.`;
    }
    const probed = selectedProbeCandidate();
    if (probed && probed.type === activeAddType()) {
      return `Pulse detected ${probed.host}. Review the endpoint, finish the credentials, and then save it as a monitored source.`;
    }
    const catalogItem = activeCatalogItem();
    if (catalogItem) {
      const strategy = getInfrastructureSourceStrategyPresentation(catalogItem.sourceStrategy);
      // Subtitle is just strategy + bestFor. The detailed coverage (telemetry
      // breakdown) is repeated by the green install-path explanation card
      // inside the dialog body, so dropping it here removes a redundant
      // sentence from a header the user reads first.
      return `${strategy.label}. ${trimSentenceTerminal(catalogItem.bestFor)}.`;
    }
    const presentation = getInfrastructureOnboardingProductPresentation(
      activeAddType() as InfrastructureOnboardingConnectionType,
    );
    const strategy = getInfrastructureSourceStrategyPresentation(presentation.sourceStrategy);
    return `${strategy.label}. ${trimSentenceTerminal(presentation.bestFor)}.`;
  });

  const editDialogTitle = createMemo(() => {
    const row = editingRow();
    if (!row) return 'Manage source';
    return `Manage ${row.name}`;
  });

  const editDialogDescription = createMemo(() => {
    const connection = editingConnection();
    if (!connection) return 'Update source state, credentials, and lifecycle actions here.';
    const label = describeManagedSourceType(connection.type);
    const methods = attachedAgentConnections().length > 0 ? ' · API + Pulse Agent' : '';
    const route = editingProxyAgentId() ? ' · Agent proxy configured' : '';
    const row = editingRow();
    if (row?.isCluster) {
      const contact = connection.name || connection.address || 'contact node';
      // Drop the 'Editing via' phrasing that read awkwardly; just identify
      // the contact node and address. The dialog body and the row the user
      // came from already make the editing context clear.
      return `${label} cluster · ${contact}${connection.address ? ` (${connection.address})` : ''}${methods}${route}`;
    }
    return `${label}${connection.address ? ` · ${connection.address}` : ''}${methods}${route}`;
  });

  const isAgentDialog = () => activeAddType() === 'agent' || editingConnection()?.type === 'agent';

  return (
    <Show
      when={!showAgentDoctor()}
      fallback={
        <InfrastructureAgentDoctorPage
          targets={agentDoctorTargets()}
          diagnosticsLoading={agentDiagnostics.loading()}
          diagnosticsError={agentDiagnostics.error()}
          onRetryDiagnostics={() => void agentDiagnostics.reload()}
        />
      }
    >
      <div class="space-y-6">
        <InfrastructureSourceManager
          rows={rows}
          inventoryLoading={!ledger.resolvedOnce() || ledger.loading()}
          inventoryError={ledger.error()}
          onRetryInventory={handleRetryInventory}
          discoveredNodes={visibleDiscoveredNodes}
          discoveryEnabled={props.discoveryEnabled()}
          discoveryScanStatus={props.discoveryScanStatus}
          readOnly={readOnly()}
          onAddSource={
            readOnly()
              ? undefined
              : (type) => openAddFlow(type === 'agent' ? 'agent' : (type as ManagedAddTypeStep))
          }
          onAddSourceStep={
            readOnly() ? undefined : (step) => openAddFlow(step as ManagedAddTypeStep)
          }
          onAddInfrastructure={readOnly() ? undefined : () => openAddFlow('pick')}
          onRunDiscovery={
            readOnly()
              ? undefined
              : () => {
                  void props.triggerDiscoveryScan();
                }
          }
          onOpenDiscoverySettings={readOnly() ? undefined : () => setShowDiscoverySettings(true)}
          onOpenConnection={readOnly() ? undefined : openEditFlow}
          onOpenAgentDoctor={
            readOnly()
              ? undefined
              : (agentIds = []) =>
                  navigate(buildInfrastructureAgentDoctorPath(agentIds), { scroll: false })
          }
          onReviewDiscoveredSource={
            readOnly() ? undefined : (server) => reviewDiscoveredSource(server)
          }
        />

        <Show when={aptEntries().some(canExplainApt)}>
          <AptPermission agents={aptEntries()} />
        </Show>

        <Show when={showMspReferral()}>
          <div
            class="flex items-start gap-2 rounded-md border border-border bg-surface px-3 py-2 sm:items-center"
            data-testid="infrastructure-msp-referral"
          >
            <div class="flex min-w-0 flex-1 flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-3">
              <p class="text-sm text-muted">
                {SELF_HOSTED_PRO_BILLING_PRESENTATION.infrastructureMspReferralBody}
              </p>
              <ButtonLink
                href={PULSE_MSP_INFRASTRUCTURE_REFERRAL_URL}
                target="_blank"
                variant="outline"
                size="settingsActionXs"
                class="w-fit shrink-0"
              >
                {SELF_HOSTED_PRO_BILLING_PRESENTATION.mspReferralActionLabel}
              </ButtonLink>
            </div>
            <ActionIconButton
              type="button"
              onClick={() => setMspReferralDismissed(true)}
              label={SELF_HOSTED_PRO_BILLING_PRESENTATION.infrastructureMspReferralDismissLabel}
              title={SELF_HOSTED_PRO_BILLING_PRESENTATION.infrastructureMspReferralDismissLabel}
              tone="muted"
              size="sm"
              class="min-h-11 min-w-11 shrink-0 sm:min-h-0 sm:min-w-0"
            >
              <X class="h-4 w-4" aria-hidden="true" />
            </ActionIconButton>
          </div>
        </Show>

        <InfrastructureDiscoverySettingsDialog
          isOpen={showDiscoverySettings()}
          onClose={() => setShowDiscoverySettings(false)}
          discoveryEnabled={props.discoveryEnabled}
          discoveryMode={props.discoveryMode}
          discoverySubnetDraft={props.discoverySubnetDraft}
          discoverySubnetError={props.discoverySubnetError}
          savingDiscoverySettings={props.savingDiscoverySettings}
          envOverrides={props.envOverrides}
          handleDiscoveryEnabledChange={props.handleDiscoveryEnabledChange}
          handleDiscoveryModeChange={props.handleDiscoveryModeChange}
          setDiscoveryMode={props.setDiscoveryMode}
          setDiscoverySubnetDraft={props.setDiscoverySubnetDraft}
          setDiscoverySubnetError={props.setDiscoverySubnetError}
          setLastCustomSubnet={props.setLastCustomSubnet}
          commitDiscoverySubnet={props.commitDiscoverySubnet}
          parseSubnetList={props.parseSubnetList}
          normalizeSubnetList={props.normalizeSubnetList}
          isValidCIDR={props.isValidCIDR}
          currentDraftSubnetValue={props.currentDraftSubnetValue}
          discoverySubnetInputRef={props.discoverySubnetInputRef}
        />

        <Show when={routeStep() !== null}>
          <Dialog
            isOpen={true}
            onClose={dismissAddFlow}
            ariaLabelledBy={ADD_DIALOG_TITLE_ID}
            ariaDescribedBy={ADD_DIALOG_DESCRIPTION_ID}
            panelClass={isAgentDialog() ? 'max-w-6xl' : 'max-w-5xl'}
          >
            <div class="flex h-full min-h-0 flex-col">
              <div class="flex items-start justify-between gap-4 border-b border-border bg-surface-alt px-4 py-4 sm:px-6">
                <div class="min-w-0 space-y-1 wrap-anywhere">
                  <h2
                    ref={addDialogHeading}
                    id={ADD_DIALOG_TITLE_ID}
                    tabindex="-1"
                    class="text-base font-semibold text-base-content outline-hidden"
                  >
                    {addDialogTitle()}
                  </h2>
                  <p id={ADD_DIALOG_DESCRIPTION_ID} class="text-sm text-muted">
                    {addDialogDescription()}
                  </p>
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="iconMd"
                  onClick={dismissAddFlow}
                  aria-label="Close add infrastructure dialog"
                >
                  <X class="h-4 w-4" />
                </Button>
              </div>

              <div class="min-h-0 flex-1 overflow-y-auto">
                <Switch>
                  <Match when={routeStep() === 'pick'}>
                    <InfrastructureSourcePicker
                      onSelectStep={(step) => openAddFlow(step as ManagedAddTypeStep)}
                      onDetectApiPlatform={(address) => {
                        setProbeAddress(address);
                        openAddFlow('detect');
                      }}
                    />
                  </Match>

                  <Match when={routeStep() === 'detect'}>
                    <ConnectionEditor
                      mode="add"
                      initialAddress={probeAddress()}
                      onBackToCatalog={() => openAddFlow('pick')}
                      onSelectAgentRoute={() => openAddFlow('linux-host')}
                      onSelectCandidate={openAddFlowFromProbe}
                      onClose={dismissAddFlow}
                      onSaved={handleAddSaved}
                      renderCredentialSlot={({ type, candidate, onCancel, onSaved }) =>
                        renderConnectionSlot({ mode: 'add', type, candidate, onCancel, onSaved })
                      }
                    />
                  </Match>

                  <Match when={Boolean(activeAddType())}>
                    <ConnectionEditor
                      mode="add"
                      initialType={activeAddType() ?? undefined}
                      initialCandidate={selectedProbeCandidate()}
                      showSlotHeader={false}
                      onBackToCatalog={() => openAddFlow('pick')}
                      onClose={dismissAddFlow}
                      onSaved={handleAddSaved}
                      renderCredentialSlot={({ type, candidate, onCancel, onSaved }) =>
                        renderConnectionSlot({ mode: 'add', type, candidate, onCancel, onSaved })
                      }
                    />
                  </Match>
                </Switch>
              </div>
            </div>
          </Dialog>
        </Show>

        <Show when={editingConnection()}>
          {(connectionAccessor) => {
            const connection = connectionAccessor();
            return (
              <Dialog
                isOpen={true}
                onClose={closeEditFlow}
                ariaLabelledBy={EDIT_DIALOG_TITLE_ID}
                ariaDescribedBy={EDIT_DIALOG_DESCRIPTION_ID}
                panelClass={connection.type === 'agent' ? 'max-w-5xl' : 'max-w-5xl'}
              >
                <div class="flex h-full min-h-0 flex-col">
                  <div class="flex items-start justify-between gap-4 border-b border-border bg-surface-alt px-4 py-4 sm:px-6">
                    <div class="min-w-0 space-y-1 wrap-anywhere">
                      <h2
                        id={EDIT_DIALOG_TITLE_ID}
                        class="text-base font-semibold text-base-content"
                      >
                        {editDialogTitle()}
                      </h2>
                      <p id={EDIT_DIALOG_DESCRIPTION_ID} class="text-sm text-muted">
                        {editDialogDescription()}
                      </p>
                    </div>
                    <Button
                      type="button"
                      variant="outline"
                      size="iconMd"
                      onClick={closeEditFlow}
                      aria-label="Close edit infrastructure dialog"
                      class="min-h-11 min-w-11 shrink-0 lg:min-h-9 lg:min-w-9"
                    >
                      <X class="h-4 w-4" />
                    </Button>
                  </div>

                  <div class="min-h-0 flex-1 overflow-y-auto">
                    <Show
                      when={connection.type === 'agent'}
                      fallback={
                        <div class="space-y-4">
                          <ConnectionEditor
                            mode="edit"
                            initialType={connection.type}
                            showSlotHeader={false}
                            onClose={closeEditFlow}
                            onSaved={handleEditSaved}
                            renderCredentialSlot={({ type, onCancel, onSaved }) =>
                              renderConnectionSlot({ mode: 'edit', type, onCancel, onSaved })
                            }
                          />
                          <Show
                            when={
                              attachedAgentConnections().length > 0 &&
                              ((connection.type !== 'pve' &&
                                connection.type !== 'pbs' &&
                                connection.type !== 'pmg') ||
                                !findEditableNode(connection))
                            }
                          >
                            {renderAttachedAgentAugmentations(attachedAgentConnections())}
                          </Show>
                        </div>
                      }
                    >
                      {renderAgentConnectionDetails(connection)}
                    </Show>
                  </div>
                </div>
              </Dialog>
            );
          }}
        </Show>

        <Show when={Boolean(enableCommandsConnection())}>
          <Suspense>
            <EnableRemoteCommandsDialog
              isOpen={Boolean(enableCommandsConnection())}
              target={enableCommandsTarget()}
              commandsEnabled={liveEnableCommandsEnabled()}
              onEnabled={() => ledger.reload()}
              onClose={() => setEnableCommandsConnection(null)}
            />
          </Suspense>
        </Show>
      </div>
    </Show>
  );
};

export const InfrastructureWorkspace: Component<InfrastructureWorkspaceProps> = (props) => {
  return (
    <InfrastructureOperationsStateProvider embedded>
      <InfrastructureWorkspaceContent {...props} />
    </InfrastructureOperationsStateProvider>
  );
};
