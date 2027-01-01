import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render, fireEvent, screen, cleanup, waitFor, within } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';

import { AlertResourceMetricEditor } from '../AlertResourceMetricEditor';
import { ThresholdsTable } from '../ThresholdsTable';
import { normalizeDockerIgnoredInput } from '@/features/alerts/thresholds/helpers';
import { temperatureStore } from '@/utils/temperature';
import type { PMGThresholdDefaults, SnapshotAlertConfig, BackupAlertConfig } from '@/types/alerts';
import type { Agent, Alert } from '@/types/api';

const [getPathname, setPathname] = createSignal('/alerts/thresholds/docker');
const [getSearch, setSearch] = createSignal('');
const mockNavigate = vi.fn();

vi.mock('@solidjs/router', () => ({
  useNavigate: () => mockNavigate,
  useLocation: () => ({
    get pathname() {
      return getPathname();
    },
    get search() {
      return getSearch();
    },
  }),
}));

vi.mock('../ResourceTable', () => ({
  ResourceTable: (props: {
    title?: string;
    resources?: any[];
    groupedResources?: Record<string, any[]>;
    groupHeaderMeta?: Record<string, { displayName?: string; rawName?: string }>;
    formatMetricValue?: (metric: string, value: number | undefined) => string;
    onToggleDisabled?: (id: string, forceState?: boolean) => void;
    onToggleNodeConnectivity?: (id: string, forceState?: boolean) => void;
    showOfflineAlertsColumn?: boolean;
    onSetOfflineState?: (id: string, state: 'off' | 'warning' | 'critical') => void;
    onSetGlobalOfflineState?: (state: 'off' | 'warning' | 'critical') => void;
    onBulkEdit?: (ids: string[]) => void;
    globalDisableFlag?: () => boolean;
    globalDisableOfflineFlag?: () => boolean;
    hardGlobalDisableOfflineFlag?: () => boolean;
  }) => {
    const offlineStates = ['off', 'warning', 'critical'] as const;
    const resources =
      props.resources ||
      (props.groupedResources ? Object.values(props.groupedResources).flat() : []);
    const title = props.title ?? 'unnamed';
    const renderRow = (r: any) => (
      <div data-testid={`resource-row-${r.id}`}>
        <div data-testid={`resource-name-${r.id}`}>{r.name}</div>
        {r.node ? <div data-testid={`resource-node-${r.id}`}>{r.node}</div> : null}
        <div data-testid={`resource-cpu-${r.id}`}>
          {props.formatMetricValue && r.thresholds
            ? props.formatMetricValue('cpu', r.thresholds.cpu)
            : (r.thresholds?.cpu ?? '')}
        </div>
        {props.onToggleDisabled ? (
          <button
            data-testid={`toggle-disabled-${r.id}`}
            onClick={() => props.onToggleDisabled?.(r.id, true)}
          >
            Disable
          </button>
        ) : null}
        {props.onToggleNodeConnectivity ? (
          <button
            data-testid={`toggle-connectivity-${r.id}`}
            onClick={() => props.onToggleNodeConnectivity?.(r.id, true)}
          >
            Disable connectivity
          </button>
        ) : null}
        {props.showOfflineAlertsColumn && props.onSetOfflineState ? (
          <>
            <div data-testid={`offline-own-${r.id}`}>
              {r.disableConnectivity ? 'off' : (r.poweredOffSeverity ?? 'default')}
            </div>
            {offlineStates.map((state) => (
              <button
                data-testid={`set-offline-${state}-${r.id}`}
                onClick={() => props.onSetOfflineState?.(r.id, state)}
              >
                Offline {state}
              </button>
            ))}
          </>
        ) : null}
      </div>
    );
    return (
      <div
        data-testid={`resource-table-${title}`}
        data-global-disable={String(Boolean(props.globalDisableFlag?.()))}
        data-global-disable-offline={String(Boolean(props.globalDisableOfflineFlag?.()))}
        data-hard-global-disable-offline={String(Boolean(props.hardGlobalDisableOfflineFlag?.()))}
      >
        <div data-testid={`resource-count-${title}`}>{resources.length}</div>
        {props.onBulkEdit ? (
          <button
            type="button"
            data-testid="mock-bulk-edit-trigger"
            onClick={() => props.onBulkEdit?.(resources.map((r: any) => r.id))}
          >
            Trigger bulk edit
          </button>
        ) : null}
        {props.showOfflineAlertsColumn && props.onSetGlobalOfflineState
          ? offlineStates.map((state) => (
              <button
                data-testid={`set-default-offline-${state}`}
                onClick={() => props.onSetGlobalOfflineState?.(state)}
              >
                Default offline {state}
              </button>
            ))
          : null}
        {props.groupedResources
          ? Object.entries(props.groupedResources).map(([group, groupResources], index) => (
              <div data-testid={`resource-group-${index}`}>
                <div data-testid={`group-header-${index}`}>
                  {props.groupHeaderMeta?.[group]?.displayName ||
                    props.groupHeaderMeta?.[group]?.rawName ||
                    group}
                </div>
                {groupResources.map(renderRow)}
              </div>
            ))
          : resources.map(renderRow)}
      </div>
    );
  },
  Resource: () => null,
  GroupHeaderMeta: () => null,
}));

vi.mock('../Thresholds/sections/CollapsibleSection', () => ({
  CollapsibleSection: (props: any) => (
    <div
      data-testid={`section-${props.title}`}
      data-empty-message={props.emptyMessage ?? ''}
      data-has-clear-filters={props.onClearFilters ? 'true' : 'false'}
      data-resource-count={props.resourceCount ?? ''}
    >
      {props.children}
    </div>
  ),
}));

afterEach(() => {
  cleanup();
});

beforeEach(() => {
  setPathname('/alerts/thresholds/docker');
  setSearch('');
  vi.clearAllMocks();
});

const DEFAULT_PMG_THRESHOLDS: PMGThresholdDefaults = {
  queueTotalWarning: 100,
  queueTotalCritical: 200,
  oldestMessageWarnMins: 30,
  oldestMessageCritMins: 60,
  deferredQueueWarn: 50,
  deferredQueueCritical: 75,
  holdQueueWarn: 25,
  holdQueueCritical: 50,
  quarantineSpamWarn: 10,
  quarantineSpamCritical: 20,
  quarantineVirusWarn: 5,
  quarantineVirusCritical: 10,
  quarantineGrowthWarnPct: 25,
  quarantineGrowthWarnMin: 10,
  quarantineGrowthCritPct: 50,
  quarantineGrowthCritMin: 20,
};

const DEFAULT_DOCKER_DEFAULTS = {
  cpu: 80,
  memory: 85,
  disk: 85,
  restartCount: 3,
  restartWindow: 300,
  memoryWarnPct: 90,
  memoryCriticalPct: 95,
  serviceWarnGapPercent: 10,
  serviceCriticalGapPercent: 50,
};

const baseProps = () => ({
  overrides: () => [],
  setOverrides: vi.fn(),
  rawOverridesConfig: () => ({}),
  setRawOverridesConfig: vi.fn(),
  allGuests: () => [],
  nodes: [],
  agents: [],
  storage: [],
  containerRuntimes: [],
  dockerHosts: [],
  allResources: [],
  pbsInstances: [],
  pmgInstances: [],
  pmgThresholds: () => DEFAULT_PMG_THRESHOLDS,
  setPMGThresholds: vi.fn(),
  guestDefaults: {},
  setGuestDefaults: vi.fn(),
  guestDisableConnectivity: () => false,
  setGuestDisableConnectivity: vi.fn(),
  guestPoweredOffSeverity: () => 'warning' as const,
  setGuestPoweredOffSeverity: vi.fn(),
  nodeDefaults: {},
  setNodeDefaults: vi.fn(),
  pbsDefaults: { cpu: 80, memory: 85 },
  setPBSDefaults: vi.fn(),
  kubernetesDefaults: {
    cpu: 80,
    memory: 85,
    disk: 90,
    diskRead: -1,
    diskWrite: -1,
    networkIn: -1,
    networkOut: -1,
  },
  setKubernetesDefaults: vi.fn(),
  trueNASDefaults: {
    cpu: 80,
    memory: 85,
    disk: 85,
    usage: 85,
    temperature: 80,
    diskRead: -1,
    diskWrite: -1,
    networkIn: -1,
    networkOut: -1,
  },
  setTrueNASDefaults: vi.fn(),
  trueNASDiskDefaults: { temperature: 55 },
  setTrueNASDiskDefaults: vi.fn(),
  vmwareDefaults: {
    cpu: 80,
    memory: 85,
    disk: 90,
    usage: 85,
    diskRead: -1,
    diskWrite: -1,
    networkIn: -1,
    networkOut: -1,
  },
  setVMwareDefaults: vi.fn(),
  agentDefaults: { cpu: 80, memory: 85, disk: 90 },
  setAgentDefaults: vi.fn(),
  diskTempByType: { nvme: 70, sas: 65, sata: 55 },
  setDiskTempByType: vi.fn(),
  dockerDefaults: DEFAULT_DOCKER_DEFAULTS,
  dockerDisableConnectivity: () => false,
  setDockerDisableConnectivity: vi.fn(),
  dockerPoweredOffSeverity: () => 'warning' as const,
  setDockerPoweredOffSeverity: vi.fn(),
  setDockerDefaults: vi.fn(),
  storageDefault: () => 85,
  setStorageDefault: vi.fn(),
  resetDockerIgnoredPrefixes: vi.fn(),
  factoryGuestDefaults: {},
  factoryNodeDefaults: {},
  factoryPBSDefaults: { cpu: 80, memory: 85 },
  factoryKubernetesDefaults: {
    cpu: 80,
    memory: 85,
    disk: 90,
    diskRead: -1,
    diskWrite: -1,
    networkIn: -1,
    networkOut: -1,
  },
  factoryTrueNASDefaults: {
    cpu: 80,
    memory: 85,
    disk: 85,
    usage: 85,
    temperature: 80,
    diskRead: -1,
    diskWrite: -1,
    networkIn: -1,
    networkOut: -1,
  },
  factoryTrueNASDiskDefaults: { temperature: 55 },
  factoryVMwareDefaults: {
    cpu: 80,
    memory: 85,
    disk: 90,
    usage: 85,
    diskRead: -1,
    diskWrite: -1,
    networkIn: -1,
    networkOut: -1,
  },
  factoryAgentDefaults: { cpu: 80, memory: 85, disk: 90 },
  factoryDockerDefaults: DEFAULT_DOCKER_DEFAULTS,
  factoryStorageDefault: 85,
  backupDefaults: () => ({ enabled: false, warningDays: 7, criticalDays: 14 }),
  setBackupDefaults: vi.fn(),
  backupFactoryDefaults: { enabled: false, warningDays: 7, criticalDays: 14 } as BackupAlertConfig,
  snapshotDefaults: () => ({
    enabled: false,
    warningDays: 30,
    criticalDays: 45,
    warningSizeGiB: 0,
    criticalSizeGiB: 0,
  }),
  setSnapshotDefaults: vi.fn(),
  snapshotFactoryDefaults: {
    enabled: false,
    warningDays: 30,
    criticalDays: 45,
    warningSizeGiB: 0,
    criticalSizeGiB: 0,
  } as SnapshotAlertConfig,
  timeThresholds: () => ({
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
  }),
  metricTimeThresholds: () => ({}),
  setMetricTimeThresholds: vi.fn(),
  activeAlerts: {},
  removeAlerts: vi.fn(),
  disableAllNodes: () => false,
  setDisableAllNodes: vi.fn(),
  disableAllGuests: () => false,
  setDisableAllGuests: vi.fn(),
  disableAllAgents: () => false,
  setDisableAllAgents: vi.fn(),
  disableAllStorage: () => false,
  setDisableAllStorage: vi.fn(),
  disableAllPBS: () => false,
  setDisableAllPBS: vi.fn(),
  disableAllPMG: () => false,
  setDisableAllPMG: vi.fn(),
  disableAllDockerHosts: () => false,
  setDisableAllDockerHosts: vi.fn(),
  disableAllDockerServices: () => false,
  setDisableAllDockerServices: vi.fn(),
  disableAllDockerContainers: () => false,
  setDisableAllDockerContainers: vi.fn(),
  disableAllKubernetes: () => false,
  setDisableAllKubernetes: vi.fn(),
  disableAllTrueNAS: () => false,
  setDisableAllTrueNAS: vi.fn(),
  disableAllVMware: () => false,
  setDisableAllVMware: vi.fn(),
  disableAllNodesOffline: () => false,
  setDisableAllNodesOffline: vi.fn(),
  disableAllGuestsOffline: () => false,
  setDisableAllGuestsOffline: vi.fn(),
  disableAllAgentsOffline: () => false,
  setDisableAllAgentsOffline: vi.fn(),
  disableAllPBSOffline: () => false,
  setDisableAllPBSOffline: vi.fn(),
  disableAllPMGOffline: () => false,
  setDisableAllPMGOffline: vi.fn(),
  disableAllDockerHostsOffline: () => false,
  disableAllKubernetesOffline: () => false,
  setDisableAllDockerHostsOffline: vi.fn(),
  setDisableAllKubernetesOffline: vi.fn(),
  vmMemoryAlertsIncludeCache: () => false,
  setVmMemoryAlertsIncludeCache: vi.fn(),
  ignoredGuestPrefixes: () => [] as string[],
  setIgnoredGuestPrefixes: vi.fn(),
  guestTagWhitelist: () => [] as string[],
  setGuestTagWhitelist: vi.fn(),
  guestTagBlacklist: () => [] as string[],
  setGuestTagBlacklist: vi.fn(),
  dockerIgnoredPrefixes: () => [] as string[],
  setDockerIgnoredPrefixes: vi.fn(),
  setHasUnsavedChanges: vi.fn(),
});

