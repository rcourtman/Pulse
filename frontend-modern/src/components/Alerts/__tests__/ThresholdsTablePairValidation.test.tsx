import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import { ThresholdsTableDockerContainersSection } from '@/components/Alerts/ThresholdsTableDockerContainersSection';
import { ThresholdsTableProxmoxBackupsSection } from '@/components/Alerts/ThresholdsTableProxmoxBackupsSection';
import { ThresholdsTableProxmoxPMGSection } from '@/components/Alerts/ThresholdsTableProxmoxPMGSection';
import { ThresholdsTableProxmoxSnapshotsSection } from '@/components/Alerts/ThresholdsTableProxmoxSnapshotsSection';
import { useThresholdsRecoveryDefaultsState } from '@/features/alerts/thresholds/hooks/useThresholdsRecoveryDefaultsState';
import { PMG_THRESHOLD_COLUMNS } from '@/features/alerts/thresholds/constants';
import type { ThresholdsTableSectionProps } from '@/features/alerts/thresholds/thresholdsTableSectionProps';
import type { ThresholdsTableProps } from '@/features/alerts/thresholds/types';
import type { BackupAlertConfig, PMGThresholdDefaults, SnapshotAlertConfig } from '@/types/alerts';
import { FACTORY_DOCKER_DEFAULTS } from '@/utils/alertThresholdDefaults';
import {
  ALERT_THRESHOLDS_BACKUP_ORPHANED_PRESENTATION,
  ALERT_THRESHOLDS_SECTION_TITLES,
} from '@/utils/alertThresholdsPresentation';
import { ALERT_THRESHOLDS_DIMMED_CLASS } from '@/utils/alertResourceTablePresentation';

/** Simulates select-all + typing each character into a numeric input. */
function typeCharacterByCharacter(input: HTMLInputElement, digits: string) {
  input.value = '';
  fireEvent.input(input, { target: { value: '' } });
  let current = '';
  for (const ch of digits) {
    current += ch;
    input.value = current;
    fireEvent.input(input, { target: { value: current } });
  }
}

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

afterEach(cleanup);

