import { A } from '@solidjs/router';
import {
  For,
  Show,
  Suspense,
  createComputed,
  createEffect,
  createMemo,
  createSignal,
  lazy,
  onMount,
} from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import ActivityIcon from 'lucide-solid/icons/activity';
import ArchiveIcon from 'lucide-solid/icons/archive';
import BellIcon from 'lucide-solid/icons/bell';
import CheckIcon from 'lucide-solid/icons/check';
import HardDriveIcon from 'lucide-solid/icons/hard-drive';
import LayoutListIcon from 'lucide-solid/icons/layout-list';
import PackageSearchIcon from 'lucide-solid/icons/package-search';
import PlugIcon from 'lucide-solid/icons/plug';
import ShieldCheckIcon from 'lucide-solid/icons/shield-check';
import TriangleAlertIcon from 'lucide-solid/icons/triangle-alert';
import { recordSummaryOpen } from '@/api/summaryActivity';
import { FeaturePreviewTag } from '@/components/FeatureRelease';
import { Button, ButtonLink } from '@/components/shared/Button';
import { FeatureIntroduction, useIntroductionShown } from '@/components/shared/FeatureIntroduction';
import { EmptyState } from '@/components/shared/EmptyState';
import { buildInfrastructureWorkspacePath } from '@/components/Settings/infrastructureWorkspaceModel';
import { useWebSocket } from '@/contexts/appRuntime';
import { useAlertDeliveryPausedReason } from '@/features/alerts/useAlertDeliveryPausedReason';
import { useNotificationDeliveryHealth } from '@/features/alerts/useNotificationDeliveryHealth';
import { EstateViewTabs } from '@/features/infrastructureMap/EstateViewTabs';
import type { EstateView } from '@/features/infrastructureMap/estateView';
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
  SUMMARY_PATH,
  buildProxmoxPath,
  SOFTWARE_UPDATES_PATH,
} from '@/routing/resourceLinks';
import { softwareUpdateRows } from '@/features/softwareUpdates/model';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { updatesFact } from './updatesFact';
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
  FACT_LOOK,
  FactRow,
  NeedName,
  NeedRow,
  PanelHeading,
  PoolRow,
  RULED_GRID_CLASS,
  SUMMARY_PANEL_CLASS,
  UpkeepRow,
  toneTextClass,
} from './SummaryRows';
import { RecentlyUpdatedLine } from './RecentlyUpdatedLine';
import { SystemCard, hasReadings } from './SummarySystems';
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

// The page is one screen on a typical install, and two or so on a phone. Nine in
// ten installs have nine hosts or fewer.
const SHOWN = { needs: 8, hosts: 8, pools: 6 };
const SHOWN_ON_PHONE = { needs: 5, hosts: 6, pools: 3 };
/** A list this short sits beside the headline instead of filling a column. */
const FEW = 3;
/** Where many things are critical, a colour behind each would single out none. */
const LIT = 3;
/** Guests are listed from the start only where every one of them fits on that screen. */
const LINES_FOR_HOSTS_AND_GUESTS = 13;
const LINES_PER_HOST = 3;

// The map is a lot of code, and many people never open it.
const EstateMap = lazy(() => import('@/features/infrastructureMap/EstateMap'));

const counted = (count: number, one: string, many = `${one}s`) =>
  `${count.toLocaleString()} ${count === 1 ? one : many}`;

const linkClass = 'text-blue-700 hover:underline dark:text-blue-300';

