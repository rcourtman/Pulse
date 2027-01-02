import { describe, expect, it } from 'vitest';

import type { AlertConfig } from '@/types/alerts';
import {
  buildAlertsConfigurationPayload,
  readAlertsConfigurationSnapshot,
} from '../alertsConfigurationModel';

describe('alert settings the page does not show', () => {
  // The server also reads a delay for every resource ("all") and one for
  // Proxmox disks. The page only passes delays through, but its save replaces
  // the stored set, so a delay left out would be lost.
  it('sends back every saved delay', () => {
    const timeThresholds = { guest: 30, all: 60, 'proxmox-disk': 90 };
    const { alertConfig } = buildAlertsConfigurationPayload({
      snapshot: readAlertsConfigurationSnapshot({ timeThresholds } as unknown as AlertConfig),
      rawOverridesConfig: {},
    });
    expect(alertConfig?.timeThresholds).toMatchObject(timeThresholds);
  });

  // The server keeps what a save leaves out. Guards against the page sending
  // its own values and undoing ones set in the config file or through the API.
  it('never sends its own value for a setting it does not read', () => {
    const { alertConfig } = buildAlertsConfigurationPayload({
      snapshot: readAlertsConfigurationSnapshot({
        minimumDelta: 4,
        suppressionWindow: 20,
        hysteresisMargin: 9,
      } as unknown as AlertConfig),
      rawOverridesConfig: {},
    });
    const saved = { minimumDelta: 4, suppressionWindow: 20, hysteresisMargin: 9, ...alertConfig };
    expect(saved).toMatchObject({ minimumDelta: 4, suppressionWindow: 20, hysteresisMargin: 9 });
  });
});
