import { describe, expect, it } from 'vitest';
import {
  ALERT_WEBHOOK_CUSTOM_FIELDS_PAGERDUTY_HELP,
  ALERT_WEBHOOK_CUSTOM_FIELDS_PUSHHOVER_HELP,
  ALERT_WEBHOOK_PAYLOAD_TEMPLATE_PLACEHOLDER,
  ALERT_WEBHOOK_PAYLOAD_VARIABLES,
  ALERT_WEBHOOK_REDACTED_VALUE,
  ALERT_WEBHOOK_TEST_FAILURE,
  getAlertWebhookCustomFieldsHelp,
  getAlertWebhookCustomFieldsIssue,
  getAlertWebhookDefaultUrl,
  getAlertWebhookHeadersIssue,
  getAlertWebhookHeadersNotice,
  getAlertWebhookMaskedSecretOriginIssue,
  getAlertWebhookPayloadTemplateIssue,
  getAlertWebhookServices,
  getAlertWebhookCustomFieldPresets,
  getAlertWebhookMentionHelpFromTemplates,
  getAlertWebhookMentionPlaceholderFromTemplates,
  hasAlertWebhookMaskedValues,
  hasAlertWebhookMentionSupportFromTemplates,
  hasUnbalancedGoTemplateBraces,
  getAlertWebhookCustomFieldInputs,
  getAlertWebhookDeleteConfirmPrompt,
  getAlertWebhookMissingRequiredMessage,
  getAlertWebhookServiceLabelFromTemplates,
  getAlertWebhookTestFailure,
  getAlertWebhookUrlIssue,
  getAlertWebhookUrlNotice,
  getAlertWebhooksSectionDescription,
  isAlertWebhookCustomFieldSatisfiedByHeaders,
  normalizeAlertWebhookCustomFields,
  shouldShowAlertWebhookCustomFields,
  webhookUrlKeepsOrigin,
} from '@/utils/alertWebhookPresentation';

