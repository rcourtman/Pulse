import { createRoot, createSignal } from 'solid-js';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { TelemetryPingPreview } from '@/api/settings';
import type { UpdateInfo, UpdatePlan } from '@/api/updates';
import type { SettingsTab } from '../settingsNavigationModel';

type UseSystemSettingsStateModule = typeof import('../useSystemSettingsState');

const flushAsync = async () => {
  await Promise.resolve();
  await Promise.resolve();
};

const buildTelemetryPreviewPayload = (
  overrides: Partial<TelemetryPingPreview> = {},
): TelemetryPingPreview => ({
  schema_version: 28,
  pulse_intelligence_patrol_investigation_telemetry_available: false,
  pulse_intelligence_patrol_investigation_observation_days: 0,
  pulse_intelligence_patrol_investigation_runs_30d: 0,
  pulse_intelligence_patrol_investigation_runs_resolved_30d: 0,
  pulse_intelligence_patrol_investigation_runs_fix_queued_30d: 0,
  pulse_intelligence_patrol_investigation_runs_fix_executed_30d: 0,
  pulse_intelligence_patrol_investigation_runs_fix_rejected_30d: 0,
  pulse_intelligence_patrol_investigation_runs_fix_failed_30d: 0,
  pulse_intelligence_patrol_investigation_runs_fix_verified_30d: 0,
  pulse_intelligence_patrol_investigation_runs_fix_verification_failed_30d: 0,
  pulse_intelligence_patrol_investigation_runs_fix_verification_unknown_30d: 0,
  pulse_intelligence_patrol_investigation_runs_needs_attention_30d: 0,
  pulse_intelligence_patrol_investigation_runs_cannot_fix_30d: 0,
  pulse_intelligence_patrol_investigation_runs_timed_out_30d: 0,
  pulse_intelligence_patrol_investigation_runs_interrupted_30d: 0,
  pulse_intelligence_patrol_investigation_runs_unclassified_30d: 0,
  pulse_intelligence_patrol_investigation_runs_failed_30d: 0,
  pulse_intelligence_patrol_investigation_handoff_human_decision_30d: 0,
  pulse_intelligence_patrol_investigation_handoff_missing_evidence_30d: 0,
  pulse_intelligence_patrol_investigation_handoff_unsupported_remediation_30d: 0,
  pulse_intelligence_patrol_investigation_handoff_unspecified_30d: 0,
  pulse_intelligence_patrol_investigation_handoff_commands_disabled_30d: 0,
  pulse_intelligence_patrol_investigation_handoff_guest_actions_unavailable_30d: 0,
  pulse_intelligence_patrol_investigation_handoff_action_expired_30d: 0,
  pulse_intelligence_patrol_investigation_handoff_planning_failed_30d: 0,
  successful_history_reads_over_7d_30d: 0,
  sent_at: '2026-07-23T08:30:00Z',
  install_id: 'preview-install-id',
  version: '6.0.0',
  version_channel: 'stable',
  version_is_development: false,
  version_is_published_release: true,
  platform: 'docker',
  os: 'linux',
  arch: 'amd64',
  event: 'heartbeat',
  deployment_method: 'docker_compose',
  known_install_age_bucket: '1_7d',
  activation_stage: 'monitoring',
  time_to_first_monitored_resource_bucket: 'under_15m',
  estate_size_bucket: '1_10',
  auth_configured: true,
  configured_connections: 1,
  monitoring_active: true,
  outcome_observed_30d: false,
  pve_nodes: 1,
  pbs_instances: 0,
  pmg_instances: 0,
  vms: 2,
  containers: 3,
  agent_hosts: 1,
  docker_hosts: 0,
  docker_containers: 0,
  kubernetes_clusters: 0,
  kubernetes_nodes: 0,
  kubernetes_pods: 0,
  kubernetes_deployments: 0,
  storage_pools: 1,
  physical_disks: 2,
  ceph_clusters: 0,
  network_shares: 0,
  truenas_systems: 0,
  truenas_vms: 0,
  truenas_apps: 0,
  vmware_hosts: 0,
  vmware_vms: 0,
  vmware_datastores: 0,
  availability_targets: 1,
  availability_probe_targets: 0,
  availability_probe_agents: 0,
  availability_push_targets_active_30d: 0,
  agent_hosts_commands_enabled: 0,
  docker_hosts_failure_logs_enabled: 0,
  ai_enabled: false,
  patrol_enabled: false,
  discovery_enabled: false,
  notifications_enabled: false,
  ai_actions_enabled: false,
  alert_ai_enabled: false,
  ai_provider_class: 'none',
  active_alerts: 0,
  relay_enabled: false,
  sso_enabled: false,
  multi_tenant: false,
  paid_license: false,
  has_api_tokens: true,
  rbac_custom_roles: 0,
  rbac_user_assignments: 0,
  audit_reads_30d: 0,
  report_schedules: 0,
  report_schedules_enabled: 0,
  report_schedules_run_30d: 0,
  reporting_generated_resources_30d: 0,
  reporting_generated_vm_inventory_30d: 0,
  reporting_generated_backup_health_30d: 0,
  reporting_generated_patrol_digest_30d: 0,
  reporting_successful_resources_periods_30d: 0,
  reporting_successful_vm_inventory_periods_30d: 0,
  reporting_successful_backup_health_periods_30d: 0,
  reporting_successful_patrol_digest_periods_30d: 0,
  reporting_repeat_resources_periods_30d: 0,
  reporting_repeat_vm_inventory_periods_30d: 0,
  reporting_repeat_backup_health_periods_30d: 0,
  reporting_repeat_patrol_digest_periods_30d: 0,
  reporting_saved_30d: 0,
  reporting_email_accepted_30d: 0,
  reporting_delivery_failed_30d: 0,
  reporting_delivery_unconfirmed_30d: 0,
  reporting_data_complete_30d: 0,
  reporting_data_incomplete_30d: 0,
  reporting_data_unavailable_30d: 0,
  reporting_telemetry_available: false,
  reporting_observation_days: 0,
  reporting_resources_active_days_30d: 0,
  reporting_vm_inventory_active_days_30d: 0,
  reporting_backup_health_active_days_30d: 0,
  reporting_patrol_digest_active_days_30d: 0,
  agent_profiles: 0,
  update_attempts_30d: 0,
  update_successes_30d: 0,
  update_failures_30d: 0,
  node_test_attempts_30d: 0,
  node_test_failures_30d: 0,
  workload_history_preview_sessions_30d: 0,
  workload_history_scrub_sessions_30d: 0,
  workload_history_range_change_sessions_30d: 0,
  workload_history_details_selection_sessions_30d: 0,
  infrastructure_map_open_sessions_30d: 0,
  infrastructure_map_export_sessions_30d: 0,
  infrastructure_map_export_names_hidden_sessions_30d: 0,
  infrastructure_map_topology_telemetry_available: true,
  infrastructure_map_topology_read_days_30d: 0,
  infrastructure_map_topology_cli_days_30d: 0,
  infrastructure_map_topology_mcp_days_30d: 0,
  infrastructure_map_topology_anonymized_days_30d: 0,
  summary_open_sessions_30d: 0,
  update_last_failure_category: undefined,
  update_channel: 'stable',
  update_check_outcome: 'up_to_date',
  update_available: false,
  service_health_observed: true,
  service_health_healthy: true,
  service_health_failure_category: undefined,
  service_health_cohort: 'same_version',
  service_health_previous_version: '6.3.0',
  service_health_previous_observed: true,
  service_health_previous_healthy: true,
  alerts_fired_30d: 0,
  alerts_acknowledged_30d: 0,
  alerts_resolved_30d: 0,
  active_alerts_info: 0,
  active_alerts_warning: 0,
  active_alerts_critical: 0,
  active_alerts_age_under_1h: 0,
  active_alerts_age_1h_24h: 0,
  active_alerts_age_1d_7d: 0,
  active_alerts_age_7d_plus: 0,
  alerts_fired_info_30d: 0,
  alerts_fired_warning_30d: 0,
  alerts_fired_critical_30d: 0,
  alerts_resolved_info_30d: 0,
  alerts_resolved_warning_30d: 0,
  alerts_resolved_critical_30d: 0,
  alerts_resolution_under_15m_30d: 0,
  alerts_resolution_15m_1h_30d: 0,
  alerts_resolution_1h_24h_30d: 0,
  alerts_resolution_1d_7d_30d: 0,
  alerts_resolution_7d_plus_30d: 0,
  alerts_repeat_occurrences_30d: 0,
  alerts_snoozed_occurrences_30d: 0,
  alerts_resolved_while_snoozed_30d: 0,
  alert_manager_tenants: 0,
  alert_delivery_active_tenants: 0,
  alert_flapping_enabled_tenants: 0,
  alert_intent_policy_configured_tenants: 0,
  alert_event_history_authoritative_tenants: 0,
  alert_active_state_authoritative_tenants: 0,
  alert_active_state_persistence_degraded_tenants: 0,
  notification_attempts_7d: 0,
  notification_deliveries_7d: 0,
  notification_failures_7d: 0,
  notification_failures_authentication_7d: 0,
  notification_failures_rate_limited_7d: 0,
  notification_failures_connectivity_7d: 0,
  notification_failures_tls_7d: 0,
  notification_failures_configuration_7d: 0,
  notification_failures_rejected_7d: 0,
  notification_failures_server_error_7d: 0,
  notification_failures_unknown_7d: 0,
  pulse_intelligence_loop_configured: false,
  pulse_intelligence_loop_active_30d: false,
  pulse_intelligence_complete_operations_loop_30d: false,
  pulse_intelligence_approved_execution_loop_30d: false,
  pulse_intelligence_resolved_operations_loop_30d: false,
  pulse_intelligence_patrol_control_completed_operations_loop_30d: false,
  pulse_intelligence_patrol_control_resolved_operations_loop_30d: false,
  pulse_intelligence_patrol_control_paid_completed_operations_loop_30d: false,
  pulse_intelligence_patrol_control_paid_resolved_operations_loop_30d: false,
  pulse_intelligence_pro_activation_completed_operations_loop_30d: false,
  pulse_intelligence_pro_activation_resolved_operations_loop_30d: false,
  pulse_intelligence_pro_activation_paid_completed_operations_loop_30d: false,
  pulse_intelligence_pro_activation_paid_resolved_operations_loop_30d: false,
  pulse_intelligence_governed_action_active_30d: false,
  pulse_intelligence_assistant_operations_loop_30d: false,
  pulse_intelligence_assistant_approved_execution_loop_30d: false,
  pulse_intelligence_assistant_approved_action_success_loop_30d: false,
  pulse_intelligence_assistant_resolved_operations_loop_30d: false,
  pulse_intelligence_external_agent_operations_loop_30d: false,
  pulse_intelligence_external_agent_approved_execution_loop_30d: false,
  pulse_intelligence_external_agent_approved_action_success_loop_30d: false,
  pulse_intelligence_external_agent_resolved_operations_loop_30d: false,
  pulse_intelligence_mcp_adapter_operations_loop_30d: false,
  pulse_intelligence_mcp_adapter_approved_execution_loop_30d: false,
  pulse_intelligence_mcp_adapter_approved_action_success_loop_30d: false,
  pulse_intelligence_mcp_adapter_resolved_operations_loop_30d: false,
  pulse_intelligence_operations_loop_starter_requests_30d: 0,
  pulse_intelligence_assistant_operations_loop_starter_requests_30d: 0,
  pulse_intelligence_patrol_operations_loop_starter_requests_30d: 0,
  pulse_intelligence_patrol_control_operations_loop_starter_requests_30d: 0,
  pulse_intelligence_pro_activation_operations_loop_starter_requests_30d: 0,
  pulse_intelligence_mcp_operations_loop_starter_requests_30d: 0,
  pulse_intelligence_assistant_ai_calls_30d: 0,
  pulse_intelligence_assistant_context_ai_calls_30d: 0,
  pulse_intelligence_assistant_tool_calls_30d: 0,
  pulse_intelligence_patrol_ai_calls_30d: 0,
  pulse_intelligence_patrol_runs_30d: 0,
  pulse_intelligence_patrol_new_findings_30d: 0,
  pulse_intelligence_patrol_investigations_30d: 0,
  pulse_intelligence_patrol_resolved_findings_30d: 0,
  pulse_intelligence_patrol_blocked_cause: undefined,
  pulse_intelligence_patrol_autonomy_level: 'monitor',
  pulse_intelligence_patrol_input_tokens_bucket_30d: 'zero',
  pulse_intelligence_patrol_output_tokens_bucket_30d: 'zero',
  pulse_intelligence_patrol_investigation_outcome_fix_verified_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_fix_queued_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_fix_executed_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_fix_rejected_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_fix_failed_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_fix_verification_unknown_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_resolved_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_needs_attention_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_cannot_fix_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_timed_out_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_in_progress_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_failed_30d: 0,
  pulse_intelligence_patrol_investigation_outcome_other_30d: 0,
  pulse_intelligence_external_agent_enabled: false,
  pulse_intelligence_external_agent_used_30d: false,
  pulse_intelligence_mcp_adapter_used_30d: false,
  pulse_intelligence_external_agent_context_requests_30d: 0,
  pulse_intelligence_external_agent_event_stream_requests_30d: 0,
  pulse_intelligence_external_agent_history_read_days_30d: 0,
  pulse_intelligence_external_agent_provisioning_requests_30d: 0,
  pulse_intelligence_external_agent_operator_state_requests_30d: 0,
  pulse_intelligence_external_agent_finding_requests_30d: 0,
  pulse_intelligence_external_agent_action_requests_30d: 0,
  pulse_intelligence_action_plans_30d: 0,
  pulse_intelligence_approval_requests_30d: 0,
  pulse_intelligence_rejected_action_decisions_30d: 0,
  pulse_intelligence_approved_action_decisions_30d: 0,
  pulse_intelligence_approved_action_attempts_30d: 0,
  pulse_intelligence_approved_action_successes_30d: 0,
  pulse_intelligence_patrol_action_plans_30d: 0,
  pulse_intelligence_patrol_approval_requests_30d: 0,
  pulse_intelligence_patrol_rejected_action_decisions_30d: 0,
  pulse_intelligence_patrol_approved_action_decisions_30d: 0,
  pulse_intelligence_patrol_approved_action_attempts_30d: 0,
  pulse_intelligence_patrol_approved_action_successes_30d: 0,
  pulse_intelligence_approved_action_failures_pre_dispatch_30d: 0,
  pulse_intelligence_approved_action_failures_execution_30d: 0,
  pulse_intelligence_approved_action_failures_unverified_30d: 0,
  pulse_intelligence_approved_action_stuck_executing_30d: 0,
  pulse_intelligence_approved_action_in_flight_30d: 0,
  pulse_intelligence_approved_action_unclassified_30d: 0,
  pulse_intelligence_approved_action_refusals_plan_stale_30d: 0,
  pulse_intelligence_approved_action_refusals_policy_30d: 0,
  pulse_intelligence_approved_action_refusals_capability_30d: 0,
  pulse_intelligence_approved_action_refusals_target_changed_30d: 0,
  pulse_intelligence_approved_action_refusals_prerequisite_30d: 0,
  pulse_intelligence_approved_action_refusals_contract_30d: 0,
  pulse_intelligence_approved_action_refusals_other_30d: 0,
  pulse_intelligence_approved_action_refusals_uncoded_30d: 0,
  pulse_intelligence_verified_finding_resolutions_30d: 0,
  pulse_intelligence_approved_action_last_failure_reason_30d: undefined,
  ...overrides,
});

