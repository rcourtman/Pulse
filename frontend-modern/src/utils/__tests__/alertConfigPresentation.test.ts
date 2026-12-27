import { describe, expect, it } from 'vitest';
import {
  shouldConfirmAlertsLeave,
  ALERT_CONFIG_COOLDOWN_DESCRIPTION,
  ALERT_CONFIG_COOLDOWN_MAX_ALERTS_HELP,
  ALERT_CONFIG_COOLDOWN_MAX_ALERTS_LABEL,
  ALERT_CONFIG_COOLDOWN_MAX_ALERTS_SUFFIX,
  ALERT_CONFIG_COOLDOWN_PERIOD_HELP,
  ALERT_CONFIG_COOLDOWN_PERIOD_LABEL,
  ALERT_CONFIG_COOLDOWN_PERIOD_SUFFIX,
  ALERT_CONFIG_COOLDOWN_TITLE,
  ALERT_CONFIG_DELIVERY_DESCRIPTION,
  ALERT_CONFIG_DELIVERY_HELP,
  ALERT_CONFIG_DELIVERY_TARGET_LABEL,
  ALERT_CONFIG_DELIVERY_TITLE,
  ALERT_CONFIG_ESCALATION_DESCRIPTION,
  ALERT_CONFIG_ESCALATION_DESTINATIONS_HELP,
  ALERT_CONFIG_ESCALATION_DESTINATION_DISABLED,
  ALERT_CONFIG_ESCALATION_DESTINATION_REMOVED,
  ALERT_CONFIG_ESCALATION_DESTINATION_UNAVAILABLE,
  ALERT_CONFIG_ESCALATION_REMOVE_UNAVAILABLE_LABEL,
  ALERT_CONFIG_ESCALATION_USE_ENABLED_LABEL,
  ALERT_CONFIG_ESCALATION_NOTIFY_ALL,
  ALERT_CONFIG_ESCALATION_NOTIFY_APPRISE,
  ALERT_CONFIG_ESCALATION_NOTIFY_EMAIL,
  ALERT_CONFIG_ESCALATION_NOTIFY_WEBHOOKS,
  ALERT_CONFIG_ESCALATION_REPEAT_EVERY_LABEL,
  ALERT_CONFIG_ESCALATION_REPEAT_HELP,
  ALERT_CONFIG_ESCALATION_REPEAT_LABEL,
  ALERT_CONFIG_ESCALATION_TITLE,
  ALERT_CONFIG_GROUPING_BY_GUEST,
  ALERT_CONFIG_GROUPING_BY_NODE,
  ALERT_CONFIG_GROUPING_DESCRIPTION,
  ALERT_CONFIG_GROUPING_STRATEGY_LABEL,
  ALERT_CONFIG_GROUPING_WINDOW_HELP,
  ALERT_CONFIG_GROUPING_WINDOW_LABEL,
  ALERT_CONFIG_GROUPING_TITLE,
  ALERT_CONFIG_DISCARDED_SUCCESS,
  ALERT_CONFIG_DISCARDING_LABEL,
  ALERT_CONFIG_DISCARD_LABEL,
  ALERT_CONFIG_QUIET_HOURS_TITLE,
  ALERT_CONFIG_QUIET_HOURS_DESCRIPTION,
  ALERT_CONFIG_QUIET_HOURS_END_TIME_LABEL,
  ALERT_CONFIG_QUIET_HOURS_START_TIME_LABEL,
  ALERT_CONFIG_QUIET_HOURS_TIMEZONE_LABEL,
  ALERT_CONFIG_RELOAD_FAILURE,
  ALERT_CONFIG_RECOVERY_HELP,
  ALERT_CONFIG_RECOVERY_DESCRIPTION,
  ALERT_CONFIG_RECOVERY_TITLE,
  ALERT_CONFIG_RESET_DEFAULTS,
  ALERT_CONFIG_RESET_DEFAULTS_TITLE,
  ALERT_CONFIG_SAVE_FAILURE,
  ALERT_CONFIG_SAVE_SUCCESS,
  ALERT_CONFIG_SAVE_CHANGES,
  ALERT_CONFIG_SCHEDULING_DESCRIPTION,
  ALERT_CONFIG_SCHEDULING_TITLE,
  ALERT_CONFIG_SUMMARY_ALL_DISABLED,
  ALERT_CONFIG_SUMMARY_DESCRIPTION,
  ALERT_CONFIG_SUMMARY_TITLE,
  ALERT_CONFIG_SUMMARY_RECOVERY,
  ALERT_CONFIG_TOGGLE_DISABLED,
  ALERT_CONFIG_TOGGLE_ENABLED,
  ALERT_CONFIG_UNSAVED_CHANGES,
  getAlertConfigDiscardedSuccess,
  getAlertConfigDiscardLabel,
  getAlertConfigEscalationHelp,
  getAlertConfigEscalationNotifyLabel,
  getAlertConfigQuietHourSuppressOptions,
  getAlertConfigLeaveConfirmation,
  getAlertConfigLoadError,
  getAlertConfigLoadingLabel,
  getAlertConfigReloadLabel,
  getAlertConfigReloadFailure,
  getAlertConfigRecoveryHelp,
  getAlertConfigResetDefaultsLabel,
  getAlertConfigResetDefaultsTitle,
  getAlertConfigSaveFailure,
  getAlertConfigSaveChangesLabel,
  getAlertConfigSaveSuccess,
  getAlertConfigSummaryCooldown,
  getAlertConfigSummaryDelivery,
  getAlertConfigSummaryEscalation,
  getAlertConfigGroupingWindowBadge,
  getAlertConfigGroupingWindowValueText,
  getAlertConfigSummaryGrouping,
  getAlertConfigSummaryAllDisabled,
  getAlertConfigSummaryQuietHours,
  getAlertConfigSummaryRecoveryEnabled,
  getAlertConfigSummarySuppressing,
  getAlertConfigToggleStatusLabel,
  getAlertConfigUnsavedChangesLabel,
  getAlertEscalationDestinationsSummaryIssues,
  getAlertEscalationLevelDestinationIssue,
  getAlertEscalationOrderingIssue,
  getAlertInitialDeliveryWarning,
  getAlertNumericClampNotice,
  getQuietHoursSameTimeWarning,
  resolveEscalationLevelSelectedDestinationIds,
} from '@/utils/alertConfigPresentation';

