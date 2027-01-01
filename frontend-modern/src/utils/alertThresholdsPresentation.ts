import { getInfrastructureSettingsLocationLabel } from '@/utils/infrastructureSettingsPresentation';

export const PBS_THRESHOLDS_EMPTY_STATE = 'No PBS servers configured.';
export const GUEST_THRESHOLDS_EMPTY_STATE = 'No VMs or containers found.';
export const NODE_THRESHOLDS_FILTER_EMPTY_STATE =
  'No virtualization hosts match the current filters.';
export const PBS_THRESHOLDS_FILTER_EMPTY_STATE = 'No PBS servers match the current filters.';
export const GUEST_THRESHOLDS_FILTER_EMPTY_STATE =
  'No VMs or containers match the current filters.';
export const GUEST_DISKS_EMPTY_STATE =
  'No guest filesystems found. Filesystems reported by QEMU guest agents will appear here.';
export const GUEST_DISKS_FILTER_EMPTY_STATE = 'No guest filesystems match the current filters.';
export const GUEST_FILTERING_EMPTY_STATE = 'Configure VM and container filtering rules.';
export const BACKUP_THRESHOLDS_EMPTY_STATE = 'Configure recovery alert thresholds.';
export const SNAPSHOT_THRESHOLDS_EMPTY_STATE = 'Configure snapshot age thresholds.';
export const STORAGE_THRESHOLDS_EMPTY_STATE = 'No storage devices found.';
export const STORAGE_THRESHOLDS_FILTER_EMPTY_STATE =
  'No storage devices match the current filters.';
export const PMG_THRESHOLDS_EMPTY_STATE = `No mail gateways configured yet. Add a Proxmox Mail Gateway connection in ${getInfrastructureSettingsLocationLabel()} to manage thresholds.`;
export const PMG_THRESHOLDS_FILTER_EMPTY_STATE = 'No mail gateways match the current filters.';
export const AGENT_THRESHOLDS_FILTER_EMPTY_STATE = 'No machines match the current filters.';
export const AGENT_DISKS_EMPTY_STATE =
  'No machine disks found. Machines with mounted filesystems will appear here.';
export const AGENT_DISKS_FILTER_EMPTY_STATE = 'No machine disks match the current filters.';
export const AGENT_SENSORS_EMPTY_STATE =
  'No machine sensors found. Linux machines with lm-sensors temperature inputs will appear here.';
export const AGENT_SENSORS_FILTER_EMPTY_STATE = 'No machine sensors match the current filters.';
export const AGENT_GPUS_FILTER_EMPTY_STATE = 'No machine GPUs match the current filters.';
export const CONTAINER_RUNTIMES_FILTER_EMPTY_STATE =
  'No container runtimes match the current filters.';
export const CONTAINERS_FILTER_EMPTY_STATE = 'No containers match the current filters.';
export const ALERT_THRESHOLDS_SEARCH_PLACEHOLDER = 'Search resources...';
export const ALERT_THRESHOLDS_HELP_DISMISS_LABEL = 'Dismiss tips';
export const ALERT_THRESHOLDS_SECTION_TITLE_BACKUPS = 'Recovery';

export const ALERT_THRESHOLDS_HELP_BANNER = {
  title: 'How thresholds work',
  toggleGuidance: 'Use the On/Off control beside a metric to enable or disable its alerts.',
  inheritanceGuidance: 'Resources inherit their group defaults until you save a custom override.',
  bulkGuidance: 'Select multiple resources to apply the same threshold changes in bulk.',
  collapseHint: 'Resource groups start collapsed. Open only the group you need.',
} as const;

export const ALERT_THRESHOLDS_OVERRIDES_PRESENTATION = {
  title: 'Custom overrides',
  description:
    'These resources differ from the inherited defaults. Choose a group to review only its custom settings.',
} as const;

export function getAlertThresholdsOverrideCountLabel(count: number) {
  return `${count} custom`;
}

export const ALERT_THRESHOLDS_GUEST_FILTER_PRESENTATION = {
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
} as const;

export const ALERT_THRESHOLDS_BACKUP_ORPHANED_PRESENTATION = {
  title: 'Orphaned backups',
  description: 'Alert when backups exist for VMIDs that are no longer in inventory.',
  toggleLabel: 'Alerts',
  toggleDescription: 'Toggle orphaned VM/Container backup alerts',
  ignoreVmidsLabel: 'Ignore VMIDs',
  ignoreVmidsDescription: 'One per line. Use a trailing * to match a prefix (example: 10*).',
  ignoreVmidsPlaceholder: '100, 200, 10*',
} as const;

export const ALERT_THRESHOLDS_DOCKER_IGNORED_PREFIXES_PRESENTATION = {
  title: 'Ignored container patterns',
  description:
    'Containers matching any pattern below send no alerts. One per line, as a prefix or with * (runner-*, *-dev).',
  resetLabel: 'Reset',
  placeholder: 'runner-',
} as const;

export const ALERT_THRESHOLDS_DOCKER_HOSTS_DISABLED_NOTICE =
  'All Docker alerts (runtimes, containers, update alerts, and Swarm services) are disabled.';
export const ALERT_THRESHOLDS_DOCKER_REENABLE_LABEL = 'Re-enable Docker alerts';
export const ALERT_THRESHOLDS_DOCKER_CONTAINERS_DISABLED_BY_HOSTS_NOTICE =
  'Container alerts are off while all Docker alerts are disabled under Container Runtimes.';

export const ALERT_THRESHOLDS_DOCKER_SERVICE_PRESENTATION = {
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
} as const;

export const ALERT_THRESHOLDS_DOCKER_UPDATE_PRESENTATION = {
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
} as const;

export const ALERT_THRESHOLDS_SECTION_TITLES = {
  nodes: 'Virtualization Hosts',
  pbs: 'PBS Servers',
  guests: 'VMs & Containers',
  guestDisks: 'Guest Filesystems',
  guestFiltering: 'VM and Container Filtering',
  backups: ALERT_THRESHOLDS_SECTION_TITLE_BACKUPS,
  snapshots: 'Snapshot Age',
  storage: 'Storage Devices',
  pmg: 'Mail Gateway Thresholds',
  agents: 'Machines',
  agentDisks: 'Machine Disks',
  agentSensors: 'Machine Sensors',
  agentGPUs: 'Machine GPUs',
  dockerHosts: 'Container Runtimes',
  dockerContainers: 'Containers',
} as const;