const loadSecurityStatusMock = vi.fn(async () => {});

describe('useSystemSettingsState', () => {
  let useSystemSettingsState: UseSystemSettingsStateModule['useSystemSettingsState'];
  let getSystemSettingsMock: ReturnType<typeof vi.fn>;
  let getRuntimeDisplayMock: ReturnType<typeof vi.fn>;
  let getRuntimeBrandingMock: ReturnType<typeof vi.fn>;
  let updateRuntimeBrandingMock: ReturnType<typeof vi.fn>;
  let getTelemetryPreviewMock: ReturnType<typeof vi.fn>;
  let resetTelemetryInstallIDMock: ReturnType<typeof vi.fn>;
  let getVersionMock: ReturnType<typeof vi.fn>;
  let updateSystemSettingsMock: ReturnType<typeof vi.fn>;
  let updateStoreVersionInfoMock: ReturnType<typeof vi.fn>;
  let copyToClipboardMock: ReturnType<typeof vi.fn>;

  beforeEach(async () => {
    vi.resetModules();

    getSystemSettingsMock = vi.fn().mockResolvedValue({});
    getRuntimeDisplayMock = vi.fn().mockResolvedValue({ pvePollingInterval: 30 });
    getRuntimeBrandingMock = vi.fn().mockResolvedValue({
      enabled: false,
      displayName: '',
      logoDataUrl: '',
    });
    updateRuntimeBrandingMock = vi.fn().mockResolvedValue({
      enabled: true,
      displayName: '',
      logoDataUrl: '',
    });
    getTelemetryPreviewMock = vi.fn();
    resetTelemetryInstallIDMock = vi.fn();
    getVersionMock = vi.fn().mockResolvedValue({
      version: '1.0.0',
      build: 'test',
      runtime: 'go1.22',
      channel: 'stable',
      isDocker: false,
      isSourceBuild: false,
      isDevelopment: false,
      deploymentType: 'systemd',
    });
    updateSystemSettingsMock = vi.fn().mockResolvedValue(undefined);
    updateStoreVersionInfoMock = vi.fn().mockReturnValue(null);
    copyToClipboardMock = vi.fn().mockResolvedValue(true);

    vi.doMock('@/api/settings', () => ({
      SettingsAPI: {
        getSystemSettings: getSystemSettingsMock,
        getRuntimeDisplay: getRuntimeDisplayMock,
        getRuntimeBranding: getRuntimeBrandingMock,
        updateRuntimeBranding: updateRuntimeBrandingMock,
        getTelemetryPreview: getTelemetryPreviewMock,
        resetTelemetryInstallID: resetTelemetryInstallIDMock,
        updateSystemSettings: updateSystemSettingsMock,
      },
    }));

    vi.doMock('@/api/updates', () => ({
      UpdatesAPI: {
        getVersion: getVersionMock,
        getUpdatePlan: vi.fn(),
      },
    }));

    vi.doMock('@/stores/notifications', () => ({
      notificationStore: {
        success: vi.fn(),
        error: vi.fn(),
        info: vi.fn(),
      },
    }));

    vi.doMock('@/utils/logger', () => ({
      logger: {
        error: vi.fn(),
        warn: vi.fn(),
        info: vi.fn(),
        debug: vi.fn(),
      },
    }));

    vi.doMock('@/utils/clipboard', () => ({
      copyToClipboard: copyToClipboardMock,
    }));

    vi.doMock('@/utils/apiClient', () => ({
      apiFetch: vi.fn(),
      apiFetchJSON: vi.fn(),
    }));

    vi.doMock('@/stores/updates', () => ({
      updateStore: {
        lastError: vi.fn().mockReturnValue(null),
        checkForUpdates: vi.fn().mockResolvedValue(undefined),
        applyUpdate: vi.fn().mockResolvedValue(true),
        updateInfo: vi.fn().mockReturnValue(null),
        versionInfo: updateStoreVersionInfoMock,
        isDismissed: vi.fn().mockReturnValue(false),
        clearDismissed: vi.fn(),
      },
    }));

    vi.doMock('@/stores/systemSettings', () => ({
      updateDockerUpdateActionsSetting: vi.fn(),
      loadRuntimeBranding: vi.fn().mockResolvedValue(undefined),
    }));

    ({ useSystemSettingsState } = await import('../useSystemSettingsState'));
  });

  afterEach(() => {
    vi.clearAllMocks();
    vi.resetModules();
  });

  const mountHook = () => {
    let dispose = () => {};
    let hookState: ReturnType<UseSystemSettingsStateModule['useSystemSettingsState']>;

    createRoot((d) => {
      dispose = d;
      const [_discoveryEnabled, setDiscoveryEnabled] = createSignal(false);

      hookState = useSystemSettingsState({
        activeTab: () => 'system-updates' as SettingsTab,
        loadSecurityStatus: loadSecurityStatusMock,
        setDiscoveryEnabled,
        applySavedDiscoverySubnet: () => {},
      });
    });

    return { dispose, hookState: hookState! };
  };

  const mountHookWithTab = (tab: SettingsTab) => {
    let dispose = () => {};
    let hookState: ReturnType<UseSystemSettingsStateModule['useSystemSettingsState']>;

    createRoot((d) => {
      dispose = d;
      const [_discoveryEnabled, setDiscoveryEnabled] = createSignal(false);

      hookState = useSystemSettingsState({
        activeTab: () => tab,
        loadSecurityStatus: loadSecurityStatusMock,
        setDiscoveryEnabled,
        applySavedDiscoverySubnet: () => {},
      });
    });

    return { dispose, hookState: hookState! };
  };

  const mountLoadedHookWithTab = async (tab: SettingsTab) => {
    const mounted = mountHookWithTab(tab);
    await mounted.hookState.initializeSystemSettingsState();
    return mounted;
  };

  const offer: UpdateInfo = {
    currentVersion: '6.10.0',
    latestVersion: '6.11.0',
    available: true,
    releaseNotes: '',
    downloadUrl: '/download',
    isPrerelease: false,
    isMajorUpgrade: false,
  };
  const ready: UpdatePlan = { canAutoUpdate: true, requiresRoot: true, rollbackSupport: true };
  const blocked: UpdatePlan = {
    ...ready,
    readiness: { status: 'blocked', summary: 'No space', checks: [] },
  };

  it('shares a pending plan and retries after both failure and success', async () => {
    const { updateStore } = await import('@/stores/updates');
    const { UpdatesAPI } = await import('@/api/updates');
    vi.mocked(updateStore.updateInfo).mockReturnValue(offer);
    const fetchPlan = vi.mocked(UpdatesAPI.getUpdatePlan);
    let reject!: (error: Error) => void;
    fetchPlan
      .mockReturnValueOnce(new Promise((_, fail) => (reject = fail)))
      .mockResolvedValueOnce(ready)
      .mockResolvedValueOnce(blocked);
    const first = mountHook();
    const second = mountHook();
    try {
      const loads = [first, second].map(({ hookState }) =>
        hookState.initializeSystemSettingsState(),
      );
      await vi.waitFor(() => expect(updateStore.updateInfo).toHaveBeenCalledTimes(2));
      reject(new Error('Plan unavailable'));
      await Promise.all(loads);
      expect(fetchPlan).toHaveBeenCalledTimes(1);
      expect(first.hookState.updatePlan()).toBeNull();
      expect(second.hookState.updatePlan()).toBeNull();
      await first.hookState.checkForUpdates();
      expect(first.hookState.updatePlan()).toBe(ready);
      await first.hookState.checkForUpdates();
      expect(first.hookState.updatePlan()).toBe(blocked);
      expect(fetchPlan).toHaveBeenCalledTimes(3);
    } finally {
      first.dispose();
      second.dispose();
    }
  });

  it('keeps the new block when an earlier plan for the same version arrives late', async () => {
    const { updateStore } = await import('@/stores/updates');
    const { UpdatesAPI } = await import('@/api/updates');
    vi.mocked(updateStore.updateInfo).mockReturnValue(offer);
    let finish!: (plan: UpdatePlan) => void;
    const fetchPlan = vi.mocked(UpdatesAPI.getUpdatePlan);
    fetchPlan
      .mockReturnValueOnce(new Promise((resolve) => (finish = resolve)))
      .mockResolvedValueOnce(blocked);
    const { hookState, dispose } = mountHook();
    try {
      const load = hookState.initializeSystemSettingsState();
      await vi.waitFor(() => expect(fetchPlan).toHaveBeenCalledWith(offer.latestVersion));
      vi.mocked(updateStore.updateInfo).mockReturnValue({ ...offer });
      await hookState.checkForUpdates();
      expect(hookState.updatePlan()).toBe(blocked);
      finish(ready);
      await load;
      expect(hookState.updatePlan()).toBe(blocked);
      expect(fetchPlan).toHaveBeenCalledTimes(2);
    } finally {
      dispose();
    }
  });

  it('withdraws approval and instructions as soon as the checked offer changes', async () => {
    const { updateStore } = await import('@/stores/updates');
    const { UpdatesAPI } = await import('@/api/updates');
    vi.mocked(updateStore.updateInfo).mockReturnValue(offer);
    vi.mocked(UpdatesAPI.getUpdatePlan).mockResolvedValueOnce(ready).mockResolvedValueOnce(blocked);
    const { hookState, dispose } = await mountLoadedHookWithTab('system-updates');
    try {
      await hookState.handleInstallUpdate();
      expect(hookState.showUpdateConfirmation()).toBe(true);
      vi.mocked(updateStore.updateInfo).mockReturnValue({ ...offer });
      expect(hookState.updatePlan()).toBeNull();
      expect(hookState.showUpdateConfirmation()).toBe(false);
      await hookState.handleConfirmUpdate();
      await hookState.checkForUpdates();
      expect(hookState.updatePlan()).toBe(blocked);
      await hookState.handleInstallUpdate();
      await hookState.handleConfirmUpdate();
      expect(updateStore.applyUpdate).not.toHaveBeenCalled();

      vi.mocked(UpdatesAPI.getUpdatePlan).mockResolvedValueOnce(ready);
      await hookState.checkForUpdates();
      await hookState.handleInstallUpdate();
      await hookState.handleConfirmUpdate();
      expect(updateStore.applyUpdate).toHaveBeenCalledTimes(1);
      expect(hookState.showUpdateConfirmation()).toBe(false);
    } finally {
      dispose();
    }
  });

  it('does not report latest-version success when a manual refresh fails', async () => {
    const { hookState, dispose } = mountHookWithTab('system-updates');
    const { updateStore } = await import('@/stores/updates');
    const { notificationStore } = await import('@/stores/notifications');
    vi.mocked(updateStore.lastError).mockReturnValue('Refresh unavailable');
    await hookState.checkForUpdates();
    expect(hookState.checkingForUpdates()).toBe(false);
    expect(notificationStore.success).not.toHaveBeenCalledWith(
      'You are running the latest version',
    );
    dispose();
  });

  it('reports preparation as information instead of latest-version success', async () => {
    const { hookState, dispose } = mountHookWithTab('system-updates');
    const { updateStore } = await import('@/stores/updates');
    const { notificationStore } = await import('@/stores/notifications');
    vi.mocked(updateStore.updateInfo).mockReturnValue({
      available: false,
      availability: 'preparing',
      preparingVersion: '6.8.0-rc.2',
    } as import('@/api/updates').UpdateInfo);
    await hookState.checkForUpdates();
    expect(notificationStore.info).toHaveBeenCalledWith('Update is still being prepared');
    expect(notificationStore.success).not.toHaveBeenCalledWith(
      'You are running the latest version',
    );
    dispose();
  });

  it('does not report currency for an unavailable publication check', async () => {
    const { hookState, dispose } = mountHookWithTab('system-updates');
    const { updateStore } = await import('@/stores/updates');
    const { notificationStore } = await import('@/stores/notifications');
    vi.mocked(updateStore.updateInfo).mockReturnValue({
      available: false,
      availability: 'unavailable',
      warning: 'Publication check unavailable',
    } as import('@/api/updates').UpdateInfo);
    await hookState.checkForUpdates();
    expect(notificationStore.error).toHaveBeenCalledWith('Could not confirm update status');
    expect(notificationStore.success).not.toHaveBeenCalledWith(
      'You are running the latest version',
    );
    dispose();
  });

  it('refreshes update availability after saving update preferences', async () => {
    const { hookState, dispose } = await mountLoadedHookWithTab('system-updates');
    const { updateStore } = await import('@/stores/updates');
    vi.mocked(updateStore.checkForUpdates).mockClear();
    await hookState.saveSettings();
    expect(updateSystemSettingsMock).toHaveBeenCalled();
    expect(updateStore.checkForUpdates).toHaveBeenCalledWith(true);
    dispose();
  });

  it('refuses to replace saved settings with defaults when loading them failed', async () => {
    getSystemSettingsMock.mockRejectedValueOnce(new Error('Pulse is not running'));
    const { hookState, dispose } = mountHookWithTab('system-network');
    const { notificationStore } = await import('@/stores/notifications');

    await hookState.initializeSystemSettingsState();
    expect(hookState.hasLoadedSystemSettings()).toBe(false);
    expect(hookState.systemSettingsLoadFailed()).toBe(true);
    hookState.setAllowedOrigins('https://pulse.example.com');
    await hookState.saveSettings();
    expect(updateSystemSettingsMock).not.toHaveBeenCalled();
    expect(notificationStore.error).toHaveBeenCalledWith(
      expect.stringContaining('Nothing was saved'),
    );

    getSystemSettingsMock.mockResolvedValueOnce({
      pvePollingInterval: 60,
      allowEmbedding: true,
      publicURL: 'https://pulse.example.com',
      webhookAllowedPrivateCIDRs: '192.0.2.0/24',
    });
    await hookState.initializeSystemSettingsState();
    expect(hookState.systemSettingsLoadFailed()).toBe(false);
    hookState.setAllowedOrigins('https://pulse.example.com');
    await hookState.saveSettings();
    expect(updateSystemSettingsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        pvePollingInterval: 60,
        allowEmbedding: true,
        publicURL: 'https://pulse.example.com',
        webhookAllowedPrivateCIDRs: '192.0.2.0/24',
        allowedOrigins: 'https://pulse.example.com',
      }),
    );
    dispose();
  });

  it('keeps what a retry loaded when an earlier load answers late', async () => {
    let answerLate = (_: { enabled: boolean; displayName: string; logoDataUrl: string }) => {};
    getSystemSettingsMock.mockRejectedValueOnce(new Error('Pulse is not running'));
    getRuntimeBrandingMock.mockReturnValueOnce(
      new Promise((resolve) => {
        answerLate = resolve;
      }),
    );
    const { hookState, dispose } = mountHookWithTab('system-general');
    const first = hookState.initializeSystemSettingsState();
    await flushAsync();
    getSystemSettingsMock.mockResolvedValueOnce({ reportBranding: { displayName: 'Saved' } });
    await hookState.initializeSystemSettingsState();
    answerLate({ enabled: false, displayName: '', logoDataUrl: '' });
    await first;
    expect(hookState.reportBrandDisplayName()).toBe('Saved');
    dispose();
  });

  it('does not replace branding that did not load for a session limited to branding', async () => {
    const { syncSessionSettingsCapabilities } =
      await import('@/stores/sessionSettingsCapabilities');
    syncSessionSettingsCapabilities(null);
    getRuntimeBrandingMock.mockRejectedValueOnce(new Error('Pulse is not running'));
    const { hookState, dispose } = mountHookWithTab('system-general');
    await hookState.initializeSystemSettingsState();
    await hookState.saveSettings();
    expect(updateRuntimeBrandingMock).not.toHaveBeenCalled();
    await hookState.initializeSystemSettingsState();
    expect(hookState.hasLoadedSystemSettings()).toBe(true);
    dispose();
  });

  it('keeps a branding edit when a retry finds an administrator', async () => {
    const { syncSessionSettingsCapabilities } =
      await import('@/stores/sessionSettingsCapabilities');
    syncSessionSettingsCapabilities(null);
    const { hookState, dispose } = mountHookWithTab('system-general');
    await hookState.initializeSystemSettingsState();
    hookState.setReportBrandDisplayName('Draft');
    hookState.setHasUnsavedChanges(true);

    syncSessionSettingsCapabilities({
      settingsCapabilities: { systemSettingsRead: true } as never,
    });
    expect(hookState.hasLoadedSystemSettings()).toBe(false);
    getSystemSettingsMock.mockResolvedValueOnce({
      pvePollingInterval: 60,
      reportBranding: { displayName: 'Saved' },
    });
    await hookState.initializeSystemSettingsState();
    expect(hookState.pvePollingInterval()).toBe(60);
    expect(hookState.reportBrandDisplayName()).toBe('Draft');
    dispose();
  });

  it('shows clean success toast without port reference when saving from General tab', async () => {
    const { hookState, dispose } = await mountLoadedHookWithTab('system-general');
    const { notificationStore } = await import('@/stores/notifications');

    await hookState.saveSettings();
    await flushAsync();

    expect(notificationStore.success).toHaveBeenCalledWith('Settings saved successfully.');
    dispose();
  });

  it('reports a Network save without asking for a restart', async () => {
    const { hookState, dispose } = await mountLoadedHookWithTab('system-network');
    const { notificationStore } = await import('@/stores/notifications');

    await hookState.saveSettings();
    await flushAsync();

    expect(notificationStore.success).toHaveBeenCalledWith('Settings saved successfully.');
    dispose();
  });

  it('does not reload the page when saving from General tab', async () => {
    const savedLocation = window.location;
    vi.useFakeTimers();
    try {
      const reloadMock = vi.fn();
      Object.defineProperty(window, 'location', {
        value: { ...savedLocation, reload: reloadMock },
        writable: true,
        configurable: true,
      });

      const { hookState, dispose } = await mountLoadedHookWithTab('system-general');

      await hookState.saveSettings();
      await flushAsync();

      vi.advanceTimersByTime(5000);
      expect(reloadMock).not.toHaveBeenCalled();

      dispose();
    } finally {
      Object.defineProperty(window, 'location', {
        value: savedLocation,
        writable: true,
        configurable: true,
      });
      vi.useRealTimers();
    }
  });

  it.each(['pulse.local', 'pulse.local:7655', 'not a url', 'ftp://pulse.local', 'https://'])(
    'refuses to save %s as the Pulse URL and says what is expected',
    async (value) => {
      const { hookState, dispose } = await mountLoadedHookWithTab('system-network');
      const { notificationStore } = await import('@/stores/notifications');
      updateSystemSettingsMock.mockClear();

      hookState.setPublicURL(value);
      await hookState.saveSettings();

      expect(updateSystemSettingsMock).not.toHaveBeenCalled();
      expect(notificationStore.error).toHaveBeenCalledWith(
        expect.stringContaining('starting with http:// or https://'),
      );
      dispose();
    },
  );

  it('saves a complete Pulse URL without surrounding spaces', async () => {
    const { hookState, dispose } = await mountLoadedHookWithTab('system-network');
    hookState.setPublicURL(' http://192.0.2.10:7655/pulse ');
    await hookState.saveSettings();
    expect(updateSystemSettingsMock).toHaveBeenLastCalledWith(
      expect.objectContaining({ publicURL: 'http://192.0.2.10:7655/pulse' }),
    );
    dispose();
  });

  it('keeps the page, and edits made after saving, on the Network tab', async () => {
    const savedLocation = window.location;
    vi.useFakeTimers();
    try {
      const reloadMock = vi.fn();
      Object.defineProperty(window, 'location', {
        value: { ...savedLocation, reload: reloadMock },
        writable: true,
        configurable: true,
      });

      const { hookState, dispose } = await mountLoadedHookWithTab('system-network');

      await hookState.saveSettings();
      await flushAsync();

      hookState.setPublicURL('https://typed-after-save.example.com');
      vi.advanceTimersByTime(5000);
      expect(reloadMock).not.toHaveBeenCalled();
      expect(hookState.publicURL()).toBe('https://typed-after-save.example.com');
      expect(loadSecurityStatusMock).toHaveBeenCalled();

      dispose();
    } finally {
      Object.defineProperty(window, 'location', {
        value: savedLocation,
        writable: true,
        configurable: true,
      });
      vi.useRealTimers();
    }
  });

  it('normalizes persisted RC auto-updates off during initialization', async () => {
    getSystemSettingsMock.mockResolvedValue({
      updateChannel: 'rc',
      autoUpdateEnabled: true,
    });

    const { hookState, dispose } = mountHook();

    await hookState.initializeSystemSettingsState();
    await flushAsync();

    expect(hookState.updateChannel()).toBe('rc');
    expect(hookState.autoUpdateEnabled()).toBe(false);
    dispose();
  });

  it('reuses version info from the shared update store during initialization', async () => {
    updateStoreVersionInfoMock.mockReturnValue({
      version: '1.0.1',
      build: 'retry',
      runtime: 'go1.22',
      channel: 'stable',
      isDocker: false,
      isSourceBuild: false,
      isDevelopment: false,
      deploymentType: 'systemd',
    });

    const { hookState, dispose } = mountHook();

    await hookState.initializeSystemSettingsState();
    await flushAsync();

    expect(hookState.versionInfo()?.version).toBe('1.0.1');
    expect(getVersionMock).not.toHaveBeenCalled();
    dispose();
  });

  it('forces autoUpdateEnabled off when saving RC channel settings without explicit preview consent', async () => {
    const { hookState, dispose } = mountHook();
    await hookState.initializeSystemSettingsState();

    hookState.setUpdateChannel('rc');
    hookState.setAutoUpdateEnabled(true);

    await hookState.saveSettings();
    await flushAsync();

    expect(updateSystemSettingsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        updateChannel: 'rc',
        autoUpdateEnabled: false,
        autoUpdatePreviewConsent: false,
      }),
    );
    dispose();
  });

  it('persists autoUpdateEnabled and autoUpdatePreviewConsent when explicitly opted in on RC channel', async () => {
    const { hookState, dispose } = mountHook();
    await hookState.initializeSystemSettingsState();

    hookState.setUpdateChannel('rc');
    hookState.setAutoUpdateEnabled(true);
    hookState.setAutoUpdatePreviewConsent(true);

    await hookState.saveSettings();
    await flushAsync();

    expect(updateSystemSettingsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        updateChannel: 'rc',
        autoUpdateEnabled: true,
        autoUpdatePreviewConsent: true,
      }),
    );
    dispose();
  });

  it('restores explicit RC preview auto-update consent during initialization', async () => {
    getSystemSettingsMock.mockResolvedValue({
      updateChannel: 'rc',
      autoUpdateEnabled: true,
      autoUpdatePreviewConsent: true,
      autoUpdateCapability: { supported: true, previewSupported: true },
    });

    const { hookState, dispose } = mountHook();

    await hookState.initializeSystemSettingsState();
    await flushAsync();

    expect(hookState.updateChannel()).toBe('rc');
    expect(hookState.autoUpdateEnabled()).toBe(true);
    expect(hookState.autoUpdatePreviewConsent()).toBe(true);
    expect(hookState.autoUpdateCapability()).toEqual({ supported: true, previewSupported: true });
    dispose();
  });

  it('keeps dormant Pulse Pro autoUpdateEnabled off until explicit Pro consent is granted', async () => {
    getSystemSettingsMock.mockResolvedValue({
      updateChannel: 'stable',
      autoUpdateEnabled: true,
      autoUpdateProConsent: false,
      autoUpdateCapability: { supported: true, previewSupported: true, mechanism: 'in_app' },
    });

    const { hookState, dispose } = mountHook();
    await hookState.initializeSystemSettingsState();
    await flushAsync();

    expect(hookState.autoUpdateEnabled()).toBe(false);
    expect(hookState.autoUpdateProConsent()).toBe(false);

    hookState.setAutoUpdateEnabled(true);
    hookState.setAutoUpdateProConsent(true);
    await hookState.saveSettings();
    await flushAsync();

    expect(updateSystemSettingsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        updateChannel: 'stable',
        autoUpdateEnabled: true,
        autoUpdateProConsent: true,
      }),
    );
    dispose();
  });

  it('omits auto-update fields when saving unrelated settings under PULSE_DISABLE_AUTO_UPDATE', async () => {
    getSystemSettingsMock.mockResolvedValue({
      updateChannel: 'stable',
      autoUpdateEnabled: false,
      envOverrides: { autoUpdateEnabled: true },
      autoUpdateCapability: { supported: false, previewSupported: false, reason: 'env_disabled' },
    });

    const { hookState, dispose } = mountHook();
    await hookState.initializeSystemSettingsState();
    await flushAsync();

    expect(hookState.autoUpdateEnvLocked()).toBe(true);
    await hookState.saveSettings();
    await flushAsync();

    const payload = updateSystemSettingsMock.mock.calls.at(-1)?.[0] as Record<string, unknown>;
    expect(payload).not.toHaveProperty('autoUpdateEnabled');
    expect(payload).not.toHaveProperty('autoUpdateProConsent');
    dispose();
  });

  it.each([true, false])(
    'loads the full telemetry preview on demand (reporting available: %s)',
    async (reportingAvailable) => {
      const payload = buildTelemetryPreviewPayload({
        reporting_telemetry_available: reportingAvailable,
        reporting_observation_days: reportingAvailable ? 14 : 0,
        reporting_generated_resources_30d: reportingAvailable ? 3 : 0,
      });
      getTelemetryPreviewMock.mockResolvedValue({ enabled: true, payload });

      const { hookState, dispose } = mountHookWithTab('system-general');

      await hookState.handleLoadTelemetryPreview();
      await flushAsync();

      expect(getTelemetryPreviewMock).toHaveBeenCalledOnce();
      expect(hookState.telemetryPreviewPayload()).toContain('"install_id": "preview-install-id"');
      expect(hookState.telemetryPreviewPayload()).toContain(
        '"pulse_intelligence_patrol_control_completed_operations_loop_30d": false',
      );
      expect(JSON.parse(hookState.telemetryPreviewPayload())).toEqual(payload);
      expect(hookState.telemetryPreviewEnabled()).toBe(true);
      dispose();
    },
  );

  it('copies the loaded telemetry preview payload', async () => {
    getTelemetryPreviewMock.mockResolvedValue({
      enabled: false,
      payload: buildTelemetryPreviewPayload(),
    });

    const { hookState, dispose } = mountHookWithTab('system-general');
    const { notificationStore } = await import('@/stores/notifications');

    await hookState.handleLoadTelemetryPreview();
    await hookState.handleCopyTelemetryPreview();
    await flushAsync();

    expect(copyToClipboardMock).toHaveBeenCalledWith(
      expect.stringContaining('"pulse_intelligence_resolved_operations_loop_30d": false'),
    );
    expect(copyToClipboardMock).toHaveBeenCalledWith(hookState.telemetryPreviewPayload());
    expect(JSON.parse(hookState.telemetryPreviewPayload()).reporting_telemetry_available).toBe(
      false,
    );
    expect(notificationStore.success).toHaveBeenCalledWith(
      'Telemetry payload copied to clipboard',
      2000,
    );
    dispose();
  });

  it('resets the telemetry install ID after confirmation', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true);
    resetTelemetryInstallIDMock.mockResolvedValue({
      enabled: true,
      payload: buildTelemetryPreviewPayload({
        install_id: 'rotated-install-id',
        platform: 'binary',
        pve_nodes: 0,
        vms: 0,
        containers: 0,
        agent_hosts: 0,
        storage_pools: 0,
        physical_disks: 0,
        availability_targets: 0,
      }),
    });

    const { hookState, dispose } = mountHookWithTab('system-general');
    const { notificationStore } = await import('@/stores/notifications');

    await hookState.handleResetTelemetryInstallID();
    await flushAsync();

    expect(confirmSpy).toHaveBeenCalled();
    expect(resetTelemetryInstallIDMock).toHaveBeenCalledOnce();
    expect(hookState.telemetryPreviewPayload()).toContain('"install_id": "rotated-install-id"');
    expect(notificationStore.success).toHaveBeenCalledWith('Telemetry install ID reset', 3000);

    confirmSpy.mockRestore();
    dispose();
  });

  it('loads and saves client branding via /api/runtime/branding for org-scoped sessions', async () => {
    const { syncSessionSettingsCapabilities } =
      await import('@/stores/sessionSettingsCapabilities');
    syncSessionSettingsCapabilities({
      requiresAuth: true,
      settingsCapabilities: {
        infrastructureRead: true,
        availabilityRead: true,
        diagnosticsRead: false,
        systemLogsRead: false,
        pulseIntelligenceRead: true,
        reportingRead: true,
        systemSettingsRead: false,
        patrolRun: false,
        discoveryRead: false,
        actionApprove: false,
        apiAccessRead: false,
        apiAccessWrite: false,
        authenticationRead: false,
        authenticationWrite: false,
        singleSignOnRead: false,
        singleSignOnWrite: false,
        roles: false,
        users: false,
        auditLog: false,
        auditWebhooksRead: false,
        auditWebhooksWrite: false,
        relayRead: false,
        relayWrite: false,
        billingAdmin: false,
      },
    });

    getRuntimeBrandingMock.mockResolvedValue({
      enabled: true,
      displayName: 'Northstar IT',
      logoDataUrl: 'data:image/png;base64,iVBORw0KGgo=',
    });

    const { hookState, dispose } = mountHookWithTab('system-general');
    const { loadRuntimeBranding } = await import('@/stores/systemSettings');

    await hookState.initializeSystemSettingsState();
    await flushAsync();

    expect(getSystemSettingsMock).not.toHaveBeenCalled();
    expect(getRuntimeDisplayMock).toHaveBeenCalledOnce();
    expect(getRuntimeBrandingMock).toHaveBeenCalledOnce();
    expect(hookState.reportBrandDisplayName()).toBe('Northstar IT');
    expect(hookState.reportBrandLogoBase64()).toBe('data:image/png;base64,iVBORw0KGgo=');
    expect(hookState.reportBrandLogoFormat()).toBe('png');

    hookState.setReportBrandDisplayName('  Northstar Managed Cloud  ');
    await hookState.saveSettings();
    await flushAsync();

    expect(updateSystemSettingsMock).not.toHaveBeenCalled();
    expect(updateRuntimeBrandingMock).toHaveBeenCalledWith({
      displayName: 'Northstar Managed Cloud',
      logoBase64: 'data:image/png;base64,iVBORw0KGgo=',
      logoFormat: 'png',
    });
    expect(loadRuntimeBranding).toHaveBeenCalledOnce();

    dispose();
  });
});