describe('normalizeDockerIgnoredInput', () => {
  it('correctly normalizes input string', () => {
    expect(normalizeDockerIgnoredInput('  a  \n b \n\n c ')).toEqual(['a', 'b', 'c']);
  });
});

describe('ThresholdsTable basics', () => {
  it('renders the search input', () => {
    render(() => <ThresholdsTable {...(baseProps() as any)} />);
    expect(screen.getByPlaceholderText(/Search resources/i)).toBeInTheDocument();
  });

  it('allows dismissing the help banner', () => {
    render(() => <ThresholdsTable {...(baseProps() as any)} />);
    expect(screen.getByText('How thresholds work')).toBeInTheDocument();
    expect(screen.getByText(/Use the On\/Off control beside a metric/)).toBeInTheDocument();
    expect(screen.queryByText(/-1/)).not.toBeInTheDocument();
    const dismissButton = screen.getByLabelText(/Dismiss tips/i);
    expect(dismissButton).toHaveClass('min-h-11', 'min-w-11', 'sm:min-h-0', 'sm:min-w-0');
    fireEvent.click(dismissButton);
    expect(screen.queryByText(/How thresholds work/i)).not.toBeInTheDocument();
  });

  it('surfaces custom overrides separately from inherited resources', async () => {
    setPathname('/alerts/thresholds/systems');
    const customHost = {
      id: 'custom-host',
      hostname: 'custom-host',
      displayName: 'Custom Host',
      status: 'online',
      lastSeen: 123,
    } as Agent;
    const inheritedHost = {
      id: 'inherited-host',
      hostname: 'inherited-host',
      displayName: 'Inherited Host',
      status: 'online',
      lastSeen: 123,
    } as Agent;

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        agents={[customHost, inheritedHost]}
        overrides={() => [
          {
            id: 'custom-host',
            name: 'Custom Host',
            type: 'agent' as const,
            thresholds: { cpu: 91 },
          },
        ]}
      />
    ));

    const summary = await screen.findByRole('region', { name: 'Custom overrides' });
    expect(summary).toHaveTextContent('differ from the inherited defaults');
    expect(
      within(summary).getByRole('button', { name: 'Show Machines: 1 custom' }),
    ).toBeInTheDocument();
  });
});

describe('ThresholdsTable navigation and redirection', () => {
  it('renders route-backed platform choices as persistent navigation', () => {
    render(() => <ThresholdsTable {...(baseProps() as any)} />);

    const platformTabs = screen.getByRole('tablist', { name: 'Threshold platform' });
    expect(within(platformTabs).getAllByRole('tab')).toHaveLength(6);
    expect(within(platformTabs).getByRole('tab', { name: 'Docker' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect(screen.queryByText('Platform')).not.toBeInTheDocument();
  });

  it('redirects from base path to Proxmox', () => {
    setPathname('/alerts/thresholds');
    render(() => <ThresholdsTable {...(baseProps() as any)} />);
    expect(mockNavigate).toHaveBeenCalledWith('/alerts/thresholds/proxmox', {
      replace: true,
    });
  });

  it('redirects legacy thresholds sub-routes onto canonical platform paths', () => {
    setPathname('/alerts/thresholds/infrastructure');
    render(() => <ThresholdsTable {...(baseProps() as any)} />);
    expect(mockNavigate).toHaveBeenCalledWith('/alerts/thresholds/proxmox', {
      replace: true,
    });

    cleanup();
    mockNavigate.mockReset();

    setPathname('/alerts/thresholds/agents');
    render(() => <ThresholdsTable {...(baseProps() as any)} />);
    expect(mockNavigate).toHaveBeenCalledWith('/alerts/thresholds/systems', { replace: true });
  });

  it('loads systems tab from canonical route', async () => {
    setPathname('/alerts/thresholds/systems');
    const host: Agent = {
      id: 'legacy-h1',
      hostname: 'legacy-host',
      displayName: 'Legacy Host',
      status: 'online',
      lastSeen: 123,
      memory: { total: 100, used: 50, free: 50, usage: 50 },
    };

    render(() => <ThresholdsTable {...(baseProps() as any)} agents={[host]} />);

    await waitFor(() => {
      expect(screen.getByTestId('section-Machines')).toBeInTheDocument();
    });
  });

  it('gives machines that share a name their own disk groups', async () => {
    setPathname('/alerts/thresholds/systems');
    const machine = (id: string, ip: string) => ({
      id,
      name: 'pve',
      displayName: 'pve',
      type: 'agent',
      status: 'online',
      identity: { hostname: 'pve', ips: [ip] },
      agent: { agentId: id, disks: [{ device: '/dev/sda1', mountpoint: '/', total: 10, used: 5 }] },
    });

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        agents={[machine('site-a', '10.0.1.5'), machine('site-b', '10.0.2.5')]}
      />
    ));

    const disks = within(await screen.findByTestId('section-Machine Disks'));
    expect(disks.getByTestId('group-header-0')).toHaveTextContent('pve (10.0.1.5)');
    expect(disks.getByTestId('group-header-1')).toHaveTextContent('pve (10.0.2.5)');
  });

  it("heads a machine's disks with its own name, not one that shares its hostname", async () => {
    setPathname('/alerts/thresholds/systems');
    const machine = (id: string, name: string, device: string) => ({
      id,
      name,
      displayName: name,
      type: 'agent',
      status: 'online',
      identity: { hostname: 'pve', ips: [] },
      agent: { agentId: id, disks: [{ device, mountpoint: device, total: 10, used: 5 }] },
    });

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        agents={[
          machine('site-a', 'pve', '/cluster-disk'),
          machine('site-b', 'pve.office.lan', '/office-disk'),
        ]}
      />
    ));

    const disks = within(await screen.findByTestId('section-Machine Disks'));
    expect(disks.getByTestId('group-header-0').textContent?.trim()).toBe('pve');
    expect(disks.getByTestId('group-header-1').textContent?.trim()).toBe('pve.office.lan');
  });

  it('gives Proxmox nodes that share a name their own storage groups', async () => {
    setPathname('/alerts/thresholds/proxmox');
    const local = (instance: string) => ({
      id: `${instance}-local`,
      name: 'local',
      type: 'storage',
      status: 'online',
      platformData: { node: 'pve', instance },
    });

    render(() => (
      <ThresholdsTable {...(baseProps() as any)} storage={[local('home'), local('office')]} />
    ));

    const table = within(await screen.findByTestId('section-Storage Devices'));
    expect(table.getByTestId('group-header-0')).toHaveTextContent('pve (home)');
    expect(table.getByTestId('group-header-1')).toHaveTextContent('pve (office)');
  });

  it('heads storage read before live data with the full name of each site', async () => {
    setPathname('/alerts/thresholds/proxmox');
    const local = (instance: string) => ({
      id: `${instance}-local`,
      name: 'local',
      type: 'storage',
      status: 'online',
      proxmox: { nodeName: 'pve', instance },
    });

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        storage={[local('pve.home.lan'), local('pve.office.lan')]}
      />
    ));

    const table = within(await screen.findByTestId('section-Storage Devices'));
    expect(table.getByTestId('group-header-0')).toHaveTextContent('pve.home.lan');
    expect(table.getByTestId('group-header-1')).toHaveTextContent('pve.office.lan');
  });

  it('says Disk temperature by type covers agent, TrueNAS and Proxmox disks', async () => {
    setPathname('/alerts/thresholds/systems');
    const host: Agent = {
      id: 'legacy-h1',
      hostname: 'legacy-host',
      displayName: 'Legacy Host',
      status: 'online',
      lastSeen: 123,
      memory: { total: 100, used: 50, free: 50, usage: 50 },
    };

    render(() => <ThresholdsTable {...(baseProps() as any)} agents={[host]} />);

    const heading = await screen.findByText('Disk temperature by type');
    // An emptied field keeps its trigger, so it shows it again when left.
    const nvme = screen.getByLabelText('NVMe °C') as HTMLInputElement;
    const applied = nvme.value;
    expect(applied).not.toBe('');
    fireEvent.input(nvme, { target: { value: '' } });
    fireEvent.blur(nvme);
    expect(nvme.value).toBe(applied);
    expect(heading.parentElement?.textContent).toContain(
      'for each disk type, for agent, TrueNAS and Proxmox disks',
    );
  });

  it('navigates to correct route when tabs are clicked', () => {
    render(() => <ThresholdsTable {...(baseProps() as any)} />);

    const platformTabs = screen.getByRole('tablist', { name: 'Threshold platform' });
    fireEvent.click(within(platformTabs).getByRole('tab', { name: 'Proxmox' }));
    expect(mockNavigate).toHaveBeenCalledWith('/alerts/thresholds/proxmox');

    fireEvent.click(within(platformTabs).getByRole('tab', { name: 'Machines' }));
    expect(mockNavigate).toHaveBeenCalledWith('/alerts/thresholds/systems');

    fireEvent.click(within(platformTabs).getByRole('tab', { name: 'vSphere' }));
    expect(mockNavigate).toHaveBeenCalledWith('/alerts/thresholds/vmware');
  });

  it('clears resource filters without changing the active platform', () => {
    render(() => <ThresholdsTable {...(baseProps() as any)} />);

    const search = screen.getByPlaceholderText(/Search resources/i);
    fireEvent.input(search, { target: { value: 'api' } });
    mockNavigate.mockClear();

    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));

    expect(search).toHaveValue('');
    // The search lives in the route (?q=), so clearing it rewrites the address
    // in place; it must never leave the Docker tab.
    for (const [path] of mockNavigate.mock.calls) {
      expect(path).toMatch(/^\/alerts\/thresholds\/docker(?:#|$)/);
    }
    expect(screen.getByRole('tab', { name: 'Docker' })).toHaveAttribute('aria-selected', 'true');
  });
});

