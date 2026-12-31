const connectionIssues = ['dns', 'refused', 'timeout', 'interrupted'] as const;

export type NotificationConnectionIssue = (typeof connectionIssues)[number];

// The sender knows what failed. Neither receiver prose nor a different
// failure class can establish a connection problem.
export function notificationConnectionIssue(failureClass: unknown, value: unknown) {
  if (failureClass !== 'connectivity') return undefined;
  return connectionIssues.find((issue) => issue === value);
}
