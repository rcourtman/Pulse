import type { HelpContent } from './types';
import { getShippedDocUrl } from '@/utils/docsLinks';

const ALERT_DELAY_DOC_URL = `${getShippedDocUrl('ALERTING.md')}#wait-before-a-cpu-or-memory-alert-fires`;

/**
 * Help content for alert-related features
 */
export const alertsHelpContent: HelpContent[] = [
  {
    id: 'alerts.thresholds.delay',
    title: 'Alert Delay (seconds)',
    description:
      'How long a reading must stay above its trigger before a new alert fires. ' +
      'It filters short bursts, such as CPU spikes during backups or cron jobs.\n\n' +
      'A value in the Global Defaults row applies to every resource of this type ' +
      'that has no delay of its own. VMs, containers and Docker containers share one ' +
      'delay. An empty field uses the delay shown in grey. Unless you change it, that is ' +
      '300 (5 minutes) for CPU, memory and temperature, and 5 for everything else.\n\n' +
      'An open CPU, memory or temperature alert clears only after the reading has ' +
      'stayed at or below its clear value for the same delay. Memory at the critical ' +
      'level (10 above the trigger) alerts without waiting.',
    examples: [
      '900 - wait 15 minutes, for short CPU or memory bursts',
      '0 - alert on the first reading above the trigger',
    ],
    docUrl: ALERT_DELAY_DOC_URL,
    addedInVersion: 'v4.0.0',
  },
  {
    id: 'alerts.thresholds.hysteresis',
    title: 'Trigger & Clear Thresholds',
    description:
      'Hysteresis prevents alert flapping when metrics hover near a threshold.\n\n' +
      'The "trigger" threshold fires the alert (e.g., CPU > 90%).\n' +
      'The "clear" threshold resolves it (e.g., CPU < 85%).\n\n' +
      'This gap prevents rapid on/off cycling when values oscillate around the threshold.',
    examples: [
      'Trigger: 90%, Clear: 85% - 5% gap prevents flapping',
      'Trigger: 95%, Clear: 90% - Tighter gap, more responsive',
    ],
    addedInVersion: 'v4.0.0',
  },
];
