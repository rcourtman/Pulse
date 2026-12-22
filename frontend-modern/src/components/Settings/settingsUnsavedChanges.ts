import { createSignal, onCleanup, type Accessor } from 'solid-js';

const [panelDrafts, setPanelDrafts] = createSignal<ReadonlyArray<Accessor<boolean>>>([]);

/**
 * Registers a panel that owns its own draft and Save button. The panel, and
 * the draft with it, unmounts when the operator opens another Settings page.
 */
export const registerSettingsPanelDraft = (hasUnsavedChanges: Accessor<boolean>) => {
  setPanelDrafts((drafts) => [...drafts, hasUnsavedChanges]);
  onCleanup(() =>
    setPanelDrafts((drafts) => drafts.filter((draft) => draft !== hasUnsavedChanges)),
  );
};

export const hasUnsavedSettingsPanelDraft = () => panelDrafts().some((draft) => draft());

const isSettingsPath = (pathname: string) =>
  pathname === '/settings' || pathname.startsWith('/settings/');

/**
 * System settings drafts live in the Settings workspace, so they survive a
 * move between Settings pages. Panel drafts do not survive any page change.
 */
export const shouldConfirmSettingsLeave = (
  to: string | number,
  fromPathname: string,
  drafts: { system: boolean; panel: boolean },
): boolean => {
  if (!drafts.system && !drafts.panel) return false;
  if (typeof to !== 'string') return true;
  const targetPathname = to.split(/[?#]/)[0];
  if (targetPathname === fromPathname) return false;
  return drafts.panel || !isSettingsPath(targetPathname);
};
