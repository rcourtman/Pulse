import type { Webhook } from '@/api/notifications';
import { sessionCanWriteSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanAccessAlertDestinations,
  sessionCanWriteAlertPolicy,
} from '@/stores/sessionSettingsCapabilities';
import {
  getAlertWebhookDefaultUrl,
  getAlertWebhookUrlIssue,
} from '@/utils/alertWebhookPresentation';

const SETUP_PARAM = 'setup';
const SETUP_VALUE = 'notifications';

/** Opens the alert setup steps over the Alerts page. */
export const NOTIFICATION_SETUP_PATH = `/alerts/overview?${SETUP_PARAM}=${SETUP_VALUE}`;

export const notificationSetupRequested = (search: string): boolean =>
  new URLSearchParams(search).get(SETUP_PARAM) === SETUP_VALUE;

/** Saving needs the destination settings, and turning alerts on needs the alert policy. */
export const canSetUpNotifications = (): boolean =>
  !presentationPolicyIsReadOnly() &&
  sessionCanAccessAlertDestinations() &&
  sessionCanWriteSettings() &&
  sessionCanWriteAlertPolicy();

export interface SetupField {
  key: string;
  label: string;
  placeholder?: string;
  help?: string;
  initial?: string;
  secret?: boolean;
}

export interface SetupService {
  id: string;
  /** Used mid-sentence, as in "Pulse will tell you on Discord". */
  name: string;
  steps: string[];
  fields: SetupField[];
  /** Where Pulse sends, from what was typed. */
  url: (values: Record<string, string>) => string;
  /** Fields the service reads from the message body, not from the address. */
  customFields?: string[];
  /** JSON unless stated. */
  contentType?: string;
}

const pastedLink = (values: Record<string, string>) => values.url.trim();

const serverAddress = (value: string) => value.trim().replace(/\/+$/, '');

/** Services that need only a link or a couple of values. The rest are on the Notifications tab. */
export const SETUP_SERVICES: readonly SetupService[] = [
  {
    id: 'discord',
    name: 'Discord',
    steps: [
      'In Discord, open Server Settings, then Integrations, then Webhooks.',
      'Create a webhook, pick a channel and copy its link.',
    ],
    fields: [
      {
        key: 'url',
        label: 'Webhook link',
        placeholder: 'https://discord.com/api/webhooks/…',
        secret: true,
      },
    ],
    url: pastedLink,
  },
  {
    id: 'telegram',
    name: 'Telegram',
    steps: [
      'In Telegram, message @BotFather, send /newbot and copy the token it gives you.',
      'Send your new bot any message, so that it is allowed to reply.',
      'Find your chat ID by messaging a bot such as @userinfobot.',
    ],
    fields: [
      { key: 'token', label: 'Bot token', placeholder: '123456789:AAE…', secret: true },
      {
        key: 'chat',
        label: 'Chat ID',
        placeholder: '123456789',
        help: 'A group’s ID starts with a minus sign. A public channel can use its @name.',
      },
    ],
    url: ({ token, chat }) =>
      `https://api.telegram.org/bot${token.trim()}/sendMessage?chat_id=${encodeURIComponent(chat.trim())}`,
  },
  {
    id: 'ntfy',
    name: 'ntfy',
    steps: [
      'Install the ntfy app on your phone.',
      'Subscribe to a topic with a name nobody would guess, because anyone who knows it can read it.',
    ],
    fields: [
      { key: 'topic', label: 'Topic', placeholder: 'pulse-alerts-x7k2' },
      {
        key: 'server',
        label: 'Server',
        initial: 'https://ntfy.sh',
        help: 'Change this only if you run your own.',
      },
    ],
    url: ({ topic, server }) => `${serverAddress(server)}/${encodeURIComponent(topic.trim())}`,
    contentType: 'text/plain',
  },
  {
    id: 'slack',
    name: 'Slack',
    steps: [
      'In Slack, open Apps and add Incoming Webhooks.',
      'Choose a channel and copy the webhook link.',
    ],
    fields: [
      {
        key: 'url',
        label: 'Webhook link',
        placeholder: 'https://hooks.slack.com/services/…',
        secret: true,
      },
    ],
    url: pastedLink,
  },
  {
    id: 'pushover',
    name: 'Pushover',
    steps: [
      'At pushover.net, copy the user key from your dashboard.',
      'Create an application there called Pulse and copy its token.',
    ],
    fields: [
      { key: 'user', label: 'User key', secret: true },
      { key: 'token', label: 'Application token', secret: true },
    ],
    url: () => getAlertWebhookDefaultUrl('pushover') ?? '',
    customFields: ['token', 'user'],
  },
  {
    id: 'gotify',
    name: 'Gotify',
    steps: ['In Gotify, open Apps, create one called Pulse and copy its token.'],
    fields: [
      { key: 'server', label: 'Gotify address', placeholder: 'https://gotify.example.com' },
      { key: 'token', label: 'Application token', secret: true },
    ],
    url: ({ server, token }) =>
      `${serverAddress(server)}/message?token=${encodeURIComponent(token.trim())}`,
  },
];

export const initialValues = (service: SetupService): Record<string, string> =>
  Object.fromEntries(service.fields.map((field) => [field.key, field.initial ?? '']));

/** What stops this from being sent, or null. Blank fields come first. */
export function webhookSetupIssue(
  service: SetupService,
  values: Record<string, string>,
): string | null {
  const blank = service.fields.find((field) => !values[field.key]?.trim());
  if (blank) return `Fill in “${blank.label}”.`;
  return getAlertWebhookUrlIssue(service.url(values), service.id)?.message ?? null;
}

/** The webhook these answers describe, built like the one the Notifications tab saves. */
export function buildSetupWebhook(
  service: SetupService,
  values: Record<string, string>,
  criticalOnly: boolean,
): Omit<Webhook, 'id'> {
  return {
    name: service.name,
    url: service.url(values),
    method: 'POST',
    headers: { 'Content-Type': service.contentType ?? 'application/json' },
    enabled: true,
    service: service.id,
    template: '',
    customFields: Object.fromEntries(
      (service.customFields ?? []).map((key) => [key, values[key].trim()]),
    ),
    mention: '',
    tagFilter: [],
    tagFilterMode: 'all',
    minimumSeverity: criticalOnly ? 'critical' : 'all',
  };
}
