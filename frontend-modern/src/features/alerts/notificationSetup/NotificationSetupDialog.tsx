import { For, Match, Show, Switch, createSignal, onCleanup, onMount } from 'solid-js';
import { A } from '@solidjs/router';
import CheckCircle2Icon from 'lucide-solid/icons/check-circle-2';
import X from 'lucide-solid/icons/x';

import { NotificationsAPI, type EmailProvider } from '@/api/notifications';
import {
  AlertDestinationTestResultBanner,
  createDestinationTestFocus,
} from '@/components/Alerts/AlertDestinationTestResultBanner';
import { Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { controlClass, formField, formHelpText, labelClass } from '@/components/shared/Form';
import { useAlertsActivation } from '@/stores/alertsActivation';
import { eventBus } from '@/stores/events';
import {
  beginAlertDestinationTest,
  getAlertDestinationSeverityLabel,
  getAlertEmailTestGuidance,
  type AlertDestinationTestResult,
  getWebhookSaveRefusal,
} from '@/utils/alertDestinationsPresentation';
import { getAlertEmailBlockingIssue } from '@/utils/alertEmailPresentation';
import { getAPIWriteRefusalReason } from '@/utils/apiAccessError';
import { sessionCanReadSystemSettings } from '@/stores/sessionSettingsCapabilities';
import { getOrgID } from '@/utils/apiClient';
import type { NotificationMinimumSeverity } from '@/utils/notificationMinimumSeverity';
import { logger } from '@/utils/logger';

import { buildEmailConfigPayload, normalizeEmailConfigFromAPI } from '../alertDestinationsModel';
import type { UIEmailConfig } from '../types';
import { EmailSetupFields } from './EmailSetupFields';
import {
  SETUP_SERVICES,
  buildSetupWebhook,
  canSetUpNotifications,
  initialValues,
  webhookSetupIssue,
  type SetupService,
} from './notificationSetupModel';

type Place = SetupService | 'email' | 'existing';
type Step = 'place' | 'connect' | 'turn-on' | 'done';

const STEP_NUMBER: Record<Step, number> = { place: 1, connect: 2, 'turn-on': 3, done: 3 };
const LINK_CLASS = 'font-medium text-blue-700 hover:underline dark:text-blue-300';
const CHOICE_CLASS =
  'flex min-h-11 items-center rounded-md border border-border bg-surface px-3 py-2.5 text-left text-sm font-medium text-base-content hover:bg-surface-hover focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-blue-500';
const UNCONFIRMED =
  'Pulse could not confirm the save. Check Notifications to avoid adding it twice.';

/** Picks where alerts go, proves it with a test, then turns them on. Nothing is saved before that. */
export function NotificationSetupDialog(props: { openAlerts: number; onClose: () => void }) {
  const activation = useAlertsActivation();
  const [step, setStep] = createSignal<Step>('place');
  const [place, setPlace] = createSignal<Place>();
  const [values, setValues] = createSignal<Record<string, string>>({});
  const [email, setEmail] = createSignal<UIEmailConfig>();
  const [providers, setProviders] = createSignal<EmailProvider[]>([]);
  const [existingCount, setExistingCount] = createSignal(0);
  const [severity, setSeverity] = createSignal<NotificationMinimumSeverity>('all');
  const [busy, setBusy] = createSignal(false);
  const [saved, setSaved] = createSignal(false);
  const [testResult, setTestResult] = createSignal<AlertDestinationTestResult>();
  const testFocus = createDestinationTestFocus(busy);
  let pendingTest: ReturnType<typeof beginAlertDestinationTest> | undefined;
  const [problem, setProblem] = createSignal<string>();
  let heading: HTMLHeadingElement | undefined;
  let problemMessage: HTMLParagraphElement | undefined;

  const org = getOrgID() || 'default';
  const requestOptions = { expectedOrgID: org, retry: false } as const;
  let disposed = false;
  const current = () => !disposed && (getOrgID() || 'default') === org;
  // Answers typed for one workspace must never be saved to another.
  const unsubscribe = eventBus.on('org_switched', () => props.onClose());
  onCleanup(() => {
    disposed = true;
    unsubscribe();
  });

  onMount(async () => {
    if (!canSetUpNotifications()) return;
    try {
      const health = await NotificationsAPI.getHealth(requestOptions);
      if (current() && health.destinations?.available) {
        setExistingCount(health.destinations.enabledCount);
      }
    } catch {
      // Only the shortcut for places already set up depends on this.
      logger.warn('Could not read which alert destinations are already set up');
    }
  });

  const service = () => {
    const chosen = place();
    return typeof chosen === 'object' ? chosen : undefined;
  };
  const deliverySummary = () => {
    const chosen = service();
    if (chosen) return `Pulse will send you a message on ${chosen.name} when it finds a problem.`;
    if (place() !== 'email')
      return 'Pulse will send you a message in the places you already set up when it finds a problem.';
    const tags = email()?.tagFilter;
    if (!tags?.length) return 'Pulse will send you a message by email when it finds a problem.';
    const match = email()?.tagFilterMode === 'any' ? 'at least one' : 'all';
    return `Pulse will only email you about alerts matching ${match} of these tags: ${tags.join(', ')}.`;
  };

  const goTo = (next: Step) => {
    setProblem(undefined);
    setStep(next);
    queueMicrotask(() => heading?.focus());
  };

  const chooseService = (chosen: SetupService) => {
    if (place() !== chosen) {
      setPlace(chosen);
      setValues(initialValues(chosen));
      setSeverity('all');
      setTestResult(undefined);
    }
    goTo('connect');
  };

  const showProblem = (message: string) => {
    setProblem(message);
    // The form scrolls separately from its buttons. Reveal the error on every attempt.
    queueMicrotask(() => problemMessage?.focus());
  };

  const chooseEmail = async () => {
    if (busy()) return;
    if (place() === 'email' && email()) return goTo('connect');
    setBusy(true);
    setProblem(undefined);
    try {
      // Starts from what is saved, so settings this doesn't show are kept.
      const [config, list] = await Promise.all([
        NotificationsAPI.getEmailConfig(requestOptions),
        NotificationsAPI.getEmailProviders(),
      ]);
      if (!current()) return;
      setProviders(list);
      const normalized = normalizeEmailConfigFromAPI(config);
      setEmail({ ...normalized, enabled: true });
      setSeverity(normalized.minimumSeverity ?? 'all');
      setPlace('email');
      setTestResult(undefined);
      goTo('connect');
    } catch {
      if (current()) showProblem('Pulse could not load the email settings. Try again.');
    } finally {
      if (current()) setBusy(false);
    }
  };

  const issue = () => {
    const chosen = service();
    if (chosen) return webhookSetupIssue(chosen, values());
    const config = email();
    return config ? getAlertEmailBlockingIssue(config) : null;
  };
  const validateConnection = () => {
    const blocked = issue();
    if (!blocked) return true;
    showProblem(blocked);
    return false;
  };
  const emailUsesManualServer = () =>
    !providers().find((item) => item.name === email()?.provider)?.smtpHost;

  const edited = () => {
    pendingTest?.edit();
    setTestResult(undefined);
    setProblem(undefined);
  };

  const sendTest = async () => {
    if (busy()) return;
    if (!validateConnection()) return;
    setBusy(true);
    setProblem(undefined);
    setTestResult(undefined);
    const chosen = service();
    const test = beginAlertDestinationTest(chosen ? 'webhook' : 'email');
    pendingTest = test;
    try {
      if (chosen) {
        await NotificationsAPI.testWebhook(
          buildSetupWebhook(chosen, values(), severity() === 'critical'),
          requestOptions,
        );
      } else {
        await NotificationsAPI.testNotification(
          {
            type: 'email',
            config: buildEmailConfigPayload(email()!) as unknown as Record<string, unknown>,
          },
          requestOptions,
        );
      }
      // In setup, turning on delivery is a separate step after the test.
      if (current()) setTestResult(test.sent() ?? undefined);
    } catch (error) {
      if (current()) {
        setTestResult(test.failed(error, 'The test message was not sent.') ?? undefined);
      }
    } finally {
      pendingTest = undefined;
      if (current()) setBusy(false);
    }
  };

  const continueToTurnOn = () => {
    if (!validateConnection()) return;
    goTo('turn-on');
  };

  const savePlace = async () => {
    const chosen = service();
    if (chosen) {
      await NotificationsAPI.createWebhook(
        buildSetupWebhook(chosen, values(), severity() === 'critical'),
        requestOptions,
      );
    } else if (place() === 'email') {
      await NotificationsAPI.updateEmailConfig(
        buildEmailConfigPayload({ ...email()!, minimumSeverity: severity() }),
        requestOptions,
      );
    }
  };

  const finish = async () => {
    if (busy()) return;
    setBusy(true);
    setProblem(undefined);
    try {
      // After a failed switch-on the place is already saved, so a second try
      // must not add it again.
      if (!saved()) {
        await savePlace();
        if (!current()) return;
        setSaved(true);
      }
      if (!activation.notificationDeliveryEnabled() && !(await activation.activate())) {
        if (current()) {
          showProblem('That is saved, but Pulse could not turn alerts on. Try again.');
        }
        return;
      }
      if (current()) goTo('done');
    } catch (error) {
      if (!current()) return;
      logger.error('Failed to save the alert destination');
      const reason = getAPIWriteRefusalReason(error);
      showProblem(
        reason
          ? `Not saved. ${getWebhookSaveRefusal(reason, sessionCanReadSystemSettings())}`
          : UNCONFIRMED,
      );
    } finally {
      if (current()) setBusy(false);
    }
  };

  const title = () => {
    switch (step()) {
      case 'place':
        return 'Get told when something breaks';
      case 'connect':
        return `Connect ${service()?.name ?? 'your email'}`;
      case 'turn-on':
        return 'Turn alerts on';
      case 'done':
        return 'Alerts are on';
    }
  };

  const Problem = () => (
    <Show when={problem()}>
      <p
        ref={problemMessage}
        role="alert"
        tabindex="-1"
        class="scroll-my-2 rounded-sm border border-red-300 bg-red-50 px-3 py-2 text-sm text-red-900 focus:outline-2 focus:outline-offset-2 focus:outline-red-600 dark:border-red-800 dark:bg-red-950/30 dark:text-red-100 dark:focus:outline-red-400"
      >
        {problem()}
      </p>
    </Show>
  );

  return (
    <Dialog
      isOpen
      onClose={props.onClose}
      layout="mobile-sheet"
      closeOnBackdrop={false}
      ariaLabelledBy="alert-setup-title"
    >
      <header class="flex items-start justify-between gap-3 border-b border-border px-4 py-3 sm:px-6">
        <div class="min-w-0">
          <Show when={canSetUpNotifications() && step() !== 'done'}>
            <p class="text-xs text-muted">Step {STEP_NUMBER[step()]} of 3</p>
          </Show>
          <h2
            id="alert-setup-title"
            ref={heading}
            tabindex="-1"
            class="text-lg font-semibold text-base-content outline-hidden"
          >
            {title()}
          </h2>
        </div>
        <Button variant="ghost" size="iconMd" aria-label="Close" onClick={() => props.onClose()}>
          <X class="size-5" aria-hidden="true" />
        </Button>
      </header>

      <div class="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-4 text-sm text-base-content sm:px-6">
        <Switch>
          <Match when={!canSetUpNotifications()}>
            <p>Your account can’t change where alerts go. Ask your Pulse administrator.</p>
          </Match>

          <Match when={step() === 'place'}>
            <p>Where should Pulse send a message? You can add more places later.</p>
            <Show when={existingCount() > 0 && !activation.notificationDeliveryEnabled()}>
              <div class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-surface-alt px-3 py-2.5">
                <p>
                  You already have {existingCount() === 1 ? 'a place' : `${existingCount()} places`}{' '}
                  set up.
                </p>
                <Button
                  variant="secondary"
                  class="min-h-11 sm:min-h-9"
                  onClick={() => {
                    setPlace('existing');
                    goTo('turn-on');
                  }}
                >
                  {existingCount() === 1 ? 'Use it' : 'Use them'}
                </Button>
              </div>
            </Show>
            <div class="grid grid-cols-2 gap-2">
              <For each={SETUP_SERVICES}>
                {(item) => (
                  <button
                    type="button"
                    class={CHOICE_CLASS}
                    disabled={busy()}
                    onClick={() => chooseService(item)}
                  >
                    {item.name}
                  </button>
                )}
              </For>
              <button
                type="button"
                class={CHOICE_CLASS}
                disabled={busy()}
                onClick={() => void chooseEmail()}
              >
                Email
              </button>
              <A href="/alerts/notifications" class={CHOICE_CLASS}>
                Something else
              </A>
            </div>
            <Problem />
          </Match>

          <Match when={step() === 'connect'}>
            <Show when={service()} keyed>
              {(chosen) => (
                <>
                  <ol class="list-decimal space-y-1 pl-5 marker:text-muted">
                    <For each={chosen.steps}>{(text) => <li>{text}</li>}</For>
                  </ol>
                  <For each={chosen.fields}>
                    {(field) => (
                      <div class={formField}>
                        <label for={`alert-setup-${field.key}`} class={labelClass()}>
                          {field.label}
                        </label>
                        <input
                          id={`alert-setup-${field.key}`}
                          type="text"
                          autocomplete="off"
                          autocapitalize="off"
                          spellcheck={false}
                          class={controlClass()}
                          placeholder={field.placeholder}
                          aria-describedby={
                            field.help ? `alert-setup-${field.key}-help` : undefined
                          }
                          value={values()[field.key]}
                          onInput={(event) => {
                            const { value } = event.currentTarget;
                            setValues((all) => ({ ...all, [field.key]: value }));
                            edited();
                          }}
                        />
                        <Show when={field.help}>
                          <p id={`alert-setup-${field.key}-help`} class={formHelpText}>
                            {field.help}
                          </p>
                        </Show>
                      </div>
                    )}
                  </For>
                </>
              )}
            </Show>
            <Show when={place() === 'email' && email()}>
              {(config) => (
                <EmailSetupFields
                  config={config()}
                  providers={providers()}
                  onChange={(next) => {
                    setEmail(next);
                    edited();
                  }}
                />
              )}
            </Show>
            <Problem />
            <Show when={testResult()}>
              {(result) => (
                <Show
                  when={result().status === 'success'}
                  fallback={
                    <AlertDestinationTestResultBanner
                      focus={testFocus}
                      destinationType={place() === 'email' ? 'email' : 'webhook'}
                      result={result()}
                      guidance={
                        place() === 'email'
                          ? getAlertEmailTestGuidance(
                              result(),
                              emailUsesManualServer() ? 'inline' : 'manual-provider',
                            )
                          : undefined
                      }
                    />
                  }
                >
                  <div
                    ref={testFocus.setBanner}
                    role="status"
                    class="flex items-start gap-2 rounded-md border border-emerald-300 bg-emerald-50 px-3 py-2.5 text-emerald-900 dark:border-emerald-800 dark:bg-emerald-950/30 dark:text-emerald-100"
                  >
                    <CheckCircle2Icon class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
                    <span>Test sent. Check {service()?.name ?? 'your inbox'}.</span>
                  </div>
                </Show>
              )}
            </Show>
          </Match>

          <Match when={step() === 'turn-on'}>
            <Show
              when={activation.detectionEnabled()}
              fallback={
                <p>
                  Pulse isn’t looking for problems, because alerts are switched off completely.
                  Switch them on under{' '}
                  <A href="/alerts/thresholds" class={LINK_CLASS}>
                    Thresholds
                  </A>
                  , then come back here.
                </p>
              }
            >
              <p class="[overflow-wrap:anywhere]">{deliverySummary()}</p>
              <Show when={place() !== 'existing'}>
                <fieldset class="space-y-1">
                  <legend class="mb-1 font-medium">Which problems?</legend>
                  <For
                    each={
                      place() === 'email'
                        ? (['all', 'warning', 'warning-only', 'critical'] as const)
                        : (['all', 'critical'] as const)
                    }
                  >
                    {(option) => (
                      <label class="flex min-h-11 cursor-pointer items-center gap-2 sm:min-h-8">
                        <input
                          type="radio"
                          name="alert-setup-severity"
                          value={option}
                          checked={severity() === option}
                          disabled={busy() || saved()}
                          onChange={() => setSeverity(option)}
                        />
                        {place() === 'email'
                          ? getAlertDestinationSeverityLabel(option)
                          : option === 'critical'
                            ? 'Only critical ones'
                            : 'All of them'}
                      </label>
                    )}
                  </For>
                </fieldset>
              </Show>
              <Show when={props.openAlerts > 0 && !activation.notificationDeliveryEnabled()}>
                <p class="text-muted">
                  {props.openAlerts === 1
                    ? 'One problem is open now, so you may get a message about it straight away.'
                    : `${props.openAlerts} problems are open now, so you may get messages about them straight away.`}
                </p>
              </Show>
            </Show>
            <Problem />
          </Match>

          <Match when={step() === 'done'}>
            <p class="[overflow-wrap:anywhere]">{deliverySummary()}</p>
            <p>
              To change what counts as a problem, open{' '}
              <A href="/alerts/thresholds" class={LINK_CLASS}>
                Thresholds
              </A>
              . To keep nights quiet, open{' '}
              <A href="/alerts/schedule" class={LINK_CLASS}>
                Schedule
              </A>
              .
            </p>
          </Match>
        </Switch>
      </div>

      <footer class="flex flex-wrap items-center justify-end gap-2 border-t border-border px-4 py-3 sm:px-6">
        <Switch
          fallback={
            <Button variant="secondary" class="min-h-11 sm:min-h-9" onClick={() => props.onClose()}>
              {step() === 'place' && canSetUpNotifications() ? 'Not now' : 'Close'}
            </Button>
          }
        >
          <Match when={step() === 'connect'}>
            <Button
              variant="ghost"
              class="mr-auto min-h-11 sm:min-h-9"
              disabled={busy()}
              onClick={() => goTo('place')}
            >
              Back
            </Button>
            <Button
              variant={testResult()?.status === 'success' ? 'secondary' : 'primary'}
              class="min-h-11 sm:min-h-9"
              disabled={busy()}
              ref={testFocus.setButton}
              onClick={() => void sendTest()}
            >
              {busy() ? 'Sending…' : testResult() ? 'Send another test' : 'Send a test'}
            </Button>
            <Button
              variant={testResult()?.status === 'success' ? 'primary' : 'secondary'}
              class="min-h-11 sm:min-h-9"
              disabled={busy()}
              onClick={continueToTurnOn}
            >
              {testResult()?.status === 'success' ? 'It arrived' : 'Skip the test'}
            </Button>
          </Match>
          <Match when={step() === 'turn-on'}>
            <Show when={!saved()}>
              <Button
                variant="ghost"
                class="mr-auto min-h-11 sm:min-h-9"
                disabled={busy()}
                onClick={() => goTo(place() === 'existing' ? 'place' : 'connect')}
              >
                Back
              </Button>
            </Show>
            <Show when={activation.detectionEnabled()}>
              <Button
                variant="primary"
                class="min-h-11 sm:min-h-9"
                disabled={busy()}
                onClick={() => void finish()}
              >
                {busy()
                  ? 'Saving…'
                  : activation.notificationDeliveryEnabled()
                    ? 'Save'
                    : 'Turn alerts on'}
              </Button>
            </Show>
          </Match>
        </Switch>
      </footer>
    </Dialog>
  );
}

export default NotificationSetupDialog;
