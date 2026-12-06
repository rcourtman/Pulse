import { describe, expect, it } from 'vitest';
import {
  ALERT_CONFIG_SUMMARY_GROUPING_IMMEDIATE,
  ALERT_CONFIG_SUMMARY_GROUPING_PREFIX,
  formatAlertQuietHoursDays,
  getAlertConfigGroupingWindowBadge,
  getAlertConfigGroupingWindowValueText,
  getAlertConfigSummaryEscalation,
  getAlertConfigSummaryGrouping,
  getAlertConfigSummaryQuietHours,
} from '@/utils/alertConfigPresentation';

const GROUPING_PREFIX = ALERT_CONFIG_SUMMARY_GROUPING_PREFIX;

describe('alertConfigPresentation — branch coverage (branchcov2)', () => {
  describe('getAlertConfigSummaryGrouping', () => {
    it('reports immediate delivery when the grouping window is 0 minutes', () => {
      expect(getAlertConfigSummaryGrouping(0, false, false)).toBe(
        ALERT_CONFIG_SUMMARY_GROUPING_IMMEDIATE,
      );
      expect(getAlertConfigSummaryGrouping(0, true, true)).toBe(
        ALERT_CONFIG_SUMMARY_GROUPING_IMMEDIATE,
      );
      expect(getAlertConfigGroupingWindowBadge(0)).toBe('Immediate');
      expect(getAlertConfigGroupingWindowValueText(0)).toBe('0 minutes (send immediately)');
    });

    it('emits the bare-window arm when neither flag is set (groupingTargets falsy)', () => {
      expect(getAlertConfigSummaryGrouping(15, false, false)).toBe(
        `${GROUPING_PREFIX} 15 minute windows`,
      );
    });

    it('uses only "workload" when byNode is false and byGuest is true', () => {
      expect(getAlertConfigSummaryGrouping(5, false, true)).toBe(
        `${GROUPING_PREFIX} 5 minute windows by workload`,
      );
    });

    it('uses only "node" when byNode is true and byGuest is false', () => {
      expect(getAlertConfigSummaryGrouping(30, true, false)).toBe(
        `${GROUPING_PREFIX} 30 minute windows by node`,
      );
    });

    it('joins both targets with " and " when both flags are true', () => {
      expect(getAlertConfigSummaryGrouping(10, true, true)).toBe(
        `${GROUPING_PREFIX} 10 minute windows by node and workload`,
      );
    });

    it('uses singular minute wording for 1-minute windows and plural for multi-minute windows', () => {
      expect(getAlertConfigSummaryGrouping(1, true, true)).toBe(
        `${GROUPING_PREFIX} 1 minute window by node and workload`,
      );
      expect(getAlertConfigGroupingWindowBadge(1)).toBe('1 min');
      expect(getAlertConfigGroupingWindowValueText(1)).toBe('1 minute');
      expect(getAlertConfigGroupingWindowValueText(12)).toBe('12 minutes');
      expect(getAlertConfigSummaryGrouping(120, false, false)).toContain('120 minute windows');
    });
  });

  describe('formatAlertQuietHoursDays and getAlertConfigSummaryQuietHours', () => {
    it('formats every-day, weekday, weekend, custom, and empty day sets', () => {
      expect(formatAlertQuietHoursDays(undefined)).toBeNull();
      expect(
        formatAlertQuietHoursDays({
          monday: false,
          tuesday: false,
          wednesday: false,
          thursday: false,
          friday: false,
          saturday: false,
          sunday: false,
        }),
      ).toBeNull();
      expect(
        formatAlertQuietHoursDays({
          monday: true,
          tuesday: true,
          wednesday: true,
          thursday: true,
          friday: true,
          saturday: true,
          sunday: true,
        }),
      ).toBe('Every day');
      expect(
        formatAlertQuietHoursDays({
          monday: true,
          tuesday: true,
          wednesday: true,
          thursday: true,
          friday: true,
          saturday: false,
          sunday: false,
        }),
      ).toBe('Weekdays (Mon–Fri)');
      expect(
        formatAlertQuietHoursDays({
          monday: false,
          tuesday: false,
          wednesday: false,
          thursday: false,
          friday: false,
          saturday: true,
          sunday: true,
        }),
      ).toBe('Weekends (Sat–Sun)');
      expect(
        formatAlertQuietHoursDays({
          monday: true,
          tuesday: false,
          wednesday: true,
          thursday: false,
          friday: true,
          saturday: false,
          sunday: false,
        }),
      ).toBe('Mon, Wed, Fri');
      expect(getAlertConfigSummaryQuietHours('22:00', '07:00', 'UTC', 'Mon, Wed, Fri')).toBe(
        '• Quiet hours active from 22:00 to 07:00 (UTC) · Mon, Wed, Fri',
      );
    });
  });

  describe('getAlertConfigSummaryEscalation', () => {
    it('uses the singular "level" form when exactly one level is configured', () => {
      expect(getAlertConfigSummaryEscalation(1)).toBe('• 1 escalation level configured');
    });

    it('uses the plural "levels" form for counts other than 1', () => {
      expect(getAlertConfigSummaryEscalation(0)).toBe('• 0 escalation levels configured');
      expect(getAlertConfigSummaryEscalation(2)).toBe('• 2 escalation levels configured');
      expect(getAlertConfigSummaryEscalation(5)).toBe('• 5 escalation levels configured');
    });

    it('includes level delays and critical repeat intervals when provided', () => {
      expect(
        getAlertConfigSummaryEscalation(2, {
          delaysMinutes: [15, 45],
          repeatCritical: true,
          repeatEvery: 30,
        }),
      ).toBe(
        '• 2 escalation levels configured (after 15 min, 45 min) · repeats critical every 30 min until acknowledged',
      );
      expect(
        getAlertConfigSummaryEscalation(1, {
          delaysMinutes: [20],
          repeatCritical: false,
          repeatEvery: 30,
        }),
      ).toBe('• 1 escalation level configured (after 20 min)');
    });
  });
});
