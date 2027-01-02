import type { Webhook } from '@/api/notifications';
import { sessionCanWriteSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanAccessAlertDestinations,
  sessionCanWriteAlertPolicy,
} from '@/stores/sessionSettingsCapabilities';
import {
  getAlertWebhookCustomFieldsIssue,
  getAlertWebhookDefaultUrl,
  getAlertWebhookServiceLabel,
  getAlertWebhookUrlIssue,
  getAlertWebhookUrlNotice,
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
const normalizeTelegramToken = (value: string) => value.trim().replace(/^bot(?=\d+:)/i, '');
const normalizeNtfyTopic = (value: string) => value.trim().replace(/^\/+|\/+$/g, '');
const normalizeGotifyServer = (value: string) =>
  serverAddress(value).replace(/(?:\/message)+$/i, '');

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
      { key: 'token', label: 'Bot token', placeholder: '123456789:AAE…' },
      {
        key: 'chat',
        label: 'Chat ID',
        placeholder: '123456789',
        help: 'A group’s ID starts with a minus sign. A public channel can use its @name.',
      },
    ],
    url: ({ token, chat }) =>
      `https://api.telegram.org/bot${normalizeTelegramToken(token)}/sendMessage?chat_id=${encodeURIComponent(chat.trim())}`,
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
    url: ({ topic, server }) =>
      `${serverAddress(server)}/${encodeURIComponent(normalizeNtfyTopic(topic))}`,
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
      { key: 'user', label: 'User key' },
      { key: 'token', label: 'Application token' },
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
      { key: 'token', label: 'Application token' },
    ],
    url: ({ server, token }) =>
      `${normalizeGotifyServer(server)}/message?token=${encodeURIComponent(token.trim())}`,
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
  if (service.id === 'telegram' && !/^\d+:[^\s/?#]+$/.test(normalizeTelegramToken(values.token))) {
    return 'Enter only the Telegram bot token from @BotFather (for example, 123456789:AAE…).';
  }
  if (service.id === 'ntfy') {
    const topic = normalizeNtfyTopic(values.topic);
    if (!topic) return 'Fill in “Topic”.';
    if (/[\s/?#]/.test(topic)) {
      return 'Enter only the ntfy topic name, without a server address, slashes, or spaces.';
    }
    if (/[?#]/.test(values.server)) {
      return 'Enter only the ntfy server address, without a query string or fragment.';
    }
  }
  if (service.id === 'gotify' && /[?#]/.test(values.server)) {
    return 'Enter only the Gotify server address, without ?token= or a query string.';
  }
  if (service.customFields?.length) {
    const customFieldsIssue = getAlertWebhookCustomFieldsIssue(
      service.id,
      service.customFields.map((key) => ({ key, value: values[key] ?? '' })),
    );
    if (customFieldsIssue) return customFieldsIssue;
  }
  const url = service.url(values);
  const urlIssue = getAlertWebhookUrlIssue(url, service.id);
  if (urlIssue) return urlIssue.message;
  const notice = getAlertWebhookUrlNotice(url, service.id);
  if (notice?.suggestedService && notice.suggestedService !== service.id) {
    return `This looks like a ${getAlertWebhookServiceLabel(notice.suggestedService)} webhook URL, not ${service.name}. Go back and choose the right service, or paste a ${service.name} URL.`;
  }
  return null;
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
