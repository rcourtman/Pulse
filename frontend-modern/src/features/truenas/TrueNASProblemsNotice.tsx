import { A } from '@solidjs/router';
import { For, Show, type Component } from 'solid-js';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { buildTrueNASPath } from '@/routing/resourceLinks';
import type { RecoveryPoint } from '@/types/recovery';
import { parseBackupTimestampMs } from '@/utils/backupTimestamp';
import { formatRelativeTime } from '@/utils/format';
import { useRelativeTimeNow } from '@/utils/relativeTimeClock';
import { asTrimmedString } from '@/utils/stringUtils';
import { formatTrueNASServiceName, type TrueNASServiceRow } from './truenasPageModel';

// Name this many of each and count the rest, so a system with many problems
// does not push the Overview tables down the screen.
const PROBLEMS_NAMED = 3;

const LINK_CLASS = 'font-medium underline underline-offset-2';

const replicationName = (point: RecoveryPoint): string =>
  asTrimmedString(point.details?.taskName) ||
  asTrimmedString(point.itemRef?.name) ||
  'Replication task';

const replicationHost = (point: RecoveryPoint): string =>
  asTrimmedString(point.details?.hostname) ||
  asTrimmedString(point.display?.nodeHostLabel) ||
  'TrueNAS';

// Stopped services and failed replication raise no TrueNAS health alert, so
// without this the Overview looks fine while the Services or Protection tab
// shows red.
export const TrueNASProblemsNotice: Component<{
  servicesDown: readonly TrueNASServiceRow[];
  failedReplications: readonly RecoveryPoint[];
}> = (props) => {
  const now = useRelativeTimeNow();
  const failedAt = (point: RecoveryPoint): string => {
    const ms = parseBackupTimestampMs(point.completedAt ?? undefined);
    return ms ? ` ${formatRelativeTime(ms, { now: now() })}` : '';
  };
  return (
    <Show when={props.servicesDown.length + props.failedReplications.length > 0}>
      <InlineNotice tone="danger" data-testid="truenas-overview-problems">
        <Show when={props.servicesDown.length > 0}>
          <div data-testid="truenas-overview-services-down">
            <For each={props.servicesDown.slice(0, PROBLEMS_NAMED)}>
              {(row) => (
                <p class="mr-2 wrap-anywhere last-of-type:inline">
                  <strong>{formatTrueNASServiceName(row.service.service)} is not running</strong> on{' '}
                  {row.systemName}, but is set to start at boot.
                </p>
              )}
            </For>
            <A href={buildTrueNASPath('services')} class={LINK_CLASS}>
              {props.servicesDown.length > PROBLEMS_NAMED
                ? `Open all ${props.servicesDown.length} in Services`
                : 'Open Services'}
            </A>
          </div>
        </Show>
        <Show when={props.failedReplications.length > 0}>
          <div data-testid="truenas-overview-replication-failed">
            <For each={props.failedReplications.slice(0, PROBLEMS_NAMED)}>
              {(point) => (
                <p class="mr-2 wrap-anywhere last-of-type:inline">
                  <strong>Replication {replicationName(point)} failed</strong> on{' '}
                  {replicationHost(point)}
                  {failedAt(point)}.
                </p>
              )}
            </For>
            <A href={buildTrueNASPath('protection')} class={LINK_CLASS}>
              {props.failedReplications.length > PROBLEMS_NAMED
                ? `Open all ${props.failedReplications.length} in Protection`
                : 'Open Protection'}
            </A>
          </div>
        </Show>
      </InlineNotice>
    </Show>
  );
};
