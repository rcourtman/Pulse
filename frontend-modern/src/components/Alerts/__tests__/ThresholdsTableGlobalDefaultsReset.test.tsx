import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import { ThresholdsTableAgentsResourcesSection } from '@/components/Alerts/ThresholdsTableAgentsResourcesSection';
import { ThresholdsTableDockerContainersSection } from '@/components/Alerts/ThresholdsTableDockerContainersSection';
import { ThresholdsTableKubernetesTab } from '@/components/Alerts/ThresholdsTableKubernetesTab';
import { ThresholdsTableProxmoxBackupsSection } from '@/components/Alerts/ThresholdsTableProxmoxBackupsSection';
import { ThresholdsTableProxmoxSnapshotsSection } from '@/components/Alerts/ThresholdsTableProxmoxSnapshotsSection';
import { ThresholdsTableTrueNASTab } from '@/components/Alerts/ThresholdsTableTrueNASTab';
import { ThresholdsTableVMwareTab } from '@/components/Alerts/ThresholdsTableVMwareTab';
import { useThresholdsRecoveryDefaultsState } from '@/features/alerts/thresholds/hooks/useThresholdsRecoveryDefaultsState';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import type { ThresholdsTableProps } from '@/features/alerts/thresholds/types';
import type { BackupAlertConfig, SnapshotAlertConfig } from '@/types/alerts';
import {
  FACTORY_AGENT_DEFAULTS,
  FACTORY_BACKUP_DEFAULTS,
  FACTORY_DISK_TEMP_BY_TYPE,
  FACTORY_DOCKER_DEFAULTS,
  FACTORY_KUBERNETES_DEFAULTS,
  FACTORY_SNAPSHOT_DEFAULTS,
  FACTORY_TRUENAS_DEFAULTS,
  FACTORY_TRUENAS_DISK_DEFAULTS,
  FACTORY_VMWARE_DEFAULTS,
} from '@/utils/alertThresholdDefaults';
import {
  ALERT_THRESHOLDS_BACKUP_ORPHANED_PRESENTATION,
  ALERT_THRESHOLDS_SECTION_TITLES,
} from '@/utils/alertThresholdsPresentation';

const sharedTableActions = {
  editingId: () => null,
  editingThresholds: () => ({}),
  setEditingThresholds: vi.fn(),
  editingNote: () => '',
  setEditingNote: vi.fn(),
  startEditing: vi.fn(),
  saveEdit: vi.fn(),
  cancelEdit: vi.fn(),
  removeOverride: vi.fn(),
  toggleDisabled: vi.fn(),
  toggleNodeConnectivity: vi.fn(),
  handleBulkEdit: vi.fn(),
  hasActiveAlert: () => false,
  updateMetricDelay: vi.fn(),
  setOfflineState: vi.fn(),
  hasSection: () => true,
  isCollapsed: () => false,
  toggleSection: vi.fn(),
  registerSection: () => () => undefined,
  hasActiveFilters: () => false,
  clearFilters: vi.fn(),
  sectionTitles: ALERT_THRESHOLDS_SECTION_TITLES,
};

const makeResource = (id: string, name: string, type: string) => ({
  id,
  name,
  type,
  status: 'online',
  hasOverride: false,
  disabled: false,
  disableConnectivity: false,
  thresholds: {},
  defaults: {},
});

const emptyTimeThresholds = () => ({
  guest: 5,
  node: 5,
  storage: 5,
  pbs: 5,
  agent: 5,
  'k8s-cluster': 5,
  'k8s-node': 5,
  'k8s-deployment': 5,
  'k8s-namespace': 5,
  pod: 5,
  'truenas-system': 5,
  'truenas-pool': 5,
  'truenas-dataset': 5,
  'truenas-disk': 5,
  'vmware-host': 5,
  'vmware-vm': 5,
  'vmware-datastore': 5,
  'vmware-network': 5,
});

afterEach(cleanup);