describe('ThresholdsTable Resource Rendering', () => {
  it('renders systems correctly', async () => {
    setPathname('/alerts/thresholds/systems');
    const host: Agent = {
      id: 'h1',
      hostname: 'host1',
      displayName: 'Host 1',
      status: 'online',
      lastSeen: 123,
      memory: { total: 100, used: 50, free: 50, usage: 50 },
    };

    render(() => <ThresholdsTable {...(baseProps() as any)} agents={[host]} />);

    await waitFor(() => {
      expect(screen.getByTestId('section-Machines')).toBeInTheDocument();
    });

    expect(screen.getByTestId('resource-name-h1')).toHaveTextContent('Host 1');
  });

  it('renders policy-redacted systems with their raw display name (operator-local UI does not redact)', async () => {
    // Resource-policy redaction is a transmission-boundary policy (docs/PRIVACY.md):
    // it gates what leaves the instance toward non-local model providers, not the
    // operator's own browser. The Threshold table must show the same name the
    // operator sees on /infrastructure.
    setPathname('/alerts/thresholds/systems');
    const host = {
      id: 'h2',
      hostname: 'secret-host',
      displayName: 'Secret Host',
      status: 'online',
      lastSeen: 123,
      memory: { total: 100, used: 50, free: 50, usage: 50 },
      policy: {
        sensitivity: 'restricted',
        routing: { scope: 'local-only', redact: ['hostname'] },
      },
      aiSafeSummary: 'redacted by policy',
    } as Agent & { policy: unknown; aiSafeSummary: string };

    render(() => <ThresholdsTable {...(baseProps() as any)} agents={[host]} />);

    await waitFor(() => {
      expect(screen.getByTestId('section-Machines')).toBeInTheDocument();
    });

    expect(screen.getByTestId('resource-name-h2')).toHaveTextContent('Secret Host');
    expect(screen.getByTestId('resource-name-h2')).not.toHaveTextContent('redacted by policy');
  });

  it('renders TrueNAS appliances on the canonical systems tab with their disk surface', async () => {
    setPathname('/alerts/thresholds/systems');
    const truenasSystem = {
      id: 'truenas-resource',
      type: 'agent',
      name: 'truenas-main',
      displayName: 'TrueNAS Main',
      status: 'online',
      lastSeen: 123,
      platformType: 'truenas',
      platformData: {
        agent: {
          agentId: 'truenas-main',
          disks: [{ mountpoint: '/mnt/tank', type: 'zfs', used: 50, total: 100 }],
        },
      },
    } as any;

    render(() => <ThresholdsTable {...(baseProps() as any)} agents={[truenasSystem]} />);

    await waitFor(() => {
      expect(screen.getByTestId('resource-name-truenas-main')).toHaveTextContent('TrueNAS Main');
    });

    expect(screen.getByTestId('group-header-0')).toHaveTextContent('TrueNAS Main');
    expect(screen.getByTestId('resource-row-agent:truenas-main/disk:mnt-tank')).toBeInTheDocument();
  });

  it('renders infrastructure hosts and guests correctly', async () => {
    setPathname('/alerts/thresholds/infrastructure');
    const node = {
      id: 'node1',
      name: 'pve1',
      displayName: 'PVE Node 1',
      status: 'online',
    };
    const guest = {
      id: 'guest1',
      name: 'vm1',
      vmid: 100,
      status: 'running',
      node: 'pve1',
    };

    render(() => (
      <ThresholdsTable {...(baseProps() as any)} nodes={[node]} allGuests={() => [guest]} />
    ));

    await waitFor(() => {
      expect(screen.getByTestId('section-Virtualization Hosts')).toBeInTheDocument();
    });

    expect(screen.getByTestId('resource-name-node1')).toHaveTextContent(/^PVE Node 1$/);

    expect(screen.getByTestId('section-VMs & Containers')).toBeInTheDocument();
    expect(screen.getByTestId('resource-name-guest1')).toHaveTextContent('vm1');
  });

  it('keeps Proxmox node names whole, whether or not they repeat a cluster word', async () => {
    setPathname('/alerts/thresholds/infrastructure');
    const node = (id: string, displayName: string, clusterName?: string) => ({
      id,
      name: id,
      displayName,
      status: 'online',
      platformData: clusterName ? { clusterName, isClusterMember: true } : undefined,
    });

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        nodes={[
          node('standalone', 'Home Lab'),
          node('west-a', 'West Production A', 'Production West'),
          node('research-a', 'Research A', 'Research'),
          node('analytics-a', 'Analytics A', 'Analytics'),
          node('prefixed', 'Research (pve1)', 'Research'),
        ]}
      />
    ));

    await waitFor(() => {
      expect(screen.getByTestId('section-Virtualization Hosts')).toBeInTheDocument();
    });

    expect(screen.getByTestId('resource-name-standalone')).toHaveTextContent(/^Home Lab$/);
    expect(screen.getByTestId('resource-name-west-a')).toHaveTextContent(/^West Production A$/);
    expect(screen.getByTestId('resource-name-research-a')).toHaveTextContent(/^Research A$/);
    expect(screen.getByTestId('resource-name-analytics-a')).toHaveTextContent(/^Analytics A$/);
    expect(screen.getByTestId('resource-name-prefixed')).toHaveTextContent(/^pve1$/);
  });

  it('renders policy-redacted guests with their raw display name in operator-local UI', async () => {
    setPathname('/alerts/thresholds/infrastructure');
    const guest = {
      id: 'guest2',
      name: 'secret-vm-2',
      vmid: 200,
      status: 'running',
      node: 'pve1',
      displayName: 'Secret VM 2',
      policy: {
        sensitivity: 'restricted',
        routing: { scope: 'local-only', redact: ['hostname'] },
      },
      aiSafeSummary: 'redacted by policy',
    } as any;

    render(() => <ThresholdsTable {...(baseProps() as any)} allGuests={() => [guest]} />);

    await waitFor(() => {
      expect(screen.getByTestId('section-VMs & Containers')).toBeInTheDocument();
    });

    expect(screen.getByTestId('resource-name-guest2')).toHaveTextContent('Secret VM 2');
    expect(screen.getByTestId('resource-name-guest2')).not.toHaveTextContent('redacted by policy');
  });

  it('renders policy-redacted guest-group node headers with the raw display name', async () => {
    setPathname('/alerts/thresholds/infrastructure');
    const node = {
      id: 'node-governed',
      name: 'secret-node',
      displayName: 'Secret Node',
      status: 'online',
      policy: {
        sensitivity: 'restricted',
        routing: { scope: 'local-only', redact: ['hostname'] },
      },
      aiSafeSummary: 'redacted by policy',
    } as any;
    const guest = {
      id: 'guest-grouped',
      name: 'vm-grouped',
      vmid: 101,
      status: 'running',
      platformData: {
        node: 'secret-node',
        instance: 'secret-node',
      },
    } as any;

    render(() => (
      <ThresholdsTable {...(baseProps() as any)} nodes={[node]} allGuests={() => [guest]} />
    ));

    await waitFor(() => {
      expect(screen.getByTestId('group-header-0')).toBeInTheDocument();
    });

    // Group headers run the same friendly-node normalizer as non-policied nodes
    // (see "PVE Node 1" -> "PVE" earlier), so "Secret Node" friendly-shortens to
    // "Secret". The point of this test is that the redacted aiSafeSummary does
    // NOT replace the node header in operator-local UI.
    expect(screen.getByTestId('group-header-0')).toHaveTextContent('Secret');
    expect(screen.getByTestId('group-header-0')).not.toHaveTextContent('redacted by policy');
  });

  it('renders policy-redacted storage with its raw display name in operator-local UI', async () => {
    setPathname('/alerts/thresholds/infrastructure');
    const storage = {
      id: 'storage1',
      name: 'secret-datastore',
      status: 'available',
      node: 'pve1',
      displayName: 'Secret Datastore',
      policy: {
        sensitivity: 'restricted',
        routing: { scope: 'local-only', redact: ['path'] },
      },
      aiSafeSummary: 'redacted by policy',
    } as any;

    render(() => <ThresholdsTable {...(baseProps() as any)} storage={[storage]} />);

    await waitFor(() => {
      expect(screen.getByTestId('resource-name-storage1')).toBeInTheDocument();
    });

    expect(screen.getByTestId('resource-name-storage1')).toHaveTextContent('Secret Datastore');
    expect(screen.getByTestId('resource-name-storage1')).not.toHaveTextContent(
      'redacted by policy',
    );
  });

  it('renders policy-redacted docker containers with their raw display name in operator-local UI', async () => {
    setPathname('/alerts/thresholds/containers');
    const dockerHost = {
      id: 'docker-host-1',
      type: 'docker-host',
      name: 'docker-parent',
      displayName: 'Docker Parent',
      platformId: 'docker-platform-parent',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'online',
      lastSeen: 789,
    } as any;
    const container = {
      id: 'container-governed',
      parentId: 'docker-host-1',
      type: 'app-container',
      name: '/secret-nginx',
      displayName: 'Secret Nginx',
      platformId: 'docker-platform-parent',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'running',
      lastSeen: 789,
      policy: {
        sensitivity: 'restricted',
        routing: { scope: 'local-only', redact: ['hostname'] },
      },
      aiSafeSummary: 'redacted by policy',
    } as any;

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        containerRuntimes={[dockerHost]}
        dockerHosts={[dockerHost]}
        allResources={[container]}
      />
    ));

    // Rows key on the stable docker:{host}/{containerName} override id, which
    // survives container recreates (#1601).
    await waitFor(() => {
      expect(screen.getByTestId('resource-name-docker:docker-host-1/secret-nginx')).toBeTruthy();
    });

    expect(screen.getByTestId('resource-name-docker:docker-host-1/secret-nginx')).toHaveTextContent(
      'Secret Nginx',
    );
    expect(
      screen.getByTestId('resource-name-docker:docker-host-1/secret-nginx'),
    ).not.toHaveTextContent('redacted by policy');
  });

  it('renders TrueNAS app containers under canonical container runtimes without Docker-only controls', async () => {
    setPathname('/alerts/thresholds/containers');
    const truenasRuntime = {
      id: 'truenas-resource',
      type: 'agent',
      name: 'truenas-main',
      displayName: 'TrueNAS Main',
      platformId: 'truenas-main',
      platformType: 'truenas',
      sourceType: 'hybrid',
      status: 'online',
      lastSeen: 789,
    } as any;
    const container = {
      id: 'ix-nextcloud',
      parentId: 'truenas-resource',
      type: 'app-container',
      name: 'nextcloud',
      displayName: 'Nextcloud',
      platformId: 'truenas-main',
      platformType: 'truenas',
      sourceType: 'api',
      status: 'running',
      lastSeen: 789,
    } as any;

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        containerRuntimes={[truenasRuntime]}
        allResources={[container]}
      />
    ));

    await waitFor(() => {
      expect(screen.getByTestId('section-Container Runtimes')).toBeInTheDocument();
    });

    expect(screen.getByTestId('resource-name-docker:truenas-resource')).toHaveTextContent(
      'TrueNAS',
    );
    expect(screen.getByTestId('resource-name-docker:truenas-resource/nextcloud')).toHaveTextContent(
      'Nextcloud',
    );
    expect(screen.queryByText('Ignored container patterns')).not.toBeInTheDocument();
    expect(screen.queryByText('Swarm service alerts')).not.toBeInTheDocument();
  });

  it('renders policy-redacted agent disk node labels with the raw display name in operator-local UI', async () => {
    setPathname('/alerts/thresholds/systems');
    const host = {
      id: 'agent-governed',
      type: 'agent',
      name: 'secret-host',
      displayName: 'Secret Host',
      status: 'online',
      lastSeen: 123,
      memory: { total: 100, used: 50, free: 50, usage: 50 },
      platformData: {
        agent: {
          disks: [{ mountpoint: '/var/lib', type: 'ext4' }],
        },
      },
      policy: {
        sensitivity: 'restricted',
        routing: { scope: 'local-only', redact: ['hostname'] },
      },
      aiSafeSummary: 'redacted by policy',
    } as any;

    render(() => <ThresholdsTable {...(baseProps() as any)} agents={[host]} />);

    await waitFor(() => {
      expect(screen.getByTestId('resource-node-agent:agent-governed/disk:var-lib')).toBeTruthy();
    });

    expect(screen.getByTestId('resource-node-agent:agent-governed/disk:var-lib')).toHaveTextContent(
      'Secret Host',
    );
    expect(
      screen.getByTestId('resource-node-agent:agent-governed/disk:var-lib'),
    ).not.toHaveTextContent('redacted by policy');
  });

  it('renders vSphere alert targets from canonical VMware resources', async () => {
    setPathname('/alerts/thresholds/vmware');
    const resources = [
      {
        id: 'vmware:vc-1:host:host-101',
        type: 'agent',
        name: 'esxi-01.lab.local',
        displayName: 'ESXi 01',
        platformId: 'vc-1',
        platformType: 'vmware-vsphere',
        sourceType: 'api',
        sources: ['vmware'],
        status: 'online',
        lastSeen: 123,
        vmware: {
          connectionName: 'Lab vCenter',
          clusterName: 'Prod Compute',
          managedObjectId: 'host-101',
          entityType: 'host',
        },
      },
      {
        id: 'vmware:vc-1:vm:vm-201',
        type: 'vm',
        name: 'app-01',
        displayName: 'App 01',
        platformId: 'vc-1',
        platformType: 'vmware-vsphere',
        sourceType: 'api',
        sources: ['vmware'],
        status: 'online',
        lastSeen: 123,
        parentName: 'esxi-01.lab.local',
        vmware: {
          connectionName: 'Lab vCenter',
          runtimeHostName: 'esxi-01.lab.local',
          managedObjectId: 'vm-201',
          entityType: 'vm',
        },
      },
      {
        id: 'vmware:vc-1:datastore:datastore-301',
        type: 'storage',
        name: 'nvme-primary',
        displayName: 'nvme-primary',
        platformId: 'vc-1',
        platformType: 'vmware-vsphere',
        sourceType: 'api',
        sources: ['vmware'],
        status: 'online',
        lastSeen: 123,
        storage: { platform: 'vmware-vsphere', topology: 'datastore' },
        vmware: {
          connectionName: 'Lab vCenter',
          datacenterName: 'Lab Datacenter',
          managedObjectId: 'datastore-301',
          entityType: 'datastore',
        },
      },
      {
        id: 'vmware:vc-1:network:network-401',
        type: 'network',
        name: 'VM Network',
        displayName: 'VM Network',
        platformId: 'vc-1',
        platformType: 'vmware-vsphere',
        sourceType: 'api',
        sources: ['vmware'],
        status: 'online',
        lastSeen: 123,
        vmware: {
          connectionName: 'Lab vCenter',
          datacenterName: 'Lab Datacenter',
          managedObjectId: 'network-401',
          entityType: 'network',
        },
      },
    ] as any[];

    render(() => <ThresholdsTable {...(baseProps() as any)} allResources={resources} />);

    await waitFor(() => {
      expect(screen.getByTestId('section-Hosts')).toBeInTheDocument();
    });

    expect(screen.getByTestId('section-Virtual Machines')).toBeInTheDocument();
    expect(screen.getByTestId('section-Datastores')).toBeInTheDocument();
    expect(screen.getByTestId('section-Networks')).toBeInTheDocument();
    expect(screen.getByTestId('resource-name-vmware:vc-1:host:host-101')).toHaveTextContent(
      'ESXi 01',
    );
    expect(screen.getByTestId('resource-name-vmware:vc-1:vm:vm-201')).toHaveTextContent('App 01');
    expect(
      screen.getByTestId('resource-name-vmware:vc-1:datastore:datastore-301'),
    ).toHaveTextContent('nvme-primary');
    expect(screen.getByTestId('resource-name-vmware:vc-1:network:network-401')).toHaveTextContent(
      'VM Network',
    );
  });
});

