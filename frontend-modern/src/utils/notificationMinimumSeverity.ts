// Destination severity routing values. 'warning-only' is an exclusive band,
// not a floor: it excludes critical alerts so a separate critical-only
// destination does not duplicate them (#2430). Unknown values fall back to 'all'.
export type NotificationMinimumSeverity = 'all' | 'warning' | 'warning-only' | 'critical';

export function toNotificationMinimumSeverity(value: unknown): NotificationMinimumSeverity {
  return value === 'warning' || value === 'warning-only' || value === 'critical' ? value : 'all';
}
