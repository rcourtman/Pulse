import { Show, createEffect, createSignal, createUniqueId, on } from 'solid-js';

import { EmailProviderSelect } from '@/components/Alerts/EmailProviderSelect';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import { Toggle } from '@/components/shared/Toggle';
import type { UIEmailConfig } from './types';
import { AlertDestinationOffSummary } from './AlertDestinationOffSummary';
import {
  ALERT_DESTINATIONS_EMAIL_OFF_MESSAGE,
  ALERT_DESTINATIONS_EMAIL_PANEL_TITLE,
  getAlertDestinationsStatusLabel,
  type AlertDestinationTestResult,
} from '@/utils/alertDestinationsPresentation';

interface AlertEmailDestinationsSectionProps {
  config: UIEmailConfig;
  setConfig: (config: UIEmailConfig) => void;
  setHasUnsavedChanges: (value: boolean) => void;
  onTest: () => void;
  testing: boolean;
  testResult?: AlertDestinationTestResult | null;
  onDismissTestResult?: () => void;
  canWrite?: boolean;
  revealRequest?: number;
}

export function AlertEmailDestinationsSection(props: AlertEmailDestinationsSectionProps) {
  const canWrite = () => props.canWrite !== false;
  const titleId = `alert-email-destinations-${createUniqueId()}-title`;
  const [showSettings, setShowSettings] = createSignal(false);
  let settingsRegion: HTMLDivElement | undefined;
  createEffect(
    on(
      () => props.revealRequest,
      (request) => {
        if (request) setShowSettings(true);
      },
      { defer: true },
    ),
  );
  // The summary's button unmounts as the form renders, so hand keyboard focus
  // to the first revealed control instead of dropping it on the document.
  const revealSettings = () => {
    setShowSettings(true);
    settingsRegion?.querySelector<HTMLElement>('input, select, textarea, button')?.focus();
  };

  return (
    <SettingsPanel
      id="email-notifications"
      titleId={titleId}
      title={ALERT_DESTINATIONS_EMAIL_PANEL_TITLE}
      action={
        <Toggle
          checked={props.config.enabled}
          disabled={!canWrite()}
          onChange={(event) => {
            if (!canWrite()) return;
            props.setConfig({
              ...props.config,
              enabled: event.currentTarget.checked,
            });
            props.setHasUnsavedChanges(true);
          }}
          containerClass="sm:self-start"
          ariaLabelledBy={titleId}
          label={
            <span class="text-xs font-medium text-muted">
              {getAlertDestinationsStatusLabel(props.config.enabled)}
            </span>
          }
        />
      }
      class="min-w-0 scroll-mt-24"
      bodyClass=""
    >
      <Show
        when={props.config.enabled || showSettings()}
        fallback={
          <AlertDestinationOffSummary
            message={ALERT_DESTINATIONS_EMAIL_OFF_MESSAGE}
            onShowSettings={revealSettings}
          />
        }
      >
        <div ref={settingsRegion}>
          <EmailProviderSelect
            config={props.config}
            canWrite={canWrite()}
            onChange={(config) => {
              if (!canWrite()) return;
              props.setConfig(config);
              props.setHasUnsavedChanges(true);
            }}
            onTest={props.onTest}
            testing={props.testing}
            testResult={props.testResult}
            onDismissTestResult={props.onDismissTestResult}
          />
        </div>
      </Show>
    </SettingsPanel>
  );
}