export function SummarySurface(props: { view?: EstateView } = {}) {
  const onMap = () => props.view === 'map';
  const { resources, snapshot, loading, error, refetch } = useResources();
  const ws = useWebSocket();
  const kioskMode = useKioskMode();
  const introducing = useIntroductionShown('summary');
  const { isMobile, isAtLeast } = useBreakpoint();
  const now = useRelativeTimeNow();
  const delivery = useNotificationDeliveryHealth();
  const { pausedReason } = useAlertDeliveryPausedReason();
  const canReadDelivery = () => sessionCanReadNotificationHealth();
  let deliveryAsked = false;
  createEffect(() => {
    if (!canReadDelivery() || deliveryAsked) return;
    deliveryAsked = true;
    void delivery.loadDeliveryHealth();
  });
  // Counted once per browser session, in either view. Nothing the page lists is sent.
  onMount(recordSummaryOpen);
  patrolRoundsStore.use();

  const compute = (): SummaryModel => {
    const alerts = Object.values({ ...ws.activeAlerts });
    const nowMs = now();
    return buildSummaryModel({
      resources: snapshot(),
      map: buildInfrastructureMapModel(snapshot(), {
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

  const updates = createMemo(() =>
    isFeatureAvailable('softwareUpdates')
      ? updatesFact(softwareUpdateRows(resources(), now()))
      : undefined,
  );

  const nothingListed = () =>
    !model.backupReview &&
    model.needs.length + model.upkeep.length + model.acknowledgedAlerts + model.minorFindings === 0;
  /** With next to nothing to list beside them, the systems take the whole width. */
  const isCalm = () =>
    model.needs.length + model.upkeep.length + Number(!!model.backupReview) <= FEW;
  const shown = () =>
    isMobile() ? SHOWN_ON_PHONE : { ...SHOWN, hosts: isCalm() ? 12 : SHOWN.hosts };
  const [allNeeds, setAllNeeds] = createSummaryFold('needs');
  const needs = () => (allNeeds() ? model.needs : model.needs.slice(0, shown().needs));
  const moreNeeds = () => {
    const hidden = model.needs.slice(shown().needs);
    const critical = hidden.filter((need) => need.tone === 'critical').length;
    return `Show ${hidden.length} more${critical ? `, ${critical} critical` : ''}`;
  };

  const [allHosts, setAllHosts] = createSummaryFold('hosts');
  const marked = (host: SummaryHost) => host.tone !== 'ok' || host.troubled > 0;
  /** One with nothing to show is a short card, so it goes after the full ones. */
  const shortLast = (list: readonly SummaryHost[]) => [
    ...list.filter((host) => hasReadings(host) && !host.off),
    ...list.filter((host) => !hasReadings(host) || host.off),
  ];
  /** Those with something to say first claim a place, and each stays in its order. */
  const hosts = () => {
    const room = shown().hosts;
    if (allHosts() || model.hosts.length <= room) return shortLast(model.hosts);
    const chosen = new Set(
      [
        ...model.hosts.filter((host) => isSummaryProblem(host.tone)),
        ...model.hosts.filter((host) => !isSummaryProblem(host.tone) && marked(host)),
        ...model.hosts.filter((host) => !marked(host)),
      ]
        .slice(0, room)
        .map((host) => host.id),
    );
    return shortLast(model.hosts.filter((host) => chosen.has(host.id)));
  };
  const guestsFit = () =>
    !isMobile() &&
    model.hosts.length * LINES_PER_HOST +
      Math.ceil(model.guestCount / (isCalm() && isAtLeast('xl') ? 3 : 2)) <=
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
  const backupFact = createMemo(
    (): {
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
      const failed = postures
        .postures()
        .filter((item) => item.reason === 'source-failed' && item.state !== 'excluded');
      const failedId = failed.length === 1 ? failed[0].subjectResourceId : undefined;
      // Patrol lists a failed backup with the issues, and an older server with the other backups.
      const failedName =
        model.needs.find((need) => need.id === failedId)?.subject ??
        model.backupReview?.things.find((thing) => thing.id === failedId)?.name;
      return {
        text: verdict.headline,
        tone:
          verdict.tone === 'protected'
            ? 'ok'
            : verdict.tone === 'attention' || verdict.tone === 'unprotected'
              ? 'warning'
              : 'quiet',
        exceptions: verdict.exceptions.map((one) => ({
          text:
            one.id === 'source-failed' && one.count === 1 && failedName
              ? `${one.label}: ${failedName}`
              : `${one.label}: ${one.count.toLocaleString()}`,
          tone: one.tone === 'unknown' ? 'quiet' : 'warning',
        })),
      };
    },
  );
  const backupNotice = () => {
    if (!guestIds().length) return;
    if (postures.response.error) return 'Pulse could not read backup status';
    const verdict = backups();
    if (!verdict || verdict.tone === 'checking') return 'Checking backups...';
    if (verdict.tone === 'attention' || verdict.tone === 'unprotected')
      return 'Backups need attention';
    if (verdict.tone === 'unknown' && verdict.exceptions.length)
      return 'Some backup statuses are unknown';
  };
  const BackupFact = () => (
    <FactRow
      href={PROXMOX_BACKUPS_PATH}
      icon={ArchiveIcon}
      name="Backups"
      tone={backupFact().tone}
      text={backupFact().text}
      exceptions={backupFact().exceptions}
    />
  );

  const alertDelivery = () =>
    canReadDelivery()
      ? describeAlertDelivery(delivery.deliveryHealth(), delivery.phonePushes(), pausedReason())
      : null;

  const [allPools, setAllPools] = createSummaryFold('pools');
  const pools = () => (allPools() ? model.pools : model.pools.slice(0, shown().pools));
  const connections = () => {
    const [first, ...others] = model.unread;
    if (!first) return 'All working';
    // The list above already names it, so here it is only counted.
    return others.length === 0 && !first.listed
      ? `${first.name}: ${first.text}`
      : `${model.hosts.length - model.unread.length} of ${model.hosts.length} reporting`;
  };
  const criticalNeeds = () => model.needs.filter((need) => need.tone === 'critical').length;

  /** Until the alerts are read, the page can't say that nothing needs anyone. */
  const alertsRead = ws.activeAlertsHydrationStatus;
  const overall = (): SummaryTone => {
    if (criticalNeeds() > 0) return 'critical';
    if (alertsRead() === 'pending') return 'quiet';
    if (model.needs.length > 0 || model.backupReview || alertsRead() === 'unavailable')
      return 'warning';
    if (backupNotice()) return backupFact().tone;
    return model.samplesExpired || model.unread.length > 0 ? 'quiet' : 'ok';
  };
  /** The other half of the answer: how much is as it should be. */
  const runningWell = () => {
    // Old readings don't say what runs now, and "0 of 36" would read as an outage.
    if (model.samplesExpired || alertsRead() === 'pending') return '';
    if (alertsRead() === 'unavailable') {
      return model.needs.length > 0
        ? 'Pulse could not read your alerts, so more may need you.'
        : 'Something may need you that this page does not show.';
    }
    const running = model.hosts.flatMap((host) => host.guests.filter((guest) => !guest.off));
    const well = running.filter((guest) => guest.tone === 'ok').length;
    if (running.length === 0) {
      const total = model.hosts.length;
      const up = model.hosts.filter((host) => host.tone === 'ok').length;
      // With checks alone there are no systems to count. The checks say how they are.
      if (total === 0) return '';
      if (total === 1) return up === 1 ? 'Your system is fine.' : '';
      if (up === total) return `All ${total.toLocaleString()} systems are fine.`;
      return `${up.toLocaleString()} of ${total.toLocaleString()} systems are fine.`;
    }
    if (running.length === 1) return well === 1 ? '1 guest or app is running well.' : '';
    return well === running.length
      ? `All ${well.toLocaleString()} guests and apps are running well.`
      : `${well.toLocaleString()} of ${running.length.toLocaleString()} guests and apps are running well.`;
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

  const introductionCount = () => {
    const systems = `${model.hosts.length === 1 ? 'is' : 'are'} your ${counted(model.hosts.length, 'system')}`;
    return model.guestCount > 0
      ? `${systems} with the ${counted(model.guestCount, 'guest or app', 'guests and apps')} on ${model.hosts.length === 1 ? 'it' : 'them'}`
      : systems;
  };

  /** The worst by name, so the list is still there while the map has the screen. */
  const NeedNames = () => {
    const names = () => model.needs.slice(0, isAtLeast('2xl') ? 4 : isAtLeast('xl') ? 3 : 2);
    const more = () => model.needs.length - names().length;
    return (
      <Show when={model.needs.length > 0}>
        <div class="flex min-w-0 items-center gap-1" data-testid="summary-need-names">
          <ul class="flex min-w-0 items-center gap-1" aria-label="What needs you">
            <For each={names()}>{(need) => <NeedName need={need} />}</For>
          </ul>
          <Show when={more() > 0}>
            <A
              href={SUMMARY_PATH}
              class={`inline-flex min-h-10 shrink-0 items-center px-2 text-[13px] sm:min-h-8 ${linkClass}`}
            >
              {more().toLocaleString()} more
            </A>
          </Show>
        </div>
      </Show>
    );
  };

  // The same few ids arrive with every reading. The map is only drawn again for new ones.
  const resting = createMemo(() => new Set(model.resting), undefined, {
    equals: (before, after) =>
      before.size === after.size && [...after].every((id) => before.has(id)),
  });

  const MapView = () => (
    <Suspense
      fallback={
        <div role="status" class="p-6 text-sm text-muted">
          Drawing the map...
        </div>
      }
    >
      <EstateMap lead={NeedNames} resting={resting()} />
    </Suspense>
  );

  const ViewAndTag = () => (
    <div class="ml-auto flex shrink-0 items-center gap-2">
      <FeaturePreviewTag feature="summary" />
      <EstateViewTabs active={onMap() ? 'map' : 'cards'} />
    </div>
  );

  /** The same line above both views, so switching moves only what is below it. */
  const Headline = () => (
    <div class="flex flex-wrap items-center gap-x-3 gap-y-2 px-1 pb-1">
      <div class="flex min-w-0 flex-1 basis-72 items-center gap-3">
        <span
          class={`grid h-11 w-11 shrink-0 place-items-center rounded-full ${FACT_LOOK[overall()]}`}
          aria-hidden="true"
        >
          <Show
            when={overall() === 'ok'}
            fallback={<TriangleAlertIcon class="h-6 w-6" aria-hidden="true" />}
          >
            <CheckIcon class="h-6 w-6" aria-hidden="true" />
          </Show>
        </span>
        <div class="min-w-0 flex-1">
          <h2
            id="summary-needs"
            class="text-xl font-semibold leading-tight tracking-tight text-heading sm:text-2xl"
          >
            {summaryHeadline(model, alertsRead(), backupNotice())}
          </h2>
          <p class="text-sm text-muted" data-testid="summary-running">
            <Show
              when={criticalNeeds() > 0 && (model.samplesExpired || alertsRead() === 'pending')}
            >
              <span class={`font-medium ${toneTextClass('critical')}`}>
                {criticalNeeds().toLocaleString()} critical.{' '}
              </span>
            </Show>
            {runningWell()}
          </p>
          <RecentlyUpdatedLine />
          <Show when={alertsRead() === 'unavailable'}>
            <Button
              variant="secondary"
              size="sm"
              class="mt-2"
              onClick={() => void ws.refreshActiveAlerts()}
            >
              Read alerts again
            </Button>
          </Show>
        </div>
      </div>
      <ViewAndTag />
    </div>
  );

  return (
    <div class="space-y-2" data-testid="summary-page">
      <Show when={!isEmpty()} fallback={<ViewAndTag />}>
        <Headline />
        <Show when={!onMap()}>
          <FeatureIntroduction
            feature="summary"
            title="Everything Pulse monitors, on one page"
            lead={`The most urgent issues come first. Below ${introductionCount()}, then backups, checks, disks and storage.`}
            action={<StartPageButton />}
          />
        </Show>
      </Show>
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
        <Show when={!onMap()} fallback={<MapView />}>
          <div
            class={`grid items-start gap-x-6 gap-y-4 pt-1 ${
              isCalm()
                ? ''
                : 'lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] xl:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]'
            }`}
          >
            <section
              class="min-w-0"
              hidden={nothingListed()}
              aria-labelledby="summary-needs"
              data-testid="summary-needs"
            >
              <div class="min-w-0 space-y-3">
                <div class={SUMMARY_PANEL_CLASS} hidden={model.needs.length === 0}>
                  <ul aria-label="Issues" class="divide-y divide-border">
                    <For each={needs()}>
                      {(need) => (
                        <NeedRow
                          need={need}
                          lit={need.tone === 'critical' && criticalNeeds() <= LIT}
                          when={
                            need.sinceMs
                              ? formatRelativeTime(need.sinceMs, { compact: true, now: now() })
                              : need.lastSeenMs
                                ? `Last seen ${formatRelativeTime(need.lastSeenMs, { compact: true, now: now() })}`
                                : undefined
                          }
                        />
                      )}
                    </For>
                  </ul>
                  <Show when={model.needs.length > shown().needs}>
                    <button
                      type="button"
                      class={`block min-h-9 w-full border-t border-border px-3 text-left text-[13px] ${linkClass}`}
                      aria-expanded={allNeeds()}
                      onClick={() => setAllNeeds(!allNeeds())}
                    >
                      {allNeeds() ? 'Show fewer' : moreNeeds()}
                    </button>
                  </Show>
                </div>
                <Show when={model.backupReview}>
                  {(review) => (
                    <ul
                      class={`${SUMMARY_PANEL_CLASS} divide-y divide-border`}
                      data-testid="summary-backup-review"
                    >
                      <Show when={guestIds().length > 0}>
                        <BackupFact />
                      </Show>
                      <UpkeepRow job={review()} />
                    </ul>
                  )}
                </Show>
                <Show when={model.upkeep.length > 0}>
                  <div class={SUMMARY_PANEL_CLASS} data-testid="summary-upkeep">
                    <PanelHeading>Maintenance</PanelHeading>
                    <ul class="divide-y divide-border">
                      <For each={model.upkeep}>{(job) => <UpkeepRow job={job} />}</For>
                    </ul>
                  </div>
                </Show>
                <div class="flex flex-wrap items-center gap-x-4 px-2.5 text-[13px] text-muted">
                  <Show when={model.acknowledgedAlerts > 0}>
                    <A href="/alerts" class={`inline-flex min-h-8 items-center ${linkClass}`}>
                      {model.acknowledgedAlerts} acknowledged
                    </A>
                  </Show>
                  <Show when={model.minorFindings > 0}>
                    <A href={PATROL_PATH} class={`inline-flex min-h-8 items-center ${linkClass}`}>
                      {model.minorFindings} minor from Patrol
                    </A>
                  </Show>
                </div>
              </div>
            </section>

            <div class="min-w-0 space-y-4">
              <Show when={model.hosts.length > 0}>
                <section aria-label="Hosts" data-testid="summary-hosts">
                  <h2 class="mb-2 flex items-baseline gap-2 text-sm font-semibold text-heading">
                    Systems{' '}
                    <span class="text-xs font-normal tabular-nums text-muted">
                      {model.hosts.length.toLocaleString()}
                    </span>
                  </h2>
                  <ul
                    class={`grid grid-flow-row-dense grid-cols-1 gap-3 sm:grid-cols-2 ${isCalm() ? 'xl:grid-cols-3' : 'min-[1650px]:grid-cols-3'}`}
                  >
                    <For each={hosts()}>
                      {(host) => (
                        <SystemCard
                          host={host}
                          open={guestsFit()}
                          only={model.hosts.length === 1}
                          roomy={isCalm()}
                        />
                      )}
                    </For>
                  </ul>
                  <Show when={model.hosts.length > shown().hosts}>
                    <button
                      type="button"
                      class={`min-h-9 px-2 text-[13px] ${linkClass}`}
                      aria-expanded={allHosts()}
                      onClick={() => setAllHosts(!allHosts())}
                    >
                      {allHosts()
                        ? 'Show fewer hosts'
                        : `Show ${model.hosts.length - hosts().length} more ${
                            model.hosts.length - hosts().length === 1 ? 'host' : 'hosts'
                          }`}
                    </button>
                  </Show>
                </section>
              </Show>

              <Show when={model.pools.length > 0}>
                <section class={SUMMARY_PANEL_CLASS} aria-labelledby="summary-storage">
                  <PanelHeading
                    id="summary-storage"
                    action={
                      <Show when={hasProxmox()}>
                        <A
                          href={buildProxmoxPath('storage')}
                          class={`inline-flex min-h-9 shrink-0 items-center text-xs ${linkClass}`}
                        >
                          Proxmox storage
                        </A>
                      </Show>
                    }
                  >
                    Fullest storage
                  </PanelHeading>
                  <ul class={`${RULED_GRID_CLASS} grid-cols-1 sm:grid-cols-2 xl:grid-cols-3`}>
                    <For each={pools()}>{(pool) => <PoolRow pool={pool} />}</For>
                  </ul>
                  <Show when={model.pools.length > shown().pools}>
                    <button
                      type="button"
                      class={`relative block min-h-10 w-full border-t border-border px-3 text-left text-[13px] sm:min-h-9 ${linkClass}`}
                      aria-expanded={allPools()}
                      onClick={() => setAllPools(!allPools())}
                    >
                      {allPools()
                        ? 'Show less storage'
                        : `Show all ${model.pools.length.toLocaleString()} storage locations`}
                    </button>
                  </Show>
                </section>
              </Show>
            </div>
            <section
              class={`${SUMMARY_PANEL_CLASS} lg:col-span-full`}
              aria-label="Monitoring status"
              data-testid="summary-facts"
            >
              <ul
                class={`${RULED_GRID_CLASS} grid-cols-2 sm:grid-cols-3 xl:grid-cols-[repeat(auto-fit,minmax(11rem,1fr))]`}
              >
                <Show when={guestIds().length > 0 && !model.backupReview}>
                  <BackupFact />
                </Show>
                <Show when={model.checks.total > 0}>
                  <FactRow
                    href={AVAILABILITY_PATH}
                    icon={ActivityIcon}
                    name="Checks"
                    tone={model.checks.answering < model.checks.total ? 'warning' : 'ok'}
                    text={
                      model.checks.answering < model.checks.total
                        ? `${model.checks.answering} of ${model.checks.total} answering`
                        : model.checks.total === 1
                          ? 'Answering'
                          : `All ${model.checks.total} answering`
                    }
                  />
                </Show>
                <Show when={model.disks.read > 0}>
                  <FactRow
                    href={hasProxmox() ? buildProxmoxPath('storage') : null}
                    icon={HardDriveIcon}
                    name="Disks"
                    tone={model.disks.healthy < model.disks.read ? 'warning' : 'ok'}
                    text={
                      model.disks.healthy < model.disks.read
                        ? `${model.disks.healthy} of ${model.disks.read} healthy`
                        : model.disks.read === 1
                          ? 'Healthy'
                          : `All ${model.disks.read} healthy`
                    }
                    exceptions={
                      model.disks.unread > 0
                        ? [{ text: `Health not reported: ${model.disks.unread}`, tone: 'quiet' }]
                        : []
                    }
                  />
                </Show>
                <Show when={alertDelivery()}>
                  {(line) => (
                    <FactRow
                      href="/alerts/destinations"
                      icon={BellIcon}
                      name="Alerts"
                      tone={line().tone}
                      text={line().text}
                    />
                  )}
                </Show>
                <Show when={updates()}>
                  {(fact) => (
                    <FactRow
                      href={SOFTWARE_UPDATES_PATH}
                      icon={PackageSearchIcon}
                      name="Updates"
                      tone={fact().tone}
                      text={fact().text}
                      exceptions={fact().exceptions}
                      foldExceptions={false}
                    />
                  )}
                </Show>
                <FactRow
                  href={
                    sessionCanReadInfrastructureSettings()
                      ? buildInfrastructureWorkspacePath()
                      : null
                  }
                  icon={PlugIcon}
                  name="Connections"
                  tone={model.unread.length > 0 ? 'warning' : 'ok'}
                  text={connections()}
                />
                <Show when={model.patrol}>
                  {(patrol) => (
                    <FactRow
                      href={PATROL_PATH}
                      icon={ShieldCheckIcon}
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
          </div>
        </Show>
      </Show>
      {/* The introduction asks first. After that it takes no room at the top. */}
      <Show when={!kioskMode() && !onMap() && (isEmpty() || !introducing())}>
        <div class="flex justify-center pt-2 lg:justify-end">
          <StartPageButton />
        </div>
      </Show>
    </div>
  );
}
