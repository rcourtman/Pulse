import { WebhookConfig, type WebhookConfigProps } from '@/components/Alerts/WebhookConfig';
import { SettingsPanel } from '@/components/shared/SettingsPanel';
import type { Webhook } from '@/api/notifications';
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
  canWrite?: boolean;
}

export function AlertWebhookDestinationsSection(props: AlertWebhookDestinationsSectionProps) {
  return (
    <SettingsPanel
      id="webhook-notifications"
      title={getAlertWebhooksSectionTitle()}
      description={getAlertWebhooksSectionDescription()}
      action={
        <span class="whitespace-nowrap text-xs text-muted">{props.webhooks.length} configured</span>
      }
      class="min-w-0 scroll-mt-24"
      bodyClass="space-y-4"
    >
      <WebhookConfig
        webhooks={props.webhooks}
        onAdd={props.addWebhook}
        onUpdate={props.updateWebhook}
        onDelete={props.deleteWebhook}
        onTest={props.testWebhook}
        testing={props.testingWebhook}
        canWrite={props.canWrite}
      />
    </SettingsPanel>
  );
}
