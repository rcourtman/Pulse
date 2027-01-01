import { describe, expect, it } from 'vitest';
import {
  AGENT_DISKS_EMPTY_STATE,
  AGENT_DISKS_FILTER_EMPTY_STATE,
  AGENT_THRESHOLDS_FILTER_EMPTY_STATE,
  ALERT_THRESHOLDS_BACKUP_ORPHANED_PRESENTATION,
  ALERT_THRESHOLDS_DOCKER_CONTAINERS_DISABLED_BY_HOSTS_NOTICE,
  ALERT_THRESHOLDS_DOCKER_HOSTS_DISABLED_NOTICE,
  ALERT_THRESHOLDS_DOCKER_IGNORED_PREFIXES_PRESENTATION,
  ALERT_THRESHOLDS_DOCKER_REENABLE_LABEL,
  ALERT_THRESHOLDS_DOCKER_SERVICE_PRESENTATION,
  ALERT_THRESHOLDS_DOCKER_UPDATE_PRESENTATION,
  ALERT_THRESHOLDS_GUEST_FILTER_PRESENTATION,
  ALERT_THRESHOLDS_HELP_BANNER,
  ALERT_THRESHOLDS_HELP_DISMISS_LABEL,
  ALERT_THRESHOLDS_OVERRIDES_PRESENTATION,
  ALERT_THRESHOLDS_SEARCH_PLACEHOLDER,
  ALERT_THRESHOLDS_SECTION_TITLE_BACKUPS,
  ALERT_THRESHOLDS_SECTION_TITLES,
  BACKUP_THRESHOLDS_EMPTY_STATE,
  CONTAINERS_FILTER_EMPTY_STATE,
  CONTAINER_RUNTIMES_FILTER_EMPTY_STATE,
  GUEST_THRESHOLDS_EMPTY_STATE,
  GUEST_THRESHOLDS_FILTER_EMPTY_STATE,
  GUEST_FILTERING_EMPTY_STATE,
  NODE_THRESHOLDS_FILTER_EMPTY_STATE,
  PBS_THRESHOLDS_EMPTY_STATE,
  PBS_THRESHOLDS_FILTER_EMPTY_STATE,
  PMG_THRESHOLDS_EMPTY_STATE,
  PMG_THRESHOLDS_FILTER_EMPTY_STATE,
  SNAPSHOT_THRESHOLDS_EMPTY_STATE,
  STORAGE_THRESHOLDS_EMPTY_STATE,
  STORAGE_THRESHOLDS_FILTER_EMPTY_STATE,
  getAlertThresholdsOverrideCountLabel,
} from '../alertThresholdsPresentation';

