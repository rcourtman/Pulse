import { Show } from 'solid-js';
import { WebhookConfig, type WebhookConfigProps } from '@/components/Alerts/WebhookConfig';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import type { Webhook } from '@/api/notifications';
import type { AlertDestinationTestResult } from '@/utils/alertDestinationsPresentation';
import {
  getAlertWebhooksSectionDescription,
  getAlertWebhooksSectionTitle,
} from '@/utils/alertWebhookPresentation';

interface AlertWebhookDestinationsSectionProps {
  webhooks: Webhook[];
  addWebhook: WebhookConfigProps['onAdd'];
  updateWebhook: WebhookConfigProps['onUpdate'];
  deleteWebhook: WebhookConfigProps['onDelete'];
  testWebhook: (webhookId: string, webhookData?: Omit<Webhook, 'id'>) => void;
  testingWebhook: string | null;
  testResults?: Record<string, AlertDestinationTestResult>;
  onDismissTestResult?: (webhookId: string) => void;
  onWebhookDraftEdited?: (webhookId: string) => void;
  canWrite?: boolean;
}

export function AlertWebhookDestinationsSection(props: AlertWebhookDestinationsSectionProps) {
  return (
    <SettingsPanel
      id="webhook-notifications"
      title={getAlertWebhooksSectionTitle()}
      class="min-w-0 scroll-mt-24"
      bodyClass="space-y-4"
    >
      <Show when={props.webhooks.length === 0}>
        <p class="text-sm text-muted">
          {props.canWrite === false
            ? 'No webhooks configured.'
            : getAlertWebhooksSectionDescription()}
        </p>
      </Show>
      <WebhookConfig
        webhooks={props.webhooks}
        onAdd={props.addWebhook}
        onUpdate={props.updateWebhook}
        onDelete={props.deleteWebhook}
        onTest={props.testWebhook}
        testing={props.testingWebhook}
        testResults={props.testResults}
        onDismissTestResult={props.onDismissTestResult}
        onDraftEdited={props.onWebhookDraftEdited}
        canWrite={props.canWrite}
      />
    </SettingsPanel>
  );
}
