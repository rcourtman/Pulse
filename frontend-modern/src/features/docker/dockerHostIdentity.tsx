import {
  Show,
  createContext,
  createSignal,
  useContext,
  type Accessor,
  type Component,
  type JSX,
} from 'solid-js';
import type { Resource } from '@/types/resource';
import { LXC_DOCKER_HOST_PREFIX } from '@/utils/resourceBadgePresentation';
import { asTrimmedString } from '@/utils/stringUtils';

// A hostname does not identify a Docker host: two sites can reuse one, and each
// host still has its own row, containers and status. A unique hostname stays
// the page's key, so links and bookmarks keep reading well. Hosts sharing one
// key on their IDs instead and carry a few words that tell them apart.

export interface DockerHostIdentities {
  /** URL scope and group key: the hostname, or the host's ID when others share it. */
  scopeFor: (resource: Resource) => string;
  /** The name saved in Pulse for this resource's host, on pages that show saved names. */
  savedNameFor: (resource: Resource) => string | null;
  /** The saved name, or the hostname without one. */
  nameFor: (resource: Resource) => string;
  /** What tells this resource's host from others with its name, if any do. */
  qualifierFor: (resource: Resource) => string | null;
  /** The name, qualified when others share it. */
  labelFor: (resource: Resource) => string;
}

const hostSourceId = (resource: Resource): string | undefined =>
  asTrimmedString(resource.docker?.hostSourceId);

export const dockerHostName = (resource: Resource): string =>
  asTrimmedString(resource.docker?.hostname) || '—';

// Most recognisable first. A probed row's ID can lag a node move, so the agent
// ID names its guest; the node is left out for the same reason.
const qualifierCandidates = (host: Resource, sourceId: string, savedName?: string): string[] => {
  const name = asTrimmedString(host.name);
  const hostname = asTrimmedString(host.docker?.hostname);
  const probeId = [host.docker?.agentId, sourceId].find((id) =>
    id?.startsWith(LXC_DOCKER_HOST_PREFIX),
  );
  const probe = probeId?.slice(LXC_DOCKER_HOST_PREFIX.length).split(':') ?? [];
  const connection = probe.slice(0, -2).join(':');
  const vmid = probe.at(-1);
  const machineId = asTrimmedString(host.docker?.machineId);
  return [
    savedName,
    name !== hostname ? name : undefined,
    connection,
    vmid ? `LXC ${vmid}` : undefined,
    host.identity?.ips?.[0],
    machineId?.slice(0, 8),
    sourceId,
  ].filter((candidate): candidate is string => Boolean(candidate));
};

/**
 * `showSavedNames` is for the Docker page, where a host is renamed. Other pages
 * keep the names they already use. A saved name never becomes a key: scopes,
 * links and container matching stay on the hostname or ID.
 */
export const buildDockerHostIdentities = (
  hosts: readonly Resource[],
  { showSavedNames = false }: { showSavedNames?: boolean } = {},
): DockerHostIdentities => {
  const hostsByHostname = new Map<string, Map<string, Resource>>();
  const savedNames = new Map<string, string>();
  const hostsByName = new Map<string, Set<string>>();
  for (const host of hosts) {
    const hostname = asTrimmedString(host.docker?.hostname);
    const sourceId = hostSourceId(host);
    if (!sourceId) continue;
    const savedName = showSavedNames ? asTrimmedString(host.docker?.customDisplayName) : undefined;
    if (savedName) savedNames.set(sourceId, savedName);
    const name = savedName ?? hostname;
    if (name) hostsByName.set(name, (hostsByName.get(name) ?? new Set()).add(sourceId));
    if (!hostname) continue;
    const sharing = hostsByHostname.get(hostname) ?? new Map<string, Resource>();
    sharing.set(sourceId, host);
    hostsByHostname.set(hostname, sharing);
  }

  const qualifiers = new Map<string, string>();
  for (const sharing of hostsByHostname.values()) {
    if (sharing.size < 2) continue;
    const candidates = [...sharing].map(
      ([sourceId, host]) =>
        [sourceId, qualifierCandidates(host, sourceId, savedNames.get(sourceId))] as const,
    );
    for (const [sourceId, own] of candidates) {
      const others = candidates.flatMap(([other, values]) => (other === sourceId ? [] : values));
      qualifiers.set(sourceId, own.find((value) => !others.includes(value)) ?? sourceId);
    }
  }

  const savedNameFor = (resource: Resource): string | null =>
    savedNames.get(hostSourceId(resource) ?? '') ?? null;
  const nameFor = (resource: Resource): string =>
    savedNameFor(resource) ?? dockerHostName(resource);
  const qualifierFor = (resource: Resource): string | null => {
    const qualifier = qualifiers.get(hostSourceId(resource) ?? '');
    const savedName = savedNameFor(resource);
    if (!savedName) return qualifier ?? null;
    if (qualifier) return qualifier === savedName ? null : qualifier;
    // Nothing stops two hosts being given one name, or one another's hostname.
    const hostname = asTrimmedString(resource.docker?.hostname);
    return hostname && hostname !== savedName && (hostsByName.get(savedName)?.size ?? 0) > 1
      ? hostname
      : null;
  };
  return {
    savedNameFor,
    nameFor,
    scopeFor: (resource) => {
      const sourceId = hostSourceId(resource);
      return sourceId && qualifiers.has(sourceId) ? sourceId : dockerHostName(resource);
    },
    qualifierFor,
    labelFor: (resource) => {
      const qualifier = qualifierFor(resource);
      const name = nameFor(resource);
      return qualifier ? `${name} (${qualifier})` : name;
    },
  };
};

