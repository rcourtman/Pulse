import { Show } from 'solid-js';

import { useRelativeTimeNow } from '@/utils/relativeTimeClock';

import {
  isOpenAlertHistoryItem,
  resolveAlertHistoryRowDuration,
  type HistoryItem,
} from './alertHistoryModel';

interface AlertHistoryDurationProps {
  alert: HistoryItem;
}

// Only open rows subscribe to the clock.
function LiveDuration(props: AlertHistoryDurationProps) {
  const now = useRelativeTimeNow();
  return <>{resolveAlertHistoryRowDuration(props.alert, now)}</>;
}

export function AlertHistoryDuration(props: AlertHistoryDurationProps) {
  return (
    <Show
      when={isOpenAlertHistoryItem(props.alert)}
      fallback={props.alert.duration ?? <span class="sr-only">Unknown</span>}
    >
      <LiveDuration alert={props.alert} />
    </Show>
  );
}
