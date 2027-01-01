import { Show, type Component } from 'solid-js';

// Never render arbitrary query text: these are the codes the handoff sends.
function portalReturnMessage(code: string | null): string {
  switch (code) {
    case 'handoff_replayed':
      return 'That link has already been used.';
    case 'handoff_invalid':
    case 'magic_link_invalid':
      return 'That link has expired or isn’t for this client.';
    case 'handoff_denied':
      return 'Your portal account doesn’t have access to this client. Ask your portal’s owner or an admin to check it.';
    default:
      return '';
  }
}

/** Sign-in for a hosted workspace, which has no passwords of its own. */
export const PortalSignIn: Component<{ url: string }> = (props) => {
  const message = portalReturnMessage(new URLSearchParams(window.location.search).get('error'));
  return (
    <div class="space-y-4 text-sm">
      <Show when={message}>
        <p
          role="alert"
          class="rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-amber-800 dark:border-amber-800 dark:bg-amber-900/25 dark:text-amber-200"
        >
          {message}
        </p>
      </Show>
      <p class="text-muted">
        This workspace has no password of its own. Sign in to the portal, then open it from there.
      </p>
      <a
        href={props.url}
        class="flex min-h-11 w-full items-center justify-center rounded-md bg-blue-600 px-4 py-3 text-sm font-medium text-white hover:bg-blue-700 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-500"
      >
        Go to the portal
      </a>
    </div>
  );
};