describe('alertConfigPresentation', () => {
  it('explains that a failed saved-settings read is not an editable default configuration', () => {
    expect(getAlertConfigLoadError()).toBe(
      'Saved alert settings could not be loaded. Reload them before editing or saving.',
    );
    expect(getAlertConfigLoadingLabel()).toBe('Loading saved alert settings…');
    expect(getAlertConfigReloadLabel()).toBe('Reload settings');
  });

  it('distinguishes a pending save from accepted settings with newer unsaved edits', () => {
    expect(getAlertConfigSaveChangesLabel(true)).toBe('Saving…');
    expect(getAlertConfigSaveChangesLabel(false)).toBe('Save Changes');
    expect(getAlertConfigSaveSuccess(true)).toBe(
      'Settings from this save were accepted. Your newer changes are still unsaved.',
    );
    expect(getAlertConfigSaveSuccess(false)).toBe(ALERT_CONFIG_SAVE_SUCCESS);
  });

  it('returns canonical alert config shell vocabulary', () => {
    expect(ALERT_CONFIG_UNSAVED_CHANGES).toBe('You have unsaved changes');
    expect(ALERT_CONFIG_SAVE_CHANGES).toBe('Save Changes');
    expect(ALERT_CONFIG_RESET_DEFAULTS).toBe('Reset to defaults');
    expect(ALERT_CONFIG_RESET_DEFAULTS_TITLE).toBe(
      'Restore quiet hours, cooldown, grouping, delivery, and escalation settings to their defaults',
    );
    expect(ALERT_CONFIG_SCHEDULING_TITLE).toBe('Alert scheduling');
    expect(ALERT_CONFIG_SCHEDULING_DESCRIPTION).toBe('Configure when and how alerts are delivered');
    expect(ALERT_CONFIG_QUIET_HOURS_TITLE).toBe('Quiet hours');
    expect(ALERT_CONFIG_QUIET_HOURS_DESCRIPTION).toBe('Hold non-critical notifications.');
    expect(ALERT_CONFIG_QUIET_HOURS_START_TIME_LABEL).toBe('Start time');
    expect(ALERT_CONFIG_QUIET_HOURS_END_TIME_LABEL).toBe('End time');
    expect(ALERT_CONFIG_QUIET_HOURS_TIMEZONE_LABEL).toBe('Timezone');
    expect(ALERT_CONFIG_COOLDOWN_TITLE).toBe('Alert cooldown');
    expect(ALERT_CONFIG_COOLDOWN_DESCRIPTION).toBe('How often open alerts repeat.');
    expect(ALERT_CONFIG_COOLDOWN_PERIOD_LABEL).toBe('Cooldown period');
    expect(ALERT_CONFIG_COOLDOWN_PERIOD_SUFFIX).toBe('minutes');
    expect(ALERT_CONFIG_COOLDOWN_PERIOD_HELP).toBe(
      'Minimum time before an open usage or temperature alert is sent again. Other alerts, such as RAID or a host that is offline, are sent once',
    );
    expect(ALERT_CONFIG_COOLDOWN_MAX_ALERTS_LABEL).toBe('Max alerts / hour');
    expect(ALERT_CONFIG_COOLDOWN_MAX_ALERTS_SUFFIX).toBe('alerts');
    expect(ALERT_CONFIG_COOLDOWN_MAX_ALERTS_HELP).toBe('Per workload/metric combination');
    expect(ALERT_CONFIG_GROUPING_TITLE).toBe('Smart grouping');
    expect(ALERT_CONFIG_GROUPING_DESCRIPTION).toBe('Bundle similar alerts together.');
    expect(ALERT_CONFIG_GROUPING_WINDOW_LABEL).toBe('Grouping window');
    expect(ALERT_CONFIG_GROUPING_WINDOW_HELP).toBe(
      'Alerts within this window are grouped together. Set to 0 to send immediately.',
    );
    expect(ALERT_CONFIG_GROUPING_STRATEGY_LABEL).toBe('Grouping strategy');
    expect(ALERT_CONFIG_GROUPING_BY_NODE).toBe('By node');
    expect(ALERT_CONFIG_GROUPING_BY_GUEST).toBe('By workload');
    expect(getAlertConfigQuietHourSuppressOptions()).toEqual([
      {
        key: 'performance',
        label: 'Performance alerts',
        description: 'CPU, memory, disk, network, temperature, and sensor thresholds stay quiet.',
      },
      {
        key: 'storage',
        label: 'Storage alerts',
        description: 'Silence storage usage, disk health, RAID, ZFS, backup age, and snapshot age.',
      },
      {
        key: 'offline',
        label: 'Offline & power state',
        description:
          'Hold connectivity and power-off notifications even when no backup is running.',
      },
    ]);
    expect(ALERT_CONFIG_RECOVERY_TITLE).toBe('Recovery notifications');
    expect(ALERT_CONFIG_RECOVERY_DESCRIPTION).toBe(
      'Send a follow-up when an alert returns to normal.',
    );
    expect(ALERT_CONFIG_ESCALATION_TITLE).toBe('Alert escalation');
    expect(ALERT_CONFIG_ESCALATION_DESCRIPTION).toBe(
      'Notify additional contacts for persistent issues.',
    );
    expect(ALERT_CONFIG_DELIVERY_TITLE).toBe('Initial delivery');
    expect(ALERT_CONFIG_DELIVERY_DESCRIPTION).toBe(
      'Choose where firing and recovery notifications are sent.',
    );
    expect(ALERT_CONFIG_DELIVERY_TARGET_LABEL).toBe('Send initial alerts to');
    expect(ALERT_CONFIG_DELIVERY_HELP).toBe(
      'Escalation levels can use a different destination for persistent alerts.',
    );
    expect(ALERT_CONFIG_RECOVERY_HELP).toBe(
      'Sends on the same channels as live alerts to confirm when a condition clears.',
    );
    expect(ALERT_CONFIG_ESCALATION_NOTIFY_EMAIL).toBe('Email');
    expect(ALERT_CONFIG_ESCALATION_NOTIFY_WEBHOOKS).toBe('Webhooks');
    expect(ALERT_CONFIG_ESCALATION_NOTIFY_APPRISE).toBe('Apprise');
    expect(ALERT_CONFIG_ESCALATION_NOTIFY_ALL).toBe('All channels');
    expect(ALERT_CONFIG_ESCALATION_DESTINATIONS_HELP).toContain('exact destinations');
    expect(ALERT_CONFIG_ESCALATION_DESTINATION_DISABLED).toBe('disabled');
    expect(ALERT_CONFIG_ESCALATION_DESTINATION_UNAVAILABLE).toBe('Unavailable destination');
    expect(ALERT_CONFIG_ESCALATION_REPEAT_LABEL).toBe(
      'Repeat critical escalation until acknowledged',
    );
    expect(ALERT_CONFIG_ESCALATION_REPEAT_EVERY_LABEL).toBe('Repeat every');
    expect(ALERT_CONFIG_ESCALATION_REPEAT_HELP).toContain(
      'acknowledged, resolved, snoozed, or notifications are paused',
    );
    expect(ALERT_CONFIG_SUMMARY_TITLE).toBe('Configuration summary');
    expect(ALERT_CONFIG_SUMMARY_DESCRIPTION).toBe('Preview of the active schedule settings.');
    expect(ALERT_CONFIG_SUMMARY_ALL_DISABLED).toBe(
      '• All notification controls are disabled - alerts will be sent immediately',
    );
    expect(ALERT_CONFIG_DISCARDED_SUCCESS).toBe('Changes discarded');
    expect(ALERT_CONFIG_RELOAD_FAILURE).toBe('Failed to reload configuration');
    expect(ALERT_CONFIG_SAVE_SUCCESS).toBe('Configuration saved successfully!');
    expect(ALERT_CONFIG_SAVE_FAILURE).toBe('Failed to save configuration');
    expect(ALERT_CONFIG_DISCARD_LABEL).toBe('Discard');
    expect(ALERT_CONFIG_DISCARDING_LABEL).toBe('Discarding...');
    expect(ALERT_CONFIG_TOGGLE_ENABLED).toBe('Enabled');
    expect(ALERT_CONFIG_TOGGLE_DISABLED).toBe('Disabled');
    expect(getAlertConfigUnsavedChangesLabel()).toBe('You have unsaved changes');
    expect(getAlertConfigSaveChangesLabel()).toBe('Save Changes');
    expect(getAlertConfigResetDefaultsLabel()).toBe('Reset to defaults');
    expect(getAlertConfigResetDefaultsTitle()).toBe(
      'Restore quiet hours, cooldown, grouping, delivery, and escalation settings to their defaults',
    );
    expect(getAlertConfigDiscardedSuccess()).toBe('Changes discarded');
    expect(getAlertConfigReloadFailure()).toBe('Failed to reload configuration');
    expect(getAlertConfigSaveSuccess()).toBe('Configuration saved successfully!');
    expect(getAlertConfigSaveFailure()).toBe('Failed to save configuration');
    expect(getAlertConfigDiscardLabel(false)).toBe('Discard');
    expect(getAlertConfigDiscardLabel(true)).toBe('Discarding...');
    expect(getAlertConfigLeaveConfirmation()).toBe(
      'You have unsaved changes that will be lost. Discard changes and leave?',
    );
    expect(getAlertConfigToggleStatusLabel(true)).toBe('Enabled');
    expect(getAlertConfigToggleStatusLabel(false)).toBe('Disabled');
    expect(getAlertConfigSummaryQuietHours('22:00', '07:00', 'Europe/London')).toBe(
      '• Quiet hours active from 22:00 to 07:00 (Europe/London)',
    );
    expect(getAlertConfigSummarySuppressing(['Performance alerts', 'Storage alerts'])).toBe(
      '• Critical notifications held during quiet hours: Performance alerts, Storage alerts',
    );
    expect(getAlertConfigSummaryCooldown(15, 4)).toBe(
      '• 15 minute cooldown between alerts, max 4 alerts per hour',
    );
    expect(getAlertConfigSummaryGrouping(0.5, true, false)).toBe(
      '• Grouping alerts within 30 second windows by node',
    );
    expect(getAlertConfigSummaryGrouping(1, true, false)).toBe(
      '• Grouping alerts within 1 minute window by node',
    );
    expect([0, 0.5, 1, 100 / 60, 10].map(getAlertConfigGroupingWindowBadge)).toEqual([
      'Immediate',
      '30 sec',
      '1 min',
      '1 min 40 sec',
      '10 min',
    ]);
    expect([0.5, 1, 1.5].map(getAlertConfigGroupingWindowValueText)).toEqual([
      '30 seconds',
      '1 minute',
      '1 minute 30 seconds',
    ]);
    expect(getAlertConfigSummaryGrouping(10, true, false)).toBe(
      '• Grouping alerts within 10 minute windows by node',
    );
    expect(getAlertConfigRecoveryHelp()).toBe(
      'Sends on the same channels as live alerts to confirm when a condition clears.',
    );
    expect(getAlertConfigEscalationHelp()).toBe('Define escalation levels for unresolved alerts:');
    expect(getAlertConfigEscalationNotifyLabel('email')).toBe('Email');
    expect(getAlertConfigEscalationNotifyLabel('webhook')).toBe('Webhooks');
    expect(getAlertConfigEscalationNotifyLabel('apprise')).toBe('Apprise');
    expect(getAlertConfigEscalationNotifyLabel('all')).toBe('All channels');
    expect(getAlertConfigSummaryDelivery('apprise')).toBe(
      '• Initial and recovery notifications use Apprise',
    );
    expect(getAlertConfigSummaryRecoveryEnabled()).toBe(ALERT_CONFIG_SUMMARY_RECOVERY);
    expect(getAlertConfigSummaryEscalation(2)).toBe('• 2 escalation levels configured');
    expect(getAlertConfigSummaryAllDisabled()).toBe(
      '• All notification controls are disabled - alerts will be sent immediately',
    );
  });
  // AlertsConfigurationSurface stays mounted across Thresholds, Notifications,
  // and Schedule, preserving unsaved drafts across tabs and route narrowing.
  // Only leaving the configuration surface asks about unsaved edits.
  it('asks before leaving unsaved settings, not when switching alert configuration tabs or narrowing', () => {
    const page = '/alerts/thresholds/proxmox';
    expect(shouldConfirmAlertsLeave(`${page}?q=web`, page, true)).toBe(false);
    expect(shouldConfirmAlertsLeave(`${page}#backups`, page, true)).toBe(false);
    expect(shouldConfirmAlertsLeave('/alerts/thresholds/docker?q=web', page, true)).toBe(false);
    expect(
      shouldConfirmAlertsLeave('/alerts/thresholds/proxmox#pmg', '/alerts/notifications', true),
    ).toBe(false);
    expect(
      shouldConfirmAlertsLeave(
        '/alerts/thresholds/docker#dockerContainers',
        '/alerts/schedule',
        true,
      ),
    ).toBe(false);
    expect(shouldConfirmAlertsLeave('/alerts/overview', '/alerts/notifications', true)).toBe(true);
    expect(shouldConfirmAlertsLeave('/alerts/history', page, true)).toBe(true);
    expect(shouldConfirmAlertsLeave('/proxmox/overview', page, true)).toBe(true);
    expect(shouldConfirmAlertsLeave(-1, page, true)).toBe(true);

    // The webhook form is gone as soon as its tab closes, even for another configuration tab.
    const destinations = '/alerts/notifications';
    expect(shouldConfirmAlertsLeave('/settings', destinations, false, true)).toBe(true);
    expect(shouldConfirmAlertsLeave(page, destinations, false, true)).toBe(true);
    expect(shouldConfirmAlertsLeave(`${destinations}#webhooks`, destinations, false, true)).toBe(
      false,
    );
    expect(shouldConfirmAlertsLeave('/proxmox/overview', page, false)).toBe(false);
  });

  it('flags disabled initial delivery targets, escalation ordering issues, same-time quiet hours, and numeric clamping', () => {
    expect(getAlertInitialDeliveryWarning('email')).toBeNull();
    expect(getAlertInitialDeliveryWarning('email', [{ kind: 'email', enabled: true }])).toBeNull();
    expect(
      getAlertInitialDeliveryWarning('email', [
        { kind: 'email', enabled: false },
        { kind: 'webhook', enabled: true },
      ]),
    ).toMatchObject({
      canSwitchToAll: true,
      message: expect.stringContaining('Email is currently disabled'),
      summaryMessage: expect.stringContaining('currently disabled'),
    });
    expect(
      getAlertInitialDeliveryWarning('webhook', [{ kind: 'email', enabled: false }]),
    ).toMatchObject({
      canSwitchToAll: false,
      message: expect.stringContaining('No webhooks are currently enabled'),
    });
    expect(
      getAlertInitialDeliveryWarning('all', [{ kind: 'email', enabled: false }]),
    ).toMatchObject({
      canSwitchToAll: false,
      message: expect.stringContaining('No notification destinations are currently enabled'),
    });

    expect(getAlertEscalationOrderingIssue([{ after: 15 }, { after: 30 }])).toBeNull();
    expect(getAlertEscalationOrderingIssue([{ after: 30 }, { after: 15 }])).toMatchObject({
      kind: 'out-of-order',
      message: expect.stringContaining('skips earlier levels'),
    });
    expect(getAlertEscalationOrderingIssue([{ after: 15 }, { after: 15 }])).toMatchObject({
      kind: 'duplicate-delay',
      message: expect.stringContaining('share the same delay'),
    });

    expect(
      getQuietHoursSameTimeWarning({ enabled: false, start: '22:00', end: '22:00' }),
    ).toBeNull();
    expect(
      getQuietHoursSameTimeWarning({ enabled: true, start: '22:00', end: '07:00' }),
    ).toBeNull();
    expect(getQuietHoursSameTimeWarning({ enabled: true, start: '22:00', end: '22:00' })).toContain(
      'single minute',
    );

    expect(getAlertNumericClampNotice('Cooldown period', '15', 15, 5, 120, 'minutes')).toBeNull();
    expect(getAlertNumericClampNotice('Cooldown period', '1', 5, 5, 120, 'minutes')).toContain(
      'adjusted to 5 minutes (allowed: 5–120 minutes)',
    );
    expect(getAlertNumericClampNotice('Cooldown period', '', 5, 5, 120, 'minutes')).toContain(
      'restored to 5 minutes',
    );
  });

  it('classifies escalation level destination gaps and summarizes undeliverable or removed targets', () => {
    expect(ALERT_CONFIG_ESCALATION_DESTINATION_REMOVED).toBe('removed');
    expect(ALERT_CONFIG_ESCALATION_USE_ENABLED_LABEL).toBe('Use enabled destinations');
    expect(ALERT_CONFIG_ESCALATION_REMOVE_UNAVAILABLE_LABEL).toBe('Remove unavailable');

    const destinations = [
      { id: 'email', kind: 'email' as const, enabled: false },
      { id: 'apprise', kind: 'apprise' as const, enabled: true },
      { id: 'webhook:pager', kind: 'webhook' as const, enabled: true },
    ];

    expect(
      resolveEscalationLevelSelectedDestinationIds(
        { notify: 'all', destinationIds: ['webhook:pager', 'webhook:pager', 'email'] },
        destinations,
      ),
    ).toEqual(['webhook:pager', 'email']);

    expect(
      getAlertEscalationLevelDestinationIssue({ notify: 'webhook' }, [
        { id: 'email', kind: 'email', enabled: true },
      ]),
    ).toMatchObject({
      kind: 'no-matching-channel',
      canUseEnabledDestinations: true,
      canRemoveUnavailable: false,
      message: expect.stringContaining('No webhooks are currently configured'),
    });

    expect(
      getAlertEscalationLevelDestinationIssue(
        { notify: 'webhook', destinationIds: ['webhook:deleted'] },
        destinations,
      ),
    ).toMatchObject({
      kind: 'all-removed',
      removedIds: ['webhook:deleted'],
      canUseEnabledDestinations: true,
      canRemoveUnavailable: false,
    });

    expect(
      getAlertEscalationLevelDestinationIssue(
        { notify: 'all', destinationIds: ['email', 'webhook:deleted'] },
        destinations,
      ),
    ).toMatchObject({
      kind: 'all-disabled-or-removed',
      removedIds: ['webhook:deleted'],
      canUseEnabledDestinations: true,
      canRemoveUnavailable: false,
    });

    expect(
      getAlertEscalationLevelDestinationIssue(
        { notify: 'email', destinationIds: ['email'] },
        destinations,
      ),
    ).toMatchObject({
      kind: 'all-disabled',
      canUseEnabledDestinations: true,
      canRemoveUnavailable: false,
    });

    expect(
      getAlertEscalationLevelDestinationIssue(
        { notify: 'webhook', destinationIds: ['webhook:pager', 'webhook:deleted'] },
        destinations,
      ),
    ).toMatchObject({
      kind: 'has-removed',
      removedIds: ['webhook:deleted'],
      canUseEnabledDestinations: false,
      canRemoveUnavailable: true,
      message: 'This level still references 1 removed destination.',
    });

    expect(
      getAlertEscalationLevelDestinationIssue(
        { notify: 'webhook', destinationIds: ['webhook:pager'] },
        destinations,
      ),
    ).toBeNull();
    expect(getAlertEscalationLevelDestinationIssue({ notify: 'webhook' }, undefined)).toBeNull();

    expect(
      getAlertEscalationDestinationsSummaryIssues(
        [
          { notify: 'email', destinationIds: ['email'] },
          { notify: 'webhook', destinationIds: ['webhook:pager', 'webhook:deleted'] },
          { notify: 'webhook', destinationIds: ['webhook:gone'] },
        ],
        destinations,
      ),
    ).toEqual([
      '• Escalation levels 1 and 3 have no enabled destinations and will not send notifications.',
      '• Escalation level 2 still references a removed destination.',
    ]);

    expect(
      getAlertEscalationDestinationsSummaryIssues(
        [{ notify: 'email', destinationIds: ['email'] }],
        undefined,
      ),
    ).toEqual([]);
  });
});
