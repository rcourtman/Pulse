import { Show, createEffect, createMemo, createSignal, on, onCleanup } from 'solid-js';
import TriangleAlertIcon from 'lucide-solid/icons/triangle-alert';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { TROUBLESHOOTING_DOC_URL } from '@/utils/docsLinks';
import type { AppConnectionStatus } from '@/useAppRuntimeState';

// The header badge carries the connection state in a short label, with its
// explanation only in a hover tooltip. Touch users, keyboard users and kiosk
// displays (whose header hides itself) could not tell that the readings on
// screen had stopped advancing. This notice says so in the page.
//
// A server-reported stall is shown at once: the server only reports it after
// a state build has held the slot for 30 seconds. Other conditions, including
// an open stream with no first snapshot, get a grace period so ordinary
// startup and reconnects do not flash a warning.
export const CONNECTION_NOTICE_GRACE_MS = 30_000;

export const CONNECTION_NOTICE_HELP_URL = `${TROUBLESHOOTING_DOC_URL}#health-is-green-but-the-dashboard-is-stalled`;

type ConnectionNoticeCase = 'stalled' | 'waiting-for-data' | 'stream-lost' | 'unreachable';

const noticeCaseFor = (status: AppConnectionStatus): ConnectionNoticeCase | null => {
  switch (status.kind) {
    case 'state-stalled':
      return 'stalled';
    case 'waiting-for-data':
      return 'waiting-for-data';
    case 'backend-healthy':
    case 'sync-reconnecting':
      return 'stream-lost';
    case 'reconnecting':
    case 'disconnected':
      return 'unreachable';
    default:
      return null;
  }
};

const NOTICE_MESSAGES: Record<ConnectionNoticeCase, string> = {
  stalled:
    'Live updates have stalled. The Pulse server is responding, but preparing new dashboard data has been stuck for at least 30 seconds.',
  'waiting-for-data':
    'Live updates are connected, but Pulse is still waiting for the first dashboard snapshot. Missing readings do not mean there is nothing to monitor.',
  'stream-lost':
    'Live updates are disconnected. The Pulse server answers its health check, but this page is not receiving new data.',
  unreachable:
    'Pulse is not answering. The server may be stopped, restarting or unreachable from this browser.',
};

export function ConnectionStatusNotice(props: {
  connectionStatus: () => AppConnectionStatus;
  lastUpdateText: () => string;
  class?: string;
}) {
  const noticeCase = createMemo(() => noticeCaseFor(props.connectionStatus()));
  const [revealed, setRevealed] = createSignal(false);
  let graceTimer: number | undefined;
  const clearGraceTimer = () => {
    if (graceTimer !== undefined) window.clearTimeout(graceTimer);
    graceTimer = undefined;
  };
  // Grace delays the first warning of an interruption. Once shown (including
  // an immediate server-reported stall), keep it visible with the current
  // reason until live updates with data return.
  createEffect(
    on(noticeCase, (current, previous) => {
      if (!current || current === 'stalled') {
        clearGraceTimer();
        setRevealed(current === 'stalled');
        return;
      }
      if (previous) return;
      graceTimer = window.setTimeout(() => {
        graceTimer = undefined;
        setRevealed(true);
      }, CONNECTION_NOTICE_GRACE_MS);
    }),
  );
  onCleanup(clearGraceTimer);

  const visibleCase = createMemo<ConnectionNoticeCase | null>(() => {
    const current = noticeCase();
    if (!current) return null;
    return current === 'stalled' || revealed() ? current : null;
  });

  const refreshSentence = () => {
    const lastUpdate = props.lastUpdateText();
    return lastUpdate
      ? `Readings on this page are from the last refresh at ${lastUpdate}.`
      : 'Readings on this page may be out of date.';
  };

  // The live region stays mounted (and empty while live) so assistive
  // technology announces the notice when it appears.
  return (
    <div role="status" data-testid="connection-status-live-region">
      <Show when={visibleCase()}>
        {(current) => (
          <InlineNotice
            tone="warning"
            icon={<TriangleAlertIcon />}
            data-testid="connection-status-notice"
            class={props.class}
            // The guide is served by the same server, so it only helps while
            // that server still answers.
            actionHref={current() === 'unreachable' ? undefined : CONNECTION_NOTICE_HELP_URL}
            actionLabel={current() === 'unreachable' ? undefined : 'What to check'}
          >
            {NOTICE_MESSAGES[current()]}
            {current() !== 'waiting-for-data' && ` ${refreshSentence()}`}
          </InlineNotice>
        )}
      </Show>
    </div>
  );
}

export default ConnectionStatusNotice;
