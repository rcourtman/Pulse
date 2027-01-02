import { Route, Router } from '@solidjs/router';
import { cleanup, fireEvent, render, screen } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Resource } from '@/types/resource';
import { DockerApplications } from '../DockerApplications';
import { DockerHostIdentitiesProvider, buildDockerHostIdentities } from '../dockerHostIdentity';

vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({ activeAlerts: {} }),
}));

vi.mock('@/stores/alertsActivation', () => ({
  useAlertsActivation: () => ({
    detectionEnabled: () => true,
    getMetricThresholds: () => ({ warning: 80, critical: 85 }),
  }),
}));

const makeHost = (id: string, name: string): Resource => ({
  id,
  name,
  displayName: name,
  platformId: id,
  platformType: 'docker',
  sourceType: 'agent',
  status: 'online',
  type: 'agent',
  lastSeen: 1_700_000_000_000,
  docker: { hostname: name, hostSourceId: id },
});

const makeContainer = (overrides: Partial<Resource> & Pick<Resource, 'id' | 'name'>): Resource => ({
  displayName: overrides.name,
  platformId: 'host-1',
  platformType: 'docker',
  sourceType: 'agent',
  status: 'online',
  type: 'oci-container',
  lastSeen: 1_700_000_000_000,
  docker: {
    hostSourceId: 'host-1',
    hostname: 'ops-services-01',
    containerId: overrides.id,
    labels: {
      'com.docker.compose.project': 'document-ingest',
      'com.docker.compose.service': 'worker',
    },
  },
  ...overrides,
});

afterEach(() => {
  cleanup();
  // Filters live in the address, so they would carry into the next test.
  window.history.replaceState(null, '', '/');
});

