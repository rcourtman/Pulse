import {
  Component,
  For,
  Show,
  createEffect,
  createSignal,
  createUniqueId,
  onCleanup,
  onMount,
} from 'solid-js';
import ChevronDownIcon from 'lucide-solid/icons/chevron-down';
import ShieldAlertIcon from 'lucide-solid/icons/shield-alert';
import { SectionHeader } from '@/components/shared/SectionHeader';
import { isPulseHttps } from '@/utils/url';
import { logger } from '@/utils/logger';
import { apiFetchJSON } from '@/utils/apiClient';
import { SECURITY_DOC_URL } from '@/utils/docsLinks';
import { sessionCanReadSettings } from '@/stores/sessionCapabilities';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import {
  getSecurityFeatureStatePresentation,
  getSecurityScoreIconComponent,
  getSecurityScorePresentation,
  getSecurityScoreTextClass,
  getSecurityWarningPresentation,
  shouldShowGlobalSecurityWarning,
  type SecurityStatusDetailLevel,
} from '@/utils/securityScorePresentation';

import type { SecurityStatus } from '@/types/config';

const DISMISSED_STORAGE_KEY = 'securityWarningDismissed';

type DismissDuration = 'day' | 'week' | 'forever';

const DISMISS_OPTIONS: readonly { duration: DismissDuration; label: string }[] = [
  { duration: 'day', label: 'For 1 day' },
  { duration: 'week', label: 'For 1 week' },
  { duration: 'forever', label: 'Forever' },
];

interface SecurityState {
  detailLevel?: SecurityStatusDetailLevel;
  hasFullPosture: boolean;
  hasAuthentication: boolean;
  hasHTTPS: boolean;
  hasAPIToken: boolean;
  hasAuditLogging: boolean;
  credentialsEncrypted: boolean;
  exportProtected: boolean;
  score: number;
  maxScore: number;
  publicAccess?: boolean;
  isPrivateNetwork?: boolean;
  clientIP?: string;
}

interface SecurityDetailItem {
  label: string;
  enabled: boolean;
  note?: string;
}

function readDismissedUntil(): Date | null {
  try {
    const raw = localStorage.getItem(DISMISSED_STORAGE_KEY);
    if (!raw) return null;
    const parsed = new Date(raw);
    return Number.isNaN(parsed.getTime()) ? null : parsed;
  } catch {
    return null;
  }
}

function writeDismissedUntil(until: Date): void {
  try {
    localStorage.setItem(DISMISSED_STORAGE_KEY, until.toISOString());
  } catch {
    // Ignore restricted browser storage; dismissal still applies for this session.
  }
}

