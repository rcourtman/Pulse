import { A } from '@solidjs/router';
import {
  For,
  Show,
  createComputed,
  createEffect,
  createMemo,
  createSignal,
  onMount,
  type JSX,
} from 'solid-js';
import { createStore, reconcile } from 'solid-js/store';
import LayoutListIcon from 'lucide-solid/icons/layout-list';
import { recordSummaryOpen } from '@/api/summaryActivity';
import { FeaturePreviewTag } from '@/components/FeatureRelease';
import { Button, ButtonLink } from '@/components/shared/Button';
import { EmptyState } from '@/components/shared/EmptyState';
import { ProgressBar } from '@/components/shared/ProgressBar';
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
import { getMetricColorClass } from '@/utils/metricThresholds';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getStartPage, setStartPage } from '@/utils/startPage';
import { HostCard, RailRow, RowLink, ToneDot, UpkeepRow, toneTextClass } from './SummaryRows';
import { createSummaryFold } from './summaryFolds';
import {
  EMPTY_SUMMARY,
  buildSummaryModel,
  describeAlertDelivery,
  summaryHeadline,
  type SummaryModel,
} from './summaryModel';

const NEEDS_SHOWN = 10;
const HEALTHY_POOLS_SHOWN = 3;
const CHECKS_SHOWN = 6;
/** Above this, healthy guests fold into their host's line. Nine in ten installs are below it. */
const GUESTS_LISTED = 100;

const linkClass = 'text-blue-700 hover:underline dark:text-blue-300';

function RailSection(props: {
  title: string;
  link?: { href: string; label: string };
  children: JSX.Element;
}) {
  return (
    <section class="rounded-md border border-border bg-surface p-2">
      <div class="mb-1 flex items-baseline justify-between gap-2 px-1">
        <h2 class="text-xs font-semibold text-base-content">{props.title}</h2>
        <Show when={props.link}>
          {(link) => (
            <A
              href={link().href}
              class={`-my-1.5 inline-flex min-h-7 shrink-0 items-center text-[11px] sm:-my-1 sm:min-h-6 ${linkClass}`}
            >
              {link().label}
            </A>
          )}
        </Show>
      </div>
      {props.children}
    </section>
  );
}

