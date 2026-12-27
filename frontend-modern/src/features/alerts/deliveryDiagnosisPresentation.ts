import type { AlertDeliveryDiagnosis } from '@/types/api';

export const DELIVERY_ACTIVITY_ID = 'notification-delivery-activity';
export const DELIVERY_ACTIVITY_URL = `/alerts/notifications#${DELIVERY_ACTIVITY_ID}`;

interface AlertDeliveryStatusLine {
  label: string;
  // 'attention' marks held notifications the user may not expect; 'muted'
  // marks healthy or user-chosen states.
  tone: 'muted' | 'attention';
}

// Short chip label for an event-log hold reason (event.reason on
// notification_suppressed / notification_deferred events). Falls back to the
// raw reason so a future backend reason is shown rather than hidden.
export const describeAlertEventReason = (reason?: string): string => {
  switch ((reason || '').split(':')[0]) {
    case 'acknowledged':
      return 'Acknowledged';
    case 'snoozed':
      return 'Snoozed';
    case 'correlated_primary':
      return 'Grouped under primary alert';
    case 'already_requested':
      return 'Covered by your own request';
    case 'awaiting_backup_evaluation':
      return 'Awaiting backup check';
    case 'operator_maintenance':
      return 'Maintenance window';
    case 'operator_muted':
      return 'Resource muted';
    case 'operator_retired':
      return 'Resource retired';
    case 'operator_expected_offline':
      return 'Expected offline';
    case 'docker_runtime_container_mute':
      return 'Container runtime muted';
    case 'flapping':
      return 'Flapping';
    case 'notifications_inactive':
      return 'Delivery not turned on';
    case 'notifications_disabled':
      return 'Notifications off';
    case 'monitor_only':
      return 'Monitor-only';
    case 'quiet_hours':
      return 'Quiet hours';
    case 'rate_limited':
      return 'Hourly limit';
    case 'suppression_window':
      return 'Paused';
    case 'cooldown':
      return 'Cooldown';
    default:
      return reason || 'Held';
  }
};

const formatShortTime = (value?: string): string | null => {
  if (!value || value.trim().startsWith('0001-')) return null;
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime()) || parsed.getUTCFullYear() <= 1) return null;
  return parsed.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
};

// describeAlertDeliveryStatus turns a delivery diagnosis into the one-line
// notification status shown on the alert card. Returns null when the card
// should show no line (acknowledged alerts already carry a badge, snoozed
// cards already render their snooze indicator, and an unknown reason is better
// silent than wrong).
export const describeAlertDeliveryStatus = (
  diagnosis: AlertDeliveryDiagnosis | undefined,
  acknowledged: boolean,
  snoozed = false,
): AlertDeliveryStatusLine | null => {
  if (!diagnosis || acknowledged) return null;

  const reason = (diagnosis.reason || '').split(':')[0];

  // lastNotified is recorded before delivery callbacks; it is dispatch evidence,
  // not confirmation that a destination accepted or a person received anything.
  if (diagnosis.status === 'would_send') {
    const notifiedAt = formatShortTime(diagnosis.lastNotified);
    if (notifiedAt) return { label: `Notification queued ${notifiedAt}`, tone: 'muted' };
    return { label: 'Notification pending', tone: 'muted' };
  }

  if (diagnosis.status === 'deferred') {
    const replayAt = formatShortTime(diagnosis.quietHoursReplayAt);
    return {
      label: replayAt ? `Quiet hours until ${replayAt}` : 'Held for quiet hours',
      tone: 'muted',
    };
  }

  switch (reason) {
    case 'acknowledged':
      return null;
    case 'snoozed': {
      if (snoozed) return null;
      const until = formatShortTime(diagnosis.suppressedUntil);
      return {
        label: until ? `Snoozed until ${until}` : 'Snoozed: notifications paused',
        tone: 'muted',
      };
    }
    case 'correlated_primary':
      return { label: 'Grouped: primary alert notifies', tone: 'muted' };
    case 'already_requested':
      return { label: 'The alert you asked for already said this', tone: 'muted' };
    case 'awaiting_backup_evaluation':
      return { label: 'Awaiting backup evaluation', tone: 'attention' };
    case 'operator_maintenance':
      return { label: 'Maintenance window: notifications paused', tone: 'muted' };
    case 'operator_muted':
      return { label: 'Resource muted: no notifications', tone: 'muted' };
    case 'operator_retired':
      return { label: 'Resource retired: no notifications', tone: 'muted' };
    case 'operator_expected_offline':
      return { label: 'Expected offline: no notifications', tone: 'muted' };
    case 'docker_runtime_container_mute':
      return { label: 'Container runtime muted: no notifications', tone: 'muted' };
    case 'cooldown': {
      const notifiedAt = formatShortTime(diagnosis.lastNotified);
      const nextAt = formatShortTime(diagnosis.nextEligibleAt);
      if (notifiedAt && nextAt) {
        return {
          label: `Notification queued ${notifiedAt}, can repeat after ${nextAt}`,
          tone: 'muted',
        };
      }
      if (notifiedAt) return { label: `Notification queued ${notifiedAt}`, tone: 'muted' };
      return { label: 'Waiting for cooldown', tone: 'muted' };
    }
    case 'rate_limited':
      return { label: 'Hourly notification limit reached', tone: 'attention' };
    case 'flapping': {
      const until = formatShortTime(diagnosis.suppressedUntil);
      return {
        label: until
          ? `Flapping: notifications paused until ${until}`
          : 'Flapping: notifications paused',
        tone: 'attention',
      };
    }
    case 'suppression_window': {
      const until = formatShortTime(diagnosis.suppressedUntil);
      return {
        label: until ? `Notifications paused until ${until}` : 'Notifications paused',
        tone: 'attention',
      };
    }
    case 'notifications_disabled':
      return { label: 'Notifications are turned off', tone: 'attention' };
    case 'notifications_inactive':
      return { label: 'Notification delivery not turned on', tone: 'attention' };
    case 'monitor_only':
      return { label: 'Monitor-only: no notifications', tone: 'muted' };
    default:
      return null;
  }
};
