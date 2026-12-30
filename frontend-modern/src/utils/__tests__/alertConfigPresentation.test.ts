import { describe, expect, it } from 'vitest';
import {
  shouldConfirmAlertsLeave,
  ALERT_CONFIG_COOLDOWN_MAX_ALERTS_LABEL,
  ALERT_CONFIG_COOLDOWN_PERIOD_LABEL,
  ALERT_CONFIG_COOLDOWN_TITLE,
  ALERT_CONFIG_DELIVERY_OPEN_NOTIFICATIONS_LABEL,
  ALERT_CONFIG_ESCALATION_REMOVE_UNAVAILABLE_LABEL,
  ALERT_CONFIG_ESCALATION_USE_ENABLED_LABEL,
  ALERT_CONFIG_DISCARDED_SUCCESS,
  ALERT_CONFIG_LOADING,
  ALERT_CONFIG_LOAD_ERROR,
  ALERT_CONFIG_RELOAD_FAILURE,
  ALERT_CONFIG_RELOAD_LABEL,
  ALERT_CONFIG_RECOVERY_TITLE,
  ALERT_CONFIG_SAVE_FAILURE,
  ALERT_CONFIG_UNSAVED_CHANGES,
  getAlertConfigDiscardLabel,
  getAlertConfigEscalationNotifyLabel,
  getAlertConfigLeaveConfirmation,
  getAlertConfigSaveChangesLabel,
  getAlertConfigSaveSuccess,
  getAlertConfigGroupingWindowBadge,
  getAlertConfigGroupingWindowValueText,
  getAlertConfigToggleStatusLabel,
  getAlertEscalationLevelDestinationIssue,
  getAlertEscalationOrderingIssue,
  getAlertInitialDeliveryWarning,
  getAlertNumericClampNotice,
  getQuietHoursSameTimeWarning,
  resolveEscalationLevelSelectedDestinationIds,
} from '@/utils/alertConfigPresentation';

describe('alertConfigPresentation', () => {
  it('explains that a failed saved-settings read is not an editable default configuration', () => {
    expect(ALERT_CONFIG_LOAD_ERROR).toBe(
      'Saved alert settings could not be loaded. Reload them before editing or saving.',
    );
    expect(ALERT_CONFIG_LOADING).toBe('Loading saved alert settings…');
    expect(ALERT_CONFIG_RELOAD_LABEL).toBe('Reload settings');
  });

  it('distinguishes a pending save from accepted settings with newer unsaved edits', () => {
    expect(getAlertConfigSaveChangesLabel(true)).toBe('Saving…');
    expect(getAlertConfigSaveChangesLabel(false)).toBe('Save Changes');
    expect(getAlertConfigSaveSuccess(true)).toBe(
      'Settings from this save were accepted. Your newer changes are still unsaved.',
    );
    expect(getAlertConfigSaveSuccess(false)).toBe('Configuration saved successfully!');
  });

  it('returns canonical alert config shell vocabulary and formatters', () => {
    expect(ALERT_CONFIG_UNSAVED_CHANGES).toBe('You have unsaved changes');
    expect(ALERT_CONFIG_COOLDOWN_TITLE).toBe('Alert cooldown');
    expect(ALERT_CONFIG_COOLDOWN_PERIOD_LABEL).toBe('Cooldown period');
    expect(ALERT_CONFIG_COOLDOWN_MAX_ALERTS_LABEL).toBe('Max alerts / hour');
    expect(ALERT_CONFIG_RECOVERY_TITLE).toBe('Recovery notifications');
    expect(ALERT_CONFIG_DELIVERY_OPEN_NOTIFICATIONS_LABEL).toBe('Open Notifications');
    expect(ALERT_CONFIG_DISCARDED_SUCCESS).toBe('Changes discarded');
    expect(ALERT_CONFIG_RELOAD_FAILURE).toBe('Failed to reload configuration');
    expect(ALERT_CONFIG_SAVE_FAILURE).toBe('Failed to save configuration');
    expect(getAlertConfigSaveChangesLabel()).toBe('Save Changes');
    expect(getAlertConfigSaveSuccess()).toBe('Configuration saved successfully!');
    expect(getAlertConfigDiscardLabel(false)).toBe('Discard');
    expect(getAlertConfigDiscardLabel(true)).toBe('Discarding...');
    expect(getAlertConfigLeaveConfirmation()).toBe(
      'You have unsaved changes that will be lost. Discard changes and leave?',
    );
    expect(getAlertConfigToggleStatusLabel(true)).toBe('Enabled');
    expect(getAlertConfigToggleStatusLabel(false)).toBe('Disabled');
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
    expect(getAlertConfigEscalationNotifyLabel('email')).toBe('Email');
    expect(getAlertConfigEscalationNotifyLabel('webhook')).toBe('Webhooks');
    expect(getAlertConfigEscalationNotifyLabel('apprise')).toBe('Apprise');
    expect(getAlertConfigEscalationNotifyLabel('all')).toBe('All channels');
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
  });
});
