import { describe, expect, it } from 'vitest';

import {
  SETUP_SERVICES,
  buildSetupWebhook,
  webhookSetupIssue,
  type SetupService,
} from '../notificationSetupModel';

const serviceById = (id: string): SetupService => {
  const found = SETUP_SERVICES.find((item) => item.id === id);
  if (!found) throw new Error(`Missing setup service: ${id}`);
  return found;
};

describe('notificationSetupModel', () => {
  it('normalizes Telegram bot-prefixed tokens and rejects pasted URLs or malformed tokens', () => {
    const telegram = serviceById('telegram');
    const prefixed = { token: 'bot123456789:AAE-test-token', chat: '-1001234567890' };
    expect(webhookSetupIssue(telegram, prefixed)).toBeNull();
    expect(buildSetupWebhook(telegram, prefixed, false).url).toBe(
      'https://api.telegram.org/bot123456789:AAE-test-token/sendMessage?chat_id=-1001234567890',
    );

    const upperPrefixed = { token: 'BOT123456789:AAE-test-token', chat: '@ops_alerts' };
    expect(webhookSetupIssue(telegram, upperPrefixed)).toBeNull();
    expect(buildSetupWebhook(telegram, upperPrefixed, false).url).toBe(
      'https://api.telegram.org/bot123456789:AAE-test-token/sendMessage?chat_id=%40ops_alerts',
    );

    expect(
      webhookSetupIssue(telegram, {
        token: 'https://api.telegram.org/bot123456789:AAE/sendMessage',
        chat: '-1001234567890',
      }),
    ).toContain('Enter only the Telegram bot token');
    expect(webhookSetupIssue(telegram, { token: 'not-a-token', chat: '-1001234567890' })).toContain(
      'Enter only the Telegram bot token',
    );
  });

  it('normalizes Gotify /message addresses and rejects query strings or fragments in the address', () => {
    const gotify = serviceById('gotify');
    expect(
      webhookSetupIssue(gotify, {
        server: 'https://gotify.example.com/message/',
        token: 'app-token-1',
      }),
    ).toBeNull();
    expect(
      buildSetupWebhook(
        gotify,
        { server: 'https://gotify.example.com/message/', token: 'app-token-1' },
        false,
      ).url,
    ).toBe('https://gotify.example.com/message?token=app-token-1');

    expect(
      buildSetupWebhook(
        gotify,
        { server: 'https://example.com/gotify/message', token: 'app-token-1' },
        false,
      ).url,
    ).toBe('https://example.com/gotify/message?token=app-token-1');

    expect(
      buildSetupWebhook(
        gotify,
        { server: 'https://gotify.example.com/message/message/', token: 'app-token-1' },
        false,
      ).url,
    ).toBe('https://gotify.example.com/message?token=app-token-1');

    expect(
      webhookSetupIssue(gotify, {
        server: 'https://gotify.example.com/message?token=old',
        token: 'app-token-1',
      }),
    ).toContain('without ?token= or a query string');
  });

  it('strips leading/trailing slashes from ntfy topics and rejects pasted URLs or invalid server queries', () => {
    const ntfy = serviceById('ntfy');
    const slashed = { server: 'https://ntfy.sh', topic: '/pulse-alerts-x7k2/' };
    expect(webhookSetupIssue(ntfy, slashed)).toBeNull();
    expect(buildSetupWebhook(ntfy, slashed, false).url).toBe('https://ntfy.sh/pulse-alerts-x7k2');

    expect(webhookSetupIssue(ntfy, { server: 'https://ntfy.sh', topic: '///' })).toBe(
      'Fill in “Topic”.',
    );
    expect(
      webhookSetupIssue(ntfy, {
        server: 'https://ntfy.sh',
        topic: 'https://ntfy.sh/pulse-alerts-x7k2',
      }),
    ).toContain('Enter only the ntfy topic name');
    expect(
      webhookSetupIssue(ntfy, {
        server: 'https://ntfy.sh',
        topic: 'ops/alerts',
      }),
    ).toContain('Enter only the ntfy topic name');
    expect(
      webhookSetupIssue(ntfy, {
        server: 'https://ntfy.sh?auth=1',
        topic: 'pulse-alerts-x7k2',
      }),
    ).toContain('without a query string or fragment');
  });

  it('catches Discord /slack or /github suffixes, Slack channel links, and cross-service URLs', () => {
    const discord = serviceById('discord');
    const slack = serviceById('slack');

    expect(
      webhookSetupIssue(discord, {
        url: 'https://discord.com/api/webhooks/123456/secret/slack',
      }),
    ).toContain('Remove /slack');
    expect(
      webhookSetupIssue(discord, {
        url: 'https://hooks.slack.com/services/T00/B00/XXX',
      }),
    ).toContain('Slack webhook URL, not Discord');

    expect(
      webhookSetupIssue(slack, {
        url: 'https://app.slack.com/client/T00/C00',
      }),
    ).toContain('Slack workspace or channel link');
    expect(
      webhookSetupIssue(slack, {
        url: 'https://discord.com/api/webhooks/123456/secret',
      }),
    ).toContain('Discord webhook URL, not Slack');
    // Discord's /slack compatibility endpoint accepts Slack payloads.
    expect(
      webhookSetupIssue(slack, {
        url: 'https://discord.com/api/webhooks/123456/secret/slack',
      }),
    ).toBeNull();

    const pushover = serviceById('pushover');
    expect(
      webhookSetupIssue(pushover, {
        user: 'https://pushover.net/',
        token: 'app-token-1',
      }),
    ).toContain('Pushover User Key, not a URL');
    expect(
      webhookSetupIssue(pushover, {
        user: 'u12345',
        token: 'bad token',
      }),
    ).toContain('Pushover Application Token cannot contain spaces');
    expect(
      webhookSetupIssue(pushover, {
        user: 'u12345',
        token: 'a12345',
      }),
    ).toBeNull();
  });
});
