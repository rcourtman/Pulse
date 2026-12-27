import { For, Show, createSignal } from 'solid-js';
import SettingsPanel from '@/components/shared/SettingsPanel';
import { Toggle } from '@/components/shared/Toggle';
import { sessionCanApplySystemUpdates } from '@/stores/sessionSettingsCapabilities';
import { isFeatureAvailable } from '@/utils/featureReleases';
import { showError } from '@/utils/toast';
import {
  PAGE_WORDS,
  optionalPagesHere,
  pageWaitsToBeAdded,
  setPageAdded,
  type OptionalPage,
} from './optionalPages';

/** Every page an install that started simple can add, or take out again. */
export function ExtrasSettingsCard() {
  const [saving, setSaving] = createSignal(false);
  const change = async (page: OptionalPage, added: boolean) => {
    setSaving(true);
    try {
      await setPageAdded(page, added);
    } catch {
      showError(`Could not ${added ? 'add' : 'remove'} ${PAGE_WORDS[page].name}. Try again.`);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Show when={isFeatureAvailable('simpleStart') && optionalPagesHere().length > 0}>
      <SettingsPanel
        title="Extra pages"
        description="Add these when you want them. Alerts shows serious problems without any of them."
        noPadding
        bodyClass="divide-y divide-border"
      >
        <For each={optionalPagesHere()}>
          {(page) => (
            <div class="flex items-center justify-between gap-4 p-3 sm:p-6">
              <div class="min-w-0">
                <p class="text-sm font-medium text-base-content">{PAGE_WORDS[page].name}</p>
                <p class="text-xs text-muted">{PAGE_WORDS[page].does}</p>
              </div>
              <Toggle
                checked={!pageWaitsToBeAdded(page)}
                disabled={saving() || !sessionCanApplySystemUpdates()}
                ariaLabel={`Show ${PAGE_WORDS[page].name}`}
                onChange={(event) => void change(page, event.currentTarget.checked)}
              />
            </div>
          )}
        </For>
      </SettingsPanel>
    </Show>
  );
}
