import { Component, For, createSignal, Show, onCleanup } from 'solid-js';
import { showSuccess, showError } from '@/utils/toast';
import { copyToClipboard } from '@/utils/clipboard';
import {
  apiErrorFromResponse,
  apiFetch,
  clearApiToken,
  getApiToken,
  getOrgID,
} from '@/utils/apiClient';
import { Button } from '@/components/shared/Button';
import { Dialog } from '@/components/shared/Dialog';
import { InlineNotice } from '@/components/shared/InlineNotice';
import { LoadingSpinner } from '@/components/shared/LoadingSpinner';
import { SectionHeader } from '@/components/shared/SectionHeader';
import { formField, labelClass, controlClass, formHelpText } from '@/components/shared/Form';
import AlertTriangle from 'lucide-solid/icons/alert-triangle';
import Zap from 'lucide-solid/icons/zap';

interface SecurityCredentials {
  username: string;
  password: string;
  apiToken?: string;
}

interface QuickSecuritySetupProps {
  onConfigured?: () => void;
  defaultUsername?: string;
  mode?: 'initial' | 'rotate';
  owner: string;
  disabled: boolean;
  onPendingChange: (pending: boolean) => void;
}

const PASSWORD_CHARSET = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-';

const randomString = (bytesLen: number, mapByte: (b: number) => string): string =>
  Array.from(crypto.getRandomValues(new Uint8Array(bytesLen)), mapByte).join('');

// 64-char alphabet divides 256 evenly (no modulo bias); 24-byte (48-hex) token avoids 64-char hash detection.
const generatePassword = () => randomString(16, (b) => PASSWORD_CHARSET[b & 63]);
const generateToken = () => randomString(24, (b) => b.toString(16).padStart(2, '0'));

const CredentialInput: Component<{
  id: string;
  label: string;
  type?: string;
  autoComplete: string;
  placeholder: string;
  value: string;
  onInput: (value: string) => void;
  class?: string;
}> = (props) => (
  <div class={formField}>
    <label for={props.id} class={labelClass()}>
      {props.label}
    </label>
    <input
      id={props.id}
      type={props.type ?? 'password'}
      autocomplete={props.autoComplete}
      value={props.value}
      onInput={(e) => props.onInput(e.currentTarget.value)}
      class={controlClass(props.class)}
      placeholder={props.placeholder}
    />
  </div>
);