/** What a Host column sorts on: the words it shows, or null without a host. */
export const dockerHostSortValue = (
  resource: Resource,
  identities: DockerHostIdentities,
): string | null => {
  const label = identities.labelFor(resource);
  return label === '—' ? null : label;
};

/**
 * Whether a URL host scope selects this resource. A hostname still selects
 * every host with it, so links made before those hosts shared one keep working.
 */
export const dockerResourceMatchesHostScope = (resource: Resource, scope: string): boolean =>
  dockerHostName(resource) === scope || hostSourceId(resource) === scope;

/** A host row's own name and, when it does not already say, what tells it apart. */
export const getDockerHostRowName = (
  host: Resource,
  identities: DockerHostIdentities,
): { name: string; qualifier: string | null; label: string } => {
  const name = identities.savedNameFor(host) ?? (asTrimmedString(host.name) || host.id);
  const qualifier = identities.qualifierFor(host);
  return qualifier && qualifier !== name
    ? { name, qualifier, label: `${name} (${qualifier})` }
    : { name, qualifier: null, label: name };
};

const NO_SHARED_HOSTNAMES = buildDockerHostIdentities([]);

const DockerHostIdentitiesContext = createContext<Accessor<DockerHostIdentities>>(
  () => NO_SHARED_HOSTNAMES,
);

type DockerStorageBannerSourceEntry = {
  getResources: Accessor<readonly Resource[]>;
  isActive: Accessor<boolean>;
};

interface DockerStorageStaleBannerScope {
  registerUsage: (
    getResources: Accessor<readonly Resource[]>,
    isActive: Accessor<boolean>,
  ) => () => void;
  registerVolumes: (
    getResources: Accessor<readonly Resource[]>,
    isActive: Accessor<boolean>,
  ) => () => void;
  hasActiveUsageTable: () => boolean;
  combinedResources: () => Resource[];
}

const createDockerStorageStaleBannerScope = (): DockerStorageStaleBannerScope => {
  const [usageEntries, setUsageEntries] = createSignal<readonly DockerStorageBannerSourceEntry[]>(
    [],
  );
  const [volumeEntries, setVolumeEntries] = createSignal<readonly DockerStorageBannerSourceEntry[]>(
    [],
  );

  const register = (
    setter: typeof setUsageEntries,
    getResources: Accessor<readonly Resource[]>,
    isActive: Accessor<boolean>,
  ): (() => void) => {
    const entry: DockerStorageBannerSourceEntry = { getResources, isActive };
    setter((prev) => [...prev, entry]);
    return () => {
      setter((prev) => prev.filter((item) => item !== entry));
    };
  };

  return {
    registerUsage: (getResources, isActive) => register(setUsageEntries, getResources, isActive),
    registerVolumes: (getResources, isActive) => register(setVolumeEntries, getResources, isActive),
    hasActiveUsageTable: () => usageEntries().some((entry) => entry.isActive()),
    combinedResources: () => {
      const combined: Resource[] = [];
      for (const entry of usageEntries()) {
        if (entry.isActive()) combined.push(...entry.getResources());
      }
      for (const entry of volumeEntries()) {
        if (entry.isActive()) combined.push(...entry.getResources());
      }
      return combined;
    },
  };
};