describe('Global default Custom badge and factory reset isolation across threshold sections', () => {
  it('resets Proxmox Backups numeric defaults without disabling backup alerts or clearing orphaned backup settings', () => {
    const [backupDefaults, setBackupDefaults] = createSignal<BackupAlertConfig>({
      enabled: true,
      freshHours: 12,
      staleHours: 48,
      warningDays: 5,
      criticalDays: 10,
      alertOrphaned: false,
      ignoreVMIDs: ['101', '202'],
    });
    const setHasUnsavedChanges = vi.fn();

    const recovery = useThresholdsRecoveryDefaultsState({
      backupDefaults,
      setBackupDefaults,
      backupFactoryDefaults: FACTORY_BACKUP_DEFAULTS,
      snapshotDefaults: () => FACTORY_SNAPSHOT_DEFAULTS,
      setSnapshotDefaults: vi.fn(),
      snapshotFactoryDefaults: FACTORY_SNAPSHOT_DEFAULTS,
    } as unknown as ThresholdsTableProps);

    render(() => (
      <ThresholdsTableProxmoxBackupsSection
        state={
          {
            ...sharedTableActions,
            backupDefaultsRecord: recovery.backupDefaultsRecord,
            backupFactoryDefaultsRecord: recovery.backupFactoryDefaultsRecord,
            backupFactoryConfig: recovery.backupFactoryConfig,
            backupOrphanedPresentation: ALERT_THRESHOLDS_BACKUP_ORPHANED_PRESENTATION,
            BACKUP_THRESHOLDS_EMPTY_STATE: 'No backup settings',
            updateBackupDefaults: (
              updater: BackupAlertConfig | ((prev: BackupAlertConfig) => BackupAlertConfig),
            ) => {
              setBackupDefaults((prev) =>
                typeof updater === 'function' ? updater(prev) : { ...prev, ...updater },
              );
              setHasUnsavedChanges(true);
            },
          } as unknown as ThresholdsTableSectionProps['state']
        }
        tableProps={
          {
            backupDefaults,
            setBackupDefaults,
            backupFactoryDefaults: FACTORY_BACKUP_DEFAULTS,
            setHasUnsavedChanges,
            activeAlerts: {},
          } as unknown as ThresholdsTableSectionProps['tableProps']
        }
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Reset to factory defaults' }));

    expect(backupDefaults()).toEqual({
      enabled: true,
      freshHours: 24,
      staleHours: 72,
      warningDays: 7,
      criticalDays: 14,
      alertOrphaned: false,
      ignoreVMIDs: ['101', '202'],
    });
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
  });

  it('resets Proxmox Snapshots numeric defaults without turning off snapshot alerts', () => {
    const [snapshotDefaults, setSnapshotDefaults] = createSignal<SnapshotAlertConfig>({
      enabled: true,
      warningDays: 14,
      criticalDays: 21,
      warningSizeGiB: 10,
      criticalSizeGiB: 25,
    });
    const setHasUnsavedChanges = vi.fn();

    const recovery = useThresholdsRecoveryDefaultsState({
      backupDefaults: () => FACTORY_BACKUP_DEFAULTS,
      setBackupDefaults: vi.fn(),
      backupFactoryDefaults: FACTORY_BACKUP_DEFAULTS,
      snapshotDefaults,
      setSnapshotDefaults,
      snapshotFactoryDefaults: FACTORY_SNAPSHOT_DEFAULTS,
    } as unknown as ThresholdsTableProps);

    render(() => (
      <ThresholdsTableProxmoxSnapshotsSection
        state={
          {
            ...sharedTableActions,
            snapshotDefaultsRecord: recovery.snapshotDefaultsRecord,
            snapshotFactoryDefaultsRecord: recovery.snapshotFactoryDefaultsRecord,
            snapshotFactoryConfig: recovery.snapshotFactoryConfig,
            SNAPSHOT_THRESHOLDS_EMPTY_STATE: 'No snapshot settings',
            updateSnapshotDefaults: (
              updater: SnapshotAlertConfig | ((prev: SnapshotAlertConfig) => SnapshotAlertConfig),
            ) => {
              setSnapshotDefaults((prev) =>
                typeof updater === 'function' ? updater(prev) : { ...prev, ...updater },
              );
              setHasUnsavedChanges(true);
            },
          } as unknown as ThresholdsTableSectionProps['state']
        }
        tableProps={
          {
            snapshotDefaults,
            setSnapshotDefaults,
            snapshotFactoryDefaults: FACTORY_SNAPSHOT_DEFAULTS,
            setHasUnsavedChanges,
            activeAlerts: {},
          } as unknown as ThresholdsTableSectionProps['tableProps']
        }
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Reset to factory defaults' }));

    expect(snapshotDefaults()).toEqual({
      enabled: true,
      warningDays: 30,
      criticalDays: 45,
      warningSizeGiB: 0,
      criticalSizeGiB: 0,
    });
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
  });

  it('resets Docker container defaults without wiping Swarm service gaps, update alert delay, or offline policy', () => {
    const [dockerDefaults, setDockerDefaults] = createSignal({
      ...FACTORY_DOCKER_DEFAULTS,
      cpu: 92,
      serviceWarnGapPercent: 25,
      serviceCriticalGapPercent: 60,
      updateAlertDelayHours: -1,
    });
    const [dockerDisableConnectivity, setDockerDisableConnectivity] = createSignal(true);
    const [dockerPoweredOffSeverity, setDockerPoweredOffSeverity] = createSignal<
      'warning' | 'critical'
    >('critical');
    const setHasUnsavedChanges = vi.fn();
    const container = makeResource('docker-host-1:ctr-1', 'api-gateway', 'dockerContainer');

    render(() => (
      <ThresholdsTableDockerContainersSection
        state={
          {
            ...sharedTableActions,
            dockerContainersFlat: () => [container],
            dockerContainersGroupedByHost: () => ({ 'docker-prod-01': [container] }),
            dockerHostGroupMeta: () => ({}),
            CONTAINERS_FILTER_EMPTY_STATE: 'No containers',
          } as unknown as ThresholdsTableSectionProps['state']
        }
        tableProps={
          {
            get dockerDefaults() {
              return dockerDefaults();
            },
            setDockerDefaults,
            factoryDockerDefaults: FACTORY_DOCKER_DEFAULTS,
            dockerDisableConnectivity,
            setDockerDisableConnectivity,
            dockerPoweredOffSeverity,
            setDockerPoweredOffSeverity,
            disableAllDockerContainers: () => false,
            setDisableAllDockerContainers: vi.fn(),
            timeThresholds: emptyTimeThresholds,
            metricTimeThresholds: () => ({}),
            setHasUnsavedChanges,
            activeAlerts: {},
          } as unknown as ThresholdsTableSectionProps['tableProps']
        }
      />
    ));

    fireEvent.click(screen.getByRole('button', { name: 'Reset to factory defaults' }));

    expect(dockerDefaults()).toEqual({
      ...FACTORY_DOCKER_DEFAULTS,
      serviceWarnGapPercent: 25,
      serviceCriticalGapPercent: 60,
      updateAlertDelayHours: -1,
    });
    expect(dockerDisableConnectivity()).toBe(true);
    expect(dockerPoweredOffSeverity()).toBe('critical');
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
  });

  it('ignores SMART rule edits in Machines Custom badge, preserves SMART and diskTempByType on reset, and skips no-op diskTempByType clamps', () => {
    const [agentDefaults, setAgentDefaults] = createSignal<Record<string, number | undefined>>({
      ...FACTORY_AGENT_DEFAULTS,
      smartLifeWarning: 25,
      smartReallocated: 5,
    });
    const [diskTempByType, setDiskTempByType] = createSignal<Record<string, number>>({
      ...FACTORY_DISK_TEMP_BY_TYPE,
      nvme: 100,
    });
    const setHasUnsavedChanges = vi.fn();
    const agent = makeResource('agent-1', 'workstation-01', 'agent');

    render(() => (
      <ThresholdsTableAgentsResourcesSection
        state={
          {
            ...sharedTableActions,
            agentsWithOverrides: () => [agent],
            AGENT_THRESHOLDS_FILTER_EMPTY_STATE: 'No machines',
          } as unknown as ThresholdsTableSectionProps['state']
        }
        tableProps={
          {
            get agentDefaults() {
              return agentDefaults();
            },
            setAgentDefaults,
            factoryAgentDefaults: FACTORY_AGENT_DEFAULTS,
            get diskTempByType() {
              return diskTempByType();
            },
            setDiskTempByType,
            disableAllAgents: () => false,
            setDisableAllAgents: vi.fn(),
            disableAllAgentsOffline: () => false,
            setDisableAllAgentsOffline: vi.fn(),
            timeThresholds: emptyTimeThresholds,
            metricTimeThresholds: () => ({}),
            setHasUnsavedChanges,
            activeAlerts: {},
          } as unknown as ThresholdsTableSectionProps['tableProps']
        }
      />
    ));

    // Only SMART defaults differ: Machines table must not show Custom or Reset.
    expect(screen.queryByText('Custom')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Reset to factory defaults' })).toBeNull();

    // No-op clamp (nvme is already 100, typing 105 clamps to 100) must not dirty unsaved state.
    const nvmeInput = screen.getByLabelText('NVMe °C') as HTMLInputElement;
    fireEvent.input(nvmeInput, { target: { value: '105' } });
    expect(setHasUnsavedChanges).not.toHaveBeenCalled();

    // Customize a host metric (CPU %): Custom + Reset appear, and Reset preserves SMART + diskTempByType.
    setAgentDefaults((prev) => ({ ...prev, cpu: 93 }));
    expect(screen.getByText('Custom')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Reset to factory defaults' }));

    expect(agentDefaults()).toEqual({
      ...FACTORY_AGENT_DEFAULTS,
      smartLifeWarning: 25,
      smartReallocated: 5,
    });
    expect(diskTempByType().nvme).toBe(100);
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
  });

  it('isolates TrueNAS Systems, Pools/Datasets, and Disks Custom badges and resets', () => {
    const [trueNASDefaults, setTrueNASDefaults] = createSignal<Record<string, number | undefined>>({
      ...FACTORY_TRUENAS_DEFAULTS,
      usage: 92,
    });
    const [trueNASDiskDefaults, setTrueNASDiskDefaults] = createSignal<
      Record<string, number | undefined>
    >({ temperature: 62 });
    const setHasUnsavedChanges = vi.fn();
    const system = makeResource('tn-sys-1', 'nas-01', 'truenasSystem');
    const pool = makeResource('tn-pool-1', 'tank', 'truenasPool');
    const dataset = makeResource('tn-ds-1', 'tank/media', 'truenasDataset');
    const disk = makeResource('tn-disk-1', 'nvme0n1', 'truenasDisk');

    render(() => (
      <ThresholdsTableTrueNASTab
        state={
          {
            ...sharedTableActions,
            trueNASSystemsWithOverrides: () => [system],
            trueNASPoolsWithOverrides: () => [pool],
            trueNASDatasetsWithOverrides: () => [dataset],
            trueNASDisksWithOverrides: () => [disk],
          } as unknown as ThresholdsTableSectionProps['state']
        }
        tableProps={
          {
            get trueNASDefaults() {
              return trueNASDefaults();
            },
            setTrueNASDefaults,
            factoryTrueNASDefaults: FACTORY_TRUENAS_DEFAULTS,
            get trueNASDiskDefaults() {
              return trueNASDiskDefaults();
            },
            setTrueNASDiskDefaults,
            factoryTrueNASDiskDefaults: FACTORY_TRUENAS_DISK_DEFAULTS,
            agentDefaults: FACTORY_AGENT_DEFAULTS,
            diskTempByType: FACTORY_DISK_TEMP_BY_TYPE,
            disableAllTrueNAS: () => false,
            setDisableAllTrueNAS: vi.fn(),
            timeThresholds: emptyTimeThresholds,
            metricTimeThresholds: () => ({}),
            setHasUnsavedChanges,
            activeAlerts: {},
          } as unknown as ThresholdsTableSectionProps['tableProps']
        }
      />
    ));

    const systemsSection = screen.getByTestId('section-trueNASSystems');
    const poolsSection = screen.getByTestId('section-trueNASPools');
    const disksSection = screen.getByTestId('section-trueNASDisks');

    // Only Pools/Datasets usage differs: Systems must not show Custom or Reset.
    expect(within(systemsSection).queryByText('Custom')).not.toBeInTheDocument();
    expect(
      within(systemsSection).queryByRole('button', { name: 'Reset to factory defaults' }),
    ).toBeNull();
    expect(within(poolsSection).getByText('Custom')).toBeInTheDocument();

    // Customize Systems CPU too, then reset Pools: Systems CPU stays 91 while usage returns to 85.
    setTrueNASDefaults((prev) => ({ ...prev, cpu: 91 }));
    fireEvent.click(
      within(poolsSection).getByRole('button', { name: 'Reset to factory defaults' }),
    );
    expect(trueNASDefaults().usage).toBe(85);
    expect(trueNASDefaults().cpu).toBe(91);

    // Reset Systems: CPU returns to 80 while Pools usage (set back to 94) stays 94.
    setTrueNASDefaults((prev) => ({ ...prev, usage: 94 }));
    fireEvent.click(
      within(systemsSection).getByRole('button', { name: 'Reset to factory defaults' }),
    );
    expect(trueNASDefaults().cpu).toBe(80);
    expect(trueNASDefaults().usage).toBe(94);

    // Reset Disks: returns temperature to undefined ("By type").
    fireEvent.click(
      within(disksSection).getByRole('button', { name: 'Reset to factory defaults' }),
    );
    expect(trueNASDiskDefaults().temperature).toBeUndefined();
  });

  it('isolates vSphere Hosts, Virtual Machines, and Datastores Custom badges and resets', () => {
    const [vmwareDefaults, setVMwareDefaults] = createSignal<Record<string, number | undefined>>({
      ...FACTORY_VMWARE_DEFAULTS,
      cpu: 93,
      disk: 96,
      usage: 91,
    });
    const setHasUnsavedChanges = vi.fn();
    const host = makeResource('vmw-host-1', 'esxi-01', 'vmwareHost');
    const vm = makeResource('vmw-vm-1', 'app-vm-01', 'vmwareVm');
    const datastore = makeResource('vmw-ds-1', 'ds-nvme-01', 'vmwareDatastore');

    render(() => (
      <ThresholdsTableVMwareTab
        state={
          {
            ...sharedTableActions,
            vmwareHostsWithOverrides: () => [host],
            vmwareVMsWithOverrides: () => [vm],
            vmwareDatastoresWithOverrides: () => [datastore],
            vmwareNetworksWithOverrides: () => [],
          } as unknown as ThresholdsTableSectionProps['state']
        }
        tableProps={
          {
            get vmwareDefaults() {
              return vmwareDefaults();
            },
            setVMwareDefaults,
            factoryVMwareDefaults: FACTORY_VMWARE_DEFAULTS,
            disableAllVMware: () => false,
            setDisableAllVMware: vi.fn(),
            timeThresholds: emptyTimeThresholds,
            metricTimeThresholds: () => ({}),
            setHasUnsavedChanges,
            activeAlerts: {},
          } as unknown as ThresholdsTableSectionProps['tableProps']
        }
      />
    ));

    const hostsSection = screen.getByTestId('section-vmwareHosts');
    const datastoresSection = screen.getByTestId('section-vmwareDatastores');

    // Reset Datastores: only usage resets; Host/VM cpu and VM disk stay intact.
    fireEvent.click(
      within(datastoresSection).getByRole('button', { name: 'Reset to factory defaults' }),
    );
    expect(vmwareDefaults().usage).toBe(85);
    expect(vmwareDefaults().cpu).toBe(93);
    expect(vmwareDefaults().disk).toBe(96);

    // Reset Hosts: cpu resets, while VM-only disk (96) stays intact and Hosts no longer shows Custom.
    fireEvent.click(
      within(hostsSection).getByRole('button', { name: 'Reset to factory defaults' }),
    );
    expect(vmwareDefaults().cpu).toBe(80);
    expect(vmwareDefaults().disk).toBe(96);
    expect(within(hostsSection).queryByText('Custom')).not.toBeInTheDocument();
  });

  it('isolates Kubernetes Nodes Custom badge and reset from I/O defaults', () => {
    const [kubernetesDefaults, setKubernetesDefaults] = createSignal<
      Record<string, number | undefined>
    >({
      ...FACTORY_KUBERNETES_DEFAULTS,
      diskRead: 250,
    });
    const setHasUnsavedChanges = vi.fn();
    const node = makeResource('k8s-node-1', 'worker-01', 'kubernetesNode');

    render(() => (
      <ThresholdsTableKubernetesTab
        state={
          {
            ...sharedTableActions,
            kubernetesClustersWithOverrides: () => [],
            kubernetesNodesWithOverrides: () => [node],
            kubernetesNamespacesWithOverrides: () => [],
            kubernetesDeploymentsWithOverrides: () => [],
            kubernetesPodsWithOverrides: () => [],
          } as unknown as ThresholdsTableSectionProps['state']
        }
        tableProps={
          {
            get kubernetesDefaults() {
              return kubernetesDefaults();
            },
            setKubernetesDefaults,
            factoryKubernetesDefaults: FACTORY_KUBERNETES_DEFAULTS,
            disableAllKubernetes: () => false,
            setDisableAllKubernetes: vi.fn(),
            timeThresholds: emptyTimeThresholds,
            metricTimeThresholds: () => ({}),
            setHasUnsavedChanges,
            activeAlerts: {},
          } as unknown as ThresholdsTableSectionProps['tableProps']
        }
      />
    ));

    const nodesSection = screen.getByTestId('section-kubernetesNodes');
    expect(within(nodesSection).queryByText('Custom')).not.toBeInTheDocument();

    setKubernetesDefaults((prev) => ({ ...prev, cpu: 94 }));
    fireEvent.click(
      within(nodesSection).getByRole('button', { name: 'Reset to factory defaults' }),
    );
    expect(kubernetesDefaults().cpu).toBe(80);
    expect(kubernetesDefaults().diskRead).toBe(250);
  });
});
