import {
  PRIMARY_PLATFORM_NAV_IDS,
  primaryPlatformNavigationIsVisible,
  type PlatformNavigationVisibility,
} from '@/features/platformNavigation/platformNavigationModel';
import { buildResourcePagePath } from '@/features/platformNavigation/resourcePagePath';
import {
  resourceDisplayName,
  resourceSuggestionDescription,
} from '@/features/platformPage/platformSearchSuggestions';
import { INFRASTRUCTURE_MAP_PATH, SUMMARY_PATH } from '@/routing/resourceLinks';
import type { Resource } from '@/types/resource';
import { isFeatureAvailable } from '@/utils/featureReleases';
import {
  applyThemeClass,
  computeIsDark,
  persistThemePreference,
  type ThemePreference,
} from '@/utils/theme';
import { isKioskMode, setKioskMode } from '@/utils/url';

export interface CommandPaletteModalProps {
  isOpen: boolean;
  onClose: () => void;
  platformVisibility: () => PlatformNavigationVisibility;
  themePreference?: () => ThemePreference;
  onSetTheme?: (preference: ThemePreference) => void;
  kioskMode?: () => boolean;
  onToggleKioskMode?: () => void;
  hasSettingsAccess?: () => boolean;
}

export type CommandPaletteModalCommand = {
  id: string;
  label: string;
  description?: string;
  shortcut?: string;
  keywords?: string[];
  action: () => void;
};

export type CommandPaletteCommandPaths = {
  availabilityPath?: string;
  standalonePath: string;
  proxmoxPath: string;
  dockerPath: string;
  kubernetesPath: string;
  kubernetesWorkloadsPath: string;
  trueNasPath: string;
  vmwarePath: string;
  vmwareNetworksPath: string;
};

const NAVIGATION_SHORTCUTS = {
  proxmox: 'g p',
  docker: 'g d',
  kubernetes: 'g k',
  truenas: 'g n',
  vmware: 'g v',
  standalone: 'g s',
  availability: 'g c',
  alerts: 'g a',
  patrol: 'g r',
  settings: 'g t',
};
const shortcutKeys = new Set(Object.values(NAVIGATION_SHORTCUTS));

// Only explicit shortcuts are reserved. Keep "gr" and unrelated tags searchable.
function typedShortcut(query: string) {
  const keys = query.trim().toLowerCase().replace(/\s+/g, ' ');
  return shortcutKeys.has(keys) ? keys : undefined;
}

