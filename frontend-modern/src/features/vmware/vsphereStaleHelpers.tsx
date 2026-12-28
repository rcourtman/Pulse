import { Show, createMemo, type Accessor, type Component } from 'solid-js';
import { DisclosureNotice } from '@/components/shared/DisclosureNotice';
import { describeStaleSourceItems } from '@/features/platformPage/staleSourceSummary';
import type { Resource } from '@/types/resource';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { getVmwareStaleNotice } from '@/utils/vmwareDisplay';
import { summarizeStaleVmwareSources, type VmwareStaleSourceSummary } from './vmwarePageModel';

export const formatVsphereStaleLabel = (label: string, age?: string): string =>
  age ? `${label} · ${age}` : label;

// Row label for a vCenter connection that reported an explicit collection
// failure. Rows keep the reading age beside it on every viewport, so the
// failure distinction never costs the operator how old the values are.
const VSPHERE_COLLECTION_ERROR_LABEL = 'Collection error';

export const getVsphereRowStaleLabel = (collectionFailed: boolean | undefined): string =>
  collectionFailed ? VSPHERE_COLLECTION_ERROR_LABEL : 'Stale data';

export const createLiveStaleClock = (hasLive: Accessor<boolean>) =>
  createMemo<() => number | undefined>(() => (hasLive() ? useRelativeTimeNow() : () => undefined));

export const createLiveStaleValue = <T,>(
  readBase: () => T,
  hasLiveReading: (value: T) => boolean,
  readLive: (nowMs: number | undefined) => T,
  readNow: Accessor<() => number | undefined>,
): Accessor<T> =>
  createMemo(() => {
    const base = readBase();
    return hasLiveReading(base) ? readLive(readNow()()) : base;
  });

// A vCenter connection that reports an explicit collection failure (error,
// failed or unauthorized) needs a different next step from one whose readings
// merely aged out, so tables keep the two groups in separate banners.
export const isVsphereCollectionFailure = (resource: Resource): boolean =>
  getVmwareStaleNotice(resource)?.kind === 'error';

export const createVsphereStaleTableState = (
  resources: Accessor<readonly Resource[]>,
  getNotice: (resource: Resource) => { lastReadingMs?: number } | null,
) => {
  const impairedResources = createMemo(() =>
    resources().filter((resource) => getNotice(resource) !== null),
  );
  const collectionFailedResources = createMemo(() =>
    impairedResources().filter(isVsphereCollectionFailure),
  );
  const staleResources = createMemo(() =>
    impairedResources().filter((resource) => !isVsphereCollectionFailure(resource)),
  );
  const hasStale = () => staleResources().length > 0;
  const hasCollectionFailed = () => collectionFailedResources().length > 0;
  const hasLive = createMemo(() =>
    impairedResources().some((resource) => getNotice(resource)?.lastReadingMs !== undefined),
  );
  const readNow = createLiveStaleClock(hasLive);
  const summary = createMemo(() => summarizeStaleVmwareSources(staleResources()));
  const collectionSummary = createMemo(() =>
    summarizeStaleVmwareSources(collectionFailedResources()),
  );
  return { hasStale, hasCollectionFailed, readNow, summary, collectionSummary };
};

// Names the affected vCenter connections and the age of each one's last vCenter
// reading so operators can tell which connection stopped polling without
// expanding rows. Ticks on the shared relative clock; aria-live="off" prevents
// the outer role="status" notice from re-announcing on every tick.
const VsphereStaleSourceDetail = (props: { summary: VmwareStaleSourceSummary; testId: string }) => {
  const now = useRelativeTimeNow();
  const detail = () =>
    describeStaleSourceItems(props.summary.items, now(), {
      sourceLabel: 'vCenter',
      moreNoun: props.summary.hasResourceFallback
        ? ['more source', 'more sources']
        : ['more vCenter', 'more vCenters'],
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

export const VsphereStaleBanner: Component<{
  when: boolean;
  summary: VmwareStaleSourceSummary;
  testId: string;
  detailTestId: string;
  title: string;
  body: string;
}> = (props) => (
  <Show when={props.when}>
    <DisclosureNotice
      tone="warning"
      role="status"
      data-testid={props.testId}
      headline={props.title}
    >
      {props.body}
      <VsphereStaleSourceDetail summary={props.summary} testId={props.detailTestId} />
    </DisclosureNotice>
  </Show>
);
