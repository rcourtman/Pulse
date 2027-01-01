import { For, Show, getOwner, runWithOwner, type Component, type JSX } from 'solid-js';
import type { Resource } from '@/types/resource';
import {
  isContainerUpdateLocalImage,
  isContainerUpdatePinned,
  isContainerUpdateUncheckable,
} from '@/components/shared/containerUpdateBadgeModel';
import { DetailSectionTable } from '@/components/shared/DetailSectionTable';
import { MetadataBadge } from '@/components/shared/MetadataBadge';
import {
  compactDetailRows,
  compactDetailSections,
  makeDetailRow,
  type DetailRow,
  type DetailSection,
} from '@/components/shared/detailSectionModel';
import { TagBadges } from '@/components/shared/TagBadges';
import { formatBytes, formatRelativeTime, formatUptime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import {
  getAgentFirstReportStatusIndicator,
  isPulseAgentPlatformResource,
} from '@/utils/agentResources';
import {
  isAvailabilityCheckUnobserved,
  isPushCheckWaiting,
} from '@/utils/availabilityProbePresentation';
import { isAgentlessAvailabilityResource } from '@/features/standalone/standalonePageModel';
import { getDockerImageRegistryLink } from '@/features/docker/dockerImageReference';
import { getDockerContainerUpdateAction } from '@/features/docker/dockerContainerUpdateAction';
import { getDockerImageOperationalPresentation } from '@/features/docker/dockerImagePresentation';
import {
  dockerComposeMembership,
  dockerContainerRestartAttentionLabel,
  dockerContainerRestartCountTitle,
} from '@/features/docker/dockerPageModel';
import { UpdateButton } from '@/components/shared/ContainerUpdateBadge';
import {
  getDockerContainerHealthCheckPresentation,
  getDockerContainerRunStatePresentation,
  getDockerContainerUptimeSeconds,
  type DockerContainerStatePresentation,
} from '@/features/docker/dockerContainerStatePresentation';
import { drawerContentCardTestId } from './resourceDetailDrawerOverviewModel';
import { formatInteger } from './resourceDetailMappers';
import {
  buildKubernetesControllerSection,
  getKubernetesPodFacts,
} from './resourceDetailDrawerKubernetesModel';
import type { UseResourceDetailDrawerStateResult } from './useResourceDetailDrawerState';

interface ResourceSummaryPresentationProps {
  resource: Resource;
  parentHost?: Resource;
  drawer: UseResourceDetailDrawerStateResult;
  showPlatformId: boolean;
  content?: 'all' | 'overview' | 'technical';
  dataTestId?: string;
  /**
   * The estate's other resources. An image drawer reads its consumers and
   * their update checks from the containers here, as the images table does.
   */
  relatedResources?: readonly Resource[];
}

const dockerContainerMeta = (resource: Resource): NonNullable<Resource['docker']> | null => {
  if (resource.type !== 'app-container') return null;
  const docker = resource.docker;
  if (!docker) return null;
  if (
    !docker.containerId &&
    !docker.containerState &&
    !docker.image &&
    !docker.updateStatus &&
    !docker.startedAt &&
    !docker.finishedAt &&
    !docker.blockIo &&
    !docker.podman
  ) {
    return null;
  }
  return docker;
};

const trimmedDockerValue = (value: string | undefined): string => (value || '').trim();

const dockerTimestampMillis = (value: string | undefined): number | null => {
  const raw = trimmedDockerValue(value);
  if (!raw) return null;
  const parsed = Date.parse(raw);
  return Number.isFinite(parsed) ? parsed : null;
};

const dockerByteTotal = (value: number | undefined): number | null =>
  typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null;

const richRow = (
  label: string,
  value: string,
  valueContent: JSX.Element,
  options: Pick<DetailRow, 'title' | 'tone' | 'wrap' | 'valueClass'> = {},
): DetailRow => ({ label, value, valueContent, ...options });

// The drawer is where a truncated table cell sends the operator for the full
// value, so identifying values (IDs, names, image references, addresses) wrap
// here instead of ending in an ellipsis. Their distinguishing part is often at
// the end (a pod suffix, a hash, an image tag), and a phone cannot hover the
// title to read it.
const identityRow = (label: string, value?: string | null) =>
  makeDetailRow(label, value, { wrap: true });

// A Docker container's runtime rows match its table row: Docker's own state,
// the health check on a row of its own while it runs, and uptime only for the
// current run (Docker keeps the last value on a stopped container).
const dockerRuntimeRow = (
  label: string,
  presentation: DockerContainerStatePresentation | undefined,
) =>
  presentation
    ? makeDetailRow(label, presentation.label, {
        title: presentation.title,
        tone: presentation.tone ?? 'default',
      })
    : null;

// An available update's next steps: the containers table's own update control
// and where to see the new image. The drawer rebuilds its inventory rows on
// every refresh and clock tick, so this is created once and reused; a
// recreated button would drop its state, including an open review dialog.
const ContainerUpdateNextSteps: Component<{ resource: Resource; parentHost?: Resource }> = (
  props,
) => {
  const action = () => getDockerContainerUpdateAction(props.resource, props.parentHost);
  const registryLink = () => getDockerImageRegistryLink(props.resource.docker?.image);
  const networkReason = () =>
    action()?.actionReadiness?.find(
      (item) =>
        item.name === 'update' && !item.available && item.reasonCode === 'docker_network_shared',
    )?.reason;
  // One wrapping flex box (overriding the drawer row's inline children), so on
  // a phone the controls wrap inside the card and keep their own tap sizes.
  return (
    <span class="!inline-flex max-w-full flex-wrap items-center gap-x-2 gap-y-1">
      <span>Available</span>
      <Show when={action()}>
        {(update) => (
          <UpdateButton
            networkUpdate={props.resource.docker?.networkUpdate}
            composeUpdate={props.resource.docker?.composeUpdate}
            agentId={update().agentId}
            containerId={update().containerId}
            containerName={update().containerName}
            updateStatus={update().updateStatus}
            resourceId={update().resourceId}
            actionReadiness={update().actionReadiness}
            updateNotOfferedReason={update().updateNotOfferedReason}
            hostName={update().hostName}
            hostCommandsEnabled={update().hostCommandsEnabled}
            hostCommandAccess={update().hostCommandAccess}
            touchTarget
          />
        )}
      </Show>
      <Show when={registryLink()}>
        {(link) => (
          <a
            href={link().href}
            target="_blank"
            rel="noopener noreferrer"
            class="inline-flex items-center font-normal text-sky-700 hover:underline max-sm:min-h-11 dark:text-sky-300"
          >
            {link().label}
          </a>
        )}
      </Show>
      <Show when={networkReason()}>
        {(reason) => <span class="basis-full text-left font-normal">{reason()}</span>}
      </Show>
    </span>
  );
};

const dockerSection = (
  resource: Resource,
  docker: NonNullable<Resource['docker']>,
  now: number,
  updateNextSteps: () => JSX.Element,
  hasFacts: boolean,
): DetailSection => {
  const labels = docker.labels ?? {};
  const createdAt = dockerTimestampMillis(docker.createdAt);
  const startedAt = dockerTimestampMillis(docker.startedAt);
  const finishedAt = dockerTimestampMillis(docker.finishedAt);
  const podmanPodName = trimmedDockerValue(docker.podman?.podName);
  const podmanPodId = trimmedDockerValue(docker.podman?.podId);
  const { project: composeProject, service: composeService } = dockerComposeMembership(docker);
  const autoUpdatePolicy = trimmedDockerValue(docker.podman?.autoUpdatePolicy);
  const userNamespace = trimmedDockerValue(docker.podman?.userNamespace);
  const blockReadBytes = dockerByteTotal(docker.blockIo?.readBytes);
  const blockWriteBytes = dockerByteTotal(docker.blockIo?.writeBytes);
  const update = docker.updateStatus;
  const updateState = update
    ? isContainerUpdatePinned(update)
      ? 'Pinned digest'
      : isContainerUpdateLocalImage(update)
        ? 'Local image'
        : trimmedDockerValue(update.error)
          ? 'Check failed'
          : update.updateAvailable
            ? 'Available'
            : 'Current'
    : '';
  const image = trimmedDockerValue(docker.image);
  const imageRegistryLink = update?.updateAvailable
    ? getDockerImageRegistryLink(docker.image)
    : null;

  const rows = compactDetailRows([
    hasFacts ? null : identityRow('Image', image),
    makeDetailRow('Image update', updateState, {
      title: update?.error,
      tone: update?.updateAvailable
        ? 'accent'
        : update?.error && !isContainerUpdateUncheckable(update)
          ? 'danger'
          : 'default',
      // An available update is something to act on: drawers lift it in front.
      lift: update?.updateAvailable === true,
      // An available update offers its next steps where it is stated.
      valueContent: update?.updateAvailable ? updateNextSteps() : undefined,
    }),
    makeDetailRow('Current digest', trimmedDockerValue(update?.currentDigest), {
      valueClass: 'break-all font-mono text-[10px]',
      wrap: true,
    }),
    makeDetailRow('Target digest', trimmedDockerValue(update?.latestDigest), {
      valueClass: 'break-all font-mono text-[10px]',
      wrap: true,
    }),
    imageRegistryLink
      ? richRow(
          'Release information',
          imageRegistryLink.label,
          <a
            href={imageRegistryLink.href}
            target="_blank"
            rel="noopener noreferrer"
            class="text-sky-700 hover:underline dark:text-sky-300"
          >
            {imageRegistryLink.label}
          </a>,
        )
      : null,
    typeof docker.restartCount === 'number'
      ? makeDetailRow('Restarts', formatInteger(docker.restartCount), {
          // The row dot's restart verdict: running, but worth a look.
          tone: dockerContainerRestartAttentionLabel(resource) ? 'warning' : 'default',
          title: dockerContainerRestartCountTitle(docker.restartCount),
        })
      : null,
    createdAt
      ? makeDetailRow('Created', formatRelativeTime(createdAt, { now }), {
          title: new Date(createdAt).toLocaleString(),
        })
      : null,
    startedAt
      ? makeDetailRow('Started', formatRelativeTime(startedAt, { now }), {
          title: new Date(startedAt).toLocaleString(),
        })
      : null,
    finishedAt
      ? makeDetailRow('Finished', formatRelativeTime(finishedAt, { now }), {
          title: new Date(finishedAt).toLocaleString(),
        })
      : null,
    identityRow('Podman pod', podmanPodName),
    identityRow('Podman pod ID', podmanPodId),
    typeof docker.podman?.infra === 'boolean'
      ? makeDetailRow('Podman infra', docker.podman.infra ? 'Yes' : 'No')
      : null,
    hasFacts ? null : identityRow('Compose project', composeProject),
    hasFacts && composeProject ? null : identityRow('Compose service', composeService),
    makeDetailRow('Auto-update', autoUpdatePolicy),
    makeDetailRow('User namespace', userNamespace),
    blockReadBytes !== null ? makeDetailRow('Block I/O read', formatBytes(blockReadBytes)) : null,
    blockWriteBytes !== null
      ? makeDetailRow('Block I/O write', formatBytes(blockWriteBytes))
      : null,
    labelsRow(labels),
  ]);

  return { label: 'Container', rows, testId: 'resource-docker-container-section' };
};

const labelsRow = (labels: Record<string, string> | undefined): DetailRow | null => {
  const entries = Object.entries(labels ?? {});
  if (entries.length === 0) return null;
  return richRow(
    'Labels',
    entries.map(([key, value]) => (value ? `${key}: ${value}` : key)).join(', '),
    <div class="flex flex-wrap gap-1">
      <For each={entries}>
        {([key, value]) => (
          <MetadataBadge size="xs" shape="rounded" wrap title={value ? `${key}: ${value}` : key}>
            {key}
            <Show when={value}>: {value}</Show>
          </MetadataBadge>
        )}
      </For>
    </div>,
    { wrap: true },
  );
};

const badgeListRow = (label: string, values: readonly string[]): DetailRow | null => {
  const visible = values.map((value) => value.trim()).filter(Boolean);
  if (visible.length === 0) return null;
  return richRow(
    label,
    visible.join(', '),
    <div class="flex flex-wrap gap-1">
      <For each={visible}>
        {(value) => (
          <MetadataBadge size="xs" shape="rounded" wrap title={value}>
            {value}
          </MetadataBadge>
        )}
      </For>
    </div>,
    { wrap: true },
  );
};

const relatedDockerContainers = (related: readonly Resource[] | undefined): Resource[] =>
  (related ?? []).filter((candidate) => candidate.type === 'app-container' && candidate.docker);

const dockerImageConsumersLabel = (count: number, summary: string): string => {
  if (count <= 0) return 'Unused';
  const noun = `${count} container${count === 1 ? '' : 's'}`;
  return summary && summary !== noun ? `${noun}: ${summary}` : noun;
};

// An image's update verdict is its consumers' (the images table judges it the
// same way). An available update is something to act on and a failed check
// something wrong, so either is lifted in front; so is an image in use that
// has never been checked, since nobody knows whether it is behind.
const dockerImageSection = (
  resource: Resource,
  related: readonly Resource[] | undefined,
): DetailSection | null => {
  if (resource.type !== 'docker-image') return null;
  const docker = resource.docker;
  if (!docker) return null;
  const operational = getDockerImageOperationalPresentation(
    resource,
    relatedDockerContainers(related),
  );
  const notChecked = operational.updateLabel === 'Not checked';
  const sizeBytes = dockerByteTotal(docker.sizeBytes);
  const sharedBytes = dockerByteTotal(docker.sharedSizeBytes);
  const rows = compactDetailRows([
    makeDetailRow('Update check', operational.updateLabel, {
      title: operational.updateDetail,
      // The table's failure badge opens this ordinary drawer. Keep the reason
      // in the visible, selectable value too: a title alone is not available
      // to keyboard or touch users. Render it as text, never registry HTML.
      valueContent: (
        <span class="!block min-w-0 whitespace-normal text-left wrap-anywhere">
          <span class="block">{operational.updateLabel}</span>
          <span class="mt-1 block select-text whitespace-pre-wrap font-normal">
            {operational.updateDetail}
          </span>
        </span>
      ),
      wrap: true,
      tone:
        operational.updateTone === 'danger'
          ? 'danger'
          : operational.updateTone === 'warning'
            ? 'accent'
            : operational.updateTone === 'success'
              ? 'success'
              : 'default',
      lift: operational.updateTone === 'warning' || (notChecked && operational.consumerCount > 0),
    }),
    makeDetailRow(
      'Used by',
      dockerImageConsumersLabel(operational.consumerCount, operational.consumerSummary),
      { wrap: true },
    ),
    sizeBytes !== null && sizeBytes > 0 ? makeDetailRow('Size', formatBytes(sizeBytes)) : null,
    sharedBytes !== null && sharedBytes > 0
      ? makeDetailRow('Shared size', formatBytes(sharedBytes))
      : null,
    badgeListRow('Tags', docker.repoTags ?? []),
    makeDetailRow('Image ID', trimmedDockerValue(docker.imageId), {
      valueClass: 'break-all font-mono text-[10px]',
      wrap: true,
    }),
    makeDetailRow('Digests', (docker.repoDigests ?? []).map((value) => value.trim()).join(', '), {
      valueClass: 'break-all font-mono text-[10px]',
      wrap: true,
    }),
    labelsRow(docker.labels),
  ]);
  return { label: 'Image', rows, testId: 'resource-docker-image-section' };
};

const dockerVolumeConsumersLabel = (refCount: number | undefined): string | null => {
  if (typeof refCount !== 'number' || !Number.isFinite(refCount) || refCount < 0) return null;
  if (refCount === 0) return 'Unused';
  return `${refCount} container${refCount === 1 ? '' : 's'}`;
};

// The last lines a failed container wrote, when its host reports them. They
// are what the owner would otherwise open a shell for (`docker logs`), so
// they sit in the drawer as selectable text. The agent sends them only for a
// container that has failed, only where the operator turned that on, and
// after masking; the label says so, because a masked line reads oddly without
// it. Rendered as text: a log line is whatever the container printed.
// It is a content card, so it stays in view on the Overview: the lines are the
// answer to "why did it fail", and under the closed Details fold they were
// two clicks from the row.
const dockerFailureLogSection = (resource: Resource, now: number): DetailSection | null => {
  const log = resource.docker?.failureLog;
  if (resource.type !== 'app-container' || !log) return null;
  const lines = (log.lines ?? []).filter((line) => typeof line === 'string' && line.length > 0);
  if (lines.length === 0) return null;
  const capturedAt = dockerTimestampMillis(log.capturedAt);
  const label = [
    capturedAt ? `Captured ${formatRelativeTime(capturedAt, { now })}` : 'Captured on the host',
    'Secrets masked on the host',
    log.truncated ? 'Cut to the last lines' : '',
  ]
    .filter(Boolean)
    .join('. ');
  const text = lines.join('\n');
  return {
    label: 'Last log lines',
    testId: drawerContentCardTestId('docker-failure-log'),
    rows: [
      {
        label,
        value: text,
        title: label,
        layout: 'stacked',
        valueContent: (
          <pre
            data-testid="resource-failure-log-lines"
            class="m-0 max-h-64 overflow-auto rounded border border-border bg-surface-alt p-2 text-left font-mono text-[10px] font-normal leading-snug whitespace-pre-wrap wrap-anywhere select-text"
          >
            {text}
          </pre>
        ),
      },
    ],
  };
};

const dockerVolumeSection = (resource: Resource, now: number): DetailSection | null => {
  if (resource.type !== 'docker-volume') return null;
  const docker = resource.docker;
  if (!docker) return null;
  const sizeBytes = dockerByteTotal(docker.sizeBytes);
  const createdAt = dockerTimestampMillis(docker.createdAt);
  const options = Object.entries(docker.options ?? {});
  const rows = compactDetailRows([
    makeDetailRow('Driver', trimmedDockerValue(docker.driver)),
    makeDetailRow('Scope', trimmedDockerValue(docker.scope)),
    makeDetailRow('Mountpoint', trimmedDockerValue(docker.mountpoint), {
      valueClass: 'break-all font-mono text-[10px]',
      wrap: true,
    }),
    // Docker reports -1 when it has not measured a volume's size.
    sizeBytes !== null ? makeDetailRow('Size', formatBytes(sizeBytes)) : null,
    makeDetailRow('Used by', dockerVolumeConsumersLabel(docker.refCount)),
    createdAt
      ? makeDetailRow('Created', formatRelativeTime(createdAt, { now }), {
          title: new Date(createdAt).toLocaleString(),
        })
      : null,
    badgeListRow(
      'Options',
      options.map(([key, value]) => (value ? `${key}=${value}` : key)),
    ),
    labelsRow(docker.labels),
  ]);
  return { label: 'Volume', rows, testId: 'resource-docker-volume-section' };
};

// A resource that is not reporting must say so in front, not only in Details:
// offline is danger-toned (with when it was last seen), and a state Pulse
// cannot vouch for is warning-toned, so the drawer lifts either.
const observedStateRow = (resource: Resource, lastSeen: string | undefined) => {
  const waiting = getAgentFirstReportStatusIndicator(resource);
  if (waiting) return makeDetailRow('Observed state', waiting.label);
  if (resource.availability && isAgentlessAvailabilityResource(resource)) {
    if (resource.availability.enabled === false) return makeDetailRow('Observed state', 'Paused');
    if (isAvailabilityCheckUnobserved(resource.availability)) {
      return makeDetailRow(
        'Observed state',
        isPushCheckWaiting(resource.availability) ? 'Waiting for ping' : 'Not checked yet',
      );
    }
  }
  const state = (resource.status || 'unknown').trim().toLowerCase();
  const label = state.charAt(0).toUpperCase() + state.slice(1);
  const offline = state === 'offline';
  return makeDetailRow(
    'Observed state',
    offline && lastSeen ? `${label} · last seen ${lastSeen}` : label,
    {
      tone: offline
        ? 'danger'
        : ['unknown', 'degraded', 'stale', 'warning'].includes(state)
          ? 'warning'
          : undefined,
    },
  );
};

/**
 * The resource drawer's inventory as detail sections: operator context,
 * runtime, container, controller and identity. The drawer Overview lifts any
 * warning row in front and keeps the rest under Details; the table form below
 * renders them all.
 */
export const useResourceSummarySections = (
  props: Omit<ResourceSummaryPresentationProps, 'dataTestId'> & { showsIdentityFacts?: boolean },
): (() => DetailSection[]) => {
  // An open drawer keeps its rows while the resource's timestamps stay the
  // same, so container and controller ages read the shared clock to keep
  // moving.
  const now = useRelativeTimeNow();
  // Created on first need under the drawer's owner, then reused by every
  // rebuild of the rows below.
  const owner = getOwner();
  let nextSteps: JSX.Element | undefined;
  const updateNextSteps = () =>
    (nextSteps ??= runWithOwner(owner, () => (
      <ContainerUpdateNextSteps resource={props.resource} parentHost={props.parentHost} />
    )));
  return (): DetailSection[] => {
    const docker = dockerContainerMeta(props.resource);
    // Only the drawer has a facts line. Standalone summary tables need every row.
    const showsIdentityFacts = props.showsIdentityFacts === true;
    const machine = showsIdentityFacts && isPulseAgentPlatformResource(props.resource);
    const ips = props.drawer.identityIpValues();
    const primaryIp = machine ? ips[0]?.trim() : undefined;
    const detailIps = machine
      ? ips.slice(1).filter((ip) => ip.trim() && ip.trim() !== primaryIp)
      : ips;
    // An offline resource has no current uptime: the retained value is from
    // its last report, and the Last seen row already says when that was.
    const uptimeSeconds = docker
      ? getDockerContainerUptimeSeconds(props.resource)
      : props.resource.status === 'offline'
        ? undefined
        : props.resource.uptime;
    const identityRows = compactDetailRows([
      ...props.drawer.primaryIdentityRows().map((row) => identityRow(row.label, row.value)),
      props.showPlatformId ? identityRow('Platform ID', props.resource.platformId) : null,
      detailIps.length > 0
        ? richRow(
            primaryIp ? 'Other IP addresses' : 'IP Addresses',
            detailIps.join(', '),
            <div class="flex flex-wrap gap-1">
              <For each={detailIps}>
                {(ip) => (
                  <MetadataBadge tone="info" size="xs" shape="rounded" wrap title={ip}>
                    {ip}
                  </MetadataBadge>
                )}
              </For>
            </div>,
          )
        : null,
      props.resource.tags?.length
        ? richRow(
            'Tags',
            props.resource.tags.join(', '),
            <TagBadges tags={props.resource.tags} maxVisible={6} />,
          )
        : null,
      props.drawer.identityAliasValues().length > 0
        ? richRow(
            'Aliases',
            props.drawer.identityAliasValues().join(', '),
            <div class="flex flex-wrap gap-1">
              <For each={props.drawer.aliasPreviewValues()}>
                {(value) => (
                  <MetadataBadge size="xs" shape="rounded" wrap title={value}>
                    {value}
                  </MetadataBadge>
                )}
              </For>
              <Show when={props.drawer.hasAliasOverflow()}>
                <MetadataBadge tone="muted" size="xs" shape="rounded">
                  +
                  {props.drawer.identityAliasValues().length -
                    props.drawer.aliasPreviewValues().length}
                </MetadataBadge>
              </Show>
            </div>,
          )
        : null,
      !props.drawer.identityCardHasRichData()
        ? makeDetailRow('Metadata', 'No identity metadata yet.', { tone: 'muted' })
        : null,
    ]);

    return compactDetailSections([
      props.content !== 'technical'
        ? {
            label: 'Operator context',
            testId: 'resource-current-state-section',
            rows: compactDetailRows([
              props.drawer.sourceSummary()
                ? makeDetailRow('Pulse coverage', props.drawer.sourceSummary()?.label, {
                    title: props.drawer.sourceSummary()?.title,
                    valueClass: props.drawer.sourceSummary()?.className,
                  })
                : null,
              machine ? null : identityRow('Primary IP', ips[0]),
            ]),
          }
        : null,
      props.content !== 'overview'
        ? {
            label: 'Runtime context',
            testId: 'resource-runtime-context-section',
            rows: compactDetailRows([
              docker
                ? dockerRuntimeRow(
                    'Observed state',
                    getDockerContainerRunStatePresentation(props.resource),
                  )
                : observedStateRow(props.resource, props.drawer.lastSeen()),
              docker
                ? dockerRuntimeRow(
                    'Health check',
                    getDockerContainerHealthCheckPresentation(props.resource),
                  )
                : null,
              uptimeSeconds ? makeDetailRow('Uptime', formatUptime(uptimeSeconds)) : null,
              props.resource.lastSeen
                ? makeDetailRow('Last seen', props.drawer.lastSeen() || '—', {
                    title: props.drawer.lastSeenAbsolute(),
                  })
                : null,
            ]),
          }
        : null,
      props.content !== 'overview' ? dockerFailureLogSection(props.resource, now()) : null,
      props.content !== 'overview' && docker
        ? dockerSection(
            props.resource,
            docker,
            now(),
            updateNextSteps,
            showsIdentityFacts && props.resource.platformType === 'docker',
          )
        : null,
      props.content !== 'overview'
        ? dockerImageSection(props.resource, props.relatedResources)
        : null,
      props.content !== 'overview' ? dockerVolumeSection(props.resource, now()) : null,
      props.content !== 'overview' ? buildKubernetesControllerSection(props.resource, now()) : null,
      props.content !== 'overview'
        ? {
            label: 'Identity',
            testId: 'resource-identity-section',
            rows: identityRows,
          }
        : null,
    ]);
  };
};

// The images and volumes tables keep the name, size and verdict on a phone and
// hide the host, consumers, driver and scope, so the facts line states those.
const dockerInventoryFacts = (
  resource: Resource,
  related: readonly Resource[] | undefined,
): string[] | null => {
  const docker = resource.docker;
  if (!docker) return null;
  const host = trimmedDockerValue(docker.hostname);
  if (resource.type === 'docker-image') {
    const operational = getDockerImageOperationalPresentation(
      resource,
      relatedDockerContainers(related),
    );
    return [
      operational.consumerCount > 0 ? `Used by ${operational.consumerSummary}` : 'Unused',
      host ? `Host ${host}` : '',
    ].filter(Boolean);
  }
  if (resource.type === 'docker-volume') {
    const driver = trimmedDockerValue(docker.driver);
    const scope = trimmedDockerValue(docker.scope);
    const consumers = dockerVolumeConsumersLabel(docker.refCount);
    return [
      [driver ? `${driver} driver` : '', scope ? `${scope} scope` : ''].filter(Boolean).join(', '),
      consumers === 'Unused' ? consumers : consumers ? `Used by ${consumers}` : '',
      host ? `Host ${host}` : '',
    ].filter(Boolean);
  }
  return null;
};

/**
 * The facts line under a resource drawer's charts: what the row does not
 * already say. A container states its image and Compose project and service
 * (a phone row hides the image); an image or volume its consumers and host; a
 * pod its namespace, owner and node; a host its
 * CPU count, the RAM and disk the row's percentages are of, and its primary
 * address. An offline resource states sizes only, not used amounts that would
 * read as live.
 */
export const getResourceDrawerFacts = (
  resource: Resource,
  primaryIp: string | undefined,
  relatedResources: readonly Resource[] | undefined,
  current: Record<string, number | undefined>,
): (string | Pick<DetailRow, 'label' | 'value'>)[] => {
  const inventory = dockerInventoryFacts(resource, relatedResources);
  if (inventory) return inventory;
  const docker = dockerContainerMeta(resource);
  if (docker) {
    const { project, service } = dockerComposeMembership(docker);
    if (resource.platformType === 'docker') {
      return [
        ...compactDetailRows([
          identityRow('Image', docker.image),
          identityRow('Compose project', project),
          project ? identityRow('Compose service', service) : null,
        ]),
        primaryIp ?? '',
      ].filter(Boolean);
    }
    return [
      trimmedDockerValue(docker.image),
      project && service ? `Compose ${project} / ${service}` : project ? `Compose ${project}` : '',
      primaryIp ?? '',
    ].filter(Boolean);
  }
  // Used amounts only from a reading the charts also treat as current. A
  // resource in warning still reports; an offline or unvouched one does not.
  const reporting = ['online', 'running', 'warning', 'degraded'].includes(
    (resource.status || '').trim().toLowerCase(),
  );
  const size = (metric: Resource['memory'], label: string, reading: number | undefined) => {
    const total = metric?.total ?? 0;
    if (!(total > 0)) return '';
    const used = metric?.used;
    return reporting && reading !== undefined && typeof used === 'number' && used >= 0
      ? `${formatBytes(used)} of ${formatBytes(total)} ${label}`
      : `${formatBytes(total)} ${label}`;
  };
  const cpus = resource.agent?.cpuCount ?? 0;
  const standaloneVm =
    resource.type === 'vm' &&
    !resource.proxmox &&
    !resource.vmware &&
    !resource.truenas &&
    resource.virtualMachine
      ? resource.virtualMachine
      : undefined;
  const standaloneVmHypervisor = (() => {
    if (!standaloneVm) return '';
    const raw = (standaloneVm.hypervisor ?? resource.technology ?? '').trim().toLowerCase();
    if (raw === 'libvirt') return 'Libvirt';
    if (raw === 'xcp-ng') return 'XCP-ng';
    return raw ? raw.charAt(0).toUpperCase() + raw.slice(1) : '';
  })();
  const standaloneVmVcpus = standaloneVm?.vcpus ?? 0;
  const standaloneVmHost = standaloneVm ? (resource.parentName ?? '').trim() : '';
  const machine = isPulseAgentPlatformResource(resource);
  const address = primaryIp?.trim();
  return [
    // Keep the address first even when a refresh adds or removes capacity readings.
    machine && address ? { label: 'Primary IP', value: address } : '',
    ...getKubernetesPodFacts(resource),
    standaloneVmHypervisor,
    standaloneVmHost ? `Host ${standaloneVmHost}` : '',
    standaloneVmVcpus > 0
      ? `${standaloneVmVcpus} ${standaloneVmVcpus === 1 ? 'vCPU' : 'vCPUs'}`
      : cpus > 0
        ? `${cpus} logical CPUs`
        : '',
    size(resource.memory, 'RAM', current.memory),
    size(resource.disk, 'disk', current.disk),
    machine ? '' : (primaryIp ?? ''),
  ].filter(Boolean);
};

export const InlineResourceSummaryTables: Component<ResourceSummaryPresentationProps> = (props) => {
  const sections = useResourceSummarySections(props);

  return (
    <DetailSectionTable
      sections={sections()}
      dataTestId={props.dataTestId ?? 'resource-summary-section'}
    />
  );
};
