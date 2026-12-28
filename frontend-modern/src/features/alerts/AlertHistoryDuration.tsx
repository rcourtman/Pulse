import { Show } from 'solid-js';

import { useRelativeTimeNow } from '@/utils/relativeTimeClock';

import { resolveAlertHistoryRowDuration, type HistoryItem } from './alertHistoryModel';

interface AlertHistoryDurationProps {
  alert: HistoryItem;
}

// Only active rows subscribe to the clock.
function LiveDuration(props: AlertHistoryDurationProps) {
  const now = useRelativeTimeNow();
  return <>{resolveAlertHistoryRowDuration(props.alert, now)}</>;
}

export function AlertHistoryDuration(props: AlertHistoryDurationProps) {
  return (
    <Show
      when={props.alert.status === 'active'}
      fallback={props.alert.duration ?? <span class="sr-only">Unknown</span>}
    >
      <LiveDuration alert={props.alert} />
    </Show>
  );
}