describe('Threshold pair character-by-character editing and inline quick fixes', () => {
  it('keeps Docker container Memory Warn % untouched while typing Memory Critical % character by character, and shows inline quick fix when inverted', () => {
    const [dockerDefaults, setDockerDefaults] = createSignal({
      ...FACTORY_DOCKER_DEFAULTS,
      memoryWarnPct: 90,
      memoryCriticalPct: 95,
    });
    const setHasUnsavedChanges = vi.fn();

    const mockContainer = {
      id: 'docker-host-01:ctr-01',
      name: 'api-gateway',
      type: 'dockerContainer',
      resourceType: 'app-container',
      host: 'docker-prod-01',
      status: 'running',
      hasOverride: false,
      disabled: false,
      disableConnectivity: false,
      thresholds: {},
      defaults: {},
    };

    render(() => (
      <ThresholdsTableDockerContainersSection
        state={
          {
            ...sharedTableActions,
            dockerContainersFlat: () => [mockContainer],
            dockerContainersGroupedByHost: () => ({ 'docker-prod-01': [mockContainer] }),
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
            setHasUnsavedChanges,
            activeAlerts: {},
            disableAllDockerContainers: () => false,
            setDisableAllDockerContainers: vi.fn(),
            dockerDisableConnectivity: () => false,
            setDockerDisableConnectivity: vi.fn(),
            dockerPoweredOffSeverity: () => 'warning',
            setDockerPoweredOffSeverity: vi.fn(),
            timeThresholds: () => ({ guest: 5 }),
            metricTimeThresholds: () => ({}),
            factoryDockerDefaults: FACTORY_DOCKER_DEFAULTS,
          } as unknown as ThresholdsTableSectionProps['tableProps']
        }
      />
    ));

    const warnInput = screen.getByLabelText('Memory Warn % default') as HTMLInputElement;
    const critInput = screen.getByLabelText('Memory Critical % default') as HTMLInputElement;

    // Select-all Critical (95) and type "99": keystroke "9" must NOT lower Warning (90) to 9.
    typeCharacterByCharacter(critInput, '99');
    expect(dockerDefaults().memoryWarnPct).toBe(90);
    expect(dockerDefaults().memoryCriticalPct).toBe(99);
    expect(screen.queryByRole('alert')).toBeNull();

    // Raise Warning to 100 -> shows inline alert without mutating Critical (99).
    typeCharacterByCharacter(warnInput, '100');
    expect(dockerDefaults().memoryWarnPct).toBe(100);
    expect(dockerDefaults().memoryCriticalPct).toBe(99);
    expect(screen.getByRole('alert')).toHaveTextContent('Memory Critical % (99%)');

    // Quick fix sets Critical to 100% and clears alert.
    fireEvent.click(screen.getByRole('button', { name: 'Set critical to 100%' }));
    expect(dockerDefaults().memoryCriticalPct).toBe(100);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps PMG Queue Warn untouched while typing Queue Crit 2000 character by character, and offers quick fix on inversion', () => {
    const [pmgThresholds, setPMGThresholds] = createSignal<PMGThresholdDefaults>({
      queueTotalWarning: 500,
      queueTotalCritical: 1000,
      oldestMessageWarnMins: 30,
      oldestMessageCritMins: 60,
      deferredQueueWarn: 200,
      deferredQueueCritical: 500,
      holdQueueWarn: 100,
      holdQueueCritical: 300,
      quarantineSpamWarn: 2000,
      quarantineSpamCritical: 5000,
      quarantineVirusWarn: 2000,
      quarantineVirusCritical: 5000,
      quarantineGrowthWarnPct: 25,
      quarantineGrowthWarnMin: 250,
      quarantineGrowthCritPct: 50,
      quarantineGrowthCritMin: 500,
    });
    const setHasUnsavedChanges = vi.fn();

    const pmgGlobalDefaults = () => {
      const current = pmgThresholds();
      const record: Record<string, number | undefined> = {};
      for (const column of PMG_THRESHOLD_COLUMNS) {
        record[column.normalized] = current[column.key];
      }
      return record;
    };

    const setPMGGlobalDefaults = (
      value:
        | Record<string, number | undefined>
        | ((prev: Record<string, number | undefined>) => Record<string, number | undefined>),
    ) => {
      const current = pmgGlobalDefaults();
      const nextRecord =
        typeof value === 'function' ? value({ ...current }) : { ...current, ...value };
      setPMGThresholds((prev) => {
        const updated = { ...prev };
        for (const { key, normalized } of PMG_THRESHOLD_COLUMNS) {
          const raw = nextRecord[normalized];
          if (typeof raw === 'number' && !Number.isNaN(raw)) {
            updated[key] = Math.max(0, Math.round(raw));
          }
        }
        return updated;
      });
      setHasUnsavedChanges(true);
    };

    const mockPMGServer = {
      id: 'pmg-main',
      name: 'mail-gw-01',
      type: 'pmg',
      resourceType: 'pmg',
      status: 'online',
      hasOverride: false,
      disabled: false,
      disableConnectivity: false,
      thresholds: {},
      defaults: {},
    };

    render(() => (
      <ThresholdsTableProxmoxPMGSection
        state={
          {
            ...sharedTableActions,
            pmgGlobalDefaults,
            setPMGGlobalDefaults,
            pmgServersWithOverrides: () => [mockPMGServer],
            PMG_THRESHOLDS_EMPTY_STATE: 'No PMG',
            PMG_THRESHOLDS_FILTER_EMPTY_STATE: 'No PMG',
          } as unknown as ThresholdsTableSectionProps['state']
        }
        tableProps={
          {
            pmgThresholds,
            setPMGThresholds,
            setHasUnsavedChanges,
            activeAlerts: {},
            disableAllPMG: () => false,
            setDisableAllPMG: vi.fn(),
            disableAllPMGOffline: () => false,
            setDisableAllPMGOffline: vi.fn(),
          } as unknown as ThresholdsTableSectionProps['tableProps']
        }
      />
    ));

    const queueWarnInput = screen.getByLabelText('Queue Warn default') as HTMLInputElement;
    const queueCritInput = screen.getByLabelText('Queue Crit default') as HTMLInputElement;

    // Select-all Queue Crit (1000) and type "2000": intermediate 2, 20, 200 must NOT lower Queue Warn (500).
    typeCharacterByCharacter(queueCritInput, '2000');
    expect(pmgThresholds().queueTotalWarning).toBe(500);
    expect(pmgThresholds().queueTotalCritical).toBe(2000);
    expect(screen.queryByRole('alert')).toBeNull();

    // Raise Queue Warn to 2500 -> shows inline alert with quick fix.
    typeCharacterByCharacter(queueWarnInput, '2500');
    expect(pmgThresholds().queueTotalWarning).toBe(2500);
    expect(pmgThresholds().queueTotalCritical).toBe(2000);
    expect(screen.getByRole('alert')).toHaveTextContent('Queue Crit (2000)');

    fireEvent.click(screen.getByRole('button', { name: 'Set Queue Crit to 2500' }));
    expect(pmgThresholds().queueTotalCritical).toBe(2500);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps Backup Fresh Hours and Warning Days untouched while typing Stale Hours and Critical Days character by character (#1126)', () => {
    const [backupDefaults, setBackupDefaults] = createSignal<BackupAlertConfig>({
      enabled: true,
      warningDays: 7,
      criticalDays: 14,
      freshHours: 24,
      staleHours: 48,
      alertOrphaned: true,
      ignoreVMIDs: [],
    });
    const setHasUnsavedChanges = vi.fn();

    const Harness = () => {
      const recovery = useThresholdsRecoveryDefaultsState({
        backupDefaults,
        snapshotDefaults: () => ({ enabled: false, warningDays: 30, criticalDays: 45 }),
      } as ThresholdsTableProps);

      return (
        <ThresholdsTableProxmoxBackupsSection
          state={
            {
              ...sharedTableActions,
              ...recovery,
              updateBackupDefaults: (
                updater: BackupAlertConfig | ((prev: BackupAlertConfig) => BackupAlertConfig),
              ) => {
                setBackupDefaults((prev) =>
                  recovery.sanitizeBackupConfig(
                    typeof updater === 'function' ? updater(prev) : { ...prev, ...updater },
                  ),
                );
                setHasUnsavedChanges(true);
              },
              backupOrphanedPresentation: ALERT_THRESHOLDS_BACKUP_ORPHANED_PRESENTATION,
              BACKUP_THRESHOLDS_EMPTY_STATE: 'No backups',
            } as unknown as ThresholdsTableSectionProps['state']
          }
          tableProps={
            {
              backupDefaults,
              setHasUnsavedChanges,
              activeAlerts: {},
            } as unknown as ThresholdsTableSectionProps['tableProps']
          }
        />
      );
    };

    render(() => <Harness />);

    const staleInput = screen.getByLabelText('Stale Hours default') as HTMLInputElement;
    const warnDaysInput = screen.getByLabelText('Warning Days default') as HTMLInputElement;
    const critDaysInput = screen.getByLabelText('Critical Days default') as HTMLInputElement;

    // 24/48 -> select-all Stale and type "72": keystroke "7" must NOT corrupt Fresh Hours (24).
    typeCharacterByCharacter(staleInput, '72');
    expect(backupDefaults().freshHours).toBe(24);
    expect(backupDefaults().staleHours).toBe(72);
    expect(screen.queryByRole('alert')).toBeNull();

    // 7/14 -> select-all Critical Days and type "21": keystroke "2" must NOT corrupt Warning Days (7).
    typeCharacterByCharacter(critDaysInput, '21');
    expect(backupDefaults().warningDays).toBe(7);
    expect(backupDefaults().criticalDays).toBe(21);
    expect(screen.queryByRole('alert')).toBeNull();

    // #1126: typing Warning Days 32 keeps 32 intact (never collapses back to 21) and shows inline alert + quick fix.
    typeCharacterByCharacter(warnDaysInput, '32');
    expect(backupDefaults().warningDays).toBe(32);
    expect(backupDefaults().criticalDays).toBe(21);
    expect(screen.getByRole('alert')).toHaveTextContent('Critical Days (21d)');

    fireEvent.click(screen.getByRole('button', { name: 'Set Critical Days to 32' }));
    expect(backupDefaults().criticalDays).toBe(32);
    expect(screen.queryByRole('alert')).toBeNull();

    // Lowering Stale Hours to 12 keeps 24/12 intact with alert and lets user lower Fresh Hours in 1 click.
    typeCharacterByCharacter(staleInput, '12');
    expect(backupDefaults().freshHours).toBe(24);
    expect(backupDefaults().staleHours).toBe(12);
    expect(screen.getByRole('alert')).toHaveTextContent('Stale Hours (12h)');

    fireEvent.click(screen.getByRole('button', { name: 'Set Fresh Hours to 12' }));
    expect(backupDefaults().freshHours).toBe(12);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps Snapshot Warning Days and Warning Size untouched while typing Critical Days and Critical Size character by character (#1126)', () => {
    const [snapshotDefaults, setSnapshotDefaults] = createSignal<SnapshotAlertConfig>({
      enabled: true,
      warningDays: 30,
      criticalDays: 45,
      warningSizeGiB: 10,
      criticalSizeGiB: 20,
    });
    const setHasUnsavedChanges = vi.fn();

    const Harness = () => {
      const recovery = useThresholdsRecoveryDefaultsState({
        backupDefaults: () => ({ enabled: false, warningDays: 7, criticalDays: 14 }),
        snapshotDefaults,
      } as ThresholdsTableProps);

      return (
        <ThresholdsTableProxmoxSnapshotsSection
          state={
            {
              ...sharedTableActions,
              ...recovery,
              updateSnapshotDefaults: (
                updater: SnapshotAlertConfig | ((prev: SnapshotAlertConfig) => SnapshotAlertConfig),
              ) => {
                setSnapshotDefaults((prev) =>
                  recovery.sanitizeSnapshotConfig(
                    typeof updater === 'function' ? updater(prev) : { ...prev, ...updater },
                  ),
                );
                setHasUnsavedChanges(true);
              },
              SNAPSHOT_THRESHOLDS_EMPTY_STATE: 'No snapshots',
            } as unknown as ThresholdsTableSectionProps['state']
          }
          tableProps={
            {
              snapshotDefaults,
              setHasUnsavedChanges,
              activeAlerts: {},
            } as unknown as ThresholdsTableSectionProps['tableProps']
          }
        />
      );
    };

    render(() => <Harness />);

    const critDaysInput = screen.getByLabelText('Critical Days default') as HTMLInputElement;
    const warnSizeInput = screen.getByLabelText('Warning Size (GiB) default') as HTMLInputElement;
    const critSizeInput = screen.getByLabelText('Critical Size (GiB) default') as HTMLInputElement;

    // 30/45 -> select-all Critical Days and type "60": keystroke "6" must NOT corrupt Warning Days (30).
    typeCharacterByCharacter(critDaysInput, '60');
    expect(snapshotDefaults().warningDays).toBe(30);
    expect(snapshotDefaults().criticalDays).toBe(60);
    expect(screen.queryByRole('alert')).toBeNull();

    // 10/20 -> select-all Critical Size and type "30": keystroke "3" must NOT corrupt Warning Size (10).
    typeCharacterByCharacter(critSizeInput, '30');
    expect(snapshotDefaults().warningSizeGiB).toBe(10);
    expect(snapshotDefaults().criticalSizeGiB).toBe(30);
    expect(screen.queryByRole('alert')).toBeNull();

    // Raising Warning Size to 50 keeps 50/30 with inline alert and quick fix.
    typeCharacterByCharacter(warnSizeInput, '50');
    expect(snapshotDefaults().warningSizeGiB).toBe(50);
    expect(snapshotDefaults().criticalSizeGiB).toBe(30);
    expect(screen.getByRole('alert')).toHaveTextContent('Critical Size (GiB) (30 GiB)');

    fireEvent.click(screen.getByRole('button', { name: 'Set Critical Size to 50 GiB' }));
    expect(snapshotDefaults().criticalSizeGiB).toBe(50);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps Docker Containers and PMG validation banners and Global Defaults editable even when resourceCount is 0', () => {
    const [dockerDefaults, setDockerDefaults] = createSignal({
      ...FACTORY_DOCKER_DEFAULTS,
      memoryWarnPct: 95,
      memoryCriticalPct: 80,
    });
    const [pmgThresholds, setPMGThresholds] = createSignal<PMGThresholdDefaults>({
      queueTotalWarning: 1500,
      queueTotalCritical: 1000,
    });
    const setHasUnsavedChanges = vi.fn();

    render(() => (
      <>
        <ThresholdsTableDockerContainersSection
          state={
            {
              ...sharedTableActions,
              dockerContainersFlat: () => [],
              dockerContainersGroupedByHost: () => ({}),
              dockerHostGroupMeta: () => ({}),
              CONTAINERS_FILTER_EMPTY_STATE: 'No containers',
              handleBulkEdit: vi.fn(),
              updateMetricDelay: vi.fn(),
              setOfflineState: vi.fn(),
            } as unknown as ThresholdsTableSectionProps['state']
          }
          tableProps={
            {
              get dockerDefaults() {
                return dockerDefaults();
              },
              setDockerDefaults,
              setHasUnsavedChanges,
              disableAllDockerContainers: () => false,
              setDisableAllDockerContainers: vi.fn(),
              dockerDisableConnectivity: () => false,
              setDockerDisableConnectivity: vi.fn(),
              dockerPoweredOffSeverity: () => 'warning',
              setDockerPoweredOffSeverity: vi.fn(),
              timeThresholds: () => ({ guest: 5 }),
              metricTimeThresholds: () => ({}),
              factoryDockerDefaults: FACTORY_DOCKER_DEFAULTS,
              activeAlerts: {},
            } as unknown as ThresholdsTableSectionProps['tableProps']
          }
        />
        <ThresholdsTableProxmoxPMGSection
          state={
            {
              ...sharedTableActions,
              pmgServersWithOverrides: () => [],
              pmgGlobalDefaults: () => ({
                'queue warn': pmgThresholds().queueTotalWarning,
                'queue crit': pmgThresholds().queueTotalCritical,
              }),
              setPMGGlobalDefaults: vi.fn(),
              PMG_THRESHOLDS_EMPTY_STATE: 'No PMG servers',
              PMG_THRESHOLDS_FILTER_EMPTY_STATE: 'No matching PMG servers',
              toggleNodeConnectivity: vi.fn(),
            } as unknown as ThresholdsTableSectionProps['state']
          }
          tableProps={
            {
              pmgThresholds,
              setPMGThresholds,
              setHasUnsavedChanges,
              disableAllPMG: () => false,
              setDisableAllPMG: vi.fn(),
              disableAllPMGOffline: () => false,
              setDisableAllPMGOffline: vi.fn(),
              activeAlerts: {},
            } as unknown as ThresholdsTableSectionProps['tableProps']
          }
        />
      </>
    ));

    expect(screen.getByText(/Memory Critical % \(80%\)/)).toBeInTheDocument();
    expect(screen.getByText(/Queue Crit \(1000\)/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Set critical to 95%' }));
    expect(dockerDefaults().memoryCriticalPct).toBe(95);

    fireEvent.click(screen.getByRole('button', { name: 'Set Queue Crit to 1500' }));
    expect(pmgThresholds().queueTotalCritical).toBe(1500);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('marks Docker Containers disabled and explains why when all Docker alerts are disabled (#7984 parity)', () => {
    const [hostsDisabled, setHostsDisabled] = createSignal(true);
    const setDisableAllDockerContainers = vi.fn();
    const container = {
      id: 'docker:host-1/nginx',
      name: 'nginx',
      type: 'dockerContainer',
      disabled: false,
      hasOverride: false,
      thresholds: {},
      defaults: { cpu: 80, memory: 85 },
    };

    render(() => (
      <ThresholdsTableDockerContainersSection
        state={
          {
            ...sharedTableActions,
            dockerContainersFlat: () => [container],
            dockerContainersGroupedByHost: () => ({ 'docker-01': [container] }),
            dockerHostGroupMeta: () => ({}),
            CONTAINERS_FILTER_EMPTY_STATE: 'No containers',
            handleBulkEdit: vi.fn(),
            updateMetricDelay: vi.fn(),
            setOfflineState: vi.fn(),
          } as unknown as ThresholdsTableSectionProps['state']
        }
        tableProps={
          {
            dockerDefaults: FACTORY_DOCKER_DEFAULTS,
            setDockerDefaults: vi.fn(),
            setHasUnsavedChanges: vi.fn(),
            disableAllDockerHosts: hostsDisabled,
            disableAllDockerContainers: () => false,
            setDisableAllDockerContainers,
            dockerDisableConnectivity: () => false,
            setDockerDisableConnectivity: vi.fn(),
            dockerPoweredOffSeverity: () => 'warning',
            setDockerPoweredOffSeverity: vi.fn(),
            timeThresholds: () => ({ guest: 5 }),
            metricTimeThresholds: () => ({}),
            factoryDockerDefaults: FACTORY_DOCKER_DEFAULTS,
            activeAlerts: {},
          } as unknown as ThresholdsTableSectionProps['tableProps']
        }
      />
    ));

    expect(screen.getByTestId('section-dockerContainers').className).toContain(
      ALERT_THRESHOLDS_DIMMED_CLASS,
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      'Container alerts are off while all Docker alerts are disabled under Container Runtimes.',
    );
    expect(screen.queryByRole('switch', { name: 'Global alerts toggle' })).toBeNull();

    setHostsDisabled(false);
    expect(screen.getByTestId('section-dockerContainers').className).not.toContain(
      ALERT_THRESHOLDS_DIMMED_CLASS,
    );
    expect(screen.queryByRole('status')).toBeNull();
  });
});