describe('ThresholdsTable Metric Formatting', () => {
  it('formats metrics correctly', async () => {
    setPathname('/alerts/thresholds/systems');
    const host: Agent = {
      id: 'h1',
      hostname: 'host1',
      displayName: 'Host 1',
      status: 'online',
      lastSeen: 123,
      memory: { total: 100, used: 50, free: 50, usage: 50 },
    };

    const override = {
      id: 'h1',
      name: 'host1',
      type: 'agent' as const,
      thresholds: {
        cpu: 85,
      },
    };

    render(() => (
      <ThresholdsTable {...(baseProps() as any)} agents={[host]} overrides={() => [override]} />
    ));

    await waitFor(() => {
      expect(screen.getByTestId('resource-cpu-h1')).toHaveTextContent('85%');
    });
  });
});

describe('ThresholdsTable V6 ID compatibility', () => {
  it('matches agent overrides keyed by actionable agent ID', async () => {
    setPathname('/alerts/thresholds/systems');
    const host = {
      id: 'resource:host:abc123',
      type: 'agent',
      name: 'host-v6',
      displayName: 'Host V6',
      platformId: 'host-platform-1',
      platformType: 'agent',
      sourceType: 'agent',
      status: 'online',
      lastSeen: 123,
      agent: { agentId: 'agent-host-123' },
      platformData: { agent: { agentId: 'agent-host-123' } },
    } as any;
    const override = {
      id: 'agent-host-123',
      name: 'Host V6',
      type: 'agent' as const,
      thresholds: { cpu: 88 },
    };

    render(() => (
      <ThresholdsTable {...(baseProps() as any)} agents={[host]} overrides={() => [override]} />
    ));

    await waitFor(() => {
      expect(screen.getByTestId('resource-row-agent-host-123')).toBeInTheDocument();
    });

    expect(screen.queryByTestId('resource-row-resource:host:abc123')).not.toBeInTheDocument();
  });

  it('matches docker-host overrides keyed by actionable hostSourceId', async () => {
    setPathname('/alerts/thresholds/containers');
    const dockerHost = {
      id: 'resource:docker:xyz789',
      type: 'docker-host',
      name: 'docker-v6',
      displayName: 'Docker Host V6',
      platformId: 'docker-platform-1',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'online',
      lastSeen: 456,
      platformData: { docker: { hostSourceId: 'docker-source-123' } },
    } as any;
    const override = {
      id: 'docker-source-123',
      name: 'Docker Host V6',
      type: 'dockerHost' as const,
      disableConnectivity: true,
      thresholds: {},
    };

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        containerRuntimes={[dockerHost]}
        dockerHosts={[dockerHost]}
        overrides={() => [override]}
      />
    ));

    await waitFor(() => {
      expect(screen.getByTestId('resource-row-docker:docker-source-123')).toBeInTheDocument();
    });

    expect(screen.queryByTestId('resource-row-resource:docker:xyz789')).not.toBeInTheDocument();
  });

  it('matches docker-container overrides keyed by actionable docker host ID', async () => {
    setPathname('/alerts/thresholds/containers');
    const dockerHost = {
      id: 'resource:docker:parent1',
      type: 'docker-host',
      name: 'docker-parent',
      displayName: 'Docker Parent',
      platformId: 'docker-platform-parent',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'online',
      lastSeen: 789,
      platformData: { docker: { hostSourceId: 'docker-source-parent' } },
    } as any;
    const container = {
      id: 'container-hash-1',
      parentId: 'resource:docker:parent1',
      type: 'docker-container',
      name: '/nginx',
      displayName: 'nginx',
      platformId: 'docker-platform-parent',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'running',
      lastSeen: 789,
    } as any;
    const override = {
      id: 'docker:docker-source-parent/container-hash-1',
      name: 'nginx',
      type: 'dockerContainer' as const,
      thresholds: { cpu: 92 },
    };

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        containerRuntimes={[dockerHost]}
        dockerHosts={[dockerHost]}
        allResources={[container]}
        overrides={() => [override]}
      />
    ));

    await waitFor(() => {
      expect(
        screen.getByTestId('resource-row-docker:docker-source-parent/container-hash-1'),
      ).toBeInTheDocument();
    });

    expect(
      screen.queryByTestId('resource-row-docker:resource:docker:parent1/container-hash-1'),
    ).not.toBeInTheDocument();
  });

  it('keeps a Docker host name whole, and a search keeps a live override off Unassigned', async () => {
    setPathname('/alerts/thresholds/containers');
    const dockerHost = {
      id: 'resource:docker:app',
      type: 'docker-host',
      name: 'app-platform-01',
      displayName: 'App Platform 01',
      platformId: 'docker-platform-app',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'online',
      lastSeen: 789,
      platformData: { docker: { hostSourceId: 'app-source' } },
    } as any;
    const container = (name: string) =>
      ({
        id: `container-${name}`,
        parentId: 'resource:docker:app',
        type: 'app-container',
        name: `/${name}`,
        displayName: name,
        platformId: 'docker-platform-app',
        platformType: 'docker',
        sourceType: 'agent',
        status: 'running',
        lastSeen: 789,
      }) as any;
    const saved = (id: string, name: string) => ({
      id,
      name,
      type: 'dockerContainer' as const,
      disabled: true,
      thresholds: {},
    });

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        containerRuntimes={[dockerHost]}
        dockerHosts={[dockerHost]}
        allResources={[container('nginx'), container('web')]}
        overrides={() => [
          saved('docker:app-source/web', 'web'),
          saved('docker:gone/removed-nginx', 'removed-nginx'),
          saved('docker:gone/removed-redis', 'removed-redis'),
        ]}
      />
    ));

    await waitFor(() => {
      expect(screen.getByTestId('resource-row-docker:app-source/web')).toBeInTheDocument();
    });
    expect(screen.getByTestId('resource-name-docker:app-source')).toHaveTextContent(
      'App Platform 01',
    );
    expect(screen.getByTestId('resource-node-docker:app-source/web')).toHaveTextContent(
      'App Platform 01',
    );

    // The search is route-owned (?q=).
    setSearch('?q=nginx');

    await waitFor(() => {
      expect(screen.queryByTestId('resource-row-docker:app-source/web')).not.toBeInTheDocument();
    });
    expect(screen.getByTestId('resource-row-docker:app-source/nginx')).toBeInTheDocument();
    expect(screen.getByTestId('resource-row-docker:gone/removed-nginx')).toBeInTheDocument();
    expect(screen.queryByTestId('resource-row-docker:gone/removed-redis')).not.toBeInTheDocument();
  });

  it('saves child-container mute independently of runtime connectivity and machine thresholds', async () => {
    setPathname('/alerts/thresholds/containers');
    const runtime = (id: string) => ({
      id,
      type: 'docker-host',
      name: id,
      displayName: id,
      platformId: id,
      docker: { hostSourceId: id },
      platformType: 'docker',
      sourceType: 'agent',
      status: 'online',
      lastSeen: 123,
    });
    const container = (parentId: string) => ({
      id: `${parentId}-web`,
      parentId,
      type: 'app-container',
      name: 'web',
      displayName: 'Web',
      platformId: parentId,
      platformType: 'docker',
      sourceType: 'agent',
      status: 'running',
      lastSeen: 123,
      docker: { containerId: `${parentId}-container` },
    });
    const machineOverride = {
      id: 'machine-a',
      name: 'Machine A',
      type: 'agent',
      disabled: false,
      thresholds: { cpu: 77 },
    };
    const [overrides, setOverrides] = createSignal<any[]>([machineOverride]);
    const [rawOverridesConfig, setRawOverridesConfig] = createSignal<any>({
      'machine-a': { cpu: 77 },
    });
    const [muted, setMuted] = createSignal<string[]>([]);
    const setHasUnsavedChanges = vi.fn();
    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        containerRuntimes={[runtime('runtime-a'), runtime('runtime-b')]}
        dockerMutedContainerHosts={muted}
        setDockerMutedContainerHosts={setMuted}
        allResources={[container('runtime-a'), container('runtime-b')]}
        overrides={overrides}
        setOverrides={setOverrides}
        rawOverridesConfig={rawOverridesConfig}
        setRawOverridesConfig={setRawOverridesConfig}
        setHasUnsavedChanges={setHasUnsavedChanges}
      />
    ));
    expect(screen.queryByTestId('toggle-disabled-docker:runtime-a')).not.toBeInTheDocument();
    expect(screen.queryByTestId('toggle-disabled-docker:runtime-b')).not.toBeInTheDocument();
    expect(setHasUnsavedChanges).not.toHaveBeenCalled();
    await fireEvent.click(screen.getByRole('checkbox', { name: 'runtime-a' }));
    expect(muted()).toEqual(['runtime-a']);
    expect(rawOverridesConfig()).toEqual({ 'machine-a': { cpu: 77 } });
    await fireEvent.click(screen.getByTestId('toggle-connectivity-docker:runtime-a'));
    expect(rawOverridesConfig()).toEqual({
      'machine-a': { cpu: 77 },
      'docker:runtime-a': { disableConnectivity: true },
    });
    expect(overrides().find((entry) => entry.id === 'docker:runtime-a')).toMatchObject({
      type: 'dockerHost',
      disableConnectivity: true,
    });
    expect(overrides().find((entry) => entry.id === 'docker:runtime-a')?.disabled).not.toBe(true);
    await fireEvent.click(screen.getByTestId('toggle-disabled-docker:runtime-a/web'));
    expect(rawOverridesConfig()).toEqual({
      'machine-a': { cpu: 77 },
      'docker:runtime-a': { disableConnectivity: true },
      'docker:runtime-a/web': { disabled: true },
    });
    expect(overrides().find((entry) => entry.id === 'machine-a')).toEqual(machineOverride);
    expect(overrides().some((entry) => entry.id.includes('runtime-b'))).toBe(false);
    expect(screen.getByTestId('toggle-disabled-docker:runtime-b/web')).toBeInTheDocument();
  });

  it('lets a container set its own offline alert level, and the default for all containers', async () => {
    setPathname('/alerts/thresholds/containers');
    const runtime = {
      id: 'runtime-a',
      type: 'docker-host',
      name: 'runtime-a',
      displayName: 'runtime-a',
      platformId: 'runtime-a',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'online',
      lastSeen: 123,
    };
    const container = {
      id: 'runtime-a-web',
      parentId: 'runtime-a',
      type: 'app-container',
      name: 'web',
      displayName: 'Web',
      platformId: 'runtime-a',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'running',
      lastSeen: 123,
      docker: { containerId: 'runtime-a-container' },
    };
    const [overrides, setOverrides] = createSignal<any[]>([]);
    const [rawOverridesConfig, setRawOverridesConfig] = createSignal<any>({});
    const setDockerDisableConnectivity = vi.fn();
    const setDockerPoweredOffSeverity = vi.fn();
    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        containerRuntimes={[runtime]}
        allResources={[container]}
        overrides={overrides}
        setOverrides={setOverrides}
        rawOverridesConfig={rawOverridesConfig}
        setRawOverridesConfig={setRawOverridesConfig}
        setDockerDisableConnectivity={setDockerDisableConnectivity}
        setDockerPoweredOffSeverity={setDockerPoweredOffSeverity}
      />
    ));

    const rowId = 'docker:runtime-a/web';
    const own = () => screen.getByTestId(`offline-own-${rowId}`);

    // The row starts on the default for all containers and stores nothing.
    expect(own()).toHaveTextContent('default');
    expect(rawOverridesConfig()).toEqual({});

    await fireEvent.click(screen.getByTestId(`set-offline-critical-${rowId}`));
    expect(own()).toHaveTextContent('critical');
    expect(rawOverridesConfig()).toEqual({ [rowId]: { poweredOffSeverity: 'critical' } });
    expect(overrides().find((entry) => entry.id === rowId)).toMatchObject({
      type: 'dockerContainer',
      disableConnectivity: false,
      poweredOffSeverity: 'critical',
    });

    // Back on the default level, the row keeps no override of its own.
    await fireEvent.click(screen.getByTestId(`set-offline-warning-${rowId}`));
    expect(own()).toHaveTextContent('default');
    expect(rawOverridesConfig()).toEqual({});
    expect(overrides()).toEqual([]);

    await fireEvent.click(screen.getByTestId(`set-offline-off-${rowId}`));
    expect(own()).toHaveTextContent('off');
    expect(rawOverridesConfig()).toEqual({ [rowId]: { disableConnectivity: true } });

    // Turning a row back on from Off keeps the chosen level on the row, as
    // it does for guests, even when that level equals the default.
    await fireEvent.click(screen.getByTestId(`set-offline-warning-${rowId}`));
    expect(own()).toHaveTextContent('warning');
    expect(rawOverridesConfig()).toEqual({ [rowId]: { poweredOffSeverity: 'warning' } });

    // The runtime row keeps its on/off connectivity switch, not three levels.
    expect(screen.queryByTestId('set-offline-off-docker:runtime-a')).not.toBeInTheDocument();

    // The defaults row sets the level every container without its own inherits.
    const containers = within(screen.getByTestId('section-Containers'));
    await fireEvent.click(containers.getByTestId('set-default-offline-critical'));
    expect(setDockerDisableConnectivity).toHaveBeenCalledWith(false);
    expect(setDockerPoweredOffSeverity).toHaveBeenCalledWith('critical');
    await fireEvent.click(containers.getByTestId('set-default-offline-off'));
    expect(setDockerDisableConnectivity).toHaveBeenLastCalledWith(true);
  });

  it('removes docker host offline alerts using legacy compatibility IDs', async () => {
    setPathname('/alerts/thresholds/containers');
    const removeAlerts = vi.fn();
    const dockerHost = {
      id: 'docker-source-123',
      type: 'dockerHost',
      name: 'docker-v6',
      displayName: 'Docker Host V6',
      disableConnectivity: false,
      disabled: false,
      thresholds: {},
    } as any;

    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        containerRuntimes={[dockerHost]}
        dockerHosts={[dockerHost]}
        removeAlerts={removeAlerts}
      />
    ));

    await fireEvent.click(screen.getByTestId('toggle-connectivity-docker:docker-source-123'));

    expect(removeAlerts).toHaveBeenCalledTimes(1);
    const predicate = removeAlerts.mock.calls[0][0] as (alert: Alert) => boolean;
    expect(
      predicate({
        id: 'docker:docker-source-123::connectivity',
        type: 'offline',
        level: 'critical',
        resourceId: 'docker:docker-source-123',
        resourceName: 'Docker Host V6',
        node: '',
        instance: '',
        message: 'offline',
        value: 0,
        threshold: 0,
        startTime: new Date().toISOString(),
        acknowledged: false,
      }),
    ).toBe(true);
  });

  it('removes PBS offline alerts using legacy compatibility IDs when disabled', async () => {
    setPathname('/alerts/thresholds/pbs');
    const removeAlerts = vi.fn();
    const pbs = {
      id: 'pbs-main',
      type: 'pbs',
      name: 'PBS Main',
      displayName: 'PBS Main',
      disableConnectivity: false,
      disabled: false,
      thresholds: {},
    } as any;

    render(() => (
      <ThresholdsTable {...(baseProps() as any)} pbsInstances={[pbs]} removeAlerts={removeAlerts} />
    ));

    await fireEvent.click(screen.getByTestId('toggle-disabled-pbs-main'));

    expect(removeAlerts).toHaveBeenCalledTimes(1);
    const predicate = removeAlerts.mock.calls[0][0] as (alert: Alert) => boolean;
    expect(
      predicate({
        id: 'pbs:pbs-main::connectivity',
        type: 'offline',
        level: 'critical',
        resourceId: 'pbs-main',
        resourceName: 'PBS Main',
        node: '',
        instance: '',
        message: 'offline',
        value: 0,
        threshold: 0,
        startTime: new Date().toISOString(),
        acknowledged: false,
      }),
    ).toBe(true);
  });

  it('keeps platform tab names clean without duplicated SVG icon titles', () => {
    render(() => <ThresholdsTable {...(baseProps() as any)} />);

    expect(screen.getByRole('tab', { name: 'Proxmox' }).textContent?.trim()).toBe('Proxmox');
    expect(screen.getByRole('tab', { name: 'Docker' }).textContent?.trim()).toBe('Docker');
    expect(screen.getByRole('tab', { name: 'Kubernetes' }).textContent?.trim()).toBe('Kubernetes');
    expect(screen.getByRole('tab', { name: 'TrueNAS' }).textContent?.trim()).toBe('TrueNAS');
    expect(screen.getByRole('tab', { name: 'vSphere' }).textContent?.trim()).toBe('vSphere');
    expect(screen.getByRole('tab', { name: 'Machines' }).textContent?.trim()).toBe('Machines');
  });

  it('keeps the help banner dismiss button always visible without hover-only hiding', () => {
    localStorage.removeItem('pulse-thresholds-help-dismissed');
    render(() => <ThresholdsTable {...(baseProps() as any)} />);

    const dismissButton = screen.getByRole('button', { name: /dismiss/i });
    expect(dismissButton.className).not.toContain('sm:opacity-0');
    expect(dismissButton.className).not.toContain('opacity-0');
  });

  it('shows a loading skeleton while unified resources are still paginating', () => {
    render(() => (
      <ThresholdsTable {...(baseProps() as any)} allResources={[]} resourcesLoading={() => true} />
    ));

    const loadingCard = screen.getByTestId('thresholds-resources-loading');
    expect(loadingCard).toHaveAttribute('role', 'status');
    expect(loadingCard).toHaveTextContent('Loading monitored resources...');
  });

  it('vertically centers the Expand all | Collapse all controls and separator', () => {
    setPathname('/alerts/thresholds/proxmox');
    render(() => <ThresholdsTable {...(baseProps() as any)} />);

    const expandButton = screen.getByRole('button', { name: 'Expand all' });
    const collapseButton = screen.getByRole('button', { name: 'Collapse all' });
    expect(expandButton.parentElement).toHaveClass('items-center');
    expect(expandButton.className).toContain('focus-visible:ring-2');
    expect(expandButton.className).toContain('text-muted');
    expect(expandButton.className).toContain('hover:text-base-content');
    expect(collapseButton.className).toContain('focus-visible:ring-2');
    expect(collapseButton.className).toContain('text-muted');
    expect(collapseButton.className).toContain('hover:text-base-content');
  });

  it('provides a visible keyboard focus ring on the help banner dismiss button', () => {
    localStorage.removeItem('pulse-thresholds-help-dismissed');
    render(() => <ThresholdsTable {...(baseProps() as any)} />);

    const dismissButton = screen.getByRole('button', { name: /dismiss/i });
    expect(dismissButton.className).toContain('focus-visible:ring-2');
  });

  it('wires section-accurate bulk edit columns for Agent Hosts, Agent Disks, Docker Containers, and PBS Servers', () => {
    // 1. Agent Hosts + Agent Disks on Machines tab
    setPathname('/alerts/thresholds/systems');
    const agentProps = {
      ...baseProps(),
      agents: [
        {
          id: 'agent-1',
          name: 'app-host-01',
          type: 'agent',
          status: 'online',
          agent: {
            agentId: 'agent-1',
            disks: [{ device: '/dev/sda1', mountpoint: '/var/data', total: 100, used: 40 }],
          },
        },
      ],
    };
    render(() => <ThresholdsTable {...(agentProps as any)} />);

    const agentsSection = screen.getByTestId('section-Machines');
    fireEvent.click(within(agentsSection).getByTestId('mock-bulk-edit-trigger'));
    let dialog = screen.getByRole('dialog', { name: 'Bulk Edit Settings' });
    expect(within(dialog).getByText('Disk Temp °C')).toBeInTheDocument();
    expect(within(dialog).queryByText('Temp °C')).not.toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));

    const agentDisksSection = screen.getByTestId('section-Machine Disks');
    fireEvent.click(within(agentDisksSection).getByTestId('mock-bulk-edit-trigger'));
    dialog = screen.getByRole('dialog', { name: 'Bulk Edit Settings' });
    expect(within(dialog).getByText('Disk %')).toBeInTheDocument();
    expect(within(dialog).queryByText('CPU %')).not.toBeInTheDocument();
    expect(within(dialog).queryByText('Disk R MB/s')).not.toBeInTheDocument();
    cleanup();

    // 2. Docker Containers on Docker tab
    setPathname('/alerts/thresholds/docker');
    const dockerProps = {
      ...baseProps(),
      containerRuntimes: [
        {
          id: 'docker:host-1',
          name: 'docker-01',
          type: 'docker-host',
          status: 'online',
          docker: { hostSourceId: 'host-1', hostname: 'docker-01' },
        },
      ],
      allResources: [
        {
          id: 'docker:host-1/nginx',
          name: 'nginx',
          type: 'app-container',
          status: 'running',
          parentId: 'docker:host-1',
          docker: { hostSourceId: 'host-1', containerId: 'abc123', containerName: 'nginx' },
        },
      ],
    };
    render(() => <ThresholdsTable {...(dockerProps as any)} />);
    const dockerSection = screen.getByTestId('section-Containers');
    fireEvent.click(within(dockerSection).getByTestId('mock-bulk-edit-trigger'));
    dialog = screen.getByRole('dialog', { name: 'Bulk Edit Settings' });
    expect(within(dialog).getByText('CPU %')).toBeInTheDocument();
    expect(within(dialog).getByText('Memory %')).toBeInTheDocument();
    expect(within(dialog).queryByText('Disk %')).not.toBeInTheDocument();
    expect(within(dialog).queryByText('Temp °C')).not.toBeInTheDocument();
    cleanup();

    // 3. PBS Servers on Proxmox tab
    setPathname('/alerts/thresholds/proxmox');
    const pbsProps = {
      ...baseProps(),
      pbsInstances: [{ id: 'pbs-1', name: 'pbs-primary', host: '10.0.0.50', status: 'online' }],
    };
    render(() => <ThresholdsTable {...(pbsProps as any)} />);
    const pbsSection = screen.getByTestId('section-PBS Servers');
    fireEvent.click(within(pbsSection).getByTestId('mock-bulk-edit-trigger'));
    dialog = screen.getByRole('dialog', { name: 'Bulk Edit Settings' });
    expect(within(dialog).getByText('CPU %')).toBeInTheDocument();
    expect(within(dialog).getByText('Memory %')).toBeInTheDocument();
    expect(within(dialog).queryByText('Disk R MB/s')).not.toBeInTheDocument();
    expect(within(dialog).queryByText('Net In MB/s')).not.toBeInTheDocument();
  });

  it('omits bulk edit on zero-column Kubernetes Namespaces and vSphere Networks sections', () => {
    setPathname('/alerts/thresholds/kubernetes');
    const k8sProps = {
      ...baseProps(),
      allResources: [
        {
          id: 'k8s-ns-1',
          name: 'production',
          type: 'k8s-namespace',
          platformType: 'kubernetes',
          status: 'online',
        },
      ],
    };
    render(() => <ThresholdsTable {...(k8sProps as any)} />);
    const nsSection = screen.getByTestId('section-Namespaces');
    expect(within(nsSection).queryByTestId('mock-bulk-edit-trigger')).not.toBeInTheDocument();
    cleanup();

    setPathname('/alerts/thresholds/vmware');
    const vmwareProps = {
      ...baseProps(),
      allResources: [
        {
          id: 'vmware:vc-1:network:network-1',
          name: 'VM Network',
          displayName: 'VM Network',
          type: 'network',
          platformId: 'vc-1',
          platformType: 'vmware-vsphere',
          sourceType: 'api',
          sources: ['vmware'],
          status: 'online',
          lastSeen: 123,
          vmware: {
            connectionName: 'Lab vCenter',
            managedObjectId: 'network-1',
            entityType: 'network',
          },
        },
      ],
    };
    render(() => <ThresholdsTable {...(vmwareProps as any)} />);
    const netSection = screen.getByTestId('section-Networks');
    expect(within(netSection).queryByTestId('mock-bulk-edit-trigger')).not.toBeInTheDocument();
  });

  it('offers the offline switch for Kubernetes clusters only', () => {
    setPathname('/alerts/thresholds/kubernetes');
    const resource = (id: string, type: string) => ({
      id,
      name: id,
      displayName: id,
      type,
      platformId: 'prod',
      platformType: 'kubernetes',
      status: 'online',
      kubernetes: { clusterId: 'prod', clusterName: 'prod' },
    });
    render(() => (
      <ThresholdsTable
        {...({
          ...baseProps(),
          disableAllKubernetesOffline: () => true,
          allResources: [resource('cluster-1', 'k8s-cluster'), resource('node-1', 'k8s-node')],
        } as any)}
      />
    ));
    const offline = (id: string) =>
      screen
        .getByTestId(`resource-row-${id}`)
        .closest('[data-global-disable-offline]')
        ?.getAttribute('data-global-disable-offline');
    expect(offline('cluster-1')).toBe('true');
    expect(screen.getByTestId('toggle-connectivity-cluster-1')).toBeInTheDocument();
    expect(offline('node-1')).toBe('false');
    expect(screen.queryByTestId('toggle-connectivity-node-1')).not.toBeInTheDocument();
  });

  it('keeps Kubernetes and TrueNAS sections mounted on zero-match search and recovers via Reset filters', () => {
    mockNavigate.mockImplementation((path: string) => {
      const [pathname, search = ''] = path.split('?');
      setPathname(pathname);
      setSearch(search ? `?${search}` : '');
    });

    setPathname('/alerts/thresholds/kubernetes');
    setSearch('?q=zzznomatch');
    const k8sProps = {
      ...baseProps(),
      allResources: [
        {
          id: 'k8s:cluster:prod-west',
          name: 'prod-west',
          displayName: 'prod-west',
          type: 'k8s-cluster',
          platformId: 'prod-west',
          platformType: 'kubernetes',
          status: 'online',
          kubernetes: { clusterId: 'prod-west', clusterName: 'prod-west' },
        },
      ],
    };

    render(() => <ThresholdsTable {...(k8sProps as any)} />);
    expect(screen.getByTestId('section-Clusters')).toBeInTheDocument();
    expect(screen.getByTestId('section-Clusters')).toHaveAttribute('data-resource-count', '0');
    expect(screen.getByTestId('section-Clusters')).toHaveAttribute(
      'data-has-clear-filters',
      'true',
    );
    const emptyBanner = screen.getByTestId('thresholds-filter-empty-state');
    expect(emptyBanner).toHaveTextContent('No Kubernetes alert targets match the current filters.');

    fireEvent.click(within(emptyBanner).getByRole('button', { name: 'Reset filters' }));
    expect(getSearch()).toBe('');
    expect(screen.queryByTestId('thresholds-filter-empty-state')).not.toBeInTheDocument();
    expect(screen.getByTestId('section-Clusters')).toHaveAttribute('data-resource-count', '1');
    expect(screen.getByTestId('section-Clusters')).toHaveAttribute(
      'data-has-clear-filters',
      'false',
    );
    cleanup();

    setPathname('/alerts/thresholds/truenas');
    setSearch('?q=zzznomatch');
    const tnProps = {
      ...baseProps(),
      allResources: [
        {
          id: 'truenas:nas-primary',
          name: 'nas-primary',
          displayName: 'nas-primary',
          type: 'agent',
          platformId: 'nas-primary',
          platformType: 'truenas',
          status: 'online',
          truenas: { hostname: 'nas-primary' },
        },
      ],
    };

    render(() => <ThresholdsTable {...(tnProps as any)} />);
    expect(screen.getByTestId('section-Systems')).toBeInTheDocument();
    expect(screen.getByTestId('section-Systems')).toHaveAttribute('data-resource-count', '0');
    const tnEmptyBanner = screen.getByTestId('thresholds-filter-empty-state');
    expect(tnEmptyBanner).toHaveTextContent('No TrueNAS alert targets match the current filters.');
    fireEvent.click(within(tnEmptyBanner).getByRole('button', { name: 'Reset filters' }));
    expect(screen.queryByTestId('thresholds-filter-empty-state')).not.toBeInTheDocument();
    expect(screen.getByTestId('section-Systems')).toHaveAttribute('data-resource-count', '1');
  });

  it('uses filter empty messages instead of unconfigured copy on filtered PBS, PMG, and guest sections', () => {
    setPathname('/alerts/thresholds/proxmox');
    setSearch('?q=zzznomatch');
    const proxmoxProps = {
      ...baseProps(),
      allGuests: () => [
        {
          id: 'pve-main:pve-core:101',
          name: 'app-vm-01',
          type: 'vm',
          platformId: 'pve-main',
          platformType: 'proxmox-pve',
          status: 'running',
          proxmox: { vmid: 101, node: 'pve-core', instance: 'pve-main' },
        },
      ],
      pbsInstances: [{ id: 'pbs-vault', name: 'pbs-vault', host: '10.0.0.50', status: 'online' }],
      pmgInstances: [{ id: 'pmg-mx1', name: 'pmg-mx1', host: '10.0.0.51', status: 'online' }],
    };

    render(() => <ThresholdsTable {...(proxmoxProps as any)} />);

    const pbsSection = screen.getByTestId('section-PBS Servers');
    expect(pbsSection).toHaveAttribute(
      'data-empty-message',
      'No PBS servers match the current filters.',
    );
    expect(pbsSection).toHaveAttribute('data-has-clear-filters', 'true');

    const pmgSection = screen.getByTestId('section-Mail Gateway Thresholds');
    expect(pmgSection).toHaveAttribute(
      'data-empty-message',
      'No mail gateways match the current filters.',
    );
    expect(pmgSection).toHaveAttribute('data-has-clear-filters', 'true');

    const guestsSection = screen.getByTestId('section-VMs & Containers');
    expect(guestsSection).toHaveAttribute('data-resource-count', '0');
    expect(guestsSection).toHaveAttribute(
      'data-empty-message',
      'No VMs or containers match the current filters.',
    );

    expect(screen.getByTestId('thresholds-filter-empty-state')).toHaveTextContent(
      'No Proxmox alert targets match the current filters.',
    );
  });
});

