import { Show, createMemo, onCleanup, type Accessor, type Component, type JSX } from 'solid-js';
import {
  InlineDetailPanel,
  compactDetailRows,
  compactDetailSections,
  makeDetailRow,
  type DetailRow,
  type DetailSection,
  type DetailValueTone,
} from '@/components/shared/DetailSectionTable';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { StatusDot } from '@/components/shared/StatusDot';
import { TableCell } from '@/components/shared/Table';
import { ResourceNameWithWebInterfaceLink } from '@/components/shared/WebInterfaceLink';
import {
  compareStaleSourceItems,
  describeStaleSourceItems,
  pickLongerReportedAge,
  type StaleSourceItem,
} from '@/features/platformPage/staleSourceSummary';
import {
  getSimpleStatusIndicator,
  type StatusIndicator,
  type StatusIndicatorVariant,
} from '@/utils/status';
import { asTrimmedString } from '@/utils/stringUtils';
import {
  PlatformTableNumberValue,
  formatPlatformTableBytesValue,
  getPlatformTableCellClassForKind,
} from '@/features/platformPage/sharedPlatformPage';
import { RecordOwnerLink } from '@/features/platformPage/RecordOwnerLink';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import type { Resource } from '@/types/resource';
import { getPlatformStatusTextToneClass } from '@/features/platformPage/platformStatusTone';
import {
  useDockerHostIdentities,
  useDockerSwarmStaleBannerScope,
  type DockerHostIdentities,
  type DockerSwarmBannerSection,
} from './dockerHostIdentity';
import {
  applyDockerSourceFreshness,
  formatDockerStaleCueLabel,
  getDockerStaleNotice,
  filterDockerResources,
  filterDockerStorageResources,
  getDockerStorageStaleNotice,
  isDockerCollectionErrorNotice,
  resolveDockerStaleNoticeAt,
  type DockerFreshnessKind,
  type DockerResourceStatusFilter,
  type DockerStorageFilter,
  type DockerStaleNotice,
} from './dockerPageModel';
import { DockerImageReferenceText } from './DockerImageReferenceText';
import { DockerSplitText } from './DockerSplitText';
import { splitDockerVolumeName } from './dockerImageReference';
import { makeDetailTimestampRow } from '@/features/platformPage/platformDetailTimestampRow';

export type DockerNativeTableProps = {
  resources: Resource[];
  emptyIcon: JSX.Element;
  emptyTitle: string;
  emptyDescription: string;
  title?: JSX.Element;
  showToolbar?: boolean;
  externalSearch?: () => string;
  externalStatus?: () => DockerResourceStatusFilter;
};

export const dockerTextValue = (value: string | undefined): string => asTrimmedString(value) || '—';

export const dockerNumberValue = (value: number | undefined): JSX.Element =>
  PlatformTableNumberValue({ value });

export const dockerByteValue = (value: number | undefined): string =>
  formatPlatformTableBytesValue(value);

export const dockerCpuValue = (nanoCpus: number | undefined): string => {
  if (typeof nanoCpus !== 'number' || nanoCpus <= 0) return '—';
  const cpus = nanoCpus / 1_000_000_000;
  return cpus >= 10 ? `${Math.round(cpus)}` : cpus.toFixed(cpus % 1 === 0 ? 0 : 1);
};

export const dockerJoinValues = (
  values: readonly (string | undefined)[] | undefined,
  empty = '—',
): string => {
  const joined = (values ?? [])
    .map((value) => asTrimmedString(value))
    .filter((value): value is string => typeof value === 'string' && value.length > 0)
    .join(', ');
  return joined || empty;
};

export const dockerLabelsSummary = (labels: Record<string, string> | undefined): string => {
  if (!labels || Object.keys(labels).length === 0) return '—';
  return Object.entries(labels)
    .slice(0, 3)
    .map(([key, value]) => `${key}=${value}`)
    .join(', ');
};

export const dockerResourceName = (resource: Resource): string =>
  asTrimmedString(resource.name) || asTrimmedString(resource.displayName) || resource.id;

