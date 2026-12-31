const emailRefusals = ['sender', 'recipient', 'message'] as const;

export type NotificationEmailRefusal = (typeof emailRefusals)[number];

// Only the relay's reply to a specific step can identify what it refused.
export function notificationEmailRefusal(failureClass: unknown, value: unknown) {
  // A relay can refuse an address and drop the connection before DATA.
  if (failureClass === 'connectivity' && value === 'recipient') return value;
  if (failureClass !== 'rejected') return undefined;
  return emailRefusals.find((step) => step === value);
}
