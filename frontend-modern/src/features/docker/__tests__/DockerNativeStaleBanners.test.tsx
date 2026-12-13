import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import type { Resource } from '@/types/resource';
import type { DockerStorageFilter } from '../dockerPageModel';
import { DockerHostIdentitiesProvider, buildDockerHostIdentities } from '../dockerHostIdentity';
import { DockerImagesTable } from '../DockerImagesTable';
import { DockerNetworksTable } from '../DockerNetworksTable';
import { summarizeStaleDockerSources } from '../DockerNativeTableShared';
import { DockerServicesTable } from '../DockerServicesTable';
import { DockerStorageUsageTable } from '../DockerStorageUsageTable';
import { DockerVolumesTable } from '../DockerVolumesTable';

vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts: {} }),
}));

vi.mock('@solidjs/router', () => ({
  A: (props: { href: string; class?: string; children?: unknown }) => (
    <a href={props.href} class={props.class}>
      {props.children as never}
    </a>
  ),
  useNavigate: () => vi.fn(),
  useLocation: () => ({ pathname: '/docker/images', search: '' }),
  useSearchParams: () => [{}, vi.fn()],
}));

const FIXED_NOW = Date.parse('2026-12-05T12:00:00.000Z');
const emptyIcon = <span>icon</span>;

function makeDockerHost(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker:host-1',
    type: 'docker-host',
    name: 'docker-1',
    displayName: 'docker-1',
    platformId: 'host-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'docker-1',
      hostSourceId: 'host-1',
      imagesUsage: {
        totalSizeBytes: 2_000_000_000,
        reclaimableBytes: 500_000_000,
        totalCount: 5,
        activeCount: 3,
      },
      ...overrides.docker,
    },
    ...overrides,
  };
}

function makeDockerImage(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker-image:1',
    type: 'docker-image',
    name: 'nginx:1.27',
    displayName: 'nginx:1.27',
    platformId: 'host-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'docker-1',
      hostSourceId: 'host-1',
      sizeBytes: 180_000_000,
      ...overrides.docker,
    },
    ...overrides,
  };
}

function makeDockerNetwork(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker-network:1',
    type: 'docker-network',
    name: 'app_net',
    displayName: 'app_net',
    platformId: 'host-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'docker-1',
      hostSourceId: 'host-1',
      driver: 'bridge',
      scope: 'local',
      networkId: 'net-1',
      ...overrides.docker,
    },
    ...overrides,
  };
}

function makeDockerContainer(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker-container:1',
    type: 'app-container',
    name: 'api-1',
    displayName: 'api-1',
    platformId: 'host-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'running',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'docker-1',
      hostSourceId: 'host-1',
      containerState: 'running',
      image: 'nginx:1.27',
      networks: [{ name: 'app_net', ipv4: '172.18.0.2' }],
      ...overrides.docker,
    },
    ...overrides,
  };
}

function makeDockerVolume(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'docker-volume:1',
    type: 'docker-volume',
    name: 'pg_data',
    displayName: 'pg_data',
    platformId: 'host-1',
    platformType: 'docker',
    sourceType: 'agent',
    status: 'online',
    lastSeen: FIXED_NOW,
    docker: {
      hostname: 'docker-1',
      hostSourceId: 'host-1',
      driver: 'local',
      scope: 'local',
      sizeBytes: 1_000_000_000,
      refCount: 1,
      ...overrides.docker,
    },
    ...overrides,
  };
}

describe('summarizeStaleDockerSources', () => {
  it('ignores fresh linked agent timestamps when the docker source is stale and keeps the oldest reading per host', () => {
    const identities = buildDockerHostIdentities([]);
    const olderImage = makeDockerImage({
      id: 'img-1',
      sourceStatus: {
        docker: { status: 'stale', lastSeen: '2026-12-05T11:30:00.000Z' },
        agent: { status: 'online', lastSeen: '2026-12-05T11:59:50.000Z' },
      },
    });
    const newerImageSameHost = makeDockerImage({
      id: 'img-2',
      sourceStatus: {
        docker: { status: 'stale', lastSeen: '2026-12-05T11:45:00.000Z' },
        agent: { status: 'online', lastSeen: '2026-12-05T11:59:55.000Z' },
      },
    });
    const errorHostZeroTime = makeDockerImage({
      id: 'img-3',
      docker: { hostname: 'docker-2', hostSourceId: 'host-2' },
      health: {
        verdict: 'stale',
        reasons: [{ code: 'telemetry_stale', detail: '22m' }],
      },
      sourceStatus: {
        docker: { status: 'error', lastSeen: '0001-01-01T00:00:00Z', error: 'dial tcp timeout' },
      },
    });
    const freshImage = makeDockerImage({
      id: 'img-4',
      docker: { hostname: 'docker-3', hostSourceId: 'host-3' },
      sourceStatus: {
        docker: { status: 'online', lastSeen: '2026-12-05T11:59:50.000Z' },
      },
    });

    const summary = summarizeStaleDockerSources(
      [newerImageSameHost, errorHostZeroTime, freshImage, olderImage],
      identities,
    );

    expect(summary.staleCount).toBe(3);
    expect(summary.items).toEqual([
      {
        id: 'docker-2',
        name: 'docker-2',
        lastReadingMs: null,
        reportedAge: null,
      },
      {
        id: 'docker-1',
        name: 'docker-1',
        lastReadingMs: Date.parse('2026-12-05T11:30:00.000Z'),
        reportedAge: null,
      },
    ]);
  });

  it('keeps distinct stale hosts separate when they share a hostname', () => {
    const hostA = makeDockerHost({
      id: 'docker:host-a',
      name: 'edge-1',
      docker: { hostname: 'edge-1', hostSourceId: 'proxmox-lxc-docker:pve-a:node1:101' },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:40:00.000Z' } },
    });
    const hostB = makeDockerHost({
      id: 'docker:host-b',
      name: 'edge-1',
      docker: { hostname: 'edge-1', hostSourceId: 'proxmox-lxc-docker:pve-b:node2:202' },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:50:00.000Z' } },
    });
    const identities = buildDockerHostIdentities([hostA, hostB]);

    const summary = summarizeStaleDockerSources([hostB, hostA], identities);

    expect(summary.staleCount).toBe(2);
    expect(summary.items.map((item) => item.name)).toEqual(['edge-1 (pve-a)', 'edge-1 (pve-b)']);
  });
});