// State words read in their row dot's colour, without a second dot; the
// platform helper owns the tones every platform table shares.
export const dockerStateTextToneClass = (variant: StatusIndicatorVariant | null): string =>
  getPlatformStatusTextToneClass(variant);

// Ticks on the shared relative-time clock; aria-live="off" prevents the outer
// role="status" notice from re-announcing on every tick.
const DockerStaleReadingsNoticeLive: Component<{
  notice: DockerStaleNotice;
}> = (props) => {
  const now = useRelativeTimeNow();
  const resolved = () => resolveDockerStaleNoticeAt(props.notice, now());
  return (
    <span aria-live="off">
      <span class="font-medium">{resolved().label}.</span> {resolved().detail}
    </span>
  );
};

export const DockerStaleReadingsNoticeContent: Component<{
  notice: DockerStaleNotice;
}> = (props) => (
  <Show
    when={typeof props.notice.lastReadingMs === 'number'}
    fallback={
      <>
        <span class="font-medium">{props.notice.label}.</span> {props.notice.detail}
      </>
    }
  >
    <DockerStaleReadingsNoticeLive notice={props.notice} />
  </Show>
);

export const DockerStaleReadingsNotice: Component<{
  notice: DockerStaleNotice | null | undefined;
  class?: string;
}> = (props) => (
  <Show when={props.notice}>
    {(stale) => (
      <div class={props.class} data-testid="docker-stale-readings-notice">
        <InlineNotice tone="warning" role="status">
          <DockerStaleReadingsNoticeContent notice={stale()} />
        </InlineNotice>
      </div>
    )}
  </Show>
);

interface DockerStaleSourceSummary {
  items: StaleSourceItem[];
  staleCount: number;
}

export const summarizeStaleDockerSources = (
  resources: readonly Resource[],
  hostIdentities: DockerHostIdentities,
  getNotice: (resource: Resource) => DockerStaleNotice | null = getDockerStaleNotice,
  filterKind?: DockerFreshnessKind,
): DockerStaleSourceSummary => {
  const byHost = new Map<string, StaleSourceItem>();
  let staleCount = 0;

  for (const resource of resources) {
    const notice = getNotice(resource);
    if (!notice) continue;
    if (filterKind) {
      const noticeKind: DockerFreshnessKind = isDockerCollectionErrorNotice(notice)
        ? 'collection-error'
        : 'stale';
      if (noticeKind !== filterKind) continue;
    }
    staleCount += 1;

    const isHostRow = resource.type === 'docker-host' || resource.type === 'agent';
    const scopedLabel = hostIdentities.labelFor(resource);
    const name = isHostRow
      ? asTrimmedString(resource.docker?.hostname)
        ? scopedLabel
        : dockerResourceName(resource)
      : scopedLabel !== '—'
        ? scopedLabel
        : asTrimmedString(resource.parentName) ||
          asTrimmedString(resource.docker?.swarm?.clusterName) ||
          '';
    if (!name) continue;

    const scopedKey = hostIdentities.scopeFor(resource);
    const hostKey =
      scopedKey !== '—'
        ? scopedKey.toLowerCase()
        : (
            asTrimmedString(resource.docker?.hostSourceId) ||
            (isHostRow ? resource.id : asTrimmedString(resource.parentId) || name)
          ).toLowerCase();
    const lastReadingMs = notice.lastReadingMs ?? null;
    const reportedAge = notice.age;

    const existing = byHost.get(hostKey);
    if (!existing) {
      byHost.set(hostKey, { id: hostKey, name, lastReadingMs, reportedAge });
      continue;
    }
    if (
      lastReadingMs !== null &&
      (existing.lastReadingMs === null || lastReadingMs < existing.lastReadingMs)
    ) {
      existing.lastReadingMs = lastReadingMs;
    }
    existing.reportedAge = pickLongerReportedAge(existing.reportedAge, reportedAge);
  }

  const items = [...byHost.values()].sort((a, b) => compareStaleSourceItems(a, b));

  return { items, staleCount };
};