describe('alertWebhookPresentation', () => {
  it('names the services webhooks reach instead of the transport', () => {
    // Users look for Discord or Telegram, not "webhook".
    expect(getAlertWebhooksSectionDescription()).toBe(
      'Discord, Telegram, Slack, Teams, ntfy, Gotify, Pushover, PagerDuty or any HTTP endpoint.',
    );
  });

  it('advertises translation-ready generic webhook variables', () => {
    expect(ALERT_WEBHOOK_PAYLOAD_TEMPLATE_PLACEHOLDER).toContain(
      '"message_key": "{{.MessageKey | jsonString}}"',
    );
    expect(ALERT_WEBHOOK_PAYLOAD_TEMPLATE_PLACEHOLDER).toContain(
      '"resource_type": "{{.ResourceType | jsonString}}"',
    );
    expect(ALERT_WEBHOOK_PAYLOAD_VARIABLES).toContain('{{.MessageKey}}');
    expect(ALERT_WEBHOOK_PAYLOAD_VARIABLES).toContain('{{.ResourceType}}');
    expect(ALERT_WEBHOOK_PAYLOAD_VARIABLES).toContain('{{.NodeDisplayName}}');
  });

  it('shows an example that stays valid when an alert contains quotes', () => {
    const variables = ALERT_WEBHOOK_PAYLOAD_TEMPLATE_PLACEHOLDER.match(/\{\{[^}]*\}\}/g) ?? [];
    const numbers = ['{{.Value}}', '{{.Threshold}}'];
    expect(
      variables.filter((name) => !numbers.includes(name) && !name.includes('| jsonString')),
    ).toEqual([]);
    expect(variables).toEqual(expect.arrayContaining(numbers));
  });

  it('returns the fallback when a webhook test fails', () => {
    expect(ALERT_WEBHOOK_TEST_FAILURE).toBe('Failed to send test webhook');
    expect(getAlertWebhookTestFailure()).toBe('Failed to send test webhook');
  });

  it('exposes pushover custom-field presets and canonicalizes legacy aliases', () => {
    expect(getAlertWebhookCustomFieldPresets('pushover')).toEqual([
      {
        key: 'token',
        label: 'Application Token',
        placeholder: 'Your Pushover application token',
        required: true,
      },
      {
        key: 'user',
        label: 'User Key',
        placeholder: 'Primary user key or group key',
        required: true,
      },
    ]);

    expect(
      normalizeAlertWebhookCustomFields('pushover', {
        app_token: 'legacy-token',
        user_token: 'legacy-user',
        priority: '2',
      }),
    ).toEqual({
      token: 'legacy-token',
      user: 'legacy-user',
      priority: '2',
    });

    expect(
      normalizeAlertWebhookCustomFields('discord', {
        app_token: 'legacy-token',
        user_token: 'legacy-user',
      }),
    ).toEqual({
      app_token: 'legacy-token',
      user_token: 'legacy-user',
    });
  });

  it('builds pushover custom-field inputs from canonical aliases and extra fields', () => {
    expect(
      getAlertWebhookCustomFieldInputs('pushover', {
        app_token: 'legacy-token',
        user_token: 'legacy-user',
        priority: '2',
      }),
    ).toEqual([
      {
        key: 'token',
        value: 'legacy-token',
        label: 'Application Token',
        placeholder: 'Your Pushover application token',
        required: true,
      },
      {
        key: 'user',
        value: 'legacy-user',
        label: 'User Key',
        placeholder: 'Primary user key or group key',
        required: true,
      },
      {
        key: 'priority',
        value: '2',
      },
    ]);

    expect(getAlertWebhookCustomFieldInputs('discord', { foo: 'bar' })).toEqual([
      { key: 'foo', value: 'bar' },
    ]);
  });

  it('derives webhook service options from the backend template registry', () => {
    expect(
      getAlertWebhookServices([
        {
          service: 'discord',
          label: 'Discord',
          name: 'Discord Webhook',
          description: 'Discord server webhook',
          urlPattern: 'https://discord.com/api/webhooks/.../...',
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          payloadTemplate: '',
          instructions: '',
        },
        {
          service: 'generic',
          label: 'Generic',
          name: 'Generic Webhook',
          description: 'Custom webhook endpoint',
          urlPattern: '',
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          payloadTemplate: '',
          instructions: '',
        },
      ]),
    ).toEqual([
      {
        id: 'discord',
        label: 'Discord',
        description: 'Discord server webhook',
      },
      {
        id: 'generic',
        label: 'Generic',
        description: 'Custom webhook endpoint',
      },
    ]);
  });

  it('prefers backend template labels for service presentation', () => {
    expect(
      getAlertWebhookServiceLabelFromTemplates('discord', [
        {
          service: 'discord',
          label: 'Discord',
          name: 'Discord Webhook',
          description: 'Discord server webhook',
          urlPattern: 'https://discord.com/api/webhooks/.../...',
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          payloadTemplate: '',
          instructions: '',
        },
      ]),
    ).toBe('Discord');

    expect(getAlertWebhookServiceLabelFromTemplates('custom-service', [])).toBe('custom-service');
  });

  it('prefers backend template mention copy for service presentation', () => {
    const templates = [
      {
        service: 'discord',
        label: 'Discord',
        mentionPlaceholder: '@everyone or <@USER_ID> or <@&ROLE_ID>',
        mentionHelp: 'Discord: Use @everyone, @here, <@USER_ID>, or <@&ROLE_ID>',
        name: 'Discord Webhook',
        description: 'Discord server webhook',
        urlPattern: 'https://discord.com/api/webhooks/.../...',
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        payloadTemplate: '',
        instructions: '',
      },
    ];

    expect(getAlertWebhookMentionPlaceholderFromTemplates('discord', templates as any)).toBe(
      '@everyone or <@USER_ID> or <@&ROLE_ID>',
    );
    expect(getAlertWebhookMentionHelpFromTemplates('discord', templates as any)).toBe(
      'Discord: Use @everyone, @here, <@USER_ID>, or <@&ROLE_ID>',
    );
    expect(getAlertWebhookMentionPlaceholderFromTemplates('custom-service', [])).toBe('@everyone');
    expect(getAlertWebhookMentionHelpFromTemplates('custom-service', [])).toBe('');
    expect(hasAlertWebhookMentionSupportFromTemplates('discord', templates as any)).toBe(true);
    expect(hasAlertWebhookMentionSupportFromTemplates('custom-service', [])).toBe(false);
    // Built-in mention metadata still works when templates have not loaded or fail to load.
    expect(hasAlertWebhookMentionSupportFromTemplates('discord', [])).toBe(true);
    expect(hasAlertWebhookMentionSupportFromTemplates('slack', [])).toBe(true);
    expect(hasAlertWebhookMentionSupportFromTemplates('teams', [])).toBe(true);
    expect(hasAlertWebhookMentionSupportFromTemplates('mattermost', [])).toBe(true);
    expect(hasAlertWebhookMentionSupportFromTemplates('teams-adaptive', [])).toBe(false);
    expect(hasAlertWebhookMentionSupportFromTemplates('ntfy', [])).toBe(false);
    expect(getAlertWebhookMentionPlaceholderFromTemplates('slack', [])).toContain('@channel');
    expect(getAlertWebhookMentionHelpFromTemplates('discord', [])).toContain('<@USER_ID>');
    expect(getAlertWebhookMentionPlaceholderFromTemplates('teams-adaptive', [])).toBe('@everyone');
    expect(getAlertWebhookMentionHelpFromTemplates('teams-adaptive', [])).toBe('');

    // Loaded server templates remain authoritative and are not overridden by built-in fallbacks.
    const templatesWithoutMention = [
      {
        service: 'teams-adaptive',
        label: 'Teams (Adaptive)',
        name: 'Microsoft Teams (Adaptive Card)',
        description: 'Teams with Adaptive Cards',
        urlPattern: 'https://{tenant}.webhook.office.com/webhookb2/{webhook_path}',
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        payloadTemplate: '',
        instructions: '',
      },
      {
        service: 'discord',
        label: 'Discord',
        name: 'Discord Webhook',
        description: 'Discord server webhook',
        urlPattern: 'https://discord.com/api/webhooks/.../...',
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        payloadTemplate: '',
        instructions: '',
      },
    ];
    expect(
      hasAlertWebhookMentionSupportFromTemplates('teams-adaptive', templatesWithoutMention as any),
    ).toBe(false);
    expect(
      hasAlertWebhookMentionSupportFromTemplates('discord', templatesWithoutMention as any),
    ).toBe(false);
    expect(
      getAlertWebhookMentionPlaceholderFromTemplates('discord', templatesWithoutMention as any),
    ).toBe('@everyone');
    expect(getAlertWebhookMentionHelpFromTemplates('discord', templatesWithoutMention as any)).toBe(
      '',
    );
  });

  it('formats delete confirmation prompts and missing required-field guidance', () => {
    expect(getAlertWebhookDeleteConfirmPrompt('Ops Discord')).toBe('Delete "Ops Discord"?');
    expect(getAlertWebhookDeleteConfirmPrompt('   ')).toBe('Delete "this webhook"?');
    expect(getAlertWebhookMissingRequiredMessage([])).toBe('');
    expect(getAlertWebhookMissingRequiredMessage(['a name'])).toBe('Enter a name to save or test.');
    expect(getAlertWebhookMissingRequiredMessage(['Application Token', 'User Key'])).toBe(
      'Enter Application Token and User Key to save or test.',
    );
    expect(
      getAlertWebhookMissingRequiredMessage(['a name', 'a webhook URL', 'Application Token']),
    ).toBe('Enter a name, a webhook URL, and Application Token to save or test.');
  });

  it('exposes PagerDuty routing_key preset, custom-field visibility, and service-specific help', () => {
    expect(getAlertWebhookCustomFieldPresets('pagerduty')).toEqual([
      {
        key: 'routing_key',
        label: 'Integration Key',
        placeholder: 'Your PagerDuty Events API v2 integration key',
        required: true,
      },
    ]);
    expect(getAlertWebhookCustomFieldInputs('pagerduty', { env: 'prod' })).toEqual([
      {
        key: 'routing_key',
        value: '',
        label: 'Integration Key',
        placeholder: 'Your PagerDuty Events API v2 integration key',
        required: true,
      },
      { key: 'env', value: 'prod' },
    ]);

    expect(shouldShowAlertWebhookCustomFields('pagerduty', 0)).toBe(true);
    expect(shouldShowAlertWebhookCustomFields('pushover', 0)).toBe(true);
    expect(shouldShowAlertWebhookCustomFields('generic', 0)).toBe(true);
    expect(shouldShowAlertWebhookCustomFields('discord', 0)).toBe(false);
    expect(shouldShowAlertWebhookCustomFields('discord', 1)).toBe(true);

    expect(getAlertWebhookCustomFieldsHelp('pushover')).toBe(
      ALERT_WEBHOOK_CUSTOM_FIELDS_PUSHHOVER_HELP,
    );
    expect(getAlertWebhookCustomFieldsHelp('pagerduty')).toBe(
      ALERT_WEBHOOK_CUSTOM_FIELDS_PAGERDUTY_HELP,
    );
    expect(getAlertWebhookCustomFieldsHelp('generic')).toBe('');

    expect(
      isAlertWebhookCustomFieldSatisfiedByHeaders('pagerduty', 'routing_key', [
        { key: ' routing_key ', value: 'rk-123' },
      ]),
    ).toBe(true);
    expect(
      isAlertWebhookCustomFieldSatisfiedByHeaders('pagerduty', 'routing_key', [
        { key: 'routing_key', value: '   ' },
      ]),
    ).toBe(false);
    expect(
      isAlertWebhookCustomFieldSatisfiedByHeaders('pushover', 'token', [
        { key: 'token', value: 'tok' },
      ]),
    ).toBe(false);

    expect(getAlertWebhookServiceLabelFromTemplates('halopsa', [])).toBe('HaloPSA');
    expect(getAlertWebhookServiceLabelFromTemplates('connectwise', [])).toBe('ConnectWise PSA');
  });

  it('validates webhook URLs, offers https:// quick fixes, and allows balanced Go templates', () => {
    expect(getAlertWebhookUrlIssue('', 'generic')).toBeNull();
    expect(getAlertWebhookUrlIssue('https://example.com/hook', 'generic')).toBeNull();
    expect(
      getAlertWebhookUrlIssue('https://example.com/alert?msg={{urlquery .Message}}', 'generic'),
    ).toBeNull();
    expect(getAlertWebhookUrlIssue('http://127.0.0.1:8080/hook', 'generic')).toBeNull();

    expect(getAlertWebhookUrlIssue('hooks.slack.com/services/T00/B00/XXX', 'slack')).toEqual({
      message: 'Webhook URL must start with http:// or https://.',
      actionLabel: 'Add https://',
      suggestedUrl: 'https://hooks.slack.com/services/T00/B00/XXX',
    });

    expect(getAlertWebhookUrlIssue('discord://1234/token', 'discord')?.message).toContain(
      'http:// or https://',
    );
    expect(
      getAlertWebhookUrlIssue('https://user:pass@example.com/hook', 'generic')?.message,
    ).toContain('Remove credentials');
    expect(getAlertWebhookUrlIssue('https://example.com/my hook', 'generic')?.message).toContain(
      'spaces or control characters',
    );
    expect(
      getAlertWebhookUrlIssue('https://example.com/hook?filter={"a":{"b":1}}', 'generic'),
    ).toBeNull();
    expect(
      getAlertWebhookUrlIssue(
        'https://discord.com/api/webhooks/{webhook_id}/{webhook_token}',
        'discord',
      )?.message,
    ).toContain('Replace placeholder "{webhook_id}"');
    expect(
      getAlertWebhookUrlIssue(
        'https://api.telegram.org/bot<BOT_TOKEN>/sendMessage?chat_id=12345',
        'telegram',
      )?.message,
    ).toContain('Replace placeholder "<BOT_TOKEN>"');
    expect(
      getAlertWebhookUrlIssue('https://{your-gotify-server}/message?token=abc', 'gotify')?.message,
    ).toContain('Replace placeholder "{your-gotify-server}"');
    expect(getAlertWebhookUrlIssue('https://ntfy.sh/{topic}', 'ntfy')?.message).toContain(
      'Replace placeholder "{topic}"',
    );
    expect(getAlertWebhookUrlIssue('https://example.com/{{.Node', 'generic')?.message).toContain(
      'unclosed or nested {{',
    );
    expect(
      getAlertWebhookUrlIssue('https://example.com/{{.Node {{.Level}}}}', 'generic')?.message,
    ).toContain('unclosed or nested {{');
    expect(getAlertWebhookUrlIssue('https://0.0.0.0/hook', 'generic')?.message).toContain(
      'unspecified addresses',
    );
    expect(
      getAlertWebhookUrlIssue('http://169.254.169.254/latest/meta-data', 'generic')?.message,
    ).toContain('link-local');
    expect(
      getAlertWebhookUrlIssue('http://metadata.google.internal/computeMetadata', 'generic')
        ?.message,
    ).toContain('cloud metadata');
  });

  it('validates Telegram chat_id formats matching extractTelegramChatID', () => {
    expect(
      getAlertWebhookUrlIssue('https://api.telegram.org/bot123:ABC/sendMessage', 'telegram')
        ?.message,
    ).toContain('?chat_id=');
    expect(
      getAlertWebhookUrlIssue(
        'https://api.telegram.org/bot123:ABC/sendMessage?chat_id=',
        'telegram',
      )?.message,
    ).toContain('cannot be empty');
    expect(
      getAlertWebhookUrlIssue(
        'https://api.telegram.org/bot123:ABC/sendMessage?chat_id=bad-id',
        'telegram',
      )?.message,
    ).toContain('numeric chat ID');
    expect(
      getAlertWebhookUrlIssue(
        'https://api.telegram.org/bot123:ABC/sendMessage?chat_id=@ab',
        'telegram',
      )?.message,
    ).toContain('public @username');

    expect(
      getAlertWebhookUrlIssue(
        'https://api.telegram.org/bot123:ABC/sendMessage?chat_id=-1001234567890',
        'telegram',
      ),
    ).toBeNull();
    expect(
      getAlertWebhookUrlIssue(
        'https://api.telegram.org/bot123:ABC/sendMessage?chat_id=@ops_alerts',
        'telegram',
      ),
    ).toBeNull();
    expect(
      getAlertWebhookUrlIssue(
        'https://api.telegram.org/bot123:ABC/sendMessage?chat_id={{.CustomFields.chat}}',
        'telegram',
      ),
    ).toBeNull();
    expect(
      getAlertWebhookUrlIssue(
        'https://api.telegram.org/bot123:ABC/getUpdates?chat_id=@ops_alerts',
        'telegram',
      ),
    ).toEqual({
      message: 'Telegram webhook URLs must call /sendMessage, not /getUpdates.',
      actionLabel: 'Use /sendMessage',
      suggestedUrl: 'https://api.telegram.org/bot123:ABC/sendMessage?chat_id=@ops_alerts',
    });
    expect(
      getAlertWebhookUrlIssue('https://api.telegram.org/bot123:ABC?chat_id=-100123456', 'telegram'),
    ).toEqual({
      message:
        'Telegram webhook URLs must end with /sendMessage (for example, https://api.telegram.org/bot<BOT_TOKEN>/sendMessage?chat_id=<CHAT_ID>).',
      actionLabel: 'Add /sendMessage',
      suggestedUrl: 'https://api.telegram.org/bot123:ABC/sendMessage?chat_id=-100123456',
    });
    expect(
      getAlertWebhookUrlIssue(
        'https://api.telegram.org/botbot123456:ABC-xyz/sendMessage?chat_id=-100123456',
        'telegram',
      ),
    ).toEqual({
      message:
        'Telegram webhook URL has a duplicate "bot" prefix (/botbot…). Use /bot<BOT_TOKEN>/sendMessage.',
      actionLabel: 'Remove duplicate "bot"',
      suggestedUrl: 'https://api.telegram.org/bot123456:ABC-xyz/sendMessage?chat_id=-100123456',
    });
    expect(
      getAlertWebhookUrlIssue('https://api.telegram.org/sendMessage?chat_id=-100123', 'telegram')
        ?.message,
    ).toContain('/bot<BOT_TOKEN>/sendMessage');
    // Self-hosted Bot API servers do not enforce api.telegram.org path prefix rules.
    expect(
      getAlertWebhookUrlIssue('https://tg-proxy.internal/notify?chat_id=-100123', 'telegram'),
    ).toBeNull();
  });

  it('blocks Discord channel links and bare ntfy URLs without a topic path', () => {
    expect(
      getAlertWebhookUrlIssue('https://discord.com/channels/123456789/987654321', 'discord')
        ?.message,
    ).toContain('Discord channel link');
    expect(
      getAlertWebhookUrlIssue('https://discord.com/api/webhooks/123456789/secret/slack', 'discord'),
    ).toEqual({
      message:
        'Discord webhook URLs ending in /slack reject Pulse’s Discord embed payloads. Remove /slack.',
      actionLabel: 'Remove /slack',
      suggestedUrl: 'https://discord.com/api/webhooks/123456789/secret',
    });
    expect(
      getAlertWebhookUrlIssue(
        'https://discord.com/api/webhooks/123456789/secret/github/',
        'discord',
      ),
    ).toEqual({
      message:
        'Discord webhook URLs ending in /github reject Pulse’s Discord embed payloads. Remove /github.',
      actionLabel: 'Remove /github',
      suggestedUrl: 'https://discord.com/api/webhooks/123456789/secret',
    });
    expect(
      getAlertWebhookUrlIssue('https://discord.com/invite/pulse', 'discord')?.message,
    ).toContain('Enter a Discord webhook URL');
    expect(
      getAlertWebhookUrlIssue('https://discord.com/api/webhooks/123456789', 'discord')?.message,
    ).toContain('Enter a Discord webhook URL');
    expect(
      getAlertWebhookUrlIssue('https://discord.com/api/webhooks/123456789/secret', 'discord'),
    ).toBeNull();
    expect(
      getAlertWebhookUrlIssue('https://discord.com/api/v10/webhooks/123456789/secret', 'discord'),
    ).toBeNull();
    expect(getAlertWebhookUrlIssue('https://relay.example.com/channels/1', 'discord')).toBeNull();

    expect(
      getAlertWebhookUrlIssue('https://app.slack.com/client/T00/C00', 'slack')?.message,
    ).toContain('Slack workspace or channel link');
    expect(
      getAlertWebhookUrlIssue('https://myteam.slack.com/archives/C00', 'slack')?.message,
    ).toContain('Slack workspace or channel link');
    expect(
      getAlertWebhookUrlIssue('https://hooks.slack.com/services/', 'slack')?.message,
    ).toContain('https://hooks.slack.com/services/');
    expect(
      getAlertWebhookUrlIssue('https://hooks.slack.com/services/T00000000', 'slack')?.message,
    ).toContain('https://hooks.slack.com/services/');
    expect(
      getAlertWebhookUrlIssue('https://hooks.slack.com/services/T00/B00/XXX', 'slack'),
    ).toBeNull();
    expect(getAlertWebhookUrlIssue('https://chat.internal/hooks/abc', 'slack')).toBeNull();

    expect(getAlertWebhookUrlIssue('https://events.pagerduty.com', 'pagerduty')).toEqual({
      message: 'PagerDuty Events API v2 URLs must use /v2/enqueue.',
      actionLabel: 'Use /v2/enqueue',
      suggestedUrl: 'https://events.pagerduty.com/v2/enqueue',
    });
    expect(
      getAlertWebhookUrlIssue(
        'https://events.eu.pagerduty.com/generic/2010-04-15/create_event.json',
        'pagerduty',
      ),
    ).toEqual({
      message: 'PagerDuty Events API v2 URLs must use /v2/enqueue.',
      actionLabel: 'Use /v2/enqueue',
      suggestedUrl: 'https://events.eu.pagerduty.com/v2/enqueue',
    });
    expect(
      getAlertWebhookUrlIssue('https://myteam.pagerduty.com/service-directory/P123', 'pagerduty'),
    ).toEqual({
      message:
        'This is a PagerDuty web or REST API link, not the Events API v2 endpoint. Use https://events.pagerduty.com/v2/enqueue (or events.eu.pagerduty.com for EU).',
      actionLabel: 'Use default URL',
      suggestedUrl: 'https://events.pagerduty.com/v2/enqueue',
    });
    expect(
      getAlertWebhookUrlIssue('https://events.pagerduty.com/v2/enqueue', 'pagerduty'),
    ).toBeNull();
    expect(
      getAlertWebhookUrlIssue('https://events.eu.pagerduty.com/v2/enqueue', 'pagerduty'),
    ).toBeNull();
    expect(getAlertWebhookUrlIssue('https://pd-proxy.internal/enqueue', 'pagerduty')).toBeNull();

    expect(getAlertWebhookUrlIssue('https://api.pushover.net/', 'pushover')).toEqual({
      message: 'Pushover Messages API URLs must use /1/messages.json.',
      actionLabel: 'Use /1/messages.json',
      suggestedUrl: 'https://api.pushover.net/1/messages.json',
    });
    expect(getAlertWebhookUrlIssue('https://pushover.net/apps/a123', 'pushover')).toEqual({
      message:
        'This is a Pushover website link, not the Messages API endpoint. Use https://api.pushover.net/1/messages.json.',
      actionLabel: 'Use default URL',
      suggestedUrl: 'https://api.pushover.net/1/messages.json',
    });
    expect(
      getAlertWebhookUrlIssue('https://api.pushover.net/1/messages.json', 'pushover'),
    ).toBeNull();
    expect(getAlertWebhookUrlIssue('https://pushover-proxy.internal/send', 'pushover')).toBeNull();

    expect(
      getAlertWebhookUrlIssue(
        'https://teams.microsoft.com/l/channel/19%3aabc/Ops',
        'teams-adaptive',
      )?.message,
    ).toContain('Microsoft Teams app or channel link');
    expect(
      getAlertWebhookUrlIssue('https://teams.live.com/l/channel/19%3aabc/Ops', 'teams')?.message,
    ).toContain('Microsoft Teams app or channel link');

    expect(
      getAlertWebhookUrlIssue('https://gotify.example.com/message/message?token=abc', 'gotify'),
    ).toEqual({
      message:
        'Gotify webhook URL repeats /message in the path (/message/message). Use a single /message endpoint.',
      actionLabel: 'Remove duplicate "/message"',
      suggestedUrl: 'https://gotify.example.com/message?token=abc',
    });
    expect(
      getAlertWebhookUrlIssue('https://gotify.example.com/message?token=abc', 'gotify'),
    ).toBeNull();

    expect(getAlertWebhookUrlIssue('https://ntfy.sh', 'ntfy')?.message).toContain('topic name');
    expect(getAlertWebhookUrlIssue('https://ntfy.sh/', 'ntfy')?.message).toContain('topic name');
    expect(getAlertWebhookUrlIssue('https://ntfy.example.com/', 'ntfy')?.message).toContain(
      'topic name',
    );
    expect(getAlertWebhookUrlIssue('https://ntfy.sh/my-pulse-alerts', 'ntfy')).toBeNull();
    expect(getAlertWebhookUrlIssue('https://ntfy.sh/{{.Node}}', 'ntfy')).toBeNull();
  });

  it('detects provider URL service-type mismatches, Teams Workflows on legacy MessageCard, and Gotify missing /message', () => {
    expect(
      getAlertWebhookUrlNotice('https://discord.com/api/webhooks/123/abc', 'generic', [], ''),
    ).toEqual({
      message:
        'This looks like a Discord webhook URL. Switch Service Type to Discord so Pulse formats embeds and enforces Discord size limits.',
      actionLabel: 'Switch to Discord',
      suggestedService: 'discord',
    });
    // Intentional custom JSON template on Generic suppresses service-switch nagging.
    expect(
      getAlertWebhookUrlNotice(
        'https://discord.com/api/webhooks/123/abc',
        'generic',
        [],
        '{"content":"{{.Message}}"}',
      ),
    ).toBeNull();
    expect(
      getAlertWebhookUrlNotice('https://hooks.slack.com/services/T00/B00/XXX', 'generic'),
    ).toMatchObject({ actionLabel: 'Switch to Slack', suggestedService: 'slack' });
    expect(
      getAlertWebhookUrlNotice(
        'https://api.telegram.org/bot123:ABC/sendMessage?chat_id=-100123',
        'generic',
      ),
    ).toMatchObject({ actionLabel: 'Switch to Telegram', suggestedService: 'telegram' });
    expect(
      getAlertWebhookUrlNotice('https://api.pushover.net/1/messages.json', 'generic'),
    ).toMatchObject({ actionLabel: 'Switch to Pushover', suggestedService: 'pushover' });
    expect(
      getAlertWebhookUrlNotice('https://events.pagerduty.com/v2/enqueue', 'generic'),
    ).toMatchObject({ actionLabel: 'Switch to PagerDuty', suggestedService: 'pagerduty' });
    expect(
      getAlertWebhookUrlNotice('https://events.eu.pagerduty.com/v2/enqueue', 'generic'),
    ).toMatchObject({ actionLabel: 'Switch to PagerDuty', suggestedService: 'pagerduty' });
    expect(getAlertWebhookUrlNotice('https://ntfy.sh/ops-alerts', 'generic')).toMatchObject({
      actionLabel: 'Switch to ntfy',
      suggestedService: 'ntfy',
    });
    expect(
      getAlertWebhookUrlNotice(
        'https://prod-12.westus.logic.azure.com:443/workflows/abc/triggers/manual/paths/invoke',
        'generic',
      ),
    ).toMatchObject({
      actionLabel: 'Switch to Teams (Adaptive)',
      suggestedService: 'teams-adaptive',
    });
    expect(
      getAlertWebhookUrlNotice('https://tenant.webhook.office.com/webhookb2/abc', 'generic'),
    ).toMatchObject({
      actionLabel: 'Switch to Teams (Adaptive)',
      suggestedService: 'teams-adaptive',
    });

    // Cross-service mismatches offer one-click switch for specific service types too
    expect(
      getAlertWebhookUrlNotice('https://hooks.slack.com/services/T00/B00/XXX', 'discord'),
    ).toMatchObject({ actionLabel: 'Switch to Slack', suggestedService: 'slack' });
    expect(
      getAlertWebhookUrlNotice('https://discord.com/api/webhooks/123/abc', 'slack'),
    ).toMatchObject({ actionLabel: 'Switch to Discord', suggestedService: 'discord' });
    // Discord's /slack compatibility endpoint accepts Slack payloads, so Slack should not nag.
    expect(
      getAlertWebhookUrlNotice('https://discord.com/api/webhooks/123/abc/slack', 'slack'),
    ).toBeNull();
    expect(
      getAlertWebhookUrlNotice('https://tenant.webhook.office.com/webhookb2/abc', 'teams'),
    ).toBeNull();

    // Legacy MessageCard Teams selected with Power Automate / Workflows URL
    expect(
      getAlertWebhookUrlNotice(
        'https://default123.environment.api.powerplatform.com/powerautomate/automations/direct/workflows/abc',
        'teams',
      ),
    ).toEqual({
      message:
        'Teams Workflows / Power Automate URLs require Adaptive Cards and reject legacy MessageCard payloads. Switch to Teams (Adaptive).',
      actionLabel: 'Switch to Teams (Adaptive)',
      suggestedService: 'teams-adaptive',
    });
    expect(
      getAlertWebhookUrlNotice(
        'https://default123.environment.api.powerplatform.com/powerautomate/automations/direct/workflows/abc',
        'teams-adaptive',
      ),
    ).toBeNull();

    // Gotify missing /message path quick fix
    expect(getAlertWebhookUrlNotice('https://gotify.example.com?token=abc', 'gotify', [])).toEqual({
      message:
        'Gotify webhook URLs normally end with /message (for example, https://your-gotify-server/message?token=YOUR_APP_TOKEN).',
      actionLabel: 'Add /message',
      suggestedUrl: 'https://gotify.example.com/message?token=abc',
    });
    expect(getAlertWebhookUrlNotice('https://gotify.example.com/', 'gotify', [])).toEqual({
      message:
        'Gotify webhook URLs normally end with /message and include ?token=YOUR_APP_TOKEN or an X-Gotify-Key custom header.',
      actionLabel: 'Add /message',
      suggestedUrl: 'https://gotify.example.com/message',
    });
  });

  it('provides advisory notices for fixed service endpoints, numeric HTTPS IPs, and Gotify tokens', () => {
    expect(getAlertWebhookDefaultUrl('pagerduty')).toBe('https://events.pagerduty.com/v2/enqueue');
    expect(getAlertWebhookDefaultUrl('pushover')).toBe('https://api.pushover.net/1/messages.json');
    expect(getAlertWebhookDefaultUrl('discord')).toBeNull();

    expect(getAlertWebhookUrlNotice('', 'pagerduty')).toEqual({
      message: 'Default PagerDuty endpoint: https://events.pagerduty.com/v2/enqueue',
      actionLabel: 'Use default URL',
      suggestedUrl: 'https://events.pagerduty.com/v2/enqueue',
    });

    expect(getAlertWebhookUrlNotice('https://10.0.0.5/hook', 'generic')?.message).toContain(
      'TLS verification',
    );
    expect(getAlertWebhookUrlNotice('http://10.0.0.5/hook', 'generic')).toBeNull();

    expect(
      getAlertWebhookUrlNotice('https://gotify.example.com/message', 'gotify', [])?.message,
    ).toContain('?token=');
    expect(
      getAlertWebhookUrlNotice('https://gotify.example.com/message?token=abc', 'gotify', []),
    ).toBeNull();
    expect(
      getAlertWebhookUrlNotice('https://gotify.example.com/message', 'gotify', [
        { key: 'X-Gotify-Key', value: 'abc' },
      ]),
    ).toBeNull();
  });

  it('detects masked secret re-entry requirements when webhook URL origin changes', () => {
    expect(
      webhookUrlKeepsOrigin('https://alerts.example.com/hook', 'https://alerts.example.com:443/v2'),
    ).toBe(true);
    expect(
      webhookUrlKeepsOrigin('https://alerts.example.com/hook', 'http://alerts.example.com/hook'),
    ).toBe(false);
    expect(
      webhookUrlKeepsOrigin(
        'https://alerts.example.com/hook',
        'https://alerts.example.com:8443/hook',
      ),
    ).toBe(false);
    expect(
      webhookUrlKeepsOrigin(
        'https://{{.Node}}.example.com/hook',
        'https://{{.Node}}.example.com/hook',
      ),
    ).toBe(true);
    expect(
      webhookUrlKeepsOrigin(
        'https://{{.Node}}.example.com/hook',
        'https://{{.Node}}.example.com/other',
      ),
    ).toBe(false);

    const headers = [{ key: 'Authorization', value: ALERT_WEBHOOK_REDACTED_VALUE }];
    const customFields = [{ key: 'routing_key', value: ALERT_WEBHOOK_REDACTED_VALUE }];
    expect(hasAlertWebhookMaskedValues(headers, [])).toBe(true);
    expect(hasAlertWebhookMaskedValues([{ key: 'Authorization', value: 'Bearer x' }], [])).toBe(
      false,
    );

    expect(
      getAlertWebhookMaskedSecretOriginIssue(
        true,
        'https://alerts.example.com/hook',
        'https://alerts.example.com/other-path',
        headers,
        customFields,
      ),
    ).toBeNull();

    expect(
      getAlertWebhookMaskedSecretOriginIssue(
        true,
        'https://alerts.example.com/hook',
        'https://other.example.com/hook',
        headers,
        customFields,
      ),
    ).toEqual({
      affectedKeys: ['Authorization', 'routing_key'],
      message:
        'Changing the webhook scheme, host, or port requires re-entering saved values for Authorization and routing_key (currently ***REDACTED***).',
    });
  });

  it('validates generic JSON payload templates, custom fields, and headers', () => {
    expect(hasUnbalancedGoTemplateBraces('{"a":"{{printf "{{%s}}" .Node}}"}')).toBe(false);
    expect(hasUnbalancedGoTemplateBraces('{"a":{"b":1}}')).toBe(false);
    expect(
      hasUnbalancedGoTemplateBraces('{"text":"{{.Message}}","meta":{"level":"{{.Level}}"}}'),
    ).toBe(false);
    expect(hasUnbalancedGoTemplateBraces('{"a":"{{.Node"}')).toBe(true);
    expect(hasUnbalancedGoTemplateBraces('{"a":"{{.Node {{.Level}}}}"}')).toBe(true);

    expect(getAlertWebhookPayloadTemplateIssue('generic', '{"text":"ok"}')).toBeNull();
    expect(getAlertWebhookPayloadTemplateIssue('generic', '{"a":{"b":1}}')).toBeNull();
    expect(
      getAlertWebhookPayloadTemplateIssue(
        'generic',
        '{"text":"{{.Message}}","meta":{"level":"{{.Level}}"}}',
      ),
    ).toBeNull();
    expect(
      getAlertWebhookPayloadTemplateIssue('generic', '{"text":"{{.Message | jsonString}}"}'),
    ).toBeNull();
    expect(getAlertWebhookPayloadTemplateIssue('generic', '{ "text": "broken", }')).toContain(
      'valid JSON',
    );
    expect(getAlertWebhookPayloadTemplateIssue('generic', '{"text":"{{.Message"}')).toContain(
      'unclosed or nested {{',
    );
    expect(
      getAlertWebhookPayloadTemplateIssue('generic', '{"text":"{{.Message {{.Level}}}}"}'),
    ).toContain('unclosed or nested {{');
    expect(getAlertWebhookPayloadTemplateIssue('discord', '{broken')).toBeNull();

    expect(getAlertWebhookCustomFieldsIssue('generic', [{ key: '', value: 'orphan' }])).toContain(
      'Enter a field name',
    );
    expect(
      getAlertWebhookCustomFieldsIssue('generic', [
        { key: 'env', value: 'prod' },
        { key: 'env', value: 'staging' },
      ]),
    ).toContain('Duplicate custom field "env"');
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [
        { key: 'token', value: 'https://pushover.net/apps/a123' },
      ]),
    ).toContain('Pushover Application Token, not a URL');
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [{ key: 'user', value: 'user key with space' }]),
    ).toContain('Pushover User Key cannot contain spaces');
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [
        { key: 'token', value: ALERT_WEBHOOK_REDACTED_VALUE },
        { key: 'user', value: ALERT_WEBHOOK_REDACTED_VALUE },
      ]),
    ).toBeNull();
    expect(
      getAlertWebhookCustomFieldsIssue('pagerduty', [
        { key: 'routing_key', value: 'https://events.pagerduty.com/v2/enqueue' },
      ]),
    ).toContain('PagerDuty Integration Key, not a URL');
    expect(
      getAlertWebhookCustomFieldsIssue('pagerduty', [
        { key: 'routing_key', value: 'rk with space' },
      ]),
    ).toContain('PagerDuty Integration Key cannot contain spaces');
    expect(
      getAlertWebhookCustomFieldsIssue('pagerduty', [
        { key: 'routing_key', value: ALERT_WEBHOOK_REDACTED_VALUE },
      ]),
    ).toBeNull();
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [{ key: 'priority', value: 'high' }]),
    ).toContain('-2 to 2');
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [{ key: 'priority', value: '2' }]),
    ).toBeNull();
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [
        { key: 'priority', value: ALERT_WEBHOOK_REDACTED_VALUE },
      ]),
    ).toBeNull();
    expect(getAlertWebhookCustomFieldsIssue('pushover', [{ key: 'retry', value: '15' }])).toContain(
      'at least 30',
    );
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [{ key: 'retry', value: '60s' }]),
    ).toContain('at least 30');
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [{ key: 'retry', value: '30' }]),
    ).toBeNull();
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [
        { key: 'retry', value: ALERT_WEBHOOK_REDACTED_VALUE },
      ]),
    ).toBeNull();
    expect(getAlertWebhookCustomFieldsIssue('pushover', [{ key: 'expire', value: '0' }])).toContain(
      '1 to 10800',
    );
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [{ key: 'expire', value: '10801' }]),
    ).toContain('1 to 10800');
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [{ key: 'expire', value: '1h' }]),
    ).toContain('1 to 10800');
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [
        { key: 'priority', value: '2' },
        { key: 'retry', value: '60' },
        { key: 'expire', value: '3600' },
      ]),
    ).toBeNull();
    expect(
      getAlertWebhookCustomFieldsIssue('pushover', [
        { key: 'expire', value: ALERT_WEBHOOK_REDACTED_VALUE },
      ]),
    ).toBeNull();

    expect(getAlertWebhookHeadersIssue([{ key: '', value: 'Bearer x' }])).toContain(
      'Enter a header name',
    );
    expect(getAlertWebhookHeadersIssue([{ key: 'Authorization: Bearer x', value: '' }])).toContain(
      'cannot contain ":"',
    );
    expect(getAlertWebhookHeadersIssue([{ key: 'X Custom', value: '1' }])).toContain(
      'invalid characters',
    );
    expect(
      getAlertWebhookHeadersIssue([{ key: 'Authorization', value: 'Bearer abc\r\nX-Bad: 1' }]),
    ).toContain('line breaks or control characters');
    expect(getAlertWebhookHeadersIssue([{ key: 'X-Custom', value: 'a\tb' }])).toBeNull();
    expect(
      getAlertWebhookHeadersIssue([
        { key: 'Authorization', value: 'Bearer a' },
        { key: 'authorization', value: 'Bearer b' },
      ]),
    ).toContain('Duplicate header');
    expect(getAlertWebhookHeadersNotice([{ key: 'X-Custom', value: '{{.Node}}' }])).toContain(
      'skipped when alerts are sent',
    );
    expect(getAlertWebhookHeadersNotice([{ key: 'X-Custom', value: 'literal' }])).toBeNull();
    expect(
      getAlertWebhookHeadersNotice(
        [
          { key: 'Content-Type', value: 'text/plain' },
          { key: 'Authorization', value: 'Bearer secret' },
        ],
        'ntfy',
      ),
    ).toBeNull();
    expect(
      getAlertWebhookHeadersNotice(
        [
          { key: 'Content-Type', value: 'text/plain' },
          { key: 'Title', value: 'Custom' },
          { key: 'priority', value: 'high' },
        ],
        'ntfy',
      ),
    ).toBe(
      'Built-in ntfy sets Title and priority automatically on firing alerts, so custom Title and priority headers will not override firing notifications.',
    );
  });
});