describe('AlertResourceMetricEditor range entry', () => {
  afterEach(() => cleanup());

  it('never saves a typed prefix when the threshold typed is out of range', () => {
    const [memory, setMemory] = createSignal<number | undefined>(80);
    const [temperature, setTemperature] = createSignal<number | undefined>(80);
    const onMemory = vi.fn((value: number | undefined) => setMemory(value));
    render(() => (
      <div>
        <AlertResourceMetricEditor
          metric="memory"
          column="Memory %"
          scope="override"
          layout="table"
          value={memory()}
          inheritedDefault={85}
          resourceName="c9800"
          onChange={onMemory}
        />
        <AlertResourceMetricEditor
          metric="temperature"
          column="Temp °C"
          scope="default"
          layout="card"
          value={temperature()}
          onChange={setTemperature}
        />
      </div>
    ));

    // Typing 150 into a 1-100 field passes through 1 and 15. The 15 must not
    // be what is saved while the field reads 150; the field shows the cap.
    const memoryInput = screen.getByLabelText('Memory % for c9800') as HTMLInputElement;
    for (const typed of ['1', '15', '150']) {
      memoryInput.value = typed;
      fireEvent.input(memoryInput);
    }
    expect(memory()).toBe(100);
    expect(memoryInput.value).toBe('100');
    expect(memoryInput.hasAttribute('aria-invalid')).toBe(false);

    // Already at the cap, a longer entry still reads as the cap.
    memoryInput.value = '1000';
    fireEvent.input(memoryInput);
    expect(memory()).toBe(100);
    expect(memoryInput.value).toBe('100');

    // Below the minimum nothing is saved; the field is invalid until it
    // loses focus, then shows the threshold it keeps.
    memoryInput.value = '0';
    fireEvent.input(memoryInput);
    expect(memory()).toBe(100);
    expect(memoryInput.getAttribute('aria-invalid')).toBe('true');
    fireEvent.blur(memoryInput);
    expect(memoryInput.value).toBe('100');
    expect(memoryInput.hasAttribute('aria-invalid')).toBe(false);

    // A global default gets the same treatment: 200 °C never saves 20.
    const temperatureInput = screen.getByLabelText('Temp °C default') as HTMLInputElement;
    for (const typed of ['2', '20', '200']) {
      temperatureInput.value = typed;
      fireEvent.input(temperatureInput);
    }
    expect(temperature()).toBe(150);
    expect(temperatureInput.value).toBe('150');
  });

  it('clears invalid state when toggling Off/On or when an external reset replaces the threshold', () => {
    const [memory, setMemory] = createSignal<number | undefined>(80);
    const [cpuDefault, setCpuDefault] = createSignal<number | undefined>(85);
    const onConfirm = vi.fn();

    render(() => (
      <div>
        <AlertResourceMetricEditor
          metric="memory"
          column="Memory %"
          scope="override"
          layout="table"
          value={memory()}
          inheritedDefault={85}
          resourceName="c9800"
          onChange={setMemory}
          onConfirm={onConfirm}
        />
        <AlertResourceMetricEditor
          metric="cpu"
          column="CPU %"
          scope="default"
          layout="table"
          value={cpuDefault()}
          onChange={setCpuDefault}
        />
      </div>
    ));

    // Type out-of-range "0" on override row, then click the Off toggle (which
    // prevents blur via onMouseDown): invalid state must clear and Enter must confirm.
    const memoryInput = screen.getByLabelText('Memory % for c9800') as HTMLInputElement;
    memoryInput.value = '0';
    fireEvent.input(memoryInput);
    expect(memoryInput).toHaveAttribute('aria-invalid', 'true');

    fireEvent.keyDown(memoryInput, { key: 'Enter' });
    expect(onConfirm).not.toHaveBeenCalled();

    const memoryToggle = screen.getByRole('button', { name: /^Memory % for c9800 alerts/i });
    fireEvent.mouseDown(memoryToggle);
    fireEvent.click(memoryToggle);
    expect(memory()).toBe(-1);
    expect(memoryInput).not.toHaveAttribute('aria-invalid');
    expect(memoryInput.value).toBe('');

    fireEvent.keyDown(memoryInput, { key: 'Enter' });
    expect(onConfirm).toHaveBeenCalledTimes(1);

    // External reset on a default input with out-of-range "0" clears invalid state and syncs DOM.
    const cpuInput = screen.getByLabelText('CPU % default') as HTMLInputElement;
    cpuInput.value = '0';
    fireEvent.input(cpuInput);
    expect(cpuInput).toHaveAttribute('aria-invalid', 'true');

    setCpuDefault(80);
    expect(cpuInput).not.toHaveAttribute('aria-invalid');
    expect(cpuInput.value).toBe('80');
  });

  it('edits AlertResourceMetricEditor temperatures in Fahrenheit while saving Celsius without false clamping', () => {
    temperatureStore.setUnit('fahrenheit');
    try {
      const [temperature, setTemperature] = createSignal<number | undefined>(80);

      render(() => (
        <AlertResourceMetricEditor
          metric="temperature"
          column="Temp °C"
          scope="default"
          layout="table"
          value={temperature()}
          onChange={setTemperature}
        />
      ));

      const input = screen.getByLabelText('Temp °F default') as HTMLInputElement;
      expect(input.min).toBe('34');
      expect(input.max).toBe('302');
      expect(input.value).toBe('176');

      // Typing 160°F passes through 1 and 16 (< 34°F) without overwriting 80°C, then saves 71°C (not 150°C).
      for (const typed of ['1', '16']) {
        input.value = typed;
        fireEvent.input(input);
        expect(temperature()).toBe(80);
        expect(input).toHaveAttribute('aria-invalid', 'true');
        expect(input.title).toBe('Enter 34 to 302');
      }
      input.value = '160';
      fireEvent.input(input);
      expect(temperature()).toBe(71);
      expect(input).not.toHaveAttribute('aria-invalid');
      expect(input.value).toBe('160');

      // Typing 170°F (rounds to 77°C = 171°F) does not jump mid-typing and settles to 171 on blur.
      input.value = '170';
      fireEvent.input(input);
      expect(temperature()).toBe(77);
      expect(input.value).toBe('170');
      fireEvent.blur(input);
      expect(input.value).toBe('171');

      // Above 302°F clamps to 302°F (150°C).
      input.value = '350';
      fireEvent.input(input);
      expect(temperature()).toBe(150);
      expect(input.value).toBe('302');

      // Switching back to Celsius updates label, bounds, and displayed value reactively.
      temperatureStore.setUnit('celsius');
      expect(screen.getByLabelText('Temp °C default')).toBe(input);
      expect(input.min).toBe('1');
      expect(input.max).toBe('150');
      expect(input.value).toBe('150');
    } finally {
      temperatureStore.setUnit('celsius');
    }
  });

  it('shows and edits Disk temperature by type in Fahrenheit while persisting Celsius triggers', async () => {
    temperatureStore.setUnit('fahrenheit');
    try {
      setPathname('/alerts/thresholds/systems');
      const host: Agent = {
        id: 'legacy-h1',
        hostname: 'legacy-host',
        displayName: 'Legacy Host',
        status: 'online',
        lastSeen: 123,
        memory: { total: 100, used: 50, free: 50, usage: 50 },
      };
      const props = baseProps();
      const [diskTempByType, setDiskTempByType] = createSignal<Record<string, number>>({
        nvme: 70,
        sas: 60,
        sata: 55,
      });

      render(() => (
        <ThresholdsTable
          {...(props as any)}
          agents={[host]}
          diskTempByType={diskTempByType()}
          setDiskTempByType={setDiskTempByType}
        />
      ));

      const heading = await screen.findByText('Disk temperature by type');
      expect(heading.parentElement?.textContent).toContain('Alert trigger in °F');
      expect(heading.parentElement?.textContent).toContain('Warning colors start 9°F below');

      const nvme = screen.getByLabelText('NVMe °F') as HTMLInputElement;
      expect(nvme.min).toBe('34');
      expect(nvme.max).toBe('212');
      expect(nvme.value).toBe('158');

      // Typing 150°F saves 66°C and settles to 151°F on blur.
      fireEvent.input(nvme, { target: { value: '150' } });
      expect(diskTempByType().nvme).toBe(66);
      expect(nvme.value).toBe('150');
      fireEvent.blur(nvme);
      expect(nvme.value).toBe('151');

      // Typing above 212°F clamps to 212°F (100°C).
      fireEvent.input(nvme, { target: { value: '250' } });
      expect(diskTempByType().nvme).toBe(100);
      expect(nvme.value).toBe('212');
    } finally {
      temperatureStore.setUnit('celsius');
    }
  });

  it('propagates globalDisableFlag to Machine Disks, Machine Sensors, and Guest Filesystems tables', () => {
    setPathname('/alerts/thresholds/systems');
    const agentProps = {
      ...baseProps(),
      disableAllAgents: () => true,
      agents: [
        {
          id: 'agent-1',
          name: 'app-host-01',
          type: 'agent',
          status: 'online',
          agent: {
            agentId: 'agent-1',
            disks: [{ device: '/dev/sda1', mountpoint: '/var/data', total: 100, used: 40 }],
            sensors: {
              native: [
                {
                  id: 'coretemp-isa-0000/Package id 0',
                  chip: 'coretemp-isa-0000',
                  channel: 'temp1',
                  label: 'Package id 0',
                  kind: 'temperature',
                  value: 62,
                  unit: 'C',
                  status: 'ok',
                },
              ],
            },
          },
        },
      ],
    };
    render(() => <ThresholdsTable {...(agentProps as any)} />);
    expect(
      within(screen.getByTestId('section-Machine Disks')).getByTestId('resource-table-'),
    ).toHaveAttribute('data-global-disable', 'true');
    expect(
      within(screen.getByTestId('section-Machine Sensors')).getByTestId('resource-table-'),
    ).toHaveAttribute('data-global-disable', 'true');
    cleanup();

    setPathname('/alerts/thresholds/proxmox');
    const guestProps = {
      ...baseProps(),
      disableAllGuests: () => true,
      allGuests: () => [
        {
          id: 'pve1:pve1:101',
          name: 'web-prod-01',
          type: 'vm',
          status: 'running',
          proxmox: {
            instance: 'pve1',
            node: 'pve1',
            vmid: 101,
            runtimeStatus: 'running',
            disks: [{ device: '/dev/sda1', mountpoint: '/var', total: 100, used: 84, usage: 84 }],
          },
        },
      ],
    };
    render(() => <ThresholdsTable {...(guestProps as any)} />);
    expect(
      within(screen.getByTestId('section-Guest Filesystems')).getByTestId('resource-table-'),
    ).toHaveAttribute('data-global-disable', 'true');
  });

  it('wires disableAllGuestsOffline to Proxmox guests and clears it when re-enabling global offline alerts', () => {
    setPathname('/alerts/thresholds/proxmox');
    const setDisableAllGuestsOffline = vi.fn();
    const setGuestDisableConnectivity = vi.fn();
    const setGuestPoweredOffSeverity = vi.fn();
    const setHasUnsavedChanges = vi.fn();
    const props = {
      ...baseProps(),
      disableAllGuestsOffline: () => true,
      setDisableAllGuestsOffline,
      guestDisableConnectivity: () => false,
      setGuestDisableConnectivity,
      setGuestPoweredOffSeverity,
      setHasUnsavedChanges,
      allGuests: () => [
        {
          id: 'pve1:pve1:101',
          name: 'web-prod-01',
          type: 'vm',
          status: 'running',
          proxmox: { instance: 'pve1', node: 'pve1', vmid: 101, runtimeStatus: 'running' },
        },
      ],
    };
    render(() => <ThresholdsTable {...(props as any)} />);
    const guestsSection = screen.getByTestId('section-VMs & Containers');
    const guestsTable = within(guestsSection).getByTestId('resource-table-');
    expect(guestsTable).toHaveAttribute('data-global-disable-offline', 'true');
    expect(guestsTable).toHaveAttribute('data-hard-global-disable-offline', 'true');

    fireEvent.click(within(guestsSection).getByTestId('set-default-offline-warning'));
    expect(setDisableAllGuestsOffline).toHaveBeenCalledWith(false);
    expect(setGuestDisableConnectivity).toHaveBeenCalledWith(false);
    expect(setGuestPoweredOffSeverity).toHaveBeenCalledWith('warning');
    expect(setHasUnsavedChanges).toHaveBeenCalledWith(true);
  });

  it('shows Orphaned Backups paused state when global Backup alerts are disabled', () => {
    setPathname('/alerts/thresholds/proxmox');
    render(() => (
      <ThresholdsTable
        {...(baseProps() as any)}
        backupDefaults={() => ({
          enabled: false,
          freshHours: 24,
          staleHours: 72,
          warningDays: 7,
          criticalDays: 14,
          alertOrphaned: true,
        })}
      />
    ));
    expect(
      screen.getByText(/Orphaned backup alerts are paused while Backup alerts are disabled\./i),
    ).toBeInTheDocument();
  });
});