// Ticks on the shared relative-time clock; aria-live="off" prevents the outer
// role="status" notice from re-announcing on every tick.
const DockerStaleSourcesDetail: Component<{
  summary: DockerStaleSourceSummary;
  affectedNoun: readonly [singular: string, plural: string];
  testId: string;
}> = (props) => {
  const now = useRelativeTimeNow();
  const detail = () =>
    describeStaleSourceItems(props.summary.items, now(), {
      sourceLabel: 'Docker',
      moreNoun: ['more host', 'more hosts'],
      affectedCount: props.summary.staleCount,
      affectedNoun: props.affectedNoun,
    });
  return (
    <Show when={detail()}>
      {(text) => (
        <p class="mt-1 text-xs font-medium leading-5" aria-live="off" data-testid={props.testId}>
          {text()}
        </p>
      )}
    </Show>
  );
};

/** The page's row filter, which also finds a host's records by its saved name. */
export const useDockerResourceFilter = () => {
  const identities = useDockerHostIdentities();
  return (
    resources: Resource[],
    search: string,
    status: DockerResourceStatusFilter,
    getNotice?: (resource: Resource) => DockerStaleNotice | null,
  ): Resource[] =>
    filterDockerResources(resources, search, status, getNotice, identities().savedNameFor);
};

/** The same for the Storage tab's hosts and volumes. */
export const useDockerStorageFilter = () => {
  const identities = useDockerHostIdentities();
  return (resources: Resource[], search: string, filter: DockerStorageFilter): Resource[] =>
    filterDockerStorageResources(resources, search, filter, identities().savedNameFor);
};

export const DockerStaleSourcesBanner: Component<{
  resources: readonly Resource[];
  heading: string;
  collectionHeading?: string;
  body: string;
  affectedNoun: readonly [singular: string, plural: string];
  testId: string;
  collectionTestId?: string;
  getNotice?: (resource: Resource) => DockerStaleNotice | null;
}> = (props) => {
  const hostIdentities = useDockerHostIdentities();
  const collectionSummary = createMemo(() =>
    props.collectionHeading
      ? summarizeStaleDockerSources(
          props.resources,
          hostIdentities(),
          props.getNotice,
          'collection-error',
        )
      : { items: [], staleCount: 0 },
  );
  const summary = createMemo(() =>
    summarizeStaleDockerSources(
      props.resources,
      hostIdentities(),
      props.getNotice,
      props.collectionHeading ? 'stale' : undefined,
    ),
  );
  const collectionTestId = () =>
    props.collectionTestId ?? props.testId.replace(/-stale-banner$/, '-collection-error-banner');

  return (
    <>
      <Show when={props.collectionHeading && collectionSummary().staleCount > 0}>
        <DisclosureNotice
          tone="warning"
          role="status"
          data-testid={collectionTestId()}
          headline={props.collectionHeading}
        >
          {props.body}
          <DockerStaleSourcesDetail
            summary={collectionSummary()}
            affectedNoun={props.affectedNoun}
            testId={`${collectionTestId()}-detail`}
          />
        </DisclosureNotice>
      </Show>
      <Show when={summary().staleCount > 0}>
        <DisclosureNotice
          tone="warning"
          role="status"
          data-testid={props.testId}
          headline={props.heading}
        >
          {props.body}
          <DockerStaleSourcesDetail
            summary={summary()}
            affectedNoun={props.affectedNoun}
            testId={`${props.testId}-detail`}
          />
        </DisclosureNotice>
      </Show>
    </>
  );
};

export const DockerStorageStaleSourcesBanner: Component<{
  resources: readonly Resource[];
}> = (props) => (
  <DockerStaleSourcesBanner
    resources={props.resources}
    collectionHeading="Some Docker storage collections failed."
    heading="Some Docker storage readings are stale."
    body="Disk usage, reclaimable space, and volume figures reflect the last successful Docker report, not current conditions."
    affectedNoun={['storage row', 'storage rows']}
    testId="docker-storage-stale-banner"
    collectionTestId="docker-storage-collection-error-banner"
    getNotice={getDockerStorageStaleNotice}
  />
);

