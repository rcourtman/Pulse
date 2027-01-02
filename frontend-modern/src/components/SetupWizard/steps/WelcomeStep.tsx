import { Component, createEffect, createSignal, onCleanup, onMount, For, Show } from 'solid-js';
import { t } from '@/i18n';
import { showError, showSuccess } from '@/utils/toast';
import { apiFetch } from '@/utils/apiClient';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { FilterButtonGroup } from '@/components/shared/FilterButtonGroup';
import { copyToClipboard } from '@/utils/clipboard';
import { LoadingSpinner } from '@/components/shared/LoadingSpinner';
import { ExternalTextLink } from '@/components/shared/ExternalTextLink';
import { PulseBrandMark } from '@/components/Brand/PulseBrandMark';
import { PRIVACY_DOC_URL } from '@/utils/docsLinks';
import { Copy, Check, Terminal, ShieldCheck } from 'lucide-solid';

interface WelcomeStepProps {
  onNext: () => void;
  bootstrapToken: string;
  setBootstrapToken: (token: string) => void;
  isUnlocked: boolean;
  setIsUnlocked: (unlocked: boolean) => void;
}

export const WelcomeStep: Component<WelcomeStepProps> = (props) => {
  const [isValidating, setIsValidating] = createSignal(false);
  const [tokenError, setTokenError] = createSignal('');
  const [copiedCommand, setCopiedCommand] = createSignal<string | null>(null);
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;
  let unlockInFlight = false;
  let tokenErrorElement: HTMLParagraphElement | undefined;

  // The field sits at the foot of a long page, so its error can be out of view.
  createEffect(() => {
    if (tokenError()) tokenErrorElement?.scrollIntoView?.({ block: 'nearest' });
  });

  // Ready for a paste, but the page still opens on the steps above the field.
  let tokenInput: HTMLInputElement | undefined;
  onMount(() => tokenInput?.focus({ preventScroll: true }));

  onCleanup(() => {
    if (copiedTimer) clearTimeout(copiedTimer);
  });

  const bootstrapCommands = () => [
    {
      id: 'host',
      label: t('setup.welcome.deploymentLabel.direct'),
      command: 'sudo pulse bootstrap-token',
    },
    {
      id: 'docker',
      label: t('setup.welcome.deploymentLabel.docker'),
      command: 'docker exec pulse /app/pulse bootstrap-token',
    },
    {
      // Unraid, Portainer and TrueNAS open a shell inside the container
      // itself, so the docker exec prefix above does not apply there.
      id: 'container-console',
      label: t('setup.welcome.deploymentLabel.containerConsole'),
      command: '/app/pulse bootstrap-token',
    },
    {
      id: 'lxc',
      label: t('setup.welcome.deploymentLabel.lxc'),
      // pct exec runs with PATH=/sbin:/bin:/usr/sbin:/usr/bin, which excludes
      // /usr/local/bin, so a bare `pulse` here fails with exit 127.
      command: 'pct exec <ctid> -- /usr/local/bin/pulse bootstrap-token',
    },
  ];

  const simple = () => isFeatureAvailable('simpleStart');
  const words = () => {
    const plain = simple();
    return {
      missing: t(
        plain ? 'setup.welcome.simple.missing' : 'setup.welcome.error.missingBootstrapToken',
      ),
      snapshot: t(plain ? 'setup.welcome.simple.snapshot' : 'setup.welcome.error.snapshotPaste'),
      invalid: t(
        plain ? 'setup.welcome.simple.invalid' : 'setup.welcome.error.invalidBootstrapToken',
      ),
      unavailable: t(
        plain ? 'setup.welcome.simple.unavailable' : 'setup.welcome.error.validationUnavailable',
      ),
      code: t(plain ? 'setup.welcome.simple.code' : 'setup.welcome.placeholder.bootstrapToken'),
      verifying: t(
        plain ? 'setup.welcome.simple.verifying' : 'setup.welcome.action.verifyingToken',
      ),
      verify: t(plain ? 'setup.welcome.simple.verify' : 'setup.welcome.action.verifyToken'),
    };
  };
  const [installedAs, setInstalledAs] = createSignal('host');
  const installOptions = () => [
    { value: 'host', label: t('setup.welcome.simple.direct') },
    { value: 'docker', label: 'Docker' },
    { value: 'container-console', label: t('setup.welcome.simple.console') },
    { value: 'lxc', label: 'Proxmox LXC' },
  ];
  const shownCommands = () =>
    simple() ? bootstrapCommands().filter(({ id }) => id === installedAs()) : bootstrapCommands();

  const copyCommand = async (id: string, command: string) => {
    const copied = await copyToClipboard(command);
    if (copied) {
      setCopiedCommand(id);
      if (copiedTimer) clearTimeout(copiedTimer);
      copiedTimer = setTimeout(() => setCopiedCommand(null), 2000);
      showSuccess(t('setup.welcome.success.commandCopied'));
    } else {
      showError(t('setup.welcome.error.copyCommandFailed'));
    }
  };

  const looksLikeBootstrapTokenSnapshot = (value: string) => {
    const trimmed = value.trim();
    if (!trimmed.startsWith('{')) {
      return false;
    }
    try {
      const parsed = JSON.parse(trimmed) as {
        token_ciphertext?: unknown;
        token_hash?: unknown;
        version?: unknown;
      };
      return (
        typeof parsed.version === 'number' &&
        typeof parsed.token_ciphertext === 'string' &&
        typeof parsed.token_hash === 'string'
      );
    } catch {
      return false;
    }
  };

  const handleUnlock = async () => {
    if (unlockInFlight) {
      return;
    }

    const trimmedToken = props.bootstrapToken.trim();
    if (!trimmedToken) {
      setTokenError(words().missing);
      return;
    }
    if (looksLikeBootstrapTokenSnapshot(trimmedToken)) {
      setTokenError(words().snapshot);
      return;
    }

    unlockInFlight = true;
    setIsValidating(true);
    setTokenError('');
    try {
      const response = await apiFetch('/api/security/validate-bootstrap-token', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
        },
        skipAuth: true,
        skipOrgContext: true,
        body: JSON.stringify({ token: trimmedToken }),
      });

      if (!response.ok) {
        setTokenError(
          response.status === 401
            ? words().invalid
            : response.status === 429
              ? t('setup.welcome.error.tooManyAttempts')
              : words().unavailable,
        );
        return;
      }

      props.setIsUnlocked(true);
      props.onNext();
    } catch (_error) {
      setTokenError(words().unavailable);
    } finally {
      unlockInFlight = false;
      setIsValidating(false);
    }
  };

  const usageStatistics = () => (
    <>
      {t('setup.welcome.telemetryNotice.description')}{' '}
      <ExternalTextLink href={PRIVACY_DOC_URL} variant="muted">
        {t('setup.welcome.telemetryNotice.detailsLink')}
      </ExternalTextLink>
    </>
  );

  return (
    <div class="text-center relative">
      <div class="mb-8 relative z-10">
        <PulseBrandMark class="w-20 h-20 mb-6 mx-auto" />
        <h1 class="text-3xl sm:text-4xl font-bold tracking-tight text-base-content mb-3">
          {t('setup.welcome.hero.title')}
        </h1>
        <Show when={simple()}>
          <p class="text-base text-muted max-w-xl mx-auto">{t('setup.welcome.simple.intro')}</p>
        </Show>
        <Show when={!simple()}>
          <p class="text-base text-muted max-w-xl mx-auto">
            {t('setup.welcome.hero.stepsIntro')}{' '}
            <span class="text-base-content font-medium">{t('setup.welcome.hero.step.unlock')}</span>
            ,{' '}
            <span class="text-base-content font-medium">{t('setup.welcome.hero.step.admin')}</span>,{' '}
            {t('setup.welcome.hero.stepsThen')}{' '}
            <span class="text-base-content font-medium">{t('setup.welcome.hero.step.source')}</span>
            .
          </p>
          <p class="text-sm text-muted max-w-xl mx-auto mt-2">
            <span>{t('setup.welcome.hero.coverage')}</span>
          </p>
        </Show>
      </div>

      <Show when={!simple()}>
        <div class="mb-6 max-w-2xl mx-auto rounded-md border border-border bg-surface px-4 py-3 text-left">
          <div class="flex items-start gap-3">
            <ShieldCheck class="mt-0.5 h-4 w-4 shrink-0 text-blue-500" strokeWidth={2} />
            <div class="min-w-0">
              <p class="text-sm font-medium text-base-content">
                {t('setup.welcome.telemetryNotice.title')}
              </p>
              <p class="mt-1 text-xs leading-5 text-muted">{usageStatistics()}</p>
            </div>
          </div>
        </div>
      </Show>

      <Show when={!props.isUnlocked}>
        <div class="p-6 sm:p-8 max-w-2xl mx-auto bg-surface border border-border rounded-md text-left">
          <h2 class="text-lg font-semibold text-base-content mb-2 tracking-tight">
            {t('setup.welcome.unlockTitle')}
          </h2>
          <Show
            when={simple()}
            fallback={
              <p class="text-sm text-muted mb-5">{t('setup.welcome.deploymentHint.choose')}</p>
            }
          >
            <div class="mb-4 space-y-2">
              <p class="text-sm text-base-content">{t('setup.welcome.simple.choose')}</p>
              <FilterButtonGroup
                class="max-w-full flex-wrap"
                options={installOptions().map((option) => ({
                  ...option,
                  // Phones would otherwise show only the last word.
                  visualLabel: option.label,
                }))}
                value={installedAs()}
                onChange={setInstalledAs}
                variant="settings"
                ariaLabel={t('setup.welcome.simple.choose')}
              />
              <p class="pt-2 text-sm text-muted">{t('setup.welcome.simple.run')}</p>
            </div>
          </Show>

          <div class="mb-5 space-y-2">
            <For each={shownCommands()}>
              {(item) => (
                <div class="bg-page rounded-md border border-border-subtle px-3 py-2.5">
                  <div class="mb-1.5 text-[11px] font-semibold text-muted">{item.label}</div>
                  <div class="flex items-center justify-between gap-3 font-mono text-sm text-emerald-700 dark:text-emerald-400">
                    <div class="flex min-w-0 items-center space-x-3 overflow-x-auto scrollbar-hide">
                      <Terminal class="h-4 w-4 shrink-0" />
                      <code class={`select-all ${simple() ? 'break-words' : 'whitespace-nowrap'}`}>
                        {item.command}
                      </code>
                    </div>
                    <button
                      onClick={() => void copyCommand(item.id, item.command)}
                      class="shrink-0 rounded-md bg-surface p-2 text-muted transition-colors hover:bg-surface-hover hover:text-base-content focus:outline-hidden focus:ring-0"
                      title={`${t('setup.welcome.copyCommandTitle')}: ${item.label}`}
                    >
                      <Show when={copiedCommand() === item.id} fallback={<Copy class="h-4 w-4" />}>
                        <Check class="h-4 w-4 text-emerald-600 dark:text-emerald-400" />
                      </Show>
                    </button>
                  </div>
                </div>
              )}
            </For>
          </div>

          <Show when={!simple()}>
            <div class="mb-5 text-left">
              <div class="text-[11px] font-semibold uppercase tracking-wide text-muted">
                {t('setup.welcome.tokenHelp.title')}
              </div>
              <p class="mt-1 text-sm text-muted">{t('setup.welcome.tokenHelp.generic')}</p>
            </div>
          </Show>

          <div class="space-y-3">
            <input
              ref={tokenInput}
              type="text"
              value={props.bootstrapToken}
              onInput={(e) => {
                setTokenError('');
                props.setBootstrapToken(e.currentTarget.value);
              }}
              onKeyDown={(e) => e.key === 'Enter' && void handleUnlock()}
              class="w-full px-5 py-3.5 bg-surface border border-border rounded-md text-base-content placeholder-slate-400 focus:outline-hidden focus:ring-0 focus:border-blue-500 transition-colors font-mono"
              placeholder={words().code}
              aria-label={words().code}
              aria-invalid={Boolean(tokenError())}
              aria-describedby="setup-token-error"
            />

            <p
              ref={tokenErrorElement}
              id="setup-token-error"
              role="alert"
              class="text-sm text-red-600 empty:hidden dark:text-red-400"
            >
              {tokenError()}
            </p>
            <Show when={!simple()}>
              <p class="text-xs text-muted">{t('setup.welcome.tokenHelp.afterVerify')}</p>
            </Show>
            <Show when={!tokenError() && looksLikeBootstrapTokenSnapshot(props.bootstrapToken)}>
              <p class="rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-800 dark:bg-amber-950/40 dark:text-amber-100">
                {words().snapshot}
              </p>
            </Show>

            <button
              onClick={handleUnlock}
              disabled={isValidating() || !props.bootstrapToken.trim()}
              class="w-full py-3.5 px-6 bg-blue-600 hover:bg-blue-700 disabled:opacity-50 disabled:bg-surface-alt disabled:text-muted disabled:cursor-not-allowed text-white font-medium rounded-md transition-colors flex justify-center items-center gap-2 duration-200"
            >
              {isValidating() ? (
                <>
                  <LoadingSpinner size="button" class="-ml-1 mr-2" />
                  {words().verifying}
                </>
              ) : (
                <>
                  {words().verify} <span>→</span>
                </>
              )}
            </button>
          </div>
        </div>
      </Show>

      <Show when={simple()}>
        <details class="mx-auto mt-6 max-w-2xl text-left text-xs text-muted">
          <summary class="cursor-pointer text-center">{t('setup.welcome.simple.usage')}</summary>
          <p class="mt-2 leading-5">{usageStatistics()}</p>
        </details>
      </Show>

      <Show when={props.isUnlocked}>
        <div>
          <button
            onClick={props.onNext}
            class="py-4 px-10 bg-blue-600 hover:bg-blue-700 text-white text-lg font-medium rounded-md transition-colors duration-200"
          >
            {t('setup.welcome.action.continueSecurity')} <span>→</span>
          </button>
        </div>
      </Show>
    </div>
  );
};
