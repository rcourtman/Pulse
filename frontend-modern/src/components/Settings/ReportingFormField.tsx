import { createUniqueId, type JSX } from 'solid-js';
import { formField, formHelpText, formLabel } from '@/components/shared/Form';

interface FormFieldProps {
  label: string;
  helpText?: string;
  children: JSX.Element;
}

export function ReportingFormField(props: FormFieldProps) {
  const helpId = createUniqueId();
  return (
    <div
      class={formField}
      role="group"
      aria-label={props.label}
      aria-describedby={props.helpText ? helpId : undefined}
    >
      <span class={formLabel}>{props.label}</span>
      {props.children}
      {props.helpText && (
        <span id={helpId} class={formHelpText}>
          {props.helpText}
        </span>
      )}
    </div>
  );
}
