import type { JSX } from 'solid-js';

/**
 * Joins the SettingsPanels inside it into one box with a line between each, for
 * a page whose sections are short and belong together.
 */
export function SettingsPanelStack(props: { children: JSX.Element; class?: string }) {
  return (
    <div
      class={`divide-y divide-border overflow-hidden rounded-md border border-border [&>[data-settings-panel]]:rounded-none [&>[data-settings-panel]]:border-x-0 [&>[data-settings-panel]]:border-b-0 [&>[data-settings-panel]]:shadow-none [&>[data-settings-panel]:first-child]:border-t-0 ${props.class ?? ''}`.trim()}
    >
      {props.children}
    </div>
  );
}

export default SettingsPanelStack;