export function SummarySurface() {
  const { resources, loading, error, refetch } = useResources();
  const ws = useWebSocket();
  const kioskMode = useKioskMode();
  const { isMobile } = useBreakpoint();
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

  const [allNeeds, setAllNeeds] = createSummaryFold('needs');
  const needs = () => (allNeeds() ? model.needs : model.needs.slice(0, NEEDS_SHOWN));
  const fold = () => isMobile() || model.guestCount > GUESTS_LISTED;
  const hasProxmox = () => model.groups.some((group) => group.id === 'proxmox');
  const isEmpty = () => model.hostCount === 0 && model.checks.length === 0;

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
  const alertDelivery = () =>
    canReadDelivery()
      ? describeAlertDelivery(delivery.deliveryHealth(), delivery.phonePushes())
      : null;

  // Everything marked, then the fullest of the rest.
  const pools = () => model.pools.slice(0, model.poolsMarked + HEALTHY_POOLS_SHOWN);
  const checks = () => model.checks.slice(0, Math.max(CHECKS_SHOWN, model.checksDown));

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
        <section
          class="rounded-md border border-border bg-surface p-2 sm:p-3"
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
                    class="grid min-h-9 grid-cols-[0.5rem_minmax(0,1fr)_auto] content-center items-baseline gap-x-2 rounded-sm px-1 py-1 text-xs sm:min-h-6 sm:grid-cols-[0.5rem_14rem_minmax(0,1fr)_auto] sm:py-0.5 lg:grid-cols-[0.5rem_20rem_minmax(0,1fr)_auto] xl:grid-cols-[0.5rem_26rem_minmax(0,1fr)_auto]"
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
          <Show when={model.needs.length > NEEDS_SHOWN}>
            <button
              type="button"
              class={`min-h-9 px-1 text-xs sm:min-h-6 ${linkClass}`}
              aria-expanded={allNeeds()}
              onClick={() => setAllNeeds(!allNeeds())}
            >
              {allNeeds() ? 'Show fewer' : `Show ${model.needs.length - NEEDS_SHOWN} more`}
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
              <A href="/alerts" class={`inline-flex min-h-7 items-center sm:min-h-6 ${linkClass}`}>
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
            <Show when={model.patrol}>
              {(patrol) => (
                <A
                  href={PATROL_PATH}
                  class={`inline-flex min-h-7 items-center sm:min-h-6 ${linkClass}`}
                >
                  Patrol checked {patrol().checked.toLocaleString()}{' '}
                  {patrol().checked === 1 ? 'thing' : 'things'}
                  <Show when={patrol().atMs}>
                    {' '}
                    {formatRelativeTime(patrol().atMs, { now: now() })}
                  </Show>
                </A>
              )}
            </Show>
          </div>
        </section>

        <div class="grid gap-2 lg:grid-cols-[minmax(0,1fr)_19rem]">
          <div class="space-y-2">
            <For each={model.groups}>
              {(group) => (
                <section aria-label={group.label}>
                  <div class="flex items-baseline justify-between px-2 pb-0.5">
                    <h2 class="text-xs font-semibold text-muted">{group.label}</h2>
                  </div>
                  <div class="columns-1 gap-2 xl:columns-2 2xl:columns-3">
                    <For each={group.hosts}>{(host) => <HostCard host={host} fold={fold()} />}</For>
                  </div>
                </section>
              )}
            </For>
          </div>

          <div class="space-y-2">
            <Show when={model.pools.length > 0}>
              <RailSection
                title="Storage"
                link={
                  hasProxmox()
                    ? { href: buildProxmoxPath('storage'), label: 'Proxmox storage' }
                    : undefined
                }
              >
                <ul>
                  <For each={pools()}>
                    {(pool) => (
                      <RailRow {...pool}>
                        <Show when={pool.usedPercent !== undefined}>
                          <span class="w-10 shrink-0">
                            <ProgressBar
                              value={pool.usedPercent!}
                              class="h-1.5"
                              fillClass={getMetricColorClass(pool.usedPercent!, 'disk')}
                            />
                          </span>
                          <span class="w-8 text-right">{Math.round(pool.usedPercent!)}%</span>
                        </Show>
                      </RailRow>
                    )}
                  </For>
                </ul>
                <Show when={model.pools.length > pools().length}>
                  <p class="px-1 pt-1 text-[11px] text-muted">
                    {model.pools.length - pools().length} more, all less full
                  </p>
                </Show>
              </RailSection>
            </Show>

            <Show when={guestIds().length > 0}>
              <RailSection
                title="Backups"
                link={{ href: PROXMOX_BACKUPS_PATH, label: 'All backups' }}
              >
                <Show
                  when={backups()}
                  fallback={
                    <p class="px-1 text-xs text-muted">
                      {postures.response.error
                        ? 'Backup status could not be read'
                        : 'Checking backups...'}
                    </p>
                  }
                >
                  {(verdict) => (
                    <>
                      <p class="px-1 text-xs text-base-content">{verdict().headline}</p>
                      <ul>
                        <For each={verdict().exceptions}>
                          {(exception) => (
                            <li class="flex justify-between gap-2 px-1 text-xs">
                              <span
                                class={
                                  exception.tone === 'unknown'
                                    ? 'text-muted'
                                    : toneTextClass('warning')
                                }
                              >
                                {exception.label}
                              </span>
                              <span class="tabular-nums text-muted">{exception.count}</span>
                            </li>
                          )}
                        </For>
                      </ul>
                    </>
                  )}
                </Show>
              </RailSection>
            </Show>

            <Show when={model.checks.length > 0}>
              <RailSection title="Checks" link={{ href: AVAILABILITY_PATH, label: 'All checks' }}>
                <ul>
                  <For each={checks()}>
                    {(check) => (
                      <RailRow {...check}>
                        <Show when={check.latencyMs !== undefined}>
                          {Math.round(check.latencyMs!)} ms
                        </Show>
                      </RailRow>
                    )}
                  </For>
                </ul>
                <Show when={model.checks.length > checks().length}>
                  <p class="px-1 pt-1 text-[11px] text-muted">
                    {model.checks.length - checks().length} more, none failing
                  </p>
                </Show>
              </RailSection>
            </Show>

            <RailSection
              title="Pulse itself"
              link={
                sessionCanReadInfrastructureSettings()
                  ? { href: buildInfrastructureWorkspacePath(), label: 'Connections' }
                  : undefined
              }
            >
              <ul>
                <For
                  each={model.unread}
                  fallback={<RailRow href={null} tone="ok" name="Reading every system" />}
                >
                  {(item) => (
                    <RailRow href={item.href} tone="warning" name={item.name} note={item.text} />
                  )}
                </For>
                <Show when={alertDelivery()}>
                  {(line) => (
                    <RailRow href="/alerts/destinations" tone={line().tone} name={line().text} />
                  )}
                </Show>
              </ul>
            </RailSection>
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
