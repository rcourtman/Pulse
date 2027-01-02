import {
  Show,
  Suspense,
  createEffect,
  createResource,
  createSignal,
  lazy,
  onCleanup,
  onMount,
  type Component,
} from 'solid-js';
import { Button } from '@/components/shared/Button';
import { LoadingSpinner } from '@/components/shared/LoadingSpinner';
import { SSOReturnError } from '@/components/SSOReturnError';
import {
  probeOrganizationRefusal,
  signOutWithoutOrganization,
} from '@/stores/organizationAccessBootstrap';
import { apiFetch } from '@/utils/apiClient';
import { SHIPPED_DOCS_ROOT, TROUBLESHOOTING_DOC_URL } from '@/utils/docsLinks';

// Few people ever see this page, so the start-up bundle leaves it out.
const NoOrganizationAccess = lazy(() =>
  import('@/components/NoOrganizationAccess').then((module) => ({
    default: module.NoOrganizationAccess,
  })),
);

export const APP_BOOTSTRAP_SLOW_DELAY_MS = 10_000;
// While a slow start lasts, the public health check says whether the server is
// unreachable or answering while its dashboard state build is stalled.
export const APP_BOOTSTRAP_HEALTH_RECHECK_MS = 30_000;
export const APP_BOOTSTRAP_HEALTH_TIMEOUT_MS = 8_000;
// The in-app docs viewer waits behind the same unfinished bootstrap, so a slow
// start links the shipped guide's static text, whose opening list covers this screen.
const SLOW_START_TROUBLESHOOTING_URL = `${SHIPPED_DOCS_ROOT}/TROUBLESHOOTING.md`;

type SlowStartHealth = 'unknown' | 'stalled' | 'unreachable';

const readSlowStartHealth = async (signal: AbortSignal): Promise<SlowStartHealth> => {
  let response: Response;
  try {
    response = await apiFetch('/api/health', { cache: 'no-store', signal });
  } catch {
    return 'unreachable';
  }
  let payload: unknown;
  try {
    payload = await response.json();
  } catch {
    // A proxy page or unreadable body says nothing about the state build.
  }
  if (
    typeof payload === 'object' &&
    payload !== null &&
    (payload as { websocketStateStalled?: unknown }).websocketStateStalled === true
  ) {
    return 'stalled';
  }
  return response.ok ? 'unknown' : 'unreachable';
};

interface AppBootstrapStatusProps {
  failed?: boolean;
  onRetry?: () => void;
  slowDelayMs?: number;
  ssoReturnError?: string;
}

