import {
  toNotificationMinimumSeverity,
  type NotificationMinimumSeverity,
} from '@/utils/notificationMinimumSeverity';
import { controlClass, formControl } from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import {
  ALERT_DESTINATION_ALL_SEVERITIES_LABEL,
  ALERT_DESTINATION_CRITICAL_ONLY_LABEL,
  ALERT_DESTINATION_MINIMUM_SEVERITY_HELP,
  ALERT_DESTINATION_MINIMUM_SEVERITY_LABEL,
  ALERT_DESTINATION_WARNING_AND_CRITICAL_LABEL,
  ALERT_DESTINATION_WARNING_ONLY_LABEL,
} from '@/utils/alertDestinationsPresentation';

interface DestinationSeveritySelectProps {
  id: string;
  value: NotificationMinimumSeverity;
  onChange: (value: NotificationMinimumSeverity) => void;
  compact?: boolean;
  help?: string;
  includeWarning?: boolean;
  disabled?: boolean;
}

export function DestinationSeveritySelect(props: DestinationSeveritySelectProps) {
  return (
    <FormSelect
      id={props.id}
      label={ALERT_DESTINATION_MINIMUM_SEVERITY_LABEL}
      labelClass={props.compact ? undefined : 'text-xs uppercase tracking-[0.08em]'}
      value={props.value}
      disabled={props.disabled}
      onChange={(event) => {
        props.onChange(toNotificationMinimumSeverity(event.currentTarget.value));
      }}
      selectBaseClass={props.compact ? controlClass('px-2 py-1.5') : formControl}
      help={props.help ?? ALERT_DESTINATION_MINIMUM_SEVERITY_HELP}
    >
      <option value="all">{ALERT_DESTINATION_ALL_SEVERITIES_LABEL}</option>
      {props.includeWarning !== false ? (
        <>
          <option value="warning">{ALERT_DESTINATION_WARNING_AND_CRITICAL_LABEL}</option>
          <option value="warning-only">{ALERT_DESTINATION_WARNING_ONLY_LABEL}</option>
        </>
      ) : null}
      <option value="critical">{ALERT_DESTINATION_CRITICAL_ONLY_LABEL}</option>
    </FormSelect>
  );
}
