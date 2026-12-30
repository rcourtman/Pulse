import { For, Show, createSignal, createUniqueId } from 'solid-js';
import SettingsPanel from '@/components/shared/SettingsPanel';
import { Toggle } from '@/components/shared/Toggle';
import { presentationPolicyIsReadOnly } from '@/stores/sessionPresentationPolicy';
import { sessionCanApplySystemUpdates } from '@/stores/sessionSettingsCapabilities';
import { showError } from '@/utils/toast';
import { PAGE_WORDS, setPageAdded } from './addPage';
import {
  offersExtras,
  optionalPagesHere,
  pageWaitsToBeAdded,
  pageWasAdded,
  type OptionalPage,
} from './optionalPages';

/** Every page an install that started simple can add, or take out again. */
export function ExtrasSettingsCard() {
  const scopeId = createUniqueId();
  const canChange = () => !presentationPolicyIsReadOnly() && sessionCanApplySystemUpdates();
  const [saving, setSaving] = createSignal(false);
  const change = async (page: OptionalPage, added: boolean) => {
    const trigger = document.activeElement;
    setSaving(true);
    try {
      await setPageAdded(page, added);
      // The display can return an empty page list when it cannot read the settings.
      if (added ? pageWasAdded(page) : pageWaitsToBeAdded(page)) return;
    } catch {
      // The write may have succeeded even if the display refresh failed.
    } finally {
      setSaving(false);
      if (trigger instanceof HTMLButtonElement && document.activeElement === document.body) {
        trigger.focus({ preventScroll: true });
      }
    }
    showError(
      `Could not confirm the change to ${PAGE_WORDS[page].name}.`,
      'Reload to check whether it was saved.',
    );
  };

  return (
    <Show when={offersExtras()}>
      <SettingsPanel
        title="Extra pages"
        description={
          <span id={scopeId}>
            Changes affect navigation for everyone on this server. Monitoring and alerts stay the
            same.
            <Show when={!canChange()}> You can only view these settings.</Show>
          </span>
        }
        noPadding
        bodyClass="divide-y divide-border"
      >
        <For each={optionalPagesHere()}>
          {(page) => (
            <div class="flex items-center justify-between gap-4 p-3 sm:p-6">
              <div class="min-w-0">
                <p class="text-sm font-medium text-base-content">{PAGE_WORDS[page].name}</p>
                <p id={`${scopeId}-${page}`} class="text-xs text-muted">
                  {page === 'patrol'
                    ? 'Review checks and findings. Patrol can still appear when something needs attention.'
                    : PAGE_WORDS[page].does}
                </p>
              </div>
              <Toggle
                checked={!pageWaitsToBeAdded(page)}
                disabled={saving() || !canChange()}
                ariaLabel={`Show ${PAGE_WORDS[page].name}`}
                ariaDescribedBy={`${scopeId} ${scopeId}-${page}`}
                onChange={(event) => void change(page, event.currentTarget.checked)}
              />
            </div>
          )}
        </For>
      </SettingsPanel>
    </Show>
  );
}