export const QuickSecuritySetup: Component<QuickSecuritySetupProps> = (props) => {
  const isRotation = (props.mode ?? 'initial') === 'rotate';
  const [isSettingUp, setIsSettingUp] = createSignal(false);
  const [credentials, setCredentials] = createSignal<SecurityCredentials | null>(null);
  const [outcome, setOutcome] = createSignal<'confirmed' | 'unconfirmed' | null>(null);
  const [error, setError] = createSignal('');
  const [copied, setCopied] = createSignal<'username' | 'password' | 'token' | null>(null);
  const [useCustomPassword, setUseCustomPassword] = createSignal(false);
  const [customUsername, setCustomUsername] = createSignal(props.defaultUsername ?? 'admin');
  const [customPassword, setCustomPassword] = createSignal('');
  const [confirmPassword, setConfirmPassword] = createSignal('');
  const [setupToken, setSetupToken] = createSignal('');
  const [confirmingRotation, setConfirmingRotation] = createSignal(false);
  let copiedTimer: ReturnType<typeof setTimeout> | undefined;
  const owner = props.owner;
  const org = getOrgID() || 'default';
  let credentialAtAdmission = getApiToken();
  let controller: AbortController | undefined;
  let attempted: SecurityCredentials | null = null;
  let disposed = false;

  const isCurrent = () =>
    !disposed &&
    props.owner === owner &&
    (getOrgID() || 'default') === org &&
    getApiToken() === credentialAtAdmission;
  const controlsDisabled = () => props.disabled || isSettingUp();
  const clearDraftSecrets = () => {
    setCustomPassword('');
    setConfirmPassword('');
    setSetupToken('');
  };

  onCleanup(() => {
    disposed = true;
    controller?.abort();
    controller = undefined;
    attempted = null;
    credentialAtAdmission = null;
    setCredentials(null);
    clearDraftSecrets();
    props.onPendingChange(false);
    if (copiedTimer) clearTimeout(copiedTimer);
  });

  const handleCopy = async (text: string, type: 'username' | 'password' | 'token') => {
    const issued = credentials();
    if (!isCurrent() || props.disabled || !issued) return;
    const success = await copyToClipboard(text);
    if (!isCurrent() || props.disabled || credentials() !== issued) return;
    if (!success) {
      showError('Failed to copy to clipboard');
      return;
    }
    setCopied(type);
    if (copiedTimer) clearTimeout(copiedTimer);
    copiedTimer = setTimeout(() => {
      if (isCurrent() && credentials() === issued) setCopied(null);
    }, 2000);
  };

  const validationError = () => {
    if (!isRotation && !setupToken().trim()) return 'Bootstrap setup token is required';
    if (!useCustomPassword()) return '';
    if (!customUsername().trim()) return 'Username is required';
    if (customPassword().length < 12) return 'Password must be at least 12 characters';
    if (customPassword() !== confirmPassword()) return 'Passwords do not match';
    return '';
  };

  const canSubmit = () => {
    if (!isCurrent() || controlsDisabled() || credentials()) return false;
    const msg = validationError();
    setError(msg);
    return !msg;
  };

  const handleSubmit = () => {
    if (!isRotation) void setupSecurity();
    else if (canSubmit()) setConfirmingRotation(true);
  };

  const setupSecurity = async () => {
    setConfirmingRotation(false);
    if (!canSubmit()) return;

    const bootstrapToken = !isRotation ? setupToken().trim() : '';
    const request = new AbortController();
    controller = request;
    attempted = {
      username: useCustomPassword() ? customUsername().trim() : (props.defaultUsername ?? 'admin'),
      password: useCustomPassword() ? customPassword() : generatePassword(),
      apiToken: generateToken(),
    };
    setIsSettingUp(true);
    props.onPendingChange(true);
    try {
      const response = await apiFetch('/api/security/quick-setup', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          ...(bootstrapToken ? { 'X-Setup-Token': bootstrapToken } : {}),
        },
        expectedOrgID: org,
        signal: request.signal,
        retry: false,
        body: JSON.stringify({
          ...attempted,
          force: isRotation,
          ...(bootstrapToken ? { setupToken: bootstrapToken } : {}),
        }),
      });
      if (!isCurrent()) return;
      if (!response.ok) {
        if (response.status >= 500) throw new Error('Unconfirmed credential change');
        const refusal = await apiErrorFromResponse(response, 'Credential change was refused');
        if (isCurrent()) setError(refusal.message);
        return;
      }
      const result: unknown = await response.json();
      if (!isCurrent()) return;
      if (
        !result ||
        typeof result !== 'object' ||
        !('success' in result) ||
        result.success !== true
      )
        throw new Error('Unconfirmed credential change');
      if ('skipped' in result && result.skipped === true) {
        showError('Security is already configured. No credentials were changed.');
        props.onConfigured?.();
        return;
      }

      setCredentials(attempted);
      setOutcome('confirmed');
      clearDraftSecrets();
      // The server has replaced the old API tokens and established a session.
      // Drop only this reader's obsolete token, not its selected organisation.
      clearApiToken();
      credentialAtAdmission = null;
      showSuccess('Credentials are active. Save them before continuing.');
    } catch {
      if (!isCurrent()) return;
      // The password may already have been saved even if token persistence or
      // response delivery failed. Keep the attempted values for this reader;
      // neither claim success nor generate replacements with a blind retry.
      setCredentials(attempted);
      setOutcome('unconfirmed');
      clearDraftSecrets();
    } finally {
      if (controller === request) {
        controller = undefined;
        attempted = null;
        setIsSettingUp(false);
        props.onPendingChange(false);
      }
    }
  };

  const downloadCredentials = () => {
    const saved = credentials();
    if (!isCurrent() || props.disabled || !saved) return;
    const status =
      outcome() === 'confirmed'
        ? 'Confirmed active'
        : 'Unconfirmed - check sign-in and token before relying on them';
    const content = `Pulse Admin Credentials ${isRotation ? '(Rotated)' : ''}
Generated: ${new Date().toISOString()}
Status: ${status}

Basic Authentication:
Username: ${saved.username}
Password: ${saved.password}

API Token: ${saved.apiToken}

Important:
- Save these credentials securely
- They will not be shown again
- Use the API token for export/import operations
- Use the administrator username/password for local sign-in
`;
    const url = URL.createObjectURL(new Blob([content], { type: 'text/plain' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = `pulse-credentials-${Date.now()}.txt`;
    a.click();
    URL.revokeObjectURL(url);
  };

  const summaryItems = [
    isRotation ? 'Generate a new secure password' : 'Generate secure random password',
    isRotation ? 'Replace the stored admin password' : 'Enable basic authentication',
    isRotation ? 'Replace all API tokens (full access)' : 'Replace any API tokens (full access)',
    'Enable audit logging',
  ];

  const revealFields = (saved: SecurityCredentials) =>
    [
      ['username', 'Username', 'username', saved.username, '[overflow-wrap:anywhere]'],
      ['password', 'Password', 'password', saved.password, 'break-all'],
      ['token', 'API token', 'API token', saved.apiToken ?? '', 'break-all'],
    ] as const;

  const modeButtonClass = (active: boolean) =>
    `px-3 py-1 text-xs rounded-md border whitespace-nowrap transition-colors ${
      active
        ? 'border-blue-600 bg-blue-600 text-white'
        : 'border-border bg-surface text-base-content hover:bg-surface-hover'
    }`;

  return (
    <div class="bg-surface rounded-md border border-border p-4 sm:p-6">
      <Show when={!credentials()}>
        <form
          noValidate
          class="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            handleSubmit();
          }}
        >
          <div class="flex items-start space-x-3">
            <Zap class="h-6 w-6 shrink-0 text-blue-600 dark:text-blue-400" aria-hidden="true" />
            <div class="min-w-0 flex-1">
              <SectionHeader
                title={isRotation ? 'Generate new admin credentials' : 'Quick security setup'}
                description={
                  isRotation
                    ? 'Create a fresh password and API token. This will:'
                    : 'Enable authentication with one click. This will:'
                }
                size="sm"
                titleClass="text-base-content"
                descriptionClass="text-xs! text-muted"
              />
              <ul class="mt-2 space-y-1 text-xs text-muted">
                <For each={summaryItems}>
                  {(item) => (
                    <li class="flex items-center">
                      <span class="text-emerald-400 mr-2" aria-hidden="true">
                        ✓
                      </span>
                      {item}
                    </li>
                  )}
                </For>
              </ul>
            </div>
          </div>

          <fieldset disabled={controlsDisabled()} class="min-w-0 bg-page rounded-md p-3 space-y-3">
            <Show when={!isRotation}>
              <div class="space-y-1.5">
                <CredentialInput
                  id="quick-security-setup-token"
                  label="Bootstrap setup token"
                  autoComplete="off"
                  placeholder="Paste token from pulse bootstrap-token"
                  value={setupToken()}
                  onInput={setSetupToken}
                  class="font-mono"
                />
                <p class={formHelpText}>
                  Retrieve it on the host with <code class="font-mono">pulse bootstrap-token</code>{' '}
                  (Docker:{' '}
                  <code class="font-mono">
                    docker exec &lt;container&gt; /app/pulse bootstrap-token
                  </code>
                  ).
                </p>
              </div>
            </Show>

            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class={labelClass()}>Password Setup</span>
              <div class="flex items-center gap-2">
                <For
                  each={
                    [
                      [false, 'Auto-Generate'],
                      [true, 'Custom'],
                    ] as const
                  }
                >
                  {([custom, label]) => (
                    <button
                      type="button"
                      aria-pressed={useCustomPassword() === custom}
                      onClick={() => setUseCustomPassword(custom)}
                      class={modeButtonClass(useCustomPassword() === custom)}
                    >
                      {label}
                    </button>
                  )}
                </For>
              </div>
            </div>

            <Show
              when={useCustomPassword()}
              fallback={
                <p class={formHelpText}>A secure 16-character password will be generated for you</p>
              }
            >
              <div class="space-y-2">
                <CredentialInput
                  id="quick-security-username"
                  label="Username"
                  type="text"
                  autoComplete="username"
                  placeholder="admin"
                  value={customUsername()}
                  onInput={setCustomUsername}
                />
                <CredentialInput
                  id="quick-security-password"
                  label="Password (min 12 characters)"
                  autoComplete="new-password"
                  placeholder="Enter password"
                  value={customPassword()}
                  onInput={setCustomPassword}
                />
                <CredentialInput
                  id="quick-security-confirm-password"
                  label="Confirm password"
                  autoComplete="new-password"
                  placeholder="Confirm password"
                  value={confirmPassword()}
                  onInput={setConfirmPassword}
                />
              </div>
            </Show>
          </fieldset>

          <InlineNotice tone="warning" icon={<AlertTriangle aria-hidden="true" />}>
            <p class="font-semibold text-xs">Important:</p>
            <p class="text-xs">
              {useCustomPassword()
                ? 'Your password will be hashed before storage'
                : 'Credentials will be shown only once. Save them immediately!'}
            </p>
            <Show when={isRotation}>
              <p class="mt-1 text-xs">
                Active immediately. Update agents and automation with the new token.
              </p>
            </Show>
          </InlineNotice>

          <div class="space-y-2">
            <Show when={error()}>
              <p
                role="alert"
                class="text-xs text-red-600 dark:text-red-400 whitespace-pre-line break-words"
              >
                {error()}
              </p>
            </Show>
            <Button
              type="submit"
              variant="primary"
              disabled={controlsDisabled()}
              class="w-full py-2"
            >
              {isSettingUp() ? (
                <span class="flex items-center justify-center">
                  <LoadingSpinner size="md" tone="inverse" class="-ml-1 mr-2" />
                  {isRotation ? 'Rotating credentials...' : 'Setting up security...'}
                </span>
              ) : isRotation ? (
                'Rotate credentials'
              ) : (
                'Enable Security Now'
              )}
            </Button>
          </div>
        </form>
      </Show>

      <Show when={credentials()}>
        {(saved) => (
          <div class="space-y-4">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <SectionHeader
                title={
                  outcome() === 'unconfirmed'
                    ? 'Credential change unconfirmed'
                    : isRotation
                      ? 'Admin credentials generated'
                      : 'Security enabled successfully'
                }
                size="md"
                class="min-w-0 flex-1"
                titleClass="text-base-content"
              />
              <button
                type="button"
                onClick={downloadCredentials}
                disabled={props.disabled}
                class="shrink-0 px-3 py-1.5 text-xs bg-green-600 text-white rounded-sm hover:bg-green-700 disabled:opacity-50 transition-colors"
              >
                Download credentials
              </button>
            </div>

            <InlineNotice tone={outcome() === 'unconfirmed' ? 'warning' : 'success'} role="status">
              <p class="font-semibold">Save these credentials now - they won't be shown again!</p>
            </InlineNotice>

            <div class="space-y-3">
              <For each={revealFields(saved())}>
                {([type, label, copyTarget, value, wrap]) => (
                  <div class="bg-page rounded-md p-3">
                    <span class={labelClass('text-xs')}>{label}</span>
                    <div class="mt-1 flex items-center gap-2">
                      <code
                        class={`min-w-0 flex-1 font-mono text-sm text-base-content bg-surface px-3 py-2 rounded-sm border border-border ${wrap}`}
                      >
                        {value}
                      </code>
                      <button
                        type="button"
                        aria-label={copied() === type ? `${label} copied` : `Copy ${copyTarget}`}
                        onClick={() => handleCopy(value, type)}
                        disabled={props.disabled}
                        class="shrink-0 px-3 py-2 text-xs bg-slate-600 text-white rounded-sm hover:bg-slate-700 disabled:opacity-50 transition-colors"
                      >
                        {copied() === type ? 'Copied!' : 'Copy'}
                      </button>
                    </div>
                    <Show when={type === 'token'}>
                      <p class={formHelpText + ' mt-2'}>
                        Use this token with the X-API-Token header for automation.
                      </p>
                      <p class="mt-1 text-xs font-semibold text-red-600 dark:text-red-400">
                        This token is only shown once. Save it now.
                      </p>
                    </Show>
                  </div>
                )}
              </For>
            </div>

            <InlineNotice tone={outcome() === 'unconfirmed' ? 'warning' : 'success'}>
              <Show
                when={outcome() === 'unconfirmed'}
                fallback={
                  <>
                    <p class="font-semibold">Credentials are active now</p>
                    <p class="text-xs">
                      No restart is needed. Use the new token for agents and automation.
                    </p>
                  </>
                }
              >
                <p class="font-semibold">The password or token may have changed.</p>
                <p class="text-xs">
                  Check sign-in in a separate window and verify the token before relying on these
                  credentials. Do not repeat the change until you have checked the result.
                </p>
              </Show>
            </InlineNotice>

            <div class="flex justify-end">
              <Button
                variant="primary"
                disabled={props.disabled}
                class="w-full sm:w-auto px-4 py-2"
                onClick={() => {
                  if (!isCurrent() || props.disabled) return;
                  const confirmed = outcome() === 'confirmed';
                  setCredentials(null);
                  props.onConfigured?.();
                  if (confirmed) window.location.reload();
                }}
              >
                {outcome() === 'unconfirmed'
                  ? "Close - I've Saved These Credentials"
                  : "Done - I've Saved My Credentials"}
              </Button>
            </div>
          </div>
        )}
      </Show>

      <Dialog
        isOpen={confirmingRotation()}
        onClose={() => setConfirmingRotation(false)}
        panelClass="max-w-md"
        ariaLabel="Rotate credentials"
        ariaDescribedBy="rotate-credentials-impact"
      >
        <div class="space-y-5 p-6">
          <div>
            <h3 class="text-lg font-semibold text-base-content">Rotate credentials?</h3>
            <p id="rotate-credentials-impact" class="mt-2 text-sm text-muted">
              This replaces the admin password and every API token now. Agents and automation stop
              connecting until you give them the new token.
            </p>
          </div>
          <div class="flex flex-col-reverse gap-3 sm:flex-row sm:justify-end">
            <Button onClick={() => setConfirmingRotation(false)}>Cancel</Button>
            <Button
              variant="danger"
              disabled={controlsDisabled()}
              onClick={() => void setupSecurity()}
            >
              Rotate credentials
            </Button>
          </div>
        </div>
      </Dialog>
    </div>
  );
};
