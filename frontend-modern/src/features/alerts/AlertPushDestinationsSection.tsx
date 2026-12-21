import { Show } from 'solid-js';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import { sessionCanReadSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  sessionCanReadRelaySettings,
  sessionSettingsCapabilities,
} from '@/stores/sessionSettingsCapabilities';
import {
  ALERT_DESTINATIONS_PUSH_MINIMUM_SEVERITY_HELP,
  ALERT_DESTINATIONS_PUSH_PANEL_DESCRIPTION,
  ALERT_DESTINATIONS_PUSH_PANEL_TITLE,
  ALERT_DESTINATIONS_PUSH_READY_MESSAGE,
  ALERT_DESTINATIONS_PUSH_SETUP_LINK_LABEL,
} from '@/utils/alertDestinationsPresentation';
import { DestinationSeveritySelect } from '@/components/Alerts/DestinationSeveritySelect';

interface AlertPushDestinationsSectionProps {
  relayLicensed: boolean;
  minimumSeverity?: 'all' | 'critical';
  onMinimumSeverityChange?: (value: 'all' | 'critical') => void;
  canWrite?: boolean;
}

// Pulse Mobile is being retired on 31 March 2027 and is no longer sold, so the
// panel only appears on instances that already have it; there is no upsell.
export function AlertPushDestinationsSection(props: AlertPushDestinationsSectionProps) {
  const canWrite = () => props.canWrite !== false;
  // /settings/system-relay requires settings:read + relayRead and is unavailable in read-only mode.
  const canOpenRelaySettings = () =>
    !presentationPolicyIsReadOnly() &&
    sessionCanReadSettings() &&
    (sessionSettingsCapabilities() === null || sessionCanReadRelaySettings());

  return (
    <Show when={props.relayLicensed}>
      <SettingsPanel
        title={ALERT_DESTINATIONS_PUSH_PANEL_TITLE}
        description={ALERT_DESTINATIONS_PUSH_PANEL_DESCRIPTION}
        class="min-w-0"
        bodyClass=""
      >
        <div class="flex flex-col gap-4">
          <p class="text-sm text-muted">{ALERT_DESTINATIONS_PUSH_READY_MESSAGE}</p>
          <DestinationSeveritySelect
            id="alert-push-minimum-severity"
            value={props.minimumSeverity ?? 'all'}
            includeWarning={false}
            disabled={!canWrite()}
            onChange={(value) => {
              if (!canWrite()) return;
              props.onMinimumSeverityChange?.(value === 'critical' ? 'critical' : 'all');
            }}
            help={ALERT_DESTINATIONS_PUSH_MINIMUM_SEVERITY_HELP}
          />
          <Show when={canOpenRelaySettings()}>
            <a
              href="/settings/system-relay"
              class="inline-flex min-h-11 w-fit items-center rounded-xs text-sm font-medium text-blue-700 hover:underline focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500 sm:min-h-0 dark:text-blue-300"
            >
              {ALERT_DESTINATIONS_PUSH_SETUP_LINK_LABEL} →
            </a>
          </Show>
        </div>
      </SettingsPanel>
    </Show>
  );
}
