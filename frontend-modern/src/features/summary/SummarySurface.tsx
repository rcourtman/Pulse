import { A } from '@solidjs/router';
import {
  For,
  Show,
  createComputed,
  createEffect,
  createMemo,
  createSignal,
  onMount,
} from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import LayoutListIcon from 'lucide-solid/icons/layout-list';
import { recordSummaryOpen } from '@/api/summaryActivity';
import { FeaturePreviewTag } from '@/components/FeatureRelease';
import { Button, ButtonLink } from '@/components/shared/Button';
import { EmptyState } from '@/components/shared/EmptyState';
import { buildInfrastructureWorkspacePath } from '@/components/Settings/infrastructureWorkspaceModel';
import { useWebSocket } from '@/contexts/appRuntime';
import { useNotificationDeliveryHealth } from '@/features/alerts/useNotificationDeliveryHealth';
import { EstateViewTabs } from '@/features/infrastructureMap/EstateViewTabs';
import { buildInfrastructureMapModel } from '@/features/infrastructureMap/infrastructureMapModel';
import { summarizeProtection } from '@/features/proxmox/proxmoxBackupVerdict';
import { useBreakpoint } from '@/hooks/useBreakpoint';
import { useKioskMode } from '@/hooks/useKioskMode';
import { useProtectionPostures } from '@/hooks/useProtectionPostures';
import { useResources } from '@/hooks/useResources';
import {
  AVAILABILITY_PATH,
  PATROL_PATH,
  PROXMOX_BACKUPS_PATH,
  buildProxmoxPath,
} from '@/routing/resourceLinks';
import { actionInboxStore } from '@/stores/actionInbox';
import { aiIntelligenceStore } from '@/stores/aiIntelligence';
import { patrolRoundsStore } from '@/stores/patrolRounds';
import {
  sessionCanReadInfrastructureSettings,
  sessionCanReadNotificationHealth,
} from '@/stores/sessionSettingsCapabilities';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getStartPage, setStartPage } from '@/utils/startPage';
import {
  FactRow,
  HostHeadings,
  HostRow,
  PoolRow,
  RowLink,
  ToneDot,
  UpkeepRow,
  toneTextClass,
} from './SummaryRows';
import { createSummaryFold } from './summaryFolds';
import {
  EMPTY_SUMMARY,
  buildSummaryModel,
  describeAlertDelivery,
  isSummaryProblem,
  summaryHeadline,
  type SummaryHost,
  type SummaryModel,
  type SummaryTone,
} from './summaryModel';

// The page is one screen on a typical install, and two on a phone. Nine in ten
// installs have nine hosts or fewer.
const SHOWN = { needs: 10, hosts: 12, pools: 5 };
const SHOWN_ON_PHONE = { needs: 5, hosts: 9, pools: 3 };
/** Guests are listed from the start only where every one of them fits on that screen. */
const LINES_FOR_HOSTS_AND_GUESTS = 18;

const linkClass = 'text-blue-700 hover:underline dark:text-blue-300';