describe('alertThresholdsPresentation', () => {
  it('exports canonical thresholds empty-state copy', () => {
    expect(PBS_THRESHOLDS_EMPTY_STATE).toBe('No PBS servers configured.');
    expect(GUEST_THRESHOLDS_EMPTY_STATE).toBe('No VMs or containers found.');
    expect(NODE_THRESHOLDS_FILTER_EMPTY_STATE).toBe(
      'No virtualization hosts match the current filters.',
    );
    expect(PBS_THRESHOLDS_FILTER_EMPTY_STATE).toBe('No PBS servers match the current filters.');
    expect(GUEST_THRESHOLDS_FILTER_EMPTY_STATE).toBe(
      'No VMs or containers match the current filters.',
    );
    expect(GUEST_FILTERING_EMPTY_STATE).toBe('Configure VM and container filtering rules.');
    expect(BACKUP_THRESHOLDS_EMPTY_STATE).toBe('Configure recovery alert thresholds.');
    expect(SNAPSHOT_THRESHOLDS_EMPTY_STATE).toBe('Configure snapshot age thresholds.');
    expect(STORAGE_THRESHOLDS_EMPTY_STATE).toBe('No storage devices found.');
    expect(STORAGE_THRESHOLDS_FILTER_EMPTY_STATE).toBe(
      'No storage devices match the current filters.',
    );
    expect(PMG_THRESHOLDS_EMPTY_STATE).toBe(
      'No mail gateways configured yet. Add a Proxmox Mail Gateway connection in Settings → Infrastructure to manage thresholds.',
    );
    expect(PMG_THRESHOLDS_FILTER_EMPTY_STATE).toBe('No mail gateways match the current filters.');
    expect(AGENT_THRESHOLDS_FILTER_EMPTY_STATE).toBe('No machines match the current filters.');
    expect(AGENT_DISKS_EMPTY_STATE).toContain(
      'Machines with mounted filesystems will appear here.',
    );
    expect(AGENT_DISKS_FILTER_EMPTY_STATE).toBe('No machine disks match the current filters.');
    expect(CONTAINER_RUNTIMES_FILTER_EMPTY_STATE).toBe(
      'No container runtimes match the current filters.',
    );
    expect(CONTAINERS_FILTER_EMPTY_STATE).toBe('No containers match the current filters.');
  });

  it('exports canonical thresholds search and help-banner copy', () => {
    expect(ALERT_THRESHOLDS_SEARCH_PLACEHOLDER).toBe('Search resources...');
    expect(ALERT_THRESHOLDS_HELP_DISMISS_LABEL).toBe('Dismiss tips');
    expect(ALERT_THRESHOLDS_HELP_BANNER).toEqual({
      title: 'How thresholds work',
      toggleGuidance: 'Use the On/Off control beside a metric to enable or disable its alerts.',
      inheritanceGuidance:
        'Resources inherit their group defaults until you save a custom override.',
      bulkGuidance: 'Select multiple resources to apply the same threshold changes in bulk.',
      collapseHint: 'Resource groups start collapsed. Open only the group you need.',
    });
    expect(ALERT_THRESHOLDS_OVERRIDES_PRESENTATION).toEqual({
      title: 'Custom overrides',
      description:
        'These resources differ from the inherited defaults. Choose a group to review only its custom settings.',
    });
    expect(getAlertThresholdsOverrideCountLabel(2)).toBe('2 custom');
  });

  it('exports canonical thresholds auxiliary filter and backup vocabulary', () => {
    expect(ALERT_THRESHOLDS_GUEST_FILTER_PRESENTATION).toEqual({
      ignoredPrefixes: {
        title: 'Ignored prefixes',
        description: 'Skip metrics for VMs and containers starting with:',
        placeholder: 'dev-',
      },
      tagWhitelist: {
        title: 'Required tags',
        description:
          'Only monitor VMs and containers with at least one of these tags (leave empty to disable this filter):',
        placeholder: 'production',
      },
      tagBlacklist: {
        title: 'Ignored tags',
        description: 'Ignore VMs and containers with any of these tags:',
        placeholder: 'maintenance',
      },
    });
    expect(ALERT_THRESHOLDS_BACKUP_ORPHANED_PRESENTATION).toEqual({
      title: 'Orphaned backups',
      description: 'Alert when backups exist for VMIDs that are no longer in inventory.',
      toggleLabel: 'Alerts',
      toggleDescription: 'Toggle orphaned VM/Container backup alerts',
      ignoreVmidsLabel: 'Ignore VMIDs',
      ignoreVmidsDescription: 'One per line. Use a trailing * to match a prefix (example: 10*).',
      ignoreVmidsPlaceholder: '100, 200, 10*',
    });
    expect(ALERT_THRESHOLDS_DOCKER_IGNORED_PREFIXES_PRESENTATION).toEqual({
      title: 'Ignored container patterns',
      description:
        'Containers matching any pattern below send no alerts. One per line, as a prefix or with * (runner-*, *-dev).',
      resetLabel: 'Reset',
      placeholder: 'runner-',
    });
    expect(ALERT_THRESHOLDS_DOCKER_HOSTS_DISABLED_NOTICE).toBe(
      'All Docker alerts (runtimes, containers, update alerts, and Swarm services) are disabled.',
    );
    expect(ALERT_THRESHOLDS_DOCKER_REENABLE_LABEL).toBe('Re-enable Docker alerts');
    expect(ALERT_THRESHOLDS_DOCKER_CONTAINERS_DISABLED_BY_HOSTS_NOTICE).toBe(
      'Container alerts are off while all Docker alerts are disabled under Container Runtimes.',
    );
    expect(ALERT_THRESHOLDS_DOCKER_SERVICE_PRESENTATION).toEqual({
      title: 'Swarm service alerts',
      description:
        'Alerts when running replicas fall behind the desired count or a rollout gets stuck.',
      toggleLabel: 'Alerts',
      toggleDescription: 'Toggle Swarm service replica monitoring',
      warningGapLabel: 'Warning gap %',
      warningGapDescription:
        'Convert to warning when at least this percentage of replicas are missing.',
      criticalGapLabel: 'Critical gap %',
      criticalGapDescription:
        'Raise a critical alert when the missing replica gap meets or exceeds this value.',
      gapValidationMessage:
        'Critical gap must be greater than or equal to the warning gap when enabled.',
      disabledByHostsNotice:
        'Swarm service alerts are off while all Docker alerts are disabled under Container Runtimes.',
    });
    expect(ALERT_THRESHOLDS_DOCKER_UPDATE_PRESENTATION).toEqual({
      title: 'Container update alerts',
      description:
        'Warns when a container image update has been available for longer than the delay below.',
      toggleLabel: 'Alerts',
      toggleDescription: 'Toggle container image update alerts',
      delayLabel: 'Delay (hours)',
      delayDescription: 'Wait this many hours after an update is first seen before alerting.',
      pausedByHostsNotice:
        'Container update alerts are paused while all Docker alerts are disabled under Container Runtimes.',
      pausedByContainersNotice:
        'Container update alerts are paused while container alerts are disabled.',
    });
    expect(ALERT_THRESHOLDS_SECTION_TITLE_BACKUPS).toBe('Recovery');
    expect(ALERT_THRESHOLDS_SECTION_TITLES).toEqual({
      nodes: 'Virtualization Hosts',
      pbs: 'PBS Servers',
      guests: 'VMs & Containers',
      guestDisks: 'Guest Filesystems',
      guestFiltering: 'VM and Container Filtering',
      backups: 'Recovery',
      snapshots: 'Snapshot Age',
      storage: 'Storage Devices',
      pmg: 'Mail Gateway Thresholds',
      agents: 'Machines',
      agentDisks: 'Machine Disks',
      agentSensors: 'Machine Sensors',
      agentGPUs: 'Machine GPUs',
      dockerHosts: 'Container Runtimes',
      dockerContainers: 'Containers',
    });
  });
});
