import {
  Component,
  createEffect,
  createSignal,
  onMount,
  Show,
  Suspense,
  createMemo,
} from 'solid-js';
import { Dynamic } from 'solid-js/web';
import { useNavigate, useLocation } from '@solidjs/router';
import { useWebSocket } from '@/contexts/appRuntime';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { SettingsAccessRecovery } from './SettingsAccessRecovery';
import { SettingsDialogs } from './SettingsDialogs';
import { SettingsPageShell } from './SettingsPageShell';
import { eventBus } from '@/stores/events';
import { getSettingsTabSaveBehavior } from './settingsTabSaveBehavior';
import { useBackupTransferFlow } from './useBackupTransferFlow';
import { useDiscoverySettingsState } from './useDiscoverySettingsState';
import { useInfrastructureSettingsState } from './useInfrastructureSettingsState';
import { useSettingsAccess } from './useSettingsAccess';
import { useSettingsInfrastructurePanelProps } from './useSettingsInfrastructurePanelProps';
import { useSettingsPanelRegistry } from './useSettingsPanelRegistry';
import { useSettingsShellState } from './useSettingsShellState';
import { useSettingsSystemPanels } from './useSettingsSystemPanels';
import { useSystemSettingsState } from './useSystemSettingsState';
import { useSettingsNavigation } from './useSettingsNavigation';
import {
  getSettingsLeaveConfirmation,
  getSettingsLoadingState,
} from '@/utils/settingsShellPresentation';
import { useUnsavedChangesGuard } from '@/components/shared/useUnsavedChangesGuard';
import { hasUnsavedSettingsPanelDraft, shouldConfirmSettingsLeave } from './settingsUnsavedChanges';
import { isRouteableSettingsLocation } from './settingsNavigationModel';
import { canMountSettingsPanel } from './settingsNavVisibility';
import NotFound from '@/pages/NotFound';

import { getRuntimeLimit, loadRuntimeCapabilities } from '@/stores/license';
import { isPro } from '@/stores/licenseCommercial';

interface SettingsProps {
  darkMode: () => boolean;
  themePreference: () => 'light' | 'dark' | 'system';
  setThemePreference: (pref: 'light' | 'dark' | 'system') => void;
}

export function resetSettingsScrollPosition(): void {
  const scrollShell = document.querySelector<HTMLElement>('.app-scroll-shell');
  if (scrollShell) {
    scrollShell.scrollTop = 0;
  }
  window.scrollTo({ top: 0, behavior: 'auto' });
}

const SettingsPanelLoadingFallback = () => (
  <div class="px-1 py-1 text-xs text-muted" role="status">
    {getSettingsLoadingState().text}
  </div>
);