export function SummarySurface() {
  const { resources, loading, error, refetch } = useResources();
  const ws = useWebSocket();
  const kioskMode = useKioskMode();
  const { isMobile, isAtLeast } = useBreakpoint();
  const now = useRelativeTimeNow();
  const delivery = useNotificationDeliveryHealth();
  const canReadDelivery = () => sessionCanReadNotificationHealth();
  let deliveryAsked = false;
  createEffect(() => {
    if (!canReadDelivery() || deliveryAsked) return;
    deliveryAsked = true;
    void delivery.loadDeliveryHealth();
  });
  // Counted once per browser session. Nothing the page lists is sent.
  onMount(recordSummaryOpen);
  patrolRoundsStore.use();

  const compute = (): SummaryModel => {
    const alerts = Object.values({ ...ws.activeAlerts });
    const nowMs = now();
    return buildSummaryModel({
      resources: resources(),
      map: buildInfrastructureMapModel(resources(), {
        nowMs,
        activeAlerts: Object.fromEntries(alerts.map((alert) => [alert.id, alert] as const)),
      }),
      alerts,
      findings: aiIntelligenceStore.patrolFindings,
      rounds: patrolRoundsStore.rounds(),
      pendingActions: actionInboxStore.pendingActionCount,
      nowMs,
    });
  };
  // Readings arrive every few seconds. Reconciling by id keeps each row's own
  // element, so a tap or the keyboard focus is not lost to an update.
  const [model, setModel] = createStore<SummaryModel>({ ...EMPTY_SUMMARY });
  createComputed(() => setModel(reconcile(compute(), { key: 'id' })));

  const shown = () => (isMobile() ? SHOWN_ON_PHONE : SHOWN);
  const [allNeeds, setAllNeeds] = createSummaryFold('needs');
  const needs = () => (allNeeds() ? model.needs : model.needs.slice(0, shown().needs));
  const moreNeeds = () => {
    const hidden = model.needs.slice(shown().needs);
    const critical = hidden.filter((need) => need.tone === 'critical').length;
    return `Show ${hidden.length} more${critical ? `, ${critical} critical` : ''}`;
  };

  const [allHosts, setAllHosts] = createSummaryFold('hosts');
  const marked = (host: SummaryHost) => host.tone !== 'ok' || host.troubled > 0;
  /** Those with something to say first claim a place, and each stays in its order. */
  const hosts = () => {
    const room = shown().hosts;
    if (allHosts() || model.hosts.length <= room) return model.hosts;
    const chosen = new Set(
      [
        ...model.hosts.filter((host) => isSummaryProblem(host.tone)),
        ...model.hosts.filter((host) => !isSummaryProblem(host.tone) && marked(host)),
        ...model.hosts.filter((host) => !marked(host)),
      ]
        .slice(0, room)
        .map((host) => host.id),
    );
    return model.hosts.filter((host) => chosen.has(host.id));
  };
  const guestsFit = () =>
    !isMobile() &&
    model.hosts.length + Math.ceil(model.guestCount / (isAtLeast('xl') ? 2 : 1)) <=
      LINES_FOR_HOSTS_AND_GUESTS;
  const hasProxmox = () => model.hosts.some((host) => host.platform === 'Proxmox');
  const isEmpty = () => model.hosts.length === 0 && model.checks.total === 0;

  const guestIds = createMemo(() =>
    resources()
      .filter(
        (resource) =>
          resource.platformType === 'proxmox-pve' &&
          (resource.type === 'vm' || resource.type === 'system-container'),
      )
      .map((resource) => resource.id),
  );
  const postures = useProtectionPostures(guestIds);
  const backups = createMemo(() =>
    postures.resolvedOnce() && !postures.response.error
      ? summarizeProtection(postures.postures(), postures.policy())
      : null,
  );
  const backupFact = (): {
    text: string;
    tone: SummaryTone;
    exceptions?: { text: string; tone: SummaryTone }[];
  } => {
    const verdict = backups();
    if (!verdict) {
      return postures.response.error
        ? { text: 'Status could not be read', tone: 'warning' }
        : { text: 'Reading...', tone: 'quiet' };
    }
    return {
      text: verdict.headline,
      tone: verdict.exceptions.some((one) => one.tone !== 'unknown') ? 'warning' : 'ok',
      exceptions: verdict.exceptions.map((one) => ({
        text: `${one.label}: ${one.count.toLocaleString()}`,
        tone: one.tone === 'unknown' ? 'quiet' : 'warning',
      })),
    };
  };
  const alertDelivery = () =>
    canReadDelivery()
      ? describeAlertDelivery(delivery.deliveryHealth(), delivery.phonePushes())
      : null;

  const pools = () => model.pools.slice(0, shown().pools);
  const connections = () => {
    const [first, ...others] = model.unread;
    if (!first) return 'All working';
    return others.length === 0
      ? `${first.name}: ${first.text}`
      : `${model.unread.length} of ${model.hosts.length} can't be read`;
  };

  const [startsHere, setStartsHere] = createSignal(getStartPage() === 'summary');
  const chooseStart = (here: boolean) => {
    setStartPage(here ? 'summary' : null);
    setStartsHere(here);
  };

  const StartPageButton = () => (
    <Button variant="secondary" size="sm" onClick={() => chooseStart(!startsHere())}>
      {startsHere() ? 'Stop starting here' : 'Make this my start page'}
    </Button>
  );

  return (
    <div class="space-y-2" data-testid="summary-page">
      <EstateViewTabs
        active="summary"
        actions={
          <>
            <FeaturePreviewTag feature="summary" />
            <Show when={!isMobile()}>
              <StartPageButton />
            </Show>
          </>
        }
      />
      <Show
        when={!isEmpty()}
        fallback={
          <Show
            when={!loading()}
            fallback={
              <div role="status" class="p-6 text-sm text-muted">
                Reading your systems...
              </div>
            }
          >
            <Show
              when={!error?.()}
              fallback={
                <EmptyState
                  headingLevel={2}
                  tone="warning"
                  title="Pulse could not load your systems"
                  description="This does not mean anything is wrong with them."
                  actions={
                    <Button variant="secondary" size="sm" onClick={() => void refetch()}>
                      Try again
                    </Button>
                  }
                />
              }
            >
              <EmptyState
                headingLevel={2}
                icon={<LayoutListIcon class="h-6 w-6" aria-hidden="true" />}
                title="Nothing to sum up yet"
                description={
                  sessionCanReadInfrastructureSettings()
                    ? 'Add a system and it appears here.'
                    : 'No system has been added yet. Ask a Pulse administrator to add one.'
                }
                actions={
                  <Show when={!kioskMode() && sessionCanReadInfrastructureSettings()}>
                    <ButtonLink
                      href={buildInfrastructureWorkspacePath()}
                      variant="secondary"
                      size="sm"
                    >
                      Add a system
                    </ButtonLink>
                  </Show>
                }
              />
            </Show>
          </Show>
        }
      >
        <div class="grid items-start gap-2 lg:grid-cols-[minmax(0,1fr)_19rem]">
          <div class="min-w-0 space-y-2">
            <section
              class="rounded-md border border-border bg-surface p-2"
              aria-labelledby="summary-needs"
              data-testid="summary-needs"
            >
              <h2 id="summary-needs" class="px-1 text-base font-semibold text-base-content">
                {summaryHeadline(model)}
              </h2>
              <ul hidden={model.needs.length === 0} class="mt-1">
                <For each={needs()}>
                  {(need) => (
                    <li>
                      <RowLink
                        href={need.href}
                        title={[need.text, ...need.others].join('\n')}
                        class="grid min-h-9 grid-cols-[0.5rem_minmax(0,1fr)_auto] content-center items-baseline gap-x-2 rounded-sm px-1 py-1 text-xs sm:min-h-6 sm:grid-cols-[0.5rem_14rem_minmax(0,1fr)_auto] sm:py-0.5 xl:grid-cols-[0.5rem_20rem_minmax(0,1fr)_auto]"
                      >
                        <span class="self-center">
                          <ToneDot tone={need.tone} />
                        </span>
                        <span class="min-w-0 truncate font-medium text-base-content">
                          {need.subject}
                          <Show when={need.where}>
                            <span class="font-normal text-muted"> on {need.where}</span>
                          </Show>
                        </span>
                        <span class="col-span-2 col-start-2 row-start-2 min-w-0 sm:col-span-1 sm:col-start-3 sm:row-start-1 sm:truncate">
                          <span class={toneTextClass(need.tone)}>
                            {need.tone === 'critical' ? 'Critical: ' : ''}
                          </span>
                          {need.text}
                          <Show when={need.others.length > 0}>
                            <span class="text-muted"> and {need.others.length} more</span>
                          </Show>
                        </span>
                        <span class="col-start-3 row-start-1 text-right tabular-nums text-muted sm:col-start-4">
                          <Show when={need.sinceMs}>
                            {formatRelativeTime(need.sinceMs, { compact: true, now: now() })}
                          </Show>
                        </span>
                      </RowLink>
                    </li>
                  )}
                </For>
              </ul>
              <Show when={model.needs.length > shown().needs}>
                <button
                  type="button"
                  class={`min-h-9 px-1 text-xs sm:min-h-6 ${linkClass}`}
                  aria-expanded={allNeeds()}
                  onClick={() => setAllNeeds(!allNeeds())}
                >
                  {allNeeds() ? 'Show fewer' : moreNeeds()}
                </button>
              </Show>
              <Show when={model.upkeep.length > 0}>
                <div class="mt-1 border-t border-border-subtle pt-1.5" data-testid="summary-upkeep">
                  <h3 class="px-1 text-xs font-semibold text-muted">When you have time</h3>
                  <ul>
                    <For each={model.upkeep}>{(job) => <UpkeepRow job={job} />}</For>
                  </ul>
                </div>
              </Show>
              <div class="flex flex-wrap items-center gap-x-4 px-1 text-xs text-muted">
                <Show when={model.acknowledgedAlerts > 0}>
                  <A
                    href="/alerts"
                    class={`inline-flex min-h-7 items-center sm:min-h-6 ${linkClass}`}
                  >
                    {model.acknowledgedAlerts} acknowledged
                  </A>
                </Show>
                <Show when={model.minorFindings > 0}>
                  <A
                    href={PATROL_PATH}
                    class={`inline-flex min-h-7 items-center sm:min-h-6 ${linkClass}`}
                  >
                    {model.minorFindings} minor from Patrol
                  </A>
                </Show>
              </div>
            </section>

            <Show when={model.hosts.length > 0}>
              <section
                class="rounded-md border border-border bg-surface pt-1"
                aria-label="Hosts"
                data-testid="summary-hosts"
              >
                <HostHeadings />
                <ul>
                  <For each={hosts()}>{(host) => <HostRow host={host} open={guestsFit()} />}</For>
                </ul>
                <Show when={model.hosts.length > shown().hosts}>
                  <div class="border-t border-border-subtle px-2">
                    <button
                      type="button"
                      class={`min-h-9 text-xs sm:min-h-7 ${linkClass}`}
                      aria-expanded={allHosts()}
                      onClick={() => setAllHosts(!allHosts())}
                    >
                      {allHosts()
                        ? 'Show fewer hosts'
                        : `Show ${model.hosts.length - hosts().length} more ${
                            model.hosts.length - hosts().length === 1 ? 'host' : 'hosts'
                          }`}
                    </button>
                  </div>
                </Show>
              </section>
            </Show>
          </div>

          <div class="min-w-0 space-y-2">
            <section
              class="rounded-md border border-border bg-surface p-1"
              aria-label="Backups, checks and alerts"
              data-testid="summary-facts"
            >
              <ul>
                <Show when={guestIds().length > 0}>
                  <FactRow
                    href={PROXMOX_BACKUPS_PATH}
                    name="Backups"
                    tone={backupFact().tone}
                    text={backupFact().text}
                    exceptions={backupFact().exceptions}
                  />
                </Show>
                <Show when={model.checks.total > 0}>
                  <FactRow
                    href={AVAILABILITY_PATH}
                    name="Checks"
                    tone={model.checks.answering < model.checks.total ? 'warning' : 'ok'}
                    text={
                      model.checks.answering < model.checks.total
                        ? `${model.checks.answering} of ${model.checks.total} answering`
                        : `All ${model.checks.total} answering`
                    }
                  />
                </Show>
                <Show when={alertDelivery()}>
                  {(line) => (
                    <FactRow
                      href="/alerts/destinations"
                      name="Alerts"
                      tone={line().tone}
                      text={line().text}
                    />
                  )}
                </Show>
                <FactRow
                  href={
                    sessionCanReadInfrastructureSettings()
                      ? buildInfrastructureWorkspacePath()
                      : null
                  }
                  name="Connections"
                  tone={model.unread.length > 0 ? 'warning' : 'ok'}
                  text={connections()}
                />
                <Show when={model.patrol}>
                  {(patrol) => (
                    <FactRow
                      href={PATROL_PATH}
                      name="Patrol"
                      tone="ok"
                      text={
                        <>
                          Checked {patrol().checked.toLocaleString()}{' '}
                          {patrol().checked === 1 ? 'thing' : 'things'}
                          <Show when={patrol().atMs}>
                            {' '}
                            {formatRelativeTime(patrol().atMs, { compact: true, now: now() })}
                          </Show>
                        </>
                      }
                    />
                  )}
                </Show>
              </ul>
            </section>

            <Show when={model.pools.length > 0}>
              <section class="rounded-md border border-border bg-surface p-1">
                <div class="flex items-baseline justify-between gap-2 px-1">
                  <h2 class="text-xs font-semibold text-base-content">Fullest storage</h2>
                  <Show when={hasProxmox()}>
                    <A
                      href={buildProxmoxPath('storage')}
                      class={`inline-flex min-h-7 shrink-0 items-center text-[11px] sm:min-h-6 ${linkClass}`}
                    >
                      Proxmox storage
                    </A>
                  </Show>
                </div>
                <ul>
                  <For each={pools()}>{(pool) => <PoolRow pool={pool} />}</For>
                </ul>
                <Show when={model.pools.length > pools().length}>
                  <p class="px-1 pb-1 text-[11px] text-muted">
                    {(model.pools.length - pools().length).toLocaleString()} more, all less full
                  </p>
                </Show>
              </section>
            </Show>
          </div>
        </div>
      </Show>
      {/* On a phone the tabs need the room at the top, and this is asked once. */}
      <Show when={isMobile() && !kioskMode()}>
        <div class="flex justify-center pt-1">
          <StartPageButton />
        </div>
      </Show>
    </div>
  );
}