export function buildCommandPaletteCommands(options: {
  paths: CommandPaletteCommandPaths;
  platformVisibility: PlatformNavigationVisibility;
  // Omitted means visible, for callers that do not gate Patrol.
  patrolVisible?: boolean;
  patrolShortcutVisible: boolean;
  // Omitted checks feature release availability so held features stay absent in release builds.
  mapAvailable?: boolean;
  // Omitted means visible, for callers that do not restrict Settings access.
  settingsVisible?: boolean;
  themePreference?: ThemePreference;
  onSetTheme?: (preference: ThemePreference) => void;
  kioskMode?: boolean;
  onToggleKioskMode?: () => void;
  navigate: (path: string) => void;
}): CommandPaletteModalCommand[] {
  const commands: CommandPaletteModalCommand[] = [];

  if (primaryPlatformNavigationIsVisible(options.platformVisibility, 'proxmox')) {
    commands.push({
      id: 'nav-proxmox',
      label: 'Go to Proxmox',
      description: 'Nodes, VMs, containers, storage, and backups',
      shortcut: NAVIGATION_SHORTCUTS.proxmox,
      keywords: [
        'proxmox',
        'pve',
        'pbs',
        'pmg',
        'mail',
        'backups',
        'ceph',
        'vm',
        'lxc',
        options.paths.proxmoxPath,
      ],
      action: () => options.navigate(options.paths.proxmoxPath),
    });
  }

  if (primaryPlatformNavigationIsVisible(options.platformVisibility, 'docker')) {
    commands.push({
      id: 'nav-docker',
      label: 'Go to Docker',
      description: 'Hosts, containers, applications, and Swarm services',
      shortcut: NAVIGATION_SHORTCUTS.docker,
      keywords: [
        'docker',
        'podman',
        'containers',
        'compose',
        'swarm',
        'services',
        options.paths.dockerPath,
      ],
      action: () => options.navigate(options.paths.dockerPath),
    });
  }

  if (primaryPlatformNavigationIsVisible(options.platformVisibility, 'kubernetes')) {
    commands.push(
      {
        id: 'nav-kubernetes',
        label: 'Go to Kubernetes',
        description: 'Clusters, nodes, services, and events',
        shortcut: NAVIGATION_SHORTCUTS.kubernetes,
        keywords: ['k8s', 'kubernetes', 'clusters', 'nodes', options.paths.kubernetesPath],
        action: () => options.navigate(options.paths.kubernetesPath),
      },
      {
        id: 'nav-kubernetes-workloads',
        label: 'Go to Kubernetes Workloads',
        description: 'Deployments, pods, and controllers',
        keywords: [
          'k8s',
          'kubernetes',
          'pods',
          'deployments',
          'controllers',
          'workloads',
          'k8s deployments',
          'kubernetes deployments',
          options.paths.kubernetesWorkloadsPath,
        ],
        action: () => options.navigate(options.paths.kubernetesWorkloadsPath),
      },
    );
  }

  if (primaryPlatformNavigationIsVisible(options.platformVisibility, 'truenas')) {
    commands.push({
      id: 'nav-truenas',
      label: 'Go to TrueNAS',
      description: 'Pools, datasets, apps, shares, and protection',
      shortcut: NAVIGATION_SHORTCUTS.truenas,
      keywords: ['truenas', 'storage', 'disks', 'apps', options.paths.trueNasPath],
      action: () => options.navigate(options.paths.trueNasPath),
    });
  }

  if (primaryPlatformNavigationIsVisible(options.platformVisibility, 'vmware')) {
    commands.push(
      {
        id: 'nav-vmware',
        label: 'Go to vSphere',
        description: 'Hosts, VMs, datastores, and health',
        shortcut: NAVIGATION_SHORTCUTS.vmware,
        keywords: ['vmware', 'vsphere', 'esxi', 'vms', 'datastores', options.paths.vmwarePath],
        action: () => options.navigate(options.paths.vmwarePath),
      },
      {
        id: 'nav-vmware-networks',
        label: 'Go to vSphere Networks',
        description: 'Switches and port groups',
        keywords: [
          'vmware',
          'vsphere',
          'esxi',
          'networks',
          'portgroups',
          'vmware networks',
          options.paths.vmwareNetworksPath,
        ],
        action: () => options.navigate(options.paths.vmwareNetworksPath),
      },
    );
  }

  if (primaryPlatformNavigationIsVisible(options.platformVisibility, 'standalone')) {
    commands.push({
      id: 'nav-standalone',
      label: 'Go to Machines',
      description: 'Pulse Agent hosts and standalone virtual machines',
      shortcut: NAVIGATION_SHORTCUTS.standalone,
      keywords: [
        'standalone',
        'agents',
        'hosts',
        'machines',
        'linux',
        'macos',
        'windows',
        'unraid',
        options.paths.standalonePath,
      ],
      action: () => options.navigate(options.paths.standalonePath),
    });
  }

  const hasAnyPrimaryInfra = PRIMARY_PLATFORM_NAV_IDS.some((id) =>
    primaryPlatformNavigationIsVisible(options.platformVisibility, id),
  );
  const availabilityVisible = primaryPlatformNavigationIsVisible(
    options.platformVisibility,
    'availability',
  );
  if (availabilityVisible || (options.settingsVisible !== false && hasAnyPrimaryInfra)) {
    const availabilityPath = options.paths.availabilityPath ?? '/availability';
    const shortcut = NAVIGATION_SHORTCUTS.availability;
    commands.push({
      id: 'nav-availability',
      label: 'Go to Availability',
      description: 'Website, service, device, and TLS certificate checks',
      shortcut: availabilityVisible ? shortcut : undefined,
      keywords: [
        'availability',
        'checks',
        'uptime',
        'endpoints',
        'ping',
        'icmp',
        'tcp',
        'udp',
        'http',
        'https',
        'tls',
        'certificate',
        'mqtt',
        availabilityPath,
        shortcut,
      ],
      action: () => options.navigate(availabilityPath),
    });
  }

  commands.push({
    id: 'nav-alerts',
    label: 'Go to Alerts',
    description: 'Active alerts, thresholds, and notification rules',
    shortcut: NAVIGATION_SHORTCUTS.alerts,
    keywords: ['alarms', 'notifications', '/alerts'],
    action: () => options.navigate('/alerts'),
  });

  if (options.patrolVisible !== false) {
    const shortcut = NAVIGATION_SHORTCUTS.patrol;
    const keywords = ['needs attention', 'patrol', 'findings', 'ai', 'verification', '/patrol'];
    commands.push({
      id: 'nav-patrol',
      label: 'Go to Patrol',
      description: 'Operational attention and recent checks',
      // Keep the keys searchable even where the shortcut is inactive.
      ...(options.patrolShortcutVisible
        ? { shortcut, keywords }
        : { keywords: [shortcut, ...keywords] }),
      action: () => options.navigate('/patrol'),
    });
  }

  commands.push({
    id: 'nav-actions',
    label: 'Go to Actions',
    description: 'Approvals, ready tasks, and recorded outcomes',
    keywords: ['actions', 'approvals', 'tasks', 'runs', 'outcomes', '/actions'],
    action: () => options.navigate('/actions'),
  });

  if (isFeatureAvailable('summary')) {
    commands.push({
      id: 'nav-summary',
      label: 'Go to Summary',
      description: 'Everything Pulse monitors, and what needs you',
      keywords: ['summary', 'overview', 'home', 'health', SUMMARY_PATH],
      action: () => options.navigate(SUMMARY_PATH),
    });
  }

  const mapAvailable = options.mapAvailable ?? isFeatureAvailable('infrastructureMap');
  if (mapAvailable) {
    commands.push({
      id: 'nav-map',
      label: 'Go to Map',
      description: 'Interactive map of connected infrastructure',
      keywords: ['map', 'topology', 'infrastructure', 'graph', INFRASTRUCTURE_MAP_PATH],
      action: () => options.navigate(INFRASTRUCTURE_MAP_PATH),
    });
  }

  if (isFeatureAvailable('softwareUpdates')) {
    commands.push({
      id: 'nav-software-updates',
      label: 'Go to Software updates',
      description: 'Package updates and container image changes',
      keywords: ['apt', 'packages', 'security', 'patches', 'upgrade', '/software-updates'],
      action: () => options.navigate('/software-updates'),
    });
  }

  const kioskActive = options.kioskMode ?? isKioskMode();
  if (options.settingsVisible !== false && !kioskActive) {
    commands.push({
      id: 'nav-settings',
      label: 'Go to Settings',
      description: 'Connections, alerts, appearance, and system settings',
      shortcut: NAVIGATION_SHORTCUTS.settings,
      keywords: ['preferences', 'config', '/settings'],
      action: () => options.navigate('/settings'),
    });
  }

  commands.push({
    id: 'nav-docs',
    label: 'Go to Docs',
    description: 'Guides, setup instructions, and troubleshooting',
    keywords: ['docs', 'documentation', 'guides', 'help', 'manual', '/docs'],
    action: () => options.navigate('/docs'),
  });

  const applyTheme = (preference: ThemePreference) => {
    if (options.onSetTheme) {
      options.onSetTheme(preference);
      return;
    }
    persistThemePreference(preference);
    applyThemeClass(computeIsDark(preference));
  };

  commands.push(
    {
      id: 'theme-light',
      label: 'Switch Theme: Light',
      description:
        options.themePreference === 'light' ? 'Currently active theme' : 'Use light appearance',
      keywords: ['theme', 'light', 'appearance', 'color', 'bright'],
      action: () => applyTheme('light'),
    },
    {
      id: 'theme-dark',
      label: 'Switch Theme: Dark',
      description:
        options.themePreference === 'dark' ? 'Currently active theme' : 'Use dark appearance',
      keywords: ['theme', 'dark', 'appearance', 'color', 'night'],
      action: () => applyTheme('dark'),
    },
    {
      id: 'theme-system',
      label: 'Switch Theme: System',
      description:
        options.themePreference === 'system'
          ? 'Currently active theme'
          : 'Match your system appearance',
      keywords: ['theme', 'system', 'auto', 'appearance', 'color', 'os'],
      action: () => applyTheme('system'),
    },
  );

  if (options.settingsVisible !== false) {
    const toggleKiosk = () => {
      if (options.onToggleKioskMode) {
        options.onToggleKioskMode();
        return;
      }
      setKioskMode(!isKioskMode());
    };

    commands.push({
      id: 'toggle-kiosk',
      label: kioskActive ? 'Exit Kiosk Mode' : 'Enter Kiosk Mode',
      description: kioskActive
        ? 'Restore navigation bar and footer'
        : 'Hide navigation chrome for wallboard displays',
      keywords: ['kiosk', 'kiosk mode', 'fullscreen', 'wallboard', 'display', 'hide navigation'],
      action: toggleKiosk,
    });
  }

  return commands;
}