export const AppBootstrapStatus: Component<AppBootstrapStatusProps> = (props) => {
  const [isSlow, setIsSlow] = createSignal(false);
  const [slowStartHealth, setSlowStartHealth] = createSignal<SlowStartHealth>('unknown');
  // A signed-in user with no usable organization is not a connection failure:
  // offer their invitations instead.
  const [organizationRefusal] = createResource(
    () => props.failed || undefined,
    probeOrganizationRefusal,
  );

  onMount(() => {
    const timeout = window.setTimeout(
      () => setIsSlow(true),
      props.slowDelayMs ?? APP_BOOTSTRAP_SLOW_DELAY_MS,
    );
    onCleanup(() => window.clearTimeout(timeout));
  });

  createEffect(() => {
    if (!isSlow() || props.failed) return;
    let disposed = false;
    let controller: AbortController | undefined;
    let recheck: number | undefined;
    let deadline: number | undefined;
    const check = async () => {
      const current = new AbortController();
      controller = current;
      deadline = window.setTimeout(() => current.abort(), APP_BOOTSTRAP_HEALTH_TIMEOUT_MS);
      const health = await readSlowStartHealth(current.signal);
      window.clearTimeout(deadline);
      if (disposed) return;
      setSlowStartHealth(health);
      recheck = window.setTimeout(() => void check(), APP_BOOTSTRAP_HEALTH_RECHECK_MS);
    };
    void check();
    onCleanup(() => {
      disposed = true;
      controller?.abort();
      window.clearTimeout(deadline);
      window.clearTimeout(recheck);
    });
  });

  const slowStartMessage = () => {
    switch (slowStartHealth()) {
      case 'stalled':
        return 'The Pulse server is responding, but preparing dashboard data has been stalled for at least 30 seconds.';
      case 'unreachable':
        return 'Pulse did not answer its health check. The server may be stopped, still starting or unreachable from this browser.';
      default:
        return 'Pulse is taking longer than expected to respond. The server may still be starting or busy.';
    }
  };

  const retry = () => {
    if (props.onRetry) {
      props.onRetry();
      return;
    }
    window.location.reload();
  };

  return (
    <Show
      when={props.failed && organizationRefusal() === 'none'}
      fallback={
        <Show
          when={props.failed && organizationRefusal() === 'suspended'}
          fallback={renderConnectionStatus()}
        >
          {renderSuspended()}
        </Show>
      }
    >
      <Suspense fallback={renderConnectionStatus()}>
        <NoOrganizationAccess onSignOut={signOutWithoutOrganization} />
      </Suspense>
    </Show>
  );

  function renderSuspended() {
    return (
      <main
        class="flex min-h-screen items-center justify-center px-4 py-8 text-base-content"
        aria-labelledby="app-bootstrap-title"
      >
        <div class="w-full max-w-md rounded-md border border-border bg-surface p-6 text-center shadow-xs sm:p-8">
          <h1 id="app-bootstrap-title" class="text-lg font-medium text-heading tracking-tight">
            Your organization is suspended
          </h1>
          <p class="mt-2 text-sm leading-6 text-muted" role="status">
            Nobody can open it and its agents cannot report until the suspension ends. Ask the
            administrator of this Pulse service.
          </p>
          <div class="mt-5 flex flex-wrap justify-center gap-3 border-t border-border pt-5">
            <Button variant="primary" size="md" onClick={retry}>
              Check again
            </Button>
            <Button variant="secondary" size="md" onClick={() => void signOutWithoutOrganization()}>
              Sign out
            </Button>
          </div>
        </div>
      </main>
    );
  }

  function renderConnectionStatus() {
    return (
      <main
        class="flex min-h-screen items-center justify-center px-4 py-8 text-base-content"
        aria-labelledby="app-bootstrap-title"
      >
        <div class="w-full max-w-md rounded-md border border-border bg-surface p-6 text-center shadow-xs sm:p-8">
          <Show when={!props.failed}>
            <LoadingSpinner size="xl" tone="info" class="mb-4" />
          </Show>
          <h1 id="app-bootstrap-title" class="text-lg font-medium text-heading tracking-tight">
            {props.failed ? 'Could not check your session' : 'Connecting to Pulse'}
          </h1>
          <p
            class="mt-2 text-sm leading-6 text-muted"
            role="status"
            aria-live="polite"
            aria-atomic="true"
          >
            <Show
              when={props.failed}
              fallback={
                <Show when={isSlow()} fallback="Checking your session and preparing the workspace.">
                  {slowStartMessage()}
                </Show>
              }
            >
              Pulse could not check your session. Your saved sign-in details have not been cleared.
            </Show>
          </p>
          <SSOReturnError message={props.ssoReturnError} duringCheck />
          <Show when={props.failed || isSlow()}>
            <div class="mt-5 border-t border-border pt-5">
              <p class="mb-4 text-sm leading-6 text-muted">
                {props.failed
                  ? 'Check that Pulse is available, then retry the connection.'
                  : 'You can keep waiting, or retry the connection.'}
              </p>
              <Button variant="primary" size="md" onClick={retry}>
                Retry connection
              </Button>
              <div class="mt-2">
                {/* Use a document navigation so Back and Retry do not depend on the stalled or failed app shell's router. */}
                <a
                  href={props.failed ? TROUBLESHOOTING_DOC_URL : SLOW_START_TROUBLESHOOTING_URL}
                  target="_self"
                  class="inline-flex min-h-11 items-center rounded-sm px-2 text-sm font-medium text-blue-700 underline underline-offset-2 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500 dark:text-blue-300"
                >
                  Open troubleshooting guide
                </a>
              </div>
            </div>
          </Show>
        </div>
      </main>
    );
  }
};
