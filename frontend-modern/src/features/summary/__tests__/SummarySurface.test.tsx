import { MemoryRouter, Route, createMemoryHistory } from '@solidjs/router';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@solidjs/testing-library';
import ArchiveIcon from 'lucide-solid/icons/archive';
import { createSignal, type Component } from 'solid-js';
import { Dynamic } from 'solid-js/web';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Alert } from '@/types/api';
import type { Resource } from '@/types/resource';
import { recordSummaryOpen } from '@/api/summaryActivity';
import Summary from '@/pages/Summary';
import { FactRow } from '../SummaryRows';

const state = vi.hoisted(() => ({
  resources: (() => []) as () => unknown[],
  loading: false,
  error: undefined as unknown,
  alerts: {} as Record<string, unknown>,
  rounds: null as unknown,
  postures: [] as unknown[],
  postureError: false,
  updates: [] as unknown[],
  canReadInfrastructure: true,
  alertsRead: (() => 'ready') as () => string,
  refreshAlerts: vi.fn(),
}));
vi.mock('@/hooks/useResources', () => ({
  useResources: () => ({
    resources: () => state.resources(),
    snapshot: () => state.resources(),
    loading: () => state.loading,
    error: () => state.error,
    refetch: vi.fn(),
  }),
}));
vi.mock('@/contexts/appRuntime', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/contexts/appRuntime')>()),
  useWebSocket: () => ({
    activeAlerts: state.alerts,
    activeAlertsHydrationStatus: () => state.alertsRead(),
    refreshActiveAlerts: state.refreshAlerts,
  }),
}));
vi.mock('@/api/summaryActivity', () => ({ recordSummaryOpen: vi.fn() }));
// The map has its own tests. Here it only shows what Summary puts above it.
vi.mock('@/features/infrastructureMap/EstateMap', () => ({
  default: (props: { lead: Component; resting: ReadonlySet<string> }) => (
    <div data-testid="map" data-resting={[...props.resting].join()}>
      <Dynamic component={props.lead} />
    </div>
  ),
}));
vi.mock('@/hooks/useKioskMode', () => ({ useKioskMode: () => () => false }));
vi.mock('@/hooks/useProtectionPostures', () => ({
  useProtectionPostures: () => ({
    resolvedOnce: () => state.postures.length > 0,
    response: { error: state.postureError },
    postures: () => state.postures,
    policy: () => undefined,
  }),
}));
vi.mock('@/features/alerts/useNotificationDeliveryHealth', () => ({
  useNotificationDeliveryHealth: () => ({
    loadDeliveryHealth: vi.fn(),
    deliveryHealth: () => null,
    phonePushes: () => 'unknown',
  }),
}));
vi.mock('@/stores/actionInbox', () => ({
  actionInboxStore: { pendingActionCount: 0 },
}));
vi.mock('@/stores/aiIntelligence', () => ({ aiIntelligenceStore: { patrolFindings: [] } }));
vi.mock('@/stores/patrolRounds', () => ({
  patrolRoundsStore: { use: () => {}, rounds: () => state.rounds },
}));
vi.mock('@/stores/sessionSettingsCapabilities', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/stores/sessionSettingsCapabilities')>()),
  sessionCanReadInfrastructureSettings: () => state.canReadInfrastructure,
  sessionCanReadNotificationHealth: () => false,
}));

vi.mock('@/stores/patrolUpdates', () => ({
  patrolUpdatesStore: { use: () => {}, subjects: () => state.updates, stopped: () => false },
}));
vi.mock('@/stores/updateActions', () => ({
  updateActionsStore: { use: () => {}, all: () => [] },
}));

const now = Date.now();
const resource = (over: Partial<Resource>): Resource =>
  ({
    platformType: 'proxmox-pve',
    platformId: 'lab',
    sourceType: 'api',
    status: 'online',
    lastSeen: now,
    health: { verdict: 'ok', reasons: [] },
    ...over,
  }) as unknown as Resource;

const estate = (guestCpu = 12): Resource[] => [
  resource({ id: 'node-1', type: 'agent', name: 'alpha', cpu: { current: 20 } }),
  resource({
    id: 'vm-1',
    type: 'vm',
    name: 'payroll',
    parentId: 'node-1',
    status: 'running',
    cpu: { current: guestCpu },
    health: { verdict: 'critical', reasons: [{ code: 'critical_alert' }] },
  }),
  resource({ id: 'vm-2', type: 'vm', name: 'wiki', parentId: 'node-1', status: 'running' }),
];