export function normalizeCommandPaletteQuery(query: string): string {
  return query.toLowerCase().trim().replace(/\s+/g, '');
}

export function filterCommandPaletteCommands(
  commands: CommandPaletteModalCommand[],
  query: string,
): CommandPaletteModalCommand[] {
  const normalizedQuery = normalizeCommandPaletteQuery(query);
  if (!normalizedQuery) return commands;

  // A typed shortcut names one command. Flattening "g r" also matches "groups".
  const shortcut = typedShortcut(query);
  if (shortcut) {
    return commands.filter(
      (command) => command.shortcut === shortcut || command.keywords?.includes(shortcut),
    );
  }

  // Text runs together across words here, so "apt" is also in "map topology".
  const namesIt = (command: CommandPaletteModalCommand) =>
    (command.keywords ?? []).some((word) => word.toLowerCase() === normalizedQuery);

  const matches = commands.filter((command) => {
    const haystack = [
      command.label,
      command.description ?? '',
      command.shortcut ?? '',
      ...(command.keywords ?? []),
    ]
      .join(' ')
      .toLowerCase()
      .replace(/\s+/g, '');

    return haystack.includes(normalizedQuery);
  });
  return [...matches.filter(namesIt), ...matches.filter((command) => !namesIt(command))];
}

const MAX_RESOURCE_MATCHES = 8;

