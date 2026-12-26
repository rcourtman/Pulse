import { createSignal, untrack } from 'solid-js';

const [owner, setOwner] = createSignal<{ title: string } | null>(null);
let shellOwners = 0;

function syncStandaloneTitle() {
  const current = untrack(owner)?.title;
  if (shellOwners === 0 && current && typeof document !== 'undefined') {
    document.title = `${current} · Pulse`;
  }
}

/** Title of the page header on screen, or empty. AppLayout writes it to the browser tab. */
export const pageTitle = () => owner()?.title ?? '';

export function claimShellTitleOwnership(): () => void {
  shellOwners += 1;
  return () => {
    shellOwners = Math.max(0, shellOwners - 1);
    syncStandaloneTitle();
  };
}

export function claimPageTitle(title: string): () => void {
  const token = { title };
  setOwner(token);
  syncStandaloneTitle();
  return () => setOwner((current) => (current === token ? null : current));
}
