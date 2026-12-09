import { describe, expect, it } from 'vitest';
import {
  ALERT_WEBHOOK_CUSTOM_FIELDS_PAGERDUTY_HELP,
  ALERT_WEBHOOK_CUSTOM_FIELDS_PUSHHOVER_HELP,
  ALERT_WEBHOOK_PAYLOAD_TEMPLATE_PLACEHOLDER,
  ALERT_WEBHOOK_PAYLOAD_VARIABLES,
  ALERT_WEBHOOK_TEST_FAILURE,
  ALERT_WEBHOOK_TEST_SUCCESS,
  getAlertWebhookCustomFieldsHelp,
  getAlertWebhookServices,
  getAlertWebhookCustomFieldPresets,
  getAlertWebhookMentionHelpFromTemplates,
  getAlertWebhookMentionPlaceholderFromTemplates,
  hasAlertWebhookMentionSupportFromTemplates,
  getAlertWebhookCustomFieldInputs,
  getAlertWebhookDeleteConfirmPrompt,
  getAlertWebhookMissingRequiredMessage,
  getAlertWebhookServiceLabelFromTemplates,
  getAlertWebhookTestFailure,
  getAlertWebhookTestSuccess,
  getAlertWebhooksSectionDescription,
  isAlertWebhookCustomFieldSatisfiedByHeaders,
  normalizeAlertWebhookCustomFields,
  shouldShowAlertWebhookCustomFields,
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
      '"message_key": "{{.MessageKey}}"',
    );
    expect(ALERT_WEBHOOK_PAYLOAD_TEMPLATE_PLACEHOLDER).toContain(
      '"resource_type": "{{.ResourceType}}"',
    );
    expect(ALERT_WEBHOOK_PAYLOAD_VARIABLES).toContain('{{.MessageKey}}');
    expect(ALERT_WEBHOOK_PAYLOAD_VARIABLES).toContain('{{.ResourceType}}');
    expect(ALERT_WEBHOOK_PAYLOAD_VARIABLES).toContain('{{.NodeDisplayName}}');
  });

  it('returns canonical webhook test-result copy', () => {
    expect(ALERT_WEBHOOK_TEST_SUCCESS).toBe('Test webhook sent successfully!');
    expect(ALERT_WEBHOOK_TEST_FAILURE).toBe('Failed to send test webhook');
    expect(getAlertWebhookTestSuccess()).toBe('Test webhook sent successfully!');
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
        { key: 'routing_key', value: 'rk-123' },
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
});