const alert = (id: string, over: Partial<Alert> = {}): Alert =>
  ({
    id,
    type: 'cpu',
    level: 'critical',
    resourceId: 'vm-1',
    resourceName: 'payroll',
    node: 'alpha',
    message: 'Disk is failing',
    startTime: new Date(now - 60_000).toISOString(),
    acknowledged: false,
    ...over,
  }) as unknown as Alert;

const open = () =>
  render(() => (
    <MemoryRouter>
      <Route path="*" component={Summary} />
    </MemoryRouter>
  ));

describe('SummarySurface', () => {
  beforeEach(() => {
    localStorage.clear();
    window.history.replaceState(null, '');
    state.resources = () => estate();
    state.loading = false;
    state.error = undefined;
    state.alerts = { a: alert('a') };
    state.rounds = null;
    state.postureError = false;
    state.postures = [{ subjectResourceId: 'vm-2', state: 'protected' }];
    state.updates = [];
    state.canReadInfrastructure = true;
    state.alertsRead = () => 'ready';
    state.refreshAlerts.mockClear();
  });
  afterEach(cleanup);

  it('gives no all-clear or count before the alerts are read', () => {
    const [read, setRead] = createSignal('pending');
    state.alertsRead = read;
    state.alerts = {};
    state.resources = () => [estate()[0], estate()[2]];
    open();
    expect(screen.getByRole('heading', { name: 'Reading your alerts...' })).toBeInTheDocument();
    expect(screen.getByTestId('summary-running')).toHaveTextContent(/^$/);
    expect(screen.getByTestId('summary-hosts')).toHaveTextContent('wiki');
    setRead('ready');
    expect(screen.getByRole('heading', { name: 'Nothing needs you' })).toBeInTheDocument();
    expect(screen.getByTestId('summary-running')).toHaveTextContent('running well');
  });

  const update = (name: string, outcome: 'installed' | 'failed') => ({
    resource_id: name,
    name,
    type: 'app-container',
    status: { waiting: 0 },
    plan: {
      days: [],
      stopped: outcome === 'failed',
      last_run: { at: new Date().toISOString(), state: outcome, summary: '' },
    },
  });

  it('shows one checked link for confirmed updates and nothing without history', () => {
    open();
    expect(screen.queryByTestId('summary-recently-updated')).toBeNull();
    cleanup();
    state.updates = ['a', 'b', 'c'].map((name) => update(name, 'installed'));
    open();
    const link = screen.getByRole('link', { name: 'Pulse updated 3 containers today' });
    expect(link).toHaveAttribute('href', '/software-updates');
    expect(link.querySelector('svg')).toHaveClass('lucide-circle-check');
  });

  it('shows the failure count without repeating the resource in needs', () => {
    state.updates = [{ ...update('payroll', 'failed'), resource_id: 'vm-1' }];
    open();
    const link = screen.getByTestId('summary-recently-updated');
    expect(link).toHaveAccessibleName('1 update failed today');
    expect(link).toHaveAttribute('href', '/software-updates');
    expect(link.querySelector('svg')).toHaveClass('lucide-triangle-alert');
    expect(screen.getByRole('heading', { name: '1 critical issue' })).toBeInTheDocument();
    expect(within(screen.getByTestId('summary-needs')).getAllByRole('listitem')).toHaveLength(1);
  });

  it('leads a mixed result with a warning and keeps the Patrol fallback', () => {
    vi.stubEnv('DEV', false);
    try {
      state.updates = [
        update('api', 'installed'),
        update('db', 'failed'),
        update('mail', 'failed'),
      ];
      open();
      const link = screen.getByTestId('summary-recently-updated');
      expect(link).toHaveAccessibleName('2 updates failed today. Pulse updated api today');
      expect(link).toHaveAttribute('href', '/patrol');
      expect(link.querySelector('svg')).toHaveClass('lucide-triangle-alert');
      expect(link.querySelector('.lucide-circle-check')).toBeNull();
    } finally {
      vi.unstubAllEnvs();
    }
  });

  it('says so when the alerts cannot be read, and offers to try again', () => {
    state.alertsRead = () => 'unavailable';
    state.alerts = {};
    state.resources = () => [estate()[0], estate()[2]];
    open();
    expect(
      screen.getByRole('heading', { name: 'Pulse could not read your alerts' }),
    ).toBeInTheDocument();
    expect(screen.queryByText(/running well/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Read alerts again' }));
    expect(state.refreshAlerts).toHaveBeenCalledOnce();
  });

  it('still lists what it knows when the alerts cannot be read', () => {
    state.alertsRead = () => 'unavailable';
    open();
    expect(screen.getByRole('heading', { name: '1 critical issue' })).toBeInTheDocument();
    expect(
      screen.getByText(/could not read your alerts, so more may need you/),
    ).toBeInTheDocument();
  });

  it('says what needs you, then lists every host with its guests', () => {
    open();
    expect(screen.getByRole('heading', { name: '1 critical issue' })).toBeInTheDocument();
    const needs = within(screen.getByTestId('summary-needs'));
    expect(needs.getByRole('link', { name: /payroll/ })).toHaveAttribute(
      'href',
      expect.stringContaining('/proxmox/overview?resource=vm-1'),
    );
    const host = within(screen.getByTestId('summary-host'));
    expect(host.getByText('alpha')).toBeInTheDocument();
    expect(host.getByText('wiki')).toBeInTheDocument();
  });

  it('withholds the all-clear while backup status is incomplete', () => {
    state.alerts = {};
    state.resources = () => [estate()[0], estate()[2]];
    state.postures = [];
    open();
    expect(screen.getByRole('heading', { name: 'Checking backups...' })).toBeVisible();
    cleanup();
    state.postureError = true;
    open();
    expect(
      screen.getByRole('heading', { name: 'Pulse could not read backup status' }),
    ).toBeVisible();
    cleanup();
    state.postureError = false;
    state.postures = [{ subjectResourceId: 'vm-2', state: 'unknown' }];
    open();
    expect(screen.getByRole('heading', { name: 'Some backup statuses are unknown' })).toBeVisible();
  });

  it('names the failed backup before expansion and keeps Patrol details together', () => {
    state.alerts = {};
    state.resources = () => estate().slice(0, 2);
    state.postures = [{ subjectResourceId: 'vm-1', state: 'unprotected', reason: 'source-failed' }];
    state.rounds = {
      enabled: true,
      checks: [],
      total: 2,
      attention: 2,
      resources: ['payroll', 'wiki'].map((name, i) => ({
        resource_id: `vm-${i + 1}`,
        name,
        type: 'vm',
        state: 'attention',
        issues: [
          {
            id: 'backup',
            state: 'attention',
            summary: i ? '35 days old.' : 'Last good copy 63 days ago.',
          },
        ],
      })),
    };
    open();
    expect(screen.getByRole('heading', { name: 'Backups need attention' })).toBeInTheDocument();
    const review = within(screen.getByTestId('summary-backup-review'));
    expect(review.getByText('Last backup failed: payroll')).toBeVisible();
    expect(screen.queryByTestId('summary-upkeep')).toBeNull();
    fireEvent.click(review.getByText('Review backups for 2 systems'));
    expect(review.getByRole('link', { name: /payroll.*63 days/ })).toBeVisible();
  });

  it('lists a failed backup with the issues, and an old one with the backups', () => {
    state.alerts = {};
    const [rows, setRows] = createSignal(estate());
    state.resources = rows;
    state.postures = [{ subjectResourceId: 'vm-1', state: 'unprotected', reason: 'source-failed' }];
    const check = { id: 'backup', state: 'attention' };
    state.rounds = {
      enabled: true,
      checks: [],
      total: 2,
      attention: 2,
      resources: [
        { ...check, failed: true, summary: 'Its last backup failed.' },
        { ...check, summary: 'Its last backup is 35 days old.' },
      ].map((issue, i) => ({
        resource_id: `vm-${i + 1}`,
        name: ['wiki', 'payroll'][i],
        type: 'vm',
        state: 'attention',
        issues: [issue],
      })),
    };
    open();
    expect(screen.getByRole('heading', { name: '1 warning' })).toBeInTheDocument();
    const issues = within(screen.getByRole('list', { name: 'Issues' }));
    expect(issues.getByRole('link', { name: /payroll.*backup failed/ })).toBeVisible();
    const review = within(screen.getByTestId('summary-backup-review'));
    expect(review.getByText('Last backup failed: payroll')).toBeVisible();
    expect(review.getByText('wiki').closest('a')).toHaveAttribute(
      'href',
      expect.stringContaining('resource=vm-2'),
    );
    expect(review.getByText(/last backup is 35 days old/)).toBeVisible();
    expect(screen.queryByTestId('summary-upkeep')).toBeNull();

    setRows(estate().map((row) => (row.id === 'vm-2' ? { ...row, name: 'payroll' } : row)));
    expect(review.getByText('Last backup failed: payroll (vm-1)').closest('a')).toHaveAttribute(
      'href',
      '/proxmox/backups',
    );
    expect(issues.getByRole('link', { name: /payroll \(vm-1\)/ })).toHaveAttribute(
      'href',
      expect.stringContaining('resource=vm-1'),
    );
    expect(review.getByText('payroll (vm-2)')).toBeVisible();

    setRows(estate().filter((row) => row.id !== 'vm-1'));
    expect(review.getByText('Last backup failed: 1')).toBeVisible();
    expect(issues.getByText('vm-1 (last reported as wiki)')).toBeVisible();
  });

  it('uses the current guest even when an older CPU alert leads the issues', () => {
    state.alerts = { a: alert('a', { resourceName: 'wiki' }) };
    state.postures = [{ subjectResourceId: 'vm-1', state: 'unprotected', reason: 'source-failed' }];
    open();
    expect(screen.getByText('Last backup failed: payroll')).toBeVisible();
    const issues = within(screen.getByRole('list', { name: 'Issues' }));
    expect(issues.getByRole('link', { name: /payroll/ })).toHaveAttribute(
      'href',
      expect.stringContaining('resource=vm-1'),
    );
  });

  it('puts upkeep below, in one line that opens to the things it is about', () => {
    const issues = [{ id: 'os_support', state: 'attention', summary: 'Debian 10 is too old.' }];
    state.rounds = {
      enabled: true,
      completed_at: new Date(now - 180_000).toISOString(),
      total: 3,
      attention: 2,
      checks: [],
      resources: [
        { resource_id: 'vm-1', name: 'payroll', type: 'vm', state: 'attention', issues },
        { resource_id: 'vm-2', name: 'wiki', type: 'vm', state: 'attention', issues },
      ],
    };
    open();
    expect(screen.getByRole('heading', { name: '1 critical issue' })).toBeInTheDocument();
    const upkeep = within(screen.getByTestId('summary-upkeep'));
    expect(upkeep.getByRole('heading', { name: 'Maintenance' })).toBeInTheDocument();
    const job = upkeep.getByText('2 systems no longer get free security fixes');
    expect(job.closest('details')).not.toHaveAttribute('open');
    fireEvent.click(job);
    expect(job.closest('details')).toHaveAttribute('open');
    expect(upkeep.getByRole('link', { name: /^wiki/ })).toHaveAttribute(
      'href',
      expect.stringContaining('resource=vm-2'),
    );
    expect(
      screen.getByRole('link', { name: /^Patrol\s+Checked 3 things 3m ago$/ }),
    ).toHaveAttribute('href', '/patrol');
  });

  it('folds guests into their host, and still says there that one needs you', () => {
    open();
    const host = within(screen.getByTestId('summary-host'));
    const contents = host.getByRole('button', { expanded: true });
    expect(contents).toHaveAccessibleName('2 guests 1 needs attention on alpha');
    fireEvent.click(contents);
    expect(host.queryByText('wiki')).toBeNull();
    expect(host.getByTitle(/^payroll: /)).toBeInTheDocument();
    expect(
      within(screen.getByTestId('summary-needs')).getByRole('link', { name: /payroll/ }),
    ).toBeInTheDocument();
  });

  it('starts with guests folded when they would not fit on one screen', () => {
    state.resources = () => [
      ...estate(),
      ...Array.from({ length: 40 }, (_, i) =>
        resource({ id: `g-${i}`, type: 'vm', name: `g-${i}`, parentId: 'node-1' }),
      ),
    ];
    open();
    const host = within(screen.getByTestId('summary-host'));
    fireEvent.click(host.getByRole('button', { expanded: false }));
    expect(host.getByText('g-39')).toBeInTheDocument();
  });

  it('shows twelve hosts in their usual order, with every one in trouble among them', () => {
    const ids = Array.from({ length: 20 }, (_, i) => `h-${i + 10}`);
    state.resources = () => ids.map((id) => resource({ id, type: 'agent', name: id }));
    state.alerts = { a: alert('a', { resourceId: 'h-29', resourceName: 'h-29' }) };
    open();
    const names = () =>
      screen
        .getAllByTestId('summary-host')
        .map((row) => within(row).getAllByRole('link')[0].firstChild!.textContent);
    expect(names()).toEqual([...ids.slice(0, 11), 'h-29']);
    fireEvent.click(screen.getByRole('button', { name: 'Show 8 more hosts' }));
    expect(names()).toEqual(ids);
  });

  it('opens additional issues without following the resource link', () => {
    state.alerts = {
      a: alert('a'),
      b: alert('b', { type: 'memory', level: 'warning', message: 'Also low on memory' }),
    };
    open();
    const needs = within(screen.getByTestId('summary-needs'));
    const more = needs.getByText(/1 more issue/);
    const extra = needs.getByText(/Also low on memory/);
    expect(extra).not.toBeVisible();
    fireEvent.click(more);
    expect(extra).toBeVisible();
    fireEvent.click(more);
    expect(extra).not.toBeVisible();
  });

  it('shows eight and says how many more there are', () => {
    state.alerts = Object.fromEntries(
      Array.from({ length: 13 }, (_, index) => {
        const id = `x-${index}`;
        return [id, alert(id, { resourceId: id, resourceName: `guest-${index}` })];
      }),
    );
    state.resources = () => estate().filter((item) => item.id !== 'vm-1');
    open();
    const needs = within(screen.getByTestId('summary-needs'));
    expect(needs.getAllByRole('listitem')).toHaveLength(8);
    fireEvent.click(needs.getByRole('button', { name: 'Show 5 more, 5 critical' }));
    expect(needs.getAllByRole('listitem')).toHaveLength(13);
  });

  it('keeps the focused row when new readings arrive', async () => {
    const [cpu, setCpu] = createSignal(12);
    state.resources = () => estate(cpu());
    open();
    const row = () =>
      within(screen.getByTestId('summary-host')).getByRole('link', { name: /^payroll/ });
    const before = row();
    before.focus();
    setCpu(77);
    await waitFor(() => expect(row()).toHaveAccessibleName(/CPU 77%/));
    expect(row()).toBe(before);
    expect(document.activeElement).toBe(before);
  });

  it('stops announcing hidden readings until the host and its guests return', () => {
    const [stale, setStale] = createSignal(false);
    state.resources = () => {
      const [host, ...guests] = estate();
      return [
        resource({
          ...host,
          health: stale()
            ? { verdict: 'stale', reasons: [{ code: 'telemetry_stale' }] }
            : host.health,
          memory: { current: 48 },
          disk: { current: 64 },
        }),
        ...guests,
      ];
    };
    open();
    const card = within(screen.getByTestId('summary-host'));
    const link = card.getByRole('link', { name: /^alpha/ });
    const live = 'alpha Proxmox, healthy, CPU 20%, memory 48%, disk 64%';
    expect(link).toHaveAccessibleName(live);
    link.focus();
    setStale(true);
    expect(link).toHaveAccessibleName('alpha Proxmox, No recent reading');
    expect(card.queryByText('48%')).toBeNull();
    expect(card.queryByRole('link', { name: /^payroll/ })).toBeNull();
    setStale(false);
    expect(link).toHaveFocus();
    expect(link).toHaveAccessibleName(live);
    expect(card.getByText('48%')).toBeVisible();
    expect(card.getByRole('link', { name: /^payroll.*Disk is failing, CPU 12%$/ })).toBeVisible();
  });

  it.each([
    ['offline', 'alpha is offline', 'Offline'],
    ['offline', 'alpha is OFFLINE.', 'Offline'],
    ['disk', 'Disk is failing', 'Offline, Disk is failing'],
  ])('announces an offline host once when the %s alert says "%s"', (type, message, label) => {
    state.resources = () => [
      resource({ id: 'a', type: 'agent', name: 'alpha', status: 'offline' }),
    ];
    state.alerts = { a: alert('a', { type, resourceId: 'a', resourceName: 'alpha', message }) };
    open();
    const card = within(screen.getByTestId('summary-host'));
    expect(card.getByRole('link')).toHaveAccessibleName(`alpha Proxmox, ${label}`);
  });

  it('says each row aloud from what it shows, with the words sighted people get from colour', () => {
    open();
    const host = within(screen.getByTestId('summary-host'));
    for (const link of host.getAllByRole('link')) expect(link).not.toHaveAttribute('aria-label');
    const [node, payroll, wiki] = host.getAllByRole('link');
    expect(node).toHaveAccessibleName(/^alpha\s+Proxmox\s*, healthy\s*, CPU 20%$/);
    expect(payroll).toHaveAccessibleName(/^payroll ?, .+, CPU 12%$/);
    expect(wiki).toHaveAccessibleName(/^wiki ?, healthy$/);
  });

  it('counts one opening however often it redraws', () => {
    vi.mocked(recordSummaryOpen).mockClear();
    const [cpu, setCpu] = createSignal(12);
    state.resources = () => estate(cpu());
    open();
    setCpu(30);
    expect(recordSummaryOpen).toHaveBeenCalledTimes(1);
  });

  it('keeps what was opened when someone comes back, and starts folded on a new visit', () => {
    const many = Array.from({ length: 12 }, (_, i) => `db-${i}`);
    state.resources = () => [
      ...estate(),
      ...many.map((id) => resource({ id, type: 'vm', name: id, parentId: 'node-1' })),
    ];
    state.alerts = Object.fromEntries(
      many.map((id) => [id, alert(id, { resourceId: id, resourceName: id })]),
    );
    state.rounds = {
      enabled: true,
      completed_at: new Date(now).toISOString(),
      total: 2,
      attention: 2,
      checks: [],
      resources: ['vm-2', 'node-1'].map((id) => ({
        resource_id: id,
        name: id,
        type: 'vm',
        state: 'attention',
        issues: [{ id: 'os_support', state: 'attention', summary: 'Debian 10 is too old.' }],
      })),
    };
    const shown = () => ({
      problems: within(screen.getByTestId('summary-needs')).getAllByRole('link', { name: /^db-/ })
        .length,
      upkeep: screen.getByTestId('summary-upkeep').querySelector('details')!.open,
      guests: screen.getByRole('button', { name: / on alpha$/ }).getAttribute('aria-expanded'),
    });
    const folded = { problems: 8, upkeep: false, guests: 'true' };
    const opened = { problems: 12, upkeep: true, guests: 'false' };
    open();
    expect(shown()).toEqual(folded);
    fireEvent.click(screen.getByRole('button', { name: /^Show \d+ more/ }));
    fireEvent.click(screen.getByRole('button', { name: / on alpha$/ }));
    const upkeep = screen.getByTestId('summary-upkeep').querySelector('details')!;
    upkeep.open = true;
    fireEvent(upkeep, new Event('toggle'));
    expect(shown()).toEqual(opened);

    cleanup();
    open();
    expect(shown()).toEqual(opened);

    cleanup();
    window.history.pushState(null, '');
    open();
    expect(shown()).toEqual(folded);
  });

  it('draws the systems as the map without moving the answer above them', async () => {
    const history = createMemoryHistory();
    history.set({ value: '/summary' });
    vi.mocked(recordSummaryOpen).mockClear();
    render(() => (
      <MemoryRouter history={history}>
        <Route path={['/summary', '/map']} component={Summary} />
      </MemoryRouter>
    ));
    const title = () => screen.getAllByRole('heading', { level: 1 }).map((h) => h.textContent);
    expect(title()).toEqual(['Summary']);
    const answer = screen.getByRole('heading', { name: '1 critical issue' });

    // A memory router leaves clicks on links to the browser, so follow them here.
    const follow = (view: string) => {
      history.set({ value: screen.getByRole('link', { name: view }).getAttribute('href')! });
      history.go(0);
    };
    follow('Map');
    const map = within(await screen.findByTestId('map'));
    expect(title()).toEqual(['Map']);
    expect(answer).toBeInTheDocument();
    expect(screen.queryByTestId('summary-hosts')).toBeNull();
    // The worst is still named, and leads where its row does.
    const named = map.getByRole('link', { name: /payroll/ });
    expect(named).toHaveAccessibleName(/^payroll ?, critical: Disk is failing$/);
    expect(recordSummaryOpen).toHaveBeenCalledTimes(1);

    follow('Cards');
    expect(await screen.findByTestId('summary-hosts')).toBeInTheDocument();
    expect(screen.queryByTestId('map')).toBeNull();
  });

  it('tells the map which containers it counts as off', async () => {
    state.alerts = {
      a: alert('a', {
        type: 'docker-container-state',
        level: 'warning',
        resourceId: 'vm-1',
        metadata: { status: 'Exited (0) 4 weeks ago' },
      }),
    };
    const history = createMemoryHistory();
    history.set({ value: '/map' });
    render(() => (
      <MemoryRouter history={history}>
        <Route path={['/summary', '/map']} component={Summary} />
      </MemoryRouter>
    ));
    expect((await screen.findByTestId('map')).dataset.resting).toBe('vm-1');
  });

  it('says how many are critical, and colours only the reading that is wrong', () => {
    state.resources = () => [
      resource({
        id: 'node-1',
        type: 'agent',
        name: 'alpha',
        cpu: { current: 85 },
        memory: { current: 86 },
      }),
      resource({ id: 'node-2', type: 'agent', name: 'beta', status: 'offline' }),
    ];
    state.alerts = {
      a: alert('a', { type: 'memory', level: 'warning', resourceId: 'node-1' }),
      b: alert('b', { type: 'offline', resourceId: 'node-2', resourceName: 'beta' }),
    };
    open();
    expect(
      screen.getByRole('heading', { name: '1 critical issue and 1 warning' }),
    ).toBeInTheDocument();
    const [alpha] = screen.getAllByTestId('summary-host');
    const fills = [...alpha.querySelectorAll('.progress-fill')].map((fill) => fill.className);
    expect(fills[0]).toContain('bg-metric-normal-bg');
    expect(fills[1]).toContain('bg-metric-warning-bg');
    // The list names the system that is down, so this only counts it.
    expect(screen.getByTestId('summary-facts')).toHaveTextContent('1 of 2 reporting');
  });

  it('marks an app that stopped on its host, and says how much runs well', () => {
    state.resources = () => [
      ...estate().filter((item) => item.id !== 'vm-1'),
      resource({ id: 'vm-3', type: 'vm', name: 'grafana', parentId: 'node-1', status: 'running' }),
      resource({ id: 'vm-4', type: 'vm', name: 'backup', parentId: 'node-1', status: 'stopped' }),
    ];
    state.alerts = {
      a: alert('a', { type: 'powered-off', resourceId: 'vm-4', resourceName: 'backup' }),
    };
    open();
    fireEvent.click(screen.getByRole('button', { name: / on alpha$/ }));
    const tiles = [...screen.getByTestId('summary-host').querySelectorAll('button [title]')];
    expect(tiles.map((tile) => tile.getAttribute('title')!.split(':')[0])).toEqual([
      'backup',
      'grafana',
      'wiki',
    ]);
    expect(screen.getByTestId('summary-running')).toHaveTextContent(
      'All 2 guests and apps are running well.',
    );
  });

  it('does not say how much runs well from readings that are out of date', () => {
    state.resources = () => estate().map((item) => ({ ...item, lastSeen: now - 3_600_000 }));
    state.alerts = { a: alert('a') };
    open();
    expect(
      screen.getByRole('heading', { name: 'These readings are out of date' }),
    ).toBeInTheDocument();
    expect(screen.getByTestId('summary-running')).toHaveTextContent('1 critical.');
    expect(screen.getByTestId('summary-running')).not.toHaveTextContent('running well');
  });

  it('gives a healthy estate a plain all clear', () => {
    state.resources = () => estate().filter((item) => item.id !== 'vm-1');
    state.alerts = {};
    open();
    expect(screen.getByRole('heading', { name: 'Nothing needs you' })).toBeInTheDocument();
    expect(screen.getByTestId('summary-running')).toHaveTextContent('running well');
  });

  it('counts one of something as one, and never counts none', () => {
    state.alerts = {};
    const running = () => screen.getByTestId('summary-running');
    state.resources = () => [estate()[0], estate()[2]];
    open();
    expect(running()).toHaveTextContent('1 guest or app is running well.');
    cleanup();
    state.resources = () => [estate()[0]];
    open();
    expect(running()).toHaveTextContent('Your system is fine.');
    cleanup();
    state.resources = () => [
      resource({ id: 'check-1', type: 'network-endpoint', name: 'router' } as Partial<Resource>),
    ];
    open();
    expect(running()).toHaveTextContent(/^$/);
    expect(screen.getByTestId('summary-facts')).toHaveTextContent('Checks Answering');
  });

  it('says how many disks are healthy', () => {
    const disk = (id: string, health: string) =>
      resource({
        id,
        type: 'physical_disk',
        name: id,
        parentId: 'node-1',
        physicalDisk: { health },
      } as unknown as Partial<Resource>);
    state.resources = () => [...estate(), disk('d-1', 'PASSED'), disk('d-2', 'PASSED')];
    open();
    expect(screen.getByTestId('summary-facts')).toHaveTextContent('All 2 healthy');
    cleanup();
    state.resources = () => [...estate(), disk('d-1', 'PASSED'), disk('d-2', 'UNKNOWN')];
    open();
    expect(screen.getByTestId('summary-facts')).toHaveTextContent('Health not reported: 1');
  });

  it('says how many updates wait, and opens them', () => {
    const machine = {
      ...estate()[0],
      agent: {
        agentId: 'node-1',
        hostname: 'alpha',
        aptCheckState: 'enabled',
        packageUpdates: {
          supported: true,
          manager: 'apt',
          checkedAt: new Date(now).toISOString(),
          pendingCount: 3,
          securityCount: 0,
        },
      },
    } as unknown as Resource;
    state.resources = () => [machine];
    open();
    const updates = within(screen.getByTestId('summary-facts')).getByRole('link', {
      name: /Updates/,
    });
    expect(updates).toHaveTextContent('1 waiting');
    expect(updates).toHaveAttribute('href', '/software-updates');
  });

  it('keeps failed update checks visible beside security fixes without folding them', () => {
    const withSecurity = {
      ...estate()[0],
      agent: {
        agentId: 'node-1',
        hostname: 'alpha',
        aptCheckState: 'enabled',
        packageUpdates: {
          supported: true,
          manager: 'apt',
          checkedAt: new Date(now - 60_000).toISOString(),
          aptRefreshMarkerAt: new Date(now - 60_000).toISOString(),
          pendingCount: 2,
          securityCount: 1,
          packages: [
            { name: 'openssl', security: true },
            { name: 'curl', security: false },
          ],
        },
      },
    } as unknown as Resource;
    const failedCheck = {
      ...resource({ id: 'node-2', type: 'agent', name: 'beta' }),
      agent: {
        agentId: 'node-2',
        hostname: 'beta',
        aptCheckState: 'enabled',
        packageUpdates: {
          supported: true,
          manager: 'apt',
          checkedAt: new Date(now - 60_000).toISOString(),
          pendingCount: 0,
          securityCount: 0,
          aptInspectionIssue: 'timeout',
        },
      },
    } as unknown as Resource;
    state.resources = () => [withSecurity, failedCheck];
    open();
    const facts = within(screen.getByTestId('summary-facts'));
    const updates = facts.getByRole('link', { name: /^Updates\b/ });
    expect(updates).toHaveTextContent('1 waiting');
    expect(within(updates).getByText('With security fixes: 1')).toBeVisible();
    expect(within(updates).getByText('Couldn’t check: 1')).toBeVisible();
    expect(facts.queryByRole('button', { name: /more about Updates/i })).toBeNull();
  });

  it('introduces itself once, with the start page as the thing to try', () => {
    open();
    const introduction = screen.getByTestId('introduction-summary');
    expect(introduction).toHaveTextContent('your 1 system with the 2 guests and apps on it');
    expect(screen.getAllByRole('button', { name: 'Make this my start page' })).toHaveLength(1);
    fireEvent.click(within(introduction).getByRole('button', { name: 'Got it' }));
    expect(screen.queryByTestId('introduction-summary')).toBeNull();
    expect(screen.getByRole('button', { name: 'Make this my start page' })).toBeInTheDocument();
  });

  it('is the start page only for someone who asks for it', () => {
    open();
    fireEvent.click(screen.getByRole('button', { name: 'Make this my start page' }));
    expect(localStorage.getItem('pulse-start-page')).toBe('summary');
    fireEvent.click(screen.getByRole('button', { name: 'Stop starting here' }));
    expect(localStorage.getItem('pulse-start-page')).toBeNull();
  });

  it('does not call a failed load an empty or healthy estate', () => {
    state.resources = () => [];
    state.alerts = {};
    state.error = new Error('offline');
    open();
    expect(screen.getByText('Pulse could not load your systems')).toBeInTheDocument();
    expect(screen.queryByTestId('summary-needs')).toBeNull();
  });

  it('offers adding a system only to someone who can', () => {
    state.resources = () => [];
    state.alerts = {};
    open();
    expect(screen.getByRole('link', { name: 'Add a system' })).toBeInTheDocument();
    cleanup();
    state.canReadInfrastructure = false;
    open();
    expect(screen.queryByRole('link', { name: 'Add a system' })).toBeNull();
    expect(screen.getByText(/Ask a Pulse administrator/)).toBeInTheDocument();
  });
});

const problem = (text: string) => ({ text, tone: 'warning' as const });

const renderFact = (exceptions: ReturnType<typeof problem>[]) =>
  render(() => (
    <ul>
      <FactRow
        href={null}
        icon={ArchiveIcon}
        tone="warning"
        name="Backups"
        text="4 of 9 protected"
        exceptions={exceptions}
      />
    </ul>
  ));

describe('FactRow', () => {
  it('shows the total and the worst problem, and the rest when opened', () => {
    renderFact([problem('No backup: 3'), problem('Failed: 1'), problem('Old: 1')]);
    expect(screen.getByText('4 of 9 protected')).toBeVisible();
    expect(screen.getByText('No backup: 3')).toBeVisible();
    expect(screen.getByText('Failed: 1')).not.toBeVisible();

    const more = screen.getByRole('button', { name: '2 more about Backups' });
    expect(more).toHaveAttribute('aria-expanded', 'false');
    fireEvent.click(more);
    expect(screen.getByText('Failed: 1')).toBeVisible();
    expect(screen.getByText('Old: 1')).toBeVisible();
    expect(screen.getByRole('button', { name: 'Show less about Backups' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
  });

  it('has nothing to open for a single problem', () => {
    renderFact([problem('No backup: 3')]);
    expect(screen.getByText('No backup: 3')).toBeVisible();
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('keeps all exceptions visible when foldExceptions is false', () => {
    render(() => (
      <ul>
        <FactRow
          href={null}
          icon={ArchiveIcon}
          tone="warning"
          name="Updates"
          text="1 waiting"
          exceptions={[
            { text: 'With security fixes: 1', tone: 'warning' },
            { text: 'Couldn’t check: 1', tone: 'quiet' },
          ]}
          foldExceptions={false}
        />
      </ul>
    ));
    expect(screen.getByText('With security fixes: 1')).toBeVisible();
    expect(screen.getByText('Couldn’t check: 1')).toBeVisible();
    expect(screen.queryByRole('button')).toBeNull();
  });
});