const DockerStorageStaleBannerContext = createContext<DockerStorageStaleBannerScope | null>(null);

export const useDockerStorageStaleBannerScope = (): DockerStorageStaleBannerScope | null =>
  useContext(DockerStorageStaleBannerContext);

export type DockerSwarmBannerSection = 'services' | 'tasks' | 'nodes' | 'secrets' | 'configs';

const DOCKER_SWARM_BANNER_SECTION_ORDER: readonly DockerSwarmBannerSection[] = [
  'services',
  'tasks',
  'nodes',
  'secrets',
  'configs',
];

type DockerSwarmBannerSourceEntry = {
  getSection: Accessor<DockerSwarmBannerSection>;
  getResources: Accessor<readonly Resource[]>;
  isActive: Accessor<boolean>;
};

interface DockerSwarmStaleBannerRegistration {
  unregister: () => void;
  isOwner: () => boolean;
}

interface DockerSwarmStaleBannerScope {
  registerSection: (
    getSection: Accessor<DockerSwarmBannerSection>,
    getResources: Accessor<readonly Resource[]>,
    isActive: Accessor<boolean>,
  ) => DockerSwarmStaleBannerRegistration;
  combinedResources: () => Resource[];
}

const createDockerSwarmStaleBannerScope = (): DockerSwarmStaleBannerScope => {
  const [entries, setEntries] = createSignal<readonly DockerSwarmBannerSourceEntry[]>([]);

  const firstActiveEntry = (): DockerSwarmBannerSourceEntry | undefined => {
    const current = entries();
    for (const section of DOCKER_SWARM_BANNER_SECTION_ORDER) {
      const match = current.find((entry) => entry.getSection() === section && entry.isActive());
      if (match) return match;
    }
    return undefined;
  };

  return {
    registerSection: (getSection, getResources, isActive) => {
      const entry: DockerSwarmBannerSourceEntry = { getSection, getResources, isActive };
      setEntries((prev) => [...prev, entry]);
      return {
        unregister: () => {
          setEntries((prev) => prev.filter((item) => item !== entry));
        },
        isOwner: () => firstActiveEntry() === entry,
      };
    },
    combinedResources: () => {
      const combined: Resource[] = [];
      for (const entry of entries()) {
        if (entry.isActive()) combined.push(...entry.getResources());
      }
      return combined;
    },
  };
};

const DockerSwarmStaleBannerContext = createContext<DockerSwarmStaleBannerScope | null>(null);

export const useDockerSwarmStaleBannerScope = (): DockerSwarmStaleBannerScope | null =>
  useContext(DockerSwarmStaleBannerContext);

export const DockerHostIdentitiesProvider: Component<{
  value: Accessor<DockerHostIdentities>;
  children: JSX.Element;
}> = (props) => {
  const storageStaleBannerScope = createDockerStorageStaleBannerScope();
  const swarmStaleBannerScope = createDockerSwarmStaleBannerScope();
  return (
    <DockerHostIdentitiesContext.Provider value={props.value}>
      <DockerStorageStaleBannerContext.Provider value={storageStaleBannerScope}>
        <DockerSwarmStaleBannerContext.Provider value={swarmStaleBannerScope}>
          {props.children}
        </DockerSwarmStaleBannerContext.Provider>
      </DockerStorageStaleBannerContext.Provider>
    </DockerHostIdentitiesContext.Provider>
  );
};

export const useDockerHostIdentities = (): Accessor<DockerHostIdentities> =>
  useContext(DockerHostIdentitiesContext);

/** Beside a truncating name: stays one line, and the name gives way first. */
export const DockerHostQualifier: Component<{ value: string | null }> = (props) => (
  <Show when={props.value}>
    {(value) => (
      <span
        class="max-w-[45%] shrink-0 truncate text-[10px] font-normal normal-case text-muted"
        title={value()}
        data-docker-host-qualifier
      >
        {value()}
      </span>
    )}
  </Show>
);