export const DockerSwarmStaleSourcesBanner: Component<{
  section: DockerSwarmBannerSection;
  resources: Accessor<readonly Resource[]>;
  active: Accessor<boolean>;
}> = (props) => {
  const swarmBannerScope = useDockerSwarmStaleBannerScope();
  const registration = swarmBannerScope
    ? swarmBannerScope.registerSection(
        () => props.section,
        () => props.resources(),
        () => props.active(),
      )
    : null;
  if (registration) {
    onCleanup(registration.unregister);
  }
  const showBanner = () => (registration ? registration.isOwner() : true);
  const bannerResources = createMemo(() =>
    swarmBannerScope ? swarmBannerScope.combinedResources() : props.resources(),
  );

  return (
    <Show when={showBanner()}>
      <DockerStaleSourcesBanner
        resources={bannerResources()}
        collectionHeading="Some Docker Swarm collections failed."
        heading="Some Docker Swarm readings are stale."
        body="Service replicas, task states, Swarm nodes, and secret or config metadata reflect the last successful Docker report, not current conditions."
        affectedNoun={['Swarm row', 'Swarm rows']}
        testId="docker-swarm-stale-banner"
        collectionTestId="docker-swarm-collection-error-banner"
      />
    </Show>
  );
};

const DockerStaleCueLiveSpan: Component<{
  notice: DockerStaleNotice;
  class?: string;
  pillAttr?: boolean;
  attachmentState?: StatusIndicatorVariant;
}> = (props) => {
  const now = useRelativeTimeNow();
  const resolved = () => resolveDockerStaleNoticeAt(props.notice, now());
  return (
    <span
      class={props.class}
      title={resolved().detail}
      data-docker-application-stale-pill={props.pillAttr ? '' : undefined}
      data-docker-attachment-state={props.attachmentState}
    >
      {resolved().cueLabel}
    </span>
  );
};

export const DockerStaleCueBadge: Component<{
  notice: DockerStaleNotice;
  class?: string;
  pillAttr?: boolean;
  attachmentState?: StatusIndicatorVariant;
}> = (props) => (
  <Show
    when={typeof props.notice.lastReadingMs === 'number'}
    fallback={
      <span
        class={props.class}
        title={props.notice.detail}
        data-docker-application-stale-pill={props.pillAttr ? '' : undefined}
        data-docker-attachment-state={props.attachmentState}
      >
        {formatDockerStaleCueLabel(props.notice.age, props.notice.label)}
      </span>
    }
  >
    <DockerStaleCueLiveSpan
      notice={props.notice}
      class={props.class}
      pillAttr={props.pillAttr}
      attachmentState={props.attachmentState}
    />
  </Show>
);

const DockerStaleInlineCueText: Component<{
  kind?: DockerFreshnessKind;
  age: string | null;
}> = (props) => (
  <Show
    when={props.kind === 'collection-error'}
    fallback={
      <>
        Stale
        <span class="hidden sm:inline"> data</span>
        {props.age ? <span class="whitespace-nowrap"> · {props.age}</span> : ''}
      </>
    }
  >
    Collection error{props.age ? <span class="whitespace-nowrap"> · {props.age}</span> : ''}
  </Show>
);

const DockerStaleInlineCueLive: Component<{
  notice: DockerStaleNotice;
  scope: string;
}> = (props) => {
  const now = useRelativeTimeNow();
  const resolved = () => resolveDockerStaleNoticeAt(props.notice, now());
  return (
    <span
      class="max-w-full shrink-0 whitespace-normal leading-tight text-[10px] font-medium text-amber-700 sm:whitespace-nowrap dark:text-amber-300"
      title={resolved().detail}
      data-docker-stale={props.scope}
    >
      <DockerStaleInlineCueText kind={resolved().kind} age={resolved().age} />
    </span>
  );
};