// Lower is closer. A number or an address is looked up from its start, so "10"
// does not list every machine with a 10 somewhere in its address.
const resourceMatchRank = (resource: Resource, query: string): number | null => {
  const names = [resourceDisplayName(resource), resource.name]
    .filter(Boolean)
    .map((name) => name.toLowerCase());
  if (names.includes(query)) return 0;
  if (resource.proxmox?.vmid !== undefined && String(resource.proxmox.vmid) === query) return 0;
  if (names.some((name) => name.startsWith(query))) return 1;
  if (names.some((name) => name.includes(query))) return 2;
  if (resource.identity?.ips?.some((ip) => ip.toLowerCase().startsWith(query))) return 3;
  if (resource.tags?.some((tag) => tag.toLowerCase() === query)) return 4;
  return null;
};

/** The machines, containers and storage a query names, closest first. */
export function buildCommandPaletteResourceCommands(
  resources: readonly Resource[],
  query: string,
  navigate: (path: string) => void,
): CommandPaletteModalCommand[] {
  const needle = query.trim().toLowerCase();
  if (needle.length < 2 || typedShortcut(needle)) return [];

  const matches = resources
    .flatMap((resource) => {
      const rank = resourceMatchRank(resource, needle);
      return rank === null ? [] : [{ resource, rank, label: resourceDisplayName(resource) }];
    })
    .sort((left, right) => left.rank - right.rank || left.label.localeCompare(right.label));

  // Two letters can match thousands. Only the few that are listed get a link.
  const commands: CommandPaletteModalCommand[] = [];
  for (const { resource, label } of matches) {
    if (commands.length === MAX_RESOURCE_MATCHES) break;
    const path = buildResourcePagePath({ id: resource.id, resource });
    if (!path) continue;
    commands.push({
      id: `resource-${resource.id}`,
      label,
      description: resourceSuggestionDescription(resource),
      action: () => navigate(path),
    });
  }
  return commands;
}