describe('DockerApplications', () => {
  it('keeps a row and the focus on its link when a live update arrives', () => {
    const hosts = [makeHost('host-1', 'ops-services-01')];
    const [containers, setContainers] = createSignal([
      makeContainer({ id: 'c-1', name: 'ingest-worker' }),
    ]);
    render(() => (
      <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
        <Router>
          <Route
            path="*"
            component={() => (
              <DockerApplications hosts={hosts} containers={containers()} refresh={vi.fn()} />
            )}
          />
        </Router>
      </DockerHostIdentitiesProvider>
    ));

    const link = screen.getByRole('link', { name: 'document-ingest' });
    link.focus();
    setContainers([makeContainer({ id: 'c-1', name: 'ingest-worker', incidentCount: 1 })]);

    expect(screen.getByText('1 needs attention')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'document-ingest' })).toBe(link);
    expect(link).toHaveFocus();
  });

  it('renders a searchable, filterable Compose applications table with status dots and attention pills', () => {
    const hosts = [makeHost('host-1', 'ops-services-01')];
    const containers = [
      makeContainer({
        id: 'c-1',
        name: 'ingest-worker',
        status: 'degraded',
        docker: {
          hostSourceId: 'host-1',
          hostname: 'ops-services-01',
          containerId: 'c-1',
          labels: {
            'com.docker.compose.project': 'document-ingest',
            'com.docker.compose.service': 'worker',
          },
        },
      }),
      makeContainer({
        id: 'c-2',
        name: 'proxy-web',
        status: 'online',
        docker: {
          hostSourceId: 'host-1',
          hostname: 'ops-services-01',
          containerId: 'c-2',
          labels: {
            'com.docker.compose.project': 'edge-proxy-01',
            'com.docker.compose.service': 'proxy',
          },
        },
      }),
    ];

    render(() => (
      <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
        <Router>
          <Route
            path="*"
            component={() => (
              <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
            )}
          />
        </Router>
      </DockerHostIdentitiesProvider>
    ));

    expect(screen.getByText('Compose applications')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('Search Compose applications or hosts')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Attention,\s*1$/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Running normally,\s*1$/i })).toBeInTheDocument();
    expect(screen.getByText('1 needs attention')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /^Attention,\s*1$/i }));
    expect(screen.getByText('document-ingest')).toBeInTheDocument();
    expect(screen.queryByText('edge-proxy-01')).toBeNull();
    const appLink = screen.getByRole('link', { name: 'document-ingest' });
    expect(appLink).toHaveClass(
      'hover:text-blue-600',
      'dark:hover:text-blue-400',
      'focus-visible:outline-blue-500',
    );
    expect(appLink).not.toHaveClass('hover:text-primary');
  });

  it('keeps stopped, paused and unknown projects out of Running normally until every container reports running', () => {
    const hosts = [makeHost('host-1', 'ops-services-01')];
    const inProject = (project: string, id: string, status: Resource['status'], health?: string) =>
      makeContainer({
        id,
        name: id,
        status,
        docker: {
          hostSourceId: 'host-1',
          containerId: id,
          health,
          labels: {
            'com.docker.compose.project': project,
            'com.docker.compose.service': id,
          },
        },
      });

    const [containers, setContainers] = createSignal([
      inProject('mixed', 'api', 'online', 'healthy'),
      inProject('mixed', 'queue', 'unknown'),
      inProject('idle', 'batch', 'stopped'),
      inProject('idle', 'worker', 'paused'),
      inProject('running', 'web', 'online'),
      inProject('healthy', 'proxy', 'online', 'healthy'),
    ]);

    render(() => (
      <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
        <Router>
          <Route
            path="*"
            component={() => (
              <DockerApplications hosts={hosts} containers={containers()} refresh={vi.fn()} />
            )}
          />
        </Router>
      </DockerHostIdentitiesProvider>
    ));

    const row = (project: string) =>
      document.querySelector(`[data-docker-application-row="${project}"]`);
    const status = (project: string) => row(project)?.querySelector('td:nth-child(5)');
    expect(status('mixed')).toHaveTextContent('Not all running');
    expect(status('idle')).toHaveTextContent('Not all running');
    expect(status('running')).toHaveTextContent('Running');
    expect(status('running')).not.toHaveTextContent('Healthy');
    expect(status('healthy')).toHaveTextContent('Healthy');
    fireEvent.click(screen.getByRole('button', { name: /^Running normally,\s*2$/i }));
    expect(row('idle')).toBeNull();
    expect(row('mixed')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: /^Not all running,\s*2$/i }));
    expect(row('idle')).toBeInTheDocument();
    expect(row('mixed')).toBeInTheDocument();
    expect(row('healthy')).toBeNull();

    setContainers((current) =>
      current.map((container) =>
        container.id === 'queue' ? { ...container, status: 'online' } : container,
      ),
    );
    expect(row('mixed')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /^Running normally,\s*3$/i }));
    expect(status('mixed')).toHaveTextContent('Running');
  });

  it('highlights failing HTTP service checks in the application detail view', () => {
    const hosts = [makeHost('host-1', 'ops-services-01')];
    const containers = [
      makeContainer({
        id: 'c-1',
        name: 'ingest-api',
        status: 'degraded',
        availabilityChecks: [
          {
            targetId: 'chk-1',
            name: 'Ingest health',
            protocol: 'http',
            address: 'http://ingest.local/health',
            enabled: true,
            available: false,
            applicationOutcome: 'failed',
            applicationStatusCode: 503,
            correlationState: 'attached',
            lastChecked: new Date(Date.now() - 14_000).toISOString(),
          },
        ],
      }),
    ];

    window.history.replaceState(
      {},
      '',
      '/docker/applications?runtime=host-1&project=document-ingest',
    );
    render(() => (
      <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
        <Router>
          <Route
            path="*"
            component={() => (
              <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
            )}
          />
        </Router>
      </DockerHostIdentitiesProvider>
    ));

    const result = document.querySelector('[data-endpoint-check-result]');
    expect(result).not.toBeNull();
    expect(result?.className).toContain('bg-red-100');
  });

  it('classifies stale Compose applications under Attention, renders Stale data, and warns in detail view', () => {
    window.history.replaceState({}, '', '/docker/applications');
    const staleHost: Resource = {
      ...makeHost('host-stale', 'ops-stale-01'),
      status: 'warning',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '18m' }] },
      sourceStatus: {
        docker: { status: 'stale', lastSeen: new Date(Date.now() - 18 * 60_000).toISOString() },
      },
    };
    const freshHost = makeHost('host-fresh', 'ops-fresh-01');
    const hosts = [staleHost, freshHost];
    const containers = [
      makeContainer({
        id: 'c-stale-ok',
        name: 'billing-web',
        status: 'online',
        docker: {
          hostSourceId: 'host-stale',
          hostname: 'ops-stale-01',
          containerId: 'c-stale-ok',
          containerState: 'running',
          labels: {
            'com.docker.compose.project': 'billing-stack',
            'com.docker.compose.service': 'web',
          },
        },
      }),
      makeContainer({
        id: 'c-stale-bad',
        name: 'jobs-worker',
        status: 'degraded',
        docker: {
          hostSourceId: 'host-stale',
          hostname: 'ops-stale-01',
          containerId: 'c-stale-bad',
          containerState: 'restarting',
          labels: {
            'com.docker.compose.project': 'jobs-stack',
            'com.docker.compose.service': 'worker',
          },
        },
      }),
      makeContainer({
        id: 'c-fresh-ok',
        name: 'proxy-web',
        status: 'online',
        docker: {
          hostSourceId: 'host-fresh',
          hostname: 'ops-fresh-01',
          containerId: 'c-fresh-ok',
          containerState: 'running',
          labels: {
            'com.docker.compose.project': 'edge-proxy',
            'com.docker.compose.service': 'proxy',
          },
        },
      }),
    ];

    render(() => (
      <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
        <Router>
          <Route
            path="*"
            component={() => (
              <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
            )}
          />
        </Router>
      </DockerHostIdentitiesProvider>
    ));

    // Both the failing stale app and the otherwise-healthy stale app sit under Attention.
    expect(screen.getByRole('button', { name: /^Attention,\s*2$/i })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /^Running normally,\s*1$/i })).toBeInTheDocument();

    const billingRow = document.querySelector('[data-docker-application-row="billing-stack"]')!;
    expect(billingRow.querySelector('[data-docker-application-stale-pill]')).toHaveTextContent(
      'Stale data',
    );
    expect(billingRow.textContent).not.toContain('Healthy');

    // A stale app that also has a failing container keeps its attention pill and shows Stale data.
    const jobsRow = document.querySelector('[data-docker-application-row="jobs-stack"]')!;
    expect(jobsRow.querySelector('[data-docker-application-attention-pill]')).toHaveTextContent(
      '1 needs attention',
    );
    expect(jobsRow.querySelector('[data-docker-stale="application"]')).toHaveTextContent(
      'Stale data',
    );

    // Top-level stale notice warns when displayed applications carry stale Docker readings.
    const tableStaleNotice = screen.getByTestId('docker-applications-stale-notice');
    expect(tableStaleNotice).toHaveAttribute('role', 'status');
    expect(tableStaleNotice).toHaveTextContent('Some Compose application readings are stale.');
    expect(tableStaleNotice).toHaveTextContent(
      'Affected service, container, and status figures reflect the last successful Docker report, not current conditions.',
    );

    // Filtering by Attention keeps the stale notice visible.
    fireEvent.click(screen.getByRole('button', { name: /^Attention,\s*2$/i }));
    expect(screen.getByTestId('docker-applications-stale-notice')).toBeInTheDocument();

    // Filtering for normal operation shows only the fresh app and hides the stale notice.
    fireEvent.click(screen.getByRole('button', { name: /^Running normally,\s*1$/i }));
    expect(screen.getByText('edge-proxy')).toBeInTheDocument();
    expect(screen.queryByText('billing-stack')).toBeNull();
    expect(screen.queryByText('jobs-stack')).toBeNull();
    expect(screen.queryByTestId('docker-applications-stale-notice')).toBeNull();

    // Switching back to All and narrowing search to a fresh app hides the stale notice.
    fireEvent.click(screen.getByRole('button', { name: /^All,\s*3$/i }));
    expect(screen.getByTestId('docker-applications-stale-notice')).toBeInTheDocument();
    const searchInput = screen.getByPlaceholderText('Search Compose applications or hosts');
    fireEvent.input(searchInput, { target: { value: 'edge-proxy' } });
    expect(screen.queryByTestId('docker-applications-stale-notice')).toBeNull();
    fireEvent.input(searchInput, { target: { value: 'billing-stack' } });
    expect(screen.getByTestId('docker-applications-stale-notice')).toBeInTheDocument();

    cleanup();
    window.history.replaceState(
      {},
      '',
      '/docker/applications?runtime=host-stale&project=billing-stack',
    );
    render(() => (
      <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
        <Router>
          <Route
            path="*"
            component={() => (
              <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
            )}
          />
        </Router>
      </DockerHostIdentitiesProvider>
    ));

    const notice = screen.getByTestId('docker-application-stale-notice');
    expect(notice).toHaveTextContent('Stale data.');
    expect(notice).toHaveTextContent('No Docker report for 18m');

    const backLink = screen.getByRole('link', { name: 'All applications' });
    expect(backLink).toHaveClass(
      'text-blue-600',
      'dark:text-blue-400',
      'focus-visible:outline-blue-500',
    );
    expect(backLink).not.toHaveClass('text-primary');

    cleanup();
    window.history.replaceState({}, '', '/docker/applications?runtime=host-stale&project=missing');
    render(() => (
      <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
        <Router>
          <Route
            path="*"
            component={() => (
              <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
            )}
          />
        </Router>
      </DockerHostIdentitiesProvider>
    ));

    const missingBackLink = screen.getByRole('link', { name: 'All applications' });
    expect(missingBackLink).toHaveClass(
      'text-blue-600',
      'dark:text-blue-400',
      'focus-visible:outline-blue-500',
    );
    expect(missingBackLink).not.toHaveClass('text-primary');
  });

  it('omits the top-level stale notice when all Compose applications are current and clears on live recovery', () => {
    window.history.replaceState({}, '', '/docker/applications');
    const staleHost: Resource = {
      ...makeHost('host-live', 'ops-live-01'),
      status: 'warning',
      health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '12m' }] },
      sourceStatus: { docker: { status: 'stale', lastSeen: '2026-11-27T10:00:00Z' } },
    };
    const freshHost = makeHost('host-live', 'ops-live-01');
    const [hosts, setHosts] = createSignal<Resource[]>([staleHost]);
    const containers = [
      makeContainer({
        id: 'c-live-ok',
        name: 'billing-web',
        status: 'online',
        docker: {
          hostSourceId: 'host-live',
          hostname: 'ops-live-01',
          containerId: 'c-live-ok',
          containerState: 'running',
          labels: {
            'com.docker.compose.project': 'billing-stack',
            'com.docker.compose.service': 'web',
          },
        },
      }),
    ];

    render(() => (
      <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts())}>
        <Router>
          <Route
            path="*"
            component={() => (
              <DockerApplications hosts={hosts()} containers={containers} refresh={vi.fn()} />
            )}
          />
        </Router>
      </DockerHostIdentitiesProvider>
    ));

    expect(screen.getByTestId('docker-applications-stale-notice')).toBeInTheDocument();

    setHosts([freshHost]);
    expect(screen.queryByTestId('docker-applications-stale-notice')).toBeNull();
  });

  it('qualifies stale, freshness-unknown, and indeterminate service checks without false green and clears on recovery', () => {
    const fixedNowMs = Date.parse('2026-12-03T12:00:00Z');
    vi.useFakeTimers();
    vi.setSystemTime(fixedNowMs);
    try {
      window.history.replaceState(
        {},
        '',
        '/docker/applications?runtime=host-1&project=document-ingest',
      );
      const hosts = [makeHost('host-1', 'ops-services-01')];
      const [containers, setContainers] = createSignal<Resource[]>([
        makeContainer({
          id: 'c-1',
          name: 'ingest-api',
          status: 'online',
          availabilityChecks: [
            {
              targetId: 'chk-stale-pass',
              name: 'API health',
              protocol: 'http',
              address: 'http://ingest-api.local:8080',
              path: '/health',
              enabled: true,
              available: true,
              latencyMillis: 24,
              pollIntervalSeconds: 60,
              correlationState: 'attached',
              lastChecked: '2026-12-03T11:42:00Z',
            },
            {
              targetId: 'chk-unknown-freshness',
              name: 'Worker metrics',
              protocol: 'http',
              address: 'http://ingest-worker.local:9090',
              path: '/metrics',
              enabled: true,
              available: true,
              latencyMillis: 11,
              correlationState: 'attached',
              lastChecked: '2026-12-03T11:52:00Z',
            },
            {
              targetId: 'chk-indeterminate',
              name: 'Syslog ingest',
              protocol: 'udp',
              address: 'syslog.local',
              port: 514,
              enabled: true,
              available: true,
              probeOutcome: 'indeterminate',
              pollIntervalSeconds: 60,
              correlationState: 'attached',
              lastChecked: '2026-12-03T11:59:35Z',
            },
            {
              targetId: 'chk-disagreed',
              name: 'Multi-region edge',
              protocol: 'http',
              address: 'http://edge.local',
              path: '/ready',
              enabled: true,
              available: true,
              aggregateState: 'degraded',
              disagreement: true,
              latencyMillis: 31,
              pollIntervalSeconds: 60,
              correlationState: 'attached',
              lastChecked: '2026-12-03T11:59:40Z',
            },
            {
              targetId: 'chk-stale-fail',
              name: 'Queue gateway',
              protocol: 'http',
              address: 'http://ingest-queue.local',
              path: '/ready',
              enabled: true,
              available: false,
              applicationOutcome: 'failed',
              applicationStatusCode: 503,
              lastError: 'HTTP 503 Service Unavailable',
              pollIntervalSeconds: 60,
              correlationState: 'attached',
              lastChecked: '2026-12-03T11:40:00Z',
            },
            {
              targetId: 'chk-fresh-pass',
              name: 'Webhook listener',
              protocol: 'http',
              address: 'http://ingest-hook.local',
              path: '/ping',
              enabled: true,
              available: true,
              latencyMillis: 18,
              pollIntervalSeconds: 60,
              correlationState: 'attached',
              lastChecked: '2026-12-03T11:59:38Z',
            },
            {
              targetId: 'chk-unchecked',
              name: 'Pending endpoint',
              protocol: 'http',
              address: 'http://ingest-pending.local',
              path: '/status',
              enabled: true,
              correlationState: 'attached',
            },
            {
              targetId: 'chk-disabled',
              name: 'Admin endpoint',
              protocol: 'http',
              address: 'http://ingest-admin.local',
              path: '/status',
              enabled: false,
              available: true,
              pollIntervalSeconds: 60,
              correlationState: 'attached',
              lastChecked: '2026-12-03T11:30:00Z',
            },
          ],
        }),
      ]);

      render(() => (
        <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
          <Router>
            <Route
              path="*"
              component={() => (
                <DockerApplications hosts={hosts} containers={containers()} refresh={vi.fn()} />
              )}
            />
          </Router>
        </DockerHostIdentitiesProvider>
      ));

      const row = (id: string) => document.querySelector(`[data-endpoint-check-row="${id}"]`)!;
      const dot = (id: string) => row(id).querySelector('span[aria-hidden="true"]')!;
      const result = (id: string) => row(id).querySelector('[data-endpoint-check-result]')!;
      const cue = (id: string) => row(id).querySelector('[data-endpoint-check-attention-cue]');

      // Stale passing check: amber dot + amber latency (not green) + amber Stale reading cue.
      expect(dot('chk-stale-pass').className).toContain('bg-amber-500');
      expect(dot('chk-stale-pass').className).not.toContain('bg-emerald-500');
      expect(result('chk-stale-pass')).toHaveTextContent('/health: 24 ms');
      expect(result('chk-stale-pass').className).toContain('text-amber-700');
      expect(cue('chk-stale-pass')).toHaveAttribute('data-endpoint-check-attention-cue', 'stale');
      expect(cue('chk-stale-pass')).toHaveTextContent('Stale reading');
      expect(cue('chk-stale-pass')?.className).toContain('text-amber-700');

      // Freshness-unknown prior check: amber dot + amber latency (not emerald) + Freshness unknown cue.
      expect(dot('chk-unknown-freshness').className).toContain('bg-amber-500');
      expect(result('chk-unknown-freshness')).toHaveTextContent('/metrics: 11 ms');
      expect(result('chk-unknown-freshness').className).toContain('text-amber-700');
      expect(result('chk-unknown-freshness').className).not.toContain('text-emerald-700');
      expect(cue('chk-unknown-freshness')).toHaveAttribute(
        'data-endpoint-check-attention-cue',
        'freshness-unknown',
      );
      expect(cue('chk-unknown-freshness')).toHaveTextContent('Freshness unknown');

      // Indeterminate UDP probe and degraded multi-location check: amber dot + amber pill.
      expect(dot('chk-indeterminate').className).toContain('bg-amber-500');
      expect(result('chk-indeterminate')).toHaveTextContent('open or filtered');
      expect(result('chk-indeterminate').className).toContain('bg-amber-100');
      expect(cue('chk-indeterminate')).toBeNull();

      expect(dot('chk-disagreed').className).toContain('bg-amber-500');
      expect(result('chk-disagreed').className).toContain('bg-amber-100');

      // Stale failing check: danger stays ahead of staleness while keeping the Stale reading cue.
      expect(dot('chk-stale-fail').className).toContain('bg-red-500');
      expect(result('chk-stale-fail').className).toContain('bg-red-100');
      expect(cue('chk-stale-fail')).toHaveTextContent('Stale reading');

      // Fresh passing control: stays green with no cue.
      expect(dot('chk-fresh-pass').className).toContain('bg-emerald-500');
      expect(result('chk-fresh-pass').className).toContain('text-emerald-700');
      expect(cue('chk-fresh-pass')).toBeNull();

      // Unchecked and disabled controls: stay muted with no cue.
      expect(dot('chk-unchecked').className).toContain('bg-slate-400');
      expect(result('chk-unchecked')).toHaveTextContent('not checked');
      expect(cue('chk-unchecked')).toBeNull();

      expect(dot('chk-disabled').className).toContain('bg-slate-400');
      expect(result('chk-disabled')).toHaveTextContent('Disabled');
      expect(cue('chk-disabled')).toBeNull();

      // Live recovery: updating lastChecked clears the stale cue and restores green.
      setContainers((current) =>
        current.map((container) => ({
          ...container,
          availabilityChecks: container.availabilityChecks?.map((check) =>
            check.targetId === 'chk-stale-pass'
              ? { ...check, lastChecked: '2026-12-03T11:59:45Z' }
              : check,
          ),
        })),
      );
      expect(dot('chk-stale-pass').className).toContain('bg-emerald-500');
      expect(result('chk-stale-pass').className).toContain('text-emerald-700');
      expect(cue('chk-stale-pass')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('names up to three stale Docker hosts longest silence first, ignores online linked agent lastSeen and zero-time, deduplicates apps per host, and updates with filters', async () => {
    const fixedNowMs = Date.parse('2026-12-05T08:00:00Z');
    vi.useFakeTimers();
    vi.setSystemTime(fixedNowMs);
    try {
      window.history.replaceState({}, '', '/docker/applications');

      const hosts: Resource[] = [
        // Longest silence: 2h ago on docker source; linked agent is still online 10s ago and must be ignored.
        {
          ...makeHost('host-edge', 'docker-edge'),
          lastSeen: fixedNowMs - 10_000,
          sourceStatus: {
            docker: { status: 'stale', lastSeen: '2026-12-05T06:00:00Z' },
            agent: { status: 'online', lastSeen: '2026-12-05T07:59:50Z' },
          },
        },
        // Second silence: 45m ago, explicit collection error, running two Compose apps (must deduplicate to one host entry in the collection-error banner).
        {
          ...makeHost('host-prod', 'docker-prod'),
          sourceStatus: {
            docker: { status: 'error', error: 'daemon timeout', lastSeen: '2026-12-05T07:15:00Z' },
          },
        },
        // Quiet stale host: 50m ago.
        {
          ...makeHost('host-stage', 'docker-stage'),
          sourceStatus: {
            docker: { status: 'stale', lastSeen: '2026-12-05T07:10:00Z' },
          },
        },
        // Third quiet silence: 18m ago.
        {
          ...makeHost('host-lab', 'docker-lab'),
          sourceStatus: {
            docker: { status: 'stale', lastSeen: '2026-12-05T07:42:00Z' },
          },
        },
        // Fourth stale host: Go zero-time with backend telemetry_stale age fallback (counts as "+1 more host").
        {
          ...makeHost('host-backup', 'docker-backup'),
          sourceStatus: {
            docker: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
          },
          health: {
            verdict: 'stale',
            reasons: [{ code: 'telemetry_stale', detail: '22m' }],
          },
        },
        // Fresh host must never appear in the stale host detail line.
        {
          ...makeHost('host-fresh', 'docker-fresh'),
          sourceStatus: {
            docker: { status: 'online', lastSeen: '2026-12-05T07:59:45Z' },
          },
        },
      ];

      const containers: Resource[] = [
        makeContainer({
          id: 'c-edge-1',
          name: 'edge-proxy',
          docker: {
            hostSourceId: 'host-edge',
            hostname: 'docker-edge',
            containerId: 'c-edge-1',
            containerState: 'running',
            labels: {
              'com.docker.compose.project': 'edge-ingress',
              'com.docker.compose.service': 'proxy',
            },
          },
        }),
        makeContainer({
          id: 'c-prod-1',
          name: 'prod-media',
          docker: {
            hostSourceId: 'host-prod',
            hostname: 'docker-prod',
            containerId: 'c-prod-1',
            containerState: 'running',
            labels: {
              'com.docker.compose.project': 'media-stack',
              'com.docker.compose.service': 'app',
            },
          },
        }),
        makeContainer({
          id: 'c-prod-2',
          name: 'prod-metrics',
          docker: {
            hostSourceId: 'host-prod',
            hostname: 'docker-prod',
            containerId: 'c-prod-2',
            containerState: 'running',
            labels: {
              'com.docker.compose.project': 'metrics-stack',
              'com.docker.compose.service': 'prom',
            },
          },
        }),
        makeContainer({
          id: 'c-stage-1',
          name: 'stage-app',
          docker: {
            hostSourceId: 'host-stage',
            hostname: 'docker-stage',
            containerId: 'c-stage-1',
            containerState: 'running',
            labels: {
              'com.docker.compose.project': 'stage-stack',
              'com.docker.compose.service': 'app',
            },
          },
        }),
        makeContainer({
          id: 'c-lab-1',
          name: 'lab-app',
          docker: {
            hostSourceId: 'host-lab',
            hostname: 'docker-lab',
            containerId: 'c-lab-1',
            containerState: 'running',
            labels: {
              'com.docker.compose.project': 'lab-stack',
              'com.docker.compose.service': 'web',
            },
          },
        }),
        makeContainer({
          id: 'c-backup-1',
          name: 'backup-worker',
          docker: {
            hostSourceId: 'host-backup',
            hostname: 'docker-backup',
            containerId: 'c-backup-1',
            containerState: 'running',
            labels: {
              'com.docker.compose.project': 'backup-stack',
              'com.docker.compose.service': 'worker',
            },
          },
        }),
        makeContainer({
          id: 'c-fresh-1',
          name: 'fresh-web',
          docker: {
            hostSourceId: 'host-fresh',
            hostname: 'docker-fresh',
            containerId: 'c-fresh-1',
            containerState: 'running',
            labels: {
              'com.docker.compose.project': 'fresh-stack',
              'com.docker.compose.service': 'web',
            },
          },
        }),
      ];

      render(() => (
        <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
          <Router>
            <Route
              path="*"
              component={() => (
                <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
              )}
            />
          </Router>
        </DockerHostIdentitiesProvider>
      ));

      const collectionBanner = screen.getByTestId('docker-applications-collection-error-notice');
      expect(collectionBanner).toHaveTextContent('Some Compose application collections failed.');
      const collectionDetail = screen.getByTestId(
        'docker-applications-collection-error-notice-detail',
      );
      expect(collectionDetail).toHaveAttribute('aria-live', 'off');
      expect(collectionDetail).toHaveTextContent('Last Docker reading: docker-prod 45 mins ago.');

      const detail = screen.getByTestId('docker-applications-stale-notice-detail');
      expect(detail).toHaveAttribute('aria-live', 'off');
      expect(detail).toHaveTextContent(
        'Last Docker reading: docker-edge 2 hours ago, docker-stage 50 mins ago, docker-backup (no report for 22m) and 1 more host.',
      );

      // Collection-errored Compose rows show Collection error pills rather than Stale data.
      const mediaRow = document.querySelector('[data-docker-application-row="media-stack"]')!;
      expect(mediaRow.querySelector('[data-docker-application-stale-pill]')).toHaveTextContent(
        'Collection error · 45m',
      );
      const edgeRow = document.querySelector('[data-docker-application-row="edge-ingress"]')!;
      expect(edgeRow.querySelector('[data-docker-application-stale-pill]')).toHaveTextContent(
        'Stale data · 2h',
      );

      // Narrowing search to the Go-zero-time host shows its telemetry_stale age fallback and hides the collection-error banner.
      const searchInput = screen.getByPlaceholderText('Search Compose applications or hosts');
      fireEvent.input(searchInput, { target: { value: 'backup-stack' } });
      expect(screen.queryByTestId('docker-applications-collection-error-notice')).toBeNull();
      expect(screen.getByTestId('docker-applications-stale-notice-detail')).toHaveTextContent(
        'Last Docker reading: docker-backup (no report for 22m).',
      );

      // Narrowing search to "collection error" shows only collection-failed stacks and hides the quiet stale banner.
      fireEvent.input(searchInput, { target: { value: 'collection error' } });
      expect(screen.getByTestId('docker-applications-collection-error-notice')).toBeInTheDocument();
      expect(screen.queryByTestId('docker-applications-stale-notice')).toBeNull();
      expect(document.querySelector('[data-docker-application-row="media-stack"]')).not.toBeNull();
      expect(document.querySelector('[data-docker-application-row="edge-ingress"]')).toBeNull();

      // Narrowing to the fresh stack hides both banners completely.
      fireEvent.input(searchInput, { target: { value: 'fresh-stack' } });
      expect(screen.queryByTestId('docker-applications-collection-error-notice')).toBeNull();
      expect(screen.queryByTestId('docker-applications-stale-notice')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('ticks stale Compose application pills, cues, and open detail notices live while guarding Go zero-time', () => {
    vi.useFakeTimers();
    try {
      const now = Date.parse('2026-12-06T12:00:00.000Z');
      vi.setSystemTime(now);
      window.history.replaceState({}, '', '/docker/applications');

      const prodHost: Resource = {
        ...makeHost('host-prod', 'docker-prod-01'),
        sourceStatus: {
          docker: { status: 'stale', lastSeen: new Date(now - 25 * 60_000).toISOString() },
          agent: { status: 'online', lastSeen: new Date(now - 5_000).toISOString() },
        },
      };
      const edgeHost: Resource = {
        ...makeHost('host-edge', 'docker-edge-01'),
        health: { verdict: 'stale', reasons: [{ code: 'telemetry_stale', detail: '12m' }] },
        sourceStatus: {
          docker: { status: 'stale', lastSeen: new Date(now - 12 * 60_000).toISOString() },
        },
      };
      const zeroHost: Resource = {
        ...makeHost('host-zero', 'docker-dr-01'),
        sourceStatus: {
          docker: { status: 'stale', lastSeen: '0001-01-01T00:00:00Z' },
        },
      };
      const hosts = [prodHost, edgeHost, zeroHost];
      const containers = [
        makeContainer({
          id: 'c-prod',
          name: 'billing-web',
          docker: {
            hostSourceId: 'host-prod',
            hostname: 'docker-prod-01',
            containerId: 'c-prod',
            containerState: 'running',
            labels: {
              'com.docker.compose.project': 'billing-stack',
              'com.docker.compose.service': 'web',
            },
          },
        }),
        makeContainer({
          id: 'c-edge',
          name: 'jobs-worker',
          status: 'degraded',
          docker: {
            hostSourceId: 'host-edge',
            hostname: 'docker-edge-01',
            containerId: 'c-edge',
            containerState: 'restarting',
            labels: {
              'com.docker.compose.project': 'jobs-stack',
              'com.docker.compose.service': 'worker',
            },
          },
        }),
        makeContainer({
          id: 'c-zero',
          name: 'dr-sync',
          docker: {
            hostSourceId: 'host-zero',
            hostname: 'docker-dr-01',
            containerId: 'c-zero',
            containerState: 'running',
            labels: {
              'com.docker.compose.project': 'dr-stack',
              'com.docker.compose.service': 'sync',
            },
          },
        }),
      ];

      render(() => (
        <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
          <Router>
            <Route
              path="*"
              component={() => (
                <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
              )}
            />
          </Router>
        </DockerHostIdentitiesProvider>
      ));

      const billingPill = document.querySelector(
        '[data-docker-application-row="billing-stack"] [data-docker-application-stale-pill]',
      )!;
      const jobsCue = document.querySelector(
        '[data-docker-application-row="jobs-stack"] [data-docker-stale="application"]',
      )!;
      const zeroPill = document.querySelector(
        '[data-docker-application-row="dr-stack"] [data-docker-application-stale-pill]',
      )!;
      expect(billingPill).toHaveTextContent('Stale data · 25m');
      expect(jobsCue).toHaveTextContent('Stale data · 12m');
      expect(zeroPill.textContent).toBe('Stale data');

      vi.advanceTimersByTime(60_000);
      expect(billingPill).toHaveTextContent('Stale data · 26m');
      expect(jobsCue).toHaveTextContent('Stale data · 13m');
      expect(zeroPill.textContent).toBe('Stale data');

      cleanup();
      window.history.replaceState(
        {},
        '',
        '/docker/applications?runtime=host-prod&project=billing-stack',
      );
      render(() => (
        <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
          <Router>
            <Route
              path="*"
              component={() => (
                <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
              )}
            />
          </Router>
        </DockerHostIdentitiesProvider>
      ));

      const detailNotice = screen.getByTestId('docker-application-stale-notice');
      expect(detailNotice.querySelector('[aria-live="off"]')).not.toBeNull();
      expect(detailNotice).toHaveTextContent('No Docker report for 26m');

      vi.advanceTimersByTime(60_000);
      expect(detailNotice).toHaveTextContent('No Docker report for 27m');
    } finally {
      vi.useRealTimers();
    }
  });

  it('shows live-ticking relative ages and failure tone in Recent activity and cards missing apps', () => {
    const start = Date.parse('2026-12-06T14:20:00Z');
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now: start });
    try {
      window.history.replaceState(
        {},
        '',
        '/docker/applications?runtime=host-prod&project=media-stack',
      );
      const hosts: Resource[] = [makeHost('host-prod', 'host-prod')];
      const containers: Resource[] = [
        makeContainer({
          id: 'docker:host-prod:api',
          name: 'media-api',
          docker: {
            hostSourceId: 'host-prod',
            containerId: 'cid-api',
            labels: {
              'com.docker.compose.project': 'media-stack',
              'com.docker.compose.service': 'api',
            },
            startedAt: new Date(start - 20 * 60_000).toISOString(),
            failureLog: {
              capturedAt: new Date(start - 5 * 60_000).toISOString(),
              reason: 'unhealthy',
              lines: ['ERROR connection reset'],
            },
          },
        }),
      ];

      render(() => (
        <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
          <Router>
            <Route
              path="*"
              component={() => (
                <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
              )}
            />
          </Router>
        </DockerHostIdentitiesProvider>
      ));

      const failureMessage = screen.getByText('Failure log captured');
      expect(failureMessage).toHaveClass('text-red-700');
      expect(screen.getByText(/5 mins ago/)).toBeInTheDocument();

      vi.advanceTimersByTime(60_000);
      expect(screen.getByText(/6 mins ago/)).toBeInTheDocument();

      cleanup();
      window.history.replaceState({}, '', '/docker/applications?runtime=host-prod&project=missing');
      render(() => (
        <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
          <Router>
            <Route
              path="*"
              component={() => (
                <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
              )}
            />
          </Router>
        </DockerHostIdentitiesProvider>
      ));
      expect(
        screen.getByText('It may have been stopped, removed, or reported under another host.'),
      ).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('renders an inline Reset filters recovery button on zero-match filtered states', () => {
    window.history.replaceState({}, '', '/docker/applications');
    const hosts = [makeHost('host-1', 'ops-services-01')];
    const containers = [
      makeContainer({
        id: 'c-1',
        name: 'ingest-worker',
        status: 'online',
        docker: {
          hostSourceId: 'host-1',
          hostname: 'ops-services-01',
          containerId: 'c-1',
          labels: {
            'com.docker.compose.project': 'document-ingest',
            'com.docker.compose.service': 'worker',
          },
        },
      }),
    ];

    render(() => (
      <DockerHostIdentitiesProvider value={() => buildDockerHostIdentities(hosts)}>
        <Router>
          <Route
            path="*"
            component={() => (
              <DockerApplications hosts={hosts} containers={containers} refresh={vi.fn()} />
            )}
          />
        </Router>
      </DockerHostIdentitiesProvider>
    ));

    const search = screen.getByPlaceholderText('Search Compose applications or hosts');
    fireEvent.input(search, { target: { value: 'missing-app' } });
    expect(screen.getByText('No applications match current filters')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }));
    expect(search).toHaveValue('');
    expect(screen.getByText('document-ingest')).toBeInTheDocument();
  });
});