export const SecurityWarning: Component = () => {
  const [dismissed, setDismissed] = createSignal(false);
  const [status, setStatus] = createSignal<SecurityState | null>(null);
  const [showDetails, setShowDetails] = createSignal(false);
  const [dismissMenuOpen, setDismissMenuOpen] = createSignal(false);
  const detailsId = createUniqueId();
  const dismissMenuId = createUniqueId();

  let dismissContainerRef: HTMLDivElement | undefined;
  let dismissTriggerRef: HTMLButtonElement | undefined;
  const dismissItemRefs: (HTMLButtonElement | undefined)[] = [];

  onMount(() => {
    // Check if user has previously dismissed
    const dismissDate = readDismissedUntil();
    if (dismissDate && dismissDate > new Date()) {
      setDismissed(true);
      return;
    }

    let disposed = false;
    const controller = new AbortController();
    onCleanup(() => {
      disposed = true;
      controller.abort();
    });

    void (async () => {
      // Fetch security status
      try {
        const data = await apiFetchJSON<SecurityStatus>('/api/security/status', {
          signal: controller.signal,
        });
        if (disposed) return;

        // Only privileged (or legacy untyped) payloads carry full posture fields.
        // Public payloads carry authentication state only; do not fabricate a score
        // or negative checklist rows from omitted fields.
        const hasFullPosture = data.detailLevel === undefined || data.detailLevel === 'privileged';
        const runningOverHttps = isPulseHttps();
        const effectiveHasHTTPS = hasFullPosture
          ? Boolean(data.hasHTTPS || runningOverHttps)
          : runningOverHttps;
        const credentialsEncrypted = data.credentialsEncrypted !== false;
        const exportProtected = Boolean(data.exportProtected);
        const hasAPIToken = Boolean(data.apiTokenConfigured);
        const hasAuthentication = Boolean(data.hasAuthentication);
        const hasAuditLogging = Boolean(data.hasAuditLogging);

        let score = 0;
        const maxScore = 5;
        if (hasFullPosture) {
          if (credentialsEncrypted) score++;
          if (exportProtected) score++;
          if (hasAPIToken) score++;
          if (effectiveHasHTTPS) score++;
          if (hasAuthentication) score++;
        }

        setStatus({
          // Carried through so the banner can tell a real posture from a payload
          // the server truncated for this caller's authority (#1650).
          detailLevel: data.detailLevel,
          hasFullPosture,
          hasAuthentication,
          hasHTTPS: effectiveHasHTTPS,
          hasAPIToken,
          hasAuditLogging,
          credentialsEncrypted,
          exportProtected,
          score,
          maxScore,
          publicAccess: Boolean(data.publicAccess),
          isPrivateNetwork: data.isPrivateNetwork,
          clientIP: data.clientIP,
        });
      } catch (error) {
        if (!disposed && !controller.signal.aborted) {
          logger.error('Failed to fetch security status:', error);
        }
      }
    })();
  });

  createEffect(() => {
    if (!dismissMenuOpen()) return;

    const handlePointerDown = (event: PointerEvent) => {
      const target = event.target;
      if (target instanceof Node && dismissContainerRef?.contains(target)) {
        return;
      }
      setDismissMenuOpen(false);
    };

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        setDismissMenuOpen(false);
        dismissTriggerRef?.focus();
      }
    };

    document.addEventListener('pointerdown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    onCleanup(() => {
      document.removeEventListener('pointerdown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    });
  });

  const handleDismiss = (duration: DismissDuration) => {
    const now = new Date();
    if (duration === 'day') {
      now.setDate(now.getDate() + 1);
    } else if (duration === 'week') {
      now.setDate(now.getDate() + 7);
    } else {
      now.setFullYear(now.getFullYear() + 100); // "Forever"
    }
    writeDismissedUntil(now);
    setDismissMenuOpen(false);
    setDismissed(true);
  };

  const focusDismissOption = (index: number) => {
    const clamped =
      ((index % DISMISS_OPTIONS.length) + DISMISS_OPTIONS.length) % DISMISS_OPTIONS.length;
    dismissItemRefs[clamped]?.focus();
  };

  const handleTriggerKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      const targetIndex = event.key === 'ArrowDown' ? 0 : DISMISS_OPTIONS.length - 1;
      setDismissMenuOpen(true);
      queueMicrotask(() => focusDismissOption(targetIndex));
    }
  };

  const handleMenuKeyDown = (event: KeyboardEvent) => {
    const activeIndex = dismissItemRefs.findIndex((el) => el === document.activeElement);
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      focusDismissOption(activeIndex < 0 ? 0 : activeIndex + 1);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      focusDismissOption(activeIndex < 0 ? DISMISS_OPTIONS.length - 1 : activeIndex - 1);
    } else if (event.key === 'Home') {
      event.preventDefault();
      focusDismissOption(0);
    } else if (event.key === 'End') {
      event.preventDefault();
      focusDismissOption(DISMISS_OPTIONS.length - 1);
    } else if (event.key === 'Tab') {
      setDismissMenuOpen(false);
    }
  };

  // Show more aggressively if public access detected
  const shouldShow = () => {
    if (dismissed()) return false;

    const currentStatus = status();
    if (!currentStatus) return false;

    return shouldShowGlobalSecurityWarning({
      detailLevel: currentStatus.detailLevel,
      hasAuthentication: currentStatus.hasAuthentication,
      exportProtected: currentStatus.exportProtected,
      hasHTTPS: currentStatus.hasHTTPS,
      publicAccess: currentStatus.publicAccess,
    });
  };

  const scorePercentage = () => (status()!.score / status()!.maxScore) * 100;
  const scorePresentation = () => getSecurityScorePresentation(scorePercentage());
  const warningPresentation = () =>
    getSecurityWarningPresentation({
      score: scorePercentage(),
      publicAccess: status()!.publicAccess || false,
      hasAuthentication: status()!.hasAuthentication,
      apiTokenConfigured: status()!.hasAPIToken,
      exportProtected: status()!.exportProtected,
      hasHTTPS: status()!.hasHTTPS,
    });

  const detailItems = (): SecurityDetailItem[] => {
    const current = status()!;
    if (!current.hasFullPosture) {
      return [
        { label: 'Authentication enabled', enabled: current.hasAuthentication },
        { label: 'HTTPS connection', enabled: current.hasHTTPS },
      ];
    }
    return [
      { label: 'Credentials encrypted at rest', enabled: current.credentialsEncrypted },
      { label: 'Export requires authentication', enabled: current.exportProtected },
      { label: 'API token configured', enabled: current.hasAPIToken },
      { label: 'Authentication enabled', enabled: current.hasAuthentication },
      { label: 'HTTPS connection', enabled: current.hasHTTPS },
      {
        label: 'Audit logging enabled',
        enabled: current.hasAuditLogging,
        note: 'not scored',
      },
    ];
  };

  const renderBannerIcon = () => {
    const current = status()!;
    if (!current.hasFullPosture) {
      return (
        <ShieldAlertIcon
          class="mt-0.5 h-5 w-5 shrink-0 text-rose-700 dark:text-rose-300"
          aria-hidden="true"
        />
      );
    }
    const Icon = getSecurityScoreIconComponent(scorePercentage());
    return (
      <Icon class={`mt-0.5 h-5 w-5 shrink-0 ${scorePresentation().tone.icon}`} aria-hidden="true" />
    );
  };

  // /settings/security-overview requires settings:read and is withheld in read-only sessions.
  const canOpenSecuritySettings = () => !presentationPolicyIsReadOnly() && sessionCanReadSettings();

  return (
    <Show when={shouldShow()}>
      <div
        class={`relative z-20 border-b shadow-xs ${warningPresentation().background} ${warningPresentation().border}`}
        role="status"
        aria-live="polite"
      >
        <div class="max-w-7xl mx-auto px-4 py-3">
          <div class="flex items-start gap-3">
            {renderBannerIcon()}
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                <SectionHeader
                  title={
                    <Show when={status()!.hasFullPosture} fallback="Authentication is disabled">
                      <span>
                        Security score:{' '}
                        <span class={getSecurityScoreTextClass(scorePercentage())}>
                          {status()!.score}/{status()!.maxScore}
                        </span>
                      </span>
                    </Show>
                  }
                  size="sm"
                  class="flex-1 min-w-44"
                  titleClass="text-base-content"
                />
                <button
                  type="button"
                  onClick={() => setShowDetails((prev) => !prev)}
                  aria-expanded={showDetails()}
                  aria-controls={detailsId}
                  class="inline-flex min-h-11 sm:min-h-0 items-center rounded-sm text-sm font-medium text-blue-700 dark:text-blue-300 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
                >
                  {showDetails() ? 'Hide' : 'Show'} Details
                </button>
              </div>

              <p class="text-sm text-base-content mt-1">
                <span class={warningPresentation().messageClass}>
                  {warningPresentation().message}
                </span>
              </p>

              <Show when={showDetails()}>
                <div id={detailsId} class="mt-3 space-y-1.5">
                  <ul class="text-xs space-y-1">
                    <For each={detailItems()}>
                      {(item) => {
                        const statePresentation = getSecurityFeatureStatePresentation(item.enabled);
                        return (
                          <li class="flex items-baseline gap-2">
                            <span class={`w-7 shrink-0 ${statePresentation.className}`}>
                              {statePresentation.label}
                            </span>
                            <span class="text-base-content">
                              {item.label}
                              <Show when={item.note}>
                                <span class="text-muted"> ({item.note})</span>
                              </Show>
                            </span>
                          </li>
                        );
                      }}
                    </For>
                  </ul>
                  <Show when={!status()!.hasFullPosture}>
                    <p class="text-xs text-muted">
                      Full posture checks require authentication and administrator access.
                    </p>
                  </Show>
                </div>
              </Show>

              <div class="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2">
                <Show when={canOpenSecuritySettings()}>
                  <a
                    href="/settings/security-overview"
                    class="inline-flex min-h-11 sm:min-h-0 items-center rounded-sm text-sm font-medium text-blue-700 dark:text-blue-300 hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
                  >
                    Enable Security →
                  </a>
                </Show>
                <a
                  href={SECURITY_DOC_URL}
                  target="_blank"
                  rel="noopener noreferrer"
                  class="inline-flex min-h-11 sm:min-h-0 items-center rounded-sm text-sm text-muted hover:text-base-content hover:underline focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
                >
                  Learn More
                </a>
                <div ref={dismissContainerRef} class="relative">
                  <button
                    ref={dismissTriggerRef}
                    type="button"
                    aria-haspopup="menu"
                    aria-expanded={dismissMenuOpen()}
                    aria-controls={dismissMenuId}
                    onClick={() => setDismissMenuOpen((prev) => !prev)}
                    onKeyDown={handleTriggerKeyDown}
                    class="inline-flex min-h-11 sm:min-h-0 items-center gap-1 rounded-sm text-sm text-muted hover:text-base-content focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
                  >
                    <span>Dismiss</span>
                    <ChevronDownIcon
                      class="h-3.5 w-3.5 transition-transform"
                      classList={{ 'rotate-180': dismissMenuOpen() }}
                      aria-hidden="true"
                    />
                  </button>
                  <Show when={dismissMenuOpen()}>
                    <div
                      id={dismissMenuId}
                      role="menu"
                      aria-label="Dismiss security warning"
                      onKeyDown={handleMenuKeyDown}
                      class="absolute right-0 sm:left-0 sm:right-auto top-full mt-1 z-30 min-w-36 rounded-md border border-border bg-surface py-1 shadow-md"
                    >
                      <For each={DISMISS_OPTIONS}>
                        {(option, index) => (
                          <button
                            ref={(el) => {
                              dismissItemRefs[index()] = el;
                            }}
                            type="button"
                            role="menuitem"
                            onClick={() => handleDismiss(option.duration)}
                            class="flex min-h-11 sm:min-h-0 w-full items-center whitespace-nowrap px-3 py-1.5 text-left text-sm text-base-content hover:bg-surface-hover focus-visible:bg-surface-hover focus-visible:outline-hidden"
                          >
                            {option.label}
                          </button>
                        )}
                      </For>
                    </div>
                  </Show>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Show>
  );
};