// Compact stale-data cue placed beside names on desktop Docker native rows and
// stacked under the name on narrow (<sm) viewports where a longer Collection
// error cue would otherwise crowd out or clip the resource name.
export const DockerStaleDataCue: Component<{
  notice: DockerStaleNotice | null | undefined;
  scope: string;
}> = (props) => (
  <Show when={props.notice}>
    {(stale) => (
      <Show
        when={typeof stale().lastReadingMs === 'number'}
        fallback={
          <span
            class="max-w-full shrink-0 whitespace-normal leading-tight text-[10px] font-medium text-amber-700 sm:whitespace-nowrap dark:text-amber-300"
            title={stale().detail}
            data-docker-stale={props.scope}
          >
            <DockerStaleInlineCueText
              kind={isDockerCollectionErrorNotice(stale()) ? 'collection-error' : 'stale'}
              age={stale().age}
            />
          </span>
        }
      >
        <DockerStaleInlineCueLive notice={stale()} scope={props.scope} />
      </Show>
    )}
  </Show>
);

export const DockerResourceNameCell: Component<{
  resource: Resource;
  // When set, the row pulls its StatusDot variant and tooltip text from a
  // domain-specific mapper (mapDockerContainerStatus, mapDockerTaskStatus,
  // etc.) rather than from the generic resource.status triad.
  indicator?: StatusIndicator;
  detailToggle?: JSX.Element;
  // Image rows name the resource by its reference, so a narrow cell keeps the
  // repository and tag visible instead of the shared registry prefix.
  imageReference?: boolean;
  // Volume rows of one project share the start of their name, so a narrow cell
  // keeps the end visible.
  volumeName?: boolean;
  // Words that join the name on its line, for a field the layout has no
  // column for. The row stays one line tall; the name truncates first.
  detail?: JSX.Element;
  // Stack the detail below the resource name on narrow (<sm) viewports so
  // longer freshness cues (such as "Collection error · 18m") stay readable
  // without collapsing the resource name, while desktop rows remain one line.
  stackDetailOnMobile?: boolean;
  // Stack the detail below the resource name at all viewports (matching
  // DockerHostsTable) when the column is narrow enough that a freshness cue
  // beside the name would truncate container names on desktop.
  stackDetail?: boolean;
}> = (props) => {
  const resolvedIndicator = (): StatusIndicator =>
    props.indicator ??
    applyDockerSourceFreshness(props.resource, getSimpleStatusIndicator(props.resource.status));
  const stackClass = () =>
    props.stackDetail
      ? 'flex-col items-start gap-0.5'
      : props.stackDetailOnMobile
        ? 'flex-col items-start gap-0.5 sm:flex-row sm:items-center sm:gap-1.5'
        : 'items-center gap-1.5';
  const dotClass = () =>
    props.stackDetail ? 'mt-1' : props.stackDetailOnMobile ? 'mt-1 sm:mt-0' : undefined;
  const rowAlign = () =>
    props.stackDetail
      ? 'items-start'
      : props.stackDetailOnMobile
        ? 'items-start sm:items-center'
        : 'items-center';
  const name = () => dockerResourceName(props.resource);
  const nameLink = () => (
    <ResourceNameWithWebInterfaceLink
      name={name()}
      url={props.resource.customUrl}
      class={`min-w-0 max-[359px]:[&>a]:hidden${props.stackDetail || props.stackDetailOnMobile ? ' max-w-full' : ''}`}
      nameClass={`${props.imageReference || props.volumeName ? 'flex min-w-0' : 'truncate'} font-semibold text-base-content`}
    >
      {props.imageReference ? (
        <DockerImageReferenceText reference={name()} />
      ) : props.volumeName ? (
        <DockerSplitText
          text={name()}
          parts={splitDockerVolumeName(name())}
          data-docker-volume-name
        />
      ) : undefined}
    </ResourceNameWithWebInterfaceLink>
  );

  return (
    <TableCell class={getPlatformTableCellClassForKind('name')}>
      <div class={`flex min-w-0 gap-2 ${rowAlign()}`}>
        {props.detailToggle}
        <StatusDot
          size="sm"
          variant={resolvedIndicator().variant}
          title={resolvedIndicator().label}
          class={dotClass()}
          ariaHidden
        />
        <Show when={props.detail} fallback={nameLink()}>
          {(detail) => (
            <div class={`flex min-w-0 flex-1 ${stackClass()}`}>
              {nameLink()}
              {detail()}
            </div>
          )}
        </Show>
      </div>
    </TableCell>
  );
};