describe('Docker native table stale banners', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(FIXED_NOW);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('renders a live-ticking named stale banner on DockerImagesTable and updates with search filters', () => {
    const staleHosts = [
      makeDockerImage({
        id: 'img-1',
        name: 'postgres:16',
        docker: { hostname: 'alpha-host', hostSourceId: 'h-alpha', sizeBytes: 400_000_000 },
        sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:20:00.000Z' } },
      }),
      makeDockerImage({
        id: 'img-2',
        name: 'redis:7',
        docker: { hostname: 'beta-host', hostSourceId: 'h-beta', sizeBytes: 120_000_000 },
        sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:45:00.000Z' } },
      }),
      makeDockerImage({
        id: 'img-3',
        name: 'caddy:2',
        docker: { hostname: 'gamma-host', hostSourceId: 'h-gamma', sizeBytes: 80_000_000 },
        sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:50:00.000Z' } },
      }),
      makeDockerImage({
        id: 'img-4',
        name: 'grafana:11',
        docker: { hostname: 'delta-host', hostSourceId: 'h-delta', sizeBytes: 300_000_000 },
        sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:52:00.000Z' } },
      }),
      makeDockerImage({
        id: 'img-5',
        name: 'fresh-app:1.0',
        docker: { hostname: 'live-host', hostSourceId: 'h-live', sizeBytes: 50_000_000 },
        sourceStatus: { docker: { status: 'online', lastSeen: '2026-12-05T11:59:45.000Z' } },
      }),
    ];

    render(() => (
      <DockerImagesTable
        resources={staleHosts}
        emptyIcon={emptyIcon}
        emptyTitle="No images"
        emptyDescription="None"
      />
    ));

    const banner = screen.getByTestId('docker-images-stale-banner');
    expect(banner.getAttribute('role')).toBe('status');
    expect(banner.textContent).toContain('Some Docker image readings are stale.');

    const detail = screen.getByTestId('docker-images-stale-banner-detail');
    expect(detail.getAttribute('aria-live')).toBe('off');
    expect(detail.textContent).toBe(
      'Last Docker reading: alpha-host 40 mins ago, beta-host 15 mins ago, gamma-host 10 mins ago and 1 more host.',
    );

    vi.advanceTimersByTime(10 * 60 * 1000);
    expect(detail.textContent).toBe(
      'Last Docker reading: alpha-host 50 mins ago, beta-host 25 mins ago, gamma-host 20 mins ago and 1 more host.',
    );

    const searchInput = screen.getByPlaceholderText('Search image, host, or update state');
    fireEvent.input(searchInput, { target: { value: 'fresh-app' } });
    expect(screen.queryByTestId('docker-images-stale-banner')).toBeNull();
  });

  it('omits the banner on DockerImagesTable when all images are fresh', () => {
    render(() => (
      <DockerImagesTable
        resources={[
          makeDockerImage({
            sourceStatus: { docker: { status: 'online', lastSeen: '2026-12-05T11:59:50.000Z' } },
          }),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No images"
        emptyDescription="None"
      />
    ));

    expect(screen.queryByTestId('docker-images-stale-banner')).toBeNull();
  });

  it('names stale network hosts and stale attached-container hosts on DockerNetworksTable', () => {
    const staleNetwork = makeDockerNetwork({
      id: 'net-stale',
      name: 'media_net',
      docker: { hostname: 'media-host', hostSourceId: 'h-media', driver: 'bridge', scope: 'local' },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:42:00.000Z' } },
    });
    const freshOverlay = makeDockerNetwork({
      id: 'net-overlay',
      name: 'mesh_overlay',
      docker: {
        hostname: 'manager-1',
        hostSourceId: 'h-mgr',
        driver: 'overlay',
        scope: 'swarm',
        networkId: 'ov-1',
      },
      sourceStatus: { docker: { status: 'online', lastSeen: '2026-12-05T11:59:50.000Z' } },
    });
    const staleAttachedContainer = makeDockerContainer({
      id: 'ctr-worker',
      name: 'worker-api',
      docker: {
        hostname: 'worker-2',
        hostSourceId: 'h-worker',
        containerState: 'running',
        networks: [{ name: 'mesh_overlay', ipv4: '10.0.1.5' }],
      },
      relationships: [
        {
          type: 'attached_to',
          sourceId: 'ctr-worker',
          targetId: 'net-overlay',
          confidence: 1,
          active: true,
          discoverer: 'docker',
          observedAt: '2026-12-05T11:35:00.000Z',
          lastSeenAt: '2026-12-05T11:35:00.000Z',
        },
      ],
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:35:00.000Z' } },
    });

    render(() => (
      <DockerNetworksTable
        resources={[staleNetwork, freshOverlay]}
        relatedResources={[staleNetwork, freshOverlay, staleAttachedContainer]}
        emptyIcon={emptyIcon}
        emptyTitle="No networks"
        emptyDescription="None"
      />
    ));

    const banner = screen.getByTestId('docker-networks-stale-banner');
    expect(banner.getAttribute('role')).toBe('status');
    expect(banner.textContent).toContain('Some Docker network readings are stale.');
    expect(screen.getByTestId('docker-networks-stale-banner-detail').textContent).toBe(
      'Last Docker reading: worker-2 25 mins ago and media-host 18 mins ago.',
    );
  });

  it('renders a single Storage tab banner deduplicating hosts present in both Engine Storage Usage and Volumes while responding to shared filters', () => {
    const sharedHost = makeDockerHost({
      id: 'docker:h-shared',
      name: 'docker-eu-01',
      docker: {
        hostname: 'docker-eu-01',
        hostSourceId: 'h-shared',
        imagesUsage: {
          totalSizeBytes: 2_000_000_000,
          reclaimableBytes: 500_000_000,
          totalCount: 5,
          activeCount: 2,
        },
      },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T08:00:00.000Z' } },
    });
    const usageOnlyHost = makeDockerHost({
      id: 'docker:h-usage-only',
      name: 'docker-us-01',
      docker: {
        hostname: 'docker-us-01',
        hostSourceId: 'h-usage-only',
        imagesUsage: {
          totalSizeBytes: 1_500_000_000,
          reclaimableBytes: 0,
          totalCount: 3,
          activeCount: 3,
        },
      },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T10:00:00.000Z' } },
    });
    const liveHost = makeDockerHost({
      id: 'docker:h-live',
      name: 'docker-live-01',
      docker: {
        hostname: 'docker-live-01',
        hostSourceId: 'h-live',
        imagesUsage: {
          totalSizeBytes: 1_000_000_000,
          reclaimableBytes: 0,
          totalCount: 2,
          activeCount: 2,
        },
      },
      sourceStatus: { docker: { status: 'online', lastSeen: '2026-12-05T11:59:50.000Z' } },
    });
    const sharedHostVolume = makeDockerVolume({
      id: 'vol-shared',
      name: 'eu_pg_data',
      docker: {
        hostname: 'docker-eu-01',
        hostSourceId: 'h-shared',
        driver: 'local',
        scope: 'local',
        refCount: 1,
      },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T09:00:00.000Z' } },
    });
    const volumeOnlyStale = makeDockerVolume({
      id: 'vol-only',
      name: 'ap_archive_data',
      docker: {
        hostname: 'docker-ap-01',
        hostSourceId: 'h-vol-only',
        driver: 'local',
        scope: 'local',
        refCount: 0,
      },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:15:00.000Z' } },
    });
    const liveVolume = makeDockerVolume({
      id: 'vol-live',
      name: 'live_assets',
      docker: {
        hostname: 'docker-live-01',
        hostSourceId: 'h-live',
        driver: 'local',
        scope: 'local',
        refCount: 1,
      },
      sourceStatus: { docker: { status: 'online', lastSeen: '2026-12-05T11:59:50.000Z' } },
    });

    const identities = buildDockerHostIdentities([sharedHost, usageOnlyHost, liveHost]);
    const [search, setSearch] = createSignal('');
    const [storageFilter, setStorageFilter] = createSignal<DockerStorageFilter>('all');

    render(() => (
      <DockerHostIdentitiesProvider value={() => identities}>
        <DockerStorageUsageTable
          hosts={[sharedHost, usageOnlyHost, liveHost]}
          emptyIcon={emptyIcon}
          emptyTitle="No storage"
          emptyDescription="None"
          showToolbar={false}
          externalSearch={search}
          externalFilter={storageFilter}
        />
        <DockerVolumesTable
          resources={[sharedHostVolume, volumeOnlyStale, liveVolume]}
          emptyIcon={emptyIcon}
          emptyTitle="No volumes"
          emptyDescription="None"
          showToolbar={false}
          externalSearch={search}
          externalFilter={storageFilter}
        />
      </DockerHostIdentitiesProvider>
    ));

    // Exactly one banner covers both tables, deduplicating docker-eu-01 (keeping its older 4h reading)
    // while unioning usage-only docker-us-01 and volume-only docker-ap-01.
    const banners = screen.getAllByTestId('docker-storage-stale-banner');
    expect(banners).toHaveLength(1);
    expect(banners[0].getAttribute('role')).toBe('status');
    expect(banners[0].textContent).toContain('Some Docker storage readings are stale.');
    expect(banners[0].textContent).toContain('Disk usage, reclaimable space, and volume figures');

    const detail = screen.getByTestId('docker-storage-stale-banner-detail');
    expect(detail.getAttribute('aria-live')).toBe('off');
    expect(detail.textContent).toBe(
      'Last Docker reading: docker-eu-01 4 hours ago, docker-us-01 2 hours ago and docker-ap-01 45 mins ago.',
    );

    // Per-row stale cues remain intact on both tables.
    expect(document.querySelectorAll('[data-docker-stale="storage-usage"]')).toHaveLength(2);
    expect(document.querySelectorAll('[data-docker-stale="volume"]')).toHaveLength(2);

    // Shared search matching only a volume still keeps the single banner visible for that volume's host.
    setSearch('ap_archive_data');
    expect(screen.getAllByTestId('docker-storage-stale-banner')).toHaveLength(1);
    expect(screen.getByTestId('docker-storage-stale-banner-detail').textContent).toBe(
      'Last Docker reading: docker-ap-01 45 mins ago.',
    );

    // Shared status filter: Active excludes reclaimable host docker-eu-01 from usage,
    // but keeps its in-use volume eu_pg_data (3 hours ago) plus active host docker-us-01 (2 hours ago).
    setSearch('');
    setStorageFilter('active');
    expect(screen.getAllByTestId('docker-storage-stale-banner')).toHaveLength(1);
    expect(screen.getByTestId('docker-storage-stale-banner-detail').textContent).toBe(
      'Last Docker reading: docker-eu-01 3 hours ago and docker-us-01 2 hours ago.',
    );

    // Filtering to a healthy host hides the banner completely.
    setStorageFilter('all');
    setSearch('docker-live-01');
    expect(screen.queryByTestId('docker-storage-stale-banner')).toBeNull();
  });

  it('names qualified duplicate stale hosts in the unified Storage tab banner', () => {
    const hostA = makeDockerHost({
      id: 'docker:h-a',
      name: 'node-1',
      docker: {
        hostname: 'node-1',
        hostSourceId: 'proxmox-lxc-docker:pve-west:n1:101',
        imagesUsage: {
          totalSizeBytes: 2_000_000_000,
          reclaimableBytes: 500_000_000,
          totalCount: 5,
          activeCount: 2,
        },
      },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:46:00.000Z' } },
    });
    const hostB = makeDockerHost({
      id: 'docker:h-b',
      name: 'node-1',
      docker: {
        hostname: 'node-1',
        hostSourceId: 'proxmox-lxc-docker:pve-east:n2:202',
        imagesUsage: {
          totalSizeBytes: 1_000_000_000,
          reclaimableBytes: 0,
          totalCount: 2,
          activeCount: 2,
        },
      },
      sourceStatus: { docker: { status: 'online', lastSeen: '2026-12-05T11:59:50.000Z' } },
    });
    const volumeOnHostA = makeDockerVolume({
      id: 'vol-a',
      name: 'west_data',
      docker: {
        hostname: 'node-1',
        hostSourceId: 'proxmox-lxc-docker:pve-west:n1:101',
        driver: 'local',
        scope: 'local',
      },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:46:00.000Z' } },
    });
    const identities = buildDockerHostIdentities([hostA, hostB]);

    render(() => (
      <DockerHostIdentitiesProvider value={() => identities}>
        <DockerStorageUsageTable
          hosts={[hostA, hostB]}
          emptyIcon={emptyIcon}
          emptyTitle="No storage"
          emptyDescription="None"
          showToolbar={false}
        />
        <DockerVolumesTable
          resources={[volumeOnHostA]}
          emptyIcon={emptyIcon}
          emptyTitle="No volumes"
          emptyDescription="None"
          showToolbar={false}
        />
      </DockerHostIdentitiesProvider>
    ));

    expect(screen.getAllByTestId('docker-storage-stale-banner')).toHaveLength(1);
    expect(screen.getByTestId('docker-storage-stale-banner-detail').textContent).toBe(
      'Last Docker reading: node-1 (pve-west) 14 mins ago.',
    );
  });

  it('attributes engine usage warnings and search to Docker receipts, not linked machine health', () => {
    const agent = { status: 'stale', lastSeen: '2026-12-05T10:00:00.000Z' };
    const health: Resource['health'] = {
      verdict: 'stale',
      reasons: [{ code: 'telemetry_stale', detail: '2h' }],
    };
    const host = (name: string, docker?: { status: string; lastSeen?: string; error?: string }) => {
      const row = makeDockerHost({
        id: `docker:${name}`,
        name,
        health,
        sourceStatus: { agent, ...(docker ? { docker } : {}) },
      });
      return { ...row, docker: { ...row.docker, hostname: name, hostSourceId: name } };
    };
    render(() => (
      <DockerStorageUsageTable
        hosts={[
          host('edge-01', { status: 'online', lastSeen: '2026-12-05T11:59:55.000Z' }),
          host('store-02', { status: 'stale', lastSeen: '2026-12-05T11:42:00.000Z' }),
          host('unknown-03', { status: 'failed', error: 'Docker socket unavailable' }),
          host('legacy-04'),
        ]}
        emptyIcon={emptyIcon}
        emptyTitle="No storage"
        emptyDescription="None"
      />
    ));

    const collectionBanner = screen.getByTestId('docker-storage-collection-error-banner');
    expect(collectionBanner).toHaveTextContent('Some Docker storage collections failed.');
    expect(screen.getByTestId('docker-storage-collection-error-banner-detail')).toHaveTextContent(
      'unknown-03 (no reading time reported)',
    );

    const banner = screen.getByTestId('docker-storage-stale-banner-detail');
    expect(banner).not.toHaveTextContent('edge-01');
    expect(banner).not.toHaveTextContent('unknown-03');
    expect(banner).toHaveTextContent('store-02 18 mins ago');
    expect(banner).toHaveTextContent('legacy-04 2 hours ago');
    const open = (name: string) =>
      fireEvent.click(screen.getByRole('button', { name: new RegExp(`details for ${name}`, 'i') }));

    open('edge-01');
    expect(screen.queryByTestId('docker-stale-readings-notice')).not.toBeInTheDocument();
    expect(screen.getByTestId('docker-storage-detail')).toHaveTextContent('477 MB reclaimable');

    open('store-02');
    expect(screen.getByTestId('docker-stale-readings-notice')).toHaveTextContent(
      'No Docker report for 18m',
    );

    open('unknown-03');
    const failed = screen.getByTestId('docker-stale-readings-notice');
    expect(failed).toHaveTextContent('Collection error.');
    expect(failed).toHaveTextContent('Docker collection error');
    expect(failed).toHaveTextContent('Docker socket unavailable');
    expect(failed).not.toHaveTextContent('2h');

    const unknownRow = document.querySelector('[data-docker-storage-row="docker:unknown-03"]')!;
    const unknownCue = unknownRow.querySelector('[data-docker-stale="storage-usage"]')!;
    expect(unknownCue.textContent).toBe('Collection error');
    expect(unknownCue.parentElement).toHaveClass('flex-col', 'sm:flex-row');
    const storeRow = document.querySelector('[data-docker-storage-row="docker:store-02"]')!;
    expect(storeRow.querySelector('[data-docker-stale="storage-usage"]')).toHaveTextContent(
      'Stale data · 18m',
    );
    const freshStorageRow = document.querySelector('[data-docker-storage-row="docker:edge-01"]')!;
    expect(freshStorageRow.querySelector('[data-docker-stale="storage-usage"]')).toBeNull();
    expect(freshStorageRow.querySelector('.flex-col')).toBeNull();

    const search = screen.getByPlaceholderText('Search storage usage');
    fireEvent.input(search, { target: { value: 'collection error' } });
    expect(document.querySelector('[data-docker-storage-row="docker:unknown-03"]')).not.toBeNull();
    expect(document.querySelector('[data-docker-storage-row="docker:store-02"]')).toBeNull();
    expect(screen.queryByTestId('docker-storage-stale-banner')).not.toBeInTheDocument();
    expect(screen.getByTestId('docker-storage-collection-error-banner')).toBeInTheDocument();

    fireEvent.input(search, { target: { value: 'stale data' } });
    expect(document.querySelector('[data-docker-storage-row="docker:edge-01"]')).toBeNull();
    expect(document.querySelector('[data-docker-storage-row="docker:unknown-03"]')).toBeNull();
    expect(document.querySelector('[data-docker-storage-row="docker:store-02"]')).not.toBeNull();
    expect(screen.queryByTestId('docker-storage-collection-error-banner')).not.toBeInTheDocument();

    fireEvent.input(search, { target: { value: 'edge-01' } });
    expect(screen.queryByTestId('docker-storage-stale-banner')).not.toBeInTheDocument();
    expect(screen.queryByTestId('docker-storage-collection-error-banner')).not.toBeInTheDocument();
  });

  it('renders the Storage banner on DockerVolumesTable when no Engine Storage Usage table is mounted, with unnamed row fallback', () => {
    const staleNamedVolume = makeDockerVolume({
      id: 'vol-named',
      name: 'media_cache',
      docker: {
        hostname: 'storage-host',
        hostSourceId: 'h-store',
        driver: 'local',
        scope: 'local',
      },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:30:00.000Z' } },
    });
    const identities = buildDockerHostIdentities([]);
    const { unmount } = render(() => (
      <DockerHostIdentitiesProvider value={() => identities}>
        <DockerVolumesTable
          resources={[staleNamedVolume]}
          emptyIcon={emptyIcon}
          emptyTitle="No volumes"
          emptyDescription="None"
          showToolbar={false}
        />
      </DockerHostIdentitiesProvider>
    ));

    expect(screen.getAllByTestId('docker-storage-stale-banner')).toHaveLength(1);
    expect(screen.getByTestId('docker-storage-stale-banner').textContent).toContain(
      'Some Docker storage readings are stale.',
    );
    expect(screen.getByTestId('docker-storage-stale-banner-detail').textContent).toBe(
      'Last Docker reading: storage-host 30 mins ago.',
    );
    unmount();

    const unnamedStaleVolume = makeDockerVolume({
      id: 'vol-unnamed',
      name: 'orphan_vol',
      docker: { driver: 'local', scope: 'local' },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-12-05T11:30:00.000Z' } },
    });
    render(() => (
      <DockerVolumesTable
        resources={[unnamedStaleVolume]}
        emptyIcon={emptyIcon}
        emptyTitle="No volumes"
        emptyDescription="None"
      />
    ));

    expect(screen.getByTestId('docker-storage-stale-banner-detail').textContent).toBe(
      'Affected: 1 storage row.',
    );
  });

  it('ticks row stale cues, attachment states, and open drawer notices live across Docker tables while guarding zero-time', () => {
    const staleLastSeen = new Date(FIXED_NOW - 25 * 60_000).toISOString();
    const freshAgentLastSeen = new Date(FIXED_NOW - 5_000).toISOString();
    const staleSource = {
      docker: { status: 'stale', lastSeen: staleLastSeen },
      agent: { status: 'online', lastSeen: freshAgentLastSeen },
    };
    const zeroSource = {
      docker: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
    };
    const identities = buildDockerHostIdentities([]);

    // 1. Images table + open drawer notice
    const staleImg = makeDockerImage({
      id: 'img-tick',
      name: 'postgres:16',
      sourceStatus: staleSource,
    });
    const zeroImg = makeDockerImage({
      id: 'img-zero',
      name: 'alpine:3',
      docker: { hostname: 'docker-zero', hostSourceId: 'h-zero', sizeBytes: 10_000_000 },
      sourceStatus: zeroSource,
    });
    const { unmount: unmountImages } = render(() => (
      <DockerHostIdentitiesProvider value={() => identities}>
        <DockerImagesTable
          resources={[staleImg, zeroImg]}
          emptyIcon={emptyIcon}
          emptyTitle="No images"
          emptyDescription="None"
        />
      </DockerHostIdentitiesProvider>
    ));

    const staleImgRow = document.querySelector('[data-docker-image-row="img-tick"]')!;
    const zeroImgRow = document.querySelector('[data-docker-image-row="img-zero"]')!;
    expect(staleImgRow.querySelector('[data-docker-stale="image"]')).toHaveTextContent(
      'Stale data · 25m',
    );
    expect(zeroImgRow.querySelector('[data-docker-stale="image"]')?.textContent).toBe('Stale data');

    fireEvent.click(staleImgRow);
    const imgNotice = screen.getByTestId('docker-stale-readings-notice');
    expect(imgNotice.querySelector('[aria-live="off"]')).not.toBeNull();
    expect(imgNotice).toHaveTextContent('No Docker report for 25m');

    vi.advanceTimersByTime(60_000);
    expect(staleImgRow.querySelector('[data-docker-stale="image"]')).toHaveTextContent(
      'Stale data · 26m',
    );
    expect(imgNotice).toHaveTextContent('No Docker report for 26m');
    expect(zeroImgRow.querySelector('[data-docker-stale="image"]')?.textContent).toBe('Stale data');
    unmountImages();

    // 2. Networks table + expanded attachment cards (running-stale & unhealthy-stale)
    const staleNet = makeDockerNetwork({
      id: 'net-tick',
      name: 'billing_net',
      sourceStatus: staleSource,
    });
    const staleRunningCtr = makeDockerContainer({
      id: 'ctr-run-stale',
      name: 'billing-api',
      sourceStatus: staleSource,
      docker: {
        hostname: 'docker-1',
        hostSourceId: 'host-1',
        containerState: 'running',
        health: 'healthy',
        image: 'acme/api:1',
        networks: [{ name: 'billing_net', ipv4: '172.18.0.10' }],
      },
    });
    const staleUnhealthyCtr = makeDockerContainer({
      id: 'ctr-bad-stale',
      name: 'billing-worker',
      sourceStatus: staleSource,
      docker: {
        hostname: 'docker-1',
        hostSourceId: 'host-1',
        containerState: 'running',
        health: 'unhealthy',
        image: 'acme/worker:1',
        networks: [{ name: 'billing_net', ipv4: '172.18.0.11' }],
      },
    });
    const { unmount: unmountNetworks } = render(() => (
      <DockerHostIdentitiesProvider value={() => identities}>
        <DockerNetworksTable
          resources={[staleNet]}
          relatedResources={[staleNet, staleRunningCtr, staleUnhealthyCtr]}
          emptyIcon={emptyIcon}
          emptyTitle="No networks"
          emptyDescription="None"
        />
      </DockerHostIdentitiesProvider>
    ));

    const netRow = document.querySelector('[data-docker-network-row="net-tick"]')!;
    expect(netRow.querySelector('[data-docker-stale="network"]')).toHaveTextContent(
      'Stale data · 26m',
    );
    fireEvent.click(netRow);
    const netDetail = document.querySelector('[data-testid="docker-network-detail"]')!;
    expect(
      netDetail.querySelector('[data-testid="docker-stale-readings-notice"]'),
    ).toHaveTextContent('No Docker report for 26m');
    expect(netDetail.querySelector('[data-docker-attachment-state="warning"]')).toHaveTextContent(
      'Stale data · 26m',
    );
    expect(netDetail.querySelector('[data-docker-stale="network-attachment"]')).toHaveTextContent(
      'Stale data · 26m',
    );

    vi.advanceTimersByTime(60_000);
    expect(netRow.querySelector('[data-docker-stale="network"]')).toHaveTextContent(
      'Stale data · 27m',
    );
    expect(
      netDetail.querySelector('[data-testid="docker-stale-readings-notice"]'),
    ).toHaveTextContent('No Docker report for 27m');
    expect(netDetail.querySelector('[data-docker-attachment-state="warning"]')).toHaveTextContent(
      'Stale data · 27m',
    );
    expect(netDetail.querySelector('[data-docker-stale="network-attachment"]')).toHaveTextContent(
      'Stale data · 27m',
    );
    unmountNetworks();

    // 3. Swarm service row cue + open DockerNativeDetailPanel notice
    const staleSvc: Resource = {
      id: 'svc-tick',
      type: 'docker-service',
      name: 'payments-api',
      displayName: 'payments-api',
      platformId: 'host-1',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'online',
      lastSeen: FIXED_NOW,
      sourceStatus: staleSource,
      docker: {
        hostname: 'docker-1',
        hostSourceId: 'host-1',
        desiredTasks: 2,
        runningTasks: 2,
        mode: 'replicated',
        image: 'acme/payments:1',
      },
    };
    const { unmount: unmountServices } = render(() => (
      <DockerHostIdentitiesProvider value={() => identities}>
        <DockerServicesTable
          resources={[staleSvc]}
          emptyIcon={emptyIcon}
          emptyTitle="No services"
          emptyDescription="None"
        />
      </DockerHostIdentitiesProvider>
    ));

    const svcRow = document.querySelector('[data-docker-service-row="svc-tick"]')!;
    expect(svcRow.querySelector('[data-docker-stale="service"]')).toHaveTextContent(
      'Stale data · 27m',
    );
    fireEvent.click(svcRow);
    const svcNotice = screen.getByTestId('docker-stale-readings-notice');
    expect(svcNotice).toHaveTextContent('No Docker report for 27m');

    vi.advanceTimersByTime(60_000);
    expect(svcRow.querySelector('[data-docker-stale="service"]')).toHaveTextContent(
      'Stale data · 28m',
    );
    expect(svcNotice).toHaveTextContent('No Docker report for 28m');
    unmountServices();
  });

  it('splits collection-error banners from stale banners on Networks and Swarm and avoids duplicate cues on healthy collection-failed attachments', () => {
    const failedSource = {
      docker: {
        status: 'error',
        lastSeen: '2026-12-05T11:42:00.000Z',
        error: 'daemon socket timeout',
      },
    };
    const staleSource = {
      docker: { status: 'stale', lastSeen: '2026-12-05T11:30:00.000Z' },
    };
    const failedNet = makeDockerNetwork({
      id: 'net-err',
      name: 'payments_net',
      docker: {
        hostname: 'docker-err',
        hostSourceId: 'host-err',
        driver: 'bridge',
        scope: 'local',
        networkId: 'net-err',
      },
      sourceStatus: failedSource,
    });
    const staleNet = makeDockerNetwork({
      id: 'net-stale',
      name: 'batch_net',
      docker: {
        hostname: 'docker-stale',
        hostSourceId: 'host-stale',
        driver: 'bridge',
        scope: 'local',
        networkId: 'net-stale',
      },
      sourceStatus: staleSource,
    });
    const healthyFailedCtr = makeDockerContainer({
      id: 'ctr-ok-err',
      name: 'payments-api',
      sourceStatus: failedSource,
      docker: {
        hostname: 'docker-err',
        hostSourceId: 'host-err',
        containerState: 'running',
        health: 'healthy',
        image: 'acme/api:1',
        networks: [{ name: 'payments_net', ipv4: '172.18.0.10' }],
      },
    });
    const unhealthyFailedCtr = makeDockerContainer({
      id: 'ctr-bad-err',
      name: 'payments-worker',
      sourceStatus: failedSource,
      docker: {
        hostname: 'docker-err',
        hostSourceId: 'host-err',
        containerState: 'running',
        health: 'unhealthy',
        image: 'acme/worker:1',
        networks: [{ name: 'payments_net', ipv4: '172.18.0.11' }],
      },
    });
    const identities = buildDockerHostIdentities([]);
    const { unmount: unmountNet } = render(() => (
      <DockerHostIdentitiesProvider value={() => identities}>
        <DockerNetworksTable
          resources={[failedNet, staleNet]}
          relatedResources={[failedNet, staleNet, healthyFailedCtr, unhealthyFailedCtr]}
          emptyIcon={emptyIcon}
          emptyTitle="No networks"
          emptyDescription="None"
        />
      </DockerHostIdentitiesProvider>
    ));

    expect(screen.getByTestId('docker-networks-collection-error-banner')).toHaveTextContent(
      'Some Docker network collections failed.',
    );
    expect(screen.getByTestId('docker-networks-collection-error-banner-detail')).toHaveTextContent(
      'docker-err 18 mins ago',
    );
    expect(screen.getByTestId('docker-networks-stale-banner')).toHaveTextContent(
      'Some Docker network readings are stale.',
    );
    expect(screen.getByTestId('docker-networks-stale-banner-detail')).toHaveTextContent(
      'docker-stale 30 mins ago',
    );

    const errNetRow = document.querySelector('[data-docker-network-row="net-err"]')!;
    const errNetCue = errNetRow.querySelector('[data-docker-stale="network"]')!;
    expect(errNetCue).toHaveTextContent('Collection error · 18m');
    expect(errNetCue.parentElement).toHaveClass('flex-col', 'sm:flex-row');
    fireEvent.click(errNetRow);
    const detail = document.querySelector('[data-testid="docker-network-detail"]')!;
    expect(detail.querySelector('[data-testid="docker-stale-readings-notice"]')).toHaveTextContent(
      'Collection error. Docker collection error (last report 18m ago)',
    );
    // Healthy attachment uses Collection error · 18m as its status without duplicating next to the name.
    expect(detail.querySelector('[data-docker-attachment-state="warning"]')).toHaveTextContent(
      'Collection error · 18m',
    );
    // Only the unhealthy attachment shows the separate inline Collection error cue next to its name.
    const inlineAttachmentCues = detail.querySelectorAll(
      '[data-docker-stale="network-attachment"]',
    );
    expect(inlineAttachmentCues).toHaveLength(1);
    expect(inlineAttachmentCues[0]).toHaveTextContent('Collection error · 18m');

    vi.advanceTimersByTime(60_000);
    expect(errNetRow.querySelector('[data-docker-stale="network"]')).toHaveTextContent(
      'Collection error · 19m',
    );
    expect(detail.querySelector('[data-docker-attachment-state="warning"]')).toHaveTextContent(
      'Collection error · 19m',
    );
    unmountNet();

    const failedSvc: Resource = {
      id: 'svc-err',
      type: 'docker-service',
      name: 'ingress-api',
      displayName: 'ingress-api',
      platformId: 'host-err',
      platformType: 'docker',
      sourceType: 'agent',
      status: 'online',
      lastSeen: FIXED_NOW,
      sourceStatus: failedSource,
      docker: {
        hostname: 'docker-err',
        hostSourceId: 'host-err',
        desiredTasks: 2,
        runningTasks: 2,
        mode: 'replicated',
        image: 'acme/ingress:1',
      },
    };
    const { unmount: unmountSwarm } = render(() => (
      <DockerHostIdentitiesProvider value={() => identities}>
        <DockerServicesTable
          resources={[failedSvc]}
          emptyIcon={emptyIcon}
          emptyTitle="No services"
          emptyDescription="None"
        />
      </DockerHostIdentitiesProvider>
    ));
    expect(screen.getByTestId('docker-swarm-collection-error-banner')).toHaveTextContent(
      'Some Docker Swarm collections failed.',
    );
    expect(screen.queryByTestId('docker-swarm-stale-banner')).not.toBeInTheDocument();
    const failedSvcCue = document
      .querySelector('[data-docker-service-row="svc-err"]')!
      .querySelector('[data-docker-stale="service"]')!;
    expect(failedSvcCue).toHaveTextContent('Collection error · 19m');
    expect(failedSvcCue.parentElement).toHaveClass('flex-col', 'sm:flex-row');
    unmountSwarm();
  });
});