const SettingsWorkspace: Component<SettingsProps> = (props) => {
  const { state, connected: _connected } = useWebSocket();
  const navigate = useNavigate();
  const location = useLocation();
  const { activeTab, selectedAgent, setActiveTab, handleSelectAgent } = useSettingsNavigation({
    navigate,
    location,
  });
  const {
    headerMeta,
    sidebarCollapsed,
    setSidebarCollapsed,
    isMobileMenuOpen,
    setIsMobileMenuOpen,
    showPasswordModal,
    setShowPasswordModal,
    searchQuery,
    setSearchQuery,
  } = useSettingsShellState({ activeTab });
  const organizationGuestUsage = createMemo(() => getRuntimeLimit('max_guests')?.current);
  const discoverySettings = useDiscoverySettingsState();

  // Security
  const [showQuickSecuritySetup, setShowQuickSecuritySetup] = createSignal(false);
  const [showQuickSecurityWizard, setShowQuickSecurityWizard] = createSignal(false);
  const {
    securityStatus,
    securityStatusLoading,
    securityStatusError,
    flatTabs,
    filteredTabGroups,
    loadSecurityStatus,
  } = useSettingsAccess({
    activeTab,
    setActiveTab,
    searchQuery,
  });
  const backupTransferFlow = useBackupTransferFlow({ securityStatus });
  const systemSettings = useSystemSettingsState({
    activeTab,
    loadSecurityStatus,
    setDiscoveryEnabled: discoverySettings.setDiscoveryEnabled,
    applySavedDiscoverySubnet: discoverySettings.applySavedDiscoverySubnet,
  });
  // Mirrors the RequireAdmin + settings:read gate on every infrastructure
  // endpoint. Until the security status resolves this is false, so the
  // bootstrap waits rather than firing requests it may not be allowed to make.
  const canReadInfrastructure = () =>
    securityStatus()?.settingsCapabilities?.infrastructureRead === true;
  const infrastructureSettings = useInfrastructureSettingsState({
    eventBus,
    canReadInfrastructure,
    currentUser: () => securityStatus()?.currentUsername,
    discoveryEnabled: discoverySettings.discoveryEnabled,
    setDiscoveryEnabled: discoverySettings.setDiscoveryEnabled,
    discoverySubnet: discoverySettings.discoverySubnet,
    discoveryMode: discoverySettings.discoveryMode,
    setDiscoveryMode: discoverySettings.setDiscoveryMode,
    discoverySubnetDraft: discoverySettings.discoverySubnetDraft,
    setDiscoverySubnetDraft: discoverySettings.setDiscoverySubnetDraft,
    lastCustomSubnet: discoverySettings.lastCustomSubnet,
    setLastCustomSubnet: discoverySettings.setLastCustomSubnet,
    setDiscoverySubnetError: discoverySettings.setDiscoverySubnetError,
    savingDiscoverySettings: discoverySettings.savingDiscoverySettings,
    setSavingDiscoverySettings: discoverySettings.setSavingDiscoverySettings,
    envOverrides: systemSettings.envOverrides,
    normalizeSubnetList: discoverySettings.normalizeSubnetList,
    isValidCIDR: discoverySettings.isValidCIDR,
    applySavedDiscoverySubnet: discoverySettings.applySavedDiscoverySubnet,
    getDiscoverySubnetInputRef: discoverySettings.getDiscoverySubnetInputRef,
    temperatureMonitoringEnabled: systemSettings.temperatureMonitoringEnabled,
    savingTemperatureSetting: systemSettings.savingTemperatureSetting,
    setSavingTemperatureSetting: systemSettings.setSavingTemperatureSetting,
    loadSecurityStatus,
    initializeSystemSettingsState: systemSettings.initializeSystemSettingsState,
    hasLoadedSystemSettings: systemSettings.hasLoadedSystemSettings,
  });
  const systemPanels = useSettingsSystemPanels({
    darkMode: props.darkMode,
    themePreference: props.themePreference,
    setThemePreference: props.setThemePreference,
    initialLoadComplete: infrastructureSettings.initialLoadComplete,
    systemSettings,
    backupTransferFlow,
  });
  const infrastructurePanelProps = useSettingsInfrastructurePanelProps({
    selectedAgent,
    onSelectAgent: handleSelectAgent,
    resources: () => state.resources ?? [],
    discoverySettings,
    systemSettings,
    infrastructureSettings,
    securityStatus,
  });

  useUnsavedChangesGuard({
    hasUnsavedChanges: () => systemSettings.hasUnsavedChanges() || hasUnsavedSettingsPanelDraft(),
    shouldConfirmLeave: (to, fromPathname) =>
      shouldConfirmSettingsLeave(to, fromPathname, {
        system: systemSettings.hasUnsavedChanges(),
        panel: hasUnsavedSettingsPanelDraft(),
      }),
    confirmation: getSettingsLeaveConfirmation,
    // System settings are the same whichever organization is selected.
    losesOnOrganizationSwitch: hasUnsavedSettingsPanelDraft,
  });
  const discardSystemSettingsChanges = () => {
    systemSettings.setHasUnsavedChanges(false);
    window.location.reload();
  };

  const activeTabSaveBehavior = createMemo(() => getSettingsTabSaveBehavior(activeTab()));
  const settingsPanelRegistry = useSettingsPanelRegistry({
    securityStatus,
    securityStatusLoading,
    organizationGuestUsage,
    loadSecurityStatus,
    showQuickSecuritySetup,
    setShowQuickSecuritySetup,
    showQuickSecurityWizard,
    setShowQuickSecurityWizard,
    showPasswordModal,
    setShowPasswordModal,
    hideLocalLogin: systemSettings.hideLocalLogin,
    hideLocalLoginLocked: systemSettings.hideLocalLoginLocked,
    savingHideLocalLogin: systemSettings.savingHideLocalLogin,
    handleHideLocalLoginChange: systemSettings.handleHideLocalLoginChange,
    versionInfo: systemSettings.versionInfo,
    systemPanels,
    getInfrastructurePanelProps: infrastructurePanelProps.getInfrastructurePanelProps,
  });
  const activeSettingsPanelEntry = createMemo(() => {
    const currentTab = activeTab();
    // Panels fetch on mount. A capability-gated panel therefore mounts only
    // after the server has explicitly granted its named capability; unresolved,
    // failed, missing, and denied states all stay closed.
    if (!canMountSettingsPanel(currentTab, securityStatus()?.settingsCapabilities)) {
      return null;
    }
    if (!flatTabs().some((tab) => tab.id === currentTab)) {
      return null;
    }
    return settingsPanelRegistry()[currentTab];
  });
  createEffect(() => {
    activeTab();
    queueMicrotask(resetSettingsScrollPosition);
  });

  onMount(() => {
    void loadRuntimeCapabilities();
  });

  return (
    <>
      <SettingsPageShell
        headerMeta={headerMeta}
        hasUnsavedChanges={systemSettings.hasUnsavedChanges}
        activeTabSaveBehavior={activeTabSaveBehavior}
        saveSettings={systemSettings.saveSettings}
        discardChanges={discardSystemSettingsChanges}
        isMobileMenuOpen={isMobileMenuOpen}
        setIsMobileMenuOpen={setIsMobileMenuOpen}
        sidebarCollapsed={sidebarCollapsed}
        setSidebarCollapsed={setSidebarCollapsed}
        searchQuery={searchQuery}
        setSearchQuery={setSearchQuery}
        filteredTabGroups={filteredTabGroups}
        flatTabs={flatTabs}
        activeTab={activeTab}
        setActiveTab={setActiveTab}
        isPro={isPro}
      >
        <SettingsAccessRecovery
          failed={securityStatusError()}
          checking={securityStatusLoading()}
          retry={infrastructureSettings.loadConfiguration}
        >
          <Show
            when={activeSettingsPanelEntry()}
            fallback={securityStatusLoading() ? <SettingsPanelLoadingFallback /> : null}
          >
            <Show
              when={
                activeTabSaveBehavior() === 'system' && systemSettings.systemSettingsLoadFailed()
              }
            >
              <InlineNotice
                tone="warning"
                role="alert"
                class="mb-4"
                actionLabel="Try again"
                actionOnClick={() => void infrastructureSettings.loadConfiguration()}
              >
                <p class="font-medium">Pulse could not load your saved settings</p>
                <p>Some values below may be defaults instead of what is saved.</p>
              </InlineNotice>
            </Show>
            <Suspense fallback={<SettingsPanelLoadingFallback />}>
              <Dynamic
                component={activeSettingsPanelEntry()?.component}
                {...(activeSettingsPanelEntry()?.getProps?.() ?? {})}
              />
            </Suspense>
          </Show>
        </SettingsAccessRecovery>
      </SettingsPageShell>

      <SettingsDialogs
        showUpdateConfirmation={systemSettings.showUpdateConfirmation}
        closeUpdateConfirmation={() => systemSettings.setShowUpdateConfirmation(false)}
        handleConfirmUpdate={systemSettings.handleConfirmUpdate}
        versionInfo={systemSettings.versionInfo}
        updateInfo={systemSettings.updateInfo}
        updatePlan={systemSettings.updatePlan}
        isInstallingUpdate={systemSettings.isInstallingUpdate}
        exportPassphrase={backupTransferFlow.exportPassphrase}
        setExportPassphrase={backupTransferFlow.setExportPassphrase}
        exportPassphraseConfirmation={backupTransferFlow.exportPassphraseConfirmation}
        setExportPassphraseConfirmation={backupTransferFlow.setExportPassphraseConfirmation}
        importPassphrase={backupTransferFlow.importPassphrase}
        setImportPassphrase={backupTransferFlow.setImportPassphrase}
        importFile={backupTransferFlow.importFile}
        setImportFile={backupTransferFlow.setImportFile}
        showExportDialog={backupTransferFlow.showExportDialog}
        showImportDialog={backupTransferFlow.showImportDialog}
        showApiTokenModal={backupTransferFlow.showApiTokenModal}
        transferOrgID={backupTransferFlow.transferOrgID}
        isTransferring={backupTransferFlow.isTransferring}
        transferError={backupTransferFlow.transferError}
        transferNotice={backupTransferFlow.transferNotice}
        apiTokenInput={backupTransferFlow.apiTokenInput}
        apiTokenError={backupTransferFlow.apiTokenError}
        setApiTokenInput={backupTransferFlow.setApiTokenInput}
        handleExport={backupTransferFlow.handleExport}
        handleImport={backupTransferFlow.handleImport}
        closeExportDialog={backupTransferFlow.closeExportDialog}
        closeImportDialog={backupTransferFlow.closeImportDialog}
        closeApiTokenModal={backupTransferFlow.closeApiTokenModal}
        handleApiTokenAuthenticate={backupTransferFlow.handleApiTokenAuthenticate}
        securityStatus={securityStatus}
        securityStatusLoading={securityStatusLoading}
        showPasswordModal={showPasswordModal}
        onPasswordChanged={() => setShowPasswordModal(false)}
        closePasswordModal={() => {
          setShowPasswordModal(false);
          void loadSecurityStatus();
        }}
      />
    </>
  );
};

const Settings: Component<SettingsProps> = (props) => {
  const location = useLocation();
  const isRouteableSettingsRoute = createMemo(() =>
    isRouteableSettingsLocation(location.pathname, location.search),
  );

  return (
    <Show when={isRouteableSettingsRoute()} fallback={<NotFound />}>
      <SettingsWorkspace {...props} />
    </Show>
  );
};

export default Settings;