// Swarm objects (services, tasks, nodes, secrets, configs) and networks are
// records a Docker host reports, not machines Pulse monitors: their drawer is
// a record panel headed by the object's name and its row's own status dot,
// with a link to the Docker host whose agent reported it.
export const DockerNativeDetailPanel: Component<{
  testId: string;
  resource: Resource;
  status: StatusIndicator;
  summary?: JSX.Element;
  /** Built against the shared relative-time clock so ages keep moving while open. */
  sections: (now: number) => Array<DetailSection | null>;
  onClose: () => void;
  /** Content that matters more than the sections, such as a network's containers. */
  children?: JSX.Element;
}> = (props) => {
  const now = useRelativeTimeNow();
  const hostIdentities = useDockerHostIdentities();
  const hostname = () => asTrimmedString(props.resource.docker?.hostname);
  const staleNotice = () => getDockerStaleNotice(props.resource);
  const resolvedStatus = () => applyDockerSourceFreshness(props.resource, props.status);
  return (
    <InlineDetailPanel
      testId={props.testId}
      detailFor={props.resource.id}
      title={dockerResourceName(props.resource)}
      status={resolvedStatus()}
      summary={props.summary}
      actions={
        <Show when={hostname()}>
          {(name) => (
            <RecordOwnerLink
              subject={{
                id: asTrimmedString(props.resource.docker?.hostSourceId) || name(),
                name: name(),
                type: 'docker-host',
              }}
              name={hostIdentities().labelFor(props.resource)}
            />
          )}
        </Show>
      }
      sections={compactDetailSections(props.sections(now()))}
      onClose={props.onClose}
    >
      <DockerStaleReadingsNotice notice={staleNotice()} />
      {props.children}
    </InlineDetailPanel>
  );
};

// Docker reports an unset time as the zero time (0001-01-01), so stamps
// before 2000 are omitted rather than shown as a date.
export const dockerDetailTimestampRow = (
  label: string,
  timestamp: string | undefined,
  now: number,
): DetailRow | null => makeDetailTimestampRow(label, timestamp, now, { minYear: 2000 });

// Every label, one row each with its key above its value: keys such as
// com.docker.stack.namespace are too long for the label column, and the
// table's summary keeps only the first few.
export const dockerLabelsSection = (
  label: string,
  labels: Record<string, string> | undefined,
): DetailSection | null => {
  const entries = Object.entries(labels ?? {}).sort(([a], [b]) => a.localeCompare(b));
  if (entries.length === 0) return null;
  return {
    label: `${label} (${entries.length})`,
    rows: compactDetailRows(
      entries.map(([key, value]) =>
        makeDetailRow(key, asTrimmedString(value) || '(empty)', { layout: 'stacked', wrap: true }),
      ),
    ),
  };
};

// A detail value behind the row dot's verdict reads in the dot's colour when
// the verdict needs a look; healthy and idle values stay plain.
export const dockerDetailToneForVariant = (
  variant: StatusIndicatorVariant | null | undefined,
): DetailValueTone | undefined =>
  variant === 'danger' ? 'danger' : variant === 'warning' ? 'warning' : undefined;

export const dockerReportedBySection = (resource: Resource): DetailSection | null => {
  const rows = compactDetailRows([
    makeDetailRow('Reported by', asTrimmedString(resource.docker?.hostname), { wrap: true }),
    makeDetailRow('Swarm', asTrimmedString(resource.docker?.swarm?.clusterName), { wrap: true }),
  ]);
  return rows.length > 0 ? { label: 'Source', rows } : null;
};
