import { createEffect, createSignal, For, Show, untrack } from 'solid-js';

import type { EmailProvider } from '@/api/notifications';
import { controlClass, formField, formHelpText, labelClass } from '@/components/shared/Form';
import { FormSelect } from '@/components/shared/FormSelect';
import {
  ALERT_EMAIL_FROM_ADDRESS_PLACEHOLDER,
  ALERT_EMAIL_PASSWORD_LABEL,
  ALERT_EMAIL_PROVIDER_LABEL,
  ALERT_EMAIL_SECURITY_LABEL,
  ALERT_EMAIL_SECURITY_NONE_LABEL,
  ALERT_EMAIL_SECURITY_STARTTLS_LABEL,
  ALERT_EMAIL_SECURITY_TLS_LABEL,
  ALERT_EMAIL_SMTP_PORT_LABEL,
  ALERT_EMAIL_SMTP_SERVER_LABEL,
  ALERT_EMAIL_SMTP_SERVER_PLACEHOLDER,
  ALERT_EMAIL_USERNAME_LABEL,
  getAlertEmailPasswordHint,
  getAlertEmailUsernamePlaceholder,
  parseAlertEmailRecipients,
  resolveAlertEmailProviderChangeUsername,
} from '@/utils/alertEmailPresentation';

import type { UIEmailConfig } from '../types';

const securityOf = (config: UIEmailConfig) =>
  config.tls ? 'tls' : config.startTLS ? 'starttls' : 'none';

export function EmailSetupFields(props: {
  config: UIEmailConfig;
  providers: EmailProvider[];
  onChange: (config: UIEmailConfig) => void;
}) {
  const [toText, setToText] = createSignal(props.config.to.join(', '));
  createEffect(() => {
    const parsed = parseAlertEmailRecipients(untrack(toText));
    const next = props.config.to;
    if (parsed.length !== next.length || parsed.some((item, index) => item !== next[index])) {
      setToText(next.join(', '));
    }
  });
  const provider = () => props.providers.find((item) => item.name === props.config.provider);
  const change = (patch: Partial<UIEmailConfig>) => props.onChange({ ...props.config, ...patch });
  const chooseProvider = (name: string) => {
    const next = props.providers.find((item) => item.name === name);
    const username = resolveAlertEmailProviderChangeUsername(
      next?.name ?? '',
      props.config.provider,
      props.config.username,
    );
    if (!next) return change({ provider: '', username });
    change({
      provider: next.name,
      server: next.smtpHost,
      port: next.smtpPort,
      tls: next.tls,
      startTLS: next.startTLS,
      username,
    });
  };
  // Known providers bring their own server, so only the others have to type one.
  const needsServer = () => !provider()?.smtpHost;
  const passwordHint = () => getAlertEmailPasswordHint(props.config);

  return (
    <>
      <FormSelect
        id="alert-setup-email-provider"
        label={ALERT_EMAIL_PROVIDER_LABEL}
        value={props.config.provider}
        onChange={(event) => chooseProvider(event.currentTarget.value)}
      >
        <option value="">Another mail server</option>
        <For each={props.providers.filter((item) => item.smtpHost)}>
          {(item) => <option value={item.name}>{item.name}</option>}
        </For>
      </FormSelect>
      <Show when={provider()?.instructions}>
        {(instructions) => (
          <details class="text-sm">
            <summary class="min-h-11 cursor-pointer py-2.5 font-medium text-blue-700 sm:min-h-0 sm:py-0 dark:text-blue-300">
              How to set up {provider()?.name}
            </summary>
            <p class="mt-1 whitespace-pre-line break-words text-muted">{instructions()}</p>
          </details>
        )}
      </Show>
      <Show when={needsServer()}>
        <div class={formField}>
          <label for="alert-setup-email-server" class={labelClass()}>
            {ALERT_EMAIL_SMTP_SERVER_LABEL}
          </label>
          <input
            id="alert-setup-email-server"
            type="text"
            class={controlClass()}
            placeholder={ALERT_EMAIL_SMTP_SERVER_PLACEHOLDER}
            value={props.config.server}
            onInput={(event) => change({ server: event.currentTarget.value })}
          />
        </div>
        <div class="grid grid-cols-2 gap-3">
          <div class={formField}>
            <label for="alert-setup-email-port" class={labelClass()}>
              {ALERT_EMAIL_SMTP_PORT_LABEL}
            </label>
            <input
              id="alert-setup-email-port"
              type="number"
              min="1"
              max="65535"
              class={controlClass()}
              value={props.config.port || ''}
              onInput={(event) => {
                const parsed = Number.parseInt(event.currentTarget.value, 10);
                change({ port: Number.isNaN(parsed) ? 0 : parsed });
              }}
            />
          </div>
          <FormSelect
            id="alert-setup-email-security"
            label={ALERT_EMAIL_SECURITY_LABEL}
            value={securityOf(props.config)}
            onChange={(event) =>
              change({
                tls: event.currentTarget.value === 'tls',
                startTLS: event.currentTarget.value === 'starttls',
              })
            }
          >
            <option value="starttls">{ALERT_EMAIL_SECURITY_STARTTLS_LABEL}</option>
            <option value="tls">{ALERT_EMAIL_SECURITY_TLS_LABEL}</option>
            <option value="none">{ALERT_EMAIL_SECURITY_NONE_LABEL}</option>
          </FormSelect>
        </div>
      </Show>
      <div class={formField}>
        <label for="alert-setup-email-username" class={labelClass()}>
          {ALERT_EMAIL_USERNAME_LABEL}
        </label>
        <input
          id="alert-setup-email-username"
          type="text"
          autocomplete="off"
          class={controlClass()}
          placeholder={getAlertEmailUsernamePlaceholder(props.config.provider)}
          value={props.config.username}
          onInput={(event) => change({ username: event.currentTarget.value })}
        />
      </div>
      <div class={formField}>
        <label for="alert-setup-email-password" class={labelClass()}>
          {ALERT_EMAIL_PASSWORD_LABEL}
        </label>
        <input
          id="alert-setup-email-password"
          type="password"
          autocomplete="new-password"
          class={controlClass()}
          aria-describedby={passwordHint() ? 'alert-setup-email-password-hint' : undefined}
          value={props.config.password}
          onInput={(event) => change({ password: event.currentTarget.value })}
        />
        <Show when={passwordHint()}>
          <p id="alert-setup-email-password-hint" class={formHelpText}>
            {passwordHint()}
          </p>
        </Show>
      </div>
      <div class={formField}>
        <label for="alert-setup-email-from" class={labelClass()}>
          Send from
        </label>
        <input
          id="alert-setup-email-from"
          type="text"
          inputMode="email"
          class={controlClass()}
          placeholder={ALERT_EMAIL_FROM_ADDRESS_PLACEHOLDER}
          value={props.config.from}
          onInput={(event) => change({ from: event.currentTarget.value })}
        />
      </div>
      <div class={formField}>
        <label for="alert-setup-email-to" class={labelClass()}>
          Send to
        </label>
        <input
          id="alert-setup-email-to"
          type="text"
          inputMode="email"
          class={controlClass()}
          aria-describedby="alert-setup-email-to-help"
          value={toText()}
          onInput={(event) => {
            const { value } = event.currentTarget;
            setToText(value);
            change({ to: parseAlertEmailRecipients(value) });
          }}
        />
        <p id="alert-setup-email-to-help" class={formHelpText}>
          Leave empty to send to the address above. Separate several with commas.
        </p>
      </div>
    </>
  );
}
